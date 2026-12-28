package agent

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"
)

func baseCheckObs() Observation {
	return Observation{
		Step:         3,
		Tool:         "test.run",
		Dir:          "/work/repo",
		Workspace:    "/work/repo",
		Args:         json.RawMessage(`{"command":"go test ./...","timeout":5}`),
		Started:      true,
		Completed:    true,
		Success:      true,
		ContextKnown: true,
	}
}

func TestCheckIdentityContexts(t *testing.T) {
	base := checkIdentity(baseCheckObs())
	if base == "" {
		t.Fatal("expected a non-empty identity for a fully known check")
	}

	// Reordered structured keys describe the same check.
	reordered := baseCheckObs()
	reordered.Args = json.RawMessage(`{"timeout":5,"command":"go test ./..."}`)
	if got := checkIdentity(reordered); got != base {
		t.Fatalf("reordered object keys changed the identity")
	}

	// Arrays keep order and numbers keep precision.
	arrA := baseCheckObs()
	arrA.Args = json.RawMessage(`{"command":"go test","args":[1,2]}`)
	arrB := baseCheckObs()
	arrB.Args = json.RawMessage(`{"command":"go test","args":[2,1]}`)
	if checkIdentity(arrA) == checkIdentity(arrB) {
		t.Fatal("array order must be part of the identity")
	}
	numA := baseCheckObs()
	numA.Args = json.RawMessage(`{"command":"go test","n":1}`)
	numB := baseCheckObs()
	numB.Args = json.RawMessage(`{"command":"go test","n":1.0}`)
	if checkIdentity(numA) == checkIdentity(numB) {
		t.Fatal("numeric precision must be preserved in the identity")
	}

	// Changed command bytes.
	changed := baseCheckObs()
	changed.Args = json.RawMessage(`{"command":"go test ./internal/agent","timeout":5}`)
	if checkIdentity(changed) == base {
		t.Fatal("changed command bytes must change the identity")
	}

	// Changed directory.
	otherDir := baseCheckObs()
	otherDir.Dir = "/work/other"
	if checkIdentity(otherDir) == base {
		t.Fatal("changed directory must change the identity")
	}

	// Changed workspace.
	otherWS := baseCheckObs()
	otherWS.Workspace = "/work/other"
	if checkIdentity(otherWS) == base {
		t.Fatal("changed workspace must change the identity")
	}

	// Environment overrides are compared sorted.
	envA := baseCheckObs()
	envA.Env = map[string]string{"B": "2", "A": "1"}
	envB := baseCheckObs()
	envB.Env = map[string]string{"A": "1", "B": "2"}
	if checkIdentity(envA) == "" || checkIdentity(envA) != checkIdentity(envB) {
		t.Fatal("sorted environment overrides must compare equal")
	}
	envC := baseCheckObs()
	envC.Env = map[string]string{"A": "1", "B": "3"}
	if checkIdentity(envC) == checkIdentity(envA) || checkIdentity(envC) == base {
		t.Fatal("an environment value change must change the identity")
	}

	// Shell command bytes are exact, not normalised.
	shellA := baseCheckObs()
	shellA.Tool = "shell.run"
	shellA.Args = json.RawMessage(`{"command":"go test ./..."}`)
	shellB := baseCheckObs()
	shellB.Tool = "shell.run"
	shellB.Args = json.RawMessage(`{"command":"go test  ./..."}`)
	if checkIdentity(shellA) == "" {
		t.Fatal("expected a shell verification identity")
	}
	if checkIdentity(shellA) == checkIdentity(shellB) {
		t.Fatal("exact shell command bytes must be compared")
	}

	// Unknowns yield no match, even against each other.
	unknowns := []Observation{
		func() Observation { o := baseCheckObs(); o.ContextKnown = false; return o }(),
		func() Observation { o := baseCheckObs(); o.Dir = "relative/dir"; return o }(),
		func() Observation { o := baseCheckObs(); o.Dir = ""; return o }(),
		func() Observation { o := baseCheckObs(); o.Workspace = ""; return o }(),
		func() Observation { o := baseCheckObs(); o.Args = json.RawMessage(`{"command":`); return o }(),
		func() Observation { o := baseCheckObs(); o.Args = json.RawMessage(`[1,2]`); return o }(),
	}
	for i, o := range unknowns {
		if got := checkIdentity(o); got != "" {
			t.Fatalf("unknown case %d: identity = %q, want empty", i, got)
		}
	}

	// Dry runs are not checks at all.
	dry := baseCheckObs()
	dry.Tool = "shell.run"
	dry.Args = json.RawMessage(`{"command":"make -n test"}`)
	if checkIdentity(dry) != "" {
		t.Fatal("dry run must not have an identity")
	}
	dryTest := baseCheckObs()
	dryTest.Args = json.RawMessage(`{"command":"go test ./... --dry-run"}`)
	if checkIdentity(dryTest) != "" {
		t.Fatal("dry-run structured test must not have an identity")
	}
}

func TestEvidenceOutcomes(t *testing.T) {
	zero := 0
	one := 1
	five := 5
	dur := 15 * time.Millisecond

	// Partial failing result: handler error with an exit code.
	e := &turnEvidence{}
	obs := baseCheckObs()
	obs.Tool = "shell.run"
	obs.Args = json.RawMessage(`{"command":"go test ./..."}`)
	obs.Success = false
	obs.Exit = &one
	obs.Duration = &dur
	e.observe(obs)
	v := e.snapshot()
	if len(v.Checks) != 1 {
		t.Fatalf("checks = %d, want 1", len(v.Checks))
	}
	c := v.Checks[0]
	if c.Outcome != outcomeFailed || !c.Outstanding || c.Exit == nil || *c.Exit != 1 {
		t.Fatalf("unexpected check: %+v", c)
	}
	if c.Duration == nil || *c.Duration != dur {
		t.Fatalf("duration lost: %+v", c.Duration)
	}
	if v.Status != statusFailed {
		t.Fatalf("status = %q, want failed", v.Status)
	}

	// Nonzero exit fails even when the handler returned no error.
	e2 := &turnEvidence{}
	obs2 := baseCheckObs()
	obs2.Exit = &five
	obs2.Success = true
	e2.observe(obs2)
	if v := e2.snapshot(); v.Status != statusFailed || len(v.Checks) != 1 || v.Checks[0].Outcome != outcomeFailed {
		t.Fatalf("nonzero exit with nil error must fail: %+v", v)
	}

	// A cancelled launch is incomplete and cannot clear the earlier failure.
	cancelled := obs
	cancelled.Step = 4
	cancelled.Completed = false
	cancelled.Success = false
	e.observe(cancelled)
	v = e.snapshot()
	if len(v.Checks) != 2 {
		t.Fatalf("checks = %d, want 2", len(v.Checks))
	}
	if v.Checks[1].Outcome != outcomeIncomplete || v.Checks[1].Outstanding {
		t.Fatalf("cancelled check = %+v, want incomplete and not outstanding", v.Checks[1])
	}
	if !v.Checks[0].Outstanding || v.Status != statusFailed {
		t.Fatalf("cancelled check must not clear the earlier failure: %+v", v)
	}

	// Dry run records no check.
	eDry := &turnEvidence{}
	dry := baseCheckObs()
	dry.Tool = "shell.run"
	dry.Args = json.RawMessage(`{"command":"make -n test"}`)
	eDry.observe(dry)
	if v := eDry.snapshot(); len(v.Checks) != 0 || v.Status != statusNotApplicable {
		t.Fatalf("dry run recorded a check: %+v", v)
	}

	// Folded edit diagnostics are a change, not a check.
	eDiag := &turnEvidence{}
	diag := baseCheckObs()
	diag.Tool = "file.edit"
	diag.Step = 2
	diag.Args = json.RawMessage(`{"path":"a.go","old_string":"x","new_string":"y","diagnostics":"go test ./..."}`)
	eDiag.observe(diag)
	v = eDiag.snapshot()
	if len(v.Checks) != 0 {
		t.Fatalf("diagnostics recorded a check: %+v", v.Checks)
	}
	if len(v.Changes) != 1 || v.Changes[0].Paths[0] != "a.go" {
		t.Fatalf("diagnostics change not recorded: %+v", v.Changes)
	}
	if v.Status != statusUnverified {
		t.Fatalf("status = %q, want unverified", v.Status)
	}

	// Explicit test success.
	ePass := &turnEvidence{}
	pass := baseCheckObs()
	pass.Exit = &zero
	ePass.observe(pass)
	v = ePass.snapshot()
	if v.Status != statusPassed || len(v.Checks) != 1 || v.Checks[0].Outcome != outcomePassed {
		t.Fatalf("explicit test success = %+v", v)
	}
	if v.AfterLastEdit == nil || !*v.AfterLastEdit {
		t.Fatalf("after_last_edit = %v, want true", v.AfterLastEdit)
	}

	// Missing exit alone does not turn a failed handler into success, and a
	// successful handler with unknown exit stays a pass.
	eNoExit := &turnEvidence{}
	failedNoExit := baseCheckObs()
	failedNoExit.Success = false
	eNoExit.observe(failedNoExit)
	if v := eNoExit.snapshot(); v.Status != statusFailed {
		t.Fatalf("success=false with unknown exit must fail: %+v", v)
	}

	// Secret-bearing arguments are digested but never displayed.
	eSecret := &turnEvidence{}
	secret := "sk-live-supersecretvalue1234567890"
	envSecret := "env-supersecretvalue-9876543210"
	sobs := baseCheckObs()
	sobs.Tool = "shell.run"
	sobs.Args = json.RawMessage(`{"command":"API_TOKEN=` + secret + ` go test ./..."}`)
	sobs.Env = map[string]string{"SECRET_KEY": envSecret}
	eSecret.observe(sobs)
	sv := eSecret.snapshot()
	encoded, err := json.Marshal(sv)
	if err != nil {
		t.Fatalf("marshal view: %v", err)
	}
	viewJSON := string(encoded)
	if strings.Contains(viewJSON, secret) || strings.Contains(viewJSON, envSecret) {
		t.Fatalf("sensitive input leaked into the view: %s", viewJSON)
	}
	if len(sv.Checks) != 1 || sv.Checks[0].Outcome != outcomePassed {
		t.Fatalf("secret-bearing check = %+v", sv)
	}
	if sv.Checks[0].Command == "" || strings.Contains(sv.Checks[0].Command, secret) {
		t.Fatalf("safe command label missing or unsafe: %q", sv.Checks[0].Command)
	}
}

func shellCheckObs(step int, command string, exit *int, success bool) Observation {
	return Observation{
		Step:         step,
		Tool:         "shell.run",
		Dir:          "/work/repo",
		Workspace:    "/work/repo",
		Args:         json.RawMessage(`{"command":"` + command + `"}`),
		Started:      true,
		Completed:    true,
		Success:      success,
		ContextKnown: true,
		Exit:         exit,
	}
}

func editObs(step int, path string) Observation {
	return Observation{
		Step:         step,
		Tool:         "file.edit",
		Dir:          "/work/repo",
		Workspace:    "/work/repo",
		Args:         json.RawMessage(`{"path":"` + path + `"}`),
		Paths:        []string{path},
		Started:      true,
		Completed:    true,
		Success:      true,
		ContextKnown: true,
	}
}

func TestEvidenceHistory(t *testing.T) {
	one := 1
	zero := 0

	e := &turnEvidence{}
	// Two distinct failures remain outstanding.
	e.observe(shellCheckObs(2, "go test ./pkg/a", &one, false))
	e.observe(shellCheckObs(3, "go test ./pkg/b", &one, false))
	v := e.snapshot()
	if v.Status != statusFailed || len(v.Checks) != 2 {
		t.Fatalf("two failures: %+v", v)
	}
	// Unrelated vet cannot clear them.
	e.observe(shellCheckObs(4, "go vet ./...", &zero, true))
	v = e.snapshot()
	if v.Status != statusFailed {
		t.Fatalf("vet cleared failures: %+v", v)
	}
	for _, c := range v.Checks[:2] {
		if !c.Outstanding {
			t.Fatalf("vet cleared %q: %+v", c.Command, v.Checks)
		}
	}
	// A broader test command cannot clear them either.
	e.observe(shellCheckObs(5, "go test ./...", &zero, true))
	v = e.snapshot()
	if v.Status != statusFailed {
		t.Fatalf("broader tests cleared failures: %+v", v)
	}
	// One matching pass clears only the matching failure.
	e.observe(shellCheckObs(6, "go test ./pkg/a", &zero, true))
	v = e.snapshot()
	if v.Status != statusFailed {
		t.Fatalf("one pass should leave the other failure: %+v", v)
	}
	if len(v.Checks) != 5 {
		t.Fatalf("history rows = %d, want 5 (superseded rows retained)", len(v.Checks))
	}
	if v.Checks[0].Outstanding {
		t.Fatalf("matching pass did not clear pkg/a: %+v", v.Checks[0])
	}
	if !v.Checks[1].Outstanding {
		t.Fatalf("matching pass wrongly cleared pkg/b: %+v", v.Checks[1])
	}
	// A second matching pass clears the remaining failure.
	e.observe(shellCheckObs(7, "go test ./pkg/b", &zero, true))
	v = e.snapshot()
	if v.Status != statusPassed || v.Checks[1].Outstanding {
		t.Fatalf("second matching pass: %+v", v)
	}

	// A failure before edits stays evidence; freshness is judged separately.
	pre := &turnEvidence{}
	pre.observe(shellCheckObs(1, "go test ./pkg/a", &one, false))
	pre.observe(editObs(2, "a.go"))
	v = pre.snapshot()
	if v.Status != statusFailed {
		t.Fatalf("pre-edit failure dropped: %+v", v)
	}
	if v.AfterLastEdit == nil || *v.AfterLastEdit {
		t.Fatalf("after_last_edit = %v, want false", v.AfterLastEdit)
	}
	// A fresh pass clears it and becomes fresh.
	pre.observe(shellCheckObs(3, "go test ./pkg/a", &zero, true))
	v = pre.snapshot()
	if v.Status != statusPassed {
		t.Fatalf("fresh pass after edit: %+v", v)
	}
	if v.AfterLastEdit == nil || !*v.AfterLastEdit {
		t.Fatalf("after_last_edit = %v, want true", v.AfterLastEdit)
	}

	// A same-step check cannot certify a concurrent write.
	stale := &turnEvidence{}
	stale.observe(editObs(4, "b.go"))
	stale.observe(shellCheckObs(4, "go test ./...", &zero, true))
	v = stale.snapshot()
	if v.Status != statusUnverified {
		t.Fatalf("same-step check certified the write: %+v", v)
	}

	// History beyond any rolling window keeps outstanding failures.
	long := &turnEvidence{}
	long.observe(shellCheckObs(1, "go test ./pkg/old", &one, false))
	for i := 0; i < 400; i++ {
		long.observe(shellCheckObs(2+i, "go vet ./...", &zero, true))
	}
	v = long.snapshot()
	if len(v.Checks) != 401 {
		t.Fatalf("history rows = %d, want 401", len(v.Checks))
	}
	if v.Status != statusFailed || !v.Checks[0].Outstanding {
		t.Fatalf("old failure lost after long history: status=%s first=%+v", v.Status, v.Checks[0])
	}
}

func TestEvidenceInseparableCheckAndChange(t *testing.T) {
	one, zero := 1, 0

	// An inseparable check+mutation is stale for its own attempt and cannot
	// clear an earlier failure, but it must not suppress a later clean pass.
	e := &turnEvidence{}
	e.observe(shellCheckObs(1, "go test ./pkg/a", &one, false))
	both := shellCheckObs(2, "go test ./pkg/a", &zero, true)
	both.Paths = []string{"a.go"}
	e.observe(both)
	v := e.snapshot()
	if len(v.Changes) != 1 || len(v.Checks) != 2 {
		t.Fatalf("inseparable observation not recorded: %+v", v)
	}
	if v.AfterLastEdit == nil || *v.AfterLastEdit {
		t.Fatalf("after_last_edit = %v, want false for a check+mutation", v.AfterLastEdit)
	}
	if !v.Checks[0].Outstanding {
		t.Fatalf("inseparable pass cleared the earlier failure: %+v", v.Checks)
	}
	if v.Status != statusFailed {
		t.Fatalf("status = %q, want failed", v.Status)
	}

	// A later edit then a clean pass restores passed.
	e.observe(editObs(3, "a.go"))
	e.observe(shellCheckObs(4, "go test ./pkg/a", &zero, true))
	v = e.snapshot()
	if v.Status != statusPassed {
		t.Fatalf("clean pass after check+mutation: status = %q, want passed (%+v)", v.Status, v)
	}
	if v.AfterLastEdit == nil || !*v.AfterLastEdit {
		t.Fatalf("after_last_edit = %v, want true", v.AfterLastEdit)
	}
	if v.Checks[0].Outstanding {
		t.Fatalf("clean pass did not clear the failure: %+v", v.Checks[0])
	}
}

func TestEvidenceSnapshotIsolation(t *testing.T) {
	one := 1
	dur := 20 * time.Millisecond
	e := &turnEvidence{}
	obs := shellCheckObs(2, "go test ./pkg/a", &one, false)
	obs.Duration = &dur
	e.observe(editObs(1, "a.go"))
	e.observe(obs)

	first := e.snapshot()
	if len(first.Changes) == 0 || len(first.Checks) == 0 || first.AfterLastEdit == nil {
		t.Fatalf("expected populated snapshot: %+v", first)
	}
	// Mutating the returned view must not change stored facts.
	originalFresh := *first.AfterLastEdit
	first.Changes[0].Paths[0] = "mutated.go"
	*first.Checks[0].Exit = 99
	*first.Checks[0].Duration = time.Second
	first.Checks[0].Outstanding = false
	*first.AfterLastEdit = !originalFresh

	second := e.snapshot()
	if second.Changes[0].Paths[0] != "a.go" {
		t.Fatalf("stored change mutated: %+v", second.Changes[0])
	}
	if second.Checks[0].Exit == nil || *second.Checks[0].Exit != 1 {
		t.Fatalf("stored exit mutated: %+v", second.Checks[0].Exit)
	}
	if second.Checks[0].Duration == nil || *second.Checks[0].Duration != dur {
		t.Fatalf("stored duration mutated: %+v", second.Checks[0].Duration)
	}
	if !second.Checks[0].Outstanding {
		t.Fatalf("stored outstanding mutated: %+v", second.Checks[0])
	}
	if second.AfterLastEdit == nil || *second.AfterLastEdit != originalFresh {
		t.Fatalf("stored freshness mutated: %v", second.AfterLastEdit)
	}

	// Concurrent appends and snapshots do not race or alias.
	var wg sync.WaitGroup
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 50; i++ {
				e.observe(editObs(10+g*100+i, "b.go"))
				snap := e.snapshot()
				if len(snap.Changes) > 0 {
					snap.Changes[0].Paths[0] = "scribble.go"
				}
			}
		}(g)
	}
	wg.Wait()
	final := e.snapshot()
	if final.Changes[0].Paths[0] != "a.go" {
		t.Fatalf("concurrent snapshot mutation leaked into stored facts: %+v", final.Changes[0])
	}
	if len(final.Changes) != 1+4*50 {
		t.Fatalf("changes = %d, want %d", len(final.Changes), 1+4*50)
	}
}
