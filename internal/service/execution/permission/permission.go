// Package permission decides whether a local action may run, asking the user
// when the standing mode says so.
package permission

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
)

// The error texts are shown to the agent as complete sentences explaining what
// the user can do, hence the capitalization and punctuation.
//
//nolint:revive,staticcheck // user-facing sentences
var (
	ErrRefused = errors.New("That action was not approved on the user's computer, so nothing ran. " +
		"Ask the user to approve it (or to set Settings → Bot → Execution on Local Computer to \"Always allow\"), " +
		"and use your own computer (Shell, Read, AwaitShell) in the meantime.")
	ErrDisabled = errors.New("Local tools are turned off. " +
		"The user has set local tool access to \"Never\", so Shell, Read, and AwaitShell with machineId, " +
		"plus CopyToBox and CopyFromBox, cannot run on their computer. " +
		"Do not retry them while this setting remains \"Never\". " +
		"Use your own computer instead by omitting machineId, " +
		"or ask the user to change the setting in Settings → Bot → Execution on Local Computer. " +
		"If they change it away from \"Never\", you may try again.")
)

// Question follows the action in a prompt. "a" switches the standing mode to
// "always" for the rest of the process, which the next hello reports to the
// server.
const Question = "? [y/N, a = allow all actions for the rest of this session] "

// Prompter asks the user a question; adapter/tty implements it.
type Prompter interface {
	// Interactive reports whether a question can be asked now.
	Interactive() bool
	// Ask shows question and returns the answer; an empty answer refuses.
	Ask(ctx context.Context, question string) (string, error)
}

// Policy holds the standing permission mode and the terminal used for
// prompts, like the desktop's local-use permission check (isLocalUseBlocked).
type Policy struct {
	mu       sync.Mutex    // guards Mode, chosen and prompt
	prompt   chan struct{} // one-slot semaphore serializing terminal prompts
	Mode     entity.Mode
	chosen   entity.Mode // by Choose
	Prompter Prompter    // nil: never ask
}

// Choose sets the mode to the one chosen in Grok Bot. A choice that did not
// change since the last call leaves an "always" given in the terminal.
func (p *Policy) Choose(mode entity.Mode) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if mode != p.chosen {
		p.Mode, p.chosen = mode, mode
	}
}

// Standing returns the current permission mode.
func (p *Policy) Standing() entity.Mode {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.Mode
}

// Allow returns nil if action may run. When server is set, the server's
// approval flag is authoritative and the user is never prompted. An empty
// action cannot be described to the user and is refused instead of
// prompted for, like the desktop refuses a request it cannot describe that
// would need approval.
func (p *Policy) Allow(ctx context.Context, action string, server, approved bool) error {
	if ok, err := p.decide(server, approved); ok {
		return err
	}
	if action == "" || !p.interactive() {
		return ErrRefused
	}
	// Wait for the terminal without ignoring cancellation, so a queued request
	// canceled by the server does not hold its worker slot.
	slot := p.promptSlot()
	select {
	case slot <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-slot }()
	if err := ctx.Err(); err != nil {
		return err
	}
	// Another prompt may have switched the mode to "always" while we waited.
	if ok, err := p.decide(server, approved); ok {
		return err
	}
	if !p.interactive() {
		return ErrRefused
	}
	answer, err := p.Prompter.Ask(ctx, action+Question)
	if err != nil {
		return err
	}
	switch strings.ToLower(strings.TrimSpace(answer)) {
	case "a":
		p.setStanding(entity.ModeAlways)
		return nil
	case "y", "yes":
		return nil
	}
	return ErrRefused
}

func (p *Policy) promptSlot() chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.prompt == nil {
		p.prompt = make(chan struct{}, 1)
	}
	return p.prompt
}

func (p *Policy) interactive() bool { return p.Prompter != nil && p.Prompter.Interactive() }

func (p *Policy) setStanding(mode entity.Mode) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Mode = mode
}

// decide resolves the request without asking the user. ok is false when the
// user has to be prompted.
func (p *Policy) decide(server, approved bool) (ok bool, err error) {
	switch {
	// As on the desktop, a server-authoritative request is decided by the
	// server alone, even under a local "never".
	case server && approved:
		return true, nil
	case server:
		return true, ErrRefused
	case p.Standing() == entity.ModeNever:
		return true, ErrDisabled
	case p.Standing() == entity.ModeAlways:
		return true, nil
	}
	return false, nil
}
