package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var closeOnlyKey = FactoryCheckKey{Kind: "commit_status", Name: "Delete preview Worker"}

func openCheckStore(t *testing.T) *FactoryStore {
	t.Helper()
	s, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// seedIdleRounds stores one item in repoID whose rounds carry key pending and
// idle on each of heads, observed at observed.
func seedIdleRounds(t *testing.T, s *FactoryStore, repoID string, key FactoryCheckKey, heads []string, observed time.Time) {
	t.Helper()
	req := factoryReq()
	req.RequestID = "seed-" + strings.Join(heads, "-")
	created, err := s.Create(req, observed)
	if err != nil {
		t.Fatal(err)
	}
	rounds := make([]FactoryRound, 0, len(heads))
	for n, head := range heads {
		rounds = append(rounds, FactoryRound{
			Number: n + 1, HeadSHA: head,
			CI: &FactoryCI{HeadSHA: head, Complete: true, ObservedAt: observed, Checks: []FactoryCheck{
				{Key: key, SHA: head, Status: "pending", Idle: true, ObservedAt: observed},
			}},
		})
	}
	if _, err := s.Update(created.ID, "seed-update-"+repoID+"-"+strings.Join(heads, "-"), created.Version, json.RawMessage(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.RepoID = repoID
		dst.Rounds = rounds
		return nil
	}, observed); err != nil {
		t.Fatal(err)
	}
}

func TestNeverReportsAfterThreeHeads(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	s := openCheckStore(t)
	seedIdleRounds(t, s, "repo", closeOnlyKey, []string{"h1"}, now)
	if s.NeverReports("repo", closeOnlyKey, now) {
		t.Fatal("one head was enough")
	}
	seedIdleRounds(t, s, "repo", closeOnlyKey, []string{"h1", "h2"}, now)
	if s.NeverReports("repo", closeOnlyKey, now) {
		t.Fatal("two heads were enough")
	}
	seedIdleRounds(t, s, "repo", closeOnlyKey, []string{"h1", "h2", "h3"}, now)
	if !s.NeverReports("repo", closeOnlyKey, now) {
		t.Fatal("three different heads did not teach the factory")
	}
	other := openCheckStore(t)
	seedIdleRounds(t, other, "repo", closeOnlyKey, []string{"h4", "h4", "h4"}, now)
	if other.NeverReports("repo", closeOnlyKey, now) {
		t.Fatal("the same head three times counted as three")
	}
}

func TestNeverReportsForgetsOnceItReports(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	s := openCheckStore(t)
	seedIdleRounds(t, s, "repo", closeOnlyKey, []string{"h1", "h2", "h3"}, now)
	if !s.NeverReports("repo", closeOnlyKey, now) {
		t.Fatal("three idle heads did not teach the factory")
	}
	req := factoryReq()
	req.RequestID = "reported-" + fmt.Sprint(now.Unix())
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Update(created.ID, "reported", created.Version, json.RawMessage(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.RepoID = "repo"
		dst.Rounds = []FactoryRound{{
			Number: 1, HeadSHA: "h4",
			CI: &FactoryCI{HeadSHA: "h4", Complete: true, ObservedAt: now, Checks: []FactoryCheck{
				{Key: closeOnlyKey, SHA: "h4", Status: "completed", Conclusion: "success", ObservedAt: now},
			}},
		}}
		return nil
	}, now); err != nil {
		t.Fatal(err)
	}
	if s.NeverReports("repo", closeOnlyKey, now) {
		t.Fatal("a check that reported recently was still known not to report")
	}
}

func TestNeverReportsIgnoresAnotherRepository(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	s := openCheckStore(t)
	seedIdleRounds(t, s, "other", closeOnlyKey, []string{"h1", "h2", "h3"}, now)
	if s.NeverReports("repo", closeOnlyKey, now) {
		t.Fatal("another repository's rounds taught this repository")
	}
	if !s.NeverReports("other", closeOnlyKey, now) {
		t.Fatal("the rounds were not counted for their own repository")
	}
}

func TestNeverReportsReadsOldRounds(t *testing.T) {
	observed := time.Date(2026, 12, 25, 12, 0, 0, 0, time.UTC)
	s := openCheckStore(t)
	req := factoryReq()
	req.RequestID = "old-rounds-" + fmt.Sprint(observed.Unix())
	created, err := s.Create(req, observed)
	if err != nil {
		t.Fatal(err)
	}
	started := observed.Add(-11 * time.Minute)
	rounds := make([]FactoryRound, 0, 3)
	for n, head := range []string{"h1", "h2", "h3"} {
		rounds = append(rounds, FactoryRound{
			Number: n + 1, HeadSHA: head,
			CI: &FactoryCI{HeadSHA: head, Complete: true, ObservedAt: observed, Checks: []FactoryCheck{
				{Key: conflictCheck, SHA: head, Status: "completed", Conclusion: "success", URL: "https://forge.example/owner/repo/actions/runs/1/jobs/1", ObservedAt: observed},
				{Key: closeOnlyKey, SHA: head, Status: "pending", URL: "https://forge.example/owner/repo/actions/runs/1/jobs/2", StartedAt: &started, ObservedAt: observed},
			}},
		})
	}
	if _, err := s.Update(created.ID, "old-rounds", created.Version, json.RawMessage(`{"seed":true}`), func(dst *FactoryItem) error {
		dst.RepoID = "repo"
		dst.Rounds = rounds
		return nil
	}, observed); err != nil {
		t.Fatal(err)
	}
	if !s.NeverReports("repo", closeOnlyKey, observed) {
		t.Fatal("rounds recorded before Idle existed were not read")
	}
}

// checkForge answers the forge calls Observe and the ready step make.
type checkForge struct {
	factoryForgeStubs
	pr FactoryPR
	ci FactoryCI
}

func (f *checkForge) ObserveFactoryCI(context.Context, Repo, string, Credential) (FactoryCI, error) {
	return f.ci, nil
}
func (f *checkForge) FindFactoryPR(context.Context, Repo, string, string, Credential) (*FactoryPR, error) {
	return &f.pr, nil
}
func (f *checkForge) GetFactoryPR(context.Context, Repo, int, Credential) (FactoryPR, error) {
	return f.pr, nil
}
func (f *checkForge) SetFactoryDraft(_ context.Context, _ Repo, _ FactoryPR, draft bool, _ Credential) error {
	f.pr.Draft = draft
	return nil
}
func (f *checkForge) UpdateFactoryPRDescription(context.Context, Repo, int, string, Credential) error {
	return nil
}

func TestObserveStampsWhatIsNotWaited(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	s := openCheckStore(t)
	pr := FactoryPR{Number: 1, NodeID: "node", HeadRef: "marshal/factory/item", BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}
	i := loopItem()
	i.Branch = ""
	i.PRs = []FactoryPR{pr}
	i.Approvals[0].Config.ExpectedChecks = []FactoryCheckKey{conflictCheck}
	i.Approvals[0].Config.NoRequiredCIAcknowledged = false
	forge := &checkForge{pr: pr, ci: FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: now, Checks: []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: now},
		{Key: closeOnlyKey, SHA: "head", Status: "pending", ObservedAt: now},
	}}}
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	fx := &factoryEffects{fleet: fleet, workers: newFactoryWorkers(fleet), git: newFactoryGit(fleet), openForge: openForgeWith(forge, forge)}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.SetProjectSettings(func(string) (ProjectSettings, bool) {
		return ProjectSettings{FactoryDefaults: &FactoryDefaults{ChecksNotWaited: []FactoryCheckKey{closeOnlyKey}}}, true
	})
	obs, err := fx.Observe(context.Background(), i)
	if err != nil {
		t.Fatal(err)
	}
	if obs.CI == nil {
		t.Fatal("Observe read no CI evidence")
	}
	for _, c := range obs.CI.Checks {
		if c.Key == closeOnlyKey && c.NotWaited != FactoryNotWaitedChosen {
			t.Fatalf("observed pending check NotWaited = %q, want chosen", c.NotWaited)
		}
	}
}

func TestItemGoesReadyPastACheckThatNeverReports(t *testing.T) {
	s := openCheckStore(t)
	i, published := parkedDeliveryItem(60)
	reviewParked(t, &i, published)
	now := published.Add(time.Minute)
	seedIdleRounds(t, s, i.RepoID, closeOnlyKey, []string{"h1", "h2", "h3"}, now)
	c := NewFactoryController(s, nil, func() time.Time { return now })
	obs := waitingObservation(i, "clean", "")
	started := now.Add(-time.Minute)
	obs.CI = &FactoryCI{HeadSHA: "head", Complete: true, ObservedAt: now, Checks: []FactoryCheck{
		{Key: conflictCheck, SHA: "head", Status: "completed", Conclusion: "success", ObservedAt: now},
		{Key: closeOnlyKey, SHA: "head", Status: "pending", StartedAt: &started, ObservedAt: now},
	}}
	c.markChecks(i, obs.CI)
	got, e, err := AdvanceFactory(i, obs, now)
	if err != nil || e == nil || e.Kind != "set_ready" || got.Decision != nil {
		t.Fatalf("effect=%+v decision=%+v err=%v, want the item to go ready past the check", e, got.Decision, err)
	}
}

func TestReadyStepKeepsThePullRequestReady(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	s := openCheckStore(t)
	i := narratedItem("the issue")
	i.RepoID = "repo"
	i.Approvals[0].Config.ExpectedChecks = []FactoryCheckKey{conflictCheck}
	i.Approvals[0].Config.NoRequiredCIAcknowledged = false
	forge := &checkForge{pr: i.PRs[0], ci: FactoryCI{HeadSHA: "old", Complete: true, ObservedAt: now, Checks: []FactoryCheck{
		{Key: conflictCheck, SHA: "old", Status: "completed", Conclusion: "success", ObservedAt: now},
		{Key: closeOnlyKey, SHA: "old", Status: "pending", ObservedAt: now},
	}}}
	fx := &factoryEffects{openForge: openForgeWith(forge, forge), previewSource: func(context.Context, Repo, PreviewFilter) (*PreviewReport, error) {
		return &PreviewReport{Status: "unavailable"}, nil
	}}
	c := NewFactoryController(s, fx, func() time.Time { return now })
	c.SetProjectSettings(func(string) (ProjectSettings, bool) {
		return ProjectSettings{FactoryDefaults: &FactoryDefaults{ChecksNotWaited: []FactoryCheckKey{closeOnlyKey}}}, true
	})
	out, err := fx.Execute(context.Background(), i, FactoryEffect{ID: "ready", Kind: "set_ready", ExpectedHead: "old", ExpectedBase: "base"})
	if err != nil || !out.Confirmed || out.Error != "" {
		t.Fatalf("ready: %+v %v", out, err)
	}
	if forge.pr.Draft {
		t.Fatal("the pull request was sent back to draft over a check the item did not wait for")
	}
}

func TestMergeGoesPastACheckThatNeverReports(t *testing.T) {
	now := time.Date(2026, 12, 26, 12, 0, 0, 0, time.UTC)
	s := openCheckStore(t)
	req := factoryReq()
	req.RequestID = "merge-close-only-journal"
	req.Config.TargetBranch = "main"
	req.Config.ExpectedChecks = []FactoryCheckKey{conflictCheck}
	req.Config.NoRequiredCIAcknowledged = false
	created, err := s.Create(req, now)
	if err != nil {
		t.Fatal(err)
	}
	item, err := s.Update(created.ID, "merge-close-only-approve", created.Version, json.RawMessage(`{"kind":"approve"}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: now}}
		dst.State = "checking"
		dst.BaseSHA = "base"
		completion := factoryCompletionOf(*dst)
		completion.Links = append(completion.Links, FactoryPRLink{RepoID: "repo", PR: reviewedPR(12), Origin: "user", ObservedAt: now, Fresh: true})
		dst.Completion = &completion
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	seedIdleRounds(t, s, "repo", closeOnlyKey, []string{"h1", "h2", "h3"}, now)
	forge := &batchForge{
		prs: map[int]FactoryPR{12: reviewedPR(12)},
		ci: &FactoryCI{HeadSHA: "head-12", Complete: true, ObservedAt: now, Checks: []FactoryCheck{
			{Key: conflictCheck, SHA: "head-12", Status: "completed", Conclusion: "success", ObservedAt: now},
			{Key: closeOnlyKey, SHA: "head-12", Status: "pending", ObservedAt: now},
		}},
	}
	c := batchController(s, forge, forge, func() time.Time { return now })
	authorizeBatch(t, c, item, "merge-close-only", "merge_and_complete", "squash", "", 12)
	advanceBatches(t, c)
	if len(forge.merges) != 1 || forge.merges[0].Number != 12 {
		t.Fatalf("merges = %+v, want the reviewed merge sent past the check", forge.merges)
	}
}
