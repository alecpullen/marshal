package fleetprofile

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeFile writes a private fleet.toml holding body.
func writeFile(t *testing.T, dir, body string) string {
	t.Helper()
	path := filepath.Join(dir, "fleet.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write fleet.toml: %v", err)
	}
	return path
}

// TestTheInstanceFieldLoads: a host's table may name the daemon it reaches on
// that SSH destination, additively: a table without one is the default daemon.
func TestTheInstanceFieldLoads(t *testing.T) {
	dir := t.TempDir()
	path := writeFile(t, dir, `
[hosts.box]
ssh = "you@box"

[hosts.box-staging]
ssh = "you@box"
instance = "staging"
`)
	f, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := f.Hosts["box"].Instance; got != "" {
		t.Errorf("box.Instance = %q, want the empty default", got)
	}
	if got := f.Hosts["box-staging"].Instance; got != "staging" {
		t.Errorf("box-staging.Instance = %q, want %q", got, "staging")
	}
}

// TestAddHostWritesTheInstance: the write side persists the field, and a
// reload reads it back.
func TestAddHostWritesTheInstance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fleet.toml")

	if err := AddHost(path, Host{Name: "box", SSH: "you@box", Notify: true}); err != nil {
		t.Fatalf("AddHost(default): %v", err)
	}
	if err := AddHost(path, Host{Name: "box-staging", SSH: "you@box", Instance: "staging", Notify: true}); err != nil {
		t.Fatalf("AddHost(staging): %v", err)
	}

	f, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := f.Hosts["box"].Instance; got != "" {
		t.Errorf("box.Instance = %q, want empty", got)
	}
	if got := f.Hosts["box-staging"].Instance; got != "staging" {
		t.Errorf("box-staging.Instance = %q, want staging", got)
	}
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fleet.toml: %v", err)
	}
	if !strings.Contains(string(src), `instance = "staging"`) {
		t.Errorf("fleet.toml does not carry the instance line:\n%s", src)
	}
	// The default table writes no instance line, so an older reader sees the
	// file it always saw.
	if strings.Count(string(src), "instance = ") != 1 {
		t.Errorf("fleet.toml carries %d instance lines, want 1:\n%s", strings.Count(string(src), "instance = "), src)
	}

	if err := RemoveHost(path, "box-staging"); err != nil {
		t.Fatalf("RemoveHost: %v", err)
	}
	f, err = Load(path)
	if err != nil {
		t.Fatalf("Load after remove: %v", err)
	}
	if _, ok := f.Hosts["box-staging"]; ok {
		t.Error("box-staging survived RemoveHost")
	}
}

// TestASecondAliasForOneDestinationMustNameItsInstance: two aliases reaching
// one SSH destination are two daemons, and the second has to say which one it
// is. The first may leave instance unset.
func TestASecondAliasForOneDestinationMustNameItsInstance(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fleet.toml")
	if err := AddHost(path, Host{Name: "box", SSH: "you@box", Notify: true}); err != nil {
		t.Fatalf("AddHost(box): %v", err)
	}

	// A second alias for the same destination with no instance is the same
	// daemon twice: refused, naming the alias that already has it.
	err := AddHost(path, Host{Name: "box2", SSH: "you@box", Notify: true})
	if err == nil {
		t.Fatal("AddHost accepted two aliases for one daemon")
	}
	if !strings.Contains(err.Error(), "box") || !strings.Contains(err.Error(), "--instance") {
		t.Errorf("error = %q, want it to name the existing alias and the flag", err)
	}

	// An explicit "default" is still the same daemon.
	if err := AddHost(path, Host{Name: "box2", SSH: "you@box", Instance: "default", Notify: true}); err == nil {
		t.Fatal("AddHost accepted an explicit default over the unnamed default")
	}

	// A different instance on the same destination is allowed.
	if err := AddHost(path, Host{Name: "box-staging", SSH: "you@box", Instance: "staging", Notify: true}); err != nil {
		t.Fatalf("AddHost(staging): %v", err)
	}
	// And that instance cannot be added twice either.
	if err := AddHost(path, Host{Name: "box-staging2", SSH: "you@box", Instance: "staging", Notify: true}); err == nil {
		t.Fatal("AddHost accepted the same instance twice")
	}

	// A different destination is independent.
	if err := AddHost(path, Host{Name: "other", SSH: "you@other", Notify: true}); err != nil {
		t.Fatalf("AddHost(other): %v", err)
	}
}

// TestResolveRejectsAnAmbiguousDestination: a probe that names a destination
// and no instance cannot choose between two aliases, and says so instead of
// guessing.
func TestResolveRejectsAnAmbiguousDestination(t *testing.T) {
	f := File{
		Path: "/home/u/.config/marshal/fleet.toml",
		Hosts: map[string]Host{
			"box":         {Name: "box", SSH: "you@box"},
			"box-staging": {Name: "box-staging", SSH: "you@box", Instance: "staging"},
			"solo":        {Name: "solo", SSH: "you@solo"},
		},
	}

	// One alias, unnamed instance: the destination selects it.
	got, err := f.Resolve("you@solo", "")
	if err != nil {
		t.Fatalf("Resolve(solo): %v", err)
	}
	if got.Name != "solo" {
		t.Errorf("Resolve(solo) = %q, want solo", got.Name)
	}

	// Two aliases, no instance: ambiguous.
	_, err = f.Resolve("you@box", "")
	if err == nil {
		t.Fatal("Resolve accepted an ambiguous destination")
	}
	for _, want := range []string{"box", "box-staging", "instance", "--host"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error = %q, want it to mention %q", err, want)
		}
	}

	// The instance chooses.
	got, err = f.Resolve("you@box", "staging")
	if err != nil {
		t.Fatalf("Resolve(box, staging): %v", err)
	}
	if got.Name != "box-staging" {
		t.Errorf("Resolve(box, staging) = %q, want box-staging", got.Name)
	}
	got, err = f.Resolve("you@box", "default")
	if err != nil {
		t.Fatalf("Resolve(box, default): %v", err)
	}
	if got.Name != "box" {
		t.Errorf("Resolve(box, default) = %q, want box", got.Name)
	}

	// An instance the destination does not reach is named as such.
	if _, err := f.Resolve("you@box", "ci"); err == nil {
		t.Fatal("Resolve accepted an instance no alias names")
	}
	// A destination the file does not reach names the hosts it does have.
	if _, err := f.Resolve("you@missing", ""); err == nil {
		t.Fatal("Resolve accepted an unknown destination")
	}
}

// TestAnInvalidInstanceIsRefused: a name the command line could not have
// accepted would never reach a daemon, so the file refuses it too.
func TestAnInvalidInstanceIsRefused(t *testing.T) {
	dir := t.TempDir()
	for _, instance := range []string{"a/b", "stag ing", ".hidden", "..", strings.Repeat("a", 33)} {
		t.Run(instance, func(t *testing.T) {
			path := writeFile(t, dir, "[hosts.box]\nssh = \"you@box\"\ninstance = \""+instance+"\"\n")
			if _, err := Load(path); err == nil {
				t.Fatalf("Load accepted instance %q", instance)
			}
			if err := AddHost(filepath.Join(dir, "other.toml"), Host{Name: "box", SSH: "you@box", Instance: instance, Notify: true}); err == nil {
				t.Fatalf("AddHost accepted instance %q", instance)
			}
		})
	}
}
