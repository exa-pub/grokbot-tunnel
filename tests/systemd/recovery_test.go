//go:build systemd

package systemd

import (
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/tests/e2e/fakesand"
)

// restartWait is RestartSec of the service, 10 s, and time to connect.
const restartWait = 30 * time.Second

// bootPhase is "prepare" before the restart of the container and "check"
// after it.
var bootPhase = os.Getenv("GROK_BOOT")

func (s *scope) login(t *testing.T, env []string) {
	t.Helper()
	assert.Contains(t, s.run(t, env, s.bin, "login", "--no-browser"), "Logged in as "+fakesand.Email)
}

// loggedOutExit waits until the service ended because of the login. It has
// then failed for good: one that systemd will start again is "activating".
func (s *scope) loggedOutExit(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool { return s.property(t, "ActiveState") == "failed" },
		restartWait, 100*time.Millisecond, "service did not stop")
	assert.Equal(t, "78", s.property(t, "ExecMainStatus"))
}

func TestRecovery(t *testing.T) {
	for name, newScope := range map[string]func(*testing.T) *scope{
		"system": func(t *testing.T) *scope { return newScope(t, "") }, "user": userScope,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			testRecovery(t, newScope(t))
		})
	}
}

// testRecovery kills the service, revokes its login and logs out: systemd
// brings it back after the first only. Installing again after a new login
// keeps the options.
func testRecovery(t *testing.T, s *scope) {
	cloud := fakesand.New(t)
	env := cloud.Env()
	s.installBinary(t, "GROK_BIN")
	s.login(t, env)
	s.run(t, env, s.bin, "install", "--permission", "always", "--root", "/usr/share", "--no-auto-update")
	t.Cleanup(func() { s.run(t, env, s.bin, "uninstall") })
	shell(t, cloud, "installed", "pwd", "/usr/share\n")

	pid := s.property(t, "MainPID")
	out, err := s.systemctl("kill", "--signal=KILL", "--kill-whom=main", unit)
	require.NoError(t, err, out)
	require.Eventually(t, func() bool {
		return s.property(t, "ActiveState") == "active" && s.property(t, "MainPID") != pid
	}, restartWait, 100*time.Millisecond, "service not restarted after a crash")
	assert.Equal(t, "1", s.property(t, "NRestarts"))
	shell(t, cloud, "restarted", "pwd", "/usr/share\n")

	cloud.Revoke()
	s.loggedOutExit(t)
	assert.Contains(t, s.run(t, env, s.bin, "status"), "not logged in")

	s.login(t, env)
	out = s.run(t, env, s.bin, "install")
	assert.Contains(t, out, "Kept from the installed service: --permission always --root /usr/share --no-auto-update")
	shell(t, cloud, "again", "pwd", "/usr/share\n")

	out = s.run(t, env, s.bin, "logout")
	assert.Contains(t, out, "Logged out.")
	assert.Contains(t, out, "stays installed")
	assert.Equal(t, "inactive", s.property(t, "ActiveState"))
	assert.Len(t, cloud.Ended(), 1)
	// What a boot does with the service that stayed enabled.
	_, err = s.systemctl("start", unit)
	require.Error(t, err)
	s.loggedOutExit(t)
}

// The service comes up with the machine. Its backend is gone while the
// machine restarts, like a network that is not up yet, so it needs a restart
// by systemd too.
func TestBoot(t *testing.T) {
	if bootPhase == "" {
		t.Skip("run.sh runs it around a restart of the container")
	}
	for addr, newScope := range map[string]func(*testing.T) *scope{
		"127.0.0.1:18101": func(t *testing.T) *scope { return newScope(t, "") }, "127.0.0.1:18102": userScope,
	} {
		t.Run(addr, func(t *testing.T) {
			t.Parallel()
			s, cloud := newScope(t), fakesand.Listen(t, addr)
			// It stays enabled; running, it would hold up the end of cloud.
			t.Cleanup(func() { s.systemctl("stop", unit) }) //nolint:errcheck // only for speed
			if bootPhase == "prepare" {
				s.installBinary(t, "GROK_BIN")
				s.login(t, cloud.Env())
				s.run(t, cloud.Env(), s.bin, "install", "--permission", "always", "--no-auto-update")
				return
			}
			shell(t, cloud, "booted", "printf booted", "booted")
		})
	}
}
