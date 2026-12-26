package app

import (
	"context"
	"fmt"
	"io"

	"connectrpc.com/connect"

	"github.com/exa-pub/grokbot-tunnel/internal/api/cli"
	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/issuer"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/login"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/tokens"
	"github.com/exa-pub/grokbot-tunnel/internal/service/install"
)

// Login signs the user in through the browser; see login.Login.
func Login(ctx context.Context, opts cli.LoginOptions, out io.Writer) error {
	if err := opts.Validate(); err != nil {
		return err
	}
	e, err := newEnv(opts.ClientVersion)
	if err != nil {
		return err
	}
	dev := devAuthFlow(e.base)
	l := login.Login{
		Session: e.session(),
		Store:   e.store, HTTP: e.rest, Base: e.base, Website: websiteURL(dev), DPoP: !dev,
		Profile: func(ctx context.Context, identity entity.Identity) (entity.Identity, error) {
			u := e.user(identity)
			me, err := u.dashboard.GetMe(ctx, connect.NewRequest(&aiserverv1.GetMeRequest{}))
			// A refresh GetMe started outlives it: wait, so that its answer
			// is saved before login exits and is in the identity below.
			awaitRefresh(ctx, u.tokens)
			if err != nil {
				return identity, err
			}
			identity = u.tokens.Snapshot()
			identity.Email = me.Msg.GetEmail()
			identity.AuthID = me.Msg.GetAuthId()
			return identity, nil
		},
	}
	return l.Run(ctx, opts.Options, out)
}

// session returns the saved login. The computer credential belongs to the
// account, so it goes with it.
func (e *env) session() tokens.Session {
	return tokens.Session{Store: e.store, OnReplace: func() error { return issuer.Clear(e.store) }}
}

// Logout ends the login (see login.Logout) and stops the service, last, since
// that also ends this process if the agent runs it. Like in the desktop the
// computer stays registered, with the permission chosen for it, and
// machine.json keeps its ID. A connect in a terminal is not ended for the
// user: Logout refuses while it runs, as Install does.
func Logout(ctx context.Context, clientVersion string, out io.Writer) error {
	e, err := newEnv(clientVersion)
	if err != nil {
		return err
	}
	if err := install.CheckNoConnect(e.store); err != nil {
		return err
	}
	identity, err := e.store.Identity()
	if err != nil {
		identity = entity.Identity{} // none, or not readable: removed all the same
	}
	u := e.user(identity)
	l := login.Logout{
		Session: e.session(), HTTP: e.rest, Base: e.base,
		Token: func(ctx context.Context) (string, error) {
			defer awaitRefresh(ctx, u.tokens)
			return u.tokens.Token(ctx, false)
		},
	}
	if err := l.Run(ctx, out); err != nil {
		return err
	}
	installed, err := install.Stop(ctx, out)
	if err != nil {
		return fmt.Errorf("logged out, but the service was not stopped: %w", err)
	}
	if installed {
		fmt.Fprintln(out, "The service is stopped but stays installed. To use it again, run \"grokbot-tunnel login\" "+
			"and \"grokbot-tunnel install\"; to remove it, run \"grokbot-tunnel uninstall\".")
	}
	return nil
}
