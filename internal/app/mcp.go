package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/exa-pub/grokbot-tunnel/internal/api/cli"
	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/connectorrepo"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/connectors"
	"github.com/exa-pub/grokbot-tunnel/internal/service/execution/localexec"
	"github.com/exa-pub/grokbot-tunnel/internal/service/execution/mcphost"
	"github.com/exa-pub/grokbot-tunnel/internal/service/mcpsync"
)

// mcpAccountTimeout bounds what an mcp command does in the account.
const mcpAccountTimeout = 45 * time.Second

// AddMcp configures a local MCP server and registers it in the account.
func AddMcp(ctx context.Context, opts cli.McpAddOptions, out io.Writer) error {
	return changeMcp(ctx, opts.ClientVersion, out, func(ctx context.Context, m *mcpsync.Manager) (string, error) {
		return fmt.Sprintf("Added MCP server %q", opts.Server.Name), m.Add(ctx, opts.Server)
	})
}

// RemoveMcp removes a local MCP server and its connector in the account.
func RemoveMcp(ctx context.Context, opts cli.McpOptions, out io.Writer) error {
	return changeMcp(ctx, opts.ClientVersion, out, func(ctx context.Context, m *mcpsync.Manager) (string, error) {
		return fmt.Sprintf("Removed MCP server %q", opts.Name), m.Remove(ctx, opts.Name)
	})
}

// changeMcp runs change with the user's account. A change that could only be
// saved here succeeds with a note: connect makes it in the account later.
func changeMcp(
	ctx context.Context, clientVersion string, out io.Writer, change func(context.Context, *mcpsync.Manager) (string, error),
) error {
	e, err := newEnv(clientVersion)
	if err != nil {
		return err
	}
	identity, err := e.store.Identity()
	if err != nil {
		return err
	}
	u := e.user(identity)
	defer awaitRefresh(ctx, u.tokens)
	ctx, cancel := context.WithTimeout(ctx, mcpAccountTimeout)
	defer cancel()
	done, err := change(ctx, &mcpsync.Manager{
		Config: &connectorrepo.Repo{Store: e.store}, Account: registry(e, u), Permanent: connectors.Refused,
	})
	if err != nil && !errors.Is(err, mcpsync.ErrPending) {
		return err
	}
	fmt.Fprintln(out, done)
	if err != nil {
		fmt.Fprintf(out, "Note: %v\n", err)
	}
	if _, running, err := runningTunnel(e.store); err == nil && !running {
		fmt.Fprintln(out, "Grok Bot can use the MCP servers while the tunnel runs; start it with grokbot-tunnel install or connect.")
	}
	return nil
}

func registry(e *env, u *user) *connectors.Registry {
	return &connectors.Registry{Dashboard: u.dashboard, Tools: u.mcpTools, MachineID: e.machine.MachineID}
}

// ListMcp prints the local MCP servers with their states in the running
// tunnel.
func ListMcp(out io.Writer) error {
	store, err := staterepo.Default()
	if err != nil {
		return err
	}
	list, invalid, err := (&connectorrepo.Repo{Store: store}).Load()
	if err != nil {
		return err
	}
	if len(list) == 0 && invalid == nil {
		fmt.Fprintln(out, "No MCP servers. Add one with: grokbot-tunnel mcp add <name> -- <command> [args...]")
		return nil
	}
	status, running, err := runningTunnel(store)
	if err != nil {
		return err
	}
	for _, c := range list {
		fmt.Fprintf(out, "%s: %s - %s\n", c.Name, target(c), describeState(status, running, c))
	}
	if invalid != nil {
		fmt.Fprintf(out, "Left out:\n%v\n", invalid)
	}
	return nil
}

// GetMcp prints one local MCP server without its secrets.
func GetMcp(name string, out io.Writer) error {
	store, err := staterepo.Default()
	if err != nil {
		return err
	}
	c, err := (&connectorrepo.Repo{Store: store}).Get(name)
	if err != nil {
		return err
	}
	status, running, err := runningTunnel(store)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s:\n  Status: %s\n  Type: %s\n", c.Name, describeState(status, running, c), c.Transport)
	if c.Transport == entity.TransportStdio {
		fmt.Fprintf(out, "  Command: %s\n", target(c))
	} else {
		fmt.Fprintf(out, "  URL: %s\n", c.URL)
	}
	for _, key := range slices.Sorted(maps.Keys(c.Env)) {
		fmt.Fprintf(out, "  Environment: %s=(hidden)\n", key)
	}
	for _, key := range slices.Sorted(maps.Keys(c.Headers)) {
		fmt.Fprintf(out, "  Header: %s: (hidden)\n", key)
	}
	fmt.Fprintf(out, "To remove it, run: grokbot-tunnel mcp remove %s\n", c.Name)
	return nil
}

func target(c entity.Connector) string {
	if c.Transport != entity.TransportStdio {
		return c.URL
	}
	return strings.Join(append([]string{c.Command}, c.Args...), " ")
}

func describeState(status entity.TunnelStatus, running bool, c entity.Connector) string {
	if c.Problem != "" {
		return entity.ConnectorError + ": " + c.Problem
	}
	if !running {
		return "not running: the tunnel is stopped"
	}
	for _, s := range status.Connectors {
		if s.Name != c.Name {
			continue
		}
		switch {
		case s.Status == entity.ConnectorConnected && s.Tools == 1:
			return "connected, 1 tool"
		case s.Status == entity.ConnectorConnected:
			return fmt.Sprintf("connected, %d tools", s.Tools)
		case s.Detail != "":
			return s.Status + ": " + s.Detail
		}
		return s.Status
	}
	return entity.ConnectorLoading
}

// mcpServers runs the local MCP servers of a connect and keeps the status
// that other processes read.
type mcpServers struct {
	store *staterepo.Store
	host  *mcphost.Host

	mu     sync.Mutex // guards status and orders its writes
	status entity.TunnelStatus
}

// startMcp gives ex the local MCP servers and starts them. The returned
// function stops them.
func startMcp(ctx context.Context, e *env, u *user, ex *localexec.Executor, opts cli.ConnectOptions) (*mcpServers, func()) {
	s := &mcpServers{store: e.store, status: entity.TunnelStatus{
		PID: os.Getpid(), Since: time.Now(), Root: ex.Root, Permission: entity.Mode(opts.Permission),
	}}
	s.host = mcphost.New(mcphost.Options{Dir: ex.Root, Version: opts.Version, OnChange: s.changed})
	ex.Mcp = s.host
	s.changed()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	supervisor := &mcpsync.Supervisor{
		Config: &connectorrepo.Repo{Store: e.store}, Host: s.host, Registry: registry(e, u), Permanent: connectors.Refused,
	}
	go func() {
		defer close(done)
		supervisor.Run(ctx)
	}()
	return s, func() {
		cancel()
		<-done
		s.host.Close()
	}
}

// watch records whether Grok Bot accepts the computer.
func (s *mcpServers) watch(connected, serverManaged bool) {
	s.update(func(st *entity.TunnelStatus) {
		if st.Connected != connected {
			st.Connected, st.Since = connected, time.Now()
		}
		st.ServerManaged = serverManaged
	})
}

// permission records the local permission mode.
func (s *mcpServers) permission(mode entity.Mode) {
	s.update(func(st *entity.TunnelStatus) { st.Permission = mode })
}

// changed records the servers' states.
func (s *mcpServers) changed() {
	s.update(func(st *entity.TunnelStatus) { st.Connectors = s.host.States() })
}

func (s *mcpServers) update(change func(*entity.TunnelStatus)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change(&s.status)
	if err := s.store.Save(statusDocument, s.status); err != nil {
		log.Printf("save status: %v", err)
	}
}
