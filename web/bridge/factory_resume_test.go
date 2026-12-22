package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestResumeRefusedUnlessStopped proves only a paused item can be resumed
// (factory pause and close D1): a running, waiting, ready or finished item has
// nothing the person paused.
func TestResumeRefusedUnlessStopped(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 23, 16, 0, 0, 0, time.UTC)
	for _, state := range []string{"draft", "queued", "implementing", "checking", "reviewing", "repairing", "needs_input", "ready", "stopping", "closed", "discarded"} {
		item := statusItem(t, store, "resume-refused-"+state, func(dst *FactoryItem) error {
			dst.State = state
			return nil
		})
		err := factoryApplyCommand(&item, FactoryCommand{RequestID: "resume-" + state, Kind: "resume", Reason: "carry on"}, now)
		if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "only a paused item can be resumed") {
			t.Fatalf("resume on a %s item = %v, want a conflict naming the state", state, err)
		}
		if item.State != state || historyHas(item, "resumed") {
			t.Fatalf("the refused resume changed the item: state %q, history %+v", item.State, item.History)
		}
	}
}

// resumePublishedItem is a paused item whose one round was published and whose
// checks passed, with nothing reviewed yet.
func resumePublishedItem(t *testing.T, s *FactoryStore, c *FactoryController, now time.Time) FactoryItem {
	t.Helper()
	draft := statusItem(t, s, "resume-round", nil)
	approved, err := c.Command(context.Background(), draft.ID, FactoryCommand{
		RequestID: "approve-resume", Kind: "approve", ExpectedVersion: draft.Version,
	})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	saved, err := s.Update(approved.ID, "round-published", approved.Version, json.RawMessage(`{"round":1}`), func(dst *FactoryItem) error {
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node-1", HeadRef: dst.Branch, BaseRef: "main", State: "open", HeadSHA: "head", BaseSHA: "base"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, BaseSHA: "base", HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Complete: true}}}
		dst.Effects = []FactoryEffect{{ID: "publish-1", Kind: "publish", Status: "completed", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1, CreatedAt: now,
			Outcome: &FactoryOutcome{EffectID: "publish-1", Confirmed: true, HeadSHA: "head", TreeSHA: "tree"}}}
		dst.State = "stopped"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	return saved
}

// TestResumeRestoresStateAndDerivesNextStep proves a paused item resumes into
// the state its newest effect implies, with its decision cleared, and that the
// ordinary derivation then works its next step out: a round published and not
// reviewed gets its reviewer (factory pause and close D1).
func TestResumeRestoresStateAndDerivesNextStep(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 23, 17, 0, 0, 0, time.UTC)
	c := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	paused := resumePublishedItem(t, store, c, now)
	p := &factoryPrincipal{ClientID: "mcp-client", ProjectID: "project-1", Action: factoryCapabilityOperate, RequestID: "resume-1"}

	resumed, err := c.CommandAuthorized(context.Background(), paused.ID, FactoryCommand{
		RequestID: "resume-1", Kind: "resume", ExpectedVersion: paused.Version, Reason: "carry on",
	}, *p)
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if resumed.State != "checking" {
		t.Fatalf("state = %q, want checking: the published step implies checking", resumed.State)
	}
	if resumed.Decision != nil {
		t.Fatalf("resume left a decision: %+v", resumed.Decision)
	}
	var event *FactoryEvent
	for n := len(resumed.History) - 1; n >= 0; n-- {
		if resumed.History[n].Kind == "resumed" {
			event = &resumed.History[n]
			break
		}
	}
	if event == nil {
		t.Fatalf("resume journaled no resumed event: %+v", resumed.History)
	}
	if event.Provenance == nil || event.Provenance.ClientID != "mcp-client" {
		t.Fatalf("the resumed event's provenance = %+v, want the principal's", event.Provenance)
	}
	if !strings.Contains(event.Message, "carry on") {
		t.Fatalf("the resumed event's message = %q, without the reason", event.Message)
	}

	// The ordinary derivation works the next step out from the PR, checks and
	// review: the published round has no review yet, so a reviewer is derived.
	pr := resumed.PRs[len(resumed.PRs)-1]
	ci := FactoryCI{HeadSHA: "head", Complete: true}
	item := resumed
	reviewed := false
	for n := 0; n < 4; n++ {
		next, e, err := AdvanceFactory(item, FactoryObservation{PR: &pr, CI: &ci}, now)
		if err != nil {
			t.Fatalf("derive the resumed item's next step: %v", err)
		}
		if e == nil {
			break
		}
		if e.WorkerRole == "reviewer" {
			reviewed = true
			break
		}
		item, err = CompleteFactoryEffect(next, e.ID, FactoryOutcome{EffectID: e.ID, Confirmed: true}, now)
		if err != nil {
			t.Fatal(err)
		}
	}
	if !reviewed {
		t.Fatalf("the resumed item derived no reviewer: %+v", item.Effects)
	}
}

// TestResumeAfterRetirementReprepares proves a paused worker whose checkout
// was retired is prepared again from the item's branch head on resume, and the
// branch itself is unchanged (factory pause and close D1).
func TestResumeAfterRetirementReprepares(t *testing.T) {
	if _, err := os.Stat("/usr/bin/git"); err != nil {
		t.Skip("git not installed")
	}
	bare := newBareRepoFixture(t)
	stateDir := t.TempDir()
	ws := NewWorkspace(filepath.Join(t.TempDir(), "workspace.json"))
	fleet := NewFleet(ws, "", nil, stateDir, Limits{}, "")
	defer fleet.Close()
	fleet.git = testGitRunner(t)
	if err := ws.PutRepo(Repo{ID: "repo-1", URL: bare, OwnerID: "owner"}); err != nil {
		t.Fatal(err)
	}
	mirror := fleet.mirrorDirForSource("repo-1")
	mustGit(t, "", "clone", "--mirror", bare, mirror)
	mustGit(t, mirror, "branch", "feature", "main")
	head := gitText(t, mirror, "rev-parse", "refs/heads/feature")

	store := actionStore(t)
	now := time.Date(2026, 12, 23, 18, 0, 0, 0, time.UTC)
	item := statusItem(t, store, "resume-retired", func(dst *FactoryItem) error {
		dst.RepoID = "repo-1"
		dst.Branch = "feature"
		dst.State = "stopped"
		dst.Workers = []FactoryWorker{{AgentID: "agent-1", Role: "implementer", Parked: true, Retired: true}}
		return nil
	})
	if err := ws.PutAgent(Agent{ID: "agent-1", FactoryItemID: item.ID, FactoryRole: "implementer"}); err != nil {
		t.Fatal(err)
	}
	fx := &factoryEffects{fleet: fleet}
	c := NewFactoryController(store, fx, func() time.Time { return now })

	updated, err := c.repreparePausedWorkerCheckout(context.Background(), item, item.Workers[0])
	if err != nil {
		t.Fatalf("reprepare the retired worker's checkout: %v", err)
	}
	if len(updated.Workers) != 1 || updated.Workers[0].Retired || !updated.Workers[0].Parked {
		t.Fatalf("the worker is %+v, want it retired no more and parked", updated.Workers[0])
	}
	agent, ok := ws.Agent("agent-1")
	if !ok || agent.Project == "" {
		t.Fatalf("the worker's checkout was not recorded: %+v", agent)
	}
	if _, err := os.Stat(filepath.Join(agent.Project, ".git")); err != nil {
		t.Fatalf("the checkout was not prepared again: %v", err)
	}
	if got := gitText(t, agent.Project, "rev-parse", "HEAD"); got != head {
		t.Fatalf("the fresh checkout stands on %q, want the branch head %s", got, head)
	}
	if got := gitText(t, mirror, "rev-parse", "refs/heads/feature"); got != head {
		t.Fatalf("the branch moved to %q, want it left at %s", got, head)
	}
}

// TestResumeKeepsRoundsAndApprovals proves resume leaves the rounds, approvals,
// workers, pull requests and edges the item already holds untouched
// (factory pause and close D1).
func TestResumeKeepsRoundsAndApprovals(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 23, 19, 0, 0, 0, time.UTC)
	c := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	paused := resumePublishedItem(t, store, c, now)
	if len(paused.Approvals) != 1 || len(paused.Rounds) != 1 || len(paused.PRs) != 1 {
		t.Fatalf("the fixture holds %d approvals, %d rounds and %d PRs", len(paused.Approvals), len(paused.Rounds), len(paused.PRs))
	}
	approvals, rounds, prs := factoryCopy(paused).Approvals, factoryCopy(paused).Rounds, factoryCopy(paused).PRs
	workers := factoryCopy(paused).Workers

	resumed, err := c.Command(context.Background(), paused.ID, FactoryCommand{
		RequestID: "resume-keeps", Kind: "resume", ExpectedVersion: paused.Version, Reason: "carry on",
	})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if len(resumed.Approvals) != len(approvals) || len(resumed.Rounds) != len(rounds) || len(resumed.PRs) != len(prs) {
		t.Fatalf("resume changed the item: approvals %d, rounds %d, PRs %d", len(resumed.Approvals), len(resumed.Rounds), len(resumed.PRs))
	}
	if len(resumed.Approvals) > 0 && resumed.Approvals[0].PlanHash != approvals[0].PlanHash {
		t.Fatalf("resume changed the approval: %+v", resumed.Approvals[0])
	}
	if len(resumed.Rounds) > 0 && resumed.Rounds[0].HeadSHA != rounds[0].HeadSHA {
		t.Fatalf("resume changed the round: %+v", resumed.Rounds[0])
	}
	if len(resumed.Workers) != len(workers) || len(resumed.Needs) != len(paused.Needs) {
		t.Fatalf("resume changed the workers or edges: %+v %v", resumed.Workers, resumed.Needs)
	}
}
