package privacy_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	rpc "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1/aiserverv1connect"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/privacy"
)

type dashboard struct {
	rpc.UnimplementedDashboardServiceHandler
	mode aiserverv1.PrivacyMode
	fail bool
	got  *aiserverv1.GetUserPrivacyModeRequest
}

func (d *dashboard) GetUserPrivacyMode(
	_ context.Context, r *connect.Request[aiserverv1.GetUserPrivacyModeRequest],
) (*connect.Response[aiserverv1.GetUserPrivacyModeResponse], error) {
	d.got = r.Msg
	if d.fail {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("down"))
	}
	return connect.NewResponse(&aiserverv1.GetUserPrivacyModeResponse{PrivacyMode: d.mode}), nil
}

// Like the desktop, storage is allowed only by the privacy mode of the
// selected team; a team is named only by a positive ID.
func TestStorageAllowed(t *testing.T) {
	d := &dashboard{}
	path, h := rpc.NewDashboardServiceHandler(d)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := rpc.NewDashboardServiceClient(srv.Client(), srv.URL)

	for mode, want := range map[aiserverv1.PrivacyMode]bool{
		aiserverv1.PrivacyMode_PRIVACY_MODE_UNSPECIFIED:                     false,
		aiserverv1.PrivacyMode_PRIVACY_MODE_NO_STORAGE:                      false,
		aiserverv1.PrivacyMode_PRIVACY_MODE_NO_TRAINING:                     true,
		aiserverv1.PrivacyMode_PRIVACY_MODE_USAGE_DATA_TRAINING_ALLOWED:     true,
		aiserverv1.PrivacyMode_PRIVACY_MODE_USAGE_CODEBASE_TRAINING_ALLOWED: true,
	} {
		d.mode = mode
		allowed, err := privacy.StorageAllowed(context.Background(), client, "7")
		require.NoError(t, err, mode)
		assert.Equal(t, want, allowed, mode)
		assert.Equal(t, int32(7), d.got.GetTeamId())
	}
	for _, team := range []string{"", "0", "-1", "x"} {
		_, err := privacy.StorageAllowed(context.Background(), client, team)
		require.NoError(t, err)
		assert.Nil(t, d.got.TeamId, team)
	}
	d.fail = true
	allowed, err := privacy.StorageAllowed(context.Background(), client, "")
	require.ErrorContains(t, err, "check the account's privacy mode: ")
	assert.False(t, allowed)
}
