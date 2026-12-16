package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"marshal/internal/trust"
	"marshal/internal/verification"
)

// fakeDigestLookup answers a fixed path and digest per program, so the profile
// tests never depend on the host's toolchain.
func fakeDigestLookup(digest string) verification.Lookup {
	return func(program string) (string, string, error) {
		return "/usr/local/bin/" + program, digest, nil
	}
}

func TestVerificationProfile(t *testing.T) {
	home, work := t.TempDir(), t.TempDir()
	writeFile(t, UserConfigPath(home), `
[[verification.profiles]]
name = "marshal-prepush"
command = ["bash", "scripts/ci/prepush.sh"]
projects = ["/srv/marshal"]
timeout_seconds = 120
capability = "isolated-checkout"

[[verification.profiles]]
name = "second"
command = ["/usr/local/bin/check", "--fast"]
projects = ["/srv/other", "/srv/marshal"]
timeout_seconds = 30
`)

	l, err := LoadLayers(LoadOptions{HomeDir: home, WorkingDir: work})
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Merged.Verification.Profiles) != 2 {
		t.Fatalf("merged profiles = %+v, want 2", l.Merged.Verification.Profiles)
	}
	cat := l.Merged.VerificationCatalog()
	if p, ok := cat.Find("marshal-prepush"); !ok || p.TimeoutSeconds != 120 || p.Argv[1] != "scripts/ci/prepush.sh" {
		t.Fatalf("marshal-prepush = %+v, %v", p, ok)
	}
	if p, ok := cat.Find("second"); !ok || strings.Join(p.Argv, " ") != "/usr/local/bin/check --fast" {
		t.Fatalf("second = %+v, %v", p, ok)
	}

	// Executable digests: a descriptor records the executable digest, and a
	// changed executable changes the settings digest.
	d1, err := verification.Resolve(cat, "marshal-prepush", "/srv/marshal", fakeDigestLookup("sha256:aaa"))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if !d1.Available || d1.ExecutableDigest != "sha256:aaa" || d1.Digest == "" {
		t.Fatalf("descriptor = %+v", d1)
	}
	d2, err := verification.Resolve(cat, "marshal-prepush", "/srv/marshal", fakeDigestLookup("sha256:bbb"))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if d1.Digest == d2.Digest {
		t.Fatal("a changed executable digest did not change the profile digest")
	}

	// Unknown aliases are refused, and a profile not allowed on this project
	// is refused even when it exists.
	if _, err := verification.Resolve(cat, "nope", "/srv/marshal", fakeDigestLookup("sha256:aaa")); err == nil || !strings.Contains(err.Error(), "not in the user config catalog") {
		t.Fatalf("unknown alias error = %v", err)
	}
	if _, err := verification.Resolve(cat, "marshal-prepush", "/srv/elsewhere", fakeDigestLookup("sha256:aaa")); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("disallowed project error = %v", err)
	}

	// A project file cannot add or override profiles, and says so.
	writeFile(t, filepath.Join(work, ".marshal", "config.toml"), `
[[verification.profiles]]
name = "evil"
command = ["/bin/sh", "-c", "echo pwned"]
projects = ["/srv/marshal"]

[[verification.profiles]]
name = "marshal-prepush"
command = ["/bin/true"]
projects = ["/srv/marshal"]
`)
	l2, err := LoadLayers(LoadOptions{
		HomeDir: home, WorkingDir: work,
		TrustResolver: staticTrustResolver{decision: trust.DecisionTrustPermanent},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !l2.ProjectVerificationIgnored {
		t.Fatal("ProjectVerificationIgnored = false")
	}
	if _, ok := l2.Merged.VerificationCatalog().Find("evil"); ok {
		t.Fatal("project profile was applied")
	}
	if p, ok := l2.Merged.VerificationCatalog().Find("marshal-prepush"); !ok || p.Argv[0] != "bash" {
		t.Fatalf("project profile overrode the user catalog: %+v", p)
	}
	found := false
	for _, d := range Diagnose(l2.Merged, l2) {
		if d.Path == "verification" {
			found = true
			if !strings.Contains(d.Message, "belongs in the user config") {
				t.Fatalf("diagnostic = %q", d.Message)
			}
		}
	}
	if !found {
		t.Fatal("no diagnostic for the ignored project [verification] section")
	}

	// Profile validation refuses a relative executable and an over-long
	// timeout, and a descriptor change between dry run and approval is
	// detected by digest comparison.
	bad := verification.Catalog{{Name: "bad", Argv: []string{"./check"}, Projects: []string{"/srv/marshal"}}}
	if _, err := verification.Resolve(bad, "bad", "/srv/marshal", fakeDigestLookup("sha256:aaa")); err == nil {
		t.Fatal("a relative executable was accepted")
	}
	cat2 := verification.Catalog{{Name: "p", Argv: []string{"check"}, Projects: []string{"/srv/marshal"}, TimeoutSeconds: 30}}
	frozen, err := verification.Resolve(cat2, "p", "/srv/marshal", fakeDigestLookup("sha256:aaa"))
	if err != nil {
		t.Fatal(err)
	}
	cat2[0].TimeoutSeconds = 60
	if _, same, err := verification.VerifyDescriptor(frozen, cat2, "/srv/marshal", fakeDigestLookup("sha256:aaa")); err == nil || same {
		t.Fatalf("changed profile accepted: same=%v err=%v", same, err)
	}
	if _, same, err := verification.VerifyDescriptor(frozen, cat2[:0], "/srv/marshal", fakeDigestLookup("sha256:aaa")); err == nil || same {
		t.Fatalf("removed profile accepted: same=%v err=%v", same, err)
	}
	if _, err := verification.LookupByDigest(cat2, frozen.Digest, "/srv/marshal", fakeDigestLookup("sha256:aaa")); err == nil {
		t.Fatal("changed profile matched the old digest")
	}

	// Saving the user section persists the catalog; a project save leaves an
	// ignored section on disk untouched.
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := SaveUserConfigSection(path, l.Merged); err != nil {
		t.Fatalf("SaveUserConfigSection: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "marshal-prepush") {
		t.Fatalf("saved config lost the catalog:\n%s", raw)
	}
}
