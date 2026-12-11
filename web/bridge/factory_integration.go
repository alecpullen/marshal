package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
)

// The child workspace mode and integration states the agent records
// (internal/subagentwork/types.go). web/ is standard-library-only and never
// imports the agent's types, so the strings are mirrored here; a state this
// forgets is not accepted, which fails closed.
const (
	factoryChildModeIsolated = "isolated"

	factoryChildIntegrationIntegrated = "integrated"
	factoryChildIntegrationNoChanges  = "no_changes"
	factoryChildIntegrationDiscarded  = "discarded"
)

// factoryEffectSubagentSnapshot is the subagent snapshot the effect's role ran
// under: the latest approval's settings for that role, or — for an approval
// journalled before snapshots existed, and a worker started from one — the
// snapshot the worker itself bound.
//
// A zero result means no snapshot was ever recorded, which is not the same as a
// snapshot that disables subagents: the contract says the zero value is "no
// snapshot", and an explicit Enabled false with a cap is the stated choice. Only
// the stated choice makes an isolated child an error.
func factoryEffectSubagentSnapshot(item FactoryItem, worker FactoryWorker) FactorySubagentSettings {
	if len(item.Approvals) > 0 {
		a := item.Approvals[len(item.Approvals)-1]
		snapshot := a.ImplementerSubagents
		if worker.Role == "reviewer" {
			snapshot = a.ReviewerSubagents
		}
		if snapshot != (FactorySubagentSettings{}) {
			return snapshot
		}
	}
	return worker.Subagents
}

// factoryChildSession reads one session's child projection out of an
// observation. A session the observation does not name contributes an unknown
// projection, because an observation that does not show a session's children
// cannot speak for them: it is never a settled empty set.
func factoryChildSession(obs FactoryObservation, sessionID string) FactoryChildSession {
	for _, projection := range obs.Children {
		if projection.SessionID == sessionID {
			return projection
		}
	}
	return FactoryChildSession{SessionID: sessionID}
}

// factoryChildName is how a rejection names one child: the plan task it was
// bound to, else its label, else the word the agent defaults to.
func factoryChildName(child FactoryChild) string {
	if child.TaskKey != "" {
		return child.TaskKey
	}
	if child.Label != "" {
		return child.Label
	}
	return "child"
}

// factoryNarrationNamesChild reports whether the report's narration accounts
// for a discarded child: its limitations must mention the child by label, by
// task key, or as "subagent <id>". A discard nobody explained is work that
// silently vanished, which is the failure D2 is about.
func factoryNarrationNamesChild(report *FactoryReport, child FactoryChild) bool {
	if report == nil || report.Narration == nil {
		return false
	}
	limitations := strings.ToLower(report.Narration.Limitations)
	names := []string{fmt.Sprintf("subagent %d", child.ID)}
	if child.Label != "" {
		names = append(names, child.Label)
	}
	if child.TaskKey != "" {
		names = append(names, child.TaskKey)
	}
	for _, name := range names {
		if name != "" && strings.Contains(limitations, strings.ToLower(name)) {
			return true
		}
	}
	return false
}

// factoryCommitIsAncestor reports whether candidate is an ancestor of head in
// one checkout, through `git merge-base --is-ancestor`: read-only, no fetch.
// Every failure — a commit the checkout does not hold, a git error, an empty
// argument — answers false, so an ancestry that cannot be proven is never
// reported as proven.
//
// The command exits 1 when candidate is not an ancestor, which runCtx reports as
// an error; that is the answer, not a fault, so the error itself is not
// logged here.
func (w *factoryWorkers) factoryCommitIsAncestor(ctx context.Context, checkout, candidate, head string) bool {
	if w == nil || w.fleet == nil || w.fleet.git == nil || checkout == "" || candidate == "" || head == "" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	_, err := w.fleet.git.runCtx(ctx, checkout, Credential{}, "merge-base", "--is-ancestor", candidate, head)
	return err == nil
}

// factoryChildStateProblem reports why one child's recorded integration state is
// not accepted, or "" when it is. It reads no history and no head: whether an
// integrated candidate is an ancestor of the head being reported is the caller's
// own read, and a discarded child's explanation belongs to the report being
// judged — a nil report names none of them, which is exactly what a repair
// prompt can see before the round it is prompting has reported.
func factoryChildStateProblem(child FactoryChild, report *FactoryReport) string {
	switch child.Integration {
	case factoryChildIntegrationIntegrated:
		if child.Candidate == "" {
			return "was integrated but produced no candidate commit"
		}
		return ""
	case factoryChildIntegrationNoChanges:
		// The child committed nothing, so there is nothing to integrate.
		return ""
	case factoryChildIntegrationDiscarded:
		if !factoryNarrationNamesChild(report, child) {
			return "was discarded but the narration's limitations do not name it"
		}
		return ""
	case "":
		return "finished but was never integrated (no integration record)"
	default:
		return fmt.Sprintf("finished but was never integrated (state %s)", child.Integration)
	}
}

// factoryUnintegratedChildren names the children of one worker session whose
// isolated work has not reached the parent's branch, for a repair prompt. The
// rules are the integration check's own state rules, so a round is told what the
// rejection will look for instead of a second list that could drift from it.
//
// A projection the bridge could not read names nothing: there is no child to
// name, and the round's own report is checked afterwards either way. A child
// with no workspace evidence is skipped for the same reason the check skips it —
// it cannot be told apart from one an older agent ran.
func factoryUnintegratedChildren(projection FactoryChildSession) []FactoryChild {
	if !projection.Known {
		return nil
	}
	var out []FactoryChild
	for _, child := range projection.Children {
		if child.Mode != factoryChildModeIsolated {
			continue
		}
		if factoryChildStateProblem(child, nil) != "" {
			out = append(out, child)
		}
	}
	return out
}

// factoryDelegatedIntegration reports every child of one worker session whose
// delegated work never reached the head being reported (design D2). It returns
// nil when each child is accounted for, and an error naming each one that is
// not, so the caller can reject the completion as an invalid result and the
// reason says what to integrate.
//
// Every child of the worker session is checked, not only the ones the newest
// turn launched: a child an earlier round left unintegrated is the same lost
// work, and checking the whole session needs no bookkeeping of which turn
// launched which child.
//
// A shared-workspace child owns no worktree and edits the parent's checkout, so
// its work is already in the parent's tree; it is skipped. A child with no
// workspace evidence is skipped too, and that skip is not silent: a child whose
// agent never recorded a workspace cannot be told apart from one an older agent
// ran, so it is logged once per check and left alone rather than rejected.
func (w *factoryWorkers) factoryDelegatedIntegration(ctx context.Context, item FactoryItem, worker FactoryWorker, projection FactoryChildSession, head string, report *FactoryReport) error {
	snapshot := factoryEffectSubagentSnapshot(item, worker)
	enabled := snapshot.Enabled
	// A snapshot that states Enabled false is a deliberate "no subagents". A
	// zero snapshot is an approval and worker journalled before snapshots
	// existed, which states nothing and must not invent such a rule.
	delegationRefused := snapshot != (FactorySubagentSettings{}) && !enabled
	if !projection.Known {
		// The session's children cannot be read. With subagents enabled that is
		// unknown work, and a report is never accepted on unknown work. With
		// them disabled no child can exist, so an unread projection is not the
		// report's fault.
		if enabled {
			return fmt.Errorf("subagent evidence unavailable: the worker session's children could not be read")
		}
		return nil
	}
	var checkout string
	if a, ok := w.fleet.ws.Agent(worker.AgentID); ok {
		checkout = a.Project
	}
	var failures []string
	var unevidenced []int64
	for _, child := range projection.Children {
		if child.Mode != factoryChildModeIsolated {
			if child.Mode == "" {
				unevidenced = append(unevidenced, child.ID)
			}
			continue
		}
		name := fmt.Sprintf("subagent %d (%s)", child.ID, factoryChildName(child))
		if delegationRefused {
			failures = append(failures, name+" ran although delegation is disabled")
			continue
		}
		// The state rules are shared with the repair prompt, so a round is told
		// what this check will look for rather than a second list that drifts.
		if problem := factoryChildStateProblem(child, report); problem != "" {
			failures = append(failures, name+" "+problem)
			continue
		}
		// An integrated child is accepted on its state alone only if its
		// candidate is in the head being reported: the integration state is the
		// agent's record of what it did, and the ancestry is the checkout
		// proving the work arrived.
		if child.Integration == factoryChildIntegrationIntegrated && !w.factoryCommitIsAncestor(ctx, checkout, child.Candidate, head) {
			failures = append(failures, fmt.Sprintf("%s was integrated but %s is not an ancestor of the reported head %s", name, child.Candidate, head))
		}
	}
	if len(unevidenced) > 0 {
		// Skipped, not rejected: an agent that recorded no workspace is
		// indistinguishable from one that predates workspace evidence.
		slog.Default().Info("webbridge: factory subagent workspace evidence absent; child not checked",
			"item", item.ID, "session", projection.SessionID, "children", unevidenced)
	}
	if len(failures) == 0 {
		return nil
	}
	return fmt.Errorf("%s", strings.Join(failures, "; "))
}

// delegatedIntegrationChecker is the read a recovered completion needs from an
// adapter: the same check the live turn applies, over the children the
// observation already read.
type delegatedIntegrationChecker interface {
	CheckDelegatedIntegration(context.Context, FactoryItem, FactoryWorker, FactoryChildSession, string, *FactoryReport) error
}

// CheckDelegatedIntegration is the adapter's half of the integration check.
func (f *factoryEffects) CheckDelegatedIntegration(ctx context.Context, item FactoryItem, worker FactoryWorker, projection FactoryChildSession, head string, report *FactoryReport) error {
	if f == nil || f.workers == nil {
		return fmt.Errorf("subagent evidence unavailable: no worker adapter")
	}
	return f.workers.factoryDelegatedIntegration(ctx, item, worker, projection, head, report)
}

// checkDelegatedIntegration is the controller's way in: the adapter's check
// when it has one, and a fail-closed answer when it does not and the role runs
// with subagents enabled. An adapter with no workers cannot prove that a child's
// work reached this head, and a role that may delegate is never accepted on that
// ignorance; a legacy or disabled role is, because no isolated child can exist.
func (c *FactoryController) checkDelegatedIntegration(ctx context.Context, item FactoryItem, worker FactoryWorker, projection FactoryChildSession, head string, report *FactoryReport) error {
	if checker, ok := c.effects.(delegatedIntegrationChecker); ok {
		return checker.CheckDelegatedIntegration(ctx, item, worker, projection, head, report)
	}
	if factoryEffectSubagentSnapshot(item, worker).Enabled {
		return fmt.Errorf("subagent evidence unavailable: the worker adapter cannot read the session's children")
	}
	return nil
}
