//go:build linux && 386

package ish

import (
	"os"
	"os/exec"
	"regexp"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/unix"
)

// sigIgnored reports whether SigIgn of a /proc/<pid>/status text has SIGSYS.
func sigIgnored(t *testing.T, status string) bool {
	t.Helper()
	m := regexp.MustCompile(`(?m)^SigIgn:\s*([0-9a-f]+)$`).FindStringSubmatch(status)
	require.NotNil(t, m, status)
	mask, err := strconv.ParseUint(m[1], 16, 64)
	require.NoError(t, err)
	return mask&(1<<(unix.SIGSYS-1)) != 0
}

// SIGSYS is ignored in this process, but not in the commands it starts, and
// starting them still works.
func TestIgnoreSIGSYS(t *testing.T) {
	var old sigactiont
	require.NoError(t, sigaction(unix.SIGSYS, nil, &old))
	t.Cleanup(func() { require.NoError(t, sigaction(unix.SIGSYS, &old, nil)) })
	require.NotEqual(t, uintptr(sigIgn), old.handler, "the runtime handles SIGSYS")

	require.NoError(t, ignoreSIGSYS())

	var now sigactiont
	require.NoError(t, sigaction(unix.SIGSYS, nil, &now))
	assert.Equal(t, uintptr(sigIgn), now.handler)
	self, err := os.ReadFile("/proc/self/status")
	require.NoError(t, err)
	assert.True(t, sigIgnored(t, string(self)))

	child, err := exec.CommandContext(t.Context(), "cat", "/proc/self/status").Output()
	require.NoError(t, err)
	assert.False(t, sigIgnored(t, string(child)), "a child inherited the ignored SIGSYS")
}
