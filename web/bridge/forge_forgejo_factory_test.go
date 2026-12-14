package bridge_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"marshal/web/bridge"
	"marshal/web/bridge/factoryforgetest"
)

// This file is Forgejo's half of the factory forge work: a recorded Forgejo
// fake behind the real forge, the behaviours decision 4 names, and the shared
// behaviour suite run against it in three configurations of its Actions API.
//
// Forgejo keeps the Gitea family's /api/v1 shape for pull requests, statuses,
// branches and merges, so the fake reuses the Gitea fake for all of them. What
// it does not share is Actions — the run listing names the head commit_sha
// rather than head_sha, a run's jobs come back as a bare array rather than a
// counted wrapper, and a job reports status rather than conclusion — so those
// three endpoints are served here, in Forgejo's own recorded shapes. The
// description at /swagger.v1.json is the real published one, reduced per
// configuration.

// forgejoFakeServer is a recorded Forgejo instance behind the real forge.
type forgejoFakeServer struct {
	*giteaFakeServer
	// actions is which of the three Actions reads this instance serves:
	// "full" (runs, jobs and logs), "partial" (runs and jobs, no logs), or
	// "none". It is what the description and the endpoints agree on, so the
	// probe and the readers see the same instance.
	actions     string
	description []byte
}

// Forgejo's Actions modes. They are the three shapes decision 4 names.
const (
	forgejoActionsFull    = "full"
	forgejoActionsPartial = "partial"
	forgejoActionsNone    = "none"
)

// newForgejoFake builds a recorded Forgejo instance with the given Actions
// configuration. The Gitea fake it embeds supplies the pull request, status,
// branch and merge shapes; the server it started is replaced by one that
// answers Forgejo's divergent endpoints too.
func newForgejoFake(t *testing.T, actions string) *forgejoFakeServer {
	t.Helper()
	g := newGiteaFake(t)
	// The embedded fake's own server answers Gitea's shapes; this one replaces
	// it, and the cleanup installs itself before the old server's runs.
	g.srv.Close()
	f := &forgejoFakeServer{
		giteaFakeServer: g,
		actions:         actions,
		description:     forgejoDescriptionJSON(t, actions),
	}
	g.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(g.srv.Close)
	return f
}

// forgejoDescriptionJSON answers the instance's published API description with
// the paths its configuration does not serve removed, so the probe decides from
// the description exactly what the endpoints behind it answer.
func forgejoDescriptionJSON(t *testing.T, actions string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "forgejo", "swagger.json"))
	if err != nil {
		t.Fatalf("read the recorded Forgejo description: %v", err)
	}
	var description struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(raw, &description); err != nil {
		t.Fatalf("decode the recorded Forgejo description: %v", err)
	}
	switch actions {
	case forgejoActionsFull:
	case forgejoActionsPartial:
		delete(description.Paths, "/repos/{owner}/{repo}/actions/jobs/{job_id}/logs")
	case forgejoActionsNone:
		delete(description.Paths, "/repos/{owner}/{repo}/actions/runs")
		delete(description.Paths, "/repos/{owner}/{repo}/actions/runs/{run_id}/jobs")
		delete(description.Paths, "/repos/{owner}/{repo}/actions/jobs/{job_id}/logs")
	default:
		t.Fatalf("unknown Forgejo actions configuration %q", actions)
	}
	out, err := json.Marshal(description)
	if err != nil {
		t.Fatalf("marshal the Forgejo description: %v", err)
	}
	return out
}

// repo is the repository the fake serves: a forgejo repository whose API base is
// the fake's own /api/v1, which is what Gitea and Forgejo both require.
func (f *forgejoFakeServer) repo() bridge.Repo {
	return bridge.Repo{
		ID:      "forgejo-repo",
		Forge:   "forgejo",
		URL:     "https://code.example.com/" + fakeRepoName,
		APIBase: f.srv.URL + "/api/v1",
	}
}

// forge builds the Forgejo forge the factory would use, with the conflict
// confirmation a Forgejo instance needs: its mergeable cannot say whether a
// false is a conflict, so the fake's recorded state answers the trial merge.
func (f *forgejoFakeServer) forge(t *testing.T) bridge.Forge {
	t.Helper()
	forge, err := bridge.ForgeFor(f.repo(), f.srv.Client())
	if err != nil {
		t.Fatalf("build Forgejo's forge: %v", err)
	}
	bridge.SetFactoryConflictConfirmation(forge, f.conflicts)
	return forge
}

// serve routes one fake Forgejo request. The site-level endpoints the probe
// reads are answered here, then Forgejo's Actions shapes, then everything the
// family shares goes to the Gitea fake.
func (f *forgejoFakeServer) serve(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/api/forgejo/v1/version":
		// The endpoint only Forgejo answers; Gitea has none here.
		writeFakeJSON(w, map[string]any{"version": "17.0.0+forgejo"})
		return
	case "/api/v1/version":
		writeFakeJSON(w, map[string]any{"version": "17.0.0"})
		return
	case "/swagger.v1.json":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(f.description)
		return
	}
	if f.serveActions(w, r) {
		return
	}
	f.giteaFakeServer.serve(w, r)
}

// serveActions answers Forgejo's three Actions reads in Forgejo's shapes, and
// reports whether the request was one of them.
func (f *forgejoFakeServer) serveActions(w http.ResponseWriter, r *http.Request) bool {
	root := "/api/v1/repos/" + fakeRepoName + "/actions/"
	path := r.URL.EscapedPath()
	if !strings.HasPrefix(path, root) {
		return false
	}
	segs := strings.Split(strings.TrimPrefix(path, root), "/")
	for i, seg := range segs {
		if v, err := url.PathUnescape(seg); err == nil {
			segs[i] = v
		}
	}
	if f.actions == forgejoActionsNone {
		// An instance whose Actions API is off answers 404 everywhere, which is
		// what the description it serves says too.
		http.NotFound(w, r)
		return true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case len(segs) == 1 && segs[0] == "runs":
		runs := f.runs[r.URL.Query().Get("head_sha")]
		rows := make([]map[string]any, 0, len(runs))
		for _, run := range runs {
			// Forgejo names the head commit_sha, and carries one status rather
			// than a status and a conclusion.
			rows = append(rows, map[string]any{
				"id":         run.id,
				"commit_sha": run.headSHA,
				"status":     run.conclusion,
				"html_url":   forgejoRunURL(run.id),
			})
		}
		writeFakeJSON(w, map[string]any{"total_count": len(rows), "workflow_runs": rows})
	case len(segs) == 3 && segs[0] == "runs" && segs[2] == "jobs":
		runID, err := strconv.ParseInt(segs[1], 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return true
		}
		rows := make([]map[string]any, 0, len(f.jobs[runID]))
		for _, job := range f.jobs[runID] {
			rows = append(rows, map[string]any{
				"id":       job.id,
				"run_id":   job.runID,
				"name":     job.name,
				"status":   job.conclusion,
				"html_url": job.url,
			})
		}
		// A bare array, not Gitea's counted wrapper.
		writeFakeJSON(w, rows)
	case len(segs) == 3 && segs[0] == "jobs" && segs[2] == "logs":
		if f.actions != forgejoActionsFull {
			http.NotFound(w, r)
			return true
		}
		jobID, err := strconv.ParseInt(segs[1], 10, 64)
		if err != nil {
			http.NotFound(w, r)
			return true
		}
		text, ok := f.logs[jobID]
		if !ok {
			http.NotFound(w, r)
			return true
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte(text))
	default:
		http.NotFound(w, r)
	}
	return true
}

// forgejoRunURL is where a person reads one run on the fake.
func forgejoRunURL(id int64) string {
	return "https://code.example.com/" + fakeRepoName + "/actions/runs/" + strconv.FormatInt(id, 10)
}

// observeForgejoCI runs the forge's observation of one head on the fake.
func observeForgejoCI(t *testing.T, fake *forgejoFakeServer, sha string) (bridge.FactoryCI, error) {
	t.Helper()
	forge, err := bridge.FactoryForgeFor(fake.forge(t))
	if err != nil {
		t.Fatalf("Forgejo's forge has no factory lifecycle: %v", err)
	}
	return forge.ObserveFactoryCI(context.Background(), fake.repo(), sha, bridge.Credential{Kind: "pat"})
}

// TestForgejoFailedStatusCarriesItsJobLog: where runs, jobs and logs are all
// present, a failed commit status carries the Actions job's log, read through
// Forgejo's own shapes (design F7, decision 4).
func TestForgejoFailedStatusCarriesItsJobLog(t *testing.T) {
	fake := newForgejoFake(t, forgejoActionsFull)
	fake.Open("marshal/factory/item", "main", "head-1")
	fake.Checks("head-1", factoryforgetest.Check{
		Kind: "commit_status", Name: "Build / test (push)",
		Status: "completed", Conclusion: "failure", Log: "compile error: undefined: foo",
		URL: "https://code.example.com/owner/repo/actions/runs/3/jobs/2",
	})

	ci, err := observeForgejoCI(t, fake, "head-1")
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

// TestForgejoWithoutJobLogsLinksTheJob: where the instance serves a run's jobs
// but no log for a job, the check uses what is there — the job's own page — and
// says plainly that the log itself is absent (decision 4).
func TestForgejoWithoutJobLogsLinksTheJob(t *testing.T) {
	fake := newForgejoFake(t, forgejoActionsPartial)
	fake.Open("marshal/factory/item", "main", "head-1")
	fake.Checks("head-1", factoryforgetest.Check{
		Kind: "commit_status", Name: "Build / test (push)",
		Status: "completed", Conclusion: "failure", Log: "compile error: undefined: foo",
		URL: "https://code.example.com/owner/repo/actions/runs/3/jobs/2",
	})

	ci, err := observeForgejoCI(t, fake, "head-1")
	if err != nil {
		t.Fatalf("a missing job log must not fail the observation: %v", err)
	}
	if len(ci.Checks) != 1 {
		t.Fatalf("%d checks, want one", len(ci.Checks))
	}
	got := ci.Checks[0]
	if got.LogTail == "" {
		t.Fatal("a failed status with no log carried nothing at all")
	}
	if !strings.Contains(got.LogTail, "not its log") {
		// The partial path's own words, not the generic "log was unavailable"
		// that both a missing job and a missing log endpoint share.
		t.Fatalf("a status whose log is not served does not say so: %q", got.LogTail)
	}
	if got.URL != "https://code.example.com/owner/repo/actions/runs/3/jobs/2" {
		t.Fatalf("the check did not carry the job's page: %q", got.URL)
	}
}

// TestForgejoWithoutActionsSaysTheLogIsUnavailable: where the instance serves no
// Actions at all, a failed status behaves as it does on a Gitea without Actions:
// the description and the link, and the log said to be unavailable (decision 4).
func TestForgejoWithoutActionsSaysTheLogIsUnavailable(t *testing.T) {
	fake := newForgejoFake(t, forgejoActionsNone)
	fake.Open("marshal/factory/item", "main", "head-1")
	fake.Checks("head-1", factoryforgetest.Check{
		Kind: "commit_status", Name: "Build / test (push)",
		Status: "completed", Conclusion: "failure",
		URL: "https://code.example.com/owner/repo/actions/runs/3/jobs/2",
	})

	ci, err := observeForgejoCI(t, fake, "head-1")
	if err != nil {
		t.Fatalf("an instance with no Actions must not fail the observation: %v", err)
	}
	if len(ci.Checks) != 1 {
		t.Fatalf("%d checks, want one", len(ci.Checks))
	}
	got := ci.Checks[0]
	if !strings.Contains(got.LogTail, "log was unavailable") {
		t.Fatalf("a status with no Actions behind it does not say so: %q", got.LogTail)
	}
	if got.URL != "https://code.example.com/owner/repo/actions/runs/3/jobs/2" {
		t.Fatalf("a status with no log did not carry its link: %q", got.URL)
	}
}
