package read

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	agentv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/agent/v1"
	"github.com/exa-pub/grokbot-tunnel/internal/service/execution/localexec/pathroot"
)

// A read of text reports when the file was modified, in whole milliseconds;
// one of other data does not.
func TestModifiedTime(t *testing.T) {
	root, err := pathroot.Open(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(func() { root.Close() })
	modified := time.Unix(1_000_000_000, 987_654_321)
	for name, data := range map[string]string{"a.txt": "text\n", "a.pdf": "%PDF-1.4"} {
		path := filepath.Join(root.Dir(), name)
		require.NoError(t, os.WriteFile(path, []byte(data), 0o600))
		require.NoError(t, os.Chtimes(path, modified, modified))
	}
	read := func(path string) *agentv1.ReadSuccess {
		var got *agentv1.ExecClientMessage
		require.NoError(t, New(root).Execute(context.Background(), &agentv1.ReadArgs{Path: path},
			func(m *agentv1.ExecClientMessage) error { got = m; return nil }))
		require.NotNil(t, got.GetReadResult().GetSuccess(), path)
		return got.GetReadResult().GetSuccess()
	}
	text := read("a.txt")
	require.NotNil(t, text.ModifiedTimeMs)
	assert.Equal(t, int64(1_000_000_000_987), text.GetModifiedTimeMs())
	assert.Nil(t, read("a.pdf").ModifiedTimeMs)

	// Like JavaScript's Math.trunc, toward zero also before 1970.
	for at, want := range map[time.Duration]int64{0: 0, 1500 * time.Microsecond: 1, -1500 * time.Microsecond: -1, -2 * time.Millisecond: -2} {
		assert.Equal(t, want, *modifiedMs(time.Unix(0, int64(at))), at)
	}
}

// The file that is opened is the one the path led to when it was checked:
// if that is a credential file, it is refused even if the path has been
// pointed at another file since, and so is a path pointed at one.
func TestCredentialBehindExchangedLink(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	require.NoError(t, os.Mkdir(filepath.Join(home, ".cursor"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(home, ".cursor", "auth.json"), []byte("secret"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(home, "notes.txt"), []byte("notes"), 0o600))
	root, err := pathroot.Open(home)
	require.NoError(t, err)
	t.Cleanup(func() { root.Close() })
	link := filepath.Join(home, "link")
	point := func(target string) {
		_ = os.Remove(link)
		require.NoError(t, os.Symlink(target, link))
	}
	for _, tc := range []struct {
		name, checked, now string
		content            string // "" if refused
	}{
		{"credential", ".cursor/auth.json", ".cursor/auth.json", ""},
		{"credential when checked", ".cursor/auth.json", "notes.txt", ""},
		{"credential since", "notes.txt", ".cursor/auth.json", ""},
		{"no credential", "notes.txt", "notes.txt", "notes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			point(tc.checked)
			p, err := root.Check("link")
			require.NoError(t, err)
			defer p.Close()
			point(tc.now)
			r, err := New(root).result(context.Background(), p, &agentv1.ReadArgs{Path: "link"})
			require.NoError(t, err)
			if tc.content == "" {
				assert.Equal(t, link, r.GetPermissionDenied().GetPath())
				return
			}
			assert.Equal(t, tc.content, r.GetSuccess().GetContent())
		})
	}
}
