package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/service/install"
	"github.com/exa-pub/grokbot-tunnel/internal/service/selfupdate"
)

// recorder is an App that records the options it gets.
type recorder struct {
	connect ConnectOptions
	install install.Options
	added   McpAddOptions
	calls   []string
}

func (r *recorder) Login(context.Context, LoginOptions, io.Writer) error { return nil }

func (r *recorder) Logout(_ context.Context, version string, _ io.Writer) error {
	return r.called("logout " + version)
}

func (r *recorder) Connect(_ context.Context, opts ConnectOptions) error {
	r.connect = opts
	return nil
}

func (r *recorder) Install(_ context.Context, opts install.Options, _ io.Writer) error {
	r.install = opts
	return nil
}

func (r *recorder) Uninstall(context.Context, io.Writer) error { return nil }

func (r *recorder) Update(context.Context, selfupdate.Options, io.Writer) error { return nil }

func (r *recorder) Status(context.Context, io.Writer) error { return r.called("status") }

func (r *recorder) AddMcp(_ context.Context, opts McpAddOptions, _ io.Writer) error {
	r.added = opts
	return r.called("add")
}

func (r *recorder) RemoveMcp(_ context.Context, opts McpOptions, _ io.Writer) error {
	return r.called("remove " + opts.Name)
}

func (r *recorder) ListMcp(context.Context, io.Writer) error { return r.called("list") }

func (r *recorder) GetMcp(_ context.Context, opts McpOptions, _ io.Writer) error {
	return r.called("get " + opts.Name)
}

func (r *recorder) called(what string) error {
	r.calls = append(r.calls, what)
	return nil
}

// --label is trimmed and cut to 100 code points, like the desktop's label.
func TestLabelNormalized(t *testing.T) {
	long := strings.Repeat("ж", 120)
	for _, args := range [][]string{
		{"connect", "--label", "  my box "},
		{"install", "--permission", "always", "--label", "  my box "},
		{"connect", "--label", long},
	} {
		r := &recorder{}
		if err := Execute(context.Background(), args, r); err != nil {
			t.Fatal(err)
		}
		want := "my box"
		if args[len(args)-1] == long {
			want = strings.Repeat("ж", 100)
		}
		if got := r.connect.Label + r.install.Label; got != want {
			t.Errorf("%v: got %q, want %q", args, got, want)
		}
	}
}

// --permission app is the way back to the choice in Grok Bot: connect takes
// it like no flag at all, install as a flag given, so that it does not keep
// the permission of the installed service.
func TestPermissionApp(t *testing.T) {
	r := &recorder{}
	for _, args := range [][]string{{"connect"}, {"connect", "--permission", "app"}} {
		if err := Execute(context.Background(), args, r); err != nil || r.connect.PermissionSet || r.connect.Permission != "ask" {
			t.Errorf("%v: %+v, %v", args, r.connect, err)
		}
	}
	for args, given := range map[string]bool{"install": false, "install --permission app": true, "install --reset": false} {
		r := &recorder{}
		if err := Execute(context.Background(), strings.Fields(args), r); err != nil {
			t.Fatal(err)
		}
		if r.install.Permission != "" || r.install.Given("permission") != given || r.install.Reset != strings.Contains(args, "--reset") {
			t.Errorf("%s: %+v", args, r.install)
		}
	}
}

func TestLogoutCommand(t *testing.T) {
	r := &recorder{}
	if err := Execute(context.Background(), []string{"logout", "--client-version", "1.2.3"}, r); err != nil || r.calls[0] != "logout 1.2.3" {
		t.Fatal(r.calls, err)
	}
}

func TestExitCode(t *testing.T) {
	for err, want := range map[error]int{
		errors.New("boom"):                           1,
		entity.ErrNotLoggedIn:                        78,
		fmt.Errorf("register: %w", entity.ErrLogout): 78,
	} {
		if got := ExitCode(err); got != want {
			t.Errorf("ExitCode(%v) = %d, want %d", err, got, want)
		}
	}
}
