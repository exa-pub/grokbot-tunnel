package mcpsync

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
)

var errRefused = errors.New("refused")

func permanent(err error) bool { return errors.Is(err, errRefused) }

// world is a configuration, a host and an account in one, used from within a
// synctest bubble.
type world struct {
	mu       sync.Mutex // held by the methods the supervisor calls
	revision string
	list     []entity.Connector
	extra    []string // names of invalid entries
	problem  error

	applied [][]string
	synced  [][]string // names to register
	kept    [][]string // names whose connectors stay
	syncErr error
}

func (w *world) Revision() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.revision
}

func (w *world) Load() (list []entity.Connector, invalid, problem error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if len(w.extra) > 0 {
		invalid = errors.New("invalid")
	}
	return w.list, invalid, w.problem
}

func (w *world) Names() ([]string, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append(w.names(), w.extra...), w.problem
}

func (w *world) Apply(list []entity.Connector) {
	w.mu.Lock()
	defer w.mu.Unlock()

	out := make([]string, 0, len(list))
	for _, c := range list {
		out = append(out, c.Name)
	}
	w.applied = append(w.applied, out)
}

func (w *world) Sync(_ context.Context, names, keep []string) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	w.synced, w.kept = append(w.synced, names), append(w.kept, keep)
	return w.syncErr
}

func (w *world) names() []string {
	out := make([]string, 0, len(w.list))
	for _, c := range w.list {
		out = append(out, c.Name)
	}
	return out
}

func (w *world) configure(revision string, names ...string) {
	w.revision, w.list = revision, nil
	for _, name := range names {
		w.list = append(w.list, entity.Connector{Name: name})
	}
}

// supervise runs a Supervisor of w in a bubble with its real intervals.
func supervise(t *testing.T, w *world, test func()) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go (&Supervisor{Config: w, Host: w, Registry: w, Permanent: permanent}).Run(ctx)
		synctest.Wait()
		test()
	})
}

// pass lets d pass. The lock hands what the test did to w over to the
// supervisor; Wait does the reverse.
func (w *world) pass(d time.Duration) {
	w.mu.Lock()
	w.mu.Unlock() //nolint:staticcheck // an empty critical section on purpose
	time.Sleep(d)
	synctest.Wait()
}

// The servers start at once, a change is applied within seconds, and nothing
// is asked of Grok Bot in between.
func TestHotReload(t *testing.T) {
	w := &world{}
	w.configure("1", "a")
	supervise(t, w, func() {
		assert.Equal(t, [][]string{{"a"}}, w.applied)
		assert.Equal(t, [][]string{{"a"}}, w.synced)
		w.pass(time.Hour)
		assert.Len(t, w.synced, 1)
		w.configure("2", "a", "b")
		w.pass(2 * time.Second)
		assert.Equal(t, []string{"a", "b"}, w.applied[len(w.applied)-1])
		assert.Equal(t, []string{"a", "b"}, w.synced[len(w.synced)-1])
		w.configure("") // the file was deleted
		w.pass(2 * time.Second)
		assert.Empty(t, w.applied[len(w.applied)-1])
		assert.Empty(t, w.synced[len(w.synced)-1])
	})
}

// A tunnel without MCP servers never touches the connectors.
func TestNoConfiguration(t *testing.T) {
	w := &world{}
	supervise(t, w, func() {
		w.pass(time.Hour)
		assert.Empty(t, w.applied)
		assert.Empty(t, w.synced)
	})
}

// A half-written file stops no server and removes no connector.
func TestUnreadableConfiguration(t *testing.T) {
	w := &world{}
	w.configure("1", "a")
	supervise(t, w, func() {
		w.configure("2")
		w.problem = errors.New("unexpected end of JSON input")
		w.pass(time.Minute)
		assert.Len(t, w.applied, 1)
		assert.Len(t, w.synced, 1)
	})
}

// No connector is made for an invalid entry, but one it has already stays
// until the entry is removed.
func TestInvalidEntry(t *testing.T) {
	w := &world{extra: []string{"typo"}}
	w.configure("1", "a")
	supervise(t, w, func() {
		assert.Equal(t, [][]string{{"a"}}, w.applied)
		assert.Equal(t, [][]string{{"a"}}, w.synced)
		assert.Equal(t, [][]string{{"a", "typo"}}, w.kept)
	})
}

func TestSyncRetries(t *testing.T) {
	w := &world{syncErr: errors.New("offline")}
	w.configure("1", "a")
	supervise(t, w, func() {
		w.pass(29 * time.Second)
		assert.Len(t, w.synced, 1)
		w.pass(3 * time.Second) // 32 s
		assert.Len(t, w.synced, 2)
		w.pass(50 * time.Second) // 82 s: the delay doubled
		assert.Len(t, w.synced, 2)
		w.pass(12 * time.Second)
		assert.Len(t, w.synced, 3)
		w.pass(10 * time.Hour)
		n := len(w.synced)
		w.pass(time.Hour)
		assert.InDelta(t, 6, len(w.synced)-n, 1, "at most every ten minutes")
		w.syncErr = nil
		w.pass(11 * time.Minute)
		n = len(w.synced)
		w.pass(time.Hour)
		assert.Len(t, w.synced, n, "synced after success")
		assert.Len(t, w.applied, 1, "servers restarted by retries")
	})
}

func TestRefusalIsNotRetried(t *testing.T) {
	w := &world{syncErr: errRefused}
	w.configure("1", "a")
	supervise(t, w, func() {
		w.pass(time.Hour)
		assert.Len(t, w.synced, 1)
		w.configure("2", "a", "b")
		w.pass(2 * time.Second)
		assert.Len(t, w.synced, 2)
	})
}

// store is a configuration and an account for Manager.
type store struct {
	names                []string
	configErr, remoteErr error
	remote               []string
}

func (s *store) Add(_ context.Context, c entity.Connector) error {
	if s.configErr == nil {
		s.names = append(s.names, c.Name)
	}
	return s.configErr
}

func (s *store) Remove(ctx context.Context, name string) error {
	if s.configErr == nil {
		s.names = slices.DeleteFunc(s.names, func(n string) bool { return n == name })
	}
	return errors.Join(s.configErr, ctx.Err())
}

type account struct{ *store }

func (a account) Add(_ context.Context, name string) error {
	a.remote = append(a.remote, "+"+name)
	return a.remoteErr
}

func (a account) Remove(_ context.Context, name string) error {
	a.remote = append(a.remote, "-"+name)
	return a.remoteErr
}

func TestManager(t *testing.T) {
	for _, tc := range []struct {
		name              string
		config, remote    error
		want              error
		saved, registered []string
	}{
		{name: "added", saved: []string{"a"}, registered: []string{"+a"}},
		{name: "exists already", config: errors.New("exists"), want: errors.New("exists")},
		{name: "refused leaves nothing", remote: errRefused, want: errRefused, saved: []string{}, registered: []string{"+a"}},
		{name: "offline is kept", remote: errors.New("offline"), want: ErrPending, saved: []string{"a"}, registered: []string{"+a"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := &store{configErr: tc.config, remoteErr: tc.remote}
			err := (&Manager{Config: s, Account: account{s}, Permanent: permanent}).Add(context.Background(), entity.Connector{Name: "a"})
			if tc.want == nil {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, err, tc.want.Error())
			}
			assert.Equal(t, tc.saved, s.names)
			assert.Equal(t, tc.registered, s.remote)
		})
	}
	s := &store{names: []string{"a", "b"}, remoteErr: errors.New("offline")}
	m := &Manager{Config: s, Account: account{s}, Permanent: permanent}
	require.ErrorIs(t, m.Remove(context.Background(), "a"), ErrPending)
	assert.Equal(t, []string{"b"}, s.names)
	assert.Equal(t, []string{"-a"}, s.remote)
}
