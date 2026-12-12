package computername

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/exa-pub/grokbot-tunnel/internal/pkg/compattest"
)

// Like the desktop's l6e: a host name without a .local suffix, cleaned.
func TestHost(t *testing.T) {
	for host, want := range map[string]string{
		"box":                           "box",
		" box\n":                        "box",
		"\ufeffbox\u00a0":               "box",
		"\u0085box":                     "box",
		"":                              "",
		" \t ":                          "",
		strings.Repeat("é", 150):        strings.Repeat("é", 100),
		"bad\xffname":                   "bad�name",
		strings.Repeat("😀", 101):        strings.Repeat("😀", 100),
		"my-laptop.local":               "my laptop",
		"My-Laptop-2.LOCAL.":            "My Laptop",
		"build-123.localdomain":         "build 123",
		"-.local":                       "-",
		"box.example.com":               "box.example.com",
		"box.example.local":             "box.example",
		"box...":                        "box",
		"a\tb\x01c\u200ed\u2066":        "a bcd",
		"line\nbreak":                   "line break",
		"x\u2028y":                      "x y",
		"mac-12.local":                  "mac",
		"mac-123.local":                 "mac 123",
		"name with space.local":         "name with space",
		"name_underscore-1.localdomain": "name_underscore-1",
	} {
		if got := Host(host); got != want {
			t.Errorf("%q: got %q, want %q", host, got, want)
		}
	}
}

// Like the desktop's d6e on Linux: the pretty host name, else the host name,
// else the fallback, else the platform.
func TestFromParts(t *testing.T) {
	for _, tc := range []struct {
		info     string
		ok       bool
		host     string
		fallback string
		want     string
	}{
		{"PRETTY_HOSTNAME=Work Laptop\n", true, "box", "", "Work Laptop"},
		{"PRETTY_HOSTNAME=\"Anna's \\\"Mac\\\"\"\n", true, "box", "", "Anna's \"Mac\""},
		{"PRETTY_HOSTNAME='quoted'\r\n", true, "box", "", "quoted"},
		{"  PRETTY_HOSTNAME = spaced  \n", true, "box", "", "spaced"},
		{"PRETTY_HOSTNAME=\nPRETTY_HOSTNAME=second\n", true, "box", "", "second"},
		{"PRETTY_HOSTNAME=\"\"\n", true, "box", "", "box"},
		{"PRETTY_HOSTNAME=a\rb\n", true, "box", "", "box"},
		{"PRETTY_HOSTNAME=studio-3.local\n", true, "box", "", "studio"},
		{"# PRETTY_HOSTNAME=x\nCHASSIS=laptop\n", true, "box", "", "box"},
		{"\u2028PRETTY_HOSTNAME=x\n", true, "box", "", "x"},
		{"\u0085PRETTY_HOSTNAME=x\n", true, "box", "", "box"},
		{"PRETTY_HOSTNAME=Work Laptop\n", false, "box", "", "box"},
		{"", true, "", "this computer", "this computer"},
		{"", true, " ", "", runtime.GOOS},
	} {
		if got := FromParts(tc.info, tc.ok, tc.host, tc.fallback); got != tc.want {
			t.Errorf("%q %v %q: got %q, want %q", tc.info, tc.ok, tc.host, got, tc.want)
		}
	}
}

// /etc/machine-info is read only as a regular file, not through a link.
func TestName(t *testing.T) {
	dir := t.TempDir()
	defer func(p string) { machineInfoPath = p }(machineInfoPath)
	machineInfoPath = filepath.Join(dir, "machine-info")
	if got := Name("box.local", ""); got != "box" {
		t.Fatal(got)
	}
	if err := os.WriteFile(filepath.Join(dir, "real"), []byte("PRETTY_HOSTNAME=Pretty\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "real"), machineInfoPath); err != nil {
		t.Fatal(err)
	}
	if got := Name("box", ""); got != "box" {
		t.Fatal("followed a link:", got)
	}
	if err := os.Remove(machineInfoPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "real"), machineInfoPath); err != nil {
		t.Fatal(err)
	}
	if got := Name("box", ""); got != "Pretty" {
		t.Fatal(got)
	}
}

// The computer is named exactly as the desktop names it (testdata/compat,
// "computerNames").
func TestReferenceComputerNames(t *testing.T) {
	ref := compattest.Load(t)
	if len(ref.ComputerNames) == 0 {
		t.Fatal("no reference")
	}
	for _, tc := range ref.ComputerNames {
		info, fallback := "", ""
		if tc.MachineInfo != nil {
			info = *tc.MachineInfo
		}
		if tc.Fallback != nil {
			fallback = *tc.Fallback
		}
		if got := FromParts(info, tc.MachineInfo != nil, tc.Hostname, fallback); got != tc.Name {
			t.Errorf("%q %q %q: got %q, want %q", info, tc.Hostname, fallback, got, tc.Name)
		}
	}
}
