package connectors

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	rpc "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1/aiserverv1connect"
	"github.com/exa-pub/grokbot-tunnel/tests/e2e/fakesand"
)

func newRegistry(t *testing.T) (*Registry, *fakesand.Server) {
	t.Helper()
	cloud := fakesand.New(t)
	return registryOf(cloud, "machine-1"), cloud
}

func registryOf(cloud *fakesand.Server, machine string) *Registry {
	return &Registry{
		Dashboard: rpc.NewDashboardServiceClient(http.DefaultClient, cloud.URL),
		Tools:     rpc.NewMcpToolServiceClient(http.DefaultClient, cloud.URL),
		MachineID: machine,
	}
}

func names(cloud *fakesand.Server) []string {
	return slices.Collect(maps.Keys(cloud.Connectors()))
}

// Sync touches this computer's rows only: neither the user's connectors nor
// those of another computer, whatever they look like.
func TestSyncLeavesOthersAlone(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r, cloud := newRegistry(t)
	foreign := map[string]string{
		"remote": `{"type":"http","url":"https://example.com/mcp","headers":{"Authorization":"<redacted>"}}`,
		"local":  `{"executionTarget":"desktop","machineId":"machine-1","type":"http","url":"http://localhost:3000/mcp"}`,
		"other":  `{"executionTarget":"desktop","machineId":"machine-2","type":"http","url":"http://localhost:1/grokbot-tunnel/machine-2/other"}`,
		"odd":    `{"url":5}`,
	}
	for name, config := range foreign {
		cloud.SetConnector(name, config)
	}
	require.NoError(t, r.Sync(ctx, []string{"a", "мой b"}, []string{"a", "мой b"}))
	assert.ElementsMatch(t, []string{"remote", "local", "other", "odd", "a", "мой b"}, names(cloud))
	// Neither a command nor anything else about the server is sent.
	assert.JSONEq(t, `{"executionTarget":"desktop","machineId":"machine-1","type":"http","url":"http://localhost:1/grokbot-tunnel/machine-1/a"}`,
		cloud.Connectors()["a"])

	require.NoError(t, r.Sync(ctx, []string{"a"}, []string{"a"}))
	assert.ElementsMatch(t, []string{"remote", "local", "other", "odd", "a"}, names(cloud))
	require.NoError(t, r.Remove(ctx, "remote"), "the name of another connector")
	require.NoError(t, r.Sync(ctx, nil, nil))
	assert.Equal(t, foreign, cloud.Connectors())
}

// Computers of one account can have servers of different names; a taken name
// is refused, unless it is our own.
func TestNameTaken(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r, cloud := newRegistry(t)
	require.NoError(t, r.Add(ctx, "a"))
	require.NoError(t, r.Add(ctx, "a"), "added by connect at the same time")
	err := registryOf(cloud, "machine-2").Add(ctx, "a")
	require.ErrorContains(t, err, `refused the connector "a": name taken`)
	assert.True(t, Refused(err))
	require.NoError(t, registryOf(cloud, "machine-2").Add(ctx, "b"))
}

// One failure does not keep the others from being done.
func TestSyncGoesOn(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r, cloud := newRegistry(t)
	require.NoError(t, r.Sync(ctx, []string{"old"}, []string{"old"}))
	cloud.SetConnector("taken", `{"url":"https://example.com"}`)
	cloud.Fail(fakesand.DeleteMcp, 1, connect.CodeUnavailable)
	err := r.Sync(ctx, []string{"taken", "new"}, []string{"taken", "new"})
	require.ErrorContains(t, err, "name taken")
	require.ErrorContains(t, err, `remove connector "old"`)
	assert.False(t, Refused(err), "the removal can be repeated")
	assert.Contains(t, cloud.Connectors(), "new")
	err = r.Sync(ctx, []string{"taken", "new"}, []string{"taken", "new"})
	assert.True(t, Refused(err), "%v", err)
	assert.NotContains(t, cloud.Connectors(), "old")

	// Without the list nothing is changed.
	cloud.Fail(fakesand.ListMcp, 1, connect.CodeUnavailable)
	require.Error(t, r.Sync(ctx, nil, nil))
	assert.Contains(t, cloud.Connectors(), "new")
}

// A row deleted by someone else meanwhile is deleted all the same.
func TestRemoveGone(t *testing.T) {
	t.Parallel()
	r, cloud := newRegistry(t)
	require.NoError(t, r.Add(context.Background(), "a"))
	cloud.Fail(fakesand.DeleteMcp, 1, connect.CodeNotFound)
	require.NoError(t, r.Remove(context.Background(), "a"))
}

func TestRefused(t *testing.T) {
	t.Parallel()
	refused := &RefusedError{Name: "a"}
	assert.True(t, Refused(errors.Join(refused, refused)))
	assert.False(t, Refused(errors.Join(refused, errors.New("x"))))
	assert.False(t, Refused(errors.New("x")))
}

// A name to keep is not added, and its connector is not removed.
func TestSyncKeeps(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	r, cloud := newRegistry(t)
	require.NoError(t, r.Add(ctx, "broken later"))
	require.NoError(t, r.Sync(ctx, []string{"a"}, []string{"a", "broken later", "never valid"}))
	assert.ElementsMatch(t, []string{"a", "broken later"}, names(cloud))
}
