//go:build linux && 386

package ish

import (
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// sigactiont is struct sigaction of the i386 kernel.
type sigactiont struct {
	handler  uintptr
	flags    uint32
	restorer uintptr
	mask     uint64
}

const sigIgn = 1 // SIG_IGN

func detected() bool {
	var u unix.Utsname
	if unix.Uname(&u) != nil {
		return false
	}
	return isRelease(unix.ByteSliceToString(u.Release[:]))
}

// ignoreSIGSYS sets SIGSYS to SIG_IGN behind the runtime's back: os/signal
// cannot, as the runtime keeps its own handler for it. Child processes still
// start with SIGSYS at its default, since the runtime resets the signals it
// handles after fork.
func ignoreSIGSYS() error {
	return sigaction(unix.SIGSYS, &sigactiont{handler: sigIgn}, nil)
}

// sigaction is rt_sigaction(2); a nil act only reads the action into old.
func sigaction(sig syscall.Signal, act, old *sigactiont) error {
	//nolint:gosec // the kernel's struct, passed as the syscall takes it
	_, _, errno := unix.RawSyscall6(unix.SYS_RT_SIGACTION, uintptr(sig),
		uintptr(unsafe.Pointer(act)), uintptr(unsafe.Pointer(old)), unsafe.Sizeof(sigactiont{}.mask), 0, 0)
	if errno != 0 {
		return errno
	}
	return nil
}
