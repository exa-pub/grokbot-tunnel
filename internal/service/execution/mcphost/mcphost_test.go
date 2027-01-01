package mcphost

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/pkg/frames"
	"github.com/exa-pub/grokbot-tunnel/tests/e2e/mcpfixture"
)

// The test binary is the stdio server too.
func TestMain(m *testing.M) {
	mcpfixture.Main()
	os.Exit(m.Run())
}

func newHost(t *testing.T) *Host {
	t.Helper()
	h := New(Options{Dir: t.TempDir(), Version: "test"})
	h.backoff = time.Hour // servers start again only when they are needed
	t.Cleanup(h.Close)
	return h
}

func stdio(t *testing.T, name, mode string, env ...string) entity.Connector {
	t.Helper()
	exe, err := os.Executable()
	require.NoError(t, err)
	c := entity.Connector{Name: name, Transport: entity.TransportStdio, Command: exe, Env: map[string]string{mcpfixture.Env: mode}}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		c.Env[k] = v
	}
	return c
}

// answer is any result of Do as Grok Bot decodes it.
type answer struct {
	Kind    string         `json:"kind"`
	Error   string         `json:"error"`
	Servers []listedServer `json:"servers"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		Data string `json:"dataBase64"`
		MIME string `json:"mimeType"`
	} `json:"content"`
	IsError    bool   `json:"isError"`
	Structured any    `json:"structuredContent"`
	Text       string `json:"text"`
	MIME       string `json:"mimeType"`
}

func (a answer) text() string {
	if len(a.Content) != 1 {
		return fmt.Sprintf("%+v", a)
	}
	return a.Content[0].Text
}

func do(t *testing.T, h *Host, op frames.DesktopMcpOp) answer {
	t.Helper()
	b, err := json.Marshal(h.Do(t.Context(), op))
	require.NoError(t, err)
	var a answer
	require.NoError(t, json.Unmarshal(b, &a))
	return a
}

func call(t *testing.T, h *Host, server, tool, text string) answer {
	t.Helper()
	args, err := json.Marshal(map[string]string{"text": text})
	require.NoError(t, err)
	return do(t, h, frames.DesktopMcpOp{Kind: frames.McpCallTool, Server: "user-" + server, Tool: tool, Args: args})
}

func list(t *testing.T, h *Host, servers ...string) []listedServer {
	t.Helper()
	a := do(t, h, frames.DesktopMcpOp{Kind: frames.McpLoadAndList, Servers: servers})
	require.Equal(t, "listed", a.Kind)
	return a.Servers
}

func toolNames(s listedServer) []string {
	out := make([]string, 0, len(s.Tools))
	for _, tool := range s.Tools {
		out = append(out, tool.Name)
	}
	return out
}

func gone(pid int) func() bool {
	return func() bool {
		// A zombie waiting for init counts as gone.
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		return err != nil || strings.Contains(string(b), ") Z ")
	}
}

// Every transport lists tools, runs them and reads resources.
func TestTransports(t *testing.T) {
	t.Parallel()
	serve := func(*http.Request) *mcp.Server { return mcpfixture.New() }
	for transport, handler := range map[string]http.Handler{
		entity.TransportStdio: nil,
		entity.TransportHTTP:  mcp.NewStreamableHTTPHandler(serve, nil),
		entity.TransportSSE:   mcp.NewSSEHandler(serve, nil),
	} {
		t.Run(transport, func(t *testing.T) {
			t.Parallel()
			h, spec := newHost(t), stdio(t, "a", "serve")
			if handler != nil {
				web := httptest.NewServer(authorized(t, handler))
				t.Cleanup(web.CloseClientConnections)
				spec = entity.Connector{
					Name: "a", Transport: transport, URL: web.URL, Headers: map[string]string{"Authorization": "Bearer key"},
				}
			}
			h.Apply([]entity.Connector{spec})
			got := list(t, h, "user-a")[0]
			require.Equal(t, entity.ConnectorConnected, got.Status, got.Detail)
			assert.Equal(t, "user-a", got.ID)
			assert.Subset(t, toolNames(got), []string{"echo", "fail", "image"})
			for _, tool := range got.Tools {
				if tool.Name == "echo" {
					assert.Equal(t, "The tool echo", tool.Description)
					assert.Contains(t, tool.InputSchema, `"text"`)
					assert.True(t, *tool.ReadOnly)
				}
			}
			assert.Equal(t, "echo: hi", call(t, h, "a", "echo", "hi").text())

			pid := call(t, h, "a", "pid", "").text()
			failed := call(t, h, "a", "fail", "")
			assert.Equal(t, "tool_success", failed.Kind, "the agent sees the tool's own error")
			assert.True(t, failed.IsError)
			assert.Equal(t, "the tool failed", failed.text())

			image := call(t, h, "a", "image", "").Content[0]
			assert.Equal(t, []string{"image", "cG5n", "image/png"}, []string{image.Type, image.Data, image.MIME})

			note := do(t, h, frames.DesktopMcpOp{Kind: frames.McpReadResource, Server: "user-a", URI: "memo://note"})
			assert.Equal(t, []string{"resource_success", "a note\n[3 bytes of binary data]", "text/plain"}, []string{note.Kind, note.Text, note.MIME})
			missing := do(t, h, frames.DesktopMcpOp{Kind: frames.McpReadResource, Server: "user-a", URI: "memo://none"})
			assert.Equal(t, "resource_error", missing.Kind)

			unknown := call(t, h, "a", "nope", "")
			assert.Equal(t, "tool_error", unknown.Kind)
			assert.Contains(t, unknown.Error, "nope")
			assert.Equal(t, pid, call(t, h, "a", "pid", "").text(), "an error the server answered with restarted it")
		})
	}
}

func authorized(t *testing.T, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer key" {
			t.Error("request without the configured header")
		}
		next.ServeHTTP(w, r)
	})
}

// Only configured servers answer; a bad one does not hide the good one.
func TestUnknownServer(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.Apply([]entity.Connector{stdio(t, "a", "serve")})
	got := list(t, h, "user-b", "user-a")
	assert.Equal(t, `Desktop MCP server "b" is not configured.`, got[0].Detail)
	assert.Equal(t, entity.ConnectorError, got[0].Status)
	assert.Equal(t, entity.ConnectorConnected, got[1].Status)
	a := call(t, h, "b", "echo", "")
	assert.Equal(t, []string{"tool_error", `Desktop MCP server "b" is not configured.`}, []string{a.Kind, a.Error})
	assert.Equal(t, "error", do(t, h, frames.DesktopMcpOp{Kind: "other"}).Kind)
}

// Apply restarts what changed and leaves the rest running.
func TestApplyRestartsOnlyChanged(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	pid := func(name string) int {
		n, err := strconv.Atoi(call(t, h, name, "pid", "").text())
		require.NoError(t, err)
		return n
	}
	h.Apply([]entity.Connector{stdio(t, "same", "serve"), stdio(t, "changed", "serve"), stdio(t, "removed", "serve")})
	same, changed, removed := pid("same"), pid("changed"), pid("removed")
	h.Apply([]entity.Connector{stdio(t, "same", "serve"), stdio(t, "changed", "serve", "X=new"), stdio(t, "added", "serve")})
	// The old processes are gone when Apply returns: they may hold a port.
	assert.True(t, gone(changed)())
	assert.True(t, gone(removed)())
	assert.Equal(t, same, pid("same"))
	assert.NotEqual(t, changed, pid("changed"))
	assert.Equal(t, "new", call(t, h, "changed", "env", "X").text())
	assert.Equal(t, "echo: x", call(t, h, "added", "echo", "x").text())
	assert.Contains(t, call(t, h, "removed", "pid", "").Error, "not configured")
	h.Close()
	assert.True(t, gone(same)())
	h.Apply([]entity.Connector{stdio(t, "late", "serve")})
	assert.Empty(t, h.States(), "a closed host starts nothing")
}

// A server that dies is started again for the next request, without waiting
// for the restart delay.
func TestCrash(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.Apply([]entity.Connector{stdio(t, "a", "serve")})
	pid := call(t, h, "a", "pid", "").text()
	assert.Equal(t, "tool_error", call(t, h, "a", "crash", "").Kind)
	again := call(t, h, "a", "pid", "").text()
	assert.NotEqual(t, pid, again)
	assert.Regexp(t, `^\d+$`, again)
}

// A server that dies is also started again by itself.
func TestRestartByItself(t *testing.T) {
	t.Parallel()
	var h *Host
	states := make(chan string, 100)
	h = New(Options{Dir: t.TempDir(), OnChange: func() { states <- h.States()[0].Status }})
	h.backoff = time.Millisecond
	t.Cleanup(h.Close)
	h.Apply([]entity.Connector{stdio(t, "a", "serve")})
	call(t, h, "a", "crash", "")
	var last string
	for _, want := range []string{entity.ConnectorConnected, entity.ConnectorError, entity.ConnectorLoading, entity.ConnectorConnected} {
		for deadline := time.After(10 * time.Second); last != want; {
			select {
			case last = <-states:
			case <-deadline:
				t.Fatalf("still %s, want %s", last, want)
			}
		}
	}
}

// A server that cannot start is reported with its last output, without its
// secrets.
func TestFailedStart(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.Apply([]entity.Connector{
		stdio(t, "a", "fail", "FIXTURE_TOKEN=hunter2-hunter2"),
		{Name: "missing", Transport: entity.TransportStdio, Command: "/no/such/command"},
	})
	got := list(t, h, "user-a", "user-missing")
	assert.Equal(t, entity.ConnectorError, got[0].Status)
	assert.Contains(t, got[0].Detail, "fixture: cannot start with "+hidden)
	assert.NotContains(t, got[0].Detail, "hunter2")
	assert.Contains(t, got[1].Detail, "/no/such/command")
	assert.Equal(t, entity.ConnectorError, h.States()[0].Status)
}

// A server that is slow to start does not hold up the turn, and it does not
// keep the host from closing.
func TestSlowStart(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.loadWait, h.terminateAfter = 20*time.Millisecond, 50*time.Millisecond
	h.Apply([]entity.Connector{stdio(t, "a", "hang")})
	assert.Equal(t, entity.ConnectorLoading, list(t, h, "user-a")[0].Status)
	assert.Contains(t, call(t, h, "a", "echo", "").Error, "still starting")
	h.loadWait = time.Hour
	start := time.Now()
	cached := do(t, h, frames.DesktopMcpOp{Kind: frames.McpLoadAndList, Servers: []string{"user-a"}, CachedOnly: true})
	assert.Equal(t, entity.ConnectorLoading, cached.Servers[0].Status)
	h.Close()
	assert.Less(t, time.Since(start), 10*time.Second)
}

// Close also ends what the server started, e.g. the node behind npx.
func TestCloseKillsProcessGroup(t *testing.T) {
	t.Parallel()
	h, file := newHost(t), filepath.Join(t.TempDir(), "pid")
	h.Apply([]entity.Connector{stdio(t, "a", "child", "FIXTURE_CHILD="+file)})
	require.Equal(t, entity.ConnectorConnected, list(t, h, "user-a")[0].Status)
	b, err := os.ReadFile(file)
	require.NoError(t, err)
	child, err := strconv.Atoi(string(b))
	require.NoError(t, err)
	t.Cleanup(func() { _ = syscall.Kill(child, syscall.SIGKILL) }) //nolint:errcheck // gone if the test passes
	require.False(t, gone(child)())
	h.Close()
	assert.Eventually(t, gone(child), 2*time.Second, 5*time.Millisecond)
}

// A canceled call returns at once and leaves the server usable.
func TestCancel(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.Apply([]entity.Connector{stdio(t, "a", "serve")})
	pid := call(t, h, "a", "pid", "").text()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	start := time.Now()
	h.Do(ctx, frames.DesktopMcpOp{Kind: frames.McpCallTool, Server: "user-a", Tool: "block", Args: json.RawMessage(`{}`)})
	assert.Less(t, time.Since(start), 10*time.Second)
	assert.Equal(t, pid, call(t, h, "a", "pid", "").text())
}

func TestAnswers(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.Apply([]entity.Connector{stdio(t, "a", "serve", "FIXTURE_TOKEN=hunter2-hunter2")})
	assert.Equal(t, hidden, call(t, h, "a", "env", "FIXTURE_TOKEN").text())
	structured := call(t, h, "a", "structured", "FIXTURE_TOKEN")
	assert.Equal(t, map[string]any{"values": []any{"plain", hidden}}, structured.Structured)
	assert.NotContains(t, structured.text(), "hunter2")
	token := do(t, h, frames.DesktopMcpOp{Kind: frames.McpReadResource, Server: "user-a", URI: "memo://token"})
	assert.Equal(t, "token="+hidden, token.Text)
	huge := call(t, h, "a", "huge", "")
	assert.Equal(t, "tool_error", huge.Kind)
	assert.Contains(t, huge.Error, "too large")
	// A server may change its tools at any time.
	assert.NotContains(t, toolNames(list(t, h, "user-a")[0]), "grown")
	call(t, h, "a", "grow", "")
	got := list(t, h, "user-a")[0]
	assert.Contains(t, toolNames(got), "grown")
	assert.Equal(t, len(got.Tools), h.States()[0].Tools)
}

// An HTTP server that was restarted has forgotten the session; the next turn
// lists its tools all the same.
func TestHTTPServerRestarted(t *testing.T) {
	t.Parallel()
	var handler atomic.Pointer[mcp.StreamableHTTPHandler]
	restart := func() {
		handler.Store(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return mcpfixture.New() }, nil))
	}
	restart()
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.Load().ServeHTTP(w, r) }))
	t.Cleanup(web.Close)
	h := newHost(t)
	h.Apply([]entity.Connector{{Name: "a", Transport: entity.TransportHTTP, URL: web.URL}})
	require.Equal(t, entity.ConnectorConnected, list(t, h, "user-a")[0].Status)
	restart()
	got := list(t, h, "user-a")[0]
	assert.Equal(t, entity.ConnectorConnected, got.Status, got.Detail)
	assert.Equal(t, "echo: x", call(t, h, "a", "echo", "x").text())
}

// The headers, which hold secrets, never leave this computer.
func TestRedirectElsewhere(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var hosts []string
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts = append(hosts, r.Host)
		mu.Unlock()
		// Another name of this server that is not one of this computer's.
		http.Redirect(w, r, "http://127.0.0.2:"+r.Host[strings.LastIndex(r.Host, ":")+1:], http.StatusTemporaryRedirect)
	}))
	t.Cleanup(web.Close)
	h := newHost(t)
	h.Apply([]entity.Connector{{Name: "a", Transport: entity.TransportHTTP, URL: web.URL, Headers: map[string]string{"X-Key": "secret-key"}}})
	got := list(t, h, "user-a")[0]
	assert.Equal(t, entity.ConnectorError, got.Status)
	assert.Contains(t, got.Detail, "redirects to another computer")
	mu.Lock()
	defer mu.Unlock()
	for _, host := range hosts {
		assert.True(t, strings.HasPrefix(host, "127.0.0.1:"), host)
	}
}

// Tools beyond Grok Bot's limits are left out; one bad tool must not cost
// the others.
func TestToolLimits(t *testing.T) {
	t.Parallel()
	s := mcp.NewServer(&mcp.Implementation{Name: "many", Version: "1"}, nil)
	add := func(name, description string, schema any) {
		s.AddTool(&mcp.Tool{Name: name, Description: description, InputSchema: schema},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{}, nil
			})
	}
	object := map[string]any{"type": "object"}
	add("a-long-schema", "", map[string]any{"type": "object", "description": strings.Repeat("x", maxSchema)})
	add("b-long-description", strings.Repeat("ж", maxDescription), object)
	for i := range maxTools + 10 {
		add(fmt.Sprintf("tool-%03d", i), "", object)
	}
	web := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil))
	t.Cleanup(web.Close)
	h := newHost(t)
	h.Apply([]entity.Connector{{Name: "a", Transport: entity.TransportHTTP, URL: web.URL}})
	got := list(t, h, "user-a")[0]
	require.Len(t, got.Tools, maxTools, got.Detail)
	assert.Equal(t, "b-long-description", got.Tools[0].Name)
	assert.LessOrEqual(t, len(got.Tools[0].Description), maxDescription)
	assert.NotContains(t, got.Tools[0].Description, "\ufffd")
}

// Neither the path nor the query of a server's URL, which can hold a token,
// is in an error.
func TestURLNotInErrors(t *testing.T) {
	t.Parallel()
	web := httptest.NewServer(http.NotFoundHandler())
	link := web.URL
	web.Close() // nothing listens there now
	for _, transport := range []string{entity.TransportHTTP, entity.TransportSSE} {
		h := newHost(t)
		h.Apply([]entity.Connector{{Name: "a", Transport: transport, URL: link + "/s3cret-path/mcp?key=hunter2"}})
		for _, text := range []string{list(t, h, "user-a")[0].Detail, call(t, h, "a", "echo", "").Error, h.States()[0].Detail} {
			assert.Contains(t, text, "connection refused")
			assert.NotContains(t, text, "s3cret-path")
			assert.NotContains(t, text, "hunter2")
		}
	}
}

// A secret at the cut of the output is hidden as a whole.
func TestTailHidesSecrets(t *testing.T) {
	t.Parallel()
	const secret = "0123456789abcdefghijklmnopqrstuvwxyz"
	for after := range maxTail + 2*len(secret) {
		var out tail
		out.hide([]string{secret, "short-secret"})
		text := strings.Repeat("-", 1000) + secret + strings.Repeat("+", after)
		for part := range slices.Chunk([]byte(text), 7) {
			_, err := out.Write(part)
			require.NoError(t, err)
		}
		got := out.String()
		require.NotContains(t, got, "z", after)
		require.LessOrEqual(t, strings.Count(got, "+"), maxTail)
		require.GreaterOrEqual(t, strings.Count(got, "+"), min(after, maxTail))
	}
	var out tail
	out.hide([]string{secret})
	fmt.Fprintf(&out, "key %s refused\n", secret)
	assert.Equal(t, "key [hidden] refused", out.String())
}

// A server that lacks a saved secret is known but never started.
func TestProblem(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	spec := stdio(t, "a", "serve")
	spec.Problem = "the saved value of KEY is missing"
	h.Apply([]entity.Connector{spec})
	got := list(t, h, "user-a")[0]
	assert.Equal(t, []string{entity.ConnectorError, spec.Problem}, []string{h.States()[0].Status, h.States()[0].Detail})
	assert.Equal(t, entity.ConnectorError, got.Status)
	assert.Contains(t, got.Detail, spec.Problem)
	assert.Contains(t, call(t, h, "a", "echo", "hi").Error, spec.Problem)
	spec.Problem = ""
	h.Apply([]entity.Connector{spec})
	assert.Equal(t, "echo: hi", call(t, h, "a", "echo", "hi").text())
}

// With a budget a slow server does not hold up the answer: it is loading or,
// if that is asked for, connected with the tools known from before. Its
// listing goes on meanwhile.
func TestSoftBudget(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	fixture := mcpfixture.New()
	slow := make(chan chan struct{}, 1) // holds what a slow listing waits for
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return fixture }, nil)
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err == nil && strings.Contains(string(body), `"tools/list"`) {
			select {
			case release := <-slow:
				<-release
			default:
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(web.CloseClientConnections)
	h.Apply([]entity.Connector{{Name: "a", Transport: entity.TransportHTTP, URL: web.URL}, stdio(t, "b", "hang")})
	op := frames.DesktopMcpOp{Kind: frames.McpLoadAndList, Servers: []string{"user-a", "user-none"}, SoftBudgetMs: 60000}
	got := do(t, h, op).Servers
	require.Equal(t, entity.ConnectorConnected, got[0].Status, got[0].Detail)
	known := len(got[0].Tools)
	assert.Equal(t, `Desktop MCP server "none" is not configured.`, got[1].Detail)

	require.Equal(t, "grown", call(t, h, "a", "grow", "").text())
	release := make(chan struct{})
	slow <- release
	op.Servers, op.SoftBudgetMs = []string{"user-a", "user-b"}, 30
	for _, s := range do(t, h, op).Servers {
		assert.Equal(t, listedServer{ID: s.ID, Status: entity.ConnectorLoading, Tools: []listedTool{}}, s)
	}
	op.CachedFallback = true
	got = do(t, h, op).Servers // joins the listing under way
	assert.Equal(t, entity.ConnectorConnected, got[0].Status)
	assert.Len(t, got[0].Tools, known)
	assert.Equal(t, entity.ConnectorLoading, got[1].Status, "never listed")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	b, err := json.Marshal(h.Do(ctx, op))
	require.NoError(t, err)
	assert.Contains(t, string(b), `"status":"error","statusDetail":"Cancelled while listing desktop MCP server."`) //nolint:misspell // the desktop's text

	close(release)
	op.Servers, op.SoftBudgetMs = op.Servers[:1], 60000
	assert.Len(t, do(t, h, op).Servers[0].Tools, known+1)
}

// A start that outlasts loadWait does not end the wait for a budget, and what
// was known before the server restarted is the answer after it.
func TestSoftBudgetRestart(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	flag := filepath.Join(t.TempDir(), "hang")
	h.Apply([]entity.Connector{stdio(t, "a", "hang-if", "FIXTURE_HANG="+flag)})
	known := list(t, h, "user-a")[0]
	require.Equal(t, entity.ConnectorConnected, known.Status, known.Detail)
	require.NoError(t, os.WriteFile(flag, nil, 0o600))
	call(t, h, "a", "crash", "")
	require.Eventually(t, func() bool { return h.States()[0].Status != entity.ConnectorConnected }, 10*time.Second, time.Millisecond)

	h.loadWait = 20 * time.Millisecond
	op := frames.DesktopMcpOp{Kind: frames.McpLoadAndList, Servers: []string{"user-a"}, SoftBudgetMs: 200, CachedFallback: true}
	start := time.Now()
	assert.Equal(t, known, do(t, h, op).Servers[0])
	assert.GreaterOrEqual(t, time.Since(start), 200*time.Millisecond, "the budget, not loadWait, ends the wait")
	op.CachedFallback = false
	assert.Equal(t, listedServer{ID: "user-a", Status: entity.ConnectorLoading, Tools: []listedTool{}}, do(t, h, op).Servers[0])
}

// Removing a server cancels its listing in the desktop's words.
func TestSoftBudgetServerRemoved(t *testing.T) {
	t.Parallel()
	h := newHost(t)
	h.terminateAfter = 50 * time.Millisecond
	h.Apply([]entity.Connector{stdio(t, "a", "hang")})
	s := h.server("user-a")
	r := s.refreshInBackground()
	h.Apply(nil)
	<-r.done
	assert.ErrorIs(t, r.err, errCancelled)
}
