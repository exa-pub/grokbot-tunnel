package install

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/exa-pub/grokbot-tunnel/internal/entity"
)

// Flags of install and connect, as the unit file has them.
const (
	flagPermission    = "permission"
	flagRoot          = "root"
	flagLabel         = "label"
	flagDebug         = "debug"
	flagClientVersion = "client-version"
	flagNoAutoUpdate  = "no-auto-update"
)

// Settings are the options of the service that a later install keeps.
type Settings struct {
	Permission    string // "" leaves the choice to Grok Bot's settings
	Root          string
	Label         string
	Debug         bool
	ClientVersion string // set only if the user chose one
	AutoUpdate    bool   // install the daily update timer
}

// Options configure Install.
type Options struct {
	Settings
	// Given reports whether a flag was given. Those that were not keep the
	// value of the installed service, unless Reset is set. Nil means none.
	Given func(flag string) bool
	Reset bool
	// Packaged is set in builds of a package manager, which updates them.
	Packaged bool
	Version  string // version of this binary
}

// settings returns the settings to install: those given and, for the others,
// those of the service installed in dir, which it names on out.
func (o Options) settings(dir string, out io.Writer) (Settings, error) {
	s := o.Settings
	if !o.Reset {
		installed, ok, err := installedSettings(dir)
		if err != nil {
			return Settings{}, fmt.Errorf("read the options of the installed service: %w; "+
				"run install with --reset and all the options you want", err)
		}
		if ok {
			var kept Settings
			s, kept = o.merge(installed)
			if err := printKept(kept, out); err != nil {
				return Settings{}, err
			}
		}
	}
	if o.Packaged {
		s.AutoUpdate = false
	}
	return s, nil
}

// merge returns the settings given and, for the others, those installed; kept
// holds only the latter.
func (o Options) merge(installed Settings) (s, kept Settings) {
	s, kept.AutoUpdate = o.Settings, true
	given := func(flag string) bool { return o.Given != nil && o.Given(flag) }
	for _, f := range []struct {
		flag     string
		to, keep *string
		from     string
	}{
		{flagPermission, &s.Permission, &kept.Permission, installed.Permission},
		{flagRoot, &s.Root, &kept.Root, installed.Root},
		{flagLabel, &s.Label, &kept.Label, installed.Label},
		{flagClientVersion, &s.ClientVersion, &kept.ClientVersion, installed.ClientVersion},
	} {
		if !given(f.flag) {
			*f.to, *f.keep = f.from, f.from
		}
	}
	if !given(flagDebug) {
		s.Debug, kept.Debug = installed.Debug, installed.Debug
	}
	if !given(flagNoAutoUpdate) {
		s.AutoUpdate, kept.AutoUpdate = installed.AutoUpdate, installed.AutoUpdate
	}
	return s, kept
}

func printKept(kept Settings, out io.Writer) error {
	args := kept.args()
	if !kept.AutoUpdate {
		args = append(args, "--"+flagNoAutoUpdate)
	}
	if len(args) == 0 {
		return nil
	}
	line, err := quoteExec(args)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Kept from the installed service: %s\n"+
		"Give an option again to change it, or --reset to start from the defaults.\n", line)
	return nil
}

// connectArgs validates the settings and renders the arguments of connect.
func (s Settings) connectArgs() ([]string, error) {
	if s.Permission != "" {
		if _, err := entity.ParseMode(s.Permission); err != nil {
			return nil, fmt.Errorf("invalid permission %q", s.Permission)
		}
	}
	if s.Root != "" {
		root, err := filepath.Abs(s.Root)
		if err != nil {
			return nil, err
		}
		if st, err := os.Stat(root); err != nil || !st.IsDir() {
			return nil, fmt.Errorf("--root %s is not a directory", root)
		}
		s.Root = root
	}
	return s.args(), nil
}

func (s Settings) args() []string {
	var args []string
	add := func(flag, value string) {
		if value != "" {
			args = append(args, "--"+flag, value)
		}
	}
	add(flagPermission, s.Permission)
	add(flagRoot, s.Root)
	add(flagLabel, s.Label)
	if s.Debug {
		args = append(args, "--"+flagDebug)
	}
	add(flagClientVersion, s.ClientVersion)
	return args
}

// installedSettings reads the settings back from the units in dir; ok is
// false if the service is not installed. The unit file is the only place
// that holds them, so that they cannot differ from what the service runs
// with, and services installed by older versions have them too.
func installedSettings(dir string) (s Settings, ok bool, err error) {
	unit, err := os.ReadFile(filepath.Join(dir, TunnelUnit))
	if errors.Is(err, os.ErrNotExist) {
		return Settings{}, false, nil
	} else if err != nil {
		return Settings{}, false, err
	}
	if s, err = unitSettings(string(unit)); err != nil {
		return Settings{}, false, err
	}
	_, err = os.Stat(filepath.Join(dir, UpdateTimer))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Settings{}, false, err
	}
	s.AutoUpdate = err == nil
	return s, true, nil
}

// unitSettings parses the ExecStart= of a unit rendered by tunnelUnit.
func unitSettings(unit string) (Settings, error) {
	var args []string
	for line := range strings.Lines(unit) {
		if v, ok := strings.CutPrefix(strings.TrimRight(line, "\n"), "ExecStart="); ok {
			var err error
			if args, err = splitSetting(v, true); err != nil {
				return Settings{}, err
			}
		}
	}
	if len(args) < 2 || args[1] != "connect" {
		return Settings{}, errors.New("no connect command in " + TunnelUnit)
	}
	var s Settings
	values := map[string]*string{
		"--" + flagPermission: &s.Permission, "--" + flagRoot: &s.Root,
		"--" + flagLabel: &s.Label, "--" + flagClientVersion: &s.ClientVersion,
	}
	for args = args[2:]; len(args) > 0; args = args[1:] {
		if args[0] == "--"+flagDebug {
			s.Debug = true
			continue
		}
		v, ok := values[args[0]]
		if !ok || len(args) == 1 {
			return Settings{}, fmt.Errorf("unexpected argument %q in %s", args[0], TunnelUnit)
		}
		*v = args[1]
		args = args[1:]
	}
	return s, nil
}
