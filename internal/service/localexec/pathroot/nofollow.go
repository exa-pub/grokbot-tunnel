package pathroot

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// LinkError refuses an upload or download whose path goes through a symbolic
// link below the root, in the desktop's words (its tv, since 1.14): the user
// approved the path, not where a link in it leads.
type LinkError struct {
	Path string // as requested
}

func (e *LinkError) Error() string {
	return "Path goes through a symbolic link and was refused, because an approval covers only the file at the path it names: " +
		e.Path + ". Ask for the file at the link's real location instead."
}

// StackTrace is like OutsideError's.
func (e *LinkError) StackTrace() string { return "SandLocalExecPathError: " + e.Error() }

// errChanged is a directory that became another one while it was opened.
var errChanged = errors.New("directory was replaced while it was opened")

// CheckNoFollow is Check for a path that must name its file directly, like
// the desktop's checks of uploads and downloads since 1.14 (nv, then Xz):
// after the check against the root, the root itself is refused, and so is a
// path with a symbolic link below the root, its last name included. A link
// to itself fails in the words of Node's realpath.
func (r *Root) CheckNoFollow(path string) (*Path, error) {
	p, err := r.Check(path)
	var outside *OutsideError
	if errors.As(err, &outside) && outside.dangling {
		return nil, &LinkError{Path: path}
	}
	if err != nil {
		return nil, err
	}
	switch abs := r.Abs(p.Rel); {
	case p.Rel == ".":
		err = &OutsideError{Path: abs}
	case loops(abs):
		err = nodeFSError("realpath", abs, syscall.ELOOP)
	case p.Linked():
		err = &LinkError{Path: path}
	}
	if err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func loops(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, syscall.ELOOP)
}

// Linked reports whether Rel goes through a symbolic link now. What cannot
// be looked at is left to the operation that fails on it.
func (p *Path) Linked() bool {
	name := ""
	for _, part := range strings.Split(p.Rel, string(filepath.Separator)) {
		name = filepath.Join(name, part)
		st, err := p.FS().Lstat(name)
		if err != nil {
			return false
		}
		if st.Mode()&os.ModeSymlink != 0 {
			return true
		}
	}
	return false
}

// OpenParent opens the directory Rel is in, one directory at a time like the
// desktop (IY), creating those that are missing; a symbolic link on the way
// fails with a *LinkError naming path. Errors name the directory relative to
// the root. The caller closes it.
func (p *Path) OpenParent(path string) (*os.Root, error) {
	dir, err := p.FS().OpenRoot(".")
	if err != nil {
		return nil, err
	}
	parent := filepath.Dir(p.Rel)
	if parent == "." {
		return dir, nil
	}
	name := ""
	for _, part := range strings.Split(parent, string(filepath.Separator)) {
		name = filepath.Join(name, part)
		next, err := openDir(dir, part)
		dir.Close()
		switch {
		case errors.Is(err, errChanged):
			return nil, &LinkError{Path: path}
		case err != nil:
			return nil, &os.PathError{Op: "open", Path: name, Err: errnoOf(err)}
		}
		dir = next
	}
	return dir, nil
}

// openDir opens the directory name in dir, creating it if it is missing, and
// fails with errChanged if name is a symbolic link or was exchanged for one
// meanwhile.
func openDir(dir *os.Root, name string) (*os.Root, error) {
	mkdirErr := dir.Mkdir(name, 0o777) // less the umask
	st, err := dir.Lstat(name)
	switch {
	case err != nil && mkdirErr != nil && !errors.Is(mkdirErr, os.ErrExist):
		return nil, mkdirErr
	case err != nil:
		return nil, err
	case st.Mode()&os.ModeSymlink != 0:
		return nil, errChanged
	case !st.IsDir():
		return nil, syscall.ENOTDIR
	}
	next, err := dir.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if opened, err := next.Stat("."); err != nil || !os.SameFile(st, opened) {
		next.Close()
		return nil, errChanged
	}
	return next, nil
}

// errnoOf returns the errno in err, or err if it has none.
func errnoOf(err error) error {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return err
}
