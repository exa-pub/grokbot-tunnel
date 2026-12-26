package denylist

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// heredocMisread reports a here-document that the desktop does not trust its
// grammar with (Vse, since 1.14) or that the grammar reads with an error. It
// takes one whose marker is a plain word or quoted as a whole, on a line
// that goes on with nothing but the rest of the command or list; whose text
// starts on the next line and ends at the first line that is the marker,
// none before it being the marker but for blanks; and which, unless the
// marker is quoted, has no line continued by a backslash.
func (w *walker) heredocMisread(x *syntax.Redirect) bool {
	word := w.text(x.Word)
	marker, quoted, ok := heredocMarker(word)
	if !ok || strings.TrimFunc(marker, jsSpace) == "" {
		return true
	}
	rest, after, found := strings.Cut(w.source[x.Word.End().Offset():], "\n")
	if !found || endsStatement(rest) {
		return true
	}
	body, ok := heredocBody(after, marker, x.Op == syntax.DashHdoc)
	if !ok {
		return true
	}
	if leadingBackslash.MatchString(body) {
		return true
	}
	switch {
	case !quoted:
		return strings.Contains(body, "`") || continuedLine.MatchString(body) || blankStart.MatchString(body) ||
			x.Op == syntax.Hdoc && (indented.MatchString(body) || strings.Contains(body, "$") && blankEnd.MatchString(body))
	case strings.IndexByte(`'"\`, word[0]) < 0:
		// A backslash inside a marker does not quote it to the grammar, which
		// then finds commands in the text.
		return strings.ContainsAny(body, "$`")
	}
	return false
}

// heredocBody returns the part of after, what follows the line of a
// here-document's marker, that comes before its end marker; ok is false
// if there is none or a line before it is the marker but for blanks. With
// tabs, the end marker may follow tabs.
func heredocBody(after, marker string, tabs bool) (body string, ok bool) {
	at := 0
	for _, line := range strings.SplitAfter(after, "\n") {
		text := strings.TrimSuffix(line, "\n")
		if tabs {
			text = strings.TrimLeft(text, "\t")
		}
		if text == marker {
			return after[:at], true
		}
		if strings.HasPrefix(strings.TrimLeftFunc(text, jsSpace), marker) {
			return "", false
		}
		at += len(line)
	}
	return "", false
}

// continuedLine matches a line that ends in a backslash that is not escaped.
var continuedLine = regexp.MustCompile(`(?:^|[^\\])(?:\\\\)*\\\n`)

var (
	// leadingBackslash matches a text whose first line is a lone backslash
	// or whose first line but for blank ones starts with a backslash: the
	// grammar loses the start of the text.
	leadingBackslash = regexp.MustCompile(`^(?:\s*\n\\|\\\n)`)
	// blankStart matches a text that starts with blanks and "$(", indented
	// one with a line that does, and blankEnd one that ends in blank lines of
	// which one has blanks: the grammar loses blanks next to something that is
	// expanded, after "<<-" only at the start.
	blankStart = regexp.MustCompile(`^\s*[ \t]\s*\$\(`)
	indented   = regexp.MustCompile(`\n\s*[ \t]\s*\$\(`)
	blankEnd   = regexp.MustCompile(`(?:^|\n)[ \t]+\n\s*$`)
)

// statementEnd matches what may stand in rest of a marker's line without
// ending the statement there: quoted text, escapes, redirections of
// descriptors and "&&"; a comment ends the search.
var statementEnd = regexp.MustCompile(`^(?:'[^']*'|"(?:[^"\\]|\\.)*"|\\.|&&|[<>]&|&>|[^;&()<>#\\'"]|[<>])`)

// endsStatement reports whether rest, what follows a here-document's marker
// on its line, ends the statement or goes on on the next line: the desktop's
// grammar then does not find the text where it starts. Another here-document
// counts too, and so does anything in parentheses.
func endsStatement(rest string) bool {
	for at := 0; at < len(rest); {
		if rest[at] == '#' && (at == 0 || rest[at-1] == ' ' || rest[at-1] == '\t') {
			return false
		}
		if rest[at] == '#' {
			at++
			continue
		}
		if strings.HasPrefix(rest[at:], "<<<") {
			at += 3
			continue
		}
		n := len(statementEnd.FindString(rest[at:]))
		if n == 0 || strings.HasPrefix(rest[at:], "<<") {
			return true
		}
		at += n
	}
	return false
}

// markerForm matches the end markers the desktop's grammar reads as bash
// does: without quotes, or in one pair of quotes without a backslash in
// double ones.
var markerForm = regexp.MustCompile(`^(?:[^'"]*|'[^']*'|"[^"\\]*")$`)

// heredocMarker returns the end marker that word, as written after "<<",
// stands for and whether any of it is quoted (Kse); ok is false if something
// is substituted in it or it is of another form than markerForm.
func heredocMarker(word string) (marker string, quoted, ok bool) {
	if !markerForm.MatchString(word) {
		return "", false, false
	}
	if word != "" && (word[0] == '\'' || word[0] == '"') {
		marker = word[1 : len(word)-1]
		return marker, true, word[0] == '\'' || !substitutedMarker.MatchString(marker)
	}
	if substitutedMarker.MatchString(word) {
		return "", false, false
	}
	marker = escaped.ReplaceAllStringFunc(word, func(s string) string {
		if s == "\\\n" {
			return ""
		}
		quoted = true
		return s[1:]
	})
	return marker, quoted, true
}

var (
	substitutedMarker = regexp.MustCompile("`|\\$[{(\\[\"'`]")
	escaped           = regexp.MustCompile(`(?s)\\.`)
)
