package login

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/exa-pub/grokbot-tunnel/internal/adapter/oauth"
	"github.com/exa-pub/grokbot-tunnel/internal/entity"
)

// revokeTimeout is the desktop's deadline for ending the session (M4n).
const revokeTimeout = 15 * time.Second

// Logout ends the login against one backend.
type Logout struct {
	Session Session
	HTTP    *http.Client
	Base    string // backend URL
	// Token returns a valid access token of the login, for ending its
	// session.
	Token func(ctx context.Context) (string, error)
}

// Run removes the saved login and then ends its session in Grok Bot, in the
// order of the desktop (revokeCredentials): the server's answer, or no
// answer, does not keep the login here. It is no error to be logged out.
func (l Logout) Run(ctx context.Context, out io.Writer) error {
	// The desktop sends the token it has; one that expired while no tunnel
	// ran would not end the session, so it is refreshed before.
	token, tokenErr := l.Token(ctx)
	previous, err := l.Session.Replace(ctx, entity.Identity{})
	switch {
	case err != nil:
		return err
	case errors.Is(tokenErr, entity.ErrLogout):
		fmt.Fprintln(out, "Logged out. The session had already ended.")
		return nil
	case previous.RefreshToken == "":
		fmt.Fprintln(out, "Not logged in.")
		return nil
	}
	err = tokenErr
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, revokeTimeout)
		defer cancel()
		err = oauth.Logout(ctx, l.HTTP, l.Base, token)
	}
	if err != nil {
		fmt.Fprintf(out, "Logged out on this computer, but Grok Bot did not confirm the end of the session: %v\n", err)
		return nil
	}
	fmt.Fprintln(out, "Logged out.")
	return nil
}
