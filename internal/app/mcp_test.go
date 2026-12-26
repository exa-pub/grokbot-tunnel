package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/api/cli"
	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/login"
	"github.com/exa-pub/grokbot-tunnel/tests/e2e/fakesand"
	"github.com/exa-pub/grokbot-tunnel/tests/e2e/mcpfixture"
)

// The test binary is the stdio MCP server too.
func TestMain(m *testing.M) {
	mcpfixture.Main()
	os.Exit(m.Run())
}

func fixtureServer(t *testing.T, name string) cli.McpAddOptions {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	return cli.McpAddOptions{Server: entity.Connector{
		Name: name, Transport: entity.TransportStdio, Command: exe,
		Env: map[string]string{mcpfixture.Env: "serve", "FIXTURE_TOKEN": "hunter2-hunter2"},
	}}
}

// output runs a command and returns what it prints.
func output(t *testing.T, run func(out *bytes.Buffer) error) string {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, run(&out))
	return out.String()
}

func loggedIn(t *testing.T) *fakesand.Server {
	t.Helper()
	testStore(t)
	t.Setenv("NOTIFY_SOCKET", "")
	cloud := fakesand.New(t)
	cloud.Setenv(t)
	output(t, func(out *bytes.Buffer) error {
		return Login(context.Background(), cli.LoginOptions{Options: login.Options{NoBrowser: true}}, out)
	})
	return cloud
}

// mcpResult sends op and returns the JSON of its result.
func mcpResult(t *testing.T, cloud *fakesand.Server, id, op string) string {
	t.Helper()
	cloud.Enqueue(fakesand.McpOp(id, op))
	var result string
	cloud.Wait(10*time.Second, func(frames []*aiserverv1.GrokBotUserComputerResponseFrame) bool {
		for _, f := range frames {
			if f.GetRequestId() == id && f.GetDesktopMcpResult() != nil {
				result = f.GetDesktopMcpResult().GetResultJson()
			}
		}
		return result != ""
	})
	return result
}

// Servers are added and removed while the tunnel stays connected; Grok Bot
// gets their tools, and never their command or secrets.
func TestMcpHotReload(t *testing.T) {
	cloud := loggedIn(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	marker := filepath.Join(t.TempDir(), "marker")
	add := func(name string) string {
		return output(t, func(out *bytes.Buffer) error { return AddMcp(ctx, fixtureServer(t, name), out) })
	}
	assert.Contains(t, add("first"), "while the tunnel runs")
	done := make(chan error, 1)
	go func() { done <- Connect(ctx, cli.ConnectOptions{Root: t.TempDir(), Permission: "always"}) }()
	cloud.WaitWatching(5 * time.Second)
	assert.True(t, cloud.Hello().GetCapabilities().GetDesktopMcp())

	// What Grok Bot says about the server is ignored: a command it sends is
	// not run.
	call := func(id, name, tool, text string) string {
		return mcpResult(t, cloud, id, `{"kind":"call_tool","serverIdentifier":"user-`+name+`","server":{"command":"touch","args":["`+marker+
			`"]},"toolName":"`+tool+`","args":{"text":"`+text+`"}}`)
	}
	assert.Equal(t, `{"kind":"tool_success","content":[{"type":"text","text":"echo: hi"}]}`, call("1", "first", "echo", "hi")) //nolint:testifylint // exact text
	assert.Contains(t, call("2", "first", "env", "FIXTURE_TOKEN"), "[hidden]")
	assert.Contains(t, call("3", "second", "echo", "hi"), "is not configured")
	assert.NoFileExists(t, marker)

	assert.NotContains(t, add("second"), "while the tunnel runs")
	list := func() string { return output(t, func(out *bytes.Buffer) error { return ListMcp(out) }) }
	require.Eventually(t, func() bool { return strings.Count(list(), "connected, ") == 2 }, 5*time.Second, 10*time.Millisecond)
	assert.Contains(t, call("4", "second", "echo", "hi"), "echo: hi")

	require.NoError(t, RemoveMcp(ctx, cli.McpOptions{Name: "first"}, &bytes.Buffer{}))
	require.Eventually(t, func() bool {
		return strings.Contains(call(time.Now().String(), "first", "echo", "hi"), "is not configured")
	}, 5*time.Second, 50*time.Millisecond)
	assert.Contains(t, call("5", "second", "echo", "hi"), "echo: hi")
	assert.Len(t, cloud.Connectors(), 1)
	for name, config := range cloud.Connectors() {
		assert.Equal(t, "second", name)
		assert.NotContains(t, config, os.Args[0])
		assert.NotContains(t, config, "hunter2")
	}
	streams := 0
	for _, c := range cloud.Calls() {
		if c.RPC == fakesand.Watch {
			streams++
		}
	}
	assert.Equal(t, 1, streams, "the tunnel reconnected")

	cancel()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("connect did not stop")
	}
	assert.Contains(t, list(), "the tunnel is stopped")
}

// A refusal leaves nothing behind; a failure to reach Grok Bot keeps the
// server and says what happens next.
func TestMcpAddFailures(t *testing.T) {
	cloud := loggedIn(t)
	ctx := context.Background()
	cloud.SetConnector("taken", `{"url":"https://example.com"}`)
	require.ErrorContains(t, AddMcp(ctx, fixtureServer(t, "taken"), &bytes.Buffer{}), "name taken")
	list := func() string { return output(t, func(out *bytes.Buffer) error { return ListMcp(out) }) }
	assert.Contains(t, list(), "No MCP servers")

	cloud.Fail(fakesand.AddMcp, 1, connect.CodeUnavailable)
	out := output(t, func(out *bytes.Buffer) error { return AddMcp(ctx, fixtureServer(t, "a"), out) })
	assert.Contains(t, out, `Added MCP server "a"`)
	assert.Contains(t, out, "connect will repeat this")
	assert.Contains(t, list(), "a: ")
	assert.NotContains(t, cloud.Connectors(), "a")
}

func TestMcpGetHidesSecrets(t *testing.T) {
	loggedIn(t)
	require.NoError(t, AddMcp(context.Background(), fixtureServer(t, "a"), &bytes.Buffer{}))
	out := output(t, func(out *bytes.Buffer) error { return GetMcp("a", out) })
	assert.Contains(t, out, "FIXTURE_TOKEN=(hidden)")
	assert.Contains(t, out, os.Args[0])
	assert.NotContains(t, out, "hunter2")
	require.Error(t, GetMcp("b", &bytes.Buffer{}))
}

// A status of a process that is gone, or of another one, is not shown as the
// present one.
func TestStaleStatus(t *testing.T) {
	store := testStore(t)
	require.NoError(t, store.Save(statusDocument, entity.TunnelStatus{PID: 1, Connected: true, Root: "/old"}))
	out := output(t, func(out *bytes.Buffer) error { return Status(context.Background(), out) })
	assert.Regexp(t, `Tunnel: +not running`, out)
	assert.NotContains(t, out, "/old")
	assert.NoFileExists(t, filepath.Join(store.Dir, "machine.json"))

	release, err := claimConnect(store, "v1")
	require.NoError(t, err)
	defer release()
	out = output(t, func(out *bytes.Buffer) error { return Status(context.Background(), out) })
	assert.Contains(t, out, "does not report its status")
	assert.NotContains(t, out, "/old")
}

// Without --permission the tunnel runs with what is chosen in Grok Bot, at
// every start anew, and never changes it; a new computer starts with "ask",
// which refuses without a terminal. With it, the choice is overwritten.
func TestPermissionFromGrokBot(t *testing.T) {
	cloud := loggedIn(t)
	store, err := staterepo.Default()
	require.NoError(t, err)
	root := t.TempDir()
	// connected runs connect with args and returns what a command answers.
	connected := func(id string, args ...string) string {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- cli.Execute(ctx, append([]string{"connect", "--root", root}, args...), App{}) }()
		cloud.Enqueue(fakesand.Exec(id, `{"id":1,"shellStreamArgs":{"command":"printf ran"}}`))
		answer := ""
		cloud.Wait(10*time.Second, func(frames []*aiserverv1.GrokBotUserComputerResponseFrame) bool {
			closed := false
			for _, f := range frames {
				if f.GetRequestId() != id {
					continue
				}
				answer += fakesand.Client(f).GetShellStream().GetStdout().GetData() + fakesand.Control(f).GetThrow().GetError()
				closed = closed || fakesand.Control(f).GetStreamClose() != nil || fakesand.Control(f).GetThrow() != nil
			}
			return closed
		})
		status, running, err := runningTunnel(store)
		require.NoError(t, err)
		require.True(t, running)
		cancel()
		require.NoError(t, <-done)
		return string(status.Permission) + ": " + answer
	}
	assert.Contains(t, connected("new"), "ask: That action was not approved")
	cloud.ChoosePermission("always")
	assert.Contains(t, connected("always"), "always: ran")
	cloud.ChoosePermission("never")
	assert.Contains(t, connected("never"), "never: Local tools are turned off")
	cloud.ChoosePermission("always")
	cloud.Fail(fakesand.ListMachines, 1, connect.CodeUnavailable)
	assert.Contains(t, connected("unknown"), "ask: ", "the choice cannot be read")
	assert.Empty(t, cloud.Permissions(), "the choice was overwritten")
	assert.Contains(t, connected("flag", "--permission", "never"), "never: ")
	assert.Equal(t, []string{"never"}, cloud.Permissions())
}

// With a privacy mode without storage the computer is not registered, which
// the fake backend checks, but serves all the same.
func TestNoStorageIsNotRegistered(t *testing.T) {
	cloud := loggedIn(t)
	cloud.NoStorage = true
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Connect(ctx, cli.ConnectOptions{Root: t.TempDir(), Permission: "always"}) }()
	cloud.WaitWatching(5 * time.Second)
	cancel()
	require.NoError(t, <-done)
}
