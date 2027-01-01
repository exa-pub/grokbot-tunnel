// Package mcphost runs the user's local MCP servers and answers Grok Bot's
// operations on them, like the desktop's desktop MCP host (anchor: "Desktop
// MCP host is not available on this computer."). It runs the servers of the
// tunnel's own configuration only; what an operation says about a server's
// command or URL is ignored.
//
// Servers start when they are configured and are started again when they end.
package mcphost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/pkg/frames"
)

const (
	// callTimeout bounds a request to a server, like the desktop's.
	callTimeout = 60 * time.Second
	// startupTimeout bounds one start. A first npx or uvx downloads the server.
	startupTimeout = 120 * time.Second
	// loadWait is how long an operation waits for a server that is starting
	// before it is answered that the server is loading.
	loadWait = 30 * time.Second
	// maxResult bounds a result: a submit carries at most 8 MiB.
	maxResult = 7 << 20

	// Limits of a listed server's tools, which Grok Bot checks.
	maxTools       = 256
	maxToolName    = 255
	maxDescription = 32768
	maxSchema      = 262144
	maxDetail      = 1000
)

// Options configure New.
type Options struct {
	Dir     string // working directory of the servers
	Version string // of the tunnel, reported to the servers
	// OnChange, if set, is called after a server's state changed.
	OnChange func()
}

// Host runs the configured servers.
type Host struct {
	opts           Options
	loadWait       time.Duration
	backoff        time.Duration // before the first restart
	terminateAfter time.Duration

	apply   sync.Mutex // held by Apply and Close
	mu      sync.Mutex // guards servers
	servers map[string]*server
	closed  bool
}

// New returns a Host without servers.
func New(opts Options) *Host {
	return &Host{
		opts: opts, loadWait: loadWait, backoff: time.Second, terminateAfter: terminateAfter,
		servers: map[string]*server{},
	}
}

// Apply makes list the configured servers: new ones start, removed ones stop
// and changed ones restart. The others go on undisturbed.
func (h *Host) Apply(list []entity.Connector) {
	h.apply.Lock()
	defer h.apply.Unlock()
	if h.closed {
		return
	}
	next := map[string]*server{}
	var stopped []*server
	h.mu.Lock()
	for _, spec := range list {
		if s := h.servers[spec.Name]; s != nil && reflect.DeepEqual(s.spec, spec) {
			next[spec.Name] = s
			continue
		}
		next[spec.Name] = newServer(h, spec)
	}
	for name, s := range h.servers {
		if next[name] != s {
			stopped = append(stopped, s)
		}
	}
	old := h.servers
	h.servers = next
	h.mu.Unlock()
	// A changed server starts once the old one is gone, which may hold a
	// port or a lock file.
	closeAll(stopped)
	for name, s := range next {
		if old[name] != s {
			s.start()
		}
	}
	h.changed()
}

// Close stops the servers.
func (h *Host) Close() {
	h.apply.Lock()
	defer h.apply.Unlock()
	h.closed = true
	h.mu.Lock()
	all := make([]*server, 0, len(h.servers))
	for _, s := range h.servers {
		all = append(all, s)
	}
	h.servers = map[string]*server{}
	h.mu.Unlock()
	closeAll(all)
}

// States returns the servers' states by name.
func (h *Host) States() []entity.ConnectorState {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]entity.ConnectorState, 0, len(h.servers))
	for _, s := range h.servers {
		out = append(out, s.current())
	}
	slices.SortFunc(out, func(a, b entity.ConnectorState) int { return strings.Compare(a.Name, b.Name) })
	return out
}

// Do answers op with a value to encode as the result's JSON.
func (h *Host) Do(ctx context.Context, op frames.DesktopMcpOp) any {
	switch op.Kind {
	case frames.McpLoadAndList:
		return h.list(ctx, op)
	case frames.McpCallTool:
		result, err := h.call(ctx, op)
		if err != nil {
			return failure{"tool_error", err.Error()}
		}
		return result
	case frames.McpReadResource:
		result, err := h.read(ctx, op)
		if err != nil {
			return failure{"resource_error", err.Error()}
		}
		return result
	}
	return failure{"error", "Unknown desktop MCP operation."}
}

func (h *Host) changed() {
	if h.opts.OnChange != nil {
		h.opts.OnChange()
	}
}

// server returns the server an operation names.
func (h *Host) server(id string) *server {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.servers[entity.ConnectorName(id)]
}

func closeAll(servers []*server) {
	var wg sync.WaitGroup
	for _, s := range servers {
		wg.Go(s.close)
	}
	wg.Wait()
}

// failure is the result of an operation that failed.
type failure struct {
	Kind  string `json:"kind"`
	Error string `json:"error"`
}

type listed struct {
	Kind    string         `json:"kind"`
	Servers []listedServer `json:"servers"`
}

type listedServer struct {
	ID     string       `json:"serverIdentifier"`
	Status string       `json:"status"`
	Detail string       `json:"statusDetail,omitempty"`
	Tools  []listedTool `json:"tools"`
}

type listedTool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	InputSchema string `json:"inputSchemaJson,omitempty"`
	ReadOnly    *bool  `json:"readOnlyHint,omitempty"`
	Destructive *bool  `json:"destructiveHint,omitempty"`
	Idempotent  *bool  `json:"idempotentHint,omitempty"`
	OpenWorld   *bool  `json:"openWorldHint,omitempty"`
}

// list answers a load_and_list, asking the servers in parallel. One that
// fails does not hide the others, and with a budget, which all share, one
// that is slow does not hold up the answer.
func (h *Host) list(ctx context.Context, op frames.DesktopMcpOp) any {
	out := listed{Kind: "listed", Servers: make([]listedServer, len(op.Servers))}
	budget := ctx
	if op.SoftBudgetMs > 0 {
		var cancel context.CancelFunc
		budget, cancel = context.WithTimeout(ctx, time.Duration(op.SoftBudgetMs)*time.Millisecond)
		defer cancel()
	}
	var wg sync.WaitGroup
	for i, id := range op.Servers {
		wg.Go(func() {
			out.Servers[i] = h.listOne(ctx, budget, id, op)
		})
	}
	wg.Wait()
	return out
}

// listOne lists one server. budget ends with ctx or, if op has a budget, when
// that has passed.
func (h *Host) listOne(ctx, budget context.Context, id string, op frames.DesktopMcpOp) listedServer {
	out := listedServer{ID: id, Status: entity.ConnectorError, Tools: []listedTool{}}
	s := h.server(id)
	if s == nil {
		out.Detail = notConfigured(id).Error()
		return out
	}
	if !op.CachedOnly {
		var err error
		if op.SoftBudgetMs > 0 {
			r := s.refreshInBackground()
			select {
			case <-r.done:
				if err = r.err; errors.Is(err, errLoading) {
					return s.late(ctx, out, op.CachedFallback)
				}
			case <-budget.Done():
				return s.late(ctx, out, op.CachedFallback)
			}
		} else {
			err = s.refresh(ctx, h.loadWait)
		}
		if err != nil && !errors.Is(err, errLoading) {
			out.Detail = truncate(err.Error(), maxDetail)
			return out
		}
	}
	state, tools := s.listing()
	out.Status, out.Detail = state.Status, truncate(state.Detail, maxDetail)
	if state.Status == entity.ConnectorConnected {
		out.Tools = tools
	}
	return out
}

// late answers for a server that is still being listed when the budget has
// passed or the operation was canceled, in the desktop's words.
func (s *server) late(ctx context.Context, out listedServer, fallback bool) listedServer {
	if ctx.Err() != nil {
		out.Detail = errCancelled.Error()
		return out
	}
	out.Status = entity.ConnectorLoading
	if _, tools := s.listing(); fallback && tools != nil {
		out.Status, out.Tools = entity.ConnectorConnected, tools
	}
	return out
}

type toolSuccess struct {
	Kind       string `json:"kind"`
	Content    []any  `json:"content"`
	IsError    bool   `json:"isError,omitempty"`
	Structured any    `json:"structuredContent,omitempty"`
}

type textContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type imageContent struct {
	Type string `json:"type"`
	Data []byte `json:"dataBase64"`
	MIME string `json:"mimeType"`
}

func (h *Host) call(ctx context.Context, op frames.DesktopMcpOp) (any, error) {
	s := h.server(op.Server)
	if s == nil {
		return nil, notConfigured(op.Server)
	}
	var result *mcp.CallToolResult
	what := fmt.Sprintf("calling %q", op.Tool)
	err := s.request(ctx, h.loadWait, what, func(ctx context.Context, session *mcp.ClientSession) (err error) {
		result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: op.Tool, Arguments: op.Args})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toolSuccess{Kind: "tool_success", Content: []any{}, IsError: result.IsError, Structured: s.redactValue(result.StructuredContent)}
	for _, c := range result.Content {
		out.Content = append(out.Content, s.content(c))
	}
	return fits(out)
}

type resourceSuccess struct {
	Kind string `json:"kind"`
	Text string `json:"text"`
	MIME string `json:"mimeType,omitempty"`
}

func (h *Host) read(ctx context.Context, op frames.DesktopMcpOp) (any, error) {
	s := h.server(op.Server)
	if s == nil {
		return nil, notConfigured(op.Server)
	}
	var result *mcp.ReadResourceResult
	err := s.request(ctx, h.loadWait, "reading the resource", func(ctx context.Context, session *mcp.ClientSession) (err error) {
		result, err = session.ReadResource(ctx, &mcp.ReadResourceParams{URI: op.URI})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := resourceSuccess{Kind: "resource_success"}
	var parts []string
	for _, c := range result.Contents {
		if out.MIME == "" {
			out.MIME = c.MIMEType
		}
		if c.Blob != nil {
			parts = append(parts, fmt.Sprintf("[%d bytes of binary data]", len(c.Blob)))
			continue
		}
		parts = append(parts, s.redact(c.Text))
	}
	out.Text = strings.Join(parts, "\n")
	return fits(out)
}

// content converts an item of a tool's result. Grok Bot knows texts and
// images; the text of an embedded resource is a text too, and of anything
// else the agent sees the JSON.
func (s *server) content(c mcp.Content) any {
	switch v := c.(type) {
	case *mcp.TextContent:
		return textContent{"text", s.redact(v.Text)}
	case *mcp.ImageContent:
		return imageContent{"image", v.Data, v.MIMEType}
	case *mcp.EmbeddedResource:
		if v.Resource != nil && v.Resource.Blob == nil {
			return textContent{"text", s.redact(v.Resource.Text)}
		}
	case *mcp.AudioContent:
		return textContent{"text", fmt.Sprintf("[%d bytes of audio, %s]", len(v.Data), v.MIMEType)}
	}
	b, err := c.MarshalJSON()
	if err != nil {
		return textContent{"text", "[unsupported content]"}
	}
	return textContent{"text", s.redact(string(b))}
}

// fits refuses a result too large to send.
func fits(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(b) > maxResult {
		return nil, fmt.Errorf("the MCP server's answer is too large to send (%d MiB, at most %d)", len(b)>>20, maxResult>>20)
	}
	return v, nil
}

func notConfigured(id string) error {
	//nolint:revive,staticcheck // the desktop's text
	return fmt.Errorf("Desktop MCP server %q is not configured.", entity.ConnectorName(id))
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
