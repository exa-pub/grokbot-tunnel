//go:build e2e

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	"github.com/exa-pub/grokbot-tunnel/tests/e2e/fakesand"
	"github.com/exa-pub/grokbot-tunnel/tests/e2e/mcpfixture"
)

// The commands and a running connect are separate processes that meet in the
// files of ~/.grok/bot-tunnel: a server added while connect runs answers Grok
// Bot, list and status show it, and SIGTERM ends it with connect.
func TestMcp(t *testing.T) {
	t.Parallel()
	cloud := fakesand.New(t)
	c := newCLI(t, cloud)
	ok := func(args ...string) string {
		t.Helper()
		out, code := c.run(t, args...)
		require.Equal(t, 0, code, out)
		return out
	}
	assert.Contains(t, ok("status"), "not logged in")
	_, err := os.Stat(filepath.Join(c.home, ".grok", "bot-tunnel", "machine.json"))
	require.ErrorIs(t, err, os.ErrNotExist, "status made this a registered computer")
	ok("login", "--no-browser")

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	root := t.TempDir()
	cmd, log := c.command(ctx, "connect", "--permission", "always", "--root", root)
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

	exe, err := os.Executable()
	require.NoError(t, err)
	out := ok("mcp", "add", "fixture", "-e", mcpfixture.Env+"=serve", "--", exe)
	assert.Contains(t, out, `Added MCP server "fixture"`)
	assert.NotContains(t, out, "Note")
	require.Eventually(t, func() bool { return strings.Contains(ok("mcp", "list"), "connected, ") }, 10*time.Second, 50*time.Millisecond)
	status := ok("status")
	assert.Contains(t, status, fakesand.Email)
	assert.Regexp(t, `Tunnel: +connected since .* \(pid `+strconv.Itoa(cmd.Process.Pid)+`\)`, status)
	assert.Contains(t, status, root)

	cloud.Enqueue(fakesand.McpOp("pid", `{"kind":"call_tool","serverIdentifier":"user-fixture",`+
		`"server":{"transport":"http","url":"http://localhost:1/x"},"toolName":"pid","args":{}}`))
	var result string
	cloud.Wait(10*time.Second, func(frames []*aiserverv1.GrokBotUserComputerResponseFrame) bool {
		for _, f := range frames {
			if f.GetRequestId() == "pid" && f.GetDesktopMcpResult() != nil {
				result = f.GetDesktopMcpResult().GetResultJson()
			}
		}
		return result != ""
	})
	_, digits, found := strings.Cut(result, `"text":"`)
	require.True(t, found, result)
	pid, err := strconv.Atoi(digits[:strings.IndexByte(digits, '"')])
	require.NoError(t, err, result)
	require.NoError(t, syscall.Kill(pid, 0), "the server runs")

	require.NoError(t, cmd.Process.Signal(syscall.SIGTERM))
	select {
	case err := <-exited:
		require.NoError(t, err, log.String())
	case <-time.After(10 * time.Second):
		t.Fatalf("no exit after SIGTERM:\n%s", log.String())
	}
	require.ErrorIs(t, syscall.Kill(pid, 0), syscall.ESRCH, "the server outlived connect")
	assert.Contains(t, ok("mcp", "list"), "the tunnel is stopped")
	assert.Contains(t, ok("status"), "not running")
	assert.Contains(t, cloud.Connectors(), "fixture")
	ok("mcp", "remove", "fixture")
	assert.Empty(t, cloud.Connectors())
}
