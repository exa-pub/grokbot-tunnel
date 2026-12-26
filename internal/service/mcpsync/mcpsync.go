// Package mcpsync keeps the parts that know a local MCP server in step: its
// configuration, the host that runs it and its connector in the user's
// account. Supervisor does so while connect runs, Manager for the "mcp"
// commands.
package mcpsync

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
)

const (
	// checkInterval is how often Supervisor looks for a changed
	// configuration; the look is a stat of two files.
	checkInterval = time.Second
	// Failed changes of the account are repeated after retryDelay, doubled
	// up to maxRetryDelay.
	retryDelay    = 30 * time.Second
	maxRetryDelay = 10 * time.Minute
)

// Config is the configuration of the servers; connectorrepo.Repo implements
// it.
type Config interface {
	// Revision changes with the configuration; empty if there is none.
	Revision() string
	Load() (list []entity.Connector, invalid, problem error)
	Names() ([]string, error)
}

// Host runs servers; mcphost.Host implements it.
type Host interface {
	Apply(list []entity.Connector)
}

// Registry holds the connectors of the account; connectors.Registry
// implements it.
type Registry interface {
	Sync(ctx context.Context, names, keep []string) error
}

// Supervisor applies every change of the configuration to the host and to
// the account.
type Supervisor struct {
	Config   Config
	Host     Host
	Registry Registry
	// Permanent reports an error of Registry that trying again cannot fix.
	Permanent func(error) bool
	// Interval and Retry replace checkInterval and retryDelay in tests.
	Interval, Retry time.Duration
}

// Run works until ctx ends. Without a configuration it does nothing and asks
// Grok Bot for nothing.
func (s *Supervisor) Run(ctx context.Context) {
	tick := time.NewTicker(orDefault(s.Interval, checkInterval))
	defer tick.Stop()
	var applied string // the revision applied last
	var names, keep []string
	var due time.Time // when names are to be synced; zero if they are
	failures := 0
	for {
		if revision := s.Config.Revision(); revision != applied {
			applied = revision
			if valid, all, ok := s.reload(); ok {
				names, keep, due, failures = valid, all, time.Now(), 0
			}
		}
		if !due.IsZero() && !time.Now().Before(due) {
			err := s.Registry.Sync(ctx, names, keep)
			due = time.Time{}
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				log.Printf("MCP servers: %v", err)
				if !s.permanent(err) {
					due = time.Now().Add(min(orDefault(s.Retry, retryDelay)<<min(failures, 10), maxRetryDelay))
					failures++
				}
			}
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return
		}
	}
}

// reload applies the configuration to the host and returns the names to
// register and all names. Like the desktop, which does not save an invalid
// server, no connector is made for an invalid entry, but one from before the
// entry was broken stays until the entry is removed. A file that cannot be
// read changes nothing.
func (s *Supervisor) reload() (valid, all []string, ok bool) {
	list, invalid, err := s.Config.Load()
	if err == nil {
		if all, err = s.Config.Names(); err == nil {
			if invalid != nil {
				log.Printf("MCP servers left out: %v", invalid)
			}
			s.Host.Apply(list)
			for _, c := range list {
				valid = append(valid, c.Name)
			}
			return valid, all, true
		}
	}
	log.Printf("MCP servers stay as they are: %v", err)
	return nil, nil, false
}

func (s *Supervisor) permanent(err error) bool { return s.Permanent != nil && s.Permanent(err) }

func orDefault(d, def time.Duration) time.Duration {
	if d == 0 {
		return def
	}
	return d
}

// Editor changes the configuration; connectorrepo.Repo implements it.
type Editor interface {
	Add(ctx context.Context, c entity.Connector) error
	Remove(ctx context.Context, name string) error
}

// Account adds and removes single connectors; connectors.Registry
// implements it.
type Account interface {
	Add(ctx context.Context, name string) error
	Remove(ctx context.Context, name string) error
}

// Manager adds and removes servers. A connect that runs notices the changes
// by itself.
type Manager struct {
	Config  Editor
	Account Account
	// Permanent is as in Supervisor.
	Permanent func(error) bool
}

// ErrPending is matched by an error of Manager when the change was saved
// here but could not be made in Grok Bot; connect makes it later.
var ErrPending = errors.New("connect will repeat this")

// Add configures and registers c. If Grok Bot refuses it, e.g. because
// another connector has its name, nothing is left behind.
func (m *Manager) Add(ctx context.Context, c entity.Connector) error {
	if err := m.Config.Add(ctx, c); err != nil {
		return err
	}
	err := m.Account.Add(ctx, c.Name)
	if err == nil {
		return nil
	}
	if m.Permanent != nil && m.Permanent(err) {
		return errors.Join(err, m.Config.Remove(context.WithoutCancel(ctx), c.Name))
	}
	return fmt.Errorf("%w (%w)", err, ErrPending)
}

// Remove removes the server name and its connector.
func (m *Manager) Remove(ctx context.Context, name string) error {
	if err := m.Config.Remove(ctx, name); err != nil {
		return err
	}
	if err := m.Account.Remove(ctx, name); err != nil {
		return fmt.Errorf("%w (%w)", err, ErrPending)
	}
	return nil
}
