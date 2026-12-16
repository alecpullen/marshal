package ocr

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeRuleFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rule.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

const validRuleJSON = `{"rules":[{"path":"**/*","rule":"","merge_system_rule":true}]}`

// profileFixture builds a valid ProfileSpec over a trusted project root and
// returns the binary and rule paths so a subtest can change them.
func profileFixture(t *testing.T) (root, binary, rule string, spec ProfileSpec) {
	t.Helper()
	root = t.TempDir()
	binary = makeExecutable(t, "#!/bin/sh\nexit 0\n")
	rule = writeRuleFile(t, validRuleJSON)
	spec = ProfileSpec{
		Alias:        "local",
		Binary:       binary,
		BinarySHA256: fileSHA256(t, binary),
		Version:      "1.0.0",
		Provider:     "local",
		Model:        "qwen3-coder",
		Endpoint:     "http://127.0.0.1:11434/v1",
		SecretEnv:    "OCR_TEST_API_KEY",
		Rule:         rule,
		RuleSHA256:   fileSHA256(t, rule),
		Projects:     []string{root},
	}
	return root, binary, rule, spec
}

func lookupValue(v string) SecretLookup {
	return func(name string) (string, bool) {
		if name == "OCR_TEST_API_KEY" {
			return v, true
		}
		return "", false
	}
}

func TestOCRProfile(t *testing.T) {
	t.Run("resolves an allowed profile and freezes nonsecret settings", func(t *testing.T) {
		root, binary, rule, spec := profileFixture(t)
		g, err := ResolveProfile(spec, ProjectIdentity{Root: root}, lookupValue("sk-test-secret"))
		if err != nil {
			t.Fatalf("ResolveProfile: %v", err)
		}
		if g.Alias != "local" || g.Digest == "" || g.Project != root {
			t.Fatalf("grant = %+v", g)
		}
		if g.Profile.BinaryPath != binary || g.Profile.BinarySHA256 != spec.BinarySHA256 {
			t.Fatalf("profile binary = %+v", g.Profile)
		}
		if g.Profile.Version != spec.Version || g.Profile.Provider != "local" || g.Profile.Model != "qwen3-coder" {
			t.Fatalf("profile fields = %+v", g.Profile)
		}
		if g.Profile.Endpoint != spec.Endpoint {
			t.Fatalf("profile endpoint = %q, want %q", g.Profile.Endpoint, spec.Endpoint)
		}
		if g.Profile.RulePath != rule || g.Profile.RuleSHA256 != spec.RuleSHA256 {
			t.Fatalf("profile rule = %+v", g.Profile)
		}
		// SecretRef carries the resolved value; the digest never freezes it.
		if g.Profile.SecretRef != "sk-test-secret" {
			t.Fatalf("SecretRef = %q", g.Profile.SecretRef)
		}
		if strings.Contains(g.Digest, "sk-test-secret") {
			t.Fatal("digest carries the secret value")
		}
		// Different secret values leave the digest unchanged.
		g2, err := ResolveProfile(spec, ProjectIdentity{Root: root}, lookupValue("sk-another-secret"))
		if err != nil {
			t.Fatalf("ResolveProfile with another secret: %v", err)
		}
		if g2.Digest != g.Digest {
			t.Fatalf("digest changed with the secret value: %q vs %q", g2.Digest, g.Digest)
		}
		// Changing a nonsecret setting changes the digest.
		changed := spec
		changed.Model = "qwen3-coder-next"
		if changed.Digest() == spec.Digest() {
			t.Fatal("digest unchanged when the model changed")
		}
		// The policy version is frozen into the digest.
		if profileDigestFor(spec, "ocr-grant/v1") == profileDigestFor(spec, "ocr-grant/v2") {
			t.Fatal("digest does not include the policy version")
		}
		// The allowed project list is sorted canonically: order does not
		// change the digest.
		other := t.TempDir()
		a := spec
		a.Projects = []string{root, other}
		b := spec
		b.Projects = []string{other, root}
		if a.Digest() != b.Digest() {
			t.Fatal("digest depends on allowed project ordering")
		}
	})

	t.Run("missing permission declines an unlisted project", func(t *testing.T) {
		_, _, _, spec := profileFixture(t)
		elsewhere := t.TempDir()
		_, err := ResolveProfile(spec, ProjectIdentity{Root: elsewhere}, lookupValue("sk-test-secret"))
		if CodeOf(err) != CodeProfileDenied {
			t.Fatalf("err = %v (code %q), want %q", err, CodeOf(err), CodeProfileDenied)
		}
		empty := spec
		empty.Projects = nil
		_, err = ResolveProfile(empty, ProjectIdentity{Root: spec.Projects[0]}, lookupValue("sk-test-secret"))
		if CodeOf(err) != CodeProfileDenied {
			t.Fatalf("no projects: err = %v (code %q), want %q", err, CodeOf(err), CodeProfileDenied)
		}
	})

	t.Run("identity unavailable declines execution", func(t *testing.T) {
		root, _, _, spec := profileFixture(t)
		_, err := ResolveProfile(spec, ProjectIdentity{}, lookupValue("sk-test-secret"))
		if CodeOf(err) != CodeIdentityUnavailable {
			t.Fatalf("empty identity: err = %v (code %q), want %q", err, CodeOf(err), CodeIdentityUnavailable)
		}
		_, err = ResolveProfile(spec, ProjectIdentity{Root: filepath.Join(root, "missing")}, lookupValue("sk-test-secret"))
		if CodeOf(err) != CodeIdentityUnavailable {
			t.Fatalf("missing root: err = %v (code %q), want %q", err, CodeOf(err), CodeIdentityUnavailable)
		}
		_, err = ResolveProfile(spec, ProjectIdentity{Root: "relative/root"}, lookupValue("sk-test-secret"))
		if CodeOf(err) != CodeIdentityUnavailable {
			t.Fatalf("relative root: err = %v (code %q), want %q", err, CodeOf(err), CodeIdentityUnavailable)
		}
	})

	t.Run("symlink aliases resolve to the canonical project only", func(t *testing.T) {
		root, _, _, spec := profileFixture(t)
		linkDir := t.TempDir()
		alias := filepath.Join(linkDir, "project-alias")
		if err := os.Symlink(root, alias); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		// The driver supplies the project through a symlink alias; the
		// canonical root is allowed.
		g, err := ResolveProfile(spec, ProjectIdentity{Root: alias}, lookupValue("sk-test-secret"))
		if err != nil {
			t.Fatalf("aliased identity: %v", err)
		}
		if g.Project != canonicalOrClean(root) {
			t.Fatalf("grant project = %q, want canonical root %q", g.Project, canonicalOrClean(root))
		}
		// The allowed list names the alias instead of the real path.
		aliased := spec
		aliased.Projects = []string{alias}
		if _, err := ResolveProfile(aliased, ProjectIdentity{Root: root}, lookupValue("sk-test-secret")); err != nil {
			t.Fatalf("allowed alias for canonical identity: %v", err)
		}
		// A clone at another path is a different project and stays denied.
		clone := t.TempDir()
		if err := os.Symlink(root, filepath.Join(clone, "link-back")); err != nil {
			t.Skipf("symlink unsupported: %v", err)
		}
		if _, err := ResolveProfile(spec, ProjectIdentity{Root: clone}, lookupValue("sk-test-secret")); CodeOf(err) != CodeProfileDenied {
			t.Fatalf("clone err = %v (code %q), want %q", err, CodeOf(err), CodeProfileDenied)
		}
	})

	t.Run("missing secrets decline execution", func(t *testing.T) {
		root, _, _, spec := profileFixture(t)
		_, err := ResolveProfile(spec, ProjectIdentity{Root: root}, func(string) (string, bool) { return "", false })
		if CodeOf(err) != CodeSecretMissing {
			t.Fatalf("missing env: err = %v (code %q), want %q", err, CodeOf(err), CodeSecretMissing)
		}
		_, err = ResolveProfile(spec, ProjectIdentity{Root: root}, func(string) (string, bool) { return "", true })
		if CodeOf(err) != CodeSecretMissing {
			t.Fatalf("empty env: err = %v (code %q), want %q", err, CodeOf(err), CodeSecretMissing)
		}
		_, err = ResolveProfile(spec, ProjectIdentity{Root: root}, nil)
		if CodeOf(err) != CodeSecretMissing {
			t.Fatalf("nil lookup: err = %v (code %q), want %q", err, CodeOf(err), CodeSecretMissing)
		}
		// A profile with no secret reference needs no lookup.
		noSecret := spec
		noSecret.SecretEnv = ""
		g, err := ResolveProfile(noSecret, ProjectIdentity{Root: root}, nil)
		if err != nil {
			t.Fatalf("no secret ref: %v", err)
		}
		if g.Profile.SecretRef != "" {
			t.Fatalf("SecretRef = %q, want empty", g.Profile.SecretRef)
		}
	})

	t.Run("changed binary and rule digests decline execution", func(t *testing.T) {
		root, binary, rule, spec := profileFixture(t)
		if err := os.WriteFile(binary, []byte("#!/bin/sh\necho changed\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		_, err := ResolveProfile(spec, ProjectIdentity{Root: root}, lookupValue("sk-test-secret"))
		if CodeOf(err) != CodeBinaryUntrusted {
			t.Fatalf("changed binary: err = %v (code %q), want %q", err, CodeOf(err), CodeBinaryUntrusted)
		}

		root, _, rule, spec = profileFixture(t)
		if err := os.WriteFile(rule, []byte(`{"rules":[{"path":"**/*","rule":"different"}]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err = ResolveProfile(spec, ProjectIdentity{Root: root}, lookupValue("sk-test-secret"))
		if CodeOf(err) != CodeRuleUntrusted {
			t.Fatalf("changed rule: err = %v (code %q), want %q", err, CodeOf(err), CodeRuleUntrusted)
		}

		// A changed declared digest also changes the frozen profile digest.
		_, _, _, spec = profileFixture(t)
		other := spec
		other.BinarySHA256 = strings.Repeat("0", 64)
		if other.Digest() == spec.Digest() {
			t.Fatal("digest unchanged when binary_sha256 changed")
		}
		other = spec
		other.RuleSHA256 = strings.Repeat("0", 64)
		if other.Digest() == spec.Digest() {
			t.Fatal("digest unchanged when rule_sha256 changed")
		}
	})
}
