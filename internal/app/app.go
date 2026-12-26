// Package app assembles the program: it reads the environment, builds the
// HTTP and RPC clients, the store and the services, and hands them to the
// command line. It holds no logic of its own.
package app

import (
	"context"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/exa-pub/grokbot-tunnel/internal/adapter/githubrelease"

	"connectrpc.com/connect"

	"github.com/exa-pub/grokbot-tunnel/internal/adapter/sandapi"
	"github.com/exa-pub/grokbot-tunnel/internal/adapter/systemd"
	"github.com/exa-pub/grokbot-tunnel/internal/api/cli"
	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	rpc "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1/aiserverv1connect"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/privacy"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/tokens"
	"github.com/exa-pub/grokbot-tunnel/internal/service/channel"
	"github.com/exa-pub/grokbot-tunnel/internal/service/install"
	"github.com/exa-pub/grokbot-tunnel/internal/service/selfupdate"
)

const (
	restTimeout = 20 * time.Second
	maxMessage  = 128 << 20
)

// App implements the commands of the command line.
type App struct{}

var _ cli.App = App{}

// Run runs the command line with args.
func Run(ctx context.Context, args []string) error {
	if systemd.Journald() {
		// The journal stamps every line itself.
		log.SetFlags(0)
	}
	return cli.Execute(ctx, args, App{})
}

// ExitCode returns the exit status for an error from Run. A computer removed
// from the account exits like a revoked login, so that systemd does not
// restart the service, which would register the computer again.
func ExitCode(err error) int {
	if errors.Is(err, channel.ErrRemoved) {
		return install.ExitLogin
	}
	return cli.ExitCode(err)
}

// Login signs the user in; see Login.
func (App) Login(ctx context.Context, opts cli.LoginOptions, out io.Writer) error {
	return Login(ctx, opts, out)
}

// Logout signs the user out; see Logout.
func (App) Logout(ctx context.Context, clientVersion string, out io.Writer) error {
	return Logout(ctx, clientVersion, out)
}

// Connect serves requests; see Connect.
func (App) Connect(ctx context.Context, opts cli.ConnectOptions) error { return Connect(ctx, opts) }

// Install installs the service; see install.Install.
func (App) Install(ctx context.Context, opts install.Options, out io.Writer) error {
	return install.Install(ctx, opts, out)
}

// Uninstall removes the service; see install.Uninstall.
func (App) Uninstall(ctx context.Context, out io.Writer) error { return install.Uninstall(ctx, out) }

// Update replaces this binary; see selfupdate.Run.
func (App) Update(ctx context.Context, opts selfupdate.Options, out io.Writer) error {
	opts.Unit = install.TunnelUnit
	if url := releasesURL(); url != "" {
		opts.Client = &githubrelease.Client{Base: url}
	}
	return selfupdate.Run(ctx, opts, out)
}

// AddMcp configures a local MCP server; see AddMcp.
func (App) AddMcp(ctx context.Context, opts cli.McpAddOptions, out io.Writer) error {
	return AddMcp(ctx, opts, out)
}

// RemoveMcp removes a local MCP server; see RemoveMcp.
func (App) RemoveMcp(ctx context.Context, opts cli.McpOptions, out io.Writer) error {
	return RemoveMcp(ctx, opts, out)
}

// ListMcp lists the local MCP servers; see ListMcp.
func (App) ListMcp(_ context.Context, out io.Writer) error { return ListMcp(out) }

// GetMcp shows one local MCP server; see GetMcp.
func (App) GetMcp(_ context.Context, opts cli.McpOptions, out io.Writer) error {
	return GetMcp(opts.Name, out)
}

// Status shows what the tunnel is doing; see Status.
func (App) Status(ctx context.Context, out io.Writer) error { return Status(ctx, out) }

// env holds what the workflows need.
type env struct {
	store    *staterepo.Store
	machine  entity.Machine
	base     string
	rest     *http.Client // plain REST calls: login polling and token refresh
	computer *http.Client // Connect RPC authenticated by the computer credential
	rpc      *http.Client // Connect RPC authenticated as the user
	lookup   *http.Client // privacy-mode lookups, as the user but always private
	privacy  *privacy.Mode
}

func newEnv(clientVersion string) (*env, error) {
	store, err := staterepo.Default()
	if err != nil {
		return nil, err
	}
	machine, err := store.Machine()
	if err != nil {
		return nil, err
	}
	defaultTransport, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil, errors.New("http.DefaultTransport is not an *http.Transport")
	}
	// Like the desktop's clients, all of them speak HTTP/1.1 only.
	http1 := sandapi.HTTP1(defaultTransport)
	mode := &privacy.Mode{}
	userRPC := sandapi.Transport{
		Base:    http1,
		Machine: machine.MachineID,
		Version: clientVersion,
		Profile: sandapi.UserRPC,
		Privacy: mode,
	}
	return &env{
		store:   store,
		machine: machine,
		base:    backendURL(),
		rest: &http.Client{Timeout: restTimeout, Transport: sandapi.Transport{
			Base:    http1.Clone(),
			Profile: sandapi.AuthREST,
		}},
		// Only the channel falls back to a host's last good address, as on
		// the desktop.
		computer: &http.Client{Transport: sandapi.Transport{
			Base:    sandapi.LastGoodAddress(http1),
			Version: clientVersion,
			Profile: sandapi.ComputerRPC,
		}},
		rpc:     &http.Client{Transport: userRPC},
		lookup:  privacy.HTTP(userRPC),
		privacy: mode,
	}, nil
}

// user holds the RPC clients authenticated as the signed-in user.
type user struct {
	tokens    *tokens.TokenSource
	dashboard rpc.DashboardServiceClient
	grokbot   rpc.GrokBotServiceClient
	mcpTools  rpc.McpToolServiceClient
}

func (e *env) user(identity entity.Identity) *user {
	tokens := &tokens.TokenSource{
		Store: e.store, HTTP: e.rest, Base: e.base, Identity: identity,
	}
	u := &user{
		tokens:    tokens,
		dashboard: rpc.NewDashboardServiceClient(e.rpc, e.base, userOptions(tokens)...),
		grokbot:   rpc.NewGrokBotServiceClient(e.rpc, e.base, userOptions(tokens)...),
		mcpTools:  rpc.NewMcpToolServiceClient(e.rpc, e.base, userOptions(tokens)...),
	}
	// Ghost mode depends on the account, so look it up as this user.
	e.privacy.Client = rpc.NewDashboardServiceClient(e.lookup, e.base, userOptions(tokens)...)
	return u
}

// awaitRefresh waits, at most tokens.WaitTimeout, for a token refresh still
// in flight before the process exits; see tokens.TokenSource.Wait. ctx has
// often ended by then, so only its values are kept.
func awaitRefresh(ctx context.Context, t *tokens.TokenSource) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), tokens.WaitTimeout)
	defer cancel()
	if err := t.Wait(ctx); err != nil {
		log.Printf("token refresh still running at exit: %v", err)
	}
}

// computerChannel returns the client for the credential-authenticated channel.
func (e *env) computerChannel() rpc.GrokBotServiceClient {
	return rpc.NewGrokBotServiceClient(e.computer, e.base, connect.WithReadMaxBytes(maxMessage), sandapi.Compression())
}

// userOptions authenticate calls with the user's bearer token.
func userOptions(tokens *tokens.TokenSource) []connect.ClientOption {
	return []connect.ClientOption{
		connect.WithInterceptors(sandapi.Bearer(tokens)),
		connect.WithReadMaxBytes(maxMessage),
		sandapi.Compression(),
	}
}
