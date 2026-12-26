package connectorrepo

import (
	"io/fs"
	"syscall"
)

// inode tells apart files replaced by a rename within one clock tick.
func inode(st fs.FileInfo) uint64 {
	if s, ok := st.Sys().(*syscall.Stat_t); ok {
		return s.Ino
	}
	return 0
}
