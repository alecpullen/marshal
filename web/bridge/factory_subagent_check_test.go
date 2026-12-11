package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// delegatedCompleteReport is a completed implementer report naming the effect,
// whose narration's limitations is the given text (omitted when empty).
func delegatedCompleteReport(t *testing.T, effectID, limitations string) string {
	t.Helper()
	limits := ""
	if limitations != "" {
		quoted, err := json.Marshal(limitations)
		if err != nil {
			t.Fatal(err)
		}
		limits = `,"limitations":` + string(quoted)
	}
	return "```json\n{\"operationId\":\"" + effectID + "\",\"outcome\":\"complete\",\"summary\":\"implemented\",\"narration\":{\"issue\":\"the issue\",\"approach\":\"the approach\"" + limits + "}}\n```"
}

// delegatedReviewReport is a completed reviewer report for one candidate.
func delegatedReviewReport(effectID, base, head string) string {
	return "```json\n{\"operationId\":\"" + effectID + "\",\"outcome\":\"complete\",\"summary\":\"reviewed\",\"baseSha\":\"" + base + "\",\"headSha\":\"" + head + "\",\"inputsAccessible\":true,\"findings\":[]}\n```"
}

// delegatedRepo makes the delegated fixture's shared checkout a real
// repository, so the integration check has history to read. It commits once and
// then again on main, and once more on a side branch the second commit does not
// reach: base and head are therefore on main, and side is neither an ancestor
// nor a descendant of head.
func delegatedRepo(t *testing.T, dw *delegatedWorkers) (base, head, side string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	a, ok := dw.fleet.ws.Agent(dw.workers[0].AgentID)
	if !ok {
		t.Fatalf("worker agent missing from the workspace")
	}
	checkout := a.Project
	commit := func(name, contents, message string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(checkout, name), []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
		gitText(t, checkout, "add", name)
		gitText(t, checkout, "commit", "-m", message)
		return gitText(t, checkout, "rev-parse", "HEAD")
	}
	gitText(t, checkout, "init", "--initial-branch=main")
	gitText(t, checkout, "config", "user.email", "test@example.com")
	gitText(t, checkout, "config", "user.name", "Test")
	base = commit("base.txt", "base\n", "base")
	head = commit("head.txt", "head\n", "head")
	gitText(t, checkout, "checkout", "-b", "side")
	side = commit("side.txt", "side\n", "side")
	gitText(t, checkout, "checkout", "main")
	return base, head, side
}

// asReviewer turns one delegated fixture session into a reviewer, on both the
// worker record and the agent the fleet owns.
func (d *delegatedWorkers) asReviewer(t *testing.T, n int) {
	t.Helper()
	w := &d.workers[n]
	w.Role = "reviewer"
	a, ok := d.fleet.ws.Agent(w.AgentID)
	if !ok {
		t.Fatalf("worker agent missing from the workspace")
	}
	a.FactoryRole = "reviewer"
	if err := d.fleet.ws.PutAgent(a); err != nil {
		t.Fatal(err)
	}
	d.item.Workers[n] = *w
}

// factoryEnabledSnapshot is an approval that turns delegation on, and
// factoryDisabledSnapshot one that states it off. The second is not the zero
// value: a stated "no subagents" is a choice, where the zero value is an older
// approval that states nothing.
func factoryEnabledSnapshot() FactorySubagentSettings {
	return FactorySubagentSettings{Enabled: true, Concurrency: 2}
}

func factoryDisabledSnapshot() FactorySubagentSettings {
	return FactorySubagentSettings{Enabled: false, Concurrency: 2}
}

// TestFactoryIntegrationCheckRejectsUnintegratedChildren drives design D2
// through a completed implementer report: a child of the worker session that
// owned an isolated workspace must have reached the reported head, or the
// report is refused as an invalid result naming it.
func TestFactoryIntegrationCheckRejectsUnintegratedChildren(t *testing.T) {
	for _, tc := range []struct {
		name string
		// snapshot is the implementer settings the approval froze.
		snapshot FactorySubagentSettings
		// observe is whether the session projects its children at all.
		observe bool
		// launch is whether this turn launched the child, which is what makes
		// the turn wait on it before any report is read.
		launch bool
		// mode, integration and candidate shape the child's workspace
		// evidence; candidate is one of head, base, side or none.
		mode, integration, candidate string
		// limitations is the narration's limitations text.
		limitations string
		// wantErr is the reason the report must be refused with, or "" when it
		// is accepted.
		wantErr string
	}{
		{
			name:     "an integrated child whose candidate is an ancestor of the head is accepted",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "integrated", candidate: "base",
		},
		{
			name:     "an integrated child whose candidate is not an ancestor is rejected",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "integrated", candidate: "side",
			wantErr: "is not an ancestor of the reported head",
		},
		{
			name:     "a child that was never integrated is rejected",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "conflict", candidate: "side",
			wantErr: "was never integrated (state conflict)",
		},
		{
			name:     "an intent is rejected",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "intent", candidate: "side",
			wantErr: "was never integrated (state intent)",
		},
		{
			name:     "a refusal is rejected",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "refused", candidate: "side",
			wantErr: "was never integrated (state refused)",
		},
		{
			name:     "an unknown integration is rejected",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "unknown", candidate: "side",
			wantErr: "was never integrated (state unknown)",
		},
		{
			name:     "a child with no integration record is rejected",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "", candidate: "side",
			wantErr: "no integration record",
		},
		{
			name:     "an integrated child with no candidate is rejected",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "integrated", candidate: "none",
			wantErr: "produced no candidate commit",
		},
		{
			name:     "a child with no changes is accepted",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "no_changes", candidate: "none",
		},
		{
			name:     "a discarded child the narration names is accepted",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "discarded", candidate: "side",
			limitations: "Discarded subagent 7: it duplicated existing work.",
		},
		{
			name:     "a discarded child the narration does not name is rejected",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "discarded", candidate: "side",
			limitations: "Discarded one child that duplicated existing work.",
			wantErr:     "the narration's limitations do not name it",
		},
		{
			name:     "a shared child is ignored",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "shared", integration: "conflict", candidate: "side",
		},
		{
			name:     "a child with no workspace evidence is not checked",
			snapshot: factoryEnabledSnapshot(), observe: true, launch: true,
			mode: "", integration: "conflict", candidate: "side",
		},
		{
			name:     "an unknown projection is rejected when subagents are enabled",
			snapshot: factoryEnabledSnapshot(), observe: false, launch: false,
			wantErr: "subagent evidence unavailable",
		},
		{
			name:     "an unknown projection is accepted when subagents are disabled",
			snapshot: factoryDisabledSnapshot(), observe: false, launch: false,
		},
		{
			name:     "an unknown projection is accepted for an approval that froze no snapshot",
			snapshot: FactorySubagentSettings{}, observe: false, launch: false,
		},
		{
			name:     "an isolated child is rejected when subagents are disabled",
			snapshot: factoryDisabledSnapshot(), observe: true, launch: true,
			mode: "isolated", integration: "integrated", candidate: "base",
			wantErr: "ran although delegation is disabled",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dw := newDelegatedWorkers(t, "i1", "s1")
			base, head, side := delegatedRepo(t, dw)
			dw.item.Approvals[0].ImplementerSubagents = tc.snapshot
			candidate := map[string]string{"head": head, "base": base, "side": side, "none": ""}[tc.candidate]
			report := delegatedCompleteReport(t, "op1", tc.limitations)

			// Child 7 is the child the session reports. A turn that launched it
			// waits for it to settle first, which is why the launched case
			// needs a terminal status: the integration check is what the
			// settled turn then faces.
			var launched []int64
			var children []map[string]any
			if tc.observe {
				if tc.mode == "" {
					child := delegatedChild(7, "done")
					child["label"] = "task 3"
					children = []map[string]any{child}
				} else {
					workspace := isolatedWorkspace("task 3", "marshal/sub/task-3", candidate, tc.integration)
					workspace["mode"] = tc.mode
					child := delegatedChildWorkspace(7, "done", workspace)
					// A distinctive label, so "the narration does not name it" means
					// the limitations miss this child and not merely the word
					// "child".
					child["label"] = "task 3"
					children = []map[string]any{child}
				}
			}
			if tc.launch {
				launched = []int64{7}
			}
			dw.script(t, 0,
				delegatedTurnStack(t, "turn:1", nil, ""),
				delegatedTurnStack(t, "turn:2", launched, report),
				delegatedStatus(t, tc.observe, children...))

			out, err := newFactoryWorkers(dw.fleet).Execute(context.Background(), dw.item, dw.effect(0, "op1"))
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("an accounted-for child was refused: %v", err)
				}
				if out.Report == nil || !out.Confirmed || out.Report.Outcome != "complete" {
					t.Fatalf("the completed report was not accepted: %+v", out)
				}
				return
			}
			if err == nil {
				t.Fatalf("an unaccounted-for child was accepted: %+v", out)
			}
			if !errors.Is(err, ErrFactoryInvalidResult) {
				t.Fatalf("err = %v, want an invalid result", err)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want mention of %q", err, tc.wantErr)
			}
			// The reason names the child, except where there is no child to name:
			// an unread projection refuses the report on its own.
			if tc.observe && !strings.Contains(err.Error(), "subagent 7") {
				t.Fatalf("err = %v, want the failing child named", err)
			}
			if out.Report != nil && out.Report.Outcome == "complete" && out.Confirmed {
				t.Fatalf("a refused report was confirmed: %+v", out)
			}
		})
	}
}

// TestFactoryIntegrationCheckIgnoresReviewers pins the other half of D2: a
// reviewer's children are covered by its checkout staying clean, so a reviewer
// report is never subject to the integration check even when its snapshot
// enables subagents and a child it launched never integrated anything.
func TestFactoryIntegrationCheckIgnoresReviewers(t *testing.T) {
	dw := newDelegatedWorkers(t, "i1", "s1")
	base, head, _ := delegatedRepo(t, dw)
	dw.asReviewer(t, 0)
	dw.item.Approvals[0].ReviewerSubagents = factoryEnabledSnapshot()
	dw.script(t, 0,
		delegatedTurnStack(t, "turn:1", nil, ""),
		delegatedTurnStack(t, "turn:2", []int64{7}, delegatedReviewReport("op1", base, head)),
		delegatedStatus(t, true, delegatedChildWorkspace(7, "done", isolatedWorkspace("task 3", "marshal/sub/task-3", "deadbeef", "conflict"))))
	effect := FactoryEffect{ID: "op1", Kind: "review", Worker: &dw.workers[0], ExpectedBase: base, ExpectedHead: head}
	out, err := newFactoryWorkers(dw.fleet).Execute(context.Background(), dw.item, effect)
	if err != nil {
		t.Fatalf("a reviewer was refused for its child's integration: %v", err)
	}
	if out.Report == nil || !out.Confirmed {
		t.Fatalf("the reviewer report was not accepted: %+v", out)
	}
}

// TestFactoryIntegrationCheckAppliesToRecovery pins the recovery half of D2: a
// recovered continuation is accepted on exactly the evidence a live turn is, so
// an unintegrated child keeps it unproven instead of completing the effect.
func TestFactoryIntegrationCheckAppliesToRecovery(t *testing.T) {
	dw := newDelegatedWorkers(t, "i1", "s1")
	base, head, side := delegatedRepo(t, dw)
	dw.item.Approvals[0].ImplementerSubagents = factoryEnabledSnapshot()
	worker := dw.workers[0]
	d := &FactoryDelegatedTurn{EffectID: "op1", WorkerID: worker.AgentID, SessionID: worker.SessionID, ParentTurnID: "turn:2", ContinuationID: "cont-1", State: factoryDelegatedDispatched}
	item := dw.item
	item.Effects = []FactoryEffect{{ID: "op1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Worker: &worker, Delegated: d}}
	effects := &factoryEffects{fleet: dw.fleet, workers: newFactoryWorkers(dw.fleet)}
	c := NewFactoryController(nil, effects, nil)
	report := delegatedCompleteReport(t, "op1", "")
	// The observation the recovery path reads: a clean checkout at the head
	// being reported, and the session's child projection beside it.
	obs := FactoryObservation{
		HeadSHA: head, TreeSHA: gitText(t, dw.checkout(t), "rev-parse", "HEAD^{tree}"),
		Workers:  []FactoryWorker{worker},
		Children: []FactoryChildSession{{SessionID: worker.SessionID, Known: true, Children: []FactoryChild{{SessionID: worker.SessionID, ID: 7, Label: "task 3", Status: "done", Terminal: true, TaskKey: "task 3", Mode: "isolated", Candidate: side, Integration: "integrated"}}}},
	}
	proof := factoryContinuationEvidence{Known: true, Dispatched: true, Accepted: true, Report: report, Turn: "turn:3"}
	if out, ok := c.recoveryOutcome(context.Background(), item, item.Effects[0], obs, proof); ok {
		t.Fatalf("a recovered completion with an unintegrated child was accepted: %+v", out)
	}
	// The same recovery with the child's candidate on the reported head is
	// proven, so the check is what refused the first one.
	obs.Children[0].Children[0].Candidate = base
	if out, ok := c.recoveryOutcome(context.Background(), item, item.Effects[0], obs, proof); !ok {
		t.Fatalf("a recovered completion with an integrated child was refused: %+v", out)
	}
}

// checkout is the worker's checkout path in the delegated fixture.
func (d *delegatedWorkers) checkout(t *testing.T) string {
	t.Helper()
	a, ok := d.fleet.ws.Agent(d.workers[0].AgentID)
	if !ok {
		t.Fatalf("worker agent missing from the workspace")
	}
	return a.Project
}
