package bridge

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// writeExecutable writes body as an executable file name inside dir.
func writeExecutable(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// prepushScript writes an executable check script into dir and answers the
// configuration that names it, relative to the checkout as a project would.
func prepushScript(t *testing.T, dir, name, body string) *FactoryPrePushCheck {
	t.Helper()
	writeExecutable(t, dir, name, body)
	return &FactoryPrePushCheck{Command: []string{name}}
}

// prepushItem is an item whose latest round's publish effect is the one about to
// complete, so a pre-push outcome has a round to be recorded on.
func prepushItem(check *FactoryPrePushCheck) FactoryItem {
	i := loopItem()
	i.State = "checking"
	i.Workers = []FactoryWorker{{AgentID: "worker", SessionID: "session", Role: "implementer", SpawnEffectID: "spawn"}}
	i.PRs = []FactoryPR{{Number: 1, HeadRef: i.Branch, BaseRef: "main", HeadSHA: "old", State: "open", Draft: true}}
	i.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, ImplementEffectID: "implement-1", BaseSHA: "base", HeadSHA: "head", StartedAt: time.Now().UTC()}}
	i.Approvals[0].Config.PrePushCheck = check
	i.Effects = []FactoryEffect{{ID: "publish-1", Kind: "publish", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedBase: "base"}}
	return i
}

// TestPrePushCheckConfigValidates: a check a project could not run as stated is
// refused where it is written, not discovered at publish time.
func TestPrePushCheckConfigValidates(t *testing.T) {
	cases := []struct {
		name  string
		check *FactoryPrePushCheck
		field string
	}{
		{"an empty command list", &FactoryPrePushCheck{}, "config.prePushCheck.command"},
		{"an empty program", &FactoryPrePushCheck{Command: []string{"  "}}, "config.prePushCheck.command"},
		{"a timeout past the ceiling", &FactoryPrePushCheck{Command: []string{"check.sh"}, TimeoutSeconds: factoryPrePushMaxTimeout + 1}, "config.prePushCheck.timeoutSeconds"},
		{"a negative timeout", &FactoryPrePushCheck{Command: []string{"check.sh"}, TimeoutSeconds: -1}, "config.prePushCheck.timeoutSeconds"},
		{"a relative program that leaves the checkout", &FactoryPrePushCheck{Command: []string{"../deploy.sh"}}, "config.prePushCheck.command"},
		{"a relative program two levels out", &FactoryPrePushCheck{Command: []string{"scripts/../../deploy.sh"}}, "config.prePushCheck.command"},
		{"an environment entry carrying a value", &FactoryPrePushCheck{Command: []string{"check.sh"}, Env: []string{"TOKEN=secret"}}, "config.prePushCheck.env"},
		{"an empty environment name", &FactoryPrePushCheck{Command: []string{"check.sh"}, Env: []string{" "}}, "config.prePushCheck.env"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := factoryReq()
			req.Config.PrePushCheck = tc.check
			err := factoryNormalize(&req)
			if err == nil {
				t.Fatalf("%s was accepted", tc.name)
			}
			refusal, ok := factoryRefusalOf(err)
			if !ok || refusal.Field != tc.field {
				t.Fatalf("refusal = %v, want field %s", err, tc.field)
			}
		})
	}
	// The forms that are valid are accepted, and an absent check stays absent.
	for _, ok := range []*FactoryPrePushCheck{
		nil,
		{Command: []string{"scripts/ci/prepush.sh"}},
		{Command: []string{"scripts/ci/prepush.sh"}, TimeoutSeconds: factoryPrePushMaxTimeout, Env: []string{"CI"}},
		{Command: []string{"/usr/local/bin/check"}},
	} {
		req := factoryReq()
		req.Config.PrePushCheck = ok
		if err := factoryNormalize(&req); err != nil {
			t.Fatalf("a valid check was refused: %v", err)
		}
	}
}

// TestNoPrePushCheckPublishesAsToday: an item whose project names no check runs
// nothing before its push, and its round records no check.
func TestNoPrePushCheckPublishesAsToday(t *testing.T) {
	now := time.Now().UTC()
	i := prepushItem(nil)
	if got := factoryPrePushCheckConfig(i); got != nil {
		t.Fatalf("an item with no configured check answered one: %+v", got)
	}
	// The runner answers nothing at all for a nil check, so the publish path has
	// nothing to run and no outcome to record.
	if res := factoryRunPrePushCheck(context.Background(), t.TempDir(), nil, "base"); res.Ran || res.Passed || res.Unrunnable {
		t.Fatalf("a nil check ran: %+v", res)
	}
	out := FactoryOutcome{EffectID: "publish-1", HeadSHA: "head", TreeSHA: "tree", Confirmed: true}
	next, err := CompleteFactoryEffect(i, "publish-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	if r := next.Rounds[len(next.Rounds)-1]; r.PrePush != nil {
		t.Fatalf("a round with no check recorded one: %+v", r.PrePush)
	}
	if next.State != "checking" {
		t.Fatalf("state = %q, want the publish to wait on checks as it always did", next.State)
	}
}

// TestPassingPrePushCheckPushes: a check that passes lets the publish go on and
// the round records that it ran, what it cost, and that it passed.
func TestPassingPrePushCheckPushes(t *testing.T) {
	now := time.Now().UTC()
	dir := t.TempDir()
	check := prepushScript(t, dir, "check.sh", "#!/bin/sh\nexit 0\n")
	i := prepushItem(check)
	res := factoryRunPrePushCheck(context.Background(), dir, check, "base")
	if !res.Ran || !res.Passed || res.Unrunnable {
		t.Fatalf("a passing check answered %+v", res)
	}
	out := FactoryOutcome{
		EffectID:  "publish-1",
		HeadSHA:   "head",
		TreeSHA:   "tree",
		Confirmed: true,
		PrePush:   &FactoryPrePush{Command: check.Command, DurationMillis: res.Duration.Milliseconds(), Passed: true},
	}
	next, err := CompleteFactoryEffect(i, "publish-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	r := next.Rounds[len(next.Rounds)-1]
	if r.PrePush == nil || !r.PrePush.Passed {
		t.Fatalf("the round did not record the passing check: %+v", r.PrePush)
	}
	if r.HeadSHA != "head" {
		t.Fatalf("round head = %q, want the published head", r.HeadSHA)
	}
	if next.State != "checking" {
		t.Fatalf("state = %q, want checking", next.State)
	}
	// A pass reaches the item's timeline as well, so the record says a check ran
	// and what it cost, not only that one failed (design C4, decision 6).
	passed := false
	for _, ev := range next.History {
		if ev.Kind != "prepush_passed" || ev.EffectID != "publish-1" {
			continue
		}
		if !strings.Contains(ev.Message, "check.sh") || !strings.Contains(ev.Message, "passed in") {
			t.Fatalf("the passing check's entry = %q, want the command and its duration", ev.Message)
		}
		passed = true
	}
	if !passed {
		t.Fatalf("a passing check left no prepush_passed entry: %+v", next.History)
	}
}

// TestFailingPrePushCheckPushesNothing: a check that fails ends the publish with
// the documented stop, carries the output, and moves the round nowhere.
func TestFailingPrePushCheckPushesNothing(t *testing.T) {
	now := time.Now().UTC()
	dir := t.TempDir()
	check := prepushScript(t, dir, "check.sh", "#!/bin/sh\necho 'FAIL: TestThing'\nexit 1\n")
	i := prepushItem(check)
	res := factoryRunPrePushCheck(context.Background(), dir, check, "base")
	if !res.Ran || res.Passed || res.Unrunnable {
		t.Fatalf("a failing check answered %+v", res)
	}
	if !strings.Contains(res.Output, "FAIL: TestThing") {
		t.Fatalf("the failure output was lost: %q", res.Output)
	}
	out := FactoryOutcome{EffectID: "publish-1", StopReason: factoryPrePushFailed, Output: res.Output, Confirmed: true, PrePush: &FactoryPrePush{Command: check.Command, Passed: false}}
	next, err := CompleteFactoryEffect(i, "publish-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	// Nothing was pushed: the round keeps the head it had, and the item is back
	// in the implementer's hands rather than waiting on checks.
	r := next.Rounds[len(next.Rounds)-1]
	if r.HeadSHA != "head" {
		t.Fatalf("round head = %q, want the unpublished head unchanged", r.HeadSHA)
	}
	if r.TreeSHA != "" {
		t.Fatalf("round tree = %q, want no tree recorded for a push that never happened", r.TreeSHA)
	}
	if r.PrePush == nil || r.PrePush.Passed || r.PrePush.Failures != 1 {
		t.Fatalf("the round did not record the failed check: %+v", r.PrePush)
	}
	if next.State != "repairing" {
		t.Fatalf("state = %q, want repairing", next.State)
	}
	if next.Decision != nil {
		t.Fatalf("one failure raised a decision: %+v", next.Decision)
	}
}

// TestPrePushCheckTimeoutIsAFailure: a check that runs past its bound is
// reported as a failure and never as a pass.
func TestPrePushCheckTimeoutIsAFailure(t *testing.T) {
	dir := t.TempDir()
	check := &FactoryPrePushCheck{Command: []string{"slow.sh"}, TimeoutSeconds: 1}
	writeExecutable(t, dir, "slow.sh", "#!/bin/sh\nsleep 30\n")
	res := factoryRunPrePushCheck(context.Background(), dir, check, "base")
	if res.Passed {
		t.Fatal("a timed-out check was reported as a pass")
	}
	if !res.Ran || res.Unrunnable {
		t.Fatalf("a timed-out check answered %+v, want a run that failed", res)
	}
	if !strings.Contains(res.Output, "did not finish within its timeout") {
		t.Fatalf("the timeout was not reported: %q", res.Output)
	}
	// The bound has to hold for what the script started, not just the script:
	// `sleep 30` is a grandchild, and a kill of the direct child alone would
	// leave it holding the output pipe for the full thirty seconds.
	if res.Duration > 10*time.Second {
		t.Fatalf("a one-second check took %s: the kill did not reach what the script started", res.Duration)
	}
}

// TestPrePushCheckSeesTheBase: the command runs in the checkout with the base
// the round stands on in MARSHAL_CHECK_BASE, which is what lets a project point
// the check at a diff of its own.
func TestPrePushCheckSeesTheBase(t *testing.T) {
	dir := t.TempDir()
	check := &FactoryPrePushCheck{Command: []string{"base.sh"}, Env: []string{"MARSHAL_PREPUSH_TEST_MARKER"}}
	writeExecutable(t, dir, "base.sh", "#!/bin/sh\necho \"base=$MARSHAL_CHECK_BASE\"\necho \"marker=$MARSHAL_PREPUSH_TEST_MARKER\"\n")
	t.Setenv("MARSHAL_PREPUSH_TEST_MARKER", "from-the-host")
	res := factoryRunPrePushCheck(context.Background(), dir, check, "round-base-sha")
	if !res.Ran || !res.Passed {
		t.Fatalf("the check did not run: %+v", res)
	}
	if res.Output != "" {
		// A passing check discards its output; read it back through a failing
		// one, which is the same run path.
		t.Fatalf("a passing check carried output: %q", res.Output)
	}
	writeExecutable(t, dir, "base.sh", "#!/bin/sh\necho \"base=$MARSHAL_CHECK_BASE\"\necho \"marker=$MARSHAL_PREPUSH_TEST_MARKER\"\nexit 1\n")
	res = factoryRunPrePushCheck(context.Background(), dir, check, "round-base-sha")
	if !strings.Contains(res.Output, "base=round-base-sha") {
		t.Fatalf("MARSHAL_CHECK_BASE was %q", res.Output)
	}
	// A name the project states is read from the host's own environment.
	if !strings.Contains(res.Output, "marker=from-the-host") {
		t.Fatalf("a stated environment variable did not reach the check: %q", res.Output)
	}
}

// TestPrePushCheckDropsTypedEnvMarker: a legacy configured check never inherits
// the isolated verification runner's typed-result marker, even when the daemon
// itself runs with it set; the compatibility guarantee cannot rest on the
// daemon's ambient environment.
func TestPrePushCheckDropsTypedEnvMarker(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MARSHAL_VERIFY_TYPED", "1")
	writeExecutable(t, dir, "env.sh", "#!/bin/sh\nif [ -n \"${MARSHAL_VERIFY_TYPED:-}\" ]; then echo \"typed=$MARSHAL_VERIFY_TYPED\" >&2; exit 3; fi\necho \"no-typed-marker\"\nexit 0\n")
	for _, names := range [][]string{nil, {"MARSHAL_VERIFY_TYPED"}} {
		check := &FactoryPrePushCheck{Command: []string{"env.sh"}, Env: names}
		res := factoryRunPrePushCheck(context.Background(), dir, check, "round-base-sha")
		if !res.Ran || !res.Passed {
			t.Fatalf("legacy check with env %v saw the typed marker: %+v", names, res)
		}
	}
	for _, entry := range factoryPrePushEnv([]string{"MARSHAL_VERIFY_TYPED"}, "base-sha") {
		if strings.HasPrefix(entry, "MARSHAL_VERIFY_TYPED=") {
			t.Fatalf("legacy check environment carried the typed marker: %q", entry)
		}
	}
}

// TestPrePushFailureResumesTheImplementerInTheSameRound: the implementer answers
// the check in the round it is already in, and no new round is opened.
func TestPrePushFailureResumesTheImplementerInTheSameRound(t *testing.T) {
	now := time.Now().UTC()
	i := prepushItem(&FactoryPrePushCheck{Command: []string{"check.sh"}})
	i.Effects[len(i.Effects)-1].Status = "completed"
	i.Effects[len(i.Effects)-1].Outcome = &FactoryOutcome{EffectID: "publish-1", StopReason: factoryPrePushFailed, Output: "boom", Confirmed: true}
	i.Rounds[0].PrePush = &FactoryPrePush{Command: []string{"check.sh"}, Passed: false, Failures: 1}
	next, e, err := AdvanceFactory(i, FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, HeadSHA: "head", TreeSHA: "tree", BaseSHA: "base", ObservedAt: now}, now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" {
		t.Fatalf("a failed pre-push check derived %+v, want an implement", e)
	}
	if len(next.Rounds) != 1 {
		t.Fatalf("rounds = %d, want the same round and no new one", len(next.Rounds))
	}
	if e.Round != 1 {
		t.Fatalf("the repair stands on round %d, want round 1", e.Round)
	}
	if next.State != "repairing" {
		t.Fatalf("state = %q, want repairing", next.State)
	}
}

// TestThirdPrePushFailureRaisesADecision: three failures in a row on one round
// stop the item for a person rather than spending another repair.
func TestThirdPrePushFailureRaisesADecision(t *testing.T) {
	now := time.Now().UTC()
	i := prepushItem(&FactoryPrePushCheck{Command: []string{"check.sh"}})
	i.Rounds[0].PrePush = &FactoryPrePush{Command: []string{"check.sh"}, Passed: false, Failures: 2}
	out := FactoryOutcome{EffectID: "publish-1", StopReason: factoryPrePushFailed, Output: "boom", Confirmed: true, PrePush: &FactoryPrePush{Command: []string{"check.sh"}, Passed: false}}
	next, err := CompleteFactoryEffect(i, "publish-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision == nil || next.Decision.Kind != "prepush_failed" {
		t.Fatalf("decision = %+v, want prepush_failed", next.Decision)
	}
	if next.State != "needs_input" {
		t.Fatalf("state = %q, want needs_input", next.State)
	}
	if got := next.Rounds[0].PrePush.Failures; got != 3 {
		t.Fatalf("failures = %d, want 3", got)
	}
}

// TestMissingPrePushCommandIsADecision: a check that cannot run at all is the
// host's problem, so the implementer is not asked to fix it.
func TestMissingPrePushCommandIsADecision(t *testing.T) {
	now := time.Now().UTC()
	dir := t.TempDir()
	check := &FactoryPrePushCheck{Command: []string{"not-there.sh"}}
	i := prepushItem(check)
	res := factoryRunPrePushCheck(context.Background(), dir, check, "base")
	if !res.Unrunnable {
		t.Fatalf("a missing command answered %+v, want unrunnable", res)
	}
	out := FactoryOutcome{EffectID: "publish-1", StopReason: factoryPrePushUnavailable, Error: res.Reason, Confirmed: true}
	next, err := CompleteFactoryEffect(i, "publish-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision == nil || next.Decision.Kind != "prepush_unavailable" {
		t.Fatalf("decision = %+v, want prepush_unavailable", next.Decision)
	}
	if next.State != "needs_input" {
		t.Fatalf("state = %q, want needs_input", next.State)
	}
}

// TestPrePushFailureReachesTheImplementer: the repair turn's prompt names the
// command and its output, in the same shape a CI failure has.
func TestPrePushFailureReachesTheImplementer(t *testing.T) {
	i := prepushItem(&FactoryPrePushCheck{Command: []string{"scripts/ci/prepush.sh"}})
	i.Effects[len(i.Effects)-1].Status = "completed"
	i.Effects[len(i.Effects)-1].Outcome = &FactoryOutcome{
		EffectID:   "publish-1",
		StopReason: factoryPrePushFailed,
		Output:     "FAIL: TestThing",
		Confirmed:  true,
		PrePush:    &FactoryPrePush{Command: []string{"scripts/ci/prepush.sh"}, Passed: false},
	}
	i.Effects = append(i.Effects, FactoryEffect{ID: "implement-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1})
	prompt, err := BuildFactoryPrompt(i, i.Effects[len(i.Effects)-1])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Pre-push check failure scripts/ci/prepush.sh") {
		t.Fatalf("the prompt does not name the check:\n%s", prompt)
	}
	if !strings.Contains(prompt, "FAIL: TestThing") {
		t.Fatalf("the prompt does not carry the output:\n%s", prompt)
	}
	if !strings.Contains(prompt, "nothing was pushed") {
		t.Fatalf("the prompt does not say nothing was pushed:\n%s", prompt)
	}
}

// prepushUpdateItem is an item whose update is the step about to complete, so a
// pre-push outcome has a round to be recorded on and a target merge to name.
func prepushUpdateItem(check *FactoryPrePushCheck) FactoryItem {
	i := prepushItem(check)
	i.Effects = []FactoryEffect{{ID: "update-1", Kind: "update", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, ExpectedHead: "head", ExpectedBase: "main-2"}}
	return i
}

// updateObservation is what the scheduler sees while the implementer's update is
// the item's newest step.
func updateObservation(now time.Time) FactoryObservation {
	return FactoryObservation{RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true, HeadSHA: "head", TreeSHA: "tree", BaseSHA: "base", ObservedAt: now}
}

// TestUpdatePrePushCheckStopsTheMerge drives the update effect against real git:
// the target's head merges cleanly, the project's check fails on the merged
// tree, and nothing is pushed — the merge is undone, so the checkout is exactly
// where the round left it.
func TestUpdatePrePushCheckStopsTheMerge(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	item, worker := unstackedDependent(f)

	// Main moves on in a line the dependent never touched, so the merge is clean
	// and only the check can stop it.
	gitText(t, f.work, "checkout", "main")
	setLine(t, f.work, "line 2", "line 2 main")
	gitText(t, f.work, "commit", "-am", "main moves")
	gitText(t, f.work, "push", "origin", "main")
	mainAt := gitText(t, f.work, "rev-parse", "HEAD")

	// The check lives outside the checkout: a script written into it would make
	// the tree dirty and the update would refuse before merging anything.
	script := filepath.Join(t.TempDir(), "check.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'FAIL: the merge does not build'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	item.Approvals[0].Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{script}}

	e := FactoryEffect{ID: "update-1", Kind: "update", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, ExpectedHead: f.depAt, ExpectedBase: mainAt}
	out, err := f.effects.real.Execute(ctx, item, e)
	if err != nil {
		t.Fatalf("update stopped by its check: %v", err)
	}
	if out.StopReason != factoryPrePushFailed || !out.Confirmed {
		t.Fatalf("outcome %+v, want a pre-push failure", out)
	}
	if out.HeadSHA != "" || out.BaseSHA != "" || out.TreeSHA != "" {
		t.Fatalf("outcome %+v claims a push that never happened", out)
	}
	if out.PrePush == nil || out.PrePush.Passed {
		t.Fatalf("the round's record %+v, want a failed check", out.PrePush)
	}
	if !strings.Contains(out.Output, "FAIL: the merge does not build") {
		t.Fatalf("the failure's output was lost: %q", out.Output)
	}
	// Nothing reached the remote, and the merge the factory made was undone.
	if got := f.pushed(item.Branch); got != f.depAt {
		t.Fatalf("the branch was pushed to %q, want it where it was", got)
	}
	if got := gitText(t, f.depWork, "rev-parse", "HEAD"); got != f.depAt {
		t.Fatalf("the checkout moved to %s, want the published head %s", got, f.depAt)
	}
	if status := gitText(t, f.depWork, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("the checkout is not clean: %q", status)
	}
}

// TestPrePushCheckOutputIsBounded: a check that floods its output is captured
// through a bounded tail, so a long check from a noisy project cannot grow the
// bridge's memory — while the tail the outcome carries is still the end of the
// output, which is where a failure says what went wrong.
func TestPrePushCheckOutputIsBounded(t *testing.T) {
	dir := t.TempDir()
	// ~2 MiB of output, with markers at both ends: only the end may survive.
	body := "#!/bin/sh\n" +
		"echo START-MARKER\n" +
		"i=0\n" +
		"while [ $i -lt 20000 ]; do printf 'aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa%05d\\n' $i; i=$((i+1)); done\n" +
		"echo END-MARKER\n" +
		"exit 1\n"
	check := prepushScript(t, dir, "check.sh", body)
	res := factoryRunPrePushCheck(context.Background(), dir, check, "base")
	if res.Ran != true || res.Passed {
		t.Fatalf("a flooding check answered %+v", res)
	}
	if len(res.Output) > factoryPrePushOutputLimit {
		t.Fatalf("the output is %d bytes, want at most %d", len(res.Output), factoryPrePushOutputLimit)
	}
	if !strings.Contains(res.Output, "END-MARKER") {
		t.Fatalf("the tail of the output was lost: %q", res.Output[max(0, len(res.Output)-120):])
	}
	if strings.Contains(res.Output, "START-MARKER") {
		t.Fatalf("the window kept the beginning of a flooding output: %q", res.Output[:120])
	}
}

// TestPrePushOutputKeepsTheTail: the window holds the most recent bytes, and a
// single write larger than the whole window keeps only its end.
func TestPrePushOutputKeepsTheTail(t *testing.T) {
	o := newPrePushOutput(10)
	for _, chunk := range []string{"abc", "defgh", "ijklm"} {
		if _, err := o.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	if got := o.text(); got != "defghijklm" {
		t.Fatalf("window = %q, want the last ten bytes", got)
	}
	if _, err := o.Write([]byte("0123456789abcdef")); err != nil {
		t.Fatal(err)
	}
	if got := o.text(); got != "6789abcdef" {
		t.Fatalf("window = %q, want the end of the oversized write", got)
	}
	if got := len(o.buf); got > 10 {
		t.Fatalf("the window holds %d bytes, want at most 10", got)
	}
}

// TestPrePushCheckRuntimeBackstops: the two things ingest refuses are refused
// here too, for a journal that did not come through validation. A check with no
// command cannot run at all — a person's question, not the implementer's — and a
// bound past the ceiling still bounds the run.
func TestPrePushCheckRuntimeBackstops(t *testing.T) {
	noCommand := factoryRunPrePushCheck(context.Background(), t.TempDir(), &FactoryPrePushCheck{}, "base")
	if !noCommand.Unrunnable || noCommand.Ran {
		t.Fatalf("an empty command at run time answered %+v, want unrunnable", noCommand)
	}
	if !strings.Contains(noCommand.Reason, "names no command") {
		t.Fatalf("reason = %q, want it to name the missing command", noCommand.Reason)
	}
	// The ceiling is re-applied rather than trusted, so a hand-edited journal
	// cannot ask for a check that runs for a day.
	over := factoryPrePushTimeout(&FactoryPrePushCheck{Command: []string{"check.sh"}, TimeoutSeconds: factoryPrePushMaxTimeout * 10})
	if want := time.Duration(factoryPrePushMaxTimeout) * time.Second; over != want {
		t.Fatalf("timeout = %s, want it held at the ceiling %s", over, want)
	}
	if got, want := factoryPrePushTimeout(&FactoryPrePushCheck{Command: []string{"check.sh"}}), time.Duration(factoryPrePushDefaultTimeout)*time.Second; got != want {
		t.Fatalf("timeout = %s, want the default %s", got, want)
	}
}

// TestUpdatePrePushCheckLeavesNoArtifacts: a check that writes into the checkout
// — a coverage file, a log — before failing must not stop the merge being undone,
// and must not turn the check's own failure into an uncertain effect that says
// the head was not restored.
func TestUpdatePrePushCheckLeavesNoArtifacts(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	item, worker := unstackedDependent(f)

	gitText(t, f.work, "checkout", "main")
	setLine(t, f.work, "line 2", "line 2 main")
	gitText(t, f.work, "commit", "-am", "main moves")
	gitText(t, f.work, "push", "origin", "main")
	mainAt := gitText(t, f.work, "rev-parse", "HEAD")

	// The script itself lives outside the checkout, but it writes inside it, which
	// is what a real check does with its coverage and log files.
	script := filepath.Join(t.TempDir(), "check.sh")
	body := "#!/bin/sh\necho 'coverage: what the check wrote' > coverage.out\nmkdir -p check-logs\necho log > check-logs/run.log\necho 'FAIL: the merge does not build'\nexit 1\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	item.Approvals[0].Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{script}}

	e := FactoryEffect{ID: "update-1", Kind: "update", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, ExpectedHead: f.depAt, ExpectedBase: mainAt}
	out, err := f.effects.real.Execute(ctx, item, e)
	if err != nil {
		t.Fatalf("artifacts left by the check broke the undo: %v", err)
	}
	if out.StopReason != factoryPrePushFailed || !out.Confirmed {
		t.Fatalf("outcome %+v, want the check's own failure", out)
	}
	if !strings.Contains(out.Output, "FAIL: the merge does not build") {
		t.Fatalf("the check's output was replaced by an undo complaint: %q", out.Output)
	}
	if got := f.pushed(item.Branch); got != f.depAt {
		t.Fatalf("the branch was pushed to %q, want it where it was", got)
	}
	if got := gitText(t, f.depWork, "rev-parse", "HEAD"); got != f.depAt {
		t.Fatalf("the checkout moved to %s, want the published head %s", got, f.depAt)
	}
	if status := gitText(t, f.depWork, "status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Fatalf("the check's files were left behind: %q", status)
	}
}

// TestUpdatePrePushCheckSeesTheTarget: the check runs on the merged tree with the
// target commit — not the round's old base — in MARSHAL_CHECK_BASE, which is what
// lets a project diff the merge it is about to push.
func TestUpdatePrePushCheckSeesTheTarget(t *testing.T) {
	ctx := context.Background()
	f := newRestackFixture(t)
	item, worker := unstackedDependent(f)

	gitText(t, f.work, "checkout", "main")
	setLine(t, f.work, "line 2", "line 2 main")
	gitText(t, f.work, "commit", "-am", "main moves")
	gitText(t, f.work, "push", "origin", "main")
	mainAt := gitText(t, f.work, "rev-parse", "HEAD")

	dir := t.TempDir()
	baseFile := filepath.Join(dir, "base.txt")
	script := filepath.Join(dir, "check.sh")
	body := "#!/bin/sh\necho \"$MARSHAL_CHECK_BASE\" > " + baseFile + "\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	item.Approvals[0].Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{script}}

	e := FactoryEffect{ID: "update-1", Kind: "update", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, ExpectedHead: f.depAt, ExpectedBase: mainAt}
	out, err := f.effects.real.Execute(ctx, item, e)
	if err != nil || out.Error != "" {
		t.Fatalf("a passing update check: %v (%s)", err, out.Error)
	}
	if out.BaseSHA != mainAt || out.HeadSHA == "" {
		t.Fatalf("outcome %+v, want the merge of %s pushed", out, mainAt)
	}
	got, err := os.ReadFile(baseFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(got)) != mainAt {
		t.Fatalf("MARSHAL_CHECK_BASE = %q, want the target %s", strings.TrimSpace(string(got)), mainAt)
	}
	if out.PrePush == nil || !out.PrePush.Passed {
		t.Fatalf("the round's record %+v, want a passing check", out.PrePush)
	}
}

// TestUpdatePrePushPassIsRecorded: a check that passes on the merged tree is part
// of the round and of the item's timeline, exactly as it is after a publish.
func TestUpdatePrePushPassIsRecorded(t *testing.T) {
	now := time.Now().UTC()
	check := &FactoryPrePushCheck{Command: []string{"scripts/ci/prepush.sh"}}
	i := prepushUpdateItem(check)
	out := FactoryOutcome{EffectID: "update-1", BaseSHA: "main-2", HeadSHA: "merged", TreeSHA: "tree", Confirmed: true,
		PrePush: &FactoryPrePush{Command: check.Command, DurationMillis: 1500, Passed: true}}
	next, err := CompleteFactoryEffect(i, "update-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	r := next.Rounds[len(next.Rounds)-1]
	if r.PrePush == nil || !r.PrePush.Passed || r.PrePush.Failures != 0 {
		t.Fatalf("the round did not record the passing check: %+v", r.PrePush)
	}
	if r.BaseSHA != "main-2" || r.HeadSHA != "merged" {
		t.Fatalf("round = %+v, want the merge recorded", r)
	}
	if next.State != "checking" {
		t.Fatalf("state = %q, want checking", next.State)
	}
	found := false
	for _, ev := range next.History {
		if ev.Kind == "prepush_passed" && ev.EffectID == "update-1" && strings.Contains(ev.Message, "passed in") {
			found = true
		}
	}
	if !found {
		t.Fatalf("a passing update check left no prepush_passed entry: %+v", next.History)
	}
}

// TestUpdatePrePushFailureResumesTheImplementerInTheSameRound: the check failed on
// the merge, so nothing was pushed and the implementer answers it in the round it
// is already in.
func TestUpdatePrePushFailureResumesTheImplementerInTheSameRound(t *testing.T) {
	now := time.Now().UTC()
	i := prepushUpdateItem(&FactoryPrePushCheck{Command: []string{"check.sh"}})
	i.Effects[0].Status = "completed"
	i.Effects[0].Outcome = &FactoryOutcome{EffectID: "update-1", StopReason: factoryPrePushFailed, Output: "boom", Confirmed: true}
	i.Rounds[0].PrePush = &FactoryPrePush{Command: []string{"check.sh"}, Passed: false, Failures: 1}
	next, e, err := AdvanceFactory(i, updateObservation(now), now)
	if err != nil {
		t.Fatal(err)
	}
	if e == nil || e.Kind != "implement" || e.WorkerRole != "implementer" {
		t.Fatalf("a failed update check derived %+v, want an implement", e)
	}
	if e.Round != 1 || len(next.Rounds) != 1 {
		t.Fatalf("round = %d with %d rounds, want the same round and no new one", e.Round, len(next.Rounds))
	}
	if next.State != "repairing" {
		t.Fatalf("state = %q, want repairing", next.State)
	}
}

// TestThirdUpdatePrePushFailureRaisesADecision: three failures in a row on one
// round stop the item for a person, whichever push they came from.
func TestThirdUpdatePrePushFailureRaisesADecision(t *testing.T) {
	now := time.Now().UTC()
	i := prepushUpdateItem(&FactoryPrePushCheck{Command: []string{"check.sh"}})
	i.Rounds[0].PrePush = &FactoryPrePush{Command: []string{"check.sh"}, Passed: false, Failures: 2}
	out := FactoryOutcome{EffectID: "update-1", StopReason: factoryPrePushFailed, Output: "boom", Confirmed: true,
		PrePush: &FactoryPrePush{Command: []string{"check.sh"}, Passed: false}}
	next, err := CompleteFactoryEffect(i, "update-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision == nil || next.Decision.Kind != "prepush_failed" {
		t.Fatalf("decision = %+v, want prepush_failed", next.Decision)
	}
	if next.State != "needs_input" {
		t.Fatalf("state = %q, want needs_input", next.State)
	}
	if got := next.Rounds[0].PrePush.Failures; got != 3 {
		t.Fatalf("failures = %d, want 3", got)
	}
}

// TestMissingUpdatePrePushCommandIsADecision: a check that cannot run on the
// merged tree is the host's problem, so the implementer is not asked to fix it.
func TestMissingUpdatePrePushCommandIsADecision(t *testing.T) {
	now := time.Now().UTC()
	i := prepushUpdateItem(&FactoryPrePushCheck{Command: []string{"not-there.sh"}})
	out := FactoryOutcome{EffectID: "update-1", StopReason: factoryPrePushUnavailable, Error: "the pre-push check is not there", Confirmed: true}
	next, err := CompleteFactoryEffect(i, "update-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision == nil || next.Decision.Kind != "prepush_unavailable" {
		t.Fatalf("decision = %+v, want prepush_unavailable", next.Decision)
	}
	if next.State != "needs_input" {
		t.Fatalf("state = %q, want needs_input", next.State)
	}
}

// TestUpdatePrePushFailureReachesTheImplementer: the repair turn is told the
// check ran on a merge the factory undid, so it knows to make that merge itself.
func TestUpdatePrePushFailureReachesTheImplementer(t *testing.T) {
	i := prepushUpdateItem(&FactoryPrePushCheck{Command: []string{"scripts/ci/prepush.sh"}})
	i.Effects[0].Status = "completed"
	i.Effects[0].Outcome = &FactoryOutcome{
		EffectID:   "update-1",
		StopReason: factoryPrePushFailed,
		Output:     "FAIL: TestThing",
		Confirmed:  true,
		PrePush:    &FactoryPrePush{Command: []string{"scripts/ci/prepush.sh"}, Passed: false},
	}
	i.Effects = append(i.Effects, FactoryEffect{ID: "implement-2", Kind: "implement", Status: "prepared", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1})
	prompt, err := BuildFactoryPrompt(i, i.Effects[len(i.Effects)-1])
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "Pre-push check failure scripts/ci/prepush.sh") {
		t.Fatalf("the prompt does not name the check:\n%s", prompt)
	}
	if !strings.Contains(prompt, "FAIL: TestThing") {
		t.Fatalf("the prompt does not carry the output:\n%s", prompt)
	}
	if !strings.Contains(prompt, "the factory made and then undid") {
		t.Fatalf("the prompt does not say the merge was undone:\n%s", prompt)
	}
	if !strings.Contains(prompt, "main-2") {
		t.Fatalf("the prompt does not name the target it must merge:\n%s", prompt)
	}
}

// prepushPublishFixture builds what a publish effect runs against: a bare
// remote, an implementer's checkout on the item's own branch, and a started
// child, so the round's commit goes through session/commit as it does in
// production.
func prepushPublishFixture(t *testing.T) (*factoryEffects, FactoryItem, FactoryWorker, string) {
	t.Helper()
	bare := newBareRepoFixture(t)
	work := filepath.Join(t.TempDir(), "checkout")
	gitText(t, "", "clone", bare, work)
	gitText(t, work, "config", "user.email", "test@example.com")
	gitText(t, work, "config", "user.name", "Test")
	base := gitText(t, work, "rev-parse", "HEAD")

	item := FactoryItem{
		ID:        "item-1",
		RepoID:    "repo",
		Branch:    "marshal/factory/item-1",
		BaseSHA:   base,
		Approvals: []FactoryApproval{{Plan: "line 1\n", Spec: "spec\n"}},
		Rounds:    []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: base, HeadSHA: base}},
		PRs:       []FactoryPR{{Number: 1, HeadRef: "marshal/factory/item-1", BaseRef: "main", HeadSHA: base, State: "open", Draft: true}},
	}
	worker := FactoryWorker{AgentID: "agent-1", SessionID: "s-1", Role: "implementer", SpawnEffectID: "spawn-1"}

	ws := NewWorkspace(filepath.Join(t.TempDir(), "fleet.json"))
	if err := ws.PutRepo(Repo{ID: "repo", URL: bare, Branch: "main", OwnerID: DefaultOwnerID}); err != nil {
		t.Fatal(err)
	}
	a := Agent{ID: worker.AgentID, SessionID: worker.SessionID, Project: work, SourceKind: "git", SourceRef: "repo", FactoryItemID: item.ID, FactoryRole: worker.Role, FactorySpawnEffectID: worker.SpawnEffectID}
	if err := ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(ws, "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)

	tr := &captureTransport{onRequest: func(method string) error {
		if method == "session/commit" {
			gitText(t, work, "add", "-A")
			gitText(t, work, "commit", "-m", "Implement factory work for "+item.ID)
		}
		return nil
	}}
	c := &Child{Transport: tr}
	r := NewRegistry(c)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Stop)
	r.track(worker.SessionID, AgentPath(work))
	rt := &agentRuntime{id: worker.AgentID, root: work, sessionID: worker.SessionID, child: c, reg: r, sourceKind: "git"}
	fleet.runtimes[worker.AgentID] = rt
	fleet.sessionAgent[worker.SessionID] = worker.AgentID

	// The item's branch already stands at the base on the remote, so the publish
	// expects exactly the head it reads, as production does.
	gitText(t, work, "checkout", "-B", item.Branch, "main")
	gitText(t, work, "push", "origin", item.Branch)
	return NewFactoryEffects(fleet).(*factoryEffects), item, worker, work
}

// TestPublishPrePushCheckGatesThePush drives the publish effect itself, so the
// order Decision 3 asks for — commit, check, then push — is pinned where it is
// written, not only in the runner and the controller.
func TestPublishPrePushCheckGatesThePush(t *testing.T) {
	t.Run("a passing check lets the round be pushed", func(t *testing.T) {
		fx, item, worker, work := prepushPublishFixture(t)
		// The check records whether the round's commit had already happened when
		// it ran. It writes that answer outside the checkout, because a file
		// inside it would leave the tree dirty at publish time.
		marker := filepath.Join(t.TempDir(), "marker")
		script := filepath.Join(t.TempDir(), "check.sh")
		body := "#!/bin/sh\n" +
			"if git cat-file -e HEAD:impl.txt 2>/dev/null; then echo committed-before-check > " + marker + "; fi\n" +
			"exit 0\n"
		if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		item.Approvals[0].Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{script}}
		if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("the implementer's work\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		e := FactoryEffect{ID: "publish-1", Kind: "publish", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, Round: 1, ApprovalRevision: 1, ExpectedBase: item.BaseSHA}
		out, err := fx.Execute(context.Background(), item, e)
		if err != nil {
			t.Fatalf("publish with a passing check: %v", err)
		}
		if out.StopReason != "" {
			t.Fatalf("a passing check stopped the publish: %+v", out)
		}
		if out.HeadSHA == "" || out.HeadSHA == item.BaseSHA {
			t.Fatalf("head = %q, want the round's new head", out.HeadSHA)
		}
		if out.PrePush == nil || !out.PrePush.Passed {
			t.Fatalf("the outcome did not record the passing check: %+v", out.PrePush)
		}
		// The check ran after the round's commit, so the implementer's file was
		// already in HEAD when it looked.
		if b, err := os.ReadFile(marker); err != nil || strings.TrimSpace(string(b)) != "committed-before-check" {
			t.Fatalf("the check did not see the round committed first: %v %q", err, b)
		}
		remote := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch)
		if !strings.HasPrefix(remote, out.HeadSHA) {
			t.Fatalf("the remote is at %q, want the pushed head %s", remote, out.HeadSHA)
		}
	})

	t.Run("a failing check pushes nothing", func(t *testing.T) {
		fx, item, worker, work := prepushPublishFixture(t)
		script := filepath.Join(t.TempDir(), "check.sh")
		if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'FAIL: the round does not build'\nexit 1\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		item.Approvals[0].Config.PrePushCheck = &FactoryPrePushCheck{Command: []string{script}}
		if err := os.WriteFile(filepath.Join(work, "impl.txt"), []byte("the implementer's work\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		e := FactoryEffect{ID: "publish-1", Kind: "publish", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, Round: 1, ApprovalRevision: 1, ExpectedBase: item.BaseSHA}
		out, err := fx.Execute(context.Background(), item, e)
		if err != nil {
			t.Fatalf("a failing check is not an error: %v", err)
		}
		if out.StopReason != factoryPrePushFailed || !out.Confirmed {
			t.Fatalf("outcome %+v, want a pre-push failure", out)
		}
		if out.HeadSHA != "" || out.TreeSHA != "" {
			t.Fatalf("outcome %+v claims a push that never happened", out)
		}
		if !strings.Contains(out.Output, "FAIL: the round does not build") {
			t.Fatalf("the failure's output was lost: %q", out.Output)
		}
		if out.PrePush == nil || out.PrePush.Passed {
			t.Fatalf("the outcome did not record the failed check: %+v", out.PrePush)
		}
		// The round's work was committed before the check ran — that is the order
		// the decision asks for — and none of it reached the remote.
		if got := gitText(t, work, "rev-parse", "HEAD"); got == item.BaseSHA {
			t.Fatalf("the round was never committed before the check ran")
		}
		remote := gitText(t, work, "ls-remote", "origin", "refs/heads/"+item.Branch)
		if !strings.HasPrefix(remote, item.BaseSHA) {
			t.Fatalf("the branch was pushed to %q, want it where it was", remote)
		}
	})
}

// TestPrePushCountRestartsAfterThePersonsAnswer: a person's retry is where "in a
// row" starts again, so the decision they just answered is not raised again by
// the next single failure, and the repair they granted gets its chance
// (design C4).
func TestPrePushCountRestartsAfterThePersonsAnswer(t *testing.T) {
	now := time.Now().UTC()
	i := prepushItem(&FactoryPrePushCheck{Command: []string{"check.sh"}})
	// The round stopped at three, and the person answered with a retry.
	i.Rounds[0].PrePush = &FactoryPrePush{Command: []string{"check.sh"}, Passed: false, Failures: 3}
	i.State = "repairing"
	i.Decision = nil
	i.History = append(i.History,
		FactoryEvent{At: now, Kind: "prepush_failed", Message: "the pre-push check check.sh failed; nothing was pushed (3 in a row)"},
		FactoryEvent{At: now, Kind: "requested_repair", Message: "retry it"})
	out := FactoryOutcome{EffectID: "publish-1", StopReason: factoryPrePushFailed, Output: "boom", Confirmed: true, PrePush: &FactoryPrePush{Command: []string{"check.sh"}, Passed: false}}
	next, err := CompleteFactoryEffect(i, "publish-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Decision != nil {
		t.Fatalf("decision = %+v, want none: the failures the person answered are behind the count", next.Decision)
	}
	if next.State != "repairing" {
		t.Fatalf("state = %q, want repairing", next.State)
	}
	if got := next.Rounds[0].PrePush.Failures; got != 1 {
		t.Fatalf("failures = %d, want the count to start again at 1", got)
	}
	newest := ""
	for _, ev := range next.History {
		if ev.Kind == "prepush_failed" {
			newest = ev.Message
		}
	}
	if !strings.Contains(newest, "(1 in a row)") {
		t.Fatalf("the newest failure reads %q, want it counted from the person's answer", newest)
	}
}

// TestPassingPrePushCheckRecordsItsPassWhenThePushFails: the round records that
// a check ran and passed even when the push that followed it errored, rather
// than reading as a round that was never checked (design C4, decision 6).
func TestPassingPrePushCheckRecordsItsPassWhenThePushFails(t *testing.T) {
	now := time.Now().UTC()
	i := prepushItem(&FactoryPrePushCheck{Command: []string{"check.sh"}})
	out := FactoryOutcome{
		EffectID:  "publish-1",
		Error:     "the remote refused the push",
		Confirmed: true,
		PrePush:   &FactoryPrePush{Command: []string{"check.sh"}, Passed: true, DurationMillis: 1500},
	}
	next, err := CompleteFactoryEffect(i, "publish-1", out, now)
	if err != nil {
		t.Fatal(err)
	}
	if next.Rounds[0].PrePush == nil || !next.Rounds[0].PrePush.Passed {
		t.Fatalf("round pre-push = %+v, want a recorded pass", next.Rounds[0].PrePush)
	}
	passed := false
	for _, ev := range next.History {
		if ev.Kind == "prepush_passed" && ev.EffectID == "publish-1" && strings.Contains(ev.Message, "passed in") {
			passed = true
		}
	}
	if !passed {
		t.Fatalf("a check that passed left no prepush_passed entry: %+v", next.History)
	}
}
