package tokens

import (
	"context"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
)

// document is the store's document with the user's identity and tokens. Only
// this package writes it.
const document = "auth"

// Session is the saved login of this computer, for the commands that change
// it. It holds the store lock while it writes, so that a token refresh in
// another process cannot overwrite the new login.
type Session struct {
	Store *staterepo.Store
	// OnReplace, if set, is called by Replace under the same lock to remove
	// what belongs to the previous account.
	OnReplace func() error
}

// Replace saves identity as a new login and returns the one it replaces,
// empty if there was none.
func (s Session) Replace(ctx context.Context, identity entity.Identity) (previous entity.Identity, err error) {
	unlock, err := s.Store.Lock(ctx)
	if err != nil {
		return entity.Identity{}, err
	}
	defer unlock()
	if s.Store.Load(document, &previous) != nil {
		previous = entity.Identity{}
	}
	if err = s.Store.Save(document, identity); err != nil || s.OnReplace == nil {
		return previous, err
	}
	return previous, s.OnReplace()
}

// Update saves identity, the present login with what became known of it.
func (s Session) Update(ctx context.Context, identity entity.Identity) error {
	unlock, err := s.Store.Lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return s.Store.Save(document, identity)
}
