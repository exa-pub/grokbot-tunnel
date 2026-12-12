// Package computername names this computer like the desktop since 1.9
// (d6e, PCe): the pretty host name of /etc/machine-info, else the host name
// without a .local or .localdomain suffix, cleaned of control characters and
// cut to 100 code points. The desktop registers the machine with this name
// and announces it in the hello.
package computername

import (
	"errors"
	"io"
	"os"
	"regexp"
	"runtime"
	"strings"
	"syscall"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
)

// maxName is the longest name in code points (ohn).
const maxName = 100

// maxMachineInfo is how much of /etc/machine-info is read (yV).
const maxMachineInfo = 16 * 1024

// machineInfoPath is systemd's machine-info file; a variable for tests.
var machineInfoPath = "/etc/machine-info"

// jsSpace is what JavaScript's \s matches.
const jsSpace = `[\t\n\v\f\r \x{a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`

var (
	// prettyLine is a PRETTY_HOSTNAME line; like JavaScript's . the value
	// does not span a carriage return or a line or paragraph separator.
	prettyLine = regexp.MustCompile(`^` + jsSpace + `*PRETTY_HOSTNAME` + jsSpace + `*=` + jsSpace + `*([^\r\n\x{2028}\x{2029}]*)$`)
	escaped    = regexp.MustCompile(`\\(["'\\])`)
	// localHost is a host name such as my-laptop-2.local (ahn).
	localHost   = regexp.MustCompile(`(?i)^([A-Za-z0-9-]+?)(?:-\d{1,2})?\.(?:local|localdomain)\.?$`)
	localSuffix = regexp.MustCompile(`(?i)\.(?:local|localdomain)\.?$`)
)

// Name returns the computer's name for hostname, the host name, or, if
// both /etc/machine-info and hostname name nothing, fallback, or the
// platform (process.platform) if fallback is empty.
func Name(hostname, fallback string) string {
	info, ok := readMachineInfo()
	return FromParts(info, ok, hostname, fallback)
}

// FromParts names the computer from the contents of /etc/machine-info, if
// ok, and hostname, like Name.
func FromParts(machineInfo string, ok bool, hostname, fallback string) string {
	if ok {
		if name := local(pretty(machineInfo)); name != "" {
			return name
		}
	}
	if name := Host(hostname); name != "" {
		return name
	}
	if name := Clean(fallback); name != "" {
		return name
	}
	return runtime.GOOS
}

// Clean replaces tabs and line breaks with spaces, drops other control and
// bidirectional formatting characters, and trims the result and cuts it to
// 100 code points, like the desktop (_V). Invalid UTF-8 becomes U+FFFD.
func Clean(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case isBreak(r):
			b.WriteByte(' ')
		case !isHidden(r):
			b.WriteRune(r)
		}
	}
	t := entity.TrimSpace(b.String())
	n := 0
	for i := range t {
		if n == maxName {
			t = t[:i]
			break
		}
		n++
	}
	return entity.TrimSpace(t)
}

// isBreak reports whether r is a tab or a line break (shn).
func isBreak(r rune) bool {
	return r == '\t' || r == '\n' || r == '\r' || r == '\u2028' || r == '\u2029'
}

// isHidden reports whether r is a control or bidirectional formatting
// character (lhn).
func isHidden(r rune) bool {
	return r < 32 || r >= 127 && r <= 159 || r == '\u061c' || r == '\u200e' || r == '\u200f' ||
		r >= '\u202a' && r <= '\u202e' || r >= '\u2066' && r <= '\u2069'
}

// Host names the computer by its host name (l6e): my-laptop-2.local becomes
// "my laptop", other names lose a .local or .localdomain suffix and trailing
// dots.
func Host(hostname string) string {
	s := Clean(hostname)
	if s == "" {
		return ""
	}
	if m := localHost.FindStringSubmatch(s); m != nil {
		var words []string
		for _, w := range strings.Split(m[1], "-") {
			if w != "" {
				words = append(words, w)
			}
		}
		if len(words) > 0 {
			return strings.Join(words, " ")
		}
	}
	return entity.TrimSpace(strings.TrimRight(localSuffix.ReplaceAllString(s, ""), "."))
}

// pretty returns the first PRETTY_HOSTNAME of machine-info that names
// something, unquoted and cleaned (dhn).
func pretty(info string) string {
	for _, line := range strings.Split(info, "\n") {
		line = strings.TrimSuffix(line, "\r")
		m := prettyLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		v := entity.TrimSpace(m[1])
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			v = escaped.ReplaceAllString(v[1:len(v)-1], "$1")
		}
		if v = Clean(v); v != "" {
			return v
		}
	}
	return ""
}

// local names the computer by a pretty name, treating one that ends in
// .local or .localdomain as a host name (n6e).
func local(name string) string {
	name = Clean(name)
	if name != "" && localSuffix.MatchString(name) {
		return Host(name)
	}
	return name
}

// readMachineInfo reads the start of /etc/machine-info like the desktop
// (uhn): without following a symbolic link or blocking on a FIFO, and only
// from a regular file.
func readMachineInfo() (string, bool) {
	f, err := os.OpenFile(machineInfoPath, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return "", false
	}
	b, err := io.ReadAll(io.LimitReader(f, maxMachineInfo))
	if err != nil && !errors.Is(err, io.EOF) {
		return "", false
	}
	return string(b), true
}
