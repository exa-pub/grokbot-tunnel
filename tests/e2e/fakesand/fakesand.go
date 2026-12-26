// Package fakesand is an in-process stand-in for the Grok Bot backend: the
// login poll, the profile calls and the user-computer channel (watch, poll,
// submit). Integration and end-to-end tests point the CLI at it with
// SAND_BACKEND_URL. It checks the header profile of each channel the way the
// backend sees it and reports violations on the test.
package fakesand

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"

	agentv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/agent/v1"
	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	rpc "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1/aiserverv1connect"
)

// Account is the identity every login gets.
const (
	AccountID = "fixture-account"
	Email     = "test@example.invalid"
)

// Credential is the user-computer credential every computer is issued.
//
//nolint:gosec // a fake credential, not a secret
const Credential = "fixture-credential"

// Server is a running fake backend.
type Server struct {
	rpc.UnimplementedDashboardServiceHandler
	rpc.UnimplementedGrokBotServiceHandler
	rpc.UnimplementedMcpToolServiceHandler

	// URL is the base URL for SAND_BACKEND_URL.
	URL string
	// HoldConnected, if set before the CLI starts, holds back the connected
	// event of watch streams until it is closed.
	HoldConnected chan struct{}
	// ServerAuthoritative, if set before the CLI starts, is what issued
	// credentials say about who decides on permissions.
	ServerAuthoritative bool
	// NoStorage, if set before the CLI starts, is a privacy mode that keeps
	// Grok Bot from storing anything, such as a registered computer.
	NoStorage bool

	t       testing.TB
	mu      sync.Mutex
	queued  int // frames queued so far
	queue   []*aiserverv1.GrokBotUserComputerQueuedRequest
	frames  []*aiserverv1.GrokBotUserComputerResponseFrame
	changed chan struct{} // closed and replaced when frames or watchers change
	hello   *aiserverv1.GrokBotUserComputerHello
	// permissions are the modes set with UpdateSandMachineLocalToolPermission.
	permissions []string
	// chosen is the permission Grok Bot keeps for the computer.
	chosen string
	// unknown are the paths of requests no handler serves.
	unknown []string
	// intents are the DPoP key thumbprints of login intents, by login.
	intents map[string]string
	// calls are the calls of the user-computer channel, failures the codes
	// the next calls of an RPC fail with.
	calls    []Call
	failures map[string][]connect.Code
	drop     chan struct{} // closed and replaced to end the watch streams
	watches  int
	notify   []chan struct{} // one per open watch stream
	// connectors are the account's MCP servers by name, lastID the last
	// server ID given.
	connectors map[string]connector
	lastID     int64
	// revoked is set while the login is not valid, ended are the access
	// tokens whose sessions were ended by a logout.
	revoked bool
	ended   []string
}

// New starts a fake backend that stops when the test ends.
func New(t testing.TB) *Server {
	t.Helper()
	return Listen(t, "127.0.0.1:0")
}

// Listen is New at addr, for a CLI that already knows its backend.
func Listen(t testing.TB, addr string) *Server {
	t.Helper()
	l, err := new(net.ListenConfig).Listen(context.Background(), "tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{t: t, changed: make(chan struct{}), drop: make(chan struct{})}
	mux := http.NewServeMux()
	path, handler := rpc.NewDashboardServiceHandler(s)
	mux.Handle(path, handler)
	path, handler = rpc.NewGrokBotServiceHandler(s)
	mux.Handle(path, handler)
	path, handler = rpc.NewMcpToolServiceHandler(s)
	mux.Handle(path, handler)
	mux.HandleFunc("/auth/login_intent", s.loginIntent)
	mux.HandleFunc("/auth/poll", s.authPoll)
	mux.HandleFunc("/auth/logout", s.logout)
	mux.HandleFunc("/oauth/token", s.refresh)
	mux.HandleFunc("/", s.notFound)
	srv := httptest.NewUnstartedServer(mux)
	srv.Listener.Close()
	srv.Listener = l
	srv.Start()
	t.Cleanup(srv.Close)
	s.URL = srv.URL
	return s
}

// Env returns the environment that points the CLI at s.
func (s *Server) Env() []string {
	// The production auth flow: its logins are bound to a DPoP key.
	return []string{
		"SAND_BACKEND_URL=" + s.URL, "SAND_CURSOR_WEBSITE_URL=https://example.invalid",
		"SAND_DEV_AUTH_FLOW=0",
	}
}

// Setenv points the CLI in this process at s for the duration of the test.
func (s *Server) Setenv(t testing.TB) {
	t.Helper()
	for _, kv := range s.Env() {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
}

// Enqueue queues request frames for the next poll and notifies open watch
// streams.
func (s *Server) Enqueue(frames ...*aiserverv1.GrokBotUserComputerRequestFrame) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, f := range frames {
		// The backend gives every queued frame an ID of its own: a cancel
		// has the request ID of what it cancels.
		s.queued++
		id := fmt.Sprintf("q%d-%s", s.queued, f.RequestId)
		s.queue = append(s.queue, &aiserverv1.GrokBotUserComputerQueuedRequest{Id: id, Frame: f})
	}
	for _, c := range s.notify {
		select {
		case c <- struct{}{}:
		default:
		}
	}
}

// Wait returns the submitted response frames once done accepts them, or
// fails the test after timeout.
func (s *Server) Wait(
	timeout time.Duration, done func([]*aiserverv1.GrokBotUserComputerResponseFrame) bool,
) []*aiserverv1.GrokBotUserComputerResponseFrame {
	s.t.Helper()
	frames, ok := s.Await(timeout, done)
	if !ok {
		s.t.Fatalf("fakesand: condition not met within %v; %d frames submitted", timeout, len(frames))
	}
	return frames
}

// Await returns the submitted response frames once done accepts them, or the
// frames submitted so far and false after timeout.
func (s *Server) Await(
	timeout time.Duration, done func([]*aiserverv1.GrokBotUserComputerResponseFrame) bool,
) ([]*aiserverv1.GrokBotUserComputerResponseFrame, bool) {
	deadline := time.After(timeout)
	for {
		s.mu.Lock()
		frames, changed := append([]*aiserverv1.GrokBotUserComputerResponseFrame(nil), s.frames...), s.changed
		s.mu.Unlock()
		if done(frames) {
			return frames, true
		}
		select {
		case <-changed:
		case <-deadline:
			return frames, false
		}
	}
}

// Unknown returns the paths of the requests the fake backend does not serve,
// in the order they came.
func (s *Server) Unknown() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.unknown...)
}

// Hello returns the hello of the last watch stream, nil before the first.
func (s *Server) Hello() *aiserverv1.GrokBotUserComputerHello {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.hello
}

// WaitWatching waits until the CLI has a watch stream open.
func (s *Server) WaitWatching(timeout time.Duration) {
	s.t.Helper()
	deadline := time.After(timeout)
	for {
		s.mu.Lock()
		watching, changed := s.watches > 0, s.changed
		s.mu.Unlock()
		if watching {
			return
		}
		select {
		case <-changed:
		case <-deadline:
			s.t.Fatalf("fakesand: no watch stream within %v", timeout)
		}
	}
}

// Exec returns an exec request frame carrying an agent.v1.ExecServerMessage
// in protojson.
func Exec(requestID, serverMessageJSON string) *aiserverv1.GrokBotUserComputerRequestFrame {
	return &aiserverv1.GrokBotUserComputerRequestFrame{RequestId: requestID, Frame: &aiserverv1.GrokBotUserComputerRequestFrame_Exec{
		Exec: &aiserverv1.GrokBotUserComputerExec{ServerMessageJson: serverMessageJSON},
	}}
}

// Upload returns a request frame that writes data to path.
func Upload(requestID, path string, data []byte) *aiserverv1.GrokBotUserComputerRequestFrame {
	return &aiserverv1.GrokBotUserComputerRequestFrame{RequestId: requestID, Frame: &aiserverv1.GrokBotUserComputerRequestFrame_Upload{
		Upload: &aiserverv1.GrokBotUserComputerUpload{Path: path, Data: data},
	}}
}

// Download returns a request frame that reads path.
func Download(requestID, path string) *aiserverv1.GrokBotUserComputerRequestFrame {
	return &aiserverv1.GrokBotUserComputerRequestFrame{RequestId: requestID, Frame: &aiserverv1.GrokBotUserComputerRequestFrame_Download{
		Download: &aiserverv1.GrokBotUserComputerDownload{Path: path},
	}}
}

// Client decodes the exec client message of f, or returns nil.
func Client(f *aiserverv1.GrokBotUserComputerResponseFrame) *agentv1.ExecClientMessage {
	if f.GetClient() == nil {
		return nil
	}
	msg := &agentv1.ExecClientMessage{}
	if protojson.Unmarshal([]byte(f.GetClient().MessageJson), msg) != nil {
		return nil
	}
	return msg
}

// Control decodes the exec control message of f, or returns nil.
func Control(f *aiserverv1.GrokBotUserComputerResponseFrame) *agentv1.ExecClientControlMessage {
	if f.GetControl() == nil {
		return nil
	}
	msg := &agentv1.ExecClientControlMessage{}
	if protojson.Unmarshal([]byte(f.GetControl().MessageJson), msg) != nil {
		return nil
	}
	return msg
}

func (s *Server) GetMe(
	_ context.Context, r *connect.Request[aiserverv1.GetMeRequest],
) (*connect.Response[aiserverv1.GetMeResponse], error) {
	if !strings.HasPrefix(r.Header().Get("Authorization"), "Bearer ") {
		s.t.Error("fakesand: profile bearer missing")
	}
	if err := s.userFailure(Profile); err != nil {
		return nil, err
	}
	email := Email
	return connect.NewResponse(&aiserverv1.GetMeResponse{AuthId: AccountID, Email: &email}), nil
}

func (s *Server) GetUserPrivacyMode(
	context.Context, *connect.Request[aiserverv1.GetUserPrivacyModeRequest],
) (*connect.Response[aiserverv1.GetUserPrivacyModeResponse], error) {
	if err := s.userFailure(Privacy); err != nil {
		return nil, err
	}
	mode := aiserverv1.PrivacyMode_PRIVACY_MODE_NO_TRAINING
	if s.NoStorage {
		mode = aiserverv1.PrivacyMode_PRIVACY_MODE_NO_STORAGE
	}
	return connect.NewResponse(&aiserverv1.GetUserPrivacyModeResponse{PrivacyMode: mode}), nil
}

func (s *Server) RegisterSandMachine(
	_ context.Context, r *connect.Request[aiserverv1.RegisterSandMachineRequest],
) (*connect.Response[aiserverv1.RegisterSandMachineResponse], error) {
	if r.Header().Get("X-Cursor-Checksum") == "" {
		s.t.Error("fakesand: registration checksum missing")
	}
	if s.NoStorage {
		s.t.Error("fakesand: computer registered against the privacy mode")
	}
	s.mu.Lock()
	if s.chosen == "" { // later registrations do not change it
		s.chosen = r.Msg.GetLocalToolPermission()
	}
	s.mu.Unlock()
	return connect.NewResponse(&aiserverv1.RegisterSandMachineResponse{}), nil
}

// ChoosePermission sets the computer's permission as the user does in Grok
// Bot's settings.
func (s *Server) ChoosePermission(mode string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.chosen = mode
}

// ListSandMachines lists the calling computer, by the ID in its checksum,
// and another one.
func (s *Server) ListSandMachines(
	_ context.Context, r *connect.Request[aiserverv1.ListSandMachinesRequest],
) (*connect.Response[aiserverv1.ListSandMachinesResponse], error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.failure(ListMachines); err != nil {
		return nil, err
	}
	const stamp = 8 // characters of the time before the ID
	checksum := r.Header().Get("X-Cursor-Checksum")
	if len(checksum) <= stamp {
		return nil, connect.NewError(connect.CodeInvalidArgument, nil)
	}
	other, chosen := "always", s.chosen
	return connect.NewResponse(&aiserverv1.ListSandMachinesResponse{Machines: []*aiserverv1.SandMachine{
		{MachineId: "another-computer", LocalToolPermission: &other},
		{MachineId: checksum[stamp:], LocalToolPermission: &chosen},
	}}), nil
}

func (s *Server) UpdateSandMachineLocalToolPermission(
	_ context.Context, r *connect.Request[aiserverv1.UpdateSandMachineLocalToolPermissionRequest],
) (*connect.Response[aiserverv1.UpdateSandMachineLocalToolPermissionResponse], error) {
	if r.Msg.GetMachineId() == "" {
		s.t.Error("fakesand: permission update without machine id")
	}
	s.mu.Lock()
	s.permissions = append(s.permissions, r.Msg.GetLocalToolPermission())
	s.chosen = r.Msg.GetLocalToolPermission()
	s.mu.Unlock()
	mode := r.Msg.GetLocalToolPermission()
	return connect.NewResponse(&aiserverv1.UpdateSandMachineLocalToolPermissionResponse{
		Machine: &aiserverv1.SandMachine{MachineId: r.Msg.GetMachineId(), LocalToolPermission: &mode},
	}), nil
}

// Permissions returns the modes set as the computer's permission so far.
func (s *Server) Permissions() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.permissions...)
}

func (s *Server) IssueGrokBotUserComputerCredential(
	context.Context, *connect.Request[aiserverv1.IssueGrokBotUserComputerCredentialRequest],
) (*connect.Response[aiserverv1.IssueGrokBotUserComputerCredentialResponse], error) {
	if err := s.userFailure(Issue); err != nil {
		return nil, err
	}
	return connect.NewResponse(&aiserverv1.IssueGrokBotUserComputerCredentialResponse{
		Credential: Credential, ExpiresAtMs: time.Now().Add(time.Hour).UnixMilli(),
		ServerAuthoritative: s.ServerAuthoritative,
	}), nil
}

// WatchGrokBotUserComputerRequests sends connected, then notify whenever a
// request is enqueued. The credential channel must not carry account headers.
func (s *Server) WatchGrokBotUserComputerRequests(
	ctx context.Context,
	r *connect.Request[aiserverv1.WatchGrokBotUserComputerRequestsRequest],
	stream *connect.ServerStream[aiserverv1.WatchGrokBotUserComputerRequestsEvent],
) error {
	for _, key := range []string{"Authorization", "X-Cursor-Checksum", "X-Ghost-Mode", "X-Request-Id"} {
		if r.Header().Get(key) != "" {
			s.t.Error("fakesand: credential channel header", key)
		}
	}
	if r.Header().Get("X-Sand-Box-Namespace") != "prod" {
		s.t.Error("fakesand: namespace missing")
	}
	if err := s.enter(Watch, r.Header(), r.Msg); err != nil {
		return err
	}
	notify, drop := s.watching(r.Msg.GetHello())
	defer s.watched(notify)
	if s.HoldConnected != nil {
		select {
		case <-s.HoldConnected:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	connected := &aiserverv1.WatchGrokBotUserComputerRequestsEvent_Connected{Connected: &aiserverv1.WatchGrokBotUserComputerConnected{}}
	if err := stream.Send(&aiserverv1.WatchGrokBotUserComputerRequestsEvent{Event: connected}); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-drop:
			return connect.NewError(connect.CodeUnavailable, nil)
		case <-notify:
			ev := &aiserverv1.WatchGrokBotUserComputerRequestsEvent_Notify{Notify: &aiserverv1.WatchGrokBotUserComputerNotify{}}
			if err := stream.Send(&aiserverv1.WatchGrokBotUserComputerRequestsEvent{Event: ev}); err != nil {
				return err
			}
		}
	}
}

// PollGrokBotUserComputerRequests hands out every queued request once, up
// to the limit of the call.
func (s *Server) PollGrokBotUserComputerRequests(
	_ context.Context, r *connect.Request[aiserverv1.PollGrokBotUserComputerRequestsRequest],
) (*connect.Response[aiserverv1.PollGrokBotUserComputerRequestsResponse], error) {
	if err := s.enter(Poll, r.Header(), r.Msg); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.queue)
	if limit := int(r.Msg.GetLimit()); limit > 0 && limit < n {
		n = limit
	}
	out := &aiserverv1.PollGrokBotUserComputerRequestsResponse{Requests: s.queue[:n]}
	s.queue = s.queue[n:]
	return connect.NewResponse(out), nil
}

// SubmitGrokBotUserComputerResponses records the frames and accepts all of
// them.
func (s *Server) SubmitGrokBotUserComputerResponses(
	_ context.Context, r *connect.Request[aiserverv1.SubmitGrokBotUserComputerResponsesRequest],
) (*connect.Response[aiserverv1.SubmitGrokBotUserComputerResponsesResponse], error) {
	if err := s.enter(Submit, r.Header(), r.Msg); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.frames = append(s.frames, r.Msg.Frames...)
	s.signal()
	return connect.NewResponse(&aiserverv1.SubmitGrokBotUserComputerResponsesResponse{
		AcceptedCount: uint32(len(r.Msg.Frames)), //nolint:gosec // bounded by the request size
	}), nil
}

// WithdrawGrokBotUserComputerPresence accepts every withdrawal.
func (s *Server) WithdrawGrokBotUserComputerPresence(
	_ context.Context, r *connect.Request[aiserverv1.WithdrawGrokBotUserComputerPresenceRequest],
) (*connect.Response[aiserverv1.WithdrawGrokBotUserComputerPresenceResponse], error) {
	if err := s.enter(Withdraw, r.Header(), r.Msg); err != nil {
		return nil, err
	}
	return connect.NewResponse(&aiserverv1.WithdrawGrokBotUserComputerPresenceResponse{Withdrawn: true}), nil
}

// watching registers a watch stream and returns the channels that tell it
// of a queued request and of the end of all streams.
func (s *Server) watching(hello *aiserverv1.GrokBotUserComputerHello) (notify chan struct{}, drop <-chan struct{}) {
	notify = make(chan struct{}, 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hello = hello
	s.notify = append(s.notify, notify)
	s.watches++
	s.signal()
	return notify, s.drop
}

// watched removes a watch stream that ended.
func (s *Server) watched(notify chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, c := range s.notify {
		if c == notify {
			s.notify = append(s.notify[:i], s.notify[i+1:]...)
			break
		}
	}
	s.watches--
	s.signal()
}

// signal wakes Wait; s.mu must be held.
func (s *Server) signal() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// loginIntent registers a login bound to a DPoP key, as the backend does
// for the desktop since 1.3.
func (s *Server) loginIntent(w http.ResponseWriter, r *http.Request) {
	var v struct {
		UUID, Challenge, DeviceName, Platform string
		Jkt                                   string `json:"dpop_jkt"`
	}
	if r.Method != http.MethodPost || r.Header.Get("User-Agent") != "undici" || json.NewDecoder(r.Body).Decode(&v) != nil ||
		v.UUID == "" || v.Challenge == "" || v.DeviceName == "" || v.Platform != "linux" || v.Jkt == "" {
		s.t.Errorf("fakesand: login intent %s %v %+v", r.Method, r.Header, v)
		http.Error(w, "bad intent", http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	if s.intents == nil {
		s.intents = map[string]string{}
	}
	s.intents[v.UUID] = v.Jkt
	s.mu.Unlock()
	fmt.Fprint(w, `{"shortCode":"ABCD-1234"}`)
}

// authPoll completes every login at once, with the header profile of the
// desktop's fetch. A login with an intent is polled by POST with a DPoP
// proof of its key, and gets tokens bound to it.
func (s *Server) authPoll(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("User-Agent") != "undici" || r.Header.Get("Content-Type") != "application/json" {
		s.t.Errorf("fakesand: auth header profile %v", r.Header)
	}
	refresh := "fixture-refresh"
	if r.Method == http.MethodPost {
		var v struct{ UUID, Verifier string }
		if err := json.NewDecoder(r.Body).Decode(&v); err != nil || v.Verifier == "" {
			s.t.Errorf("fakesand: poll body %v", err)
		}
		s.mu.Lock()
		jkt := s.intents[v.UUID]
		s.mu.Unlock()
		if err := checkProof(r.Header.Get("DPoP"), http.MethodPost, "http://"+r.Host+r.URL.Path, jkt); err != nil {
			s.t.Errorf("fakesand: DPoP proof: %v", err)
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"invalid_dpop_proof"}`)
			return
		}
		refresh = "session_rt_fixture"
	}
	s.mu.Lock()
	s.revoked = false
	s.mu.Unlock()
	claims := fmt.Sprintf(`{"exp":%d,"sub":%q}`, time.Now().Add(time.Hour).Unix(), AccountID)
	token := "fixture." + base64.RawURLEncoding.EncodeToString([]byte(claims)) + ".signature"
	if err := json.NewEncoder(w).Encode(map[string]string{
		"accessToken": token, "refreshToken": refresh, "authId": AccountID,
	}); err != nil {
		s.t.Error(err)
	}
}

// checkProof verifies a DPoP proof (RFC 9449) for a request: its signature
// by the key in its header, whose thumbprint is jkt, and its claims.
func checkProof(proof, method, target, jkt string) error {
	parts := strings.Split(proof, ".")
	if len(parts) != 3 {
		return fmt.Errorf("not a JWT: %q", proof)
	}
	var header struct {
		Typ, Alg string
		Jwk      struct{ Kty, Crv, X, Y string }
	}
	var claims struct {
		Jti, Htm, Htu string
		Iat           int64
	}
	if err := decodeSegment(parts[0], &header); err != nil {
		return err
	}
	if err := decodeSegment(parts[1], &claims); err != nil {
		return err
	}
	thumb, err := json.Marshal(map[string]string{"crv": header.Jwk.Crv, "kty": header.Jwk.Kty, "x": header.Jwk.X, "y": header.Jwk.Y})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(thumb)
	switch {
	case header.Typ != "dpop+jwt" || header.Alg != "ES256" || header.Jwk.Kty != "EC" || header.Jwk.Crv != "P-256":
		return fmt.Errorf("header %+v", header)
	case base64.RawURLEncoding.EncodeToString(sum[:]) != jkt:
		return fmt.Errorf("key %+v is not the intent's %q", header.Jwk, jkt)
	case claims.Jti == "" || claims.Htm != method || claims.Htu != target || time.Since(time.Unix(claims.Iat, 0)).Abs() > time.Minute:
		return fmt.Errorf("claims %+v, want %s %s", claims, method, target)
	}
	return checkSignature(parts, header.Jwk.X, header.Jwk.Y)
}

// checkSignature verifies the ES256 signature of a JWT by the P-256 key at
// x, y.
func checkSignature(parts []string, x64, y64 string) error {
	x, errX := base64.RawURLEncoding.DecodeString(x64)
	y, errY := base64.RawURLEncoding.DecodeString(y64)
	sig, errS := base64.RawURLEncoding.DecodeString(parts[2])
	if err := errors.Join(errX, errY, errS); err != nil || len(sig) != 64 {
		return fmt.Errorf("encoding: %w", err)
	}
	pub := &ecdsa.PublicKey{Curve: elliptic.P256(), X: new(big.Int).SetBytes(x), Y: new(big.Int).SetBytes(y)}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		return errors.New("bad signature")
	}
	return nil
}

func decodeSegment(seg string, v any) error {
	b, err := base64.RawURLEncoding.DecodeString(seg)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// notFound records a request no handler serves.
func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.unknown = append(s.unknown, r.Method+" "+r.URL.Path)
	s.mu.Unlock()
	http.NotFound(w, r)
}
