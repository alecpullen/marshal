package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The snapshot tests drive the real routes, the real capture and real git — but
// everything they touch is a t.TempDir(): no adapter process, no network, no
// user file. A capture that must see a concurrent edit, or be cancelled
// mid-write, is steered through the service's injected seams instead of a
// sleep.
//
// An agent's capture is taken from a real `git worktree` of its project, so the
// base commit, its contents and the repository's ignore rules are git's own
// answers rather than a fake this test invented.

func snapshotWriteFile(t *testing.T, dir, rel, content string, mode os.FileMode) {
	t.Helper()
	abs := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(abs), 0o700); err != nil {
		t.Fatalf("create directory for %s: %v", rel, err)
	}
	if err := os.WriteFile(abs, []byte(content), mode); err != nil {
		t.Fatalf("write %s: %v", rel, err)
	}
	if err := os.Chmod(abs, mode); err != nil {
		t.Fatalf("chmod %s: %v", rel, err)
	}
}

func snapshotGitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func decodeSnapshotReply(t *testing.T, w *httptest.ResponseRecorder) PlannerSnapshotReply {
	t.Helper()
	if w.Code != http.StatusCreated {
		t.Fatalf("capture snapshot: status %d, body %s", w.Code, w.Body.String())
	}
	var reply PlannerSnapshotReply
	if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil {
		t.Fatalf("decode snapshot reply: %v (body %s)", err, w.Body.String())
	}
	return reply
}

// snapshotBlobs lists the content-addressed store, so a test can prove that a
// refused path wrote nothing.
func snapshotBlobs(t *testing.T, stateDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(stateDir, plannerDirName, plannerBlobDirName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatalf("read blob directory: %v", err)
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		out = append(out, entry.Name())
	}
	sort.Strings(out)
	return out
}

// snapshotRecords lists the durable snapshot records.
func snapshotRecords(t *testing.T, stateDir string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(stateDir, plannerDirName, plannerSnapshotDirName))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		t.Fatalf("read snapshot directory: %v", err)
	}
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		out = append(out, entry.Name())
	}
	return out
}

func snapshotMode(t *testing.T, path string) os.FileMode {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return info.Mode().Perm()
}

func snapshotFilesByPath(reply PlannerSnapshotReply) map[string]PlannerSnapshotFile {
	out := make(map[string]PlannerSnapshotFile, len(reply.Files))
	for _, file := range reply.Files {
		out[file.Path] = file
	}
	return out
}

func snapshotArtifactOfKind(t *testing.T, reply PlannerSnapshotReply, kind string) PlannerSnapshotArtifact {
	t.Helper()
	for _, artifact := range reply.Artifacts {
		if artifact.Kind == kind {
			return artifact
		}
	}
	t.Fatalf("snapshot has no %q artifact: %v", kind, reply.Artifacts)
	return PlannerSnapshotArtifact{}
}

// planCaptureEnv is one bridge state directory, one project that is a real git
// repository, and one planning agent whose worktree is a real `git worktree` of
// it. It is the shape a planning thread has: an agent record in the bridge's
// workspace, a worktree under the project's worktrees, and the commit that
// worktree started from.
type planCaptureEnv struct {
	t        *testing.T
	fleet    *Fleet
	stateDir string
	project  string // the project root: a real git repository
	repo     Repo   // the repository registered for the project
	dir      string // the agent's worktree
	base     string // the commit the worktree started from
	agent    Agent
	mux      *http.ServeMux
	svc      *PlanSnapshots
}

func newPlanCaptureEnv(t *testing.T) *planCaptureEnv {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	project := filepath.Join(root, "project")
	if err := os.MkdirAll(project, 0o700); err != nil {
		t.Fatalf("create project: %v", err)
	}
	mustGit(t, project, "init", "--initial-branch=main")
	mustGit(t, project, "config", "user.email", "test@example.com")
	mustGit(t, project, "config", "user.name", "Test")
	snapshotWriteFile(t, project, "a.txt", "one\ntwo\n", 0o644)
	snapshotWriteFile(t, project, "sub/b.txt", "bee\n", 0o644)
	snapshotWriteFile(t, project, ".gitignore", "*.log\nbuild/\n", 0o644)
	mustGit(t, project, "add", "-A")
	mustGit(t, project, "commit", "-m", "base")
	base := snapshotGitOut(t, project, "rev-parse", "HEAD")

	// The thread's worktree: where every capture reads from, and where an agent
	// commits without moving the base a capture is held to.
	dir := filepath.Join(project, planWorktreesDir, "wt-1")
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		t.Fatalf("create worktrees directory: %v", err)
	}
	mustGit(t, project, "worktree", "add", "-b", "agent/wt-1", dir, base)

	ws := NewWorkspace(filepath.Join(root, "workspace.json"))
	if _, err := ws.Load(); err != nil {
		t.Fatalf("load workspace: %v", err)
	}
	if err := ws.AddProject(project); err != nil {
		t.Fatalf("register project: %v", err)
	}
	// The repository registered for the project: a handoff names it, and it is
	// whose remote a handoff with files compares the target branch's head
	// against. Its URL is the project's own path, so every ls-remote is a local
	// git call and never a network request.
	repo := Repo{ID: "repo-1", URL: project, Branch: "main", OwnerID: DefaultOwnerID}
	if err := ws.PutRepo(repo); err != nil {
		t.Fatalf("register repository: %v", err)
	}
	if err := ws.PutProjectSettings(project, ProjectSettings{Intake: ProjectIntake{RepoID: repo.ID}}); err != nil {
		t.Fatalf("name the project's repository: %v", err)
	}
	fleet := NewFleet(ws, "unused", nil, stateDir, Limits{}, "")
	t.Cleanup(fleet.Close)

	agent := Agent{
		ID: "a-plan", Name: "plan", Project: project, Mode: "ask",
		Planning: true, Isolated: true, Root: dir, BaseSHA: base,
		OwnerID: DefaultOwnerID, Origin: OriginUI,
	}
	if err := ws.PutAgent(agent); err != nil {
		t.Fatalf("record agent: %v", err)
	}

	svc := newPlanSnapshots(fleet, stateDir)
	mux := http.NewServeMux()
	svc.routes(mux)
	return &planCaptureEnv{t: t, fleet: fleet, stateDir: stateDir, project: project, repo: repo,
		dir: dir, base: base, agent: agent, mux: mux, svc: svc}
}

// plans is the capture service this environment's routes drive.
func (e *planCaptureEnv) plans() *PlanSnapshots { return e.svc }

func (e *planCaptureEnv) do(method, path, body string) *httptest.ResponseRecorder {
	e.t.Helper()
	var r *http.Request
	if body == "" {
		r = httptest.NewRequest(method, path, nil)
	} else {
		r = httptest.NewRequest(method, path, strings.NewReader(body))
	}
	w := httptest.NewRecorder()
	e.mux.ServeHTTP(w, r)
	return w
}

func (e *planCaptureEnv) capture(agentID string, req PlannerSnapshotRequest) *httptest.ResponseRecorder {
	e.t.Helper()
	raw, err := json.Marshal(req)
	if err != nil {
		e.t.Fatalf("encode snapshot body: %v", err)
	}
	return e.do(http.MethodPost, "/api/agents/"+agentID+"/plan/snapshots", string(raw))
}

func (e *planCaptureEnv) mustCapture(req PlannerSnapshotRequest) PlannerSnapshotReply {
	e.t.Helper()
	return decodeSnapshotReply(e.t, e.capture(e.agent.ID, req))
}

func (e *planCaptureEnv) getSnapshot(agentID, snapshotID string) *httptest.ResponseRecorder {
	e.t.Helper()
	return e.do(http.MethodGet, "/api/agents/"+agentID+"/plan/snapshots/"+snapshotID, "")
}

// addAgent records another agent on the same project, so a test can prove a
// snapshot answers only the thread that took it.
func (e *planCaptureEnv) addAgent(t *testing.T, id string, planning bool) Agent {
	t.Helper()
	a := e.agent
	a.ID, a.Name, a.Planning = id, id, planning
	if err := e.fleet.ws.PutAgent(a); err != nil {
		t.Fatalf("record agent %s: %v", id, err)
	}
	return a
}

// withJournal binds a factory the handoff drafts through, over the real
// journal, so a replay is the store's own and a refused handoff leaves nothing
// behind.
func (e *planCaptureEnv) withJournal() *recordingFactory {
	e.t.Helper()
	store, err := OpenFactoryStore(e.t.TempDir())
	if err != nil {
		e.t.Fatalf("open factory store: %v", err)
	}
	e.t.Cleanup(func() { _ = store.Close() })
	factory := &recordingFactory{store: store}
	e.svc.factorySource = func() FactoryAPI { return factory }
	return factory
}

// handoff posts one frozen snapshot to the factory.
func (e *planCaptureEnv) handoff(agentID, snapshotID string, body any) *httptest.ResponseRecorder {
	e.t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		e.t.Fatalf("encode handoff body: %v", err)
	}
	return e.do(http.MethodPost, "/api/agents/"+agentID+"/plan/snapshots/"+snapshotID+"/handoff", string(raw))
}

// planHandoffBody is a normal factory create request for this environment's
// project and the repository registered for it.
func planHandoffBody(env *planCaptureEnv, requestID string) map[string]any {
	return map[string]any{
		"requestId": requestID,
		"title":     "Add the thing",
		"config": map[string]any{
			"repoId":                   env.repo.ID,
			"projectRoot":              env.project,
			"targetBranch":             "main",
			"native":                   true,
			"noRequiredCiAcknowledged": true,
		},
	}
}

// moveTargetBranch commits to the project's own branch, which moves the head a
// handoff with files is compared against, and answers the new head.
func moveTargetBranch(t *testing.T, env *planCaptureEnv) string {
	t.Helper()
	snapshotWriteFile(t, env.project, "merged.txt", "merged\n", 0o644)
	mustGit(t, env.project, "add", "-A")
	mustGit(t, env.project, "commit", "-m", "a later merge")
	moved := snapshotGitOut(t, env.project, "rev-parse", "HEAD")
	if moved == env.base {
		t.Fatal("the target branch did not move")
	}
	return moved
}

// TestAPlanCaptureSelectsOnlyTheChosenFiles: a capture freezes exactly the
// selected files against the worktree's base and the approved text, and
// reports nothing a caller did not send.
func TestAPlanCaptureSelectsOnlyTheChosenFiles(t *testing.T) {
	env := newPlanCaptureEnv(t)

	// The worktree moves after the base commit: one tracked file edited, one
	// untracked file added, one tracked file left alone and unselected.
	snapshotWriteFile(t, env.dir, "a.txt", "one\nTWO\n", 0o644)
	snapshotWriteFile(t, env.dir, "new.txt", "fresh\n", 0o644)

	w := env.capture(env.agent.ID, PlannerSnapshotRequest{
		Plan:  "the plan",
		Spec:  "the spec",
		Paths: []string{"a.txt", "new.txt"},
	})
	reply := decodeSnapshotReply(t, w)

	if !validPlannerID(reply.ID) {
		t.Fatalf("snapshot id %q is not bridge-minted", reply.ID)
	}
	if reply.BaseCommit != env.base {
		t.Errorf("base commit = %q, want the worktree's base %q", reply.BaseCommit, env.base)
	}
	if len(reply.Files) != 2 {
		t.Fatalf("captured %d files, want 2: %v", len(reply.Files), reply.Files)
	}
	files := snapshotFilesByPath(reply)

	modified, ok := files["a.txt"]
	if !ok {
		t.Fatalf("a.txt was not captured: %v", reply.Files)
	}
	if modified.Operation != plannerFileModify {
		t.Errorf("a.txt operation = %q, want %q", modified.Operation, plannerFileModify)
	}
	if modified.BaseSHA256 != plannerDigest([]byte("one\ntwo\n")) {
		t.Errorf("a.txt base hash does not name the base commit's bytes")
	}
	if modified.ContentSHA256 != plannerDigest([]byte("one\nTWO\n")) {
		t.Errorf("a.txt content hash does not name the captured bytes")
	}
	if modified.Executable {
		t.Errorf("a.txt is reported executable")
	}
	for _, want := range []string{"--- a/a.txt", "+++ b/a.txt", "@@ -1,2 +1,2 @@", " one", "-two", "+TWO"} {
		if !strings.Contains(modified.Diff, want) {
			t.Errorf("a.txt diff is missing %q:\n%s", want, modified.Diff)
		}
	}

	created, ok := files["new.txt"]
	if !ok {
		t.Fatalf("new.txt was not captured: %v", reply.Files)
	}
	if created.Operation != plannerFileCreate {
		t.Errorf("new.txt operation = %q, want %q", created.Operation, plannerFileCreate)
	}
	if created.BaseSHA256 != "" {
		t.Errorf("an untracked file has base hash %q, want none", created.BaseSHA256)
	}
	for _, want := range []string{"--- /dev/null", "+++ b/new.txt", "+fresh"} {
		if !strings.Contains(created.Diff, want) {
			t.Errorf("new.txt diff is missing %q:\n%s", want, created.Diff)
		}
	}
	if _, extra := files["sub/b.txt"]; extra {
		t.Errorf("an unselected file was captured: %v", reply.Files)
	}

	// The documents are frozen with their own hashes.
	if len(reply.Artifacts) != 2 {
		t.Fatalf("artifacts = %v, want plan and spec", reply.Artifacts)
	}
	plan := snapshotArtifactOfKind(t, reply, plannerArtifactPlan)
	if plan.Content != "the plan" || plan.SHA256 != plannerDigest([]byte("the plan")) {
		t.Errorf("plan artifact = %+v, want the supplied text and its hash", plan)
	}
	spec := snapshotArtifactOfKind(t, reply, plannerArtifactSpec)
	if spec.Content != "the spec" || spec.SHA256 != plannerDigest([]byte("the spec")) {
		t.Errorf("spec artifact = %+v, want the supplied text and its hash", spec)
	}

	// The snapshot hash covers the base commit and the ordered files, nothing
	// else: recomputing it is the check a reviewer performs.
	edit := EditSnapshot{BaseCommit: reply.BaseCommit}
	for _, file := range reply.Files {
		edit.Files = append(edit.Files, SelectedFile{
			Path:          file.Path,
			Operation:     file.Operation,
			BaseSHA256:    file.BaseSHA256,
			ContentSHA256: file.ContentSHA256,
			Executable:    file.Executable,
		})
	}
	wantDigest, err := plannerSnapshotDigest(edit)
	if err != nil {
		t.Fatalf("recompute snapshot digest: %v", err)
	}
	if reply.SHA256 != wantDigest {
		t.Errorf("snapshot hash = %q, want %q over the base commit and files", reply.SHA256, wantDigest)
	}

	// Bytes live in the bridge's own store, private, keyed by their hash.
	blobs := snapshotBlobs(t, env.stateDir)
	if len(blobs) != 2 {
		t.Fatalf("blob store holds %v, want the two captured files", blobs)
	}
	for _, digest := range blobs {
		path := filepath.Join(env.stateDir, plannerDirName, plannerBlobDirName, digest)
		if mode := snapshotMode(t, path); mode != plannerFileMode {
			t.Errorf("blob %s mode = %o, want %o", digest, mode, plannerFileMode)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read blob %s: %v", digest, err)
		}
		if plannerDigest(data) != digest {
			t.Errorf("blob %s does not hold its own bytes", digest)
		}
	}
	if mode := snapshotMode(t, filepath.Join(env.stateDir, plannerDirName, plannerBlobDirName)); mode != plannerDirMode {
		t.Errorf("blob directory mode = %o, want %o", mode, plannerDirMode)
	}
	records := snapshotRecords(t, env.stateDir)
	if len(records) != 1 || records[0] != reply.ID+".json" {
		t.Fatalf("snapshot records = %v, want just %s.json", records, reply.ID)
	}
	if mode := snapshotMode(t, filepath.Join(env.stateDir, plannerDirName, plannerSnapshotDirName, reply.ID+".json")); mode != plannerFileMode {
		t.Errorf("snapshot record mode = %o, want %o", mode, plannerFileMode)
	}

	// No host path is reported for review.
	body := w.Body.String()
	for _, hostPath := range []string{env.dir, env.project, env.stateDir} {
		if strings.Contains(body, hostPath) {
			t.Errorf("snapshot response leaks the host path %q: %s", hostPath, body)
		}
	}

	// The review is the same handoff, read back through the route.
	review := env.getSnapshot(env.agent.ID, reply.ID)
	if review.Code != http.StatusOK {
		t.Fatalf("GET snapshot status = %d, want 200 (body %s)", review.Code, review.Body.String())
	}
	var frozen PlannerSnapshotView
	if err := json.Unmarshal(review.Body.Bytes(), &frozen); err != nil {
		t.Fatalf("decode snapshot view: %v (body %s)", err, review.Body.String())
	}
	if frozen.SHA256 != reply.SHA256 || frozen.BaseCommit != reply.BaseCommit || len(frozen.Files) != 2 {
		t.Errorf("review = %+v, want the captured snapshot", frozen)
	}
	for _, file := range frozen.Files {
		if file.Diff == "" {
			t.Errorf("%s has no diff in the review", file.Path)
		}
	}
	for _, hostPath := range []string{env.dir, env.project, env.stateDir} {
		if strings.Contains(review.Body.String(), hostPath) {
			t.Errorf("snapshot review leaks the host path %q: %s", hostPath, review.Body.String())
		}
	}
}

// TestACaptureUsesTheWorktreesBase: the agent commits in its own worktree, and
// the capture's diff is still taken from the commit that worktree started from.
// Reading HEAD instead would call the agent's own work the base.
func TestACaptureUsesTheWorktreesBase(t *testing.T) {
	env := newPlanCaptureEnv(t)

	// The agent changes a file and commits it, which moves the worktree's HEAD.
	snapshotWriteFile(t, env.dir, "a.txt", "one\ncommitted\n", 0o644)
	mustGit(t, env.dir, "commit", "-am", "the agent's own work")
	if head := snapshotGitOut(t, env.dir, "rev-parse", "HEAD"); head == env.base {
		t.Fatalf("the worktree's HEAD did not move off the base: %q", head)
	}
	// And it changes the file again, uncommitted: what a capture sees now is a
	// mix of its committed and uncommitted work.
	snapshotWriteFile(t, env.dir, "a.txt", "one\ncommitted\nworking\n", 0o644)

	reply := env.mustCapture(PlannerSnapshotRequest{Plan: "the plan", Paths: []string{"a.txt"}})
	if reply.BaseCommit != env.base {
		t.Fatalf("base commit = %q, want the worktree's starting commit %q", reply.BaseCommit, env.base)
	}
	file, ok := snapshotFilesByPath(reply)["a.txt"]
	if !ok {
		t.Fatalf("a.txt was not captured: %v", reply.Files)
	}
	// The base side is the starting commit's bytes, not the agent's commit.
	if want := plannerDigest([]byte("one\ntwo\n")); file.BaseSHA256 != want {
		t.Fatalf("a.txt base hash = %q, want the starting commit's bytes %q", file.BaseSHA256, want)
	}
	if file.Operation != plannerFileModify {
		t.Fatalf("a.txt operation = %q, want %q", file.Operation, plannerFileModify)
	}
	for _, want := range []string{"-two", "+committed", "+working"} {
		if !strings.Contains(file.Diff, want) {
			t.Errorf("a.txt diff is missing %q:\n%s", want, file.Diff)
		}
	}
}

// TestAPlanCaptureUntrackedAndDelete: a delete is a tracked file removed from
// the worktree, an untracked file is a create, and a delete stores no content
// blob because the worktree no longer has one.
func TestAPlanCaptureUntrackedAndDelete(t *testing.T) {
	env := newPlanCaptureEnv(t)

	if err := os.Remove(filepath.Join(env.dir, "a.txt")); err != nil {
		t.Fatalf("remove tracked file: %v", err)
	}
	snapshotWriteFile(t, env.dir, "u.txt", "untracked\n", 0o640)

	reply := env.mustCapture(PlannerSnapshotRequest{Plan: "the plan", Paths: []string{"a.txt", "u.txt"}})
	files := snapshotFilesByPath(reply)

	deleted, ok := files["a.txt"]
	if !ok {
		t.Fatalf("a.txt was not captured: %v", reply.Files)
	}
	if deleted.Operation != plannerFileDelete {
		t.Errorf("a.txt operation = %q, want %q", deleted.Operation, plannerFileDelete)
	}
	if deleted.BaseSHA256 != plannerDigest([]byte("one\ntwo\n")) {
		t.Errorf("a.txt base hash does not name the base commit's bytes")
	}
	if deleted.ContentSHA256 != "" {
		t.Errorf("a deleted file reports content hash %q", deleted.ContentSHA256)
	}
	for _, want := range []string{"--- a/a.txt", "+++ /dev/null", "-one", "-two"} {
		if !strings.Contains(deleted.Diff, want) {
			t.Errorf("a.txt diff is missing %q:\n%s", want, deleted.Diff)
		}
	}

	added, ok := files["u.txt"]
	if !ok {
		t.Fatalf("u.txt was not captured: %v", reply.Files)
	}
	if added.Operation != plannerFileCreate {
		t.Errorf("u.txt operation = %q, want %q", added.Operation, plannerFileCreate)
	}
	if added.ContentSHA256 != plannerDigest([]byte("untracked\n")) {
		t.Errorf("u.txt content hash does not name the captured bytes")
	}
	if added.Executable {
		t.Errorf("a 0640 file is reported executable")
	}

	// Only the created file has bytes to store.
	blobs := snapshotBlobs(t, env.stateDir)
	if len(blobs) != 1 || blobs[0] != added.ContentSHA256 {
		t.Fatalf("blob store = %v, want just %s", blobs, added.ContentSHA256)
	}

	review := env.getSnapshot(env.agent.ID, reply.ID)
	if review.Code != http.StatusOK {
		t.Fatalf("GET snapshot status = %d, want 200 (body %s)", review.Code, review.Body.String())
	}
}

// TestAPlanCaptureRejectsUnsafePathsAndSymlinks: every path a handoff must not
// capture is refused with a reason, never silently dropped, and nothing is
// written for it.
func TestAPlanCaptureRejectsUnsafePathsAndSymlinks(t *testing.T) {
	env := newPlanCaptureEnv(t)

	snapshotWriteFile(t, env.dir, ".env", "SECRET=one\n", 0o600)
	snapshotWriteFile(t, env.dir, ".env.local", "SECRET=two\n", 0o600)
	snapshotWriteFile(t, env.dir, "key.pem", "pem\n", 0o600)
	snapshotWriteFile(t, env.dir, "id.key", "key\n", 0o600)
	snapshotWriteFile(t, env.dir, "ignored.log", "log\n", 0o600)
	snapshotWriteFile(t, env.dir, ".marshal/config.toml", "x\n", 0o600)
	if err := os.Symlink("a.txt", filepath.Join(env.dir, "link.txt")); err != nil {
		t.Fatalf("create symlink: %v", err)
	}
	snapshotWriteFile(t, env.dir, "a.txt", "one\nTWO\n", 0o644)

	w := env.capture(env.agent.ID, PlannerSnapshotRequest{
		Plan: "a plan",
		Paths: []string{
			"/etc/passwd", "../escape.txt", ".git/config", ".marshal/config.toml",
			".env", ".env.local", "key.pem", "id.key", "ignored.log",
			"link.txt", "sub", "missing.txt", "a.txt",
		},
	})
	reply := decodeSnapshotReply(t, w)
	if len(reply.Files) != 1 || reply.Files[0].Path != "a.txt" {
		t.Fatalf("captured %v, want just a.txt", reply.Files)
	}

	wanted := map[string]string{
		"/etc/passwd":          "absolute",
		"../escape.txt":        "escapes",
		".git/config":          ".git",
		".marshal/config.toml": ".marshal",
		".env":                 ".env",
		".env.local":           ".env",
		"key.pem":              ".pem",
		"id.key":               ".key",
		"ignored.log":          "ignored",
		"link.txt":             "symlink",
		"sub":                  "regular file",
		"missing.txt":          "not present",
	}
	if len(reply.Rejected) != len(wanted) {
		t.Fatalf("rejected %v, want one entry per refused path (%d)", reply.Rejected, len(wanted))
	}
	for _, rejection := range reply.Rejected {
		want, ok := wanted[rejection.Path]
		if !ok {
			t.Errorf("unexpected rejection of %q: %s", rejection.Path, rejection.Reason)
			continue
		}
		if !strings.Contains(rejection.Reason, want) {
			t.Errorf("rejection of %q = %q, want a reason mentioning %q", rejection.Path, rejection.Reason, want)
		}
	}

	// Nothing was stored for a refused path.
	if blobs := snapshotBlobs(t, env.stateDir); len(blobs) != 1 {
		t.Errorf("blob store = %v, want just the captured file", blobs)
	}
	if records := snapshotRecords(t, env.stateDir); len(records) != 1 {
		t.Errorf("snapshot records = %v, want one", records)
	}
	for _, hostPath := range []string{env.dir, env.project, env.stateDir} {
		if strings.Contains(w.Body.String(), hostPath) {
			t.Errorf("snapshot response leaks the host path %q", hostPath)
		}
	}

	// A capture that carries no plan text is the caller's mistake, not an
	// empty snapshot.
	w = env.capture(env.agent.ID, PlannerSnapshotRequest{Paths: []string{"link.txt"}})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("empty capture status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
}

// TestAPlanCaptureLimits: the text, per-file, total, file-count and diff bounds
// are enforced before a blob is written.
func TestAPlanCaptureLimits(t *testing.T) {
	env := newPlanCaptureEnv(t)

	t.Run("plan text", func(t *testing.T) {
		w := env.capture(env.agent.ID, PlannerSnapshotRequest{Plan: strings.Repeat("p", plannerSnapshotPlanLimit+1)})
		if w.Code != http.StatusBadRequest {
			t.Fatalf("oversize plan status = %d, want 400 (body %s)", w.Code, w.Body.String())
		}
	})

	t.Run("spec text", func(t *testing.T) {
		// Both documents at their bound together do not fit one request body,
		// so the spec bound is exercised through the service the route calls.
		_, err := env.plans().Create(context.Background(), env.agent.ID,
			PlannerSnapshotRequest{Plan: "p", Spec: strings.Repeat("s", plannerSnapshotSpecLimit+1)})
		if !errors.Is(err, errPlannerInvalid) {
			t.Fatalf("oversize spec error = %v, want %v", err, errPlannerInvalid)
		}
	})

	t.Run("one file over 1 MiB", func(t *testing.T) {
		snapshotWriteFile(t, env.dir, "big.txt", strings.Repeat("x", plannerSnapshotFileLimit+1), 0o644)
		reply := env.mustCapture(PlannerSnapshotRequest{Plan: "p", Paths: []string{"big.txt"}})
		if len(reply.Files) != 0 {
			t.Fatalf("captured %v, want the oversize file refused", reply.Files)
		}
		if len(reply.Rejected) != 1 || !strings.Contains(reply.Rejected[0].Reason, strconv.Itoa(plannerSnapshotFileLimit)) {
			t.Fatalf("rejections = %v, want the per-file limit", reply.Rejected)
		}
	})

	t.Run("total over 10 MiB", func(t *testing.T) {
		paths := make([]string, 0, 11)
		for i := 0; i < 11; i++ {
			rel := "total/f" + strconv.Itoa(i) + ".bin"
			snapshotWriteFile(t, env.dir, rel, strings.Repeat("t", plannerSnapshotFileLimit), 0o644)
			paths = append(paths, rel)
		}
		reply := env.mustCapture(PlannerSnapshotRequest{Plan: "p", Paths: paths})
		if len(reply.Files) != 10 {
			t.Fatalf("captured %d files, want 10 within the total bound", len(reply.Files))
		}
		if len(reply.Rejected) != 1 || !strings.Contains(reply.Rejected[0].Reason, strconv.Itoa(plannerSnapshotTotalLimit)) {
			t.Fatalf("rejections = %v, want the total bound", reply.Rejected)
		}
	})

	t.Run("more than 100 files", func(t *testing.T) {
		paths := make([]string, 0, plannerSnapshotFileCount+1)
		for i := 0; i <= plannerSnapshotFileCount; i++ {
			rel := "many/f" + strconv.Itoa(i) + ".txt"
			snapshotWriteFile(t, env.dir, rel, "x\n", 0o644)
			paths = append(paths, rel)
		}
		reply := env.mustCapture(PlannerSnapshotRequest{Plan: "p", Paths: paths})
		if len(reply.Files) != plannerSnapshotFileCount {
			t.Fatalf("captured %d files, want %d", len(reply.Files), plannerSnapshotFileCount)
		}
		if len(reply.Rejected) != 1 || !strings.Contains(reply.Rejected[0].Reason, strconv.Itoa(plannerSnapshotFileCount)) {
			t.Fatalf("rejections = %v, want the file-count bound", reply.Rejected)
		}
	})

	t.Run("diff text", func(t *testing.T) {
		var big strings.Builder
		for i := 0; i < 30000; i++ {
			big.WriteString("line-")
			big.WriteString(strconv.Itoa(i))
			big.WriteString("\n")
		}
		snapshotWriteFile(t, env.dir, "long.txt", big.String(), 0o644)
		reply := env.mustCapture(PlannerSnapshotRequest{Plan: "p", Paths: []string{"long.txt"}})
		if len(reply.Files) != 1 {
			t.Fatalf("captured %v, want long.txt", reply.Files)
		}
		diff := reply.Files[0].Diff
		if len(diff) > plannerSnapshotDiffLimit+128 {
			t.Errorf("diff is %d bytes, want it capped at %d", len(diff), plannerSnapshotDiffLimit)
		}
		if !strings.Contains(diff, "diff truncated at "+strconv.Itoa(plannerSnapshotDiffLimit)+" bytes") {
			t.Errorf("diff does not say it was truncated")
		}
	})
}

// TestAPlanCaptureChangingFileRejected: a file that changes between the two
// reads is refused, and a capture the caller cancelled writes no snapshot.
func TestAPlanCaptureChangingFileRejected(t *testing.T) {
	env := newPlanCaptureEnv(t)
	snapshotWriteFile(t, env.dir, "a.txt", "one\nTWO\n", 0o644)

	plans := env.plans()
	var mu sync.Mutex
	reads := 0
	plans.readFile = func(path string) ([]byte, os.FileInfo, error) {
		mu.Lock()
		reads++
		count := reads
		mu.Unlock()
		data, info, err := plannerSnapshotReadFile(path)
		if err != nil {
			return nil, nil, err
		}
		if count == 2 {
			// The second read sees a file a model edited in between.
			data = append(data, "late\n"...)
		}
		return data, info, nil
	}
	reply, err := plans.Create(context.Background(), env.agent.ID,
		PlannerSnapshotRequest{Plan: "p", Paths: []string{"a.txt"}})
	if !errors.Is(err, errPlannerFileChanged) {
		t.Fatalf("capture of a changing file = %+v, %v; want %v", reply, err, errPlannerFileChanged)
	}
	if records := snapshotRecords(t, env.stateDir); len(records) != 0 {
		t.Fatalf("a refused capture wrote %v", records)
	}

	t.Run("a cancelled capture writes no snapshot", func(t *testing.T) {
		plans := env.plans()
		plans.readFile = plannerSnapshotReadFile
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		plans.beforeBlobWrite = cancel
		body, err := json.Marshal(PlannerSnapshotRequest{Plan: "p", Paths: []string{"a.txt"}})
		if err != nil {
			t.Fatalf("encode body: %v", err)
		}
		r := httptest.NewRequest(http.MethodPost, "/api/agents/"+env.agent.ID+"/plan/snapshots", bytes.NewReader(body)).WithContext(ctx)
		rec := httptest.NewRecorder()
		env.mux.ServeHTTP(rec, r)
		if rec.Code < 400 {
			t.Fatalf("cancelled capture status = %d, want a failure (body %s)", rec.Code, rec.Body.String())
		}
		if records := snapshotRecords(t, env.stateDir); len(records) != 0 {
			t.Fatalf("a cancelled capture wrote %v", records)
		}
	})
}

// TestAPlanCaptureOutlivesItsWorktree: the review is served from the bridge's
// own store, so deleting the thread's worktree changes nothing.
func TestAPlanCaptureOutlivesItsWorktree(t *testing.T) {
	env := newPlanCaptureEnv(t)
	snapshotWriteFile(t, env.dir, "a.txt", "one\nTWO\n", 0o644)
	snapshotWriteFile(t, env.dir, "new.txt", "fresh\n", 0o644)

	reply := env.mustCapture(PlannerSnapshotRequest{Plan: "the plan", Paths: []string{"a.txt", "new.txt"}})
	before := env.getSnapshot(env.agent.ID, reply.ID)
	if before.Code != http.StatusOK {
		t.Fatalf("GET snapshot status = %d, want 200 (body %s)", before.Code, before.Body.String())
	}
	var reviewed PlannerSnapshotView
	if err := json.Unmarshal(before.Body.Bytes(), &reviewed); err != nil {
		t.Fatalf("decode snapshot view: %v", err)
	}

	if err := os.RemoveAll(env.dir); err != nil {
		t.Fatalf("remove worktree: %v", err)
	}

	after := env.getSnapshot(env.agent.ID, reply.ID)
	if after.Code != http.StatusOK {
		t.Fatalf("GET snapshot after worktree removal = %d, want 200 (body %s)", after.Code, after.Body.String())
	}
	var reread PlannerSnapshotView
	if err := json.Unmarshal(after.Body.Bytes(), &reread); err != nil {
		t.Fatalf("decode snapshot view: %v", err)
	}
	if !reflect.DeepEqual(reviewed, reread) {
		t.Errorf("the review changed after the worktree was removed:\n%+v\n%+v", reviewed, reread)
	}
	for _, file := range reread.Files {
		if file.Diff == "" {
			t.Errorf("%s has no diff after the worktree was removed", file.Path)
		}
	}
	if reread.BaseCommit != reply.BaseCommit || reread.SHA256 != reply.SHA256 {
		t.Errorf("the snapshot's identity changed: %+v", reread)
	}
}

// TestAPlanCaptureEmptyFileIsReviewable: a captured 0-byte file is recorded
// with the digest of no bytes and its (empty) blob is written, so a review of
// it answers 200 rather than "snapshot corrupt".
func TestAPlanCaptureEmptyFileIsReviewable(t *testing.T) {
	env := newPlanCaptureEnv(t)
	snapshotWriteFile(t, env.dir, ".gitkeep", "", 0o644)

	reply := env.mustCapture(PlannerSnapshotRequest{Plan: "the plan", Paths: []string{".gitkeep"}})
	if len(reply.Files) != 1 {
		t.Fatalf("captured %d files, want the empty one: %+v", len(reply.Files), reply)
	}
	if reply.Files[0].ContentSHA256 != plannerDigest(nil) {
		t.Fatalf("content digest = %q, want the digest of no bytes", reply.Files[0].ContentSHA256)
	}
	if w := env.getSnapshot(env.agent.ID, reply.ID); w.Code != http.StatusOK {
		t.Fatalf("review after capture: status %d, body %s", w.Code, w.Body.String())
	}
}

// TestAPlanCaptureTrailingNewlineIsADifference: a modify that only adds or
// removes the final newline is a difference, not context: the reviewer must be
// told the bytes differ.
func TestAPlanCaptureTrailingNewlineIsADifference(t *testing.T) {
	env := newPlanCaptureEnv(t)
	// The base commit holds "one\ntwo\n"; this removes only the final newline.
	snapshotWriteFile(t, env.dir, "a.txt", "one\ntwo", 0o644)

	reply := env.mustCapture(PlannerSnapshotRequest{Plan: "the plan", Paths: []string{"a.txt"}})
	if len(reply.Files) != 1 {
		t.Fatalf("captured %d files, want 1", len(reply.Files))
	}
	diff := reply.Files[0].Diff
	if !strings.Contains(diff, "-two") || !strings.Contains(diff, "+two") {
		t.Fatalf("diff has no removed/added line for the final newline:\n%s", diff)
	}
	if !strings.Contains(diff, "No newline at end of file") {
		t.Fatalf("diff does not mark the missing final newline:\n%s", diff)
	}
}

// TestAPlanCaptureRefusesSymlinkedDirectory: confinement checks every existing
// component, so a path through a directory symlink reads nothing outside the
// worktree.
func TestAPlanCaptureRefusesSymlinkedDirectory(t *testing.T) {
	env := newPlanCaptureEnv(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "hosts"), []byte("not the user's file\n"), 0o600); err != nil {
		t.Fatalf("write outside file: %v", err)
	}
	if err := os.Symlink(outside, filepath.Join(env.dir, "outside")); err != nil {
		t.Skipf("symlinks are not available here: %v", err)
	}

	reply := env.mustCapture(PlannerSnapshotRequest{
		Plan:  "the plan",
		Paths: []string{"outside/hosts"},
	})
	if len(reply.Files) != 0 {
		t.Fatalf("captured a file through a directory symlink: %+v", reply.Files)
	}
	if len(reply.Rejected) != 1 || reply.Rejected[0].Reason != "symlink" {
		t.Fatalf("rejections = %+v, want one symlink refusal", reply.Rejected)
	}
}

// TestAPlanCaptureBinaryAndExecutable: binary bytes are retained and reported
// as binary, and the executable bit survives capture.
func TestAPlanCaptureBinaryAndExecutable(t *testing.T) {
	env := newPlanCaptureEnv(t)

	binary := []byte("head\x00\x01\x02tail")
	if err := os.WriteFile(filepath.Join(env.dir, "bin.dat"), binary, 0o644); err != nil {
		t.Fatalf("write binary file: %v", err)
	}
	snapshotWriteFile(t, env.dir, "run.sh", "#!/bin/sh\necho hi\n", 0o755)
	snapshotWriteFile(t, env.dir, "run64.sh", "#!/bin/sh\necho hi\n", 0o644)

	reply := env.mustCapture(PlannerSnapshotRequest{Plan: "p", Paths: []string{"bin.dat", "run.sh", "run64.sh"}})
	files := snapshotFilesByPath(reply)

	bin, ok := files["bin.dat"]
	if !ok {
		t.Fatalf("bin.dat was not captured: %v", reply.Files)
	}
	if want := "Binary files a/bin.dat and b/bin.dat differ\n"; bin.Diff != want {
		t.Errorf("bin.dat diff = %q, want %q", bin.Diff, want)
	}
	if bin.ContentSHA256 != plannerDigest(binary) {
		t.Errorf("bin.dat content hash does not name the captured bytes")
	}
	blob, err := os.ReadFile(filepath.Join(env.stateDir, plannerDirName, plannerBlobDirName, bin.ContentSHA256))
	if err != nil {
		t.Fatalf("read binary blob: %v", err)
	}
	if !bytes.Equal(blob, binary) {
		t.Errorf("stored binary bytes = %q, want the captured bytes", blob)
	}

	if !files["run.sh"].Executable {
		t.Errorf("a 0755 file is not reported executable")
	}
	if files["run64.sh"].Executable {
		t.Errorf("a 0644 file is reported executable")
	}
	for _, want := range []string{"--- /dev/null", "+++ b/run.sh", "+#!/bin/sh", "+echo hi"} {
		if !strings.Contains(files["run.sh"].Diff, want) {
			t.Errorf("run.sh diff is missing %q:\n%s", want, files["run.sh"].Diff)
		}
	}
}

// TestAPlanCaptureCorruptionDetected: a snapshot whose stored bytes no longer
// hash to what it recorded is reported, never repaired.
func TestAPlanCaptureCorruptionDetected(t *testing.T) {
	env := newPlanCaptureEnv(t)
	snapshotWriteFile(t, env.dir, "a.txt", "one\nTWO\n", 0o644)

	reply := env.mustCapture(PlannerSnapshotRequest{Plan: "p", Paths: []string{"a.txt"}})
	if len(reply.Files) != 1 || reply.Files[0].ContentSHA256 == "" {
		t.Fatalf("captured %v, want one file with stored bytes", reply.Files)
	}
	blobPath := filepath.Join(env.stateDir, plannerDirName, plannerBlobDirName, reply.Files[0].ContentSHA256)
	if _, err := os.Stat(blobPath); err != nil {
		t.Fatalf("stat blob: %v", err)
	}

	t.Run("different bytes", func(t *testing.T) {
		if err := os.WriteFile(blobPath, []byte("tampered\n"), 0o600); err != nil {
			t.Fatalf("tamper with blob: %v", err)
		}
		w := env.getSnapshot(env.agent.ID, reply.ID)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "snapshot corrupt") {
			t.Errorf("body does not say the snapshot is corrupt: %s", w.Body.String())
		}
	})

	t.Run("missing bytes", func(t *testing.T) {
		if err := os.Remove(blobPath); err != nil {
			t.Fatalf("remove blob: %v", err)
		}
		w := env.getSnapshot(env.agent.ID, reply.ID)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "snapshot corrupt") {
			t.Errorf("body does not say the snapshot is corrupt: %s", w.Body.String())
		}
	})

	t.Run("unknown snapshot", func(t *testing.T) {
		w := env.getSnapshot(env.agent.ID, strings.Repeat("b", plannerIDLength))
		if w.Code != http.StatusNotFound {
			t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
		}
		// A snapshot ID never becomes a path.
		if _, err := env.plans().snapshotPath("../../etc/passwd"); err == nil {
			t.Fatal("a traversal string was accepted as a snapshot id")
		}
	})
}

// TestDocumentsNeedNoWorktree: a thread with no worktree freezes a plan of text
// alone, and nothing reads a file or asks git anything.
func TestDocumentsNeedNoWorktree(t *testing.T) {
	env := newPlanCaptureEnv(t)

	// A project that cannot have a worktree plans in place: the agent is not
	// isolated, so it has no tree to take files from. A capture of documents
	// alone never touches git, so the seams that would prove otherwise fail the
	// test if they are called at all.
	a := env.agent
	a.ID, a.Name, a.Isolated, a.Root, a.BaseSHA = "a-plain", "plain", false, "", ""
	if err := env.fleet.ws.PutAgent(a); err != nil {
		t.Fatalf("record agent: %v", err)
	}
	plans := env.plans()
	plans.gitBaseFile = func(context.Context, string, string, string) ([]byte, bool, error) {
		t.Error("a documents-only capture asked git for a base file")
		return nil, false, nil
	}
	plans.gitIgnored = func(context.Context, string, string) (bool, error) {
		t.Error("a documents-only capture asked git for ignore rules")
		return false, nil
	}

	reply, err := plans.Create(context.Background(), a.ID, PlannerSnapshotRequest{Plan: "the plan"})
	if err != nil {
		t.Fatalf("documents-only capture: %v", err)
	}
	if len(reply.Files) != 0 {
		t.Fatalf("captured %v, want no files", reply.Files)
	}
	if reply.BaseCommit != "" {
		t.Fatalf("base commit = %q, want none for a thread with no worktree", reply.BaseCommit)
	}
	plan := snapshotArtifactOfKind(t, reply, plannerArtifactPlan)
	if plan.Content != "the plan" {
		t.Fatalf("plan artifact = %+v, want the supplied text", plan)
	}
	if records := snapshotRecords(t, env.stateDir); len(records) != 1 {
		t.Fatalf("snapshot records = %v, want one", records)
	}
	if review := env.getSnapshot(a.ID, reply.ID); review.Code != http.StatusOK {
		t.Fatalf("GET snapshot status = %d, want 200 (body %s)", review.Code, review.Body.String())
	}
}

// TestFilesNeedAWorktree: a thread that cannot take files says so, rather than
// reading them from wherever its project happens to be.
func TestFilesNeedAWorktree(t *testing.T) {
	env := newPlanCaptureEnv(t)

	a := env.agent
	a.ID, a.Name, a.Isolated, a.Root, a.BaseSHA = "a-plain", "plain", false, "", ""
	if err := env.fleet.ws.PutAgent(a); err != nil {
		t.Fatalf("record agent: %v", err)
	}

	w := env.capture(a.ID, PlannerSnapshotRequest{Plan: "the plan", Paths: []string{"a.txt"}})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "this thread has no worktree to take files from") {
		t.Fatalf("refusal = %s, want it to say the thread has no worktree", w.Body.String())
	}
	if records := snapshotRecords(t, env.stateDir); len(records) != 0 {
		t.Fatalf("a refused capture wrote %v", records)
	}
}

// TestOnlyAPlanningThreadIsFrozen: a capture answers a thread that was started
// to plan, and refuses one that was not.
func TestOnlyAPlanningThreadIsFrozen(t *testing.T) {
	env := newPlanCaptureEnv(t)

	acting := env.addAgent(t, "a-acting", false)
	w := env.capture(acting.ID, PlannerSnapshotRequest{Plan: "not a plan I wrote"})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (body %s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "only a planning thread can be handed off") {
		t.Fatalf("refusal = %s, want it to say only a planning thread can be handed off", w.Body.String())
	}
	if records := snapshotRecords(t, env.stateDir); len(records) != 0 {
		t.Fatalf("a refused capture wrote %v", records)
	}

	// And an agent this bridge does not know is not found at all.
	w = env.capture("no-such-agent", PlannerSnapshotRequest{Plan: "the plan"})
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown agent status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
}

// TestAnOldPlannersSnapshotIsNoAgents: a record written before plan 5 names a
// planner, and answers no agent at all.
func TestAnOldPlannersSnapshotIsNoAgents(t *testing.T) {
	env := newPlanCaptureEnv(t)

	plans := env.plans()
	id, err := newPlannerID()
	if err != nil {
		t.Fatalf("mint snapshot id: %v", err)
	}
	old := plannerSnapshotRecord{
		ID: id, PlannerID: "p-old", ProjectRoot: env.project,
		EditSnapshot: EditSnapshot{BaseCommit: env.base, Files: []SelectedFile{}},
		Artifacts:    []PlannerSnapshotArtifact{},
		CreatedAt:    time.Now().UTC(),
	}
	if err := plans.writeSnapshot(context.Background(), old); err != nil {
		t.Fatalf("write an old planner's record: %v", err)
	}

	w := env.getSnapshot(env.agent.ID, id)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: an old planner's snapshot is no agent's (body %s)", w.Code, w.Body.String())
	}
}

// TestAnotherAgentsSnapshotIsNotThisOnes: a snapshot answers only the thread
// that took it.
func TestAnotherAgentsSnapshotIsNotThisOnes(t *testing.T) {
	env := newPlanCaptureEnv(t)
	other := env.addAgent(t, "a-other", true)

	reply := env.mustCapture(PlannerSnapshotRequest{Plan: "the plan"})

	w := env.getSnapshot(other.ID, reply.ID)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404: the snapshot is the capture thread's (body %s)", w.Code, w.Body.String())
	}
	if w := env.getSnapshot(env.agent.ID, reply.ID); w.Code != http.StatusOK {
		t.Fatalf("the capture thread's own review = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
}

// TestAStoppedAgentCanBeFrozen: a thread that stopped is still a record with a
// worktree, so its plan can be frozen after it is gone.
func TestAStoppedAgentCanBeFrozen(t *testing.T) {
	env := newPlanCaptureEnv(t)
	if _, err := env.fleet.runtimeForAgent(env.agent.ID); err == nil {
		t.Fatal("the fixture agent is running; a stopped agent has no live runtime")
	}
	snapshotWriteFile(t, env.dir, "a.txt", "one\nTWO\n", 0o644)

	reply := env.mustCapture(PlannerSnapshotRequest{Plan: "the plan", Paths: []string{"a.txt"}})
	if len(reply.Files) != 1 || reply.Files[0].Path != "a.txt" {
		t.Fatalf("captured %v, want a.txt", reply.Files)
	}
	if reply.BaseCommit != env.base {
		t.Fatalf("base commit = %q, want the worktree's base %q", reply.BaseCommit, env.base)
	}
	if w := env.getSnapshot(env.agent.ID, reply.ID); w.Code != http.StatusOK {
		t.Fatalf("review of a stopped agent's snapshot = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
}
