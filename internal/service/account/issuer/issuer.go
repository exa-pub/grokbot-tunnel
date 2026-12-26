// Package issuer issues the credential of this computer for the
// user-computer channel with the user's account and caches it across
// restarts. The channel gets the credential only, never the user's tokens.
package issuer

import (
	"context"
	"log"
	"time"

	"connectrpc.com/connect"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	aiserverv1 "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1"
	rpc "github.com/exa-pub/grokbot-tunnel/internal/gen/aiserver/v1/aiserverv1connect"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
)

const (
	issueTimeout = 20 * time.Second
	lockTimeout  = time.Second
	// document is the store's document with the cached credential.
	document = "computer"
)

// Issuer issues and caches the credentials of one computer.
type Issuer struct {
	User      rpc.GrokBotServiceClient // authenticated with the user's token
	Store     *staterepo.Store
	MachineID string
	// Backend and AccountScope say what a cached credential belongs to;
	// without them the cache is not read.
	Backend      string
	AccountScope string
}

// Issue asks the server for a new credential.
func (i *Issuer) Issue(ctx context.Context) (entity.Credential, error) {
	ctx, cancel := context.WithTimeout(ctx, issueTimeout)
	defer cancel()
	req := &aiserverv1.IssueGrokBotUserComputerCredentialRequest{MachineId: i.MachineID}
	r, err := i.User.IssueGrokBotUserComputerCredential(ctx, connect.NewRequest(req))
	if err != nil {
		return entity.Credential{}, err
	}
	return entity.Credential{
		AccountScope: i.AccountScope, Backend: i.Backend, MachineID: i.MachineID,
		Credential:          r.Msg.Credential,
		ExpiresAtMS:         r.Msg.ExpiresAtMs,
		ServerAuthoritative: r.Msg.ServerAuthoritative,
	}, nil
}

// Save caches c for the next process. A failure is only logged: the file
// only saves an issue.
func (i *Issuer) Save(c entity.Credential) {
	if err := i.Store.Save(document, c); err != nil {
		log.Printf("cache computer credential: %v", err)
	}
}

// Cached returns the saved credential if it was issued for this account,
// backend and machine.
func (i *Issuer) Cached() entity.Credential {
	if i.Backend == "" || i.AccountScope == "" {
		return entity.Credential{}
	}
	var c entity.Credential
	if err := i.Store.Load(document, &c); err != nil {
		return entity.Credential{}
	}
	if c.Backend != i.Backend || c.AccountScope != i.AccountScope || c.MachineID != i.MachineID {
		return entity.Credential{}
	}
	return c
}

// Forget removes the cached credential after the server rejected it, unless
// the cache already holds another one, e.g. issued by another process
// meanwhile (bug B9).
func (i *Issuer) Forget(rejected string) {
	ctx, cancel := context.WithTimeout(context.Background(), lockTimeout)
	defer cancel()
	if unlock, err := i.Store.Lock(ctx); err == nil {
		defer unlock()
	}
	var cached entity.Credential
	if err := i.Store.Load(document, &cached); err != nil || cached.Credential != rejected {
		return
	}
	if err := Clear(i.Store); err != nil {
		log.Printf("forget computer credential: %v", err)
	}
}

// Clear removes the cached credential, which belongs to the previous account
// after a new login. The caller holds the store lock.
func Clear(store *staterepo.Store) error { return store.Save(document, entity.Credential{}) }
