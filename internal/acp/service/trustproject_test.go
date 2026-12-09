// internal/acp/service/trustproject_test.go
package service

// The project trust pair (plan 6 task 1): the engine's status for a session's
// own project, and the owner action bound to the revision it reviewed.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"marshal/internal/acpwire"
	"marshal/internal/trust"
)

// trustProject makes a project with a config in dataDir's store.
func trustProject(t *testing.T, body string) (root, dataDir string) {
	t.Helper()
	root = t.TempDir()
	dataDir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return root, dataDir
}

// TestProjectTrustAtReportsTheEngineDecision: the project-child read is the
// engine's answer — the configured data directory, the canonical root, the
// revision and the files it covers.
func TestProjectTrustAtReportsTheEngineDecision(t *testing.T) {
	root, dataDir := trustProject(t, "a = 1\n")

	status, err := ProjectTrustAt(root, dataDir)
	if err != nil {
		t.Fatalf("ProjectTrustAt: %v", err)
	}
	if !status.HasConfig || status.Trusted || !status.NeedsPrompt {
		t.Fatalf("status = %+v, want config present and untrusted", status)
	}
	if status.DataDir != dataDir {
		t.Fatalf("dataDir = %q, want the configured %q", status.DataDir, dataDir)
	}
	if want := trust.Canonicalize(root); status.Root != want {
		t.Fatalf("root = %q, want %q", status.Root, want)
	}
	if status.Fingerprint == "" {
		t.Fatal("the status has no fingerprint")
	}
	if len(status.Files) != 1 || status.Files[0].Kind != "config" {
		t.Fatalf("files = %+v, want the project config", status.Files)
	}
}

// TestAcceptProjectTrustAtBindsTheRevision covers drift and acceptance: the
// review's revision is accepted, and a revised project refuses the old one and
// answers Changed with the new review.
func TestAcceptProjectTrustAtBindsTheRevision(t *testing.T) {
	root, dataDir := trustProject(t, "a = 1\n")

	status, err := ProjectTrustAt(root, dataDir)
	if err != nil {
		t.Fatalf("ProjectTrustAt: %v", err)
	}
	accepted, err := AcceptProjectTrustAt(root, dataDir, status.Fingerprint, trust.DecisionTrustPermanent)
	if err != nil {
		t.Fatalf("AcceptProjectTrustAt: %v", err)
	}
	if accepted.Changed || !accepted.Status.Trusted {
		t.Fatalf("result = %+v, want an accepted trust", accepted)
	}

	// The project changes after the review.
	if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte("a = 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stale, err := AcceptProjectTrustAt(root, dataDir, status.Fingerprint, trust.DecisionTrustPermanent)
	if err != nil {
		t.Fatalf("AcceptProjectTrustAt with a stale revision: %v", err)
	}
	if !stale.Changed {
		t.Fatalf("result = %+v, want Changed", stale)
	}
	if stale.Status.Trusted || stale.Status.Fingerprint == status.Fingerprint {
		t.Fatalf("status = %+v, want the new revision and no trust", stale.Status)
	}
}

// TestAcceptProjectTrustAtRefusesASessionTrust: a temporary trust belongs to
// the terminal session that made it, so the project seam does not accept one.
func TestAcceptProjectTrustAtRefusesASessionTrust(t *testing.T) {
	root, dataDir := trustProject(t, "a = 1\n")
	if _, err := AcceptProjectTrustAt(root, dataDir, "reviewed", trust.DecisionTrustSession); err == nil {
		t.Fatal("a session trust was accepted for a project, want a refusal")
	}
}

// TestAcceptProjectTrustAtDeclineRecordsNothing: a decline leaves the project
// as it was and answers the status a later review would show.
func TestAcceptProjectTrustAtDeclineRecordsNothing(t *testing.T) {
	root, dataDir := trustProject(t, "a = 1\n")

	result, err := AcceptProjectTrustAt(root, dataDir, "", trust.DecisionDontTrust)
	if err != nil {
		t.Fatalf("AcceptProjectTrustAt: %v", err)
	}
	if result.Status.Trusted || result.Changed {
		t.Fatalf("result = %+v, want an untrusted project and no change", result)
	}
	if _, err := os.Stat(filepath.Join(dataDir, "trust.json")); !os.IsNotExist(err) {
		t.Fatalf("a decline wrote the trust store: %v", err)
	}
}

// TestProjectTrustAtReportsAnUnreadableConfig: a config the process cannot
// read is an error, so a bridge reports "unavailable" rather than "untrusted".
func TestProjectTrustAtReportsAnUnreadableConfig(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a 0000 file, so the denial cannot be produced")
	}
	root, dataDir := trustProject(t, "a = 1\n")
	path := filepath.Join(root, ".marshal", "config.toml")
	if err := os.Chmod(path, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })

	if _, err := ProjectTrustAt(root, dataDir); err == nil {
		t.Fatal("ProjectTrustAt of an unreadable config succeeded, want an error")
	}
}

// TestTheHostServesTheProjectTrustPairThroughItsDeps: the session-scoped host
// calls reach the runtime's own trust functions, and a host without them
// reports that it serves none rather than inventing an answer.
func TestTheHostServesTheProjectTrustPairThroughItsDeps(t *testing.T) {
	ctx := context.Background()
	served := acpwire.TrustStatus{Root: "/p", HasConfig: true, Trusted: true, Fingerprint: "rev"}
	host, sess := New(Deps{
		State: trustState(t),
		ProjectTrust: func(context.Context) (acpwire.TrustStatus, error) {
			return served, nil
		},
		AcceptProjectTrust: func(_ context.Context, reviewed string, decision trust.Decision) (acpwire.TrustAcceptResult, error) {
			if reviewed != "rev" || decision != trust.DecisionTrustPermanent {
				t.Errorf("accept got (%q, %q), want the reviewed revision and a permanent trust", reviewed, decision)
			}
			return acpwire.TrustAcceptResult{Status: served}, nil
		},
	})
	t.Cleanup(sess.Release)

	got, err := host.ProjectTrust(ctx)
	if err != nil {
		t.Fatalf("ProjectTrust: %v", err)
	}
	if got.Root != served.Root || !got.Trusted {
		t.Fatalf("ProjectTrust = %+v, want the deps' answer", got)
	}
	result, err := host.AcceptProjectTrust(ctx, "rev", acpwire.TrustPermanent)
	if err != nil {
		t.Fatalf("AcceptProjectTrust: %v", err)
	}
	if !result.Status.Trusted {
		t.Fatalf("AcceptProjectTrust = %+v, want the deps' answer", result)
	}

	// A session trust is refused: it belongs to the terminal session.
	if _, err := host.AcceptProjectTrust(ctx, "rev", acpwire.TrustSession); err == nil {
		t.Fatal("AcceptProjectTrust accepted a session trust, want a refusal")
	}
}

// TestTheHostWithoutTrustDepsServesNone: a runtime that has no project trust
// answers that, which the bridge reports as unavailable rather than untrusted.
func TestTheHostWithoutTrustDepsServesNone(t *testing.T) {
	ctx := context.Background()
	host, sess := New(Deps{State: trustState(t)})
	t.Cleanup(sess.Release)

	if _, err := host.ProjectTrust(ctx); !errors.Is(err, errNoProjectTrust) {
		t.Fatalf("ProjectTrust = %v, want errNoProjectTrust", err)
	}
	if _, err := host.AcceptProjectTrust(ctx, "rev", acpwire.TrustPermanent); !errors.Is(err, errNoProjectTrust) {
		t.Fatalf("AcceptProjectTrust = %v, want errNoProjectTrust", err)
	}
}
