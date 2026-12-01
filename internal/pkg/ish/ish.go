// Package ish adapts the program to iSH, the iPad app that runs 32-bit x86
// Linux programs by emulating the CPU and the kernel in user space.
//
// iSH answers a system call it does not implement with SIGSYS (si_code
// SI_KERNEL) before failing it with ENOSYS. The Go runtime takes that signal
// as fatal: it lets SIGSYS through only from seccomp and only on Android. So
// the first command started crashes the program, as os/exec probes
// pidfd_open, which iSH lacks. Setup ignores SIGSYS under iSH, so that such a
// call fails with ENOSYS and the standard library falls back as it does on an
// old kernel.
package ish

import "strings"

// Setup prepares the process for iSH if it runs under it, and does nothing
// otherwise. Call it first thing in main.
func Setup() error {
	if !detected() {
		return nil
	}
	return ignoreSIGSYS()
}

// isRelease reports whether release, the kernel release of uname(2), is
// iSH's, such as "4.20.69-ish".
func isRelease(release string) bool {
	return strings.Contains(release, "-ish")
}
