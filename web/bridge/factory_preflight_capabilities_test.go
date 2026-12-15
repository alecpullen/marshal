package bridge

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// preflightForge is the forge a preflight test asks about: the required factory
// interfaces are genuinely there, and the capability report is whatever the
// test states. A forge's report is therefore the only thing that decides the
// answer, which is what "the preflight asks, not names" means.
type preflightForge struct {
	factoryCoreForge
	report    []FactoryForgeCapability
	reportErr error
}

func (f preflightForge) FactoryCapabilities(context.Context, Repo, Credential) ([]FactoryForgeCapability, error) {
	return f.report, f.reportErr
}

func (preflightForge) MergeFactoryPR(context.Context, Repo, FactoryPRMergeRequest, Credential) error {
	return nil
}

// readOnlyForge is a forge with no factory lifecycle at all: it is a Forge and
// nothing more, which is what a forge kind that only serves discovery and pull
// requests looks like.
type readOnlyForge struct{ factoryForgeStubs }

// factoryCapabilityReport answers a report naming every operation the factory
// asks for, with the given ones marked unsupported for the stated reason.
func factoryCapabilityReport(missing map[FactoryForgeOperation]string) []FactoryForgeCapability {
	report := make([]FactoryForgeCapability, 0, len(FactoryForgeOperations))
	for _, op := range FactoryForgeOperations {
		if reason, ok := missing[op]; ok {
			report = append(report, FactoryForgeCapability{Operation: op, Supported: false, Reason: reason})
			continue
		}
		report = append(report, FactoryForgeCapability{Operation: op, Supported: true})
	}
	return report
}

// preflightWithForge runs the preflight against a repository of the named forge
// kind and the forge a test supplies, so the answer comes from the capabilities
// and never from the kind.
func preflightWithForge(t *testing.T, kind string, forge Forge) error {
	t.Helper()
	f := newFactoryDefaultsFixture(t)
	if err := f.fleet.ws.PutRepo(Repo{
		ID:      "cap-repo",
		URL:     "https://code.example.invalid/owner/repo.git",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		Forge:   kind,
		CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	f.fleet.forgeBuild = func(Repo, *http.Client) (Forge, error) { return forge, nil }
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("fixture API is %T, want *factoryAPI", f.api)
	}
	return api.preflight(context.Background(), FactoryConfig{
		RepoID:             "cap-repo",
		ProjectRoot:        f.root,
		TargetBranch:       "main",
		Native:             true,
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}, "capability-preflight")
}

// TestPreflightAcceptsAForgeWithTheRequiredSet: a repository is accepted
// because its forge performs what the factory needs, whatever the forge is
// called. The forge here is declared "gitea", a kind the factory used to refuse
// by name.
func TestPreflightAcceptsAForgeWithTheRequiredSet(t *testing.T) {
	err := preflightWithForge(t, "gitea", preflightForge{report: factoryCapabilityReport(nil)})
	if err != nil {
		t.Fatalf("a forge with the required set was refused: %v", err)
	}
	// The required set is what decides: the same forge with only an optional
	// operation removed is still accepted.
	err = preflightWithForge(t, "gitea", preflightForge{report: factoryCapabilityReport(map[FactoryForgeOperation]string{
		FactoryOperationRetarget:     "this instance cannot retarget",
		FactoryOperationDescription:  "this instance cannot rewrite a description",
		FactoryOperationDeleteBranch: "this instance cannot delete a branch",
	})})
	if err != nil {
		t.Fatalf("a forge missing only optional operations was refused: %v", err)
	}
}

// preflightWithRealForge runs the preflight against a repository of the named
// forge kind with the forge this bridge builds for it, so the test exercises the
// real forge and its probe rather than a stand-in report. The fixture leaves
// fleet.forgeBuild nil, so the forge is the one ForgeFor answers for the kind.
func preflightWithRealForge(t *testing.T, kind, apiBase string) (*factoryDefaultsFixture, error) {
	t.Helper()
	resetForgeProbes()
	f := newFactoryDefaultsFixture(t)
	if err := f.fleet.ws.PutRepo(Repo{
		ID:      "cap-repo",
		URL:     "https://code.example.invalid/owner/repo.git",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		Forge:   kind,
		APIBase: apiBase,
		CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("fixture API is %T, want *factoryAPI", f.api)
	}
	return f, api.preflight(context.Background(), FactoryConfig{
		RepoID:             "cap-repo",
		ProjectRoot:        f.root,
		TargetBranch:       "main",
		Native:             true,
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}, "real-forge-preflight")
}

// TestPreflightAcceptsAnUnreachableInstanceOnTheFamilyClaims: an instance that
// answers nothing is "could not ask", not "this forge cannot do it". The design
// says a temporary outage never becomes a refusal (F7), so the family's claims
// stand — exactly as forgeActionsReadsFor falls back at use — and the run
// starts. Nothing was learned, so nothing is recorded and no notice is invented.
func TestPreflightAcceptsAnUnreachableInstanceOnTheFamilyClaims(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	// Closed before use: nothing is listening, so every probe read is a
	// transport error and not one of them answers.
	srv.Close()
	f, err := preflightWithRealForge(t, "gitea", srv.URL+"/api/v1")
	if err != nil {
		t.Fatalf("an unreachable instance refused the run: %v", err)
	}
	repo, ok := f.fleet.ws.Repo("cap-repo")
	if !ok {
		t.Fatal("the repository is gone from the workspace")
	}
	if repo.Probe != nil {
		t.Fatalf("a probe that could not ask recorded %+v", *repo.Probe)
	}
}

// TestPreflightStillRefusesAnEntryItCannotProbe: a repository whose own entry
// gives the probe nothing to ask — here no API base — is a configuration fault,
// not an outage, so it is still refused, naming the forge.
func TestPreflightStillRefusesAnEntryItCannotProbe(t *testing.T) {
	_, err := preflightWithRealForge(t, "gitea", "")
	if !errors.Is(err, errFactoryConfig) {
		t.Fatalf("an entry with no API base = %v, want a configuration refusal", err)
	}
	refusal, ok := factoryRefusalOf(err)
	if !ok {
		t.Fatalf("the refusal is %T, not a factory refusal", err)
	}
	if refusal.Field != "config.repoId" {
		t.Fatalf("the refusal names field %q, want config.repoId", refusal.Field)
	}
	if want := "gitea capabilities unavailable"; refusal.Reason != want {
		t.Fatalf("the refusal says %q, want %q", refusal.Reason, want)
	}
}

// TestPreflightRefusalNamesTheForgeAndTheMissingOperation: the refusal says
// which forge and which operation, so a person can tell a forge that needs
// upgrading from a repository that needs moving.
func TestPreflightRefusalNamesTheForgeAndTheMissingOperation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		kind   string
		forge  preflightForge
		reason string
	}{
		{
			name: "merge with head guard",
			kind: "gitea",
			forge: preflightForge{report: factoryCapabilityReport(map[FactoryForgeOperation]string{
				FactoryOperationMergeHeadGuard: "no head guard in this API version",
			})},
			reason: "gitea: merge with head guard unsupported (no head guard in this API version)",
		},
		{
			name: "observe CI",
			kind: "forgejo",
			forge: preflightForge{report: factoryCapabilityReport(map[FactoryForgeOperation]string{
				FactoryOperationObserveCI: "Actions is turned off",
			})},
			reason: "forgejo: observe CI unsupported (Actions is turned off)",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := preflightWithForge(t, tc.kind, tc.forge)
			if !errors.Is(err, errFactoryConfig) {
				t.Fatalf("a forge missing %s = %v, want a configuration refusal", tc.name, err)
			}
			refusal, ok := factoryRefusalOf(err)
			if !ok {
				t.Fatalf("the refusal is %T, not a factory refusal", err)
			}
			if refusal.Field != "config.repoId" {
				t.Fatalf("the refusal names field %q, want config.repoId", refusal.Field)
			}
			if refusal.Reason != tc.reason {
				t.Fatalf("the refusal says %q, want %q", refusal.Reason, tc.reason)
			}
			// The operation the forge lacks is named, and the forge is not
			// called GitHub.
			if strings.Contains(refusal.Reason, "GitHub") {
				t.Fatalf("the refusal says GitHub: %q", refusal.Reason)
			}
		})
	}
}

// TestPreflightStillRefusesAForgeWithoutAFactoryLifecycle: a forge that has no
// factory interface at all is refused, and the refusal names the first
// operation the factory needs. Nothing about the forge's name matters here
// either: the same answer holds for a kind the factory has never seen.
func TestPreflightStillRefusesAForgeWithoutAFactoryLifecycle(t *testing.T) {
	for _, kind := range []string{"gitea", "forgejo", "somewhere-else"} {
		t.Run(kind, func(t *testing.T) {
			err := preflightWithForge(t, kind, readOnlyForge{})
			if !errors.Is(err, errFactoryConfig) {
				t.Fatalf("a forge with no factory lifecycle = %v, want a configuration refusal", err)
			}
			refusal, ok := factoryRefusalOf(err)
			if !ok {
				t.Fatalf("the refusal is %T, not a factory refusal", err)
			}
			want := kind + ": observe CI unsupported"
			if !strings.HasPrefix(refusal.Reason, want) {
				t.Fatalf("the refusal says %q, want it to start %q", refusal.Reason, want)
			}
		})
	}
}

// TestPreflightStillRefusesAnUnresolvableCredential: a repository whose
// credential cannot be resolved never reaches the forge, so the refusal says
// that and names the forge it could not be obtained for.
func TestPreflightStillRefusesAnUnresolvableCredential(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	if err := f.fleet.ws.PutRepo(Repo{
		ID:      "cap-repo",
		URL:     "https://code.example.invalid/owner/repo.git",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		Forge:   "gitea",
		CredRef: "missing-pat",
	}); err != nil {
		t.Fatal(err)
	}
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("fixture API is %T, want *factoryAPI", f.api)
	}
	err := api.preflight(context.Background(), FactoryConfig{
		RepoID:             "cap-repo",
		ProjectRoot:        f.root,
		TargetBranch:       "main",
		Native:             true,
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}, "credential-preflight")
	refusal, ok := factoryRefusalOf(err)
	if !ok || !errors.Is(err, errFactoryConfig) {
		t.Fatalf("an unresolvable credential = %v, want a configuration refusal", err)
	}
	if refusal.Reason != "gitea credential unavailable" {
		t.Fatalf("the refusal says %q, want %q", refusal.Reason, "gitea credential unavailable")
	}
}

// TestPreflightNamesAnUnusableForgeEntry: an entry this bridge cannot build a
// forge from is not reported as a credential problem, so a person is not sent
// looking for a token when the forge kind or the entry is what has to change.
// Decision 2 reserves the credential wording for a credential that cannot be
// resolved.
func TestPreflightNamesAnUnusableForgeEntry(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	if err := f.fleet.ws.PutRepo(Repo{
		ID:      "cap-repo",
		URL:     "https://code.example.invalid/owner/repo.git",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		Forge:   "somewhere-else",
		CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	// The credential resolves; what cannot be built is the forge itself, which
	// is what an unknown kind looks like at this seam.
	f.fleet.forgeBuild = func(Repo, *http.Client) (Forge, error) {
		return nil, errors.New("no client for this forge kind")
	}
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("fixture API is %T, want *factoryAPI", f.api)
	}
	err := api.preflight(context.Background(), FactoryConfig{
		RepoID:             "cap-repo",
		ProjectRoot:        f.root,
		TargetBranch:       "main",
		Native:             true,
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}, "unusable-entry-preflight")
	refusal, ok := factoryRefusalOf(err)
	if !ok || !errors.Is(err, errFactoryConfig) {
		t.Fatalf("an unbuildable forge entry = %v, want a configuration refusal", err)
	}
	if refusal.Reason != "somewhere-else: forge unusable" {
		t.Fatalf("the refusal says %q, want %q", refusal.Reason, "somewhere-else: forge unusable")
	}
	if strings.Contains(refusal.Reason, "credential") {
		t.Fatalf("an unbuildable entry is reported as a credential problem: %q", refusal.Reason)
	}
}
