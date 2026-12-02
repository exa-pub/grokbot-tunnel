package app

import (
	"net/http"
	"testing"

	"github.com/exa-pub/grokbot-tunnel/internal/adapter/sandapi"
)

// Like the desktop's clients, auth REST and RPC speak only HTTP/1.1.
func TestClientsSpeakHTTP1(t *testing.T) {
	testStore(t)
	e, err := newEnv("")
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*http.Client{"rest": e.rest, "computer": e.computer, "rpc": e.rpc} {
		st, ok := c.Transport.(sandapi.Transport)
		if !ok {
			t.Fatalf("%s: %T", name, c.Transport)
		}
		base, ok := st.Base.(*http.Transport)
		if !ok || base.Protocols == nil || base.Protocols.HTTP2() || !base.Protocols.HTTP1() || base.ForceAttemptHTTP2 {
			t.Fatalf("%s: %+v", name, st.Base)
		}
	}
}

// The auth flow follows the backend and SAND_DEV_AUTH_FLOW, and the login
// page the flow, as in the desktop's devAuthFlowOf and cI.
func TestAuthFlow(t *testing.T) {
	for _, tc := range []struct {
		backend, override, website string
		dev                        bool
	}{
		{"", "", "https://cursor.com", false},
		{"http://localhost:4000", "", "https://localhost:4443", true},
		{"http://localhost:4000", "0", "https://cursor.com", false},
		{"", "true", "https://localhost:4443", true},
	} {
		t.Setenv("SAND_BACKEND_URL", tc.backend)
		t.Setenv("SAND_DEV_AUTH_FLOW", tc.override)
		t.Setenv("SAND_CURSOR_WEBSITE_URL", "")
		t.Setenv("CURSOR_WEBSITE_URL", "")
		if dev := devAuthFlow(backendURL()); dev != tc.dev || websiteURL(dev) != tc.website {
			t.Errorf("%+v: got %v, %s", tc, dev, websiteURL(dev))
		}
	}
	t.Setenv("SAND_CURSOR_WEBSITE_URL", "https://site.example/")
	if got := websiteURL(true); got != "https://site.example" {
		t.Fatal(got)
	}
}
