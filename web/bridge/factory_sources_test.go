package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// sourceFixture is one local bare repository standing in for a forge's remote,
// registered on a fleet, with the worktree branches are committed and pushed
// through. Everything here is offline: no network, no git host, no forge.
type sourceFixture struct {
	fleet *Fleet
	api   *factoryAPI
	bare  string
	work  string
}

func newSourceFixture(t *testing.T) *sourceFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	bare := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "work")
	mustGit(t, "", "init", "--bare", "--initial-branch=main", bare)
	mustGit(t, "", "init", "--initial-branch=main", work)
	mustGit(t, work, "config", "user.email", "test@example.com")
	mustGit(t, work, "config", "user.name", "Test")
	sourceWrite(t, work, "README.md", "seed\n")
	mustGit(t, work, "add", "README.md")
	mustGit(t, work, "commit", "-m", "seed")
	mustGit(t, work, "remote", "add", "origin", bare)
	mustGit(t, work, "push", "origin", "main")

	f := testFleet(t)
	if f.git == nil {
		t.Skip("git not installed")
	}
	if err := f.ws.PutRepo(Repo{ID: "repo-1", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	return &sourceFixture{fleet: f, api: &factoryAPI{fleet: f}, bare: bare, work: work}
}

// sourceWrite writes one file of the fixture's worktree, creating its
// directories.
func sourceWrite(t *testing.T, work, rel, content string) {
	t.Helper()
	path := filepath.Join(work, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// commit writes files onto branch, commits them, pushes the branch, and answers
// the commit it made: the thing a source names as a ref.
func (fx *sourceFixture) commit(t *testing.T, branch string, files map[string]string) string {
	t.Helper()
	mustGit(t, fx.work, "checkout", "-B", branch)
	for rel, content := range files {
		sourceWrite(t, fx.work, rel, content)
	}
	mustGit(t, fx.work, "add", "-A")
	mustGit(t, fx.work, "commit", "-m", "write "+branch)
	mustGit(t, fx.work, "push", "origin", branch)
	return sourceGit(t, fx.work, "rev-parse", "HEAD")
}

// sourceGit runs git and answers its trimmed stdout.
func sourceGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// planRequest is the smallest request that reads a plan from a source: the
// refusals it can reach are about the source alone.
func (fx *sourceFixture) planRequest(ref, path string) FactoryCreate {
	return FactoryCreate{
		RequestID:  "source-1",
		Title:      "Read the plan",
		Config:     FactoryConfig{RepoID: "repo-1"},
		PlanSource: &FactorySourceRef{Ref: ref, Path: path},
	}
}

// TestSourceReadsAFileAtABranch proves the outcome the specification is about: a
// request names a file at a branch, and the bridge stores its text with a record
// of the ref, path, commit and blob it read.
func TestSourceReadsAFileAtABranch(t *testing.T) {
	fx := newSourceFixture(t)
	commit := fx.commit(t, "docs/x", map[string]string{"docs/plan.md": "the plan\n"})

	sourced, err := fx.api.factoryReadSources(context.Background(), fx.planRequest("docs/x", "docs/plan.md"))
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	if sourced.Plan != "the plan\n" {
		t.Fatalf("plan = %q, want the file's text", sourced.Plan)
	}
	from := sourced.PlanFrom
	if from == nil {
		t.Fatal("the read recorded no source")
	}
	if from.Ref != "docs/x" || from.Path != "docs/plan.md" {
		t.Fatalf("record = %+v, want the ref and path the request named", *from)
	}
	if from.Commit != commit {
		t.Fatalf("recorded commit = %q, want %q", from.Commit, commit)
	}
	wantBlob := sourceGit(t, fx.work, "rev-parse", commit+":docs/plan.md")
	if from.Blob != wantBlob {
		t.Fatalf("recorded blob = %q, want %q", from.Blob, wantBlob)
	}
}

// TestSourceReadsAFileAtACommit proves a full commit id is a ref a source may
// name, and is read at exactly that commit.
func TestSourceReadsAFileAtACommit(t *testing.T) {
	fx := newSourceFixture(t)
	commit := fx.commit(t, "docs/x", map[string]string{"docs/plan.md": "the plan\n"})
	// A later commit on the same branch, so reading the first one can only be
	// right if the ref named a commit rather than the branch's head.
	fx.commit(t, "docs/x", map[string]string{"docs/plan.md": "a later plan\n"})

	sourced, err := fx.api.factoryReadSources(context.Background(), fx.planRequest(commit, "docs/plan.md"))
	if err != nil {
		t.Fatalf("read source: %v", err)
	}
	if sourced.Plan != "the plan\n" {
		t.Fatalf("plan = %q, want the text at the commit the request named", sourced.Plan)
	}
	if sourced.PlanFrom == nil || sourced.PlanFrom.Commit != commit {
		t.Fatalf("record = %+v, want commit %s", sourced.PlanFrom, commit)
	}
}

// TestSourceRefusesAMissingBranch proves a ref the forge does not carry is
// refused by naming the field and the branch, and not by echoing git's output.
func TestSourceRefusesAMissingBranch(t *testing.T) {
	fx := newSourceFixture(t)
	_, err := fx.api.factoryReadSources(context.Background(), fx.planRequest("docs/nope", "docs/plan.md"))
	if err == nil {
		t.Fatal("a source at a branch that does not exist was accepted")
	}
	refusal, ok := factoryRefusalOf(err)
	if !ok || refusal.Field != "planSource" {
		t.Fatalf("refusal = %v, want a refusal on planSource", err)
	}
	if !strings.Contains(refusal.Reason, "docs/nope") {
		t.Fatalf("reason %q does not name the branch", refusal.Reason)
	}
	if errors.Is(err, errFactoryInput) {
		t.Fatalf("a missing branch answered as invalid input: %v", err)
	}
}

// TestSourceRefusesAMissingPath proves a path the named commit does not hold is
// refused, naming the file and the commit.
func TestSourceRefusesAMissingPath(t *testing.T) {
	fx := newSourceFixture(t)
	commit := fx.commit(t, "docs/x", map[string]string{"docs/plan.md": "the plan\n"})
	_, err := fx.api.factoryReadSources(context.Background(), fx.planRequest("docs/x", "docs/absent.md"))
	if err == nil {
		t.Fatal("a source naming a path the commit does not hold was accepted")
	}
	refusal, ok := factoryRefusalOf(err)
	if !ok || refusal.Field != "planSource" {
		t.Fatalf("refusal = %v, want a refusal on planSource", err)
	}
	if !strings.Contains(refusal.Reason, "docs/absent.md") || !strings.Contains(refusal.Reason, factorySeedShortSHA(commit)) {
		t.Fatalf("reason %q does not name the path and the commit", refusal.Reason)
	}
}

// TestSourceRefusesAnEscapingPathBeforeGit proves the path rule is the bridge's
// own: a source that leaves the repository is refused without any git process
// being run, so a hostile path never reaches the mirror.
func TestSourceRefusesAnEscapingPathBeforeGit(t *testing.T) {
	fx := newSourceFixture(t)
	ran := false
	fx.fleet.git.exec = func(dir string, env []string, args ...string) ([]byte, error) {
		ran = true
		return nil, fmt.Errorf("git must not run")
	}
	for _, path := range []string{"../etc/passwd", "/etc/passwd", "docs/../../etc/passwd"} {
		t.Run(path, func(t *testing.T) {
			_, err := fx.api.factoryReadSources(context.Background(), fx.planRequest("docs/x", path))
			if err == nil {
				t.Fatalf("%q was accepted as a source path", path)
			}
			refusal, ok := factoryRefusalOf(err)
			if !ok || refusal.Field != "planSource" {
				t.Fatalf("refusal = %v, want a refusal on planSource", err)
			}
			if ran {
				t.Fatalf("%q reached git before it was refused", path)
			}
		})
	}
}

// TestSourceRefusesBinaryContent proves a file that is not UTF-8 text is
// refused rather than stored as a plan.
func TestSourceRefusesBinaryContent(t *testing.T) {
	fx := newSourceFixture(t)
	path := filepath.Join(fx.work, "docs", "binary.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte{0xff, 0xfe, 0x00, 0x01}, 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, fx.work, "checkout", "-B", "docs/x")
	mustGit(t, fx.work, "add", "-A")
	mustGit(t, fx.work, "commit", "-m", "binary")
	mustGit(t, fx.work, "push", "origin", "docs/x")

	_, err := fx.api.factoryReadSources(context.Background(), fx.planRequest("docs/x", "docs/binary.md"))
	if err == nil {
		t.Fatal("a binary file was accepted as a plan")
	}
	refusal, ok := factoryRefusalOf(err)
	if !ok || refusal.Field != "planSource" || !strings.Contains(refusal.Reason, "UTF-8") {
		t.Fatalf("refusal = %v, want a refusal on planSource saying the file is not UTF-8", err)
	}
}

// TestSourceRefusesOverTheLimit proves the import limit is checked on the text a
// source read, so a file larger than the limit cannot be stored as the plan.
func TestSourceRefusesOverTheLimit(t *testing.T) {
	fx := newSourceFixture(t)
	fx.commit(t, "docs/x", map[string]string{"docs/big.md": strings.Repeat("x", factoryImportLimit+1)})
	_, err := fx.api.factoryReadSources(context.Background(), fx.planRequest("docs/x", "docs/big.md"))
	if err == nil {
		t.Fatal("a source over the import limit was accepted")
	}
	refusal, ok := factoryRefusalOf(err)
	if !ok || refusal.Field != "planSource" || !strings.Contains(refusal.Reason, "1 MiB") {
		t.Fatalf("refusal = %v, want a refusal on planSource naming the limit", err)
	}
}

// TestBaseFetchStillDoesNothingWithoutAMirror proves the extracted base fetch
// kept its own rule: a repository with no mirror yet is not an error, because a
// fresh clone carries every branch. Only a source creates the mirror.
func TestBaseFetchStillDoesNothingWithoutAMirror(t *testing.T) {
	fx := newSourceFixture(t)
	item := FactoryItem{RepoID: "repo-1", BaseSHA: "0123456789012345678901234567890123456789"}
	if err := fx.fleet.factoryFetchBase(context.Background(), item, item.BaseSHA); err != nil {
		t.Fatalf("base fetch without a mirror = %v, want nil", err)
	}
	if _, err := os.Stat(fx.fleet.mirrorDirForSource("repo-1")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the base fetch created a mirror: %v", err)
	}
}

// sourceCreateFixture is the offline create harness with a real local remote:
// the defaults fixture's fleet, project, forge credential and control agent,
// with repo-1 pointing at a bare repository a test commits to.
type sourceCreateFixture struct {
	*factoryDefaultsFixture
	remote *sourceFixture
}

func newSourceCreateFixture(t *testing.T) *sourceCreateFixture {
	t.Helper()
	remote := newSourceFixtureFor(t)
	f := newFactoryDefaultsFixture(t)
	// The same repository, but reachable: the mirror clone reads a local path,
	// while the forge the create path preflights against stays constructed and
	// never called.
	if err := f.fleet.ws.PutRepo(Repo{
		ID: "repo-1", URL: remote.bare, Branch: "main", OwnerID: DefaultOwnerID,
		Forge: "github", CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	remote.fleet = f.fleet
	remote.api = f.api.(*factoryAPI)
	return &sourceCreateFixture{factoryDefaultsFixture: f, remote: remote}
}

// newSourceFixtureFor builds only the bare repository and its worktree: the
// create harness supplies the fleet, so the two must not each build one.
func newSourceFixtureFor(t *testing.T) *sourceFixture {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	root := t.TempDir()
	bare := filepath.Join(root, "origin.git")
	work := filepath.Join(root, "work")
	mustGit(t, "", "init", "--bare", "--initial-branch=main", bare)
	mustGit(t, "", "init", "--initial-branch=main", work)
	mustGit(t, work, "config", "user.email", "test@example.com")
	mustGit(t, work, "config", "user.name", "Test")
	sourceWrite(t, work, "README.md", "seed\n")
	mustGit(t, work, "add", "README.md")
	mustGit(t, work, "commit", "-m", "seed")
	mustGit(t, work, "remote", "add", "origin", bare)
	mustGit(t, work, "push", "origin", "main")
	return &sourceFixture{bare: bare, work: work}
}

// handoffWith is the fixture's valid handoff with the target branch and routes
// stated, so preflight passes without any project settings. The plan and spec
// texts are cleared, because a test that names a source may not also send the
// text of the same field.
func (fx *sourceCreateFixture) handoffWith(requestID string) FactoryCreate {
	req := fx.factoryDefaultsFixture.handoff(requestID, fx.root)
	req.Plan, req.Spec = "", ""
	req.Config.TargetBranch = "main"
	req.Config.ImplementerRouting = factoryDefaultsRouting()
	req.Config.ReviewerRouting = factoryDefaultsRouting()
	return req
}

// TestCreateWithSourcesStoresTheSameTextAsInline proves the outcome: a create
// that names files stores exactly the plan and spec an inline create stores, so
// the digests that bind an approval are the same.
func TestCreateWithSourcesStoresTheSameTextAsInline(t *testing.T) {
	fx := newSourceCreateFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{
		"docs/plan.md": "implement the thing\n",
		"docs/spec.md": "the specification\n",
	})

	inline := fx.handoffWith("inline-1")
	inline.Plan, inline.Spec = "implement the thing\n", "the specification\n"
	storedInline := fx.created(t, inline)

	sourced := fx.handoffWith("sourced-1")
	sourced.PlanSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/plan.md"}
	sourced.SpecSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/spec.md"}
	storedSourced := fx.created(t, sourced)

	if storedSourced.Draft.Plan != storedInline.Draft.Plan {
		t.Fatalf("plan = %q, want %q", storedSourced.Draft.Plan, storedInline.Draft.Plan)
	}
	if storedSourced.Draft.Spec != storedInline.Draft.Spec {
		t.Fatalf("spec = %q, want %q", storedSourced.Draft.Spec, storedInline.Draft.Spec)
	}
	if got, want := factoryPlanHash(storedSourced.Draft.Plan, storedSourced.Draft.Spec),
		factoryPlanHash(storedInline.Draft.Plan, storedInline.Draft.Spec); got != want {
		t.Fatalf("plan hash = %q, want %q", got, want)
	}
}

// TestCreateWithSourcesRecordsWhereFrom proves a create stores the record beside
// the text it read.
func TestCreateWithSourcesRecordsWhereFrom(t *testing.T) {
	fx := newSourceCreateFixture(t)
	commit := fx.remote.commit(t, "docs/x", map[string]string{"docs/spec.md": "the specification\n"})

	req := fx.handoffWith("sourced-1")
	req.Plan = "implement the thing"
	req.SpecSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/spec.md"}
	item := fx.created(t, req)

	from := item.Draft.SpecFrom
	if from == nil {
		t.Fatal("the draft recorded no source for its spec")
	}
	if from.Ref != "docs/x" || from.Path != "docs/spec.md" || from.Commit != commit {
		t.Fatalf("record = %+v, want the ref, path and commit that were read", *from)
	}
	if from.Blob == "" {
		t.Fatal("the record carries no blob")
	}
	if item.Draft.PlanFrom != nil {
		t.Fatalf("a field given as text recorded a source: %+v", *item.Draft.PlanFrom)
	}
}

// TestSourceFieldsAreNotJournalled proves the request's own refs never reach the
// journal: only the text they named and the record of where it came from.
func TestSourceFieldsAreNotJournalled(t *testing.T) {
	fx := newSourceCreateFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "implement the thing\n"})

	req := fx.handoffWith("sourced-1")
	req.PlanSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/plan.md"}
	fx.created(t, req)

	raw, err := os.ReadFile(filepath.Join(filepath.Dir(fx.store.file.Name()), "journal.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"planSource", "specSource", "refreshSources"} {
		if strings.Contains(string(raw), key) {
			t.Fatalf("the journal carries %q:\n%s", key, raw)
		}
	}
	if !strings.Contains(string(raw), "planFrom") {
		t.Fatalf("the journal carries no planFrom record:\n%s", raw)
	}
}

// TestReplayAfterTheBranchMovesReturnsTheOriginal proves the replay rule the
// specification states: a request that already committed is answered by what it
// sent, so a branch that moved since does not change the answer.
func TestReplayAfterTheBranchMovesReturnsTheOriginal(t *testing.T) {
	fx := newSourceCreateFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the first plan\n"})

	req := fx.handoffWith("sourced-1")
	req.PlanSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/plan.md"}
	first := fx.created(t, req)

	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "a different plan\n"})
	rec := fx.create(t, req)
	if rec.Code != 200 {
		t.Fatalf("replay: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &body)
	if body.Item.ID != first.ID {
		t.Fatalf("replay returned %s, want %s", body.Item.ID, first.ID)
	}
	if body.Item.Draft.Plan != "the first plan\n" {
		t.Fatalf("replay answered with text read later: %q", body.Item.Draft.Plan)
	}
}

// TestRefreshReadsTheNewTextAndReportsCommits proves a refresh re-reads at the
// recorded ref and says which fields moved, with their old and new commits.
func TestRefreshReadsTheNewTextAndReportsCommits(t *testing.T) {
	fx := newSourceCreateFixture(t)
	first := fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the first plan\n"})

	req := fx.handoffWith("sourced-1")
	req.PlanSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/plan.md"}
	item := fx.created(t, req)

	second := fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the second plan\n"})
	fresh, refreshed, err := fx.remote.api.RefreshSources(context.Background(), item.Draft)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if fresh.Plan != "the second plan\n" {
		t.Fatalf("refreshed plan = %q, want the text now at the branch", fresh.Plan)
	}
	if len(refreshed) != 1 {
		t.Fatalf("refreshed %d fields, want 1", len(refreshed))
	}
	got := refreshed[0]
	if got.Field != "plan" || got.OldCommit != first || got.NewCommit != second {
		t.Fatalf("refresh = %+v, want plan %s -> %s", got, first, second)
	}
}

// TestRefreshLeavesAnUnchangedFieldAlone proves a field whose file did not move
// keeps the text and the record it had, and is not reported.
func TestRefreshLeavesAnUnchangedFieldAlone(t *testing.T) {
	fx := newSourceCreateFixture(t)
	first := fx.remote.commit(t, "docs/x", map[string]string{
		"docs/plan.md": "the first plan\n",
		"docs/spec.md": "the specification\n",
	})

	req := fx.handoffWith("sourced-1")
	req.PlanSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/plan.md"}
	req.SpecSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/spec.md"}
	item := fx.created(t, req)
	specFrom := *item.Draft.SpecFrom

	second := fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the second plan\n"})
	fresh, refreshed, err := fx.remote.api.RefreshSources(context.Background(), item.Draft)
	if err != nil {
		t.Fatalf("refresh: %v", err)
	}
	if len(refreshed) != 1 || refreshed[0].Field != "plan" {
		t.Fatalf("refreshed = %+v, want only the plan", refreshed)
	}
	if refreshed[0].OldCommit != first || refreshed[0].NewCommit != second {
		t.Fatalf("refresh = %+v, want plan %s -> %s", refreshed[0], first, second)
	}
	if fresh.Spec != "the specification\n" {
		t.Fatalf("spec = %q, want the unchanged text", fresh.Spec)
	}
	if fresh.SpecFrom == nil || *fresh.SpecFrom != specFrom {
		t.Fatalf("spec record = %+v, want the unchanged %+v", fresh.SpecFrom, specFrom)
	}
}

// TestTextAndSourceForOneFieldIsRefused proves a request may give a field's text
// or its source, never both.
func TestTextAndSourceForOneFieldIsRefused(t *testing.T) {
	fx := newSourceCreateFixture(t)
	fx.remote.commit(t, "docs/x", map[string]string{"docs/plan.md": "the plan\n"})

	req := fx.handoffWith("sourced-1")
	req.Plan = "implement the thing"
	req.PlanSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/plan.md"}
	rec := fx.create(t, req)
	if rec.Code != 400 {
		t.Fatalf("status %d, body %s, want a refused request", rec.Code, rec.Body.String())
	}
	var body struct {
		Field string `json:"field"`
		Error string `json:"error"`
	}
	decodeBody(t, rec, &body)
	if body.Field != "plan" || !strings.Contains(body.Error, "not both") {
		t.Fatalf("refusal = %+v, want field plan saying not both", body)
	}
}

// TestMergeRefreshedRefusesTheSameField proves a refresh cannot be combined with
// the text or the source of a field it is filling.
func TestMergeRefreshedRefusesTheSameField(t *testing.T) {
	refreshed := FactoryCreate{
		Plan:     "the fresh plan",
		PlanFrom: &FactorySource{Ref: "docs/x", Path: "docs/plan.md", Commit: "abc", Blob: "def"},
	}
	for _, candidate := range []FactoryCreate{
		{Plan: "a plan the caller wrote"},
		{PlanSource: &FactorySourceRef{Ref: "docs/x", Path: "docs/plan.md"}},
	} {
		if _, err := factoryMergeRefreshed(candidate, refreshed); err == nil {
			t.Fatalf("candidate %+v was merged over a refreshed plan", candidate)
		} else if refusal, ok := factoryRefusalOf(err); !ok || refusal.Field != "plan" {
			t.Fatalf("refusal = %v, want a refusal on plan", err)
		}
	}
}

// TestApprovalCarriesTheSourceRecord proves an approval copies where its text
// came from, so the prompt and the Studio can still say.
func TestApprovalCarriesTheSourceRecord(t *testing.T) {
	fx := newSourceCreateFixture(t)
	commit := fx.remote.commit(t, "docs/x", map[string]string{"docs/spec.md": "the specification\n"})

	req := fx.handoffWith("sourced-1")
	req.Plan = "implement the thing"
	req.SpecSource = &FactorySourceRef{Ref: "docs/x", Path: "docs/spec.md"}
	item := fx.created(t, req)

	rec := fx.approve(t, item.ID, FactoryCommand{
		RequestID: "approve-1", Kind: "approve", ExpectedVersion: item.Version,
	})
	if rec.Code != 200 {
		t.Fatalf("approve: status %d, body %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Item FactoryItem `json:"item"`
	}
	decodeBody(t, rec, &body)
	approval := body.Item.Approvals[len(body.Item.Approvals)-1]
	if approval.SpecFrom == nil {
		t.Fatal("the approval lost the record of where its spec came from")
	}
	if approval.SpecFrom.Path != "docs/spec.md" || approval.SpecFrom.Commit != commit {
		t.Fatalf("approval record = %+v, want the draft's", *approval.SpecFrom)
	}
	if approval.PlanFrom != nil {
		t.Fatalf("the approval recorded a source for a plan given as text: %+v", *approval.PlanFrom)
	}
}

// TestApprovalHashIgnoresTheSourceRecord proves the record is information, not
// part of the approved identity: it is the text, and only the text, that binds.
func TestApprovalHashIgnoresTheSourceRecord(t *testing.T) {
	plan, spec := "implement the thing", "the specification"
	bare := FactoryApproval{Plan: plan, Spec: spec, PlanHash: factoryApprovalHash(plan, spec, nil)}
	recorded := FactoryApproval{
		Plan: plan, Spec: spec, PlanHash: factoryApprovalHash(plan, spec, nil),
		PlanFrom: &FactorySource{Ref: "docs/x", Path: "docs/plan.md", Commit: "abc", Blob: "def"},
		SpecFrom: &FactorySource{Ref: "docs/x", Path: "docs/spec.md", Commit: "abc", Blob: "def"},
	}
	if bare.PlanHash != recorded.PlanHash {
		t.Fatalf("the record changed the approval hash: %q vs %q", bare.PlanHash, recorded.PlanHash)
	}
	// The record must also survive a round trip: the journal replays by
	// re-marshalling, so a dropped key would break a stored item.
	raw, err := json.Marshal(recorded)
	if err != nil {
		t.Fatal(err)
	}
	var back FactoryApproval
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(back)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != string(raw) {
		t.Fatalf("the record does not round trip:\n%s\n%s", raw, again)
	}
	if back.PlanFrom == nil || back.PlanFrom.Path != "docs/plan.md" {
		t.Fatalf("the record did not survive the round trip: %+v", back.PlanFrom)
	}
}

// sourceSubmitFixture is the MCP tool harness over a repository whose remote is
// a local bare repository, so a plan of a submission can name a file to read.
type sourceSubmitFixture struct {
	*mcpFactoryToolFixture
	remote *sourceFixture
}

func newSourceSubmitFixture(t *testing.T) *sourceSubmitFixture {
	t.Helper()
	remote := newSourceFixtureFor(t)
	f := newMCPFactoryToolFixture(t, fullGrant())
	// The same repository, but reachable: the mirror clone reads a local path,
	// while the forge preflight keeps the constructed credential and never
	// calls it.
	if err := f.fleet.ws.PutRepo(Repo{
		ID: "repo-1", URL: remote.bare, Branch: "main", OwnerID: DefaultOwnerID,
		Forge: "github", CredRef: "test-pat",
	}); err != nil {
		t.Fatal(err)
	}
	return &sourceSubmitFixture{mcpFactoryToolFixture: f, remote: remote}
}

// TestSubmissionPlanReadsItsSource proves a plan of a submission may name a file
// instead of sending its text, through the same read-only half a create and a
// dry run share: the stored draft carries the file's text and the record of
// where it came from.
func TestSubmissionPlanReadsItsSource(t *testing.T) {
	fx := newSourceSubmitFixture(t)
	commit := fx.remote.commit(t, "docs/x", map[string]string{
		"docs/plan.md": "implement the sourced plan\n",
	})

	plan := fx.submittedPlan("api", map[string]any{"config": fx.submitConfig()})
	delete(plan, "plan")
	plan["planSource"] = map[string]any{"ref": "docs/x", "path": "docs/plan.md"}

	result := factoryToolOK(t, fx.srv, fx.token, factoryToolSubmitPlans, fx.submitArgs("sourced-set", plan))
	plans := submittedPlans(t, result)
	if len(plans) != 1 {
		t.Fatalf("the call answered %d plans, want 1", len(plans))
	}
	itemID, _ := plans[0]["itemId"].(string)
	item, err := fx.api.Get(itemID)
	if err != nil {
		t.Fatal(err)
	}
	if item.Draft.Plan != "implement the sourced plan\n" {
		t.Fatalf("stored plan = %q, want the file's text", item.Draft.Plan)
	}
	from := item.Draft.PlanFrom
	if from == nil {
		t.Fatal("the draft recorded no source for its plan")
	}
	if from.Ref != "docs/x" || from.Path != "docs/plan.md" || from.Commit != commit {
		t.Fatalf("record = %+v, want the ref, path and commit that were read", *from)
	}
}
