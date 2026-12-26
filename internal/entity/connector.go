package entity

import (
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Transports of a Connector, as named in mcp.json.
const (
	TransportStdio = "stdio"
	TransportHTTP  = "http"
	TransportSSE   = "sse"
)

// connectorPrefix starts the identifier Grok Bot gives a connector the user
// added.
const connectorPrefix = "user-"

// maxConnectorName is the longest name whose identifier Grok Bot accepts.
const maxConnectorName = 255 - len(connectorPrefix)

// Connector is a local MCP server whose tools Grok Bot can call through the
// tunnel. How it is started stays on this computer: Grok Bot knows its name
// only.
type Connector struct {
	Name      string
	Transport string // one of the Transport* values

	// Command, Args and Env start a stdio server.
	Command string
	Args    []string
	Env     map[string]string

	// URL and Headers reach a server that already listens on this computer.
	URL     string
	Headers map[string]string

	// Problem, if set, says which saved value the server lacks. Unlike an
	// invalid server it is known to Grok Bot, whose requests are answered
	// with the problem, like the desktop's for a secret missing in its
	// keychain.
	Problem string
}

// ConnectorID returns the identifier requests name the connector name by.
func ConnectorID(name string) string { return connectorPrefix + name }

// ConnectorName is the reverse of ConnectorID.
func ConnectorName(id string) string {
	if name, ok := strings.CutPrefix(id, connectorPrefix); ok && name != "" {
		return name
	}
	return id
}

// Validate checks c by the rules of the desktop and of the server.
func (c Connector) Validate() error {
	if err := validateConnectorName(c.Name); err != nil {
		return err
	}
	switch c.Transport {
	case TransportStdio:
		if strings.TrimSpace(c.Command) == "" {
			return fmt.Errorf("MCP server %q has no command", c.Name)
		}
		for key := range c.Env {
			if key == "" || strings.ContainsAny(key, "=\x00") {
				return fmt.Errorf("MCP server %q: invalid environment variable name %q", c.Name, key)
			}
			if blockedEnv(key) {
				return fmt.Errorf("MCP server %q: environment variable %q is not allowed because it can inject code "+
					"or redirect runtime, registry, proxy, or TLS settings", c.Name, key)
			}
		}
		return nil
	case TransportHTTP, TransportSSE:
		return validateLocalURL(c.Name, c.URL)
	}
	return fmt.Errorf("MCP server %q: unknown transport %q (use stdio, http or sse)", c.Name, c.Transport)
}

// secretKey matches the names of environment variables that hold secrets.
var secretKey = regexp.MustCompile(`(?i)token|secret|passw|credential|auth|api_?key|private_?key|(^|_)key($|_)`)

// minSecret is the shortest value hidden in outputs: a shorter one would hide
// ordinary text.
const minSecret = 6

// Secrets returns the values that must not reach Grok Bot in the server's
// answers: those of its headers and of the environment variables named like
// secrets. Others, such as a directory, are part of ordinary answers.
func (c Connector) Secrets() []string {
	var out []string
	add := func(value string) {
		if len(value) >= minSecret {
			out = append(out, value)
		}
	}
	for key, value := range c.Env {
		if secretKey.MatchString(key) {
			add(value)
		}
	}
	for _, value := range c.Headers {
		add(value)
		if _, token, ok := strings.Cut(value, " "); ok { // "Bearer <token>"
			add(token)
		}
	}
	// The longest first, so that no part of one is left.
	slices.SortFunc(out, func(a, b string) int { return cmp.Or(cmp.Compare(len(b), len(a)), cmp.Compare(a, b)) })
	return out
}

func validateConnectorName(name string) error {
	switch {
	case name == "" || strings.TrimSpace(name) != name:
		return fmt.Errorf("invalid MCP server name %q: it must not be empty or start or end with a space", name)
	case len(name) > maxConnectorName:
		return errors.New("the MCP server name is too long")
	case strings.ContainsAny(name, "/\\\x00") || strings.Contains(name, "--"),
		name == "__proto__" || name == "constructor" || name == "prototype":
		return fmt.Errorf("invalid MCP server name %q: Grok Bot does not accept slashes, \"--\" or reserved names", name)
	}
	for _, r := range name {
		if r < ' ' || r == 0x7f {
			return fmt.Errorf("invalid MCP server name %q: it contains a control character", name)
		}
	}
	return nil
}

func validateLocalURL(name, link string) error {
	u, err := url.Parse(link)
	if err != nil {
		return fmt.Errorf("MCP server %q: invalid URL", name) // its text could repeat a secret
	}
	if u.Scheme != "http" && u.Scheme != "https" || u.User != nil {
		return fmt.Errorf("MCP server %q: the URL must be http:// or https:// without a user name", name)
	}
	if !IsLocalHost(u.Hostname()) {
		return fmt.Errorf("MCP server %q: %s is not this computer; add a remote server in Grok Bot itself", name, u.Hostname())
	}
	return nil
}

// IsLocalHost reports whether host is a name of this computer that Grok Bot
// accepts for a local MCP server.
func IsLocalHost(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}
