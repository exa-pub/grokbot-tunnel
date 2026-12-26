package app

import (
	"context"
	"log"
	"time"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/service/account/registration"
	"github.com/exa-pub/grokbot-tunnel/internal/service/execution/permission"
)

// choiceDocument is the store's document with the savedChoice.
const choiceDocument = "permission"

// choiceInterval is how often the choice is read while connected. The
// desktop's own window changes its setting at once; here the change has to
// be asked for. A variable so tests can shorten it.
var choiceInterval = time.Minute

// savedChoice is the choice read last, for a start that cannot read it.
type savedChoice struct {
	AccountScope string      `json:"account_scope"`
	MachineID    string      `json:"machine_id"`
	Permission   entity.Mode `json:"permission"`
}

// choice keeps the policy at the permission chosen for this computer in Grok
// Bot's settings, which applies when --permission is not given. Like the
// desktop it reads the choice at every connection, and keeps the last one
// if that fails.
type choice struct {
	env     *env
	user    *user
	policy  *permission.Policy
	servers *mcpServers // keep the status; set by follow
	saved   savedChoice
	failing bool // the last read failed, which was logged

	// watched carries whether the choice matters: the computer is connected
	// and Grok Bot does not decide itself.
	watched chan bool
}

// newChoice returns the choice for policy, whose mode applies if there is
// none.
func newChoice(e *env, u *user, policy *permission.Policy) *choice {
	c := &choice{env: e, user: u, policy: policy, watched: make(chan bool, 1)}
	want := savedChoice{AccountScope: u.tokens.Snapshot().AccountScope(), MachineID: e.machine.MachineID}
	if err := e.store.Load(choiceDocument, &c.saved); err != nil ||
		c.saved.AccountScope != want.AccountScope || c.saved.MachineID != want.MachineID {
		c.saved = want
	}
	if _, err := entity.ParseMode(string(c.saved.Permission)); err != nil {
		c.saved.Permission = policy.Mode
	}
	return c
}

// start applies the choice before the first connection.
func (c *choice) start(ctx context.Context) {
	c.policy.Choose(c.saved.Permission)
	c.refresh(ctx)
}

// refresh reads the choice and applies it.
func (c *choice) refresh(ctx context.Context) {
	mode, err := registration.Permission(ctx, c.user.dashboard, c.env.machine.MachineID)
	if err != nil {
		if ctx.Err() == nil && !c.failing {
			c.failing = true
			log.Printf("%v; keeping %s until it can be read", err, c.policy.Standing())
		}
		return
	}
	c.failing = false
	if mode == "" {
		mode = entity.ModeAsk
	}
	before := c.policy.Standing()
	c.policy.Choose(mode)
	if now := c.policy.Standing(); now != before && c.servers != nil {
		log.Printf("permission is now %s, as chosen in Grok Bot", now)
		c.servers.permission(now)
	}
	if mode == c.saved.Permission {
		return
	}
	c.saved.Permission = mode
	if err := c.env.store.Save(choiceDocument, c.saved); err != nil {
		log.Printf("save the permission: %v", err)
	}
}

// watch records the connection and tells follow about it. It is called by one
// goroutine and does not wait for a read.
func (c *choice) watch(connected, serverManaged bool) {
	c.servers.watch(connected, serverManaged)
	select {
	case <-c.watched: // outdated
	default:
	}
	c.watched <- connected && !serverManaged
}

// follow refreshes the choice whenever the computer connects, and regularly
// while it is connected. The returned function ends it.
func (c *choice) follow(ctx context.Context, servers *mcpServers) (stop func()) {
	c.servers = servers
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		tick := time.NewTicker(choiceInterval)
		defer tick.Stop()
		matters := false
		for {
			select {
			case matters = <-c.watched:
			case <-tick.C:
			case <-ctx.Done():
				return
			}
			if matters {
				c.refresh(ctx)
			}
		}
	}()
	return func() {
		cancel()
		<-done
	}
}
