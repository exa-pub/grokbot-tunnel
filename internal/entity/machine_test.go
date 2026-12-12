package entity

import (
	"strings"
	"testing"
)

// Like the desktop's label: trimmed as JavaScript trims, cut to 100 code
// points, invalid UTF-8 replaced.
func TestNormalizeLabel(t *testing.T) {
	long := strings.Repeat("é", 150)
	for label, want := range map[string]string{
		"box":                    "box",
		" box\n":                 "box",
		"\ufeffbox\u00a0":        "box",
		"\u0085box":              "\u0085box",
		"":                       "",
		" \t ":                   "",
		long:                     strings.Repeat("é", 100),
		"bad\xffname":            "bad�name",
		strings.Repeat("😀", 101): strings.Repeat("😀", 100),
	} {
		if got := NormalizeLabel(label); got != want {
			t.Errorf("%q: got %q, want %q", label, got, want)
		}
	}
}
