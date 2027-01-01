package mcphost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
)

const (
	maxBackoff = time.Minute
	// stableAfter is how long a server must run for its end not to count as
	// another failed start.
	stableAfter = time.Minute
	hidden      = "[hidden]"
)

// errLoading is returned for a server that is still starting.
var errLoading = errors.New("the MCP server is still starting; try again in a moment")

// errCancelled ends a list that is no longer wanted.
//
//nolint:revive,staticcheck,misspell // the desktop's text
var errCancelled = errors.New("Cancelled while listing desktop MCP server.")

// server keeps one configured server connected.
type server struct {
	host    *Host
	spec    entity.Connector
	secrets []string

	ctx    context.Context // ends with close
	cancel context.CancelFunc
	wake   chan struct{} // asks for a start now instead of after the backoff
	done   chan struct{} // closed once run returned

	mu         sync.Mutex // guards the fields below
	state      entity.ConnectorState
	tools      []listedTool // as last listed, kept while the server restarts; nil before
	refreshing *refreshing  // the refresh under way in the background, if any
	session    *mcp.ClientSession
	attempts   int           // starts that ended, well or not
	changed    chan struct{} // closed and replaced when the fields above change
}

func newServer(h *Host, spec entity.Connector) *server {
	s := &server{
		host: h, spec: spec, secrets: spec.Secrets(),
		wake: make(chan struct{}, 1), done: make(chan struct{}), changed: make(chan struct{}),
		state: entity.ConnectorState{Name: spec.Name, Status: entity.ConnectorLoading},
	}
	if spec.Problem != "" {
		s.state.Status, s.state.Detail = entity.ConnectorError, spec.Problem
	}
	s.ctx, s.cancel = context.WithCancel(context.Background())
	return s
}

func (s *server) start() { go s.run() }

// close stops the server and waits until its processes are gone.
func (s *server) close() {
	s.cancel()
	<-s.done
}

// run connects to the server, waits until the connection ends and connects
// again, after a growing delay or when an operation needs the server.
func (s *server) run() {
	defer close(s.done)
	if s.spec.Problem != "" {
		log.Printf("MCP server %q: %s", s.spec.Name, s.spec.Problem)
		return // Apply replaces the server once it is mended
	}
	failures := 0
	for {
		started := time.Now()
		err := s.serve()
		if s.ctx.Err() != nil {
			return
		}
		if time.Since(started) > stableAfter {
			failures = 0
		}
		failures++
		log.Printf("MCP server %q: %v", s.spec.Name, err)
		delay := min(maxBackoff, s.host.backoff<<min(failures-1, 10))
		s.set(func() {
			s.session, s.attempts = nil, s.attempts+1
			s.state = entity.ConnectorState{Name: s.spec.Name, Status: entity.ConnectorError, Detail: err.Error()}
		})
		t := time.NewTimer(delay)
		select {
		case <-t.C:
		case <-s.wake:
			t.Stop()
		case <-s.ctx.Done():
			t.Stop()
			return
		}
		s.set(func() { s.state = entity.ConnectorState{Name: s.spec.Name, Status: entity.ConnectorLoading} })
	}
}

// serve runs one connection from its start to its end and returns why it
// ended.
func (s *server) serve() error {
	conn := s.transport()
	defer conn.kill()
	client := mcp.NewClient(
		&mcp.Implementation{Name: "grokbot-tunnel", Version: s.host.opts.Version},
		&mcp.ClientOptions{Capabilities: &mcp.ClientCapabilities{}},
	)
	session, tools, err := s.connect(client, conn)
	if err != nil {
		return s.explain("did not start", err, conn)
	}
	stop := context.AfterFunc(s.ctx, func() { session.Close() }) //nolint:errcheck // it is killed next
	defer stop()
	s.set(func() {
		s.session, s.tools, s.attempts = session, tools, s.attempts+1
		s.state = entity.ConnectorState{Name: s.spec.Name, Status: entity.ConnectorConnected, Tools: len(tools)}
	})
	log.Printf("MCP server %q: connected, %d tools", s.spec.Name, len(tools))
	err = session.Wait()
	return s.explain("ended", err, conn)
}

// connect opens a session and lists its tools within startupTimeout.
func (s *server) connect(client *mcp.Client, conn *connection) (*mcp.ClientSession, []listedTool, error) {
	ctx, cancel := context.WithTimeout(s.ctx, startupTimeout)
	defer cancel()
	session, err := client.Connect(ctx, conn, nil)
	if err != nil {
		return nil, nil, err
	}
	tools, err := listTools(ctx, session)
	if err != nil {
		session.Close() //nolint:errcheck // the first error matters
		return nil, nil, err
	}
	return session, tools, nil
}

// explain describes why the server failed, with what it wrote to stderr
// last. The user reads it in "mcp list", the agent in the server's status.
func (s *server) explain(what string, err error, conn *connection) error {
	text := "the server " + what
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		text += fmt.Sprintf(" within %v", startupTimeout)
	case err != nil:
		text += ": " + hidePaths(err)
	}
	if tail := conn.stderrTail(); tail != "" {
		text += "; its last output: " + tail
	}
	return errors.New(s.redact(text))
}

// set changes the state and tells who waits for it.
func (s *server) set(change func()) {
	s.mu.Lock()
	change()
	close(s.changed)
	s.changed = make(chan struct{})
	s.mu.Unlock()
	s.host.changed()
}

func (s *server) current() entity.ConnectorState {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *server) listing() (entity.ConnectorState, []listedTool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state, s.tools
}

// ready returns the session, waiting at most wait for a server that is
// starting. A server that failed is started once more at once.
func (s *server) ready(ctx context.Context, wait time.Duration) (*mcp.ClientSession, error) {
	if s.spec.Problem != "" {
		return nil, fmt.Errorf("MCP server %q: %s", s.spec.Name, s.spec.Problem)
	}
	timeout := time.NewTimer(wait)
	defer timeout.Stop()
	seen := -1 // attempts at the first look
	for {
		s.mu.Lock()
		session, state, attempts, changed := s.session, s.state, s.attempts, s.changed
		s.mu.Unlock()
		failed := state.Status == entity.ConnectorError
		switch {
		case session != nil:
			return session, nil
		case failed && seen >= 0 && attempts > seen:
			return nil, fmt.Errorf("MCP server %q: %s", s.spec.Name, state.Detail)
		case failed && seen < 0:
			s.startNow()
			seen = attempts
		case state.Status == entity.ConnectorLoading && seen < 0:
			seen = attempts
		}
		select {
		case <-changed:
		case <-timeout.C:
			return nil, errLoading
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-s.ctx.Done():
			return nil, notConfigured(s.spec.Name)
		}
	}
}

// startNow cuts the delay before the next start short.
func (s *server) startNow() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// request runs do with the session, within callTimeout. what names the
// request in the error of a timeout.
func (s *server) request(
	ctx context.Context, wait time.Duration, what string, do func(context.Context, *mcp.ClientSession) error,
) error {
	session, err := s.ready(ctx, wait)
	if err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	err = do(callCtx, session)
	switch {
	case err == nil:
		return nil
	case ctx.Err() != nil:
		return ctx.Err()
	case callCtx.Err() != nil:
		return fmt.Errorf("Timed out %s on MCP server %q.", what, s.spec.Name) //nolint:revive,staticcheck // the desktop's words
	}
	s.drop(session, err)
	return errors.New(s.redact(hidePaths(err)))
}

// drop ends the session after a request failed otherwise than by the
// server's answer, e.g. because an HTTP server was restarted and forgot it,
// so that the next request gets a new one.
func (s *server) drop(session *mcp.ClientSession, err error) {
	var answer *jsonrpc.Error
	if errors.As(err, &answer) {
		return
	}
	s.mu.Lock()
	if s.session == session {
		s.session = nil
	}
	s.mu.Unlock()
	go session.Close() //nolint:errcheck // serve notices the end
}

// refresh lists the server's tools anew, since a server may change them, and
// connects again once if the session turns out to be dead.
func (s *server) refresh(ctx context.Context, wait time.Duration) error {
	var err error
	for range 2 {
		var tools []listedTool
		err = s.request(ctx, wait, "listing tools", func(ctx context.Context, session *mcp.ClientSession) (err error) {
			tools, err = listTools(ctx, session)
			return err
		})
		if err == nil {
			s.mu.Lock()
			s.tools, s.state.Tools = tools, len(tools)
			s.mu.Unlock()
			return nil
		}
		if s.alive() || errors.Is(err, errLoading) || ctx.Err() != nil {
			return err
		}
	}
	return err
}

// refreshing is a refresh that goes on after the operations waiting for it.
type refreshing struct {
	done chan struct{} // closed once err is set
	err  error
}

// refreshInBackground starts a refresh that only closing the server ends, or
// returns the one under way. It waits for a start as long as that may take:
// how long an operation waits is up to its budget.
func (s *server) refreshInBackground() *refreshing {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refreshing != nil {
		return s.refreshing
	}
	r := &refreshing{done: make(chan struct{})}
	s.refreshing = r
	go func() {
		r.err = s.refresh(s.ctx, startupTimeout)
		if s.ctx.Err() != nil {
			r.err = errCancelled
		}
		s.mu.Lock()
		s.refreshing = nil
		s.mu.Unlock()
		close(r.done)
	}()
	return r
}

func (s *server) alive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.session != nil
}

// listTools returns the server's tools within the limits Grok Bot checks; a
// tool beyond them is left out rather than failing the whole list.
func listTools(ctx context.Context, session *mcp.ClientSession) ([]listedTool, error) {
	out := []listedTool{}
	if init := session.InitializeResult(); init != nil && init.Capabilities != nil && init.Capabilities.Tools == nil {
		return out, nil
	}
	for tool, err := range session.Tools(ctx, nil) {
		if err != nil {
			return nil, err
		}
		if len(out) == maxTools {
			log.Printf("MCP server has more than %d tools; the rest are not offered", maxTools)
			break
		}
		schema, err := json.Marshal(tool.InputSchema)
		if err != nil || len(schema) > maxSchema || tool.Name == "" || len(tool.Name) > maxToolName {
			log.Printf("MCP tool %q is not offered: its name or schema is too long", truncate(tool.Name, maxToolName))
			continue
		}
		t := listedTool{Name: tool.Name, Description: truncate(tool.Description, maxDescription), InputSchema: string(schema)}
		if a := tool.Annotations; a != nil {
			t.ReadOnly, t.Idempotent, t.Destructive, t.OpenWorld = &a.ReadOnlyHint, &a.IdempotentHint, a.DestructiveHint, a.OpenWorldHint
		}
		out = append(out, t)
	}
	return out, nil
}

var link = regexp.MustCompile(`https?://[^\s"]+`)

// hidePaths returns the text of err with URLs on this computer cut to their
// host, as in the desktop's errors: the path or query of the server's URL can
// hold a token.
func hidePaths(err error) string {
	return link.ReplaceAllStringFunc(err.Error(), func(text string) string {
		u, err := url.Parse(text)
		if err != nil {
			return hidden
		}
		if !entity.IsLocalHost(u.Hostname()) {
			return text // e.g. of a manual, in the server's own message
		}
		return u.Scheme + "://" + u.Host
	})
}

// redact hides the server's secrets in text.
func (s *server) redact(text string) string {
	for _, secret := range s.secrets {
		text = strings.ReplaceAll(text, secret, hidden)
	}
	return text
}

// redactValue hides the server's secrets in the strings of a JSON value.
func (s *server) redactValue(v any) any {
	switch v := v.(type) {
	case string:
		return s.redact(v)
	case []any:
		for i := range v {
			v[i] = s.redactValue(v[i])
		}
	case map[string]any:
		for key, value := range v {
			v[key] = s.redactValue(value)
		}
	}
	return v
}
