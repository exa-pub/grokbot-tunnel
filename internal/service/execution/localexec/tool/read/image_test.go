package read

import (
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"os"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/pkg/compattest"
)

// Images are scaled to the size the desktop's zct computes
// (testdata/compat, "imageFit").
func TestReferenceImageFit(t *testing.T) {
	b, err := os.ReadFile(compattest.Path("pure-functions.json"))
	require.NoError(t, err)
	var ref struct {
		ImageFit []struct {
			Width, Height, Side int
			Result              struct {
				Width, Height int
				NeedsResize   bool
			}
		}
	}
	require.NoError(t, json.Unmarshal(b, &ref))
	require.NotEmpty(t, ref.ImageFit)
	for _, tc := range ref.ImageFit {
		w, h, resize := fitImage(tc.Width, tc.Height, tc.Side)
		assert.Equal(t, tc.Result.Width, w, "%+v", tc)
		assert.Equal(t, tc.Result.Height, h, "%+v", tc)
		assert.Equal(t, tc.Result.NeedsResize, resize, "%+v", tc)
	}
}

// A PNG whose compressed pixel data ends early is reported as the desktop's
// check words it.
func TestPNGPixelDataCheck(t *testing.T) {
	ihdr := []byte{0, 0, 0, 2, 0, 0, 0, 2, 8, 2, 0, 0, 0} // 2×2 RGB
	assert.Equal(t, int64(2*(1+6)), pngPixelBytes(ihdr))
	ihdr[12] = 1 // interlaced: passes 1, 6 and 7 hold pixels
	assert.Equal(t, int64((1+3)+(1+3)+2*(1+6)/2), pngPixelBytes(ihdr))
	ihdr[9] = 5
	assert.Equal(t, int64(-1), pngPixelBytes(ihdr), "unknown color type")
}

// An interlaced PNG may hold no more pixel data than its header declares,
// and its data is read to the end; that of others is not.
func TestPNGPixelDataOverrun(t *testing.T) {
	file := func(interlaced byte, size, cut int) []byte {
		var idat bytes.Buffer
		zw := zlib.NewWriter(&idat)
		_, err := zw.Write(make([]byte, size))
		require.NoError(t, err)
		require.NoError(t, zw.Close())
		out := []byte("\x89PNG\r\n\x1a\n")
		for _, c := range []struct {
			kind string
			body []byte
		}{
			{"IHDR", []byte{0, 0, 0, 2, 0, 0, 0, 2, 8, 2, 0, 0, interlaced}}, // 2×2 RGB
			{"IDAT", idat.Bytes()[:idat.Len()-cut]}, {"IEND", nil},
		} {
			out = binary.BigEndian.AppendUint32(out, uint32(len(c.body))) //nolint:gosec // small
			out = append(append(append(out, c.kind...), c.body...), 0, 0, 0, 0)
		}
		return out
	}
	for _, tc := range []struct {
		interlaced byte
		size, cut  int
		want       string
	}{
		{0, 14, 0, ""},
		{0, 15, 0, ""},
		{0, 13, 0, "PNG pixel data ends after 13 of 14 bytes"},
		{1, 15, 0, ""},
		{1, 14, 0, "PNG pixel data ends after 14 of 15 bytes"},
		{1, 16, 0, "PNG pixel data runs past the 15 bytes its header declares"},
		{1, 15, 2, "unexpected end of file"},
	} {
		err := checkPNGPixelData(file(tc.interlaced, tc.size, tc.cut))
		if tc.want == "" {
			assert.NoError(t, err, "%+v", tc)
		} else {
			assert.EqualError(t, err, tc.want, "%+v", tc)
		}
	}
}

// Pixel data beyond what the header of a PNG declares is ignored, as the
// desktop's decoder does, whose answer is in read/png-data.
func TestPNGExtraPixelData(t *testing.T) {
	var b bytes.Buffer
	src := quadrants(9, 7)
	require.NoError(t, png.Encode(&b, src))
	idat, want, _ := pngPixelData(b.Bytes())
	zr, err := zlib.NewReader(bytes.NewReader(slices.Concat(idat...)))
	require.NoError(t, err)
	raw, err := io.ReadAll(zr)
	require.NoError(t, err)
	require.Len(t, raw, int(want))
	chunk := bytes.NewBufferString("IDAT")
	zw := zlib.NewWriter(chunk)
	_, err = zw.Write(append(raw, 1, 2, 3))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	data := slices.Clone(b.Bytes()[:pngIDATOffset(b.Bytes())])
	data = binary.BigEndian.AppendUint32(data, uint32(chunk.Len()-4)) //nolint:gosec // small
	data = append(data, chunk.Bytes()...)
	data = binary.BigEndian.AppendUint32(data, crc32.ChecksumIEEE(chunk.Bytes()))
	data = append(data, b.Bytes()[b.Len()-12:]...) // IEND
	_, err = png.Decode(bytes.NewReader(data))
	require.Error(t, err, "Go's decoder alone does mind")
	img, err := decode(data, kindPNG, imageHeader{w: 9, h: 7})
	require.NoError(t, err)
	for y := range 7 {
		for x := range 9 {
			assert.Equal(t, color.NRGBAModel.Convert(src.At(x, y)), color.NRGBAModel.Convert(img.At(x, y)))
		}
	}
}

// The first frame of a GIF is scaled on its canvas, transparent around it,
// as jimp decodes it.
func TestImageGIFFrameOnCanvas(t *testing.T) {
	frame := image.NewPaletted(image.Rect(100, 50, 600, 300), color.Palette{color.Transparent, color.RGBA{255, 0, 0, 255}})
	for i := range frame.Pix {
		frame.Pix[i] = 1
	}
	var b bytes.Buffer
	require.NoError(t, gif.EncodeAll(&b, &gif.GIF{
		Image: []*image.Paletted{frame}, Delay: []int{0},
		Config: image.Config{ColorModel: frame.Palette, Width: 2000, Height: 1000},
	}))
	out, err := prepareImage(context.Background(), b.Bytes())
	require.NoError(t, err)
	img, err := gif.Decode(bytes.NewReader(out))
	require.NoError(t, err)
	assert.Equal(t, image.Pt(1024, 512), img.Bounds().Size())
	r, _, _, _ := img.At(10, 10).RGBA()
	assert.Zero(t, r, "around the frame: transparent, black in the Plan 9 palette")
	r, _, _, _ = img.At(150, 80).RGBA()
	assert.Equal(t, uint32(0xffff), r, "in the frame")
}

// An extended WEBP whose frame is not the size of its canvas is not
// decoded: it gets the desktop's error.
func TestImageWebPFrameSize(t *testing.T) {
	frame := []byte("VP8L\x0d\x00\x00\x00\x2f\x00\x00\x00\x10\x07\x10\x11\x11\x88\x88\xfe\x07\x00") // 1×1
	vp8x := []byte("VP8X\x0a\x00\x00\x00\x00\x00\x00\x00\xcf\x07\x00\xdb\x05\x00")                  // 2000×1500
	data := slices.Concat([]byte("RIFF\x00\x00\x00\x00WEBP"), vp8x, frame)
	_, err := prepareImage(context.Background(), data)
	require.EqualError(t, err, msgWebPCodec)
}

// A PNG or JPEG of a kept size within 1 MiB is passed on as it is, a JPEG
// unturned, as the desktop does since 1.2 (d7t); a size next to it is
// scaled down as before. A kept PNG must still hold all its pixel data.
func TestImageKeptSizes(t *testing.T) {
	encodePNG := func(w, h int) []byte {
		var b bytes.Buffer
		require.NoError(t, png.Encode(&b, quadrants(w, h)))
		return b.Bytes()
	}
	size := func(b []byte) image.Point {
		cfg, _, err := image.DecodeConfig(bytes.NewReader(b))
		require.NoError(t, err)
		return image.Pt(cfg.Width, cfg.Height)
	}
	for _, kept := range keptSizes {
		data := encodePNG(kept.X, kept.Y)
		out, err := prepareImage(context.Background(), data)
		require.NoError(t, err)
		assert.Equal(t, data, out, "PNG %v", kept)

		data = exifJPEG(t, quadrants(kept.X, kept.Y), 6, binary.BigEndian)
		out, err = prepareImage(context.Background(), data)
		require.NoError(t, err)
		assert.Equal(t, data, out, "JPEG %v, turned by its orientation", kept)
	}

	out, err := prepareImage(context.Background(), encodePNG(1281, 800))
	require.NoError(t, err)
	assert.Equal(t, image.Pt(1024, 640), size(out), "scaled down, not kept")

	data := encodePNG(1280, 800)
	end := bytes.Index(data, []byte("IEND")) - 4
	idat := bytes.LastIndex(data[:end], []byte("IDAT")) - 4
	truncated := slices.Concat(data[:idat], data[end:]) // no pixel data
	_, err = prepareImage(context.Background(), truncated)
	var bad *undecodableError
	require.ErrorAs(t, err, &bad)
}
