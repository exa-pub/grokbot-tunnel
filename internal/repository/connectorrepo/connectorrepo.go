// Package connectorrepo keeps the local MCP servers in mcp.json, in the
// format other MCP clients use, and the values given with --env and --header
// apart from it in mcp-secrets.json, so that mcp.json can be shown, copied
// and edited.
package connectorrepo

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
)

const (
	document = "mcp"
	secrets  = "mcp-secrets"
)

// ErrNotFound is returned for a server that mcp.json does not have.
var ErrNotFound = errors.New("no such MCP server")

// ErrExists is returned for a name that mcp.json already has.
var ErrExists = errors.New("already exists")

// Repo reads and changes the MCP servers of a store.
type Repo struct{ Store *staterepo.Store }

// serversKey is the field of mcp.json with the servers.
const serversKey = "mcpServers"

// file is mcp.json. Servers and the other fields keep their raw JSON, so that
// a change of one server leaves everything else the user wrote.
type file struct {
	Servers map[string]json.RawMessage
	Other   map[string]json.RawMessage // fields the tunnel does not know
}

func (f *file) UnmarshalJSON(b []byte) error {
	var known struct {
		Servers map[string]json.RawMessage `json:"mcpServers"`
	}
	if err := json.Unmarshal(b, &known); err != nil {
		return err
	}
	var other map[string]json.RawMessage
	if err := json.Unmarshal(b, &other); err != nil {
		return err
	}
	// The servers are found whatever the case of their key; keep no second copy.
	maps.DeleteFunc(other, func(key string, _ json.RawMessage) bool { return strings.EqualFold(key, serversKey) })
	f.Servers, f.Other = known.Servers, other
	return nil
}

func (f file) MarshalJSON() ([]byte, error) {
	out := maps.Clone(f.Other)
	if out == nil {
		out = map[string]json.RawMessage{}
	}
	servers, err := json.Marshal(f.Servers)
	if err != nil {
		return nil, err
	}
	out[serversKey] = servers
	return json.Marshal(out)
}

// server is an entry of mcp.json.
type server struct {
	Type             string            `json:"type,omitempty"`
	Command          string            `json:"command,omitempty"`
	Args             []string          `json:"args,omitempty"`
	Env              map[string]string `json:"env,omitempty"`
	EnvSecretKeys    []string          `json:"envSecretKeys,omitempty"`
	URL              string            `json:"url,omitempty"`
	Headers          map[string]string `json:"headers,omitempty"`
	HeaderSecretKeys []string          `json:"headerSecretKeys,omitempty"`
}

// secretValues are the values of one server in mcp-secrets.json.
type secretValues struct {
	Env     map[string]string `json:"env,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
}

// Path is the path of mcp.json.
func (r *Repo) Path() string { return filepath.Join(r.Store.Dir, document+".json") }

// Exists reports whether mcp.json exists: without it MCP was never used.
func (r *Repo) Exists() bool {
	_, err := os.Stat(r.Path())
	return err == nil
}

// Load returns the servers by name in order. An invalid entry does not hide
// the others: it is left out and its problem is in the joined error. problem
// is set when the file cannot be read at all, and no conclusion about removed
// servers must be drawn from it.
func (r *Repo) Load() (list []entity.Connector, invalid, problem error) {
	f, err := r.read()
	if err != nil {
		return nil, nil, err
	}
	values, err := r.readSecrets()
	if err != nil {
		return nil, nil, err
	}
	var bad []error
	for _, name := range slices.Sorted(maps.Keys(f.Servers)) {
		c, err := decode(name, f.Servers[name], values[name])
		if err == nil {
			err = c.Validate()
		}
		if err != nil {
			bad = append(bad, err)
			continue
		}
		list = append(list, c)
	}
	return list, errors.Join(bad...), nil
}

// Names returns the names in mcp.json, those of invalid entries included.
func (r *Repo) Names() ([]string, error) {
	f, err := r.read()
	if err != nil {
		return nil, err
	}
	return slices.Sorted(maps.Keys(f.Servers)), nil
}

// Get returns the server name.
func (r *Repo) Get(name string) (entity.Connector, error) {
	f, err := r.read()
	if err != nil {
		return entity.Connector{}, err
	}
	raw, ok := f.Servers[name]
	if !ok {
		return entity.Connector{}, fmt.Errorf("%w: %q", ErrNotFound, name)
	}
	values, err := r.readSecrets()
	if err != nil {
		return entity.Connector{}, err
	}
	c, err := decode(name, raw, values[name])
	if err != nil {
		return c, err
	}
	return c, c.Validate()
}

// Add saves c, the values of its Env and Headers in mcp-secrets.json.
func (r *Repo) Add(ctx context.Context, c entity.Connector) error {
	if err := c.Validate(); err != nil {
		return err
	}
	return r.change(ctx, func(f *file, values map[string]secretValues) error {
		if _, ok := f.Servers[c.Name]; ok {
			return fmt.Errorf("MCP server %q %w; remove it first with: grokbot-tunnel mcp remove %s", c.Name, ErrExists, c.Name)
		}
		raw, err := json.Marshal(server{
			Type: c.Transport, Command: c.Command, Args: c.Args, URL: c.URL,
			EnvSecretKeys: slices.Sorted(maps.Keys(c.Env)), HeaderSecretKeys: slices.Sorted(maps.Keys(c.Headers)),
		})
		if err != nil {
			return err
		}
		f.Servers[c.Name] = raw
		delete(values, c.Name) // of an entry removed by hand
		if len(c.Env)+len(c.Headers) > 0 {
			values[c.Name] = secretValues{Env: c.Env, Headers: c.Headers}
		}
		return nil
	})
}

// Remove deletes the server name and its secrets.
func (r *Repo) Remove(ctx context.Context, name string) error {
	return r.change(ctx, func(f *file, values map[string]secretValues) error {
		if _, ok := f.Servers[name]; !ok {
			return fmt.Errorf("%w: %q", ErrNotFound, name)
		}
		delete(f.Servers, name)
		delete(values, name)
		return nil
	})
}

// Revision changes whenever mcp.json or mcp-secrets.json does. It is empty
// without mcp.json.
func (r *Repo) Revision() string {
	var b strings.Builder
	for _, name := range []string{document, secrets} {
		st, err := os.Stat(filepath.Join(r.Store.Dir, name+".json"))
		if err != nil {
			if name == document {
				return ""
			}
			continue
		}
		fmt.Fprintf(&b, "%s %d %d %v;", name, st.ModTime().UnixNano(), st.Size(), inode(st))
	}
	return b.String()
}

// change applies edit to both files under the store lock. The secrets are
// written first when added to and last when removed from: mcp.json never
// names a secret that is not there.
func (r *Repo) change(ctx context.Context, edit func(*file, map[string]secretValues) error) error {
	unlock, err := r.Store.Lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	f, err := r.read()
	if err != nil {
		return err
	}
	values, err := r.readSecrets()
	if err != nil {
		return err
	}
	before := len(values)
	if err := edit(&f, values); err != nil {
		return err
	}
	if len(values) >= before && len(values) > 0 {
		if err := r.Store.Save(secrets, values); err != nil {
			return err
		}
		return r.Store.Save(document, f)
	}
	if err := r.Store.Save(document, f); err != nil {
		return err
	}
	if before == 0 {
		return nil
	}
	return r.Store.Save(secrets, values)
}

func (r *Repo) read() (file, error) {
	f := file{}
	if err := r.Store.Load(document, &f); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return f, fmt.Errorf("read %s: %w", r.Path(), err)
	}
	if f.Servers == nil {
		f.Servers = map[string]json.RawMessage{}
	}
	return f, nil
}

func (r *Repo) readSecrets() (map[string]secretValues, error) {
	values := map[string]secretValues{}
	if err := r.Store.Load(secrets, &values); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", filepath.Join(r.Store.Dir, secrets+".json"), err)
	}
	if values == nil {
		values = map[string]secretValues{}
	}
	return values, nil
}

// decode returns the server name of raw. Values in the entry itself, as
// other clients keep them, work too; saved secrets win.
func decode(name string, raw json.RawMessage, values secretValues) (entity.Connector, error) {
	var s server
	dec := json.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(&s); err != nil {
		return entity.Connector{Name: name}, fmt.Errorf("MCP server %q: %w", name, err)
	}
	c := entity.Connector{Name: name, Transport: s.Type, Command: s.Command, Args: s.Args, URL: s.URL}
	switch s.Type {
	case "":
		c.Transport = entity.TransportStdio
		if s.URL != "" {
			c.Transport = entity.TransportHTTP
		}
	case "streamable-http", "streamableHttp":
		c.Transport = entity.TransportHTTP
	}
	var lostEnv, lostHeaders []string
	c.Env, lostEnv = merge(s.Env, s.EnvSecretKeys, values.Env)
	c.Headers, lostHeaders = merge(s.Headers, s.HeaderSecretKeys, values.Headers)
	if missing := slices.Concat(lostEnv, lostHeaders); len(missing) > 0 {
		c.Problem = fmt.Sprintf("the saved value of %s is missing on this computer; remove the server and add it again",
			strings.Join(missing, ", "))
	}
	return c, nil
}

// merge returns plain with the secrets named by keys, and the keys without a
// saved value.
func merge(plain map[string]string, keys []string, saved map[string]string) (out map[string]string, missing []string) {
	if len(plain)+len(keys) == 0 {
		return nil, nil
	}
	out = maps.Clone(plain)
	if out == nil {
		out = map[string]string{}
	}
	for _, key := range keys {
		value, ok := saved[key]
		if !ok {
			missing = append(missing, key)
		}
		out[key] = value
	}
	return out, missing
}
