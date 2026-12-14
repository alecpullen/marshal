package bridge

import (
	"errors"
	"strings"
	"testing"
)

// TestFactoryRefusalsNameTheForgeNotGitHub: every refusal the preflight raises
// about a repository speaks of the forge the repository declares, by kind, and
// never about GitHub. A person reading "gitea: merge with head guard
// unsupported" knows which of the two things to change; one reading "GitHub
// repository required" does not, and a second forge would make the sentence
// false as well.
//
// The strings about GitHub itself — its own API's answers, its GraphQL
// mutation's confirmation — stay GitHub's, because those really are about
// GitHub.
func TestFactoryRefusalsNameTheForgeNotGitHub(t *testing.T) {
	// Every required operation, and the credential, refused in turn for each
	// forge kind the factory may meet. The wording rule is about the sentence
	// the person reads, so the test asserts on what the refusal says.
	for _, kind := range []string{"gitea", "forgejo"} {
		for _, op := range FactoryRequiredOperations {
			kind, op := kind, op
			t.Run(kind+" missing "+string(op), func(t *testing.T) {
				err := preflightWithForge(t, kind, preflightForge{
					report: factoryCapabilityReport(map[FactoryForgeOperation]string{op: "this instance cannot"}),
				})
				refusal, ok := factoryRefusalOf(err)
				if !ok {
					t.Fatalf("the refusal is %v, not a factory refusal", err)
				}
				if !strings.HasPrefix(refusal.Reason, kind+": ") {
					t.Fatalf("the refusal says %q, want it to name %q", refusal.Reason, kind)
				}
				if !strings.Contains(refusal.Reason, string(op)) {
					t.Fatalf("the refusal says %q, want it to name %q", refusal.Reason, op)
				}
				if strings.Contains(refusal.Reason, "GitHub") {
					t.Fatalf("the refusal says GitHub about another forge: %q", refusal.Reason)
				}
			})
		}
	}
}

// TestFactoryCredentialRefusalNamesTheForge: a credential that cannot be
// resolved is refused for the forge it could not be obtained for, so the
// sentence points at the repository to fix rather than at GitHub.
func TestFactoryCredentialRefusalNamesTheForge(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	if err := f.fleet.ws.PutRepo(Repo{
		ID:      "word-repo",
		URL:     "https://code.example.invalid/owner/repo.git",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		Forge:   "forgejo",
		CredRef: "missing-pat",
	}); err != nil {
		t.Fatal(err)
	}
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("fixture API is %T, want *factoryAPI", f.api)
	}
	err := api.preflight(t.Context(), FactoryConfig{
		RepoID:             "word-repo",
		ProjectRoot:        f.root,
		TargetBranch:       "main",
		Native:             true,
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}, "wording-preflight")
	if !errors.Is(err, errFactoryConfig) {
		t.Fatalf("an unresolvable credential = %v, want a configuration refusal", err)
	}
	if got, want := err.Error(), "forgejo credential unavailable"; !strings.Contains(got, want) {
		t.Fatalf("the refusal says %q, want it to say %q", got, want)
	}
	if strings.Contains(err.Error(), "GitHub") {
		t.Fatalf("the refusal says GitHub about another forge: %q", err.Error())
	}
}

// TestFactoryRepositoryRefusalAsksForWhatIsMissing: a repository that declares
// no forge, or has no URL, is refused by naming the value the caller has to
// set. It is not refused as "not GitHub", which would leave a person with a
// working forge and no URL told to change the forge.
func TestFactoryRepositoryRefusalAsksForWhatIsMissing(t *testing.T) {
	f := newFactoryDefaultsFixture(t)
	if err := f.fleet.ws.PutRepo(Repo{
		ID:      "no-forge",
		URL:     "https://code.example.invalid/owner/repo.git",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	api, ok := f.api.(*factoryAPI)
	if !ok {
		t.Fatalf("fixture API is %T, want *factoryAPI", f.api)
	}
	err := api.preflight(t.Context(), FactoryConfig{
		RepoID:             "no-forge",
		ProjectRoot:        f.root,
		TargetBranch:       "main",
		Native:             true,
		ImplementerRouting: factoryDefaultsRouting(),
		ReviewerRouting:    factoryDefaultsRouting(),
	}, "wording-forge")
	refusal, ok := factoryRefusalOf(err)
	if !ok {
		t.Fatalf("the refusal is %v, not a factory refusal", err)
	}
	if refusal.Field != "config.repoId" || refusal.Reason != "repository forge required" {
		t.Fatalf("the refusal says %q about %q, want the forge field", refusal.Reason, refusal.Field)
	}
}
