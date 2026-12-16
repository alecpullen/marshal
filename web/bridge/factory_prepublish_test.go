package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	prePublishProfileName      = "marshal-prepush"
	prePublishProfileDigest    = "sha256:profile-digest"
	prePublishExecutableDigest = "sha256:executable-digest"
)

// prePublishDescriptor is the frozen descriptor an approval carries for the
// profile tests.
func prePublishDescriptor(root string) *FactoryPrePublishProfile {
	return &FactoryPrePublishProfile{
		Name:                prePublishProfileName,
		Argv:                []string{"bash", "scripts/ci/prepush.sh"},
		Projects:            []string{root},
		WorkspaceCapability: "isolated-checkout",
		TimeoutSeconds:      120,
		Executable:          "/usr/bin/bash",
		ExecutableDigest:    prePublishExecutableDigest,
		Digest:              prePublishProfileDigest,
		Available:           true,
	}
}

// applyPrePublishProfile selects the approved profile on the item's approval in
// force, freezing its descriptor exactly as the bridge does.
func applyPrePublishProfile(item *FactoryItem, root string) {
	if len(item.Approvals) == 0 {
		return
	}
	a := &item.Approvals[len(item.Approvals)-1]
	a.Config.PrePublishProfile = prePublishProfileName
	a.PrePublish = prePublishDescriptor(root)
}

// prePublishCall is one executor invocation a scripted executor records.
type prePublishCall struct {
	item    FactoryItem
	effect  FactoryEffect
	worker  FactoryWorker
	profile *FactoryPrePublishProfile
	base    string
	head    string
	tree    string
}

// scriptedPrePublish is the test seam standing in for session/verification_run.
type scriptedPrePublish struct {
	mu    sync.Mutex
	calls []prePublishCall
	fn    func(ctx context.Context, call prePublishCall) (FactoryVerificationEvidence, error)
}

func (s *scriptedPrePublish) RunPrePublish(ctx context.Context, item FactoryItem, effect FactoryEffect, worker FactoryWorker, profile *FactoryPrePublishProfile, base, head, tree string) (FactoryVerificationEvidence, error) {
	call := prePublishCall{item: item, effect: effect, worker: worker, profile: profile, base: base, head: head, tree: tree}
	s.mu.Lock()
	s.calls = append(s.calls, call)
	fn := s.fn
	s.mu.Unlock()
	if fn != nil {
		return fn(ctx, call)
	}
	return prePublishEvidence(call, "passed", "passed", "", 1000), nil
}

func (s *scriptedPrePublish) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

func (s *scriptedPrePublish) last() prePublishCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.calls) == 0 {
		return prePublishCall{}
	}
	return s.calls[len(s.calls)-1]
}

func prePublishEvidence(c prePublishCall, verdict, exitReason, diagnostic string, durationMillis int64) FactoryVerificationEvidence {
	rev := uint64(1)
	if len(c.item.Approvals) > 0 && c.item.Approvals[len(c.item.Approvals)-1].Revision != 0 {
		rev = c.item.Approvals[len(c.item.Approvals)-1].Revision
	}
	profile := ""
	digest := ""
	if c.profile != nil {
		profile = c.profile.Name
		digest = c.profile.Digest
	}
	return FactoryVerificationEvidence{
		ItemID:           c.item.ID,
		EffectID:         c.effect.ID,
		ApprovalRevision: rev,
		Phase:            "prepublish",
		Profile:          profile,
		ProfileDigest:    digest,
		BaseSHA:          c.base,
		HeadSHA:          c.head,
		TreeSHA:          c.tree,
		Verdict:          verdict,
		ExitReason:       exitReason,
		DurationMillis:   durationMillis,
		Diagnostic:       diagnostic,
	}
}

// prePublishPublishFixture builds the real publish fixture with the profile
// selected and a scripted executor installed.
func prePublishPublishFixture(t *testing.T, mutate func(*FactoryItem)) (*factoryEffects, FactoryItem, FactoryWorker, string, *scriptedPrePublish) {
	t.Helper()
	fx, item, worker, work := prepushPublishFixture(t)
	item.Approvals[0].Revision = 1
	item.Grants = []FactoryGrant{{ID: "initial", Reason: "initial approval", AdditionalRounds: 5, At: time.Now().UTC()}}
	applyPrePublishProfile(&item, work)
	if mutate != nil {
		mutate(&item)
	}
	ex := &scriptedPrePublish{}
	fx.prePublish = ex
	if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("the implementer's work\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return fx, item, worker, work, ex
}

func prePublishPublishEffect(item FactoryItem, worker FactoryWorker) FactoryEffect {
	return FactoryEffect{
		ID: "publish-1", Kind: "publish", Status: "dispatched", WorkerRole: "implementer",
		Worker: &worker, Round: 1, ApprovalRevision: 1, ExpectedBase: item.BaseSHA,
	}
}

// prePublishJournalItem is the item as the controller holds it when the publish
// effect's outcome arrives.
func prePublishJournalItem(item FactoryItem, worker FactoryWorker, e FactoryEffect) FactoryItem {
	i := factoryCopy(item)
	if len(i.Workers) == 0 {
		i.Workers = []FactoryWorker{worker}
	}
	i.State = "checking"
	i.Effects = []FactoryEffect{e}
	i.Effects[0].Status = "dispatched"
	return i
}

// slowSchedulerEffects is the scheduler test's effects double: a publish effect
// blocks on the gate while every other effect completes, and a publish returns
// the git evidence CompleteFactoryEffect requires.
type slowSchedulerEffects struct {
	store *FactoryStore
	obs   FactoryObservation
	gate  *effectGate
	mu    sync.Mutex
	seen  []string
}

func (s *slowSchedulerEffects) Observe(context.Context, FactoryItem) (FactoryObservation, error) {
	return s.obs, nil
}

func (s *slowSchedulerEffects) Execute(_ context.Context, i FactoryItem, e FactoryEffect) (FactoryOutcome, error) {
	saved, err := s.store.Get(i.ID)
	if err != nil {
		return FactoryOutcome{}, err
	}
	if len(saved.Effects) == 0 || saved.Effects[len(saved.Effects)-1].ID != e.ID || saved.Effects[len(saved.Effects)-1].Status != "dispatched" {
		return FactoryOutcome{}, errors.New("effect was not durable before dispatch")
	}
	s.mu.Lock()
	s.seen = append(s.seen, e.Kind)
	gate := s.gate
	s.mu.Unlock()
	if gate != nil && e.Kind == "publish" {
		gate.entered <- struct{}{}
		<-gate.release
	}
	out := FactoryOutcome{EffectID: e.ID, Confirmed: true}
	if e.Kind == "publish" {
		out.HeadSHA = "candidate"
		out.TreeSHA = "tree"
	}
	return out, nil
}

func (s *slowSchedulerEffects) kinds() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.seen...)
}

func prePublishObservation(head, tree string) FactoryObservation {
	return FactoryObservation{
		RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
		HeadSHA: head, TreeSHA: tree, BaseSHA: "base", ObservedAt: time.Now().UTC(),
	}
}

// TestFactoryPrePublish covers the bridge half of plan 1 task 3: a passing
// profile lets publication proceed and records bounded typed evidence and
// timeline timing, a failure is confirmed and repaired in the same round up to
// the repeat cap, unavailable and timeout are the host's question, pause
// stops work, stale or mutable-checkout evidence is refused, first publish and
// update rollback push nothing and recover, the remote lease remains the prior
// pushed head, a restart keeps the journal's intent, and a slow check leaves an
// unrelated eligible item progressing.
func TestFactoryPrePublish(t *testing.T) {
	t.Run("pass permits publication and records evidence", func(t *testing.T) {
		fx, item, worker, work, ex := prePublishPublishFixture(t, nil)
		ex.fn = func(_ context.Context, c prePublishCall) (FactoryVerificationEvidence, error) {
			return prePublishEvidence(c, "passed", "passed", "", 2500), nil
		}
		e := prePublishPublishEffect(item, worker)
		now := time.Now().UTC()
		intent := factoryPrePublishIntentEvent(item, e, now)
		if intent == nil || intent.Kind != "prepush_started" || intent.EffectID != e.ID ||
			!strings.Contains(intent.Message, prePublishProfileName) || !strings.Contains(intent.Message, prePublishProfileDigest) {
			t.Fatalf("intent event = %+v", intent)
		}

		out, err := fx.Execute(context.Background(), item, e)
		if err != nil {
			t.Fatalf("publish with a passing profile: %v", err)
		}
		if out.StopReason != "" || !out.Confirmed {
			t.Fatalf("passing outcome = %+v", out)
		}
		if out.HeadSHA == "" || out.HeadSHA == item.BaseSHA {
			t.Fatalf("published head = %q, want the candidate", out.HeadSHA)
		}
		if out.PrePush == nil || !out.PrePush.Passed || out.PrePush.Evidence == nil {
			t.Fatalf("pre-push record = %+v", out.PrePush)
		}
		ev := out.PrePush.Evidence
		if ev.Profile != prePublishProfileName || ev.ProfileDigest != prePublishProfileDigest || ev.Verdict != "passed" ||
			ev.ItemID != item.ID || ev.EffectID != e.ID || ev.ApprovalRevision != 1 || ev.DurationMillis != 2500 {
			t.Fatalf("evidence = %+v", ev)
		}
		call := ex.last()
		if call.base != item.BaseSHA || call.head != ev.HeadSHA || call.tree != ev.TreeSHA || call.head != out.HeadSHA || call.profile.Digest != prePublishProfileDigest {
			t.Fatalf("executor call = %+v, want exact candidate and profile", call)
		}
		remote := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch)
		if !strings.HasPrefix(remote, out.HeadSHA) {
			t.Fatalf("remote = %q, want the checked candidate %s", remote, out.HeadSHA)
		}

		// The timeline exposes the check's elapsed time as its own stage, split
		// out of the publish step rather than double counted.
		j := prePublishJournalItem(item, worker, e)
		j.Effects[0].Status = "completed"
		j.Effects[0].CreatedAt = now.Add(-5 * time.Second)
		o := out
		j.Effects[0].Outcome = &o
		j.History = append(j.History,
			FactoryEvent{At: now, Kind: "prepush_passed", EffectID: e.ID, Message: "passed"},
			FactoryEvent{At: now, Kind: "effect_completed", EffectID: e.ID, Message: "publish"})
		tl := factoryTimeline(j, now.Add(-time.Hour), now.Add(time.Hour))
		if tl.Totals["prepublish"] < 2 {
			t.Fatalf("timeline totals = %+v, want prepublish stage time", tl.Totals)
		}
		found := false
		for _, span := range tl.Spans {
			if span.Kind == "prepublish" && span.EffectID == e.ID {
				found = true
				if got := span.End.Sub(span.Start).Milliseconds(); got != 2500 {
					t.Fatalf("prepublish span = %dms, want 2500ms", got)
				}
			}
		}
		if !found {
			t.Fatalf("timeline spans = %+v, want a prepublish span", tl.Spans)
		}
	})

	t.Run("confirmed failure repairs in the same round", func(t *testing.T) {
		fx, item, worker, work, ex := prePublishPublishFixture(t, nil)
		ex.fn = func(_ context.Context, c prePublishCall) (FactoryVerificationEvidence, error) {
			return prePublishEvidence(c, "failed", "test_failed", "FAIL: TestThing\nassertion failed", 700), nil
		}
		e := prePublishPublishEffect(item, worker)
		out, err := fx.Execute(context.Background(), item, e)
		if err != nil {
			t.Fatalf("failing profile is not an error: %v", err)
		}
		if out.StopReason != factoryPrePushFailed || !out.Confirmed {
			t.Fatalf("outcome = %+v, want confirmed prepush_failed", out)
		}
		if out.HeadSHA != "" || out.TreeSHA != "" {
			t.Fatalf("failed check claims a push: %+v", out)
		}
		if !strings.Contains(out.Output, "FAIL: TestThing") || out.PrePush == nil || out.PrePush.Passed || out.PrePush.Evidence == nil {
			t.Fatalf("failure record = %+v", out.PrePush)
		}
		if out.PrePush.Evidence.Verdict != "failed" || out.PrePush.Evidence.ExitReason != "test_failed" {
			t.Fatalf("evidence = %+v", out.PrePush.Evidence)
		}
		if got := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch); !strings.HasPrefix(got, item.BaseSHA) {
			t.Fatalf("remote moved to %q on a failed check", got)
		}

		now := time.Now().UTC()
		j := prePublishJournalItem(item, worker, e)
		next, err := CompleteFactoryEffect(j, e.ID, out, now)
		if err != nil {
			t.Fatalf("complete failed pre-publish effect: %v", err)
		}
		if next.State != "repairing" || next.Decision != nil {
			t.Fatalf("state = %q decision = %+v, want same-round repair", next.State, next.Decision)
		}
		if r := next.Rounds[len(next.Rounds)-1]; r.PrePush == nil || r.PrePush.Passed || r.PrePush.Failures != 1 || r.PrePush.Evidence == nil || r.PrePush.Evidence.Verdict != "failed" {
			t.Fatalf("round pre-push = %+v", r.PrePush)
		}
		failedEvent := false
		for _, ev := range next.History {
			if ev.Kind == "prepush_failed" && ev.EffectID == e.ID {
				failedEvent = true
				if !strings.Contains(ev.Message, "profile "+prePublishProfileName) || !strings.Contains(ev.Message, "(1 in a row)") {
					t.Fatalf("prepush_failed message = %q", ev.Message)
				}
			}
		}
		if !failedEvent {
			t.Fatalf("no prepush_failed event in %+v", next.History)
		}

		// The same round is resumed: no new round, no allowance spent.
		call := ex.last()
		next2, ne, err := AdvanceFactory(next, prePublishObservation(call.head, call.tree), now.Add(time.Minute))
		if err != nil {
			t.Fatal(err)
		}
		if ne == nil || ne.Kind != "implement" || ne.Round != 1 || len(next2.Rounds) != 1 {
			t.Fatalf("next effect = %+v rounds=%d, want same-round implement on round 1", ne, len(next2.Rounds))
		}

		// The implementer's prompt carries the profile, its diagnostic and that
		// nothing was pushed.
		pi := prepushItem(nil)
		pi.Approvals[0].Revision = 1
		applyPrePublishProfile(&pi, work)
		pi.Effects[len(pi.Effects)-1].Status = "completed"
		ev := out.PrePush.Evidence
		pi.Effects[len(pi.Effects)-1].Outcome = &FactoryOutcome{
			EffectID: pi.Effects[len(pi.Effects)-1].ID, StopReason: factoryPrePushFailed, Output: out.Output,
			Confirmed: true, PrePush: &FactoryPrePush{Command: out.PrePush.Command, Passed: false, Evidence: ev},
		}
		pi.Effects = append(pi.Effects, FactoryEffect{ID: "implement-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1})
		prompt, err := BuildFactoryPrompt(pi, pi.Effects[len(pi.Effects)-1])
		if err != nil {
			t.Fatalf("build prompt: %v", err)
		}
		for _, want := range []string{"Pre-publish check failure (profile " + prePublishProfileName, "test_failed", "FAIL: TestThing", "nothing was pushed"} {
			if !strings.Contains(prompt, want) {
				t.Fatalf("prompt does not contain %q:\n%s", want, prompt)
			}
		}
	})

	t.Run("maximum repeat raises a decision and a retry restarts the count", func(t *testing.T) {
		now := time.Now().UTC()
		makeItem := func() FactoryItem {
			i := prepushItem(nil)
			i.Approvals[0].Revision = 1
			applyPrePublishProfile(&i, "/repo")
			return i
		}
		evidence := &FactoryVerificationEvidence{
			ItemID: "item", EffectID: "publish-1", ApprovalRevision: 1, Phase: "prepublish",
			Profile: prePublishProfileName, ProfileDigest: prePublishProfileDigest,
			BaseSHA: "base", HeadSHA: "head", TreeSHA: "tree",
			Verdict: "failed", ExitReason: "test_failed", Diagnostic: "boom",
		}
		i := makeItem()
		i.Rounds[0].PrePush = &FactoryPrePush{Command: []string{"bash", "scripts/ci/prepush.sh"}, Passed: false, Failures: 2, Evidence: evidence}
		out := FactoryOutcome{
			EffectID: "publish-1", StopReason: factoryPrePushFailed, Output: "boom", Confirmed: true,
			PrePush: &FactoryPrePush{Command: []string{"bash", "scripts/ci/prepush.sh"}, Passed: false, Evidence: evidence},
		}
		next, err := CompleteFactoryEffect(i, "publish-1", out, now)
		if err != nil {
			t.Fatal(err)
		}
		if next.Decision == nil || next.Decision.Kind != "prepush_failed" || next.State != "needs_input" {
			t.Fatalf("decision = %+v state = %q, want prepush_failed decision", next.Decision, next.State)
		}
		if got := next.Rounds[0].PrePush.Failures; got != 3 {
			t.Fatalf("failures = %d, want 3", got)
		}
		if next.Rounds[0].PrePush.Evidence == nil || next.Rounds[0].PrePush.Evidence.Profile != prePublishProfileName {
			t.Fatalf("compact evidence lost from the round: %+v", next.Rounds[0].PrePush)
		}
		if next.Decision.Reason == "" || !strings.Contains(next.Decision.Reason, "profile "+prePublishProfileName) {
			t.Fatalf("decision reason = %q", next.Decision.Reason)
		}
		// A person's retry is where "in a row" starts again.
		retry := makeItem()
		retry.State = "repairing"
		retry.Rounds[0].PrePush = &FactoryPrePush{Command: []string{"bash", "scripts/ci/prepush.sh"}, Passed: false, Failures: 3, Evidence: evidence}
		retry.History = append(retry.History,
			FactoryEvent{At: now, Kind: "prepush_failed", Message: "failed 3 times"},
			FactoryEvent{At: now, Kind: "requested_repair", Message: "retry"})
		again, err := CompleteFactoryEffect(retry, "publish-1", out, now)
		if err != nil {
			t.Fatal(err)
		}
		if again.Decision != nil || again.Rounds[0].PrePush.Failures != 1 {
			t.Fatalf("after retry: decision=%+v failures=%d, want 1 and no decision", again.Decision, again.Rounds[0].PrePush.Failures)
		}
	})

	t.Run("unavailable is a decision for a person", func(t *testing.T) {
		fx, item, worker, work, ex := prePublishPublishFixture(t, nil)
		ex.fn = func(_ context.Context, c prePublishCall) (FactoryVerificationEvidence, error) {
			return prePublishEvidence(c, "unavailable", "unavailable", "the host cannot provide workspace isolation", 40), nil
		}
		e := prePublishPublishEffect(item, worker)
		out, err := fx.Execute(context.Background(), item, e)
		if err != nil {
			t.Fatalf("unavailable profile should return an outcome: %v", err)
		}
		if out.StopReason != factoryPrePushUnavailable || !out.Confirmed || !strings.Contains(out.Error, "workspace isolation") {
			t.Fatalf("outcome = %+v, want unavailable with host reason", out)
		}
		if out.PrePush == nil || out.PrePush.Passed || out.PrePush.Evidence == nil || out.PrePush.Evidence.Verdict != "unavailable" {
			t.Fatalf("unavailable record = %+v", out.PrePush)
		}
		if got := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch); !strings.HasPrefix(got, item.BaseSHA) {
			t.Fatalf("remote moved to %q on an unavailable check", got)
		}
		now := time.Now().UTC()
		j := prePublishJournalItem(item, worker, e)
		next, err := CompleteFactoryEffect(j, e.ID, out, now)
		if err != nil {
			t.Fatal(err)
		}
		if next.Decision == nil || next.Decision.Kind != factoryPrePushUnavailable || next.State != "needs_input" {
			t.Fatalf("decision = %+v state = %q, want prepush_unavailable", next.Decision, next.State)
		}
		if r := next.Rounds[len(next.Rounds)-1]; r.PrePush == nil || r.PrePush.Evidence == nil || r.PrePush.Evidence.Verdict != "unavailable" {
			t.Fatalf("round evidence = %+v", r.PrePush)
		}
		if !factoryHistoryHas(next, "prepush_unavailable") {
			t.Fatalf("no prepush_unavailable event in %+v", next.History)
		}

		// A transport failure from the agent is unavailable too, never a repair
		// round for the implementer.
		fx2, item2, worker2, _, ex2 := prePublishPublishFixture(t, nil)
		ex2.fn = func(context.Context, prePublishCall) (FactoryVerificationEvidence, error) {
			return FactoryVerificationEvidence{}, errors.New("agent verification_run unavailable")
		}
		e2 := prePublishPublishEffect(item2, worker2)
		out2, err := fx2.Execute(context.Background(), item2, e2)
		if err != nil {
			t.Fatalf("transport failure should return an outcome: %v", err)
		}
		if out2.StopReason != factoryPrePushUnavailable || !out2.Confirmed || !strings.Contains(out2.Error, "unavailable") {
			t.Fatalf("transport failure outcome = %+v", out2)
		}
		if out2.PrePush == nil || out2.PrePush.Evidence == nil || out2.PrePush.Evidence.Verdict != "unavailable" {
			t.Fatalf("transport failure evidence = %+v", out2.PrePush)
		}
	})

	t.Run("timeout is unavailable not a repair", func(t *testing.T) {
		fx, item, worker, work, ex := prePublishPublishFixture(t, nil)
		ex.fn = func(_ context.Context, c prePublishCall) (FactoryVerificationEvidence, error) {
			return prePublishEvidence(c, "timed_out", "timed_out", "the check did not finish within its timeout", 120000), nil
		}
		e := prePublishPublishEffect(item, worker)
		out, err := fx.Execute(context.Background(), item, e)
		if err != nil {
			t.Fatalf("timeout should return an outcome: %v", err)
		}
		if out.StopReason != factoryPrePushUnavailable || !out.Confirmed || !strings.Contains(strings.ToLower(out.Error), "timeout") {
			t.Fatalf("timeout outcome = %+v, want prepush_unavailable with host reason", out)
		}
		if out.PrePush == nil || out.PrePush.Evidence == nil || out.PrePush.Evidence.Verdict != "timed_out" {
			t.Fatalf("timeout evidence = %+v", out.PrePush)
		}
		if out.HeadSHA != "" || out.TreeSHA != "" {
			t.Fatalf("timeout pushed: %+v", out)
		}
		if got := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch); !strings.HasPrefix(got, item.BaseSHA) {
			t.Fatalf("remote moved to %q on timeout", got)
		}
		now := time.Now().UTC()
		j := prePublishJournalItem(item, worker, e)
		next, err := CompleteFactoryEffect(j, e.ID, out, now)
		if err != nil {
			t.Fatal(err)
		}
		if next.Decision == nil || next.Decision.Kind != factoryPrePushUnavailable || next.State != "needs_input" {
			t.Fatalf("decision = %+v state = %q, want prepush_unavailable", next.Decision, next.State)
		}
		if next.Rounds[len(next.Rounds)-1].PrePush.Evidence.Verdict != "timed_out" {
			t.Fatalf("round evidence = %+v", next.Rounds[len(next.Rounds)-1].PrePush)
		}
	})

	t.Run("pause or cancellation stops work without pushing", func(t *testing.T) {
		fx, item, worker, work, ex := prePublishPublishFixture(t, nil)
		started := make(chan struct{})
		var once sync.Once
		ex.fn = func(ctx context.Context, c prePublishCall) (FactoryVerificationEvidence, error) {
			once.Do(func() { close(started) })
			select {
			case <-ctx.Done():
				return prePublishEvidence(c, "interrupted", "interrupted", "the verification run was interrupted", 100), nil
			case <-time.After(10 * time.Second):
				return FactoryVerificationEvidence{}, errors.New("test cancel did not arrive")
			}
		}
		e := prePublishPublishEffect(item, worker)
		ctx, cancel := context.WithCancel(context.Background())
		type result struct {
			out FactoryOutcome
			err error
		}
		done := make(chan result, 1)
		go func() {
			out, err := fx.Execute(ctx, item, e)
			done <- result{out, err}
		}()
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			t.Fatal("the slow check never started")
		}
		cancel()
		var res result
		select {
		case res = <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("cancelling the check did not return")
		}
		if res.err != nil {
			t.Fatalf("cancelled check error: %v", res.err)
		}
		out := res.out
		if out.StopReason != factoryPrePushUnavailable || !out.Confirmed || !strings.Contains(out.Error, "interrupted") {
			t.Fatalf("cancelled outcome = %+v, want prepush_unavailable interrupted", out)
		}
		if out.PrePush == nil || out.PrePush.Evidence == nil || out.PrePush.Evidence.Verdict != "interrupted" {
			t.Fatalf("cancelled evidence = %+v", out.PrePush)
		}
		if out.HeadSHA != "" || out.TreeSHA != "" {
			t.Fatalf("cancelled check pushed: %+v", out)
		}
		if got := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch); !strings.HasPrefix(got, item.BaseSHA) {
			t.Fatalf("remote moved to %q on cancellation", got)
		}
		now := time.Now().UTC()
		j := prePublishJournalItem(item, worker, e)
		next, err := CompleteFactoryEffect(j, e.ID, out, now)
		if err != nil {
			t.Fatal(err)
		}
		if next.Decision == nil || next.Decision.Kind != factoryPrePushUnavailable {
			t.Fatalf("cancelled decision = %+v, want prepush_unavailable", next.Decision)
		}
	})

	t.Run("stale evidence and a mutable checkout are rejected", func(t *testing.T) {
		// Evidence naming a different candidate is not this push's result.
		fx, item, worker, work, ex := prePublishPublishFixture(t, nil)
		ex.fn = func(_ context.Context, c prePublishCall) (FactoryVerificationEvidence, error) {
			ev := prePublishEvidence(c, "passed", "passed", "", 100)
			ev.HeadSHA = strings.Repeat("e", 40)
			return ev, nil
		}
		e := prePublishPublishEffect(item, worker)
		out, err := fx.Execute(context.Background(), item, e)
		if err != nil {
			t.Fatalf("stale evidence should return an outcome: %v", err)
		}
		if out.StopReason != factoryPrePushUnavailable || !out.Confirmed || !strings.Contains(out.Error, "does not match") {
			t.Fatalf("stale outcome = %+v", out)
		}
		if out.PrePush == nil || out.PrePush.Passed || out.PrePush.Evidence == nil || out.PrePush.Evidence.ExitReason != "stale_evidence" {
			t.Fatalf("stale record = %+v", out.PrePush)
		}
		if got := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch); !strings.HasPrefix(got, item.BaseSHA) {
			t.Fatalf("remote moved to %q on stale evidence", got)
		}

		// A checkout that moved after the check proved was not the candidate
		// the push would send.
		fx2, item2, worker2, work2, ex2 := prePublishPublishFixture(t, nil)
		ex2.fn = func(_ context.Context, c prePublishCall) (FactoryVerificationEvidence, error) {
			ev := prePublishEvidence(c, "passed", "passed", "", 100)
			if err := os.WriteFile(filepath.Join(work2, "moved-after-check.txt"), []byte("moved\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			gitText(t, work2, "add", "-A")
			gitText(t, work2, "commit", "-m", "moved after check")
			return ev, nil
		}
		e2 := prePublishPublishEffect(item2, worker2)
		out2, err := fx2.Execute(context.Background(), item2, e2)
		if err != nil {
			t.Fatalf("mutable checkout should return an outcome: %v", err)
		}
		if out2.StopReason != factoryPrePushUnavailable || !out2.Confirmed || !strings.Contains(out2.Error, "checkout changed") {
			t.Fatalf("mutable checkout outcome = %+v", out2)
		}
		if out2.PrePush == nil || out2.PrePush.Evidence == nil || out2.PrePush.Evidence.ExitReason != "stale_evidence" {
			t.Fatalf("mutable checkout record = %+v", out2.PrePush)
		}
		if got := gitText(t, work2, "ls-remote", "origin", "refs/heads/"+item2.Branch); !strings.HasPrefix(got, item2.BaseSHA) {
			t.Fatalf("remote moved to %q after the checkout changed", got)
		}
	})

	t.Run("first publish failure recovers without a PR or remote ref", func(t *testing.T) {
		fx, item, worker, work, ex := prePublishPublishFixture(t, func(i *FactoryItem) {
			i.PRs = nil
		})
		ex.fn = func(_ context.Context, c prePublishCall) (FactoryVerificationEvidence, error) {
			return prePublishEvidence(c, "failed", "test_failed", "FAIL: first candidate", 300), nil
		}
		e := prePublishPublishEffect(item, worker)
		out, err := fx.Execute(context.Background(), item, e)
		if err != nil {
			t.Fatalf("first publish failure: %v", err)
		}
		if out.StopReason != factoryPrePushFailed || out.HeadSHA != "" || out.TreeSHA != "" {
			t.Fatalf("first publish outcome = %+v", out)
		}
		if got := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch); !strings.HasPrefix(got, item.BaseSHA) {
			t.Fatalf("remote branch = %q, want it still at the base %s", got, item.BaseSHA)
		}
		if len(item.PRs) != 0 {
			t.Fatalf("a failed first publish invented a pull request: %+v", item.PRs)
		}

		// The same round repairs and then publishes exactly once.
		if err := os.WriteFile(filepath.Join(work, "repair.txt"), []byte("fixed\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		ex.fn = func(_ context.Context, c prePublishCall) (FactoryVerificationEvidence, error) {
			return prePublishEvidence(c, "passed", "passed", "", 300), nil
		}
		out2, err := fx.Execute(context.Background(), item, e)
		if err != nil {
			t.Fatalf("recovered first publish: %v", err)
		}
		if out2.StopReason != "" || out2.HeadSHA == "" || out2.PrePush == nil || !out2.PrePush.Passed {
			t.Fatalf("recovered outcome = %+v", out2)
		}
		if got := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch); !strings.HasPrefix(got, out2.HeadSHA) {
			t.Fatalf("remote branch = %q, want pushed head %s", got, out2.HeadSHA)
		}
		if len(item.PRs) != 0 {
			t.Fatalf("publish invented a pull request: %+v", item.PRs)
		}
	})

	t.Run("update failure rolls the merge back", func(t *testing.T) {
		ctx := context.Background()
		f := newRestackFixture(t)
		item, worker := unstackedDependent(f)
		applyPrePublishProfile(&item, f.depWork)
		ex := &scriptedPrePublish{}
		ex.fn = func(_ context.Context, c prePublishCall) (FactoryVerificationEvidence, error) {
			return prePublishEvidence(c, "failed", "test_failed", "FAIL: merged tree does not build", 400), nil
		}
		f.effects.real.prePublish = ex

		gitText(t, f.work, "checkout", "main")
		setLine(t, f.work, "line 2", "line 2 main")
		gitText(t, f.work, "commit", "-am", "main moves")
		gitText(t, f.work, "push", "origin", "main")
		mainAt := gitText(t, f.work, "rev-parse", "HEAD")

		e := FactoryEffect{ID: "update-1", Kind: "update", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, ExpectedHead: f.depAt, ExpectedBase: mainAt}
		out, err := f.effects.real.Execute(ctx, item, e)
		if err != nil {
			t.Fatalf("update with failing profile: %v", err)
		}
		if out.StopReason != factoryPrePushFailed || !out.Confirmed {
			t.Fatalf("update outcome = %+v, want prepush_failed", out)
		}
		if out.HeadSHA != "" || out.TreeSHA != "" || out.BaseSHA != "" {
			t.Fatalf("update outcome claims a push: %+v", out)
		}
		if !strings.Contains(out.Output, "FAIL: merged tree does not build") {
			t.Fatalf("update diagnostic = %q", out.Output)
		}
		if ex.count() != 1 {
			t.Fatalf("executor calls = %d, want 1", ex.count())
		}
		call := ex.last()
		if call.base != mainAt || call.head == f.depAt || call.head == "" || call.tree == "" {
			t.Fatalf("update check call = %+v, want merged candidate over target %s", call, mainAt)
		}
		if out.PrePush == nil || out.PrePush.Evidence == nil || out.PrePush.Evidence.HeadSHA != call.head || out.PrePush.Evidence.TreeSHA != call.tree || out.PrePush.Evidence.BaseSHA != mainAt {
			t.Fatalf("update evidence = %+v", out.PrePush)
		}
		if got := gitText(t, f.depWork, "rev-parse", "HEAD"); got != f.depAt {
			t.Fatalf("checkout moved to %s, want the merge undone back to %s", got, f.depAt)
		}
		if status := gitText(t, f.depWork, "status", "--porcelain", "--untracked-files=all"); status != "" {
			t.Fatalf("checkout is not clean after rollback: %q", status)
		}
		if got := f.pushed(item.Branch); got != f.depAt {
			t.Fatalf("remote moved to %q, want %s", got, f.depAt)
		}
	})

	t.Run("prior pushed head is the remote lease", func(t *testing.T) {
		fx, item, worker, work, ex := prePublishPublishFixture(t, nil)
		e1 := prePublishPublishEffect(item, worker)
		out1, err := fx.Execute(context.Background(), item, e1)
		if err != nil || out1.StopReason != "" || out1.HeadSHA == "" {
			t.Fatalf("first publish = %+v, %v", out1, err)
		}
		// The second publish's remote lease is the PR's last pushed head, not
		// the new local candidate; a mistaken lease of the candidate would make
		// Publish refuse because the remote still stands on the prior head.
		item.PRs[0].HeadSHA = out1.HeadSHA
		if err := os.WriteFile(filepath.Join(work, "second.txt"), []byte("second change\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		ex.fn = nil
		e2 := FactoryEffect{ID: "publish-2", Kind: "publish", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, Round: 1, ApprovalRevision: 1, ExpectedBase: item.BaseSHA}
		out2, err := fx.Execute(context.Background(), item, e2)
		if err != nil || out2.StopReason != "" || out2.HeadSHA == "" {
			t.Fatalf("second publish = %+v, %v", out2, err)
		}
		if out2.HeadSHA == out1.HeadSHA {
			t.Fatalf("second publish did not advance the branch: %s", out2.HeadSHA)
		}
		if got := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch); !strings.HasPrefix(got, out2.HeadSHA) {
			t.Fatalf("remote = %q, want %s", got, out2.HeadSHA)
		}

		// A remote that moved away from the recorded pushed head is refused:
		// the local candidate is never substituted for the lease.
		fx3, item3, worker3, work3, _ := prePublishPublishFixture(t, nil)
		other := filepath.Join(t.TempDir(), "other")
		origin := strings.TrimSpace(gitText(t, work3, "remote", "get-url", "origin"))
		gitText(t, "", "clone", origin, other)
		gitText(t, other, "config", "user.email", "test@example.com")
		gitText(t, other, "config", "user.name", "Test")
		gitText(t, other, "checkout", item3.Branch)
		if err := os.WriteFile(filepath.Join(other, "theirs.txt"), []byte("theirs\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitText(t, other, "add", "-A")
		gitText(t, other, "commit", "-m", "remote moved")
		gitText(t, other, "push", "origin", item3.Branch)
		moved := gitText(t, other, "rev-parse", "HEAD")
		e3 := prePublishPublishEffect(item3, worker3)
		out3, err := fx3.Execute(context.Background(), item3, e3)
		if err == nil || !strings.Contains(err.Error(), "remote branch changed from expected SHA") {
			t.Fatalf("moved remote error = %v outcome=%+v, want refusal", err, out3)
		}
		if out3.HeadSHA != "" {
			t.Fatalf("a refused lease pushed %q", out3.HeadSHA)
		}
		if got := gitText(t, work3, "ls-remote", "origin", "refs/heads/"+item3.Branch); !strings.HasPrefix(got, moved) {
			t.Fatalf("remote changed to %q, want the moved head %s untouched", got, moved)
		}
	})

	t.Run("restart keeps intent and rejects late duplicates", func(t *testing.T) {
		dir := t.TempDir()
		now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
		store, err := OpenFactoryStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		draft, err := store.Create(factoryReq(), now)
		if err != nil {
			t.Fatal(err)
		}
		worker := FactoryWorker{AgentID: "agent-1", SessionID: "s-1", Role: "implementer", SpawnEffectID: "spawn-1"}
		prof := prePublishDescriptor("/repo")
		shaped, err := store.Update(draft.ID, "shape", draft.Version, json.RawMessage(`{"shape":true}`), func(dst *FactoryItem) error {
			conf := dst.Draft.Config
			conf.PrePublishProfile = prePublishProfileName
			dst.State = "checking"
			dst.Branch = "marshal/factory/" + dst.ID
			dst.BaseSHA = "base"
			dst.Workers = []FactoryWorker{worker}
			dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "published", BaseSHA: "base"}}
			dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "published", TreeSHA: "tree"}}
			dst.Approvals = []FactoryApproval{{
				Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec,
				PlanHash: factoryApprovalHash(dst.Draft.Plan, dst.Draft.Spec, dst.Draft.EditSnapshot),
				Config:   conf, PrePublish: prof, ApprovedAt: now,
			}}
			dst.Effects = []FactoryEffect{{
				ID: "publish-1", Kind: "publish", Status: "dispatched", WorkerRole: "implementer",
				Worker: &dst.Workers[0], Round: 1, ApprovalRevision: 1, ExpectedBase: "base", ExpectedHead: "published",
			}}
			dst.History = []FactoryEvent{{At: now, Kind: "prepush_started", EffectID: "publish-1", Message: "pre-publish profile marshal-prepush requested"}}
			return nil
		}, now)
		if err != nil {
			t.Fatalf("shape journal: %v", err)
		}
		if err := store.Close(); err != nil {
			t.Fatal(err)
		}

		reopened, err := OpenFactoryStore(dir)
		if err != nil {
			t.Fatalf("reopen store: %v", err)
		}
		defer reopened.Close()
		got, err := reopened.Get(shaped.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Approvals) != 1 || got.Approvals[0].PrePublish == nil || got.Approvals[0].PrePublish.Digest != prePublishProfileDigest {
			t.Fatalf("frozen profile lost across restart: %+v", got.Approvals)
		}
		if !factoryHistoryHas(got, "prepush_started") {
			t.Fatalf("check intent lost across restart: %+v", got.History)
		}
		if len(got.Effects) != 1 || got.Effects[0].Status != "dispatched" {
			t.Fatalf("dispatched effect lost across restart: %+v", got.Effects)
		}

		// A late result from before the restart is applied once; the duplicate
		// is refused.
		ev := &FactoryVerificationEvidence{
			ItemID: got.ID, EffectID: "publish-1", ApprovalRevision: 1, Phase: "prepublish",
			Profile: prePublishProfileName, ProfileDigest: prePublishProfileDigest,
			BaseSHA: "base", HeadSHA: "candidate", TreeSHA: "tree",
			Verdict: "failed", ExitReason: "test_failed", Diagnostic: "late failure", DurationMillis: 90,
		}
		out := FactoryOutcome{
			EffectID: "publish-1", StopReason: factoryPrePushFailed, Output: "late failure", Confirmed: true,
			PrePush: &FactoryPrePush{Command: []string{"bash", "scripts/ci/prepush.sh"}, Passed: false, Evidence: ev},
		}
		next, err := CompleteFactoryEffect(got, "publish-1", out, now.Add(time.Minute))
		if err != nil {
			t.Fatalf("apply late result after restart: %v", err)
		}
		if next.State != "repairing" || next.Rounds[0].PrePush == nil || next.Rounds[0].PrePush.Evidence == nil {
			t.Fatalf("repair after restart = %+v", next)
		}
		if _, err := CompleteFactoryEffect(next, "publish-1", out, now.Add(2*time.Minute)); !errors.Is(err, ErrFactoryConflict) {
			t.Fatalf("duplicate late result error = %v, want ErrFactoryConflict", err)
		}

		// Recovery of a dispatched profile publish effect against an observation
		// proving the push did not land settles it without pushing or inventing
		// a result.
		obs := FactoryObservation{
			RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true,
			HeadSHA: "candidate", TreeSHA: "tree", RemoteHead: "published", BaseSHA: "base",
			ObservedAt: now.Add(2 * time.Minute),
		}
		fx := &loopEffects{store: reopened, observation: obs}
		c := NewFactoryController(reopened, fx, func() time.Time { return now.Add(2 * time.Minute) })
		c.admitAfterRecovery()
		if err := c.Recover(context.Background()); err != nil {
			t.Fatalf("Recover: %v", err)
		}
		settled, err := reopened.Get(got.ID)
		if err != nil {
			t.Fatal(err)
		}
		last := settled.Effects[len(settled.Effects)-1]
		if last.Status != "completed" || last.Outcome == nil || !strings.Contains(last.Outcome.Error, "publish did not land") {
			t.Fatalf("recovered effect = %+v, want a definite did-not-land outcome", last)
		}
		if len(fx.kinds()) != 0 {
			t.Fatalf("recovery executed %v, want no push or check re-run", fx.kinds())
		}
	})

	t.Run("a slow check does not block another eligible item", func(t *testing.T) {
		s, err := OpenFactoryStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer s.Close()
		if _, _, err := s.PutHostSettings(FactoryHostSettings{Lanes: 3}, ""); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 12, 16, 11, 0, 0, 0, time.UTC)
		f := &slowSchedulerEffects{
			store: s,
			obs:   FactoryObservation{BaseSHA: "base", RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true},
			gate:  newEffectGate(),
		}
		c := NewFactoryController(s, f, func() time.Time { return now })
		// createJournalItem shapes an approved item in one append, so the
		// approval history is appended, never rewritten.
		createJournalItem := func(name string, at time.Time, profile bool, shape func(*FactoryItem)) FactoryItem {
			t.Helper()
			req := factoryReq()
			req.RequestID = "create-" + name
			req.Title = name
			req.Config.TargetBranch = "main"
			draft, err := s.Create(req, at)
			if err != nil {
				t.Fatalf("create %s: %v", name, err)
			}
			item, err := s.Update(draft.ID, "shape-"+name, draft.Version, json.RawMessage(`{"shape":"`+name+`"}`), func(dst *FactoryItem) error {
				conf := dst.Draft.Config
				var frozen *FactoryPrePublishProfile
				if profile {
					conf.PrePublishProfile = prePublishProfileName
					frozen = prePublishDescriptor("/repo")
				}
				dst.State = "checking"
				dst.Branch = "marshal/factory/" + dst.ID
				dst.BaseSHA = "base"
				dst.Grants = append(dst.Grants, FactoryGrant{ID: "schedule-rounds-" + name, Reason: "test fixture", AdditionalRounds: 3, At: at})
				dst.Approvals = []FactoryApproval{{
					Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec,
					PlanHash: factoryApprovalHash(dst.Draft.Plan, dst.Draft.Spec, dst.Draft.EditSnapshot),
					Config:   conf, PrePublish: frozen, ApprovedAt: at,
				}}
				if shape != nil {
					shape(dst)
				}
				return nil
			}, at)
			if err != nil {
				t.Fatalf("shape %s: %v", name, err)
			}
			return item
		}
		alpha := createJournalItem("alpha", now, true, func(dst *FactoryItem) {
			w := FactoryWorker{AgentID: "implementer-alpha", SessionID: "session-alpha", Role: "implementer", SpawnEffectID: "spawn-alpha"}
			dst.Workers = []FactoryWorker{w}
			dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "base"}}
			dst.Effects = []FactoryEffect{{
				ID: "publish-alpha", Kind: "publish", Status: "prepared", WorkerRole: "implementer",
				Worker: &dst.Workers[0], Round: 1, ApprovalRevision: 1, ExpectedBase: "base",
			}}
		})
		beta := createJournalItem("beta", now.Add(time.Minute), false, func(dst *FactoryItem) {
			spawn := "spawn-" + dst.ID
			w := FactoryWorker{AgentID: "implementer-" + dst.ID, SessionID: "session-" + dst.ID, Role: "implementer", SpawnEffectID: spawn}
			dst.Workers = []FactoryWorker{w}
			dst.Effects = []FactoryEffect{
				{ID: spawn, Kind: "spawn", Status: "completed", WorkerRole: "implementer", Outcome: &FactoryOutcome{EffectID: spawn, Confirmed: true, Worker: &w}},
				{ID: "seed-" + dst.ID, Kind: "seed", Status: "completed", WorkerRole: "implementer"},
				{ID: "publish-" + dst.ID, Kind: "publish", Status: "completed", WorkerRole: "implementer"},
				{ID: "create-pr-" + dst.ID, Kind: "create_pr", Status: "completed", WorkerRole: "implementer"},
			}
		})
		c.admitAfterRecovery()

		var closeGate sync.Once
		releaseGate := func() { closeGate.Do(func() { close(f.gate.release) }) }
		defer releaseGate()

		done := make(chan error, 1)
		go func() { done <- c.tick(context.Background()) }()
		select {
		case err := <-done:
			if err != nil {
				t.Fatalf("tick: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("the scheduler pass blocked on the slow pre-publish check")
		}
		// The slow check has entered its executor and is held there while the
		// pass continued to beta.
		f.gate.awaitEntered(t, 1, "slow pre-publish check")
		deadline := time.Now().Add(10 * time.Second)
		progressed := false
		for time.Now().Before(deadline) {
			for _, kind := range f.kinds() {
				if kind == "implement" {
					progressed = true
				}
			}
			if progressed {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		if !progressed {
			t.Fatalf("unrelated item did not progress while the check was slow: executed %v", f.kinds())
		}
		// Beta's implement effect is visible on the journal while alpha's check
		// is still held.
		savedBeta, err := s.Get(beta.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(savedBeta.Effects) == 0 || savedBeta.Effects[len(savedBeta.Effects)-1].Kind != "implement" {
			t.Fatalf("beta effects = %+v, want its implement to have been dispatched", savedBeta.Effects)
		}
		savedAlpha, err := s.Get(alpha.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got := savedAlpha.Effects[len(savedAlpha.Effects)-1]; got.Status != "dispatched" {
			t.Fatalf("alpha effect = %+v, want dispatched while the check runs", got)
		}

		releaseGate()
		deadline = time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			cur, err := s.Get(alpha.ID)
			if err == nil && len(cur.Effects) > 0 && cur.Effects[len(cur.Effects)-1].Status == "completed" {
				if cur.Effects[len(cur.Effects)-1].Outcome == nil {
					t.Fatal("alpha completed without an outcome")
				}
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("alpha's slow check never settled after release")
	})
}

// TestFactoryPrePublishLegacyCommandCompatibility proves an approval that
// selects no profile keeps its configured command check's existing behavior:
// the command runs, the record carries the command and no profile evidence, no
// profile intent event is written, and a pass pushes exactly as before.
func TestFactoryPrePublishLegacyCommandCompatibility(t *testing.T) {
	t.Run("legacy failure", func(t *testing.T) {
		fx, item, worker, work := prepushPublishFixture(t)
		item.Approvals[0].Revision = 1
		script := filepath.Join(t.TempDir(), "legacy.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\necho LEGACY_FAILURE\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		item.Approvals[0].Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{script}}
		item.Approvals[0].Config.PrePublishProfile = ""
		item.Approvals[0].PrePublish = nil
		if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("work\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		e := prePublishPublishEffect(item, worker)
		if factoryPrePublishProfileSelected(item) {
			t.Fatal("legacy item selected a profile")
		}
		if ev := factoryPrePublishIntentEvent(item, e, time.Now().UTC()); ev != nil {
			t.Fatalf("legacy command wrote profile intent: %+v", ev)
		}
		out, err := fx.Execute(context.Background(), item, e)
		if err != nil {
			t.Fatalf("legacy failure: %v", err)
		}
		if out.StopReason != factoryPrePushFailed || !out.Confirmed || !strings.Contains(out.Output, "LEGACY_FAILURE") {
			t.Fatalf("legacy outcome = %+v", out)
		}
		if out.PrePush == nil || out.PrePush.Passed || out.PrePush.Evidence != nil || len(out.PrePush.Command) != 1 || out.PrePush.Command[0] != script {
			t.Fatalf("legacy pre-push record = %+v", out.PrePush)
		}
		if got := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch); !strings.HasPrefix(got, item.BaseSHA) {
			t.Fatalf("legacy failure pushed: %q", got)
		}
	})

	t.Run("legacy pass", func(t *testing.T) {
		fx, item, worker, work := prepushPublishFixture(t)
		item.Approvals[0].Revision = 1
		script := filepath.Join(t.TempDir(), "legacy.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		item.Approvals[0].Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{script}}
		if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("work\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		e := prePublishPublishEffect(item, worker)
		out, err := fx.Execute(context.Background(), item, e)
		if err != nil || out.StopReason != "" || out.HeadSHA == "" {
			t.Fatalf("legacy pass = %+v %v", out, err)
		}
		if out.PrePush == nil || !out.PrePush.Passed || out.PrePush.Evidence != nil {
			t.Fatalf("legacy pass record = %+v", out.PrePush)
		}
		if got := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch); !strings.HasPrefix(got, out.HeadSHA) {
			t.Fatalf("legacy pass remote = %q, want %s", got, out.HeadSHA)
		}
	})

	t.Run("legacy nonzero status stays a failure", func(t *testing.T) {
		// A legacy command's nonzero exit status, including the statuses the
		// shipped script now reserves for typed results under the isolated
		// runner, keeps its original meaning: prepush_failed, never
		// prepush_unavailable.
		for _, code := range []string{"2", "3"} {
			fx, item, worker, work := prepushPublishFixture(t)
			item.Approvals[0].Revision = 1
			script := filepath.Join(t.TempDir(), "legacy.sh")
			if err := os.WriteFile(script, []byte("#!/bin/sh\nexit "+code+"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			item.Approvals[0].Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{script}}
			item.Approvals[0].Config.PrePublishProfile = ""
			item.Approvals[0].PrePublish = nil
			if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("work\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := fx.Execute(context.Background(), item, prePublishPublishEffect(item, worker))
			if err != nil {
				t.Fatalf("legacy exit %s: %v", code, err)
			}
			if out.StopReason != factoryPrePushFailed || !out.Confirmed {
				t.Fatalf("legacy exit %s outcome = %+v, want prepush_failed", code, out)
			}
		}
	})
}
