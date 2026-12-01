//go:build !(linux && 386)

package ish

// iSH runs only 32-bit x86 programs.
func detected() bool { return false }

func ignoreSIGSYS() error { return nil }
