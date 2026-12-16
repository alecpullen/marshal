package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestGiteaDeclaredForgejoServerWorksAndSaysSo: a repository declared gitea whose
// server is Forgejo keeps working for every operation the probe finds, and the
// preflight carries a notice telling the person which kind to declare (design
// F6, F7, decision 3).
//
// The declaration is not corrected here and nothing is refused: the notice is
// the whole change, because a person reading it can fix the entry and a factory
// that stopped over it would be worse than one that says so.
func TestGiteaDeclaredForgejoServerWorksAndSaysSo(t *testing.T) {
	resetForgeProbes()
	t.Cleanup(resetForgeProbes)

	// A Forgejo instance: it answers its own version endpoint, and publishes the
	// real description, so the probe finds every operation present.
	description := forgejoDescription(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/forgejo/v1/version":
			_, _ = w.Write([]byte(`{"version":"17.0.0+forgejo"}`))
		// Gitea answers 404 here, which is how the two are told apart; this
		// instance answers, so the product is Forgejo whatever was declared.
		case "/api/v1/version":
			_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
		case "/swagger.v1.json":
			out, err := json.Marshal(description)
			if err != nil {
				t.Errorf("marshal the description: %v", err)
				return
			}
			_, _ = w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	f := newFactoryDefaultsFixture(t)
	if err := f.fleet.ws.PutRepo(Repo{
		ID:      "mismatch-repo",
		URL:     "https://code.example.com/owner/repo.git",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		// The declaration disagrees with the instance behind it.
		Forge:   "gitea",
		APIBase: srv.URL + "/api/v1",
		CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("fixture API is %T, want *factoryAPI", f.api)
	}

	if err := api.preflight(context.Background(), FactoryConfig{
		RepoID:             "mismatch-repo",
		ProjectRoot:        f.root,
		TargetBranch:       "main",
		Native:             true,
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}, "mismatch-preflight"); err != nil {
		t.Fatalf("a gitea-declared Forgejo server was refused: %v", err)
	}

	// It keeps working for every operation the probe found: nothing the factory
	// asks for is missing on this instance.
	repo, ok := f.fleet.ws.Repo("mismatch-repo")
	if !ok {
		t.Fatal("the repository is not registered")
	}
	forge, err := ForgeFor(repo, srv.Client())
	if err != nil {
		t.Fatalf("build the forge: %v", err)
	}
	capabilities, err := FactoryCapabilities(context.Background(), forge, repo, Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the capabilities: %v", err)
	}
	if missing, ok := capabilities.FirstMissing(FactoryRequiredOperations); ok {
		t.Fatalf("a working instance is missing the required operation %q", missing)
	}
	for _, op := range FactoryForgeOperations {
		if op == FactoryOperationReRunCheck {
			if capabilities.Supports(op) {
				t.Fatal("a Gitea-family instance claims a check re-run its API does not offer")
			}
			continue
		}
		if !capabilities.Supports(op) {
			reason, _ := capabilities.Reason(op)
			t.Fatalf("a working instance is missing %q: %s", op, reason)
		}
	}

	// And it says so: the probe is recorded on the repository, naming the
	// product the instance reports and the kind to declare.
	if repo.Probe == nil {
		t.Fatal("the preflight recorded no probe on the repository")
	}
	if repo.Probe.Product != ForgeProductForgejo {
		t.Fatalf("the recorded product is %q, want %q", repo.Probe.Product, ForgeProductForgejo)
	}
	if repo.Probe.Version != "17.0.0+forgejo" {
		t.Fatalf("the recorded version is %q, want the instance's own", repo.Probe.Version)
	}
	if repo.Probe.Source != "description" {
		t.Fatalf("the probe answered from %q, want the description", repo.Probe.Source)
	}
	if !strings.Contains(repo.Probe.Notice, ForgeProductForgejo) {
		t.Fatalf("the notice is %q, want it to name %q", repo.Probe.Notice, ForgeProductForgejo)
	}
	// The notice is the only change: the declaration itself is left for the
	// person to correct.
	if repo.Forge != "gitea" {
		t.Fatalf("the declaration was rewritten to %q, want it left alone", repo.Forge)
	}
}

// TestMatchingDeclarationCarriesNoNotice: a repository whose declaration agrees
// with its instance records the probe and no notice, so the notice means
// something when it appears (decision 3).
func TestMatchingDeclarationCarriesNoNotice(t *testing.T) {
	resetForgeProbes()
	t.Cleanup(resetForgeProbes)

	description := forgejoDescription(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/forgejo/v1/version":
			_, _ = w.Write([]byte(`{"version":"17.0.0"}`))
		case "/swagger.v1.json":
			out, err := json.Marshal(description)
			if err != nil {
				t.Errorf("marshal the description: %v", err)
				return
			}
			_, _ = w.Write(out)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	f := newFactoryDefaultsFixture(t)
	if err := f.fleet.ws.PutRepo(Repo{
		ID:      "agreeing-repo",
		URL:     "https://code.example.com/owner/repo.git",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		Forge:   "forgejo",
		APIBase: srv.URL + "/api/v1",
		CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("fixture API is %T, want *factoryAPI", f.api)
	}
	if err := api.preflight(context.Background(), FactoryConfig{
		RepoID:             "agreeing-repo",
		ProjectRoot:        f.root,
		TargetBranch:       "main",
		Native:             true,
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}, "agreeing-preflight"); err != nil {
		t.Fatalf("a forgejo repository on a Forgejo instance was refused: %v", err)
	}
	repo, ok := f.fleet.ws.Repo("agreeing-repo")
	if !ok || repo.Probe == nil {
		t.Fatal("the preflight recorded no probe on the repository")
	}
	if repo.Probe.Product != ForgeProductForgejo {
		t.Fatalf("the recorded product is %q, want %q", repo.Probe.Product, ForgeProductForgejo)
	}
	if repo.Probe.Notice != "" {
		t.Fatalf("an agreeing declaration carries the notice %q", repo.Probe.Notice)
	}
}
