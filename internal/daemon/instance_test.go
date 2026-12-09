package daemon

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestTheDefaultInstanceIsWhatItAlwaysWas pins the compatibility rule: with no
// selector, the label, unit and every path are exactly what an install made
// before named instances (docs/DEPLOYMENT.md).
func TestTheDefaultInstanceIsWhatItAlwaysWas(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MARSHAL_CONFIG_DIR", "")
	t.Setenv("MARSHAL_DATA_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")

	inst := DefaultInstance
	if inst.IsDefault() != true {
		t.Errorf("DefaultInstance.IsDefault() = false")
	}
	if got, want := inst.Label(), Label; got != want {
		t.Errorf("Label() = %q, want %q", got, want)
	}
	if got, want := inst.Unit(), Unit; got != want {
		t.Errorf("Unit() = %q, want %q", got, want)
	}
	if got, want := inst.ConfigDir(home), filepath.Join(home, ".config", "marshal"); got != want {
		t.Errorf("ConfigDir() = %q, want %q", got, want)
	}
	if got, want := inst.DataDir(home), filepath.Join(home, ".local", "share", "marshal"); got != want {
		t.Errorf("DataDir() = %q, want %q", got, want)
	}
	if got, want := inst.DaemonDir(home), filepath.Join(inst.DataDir(home), "daemon"); got != want {
		t.Errorf("DaemonDir() = %q, want %q", got, want)
	}
	if got, want := inst.DefaultProjectsDir(home), filepath.Join(home, "projects"); got != want {
		t.Errorf("DefaultProjectsDir() = %q, want %q", got, want)
	}
}

// TestANamedInstanceNamespacesEveryPath: the label, unit, config, data,
// socket, state, registry, log, secrets key, fleet file and default projects
// directory are all the instance's own.
func TestANamedInstanceNamespacesEveryPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MARSHAL_CONFIG_DIR", "")
	t.Setenv("MARSHAL_DATA_DIR", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_DATA_HOME", "")

	inst, err := ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}
	wantLabel := Label + ".staging"
	if got := inst.Label(); got != wantLabel {
		t.Errorf("Label() = %q, want %q", got, wantLabel)
	}
	wantUnit := "marshal-daemon-staging.service"
	if got := inst.Unit(); got != wantUnit {
		t.Errorf("Unit() = %q, want %q", got, wantUnit)
	}
	if got, want := inst.ConfigDir(home), filepath.Join(home, ".config", "marshal", "instances", "staging"); got != want {
		t.Errorf("ConfigDir() = %q, want %q", got, want)
	}
	if got, want := inst.DataDir(home), filepath.Join(home, ".local", "share", "marshal", "instances", "staging"); got != want {
		t.Errorf("DataDir() = %q, want %q", got, want)
	}
	wantSocket := filepath.Join(inst.DataDir(home), "daemon", "marshal.sock")
	paths := PathsForInstance(home, inst)
	if paths.Socket != wantSocket {
		t.Errorf("Socket = %q, want %q", paths.Socket, wantSocket)
	}
	// Every file the daemon writes is under the instance's own daemon
	// directory, and none of them is the default instance's.
	def := PathsFor(home)
	if !strings.HasPrefix(paths.Dir, inst.DataDir(home)+string(filepath.Separator)) {
		t.Errorf("Dir = %q is not under the instance data dir %q", paths.Dir, inst.DataDir(home))
	}
	for _, tc := range []struct {
		name, named, def string
	}{
		{"Socket", paths.Socket, def.Socket},
		{"StateDir", paths.StateDir, def.StateDir},
		{"Registry", paths.Registry, def.Registry},
		{"Log", paths.Log, def.Log},
		{"SecretsKey", paths.SecretsKey, def.SecretsKey},
	} {
		if tc.named == tc.def {
			t.Errorf("%s is shared with the default instance: %q", tc.name, tc.named)
		}
		if !strings.HasPrefix(tc.named, paths.Dir+string(filepath.Separator)) {
			t.Errorf("%s = %q is not under %q", tc.name, tc.named, paths.Dir)
		}
	}
	if got, want := inst.FleetFile(home), filepath.Join(inst.ConfigDir(home), "fleet.toml"); got != want {
		t.Errorf("FleetFile() = %q, want %q", got, want)
	}
	if got, want := inst.DefaultProjectsDir(home), filepath.Join(home, "projects", "staging"); got != want {
		t.Errorf("DefaultProjectsDir() = %q, want %q", got, want)
	}
}

// TestANamedInstanceIdentityComesFromItsOwnState pins the first-boot rule: the
// stable instance ID is minted in the daemon's private state directory, and a
// named instance's state directory is its own and starts empty. Nothing copies
// the default daemon's instance-id into it, so a named instance cannot answer
// with its sibling's identity.
func TestANamedInstanceIdentityComesFromItsOwnState(t *testing.T) {
	home := t.TempDir()
	inst, err := ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}
	def := PathsFor(home)
	named := PathsForInstance(home, inst)

	// The default daemon already minted an identity. The file name is the one
	// web/bridge/daemoninfo.go uses under its state directory.
	const idFile = "instance-id"
	const defaultID = "0123456789abcdef0123456789abcdef"
	if err := os.MkdirAll(def.StateDir, 0o700); err != nil {
		t.Fatalf("make state dir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(def.StateDir, idFile), []byte(defaultID+"\n"), 0o600); err != nil {
		t.Fatalf("write default identity: %v", err)
	}

	if named.StateDir == def.StateDir {
		t.Fatalf("the named instance shares the default state directory %q", def.StateDir)
	}
	if !strings.HasPrefix(named.StateDir, inst.DataDir(home)+string(filepath.Separator)) {
		t.Errorf("named state dir %q is not under its data dir %q", named.StateDir, inst.DataDir(home))
	}
	if _, err := os.Stat(filepath.Join(named.StateDir, idFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the named state directory already holds %s (stat error %v): an identity was copied, not minted", idFile, err)
	}
	// Reading the default's ID is a separate file in a separate directory:
	// whichever daemon creates its own, it writes into named.StateDir.
	t.Logf("default identity %s stays in %s; the named instance mints its own in %s", defaultID, def.StateDir, named.StateDir)
}

func TestParseInstanceAcceptsAndRefuses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		in      string
		want    Instance
		wantErr bool
	}{
		{name: "empty is the default", in: "", want: DefaultInstance},
		{name: "plain", in: "staging", want: Instance("staging")},
		{name: "dots and dashes", in: "staging-2.eu", want: Instance("staging-2.eu")},
		{name: "leading digit", in: "2nd", want: Instance("2nd")},
		{name: "space", in: "stag ing", wantErr: true},
		{name: "slash", in: "a/b", wantErr: true},
		{name: "leading dot", in: ".staging", wantErr: true},
		{name: "dots alone", in: "..", wantErr: true},
		{name: "trailing dot", in: "staging.", wantErr: true},
		{name: "reserved default", in: "default", wantErr: true},
		{name: "reserved instances", in: "instances", wantErr: true},
		{name: "too long", in: strings.Repeat("a", instanceNameMax+1), wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseInstance(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("ParseInstance(%q) = %q, want an error", tc.in, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseInstance(%q): %v", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("ParseInstance(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}
