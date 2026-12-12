package denylist

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/exa-pub/grokbot-tunnel/internal/pkg/compattest"
)

// The other spellings of a simple command are the desktop's, on the cases
// of the reference data ("nameForms", since 1.11).
func TestReferenceNameForms(t *testing.T) {
	ref := compattest.Load(t)
	if len(ref.NameForms) == 0 {
		t.Fatal("no reference")
	}
	for _, c := range ref.NameForms {
		assert.Equal(t, c.Forms, orEmpty(nameForms(c.Name, c.Args)), "%q %q", c.Name, c.Args)
	}
}

// A path, quotes and ".exe" do not keep a rule from a command; a name that
// is substituted is only tried by a base name written out.
func TestNameForms(t *testing.T) {
	for _, c := range []struct {
		name  string
		args  []string
		forms []string
	}{
		{"/bin/rm", []string{"-rf", "x"}, []string{"/bin/rm -rf x", "rm -rf x"}},
		{"rm", []string{"x"}, nil},
		{`'/bin/rm'`, nil, []string{"/bin/rm", "rm"}},
		{"RM.EXE", []string{"x"}, []string{"RM x"}},
		{`"$HOME"/bin/rm`, []string{"x"}, []string{"rm x"}},
		{"$D/rm", []string{"x"}, nil},
		{"`which rm`", nil, nil},
		{`"/my dir/rm"`, []string{"x"}, []string{"rm x"}},
	} {
		assert.Equal(t, c.forms, nameForms(c.name, c.args), "%q %q", c.name, c.args)
	}
	assert.Equal(t, blockedBy("rm -rf"), Refusal("/bin/rm -rf x", []string{"rm -rf"}))
	assert.Equal(t, blockedBy("rm"), Refusal(`ls; "$HOME"/bin/rm x`, []string{"rm"}))
	assert.Empty(t, Refusal("${D}/rm x", []string{"rm"}))
}

func orEmpty(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
