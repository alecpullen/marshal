package bridge

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestFactoryRemoteName(t *testing.T) {
	cases := []struct {
		remote string
		want   string
		ok     bool
	}{
		{"https://github.com/owner/repo.git", "github.com/owner/repo", true},
		{"https://user:secret@github.com/owner/repo.git", "github.com/owner/repo", true},
		{"https://github.com:8443/owner/repo", "github.com/owner/repo", true},
		{"git@github.com:owner/repo.git", "github.com/owner/repo", true},
		{"ssh://git@GitHub.com/owner/repo", "github.com/owner/repo", true},
		{"/tmp/some/repo", "", false},
		{"relative/repo", "", false},
		{"file:///tmp/some/repo", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := factoryRemoteName(tc.remote)
		if ok != tc.ok || got != tc.want {
			t.Errorf("factoryRemoteName(%q) = %q, %v; want %q, %v", tc.remote, got, ok, tc.want, tc.ok)
		}
		if strings.Contains(got, "secret") {
			t.Errorf("factoryRemoteName(%q) leaked the credential: %q", tc.remote, got)
		}
	}
}

// identityFixture builds the MCP fixture with an origin remote answering url,
// or an error when url is empty.
func identityFixture(t *testing.T, remoteURL string) *mcpFactoryToolFixture {
	t.Helper()
	f := newMCPFactoryToolFixture(t, fullGrant())
	f.fleet.git = &gitRunner{exec: func(dir string, env []string, args ...string) ([]byte, error) {
		if remoteURL == "" {
			return nil, errors.New("no origin remote")
		}
		return []byte(remoteURL + "\n"), nil
	}}
	return f
}

func projectsEntry(t *testing.T, listing map[string]any, projectID string) map[string]any {
	t.Helper()
	entries, _ := listing["projects"].([]any)
	for _, raw := range entries {
		entry, _ := raw.(map[string]any)
		if entry["projectId"] == projectID {
			return entry
		}
	}
	t.Fatalf("factory_projects listed %v, want project %s", listing["projects"], projectID)
	return nil
}

func TestFactoryProjectsNamesTheProject(t *testing.T) {
	f := identityFixture(t, "https://user:secret@github.com/owner/repo.git")
	listing := factoryToolOK(t, f.srv, f.token, factoryToolProjects, map[string]any{})
	entry := projectsEntry(t, listing, f.projectID)
	if entry["name"] != filepath.Base(f.root) {
		t.Fatalf("entry name = %v, want %q", entry["name"], filepath.Base(f.root))
	}
	if entry["repository"] != "github.com/owner/repo" {
		t.Fatalf("entry repository = %v, want github.com/owner/repo", entry["repository"])
	}
	raw, err := json.Marshal(listing)
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	if strings.Contains(text, "secret") {
		t.Fatalf("factory_projects leaked the remote credential: %s", text)
	}
	assertNoHostPath(t, text, f.root)
}

func TestFactoryProjectsWithoutARemote(t *testing.T) {
	f := identityFixture(t, "")
	listing := factoryToolOK(t, f.srv, f.token, factoryToolProjects, map[string]any{})
	entry := projectsEntry(t, listing, f.projectID)
	if entry["name"] != filepath.Base(f.root) {
		t.Fatalf("entry name = %v, want %q", entry["name"], filepath.Base(f.root))
	}
	if _, ok := entry["repository"]; ok {
		t.Fatalf("entry carries a repository with no origin remote: %v", entry)
	}
}

func TestBuiltinFactoryProjectsNamesTheProject(t *testing.T) {
	s := newMarshalStudioRealSession(t, MarshalFactoryAccess{Read: boolPtr(true)})
	s.fleet.git = &gitRunner{exec: func(dir string, env []string, args ...string) ([]byte, error) {
		return []byte("git@github.com:owner/repo.git\n"), nil
	}}
	listing, text := s.client.mustCall(t, factoryToolProjects, map[string]any{})
	entry := projectsEntry(t, listing, s.projectID)
	if entry["name"] != filepath.Base(s.root) {
		t.Fatalf("entry name = %v, want %q", entry["name"], filepath.Base(s.root))
	}
	if entry["repository"] != "github.com/owner/repo" {
		t.Fatalf("entry repository = %v, want github.com/owner/repo", entry["repository"])
	}
	assertNoHostPath(t, text, s.root)
}
