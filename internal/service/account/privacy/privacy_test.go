package privacy

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/proto"

	"github.com/exa-pub/grokbot-tunnel/internal/adapter/sandapi"
	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	rpc "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1/aiserverv1connect"
)

func TestPrivacyLookupCacheAndFallback(t *testing.T) {
	calls := 0
	fail := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Header.Get("X-Ghost-Mode") != "true" {
			t.Error("mode lookup not private")
		}
		if fail {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "application/proto")
		b, _ := proto.Marshal(&aiserverv1.GetUserPrivacyModeResponse{PrivacyMode: aiserverv1.PrivacyMode_PRIVACY_MODE_USAGE_DATA_TRAINING_ALLOWED})
		w.Write(b)
	}))
	defer server.Close()
	mode := &Mode{}
	mode.Client = rpc.NewDashboardServiceClient(HTTP(sandapi.Transport{Base: http.DefaultTransport, Privacy: mode}), server.URL)
	for range 2 {
		if mode.Ghost(context.Background()) != "false" {
			t.Fatal("mode mode ignored")
		}
	}
	if calls != 1 {
		t.Fatal("cache failed", calls)
	}
	fail = true
	mode.mu.Lock()
	mode.expires = mode.expires.AddDate(-1, 0, 0)
	mode.mu.Unlock()
	if mode.Ghost(context.Background()) != "true" {
		t.Fatal("unsafe fallback")
	}
}

func TestPrivacyLookupRedirectDoesNotDeadlock(t *testing.T) {
	var lookups atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/GetUserPrivacyMode") {
			lookups.Add(1)
			http.Redirect(w, r, r.URL.Path, http.StatusTemporaryRedirect)
			return
		}
		if r.Header.Get("X-Ghost-Mode") != "true" {
			t.Error("redirected lookup did not fail closed")
		}
		w.Header().Set("Content-Type", "application/proto")
		b, _ := proto.Marshal(&aiserverv1.GetMeResponse{})
		w.Write(b)
	}))
	defer server.Close()
	mode := &Mode{}
	transport := sandapi.Transport{Base: http.DefaultTransport, Privacy: mode}
	mode.Client = rpc.NewDashboardServiceClient(HTTP(transport), server.URL)
	dashboard := rpc.NewDashboardServiceClient(&http.Client{Transport: transport}, server.URL)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := dashboard.GetMe(ctx, connect.NewRequest(&aiserverv1.GetMeRequest{})); err != nil {
		t.Fatal(err)
	}
	if lookups.Load() != 1 {
		t.Fatal("redirect followed", lookups.Load())
	}
}

// Like the desktop's Jxe, callers that come during a lookup wait for its
// result instead of falling back to ghost mode; one whose context ends
// first gets ghost mode on.
func TestPrivacyLookupConcurrentCallersWait(t *testing.T) {
	release := make(chan struct{})
	var lookups atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lookups.Add(1)
		<-release
		w.Header().Set("Content-Type", "application/proto")
		b, _ := proto.Marshal(&aiserverv1.GetUserPrivacyModeResponse{PrivacyMode: aiserverv1.PrivacyMode_PRIVACY_MODE_USAGE_DATA_TRAINING_ALLOWED})
		w.Write(b)
	}))
	defer server.Close()
	mode := &Mode{}
	mode.Client = rpc.NewDashboardServiceClient(HTTP(sandapi.Transport{Base: http.DefaultTransport}), server.URL)
	done := make(chan string, 4)
	for range cap(done) {
		go func() { done <- mode.Ghost(context.Background()) }()
	}
	for lookups.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if mode.Ghost(ctx) != "true" {
		t.Fatal("caller that gave up not private")
	}
	close(release)
	for range cap(done) {
		if got := <-done; got != "false" {
			t.Fatal("waiting caller got", got)
		}
	}
	if mode.Ghost(context.Background()) != "false" || lookups.Load() != 1 {
		t.Fatal("lookup not shared", lookups.Load())
	}
}

func TestPrivacyLookupTimeout(t *testing.T) {
	if privacyTimeout != 3*time.Second {
		t.Fatal(privacyTimeout)
	}
}
