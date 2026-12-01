package ish

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsRelease(t *testing.T) {
	for release, want := range map[string]bool{
		"4.20.69-ish":       true,
		"4.20.69-ish-AOK":   true,
		"6.8.0-151-generic": false,
		"5.15.0-1057-aws":   false,
		"":                  false,
	} {
		assert.Equal(t, want, isRelease(release), release)
	}
}
