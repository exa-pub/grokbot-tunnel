package install

import (
	"slices"
	"testing"
)

// FuzzQuoteExec checks that systemd, as modeled by splitSetting, reads the
// arguments back exactly as given.
func FuzzQuoteExec(f *testing.F) {
	f.Add("/usr/bin/grokbot-tunnel", "--root=/home/a b", "100%$HOME")
	f.Add("", `"quoted" 'single' \back;`, "\t")
	f.Fuzz(func(t *testing.T, a, b, c string) {
		args := []string{a, b, c}
		line, err := quoteExec(args)
		if err != nil {
			return
		}
		got, err := splitSetting(line, true)
		if err != nil || !slices.Equal(got, args) {
			t.Fatalf("%q -> %q -> %q, %v", args, line, got, err)
		}
	})
}

// FuzzQuoteEnv checks that an Environment= entry reads back as one word.
func FuzzQuoteEnv(f *testing.F) {
	f.Add("HOME=/home/a b")
	f.Add(`PS1=\u "%d"`)
	f.Add("=x")
	f.Fuzz(func(t *testing.T, kv string) {
		line, err := quoteEnv(kv)
		if err != nil {
			return
		}
		got, err := splitSetting(line, false)
		if err != nil || len(got) != 1 || got[0] != kv {
			t.Fatalf("%q -> %q -> %q, %v", kv, line, got, err)
		}
	})
}
