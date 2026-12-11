package daemon

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// installedUnit writes a unit file holding exactly argv, the way an earlier
// release's install did, so a test starts from the arguments a real host
// had — including ones this release's renderer has no field for.
func installedUnit(t *testing.T, goos, path string, argv []string) {
	t.Helper()
	var body string
	if goos == "darwin" {
		var b strings.Builder
		b.WriteString("<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n<plist version=\"1.0\">\n<dict>\n\t<key>Label</key>\n\t<string>dev.marshal.daemon</string>\n\t<key>ProgramArguments</key>\n\t<array>\n")
		for _, arg := range argv {
			b.WriteString("\t\t<string>" + xmlEscape(arg) + "</string>\n")
		}
		b.WriteString("\t</array>\n</dict>\n</plist>\n")
		body = b.String()
	} else {
		quoted := make([]string, len(argv))
		for i, arg := range argv {
			quoted[i] = systemdQuote(arg)
		}
		body = "[Service]\nExecStart=" + strings.Join(quoted, " ") + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// strixArgv is the unit a real host ran before adoption: the flags install
// writes, plus --max-concurrent, which an operator added by hand.
func strixArgv(f *launchFixture, extra ...string) []string {
	argv := []string{
		"/opt/marshal/webbridge",
		"--socket", f.paths.Socket,
		"--state-dir", f.paths.StateDir,
		"--workspace", f.paths.Registry,
		"--marshal-bin", "/opt/marshal/marshal",
		"--idle-session-timeout", "30m0s",
		"--max-concurrent", "8",
		"--egress", "off",
		"--web-listen", "127.0.0.1:7700",
		"--public-url", "https://host.example.ts.net:8443",
		"--secrets", "local", "--secrets-key-file", f.paths.SecretsKey,
	}
	argv = append(argv, extra...)
	return append(argv, "--oauth-refresh", "--tunnels")
}

func sortedCopy(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}

// TestAdoptGenerationCarriesServiceArgumentsVerbatim is the rule the first-adoption
// doc states: the arguments after `--` are the installed unit's own. A flag the
// spec has no field for survives adoption, once, unchanged and in order.
func TestAdoptGenerationCarriesServiceArgumentsVerbatim(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			extra := []string{"--future-flag=on", "--verbose", "--note", "two words"}
			var installed []string
			got := adoptInstalledFor(t, goos, func(f *launchFixture) []string {
				installed = strixArgv(f, extra...)
				installed = append(installed[:len(installed)-2:len(installed)-2], "--studio-drain-control", "--oauth-refresh", "--tunnels")
				return installed
			}, nil)

			// Nothing the installed unit passed is lost or added, and no flag is
			// written twice.
			if !equalStrings(sortedCopy(got), sortedCopy(installed)) {
				t.Errorf("the adopted unit carries\n%q\nwant exactly the installed arguments\n%q", got, installed)
			}
			seen := map[string]int{}
			for _, arg := range got {
				if strings.HasPrefix(arg, "--") {
					seen[strings.SplitN(arg, "=", 2)[0]]++
				}
			}
			for name, n := range seen {
				if n != 1 {
					t.Errorf("%s is written %d times in %q", name, n, got)
				}
			}
			// The arguments only the unit knows keep their order and stay
			// together with their values.
			carried := append([]string{"--max-concurrent", "8"}, extra...)
			at := indexOf(got, "--max-concurrent")
			if at < 0 || at+len(carried) > len(got) || !equalStrings(got[at:at+len(carried)], carried) {
				t.Errorf("the carried arguments are not contiguous and in order in %q, want %q", got, carried)
			}
			if got[0] != installed[0] {
				t.Errorf("the program = %q, want the installed %q", got[0], installed[0])
			}
		})
	}
}

// TestAdoptGenerationPinsTheStudioForTheManagedWebbridge: a managed unit runs the
// staged pair's own webbridge, which has no Studio beside it, so adoption names
// the one the installed webbridge found.
func TestAdoptGenerationPinsTheStudioForTheManagedWebbridge(t *testing.T) {
	base := func(f *launchFixture) []string { return strixArgv(f) }
	studio := "/opt/marshal/share/marshal/studio"
	found := func(webbridge string) string {
		if webbridge != "/opt/marshal/webbridge" {
			t.Errorf("the Studio was searched for beside %q, want the installed webbridge", webbridge)
		}
		return studio
	}
	count := func(args []string) (n int) {
		for _, arg := range args {
			if arg == "--studio-dir" || strings.HasPrefix(arg, "--studio-dir=") {
				n++
			}
		}
		return n
	}
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos+"/found", func(t *testing.T) {
			got := adoptInstalledFor(t, goos, base, found)
			if v, ok := flagValue(got, "--studio-dir"); !ok || v != studio || count(got) != 1 {
				t.Errorf("the adopted unit's arguments %q, want one --studio-dir %q", got, studio)
			}
		})
		t.Run(goos+"/none found", func(t *testing.T) {
			got := adoptInstalledFor(t, goos, base, func(string) string { return "" })
			if count(got) != 0 {
				t.Errorf("the adopted unit passes a Studio when none was found: %q", got)
			}
		})
		t.Run(goos+"/no finder", func(t *testing.T) {
			got := adoptInstalledFor(t, goos, base, nil)
			if count(got) != 0 {
				t.Errorf("the adopted unit passes a Studio with no finder: %q", got)
			}
		})
		for _, form := range []struct {
			name string
			args []string
		}{
			{"separate", []string{"--studio-dir", "/custom/studio"}},
			{"inline", []string{"--studio-dir=/custom/studio"}},
		} {
			t.Run(goos+"/installed "+form.name, func(t *testing.T) {
				got := adoptInstalledFor(t, goos, func(f *launchFixture) []string { return strixArgv(f, form.args...) },
					func(string) string { return studio })
				if count(got) != 1 {
					t.Fatalf("the unit's own --studio-dir was duplicated or lost: %q", got)
				}
				if !strings.Contains(strings.Join(got, " "), "/custom/studio") || strings.Contains(strings.Join(got, " "), studio) {
					t.Errorf("the unit's own Studio was replaced: %q", got)
				}
			})
		}
	}
}

// adoptInstalledFor adopts the unit build produces from a fresh fixture.
func adoptInstalledFor(t *testing.T, goos string, build func(*launchFixture) []string, find StudioFinder) []string {
	t.Helper()
	f := newLaunchFixture(t, DefaultInstance)
	unitDir := filepath.Join(f.home, "units")
	if err := os.MkdirAll(unitDir, 0o755); err != nil {
		t.Fatal(err)
	}
	m := &Manager{GOOS: goos, Home: f.home, UID: 501, UnitDir: unitDir}
	installedUnit(t, goos, m.UnitPath(), build(f))
	installed, ok, err := m.InstalledSpec()
	if err != nil || !ok {
		t.Fatalf("InstalledSpec = %+v, %v, %v", installed, ok, err)
	}
	adopted, err := AdoptGeneration(f.paths, installed, find)
	if err != nil {
		t.Fatalf("AdoptGeneration: %v", err)
	}
	rendered := SystemdUnit(adopted.Spec)
	if goos == "darwin" {
		rendered = LaunchdPlist(adopted.Spec)
	}
	if err := os.WriteFile(m.UnitPath(), rendered, 0o644); err != nil {
		t.Fatal(err)
	}
	read, err := unitProgramArgs(goos, m.UnitPath())
	if err != nil {
		t.Fatal(err)
	}
	return read[indexOf(read, "--")+1:]
}

// TestManagedUnitIsReadBackAndReinstalledWithoutLoss: a unit that already starts
// the launcher is read by its service arguments, and a reinstall built from the
// user's config keeps the carried arguments and the Studio.
func TestManagedUnitIsReadBackAndReinstalledWithoutLoss(t *testing.T) {
	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			f := newLaunchFixture(t, DefaultInstance)
			unitDir := filepath.Join(f.home, "units")
			if err := os.MkdirAll(unitDir, 0o755); err != nil {
				t.Fatal(err)
			}
			m := &Manager{GOOS: goos, Home: f.home, UID: 501, UnitDir: unitDir}
			installedUnit(t, goos, m.UnitPath(), strixArgv(f, "--future-flag", "x"))
			legacy, _, err := m.InstalledSpec()
			if err != nil {
				t.Fatal(err)
			}
			studio := "/opt/marshal/share/marshal/studio"
			adopted, err := AdoptGeneration(f.paths, legacy, func(string) string { return studio })
			if err != nil {
				t.Fatal(err)
			}
			rendered := SystemdUnit(adopted.Spec)
			if goos == "darwin" {
				rendered = LaunchdPlist(adopted.Spec)
			}
			if err := os.WriteFile(m.UnitPath(), rendered, 0o644); err != nil {
				t.Fatal(err)
			}

			managed, ok, err := m.InstalledSpec()
			if err != nil || !ok {
				t.Fatalf("InstalledSpec of the managed unit = %+v, %v, %v", managed, ok, err)
			}
			if managed.Webbridge != "/opt/marshal/webbridge" || managed.StudioDir != studio {
				t.Errorf("the managed unit reads back as %+v, want its webbridge and Studio", managed)
			}
			if want := []string{"--max-concurrent", "8", "--future-flag", "x"}; !equalStrings(managed.Carried, want) {
				t.Errorf("carried = %q, want %q", managed.Carried, want)
			}
			// A second adoption of the managed unit is a fixed point.
			again, err := AdoptGeneration(f.paths, managed, nil)
			if err != nil {
				t.Fatalf("second AdoptGeneration: %v", err)
			}
			if !equalStrings(again.Spec.Command(), adopted.Spec.Command()) {
				t.Errorf("re-adopting changed the unit:\n%q\nwas\n%q", again.Spec.Command(), adopted.Spec.Command())
			}

			// A reinstall from config: a fresh spec knows neither the carried
			// arguments nor the Studio.
			fresh := UnitSpec{Webbridge: "/opt/marshal/webbridge", Marshal: "/opt/marshal/marshal", Paths: f.paths, WebListen: "unix"}
			reinstalled := fresh.CarryInstalled(managed).WithStudioDir(func(string) string { return "/elsewhere" }).WithLauncher()
			args := reinstalled.Launch.Args
			if v, _ := flagValue(args, "--studio-dir"); v != studio {
				t.Errorf("the reinstalled Studio = %q, want the unit's %q", v, studio)
			}
			if v, _ := flagValue(args, "--web-listen"); v != "unix" {
				t.Errorf("the reinstalled unit lost the config's own value: %q", args)
			}
			if i := indexOf(args, "--max-concurrent"); i < 0 || args[i+1] != "8" || indexOf(args, "--future-flag") < 0 {
				t.Errorf("the reinstalled unit dropped carried arguments: %q", args)
			}
		})
	}
}

// TestUnitRenderNeverDuplicatesAnOwnedFlag: a flag the spec owns and a carried copy
// of it render once, from the spec.
func TestUnitRenderNeverDuplicatesAnOwnedFlag(t *testing.T) {
	spec := UnitSpec{
		Webbridge: "/w", Marshal: "/m", Paths: PathsFor(t.TempDir()),
		StudioDir: "/own", SecretsKey: "/key",
		Carried: []string{"--studio-dir", "/old", "--web-listen=unix", "--secrets", "local", "--keep", "1", "--oauth-refresh"},
	}
	args := spec.Args()
	for _, flag := range []string{"--studio-dir", "--web-listen", "--secrets", "--oauth-refresh"} {
		n := 0
		for _, arg := range args {
			if arg == flag || strings.HasPrefix(arg, flag+"=") {
				n++
			}
		}
		want := 1
		if flag == "--web-listen" {
			want = 0
		}
		if n != want {
			t.Errorf("%s appears %d times in %q, want %d", flag, n, args, want)
		}
	}
	if v, _ := flagValue(args, "--studio-dir"); v != "/own" {
		t.Errorf("the spec's own Studio lost to a carried copy: %q", args)
	}
	if v, ok := flagValue(args, "--keep"); !ok || v != "1" {
		t.Errorf("an unowned carried flag was dropped: %q", args)
	}
}
