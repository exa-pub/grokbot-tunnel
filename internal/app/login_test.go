package app

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/api/cli"
	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/instancelock"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/login"
	"github.com/exa-pub/grokbot-tunnel/tests/e2e/fakesand"
)

// logout runs Logout; no service of the test host is in reach of it.
func logout(t *testing.T) string {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(os.Getenv("HOME"), ".config"))
	return output(t, func(out *bytes.Buffer) error { return Logout(context.Background(), "", out) })
}

func defaultStore(t *testing.T) *staterepo.Store {
	t.Helper()
	store, err := staterepo.Default()
	require.NoError(t, err)
	return store
}

// logout removes everything secret of the account and ends the session, but
// keeps the computer's ID, so that a new login continues with the computer.
func TestLogout(t *testing.T) {
	cloud := loggedIn(t)
	store := defaultStore(t)
	identity, err := store.Identity()
	require.NoError(t, err)
	machine, err := store.Machine()
	require.NoError(t, err)
	require.NoError(t, store.Save("computer", entity.Credential{Credential: "secret"}))

	assert.Equal(t, "Logged out.\n", logout(t))
	assert.Equal(t, []string{identity.AccessToken}, cloud.Ended())
	_, err = store.Identity()
	require.ErrorIs(t, err, entity.ErrNotLoggedIn)
	var credential entity.Credential
	require.NoError(t, store.Load("computer", &credential))
	assert.Empty(t, credential)
	again, err := store.Machine()
	require.NoError(t, err)
	assert.Equal(t, machine, again)

	assert.Equal(t, "Not logged in.\n", logout(t))
	assert.Len(t, cloud.Ended(), 1)
}

// The login goes even if the server does not take the logout.
func TestLogoutOffline(t *testing.T) {
	loggedIn(t)
	t.Setenv("SAND_BACKEND_URL", "http://127.0.0.1:1")
	assert.Contains(t, logout(t), "did not confirm")
	_, err := defaultStore(t).Identity()
	require.ErrorIs(t, err, entity.ErrNotLoggedIn)
}

func TestLogoutOfRevokedLogin(t *testing.T) {
	cloud := loggedIn(t)
	store := defaultStore(t)
	identity, err := store.Identity()
	require.NoError(t, err)
	identity.AccessToken = "" // expired
	require.NoError(t, store.Save("auth", identity))
	cloud.Revoke()
	assert.Contains(t, logout(t), "already ended")
	assert.Empty(t, cloud.Ended())
}

// A connect in a terminal would go on with the login in memory.
func TestLogoutWhileConnected(t *testing.T) {
	cloud := loggedIn(t)
	store := defaultStore(t)
	release, err := instancelock.Claim(store.Dir, "connect", instancelock.Holder{PID: os.Getpid()})
	require.NoError(t, err)
	defer release()
	require.ErrorContains(t, Logout(context.Background(), "", io.Discard), "already running")
	_, err = store.Identity()
	require.NoError(t, err)
	assert.Empty(t, cloud.Ended())
}

// The browser login succeeded, but the profile did not load: the tokens are
// good and must not be lost, those of the previous account must be, and the
// tunnel runs with them.
func TestLoginWithoutProfile(t *testing.T) {
	store := testStore(t)
	t.Setenv("NOTIFY_SOCKET", "")
	cloud := fakesand.New(t)
	cloud.Setenv(t)
	require.NoError(t, store.Save("auth", entity.Identity{RefreshToken: "old", AuthID: "old", Email: "old@example.invalid"}))
	require.NoError(t, store.Save("computer", entity.Credential{Credential: "old", AccountScope: "old"}))
	cloud.Fail(fakesand.Profile, 1, connect.CodeUnavailable)
	opts := cli.LoginOptions{Options: login.Options{NoBrowser: true}}
	require.ErrorContains(t, Login(context.Background(), opts, io.Discard), "tokens saved; profile verification failed")

	identity, err := store.Identity()
	require.NoError(t, err)
	assert.NotEqual(t, "old", identity.RefreshToken)
	assert.NotEmpty(t, identity.AccessToken)
	assert.Empty(t, identity.Email)
	assert.NotEqual(t, "old", identity.AuthID)
	var credential entity.Credential
	require.NoError(t, store.Load("computer", &credential))
	assert.Empty(t, credential)
	status := output(t, func(out *bytes.Buffer) error { return Status(context.Background(), out) })
	assert.Contains(t, status, "logged in, profile not loaded")

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- Connect(ctx, cli.ConnectOptions{Root: t.TempDir(), Permission: "always"}) }()
	cloud.WaitWatching(5 * time.Second)
	cancel()
	require.NoError(t, <-done)

	require.NoError(t, Login(context.Background(), opts, io.Discard))
	identity, err = store.Identity()
	require.NoError(t, err)
	assert.Equal(t, fakesand.Email, identity.Email)
}
