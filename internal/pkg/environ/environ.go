// Package environ is the environment a component reads: the process's, or
// one of its own, so that tests with different environments run in parallel.
package environ

import (
	"os"
	"strings"
	"sync"
)

// Env is an environment.
type Env interface {
	// Lookup returns the value of a variable and whether it is set.
	Lookup(key string) (string, bool)
	// Environ returns the variables as "key=value", like os.Environ.
	Environ() []string
}

// Process is the environment of this process.
type Process struct{}

// Lookup implements Env.
func (Process) Lookup(key string) (string, bool) { return os.LookupEnv(key) }

// Environ implements Env.
func (Process) Environ() []string { return os.Environ() }

// Get returns the value of a variable, empty if it is not set.
func Get(e Env, key string) string {
	v, _ := e.Lookup(key)
	return v
}

// HomeDir returns $HOME of e, like os.UserHomeDir.
func HomeDir(e Env) (string, bool) {
	home := Get(e, "HOME")
	return home, home != ""
}

// TempDir returns $TMPDIR of e, else /tmp, like os.TempDir.
func TempDir(e Env) string {
	if dir := Get(e, "TMPDIR"); dir != "" {
		return dir
	}
	return "/tmp"
}

// Overlay is an environment with variables of its own on top of another one.
// It is safe for concurrent use.
type Overlay struct {
	Base Env

	mu   sync.Mutex
	vars map[string]*string // nil: unset
}

// Set sets a variable.
func (o *Overlay) Set(key, value string) { o.put(key, &value) }

// Unset removes a variable.
func (o *Overlay) Unset(key string) { o.put(key, nil) }

// Lookup implements Env.
func (o *Overlay) Lookup(key string) (string, bool) {
	o.mu.Lock()
	v, ok := o.vars[key]
	o.mu.Unlock()
	switch {
	case !ok:
		return o.Base.Lookup(key)
	case v == nil:
		return "", false
	}
	return *v, true
}

// Environ implements Env.
func (o *Overlay) Environ() []string {
	base := o.Base.Environ()
	o.mu.Lock()
	defer o.mu.Unlock()
	env := make([]string, 0, len(base)+len(o.vars))
	for _, kv := range base {
		key, _, _ := strings.Cut(kv, "=")
		if _, own := o.vars[key]; !own {
			env = append(env, kv)
		}
	}
	for key, v := range o.vars {
		if v != nil {
			env = append(env, key+"="+*v)
		}
	}
	return env
}

func (o *Overlay) put(key string, value *string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.vars == nil {
		o.vars = map[string]*string{}
	}
	o.vars[key] = value
}
