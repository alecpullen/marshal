package bridge_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"marshal/web/bridge"
	"marshal/web/bridge/factoryforgetest"
)

// This file runs the one behaviour suite every factory forge must satisfy
// against GitHub's fake server. The suite is the statement of what a factory
// forge does; the fake is only the plumbing that lets GitHub's own forge
// implementation be held to it, so a second forge is met with the same
// statements rather than with a suite of its own.

const fakeRepoName = "owner/repo"

// fakeCheck is one CI report the fake holds for a head.
type fakeCheck struct {
	id         int64
	kind       string
	name       string
	appID      int64
	status     string
	conclusion string
	log        string
	url        string
}

// fakePR is one pull request the fake holds.
type fakePR struct {
	number    int
	node      string
	head      string
	base      string
	headSHA   string
	baseSHA   string
	state     string
	draft     bool
	merged    bool
	mergeable string
}

// githubFakeServer is a recorded GitHub API behind the real githubForge, and
// the suite's driver: each method arranges the state one behaviour needs, and
// the HTTP side answers as GitHub does for that state.
type githubFakeServer struct {
	mu        sync.Mutex
	prs       map[int]*fakePR
	checks    map[string][]fakeCheck
	truncated map[string]bool
	branches  map[string]bool
	cycle     bool
	merge     map[int]fakeMerge
	reruns    map[string]int
	next      int
	nextID    int64
	srv       *httptest.Server
}

// fakeMerge is what the fake does with the next merge of one pull request.
type fakeMerge struct {
	applied   bool
	ambiguous bool
}

func newGitHubFakeServer(t *testing.T) *githubFakeServer {
	t.Helper()
	g := &githubFakeServer{
		prs:       map[int]*fakePR{},
		checks:    map[string][]fakeCheck{},
		truncated: map[string]bool{},
		branches:  map[string]bool{},
		merge:     map[int]fakeMerge{},
		reruns:    map[string]int{},
		next:      100,
		nextID:    1,
	}
	g.srv = httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(g.srv.Close)
	return g
}

// Reset returns the fake to one repository holding no pull requests, no
// evidence and no branches.
func (g *githubFakeServer) Reset() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.prs = map[int]*fakePR{}
	g.checks = map[string][]fakeCheck{}
	g.truncated = map[string]bool{}
	g.branches = map[string]bool{}
	g.merge = map[int]fakeMerge{}
	g.reruns = map[string]int{}
	g.cycle = false
	g.next = 100
}

// Open creates an open pull request from head onto base at headSHA.
func (g *githubFakeServer) Open(head, base, headSHA string) (int, string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	number := g.next
	g.next++
	pr := &fakePR{
		number: number, node: fmt.Sprintf("PR_node_%d", number),
		head: head, base: base, headSHA: headSHA, baseSHA: "base-" + strconv.Itoa(number),
		state: "open", mergeable: "clean",
	}
	g.prs[number] = pr
	g.branches[head] = true
	return number, pr.node
}

// Branch reports whether the fake still holds a branch.
func (g *githubFakeServer) Branch(name string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.branches[name]
}

// Draft reports whether the fake holds the pull request as a draft.
func (g *githubFakeServer) Draft(number int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	pr, ok := g.prs[number]
	return ok && pr.draft
}

// Base reports the base branch the fake holds for the pull request.
func (g *githubFakeServer) Base(number int) string {
	g.mu.Lock()
	defer g.mu.Unlock()
	if pr, ok := g.prs[number]; ok {
		return pr.base
	}
	return ""
}

// Checks publishes a head's CI evidence, in publication order.
func (g *githubFakeServer) Checks(head string, checks ...factoryforgetest.Check) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, c := range checks {
		g.nextID++
		g.checks[head] = append(g.checks[head], fakeCheck{
			id: g.nextID, kind: c.Kind, name: c.Name, appID: c.AppID,
			status: c.Status, conclusion: c.Conclusion, log: c.Log, url: c.URL,
		})
	}
}

// Truncate makes the fake claim more evidence for a head than it serves.
func (g *githubFakeServer) Truncate(head string, on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.truncated[head] = on
}

// CyclePagination makes every paginated read point back at a page the fake has
// already served.
func (g *githubFakeServer) CyclePagination(on bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.cycle = on
}

// Mergeable records what the fake computes about merging a pull request.
func (g *githubFakeServer) Mergeable(number int, state string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if pr, ok := g.prs[number]; ok {
		pr.mergeable = state
	}
}

// Move moves a pull request's head to another commit.
func (g *githubFakeServer) Move(number int, sha string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if pr, ok := g.prs[number]; ok {
		pr.headSHA = sha
	}
}

// Merge answers the next merge of a pull request.
func (g *githubFakeServer) Merge(number int, applied, ambiguous bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.merge[number] = fakeMerge{applied: applied, ambiguous: ambiguous}
}

// Merged reports whether the fake holds the pull request as merged.
func (g *githubFakeServer) Merged(number int) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	pr, ok := g.prs[number]
	return ok && pr.merged
}

// ReRuns reports how many re-run requests the fake received for one head since
// Reset.
func (g *githubFakeServer) ReRuns(head string) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.reruns[head]
}

// serve routes one fake GitHub request.
func (g *githubFakeServer) serve(w http.ResponseWriter, r *http.Request) {
	g.mu.Lock()
	defer g.mu.Unlock()
	path := r.URL.Path
	switch {
	case path == "/graphql":
		g.serveDraft(w, r)
	case strings.HasSuffix(path, "/statuses"):
		g.serveStatuses(w, path)
	case strings.HasSuffix(path, "/check-runs"):
		g.serveCheckRuns(w, r, path)
	case strings.HasSuffix(path, "/rerequest"):
		g.serveCheckRerequest(w, r, path)
	case strings.HasSuffix(path, "/rerun-failed-jobs"):
		g.serveRunRerun(w, r, path)
	case strings.Contains(path, "/check-runs/"):
		g.serveCheckLog(w, path)
	case strings.HasSuffix(path, "/merge"):
		g.serveMerge(w, r, path)
	case strings.Contains(path, "/pulls/"):
		g.servePull(w, r, path)
	case strings.HasSuffix(path, "/pulls"):
		g.servePullList(w)
	case strings.Contains(path, "/git/refs/heads/"):
		g.serveBranchDelete(w, r, path)
	default:
		http.NotFound(w, r)
	}
}

// serveCheckRerequest records GitHub's check-run re-request, the way a check
// without an Actions run link is re-run.
func (g *githubFakeServer) serveCheckRerequest(w http.ResponseWriter, r *http.Request, path string) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) < 2 {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(parts[len(parts)-2], 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	for head, list := range g.checks {
		for _, c := range list {
			if c.id == id {
				g.reruns[head]++
				writeFakeJSON(w, map[string]any{})
				return
			}
		}
	}
	w.WriteHeader(http.StatusNotFound)
}

// serveRunRerun records GitHub's Actions re-run of a workflow run's failed jobs.
func (g *githubFakeServer) serveRunRerun(w http.ResponseWriter, r *http.Request, path string) {
	if r.Method != http.MethodPost {
		http.NotFound(w, r)
		return
	}
	for head := range g.checks {
		g.reruns[head]++
	}
	writeFakeJSON(w, map[string]any{})
}

// prJSON is one pull request as the API reports it. withMergeable carries what
// GitHub computes about merging, which only a single-pull-request read does.
func (g *githubFakeServer) prJSON(pr *fakePR, withMergeable bool) map[string]any {
	m := map[string]any{
		"number":   pr.number,
		"html_url": fmt.Sprintf("https://github.com/%s/pull/%d", fakeRepoName, pr.number),
		"node_id":  pr.node,
		"state":    pr.state,
		"draft":    pr.draft,
		"merged":   pr.merged,
		"head":     map[string]any{"ref": pr.head, "sha": pr.headSHA, "repo": map[string]any{"full_name": fakeRepoName}},
		"base":     map[string]any{"ref": pr.base, "sha": pr.baseSHA},
	}
	if withMergeable {
		switch pr.mergeable {
		case "clean":
			m["mergeable"] = true
			m["mergeable_state"] = "clean"
		case "conflicting":
			m["mergeable"] = false
			m["mergeable_state"] = "dirty"
		default:
			// GitHub has not computed it yet: a null mergeable, which the
			// factory must read as unknown and never as a conflict.
			m["mergeable"] = nil
			m["mergeable_state"] = "unknown"
		}
	}
	return m
}

// servePullList answers the pull request search the factory finds one with.
// GitHub sorts newest first when asked to, which the fake mirrors by number.
func (g *githubFakeServer) servePullList(w http.ResponseWriter) {
	out := []map[string]any{}
	for n := g.next - 1; n >= 100; n-- {
		if pr, ok := g.prs[n]; ok {
			out = append(out, g.prJSON(pr, false))
		}
	}
	writeFakeJSON(w, out)
}

// servePull answers one pull request's read and its edits (base and body).
func (g *githubFakeServer) servePull(w http.ResponseWriter, r *http.Request, path string) {
	number, err := strconv.Atoi(path[strings.LastIndex(path, "/")+1:])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	pr, ok := g.prs[number]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if r.Method == http.MethodPatch {
		var body struct {
			Base *string `json:"base"`
			Body *string `json:"body"`
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		if body.Base != nil {
			pr.base = *body.Base
		}
	}
	writeFakeJSON(w, g.prJSON(pr, true))
}

// serveDraft answers GitHub's GraphQL draft mutation, and holds whatever it
// asked for so a read back reports it.
func (g *githubFakeServer) serveDraft(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Query     string            `json:"query"`
		Variables map[string]string `json:"variables"`
	}
	raw, _ := io.ReadAll(r.Body)
	if err := json.Unmarshal(raw, &req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	node := req.Variables["id"]
	draft := strings.Contains(req.Query, "convertPullRequestToDraft")
	for _, pr := range g.prs {
		if pr.node == node {
			pr.draft = draft
			writeFakeJSON(w, map[string]any{"data": map[string]any{"mutation": map[string]any{
				"pullRequest": map[string]any{"id": pr.node, "isDraft": pr.draft},
			}}})
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
}

// serveCheckRuns answers the head's check runs, in pages the factory follows.
func (g *githubFakeServer) serveCheckRuns(w http.ResponseWriter, r *http.Request, path string) {
	head := headFromPath(path)
	runs := []map[string]any{}
	total := 0
	for _, c := range g.checks[head] {
		if c.kind != "check_run" {
			continue
		}
		runs = append(runs, map[string]any{
			"id": c.id, "name": c.name, "head_sha": head, "status": c.status,
			"conclusion": c.conclusion, "details_url": c.url,
			"app": map[string]any{"id": c.appID},
		})
		total++
	}
	if g.truncated[head] {
		// The listing claims more than it serves, which is what a page cut
		// short looks like.
		total += 2
	} else if g.cycle {
		g.writeCycleLink(w, r, path)
	}
	writeFakeJSON(w, map[string]any{"total_count": total, "check_runs": runs})
}

// serveStatuses answers the head's commit statuses.
func (g *githubFakeServer) serveStatuses(w http.ResponseWriter, path string) {
	head := headFromPath(path)
	out := []map[string]any{}
	for _, c := range g.checks[head] {
		if c.kind != "commit_status" {
			continue
		}
		out = append(out, map[string]any{
			"id": c.id, "context": c.name, "state": c.conclusion,
			"target_url": c.url, "created_at": fakeCreated(c.id),
		})
	}
	writeFakeJSON(w, out)
}

// serveCheckLog answers the log of one check run, which is where a failed
// check's text comes from when the forge can read one.
func (g *githubFakeServer) serveCheckLog(w http.ResponseWriter, path string) {
	id, err := strconv.ParseInt(path[strings.LastIndex(path, "/")+1:], 10, 64)
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	for _, list := range g.checks {
		for _, c := range list {
			if c.id == id {
				writeFakeJSON(w, map[string]any{"output": map[string]any{"title": c.name, "summary": c.conclusion, "text": c.log}})
				return
			}
		}
	}
	writeFakeJSON(w, map[string]any{"output": map[string]any{}})
}

// serveMerge answers the merge of one reviewed pull request. An ambiguous
// answer is a 5xx: the fake may have applied the merge, and only a read settles
// which way it went.
func (g *githubFakeServer) serveMerge(w http.ResponseWriter, r *http.Request, path string) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	number, err := strconv.Atoi(parts[len(parts)-2])
	if err != nil {
		http.NotFound(w, r)
		return
	}
	pr, ok := g.prs[number]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	outcome := g.merge[number]
	if outcome.applied {
		pr.merged = true
		pr.state = "closed"
	}
	if outcome.ambiguous {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	writeFakeJSON(w, map[string]any{"merged": pr.merged, "sha": pr.headSHA})
}

// serveBranchDelete removes a branch, and answers 404 for one the fake does not
// hold: the forge reads that as "already gone", which is the wanted state, not
// as a failure.
func (g *githubFakeServer) serveBranchDelete(w http.ResponseWriter, r *http.Request, path string) {
	const marker = "/git/refs/heads/"
	name := path[strings.Index(path, marker)+len(marker):]
	if r.Method != http.MethodDelete {
		http.NotFound(w, r)
		return
	}
	if !g.branches[name] {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	delete(g.branches, name)
	w.WriteHeader(http.StatusNoContent)
}

// writeCycleLink answers a next page that points back at one already served,
// which a reader must refuse rather than follow for ever.
func (g *githubFakeServer) writeCycleLink(w http.ResponseWriter, r *http.Request, path string) {
	next := "http://" + r.Host + path + "?page=1"
	w.Header().Set("Link", "<"+next+">; rel=\"next\"")
}

// headFromPath reads the head a commit-reading path names.
func headFromPath(path string) string {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for n, part := range parts {
		if part == "commits" && n+1 < len(parts) {
			return parts[n+1]
		}
	}
	return ""
}

// fakeCreated is a stable creation time per status id, so "newest per context"
// is decided the way GitHub decides it.
func fakeCreated(id int64) string {
	return fmt.Sprintf("2026-01-01T00:%02d:%02dZ", (id/60)%60, id%60)
}

// writeFakeJSON answers one JSON body.
func writeFakeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// TestGitHubSatisfiesTheFactoryForgeSuite runs the one behaviour suite every
// factory forge must satisfy over GitHub's own forge implementation and the
// fake server behind it.
//
// The suite is shared (web/bridge/factoryforgetest): a second forge is held to
// these same statements rather than to a suite of its own, and a behaviour
// GitHub cannot show here is a finding about GitHub.
func TestGitHubSatisfiesTheFactoryForgeSuite(t *testing.T) {
	fake := newGitHubFakeServer(t)
	repo := bridge.Repo{ID: "repo-1", Forge: "github", URL: "https://github.com/" + fakeRepoName, APIBase: fake.srv.URL}
	forge, err := bridge.ForgeFor(repo, fake.srv.Client())
	if err != nil {
		t.Fatalf("build GitHub's forge: %v", err)
	}
	factoryforgetest.Run(t, factoryforgetest.Suite{
		Forge:  forge,
		Repo:   repo,
		Cred:   bridge.Credential{Kind: "pat"},
		Server: fake,
	})
}
