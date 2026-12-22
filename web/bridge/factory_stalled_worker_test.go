package bridge

// A worker turn its model provider's stream cut off is retried, not confirmed
// as a worker failure.
//
// On 18 December a Factory implementer turn ran for "Scope and freshness for the
// supervisor" on deepseek/deepseek-v4.1-flash and was cut off by its provider:
//
//	no stream activity from deepseek/deepseek-v4.1-flash for 5m0s; reconnect
//	budget of 2m0s exhausted
//
// The factory confirmed the unusable result as a worker_failed decision and
// parked the item for a person, stranding forty minutes of work for what was a
// transport failure. The same step is now re-dispatched within a bounded,
// journalled retry budget, charging no repair round; only past the budget is a
// worker_failed decision raised, naming the transport cause.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// stallText is the agent's transport error a stream cut off by its provider
// produced, as the factory's worker received it.
const stallText = "no stream activity from deepseek/deepseek-v4.1-flash for 5m0s; reconnect budget of 2m0s exhausted"

// stalledTurnError is the error the bridge receives when the agent's runner
// failed a turn on a provider stream stall: the ACP session/prompt answer is a
// JSON-RPC server error (code -32000, message "server error: turn failed:
// <err>") that wraps no factory sentinel.
func stalledTurnError() error {
	return &rpcError{Code: -32000, Message: "server error: turn failed: " + stallText}
}

// TestFactoryStreamStalledClassifiesTransportError: the worker turn's transport
// stall reaches the bridge either raw, as ACP's JSON-RPC error, or wrapped in a
// factory sentinel (a synthesis refusal, or Execute's uncertain wrapper), and
// is classified by the agent's own stall wording — not by a generic deadline,
// which is not retried as a stall.
func TestFactoryStreamStalledClassifiesTransportError(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"raw ACP turn failure", stalledTurnError(), true},
		{"wrapped by a synthesis refusal", fmt.Errorf("%w: synthesizer reported an incomplete turn (the worker's turn ended: %s)", ErrFactoryInvalidResult, stallText), true},
		{"wrapped uncertain by Execute", fmt.Errorf("%w: %v", ErrFactoryUncertain, stalledTurnError()), true},
		{"interrupted response", errors.New("the provider's response was interrupted before it finished: agent: provider stream ended before completion"), true},
		{"idle timeout", errors.New("read stream: context deadline exceeded"), true},
		{"request ceiling", &rpcError{Code: -32000, Message: "server error: turn failed: request ceiling exceeded: no completion from deepseek/deepseek-v4.1-flash:1017 within 15m0s (stream was active); raise agent.request_ceiling_seconds if this model legitimately needs longer"}, true},
		{"generic deadline is not a stall", errors.New("synthesis request timed out: context deadline exceeded"), false},
		{"other error is not a stall", errors.New("factory: missing final JSON report"), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, got := factoryStreamStalled(tc.err); got != tc.want {
				t.Fatalf("factoryStreamStalled(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// stalledWorkerEffects is an effects adapter whose implement turns fail with a
// confirmed-invalid result wrapping the provider's stream stall; parks, resumes
// and spawns succeed.
type stalledWorkerEffects struct {
	mu      sync.Mutex
	failure error
	ran     []FactoryEffect
	obs     FactoryObservation
}

func (f *stalledWorkerEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.obs, nil
}

func (f *stalledWorkerEffects) Execute(_ context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, e)
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "implement", "review":
		if f.failure != nil {
			return FactoryOutcome{EffectID: e.ID}, f.failure
		}
		return out, nil
	case "park":
		return out, nil
	case "resume":
		out.Worker = e.Worker
		return out, nil
	case "spawn":
		out.Worker = &FactoryWorker{AgentID: "worker-" + item.ID, SessionID: "session-" + item.ID, Role: e.WorkerRole, SpawnEffectID: e.ID}
		return out, nil
	}
	return FactoryOutcome{EffectID: e.ID}, ErrFactoryRefused
}

func (f *stalledWorkerEffects) executed() []FactoryEffect {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FactoryEffect(nil), f.ran...)
}

// stalledItem journals a started item whose newest effect is a prepared round-1
// implement bound to a live implementer standing on "head".
func stalledItem(t *testing.T, s *FactoryStore, request string, now time.Time) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Title = request
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "implementer-" + request, SessionID: "session-" + request, Role: "implementer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.BaseSHA = "base"
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-2", BaseSHA: "base", HeadSHA: "head", StartedAt: now}}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: now, Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "head", Worker: &w, CreatedAt: now},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

// TestStalledWorkerResultIsRetried: a worker turn whose result is invalid
// because its provider stream stalled is re-dispatched as the same step — same
// effect, round and expected head — with no worker_failed decision raised and
// no repair round charged, and the retry is journalled with its cause.
func TestStalledWorkerResultIsRetried(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 18, 14, 50, 0, 0, time.UTC)}
	stall := stalledTurnError()
	fx := &stalledWorkerEffects{failure: stall, obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := stalledItem(t, s, "stalled", clock.now())
	c.admitAfterRecovery()

	first := item.Effects[1]
	if err := c.dispatch(context.Background(), item, first); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the stalled turn to settle", func() bool {
		return getItem(t, s, item.ID).Effects[1].Status != "dispatched"
	})
	got := getItem(t, s, item.ID)
	if got.Decision != nil {
		t.Fatalf("a stream stall raised a decision for a person: %+v", got.Decision)
	}
	if len(got.Rounds) != 1 {
		t.Fatalf("the stall charged a repair round: %d rounds", len(got.Rounds))
	}
	retried := got.Effects[1]
	if retried.Status != "prepared" || retried.StallRetries != 1 || !strings.Contains(retried.StallCause, stallText) {
		t.Fatalf("the stalled effect is %s with %d stall retries and cause %q, want it prepared for one retry", retried.Status, retried.StallRetries, retried.StallCause)
	}
	if msg, ok := factoryEventMessage(got, "stall_retry"); !ok || !strings.Contains(msg, stallText) {
		t.Fatalf("the stall retry is not journalled with its cause: %q (found %v)", msg, ok)
	}

	// The scheduler picks the prepared effect back up on its own: the same
	// step is dispatched again — same effect, round and expected head.
	if err := c.tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the retried turn to settle", func() bool {
		return getItem(t, s, item.ID).Effects[1].Status != "dispatched"
	})
	ran := fx.executed()
	if len(ran) < 2 {
		t.Fatalf("the stalled turn ran %d times, want the scheduler to re-dispatch the retry", len(ran))
	}
	again := ran[len(ran)-1]
	if again.ID != first.ID || again.Round != first.Round || again.ExpectedHead != first.ExpectedHead {
		t.Fatalf("the retry is effect %s round %d head %q, want the same step as %s round %d head %q", again.ID, again.Round, again.ExpectedHead, first.ID, first.Round, first.ExpectedHead)
	}
	if after := getItem(t, s, item.ID); after.Decision != nil || len(after.Rounds) != 1 {
		t.Fatalf("the retried stall left decision %+v and %d rounds, want neither", after.Decision, len(after.Rounds))
	}
}

// TestStalledWorkerRetryBudgetExhausted: once the bounded retry budget is
// spent, the next stall raises a worker_failed decision whose reason names the
// transport cause, and the same step is not re-dispatched again.
func TestStalledWorkerRetryBudgetExhausted(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 18, 14, 50, 0, 0, time.UTC)}
	stall := stalledTurnError()
	fx := &stalledWorkerEffects{failure: stall, obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := stalledItem(t, s, "budget", clock.now())
	c.admitAfterRecovery()

	for attempt := 1; attempt <= factoryStallRetryLimit+1; attempt++ {
		got := getItem(t, s, item.ID)
		if got.Decision != nil {
			t.Fatalf("attempt %d raised a decision before the budget was spent: %+v", attempt, got.Decision)
		}
		last := got.Effects[len(got.Effects)-1]
		if last.ID != item.Effects[1].ID || last.Status != "prepared" {
			t.Fatalf("attempt %d is effect %s %s, want the same step prepared", attempt, last.ID, last.Status)
		}
		if err := c.dispatch(context.Background(), got, last); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 5*time.Second, "the stalled turn to settle", func() bool {
			cur := getItem(t, s, item.ID)
			return cur.Effects[1].Status != "dispatched" || cur.Decision != nil
		})
	}
	got := getItem(t, s, item.ID)
	if got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("after the budget the item has decision %+v, want worker_failed", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, stallText) {
		t.Fatalf("the worker_failed reason %q does not carry the transport cause", got.Decision.Reason)
	}
	if got.Effects[1].StallRetries != factoryStallRetryLimit {
		t.Fatalf("the effect records %d stall retries, want the limit %d", got.Effects[1].StallRetries, factoryStallRetryLimit)
	}
	// Past the budget the same step is not dispatched again.
	ranBefore := len(fx.executed())
	if err := c.dispatch(context.Background(), got, got.Effects[1]); err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond)
	if n := len(fx.executed()); n != ranBefore {
		t.Fatalf("the step ran %d extra times past the budget", n-ranBefore)
	}
}

// TestRequestCeilingIsStalledWorkerRetry: a worker turn that fails with the
// agent's request-ceiling error is re-dispatched through the same bounded
// stall budget, and past the budget it is a definite worker_failed decision
// naming the ceiling setting — never an uncertain recovery.
func TestRequestCeilingIsStalledWorkerRetry(t *testing.T) {
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := &safeClock{at: time.Date(2026, 12, 21, 7, 20, 0, 0, time.UTC)}
	const ceilingText = "request ceiling exceeded: no completion from deepseek/deepseek-v4.1-flash:1017 within 15m0s (stream was active); raise agent.request_ceiling_seconds if this model legitimately needs longer"
	ceiling := &rpcError{Code: -32000, Message: "server error: turn failed: " + ceilingText}
	fx := &stalledWorkerEffects{failure: ceiling, obs: FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(s, fx, clock.now)
	defer c.Quiesce()
	item := stalledItem(t, s, "ceiling", clock.now())
	c.admitAfterRecovery()

	for attempt := 1; attempt <= factoryStallRetryLimit+1; attempt++ {
		got := getItem(t, s, item.ID)
		if got.Decision != nil {
			t.Fatalf("attempt %d raised a decision before the budget was spent: %+v", attempt, got.Decision)
		}
		last := got.Effects[len(got.Effects)-1]
		if last.ID != item.Effects[1].ID || last.Status != "prepared" {
			t.Fatalf("attempt %d is effect %s %s, want the same step prepared", attempt, last.ID, last.Status)
		}
		if err := c.dispatch(context.Background(), got, last); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 5*time.Second, "the ceiling-stalled turn to settle", func() bool {
			cur := getItem(t, s, item.ID)
			return cur.Effects[1].Status != "dispatched" || cur.Decision != nil
		})
	}
	got := getItem(t, s, item.ID)
	if got.Decision == nil || got.Decision.Kind != "worker_failed" {
		t.Fatalf("after the budget the item has decision %+v, want worker_failed", got.Decision)
	}
	if !strings.Contains(got.Decision.Reason, "request ceiling exceeded") || !strings.Contains(got.Decision.Reason, "agent.request_ceiling_seconds") {
		t.Fatalf("the worker_failed reason %q does not name the ceiling and its setting", got.Decision.Reason)
	}
	if got.Effects[1].Outcome == nil || !got.Effects[1].Outcome.Confirmed {
		t.Fatalf("the exhausted ceiling outcome is not confirmed: %+v", got.Effects[1].Outcome)
	}
}

// checkpointEffects is an effects adapter over a real factory git: its implement
// turns fail with a confirmed-invalid stream-stall result, and it offers the
// worktree checkpoint seam.
type checkpointEffects struct {
	git     *factoryGit
	obs     FactoryObservation
	failure error
	mu      sync.Mutex
	ran     []FactoryEffect
}

func (f *checkpointEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return f.obs, nil
}

func (f *checkpointEffects) Execute(_ context.Context, item FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ran = append(f.ran, e)
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	switch e.Kind {
	case "implement", "review":
		if f.failure != nil {
			return FactoryOutcome{EffectID: e.ID}, f.failure
		}
		return out, nil
	case "park":
		return out, nil
	case "resume":
		out.Worker = e.Worker
		return out, nil
	case "spawn":
		out.Worker = &FactoryWorker{AgentID: "worker-" + item.ID, SessionID: "session-" + item.ID, Role: e.WorkerRole, SpawnEffectID: e.ID}
		return out, nil
	}
	return FactoryOutcome{EffectID: e.ID}, ErrFactoryRefused
}

func (f *checkpointEffects) CheckpointWorkerWorktree(ctx context.Context, item FactoryItem, worker FactoryWorker, effect FactoryEffect) (string, error) {
	return f.git.checkpointWorkerWorktree(ctx, item, worker, effect)
}

func (f *checkpointEffects) executed() []FactoryEffect {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]FactoryEffect(nil), f.ran...)
}

// checkpointItem journals a started item whose newest effect is a prepared
// round-1 implement on the given base with a recorded published head and PR.
func checkpointItem(t *testing.T, s *FactoryStore, base, request string, now time.Time) (FactoryItem, FactoryWorker) {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Title = request
	req.Config.TargetBranch = "main"
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	w := FactoryWorker{AgentID: "implementer-" + request, SessionID: "session-" + request, Role: "implementer", SpawnEffectID: created.ID + "-1"}
	item, err := s.Update(created.ID, "shape", created.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Branch = "marshal/factory/" + created.ID
		dst.RepoID = "repo"
		dst.BaseSHA = base
		dst.ApprovedAt = now
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.Workers = []FactoryWorker{w}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: created.ID + "-2", BaseSHA: base, HeadSHA: "published-head", StartedAt: now}}
		dst.PRs = []FactoryPR{{Number: 7, HeadRef: "marshal/factory/" + created.ID, BaseRef: "main", HeadSHA: "published-head", BaseSHA: base, State: "open"}}
		dst.Effects = []FactoryEffect{
			{ID: created.ID + "-1", Kind: "spawn", Status: "completed", WorkerRole: "implementer", ApprovalRevision: 1, CreatedAt: now, Outcome: &FactoryOutcome{EffectID: created.ID + "-1", Confirmed: true, Worker: &w}},
			{ID: created.ID + "-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: base, ExpectedHead: "head", Worker: &w, CreatedAt: now},
		}
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return item, w
}

// TestStalledWorkerCheckpointsWork: a stalled implementer turn commits the
// worker's uncommitted worktree to a WIP ref, records its head on the effect,
// shows it in factory_changes, and does not move the item's recorded head, PR
// or round head.
func TestStalledWorkerCheckpointsWork(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "checkout")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	base := gitText(t, work, "rev-parse", "HEAD")
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	clock := &safeClock{at: time.Date(2026, 12, 18, 14, 50, 0, 0, time.UTC)}
	item, w := checkpointItem(t, store, base, "stalled", clock.now())
	a := Agent{ID: w.AgentID, SessionID: w.SessionID, Project: work, SourceKind: "git", SourceRef: "repo", FactoryItemID: item.ID, FactoryRole: w.Role, FactorySpawnEffectID: w.SpawnEffectID}
	if err := ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	tr := &captureTransport{results: map[string]json.RawMessage{"session/end_work": json.RawMessage(`{"items":[]}`)}}
	child := &Child{Transport: tr}
	reg := NewRegistry(child)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(child.Stop)
	reg.track(w.SessionID, AgentPath(work))
	f.runtimes[w.AgentID] = &agentRuntime{id: w.AgentID, root: work, sessionID: w.SessionID, child: child, reg: reg, sourceKind: "git"}
	f.sessionAgent[w.SessionID] = w.AgentID
	g := newFactoryGit(f)

	// The worker's worktree holds the uncommitted work the stall stranded.
	const file = "feature.go"
	const contents = "package feature\n"
	if err := os.WriteFile(filepath.Join(work, file), []byte(contents), 0o644); err != nil {
		t.Fatal(err)
	}
	stall := stalledTurnError()
	fx := &checkpointEffects{git: g, failure: stall, obs: FactoryObservation{BaseSHA: base, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}}
	c := NewFactoryController(store, fx, clock.now)
	defer c.Quiesce()
	c.admitAfterRecovery()

	if err := c.dispatch(context.Background(), item, item.Effects[1]); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the stalled turn to settle", func() bool {
		return getItem(t, store, item.ID).Effects[1].Status != "dispatched"
	})
	got := getItem(t, store, item.ID)
	if got.Decision != nil {
		t.Fatalf("a stalled turn with a checkpoint raised a decision: %+v", got.Decision)
	}
	effect := got.Effects[1]
	if effect.Status != "prepared" || effect.Checkpoint == "" {
		t.Fatalf("the stalled effect is %s with checkpoint %q, want it prepared with the work saved", effect.Status, effect.Checkpoint)
	}
	ref := factoryWIPRef(item.ID, effect.ID)
	if at := gitText(t, work, "rev-parse", ref); at != effect.Checkpoint {
		t.Fatalf("the WIP ref %s is %s, want the effect's checkpoint %s", ref, at, effect.Checkpoint)
	}
	if body := gitText(t, work, "show", effect.Checkpoint+":"+file); body != strings.TrimSpace(contents) {
		t.Fatalf("the checkpoint holds %q, want the worker's uncommitted work", body)
	}
	// The item's recorded head, PR and round are not moved.
	if got.Rounds[0].HeadSHA != "published-head" || len(got.PRs) != 1 || got.PRs[0].HeadSHA != "published-head" {
		t.Fatalf("the checkpoint moved the recorded head: round %q PR %+v", got.Rounds[0].HeadSHA, got.PRs)
	}
	if head := gitText(t, work, "rev-parse", "HEAD"); head != base {
		t.Fatalf("the worker's branch moved to %s, want %s", head, base)
	}
	if _, err := os.Stat(filepath.Join(work, file)); err != nil {
		t.Fatalf("the checkpoint consumed the worker's uncommitted work: %v", err)
	}
	var event FactoryEvent
	found := false
	for _, ev := range got.History {
		if ev.Kind == "stall_retry" {
			event, found = ev, true
		}
	}
	if !found {
		t.Fatal("no stall_retry event was journalled")
	}
	if entry := factoryToolActivityEntryOf(got, event); entry.EffectCheckpoint != effect.Checkpoint {
		t.Fatalf("factory_changes activity entry checkpoint = %q, want %q", entry.EffectCheckpoint, effect.Checkpoint)
	}

	// A retry that commits its work and then stalls finds a clean worktree: no
	// new checkpoint is recorded, and the earlier checkpoint is cleared so a
	// later retry is not reset back off the retry's own commits.
	if err := os.WriteFile(filepath.Join(work, "retry.go"), []byte("package retry\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "-A")
	gitText(t, work, "commit", "-m", "the retry's own work")
	retryHead := gitText(t, work, "rev-parse", "HEAD")
	if err := c.dispatch(context.Background(), got, got.Effects[1]); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, "the clean stalled retry to settle", func() bool {
		return getItem(t, store, item.ID).Effects[1].Status != "dispatched"
	})
	after := getItem(t, store, item.ID)
	if after.Effects[1].Checkpoint != "" {
		t.Fatalf("a clean stalled retry kept a stale checkpoint %q", after.Effects[1].Checkpoint)
	}
	if head := gitText(t, work, "rev-parse", "HEAD"); head != retryHead {
		t.Fatalf("a clean stalled retry moved the checkout to %s, want %s", head, retryHead)
	}

	// A closed item's WIP ref is released; a discarded item keeps it readable.
	discarded := item
	discarded.State = "discarded"
	g.releaseWorkerWIPRefs(context.Background(), discarded, work)
	if out := gitText(t, work, "for-each-ref", "--format=%(refname)", "refs/marshal/factory-wip/"+item.ID+"/"); out == "" {
		t.Fatal("a discarded item's WIP ref was released")
	}
	closed := item
	closed.State = "closed"
	g.releaseWorkerWIPRefs(context.Background(), closed, work)
	if out := gitText(t, work, "for-each-ref", "--format=%(refname)", "refs/marshal/factory-wip/"+item.ID+"/"); out != "" {
		t.Fatalf("a closed item kept its WIP refs: %q", out)
	}
}

// TestStalledWorkerResumeCheckpoint: a retry resets the worker's checkout to
// the checkpoint head the stalled turn recorded, and refuses a checkpoint that
// names no commit or is not an ancestor of the checkout head.
func TestStalledWorkerResumeCheckpoint(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "checkout")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	base := gitText(t, work, "rev-parse", "HEAD")
	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	clock := &safeClock{at: time.Date(2026, 12, 18, 14, 50, 0, 0, time.UTC)}
	item, w := checkpointItem(t, store, base, "resume", clock.now())
	a := Agent{ID: w.AgentID, SessionID: w.SessionID, Project: work, SourceKind: "git", SourceRef: "repo", FactoryItemID: item.ID, FactoryRole: w.Role, FactorySpawnEffectID: w.SpawnEffectID}
	if err := ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	f := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	tr := &captureTransport{results: map[string]json.RawMessage{"session/end_work": json.RawMessage(`{"items":[]}`)}}
	child := &Child{Transport: tr}
	reg := NewRegistry(child)
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(child.Stop)
	reg.track(w.SessionID, AgentPath(work))
	f.runtimes[w.AgentID] = &agentRuntime{id: w.AgentID, root: work, sessionID: w.SessionID, child: child, reg: reg, sourceKind: "git"}
	f.sessionAgent[w.SessionID] = w.AgentID
	g := newFactoryGit(f)

	if err := os.WriteFile(filepath.Join(work, "feature.go"), []byte("package feature\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkpoint, err := g.checkpointWorkerWorktree(context.Background(), item, w, item.Effects[1])
	if err != nil {
		t.Fatal(err)
	}
	if checkpoint == "" {
		t.Fatal("a dirty worktree recorded no checkpoint")
	}
	effect := item.Effects[1]
	effect.Checkpoint = checkpoint
	// The first resume brings the checkout to the checkpoint head.
	if err := g.resumeCheckpoint(context.Background(), item, w, effect); err != nil {
		t.Fatalf("resumeCheckpoint: %v", err)
	}
	if head := gitText(t, work, "rev-parse", "HEAD"); head != checkpoint {
		t.Fatalf("the checkout is at %s, want the checkpoint %s", head, checkpoint)
	}
	// A retry commits on top of the checkpoint: the old checkpoint is no
	// longer a descendant of the checkout head, so resuming with it refuses
	// rather than resetting the branch back off the retry's commits.
	if err := os.WriteFile(filepath.Join(work, "retry.go"), []byte("package retry\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "-A")
	gitText(t, work, "commit", "-m", "retry work")
	if err := g.resumeCheckpoint(context.Background(), item, w, effect); err == nil || !strings.Contains(err.Error(), "descendant") {
		t.Fatalf("resumeCheckpoint with a stale checkpoint = %v, want a refusal", err)
	}
	// A divergent commit off the base is not a descendant of the checkpoint,
	// so resuming refuses rather than moving the checkout off it.
	gitText(t, work, "reset", "--hard", base)
	if err := os.WriteFile(filepath.Join(work, "divergent.go"), []byte("package divergent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitText(t, work, "add", "-A")
	gitText(t, work, "commit", "-m", "divergent")
	if err := g.resumeCheckpoint(context.Background(), item, w, effect); err == nil || !strings.Contains(err.Error(), "descendant") {
		t.Fatalf("resumeCheckpoint on a divergent head = %v, want a refusal", err)
	}
	// A checkpoint that names no commit is refused.
	missing := effect
	missing.Checkpoint = "0123456789abcdef0123456789abcdef01234567"
	if err := g.resumeCheckpoint(context.Background(), item, w, missing); err == nil || !strings.Contains(err.Error(), "not a commit") {
		t.Fatalf("resumeCheckpoint with an absent checkpoint = %v, want a refusal", err)
	}
}
