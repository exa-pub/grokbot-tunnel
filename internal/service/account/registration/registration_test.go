package registration_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	rpc "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1/aiserverv1connect"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/registration"
)

type dashboard struct {
	rpc.UnimplementedDashboardServiceHandler
	got  *aiserverv1.RegisterSandMachineRequest
	fail bool
	// update is the last permission update; kept, if set, the mode the
	// server keeps instead of the one asked for.
	update *aiserverv1.UpdateSandMachineLocalToolPermissionRequest
	kept   string
	// machines are the account's computers.
	machines []*aiserverv1.SandMachine
}

func (d *dashboard) ListSandMachines(
	context.Context, *connect.Request[aiserverv1.ListSandMachinesRequest],
) (*connect.Response[aiserverv1.ListSandMachinesResponse], error) {
	if d.fail {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("down"))
	}
	return connect.NewResponse(&aiserverv1.ListSandMachinesResponse{Machines: d.machines}), nil
}

func (d *dashboard) UpdateSandMachineLocalToolPermission(
	_ context.Context, r *connect.Request[aiserverv1.UpdateSandMachineLocalToolPermissionRequest],
) (*connect.Response[aiserverv1.UpdateSandMachineLocalToolPermissionResponse], error) {
	d.update = r.Msg
	if d.fail {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("storage off"))
	}
	kept := r.Msg.GetLocalToolPermission()
	if d.kept != "" {
		kept = d.kept
	}
	return connect.NewResponse(&aiserverv1.UpdateSandMachineLocalToolPermissionResponse{
		Machine: &aiserverv1.SandMachine{MachineId: r.Msg.GetMachineId(), LocalToolPermission: &kept},
	}), nil
}

func (d *dashboard) RegisterSandMachine(
	_ context.Context, r *connect.Request[aiserverv1.RegisterSandMachineRequest],
) (*connect.Response[aiserverv1.RegisterSandMachineResponse], error) {
	d.got = r.Msg
	if d.fail {
		return nil, connect.NewError(connect.CodeUnavailable, errors.New("down"))
	}
	return connect.NewResponse(&aiserverv1.RegisterSandMachineResponse{}), nil
}

func TestRegister(t *testing.T) {
	d := &dashboard{}
	path, h := rpc.NewDashboardServiceHandler(d)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := rpc.NewDashboardServiceClient(srv.Client(), srv.URL)

	require.NoError(t, registration.Register(context.Background(), client, "box", entity.ModeAsk))
	assert.Equal(t, "box", d.got.GetLabel())
	assert.Equal(t, "ask", d.got.GetLocalToolPermission())

	d.fail = true
	err := registration.Register(context.Background(), client, "box", entity.ModeAsk)
	require.ErrorContains(t, err, "register computer: ")
	assert.Equal(t, connect.CodeUnavailable, connect.CodeOf(err))
}

// The permission set with --permission becomes the computer's in Grok Bot,
// like the desktop's update of a machine's permission; the server may keep
// a lower one, e.g. by a team ceiling.
func TestSetPermission(t *testing.T) {
	d := &dashboard{}
	path, h := rpc.NewDashboardServiceHandler(d)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := rpc.NewDashboardServiceClient(srv.Client(), srv.URL)

	kept, err := registration.SetPermission(context.Background(), client, "m1", entity.ModeNever)
	require.NoError(t, err)
	assert.Equal(t, entity.ModeNever, kept)
	assert.Equal(t, "m1", d.update.GetMachineId())
	assert.Equal(t, "never", d.update.GetLocalToolPermission())

	d.kept = "ask"
	kept, err = registration.SetPermission(context.Background(), client, "m1", entity.ModeAlways)
	require.NoError(t, err)
	assert.Equal(t, entity.ModeAsk, kept)

	d.kept = "sometimes"
	_, err = registration.SetPermission(context.Background(), client, "m1", entity.ModeAlways)
	require.ErrorContains(t, err, `unexpected mode "sometimes"`)

	d.fail = true
	_, err = registration.SetPermission(context.Background(), client, "m1", entity.ModeAlways)
	require.ErrorContains(t, err, "set the computer's permission in Grok Bot: ")
	assert.Equal(t, connect.CodePermissionDenied, connect.CodeOf(err))
}

// The permission is that of this computer, not of another one of the
// account, and an unknown one is an error rather than a guess.
func TestPermission(t *testing.T) {
	machine := func(id, mode string) *aiserverv1.SandMachine {
		return &aiserverv1.SandMachine{MachineId: id, LocalToolPermission: &mode}
	}
	d := &dashboard{machines: []*aiserverv1.SandMachine{
		machine("m0", "always"), machine("m1", "never"), {MachineId: "unset"}, machine("odd", "sometimes"),
	}}
	path, h := rpc.NewDashboardServiceHandler(d)
	mux := http.NewServeMux()
	mux.Handle(path, h)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	client := rpc.NewDashboardServiceClient(srv.Client(), srv.URL)
	for id, want := range map[string]entity.Mode{"m1": entity.ModeNever, "unset": "", "missing": ""} {
		mode, err := registration.Permission(context.Background(), client, id)
		require.NoError(t, err)
		assert.Equal(t, want, mode, id)
	}
	_, err := registration.Permission(context.Background(), client, "odd")
	require.ErrorContains(t, err, "sometimes")
	d.fail = true
	_, err = registration.Permission(context.Background(), client, "m1")
	require.ErrorContains(t, err, "read the computer's permission in Grok Bot: ")
}
