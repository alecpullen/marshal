package agent

import (
	"encoding/json"
	"strings"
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
