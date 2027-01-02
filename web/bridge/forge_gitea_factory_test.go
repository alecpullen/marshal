package bridge_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/web/bridge"
	"marshal/web/bridge/factoryforgetest"
)

// This file is Gitea's half of the factory forge work: a recorded Gitea 1.26
// fake behind the real giteaForge, the behaviours the plan names, and the one
// shared behaviour suite every factory forge runs
// (web/bridge/factoryforgetest).
//
// The fake serves the API shapes recorded in testdata/gitea-1.26/, holds pull
// requests, commit statuses, Actions runs, jobs and logs in memory, and is the
// suite's driver: each method arranges the state one behaviour needs and reads
// back what the forge did.

// giteaFakePR is one pull request the fake holds. Its draft is not stored: Gitea
// derives it from the title, and the fake does the same so a draft that does not
// take is reachable.
type giteaFakePR struct {
	id        int64
	number    int
	title     string
	body      string
	head      string
	base      string
	headSHA   string
	baseSHA   string
	state     string
	merged    bool
	mergeable string // "clean", "conflicting" or "unknown"
	// additions and deletions are the size the pull request's single read
	// reports; a list answer carries neither.
	additions int
	deletions int
}

// giteaFakeStatus is one commit status the fake holds for a head.
type giteaFakeStatus struct {
	id          int64
	context     string
	status      string
	description string
	targetURL   string
	created     time.Time
}

// giteaFakeRun and giteaFakeJob are the Actions records a failed status's log is
// found through.
type giteaFakeRun struct {
	id         int64
	headSHA    string
	status     string
	conclusion string
}

type giteaFakeJob struct {
	id         int64
	runID      int64
	name       string
	headSHA    string
	status     string
	conclusion string
	url        string
}

// giteaFakeMerge is what the fake does with the next merge of one pull request.
type giteaFakeMerge struct {
	applied   bool
	ambiguous bool
}

// giteaFakeJobShape overrides the job the fake publishes for one status
// context: the name it carries, and the conclusion it reached, which a rerun can
// leave different from the status's own.
type giteaFakeJobShape struct {
	name       string
	conclusion string
}

// giteaFakeServer is a recorded Gitea 1.26 API behind the real giteaForge, and
// the behaviour suite's driver.
type giteaFakeServer struct {
	mu        sync.Mutex
	prs       map[int]*giteaFakePR
	statuses  map[string][]giteaFakeStatus
	runs      map[string][]giteaFakeRun
	jobs      map[int64][]giteaFakeJob
	logs      map[int64]string
	truncated map[string]bool
	// branches are the branches the fake holds. A pull request's head is one of
	// them, and a delete removes it, so the suite's branch-delete behaviour
	// checks a real effect rather than a plausible 204.
	branches map[string]bool
	cycle    bool
	merge    map[int]giteaFakeMerge
	nextNo   int
	nextID   int64
	// actions is whether the instance's Actions API answers at all. An instance
	// without it is a forge whose failed statuses have no job log, which is what
	// design F2 says the check must say plainly rather than guess at.
	actions bool
	// wipPrefixes are the title prefixes this instance treats as a draft. Gitea's
	// own default is WIP: and [WIP], and an instance that configured another set
	// is what makes the read-back refusal reachable.
	wipPrefixes []string
	// jobShapes overrides what the fake reports for the Actions job behind a
	// status context. A real instance can report a job whose conclusion differs
	// from the status's own (a rerun), and a workflow's jobs can be named such
	// that one name is part of another — "app" beside "app-darwin" — which is
	// what the matcher must not confuse.
	jobShapes map[string]giteaFakeJobShape
	// lastMerge is the body of the last merge the fake answered, so a test can
	// read the guard the forge sent.
	lastMerge map[string]any
	// maxPageItems, when positive, caps how many items the fake serves per page
	// regardless of the limit asked for: Gitea's MAX_RESPONSE_ITEMS can be set
	// lower than the 50 the forge requests.
	maxPageItems int
	shape        struct {
		pull  map[string]any
		stat  map[string]any
		run   map[string]any
		job   map[string]any
		merge map[string]any
	}
	srv *httptest.Server
}

func newGiteaFake(t *testing.T) *giteaFakeServer {
	t.Helper()
	f := &giteaFakeServer{
		prs:         map[int]*giteaFakePR{},
		statuses:    map[string][]giteaFakeStatus{},
		runs:        map[string][]giteaFakeRun{},
		jobs:        map[int64][]giteaFakeJob{},
		logs:        map[int64]string{},
		truncated:   map[string]bool{},
		branches:    map[string]bool{},
		merge:       map[int]giteaFakeMerge{},
		jobShapes:   map[string]giteaFakeJobShape{},
		nextNo:      100,
		nextID:      1,
		actions:     true,
		wipPrefixes: []string{"WIP:", "[WIP]"},
	}
	giteaShape(t, "pull_request.json", &f.shape.pull)
	giteaShape(t, "action_workflow_runs.json", &f.shape.run)
	giteaShape(t, "action_workflow_jobs.json", &f.shape.job)
	giteaShape(t, "merge_response.json", &f.shape.merge)
	var statuses []map[string]any
	giteaShape(t, "commit_statuses.json", &statuses)
	if len(statuses) != 1 {
		t.Fatalf("the recorded commit status shape holds %d statuses, want one", len(statuses))
	}
	f.shape.stat = statuses[0]
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

// giteaShape loads one recorded API shape, so a fake response carries the field
// names the instance documents rather than the ones this test happens to write.
func giteaShape(t *testing.T, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "gitea-1.26", name))
	if err != nil {
		t.Fatalf("read the recorded Gitea shape %s: %v", name, err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("decode the recorded Gitea shape %s: %v", name, err)
	}
}

// giteaClone copies a recorded shape so one response can be changed without
// changing the shape the next response is built from.
func giteaClone(shape map[string]any) map[string]any {
	raw, err := json.Marshal(shape)
	if err != nil {
		panic(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(err)
	}
	return out
}

// repo is the repository the fake serves: a gitea repository whose API base is
// the fake's own /api/v1, which is what Gitea requires.
func (f *giteaFakeServer) repo() bridge.Repo {
	return bridge.Repo{ID: "repo-1", Forge: "gitea", URL: "https://code.example.com/" + fakeRepoName, APIBase: f.srv.URL + "/api/v1"}
}

// forge builds the Gitea forge the factory would use, with the conflict
// confirmation a Gitea instance needs: its mergeable cannot say whether a false
// is a conflict, so the fake's own recorded state answers the trial merge.
func (f *giteaFakeServer) forge(t *testing.T) bridge.Forge {
	t.Helper()
	forge, err := bridge.ForgeFor(f.repo(), f.srv.Client())
	if err != nil {
		t.Fatalf("build Gitea's forge: %v", err)
	}
	bridge.SetFactoryConflictConfirmation(forge, f.conflicts)
	return forge
}

// conflicts is the factory's own checkout asking git whether the head really
// conflicts with the base: the fake's recorded mergeability is what a trial
// merge of the two would find.
func (f *giteaFakeServer) conflicts(_ context.Context, head, base string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, pr := range f.prs {
		if pr.headSHA == head && pr.baseSHA == base {
			return pr.mergeable == "conflicting", nil
		}
	}
	return false, fmt.Errorf("no pull request runs from %s onto %s", head, base)
}

// CheckKinds says this server holds commit statuses only: Gitea has no check
// runs at all (design F2), so the suite exercises the evidence it can carry.
func (f *giteaFakeServer) CheckKinds() []string { return []string{"commit_status"} }

// Reset returns the fake to one repository holding no pull requests and no
// evidence.
func (f *giteaFakeServer) Reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.prs = map[int]*giteaFakePR{}
	f.statuses = map[string][]giteaFakeStatus{}
	f.runs = map[string][]giteaFakeRun{}
	f.jobs = map[int64][]giteaFakeJob{}
	f.logs = map[int64]string{}
	f.truncated = map[string]bool{}
	f.branches = map[string]bool{}
	f.merge = map[int]giteaFakeMerge{}
	f.jobShapes = map[string]giteaFakeJobShape{}
	f.cycle = false
	f.nextNo = 100
	f.actions = true
	f.wipPrefixes = []string{"WIP:", "[WIP]"}
}

// Open creates an open pull request from head onto base at headSHA, and answers
// its number and the forge's own id for it.
func (f *giteaFakeServer) Open(head, base, headSHA string) (int, string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	number := f.nextNo
	f.nextNo++
	f.nextID++
	pr := &giteaFakePR{
		id: f.nextID, number: number, title: head,
		head: head, base: base, headSHA: headSHA,
		baseSHA:   fmt.Sprintf("%040x", 0xbeef+number),
		state:     "open",
		mergeable: "clean",
	}
	f.prs[number] = pr
	f.branches[head] = true
	return number, strconv.FormatInt(pr.id, 10)
}

// Draft reports whether the fake holds the pull request as a draft, by Gitea's
// own rule: the title carries one of this instance's prefixes.
func (f *giteaFakeServer) Draft(number int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	pr, ok := f.prs[number]
	return ok && f.isDraft(pr)
}

func (f *giteaFakeServer) isDraft(pr *giteaFakePR) bool {
	title := strings.ToLower(pr.title)
	for _, prefix := range f.wipPrefixes {
		if strings.HasPrefix(title, strings.ToLower(prefix)) {
			return true
		}
	}
	return false
}

// Title reports the title the fake holds for a pull request.
func (f *giteaFakeServer) Title(number int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if pr, ok := f.prs[number]; ok {
		return pr.title
	}
	return ""
}

// Base reports the base branch the fake holds for the pull request.
func (f *giteaFakeServer) Base(number int) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if pr, ok := f.prs[number]; ok {
		return pr.base
	}
	return ""
}

// Checks publishes a head's CI evidence, in publication order. A later report for
// one check supersedes an earlier one, exactly as a forge reporting a rerun does.
//
// Gitea reports CI through commit statuses, so a publication of any other kind is
// not something this server can hold. A check that carries a log also gets the
// Actions run and job behind it, which is where the forge reads the log from.
func (f *giteaFakeServer) Checks(head string, checks ...factoryforgetest.Check) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range checks {
		if c.Kind != "commit_status" {
			continue
		}
		f.nextID++
		status := "pending"
		if c.Status == "completed" {
			status = c.Conclusion
		}
		created := time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC).Add(time.Duration(f.nextID) * time.Second)
		f.statuses[head] = append(f.statuses[head], giteaFakeStatus{
			id: f.nextID, context: c.Name, status: status,
			targetURL: c.URL, created: created,
		})
		if c.Log == "" {
			continue
		}
		// Gitea names the status context after the workflow, the job and the
		// event, so the job behind it carries the job's own name rather than
		// the whole context. A test that needs another name, or a job whose
		// conclusion differs from the status's, says so with fakeJob.
		name, conclusion := fakeJobName(c.Name), c.Conclusion
		if shape, ok := f.jobShapes[c.Name]; ok {
			if shape.name != "" {
				name = shape.name
			}
			if shape.conclusion != "" {
				conclusion = shape.conclusion
			}
		}
		runID, jobID := f.nextID*10, f.nextID*10+1
		f.runs[head] = append(f.runs[head], giteaFakeRun{id: runID, headSHA: head, status: "completed", conclusion: c.Conclusion})
		f.jobs[runID] = append(f.jobs[runID], giteaFakeJob{
			id: jobID, runID: runID, name: name, headSHA: head,
			status: "completed", conclusion: conclusion, url: c.URL,
		})
		f.logs[jobID] = c.Log
	}
}

// describe sets the description on the newest status the fake holds for one
// context on a head, which is what a forge reports for a status that waits for
// a person.
func (f *giteaFakeServer) describe(head, context, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	statuses := f.statuses[head]
	for n := len(statuses) - 1; n >= 0; n-- {
		if statuses[n].context == context {
			statuses[n].description = text
			return
		}
	}
}

// fakeJobName is the name Gitea gives the job a status context reports: the
// job is one part of the context, so "Build / test (push)" names a job called
// "test". A context with no parts is its own job name.
func fakeJobName(context string) string {
	parts := strings.Split(context, "/")
	name := strings.TrimSpace(parts[len(parts)-1])
	if i := strings.Index(name, "("); i >= 0 {
		name = strings.TrimSpace(name[:i])
	}
	if name == "" {
		return strings.TrimSpace(context)
	}
	return name
}

// fakeJob arranges the job the fake publishes for one context: its name, or the
// conclusion it reached. It must be called before the check is published.
func (f *giteaFakeServer) fakeJob(context, name, conclusion string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	shape := f.jobShapes[context]
	if name != "" {
		shape.name = name
	}
	if conclusion != "" {
		shape.conclusion = conclusion
	}
	f.jobShapes[context] = shape
}

// Truncate makes the fake claim more evidence for a head than it serves, which is
// a page list that ended early.
func (f *giteaFakeServer) Truncate(head string, on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.truncated[head] = on
}

// CyclePagination makes every paginated read hand back the first page again,
// which a reader must refuse rather than follow for ever.
func (f *giteaFakeServer) CyclePagination(on bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cycle = on
}

// Mergeable records what the fake computes about merging a pull request.
func (f *giteaFakeServer) Mergeable(number int, state string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if pr, ok := f.prs[number]; ok {
		pr.mergeable = state
	}
}

// Move moves a pull request's head to another commit.
func (f *giteaFakeServer) Move(number int, sha string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if pr, ok := f.prs[number]; ok {
		pr.headSHA = sha
	}
}

// Merge answers the next merge of a pull request.
func (f *giteaFakeServer) Merge(number int, applied, ambiguous bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.merge[number] = giteaFakeMerge{applied: applied, ambiguous: ambiguous}
}

// Merged reports whether the fake holds the pull request as merged.
func (f *giteaFakeServer) Merged(number int) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	pr, ok := f.prs[number]
	return ok && pr.merged
}

// Branch reports whether the fake still holds a branch.
func (f *giteaFakeServer) Branch(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.branches[name]
}

// serve routes one fake Gitea request. The root the forge builds is
// /api/v1/repos/{owner}/{repo}, and every path below it keeps the escaping that
// was sent, so a branch name with a slash stays one segment.
func (f *giteaFakeServer) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	root := "/api/v1/repos/" + fakeRepoName + "/"
	path := r.URL.EscapedPath()
	if !strings.HasPrefix(path, root) {
		http.NotFound(w, r)
		return
	}
	segs := strings.Split(strings.TrimPrefix(path, root), "/")
	for i, seg := range segs {
		if v, err := url.PathUnescape(seg); err == nil {
			segs[i] = v
		}
	}
	switch {
	case len(segs) == 1 && segs[0] == "pulls" && r.Method == http.MethodPost:
		f.serveCreatePull(w, r)
	case len(segs) == 1 && segs[0] == "pulls":
		f.servePullList(w, r)
	case len(segs) == 2 && segs[0] == "pulls":
		f.servePull(w, r, segs[1])
	case len(segs) == 3 && segs[0] == "pulls" && segs[2] == "merge":
		f.serveMerge(w, r, segs[1])
	case len(segs) == 3 && segs[0] == "pulls":
		f.serveFind(w, segs[1], segs[2])
	case len(segs) == 3 && segs[0] == "commits" && segs[2] == "statuses":
		f.serveStatuses(w, r, segs[1])
	case len(segs) == 2 && segs[0] == "actions" && segs[1] == "runs":
		f.serveRuns(w, r)
	case len(segs) == 4 && segs[0] == "actions" && segs[1] == "runs" && segs[3] == "jobs":
		f.serveJobs(w, segs[2])
	case len(segs) == 4 && segs[0] == "actions" && segs[1] == "jobs" && segs[3] == "logs":
		f.serveLog(w, r, segs[2])
	case len(segs) == 2 && segs[0] == "branches" && r.Method == http.MethodDelete:
		f.serveBranchDelete(w, segs[1])
	default:
		http.NotFound(w, r)
	}
}

// serveBranchDelete removes a branch, and answers 404 for one the fake does not
// hold: the forge reads that as "already gone", which is the wanted state, not a
// failure. The name arrives already unescaped, so a factory branch with a slash
// is one segment.
func (f *giteaFakeServer) serveBranchDelete(w http.ResponseWriter, name string) {
	if !f.branches[name] {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	delete(f.branches, name)
	w.WriteHeader(http.StatusNoContent)
}

// prJSON is one pull request as the API reports it. withMergeable carries what
// Gitea computed about merging, which only a single-pull-request read does.
func (f *giteaFakeServer) prJSON(pr *giteaFakePR, withMergeable bool) map[string]any {
	m := giteaClone(f.shape.pull)
	m["id"] = pr.id
	m["number"] = pr.number
	m["index"] = pr.number
	m["title"] = pr.title
	m["body"] = pr.body
	m["state"] = pr.state
	m["merged"] = pr.merged
	m["draft"] = f.isDraft(pr)
	m["html_url"] = fmt.Sprintf("https://code.example.com/%s/pulls/%d", fakeRepoName, pr.number)
	m["head"] = map[string]any{"ref": pr.head, "sha": pr.headSHA, "repo_id": 1, "repo": map[string]any{"full_name": fakeRepoName}}
	m["base"] = map[string]any{"ref": pr.base, "sha": pr.baseSHA, "repo_id": 1}
	if withMergeable {
		// Gitea's mergeable is a boolean: false is both "conflicts" and "has not
		// computed it yet", which is the whole reason the factory confirms a
		// conflict with git of its own (design F4).
		m["mergeable"] = pr.mergeable == "clean"
		m["additions"] = pr.additions
		m["deletions"] = pr.deletions
	}
	return m
}

// serveCreatePull answers a pull request's creation. Gitea has no writable
// draft flag, so what makes a new pull request a draft is the title it was
// created with: the fake stores the title as sent and derives draft from it,
// exactly as an instance does (design F3).
func (f *giteaFakeServer) serveCreatePull(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Title string `json:"title"`
		Body  string `json:"body"`
		Head  string `json:"head"`
		Base  string `json:"base"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if body.Head == "" || body.Base == "" {
		w.WriteHeader(http.StatusUnprocessableEntity)
		writeFakeJSON(w, map[string]any{"message": "a pull request needs a head and a base"})
		return
	}
	// The caller holds the lock, so this mirrors Open without taking it again.
	number := f.nextNo
	f.nextNo++
	f.nextID++
	pr := &giteaFakePR{
		id: f.nextID, number: number, title: body.Title, body: body.Body,
		head: body.Head, base: body.Base, headSHA: "head-" + strconv.Itoa(number),
		baseSHA:   fmt.Sprintf("%040x", 0xbeef+number),
		state:     "open",
		mergeable: "clean",
	}
	f.prs[number] = pr
	writeFakeJSON(w, f.prJSON(pr, false))
}

// servePullList answers the repository's pull requests, which is what finding one
// by its branches falls back to when the router will not match a branch name with
// a slash in one path segment.
func (f *giteaFakeServer) servePullList(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 50
	}
	if f.maxPageItems > 0 && limit > f.maxPageItems {
		limit = f.maxPageItems
	}
	numbers := make([]int, 0, len(f.prs))
	for number := range f.prs {
		numbers = append(numbers, number)
	}
	// Newest first, as a list sorted by recent update is: the fake's pull
	// request numbers grow with creation.
	sort.Sort(sort.Reverse(sort.IntSlice(numbers)))
	start := (page - 1) * limit
	if start > len(numbers) {
		start = len(numbers)
	}
	end := start + limit
	if end > len(numbers) {
		end = len(numbers)
	}
	rows := make([]map[string]any, 0, end-start)
	for _, number := range numbers[start:end] {
		rows = append(rows, f.prJSON(f.prs[number], false))
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(len(numbers)))
	writeFakeJSON(w, rows)
}

// servePull answers one pull request's read and its edits (title, body, base).
func (f *giteaFakeServer) servePull(w http.ResponseWriter, r *http.Request, raw string) {
	number, err := strconv.Atoi(raw)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	pr, ok := f.prs[number]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		writeFakeJSON(w, map[string]any{"message": "pull request does not exist"})
		return
	}
	if r.Method == http.MethodPatch {
		var body struct {
			Title *string `json:"title"`
			Body  *string `json:"body"`
			Base  *string `json:"base"`
		}
		rawBody, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(rawBody, &body); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body.Title != nil {
			pr.title = *body.Title
		}
		if body.Body != nil {
			pr.body = *body.Body
		}
		if body.Base != nil {
			pr.base = *body.Base
		}
	}
	writeFakeJSON(w, f.prJSON(pr, true))
}

// serveFind answers the lookup by the two branches.
func (f *giteaFakeServer) serveFind(w http.ResponseWriter, base, head string) {
	for _, pr := range f.prs {
		if pr.head == head && pr.base == base {
			writeFakeJSON(w, f.prJSON(pr, true))
			return
		}
	}
	w.WriteHeader(http.StatusNotFound)
	writeFakeJSON(w, map[string]any{"message": "pull request does not exist"})
}

// serveStatuses answers a head's commit statuses in pages the forge follows,
// reporting the whole list's size in X-Total-Count as Gitea does.
func (f *giteaFakeServer) serveStatuses(w http.ResponseWriter, r *http.Request, head string) {
	all := f.statuses[head]
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if page < 1 {
		page = 1
	}
	if limit < 1 {
		limit = 50
	}
	total := len(all)
	start := (page - 1) * limit
	if f.truncated[head] {
		// The listing claims more than it serves, which is what a page list cut
		// short looks like.
		total = len(all) + 2
	}
	if f.cycle {
		// Every page hands back the first one, under a count it will never
		// reach: a list that never ends.
		total = len(all) + 1000
		start = 0
	}
	if start > len(all) {
		start = len(all)
	}
	end := start + limit
	if end > len(all) {
		end = len(all)
	}
	rows := make([]map[string]any, 0, end-start)
	for _, s := range all[start:end] {
		row := giteaClone(f.shape.stat)
		row["id"] = s.id
		row["context"] = s.context
		row["status"] = s.status
		row["description"] = s.description
		row["target_url"] = s.targetURL
		row["created_at"] = s.created.Format(time.RFC3339)
		rows = append(rows, row)
	}
	w.Header().Set("X-Total-Count", strconv.Itoa(total))
	writeFakeJSON(w, rows)
}

// serveRuns answers the Actions runs for a head.
func (f *giteaFakeServer) serveRuns(w http.ResponseWriter, r *http.Request) {
	if !f.actions {
		http.NotFound(w, r)
		return
	}
	runs := f.runs[r.URL.Query().Get("head_sha")]
	rows := make([]map[string]any, 0, len(runs))
	for _, run := range runs {
		row := giteaClone(f.shape.run["workflow_runs"].([]any)[0].(map[string]any))
		row["id"] = run.id
		row["head_sha"] = run.headSHA
		row["status"] = run.status
		row["conclusion"] = run.conclusion
		row["html_url"] = fmt.Sprintf("https://code.example.com/%s/actions/runs/%d", fakeRepoName, run.id)
		rows = append(rows, row)
	}
	writeFakeJSON(w, map[string]any{"total_count": len(rows), "workflow_runs": rows})
}

// serveJobs answers one run's jobs.
func (f *giteaFakeServer) serveJobs(w http.ResponseWriter, raw string) {
	runID, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		http.NotFound(w, nil)
		return
	}
	jobs := f.jobs[runID]
	rows := make([]map[string]any, 0, len(jobs))
	for _, job := range jobs {
		row := giteaClone(f.shape.job["jobs"].([]any)[0].(map[string]any))
		row["id"] = job.id
		row["run_id"] = job.runID
		row["name"] = job.name
		row["head_sha"] = job.headSHA
		row["status"] = job.status
		row["conclusion"] = job.conclusion
		row["html_url"] = job.url
		rows = append(rows, row)
	}
	writeFakeJSON(w, map[string]any{"total_count": len(rows), "jobs": rows})
}

// serveLog answers one job's log, as text rather than JSON.
func (f *giteaFakeServer) serveLog(w http.ResponseWriter, r *http.Request, raw string) {
	jobID, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	text, ok := f.logs[jobID]
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(text))
}

// serveMerge answers the merge of one reviewed pull request. It refuses a merge
// whose head_commit_id is not the pull request's head, exactly as Gitea's guard
// does, and an ambiguous answer is a 5xx: the fake may have applied the merge,
// and only a read settles which way it went.
func (f *giteaFakeServer) serveMerge(w http.ResponseWriter, r *http.Request, raw string) {
	number, err := strconv.Atoi(raw)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	pr, ok := f.prs[number]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	rawBody, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(rawBody, &body)
	f.lastMerge = body
	if head, _ := body["head_commit_id"].(string); head != "" && head != pr.headSHA {
		// The head moved since it was reviewed: the guard refuses the merge.
		w.WriteHeader(http.StatusConflict)
		writeFakeJSON(w, map[string]any{"message": "head commit changed while merging"})
		return
	}
	outcome, ok := f.merge[number]
	if !ok {
		outcome = giteaFakeMerge{applied: true}
	}
	if outcome.applied {
		pr.merged = true
		pr.state = "closed"
	}
	if outcome.ambiguous {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	resp := giteaClone(f.shape.merge)
	resp["merged"] = pr.merged
	writeFakeJSON(w, resp)
}

// observeCI runs the forge's observation of one head.
func observeCI(t *testing.T, fake *giteaFakeServer, sha string) (bridge.FactoryCI, error) {
	t.Helper()
	forge, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	return forge.ObserveFactoryCI(context.Background(), fake.repo(), sha, bridge.Credential{Kind: "pat"})
}

// TestGiteaCIKeepsNewestStatusPerContext: a context that reported twice is one
// check, and the newer report is the one that counts.
func TestGiteaCIKeepsNewestStatusPerContext(t *testing.T) {
	fake := newGiteaFake(t)
	fake.Open("marshal/factory/item", "main", "head-1")
	fake.Checks("head-1",
		factoryforgetest.Check{Kind: "commit_status", Name: "Build / test (push)", Status: "completed", Conclusion: "success"},
		factoryforgetest.Check{Kind: "commit_status", Name: "Build / lint (push)", Status: "completed", Conclusion: "success"},
		factoryforgetest.Check{Kind: "commit_status", Name: "Build / test (push)", Status: "completed", Conclusion: "failure", Log: "boom"},
	)

	ci, err := observeCI(t, fake, "head-1")
	if err != nil {
		t.Fatalf("observe CI: %v", err)
	}
	if !ci.Complete {
		t.Fatal("a head whose evidence the fake served in full is not complete")
	}
	if len(ci.Checks) != 2 {
		t.Fatalf("%d checks, want one per context (test and lint)", len(ci.Checks))
	}
	byName := map[string]bridge.FactoryCheck{}
	for _, c := range ci.Checks {
		if c.Key.Kind != "commit_status" {
			t.Fatalf("Gitea evidence must be commit statuses, got %q", c.Key.Kind)
		}
		byName[c.Key.Name] = c
	}
	test := byName["Build / test (push)"]
	if test.Conclusion != "failure" {
		t.Fatalf("the newer report for the test context concluded %q, want failure", test.Conclusion)
	}
	if !strings.Contains(test.LogTail, "boom") {
		t.Fatalf("the newer report carries no job log: %q", test.LogTail)
	}
	if got := byName["Build / lint (push)"].Conclusion; got != "success" {
		t.Fatalf("the lint context concluded %q, want success", got)
	}
}

// TestGiteaCIIsIncompleteWhenAPageFails: evidence a page list did not serve in
// full is never complete, and is never a short list either.
func TestGiteaCIIsIncompleteWhenAPageFails(t *testing.T) {
	fake := newGiteaFake(t)
	fake.Open("marshal/factory/item", "main", "head-1")
	fake.Checks("head-1",
		factoryforgetest.Check{Kind: "commit_status", Name: "build", Status: "completed", Conclusion: "success"},
		factoryforgetest.Check{Kind: "commit_status", Name: "test", Status: "completed", Conclusion: "success"},
	)
	fake.Truncate("head-1", true)

	ci, err := observeCI(t, fake, "head-1")
	if err == nil && ci.Complete {
		t.Fatalf("truncated evidence read as complete: %+v", ci.Checks)
	}
	if err == nil {
		t.Fatal("truncated evidence was reported without an error")
	}
}

// TestGiteaFailedStatusCarriesItsJobLog: a failed status whose Actions job can
// be found carries that job's log, which is the same evidence a GitHub repair
// gets (design F2).
func TestGiteaFailedStatusCarriesItsJobLog(t *testing.T) {
	fake := newGiteaFake(t)
	fake.Open("marshal/factory/item", "main", "head-1")
	fake.Checks("head-1", factoryforgetest.Check{
		Kind: "commit_status", Name: "Build / test (push)",
		Status: "completed", Conclusion: "failure", Log: "compile error: undefined: foo",
		URL: "https://code.example.com/owner/repo/actions/runs/3/jobs/2",
	})

	ci, err := observeCI(t, fake, "head-1")
	if err != nil {
		t.Fatalf("observe CI: %v", err)
	}
	if len(ci.Checks) != 1 {
		t.Fatalf("%d checks, want one", len(ci.Checks))
	}
	got := ci.Checks[0]
	if !strings.Contains(got.LogTail, "compile error: undefined: foo") {
		t.Fatalf("a failed status did not carry its job's log: %q", got.LogTail)
	}
	if got.URL == "" {
		t.Fatal("a failed status carried a log with nowhere to read it")
	}
}

// TestGiteaFailedStatusWithoutActionsSaysTheLogIsUnavailable: where the Actions
// API cannot name the job, the check carries the status's own description and
// link and says plainly that there is no log (design F2).
func TestGiteaFailedStatusWithoutActionsSaysTheLogIsUnavailable(t *testing.T) {
	fake := newGiteaFake(t)
	fake.Open("marshal/factory/item", "main", "head-1")
	fake.Checks("head-1", factoryforgetest.Check{
		Kind: "commit_status", Name: "Build / test (push)",
		Status: "completed", Conclusion: "failure",
		URL: "https://code.example.com/owner/repo/actions/runs/3/jobs/2",
	})
	fake.actions = false

	ci, err := observeCI(t, fake, "head-1")
	if err != nil {
		t.Fatalf("a missing Actions API must not fail the observation: %v", err)
	}
	if len(ci.Checks) != 1 {
		t.Fatalf("%d checks, want one", len(ci.Checks))
	}
	got := ci.Checks[0]
	if !strings.Contains(got.LogTail, "log was unavailable") {
		t.Fatalf("a status with no job log does not say so: %q", got.LogTail)
	}
	if got.URL != "https://code.example.com/owner/repo/actions/runs/3/jobs/2" {
		t.Fatalf("a status with no log did not carry its link: %q", got.URL)
	}
}

// TestGiteaFailedStatusMatchesItsOwnJob: a failed status is matched to the job
// its context names — a whole part of the context, not any substring of it —
// and never to a job that succeeded, which would present another job's log as
// this failure's evidence (design F2, decision 2).
func TestGiteaFailedStatusMatchesItsOwnJob(t *testing.T) {
	fake := newGiteaFake(t)
	fake.Open("marshal/factory/item", "main", "head-1")
	// The docs job of an earlier run succeeded, and the status reports a
	// failure anyway: a rerun can leave the two disagreeing, and the successful
	// job's log is not this failure's evidence.
	fake.fakeJob("Checks / docs (push)", "", "success")
	fake.Checks("head-1",
		factoryforgetest.Check{
			Kind: "commit_status", Name: "Checks / app (push)",
			Status: "completed", Conclusion: "failure", Log: "linux: undefined: foo",
		},
		factoryforgetest.Check{
			Kind: "commit_status", Name: "Checks / app-darwin (push)",
			Status: "completed", Conclusion: "failure", Log: "darwin: undefined: bar",
		},
		factoryforgetest.Check{
			Kind: "commit_status", Name: "Checks / docs (push)",
			Status: "completed", Conclusion: "failure", Log: "docs built fine",
		},
	)

	ci, err := observeCI(t, fake, "head-1")
	if err != nil {
		t.Fatalf("observe CI: %v", err)
	}
	if len(ci.Checks) != 3 {
		t.Fatalf("%d checks, want one per context", len(ci.Checks))
	}
	byName := map[string]bridge.FactoryCheck{}
	for _, c := range ci.Checks {
		byName[c.Key.Name] = c
	}
	app := byName["Checks / app (push)"].LogTail
	if !strings.Contains(app, "linux: undefined: foo") {
		t.Fatalf("the app context did not carry its own job's log: %q", app)
	}
	if strings.Contains(app, "darwin") {
		t.Fatalf("the app context carried another job's log: %q", app)
	}
	darwin := byName["Checks / app-darwin (push)"].LogTail
	if !strings.Contains(darwin, "darwin: undefined: bar") {
		t.Fatalf("the app-darwin context was answered by a job whose name is only part of it: %q", darwin)
	}
	if strings.Contains(darwin, "linux") {
		t.Fatalf("the app-darwin context carried the app job's log: %q", darwin)
	}
	docs := byName["Checks / docs (push)"].LogTail
	if strings.Contains(docs, "docs built fine") {
		t.Fatalf("a failed status carried the log of a job that succeeded: %q", docs)
	}
	if !strings.Contains(docs, "log was unavailable") {
		t.Fatalf("a failed status with no failed job behind it does not say so: %q", docs)
	}
}

// TestGiteaDraftIsATitlePrefix: setting a draft adds the work-in-progress
// prefix, clearing it removes any recognised one, and each is confirmed by
// reading the pull request back (design F3).
func TestGiteaDraftIsATitlePrefix(t *testing.T) {
	fake := newGiteaFake(t)
	number, _ := fake.Open("marshal/factory/item", "main", "head-1")
	forge, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	pr, err := forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the pull request: %v", err)
	}
	if pr.Draft {
		t.Fatal("a pull request the fake holds as ready reads as a draft")
	}
	if err := forge.SetFactoryDraft(context.Background(), fake.repo(), pr, true, bridge.Credential{Kind: "pat"}); err != nil {
		t.Fatalf("set the draft: %v", err)
	}
	if !fake.Draft(number) {
		t.Fatal("the forge reported a draft the fake does not hold")
	}
	if title := fake.prs[number].title; !strings.HasPrefix(title, "WIP: ") {
		t.Fatalf("the draft is written as the title prefix, and the title is %q", title)
	}
	back, err := forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil || !back.Draft {
		t.Fatalf("read the draft back: %+v, %v", back, err)
	}

	if err := forge.SetFactoryDraft(context.Background(), fake.repo(), back, false, bridge.Credential{Kind: "pat"}); err != nil {
		t.Fatalf("clear the draft: %v", err)
	}
	if fake.Draft(number) {
		t.Fatal("the forge reported ready a pull request the fake still holds as a draft")
	}
	if title := fake.prs[number].title; strings.HasPrefix(strings.ToUpper(title), "WIP") {
		t.Fatalf("clearing the draft left the prefix behind: %q", title)
	}
	ready, err := forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil || ready.Draft {
		t.Fatalf("read the cleared draft back: %+v, %v", ready, err)
	}
}

// TestGiteaDraftThatDoesNotTakeIsRefused: an instance whose prefixes are not the
// ones the forge wrote is a refusal that names the setting, never a silent
// success (design F3).
func TestGiteaDraftThatDoesNotTakeIsRefused(t *testing.T) {
	fake := newGiteaFake(t)
	number, _ := fake.Open("marshal/factory/item", "main", "head-1")
	// An instance whose work-in-progress prefixes are its own: writing WIP: is
	// not what makes a draft here.
	fake.wipPrefixes = []string{"Draft:"}
	forge, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	pr, err := forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the pull request: %v", err)
	}
	err = forge.SetFactoryDraft(context.Background(), fake.repo(), pr, true, bridge.Credential{Kind: "pat"})
	if err == nil {
		t.Fatal("a draft that did not take was reported as a success")
	}
	if !strings.Contains(err.Error(), "WORK_IN_PROGRESS_PREFIXES") {
		t.Fatalf("the refusal does not name the instance's prefix setting: %v", err)
	}
	if fake.Draft(number) {
		t.Fatal("the fake holds a draft the forge could not have set")
	}
}

// TestGiteaDraftCreateUsesTheTitlePrefix: the factory opens its pull request as
// a draft, and Gitea has no writable draft flag to ask for, so the creation
// carries the work-in-progress prefix and the forge reads it back as a draft
// (design F3, decision 3).
func TestGiteaDraftCreateUsesTheTitlePrefix(t *testing.T) {
	fake := newGiteaFake(t)
	forge, err := bridge.ForgeFor(fake.repo(), fake.srv.Client())
	if err != nil {
		t.Fatalf("build Gitea's forge: %v", err)
	}
	pr, err := forge.CreatePR(context.Background(), fake.repo(), bridge.PRRequest{
		Title: "Factory forges 2", Body: "seeded", Head: "marshal/factory/item", Base: "main", Draft: true,
	}, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("create the factory's draft pull request: %v", err)
	}
	if got := fake.Title(pr.Number); got != "WIP: Factory forges 2" {
		t.Fatalf("the draft was opened with title %q, want the work-in-progress prefix", got)
	}
	if !fake.Draft(pr.Number) {
		t.Fatal("the pull request the factory opened as a draft does not read as one")
	}
	factoryForge, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	read, err := factoryForge.GetFactoryPR(context.Background(), fake.repo(), pr.Number, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the draft back: %v", err)
	}
	if !read.Draft {
		t.Fatal("the factory reads its own draft pull request as ready")
	}
}

// TestGiteaFindsAPullRequestByBranches: the factory finds the pull request it
// made by the two branches it names, and by no other pair.
func TestGiteaFindsAPullRequestByBranches(t *testing.T) {
	fake := newGiteaFake(t)
	number, forgeID := fake.Open("marshal/factory/item", "main", "head-1")
	forge, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	pr, err := forge.FindFactoryPR(context.Background(), fake.repo(), "marshal/factory/item", "main", bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("find the pull request: %v", err)
	}
	if pr == nil {
		t.Fatal("the pull request the fake holds was not found by its branches")
	}
	if pr.Number != number || pr.ForgeID != forgeID {
		t.Fatalf("found #%d id %q, the fake holds #%d id %q", pr.Number, pr.ForgeID, number, forgeID)
	}
	none, err := forge.FindFactoryPR(context.Background(), fake.repo(), "marshal/factory/other", "main", bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("find an absent pull request: %v", err)
	}
	if none != nil {
		t.Fatalf("a branch pair with no pull request found #%d", none.Number)
	}
}

// TestGiteaUnconfirmedConflictIsUnknown: mergeable false alone is not a conflict.
// Without the factory's checkout confirming one, the answer is "unknown", which
// the factory waits on (design F4).
func TestGiteaUnconfirmedConflictIsUnknown(t *testing.T) {
	fake := newGiteaFake(t)
	number, _ := fake.Open("marshal/factory/item", "main", "head-1")
	fake.Mergeable(number, "conflicting")

	// A forge with no checkout to ask: a false cannot be called a conflict.
	plain, err := bridge.ForgeFor(fake.repo(), fake.srv.Client())
	if err != nil {
		t.Fatalf("build Gitea's forge: %v", err)
	}
	forge, err := bridge.FactoryForgeFor(plain)
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	pr, err := forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the pull request: %v", err)
	}
	if pr.Mergeable != "unknown" {
		t.Fatalf("an unconfirmed false was read as %q, want unknown", pr.Mergeable)
	}

	// A checkout that finds no conflict says the same.
	fake.Mergeable(number, "unknown")
	confirmed, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	pr, err = confirmed.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the pull request: %v", err)
	}
	if pr.Mergeable != "unknown" {
		t.Fatalf("a false a trial merge does not confirm was read as %q, want unknown", pr.Mergeable)
	}
}

// TestGiteaConfirmedConflictIsConflicting: a false the factory's own checkout
// confirms is "conflicting", and only then (design F4).
func TestGiteaConfirmedConflictIsConflicting(t *testing.T) {
	fake := newGiteaFake(t)
	number, _ := fake.Open("marshal/factory/item", "main", "head-1")
	fake.Mergeable(number, "conflicting")
	forge, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	pr, err := forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the pull request: %v", err)
	}
	if pr.Mergeable != "conflicting" {
		t.Fatalf("a confirmed conflict was read as %q, want conflicting", pr.Mergeable)
	}

	fake.Mergeable(number, "clean")
	pr, err = forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the pull request: %v", err)
	}
	if pr.Mergeable != "clean" {
		t.Fatalf("a pull request the fake says can merge was read as %q, want clean", pr.Mergeable)
	}
}

// TestGiteaMergeSendsTheHeadGuard: every merge names the head it expects, so a
// pull request somebody else pushed to is refused by the server too (design F5).
func TestGiteaMergeSendsTheHeadGuard(t *testing.T) {
	fake := newGiteaFake(t)
	number, forgeID := fake.Open("marshal/factory/item", "main", "head-1")
	forge, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	reviewed, err := forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the reviewed pull request: %v", err)
	}
	merger, err := bridge.FactoryPRMergerFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge cannot merge: %v", err)
	}
	if err := merger.MergeFactoryPR(context.Background(), fake.repo(), bridge.FactoryPRMergeRequest{
		Number: number, ForgeID: forgeID,
		HeadSHA: reviewed.HeadSHA, BaseRef: reviewed.BaseRef, Strategy: "squash",
	}, bridge.Credential{Kind: "pat"}); err != nil {
		t.Fatalf("merge: %v", err)
	}
	if !fake.Merged(number) {
		t.Fatal("the forge reported a merge the fake does not hold")
	}
	if got, _ := fake.lastMerge["head_commit_id"].(string); got != reviewed.HeadSHA {
		t.Fatalf("the merge named head %q, want the reviewed head %q", got, reviewed.HeadSHA)
	}
	if got, _ := fake.lastMerge["do"].(string); got != "squash" {
		t.Fatalf("the merge asked Gitea for %q, want squash", got)
	}
}

// TestGiteaMovedHeadMergeIsRejected: a pull request somebody else pushed to is
// refused, and nothing is merged.
func TestGiteaMovedHeadMergeIsRejected(t *testing.T) {
	fake := newGiteaFake(t)
	number, forgeID := fake.Open("marshal/factory/item", "main", "head-1")
	forge, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	reviewed, err := forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the reviewed pull request: %v", err)
	}
	fake.Move(number, "head-2")

	merger, err := bridge.FactoryPRMergerFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge cannot merge: %v", err)
	}
	err = merger.MergeFactoryPR(context.Background(), fake.repo(), bridge.FactoryPRMergeRequest{
		Number: number, ForgeID: forgeID,
		HeadSHA: reviewed.HeadSHA, BaseRef: reviewed.BaseRef, Strategy: "squash",
	}, bridge.Credential{Kind: "pat"})
	if !errors.Is(err, bridge.ErrFactoryMergeRejected) {
		t.Fatalf("a merge at the reviewed head of a moved pull request = %v, want %v", err, bridge.ErrFactoryMergeRejected)
	}
	if fake.Merged(number) {
		t.Fatal("the fake merged a pull request the review no longer described")
	}
}

// TestGiteaTimeoutMergeIsReconciled: a merge whose answer is lost is settled by
// reading the pull request, never by the answer itself (design F5).
func TestGiteaTimeoutMergeIsReconciled(t *testing.T) {
	for _, applied := range []bool{false, true} {
		applied := applied
		name := map[bool]string{false: "not applied", true: "applied"}[applied]
		t.Run(name, func(t *testing.T) {
			fake := newGiteaFake(t)
			number, forgeID := fake.Open("marshal/factory/item", "main", "head-1")
			forge, err := bridge.FactoryForgeFor(fake.forge(t))
			if err != nil {
				t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
			}
			reviewed, err := forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
			if err != nil {
				t.Fatalf("read the reviewed pull request: %v", err)
			}
			fake.Merge(number, applied, true)

			merger, err := bridge.FactoryPRMergerFor(fake.forge(t))
			if err != nil {
				t.Fatalf("Gitea's forge cannot merge: %v", err)
			}
			err = merger.MergeFactoryPR(context.Background(), fake.repo(), bridge.FactoryPRMergeRequest{
				Number: number, ForgeID: forgeID,
				HeadSHA: reviewed.HeadSHA, BaseRef: reviewed.BaseRef, Strategy: "squash",
			}, bridge.Credential{Kind: "pat"})
			switch {
			case fake.Merged(number):
				if err != nil {
					t.Fatalf("a merge the fake applied was reported as %v", err)
				}
			default:
				if !errors.Is(err, bridge.ErrFactoryMergeUncertain) {
					t.Fatalf("a merge whose outcome is unknown = %v, want %v", err, bridge.ErrFactoryMergeUncertain)
				}
			}
		})
	}
}

// TestGiteaSatisfiesTheFactoryForgeSuite runs the one behaviour suite every
// factory forge must satisfy over Gitea's own forge and the recorded fake
// behind it.
//
// The suite is shared (web/bridge/factoryforgetest): GitHub is held to these same
// statements (factory_forge_suite_test.go), and a behaviour Gitea cannot show is
// a finding about Gitea, not a suite of its own. The one thing the fake declares
// is its check kinds — Gitea has no check runs, so the CI behaviours are
// exercised with commit statuses (CheckKinds).
func TestGiteaSatisfiesTheFactoryForgeSuite(t *testing.T) {
	fake := newGiteaFake(t)
	factoryforgetest.Run(t, factoryforgetest.Suite{
		Forge:  fake.forge(t),
		Repo:   fake.repo(),
		Cred:   bridge.Credential{Kind: "pat"},
		Server: fake,
	})
}

// TestGiteaReportsReRunNotOffered: the Gitea family's API has no failed-job
// re-run, so the adapter says so in its capability report and refuses a re-run
// rather than pretending it happened (design D6).
func TestGiteaReportsReRunNotOffered(t *testing.T) {
	fake := newGiteaFake(t)
	forge := fake.forge(t)
	reporter, ok := forge.(bridge.FactoryForgeCapabilities)
	if !ok {
		t.Fatal("the Gitea forge has no capability report")
	}
	report, err := reporter.FactoryCapabilities(context.Background(), fake.repo(), bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("read the capability report: %v", err)
	}
	found := false
	for _, c := range report {
		if c.Operation != bridge.FactoryOperationReRunCheck {
			continue
		}
		found = true
		if c.Supported || c.Reason == "" {
			t.Fatalf("a Gitea forge reports re-run check as %+v, want unsupported with a reason", c)
		}
	}
	if !found {
		t.Fatal("the capability report does not name the re-run operation")
	}
	if _, err := bridge.FactoryCheckRerunnerFor(forge); !errors.Is(err, bridge.ErrFactoryCheckReRunUnsupported) {
		t.Fatalf("a Gitea forge without re-runs answered %v, want %v", err, bridge.ErrFactoryCheckReRunUnsupported)
	}
}

// TestGiteaReadsCheckOnAnotherCommit: the Gitea family reads one commit status's
// conclusion on a commit that is not the item's head, taking the newest report
// and reporting a check it never saw as absent (design D6).
func TestGiteaReadsCheckOnAnotherCommit(t *testing.T) {
	fake := newGiteaFake(t)
	fake.Open("marshal/factory/item", "main", "target-head")
	fake.Checks("target-head", factoryforgetest.Check{
		Kind: "commit_status", Name: "Build / test (push)",
		Status: "completed", Conclusion: "failure", Log: "boom",
	})
	reader, err := bridge.FactoryCheckReaderFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea reads a check: %v", err)
	}
	key := bridge.FactoryCheckKey{Kind: "commit_status", Name: "Build / test (push)"}
	got, found, err := reader.ReadFactoryCheck(context.Background(), fake.repo(), "target-head", key, bridge.Credential{Kind: "pat"})
	if err != nil || !found || got != "failure" {
		t.Fatalf("failed status on target = %q found=%v err=%v, want failure", got, found, err)
	}
	fake.Checks("target-head", factoryforgetest.Check{
		Kind: "commit_status", Name: "Build / test (push)",
		Status: "completed", Conclusion: "success",
	})
	got, found, err = reader.ReadFactoryCheck(context.Background(), fake.repo(), "target-head", key, bridge.Credential{Kind: "pat"})
	if err != nil || !found || got != "success" {
		t.Fatalf("newest status on target = %q found=%v err=%v, want success", got, found, err)
	}
	if _, found, err := reader.ReadFactoryCheck(context.Background(), fake.repo(), "target-head", bridge.FactoryCheckKey{Kind: "commit_status", Name: "never"}, bridge.Credential{Kind: "pat"}); err != nil || found {
		t.Fatalf("an absent status read as found=%v err=%v, want absent", found, err)
	}
}

// TestGiteaBranchDeleteSettlesARefusedDeleteByReadingTheBranch: Forgejo 13
// answers the delete of a branch it no longer holds with a 500 whose message
// says the object does not exist, where Gitea answers 404. A live run of the
// behaviour suite found it (design F8): the suite's delete behaviour says a
// branch the server no longer holds is the wanted state, not a failure.
//
// So a refused delete is settled by reading the branch back. Absent is done;
// still there is the instance's error, returned as it came.
func TestGiteaBranchDeleteSettlesARefusedDeleteByReadingTheBranch(t *testing.T) {
	const branch = "marshal/factory/item"
	for _, tc := range []struct {
		name    string
		absent  bool
		wantErr bool
	}{
		{"the branch was already gone", true, false},
		{"the branch survived the refused delete", false, true},
	} {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.Method {
				case http.MethodDelete:
					// Forgejo's answer to a branch it does not hold.
					w.WriteHeader(http.StatusInternalServerError)
					_, _ = w.Write([]byte(`{"message":"object does not exist [id: refs/heads/marshal/factory/item, rel_path: ]"}`))
				case http.MethodGet:
					if tc.absent {
						w.WriteHeader(http.StatusNotFound)
						_, _ = w.Write([]byte(`{"message":"not found"}`))
						return
					}
					writeFakeJSON(w, map[string]any{"name": branch})
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(srv.Close)
			repo := bridge.Repo{
				ID:      "gitea-delete-" + tc.name,
				Forge:   "gitea",
				URL:     "https://code.example.com/" + fakeRepoName,
				APIBase: srv.URL + "/api/v1",
			}
			forge, err := bridge.ForgeFor(repo, srv.Client())
			if err != nil {
				t.Fatalf("build the forge: %v", err)
			}
			deleter, err := bridge.FactoryBranchDeleterFor(forge)
			if err != nil {
				t.Fatalf("the forge does not delete branches: %v", err)
			}
			err = deleter.DeleteFactoryBranch(context.Background(), repo, branch, bridge.Credential{Kind: "pat"})
			switch {
			case tc.wantErr && err == nil:
				t.Fatal("a delete the instance refused, with the branch still there, was reported as done")
			case !tc.wantErr && err != nil:
				t.Fatalf("a branch the instance no longer holds was reported as a failure: %v", err)
			}
		})
	}
}

// TestGiteaStatusWaitingForAPersonIsPending: a failed commit status whose words
// say a person has to decide is kept as pending, carries its words, its link
// and when it was created, and looks for no job log.
func TestGiteaStatusWaitingForAPersonIsPending(t *testing.T) {
	fake := newGiteaFake(t)
	fake.Open("marshal/factory/item", "main", "head-1")
	const checkName = "Argos / approval (pull_request)"
	const words = "328 added — waiting for your decision"
	fake.Checks("head-1", factoryforgetest.Check{
		Kind: "commit_status", Name: checkName,
		Status: "completed", Conclusion: "failure",
		URL: "https://argos.example.com/approval/1", Log: "boom",
	})
	fake.describe("head-1", checkName, words)

	ci, err := observeCI(t, fake, "head-1")
	if err != nil {
		t.Fatalf("observe CI: %v", err)
	}
	if !ci.Complete || len(ci.Checks) != 1 {
		t.Fatalf("ci=%+v", ci)
	}
	c := ci.Checks[0]
	if c.Status != "pending" || c.Conclusion != "" {
		t.Fatalf("status=%q conclusion=%q, want pending with no conclusion", c.Status, c.Conclusion)
	}
	if c.Awaits != words {
		t.Fatalf("awaits=%q, want %q", c.Awaits, words)
	}
	if c.URL != "https://argos.example.com/approval/1" {
		t.Fatalf("url=%q", c.URL)
	}
	if c.StartedAt == nil || c.StartedAt.IsZero() {
		t.Fatalf("startedAt=%v, want the status's creation time", c.StartedAt)
	}
	if c.LogTail != "" {
		t.Fatalf("logTail=%q, want none: a waiting status looks for no job log", c.LogTail)
	}
}

// TestGiteaTargetStatusWaitingForAPersonIsNotAFailure: on the target branch too,
// a status that waits for a person is not read as a shared failure.
func TestGiteaTargetStatusWaitingForAPersonIsNotAFailure(t *testing.T) {
	fake := newGiteaFake(t)
	fake.Open("marshal/factory/item", "main", "target-head")
	const checkName = "Argos / approval (pull_request)"
	fake.Checks("target-head", factoryforgetest.Check{
		Kind: "commit_status", Name: checkName,
		Status: "completed", Conclusion: "failure", Log: "boom",
	})
	fake.describe("target-head", checkName, "328 added — waiting for your decision")
	reader, err := bridge.FactoryCheckReaderFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea reads a check: %v", err)
	}
	got, found, err := reader.ReadFactoryCheck(context.Background(), fake.repo(), "target-head", bridge.FactoryCheckKey{Kind: "commit_status", Name: checkName}, bridge.Credential{Kind: "pat"})
	if err != nil || !found || got != "" {
		t.Fatalf("waiting status on target = %q found=%v err=%v, want empty conclusion and found", got, found, err)
	}
}

// TestGiteaBranchPRsReadsPastAShortPage: an instance whose MAX_RESPONSE_ITEMS is
// smaller than the 50 the forge asks for serves a short first page that is not
// the last one; the list read must keep paging to the count Gitea reports.
func TestGiteaBranchPRsReadsPastAShortPage(t *testing.T) {
	fake := newGiteaFake(t)
	fake.mu.Lock()
	fake.maxPageItems = 1
	fake.mu.Unlock()
	first, _ := fake.Open("feat/two", "main", "sha-one")
	second, _ := fake.Open("feat/two", "main", "sha-two")
	fake.Open("other", "main", "sha-three")
	fake.Open("other", "main", "sha-four")
	lister, ok := fake.forge(t).(bridge.BranchPRForge)
	if !ok {
		t.Fatal("Gitea's forge cannot list a branch's pull requests")
	}
	prs, err := lister.BranchPRs(context.Background(), fake.repo(), "feat/two", bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("list a branch's pull requests across short pages: %v", err)
	}
	if len(prs) != 2 {
		t.Fatalf("pulls from feat/two = %+v, want 2", prs)
	}
	numbers := map[int]bool{}
	for _, pr := range prs {
		numbers[pr.Number] = true
	}
	if !numbers[first] || !numbers[second] {
		t.Fatalf("pulls from feat/two = %+v, want numbers %d and %d", prs, first, second)
	}
}

func TestGiteaFactoryPRCarriesItsSize(t *testing.T) {
	fake := newGiteaFake(t)
	number, _ := fake.Open("marshal/factory/item", "main", "head-1")
	fake.mu.Lock()
	fake.prs[number].additions = 12
	fake.prs[number].deletions = 3
	fake.mu.Unlock()
	forge, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Gitea's forge has no factory lifecycle: %v", err)
	}
	pr, err := forge.GetFactoryPR(context.Background(), fake.repo(), number, bridge.Credential{Kind: "pat"})
	if err != nil {
		t.Fatalf("GetFactoryPR: %v", err)
	}
	if pr.Additions != 12 || pr.Deletions != 3 {
		t.Fatalf("size = +%d -%d, want +12 -3", pr.Additions, pr.Deletions)
	}
}
