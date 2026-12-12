package denylist

import (
	"strings"
	"unicode/utf8"
)

// Since 1.11 the desktop also tries a simple command with its executable
// named otherwise (its FZe), so that "rm -rf" blocks "/bin/rm -rf x": by
// the name unquoted, by its base name, and by that without ".exe", each
// followed by the arguments as written.

// nameForms returns the other spellings of the simple command name args
// that the desktop tries the rules on: what FZe returns.
func nameForms(name string, args []string) []string {
	unquoted, plain := plainName(name)
	var base string
	if plain {
		base = unquoted[max(strings.LastIndexByte(unquoted, '/'), strings.LastIndexByte(unquoted, '\\'))+1:]
	} else {
		base = trailingSegment(name)
	}
	if base == "" {
		return nil
	}
	var names []string
	switch {
	case !plain:
		names = []string{base}
	case base != unquoted:
		names = []string{unquoted, base}
	}
	if trimmed := trimExe(base); trimmed != base {
		names = append(names, trimmed)
	}
	var forms []string
	for _, n := range names {
		if !strings.ContainsFunc(n, jsSpace) {
			forms = append(forms, strings.Join(append([]string{n}, args...), " "))
		}
	}
	return forms
}

// plainName returns name unquoted, if nothing in it is substituted: no "$"
// but in "$'" or `$"`, and no backquote, outside single quotes and ANSI-C
// quoting (dFt).
func plainName(name string) (string, bool) {
	s := stripQuoted(name)
	for i := range len(s) {
		if s[i] == '`' || s[i] == '$' && (i+1 == len(s) || s[i+1] != '\'' && s[i+1] != '"') {
			return "", false
		}
	}
	return unquote(name), true
}

// stripQuoted removes from s its escaped characters, its single-quoted and
// ANSI-C quoted strings and the escapes in its double-quoted ones: the
// desktop's lFt with double quotes kept. An unterminated quote stays as it
// is.
func stripQuoted(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		switch {
		case s[i] == '\\' && i+1 < len(s):
			_, n := utf8.DecodeRuneInString(s[i+1:])
			i += 1 + n
			continue
		case s[i] == '$' && strings.HasPrefix(s[i+1:], "'"):
			if end, ok := quoteEnd(s, i+2, '\'', true); ok {
				i = end
				continue
			}
		case s[i] == '\'':
			if end, ok := quoteEnd(s, i+1, '\'', false); ok {
				i = end
				continue
			}
		case s[i] == '"':
			if end, ok := quoteEnd(s, i+1, '"', true); ok {
				b.WriteString(dropEscapes(s[i:end]))
				i = end
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// quoteEnd returns where the quoted string whose text starts at from ends,
// after its closing quote, if it has one. With escapes, a backslash takes
// the character after it, and one at the end leaves the string open.
func quoteEnd(s string, from int, quote byte, escapes bool) (int, bool) {
	for j := from; j < len(s); {
		switch {
		case s[j] == quote:
			return j + 1, true
		case escapes && s[j] == '\\':
			if j+1 == len(s) {
				return 0, false
			}
			_, n := utf8.DecodeRuneInString(s[j+1:])
			j += 1 + n
		default:
			j++
		}
	}
	return 0, false
}

// dropEscapes removes every backslash of s with the character after it.
func dropEscapes(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '\\' && i+1 < len(s) {
			_, n := utf8.DecodeRuneInString(s[i+1:])
			i += 1 + n
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

// trailingSegment returns the last segment of a name that something in is
// substituted, after its last "/" or a "\" not before a double quote,
// without double quotes, if the name has no quote, backslash, "$" or
// backquote outside double-quoted strings (uFt); "" otherwise.
func trailingSegment(name string) string {
	if strings.ContainsAny(withoutDoubleQuoted(name), "\"'\\$`") {
		return ""
	}
	k := strings.LastIndexAny(name, "/\\$`})")
	if k < 0 || k == len(name)-1 || name[k] != '/' && (name[k] != '\\' || name[k+1] == '"') {
		return ""
	}
	return strings.ReplaceAll(name[k+1:], `"`, "")
}

// withoutDoubleQuoted removes the double-quoted strings of s, in which a
// backslash escapes any character but a line terminator; an unterminated
// one stays.
func withoutDoubleQuoted(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); {
		if s[i] == '"' {
			if end, ok := doubleQuotedEnd(s, i+1); ok {
				i = end
				continue
			}
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func doubleQuotedEnd(s string, from int) (int, bool) {
	for j := from; j < len(s); {
		switch s[j] {
		case '"':
			return j + 1, true
		case '\\':
			r, n := utf8.DecodeRuneInString(s[j+1:])
			if n == 0 || lineTerminator(r) {
				return 0, false
			}
			j += 1 + n
		default:
			j++
		}
	}
	return 0, false
}

// trimExe removes a ".exe" ending, in any case, from a name that has
// something but a line terminator before it.
func trimExe(name string) string {
	if len(name) < 5 || !strings.EqualFold(name[len(name)-4:], ".exe") {
		return name
	}
	stem := name[:len(name)-4]
	if r, _ := utf8.DecodeLastRuneInString(stem); lineTerminator(r) {
		return name
	}
	return stem
}

// lineTerminator is a character that "." does not match in JavaScript.
func lineTerminator(r rune) bool { return r == '\n' || r == '\r' || r == 0x2028 || r == 0x2029 }
