package denylist

import (
	"regexp"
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
	if substitutes(stripQuoted(name)) {
		return "", false
	}
	return unquote(name), true
}

// substitutes reports a backquote in s or a "$" that starts no quoting.
func substitutes(s string) bool {
	for i := range len(s) {
		if s[i] == '`' || s[i] == '$' && (i+1 == len(s) || s[i+1] != '\'' && s[i+1] != '"') {
			return true
		}
	}
	return false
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

// trailingSegment returns the base name of a name that something in is
// substituted, or "" if it cannot be told (cue). Since 1.14 it looks past
// what is quoted or escaped after a leading part in double quotes.
func trailingSegment(name string) string {
	if !strings.ContainsAny(withoutDoubleQuoted(name), "\"'\\$`") {
		k := strings.LastIndexAny(name, "/\\$`})")
		if k < 0 || k == len(name)-1 || name[k] != '/' && (name[k] != '\\' || name[k+1] == '"') {
			return ""
		}
		return strings.ReplaceAll(name[k+1:], `"`, "")
	}
	if unclearName.MatchString(name) {
		return ""
	}
	lead := readLead(name)
	if lead.end == len(name) {
		return afterSlash(name)
	}
	if lead.unknown {
		return lastWord(name, lead.end)
	}
	if lead.substituted == 0 {
		return ""
	}
	rest, ok := unquotePart(name[lead.substituted:])
	switch {
	case !ok:
		return ""
	case strings.Contains(rest, "/"):
		return plainBase(rest)
	case rest != "" && plainBase(rest) == "":
		return ""
	}
	return afterSlash(name[:lead.substituted] + rest)
}

// unclearName matches what trailingSegment does not look past: line breaks,
// "#", "<<" and "$((" (lue).
var unclearName = regexp.MustCompile(`[\n\r\x{2028}\x{2029}#]|<<|\$\(\(`)

// plainParameter matches "${name}" (Gz).
var plainParameter = regexp.MustCompile(`^\$\{[A-Za-z_][A-Za-z0-9_]*\}`)

// lead is how far a name consists of plain text and double-quoted strings.
type lead struct {
	end         int  // where that part ends
	substituted int  // the end of its last string with a substitution
	unknown     bool // a string holds more than plain variables
}

// readLead reads the lead of name (_ue).
func readLead(name string) lead {
	var l lead
	for i := 0; i < len(name); i++ {
		from, localized := i, strings.HasPrefix(name[i:], `$"`)
		if localized {
			i++
		} else if strings.IndexByte("'\\$`", name[i]) >= 0 {
			l.end = i
			return l
		} else if name[i] != '"' {
			continue
		}
		end, substituted, unknown := readQuoted(name, i+1)
		if end < 0 || localized && !substituted {
			l.end = from
			return l
		}
		i = end
		l.unknown = l.unknown || unknown
		if substituted {
			l.substituted = end + 1
		}
	}
	l.end = len(name)
	return l
}

// readQuoted returns the index of the closing quote of the double-quoted
// string whose text starts at from, -1 if it has none or a line terminator
// is escaped in it, and whether something is substituted in it and is more
// than "$name" or "${name}".
func readQuoted(s string, from int) (end int, substituted, unknown bool) {
	for i := from; i < len(s); i++ {
		switch s[i] {
		case '"':
			return i, substituted, unknown
		case '`':
			substituted, unknown = true, true
		case '$':
			substituted = true
			rest := s[i:]
			unknown = unknown || strings.HasPrefix(rest, "$(") || strings.HasPrefix(rest, "${") && !plainParameter.MatchString(rest)
		case '\\':
			r, n := utf8.DecodeRuneInString(s[i+1:])
			if n == 0 || lineTerminator(r) {
				return -1, false, false
			}
			i += n
		}
	}
	return -1, false, false
}

// lastWord returns the base name of name, whose lead ends at end and is not
// known, from the text after its last "/" (fue).
func lastWord(name string, end int) string {
	slash := strings.LastIndexByte(name, '/')
	word := name[slash+1:]
	if slash < 0 || strings.ContainsAny(word, `"})`) || strings.ContainsFunc(word, jsSpace) || strings.Contains(word, `\'`) ||
		strings.Count(dropEscapes(word), "'")%2 == 1 || end < slash && substitutes(name[end:slash]) {
		return ""
	}
	text, ok := unquotePart(word)
	if !ok {
		return ""
	}
	return plainBase(text)
}

// plainBase returns what follows the last "/" of s, or "" if that holds a
// quote, "$", a backquote or a backslash (sA).
func plainBase(s string) string {
	base := s[strings.LastIndexByte(s, '/')+1:]
	if strings.ContainsAny(base, "\"'$`\\") {
		return ""
	}
	return base
}

// afterSlash returns what follows the last "/" of name without double
// quotes, or "" if that holds a backslash, "$", a backquote, "}" or ")"
// (Uz).
func afterSlash(name string) string {
	k := strings.LastIndexAny(name, "/\\$`})")
	if k < 0 || name[k] != '/' {
		return ""
	}
	return strings.ReplaceAll(name[k+1:], `"`, "")
}

// unquotePart unquotes a part of a name; ok is false if it ends in a
// backslash, something in it is substituted, or an ANSI-C string in it holds
// other characters than those of a path (Hz).
func unquotePart(s string) (text string, ok bool) {
	if strings.HasSuffix(s, `\`) || !plainANSI(s) {
		return "", false
	}
	text, ok = plainName("x" + s + "x") // keeps the blanks at its ends
	return strings.TrimSuffix(strings.TrimPrefix(text, "x"), "x"), ok
}

// plainANSI reports whether the ANSI-C quoted strings of s hold nothing but
// letters, digits and ". _ + / -" (pue).
func plainANSI(s string) bool {
	for i := 0; i < len(s); {
		end, ok := i, false
		switch {
		case s[i] == '\\' && i+1 < len(s):
			_, n := utf8.DecodeRuneInString(s[i+1:])
			end, ok = i+1+n, true
		case strings.HasPrefix(s[i:], "$'"):
			if end, ok = quoteEnd(s, i+2, '\'', true); ok && !pathCharacters([]rune(s[i+2:end-1])) {
				return false
			}
		case s[i] == '\'':
			end, ok = quoteEnd(s, i+1, '\'', false)
		case s[i] == '"':
			end, ok = quoteEnd(s, i+1, '"', true)
		}
		if !ok {
			end = i + 1
		}
		i = end
	}
	return true
}

// pathCharacters reports whether the text of an ANSI-C quoted string, with
// the characters it writes by number, is only made of those plainANSI knows.
func pathCharacters(text []rune) bool {
	for i := 0; i < len(text); {
		c, n := text[i], 1
		if c == '\\' {
			value, length, ok := ansiNumber(text[i:])
			if !ok || text[i+1] >= '0' && text[i+1] <= '7' && value > 0xff {
				return false
			}
			c, n = value, length
		}
		if c > 'z' || !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789._+/-", c) {
			return false
		}
		i += n
	}
	return true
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
