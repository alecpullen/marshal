package bridge

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// threadPullsFakeForge is a forge that answers exactly what one test arranges.
type threadPullsFakeForge struct {
	branchPRs func(ctx context.Context, repo Repo, head string, cred Credential) ([]FactoryPR, error)
	getPR     func(ctx context.Context, repo Repo, number int, cred Credential) (FactoryPR, error)
}

var errThreadPullsForgeUnused = errors.New("thread pulls fake forge: unused method")

func (f *threadPullsFakeForge) CreatePR(context.Context, Repo, PRRequest, Credential) (PR, error) {
	return PR{}, errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) GetIssue(context.Context, Repo, int, Credential) (Issue, error) {
	return Issue{}, errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) ListIssues(context.Context, Repo, IssueQuery, Credential) ([]Issue, error) {
	return nil, errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) ListIssueComments(context.Context, Repo, Issue, int, Credential) ([]IssueComment, error) {
	return nil, nil
}
func (f *threadPullsFakeForge) CommentIssue(context.Context, Repo, int, string, Credential) error {
	return errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) RepoSize(context.Context, Repo, Credential) (int64, error) {
	return 0, errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) ListPRs(context.Context, Repo, PRQuery, Credential) ([]PRInfo, error) {
	return nil, errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) GetPR(context.Context, Repo, int, Credential) (PRInfo, error) {
	return PRInfo{}, errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) PostReview(context.Context, Repo, int, Review, Credential) (string, error) {
	return "", errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) ListFailedChecks(context.Context, Repo, string, Credential) ([]CheckInfo, error) {
	return nil, errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) ListChecks(context.Context, Repo, string, Credential) ([]contract.PullCheck, error) {
	return nil, errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) CheckLog(context.Context, Repo, CheckInfo, Credential) (string, error) {
	return "", errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) ObserveFactoryCI(context.Context, Repo, string, Credential) (FactoryCI, error) {
	return FactoryCI{}, errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) FindFactoryPR(context.Context, Repo, string, string, Credential) (*FactoryPR, error) {
	return nil, errThreadPullsForgeUnused
}
func (f *threadPullsFakeForge) SetFactoryDraft(context.Context, Repo, FactoryPR, bool, Credential) error {
	return errThreadPullsForgeUnused
}

func (f *threadPullsFakeForge) BranchPRs(ctx context.Context, repo Repo, head string, cred Credential) ([]FactoryPR, error) {
	if f.branchPRs != nil {
		return f.branchPRs(ctx, repo, head, cred)
	}
	return nil, nil
}

func (f *threadPullsFakeForge) GetFactoryPR(ctx context.Context, repo Repo, number int, cred Credential) (FactoryPR, error) {
	if f.getPR != nil {
		return f.getPR(ctx, repo, number, cred)
	}
	return FactoryPR{}, &forgeAPIError{statusCode: http.StatusNotFound}
}

// newThreadPullsFixture is a thread fixture whose project origin names a
// connected GitHub repository, with a fake forge behind it.
func newThreadPullsFixture(t *testing.T, forge Forge) *threadAccessFixture {
	t.Helper()
	fx := newThreadAccessFixture(t)
	if err := fx.fleet.ws.PutRepo(Repo{
		ID:      "repo-1",
		URL:     "https://github.com/owner/repo",
		Branch:  "main",
		OwnerID: DefaultOwnerID,
		Forge:   "github",
		CredRef: "test-pat",
	}); err != nil {
		t.Fatalf("put connected repo: %v", err)
	}
	fx.fleet.git = &gitRunner{exec: func(dir string, env []string, args ...string) ([]byte, error) {
		return []byte("git@github.com:owner/repo.git\n"), nil
	}}
	fx.fleet.forgeBuild = func(Repo, *http.Client) (Forge, error) { return forge, nil }
	return fx
}

func threadPullsCall(t *testing.T, fx *threadAccessFixture, token string, args map[string]any) map[string]any {
	t.Helper()
	return factoryToolOK(t, fx.srv, token, threadToolPulls, args)
}

func TestThreadPullsByBranch(t *testing.T) {
	merged := FactoryPR{
		Number: 21, State: "merged", Draft: false, HeadRef: "feat/merged",
		HeadSHA: "abc123", BaseRef: "main", URL: "https://github.com/owner/repo/pull/21",
	}
	open := FactoryPR{
		Number: 22, State: "open", Draft: true, HeadRef: "feat/open",
		HeadSHA: "def456", BaseRef: "main", URL: "https://github.com/owner/repo/pull/22",
	}
	two := []FactoryPR{
		{Number: 30, State: "open", HeadRef: "feat/two", HeadSHA: "aaa", BaseRef: "main", URL: "u30"},
		{Number: 29, State: "closed", HeadRef: "feat/two", HeadSHA: "bbb", BaseRef: "next", URL: "u29"},
	}
	forge := &threadPullsFakeForge{branchPRs: func(_ context.Context, repo Repo, head string, cred Credential) ([]FactoryPR, error) {
		switch head {
		case "feat/merged":
			return []FactoryPR{merged}, nil
		case "feat/open":
			return []FactoryPR{open}, nil
		case "feat/two":
			return two, nil
		default:
			return nil, nil
		}
	}}
	fx := newThreadPullsFixture(t, forge)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)

	got := threadPullsCall(t, fx, token, map[string]any{"projectId": fx.projectID, "branch": "feat/merged"})
	if got["repoId"] != "repo-1" {
		t.Fatalf("repoId = %v, want repo-1", got["repoId"])
	}
	pulls, _ := got["pulls"].([]any)
	if len(pulls) != 1 {
		t.Fatalf("pulls = %v, want one", got["pulls"])
	}
	pr, _ := pulls[0].(map[string]any)
	if pr["number"] != float64(21) || pr["state"] != "merged" || pr["draft"] != false ||
		pr["head"] != "feat/merged" || pr["headSha"] != "abc123" || pr["base"] != "main" ||
		pr["url"] != merged.URL {
		t.Fatalf("pull = %v, want %+v", pr, merged)
	}

	got = threadPullsCall(t, fx, token, map[string]any{"projectId": fx.projectID, "branch": "feat/open"})
	pulls, _ = got["pulls"].([]any)
	pr, _ = pulls[0].(map[string]any)
	if pr["state"] != "open" || pr["draft"] != true {
		t.Fatalf("open pull = %v, want open and draft", pr)
	}

	got = threadPullsCall(t, fx, token, map[string]any{"projectId": fx.projectID, "branch": "feat/two"})
	pulls, _ = got["pulls"].([]any)
	if len(pulls) != 2 {
		t.Fatalf("two pulls = %v, want two", got["pulls"])
	}
	first, _ := pulls[0].(map[string]any)
	second, _ := pulls[1].(map[string]any)
	if first["number"] != float64(30) || second["state"] != "closed" {
		t.Fatalf("two pulls order/state = %v, want 30 then 29 closed", pulls)
	}

	got = threadPullsCall(t, fx, token, map[string]any{"projectId": fx.projectID, "branch": "feat/none"})
	if pulls, ok := got["pulls"].([]any); !ok || len(pulls) != 0 {
		t.Fatalf("none pulls = %v, want an empty list", got["pulls"])
	}
}

func TestThreadPullsByNumber(t *testing.T) {
	forge := &threadPullsFakeForge{getPR: func(_ context.Context, repo Repo, number int, cred Credential) (FactoryPR, error) {
		switch number {
		case 21:
			return FactoryPR{
				Number: 21, State: "merged", HeadRef: "feat/x", HeadSHA: "abc",
				BaseRef: "main", URL: "https://github.com/owner/repo/pull/21",
			}, nil
		case 22:
			return FactoryPR{}, &forgeAPIError{statusCode: http.StatusNotFound}
		default:
			return FactoryPR{}, errors.New("unexpected number")
		}
	}}
	fx := newThreadPullsFixture(t, forge)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)

	got := threadPullsCall(t, fx, token, map[string]any{"projectId": fx.projectID, "number": 21})
	pulls, _ := got["pulls"].([]any)
	if len(pulls) != 1 {
		t.Fatalf("pulls = %v, want one", got["pulls"])
	}
	pr, _ := pulls[0].(map[string]any)
	if pr["number"] != float64(21) || pr["state"] != "merged" || pr["head"] != "feat/x" {
		t.Fatalf("pull = %v", pr)
	}

	got = threadPullsCall(t, fx, token, map[string]any{"projectId": fx.projectID, "number": 22})
	if pulls, ok := got["pulls"].([]any); !ok || len(pulls) != 0 {
		t.Fatalf("not-found pulls = %v, want an empty list", got["pulls"])
	}
}

func TestThreadPullsWantsOneOfTheTwo(t *testing.T) {
	forge := &threadPullsFakeForge{}
	fx := newThreadPullsFixture(t, forge)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)

	for name, args := range map[string]map[string]any{
		"neither":       {"projectId": fx.projectID},
		"both":          {"projectId": fx.projectID, "branch": "feat/x", "number": 21},
		"zero":          {"projectId": fx.projectID, "number": 0},
		"branch and 0":  {"projectId": fx.projectID, "branch": "feat/x", "number": 0},
		"no project id": {"branch": "feat/x"},
	} {
		code := factoryToolErrorCode(t, fx.srv, token, threadToolPulls, args)
		if code != factoryCodeInvalidInput {
			t.Errorf("%s: code = %q, want %q", name, code, factoryCodeInvalidInput)
		}
	}
}

func TestThreadPullsOtherProjectIsRefused(t *testing.T) {
	forge := &threadPullsFakeForge{}
	fx := newThreadPullsFixture(t, forge)
	otherRoot := t.TempDir()
	if err := fx.fleet.ws.AddProject(otherRoot); err != nil {
		t.Fatal(err)
	}
	otherID, ok := fx.fleet.ws.ProjectID(otherRoot)
	if !ok {
		t.Fatal("other project has no id")
	}
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	code := factoryToolErrorCode(t, fx.srv, token, threadToolPulls, map[string]any{
		"projectId": otherID, "branch": "feat/x",
	})
	if code != factoryCodeNotFound {
		t.Fatalf("other project code = %q, want %q", code, factoryCodeNotFound)
	}
}

func TestThreadPullsNotConnected(t *testing.T) {
	forge := &threadPullsFakeForge{}
	fx := newThreadPullsFixture(t, forge)
	fx.fleet.git = &gitRunner{exec: func(dir string, env []string, args ...string) ([]byte, error) {
		return []byte("https://github.com/someone/else.git\n"), nil
	}}
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	reply, value := runFactoryTool(t, fx.srv, token, threadToolPulls, map[string]any{
		"projectId": fx.projectID, "branch": "feat/x",
	})
	if !reply.IsError {
		t.Fatalf("not connected succeeded: %v", value)
	}
	want := filepath.Base(fx.root) + " is not connected to Marshal. A person can connect it under Settings › Connections."
	if value["message"] != want {
		t.Fatalf("message = %q, want %q", value["message"], want)
	}
}

func TestThreadPullsHidesTheCredential(t *testing.T) {
	const secret = "supersecret-token-value"
	for name, forgeErr := range map[string]error{
		"api error":   &forgeAPIError{statusCode: http.StatusUnauthorized, message: "Authorization: Bearer " + secret + " body=" + secret},
		"plain error": errors.New("header Authorization: Bearer " + secret + " body=" + secret),
	} {
		t.Run(name, func(t *testing.T) {
			forge := &threadPullsFakeForge{
				branchPRs: func(context.Context, Repo, string, Credential) ([]FactoryPR, error) {
					return nil, forgeErr
				},
				getPR: func(context.Context, Repo, int, Credential) (FactoryPR, error) {
					return FactoryPR{}, forgeErr
				},
			}
			fx := newThreadPullsFixture(t, forge)
			rec := fx.newThread(fx.projectID)
			token := fx.enroll(t, rec)
			for _, args := range []map[string]any{
				{"projectId": fx.projectID, "branch": "feat/x"},
				{"projectId": fx.projectID, "number": 7},
			} {
				reply, value := runFactoryTool(t, fx.srv, token, threadToolPulls, args)
				if !reply.IsError {
					t.Fatalf("failed forge succeeded: %v", value)
				}
				var text strings.Builder
				for _, block := range reply.Content {
					text.WriteString(block.Text)
				}
				payload := text.String()
				for _, leak := range []string{secret, "Authorization", "body=", "fixture-only"} {
					if strings.Contains(payload, leak) {
						t.Fatalf("failure leaked %q: %s", leak, payload)
					}
				}
			}
		})
	}
}

func TestThreadPullsIsOnlyForThreads(t *testing.T) {
	found := false
	for _, def := range threadMCPToolDefinitions() {
		if def["name"] == threadToolPulls {
			found = true
		}
	}
	if !found {
		t.Fatal("threadMCPToolDefinitions lacks thread_pulls")
	}
	if threadTools[threadToolPulls] != true {
		t.Fatal("threadTools does not allow thread_pulls")
	}
	for _, def := range factoryMCPToolDefinitions() {
		if def["name"] == threadToolPulls {
			t.Fatal("factoryMCPToolDefinitions offers thread_pulls")
		}
	}
	if !mcpToolReadOnly[threadToolPulls] {
		t.Fatal("thread_pulls is not recorded as read-only")
	}

	f := newMCPFactoryToolFixture(t, fullGrant())
	reply, value, err := callFactoryTool(f.srv, f.token, threadToolPulls, map[string]any{
		"projectId": f.projectID, "branch": "feat/x",
	})
	if err == nil && !reply.IsError {
		t.Fatalf("a non-thread client called thread_pulls: %v", value)
	}
}

// putConnectedRepo replaces the fixture's repository with a proper owner/repo
// URL, so an origin can name it.
func connectedProjectsFixture(t *testing.T, repos []Repo, origin string) *mcpFactoryToolFixture {
	t.Helper()
	f := newMCPFactoryToolFixture(t, fullGrant())
	for _, repo := range repos {
		if err := f.fleet.ws.PutRepo(repo); err != nil {
			t.Fatalf("put repo %s: %v", repo.ID, err)
		}
	}
	f.fleet.git = &gitRunner{exec: func(dir string, env []string, args ...string) ([]byte, error) {
		if origin == "" {
			return nil, errors.New("no origin remote")
		}
		return []byte(origin + "\n"), nil
	}}
	return f
}

func TestProjectsSayWhetherConnected(t *testing.T) {
	repo := Repo{ID: "repo-1", URL: "https://github.com/owner/repo", Branch: "main", OwnerID: DefaultOwnerID, Forge: "github", CredRef: "test-pat"}
	cases := []struct {
		name      string
		repos     []Repo
		origin    string
		connected bool
		repoID    string
	}{
		{"https origin", []Repo{repo}, "https://github.com/owner/repo.git", true, "repo-1"},
		{"ssh origin", []Repo{repo}, "git@github.com:owner/repo.git", true, "repo-1"},
		{"case ignored", []Repo{{ID: "repo-1", URL: "https://GitHub.com/Owner/Repo", Forge: "github"}}, "ssh://git@github.com/owner/repo", true, "repo-1"},
		{"repository with no forge", []Repo{{ID: "repo-2", URL: "https://github.com/owner/repo", Forge: ""}}, "https://github.com/owner/repo", false, ""},
		{"no origin", []Repo{repo}, "", false, ""},
		{"first by id", []Repo{
			{ID: "repo-b", URL: "https://github.com/owner/repo", Forge: "github"},
			{ID: "repo-a", URL: "https://github.com/owner/repo", Forge: "github"},
		}, "https://github.com/owner/repo.git", true, "repo-a"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := connectedProjectsFixture(t, tc.repos, tc.origin)
			listing := factoryToolOK(t, f.srv, f.token, factoryToolProjects, map[string]any{})
			entry := projectsEntry(t, listing, f.projectID)
			if entry["connected"] != tc.connected {
				t.Fatalf("connected = %v, want %v (entry %v)", entry["connected"], tc.connected, entry)
			}
			if tc.connected {
				if entry["repoId"] != tc.repoID {
					t.Fatalf("repoId = %v, want %q", entry["repoId"], tc.repoID)
				}
			} else if _, ok := entry["repoId"]; ok {
				t.Fatalf("unconnected project carries repoId: %v", entry)
			}
		})
	}
}
