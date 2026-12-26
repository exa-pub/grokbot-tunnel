package mcphost

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
)

const (
	// terminateAfter is how long a server may take to exit after its stdin
	// closed, and again after SIGTERM.
	terminateAfter = 2 * time.Second
	maxTail        = 600 // of a server's stderr in an error
)

// connection is the transport of one connection with what must be cleaned up
// after it.
type connection struct {
	mcp.Transport
	cmd  *exec.Cmd // nil for HTTP
	tail tail
}

// transport returns a new connection to the server; it is opened, and a
// stdio server started, by Connect.
func (s *server) transport() *connection {
	c := &connection{}
	c.tail.hide(s.secrets)
	switch s.spec.Transport {
	case entity.TransportHTTP:
		// The tools are listed anew for every turn, so no stream is held
		// open for the server's notifications of changes.
		c.Transport = &mcp.StreamableClientTransport{Endpoint: s.spec.URL, HTTPClient: s.httpClient(), DisableStandaloneSSE: true}
	case entity.TransportSSE:
		c.Transport = &mcp.SSEClientTransport{Endpoint: s.spec.URL, HTTPClient: s.httpClient()}
	default:
		c.cmd = s.command(&c.tail)
		c.Transport = &mcp.CommandTransport{Command: c.cmd, TerminateDuration: s.host.terminateAfter}
	}
	return c
}

// command returns the process of a stdio server. It runs in a process group
// of its own, so that kill reaches the server that npx or a script started.
func (s *server) command(stderr *tail) *exec.Cmd {
	cmd := exec.Command(s.spec.Command, s.spec.Args...) //nolint:gosec,noctx // the user's own command; stopped by kill
	cmd.Dir = s.host.opts.Dir
	cmd.Env = os.Environ()
	for key, value := range s.spec.Env {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	cmd.Stderr = stderr
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// A process the server left behind may hold stderr open.
	cmd.WaitDelay = time.Second
	return cmd
}

// kill ends what is left of a stdio server's process group.
func (c *connection) kill() {
	if c.cmd != nil && c.cmd.Process != nil {
		_ = syscall.Kill(-c.cmd.Process.Pid, syscall.SIGKILL) //nolint:errcheck // usually gone already
	}
}

func (c *connection) stderrTail() string { return c.tail.String() }

// httpClient returns a client that adds the configured headers and never
// leaves this computer: a redirect elsewhere would take the headers along.
func (s *server) httpClient() *http.Client {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{}
	}
	local := base.Clone()
	local.Proxy = nil
	return &http.Client{
		Transport: headers{base: local, values: s.spec.Headers},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if !entity.IsLocalHost(r.URL.Hostname()) || len(via) >= 5 {
				return errors.New("the MCP server redirects to another computer")
			}
			return nil
		},
	}
}

type headers struct {
	base   http.RoundTripper
	values map[string]string
}

func (h headers) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	for key, value := range h.values {
		r.Header.Set(key, value)
	}
	return h.base.RoundTrip(r)
}

// tail keeps the end of what is written to it, without the secrets.
type tail struct {
	secrets []string // the longest first
	extra   int      // length of the longest

	mu  sync.Mutex
	buf []byte
	cut bool // something before buf was dropped
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if extra := len(t.buf) - maxTail - t.extra; extra > 0 {
		t.buf, t.cut = append(t.buf[:0], t.buf[extra:]...), true
	}
	return len(p), nil
}

// String returns the last maxTail bytes. The secrets are masked before the
// cut, which could otherwise leave the end of one. The mask has the secret's
// length, so that the bytes in front, where buf may begin within a secret,
// are never part of the result.
func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	text := strings.ReplaceAll(string(t.buf), mask, " ")
	for _, secret := range t.secrets {
		text = strings.ReplaceAll(text, secret, strings.Repeat(mask, len(secret)))
	}
	if t.cut {
		text = text[t.extra:]
	}
	text = masked.ReplaceAllLiteralString(text[max(0, len(text)-maxTail):], hidden)
	return strings.TrimSpace(strings.ToValidUTF8(text, ""))
}

// hide sets the secrets, before the first Write.
func (t *tail) hide(secrets []string) {
	t.secrets = secrets
	if len(secrets) > 0 {
		t.extra = len(secrets[0])
	}
}

// mask stands for a byte of a secret; text has no such byte.
const mask = "\x00"

var masked = regexp.MustCompile(mask + "+")
