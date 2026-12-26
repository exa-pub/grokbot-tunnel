package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/exa-pub/grokbot-tunnel/internal/adapter/systemd"
	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/connectorrepo"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/instancelock"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
	"github.com/exa-pub/grokbot-tunnel/internal/service/install"
)

// statusDocument is the store's document with the entity.TunnelStatus of
// connect.
const statusDocument = "status"

// runningTunnel returns the status of the connect that holds the instance
// lock, and whether there is one. The status is empty but for the PID if it
// comes from another process, such as an older version.
func runningTunnel(store *staterepo.Store) (entity.TunnelStatus, bool, error) {
	holder, held, err := instancelock.Probe(store.Dir, "connect")
	if err != nil || !held {
		return entity.TunnelStatus{}, false, err
	}
	var status entity.TunnelStatus
	if err := store.Load(statusDocument, &status); err != nil || status.PID != holder.PID {
		status = entity.TunnelStatus{PID: holder.PID}
	}
	return status, true, nil
}

// Status prints the account, the computer, the connection and the local MCP
// servers. It asks no server and changes nothing.
func Status(ctx context.Context, out io.Writer) error {
	store, err := staterepo.Default()
	if err != nil {
		return err
	}
	line := func(name, format string, args ...any) {
		fmt.Fprintf(out, "%-11s %s\n", name+":", fmt.Sprintf(format, args...))
	}
	if err := accountStatus(store, line); err != nil {
		return err
	}
	line("Service", "%s", serviceStatus(ctx))
	status, running, err := runningTunnel(store)
	switch {
	case err != nil:
		return err
	case !running:
		line("Tunnel", "not running")
	case status.Root == "":
		line("Tunnel", "running (pid %d); it does not report its status", status.PID)
	case status.Connected:
		line("Tunnel", "connected since %s (pid %d)", status.Since.Local().Format(time.DateTime), status.PID)
	default:
		line("Tunnel", "running (pid %d), not connected to Grok Bot since %s", status.PID, status.Since.Local().Format(time.DateTime))
	}
	if running && status.Root != "" {
		line("Root", "%s", status.Root)
		if status.ServerManaged {
			line("Permission", "managed by Grok Bot, in its settings of this computer")
		} else {
			line("Permission", "%s", status.Permission)
		}
	}
	return mcpStatus(store, status, running, line, out)
}

func accountStatus(store *staterepo.Store, line func(name, format string, args ...any)) error {
	identity, err := store.Identity()
	switch {
	case errors.Is(err, entity.ErrNotLoggedIn):
		line("Account", "not logged in; run grokbot-tunnel login")
	case err != nil:
		return err
	default:
		account := identity.Email
		if account == "" { // login saved the tokens, then failed
			account = "logged in, profile not loaded"
		}
		if identity.TeamID != "" {
			account += ", team " + identity.TeamID
		}
		line("Account", "%s", account)
	}
	// Machine creates the identity it does not find; a status must not.
	if _, err := os.Stat(filepath.Join(store.Dir, "machine.json")); errors.Is(err, fs.ErrNotExist) {
		line("Computer", "not registered yet")
		return nil
	}
	machine, err := store.Machine()
	if err != nil {
		return err
	}
	line("Computer", "%s (%s)", machine.Label, machine.MachineID)
	return nil
}

func serviceStatus(ctx context.Context) string {
	scope, err := systemd.DetectScope()
	if err != nil {
		return err.Error()
	}
	m := systemd.New(scope, io.Discard)
	found, err := m.Existing(install.TunnelUnit)
	switch {
	case err != nil:
		return err.Error()
	case len(found) == 0:
		return "not installed"
	case m.Active(ctx, install.TunnelUnit):
		return "installed, active"
	}
	return "installed, not active"
}

func mcpStatus(
	store *staterepo.Store, status entity.TunnelStatus, running bool, line func(name, format string, args ...any), out io.Writer,
) error {
	list, invalid, err := (&connectorrepo.Repo{Store: store}).Load()
	if err != nil {
		return err
	}
	if len(list) == 0 && invalid == nil {
		line("MCP", "no servers")
		return nil
	}
	line("MCP", "%d configured", len(list))
	for _, c := range list {
		fmt.Fprintf(out, "  %s: %s\n", c.Name, describeState(status, running, c.Name))
	}
	if invalid != nil {
		fmt.Fprintf(out, "  Left out: %v\n", invalid)
	}
	return nil
}
