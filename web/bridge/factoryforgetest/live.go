//go:build forgelive

// This file is the live half of the behaviour suite (design F8): a driver that
// arranges each behaviour's state on a real Gitea or Forgejo instance, so the
// one statement of what a factory forge must do is held against a server, not
// only against a fake.
//
// It lives behind the forgelive build tag, so the ordinary tests need no
// server, no container and no network. What it needs at run time it reads from
// the environment — the instance's address, a token, the product to hold it to,
// and the owner to create the scratch repository in — and never from a
// developer's config, so a by-hand run and a CI run are the same run.
//
// Everything it arranges, it arranges through the instance: it creates a
// scratch repository, pushes branches with git, posts commit statuses through
// the API, and deletes the repository when the run ends. What a real server
// cannot be made to do — claim more evidence than it holds, point a page list
// back at one it served, lose a merge's answer — it declares through
// Unarranged, so the suite skips those behaviours with the reason rather than
// failing a forge that was never given the state to show.
package factoryforgetest

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge"
)

// The environment a live run reads. Nothing else names the instance: the
// developer's config, the daemon and the credential store are not consulted.
const (
	// LiveURLEnv is the instance's web address, such as
	// https://git.example.com, or http://127.0.0.1:3000 for a container.
	LiveURLEnv = "MARSHAL_FORGE_LIVE_URL"
	// LiveTokenEnv is a personal access token that may create and delete a
	// repository and push to it.
	LiveTokenEnv = "MARSHAL_FORGE_LIVE_TOKEN"
	// LiveProductEnv is "gitea" or "forgejo": the forge kind the suite holds
	// the instance to (design F6).
	LiveProductEnv = "MARSHAL_FORGE_LIVE_PRODUCT"
	// LiveOwnerEnv is the user or organisation the scratch repository is
	// created in. Empty names the token's own user.
	LiveOwnerEnv = "MARSHAL_FORGE_LIVE_OWNER"
	// LiveInsecureEnv, when exactly "1", accepts the instance's own certificate
	// chain — a container or a self-signed host. It never weakens the token
	// check: the token still has to work.
	LiveInsecureEnv = "MARSHAL_FORGE_LIVE_INSECURE"
	// LiveWorkflowEnv, when exactly "1", asks the job-log check to run. It needs
	// an Actions runner registered with the instance, so it is off by default
	// and named in the report when it is off (plan decision 3).
	LiveWorkflowEnv = "MARSHAL_FORGE_LIVE_WORKFLOW"
)

// liveConfig is one live run's target, read from the environment.
type liveConfig struct {
	origin   string // scheme://host[:port], no trailing slash
	token    string
	product  string
	owner    string
	insecure bool
}

// liveConfigFromEnv reads the environment, naming every variable a run needs
// that is missing rather than failing on the first.
func liveConfigFromEnv() (liveConfig, error) {
	var cfg liveConfig
	var missing []string
	raw := strings.TrimSpace(os.Getenv(LiveURLEnv))
	if raw == "" {
		missing = append(missing, LiveURLEnv)
	}
	cfg.token = strings.TrimSpace(os.Getenv(LiveTokenEnv))
	if cfg.token == "" {
		missing = append(missing, LiveTokenEnv)
	}
	cfg.product = strings.ToLower(strings.TrimSpace(os.Getenv(LiveProductEnv)))
	if cfg.product == "" {
		missing = append(missing, LiveProductEnv)
	}
	cfg.owner = strings.TrimSpace(os.Getenv(LiveOwnerEnv))
	cfg.insecure = os.Getenv(LiveInsecureEnv) == "1"
	if len(missing) > 0 {
		return cfg, fmt.Errorf("a live forge conformance run needs %s set (the token is never printed)", strings.Join(missing, ", "))
	}
	if cfg.product != bridge.ForgeProductGitea && cfg.product != bridge.ForgeProductForgejo {
		return cfg, fmt.Errorf("%s is %q, want %q or %q", LiveProductEnv, cfg.product, bridge.ForgeProductGitea, bridge.ForgeProductForgejo)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return cfg, fmt.Errorf("%s is %q, want an absolute http(s) URL such as https://git.example.com", LiveURLEnv, raw)
	}
	if u.Path != "" && u.Path != "/" {
		return cfg, fmt.Errorf("%s is %q: give the instance's address with no path, because the API is read from its origin (%s://%s/api/v1)", LiveURLEnv, raw, u.Scheme, u.Host)
	}
	cfg.origin = u.Scheme + "://" + u.Host
	return cfg, nil
}

// LiveSuite builds the suite for the instance the environment names: it
// creates a scratch repository, records the forge the factory would use for it,
// prints what the probe read, and removes the repository when the run ends.
func LiveSuite(t *testing.T) Suite {
	t.Helper()
	cfg, err := liveConfigFromEnv()
	if err != nil {
		t.Fatalf("%v", err)
	}
	srv := newLiveServer(t, cfg)
	repo := srv.repo()
	forge, err := bridge.ForgeFor(repo, srv.client)
	if err != nil {
		t.Fatalf("build %s's forge: %v", cfg.product, err)
	}
	// The conflict confirmation is the driver's own checkout, exactly as it is
	// the factory's in a real run: Gitea's mergeable cannot say whether a false
	// means "conflicts" or "not computed yet" (design F4).
	bridge.SetFactoryConflictConfirmation(forge, srv.conflicts)
	cred := srv.credential(t)
	srv.reportInstance(t, repo, cred)
	return Suite{Forge: forge, Repo: repo, Cred: cred, Server: srv}
}

// liveServer is the suite's Server on a real instance: it holds a scratch
// repository, a clone of it to push commits from, and the mapping from the
// suite's labels to the commits and pull requests the instance really holds.
type liveServer struct {
	t      *testing.T
	cfg    liveConfig
	client *http.Client

	login string // the token's own user
	owner string // the user or organisation the scratch repository is in
	name  string

	// gitDir is the driver's own checkout of the scratch repository: commits
	// are made and pushed from it, and a conflict is confirmed with a trial
	// merge in it.
	gitDir string

	mu sync.Mutex
	// labels maps the suite's head labels ("head-1") onto the commits the
	// instance holds for them, which is what a status has to be posted to.
	labels map[string]string
	// prs maps a pull request number onto its head branch.
	prs map[int]string
	// operations is what the probe found the instance's API offers, when it
	// answered; nil when the probe could not read the instance, so a read that
	// is missing from the map is not mistaken for one that was never asked.
	operations map[bridge.FactoryForgeOperation]bool
}

// repo is the repository the suite serves: the scratch repository, declared as
// the product under test, with the instance's own API base.
func (l *liveServer) repo() bridge.Repo {
	return bridge.Repo{
		ID:      "forge-live-" + l.name,
		Forge:   l.cfg.product,
		URL:     l.cfg.origin + "/" + l.owner + "/" + l.name,
		APIBase: l.cfg.origin + "/api/v1",
	}
}

// credential resolves the token from the environment through the same store a
// run does, so the secret is never held in a value that could be logged.
func (l *liveServer) credential(t *testing.T) bridge.Credential {
	t.Helper()
	const id = "forge-live"
	store := bridge.NewCredentialStore([]bridge.Credential{{
		ID: id, Kind: "pat", EnvVar: LiveTokenEnv, OwnerID: id,
	}})
	cred, err := store.Resolve(context.Background(), id, id)
	if err != nil {
		t.Fatalf("resolve the live token: %v", err)
	}
	return cred
}

// CheckKinds names the evidence this instance holds: Gitea and Forgejo report
// CI as commit statuses and have no check runs at all (design F2), so the CI
// behaviours are exercised with the statuses the instance can carry.
func (l *liveServer) CheckKinds() []string { return []string{"commit_status"} }

// Unarranged names the states a real server cannot be made to hold. Each is a
// limit of the driver, not a finding about the forge, and each is reported with
// its reason rather than skipped silently.
func (l *liveServer) Unarranged(behaviour string) (string, bool) {
	switch behaviour {
	case behaviourCITruncated:
		return "a live instance serves every report it holds, so it cannot claim more than it serves", true
	case behaviourPaginationCycle:
		return "a live instance does not point a page list back at one it already served", true
	case behaviourMergeAmbiguous:
		return "a live instance answers a merge, so its answer cannot be lost on the way", true
	case mergeabilityKey("unknown"):
		return "a live instance computes mergeability before the read that follows a push", true
	}
	return "", false
}

// newLiveServer creates the scratch repository, clones it and seeds the two
// branches every behaviour stands on.
func newLiveServer(t *testing.T, cfg liveConfig) *liveServer {
	t.Helper()
	l := &liveServer{
		t:      t,
		cfg:    cfg,
		client: &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: cfg.insecure}}},
		labels: map[string]string{},
		prs:    map[int]string{},
	}
	l.login = l.tokenUser(t)
	l.owner = cfg.owner
	if l.owner == "" {
		l.owner = l.login
	}
	l.name = "marshal-forge-conformance-" + randomSuffix(t)
	// Registered before the repository is asked for, so a creation that
	// half-succeeds — a transport timeout after the POST landed, or a route
	// that answers something other than 2xx — still removes it. `deleteRepo`
	// treats 404 as success, so a creation that never happened cleans up
	// quietly.
	t.Cleanup(func() { l.deleteRepo(t) })
	l.createRepo(t)
	l.awaitRepoReady()
	l.gitDir = filepath.Join(t.TempDir(), "scratch")
	l.clone(t)
	l.seedBranches(t)
	return l
}

// tokenUser reads who the token belongs to: the login git presents, and the
// owner a scratch repository is created under when none was named.
func (l *liveServer) tokenUser(t *testing.T) string {
	t.Helper()
	body := l.call(t, http.MethodGet, "/user", nil, http.StatusOK)
	var out struct {
		Login string `json:"login"`
	}
	json.Unmarshal(body, &out)
	if out.Login == "" {
		t.Fatalf("%s answered no login: the token authenticated nothing", LiveURLEnv)
	}
	return out.Login
}

// createRepo creates the scratch repository, empty but for an initialised
// default branch, and answers nothing: the caller reads it back from the
// instance when it needs to know it exists.
func (l *liveServer) createRepo(t *testing.T) {
	t.Helper()
	payload := map[string]any{
		"name":           l.name,
		"private":        true,
		"auto_init":      true,
		"default_branch": "main",
		"description":    "Marshal's factory forge behaviour suite (design F8). Created and removed by a run.",
	}
	// A repository belongs to a user or an organisation, and the two are not the
	// same endpoint: the token's own user for the ordinary case, the
	// organisation otherwise, and an administrator's user route as the last
	// resort, because a by-hand run against a named instance often uses an admin
	// token for someone else's account.
	routes := []string{"/user/repos"}
	if l.owner != l.login {
		routes = []string{
			"/orgs/" + url.PathEscape(l.owner) + "/repos",
			"/admin/users/" + url.PathEscape(l.owner) + "/repos",
		}
	}
	var last string
	for _, route := range routes {
		status, body, err := l.try(http.MethodPost, route, payload)
		if err != nil {
			t.Fatalf("%v", err)
		}
		if status == http.StatusCreated || status == http.StatusOK {
			return
		}
		last = fmt.Sprintf("%s answered %d: %s", route, status, tailString(string(body), 300))
	}
	t.Fatalf("create the scratch repository %s/%s: %s", l.owner, l.name, last)
}

// deleteRepo removes the scratch repository. It runs after every other cleanup,
// and says so when it could not, because a conformance run must not leave a
// repository behind on someone's instance.
func (l *liveServer) deleteRepo(t *testing.T) {
	t.Helper()
	status, body, err := l.try(http.MethodDelete, l.repoPath(), nil)
	if err != nil {
		t.Errorf("remove the scratch repository %s/%s: %v", l.owner, l.name, err)
		return
	}
	if status != http.StatusNoContent && status != http.StatusOK && status != http.StatusNotFound {
		t.Errorf("remove the scratch repository %s/%s: %d %s", l.owner, l.name, status, tailString(string(body), 300))
	}
}

// clone checks the scratch repository out into the driver's own directory.
func (l *liveServer) clone(t *testing.T) {
	t.Helper()
	if err := os.MkdirAll(l.gitDir, 0o755); err != nil {
		t.Fatalf("make the scratch checkout: %v", err)
	}
	l.mustGit("init", "--quiet")
	l.mustGit("remote", "add", "origin", l.remote())
	l.mustGit("fetch", "--quiet", "origin", "main")
	l.mustGit("checkout", "--quiet", "-B", "main", "origin/main")
}

// seedBranches gives the repository the branches the suite's behaviours stand
// on: the default branch, the release branch a retarget moves a pull request
// onto, and the next branch a second pull request from one head is opened onto.
func (l *liveServer) seedBranches(t *testing.T) {
	t.Helper()
	// base.txt is the file the conflicting arrangement changes on both sides.
	l.pushFiles(t, "main", "main", map[string]string{
		"base.txt": "the line both branches start from\n",
	}, "conformance: the base both branches start from")
	for _, branch := range []string{"release", "next"} {
		l.call(t, http.MethodPost, l.repoPath()+"/branches", map[string]any{
			"new_branch_name": branch,
			"old_branch_name": "main",
		}, http.StatusCreated)
		l.mustGit("fetch", "--quiet", "origin", branch)
		l.mustGit("branch", "--quiet", "--force", branch, "origin/"+branch)
	}
}

// remote is where git pushes: the instance's own HTTP address for the scratch
// repository. The token is never part of it.
func (l *liveServer) remote() string {
	return l.cfg.origin + "/" + url.PathEscape(l.owner) + "/" + url.PathEscape(l.name) + ".git"
}

// repoPath is the API path of the scratch repository.
func (l *liveServer) repoPath() string {
	return "/repos/" + url.PathEscape(l.owner) + "/" + url.PathEscape(l.name)
}

// --- the suite's Server interface -----------------------------------------

// Reset returns the instance to one repository holding no pull requests and no
// evidence: the scratch repository is removed and made again, at the same name
// and address.
//
// Recreating it is not laziness. A live instance cannot be told to forget a
// pull request — Gitea keeps a closed one, and a closed one still stands for its
// branch pair — so closing and deleting branches is not the same state the
// suite asks for, and an instance's own background work on a branch it just saw
// deleted can outlive the arrangement. Removing the repository is the only way
// to start a behaviour from a repository with nothing in it, and it is exactly
// what a fake's Reset does.
func (l *liveServer) Reset() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.deleteRepo(l.t)
	l.awaitRepoGone()
	l.createRepo(l.t)
	l.awaitRepoReady()
	l.resetCheckout(l.t)
	l.seedBranches(l.t)
	l.labels = map[string]string{}
	l.prs = map[int]string{}
}

// awaitRepoGone waits until the instance no longer answers for the scratch
// repository, so making it again cannot race the removal.
func (l *liveServer) awaitRepoGone() {
	deadline := time.Now().Add(repoLifecycleTimeout)
	for {
		status, _, err := l.try(http.MethodGet, l.repoPath(), nil)
		if err == nil && status == http.StatusNotFound {
			return
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("the scratch repository %s/%s was still there %s after it was removed (status %d, %v)", l.owner, l.name, repoLifecycleTimeout, status, err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// awaitRepoReady waits until the new repository can answer for its default
// branch, so the clone that follows reads a repository that exists.
func (l *liveServer) awaitRepoReady() {
	deadline := time.Now().Add(repoLifecycleTimeout)
	for {
		status, _, err := l.try(http.MethodGet, l.repoPath()+"/branches/main", nil)
		if err == nil && status == http.StatusOK {
			return
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("the scratch repository %s/%s had no main branch %s after it was made (status %d, %v)", l.owner, l.name, repoLifecycleTimeout, status, err)
		}
		time.Sleep(250 * time.Millisecond)
	}
}

// repoLifecycleTimeout bounds the wait for a repository to appear or go away.
const repoLifecycleTimeout = 60 * time.Second

// resetCheckout throws the driver's checkout away and clones the repository
// again, so no stale branch, tag or commit survives into the next behaviour.
func (l *liveServer) resetCheckout(t *testing.T) {
	t.Helper()
	if err := os.RemoveAll(l.gitDir); err != nil {
		t.Fatalf("remove the scratch checkout: %v", err)
	}
	l.clone(t)
}

// Open creates an open pull request from head onto base at headSHA: the head
// branch is committed and pushed at the label, and the pull request is opened
// over the two branches the suite names.
func (l *liveServer) Open(head, base, headSHA string) (int, string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	sha := l.pushFiles(l.t, head, base, map[string]string{
		l.headFile(head, headSHA): headSHA + "\n",
	}, "conformance: "+headSHA)
	l.labels[headSHA] = sha
	number, id := l.openPR(l.t, head, base, "Conformance "+headSHA)
	l.prs[number] = head
	return number, id
}

// Draft reports whether the instance holds the pull request as a draft. Gitea
// derives it from the title (design F3), so the instance's own answer is read
// rather than the title.
func (l *liveServer) Draft(number int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	pr := l.readPR(l.t, number)
	return pr.Draft != nil && *pr.Draft
}

// Base reports the base branch the instance holds for the pull request.
func (l *liveServer) Base(number int) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.readPR(l.t, number).Base.Ref
}

// Checks publishes a head's CI evidence as the instance's commit statuses, in
// publication order: the instance keeps every report, and the newest for one
// context is the one that counts.
//
// The suite names a head by a label of its own ("head-1") and hands that same
// label back to the forge as the head SHA, which a fake can do because the label
// is the fake's commit. A real instance needs the label to name a commit, so the
// driver keeps a tag of that name on the commit and moves it whenever the label
// is published again — the same commit the forge is then asked about, by the same
// name.
func (l *liveServer) Checks(head string, checks ...Check) {
	l.mu.Lock()
	defer l.mu.Unlock()
	sha := l.labels[head]
	if sha == "" {
		l.t.Errorf("publish evidence for the head %q, which this driver never committed", head)
		return
	}
	l.tagHead(head, sha)
	for _, c := range checks {
		l.call(l.t, http.MethodPost, l.repoPath()+"/statuses/"+url.PathEscape(sha), map[string]any{
			"context":     c.Name,
			"state":       liveStatusState(c),
			"description": c.Log,
			"target_url":  c.URL,
		}, http.StatusCreated, http.StatusOK)
	}
}

// tagHead points the tag named after a head label at the commit the label now
// stands for, so the forge can ask the instance about "head-1" the way the suite
// asks it to.
func (l *liveServer) tagHead(label, sha string) {
	l.mustGit("push", "--quiet", "--force", "origin", sha+":refs/tags/"+label)
}

// Truncate is not arrangeable on a live instance: it serves every report it
// holds. The suite asks Unarranged first, so reaching this is a drift the run
// should hear about.
func (l *liveServer) Truncate(string, bool) {
	l.t.Errorf("a live instance cannot claim more evidence than it holds: the truncation behaviour should have been unarranged")
}

// CyclePagination is not arrangeable on a live instance. As with Truncate, the
// suite asks Unarranged first.
func (l *liveServer) CyclePagination(bool) {
	l.t.Errorf("a live instance cannot be made to point a page list back at itself: the pagination behaviour should have been unarranged")
}

// Mergeable arranges what the instance computes about merging the pull request.
//
// A clean merge is the head as opened, which changes a file of its own. A
// conflict is arranged by changing the same line on both sides, so the server's
// mergeable is false and the driver's trial merge confirms it. The window where
// an instance has not computed mergeability yet is not arrangeable; the suite
// asks Unarranged and skips that state.
func (l *liveServer) Mergeable(number int, state string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	switch state {
	case "clean":
		// The head changes a file of its own, so there is nothing to arrange. A
		// pull request just opened has no computed answer yet, though, and that
		// window is the "unknown" state this behaviour must not read.
		l.awaitMergeable(number, true)
	case "conflicting":
		head := l.prs[number]
		if head == "" {
			l.t.Errorf("arrange a conflict for pull request #%d, which this driver never opened", number)
			return
		}
		l.pushFiles(l.t, head, head, map[string]string{
			"base.txt": "the head's change to the shared line\n",
		}, "conformance: a conflicting change on the head")
		l.pushFiles(l.t, "main", "main", map[string]string{
			"base.txt": "the base's change to the shared line\n",
		}, "conformance: a conflicting change on the base")
		// Gitea recomputes a pull request's mergeability in the background, and
		// until it has, it reports the answer it held before — a true, which is
		// the state this behaviour must not read. Arranging the conflict is
		// therefore not done until the instance says it has seen one.
		l.awaitMergeable(number, false)
	default:
		l.t.Errorf("mergeability %q cannot be arranged on a live instance", state)
	}
}

// mergeableTimeout bounds the wait for an instance to recompute a pull
// request's mergeability after a push. A Gitea that is going to answer does so
// well inside it; one that does not is a finding the run has to report rather
// than a behaviour it silently passes.
const mergeableTimeout = 60 * time.Second

// awaitMergeable waits until the instance says whether the pull request merges
// cleanly is want, which is how the state a behaviour arranged is confirmed to
// have been computed rather than assumed.
func (l *liveServer) awaitMergeable(number int, want bool) {
	deadline := time.Now().Add(mergeableTimeout)
	for {
		pr := l.readPR(l.t, number)
		if pr.Mergeable != nil && *pr.Mergeable == want {
			return
		}
		if time.Now().After(deadline) {
			l.t.Fatalf("the instance did not compute mergeable=%v for pull request #%d within %s (mergeable=%v)", want, number, mergeableTimeout, pr.Mergeable)
		}
		time.Sleep(time.Second)
	}
}

// Move moves a pull request's head to another commit, as another person's push
// does: the head branch gains a commit, and the label the suite named resolves
// to it.
func (l *liveServer) Move(number int, sha string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	head := l.prs[number]
	if head == "" {
		l.t.Errorf("move pull request #%d, which this driver never opened", number)
		return
	}
	l.labels[sha] = l.pushFiles(l.t, head, head, map[string]string{
		l.headFile(head, sha): sha + "\n",
	}, "conformance: "+sha)
}

// Merge is not arrangeable on a live instance: a real server answers a merge
// rather than having its answer lost. The suite asks Unarranged first.
func (l *liveServer) Merge(int, bool, bool) {
	l.t.Errorf("a live instance answers a merge: the ambiguous-merge behaviour should have been unarranged")
}

// Merged reports whether the instance holds the pull request as merged.
func (l *liveServer) Merged(number int) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.readPR(l.t, number).Merged
}

// Branch reports whether the instance still holds a branch.
func (l *liveServer) Branch(name string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	status, body, err := l.try(http.MethodGet, l.repoPath()+"/branches/"+url.PathEscape(name), nil)
	if err != nil {
		l.t.Errorf("read branch %q: %v", name, err)
		return false
	}
	switch status {
	case http.StatusOK:
		return true
	case http.StatusNotFound:
		return false
	}
	l.t.Errorf("read branch %q: %d %s", name, status, tailString(string(body), 200))
	return false
}

// conflicts is the factory's own checkout answering whether a head really
// conflicts with a base, which is what tells Gitea's false apart from a
// conflict (design F4). It is a trial merge in the driver's own clone.
func (l *liveServer) conflicts(_ context.Context, head, base string) (bool, error) {
	out, err := l.git("merge-tree", "--write-tree", base, head)
	if err == nil {
		return false, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		// git's own exit code for a merge that conflicted.
		return true, nil
	}
	return false, fmt.Errorf("trial merge %s into %s: %w: %s", head, base, err, tailString(out, 300))
}

// --- the instance's API ----------------------------------------------------

// try performs one API call and answers its status and body.
func (l *liveServer) try(method, path string, body any) (int, []byte, error) {
	var raw io.Reader
	if body != nil {
		enc, err := json.Marshal(body)
		if err != nil {
			return 0, nil, err
		}
		raw = bytes.NewReader(enc)
	}
	req, err := http.NewRequestWithContext(context.Background(), method, l.cfg.origin+"/api/v1"+path, raw)
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Authorization", "token "+l.cfg.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := l.client.Do(req)
	if err != nil {
		return 0, nil, fmt.Errorf("%s %s: %w", method, path, err)
	}
	defer resp.Body.Close()
	out, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return resp.StatusCode, nil, err
	}
	return resp.StatusCode, out, nil
}

// call performs one API call whose status must be one of want, and answers its
// body.
func (l *liveServer) call(t *testing.T, method, path string, body any, want ...int) []byte {
	t.Helper()
	status, out, err := l.try(method, path, body)
	if err != nil {
		t.Fatalf("%v", err)
	}
	for _, w := range want {
		if status == w {
			return out
		}
	}
	t.Fatalf("%s %s: %d, want %v: %s", method, path, status, want, tailString(string(out), 400))
	return nil
}

// livePR is the part of a pull request the driver reads back.
type livePR struct {
	Number    int   `json:"number"`
	Index     int   `json:"index"`
	ID        int64 `json:"id"`
	Title     string
	Draft     *bool  `json:"draft"`
	State     string `json:"state"`
	Merged    bool   `json:"merged"`
	Mergeable *bool  `json:"mergeable"`
	Head      struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"base"`
}

// readPR reads one pull request back from the instance.
func (l *liveServer) readPR(t *testing.T, number int) livePR {
	t.Helper()
	body := l.call(t, http.MethodGet, l.repoPath()+"/pulls/"+strconv.Itoa(number), nil, http.StatusOK)
	var pr livePR
	if err := json.Unmarshal(body, &pr); err != nil {
		t.Fatalf("decode pull request #%d: %v", number, err)
	}
	return pr
}

// openPR opens a pull request over two branches and answers its number and the
// instance's own id for it.
func (l *liveServer) openPR(t *testing.T, head, base, title string) (int, string) {
	t.Helper()
	body := l.call(t, http.MethodPost, l.repoPath()+"/pulls", map[string]any{
		"title": title,
		"body":  "The factory forge behaviour suite's scratch pull request (design F8).",
		"head":  head,
		"base":  base,
	}, http.StatusCreated)
	var out livePR
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode the pull request the instance opened: %v", err)
	}
	number := out.Index
	if number == 0 {
		number = out.Number
	}
	if number == 0 {
		t.Fatalf("the instance opened a pull request with no number: %s", tailString(string(body), 300))
	}
	return number, strconv.FormatInt(out.ID, 10)
}

// liveStatusState maps the suite's conclusion onto the state a commit status
// carries: a check that has not concluded is pending, which is what the factory
// waits on.
func liveStatusState(c Check) string {
	switch c.Conclusion {
	case "success":
		return "success"
	case "failure", "error":
		return "failure"
	case "":
		if c.Status == "completed" {
			return "success"
		}
		return "pending"
	default:
		return c.Conclusion
	}
}

// --- git ------------------------------------------------------------------

// git runs one git command in the scratch checkout, with the token on the
// connection rather than on the command line or in the remote URL, so neither a
// process listing nor a stored remote carries the secret. Git takes the
// configuration from its environment (`GIT_CONFIG_COUNT`), which is inherited
// rather than passed in argv: `ps` shows arguments, and base64 is not secrecy.
// Git's own HTTP tracing is turned off for the same reason — it would print
// the Authorization header it is handed.
func (l *liveServer) git(args ...string) (string, error) {
	auth := base64.StdEncoding.EncodeToString([]byte(l.login + ":" + l.cfg.token))
	full := append([]string{"-C", l.gitDir}, args...)
	cmd := exec.Command("git", full...)
	env := append(os.Environ(),
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=forge-conformance",
		"GIT_AUTHOR_EMAIL=forge-conformance@marshal.invalid",
		"GIT_COMMITTER_NAME=forge-conformance",
		"GIT_COMMITTER_EMAIL=forge-conformance@marshal.invalid",
		// Nothing a caller's environment asked git to trace may carry the
		// header away: blanking disables each of these.
		"GIT_TRACE=",
		"GIT_TRACE_CURL=",
		"GIT_TRACE_PACKET=",
		"GIT_CURL_VERBOSE=",
		// The configuration git would otherwise take from a file in the
		// checkout, and from the user's own, is set here instead.
		"GIT_CONFIG_COUNT=3",
		"GIT_CONFIG_KEY_0=credential.helper",
		"GIT_CONFIG_VALUE_0=",
		"GIT_CONFIG_KEY_1=http.extraHeader",
		"GIT_CONFIG_VALUE_1=Authorization: Basic "+auth,
		"GIT_CONFIG_KEY_2=http.sslVerify",
		"GIT_CONFIG_VALUE_2="+strconv.FormatBool(!l.cfg.insecure),
	)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, tailString(string(out), 400))
	}
	return strings.TrimSpace(string(out)), nil
}

// mustGit runs one git command the run cannot continue without.
func (l *liveServer) mustGit(args ...string) string {
	l.t.Helper()
	out, err := l.git(args...)
	if err != nil {
		l.t.Fatalf("%v", err)
	}
	return out
}

// pushFiles commits several files onto a branch, branched from from, and
// force-pushes the branch: the driver's arrangement is then the instance's
// state rather than a hope about it. It answers the commit's real SHA.
func (l *liveServer) pushFiles(t *testing.T, branch, from string, files map[string]string, message string) string {
	t.Helper()
	l.mustGit("checkout", "--quiet", "-B", branch, from)
	for name, content := range files {
		path := filepath.Join(l.gitDir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("make the directory for %q: %v", name, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %q: %v", name, err)
		}
		l.mustGit("add", "--", name)
	}
	l.mustGit("commit", "--quiet", "--allow-empty", "-m", message)
	sha := l.mustGit("rev-parse", "HEAD")
	l.mustGit("push", "--quiet", "--force", "origin", branch)
	return sha
}

// headFile is the file a head label commits, so two heads and two labels never
// change the same path and a merge stays clean unless it is arranged not to be.
func (l *liveServer) headFile(head, label string) string {
	return "heads/" + sanitisePathPart(head) + "/" + sanitisePathPart(label) + ".txt"
}

// sanitisePathPart turns a branch or label into one path segment.
func sanitisePathPart(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '-', r == '_':
			return r
		}
		return '-'
	}, s)
}

// --- the report -----------------------------------------------------------

// reportInstance prints the probe's reading of the instance and what the driver
// cannot arrange, so a run's output says which instance it was, what the
// instance says about itself, and which behaviours were not exercised.
func (l *liveServer) reportInstance(t *testing.T, repo bridge.Repo, cred bridge.Credential) {
	t.Helper()
	t.Logf("live instance: %s, declared %s", l.cfg.origin, l.cfg.product)
	t.Logf("scratch repository: %s/%s (removed when the run ends)", l.owner, l.name)
	probe, err := bridge.ProbeForge(context.Background(), l.client, repo, cred)
	if err != nil {
		// A probe that could not read the instance is a finding, not a failure
		// of the behaviours: the suite's behaviours still say what the forge
		// did, and the factory's own preflight is where a probe is refused.
		t.Logf("probe: the instance did not answer: %v", err)
	} else {
		t.Logf("probe: product %q, version %q, read from %s", probe.Product, probe.Version, probe.Source)
		if probe.Notice != "" {
			t.Logf("probe notice: %s", probe.Notice)
		}
		present := map[bridge.FactoryForgeOperation]bool{}
		for _, op := range probe.Operations {
			present[bridge.FactoryForgeOperation(op)] = true
		}
		l.operations = present
		var have, lack []string
		for _, op := range bridge.FactoryForgeOperations {
			if present[op] {
				have = append(have, string(op))
			} else {
				lack = append(lack, string(op))
			}
		}
		t.Logf("operations the instance has: %s", strings.Join(have, ", "))
		t.Logf("operations the instance lacks: %s", joinOrNone(lack))
		var missing []string
		for _, op := range bridge.FactoryRequiredOperations {
			if !present[op] {
				missing = append(missing, string(op))
			}
		}
		if len(missing) > 0 {
			t.Logf("required operations the instance lacks (the factory would refuse it): %s", strings.Join(missing, ", "))
		}
	}
	var unarranged []string
	for _, name := range []string{
		behaviourCITruncated, behaviourPaginationCycle, behaviourMergeAmbiguous,
		mergeabilityKey("unknown"),
	} {
		if reason, ok := l.Unarranged(name); ok {
			unarranged = append(unarranged, fmt.Sprintf("%s (%s)", name, reason))
		}
	}
	t.Logf("behaviours a live server cannot be given: %s", strings.Join(unarranged, "; "))
	if os.Getenv(LiveWorkflowEnv) != "1" {
		t.Logf("Actions job logs: not covered, no runner was promised (%s is not 1)", LiveWorkflowEnv)
	}
}

// joinOrNone joins a list, or says "none" rather than nothing at all.
func joinOrNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

// LiveJobLogs is the one live check the suite itself cannot arrange: a failed
// commit status whose log is the real Actions job behind it (design F2, and
// plan decision 3 on logs).
//
// It needs an Actions runner registered with the instance, which is why it is a
// separate test, off unless LiveWorkflowEnv is 1, and reported as not covered
// rather than quietly missing when it is off. Where a runner is there, it pushes
// a workflow that fails on purpose, waits for the run, and holds the forge to
// carrying that job's log in the failed check — the same evidence a GitHub
// repair gets.
func LiveJobLogs(t *testing.T) {
	t.Helper()
	if os.Getenv(LiveWorkflowEnv) != "1" {
		t.Skipf("no Actions runner was promised: set %s=1 against an instance with a registered runner, or run scripts/forge-conformance.sh --workflow", LiveWorkflowEnv)
	}
	s := LiveSuite(t)
	l, ok := s.Server.(*liveServer)
	if !ok {
		t.Fatal("the live job-log check needs the live driver")
	}
	// A failed check carries the job's log only where the instance's Actions API
	// offers the job-log read (design F2). Where it does not — Forgejo 13's
	// published description carries none — the forge reports the status's
	// description and link instead, which is the documented fallback and not a
	// forge defect, so the behaviour is skipped with the reason rather than
	// failed for asking an instance for something its API does not serve.
	if l.operations != nil && !l.operations[bridge.FactoryOperationCILogs] {
		t.Skipf("no Actions job log: this instance's API description carries no job-log read, so a failed check carries the status description and link instead (design F2)")
	}
	l.jobLogs(t, s)
}

// jobLogMarker is the line the workflow prints, so a log that arrived can be
// told from a description the status happened to carry.
const jobLogMarker = "forge conformance marker: the job ran"

// jobLogTimeout bounds the wait for a runner to pick the workflow up. A runner
// that is there answers well inside it; one that is not fails the check with
// what the instance said, rather than hanging the job.
const jobLogTimeout = 4 * time.Minute

// jobLogs pushes a failing workflow and holds the forge to the job's own log.
func (l *liveServer) jobLogs(t *testing.T, s Suite) {
	t.Helper()
	workflow := map[string]string{
		// Both products read their own workflow directory: Gitea reads
		// .gitea/workflows and Forgejo .forgejo/workflows (design, rollout 4).
		l.workflowPath(): strings.Join([]string{
			"name: conformance",
			"on: [push]",
			"jobs:",
			"  build:",
			"    runs-on: ubuntu-latest",
			"    steps:",
			"      - name: fail on purpose",
			"        run: |",
			"          echo \"" + jobLogMarker + "\"",
			"          exit 1",
			"",
		}, "\n"),
	}
	sha := l.pushFiles(t, "conformance/logs", "main", workflow, "conformance: a workflow that fails on purpose (design F8)")
	t.Logf("pushed the failing workflow as %s; waiting up to %s for a runner", sha, jobLogTimeout)

	run, concluded := l.waitRun(t, sha)
	if !concluded {
		t.Fatalf("no Actions runner picked the workflow up within %s (last run seen: %+v): the log behaviour is not covered on this instance", jobLogTimeout, run)
	}
	ci, err := factoryForge(t, s).ObserveFactoryCI(context.Background(), s.Repo, sha, s.Cred)
	if err != nil {
		t.Fatalf("observe the run's CI evidence: %v", err)
	}
	for _, c := range ci.Checks {
		if c.Conclusion != "failure" {
			continue
		}
		if strings.Contains(c.LogTail, jobLogMarker) {
			t.Logf("the failed check %q carries the job's log (%d bytes of tail)", c.Key.Name, len(c.LogTail))
			return
		}
	}
	t.Fatalf("the run finished but no failed check carried the job's log; the forge reported: %s", describeChecks(ci.Checks))
}

// workflowPath is the workflow directory the product under test reads.
func (l *liveServer) workflowPath() string {
	if l.cfg.product == bridge.ForgeProductForgejo {
		return ".forgejo/workflows/conformance.yml"
	}
	return ".gitea/workflows/conformance.yml"
}

// liveRun is one Actions run as the instance reports it.
type liveRun struct {
	ID         int64  `json:"id"`
	Status     string `json:"status"`
	Conclusion string `json:"conclusion"`
	HeadSHA    string `json:"head_sha"`
	HTMLURL    string `json:"html_url"`
}

// waitRun waits for the run of one head to conclude, and answers what the
// instance last said.
func (l *liveServer) waitRun(t *testing.T, sha string) (liveRun, bool) {
	t.Helper()
	deadline := time.Now().Add(jobLogTimeout)
	var last liveRun
	for {
		body := l.call(t, http.MethodGet, l.repoPath()+"/actions/runs?head_sha="+url.QueryEscape(sha)+"&limit=20", nil, http.StatusOK, http.StatusNotFound)
		var out struct {
			WorkflowRuns []liveRun `json:"workflow_runs"`
		}
		json.Unmarshal(body, &out)
		for _, run := range out.WorkflowRuns {
			last = run
			if run.Status == "completed" {
				return run, true
			}
		}
		if time.Now().After(deadline) {
			return last, false
		}
		time.Sleep(5 * time.Second)
	}
}

// describeChecks names the checks the forge reported, for a failure that has to
// say what it saw.
func describeChecks(checks []bridge.FactoryCheck) string {
	if len(checks) == 0 {
		return "none"
	}
	out := make([]string, 0, len(checks))
	for _, c := range checks {
		out = append(out, fmt.Sprintf("%s=%q/%d bytes", c.Key.Name, c.Conclusion, len(c.LogTail)))
	}
	return strings.Join(out, ", ")
}

// tailString bounds a message for a failure: the end of what the instance said
// is what names the reason, and a whole page of HTML in a test log is not.
func tailString(s string, limit int) string {
	s = strings.TrimSpace(s)
	if len(s) <= limit {
		return s
	}
	return "…" + s[len(s)-limit:]
}

// randomSuffix makes each run's scratch repository its own, so two runs against
// one instance never collide.
func randomSuffix(t *testing.T) string {
	t.Helper()
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatalf("name the scratch repository: %v", err)
	}
	return hex.EncodeToString(b[:])
}
