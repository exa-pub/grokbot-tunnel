package environ_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/exa-pub/grokbot-tunnel/internal/pkg/environ"
)

func TestOverlay(t *testing.T) {
	t.Setenv("ENVIRON_KEPT", "base")
	t.Setenv("ENVIRON_CHANGED", "base")
	t.Setenv("ENVIRON_GONE", "base")
	o := &environ.Overlay{Base: &environ.Overlay{Base: environ.Process{}}}
	o.Set("ENVIRON_CHANGED", "own")
	o.Set("ENVIRON_NEW", "a=b")
	o.Unset("ENVIRON_GONE")

	assert.Equal(t, "base", environ.Get(o, "ENVIRON_KEPT"))
	assert.Equal(t, "own", environ.Get(o, "ENVIRON_CHANGED"))
	_, ok := o.Lookup("ENVIRON_GONE")
	assert.False(t, ok)
	var own []string
	for _, kv := range o.Environ() {
		if len(kv) > 8 && kv[:8] == "ENVIRON_" {
			own = append(own, kv)
		}
	}
	slices.Sort(own)
	assert.Equal(t, []string{"ENVIRON_CHANGED=own", "ENVIRON_KEPT=base", "ENVIRON_NEW=a=b"}, own)
}

func TestDirectories(t *testing.T) {
	o := &environ.Overlay{Base: environ.Process{}}
	o.Unset("HOME")
	o.Unset("TMPDIR")
	_, ok := environ.HomeDir(o)
	assert.False(t, ok)
	assert.Equal(t, "/tmp", environ.TempDir(o))
	o.Set("HOME", "/h")
	o.Set("TMPDIR", "/t")
	home, ok := environ.HomeDir(o)
	assert.True(t, ok)
	assert.Equal(t, "/h", home)
	assert.Equal(t, "/t", environ.TempDir(o))
}
