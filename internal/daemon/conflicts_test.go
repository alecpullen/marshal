package daemon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// collisionSpec is a named instance's unit with every claim set, so a test can
// change one of them and see the check refuse only that one.
func collisionSpec(home string, inst Instance) UnitSpec {
	paths := PathsForInstance(home, inst)
	return UnitSpec{
		Instance:           inst,
		Webbridge:          "/opt/marshal/webbridge",
		Marshal:            "/opt/marshal/marshal",
		Paths:              paths,
		Env:                map[string]string{"PATH": "/usr/bin:/bin"},
		WebListen:          "127.0.0.1:7700",
		PreviewListen:      "127.0.0.1:7800",
		PreviewURL:         "",
		ProjectsDir:        filepath.Join(home, "projects", inst.Name()),
		IdleSessionTimeout: 30 * time.Minute,
	}
}

// writeUnit writes a rendered unit where the manager for inst would look.
func writeUnit(t *testing.T, goos, home string, inst Instance, spec UnitSpec) string {
	t.Helper()
	m, err := newManagerInstance(goos, home, inst)
	if err != nil {
		t.Fatalf("newManagerInstance(%q): %v", goos, err)
	}
	if err := os.MkdirAll(m.UnitDir, 0o755); err != nil {
		t.Fatalf("make unit dir: %v", err)
	}
	rendered := SystemdUnit(spec)
	if goos == "darwin" {
		rendered = LaunchdPlist(spec)
	}
	if err := os.WriteFile(m.UnitPath(), rendered, 0o644); err != nil {
		t.Fatalf("write unit: %v", err)
	}
	return m.UnitPath()
}

// TestTheRenderedUnitReadsBack: a unit this package writes is read back into
// the program arguments it describes, on both platforms. Collision detection
// compares claims read from installed units, so this round trip is what makes
// the comparison true.
func TestTheRenderedUnitReadsBack(t *testing.T) {
	home := t.TempDir()
	inst, err := ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}
	spec := collisionSpec(home, inst)

	for _, goos := range []string{"linux", "darwin"} {
		t.Run(goos, func(t *testing.T) {
			path := writeUnit(t, goos, home, inst, spec)
			got, err := unitProgramArgs(goos, path)
			if err != nil {
				t.Fatalf("unitProgramArgs: %v", err)
			}
			want := append([]string{spec.Webbridge}, spec.Args()...)
			if len(got) != len(want) {
				t.Fatalf("read %d arguments, want %d: %v", len(got), len(want), got)
			}
			for i := range want {
				if got[i] != want[i] {
					t.Errorf("argument %d = %q, want %q", i, got[i], want[i])
				}
			}
			claim := claimFromArgs(inst, got)
			if claim.Socket != spec.Paths.Socket {
				t.Errorf("Socket = %q, want %q", claim.Socket, spec.Paths.Socket)
			}
			if claim.Projects != spec.ProjectsDir {
				t.Errorf("Projects = %q, want %q", claim.Projects, spec.ProjectsDir)
			}
			if want := []string{"7700", "7800"}; !equalLines(claim.Ports, want) {
				t.Errorf("Ports = %v, want %v", claim.Ports, want)
			}
			if goos == "darwin" {
				if got, want := unitLabel(goos, path), inst.Label(); got != want {
					t.Errorf("label = %q, want %q", got, want)
				}
			}
		})
	}
}

// TestCollisionsRefuseASharedSocketPortCheckoutOrLabel: each claim an instance
// makes is refused when the default instance's installed unit already makes
// it, and a claim that shares none of them is accepted.
func TestCollisionsRefuseASharedSocketPortCheckoutOrLabel(t *testing.T) {
	home := t.TempDir()
	inst, err := ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}

	// The default instance is installed with the same values; each subtest
	// then keeps exactly one of them for the named instance.
	defaultSpec := collisionSpec(home, DefaultInstance)
	defaultSpec.ProjectsDir = filepath.Join(home, "projects")
	writeUnit(t, "linux", home, DefaultInstance, defaultSpec)

	m, err := newManagerInstance("linux", home, inst)
	if err != nil {
		t.Fatalf("newManagerInstance: %v", err)
	}

	owned := collisionSpec(home, inst)
	// Distinct from the default's listeners, so only the mutated claim
	// collides.
	owned.WebListen = "127.0.0.1:8700"
	owned.PreviewListen = "127.0.0.1:8800"
	if err := m.CheckCollisions(owned); err != nil {
		t.Fatalf("distinct instances collide: %v", err)
	}

	for _, tc := range []struct {
		name    string
		mutate  func(*UnitSpec)
		wantSub string
	}{
		{
			name:    "socket",
			mutate:  func(u *UnitSpec) { u.Paths.Socket = defaultSpec.Paths.Socket },
			wantSub: "already answers on",
		},
		{
			name:    "web port",
			mutate:  func(u *UnitSpec) { u.WebListen = defaultSpec.WebListen },
			wantSub: "already publishes port 7700",
		},
		{
			name:    "preview port",
			mutate:  func(u *UnitSpec) { u.PreviewListen = defaultSpec.PreviewListen },
			wantSub: "already publishes port 7800",
		},
		{
			name:    "checkout",
			mutate:  func(u *UnitSpec) { u.ProjectsDir = defaultSpec.ProjectsDir },
			wantSub: "already serves the projects directory",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			spec := owned
			tc.mutate(&spec)
			err := m.CheckCollisions(spec)
			if err == nil {
				t.Fatalf("CheckCollisions accepted a shared %s", tc.name)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Errorf("error = %q, want it to mention %q", err, tc.wantSub)
			}
			if !strings.Contains(err.Error(), "default") {
				t.Errorf("error = %q, want it to name the instance that already has it", err)
			}
		})
	}
}

// TestAServiceLabelCollisionIsRefused: launchd loads the Label inside the
// plist, so a hand-edited or copied plist that carries this instance's label
// is a collision even when its file name says otherwise.
func TestAServiceLabelCollisionIsRefused(t *testing.T) {
	home := t.TempDir()
	inst, err := ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}
	m, err := newManagerInstance("darwin", home, inst)
	if err != nil {
		t.Fatalf("newManagerInstance: %v", err)
	}
	if err := os.MkdirAll(m.UnitDir, 0o755); err != nil {
		t.Fatalf("make unit dir: %v", err)
	}

	// Another instance's file, carrying this instance's label. Everything
	// else about it is that other instance's, so the label is the only
	// claim that collides.
	other := collisionSpec(home, Instance("other"))
	other.WebListen = "127.0.0.1:7701"
	other.PreviewListen = "127.0.0.1:7801"
	plist := string(LaunchdPlist(other))
	plist = strings.Replace(plist, other.Instance.Label(), inst.Label(), 1)
	path := filepath.Join(m.UnitDir, Instance("other").Label()+".plist")
	if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
		t.Fatalf("write plist: %v", err)
	}

	err = m.CheckCollisions(collisionSpec(home, inst))
	if err == nil {
		t.Fatalf("CheckCollisions accepted a shared service label")
	}
	if !strings.Contains(err.Error(), "service label") {
		t.Errorf("error = %q, want it to name the service label", err)
	}
}

// TestStartingRefusesAnInstalledUnitThatNowCollides: `daemon start` reads the
// unit already on disk and refuses it when a sibling has since claimed its
// socket, before the service manager would run it.
func TestStartingRefusesAnInstalledUnitThatNowCollides(t *testing.T) {
	home := t.TempDir()
	inst, err := ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}
	ours := collisionSpec(home, inst)
	writeUnit(t, "linux", home, inst, ours)

	m, err := newManagerInstance("linux", home, inst)
	if err != nil {
		t.Fatalf("newManagerInstance: %v", err)
	}
	if err := m.CheckInstalledCollisions(); err != nil {
		t.Fatalf("a lone installed unit collides: %v", err)
	}

	// The default instance is installed on the same socket.
	sibling := collisionSpec(home, DefaultInstance)
	sibling.Paths.Socket = ours.Paths.Socket
	writeUnit(t, "linux", home, DefaultInstance, sibling)

	if err := m.CheckInstalledCollisions(); err == nil {
		t.Fatalf("CheckInstalledCollisions accepted a shared socket")
	}

	// A missing unit has no claim to compare, and is not this check's
	// failure: the service manager is the authority on starting it.
	missing, err := newManagerInstance("linux", home, Instance("absent"))
	if err != nil {
		t.Fatalf("newManagerInstance: %v", err)
	}
	if err := missing.CheckInstalledCollisions(); err != nil {
		t.Errorf("CheckInstalledCollisions on a missing unit: %v", err)
	}
}

// TestCheckCollisionsRefusesAMismatchedInstance guards the one way a spec and
// its manager can disagree: a caller that forgot to set the instance would
// otherwise install the default label over a named instance's paths.
func TestCheckCollisionsRefusesAMismatchedInstance(t *testing.T) {
	home := t.TempDir()
	inst, err := ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}
	m, err := newManagerInstance("linux", home, inst)
	if err != nil {
		t.Fatalf("newManagerInstance: %v", err)
	}
	spec := collisionSpec(home, DefaultInstance)
	if err := m.CheckCollisions(spec); err == nil {
		t.Fatal("CheckCollisions accepted a default-instance unit for a named manager")
	}
}

// TestInstanceFromUnitFile pins the file-name rule both platforms use to name
// a sibling, including a dotted instance name.
func TestInstanceFromUnitFile(t *testing.T) {
	for _, tc := range []struct {
		goos string
		name string
		want Instance
		ok   bool
	}{
		{"linux", Unit, DefaultInstance, true},
		{"linux", "marshal-daemon-staging.service", Instance("staging"), true},
		{"linux", "marshal-daemon-a.b.service", Instance("a.b"), true},
		{"linux", "marshal-daemon-.service", "", false},
		{"linux", "marshal-daemons.service", "", false},
		{"linux", "other.service", "", false},
		{"darwin", Label + ".plist", DefaultInstance, true},
		{"darwin", Label + ".staging.plist", Instance("staging"), true},
		{"darwin", Label + ".a.b.plist", Instance("a.b"), true},
		{"darwin", Label + "..plist", "", false},
		{"darwin", "other.plist", "", false},
	} {
		t.Run(tc.goos+"/"+tc.name, func(t *testing.T) {
			got, ok := instanceFromUnitFile(tc.goos, tc.name)
			if ok != tc.ok {
				t.Fatalf("instanceFromUnitFile(%q, %q) ok = %v, want %v", tc.goos, tc.name, ok, tc.ok)
			}
			if ok && got != tc.want {
				t.Errorf("instanceFromUnitFile(%q, %q) = %q, want %q", tc.goos, tc.name, got, tc.want)
			}
		})
	}
}

// TestLoopbackPortOnlyNamesAPort keeps the port comparison to the addresses
// that have one: a unix socket and "off" are claims of their own kind.
func TestLoopbackPortOnlyNamesAPort(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"127.0.0.1:7700", "7700"},
		{"localhost:8080", "8080"},
		{"0.0.0.0:9000", "9000"},
		{"unix", ""},
		{"off", ""},
		{"/run/marshal/web.sock", ""},
		{"unix:/run/marshal/web.sock", ""},
		{"", ""},
	} {
		if got := loopbackPort(tc.in); got != tc.want {
			t.Errorf("loopbackPort(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// TestTheManagerRefusesAUnitForAnotherInstance keeps the manager's own guard:
// a unit installed through the wrong manager would carry the wrong label.
func TestTheManagerRefusesAUnitForAnotherInstance(t *testing.T) {
	home := t.TempDir()
	inst, err := ParseInstance("staging")
	if err != nil {
		t.Fatalf("ParseInstance: %v", err)
	}
	m, err := newManagerInstance("linux", home, inst)
	if err != nil {
		t.Fatalf("newManagerInstance: %v", err)
	}
	m.UID = 4242
	m.Run = (&fakeRunner{}).run

	spec := collisionSpec(home, DefaultInstance)
	if err := m.Install(context.Background(), spec); err == nil {
		t.Fatal("Install accepted a unit for another instance")
	}
}
