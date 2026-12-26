package credentials

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
	"github.com/exa-pub/grokbot-tunnel/internal/repository/staterepo"
)

// A cached credential is used only for the account, backend and computer it
// was issued for: with another one the server would take this computer for
// somebody else's.
func TestCachedBelongsToIssuer(t *testing.T) {
	t.Parallel()
	saved := entity.Credential{Credential: "c", Backend: "b", AccountScope: "a", MachineID: "m"}
	for name, tc := range map[string]struct {
		change func(*Issuer)
		used   bool
	}{
		"same":            {func(*Issuer) {}, true},
		"another backend": {func(i *Issuer) { i.Backend = "x" }, false},
		"another account": {func(i *Issuer) { i.AccountScope = "x" }, false},
		"another machine": {func(i *Issuer) { i.MachineID = "x" }, false},
		"unknown backend": {func(i *Issuer) { i.Backend = "" }, false},
		"unknown account": {func(i *Issuer) { i.AccountScope = "" }, false},
		"nothing cached":  {func(i *Issuer) { i.Store.Dir += "/other" }, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			i := &Issuer{Store: &staterepo.Store{Dir: t.TempDir()}, Backend: "b", AccountScope: "a", MachineID: "m"}
			i.Save(saved)
			tc.change(i)
			want := entity.Credential{}
			if tc.used {
				want = saved
			}
			assert.Equal(t, want, i.Cached())
		})
	}
}
