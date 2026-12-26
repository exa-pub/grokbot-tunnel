package connectorrepo

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
)

func newRepo(t *testing.T) *Repo {
	t.Helper()
	return &Repo{Store: &staterepo.Store{Dir: t.TempDir()}}
}

func (r *Repo) write(t *testing.T, text string) {
	t.Helper()
	require.NoError(t, os.WriteFile(r.Path(), []byte(text), 0o600))
}

func stdio(name string) entity.Connector {
	return entity.Connector{Name: name, Transport: entity.TransportStdio, Command: "run", Args: []string{"-x"}}
}

func TestAddGetRemove(t *testing.T) {
	t.Parallel()
	ctx, r := context.Background(), newRepo(t)
	assert.False(t, r.Exists())
	assert.Empty(t, r.Revision())
	withEnv := stdio("a")
	withEnv.Env = map[string]string{"TOKEN": "hunter2"}
	web := entity.Connector{
		Name: "b", Transport: entity.TransportHTTP, URL: "http://localhost/mcp", Headers: map[string]string{"X-Key": "s3cret"},
	}
	require.NoError(t, r.Add(ctx, withEnv))
	require.NoError(t, r.Add(ctx, web))
	require.ErrorIs(t, r.Add(ctx, stdio("a")), ErrExists)
	require.Error(t, r.Add(ctx, stdio("a/b")))

	list, invalid, err := r.Load()
	require.NoError(t, err)
	require.NoError(t, invalid)
	assert.Equal(t, []entity.Connector{withEnv, web}, list)
	got, err := r.Get("a")
	require.NoError(t, err)
	assert.Equal(t, withEnv, got)

	// mcp.json can be shown to others; the secrets are private.
	public, err := os.ReadFile(r.Path())
	require.NoError(t, err)
	assert.Contains(t, string(public), "TOKEN")
	assert.NotContains(t, string(public), "hunter2")
	assert.NotContains(t, string(public), "s3cret")
	secretsPath := filepath.Join(r.Store.Dir, "mcp-secrets.json")
	st, err := os.Stat(secretsPath)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), st.Mode().Perm())

	require.NoError(t, r.Remove(ctx, "a"))
	require.ErrorIs(t, r.Remove(ctx, "a"), ErrNotFound)
	_, err = r.Get("a")
	require.ErrorIs(t, err, ErrNotFound)
	saved, err := os.ReadFile(secretsPath)
	require.NoError(t, err)
	assert.NotContains(t, string(saved), "hunter2", "the secret of a removed server")
	assert.Contains(t, string(saved), "s3cret")
}

// The format is that of other MCP clients, and a change keeps what the user
// wrote about other servers.
func TestHandWrittenFile(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write(t, `{"mcpServers": {
		"plain": {"command": "x", "env": {"A": "b"}, "note": "mine"},
		"url":   {"url": "http://localhost:1/"},
		"web":   {"type": "streamable-http", "url": "http://localhost:2/", "headers": {"H": "v"}},
		"bad":   {"command": 5},
		"far":   {"url": "https://example.com/"},
		"lost":  {"command": "x", "envSecretKeys": ["GONE"]},
		"worse": {"command": "", "envSecretKeys": ["GONE"]}
	}}`)
	list, invalid, err := r.Load()
	require.NoError(t, err)
	require.NotEmpty(t, list)
	// The connector of a server that lacks a secret is not invalid.
	assert.Equal(t, "lost", list[0].Name)
	assert.Contains(t, list[0].Problem, "value of GONE is missing")
	assert.Equal(t, []entity.Connector{
		{Name: "plain", Transport: "stdio", Command: "x", Env: map[string]string{"A": "b"}},
		{Name: "url", Transport: "http", URL: "http://localhost:1/"},
		{Name: "web", Transport: "http", URL: "http://localhost:2/", Headers: map[string]string{"H": "v"}},
	}, list[1:])
	for _, want := range []string{`"bad"`, "example.com is not this computer", `"worse" has no command`} {
		require.ErrorContains(t, invalid, want)
	}
	names, err := r.Names()
	require.NoError(t, err)
	assert.Equal(t, []string{"bad", "far", "lost", "plain", "url", "web", "worse"}, names)

	require.NoError(t, r.Add(context.Background(), stdio("new")))
	require.NoError(t, r.Remove(context.Background(), "bad"))
	b, err := os.ReadFile(r.Path())
	require.NoError(t, err)
	assert.Contains(t, string(b), `"note": "mine"`)
}

// add and remove leave what the tunnel does not know: fields next to the
// servers and fields of servers they do not change.
func TestForeignFieldsKept(t *testing.T) {
	t.Parallel()
	ctx, r := context.Background(), newRepo(t)
	const before = `{
		"$schema": "https://example.com/mcp.json",
		"inputs": [{"id": "key", "password": true}],
		"big": 12345678901234567890,
		"mcpServers": {
			"mine": {"command": "x", "disabled": true, "meta": {"a": [1, null]}},
			"broken": {"command": 5, "note": "kept"}%s
		}
	}`
	r.write(t, fmt.Sprintf(before, ""))
	content := func() string {
		b, err := os.ReadFile(r.Path())
		require.NoError(t, err)
		return string(b)
	}
	require.NoError(t, r.Add(ctx, stdio("new")))
	assert.JSONEq(t, fmt.Sprintf(before, `, "new": {"type": "stdio", "command": "run", "args": ["-x"]}`), content())
	assert.Contains(t, content(), "12345678901234567890", "the digits of a number")
	require.NoError(t, r.Remove(ctx, "new"))
	assert.JSONEq(t, fmt.Sprintf(before, ""), content())

	// The servers are read under a key of another case and written once.
	r.write(t, `{"mcpservers": {"mine": {"command": "x"}}, "other": 1}`)
	require.NoError(t, r.Add(ctx, stdio("new")))
	assert.JSONEq(t, `{"other": 1, "mcpServers": {"mine": {"command": "x"},
		"new": {"type": "stdio", "command": "run", "args": ["-x"]}}}`, content())
}

// A file being edited is an error, not an empty list, and is never
// overwritten.
func TestBrokenFile(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	r.write(t, `{"mcpServers": {`)
	_, _, err := r.Load()
	require.Error(t, err)
	_, err = r.Names()
	require.Error(t, err)
	require.Error(t, r.Add(context.Background(), stdio("a")))
	b, err := os.ReadFile(r.Path())
	require.NoError(t, err)
	assert.Equal(t, `{"mcpServers": {`, string(b)) //nolint:testifylint // not JSON
}

func TestRevision(t *testing.T) {
	t.Parallel()
	ctx, r := context.Background(), newRepo(t)
	seen := map[string]bool{r.Revision(): true}
	changed := func(what string) {
		t.Helper()
		rev := r.Revision()
		assert.False(t, seen[rev], "%s: not noticed", what)
		assert.Equal(t, rev, r.Revision())
		seen[rev] = true
	}
	require.NoError(t, r.Add(ctx, stdio("a")))
	changed("add")
	require.NoError(t, r.Remove(ctx, "a"))
	require.NoError(t, r.Add(ctx, stdio("b"))) // the same size, perhaps within one clock tick
	changed("replace")
	require.NoError(t, os.WriteFile(filepath.Join(r.Store.Dir, "mcp-secrets.json"), []byte(`{"b":{}}`), 0o600))
	changed("secrets")
	r.write(t, `{}`)
	changed("edit")
	// An editor that keeps the time replaces the file by one of the same size.
	st, err := os.Stat(r.Path())
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(r.Path()+".new", []byte(`[]`), 0o600))
	require.NoError(t, os.Chtimes(r.Path()+".new", st.ModTime(), st.ModTime()))
	require.NoError(t, os.Rename(r.Path()+".new", r.Path()))
	changed("replace with the same time and size")
}

// Changes of several processes at once are not lost.
func TestConcurrentAdd(t *testing.T) {
	t.Parallel()
	r := newRepo(t)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			c := stdio(fmt.Sprint("s", i))
			c.Env = map[string]string{"TOKEN": fmt.Sprint("secret", i)}
			assert.NoError(t, (&Repo{Store: &staterepo.Store{Dir: r.Store.Dir}}).Add(context.Background(), c))
		})
	}
	wg.Wait()
	list, invalid, err := r.Load()
	require.NoError(t, err)
	require.NoError(t, invalid)
	assert.Len(t, list, 8)
}
