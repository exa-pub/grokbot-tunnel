//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"

	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	"github.com/exa-pub/grokbot-tunnel/internal/service/execution/permission"
	"github.com/exa-pub/grokbot-tunnel/tests/e2e/fakesand"
)

// terminal is a pseudo-terminal with a user in front of it.
type terminal struct {
	master, slave *os.File
	mu            sync.Mutex
	shown         strings.Builder
}

func newTerminal(t *testing.T) *terminal {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	require.NoError(t, err)
	fd := int(master.Fd())
	require.NoError(t, unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0))
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	require.NoError(t, err)
	slave, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
	require.NoError(t, err)
	term := &terminal{master: master, slave: slave}
	t.Cleanup(func() { slave.Close(); master.Close() })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			if err != nil {
				return
			}
			term.mu.Lock()
			term.shown.Write(buf[:n])
			term.mu.Unlock()
		}
	}()
	return term
}

func (term *terminal) text() string {
	term.mu.Lock()
	defer term.mu.Unlock()
	return term.shown.String()
}

// asked waits for the nth question.
func (term *terminal) asked(t *testing.T, n int) {
	t.Helper()
	require.Eventually(t, func() bool { return strings.Count(term.text(), permission.Question) == n },
		10*time.Second, 10*time.Millisecond, "question %d not shown", n)
}

func (term *terminal) answer(t *testing.T, line string) {
	t.Helper()
	_, err := term.master.WriteString(line + "\n")
	require.NoError(t, err)
}

// connect --permission ask in a terminal asks there before each action, runs
// it only after a yes, and stops asking after "a".
func TestAskInTerminal(t *testing.T) {
	cloud := fakesand.New(t)
	c := newCLI(t, cloud)
	out, code := c.run(t, "login", "--no-browser")
	require.Equal(t, 0, code, out)

	root, term := t.TempDir(), newTerminal(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd, _ := c.command(ctx, "connect", "--permission", "ask", "--root", root)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = term.slave, term.slave, term.slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	require.NoError(t, cmd.Start())
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			<-exited
		}
	})
	cloud.WaitWatching(10 * time.Second)

	touch := func(name string) {
		cloud.Enqueue(fakesand.Exec(name, fmt.Sprintf(`{"id":1,"shellStreamArgs":{"command":"touch %s"}}`, name)))
	}
	ended := func(name string) {
		cloud.Wait(10*time.Second, func(frames []*aiserverv1.GrokBotUserComputerResponseFrame) bool {
			for _, f := range frames {
				if f.RequestId == name && fakesand.Control(f) != nil {
					return true
				}
			}
			return false
		})
	}
	ran := func(name string) bool {
		_, err := os.Stat(filepath.Join(root, name))
		return err == nil
	}
	for i, tc := range []struct {
		name, answer string
		runs         bool
	}{{"yes", "y", true}, {"no", "n", false}, {"empty", "", false}, {"all", "a", true}} {
		touch(tc.name)
		term.asked(t, i+1)
		assert.Contains(t, term.text(), "touch "+tc.name)
		assert.False(t, ran(tc.name), "%s ran before the answer", tc.name)
		term.answer(t, tc.answer)
		ended(tc.name)
		assert.Equal(t, tc.runs, ran(tc.name), tc.name)
	}
	touch("later")
	ended("later")
	assert.True(t, ran("later"))
	assert.Equal(t, 4, strings.Count(term.text(), permission.Question), "asked after \"a\"")

	term.answer(t, "\x03") // Ctrl-C
	select {
	case err := <-exited:
		require.NoError(t, err, term.text())
	case <-time.After(10 * time.Second):
		t.Fatal("no exit after Ctrl-C:\n" + term.text())
	}
}
