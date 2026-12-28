package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"marshal/internal/app/config"
	"marshal/internal/hooks"
)

func hookBool(v bool) *bool { return &v }
func hookInt(v int) *int    { return &v }

func builtinCatalog(t *testing.T, layers []config.HookLayer, trusted bool) hooks.Catalog {
	t.Helper()
	return hooks.Resolve(layers, BuiltinHooks(), nil, trusted, "/root", "/root")
}

func builtinEngine(t *testing.T, layers []config.HookLayer, trusted bool) *hooks.Engine {
	t.Helper()
	cat := builtinCatalog(t, layers, trusted)
	return &hooks.Engine{Catalog: cat, Native: BuiltinHooks()}
}

func turnEndInput(changes *hooks.Changes, verification *hooks.Verification) hooks.Input {
	return hooks.Input{
		Version:      1,
		Event:        hooks.EventTurnEnd,
		Changes:      changes,
		Verification: verification,
		Continuation: &hooks.Continuation{Limit: 1},
	}
}

func findingIDs(report hooks.Report) []string {
	var ids []string
	for _, f := range report.Findings {
		ids = append(ids, f.Key.ID)
	}
	return ids
}

func hasFinding(report hooks.Report, id string) bool {
	for _, f := range report.Findings {
		if f.Key.ID == id {
			return true
		}
	}
	return false
}

func TestBuiltinHookMatrix(t *testing.T) {
	step := func(n int) *int { return &n }
	after := func(v bool) *bool { return &v }
	code := func(n int) *int { return &n }

	// Metadata is complete and default-on for both checks.
	hooksList := BuiltinHooks()
	if len(hooksList) != 2 {
		t.Fatalf("BuiltinHooks() = %d hooks, want 2", len(hooksList))
	}
	for _, n := range hooksList {
		if n.ID == "" || n.Name == "" || n.Description == "" || n.Category == "" ||
			n.Event != hooks.EventTurnEnd || n.Behaviour != "corrective" || n.OnError != "warn" ||
			!n.Default || n.Commands || n.Writes || n.InterventionLimit != 1 || len(n.Settings) != 1 {
			t.Fatalf("incomplete builtin metadata: %+v", n.Metadata)
		}
	}

	// Both apply to known changes without a subsequent check.
	eng := builtinEngine(t, nil, true)
	rep := eng.Evaluate(context.Background(), turnEndInput(
		&hooks.Changes{ModifiedFiles: []string{"a.go"}, LastStep: step(2)},
		&hooks.Verification{Status: statusUnverified, AfterLastEdit: after(false)},
	), hooks.State{})
	if !hasFinding(rep, "verification-reminder") || hasFinding(rep, "unresolved-verification-failures") {
		t.Fatalf("unverified changes findings = %v", findingIDs(rep))
	}
	if !rep.Continue || rep.Feedback == "" {
		t.Fatalf("unverified changes report = %+v", rep)
	}

	// Unknown freshness (nil AfterLastEdit, e.g. after a failed workspace
	// comparison) is not fresh even when a passed row follows the last change.
	uncertain := eng.Evaluate(context.Background(), turnEndInput(
		&hooks.Changes{ModifiedFiles: []string{"a.go"}, LastStep: step(2)},
		&hooks.Verification{Status: statusUnverified, AfterLastEdit: nil, Checks: []hooks.Check{
			{Tool: "test.run", Command: "go test ./...", Outcome: outcomePassed, Step: 3},
		}},
	), hooks.State{})
	if !hasFinding(uncertain, "verification-reminder") {
		t.Fatalf("uncertain freshness findings = %v, want verification-reminder", findingIDs(uncertain))
	}

	// A completed pass after the last change silences the reminder.
	passAfter := eng.Evaluate(context.Background(), turnEndInput(
		&hooks.Changes{ModifiedFiles: []string{"a.go"}, LastStep: step(2)},
		&hooks.Verification{Status: statusPassed, AfterLastEdit: after(true), Checks: []hooks.Check{
			{Tool: "test.run", Command: "go test ./...", Outcome: outcomePassed, Step: 3},
		}},
	), hooks.State{})
	if passAfter.Continue || len(passAfter.Findings) != 0 {
		t.Fatalf("fresh pass report = %+v", passAfter)
	}

	// A failed attempt after edits triggers only the second check.
	failedAfter := eng.Evaluate(context.Background(), turnEndInput(
		&hooks.Changes{ModifiedFiles: []string{"a.go"}, LastStep: step(2)},
		&hooks.Verification{Status: statusFailed, AfterLastEdit: after(true), Checks: []hooks.Check{
			{Tool: "test.run", Command: "go test ./...", Outcome: outcomeFailed, Step: 3, Outstanding: true, ExitCode: code(1)},
		}},
	), hooks.State{})
	if hasFinding(failedAfter, "verification-reminder") || !hasFinding(failedAfter, "unresolved-verification-failures") {
		t.Fatalf("failed-after-edit findings = %v", findingIDs(failedAfter))
	}
	if !strings.Contains(failedAfter.Feedback, "go test ./...") {
		t.Fatalf("failure feedback does not name the check: %q", failedAfter.Feedback)
	}

	// A later mutation makes both applicable again; the failure is still named.
	laterEdit := eng.Evaluate(context.Background(), turnEndInput(
		&hooks.Changes{ModifiedFiles: []string{"a.go", "b.go"}, LastStep: step(5)},
		&hooks.Verification{Status: statusFailed, AfterLastEdit: after(false), Checks: []hooks.Check{
			{Tool: "test.run", Command: "go test ./...", Outcome: outcomeFailed, Step: 3, Outstanding: true, ExitCode: code(1)},
		}},
	), hooks.State{})
	if !hasFinding(laterEdit, "verification-reminder") || !hasFinding(laterEdit, "unresolved-verification-failures") {
		t.Fatalf("later edit findings = %v, want both", findingIDs(laterEdit))
	}

	// Outstanding failures fire even before any edits (pre-existing failures).
	preExisting := eng.Evaluate(context.Background(), turnEndInput(
		&hooks.Changes{ModifiedFiles: []string{}, LastStep: nil},
		&hooks.Verification{Status: statusFailed, AfterLastEdit: after(true), Checks: []hooks.Check{
			{Tool: "test.run", Command: "go test ./broken", Outcome: outcomeFailed, Step: 1, Outstanding: true},
		}},
	), hooks.State{})
	if hasFinding(preExisting, "verification-reminder") || !hasFinding(preExisting, "unresolved-verification-failures") {
		t.Fatalf("pre-existing failure findings = %v", findingIDs(preExisting))
	}
	if strings.Contains(strings.ToLower(preExisting.Feedback), "because") {
		t.Fatalf("failure feedback must not assert causation: %q", preExisting.Feedback)
	}

	// Read-only research with no failures triggers neither.
	readOnly := eng.Evaluate(context.Background(), turnEndInput(
		&hooks.Changes{ModifiedFiles: []string{}, LastStep: nil},
		&hooks.Verification{Status: statusNotApplicable, AfterLastEdit: after(true)},
	), hooks.State{})
	if readOnly.Continue || len(readOnly.Findings) != 0 {
		t.Fatalf("read-only report = %+v", readOnly)
	}

	// Partial reruns: one cleared failure leaves the other outstanding.
	partial := eng.Evaluate(context.Background(), turnEndInput(
		&hooks.Changes{ModifiedFiles: []string{}, LastStep: nil},
		&hooks.Verification{Status: statusFailed, AfterLastEdit: after(true), Checks: []hooks.Check{
			{Tool: "test.run", Command: "go test ./a", Outcome: outcomeFailed, Step: 1, Outstanding: false, Superseded: true},
			{Tool: "test.run", Command: "go test ./b", Outcome: outcomeFailed, Step: 2, Outstanding: true},
		}},
	), hooks.State{})
	if !hasFinding(partial, "unresolved-verification-failures") {
		t.Fatalf("partial rerun findings = %v", findingIDs(partial))
	}
	if !strings.Contains(partial.Feedback, "go test ./b") || strings.Contains(partial.Feedback, "go test ./a") {
		t.Fatalf("partial rerun feedback = %q", partial.Feedback)
	}

	// A failed attempt followed by a later mutation in the evidence ledger
	// keeps the failure outstanding.
	r := &Runner{hookState: hooks.State{}}
	r.resetTurnEvidence()
	r.evidence.observe(Observation{Step: 1, Tool: "test.run", Dir: "/root", Workspace: "/root", Args: json.RawMessage(`{"command":"go test ./..."}`), Started: true, Completed: true, Success: false, ContextKnown: true})
	r.evidence.observe(Observation{Step: 2, Tool: "file.write", Dir: "/root", Workspace: "/root", Args: json.RawMessage(`{"path":"a.go"}`), Started: true, Completed: true, Success: true, ContextKnown: true, Paths: []string{"a.go"}})
	in := r.hookInput(hooks.EventTurnEnd)
	if in.Changes == nil || in.Changes.LastStep == nil || *in.Changes.LastStep != 2 {
		t.Fatalf("hookInput changes = %+v", in.Changes)
	}
	if in.Verification == nil || len(in.Verification.Checks) != 1 || !in.Verification.Checks[0].Outstanding {
		t.Fatalf("hookInput verification = %+v", in.Verification)
	}

	// Changes with unknown paths still populate last_step.
	r2 := &Runner{hookState: hooks.State{}}
	r2.resetTurnEvidence()
	r2.evidence.observe(Observation{Step: 4, Tool: "shell.run", Dir: "/root", Workspace: "/root", Args: json.RawMessage(`{"command":"rm -rf build"}`), Started: true, Completed: true, Success: true, ContextKnown: true})
	in2 := r2.hookInput(hooks.EventTurnEnd)
	if in2.Changes == nil || in2.Changes.LastStep == nil || *in2.Changes.LastStep != 4 || len(in2.Changes.ModifiedFiles) != 0 {
		t.Fatalf("unknown-path changes = %+v", in2.Changes)
	}

	// Old explicit verification_gate = false opt-out resolves to disabled
	// without becoming a new preference.
	optOut := builtinCatalog(t, []config.HookLayer{
		{Source: "global", VerificationGate: hookBool(false)},
	}, true)
	reminder := optOut.Entries[0]
	if reminder.ID != "verification-reminder" || reminder.Enabled || reminder.Preference != "legacy" {
		t.Fatalf("legacy opt-out entry = %+v", reminder)
	}
	// An explicit new preference supersedes the old opt-out.
	newPref := builtinCatalog(t, []config.HookLayer{
		{Source: "global", VerificationGate: hookBool(false), Builtin: map[string]bool{"verification-reminder": true}},
	}, true)
	if !newPref.Entries[0].Enabled || newPref.Entries[0].Preference != "global" {
		t.Fatalf("explicit preference after opt-out = %+v", newPref.Entries[0])
	}

	// All disabled: master switch off yields no findings and no feedback.
	off := builtinCatalog(t, []config.HookLayer{
		{Source: "global", Enabled: hookBool(false)},
	}, true)
	offEng := &hooks.Engine{Catalog: off, Native: BuiltinHooks()}
	offRep := offEng.Evaluate(context.Background(), turnEndInput(
		&hooks.Changes{ModifiedFiles: []string{"a.go"}, LastStep: step(2)},
		&hooks.Verification{Status: statusFailed, AfterLastEdit: after(false), Checks: []hooks.Check{
			{Tool: "test.run", Command: "go test ./...", Outcome: outcomeFailed, Step: 3, Outstanding: true},
		}},
	), hooks.State{})
	if offRep.Continue || offRep.Feedback != "" || len(offRep.Findings) != 0 {
		t.Fatalf("all-disabled report = %+v", offRep)
	}

	// Two concurrent turns keep independent state and activity.
	var wg sync.WaitGroup
	errs := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			turnRunner := &Runner{hookState: hooks.State{}}
			turnRunner.HookEngine = func(ctx context.Context) (*hooks.Engine, error) {
				return builtinEngine(t, nil, true), nil
			}
			turnRunner.resetTurnEvidence()
			turnRunner.evidence.observe(Observation{Step: 1, Tool: "file.write", Dir: "/root", Workspace: "/root", Args: json.RawMessage(`{"path":"a.go"}`), Started: true, Completed: true, Success: true, ContextKnown: true, Paths: []string{"a.go"}})
			report, err := turnRunner.evaluateHooks(context.Background(), turnRunner.hookInput(hooks.EventTurnEnd))
			if err != nil {
				errs <- err
				return
			}
			if !report.Continue || !hasFinding(report, "verification-reminder") {
				errs <- &testError{"missing reminder in concurrent turn"}
				return
			}
			if len(turnRunner.hookActivitySnapshot()) == 0 {
				errs <- &testError{"activity not recorded"}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

type testError struct{ msg string }

func (e *testError) Error() string { return e.msg }

func BenchmarkBuiltinHookSilence(b *testing.B) {
	cat := hooks.Resolve(nil, BuiltinHooks(), nil, true, "/root", "/root")
	eng := &hooks.Engine{Catalog: cat, Native: BuiltinHooks()}
	in := turnEndInput(
		&hooks.Changes{ModifiedFiles: []string{}, LastStep: nil},
		&hooks.Verification{Status: statusNotApplicable},
	)
	before := testing.AllocsPerRun(100, func() {
		rep := eng.Evaluate(context.Background(), in, hooks.State{})
		if rep.Feedback != "" || rep.Continue || len(rep.Findings) != 0 {
			b.Fatalf("silent evaluation produced feedback: %+v", rep)
		}
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rep := eng.Evaluate(context.Background(), in, hooks.State{})
		if rep.Feedback != "" || rep.Continue || len(rep.Findings) != 0 {
			b.Fatalf("silent evaluation produced feedback: %+v", rep)
		}
	}
	b.ReportMetric(before, "allocs/op")
}

func TestHookBatchSerialSelection(t *testing.T) {
	r := &Runner{}
	if r.hookBatchNeedsSerial(context.Background()) {
		t.Fatal("nil HookEngine must not serialize batches")
	}
	// Built-ins only: no external entry, so batches keep their parallelism.
	r.HookEngine = func(context.Context) (*hooks.Engine, error) {
		return builtinEngine(t, nil, true), nil
	}
	if r.hookBatchNeedsSerial(context.Background()) {
		t.Fatal("built-ins-only engine must not serialize tool batches")
	}
	// An active external entry can launch a command and must serialize.
	r.HookEngine = func(context.Context) (*hooks.Engine, error) {
		cat := hooks.Catalog{Enabled: true, Limit: 1, Visibility: "normal", Entries: []hooks.Entry{{
			Key:    hooks.Key{Source: "project", ID: "format"},
			Active: true,
		}}}
		return &hooks.Engine{Catalog: cat}, nil
	}
	if !r.hookBatchNeedsSerial(context.Background()) {
		t.Fatal("active external entry must serialize tool batches")
	}
	// An inactive external entry still keeps parallelism.
	r.HookEngine = func(context.Context) (*hooks.Engine, error) {
		cat := hooks.Catalog{Enabled: true, Limit: 1, Visibility: "normal", Entries: []hooks.Entry{{
			Key:    hooks.Key{Source: "project", ID: "format"},
			Active: false,
		}}}
		return &hooks.Engine{Catalog: cat}, nil
	}
	if r.hookBatchNeedsSerial(context.Background()) {
		t.Fatal("inactive external entry must not serialize tool batches")
	}
	// Engine build failure is conservative.
	r.HookEngine = func(context.Context) (*hooks.Engine, error) {
		return nil, errors.New("broken")
	}
	if !r.hookBatchNeedsSerial(context.Background()) {
		t.Fatal("engine build failure must serialize conservatively")
	}
}
