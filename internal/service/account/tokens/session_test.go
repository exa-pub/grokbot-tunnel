package tokens

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
)

// A new login waits for a refresh of another process, which would overwrite
// it otherwise, and removes what belongs to the old account before anybody
// else gets the lock.
func TestSessionReplace(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := &staterepo.Store{Dir: t.TempDir()}
	old, next := entity.Identity{RefreshToken: "old", AuthID: "a"}, entity.Identity{RefreshToken: "new", AuthID: "b"}
	require.NoError(t, store.Save(document, old))
	locked := false
	s := Session{Store: store, OnReplace: func() error {
		short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
		defer cancel()
		unlock, err := store.Lock(short)
		if locked = err != nil; !locked {
			unlock()
		}
		return nil
	}}
	previous, err := s.Replace(ctx, next)
	require.NoError(t, err)
	assert.Equal(t, old, previous)
	assert.True(t, locked, "the lock was free while the old account was removed")

	unlock, err := store.Lock(ctx) // a refresh in another process
	require.NoError(t, err)
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	_, err = s.Replace(short, old)
	require.Error(t, err)
	require.Error(t, s.Update(short, old))
	unlock()
	saved, err := store.Identity()
	require.NoError(t, err)
	assert.Equal(t, next, saved)

	next.Email = "e"
	require.NoError(t, s.Update(ctx, next))
	saved, err = store.Identity()
	require.NoError(t, err)
	assert.Equal(t, next, saved)

	s.OnReplace = func() error { return errors.New("disk full") }
	_, err = s.Replace(ctx, old)
	require.ErrorContains(t, err, "disk full")
}

// A tunnel that still runs after a logout must not bring the login back with
// its next refresh.
func TestRefreshAfterLogout(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store := &staterepo.Store{Dir: t.TempDir()}
	id := entity.Identity{RefreshToken: "r", AuthID: "a"}
	require.NoError(t, store.Save(document, id))
	running := &TokenSource{Store: store, Base: "http://unused.invalid", Identity: id}
	_, err := Session{Store: store}.Replace(ctx, entity.Identity{})
	require.NoError(t, err)
	_, err = running.Token(ctx, false)
	require.ErrorIs(t, err, entity.ErrNotLoggedIn)
	_, err = store.Identity()
	require.ErrorIs(t, err, entity.ErrNotLoggedIn)
}
