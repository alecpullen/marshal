package bridge

import (
	"net/http"
	"testing"
)

// TestForgejoIsAcceptedWhereverGiteaIs: forgejo is a kind of its own, and every
// surface that builds a forge from a repository accepts it exactly where gitea
// is accepted — the factory, the read-only discovery probe and the preview
// probe (design F6, decision 1). The two kinds share one implementation of the
// API they have in common, so what this holds is that the kind reaches it.
func TestForgejoIsAcceptedWhereverGiteaIs(t *testing.T) {
	repo := func(kind string) Repo {
		return Repo{
			ID:      "r1",
			URL:     "https://code.example.com/owner/repo.git",
			Forge:   kind,
			APIBase: "https://code.example.com/api/v1",
		}
	}
	for _, kind := range []string{"gitea", "forgejo"} {
		kind := kind
		t.Run(kind, func(t *testing.T) {
			forge, err := ForgeFor(repo(kind), forgeHTTPClient)
			if err != nil {
				t.Fatalf("ForgeFor(%s) = %v, want the Gitea-family forge", kind, err)
			}
			// The factory lifecycle is the reason the kind exists, so the
			// forge built for it must be the one the factory asks.
			if _, err := FactoryForgeFor(forge); err != nil {
				t.Fatalf("%s has no factory lifecycle: %v", kind, err)
			}
			if _, err := DiscoveryForgeFor(repo(kind), forgeHTTPClient); err != nil {
				t.Fatalf("DiscoveryForgeFor(%s) = %v, want a discovery probe", kind, err)
			}
			if _, err := PreviewForgeFor(repo(kind), forgeHTTPClient); err != nil {
				t.Fatalf("PreviewForgeFor(%s) = %v, want a preview probe", kind, err)
			}
		})
	}

	// The two kinds are the same family and not the same word: the builder
	// records which one it was declared as, which is what a probe that cannot
	// tell the instance's product falls back to (decision 2).
	gitea, err := ForgeFor(repo("gitea"), forgeHTTPClient)
	if err != nil {
		t.Fatalf("ForgeFor(gitea) = %v", err)
	}
	forgejo, err := ForgeFor(repo("forgejo"), forgeHTTPClient)
	if err != nil {
		t.Fatalf("ForgeFor(forgejo) = %v", err)
	}
	if got := gitea.(*giteaForge).product; got != ForgeProductGitea {
		t.Fatalf("a gitea repository was built as %q, want %q", got, ForgeProductGitea)
	}
	if got := forgejo.(*giteaForge).product; got != ForgeProductForgejo {
		t.Fatalf("a forgejo repository was built as %q, want %q", got, ForgeProductForgejo)
	}

	// A kind the bridge has no implementation for is still refused, so
	// accepting forgejo did not become accepting anything.
	if _, err := ForgeFor(Repo{Forge: "gitlab"}, forgeHTTPClient); err == nil {
		t.Fatal("an unknown forge kind built a forge")
	}
}

// TestRegistrationAcceptsForgejo: a repository is registered with forgejo the
// way it is with gitea, and an unknown kind is still refused with the kinds
// that are accepted.
func TestRegistrationAcceptsForgejo(t *testing.T) {
	s, f := testCredServer(t)
	f.creds.Put(Credential{ID: "pat1", Kind: "pat", EnvVar: "X", OwnerID: DefaultOwnerID})
	post := func(body map[string]any) int {
		return doReq(t, s, http.MethodPost, "/api/repos", body, nil).Code
	}
	if c := post(map[string]any{
		"id": "fj", "url": "https://code.example.com/owner/repo.git",
		"branch": "main", "forge": "forgejo", "credRef": "pat1",
	}); c != http.StatusOK {
		t.Fatalf("POST forgejo repo = %d, want 200", c)
	}
	if repo, ok := f.ws.Repo("fj"); !ok || repo.Forge != "forgejo" {
		t.Fatalf("stored repo = %+v, want forgejo", repo)
	}
	resp := doReq(t, s, http.MethodPost, "/api/repos", map[string]any{
		"id": "gl", "url": "https://gitlab.example.com/owner/repo.git", "forge": "gitlab",
	}, nil)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("POST gitlab repo = %d, want 400", resp.Code)
	}
	var body map[string]string
	decodeBody(t, resp, &body)
	want := `unknown forge "gitlab": expected github, gitea or forgejo`
	if body["error"] != want {
		t.Fatalf("refusal says %q, want %q", body["error"], want)
	}
}
