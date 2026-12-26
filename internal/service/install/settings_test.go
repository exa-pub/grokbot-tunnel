package install

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/adapter/systemd"
)

// installed writes the units of s to a new directory, as Install does.
func installed(t *testing.T, s Settings) string {
	t.Helper()
	dir := t.TempDir()
	units, err := Units(systemd.Scope{User: true}, Config{Exe: "/opt/my bin/gt", Args: s.args(), Version: "v1", AutoUpdate: s.AutoUpdate})
	require.NoError(t, err)
	for name, content := range units {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600))
	}
	return dir
}

// A repeated install keeps every option that is not given again.
func TestSettingsKept(t *testing.T) {
	t.Parallel()
	old := Settings{Permission: "always", Root: "/srv/a b", Label: `my "box" 100% $HOME`, Debug: true, ClientVersion: "1.0.0"}
	fresh := Settings{AutoUpdate: true} // no flags given
	for name, tc := range map[string]struct {
		opts  Options
		given []string
		want  func(*Settings) // changes old
	}{
		"nothing given":  {Options{Settings: fresh}, nil, func(*Settings) {}},
		"permission app": {Options{Settings: fresh}, []string{"permission"}, func(s *Settings) { s.Permission = "" }},
		"one changed":    {Options{Settings: Settings{Root: "/new", AutoUpdate: true}}, []string{"root"}, func(s *Settings) { s.Root = "/new" }},
		"switched back":  {Options{Settings: fresh}, []string{"debug", "no-auto-update"}, func(s *Settings) { s.Debug, s.AutoUpdate = false, true }},
		"reset":          {Options{Settings: fresh, Reset: true}, nil, func(s *Settings) { *s = fresh }},
	} {
		tc.opts.Given = func(flag string) bool { return slices.Contains(tc.given, flag) }
		want := old
		tc.want(&want)
		var out bytes.Buffer
		got, err := tc.opts.settings(installed(t, old), &out)
		require.NoError(t, err, name)
		assert.Equal(t, want, got, name)
		switch name {
		case "nothing given":
			assert.Contains(t, out.String(), `--permission always --root "/srv/a b" --label "my \"box\" 100%% $$HOME" --debug --client-version 1.0.0 --no-auto-update`)
		case "permission app":
			assert.NotContains(t, out.String(), "--permission")
		case "reset":
			assert.Empty(t, out.String())
		}
	}
}

func TestSettingsOfFirstInstall(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	s := Settings{Permission: "always", AutoUpdate: true}
	got, err := Options{Settings: s}.settings(t.TempDir(), &out)
	require.NoError(t, err)
	assert.Equal(t, s, got)
	assert.Empty(t, out.String())
	// A package manager updates its builds, whatever was installed before.
	got, err = Options{Settings: s, Packaged: true}.settings(installed(t, s), &out)
	require.NoError(t, err)
	assert.False(t, got.AutoUpdate)
}

// Options that cannot be read back are not dropped silently.
func TestSettingsNotReadable(t *testing.T) {
	t.Parallel()
	for _, unit := range []string{
		"", "[Service]\nExecStart=/bin/gt\n",
		"[Service]\nExecStart=/bin/gt connect --permission\n",
		"[Service]\nExecStart=/bin/gt connect --surprise x\n",
		"[Service]\nExecStart=/bin/gt connect --root %h\n",
	} {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, TunnelUnit), []byte(unit), 0o600))
		_, err := Options{}.settings(dir, &bytes.Buffer{})
		require.ErrorContains(t, err, "--reset", unit)
		_, err = Options{Reset: true}.settings(dir, &bytes.Buffer{})
		require.NoError(t, err, unit)
	}
}

func TestStopUnit(t *testing.T) {
	m, f, _ := newFake(t, true)
	installed, err := stopUnit(context.Background(), m)
	require.NoError(t, err)
	assert.False(t, installed)
	assert.Empty(t, f.calls)

	require.NoError(t, os.MkdirAll(m.Scope.Dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(m.Scope.Dir, TunnelUnit), nil, 0o600))
	const active, stop = "systemctl --user is-active grokbot-tunnel.service", "systemctl --user stop grokbot-tunnel.service"
	f.replies[active] = "inactive\n"
	installed, err = stopUnit(context.Background(), m)
	require.NoError(t, err)
	assert.True(t, installed)
	assert.Equal(t, []string{active}, f.calls)

	f.calls, f.replies[active] = nil, "activating\n" // waiting for its next restart
	_, err = stopUnit(context.Background(), m)
	require.NoError(t, err)
	assert.Equal(t, []string{active, stop}, f.calls)
	f.fail[stop] = true
	_, err = stopUnit(context.Background(), m)
	require.Error(t, err)
}
