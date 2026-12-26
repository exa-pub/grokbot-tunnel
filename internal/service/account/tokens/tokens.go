// Package tokens hands out the user's access tokens, refreshing them before
// they expire. Several processes share the saved tokens and the server rotates
// the refresh token on every refresh, so refreshes are serialized across
// processes by the store lock, and a refresh, once started, is not canceled
// by its callers: the server may already have rotated the refresh token. For
// the same reason a process waits for it before exiting.
package tokens

import (
	"context"
	"errors"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/exa-pub/grokbot-tunnel/internal/adapter/oauth"
	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
)

const (
	// refreshMargin refreshes access tokens shortly before they expire.
	refreshMargin = 5 * time.Minute
	// rejectCooldown is how long a rejected token does not trigger another
	// refresh, as in the desktop's unauthenticated recovery.
	rejectCooldown = 5 * time.Minute
	// refreshTimeout bounds waiting for the store lock and the refresh
	// request, each, as the desktop's deadline (ygn) bounds its fetch.
	refreshTimeout = 20 * time.Second
	// WaitTimeout bounds Wait at exit: a refresh takes at most refreshTimeout
	// for the lock and again for the request, plus time to save its answer.
	WaitTimeout = 2*refreshTimeout + 5*time.Second

	// A session not bound to a key is renewed early, like the desktop's
	// since 1.4 (QF): when the longer-lived of its tokens expires within
	// renewalWindow, at most once per renewalRetry an account, and after a
	// renewal not again for renewalRest. The desktop's kill switch for it, a
	// Statsig gate, is not read: it is off unless the service turns it on.
	renewalWindow = 30 * 24 * time.Hour
	renewalRetry  = 24 * time.Hour
	renewalRest   = 30 * 24 * time.Hour
)

// TokenSource hands out access tokens, refreshing and persisting them as
// needed. Concurrent callers share a single refresh, like the desktop's
// refreshFlights. Identity is set before first use; afterwards it is read
// with Snapshot.
type TokenSource struct {
	mu       sync.Mutex // guards Identity, rejectedAt and flight
	Store    *staterepo.Store
	HTTP     *http.Client
	Base     string
	Identity entity.Identity

	rejectedAt time.Time            // when Rejected last refreshed
	flight     *flight              // the refresh in progress, nil if none
	notBefore  map[string]time.Time // by account: no early renewal before
}

// flight is a refresh shared by its callers. token and err are set before
// done is closed.
type flight struct {
	done  chan struct{}
	token string
	err   error
	// early is set while the refresh is only an early renewal: a refusal
	// then keeps the session (the desktop's "keep-session"). A caller that
	// needs a new token clears it. Guarded by TokenSource.mu.
	early bool
}

// fresh reports whether the access token can be used without a refresh. A
// token of unknown lifetime is used until the server rejects it, and
// Rejected then replaces it.
func fresh(id entity.Identity) bool {
	if id.AccessToken == "" {
		return false
	}
	exp := id.Expiry()
	return exp.IsZero() || time.Until(exp) > refreshMargin
}

// sameAccount reports whether two identities may belong to the same account
// and team. Identities without a known account are assumed to match.
func sameAccount(a, b entity.Identity) bool {
	sa, sb := a.AccountScope(), b.AccountScope()
	return sa == "" || sb == "" || sa == sb
}

// Token returns a valid access token. force refreshes even if the current
// token looks valid, e.g. after the server rejected it.
//
// Several processes share auth.json and the server rotates the refresh token
// on every refresh, so refreshes are serialized by the store lock and start
// from the tokens on disk: if another process already rotated them, its
// tokens are adopted instead of refreshing with the stale refresh token, which
// the server would answer with shouldLogout.
//
// A refresh in progress is joined. The caller waits for it or for ctx, but
// the refresh does not end with ctx: its answer is saved anyway, as long as
// the process waits for it before exiting (see Wait).
//
// A valid token of a session due for early renewal (renewalDue) is renewed
// first; callers that come meanwhile get the current token, as the desktop's
// getValidCursorAccessToken does.
func (s *TokenSource) Token(ctx context.Context, force bool) (string, error) {
	s.mu.Lock()
	if !force && fresh(s.Identity) {
		switch {
		case s.flight == nil && s.renewalDue(time.Now()):
			return s.renewEarly(ctx)
		case s.flight == nil || s.flight.early:
			tok := s.Identity.AccessToken
			s.mu.Unlock()
			return tok, nil
		}
	}
	f, err := s.start(ctx)
	if err == nil {
		f.early = false
	}
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	return f.wait(ctx)
}

// Rejected refreshes the access token after the server refused token, like
// the desktop's unauthenticated recovery (Hz): only if token is still the
// current one, so that callers that failed together refresh once, and at
// most once per rejectCooldown, so that a server that keeps refusing is not
// answered with a refresh each time. A refresh in progress is joined
// instead, as in Token.
func (s *TokenSource) Rejected(ctx context.Context, token string) error {
	s.mu.Lock()
	if s.flight == nil {
		if token == "" || token != s.Identity.AccessToken || time.Since(s.rejectedAt) < rejectCooldown {
			s.mu.Unlock()
			return nil
		}
		// A caller that is gone starts no refresh, so it arms no cooldown.
		if err := ctx.Err(); err != nil {
			s.mu.Unlock()
			return err
		}
		s.rejectedAt = time.Now()
	}
	f, err := s.start(ctx)
	if err == nil {
		f.early = false
	}
	s.mu.Unlock()
	if err != nil {
		return err
	}
	_, err = f.wait(ctx)
	return err
}

// Wait waits until no refresh is in progress, or for ctx. A refresh does not
// end with its callers, so a process waits for it before exiting: cut off,
// its answer would be lost after the server may already have rotated the
// refresh token, and the next start would be logged out with shouldLogout.
// The desktop's refresh likewise runs to its own deadline (ygn, A@1267065),
// since a failed registration does not end the app. Callers bound ctx by
// WaitTimeout.
func (s *TokenSource) Wait(ctx context.Context) error {
	for {
		s.mu.Lock()
		f := s.flight
		s.mu.Unlock()
		if f == nil {
			return nil
		}
		select {
		case <-f.done:
			// A caller may have started another refresh meanwhile.
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// Snapshot returns the identity without racing token rotation.
func (s *TokenSource) Snapshot() entity.Identity {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.Identity
}

// renewalDue reports whether the session is due for early renewal: it is not
// bound to a key, the longer-lived of its tokens expires within
// renewalWindow, and its account was not renewed or tried lately. The caller
// holds s.mu.
func (s *TokenSource) renewalDue(now time.Time) bool {
	_, exp, ok := oauth.LongerLived(s.Identity.AccessToken, s.Identity.RefreshToken)
	if !ok {
		return false
	}
	if nb, seen := s.notBefore[s.Identity.AccountScope()]; seen && now.Before(nb) {
		return false
	}
	return exp.Sub(now) < renewalWindow
}

// renewEarly renews the session ahead of time, like the desktop's renewEarly:
// a refresh whose refusal keeps the session. If it fails the current token,
// still valid, is returned, unless the session ended meanwhile. The caller
// holds s.mu, which renewEarly releases.
func (s *TokenSource) renewEarly(ctx context.Context) (string, error) {
	id := s.Identity
	scope := id.AccountScope()
	s.noteRenewal(scope, renewalRetry)
	f, err := s.start(ctx)
	if err == nil {
		f.early = true
	}
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	tok, err := f.wait(ctx)
	if err == nil {
		s.mu.Lock()
		s.noteRenewal(scope, renewalRest)
		s.mu.Unlock()
		return tok, nil
	}
	s.mu.Lock()
	ended := s.Identity.RefreshToken == ""
	s.mu.Unlock()
	if ctx.Err() != nil || ended {
		return "", err
	}
	log.Printf("renew session early: %v", err)
	return id.AccessToken, nil
}

// noteRenewal holds off early renewal of the account scope for d. The caller
// holds s.mu.
func (s *TokenSource) noteRenewal(scope string, d time.Duration) {
	if s.notBefore == nil {
		s.notBefore = map[string]time.Time{}
	}
	s.notBefore[scope] = time.Now().Add(d)
}

// start returns the refresh in progress, starting one if there is none. The
// refresh keeps ctx's values but not its cancellation. A caller whose ctx has
// already ended starts none and gets ctx's error: nobody would wait for the
// refresh, and its process may be exiting, which would cut it off after the
// server rotated the refresh token. The caller holds s.mu.
func (s *TokenSource) start(ctx context.Context) (*flight, error) {
	if s.flight == nil {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f := &flight{done: make(chan struct{})}
		s.flight = f
		go s.run(context.WithoutCancel(ctx), f)
	}
	return s.flight, nil
}

// run performs the refresh f and hands its result to f's callers.
func (s *TokenSource) run(ctx context.Context, f *flight) {
	f.token, f.err = s.refresh(ctx, f)
	s.mu.Lock()
	s.flight = nil
	s.mu.Unlock()
	close(f.done)
}

// wait returns the result of f, or ctx's error if ctx ends first.
func (f *flight) wait(ctx context.Context) (string, error) {
	select {
	case <-f.done:
		return f.token, f.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// refresh refreshes the access token for f. It runs only from run, one at a
// time, and takes s.mu only around the identity so that callers can stop
// waiting.
//
// A session not bound to a key is refreshed with the longer-lived of its
// tokens, and keeps it if the server does not rotate the refresh token, as
// the desktop does since 1.4 (eG, tQ).
func (s *TokenSource) refresh(ctx context.Context, f *flight) (string, error) {
	lockCtx, cancelLock := context.WithTimeout(ctx, refreshTimeout)
	defer cancelLock()
	unlock, err := s.lock(lockCtx)
	if err != nil {
		return "", err
	}
	defer unlock()
	s.mu.Lock()
	id := s.Identity
	onDisk, persist := s.reload()
	adopted := s.Identity.RefreshToken != id.RefreshToken
	id = s.Identity
	s.mu.Unlock()
	// The adopted access token is not the one the server rejected.
	if adopted && fresh(id) {
		return id.AccessToken, nil
	}
	if id.RefreshToken == "" { // also after a logout by another process
		return "", entity.ErrNotLoggedIn
	}
	httpCtx, cancelHTTP := context.WithTimeout(ctx, refreshTimeout)
	defer cancelHTTP()
	next, err := oauth.Refresh(httpCtx, s.HTTP, s.Base, grantToken(id))
	if errors.Is(err, entity.ErrLogout) {
		return "", s.logout(f, onDisk == id.RefreshToken, err)
	}
	if err != nil {
		return "", err
	}
	id.RefreshToken = keptRefresh(next, id.RefreshToken)
	id.AccessToken, id.ExpiresAtMS = next.AccessToken, next.ExpiresAtMS
	// The server already invalidated the old refresh token, so keep the new
	// one in memory even if it cannot be persisted.
	s.mu.Lock()
	s.Identity = id
	s.mu.Unlock()
	if persist {
		if err := s.Store.Save(document, id); err != nil {
			log.Printf("save refreshed tokens: %v", err)
		}
	}
	return id.AccessToken, nil
}

// logout ends the session after the server refused its refresh with err,
// wiping auth.json too if it still holds that session (onDisk). An early
// renewal that is refused keeps the session: the access token is still
// valid, and a refresh it needs later decides. It returns err, or the error
// of wiping auth.json.
func (s *TokenSource) logout(f *flight, onDisk bool, err error) error {
	s.mu.Lock()
	keep := f.early
	if !keep {
		s.Identity = entity.Identity{}
	}
	s.mu.Unlock()
	if keep || !onDisk {
		return err
	}
	if saveErr := s.Store.Save(document, entity.Identity{}); saveErr != nil {
		return saveErr
	}
	return err
}

// grantToken is the token a refresh of id sends: the longer-lived of its
// tokens if it is not bound to a key (eG), else its refresh token.
func grantToken(id entity.Identity) string {
	if longer, _, ok := oauth.LongerLived(id.AccessToken, id.RefreshToken); ok {
		return longer
	}
	return id.RefreshToken
}

// keptRefresh is the refresh token kept after the refresh next of a session
// with refresh token old: the rotated one, else the longer-lived of the new
// access token and old if not bound to a key (tQ), else old.
func keptRefresh(next entity.Identity, old string) string {
	if next.RefreshToken != "" {
		return next.RefreshToken
	}
	if longer, _, ok := oauth.LongerLived(next.AccessToken, old); ok {
		return longer
	}
	return old
}

// lock takes the store lock, failing only if ctx ends. An unwritable store
// must not stop the refresh itself, so other errors leave it unlocked.
func (s *TokenSource) lock(ctx context.Context) (func(), error) {
	unlock, err := s.Store.Lock(ctx)
	switch {
	case err == nil:
		return unlock, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	}
	log.Printf("lock auth store: %v", err)
	return func() {}, nil
}

// reload adopts the tokens on disk if another process rotated them since this
// one loaded them. It returns the refresh token on disk, empty if none, and
// whether this process may save its tokens there: not if the disk belongs to a
// different account, which means the user logged in again elsewhere. This
// process then keeps using its own tokens but leaves the new login alone.
// The caller holds the store lock and s.mu.
func (s *TokenSource) reload() (onDisk string, persist bool) {
	var disk entity.Identity
	if err := s.Store.Load(document, &disk); err != nil {
		return "", true
	}
	if disk.RefreshToken == "" {
		// The user logged out, or another process was refused: saving a
		// refresh of the tokens in memory would undo that.
		s.Identity = entity.Identity{}
		return "", false
	}
	if !sameAccount(s.Identity, disk) {
		return disk.RefreshToken, false
	}
	if disk.RefreshToken != s.Identity.RefreshToken {
		s.Identity = disk
	}
	return disk.RefreshToken, true
}
