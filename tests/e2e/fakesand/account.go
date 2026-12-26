package fakesand

import (
	"fmt"
	"net/http"
	"strings"

	"connectrpc.com/connect"
)

// Calls of the user's account, for Fail.
const (
	Profile = "GetMe"
	Privacy = "GetUserPrivacyMode"
	Issue   = "IssueGrokBotUserComputerCredential"
)

// Revoke ends the login, as the user can do on the website: the backend
// refuses its tokens and credentials until the next login.
func (s *Server) Revoke() {
	s.mu.Lock()
	s.revoked = true
	s.mu.Unlock()
	s.DropWatch()
}

// Ended returns the access tokens whose sessions a logout ended.
func (s *Server) Ended() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ended...)
}

// userFailure returns the error a call of rpc with the user's token gets.
func (s *Server) userFailure(rpc string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revoked {
		return connect.NewError(connect.CodeUnauthenticated, nil)
	}
	return s.failure(rpc)
}

// logout ends a session as the desktop does: the access token alone, by POST.
func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if r.Method != http.MethodPost || !ok || r.Header.Get("User-Agent") != "undici" {
		s.t.Errorf("fakesand: logout %s %v", r.Method, r.Header)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.revoked {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	s.revoked, s.ended = true, append(s.ended, token)
}

// refresh refuses the tokens of a revoked login. No other test needs a
// refresh: the tokens of a login outlive them.
func (s *Server) refresh(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	revoked := s.revoked
	s.mu.Unlock()
	if !revoked {
		s.notFound(w, r)
		return
	}
	fmt.Fprint(w, `{"shouldLogout":true}`)
}
