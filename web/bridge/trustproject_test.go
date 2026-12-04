package bridge

// The engine-backed trust seam (plan 6 task 1): the bridge asks a registered
// project's own child for the engine's decision, and offers the owner action
// that settles it. The display-only badge in trustinfo_test.go is a different
// thing and stays; these cases are about the gates.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
)

// trustFleet is a fleet whose project is registered in a real git checkout and
// whose project child is a fake agent answering project/trust, so the bridge's
// trust reads run end to end without a real marshal.
func trustFleet(t *testing.T, root string) (*Fleet, *fakeAgent) {
	t.Helper()
	f := testFleet(t)
	if err := f.ws.AddProject(root); err != nil {
		t.Fatal(err)
	}
	agent := newFakeAgent()
	f.newProjectChild = func(_, _ string) (*Child, error) {
		return &Child{Transport: agent}, nil
	}
	return f, agent
}

// trustProjectRoot makes a checkout the bridge can register: a git root with a
// project config, so trust is relevant to it.
func trustProjectRoot(t *testing.T) string {
	t.Helper()
	root := gitCheckout(t)
	if err := os.MkdirAll(filepath.Join(root, ".marshal"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".marshal", "config.toml"), []byte("a = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return root
}

// scriptedTrust gives f a project child that answers project/trust from
// decide, so a fixture that means "this project is trusted" tells the engine's
// side of the seam as well as the display badge.
//
// The engine's own rules — the hash, the store, the recheck — are tested in
// internal/trust and internal/acp/service. A bridge test scripts the child's
// answer the same way it scripts every other method, because web/ may not
// import the engine to compute it.
func scriptedTrust(f *Fleet, decide func(root string) bool) {
	f.newProjectChild = func(root, _ string) (*Child, error) {
		agent := newFakeAgent()
		agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
			if method != "project/trust" {
				return nil, nil, false
			}
			// decide is asked at answer time, so a test that flips a project's
			// trust between calls is seen by the child the fleet already has.
			trusted := decide(root)
			return map[string]any{
				"root":        root,
				"hasConfig":   true,
				"trusted":     trusted,
				"needsPrompt": !trusted,
				"fingerprint": "scripted-revision",
			}, nil, true
		}
		return &Child{Transport: agent}, nil
	}
}

// TestProjectTrustStatusReadsTheEngine: the bridge's trust read is the engine's
// answer, asked of the project's own child, and it carries no path.
func TestProjectTrustStatusReadsTheEngine(t *testing.T) {
	root := trustProjectRoot(t)
	f, agent := trustFleet(t, root)
	ctx := context.Background()

	agent.results["project/trust"] = map[string]any{
		"root":        root,
		"hasConfig":   true,
		"trusted":     false,
		"needsPrompt": true,
		"fingerprint": "rev-1",
		"files":       []any{map[string]any{"path": filepath.Join(".marshal", "config.toml"), "kind": "config"}},
	}

	status, err := f.projectTrustStatus(ctx, root)
	if err != nil {
		t.Fatalf("projectTrustStatus: %v", err)
	}
	if got := projectTrustState(status); got != "untrusted" {
		t.Fatalf("state = %q, want untrusted", got)
	}
	if status.Fingerprint != "rev-1" || len(status.Files) != 1 {
		t.Fatalf("status = %+v, want the engine's revision and file", status)
	}
	// No path crossed the wire: the project is the child's own root.
	for _, params := range agent.calls("project/trust") {
		if params != "" && params != "null" {
			t.Fatalf("project/trust carried params %q, want none", params)
		}
	}
}

// TestProjectTrustStatusOnlyNamesRegisteredProjects: a root the bridge does not
// register is refused before any child is asked, so browser input can never
// become an arbitrary filesystem path.
func TestProjectTrustStatusOnlyNamesRegisteredProjects(t *testing.T) {
	f, agent := trustFleet(t, trustProjectRoot(t))
	if _, err := f.projectTrustStatus(context.Background(), t.TempDir()); err == nil {
		t.Fatal("projectTrustStatus of an unregistered root succeeded, want a refusal")
	}
	if got := len(agent.calls("project/trust")); got != 0 {
		t.Fatalf("the child was asked %d times about an unregistered root", got)
	}
}

// TestProjectHealthReportsTheEngineTrust covers all four answers: the engine's
// trust, and "unavailable" when it cannot be obtained.
func TestProjectHealthReportsTheEngineTrust(t *testing.T) {
	root := trustProjectRoot(t)
	f, agent := trustFleet(t, root)
	ctx := context.Background()

	health := func() string {
		t.Helper()
		h, err := f.ProjectHealth(ctx, root)
		if err != nil {
			t.Fatalf("ProjectHealth: %v", err)
		}
		return h.Trust
	}

	agent.results["project/trust"] = map[string]any{"root": root, "hasConfig": true, "trusted": true, "fingerprint": "rev-1"}
	if got := health(); got != "trusted" {
		t.Fatalf("health trust = %q, want trusted", got)
	}

	agent.results["project/trust"] = map[string]any{"root": root, "hasConfig": true, "trusted": false, "needsPrompt": true}
	if got := health(); got != "untrusted" {
		t.Fatalf("health trust = %q, want untrusted", got)
	}

	agent.results["project/trust"] = map[string]any{"root": root, "hasConfig": false}
	if got := health(); got != "na" {
		t.Fatalf("health trust = %q, want na", got)
	}

	// A child that cannot answer leaves the trust unavailable, never
	// untrusted: the operator is told nobody could ask.
	agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method == "project/trust" {
			return nil, &rpcError{Code: -32000, Message: "no engine"}, true
		}
		return nil, nil, false
	}
	if got := health(); got != TrustUnavailable {
		t.Fatalf("health trust = %q, want %q", got, TrustUnavailable)
	}
}

// TestTrustOwnerActionIsOffOnTheNetworkListenerUntilEnabled: the owner action
// writes the host's trust store, so a proxy-protected listener serves it only
// when provisioning enabled it, and says how to enable it when off.
func TestTrustOwnerActionIsOffOnTheNetworkListenerUntilEnabled(t *testing.T) {
	root := trustProjectRoot(t)
	f, agent := trustFleet(t, root)
	agent.results["project/trust"] = map[string]any{"root": root, "hasConfig": true, "trusted": false, "fingerprint": "rev-1"}
	s := NewServer(f)

	rec := doReq(t, s, http.MethodGet, trustOwnerPath+"?project="+root, nil, nil)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("review while off = %d, want 403", rec.Code)
	}
	var refused struct {
		Error   string `json:"error"`
		Setting string `json:"setting"`
	}
	decodeBody(t, rec, &refused)
	if refused.Setting != "web_trust_owner" || refused.Error == "" {
		t.Fatalf("refusal = %+v, want the setting that enables it", refused)
	}

	s.SetTrustOwnerAction(true)
	rec = doReq(t, s, http.MethodGet, trustOwnerPath+"?project="+root, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("review while on = %d: %s", rec.Code, rec.Body.String())
	}
	var review trustReview
	decodeBody(t, rec, &review)
	if review.Project != root || review.State != "untrusted" || review.Fingerprint != "rev-1" {
		t.Fatalf("review = %+v", review)
	}
}

// TestSettlingTrustBindsTheReviewedRevision: a decision at the reviewed
// revision is accepted, and a project that changed since the review answers a
// conflict carrying the new review.
func TestSettlingTrustBindsTheReviewedRevision(t *testing.T) {
	root := trustProjectRoot(t)
	f, agent := trustFleet(t, root)
	s := NewServer(f)
	s.SetTrustOwnerAction(true)

	agent.results["project/trust_accept"] = map[string]any{
		"status": map[string]any{"root": root, "hasConfig": true, "trusted": true, "fingerprint": "rev-1", "reviewed": "rev-1"},
	}
	rec := doReq(t, s, http.MethodPost, trustOwnerPath, map[string]string{
		"project": root, "fingerprint": "rev-1", "decision": "trust_permanent",
	}, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("accept = %d: %s", rec.Code, rec.Body.String())
	}
	var accepted trustReview
	decodeBody(t, rec, &accepted)
	if accepted.State != "trusted" || accepted.Stale {
		t.Fatalf("review = %+v, want an accepted trust", accepted)
	}
	if got := agent.calls("project/trust_accept"); len(got) != 1 {
		t.Fatalf("the child was asked to accept %d times, want once", len(got))
	}

	// The project changed since the review: nothing is recorded, and the new
	// review comes back with the conflict.
	agent.results["project/trust_accept"] = map[string]any{
		"status":  map[string]any{"root": root, "hasConfig": true, "trusted": false, "fingerprint": "rev-2", "needsPrompt": true},
		"changed": true,
	}
	rec = doReq(t, s, http.MethodPost, trustOwnerPath, map[string]string{
		"project": root, "fingerprint": "rev-1", "decision": "trust_permanent",
	}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("stale accept = %d, want 409", rec.Code)
	}
	var stale trustReview
	decodeBody(t, rec, &stale)
	if !stale.Stale || stale.Fingerprint != "rev-2" {
		t.Fatalf("review = %+v, want the new revision marked stale", stale)
	}
}

// TestSettlingTrustRefusesAnotherDaemonsReview: a review names the daemon it
// belongs to, and a decision for another daemon is refused rather than applied
// to this host's project.
func TestSettlingTrustRefusesAnotherDaemonsReview(t *testing.T) {
	root := trustProjectRoot(t)
	f, _ := trustFleet(t, root)
	s := NewServer(f)
	s.SetDaemonInfo(DaemonInfo{Socket: "/run/marshal/daemon.sock"})
	s.SetTrustOwnerAction(true)

	rec := doReq(t, s, http.MethodPost, trustOwnerPath, map[string]string{
		"project": root, "daemon": "/run/other/daemon.sock", "fingerprint": "rev-1", "decision": "trust_permanent",
	}, nil)
	if rec.Code != http.StatusConflict {
		t.Fatalf("another daemon's review = %d, want 409", rec.Code)
	}
}

// TestSettlingTrustRefusesASessionTrust: a temporary trust is the terminal's,
// so the owner action does not accept one.
func TestSettlingTrustRefusesASessionTrust(t *testing.T) {
	root := trustProjectRoot(t)
	f, _ := trustFleet(t, root)
	s := NewServer(f)
	s.SetTrustOwnerAction(true)

	rec := doReq(t, s, http.MethodPost, trustOwnerPath, map[string]string{
		"project": root, "fingerprint": "rev-1", "decision": "trust_session",
	}, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a session trust = %d, want 400", rec.Code)
	}
}

// TestWorkspaceSelectionRefusesAnUnavailableTrust: a repo template is read only
// when the engine says its project is trusted, and a trust nobody could obtain
// is its own refusal rather than "untrusted".
func TestWorkspaceSelectionRefusesAnUnavailableTrust(t *testing.T) {
	root := trustProjectRoot(t)
	f, agent := trustFleet(t, root)
	ctx := context.Background()
	ref := WSRef{Name: "svc", Source: "repo"}

	agent.results["project/trust"] = map[string]any{"root": root, "hasConfig": true, "trusted": false, "needsPrompt": true}
	if _, err := f.ResolveWorkspaceIn(ctx, ref, root, root); !errors.Is(err, ErrUntrustedRepoTemplate) {
		t.Fatalf("resolve with an untrusted project = %v, want ErrUntrustedRepoTemplate", err)
	}

	agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method == "project/trust" {
			return nil, &rpcError{Code: -32000, Message: "no engine"}, true
		}
		return nil, nil, false
	}
	if _, err := f.ResolveWorkspaceIn(ctx, ref, root, root); !errors.Is(err, ErrTrustUnavailable) {
		t.Fatalf("resolve with an unavailable trust = %v, want ErrTrustUnavailable", err)
	}
}

// TestFactoryPreflightRefusesAnUnavailableTrust: the preflight tells a trust
// that could not be obtained apart from a project that is not trusted.
//
// The preflight checks the repository and the route before it asks about
// trust, so the case is driven through the gate it shares with health and
// workspace selection: an engine that cannot answer is an error the caller
// reports as unavailable, and it is never read as "untrusted".
func TestFactoryPreflightRefusesAnUnavailableTrust(t *testing.T) {
	root := trustProjectRoot(t)
	f, agent := trustFleet(t, root)

	agent.handler = func(method string, params json.RawMessage) (any, *rpcError, bool) {
		if method == "project/trust" {
			return nil, &rpcError{Code: -32000, Message: "no engine"}, true
		}
		return nil, nil, false
	}
	// The gate the preflight reads: an unavailable trust refuses the project,
	// and the refusal is the unavailable path, not "not trusted".
	trusted, err := f.repoTemplateTrusted(context.Background(), root)
	if trusted {
		t.Fatal("an unavailable trust counted as trusted")
	}
	if !errors.Is(err, ErrTrustUnavailable) {
		t.Fatalf("repoTemplateTrusted = %v, want ErrTrustUnavailable", err)
	}
}
