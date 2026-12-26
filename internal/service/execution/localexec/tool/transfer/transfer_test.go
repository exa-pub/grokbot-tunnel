package transfer_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	"github.com/exa-pub/grokbot-tunnel/internal/service/execution/localexec/pathroot"
	"github.com/exa-pub/grokbot-tunnel/internal/service/execution/localexec/tool/transfer"
)

func setup(t *testing.T) (*transfer.Transfer, *pathroot.Root) {
	t.Helper()
	root, err := pathroot.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return transfer.New(root), root
}

// A new file gets 0666 less the umask, like any file the user creates.
func TestUploadNewFileHonorsUmask(t *testing.T) {
	old := syscall.Umask(0o027)
	defer syscall.Umask(old)
	tr, root := setup(t)
	if err := tr.Upload("new", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(filepath.Join(root.Dir(), "new")); err != nil || st.Mode().Perm() != 0o640 {
		t.Fatal(st.Mode(), err)
	}
	if err := tr.Upload("../escape", []byte("x")); err == nil {
		t.Fatal("upload outside root")
	}
}

func TestDownloadExactBoundariesAndMutation(t *testing.T) {
	tr, root := setup(t)
	for _, size := range []int64{0, 1, transfer.Chunk - 1, transfer.Chunk, transfer.Chunk + 1, 2 * transfer.Chunk, pathroot.MaxFile} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			f, err := os.Create(filepath.Join(root.Dir(), "download"))
			if err != nil {
				t.Fatal(err)
			}
			f.Truncate(size)
			f.Close()
			var chunks int
			var total int
			err = tr.Download(context.Background(), "r", "download", func(f *aiserverv1.GrokBotUserComputerResponseFrame) error {
				chunks++
				v := f.GetFile()
				total += len(v.Data)
				if v.Seq != uint32(chunks-1) {
					t.Fatal(v)
				}
				if v.Last && total != int(size) {
					t.Fatal("bad last")
				}
				if len(v.Data) == 0 && size > 0 {
					t.Fatal("extra EOF")
				}
				return nil
			})
			if err != nil || total != int(size) || chunks != max(1, int((size+transfer.Chunk-1)/transfer.Chunk)) {
				t.Fatal(chunks, total, err)
			}
		})
	}
	os.WriteFile(filepath.Join(root.Dir(), "growing"), bytes.Repeat([]byte("x"), transfer.Chunk), 0600)
	err := tr.Download(context.Background(), "r", "growing", func(f *aiserverv1.GrokBotUserComputerResponseFrame) error {
		out, _ := os.OpenFile(filepath.Join(root.Dir(), "growing"), os.O_APPEND|os.O_WRONLY, 0600)
		out.WriteString("new")
		out.Close()
		if !f.GetFile().Last {
			t.Fatal("download exceeded initial snapshot")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestUploadKeepsModeAndCreatesDirectories(t *testing.T) {
	tr, root := setup(t)
	target := filepath.Join(root.Dir(), "target")
	os.WriteFile(target, []byte("old"), 0600)
	os.Chmod(target, 0640)
	if err := tr.Upload("target", []byte("new")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(target)
	st, _ := os.Stat(target)
	if string(b) != "new" || st.Mode().Perm() != 0640 {
		t.Fatal(string(b), st.Mode())
	}
	if err := tr.Upload("nested/new/file", []byte("created")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root.Dir(), "nested/new/file")); err != nil || string(b) != "created" {
		t.Fatal(string(b), err)
	}
}

// Like the desktop since 1.14, an upload or download whose path goes through
// a symbolic link below the root is refused, wherever the link leads, and
// nothing is written; so is the root itself.
func TestTransferRefusesLinks(t *testing.T) {
	tr, root := setup(t)
	abs := func(name string) string { return filepath.Join(root.Dir(), name) }
	outside := t.TempDir()
	if err := os.MkdirAll(abs("sub"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(abs("sub/file"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	for link, target := range map[string]string{
		"live": "sub/file", "absolute": abs("sub/file"), "dangling": "sub/missing", "dangling-out": filepath.Join(outside, "missing"),
		"dir": "sub", "dangling-dir": filepath.Join(outside, "gone"), "loop": "loop",
	} {
		if err := os.Symlink(target, abs(link)); err != nil {
			t.Fatal(err)
		}
	}
	linked := func(path string) string {
		return "Path goes through a symbolic link and was refused, because an approval covers only the file at the path it names: " +
			path + ". Ask for the file at the link's real location instead."
	}
	sink := func(*aiserverv1.GrokBotUserComputerResponseFrame) error { t.Fatal("sent"); return nil }
	for path, want := range map[string]string{
		"live": linked("live"), abs("absolute"): linked(abs("absolute")), "dangling": linked("dangling"), "dangling-out": linked("dangling-out"),
		"dir/file": linked("dir/file"), "dir/new/file": linked("dir/new/file"), "dangling-dir/x": linked("dangling-dir/x"),
		"loop": "ELOOP: too many symbolic links encountered, realpath '" + abs("loop") + "'",
		"":     "Path is outside the allowed local-exec root and was refused: " + root.Dir(),
	} {
		if err := tr.Upload(path, []byte("new")); err == nil || err.Error() != want {
			t.Errorf("upload %q: %v", path, err)
		}
		if err := tr.Download(context.Background(), "r", path, sink); err == nil || err.Error() != want {
			t.Errorf("download %q: %v", path, err)
		}
	}
	if b, err := os.ReadFile(abs("sub/file")); err != nil || string(b) != "old" {
		t.Fatal(string(b), err)
	}
	if left, err := os.ReadDir(outside); err != nil || len(left) != 0 {
		t.Fatal(left, err)
	}
	if left, err := os.ReadDir(abs("sub")); err != nil || len(left) != 1 {
		t.Fatal(left, err)
	}
}

// A root given through a symbolic link is no link of the path.
func TestTransferLinkedRoot(t *testing.T) {
	link := filepath.Join(t.TempDir(), "root")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	root, err := pathroot.Open(link)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	if err := transfer.New(root).Upload("a/b", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(link, "a/b")); err != nil || string(b) != "x" {
		t.Fatal(string(b), err)
	}
}

// Upload keeps the setuid, setgid and sticky bits of the file it replaces,
// and writes a file with other hard links in place, keeping them (bug B7).
func TestUploadKeepsSpecialBitsAndHardLinks(t *testing.T) {
	tr, root := setup(t)
	target := filepath.Join(root.Dir(), "tool")
	if err := os.WriteFile(target, []byte("old"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(target, 0o700|os.ModeSetuid|os.ModeSetgid|os.ModeSticky); err != nil {
		t.Fatal(err)
	}
	if err := tr.Upload("tool", []byte("new")); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(target)
	if err != nil || st.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != os.ModeSetuid|os.ModeSetgid|os.ModeSticky || st.Mode().Perm() != 0o700 {
		t.Fatal(st.Mode(), err)
	}
	original := filepath.Join(root.Dir(), "linked")
	if err := os.WriteFile(original, []byte("old"), 0o640); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(t.TempDir(), "other-link")
	if err := os.Link(original, other); err != nil {
		t.Skip("no hard links across these directories:", err)
	}
	if err := tr.Upload("linked", []byte("new content")); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(other); err != nil || string(b) != "new content" {
		t.Fatal("hard link cut", string(b), err)
	}
	if st, err := os.Stat(original); err != nil || st.Mode().Perm() != 0o640 {
		t.Fatal(st.Mode(), err)
	}
}
