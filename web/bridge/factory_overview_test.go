package bridge

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func overviewItem(state string) FactoryItem {
	return FactoryItem{ID: "item-1", Title: "title", State: state}
}

func TestOverviewNow(t *testing.T) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name             string
		item             FactoryItem
		live             *factoryStepWork
		waiting          string
		since            time.Time
		wantKind, wantTi string
		wantDetail       string
	}{
		{"closed merged", FactoryItem{State: "closed", History: []FactoryEvent{{Kind: "completion_merge_confirmed"}}}, nil, "", now, contract.FactoryOverviewNowOver, "Merged", ""},
		{"closed otherwise", overviewItem("closed"), nil, "", now, contract.FactoryOverviewNowOver, "Closed without merging", ""},
		{"draft", overviewItem("draft"), nil, "", now, contract.FactoryOverviewNowPerson, "Waiting for your approval", ""},
		{"hold", FactoryItem{State: "queued", Hold: &FactoryItemHold{Since: now}}, nil, "", now, contract.FactoryOverviewNowPerson, "On hold", ""},
		{"decision", FactoryItem{State: "needs_input", Decision: &FactoryDecision{CreatedAt: now}}, nil, "", now, contract.FactoryOverviewNowPerson, "It needs you", ""},
		{"stopped", overviewItem("stopped"), nil, "", now, contract.FactoryOverviewNowPerson, "Paused", ""},
		{
			"ready",
			FactoryItem{State: "ready", Rounds: []FactoryRound{{Number: 1, CI: &FactoryCI{Checks: []FactoryCheck{{Conclusion: "success"}}}, Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{{Severity: "nit"}}}}}},
			nil, "", now, contract.FactoryOverviewNowReady, "Ready to merge", "Reviewed once. All 1 checks passed. 1 small note was left open.",
		},
		{
			"implement caused by review",
			FactoryItem{
				State:   "checking",
				Rounds:  []FactoryRound{{Number: 2, Causes: []string{contract.FactoryRoundCauseReview}}},
				Effects: []FactoryEffect{{ID: "e", Kind: "implement", Status: "dispatched", Round: 2}},
			},
			nil, "", now, contract.FactoryOverviewNowWorking, "Fixing what the review found", "",
		},
		{
			"implement caused by ci",
			FactoryItem{
				State:   "checking",
				Rounds:  []FactoryRound{{Number: 2, Causes: []string{contract.FactoryRoundCauseCI}}},
				Effects: []FactoryEffect{{ID: "e", Kind: "implement", Status: "dispatched", Round: 2}},
			},
			nil, "", now, contract.FactoryOverviewNowWorking, "Fixing the failed checks", "",
		},
		{
			"implement caused by conflict",
			FactoryItem{
				State:   "checking",
				Rounds:  []FactoryRound{{Number: 2, Causes: []string{contract.FactoryRoundCauseConflict}}},
				Effects: []FactoryEffect{{ID: "e", Kind: "implement", Status: "dispatched", Round: 2}},
			},
			nil, "", now, contract.FactoryOverviewNowWorking, "Resolving a conflict with the target branch", "",
		},
		{
			"implement building a step",
			FactoryItem{
				State:     "checking",
				Approvals: []FactoryApproval{{Revision: 1, Plan: "## Task 1: One\n**Files.** `a.go`\n"}},
				Effects:   []FactoryEffect{{ID: "e", Kind: "implement", Status: "dispatched", Round: 1}},
			},
			&factoryStepWork{Touched: []string{"a.go"}},
			"", now, contract.FactoryOverviewNowWorking, "Building step 1 of 1: One", "",
		},
		{
			"implement otherwise",
			FactoryItem{State: "checking", Effects: []FactoryEffect{{ID: "e", Kind: "implement", Status: "dispatched", Round: 1}}},
			nil, "", now, contract.FactoryOverviewNowWorking, "Building the change", "",
		},
		{
			"review ocr running",
			FactoryItem{
				State:   "checking",
				Rounds:  []FactoryRound{{Number: 1, StartedAt: now.Add(-time.Minute), OCRRun: &FactoryOCRRun{State: factoryOCRStateRunning}}},
				Effects: []FactoryEffect{{ID: "e", Kind: "review", Status: "dispatched", CreatedAt: now}},
			},
			nil, "", now, contract.FactoryOverviewNowWorking, "Reviewing round 1: the automated review is running", "The reviewer starts when it is done.",
		},
		{
			"review otherwise",
			FactoryItem{
				State:   "checking",
				Rounds:  []FactoryRound{{Number: 1, StartedAt: now.Add(-time.Minute)}},
				Effects: []FactoryEffect{{ID: "e", Kind: "review", Status: "dispatched", CreatedAt: now}},
			},
			nil, "", now, contract.FactoryOverviewNowWorking, "Reviewing round 1", "",
		},
		{
			"review with no round",
			FactoryItem{State: "checking", Effects: []FactoryEffect{{ID: "e", Kind: "review", Status: "dispatched", CreatedAt: now}}},
			nil, "", now, contract.FactoryOverviewNowWorking, "Reviewing the change", "",
		},
		{
			"spawn",
			FactoryItem{State: "queued", Effects: []FactoryEffect{{ID: "e", Kind: "spawn", Status: "prepared", WorkerRole: "implementer"}}},
			nil, "", now, contract.FactoryOverviewNowWorking, "Starting the implementer", "",
		},
		{
			"publish",
			FactoryItem{State: "checking", Effects: []FactoryEffect{{ID: "e", Kind: "publish", Status: "dispatched"}}},
			nil, "", now, contract.FactoryOverviewNowWorking, "Sending the change to its pull request", "",
		},
		{
			"stack",
			FactoryItem{State: "queued", Effects: []FactoryEffect{{ID: "e", Kind: "restack", Status: "dispatched"}}},
			nil, "", now, contract.FactoryOverviewNowWorking, "Bringing the branch up to date", "",
		},
		{
			"other step",
			FactoryItem{State: "checking", Effects: []FactoryEffect{{ID: "e", Kind: "seed", Status: "dispatched"}}},
			nil, "", now, contract.FactoryOverviewNowWorking, "Finishing the round", "",
		},
		{"waiting checks", overviewItem("checking"), nil, contract.FactoryWaitingChecks, now, contract.FactoryOverviewNowWaiting, "Waiting for its checks", ""},
		{"waiting target", overviewItem("checking"), nil, contract.FactoryWaitingTarget, now, contract.FactoryOverviewNowWaiting, "Waiting for its checks", ""},
		{"waiting need", overviewItem("queued"), nil, contract.FactoryWaitingNeed, now, contract.FactoryOverviewNowWaiting, "Waiting for another work item", ""},
		{"waiting not alongside", overviewItem("queued"), nil, contract.FactoryWaitingNotAlongside, now, contract.FactoryOverviewNowWaiting, "Waiting for another work item", ""},
		{"waiting lane", overviewItem("queued"), nil, contract.FactoryWaitingLane, now, contract.FactoryOverviewNowWaiting, "Waiting for a free worker", ""},
		{"waiting slot", overviewItem("queued"), nil, contract.FactoryWaitingSlot, now, contract.FactoryOverviewNowWaiting, "Waiting for a free worker", ""},
		{"waiting disk", overviewItem("queued"), nil, contract.FactoryWaitingDisk, now, contract.FactoryOverviewNowWaiting, "Waiting for disk space", ""},
		{"waiting provider", overviewItem("queued"), nil, contract.FactoryWaitingProvider, now, contract.FactoryOverviewNowWaiting, "Waiting for the model provider", ""},
		{"waiting forge", overviewItem("checking"), nil, contract.FactoryWaitingForge, now, contract.FactoryOverviewNowWaiting, "Waiting for the code host", ""},
		{"waiting host", overviewItem("queued"), nil, contract.FactoryWaitingHost, now, contract.FactoryOverviewNowWaiting, "Waiting for its machine", ""},
		{"waiting unreachable", overviewItem("queued"), nil, contract.FactoryWaitingUnreachable, now, contract.FactoryOverviewNowWaiting, "Waiting for its machine", ""},
		{"anything else", overviewItem("queued"), nil, "", now, contract.FactoryOverviewNowWaiting, "Between steps", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			steps := factoryPlanSteps(mustPlan(tc.item))
			overviewSteps := factoryStepStates(tc.item, steps, tc.live)
			now := factoryOverviewNow(tc.item, steps, overviewSteps, tc.live, tc.waiting, tc.since)
			if now.Kind != tc.wantKind || now.Title != tc.wantTi {
				t.Fatalf("now = %+v, want %s %q", now, tc.wantKind, tc.wantTi)
			}
			if tc.wantDetail != "" && now.Detail != tc.wantDetail {
				t.Fatalf("detail = %q, want %q", now.Detail, tc.wantDetail)
			}
		})
	}
}

func mustPlan(item FactoryItem) string {
	plan, _ := factoryItemPlan(item)
	return plan
}

func TestOverviewGoal(t *testing.T) {
	cases := []struct {
		name, plan, want string
	}{
		{"goal dot label", "**Goal.** Build the thing.\n\n## Task 1: One\n", "Build the thing."},
		{"goal colon label", "**Goal:** Ship it.\n", "Ship it."},
		{"plain label", "Goal: Do it well.\n\n## Task 1: One\n", "Do it well."},
		{"three lines", "**Goal.** One line\nand two lines\nand three lines.\n\n## Task 1: One\n", "One line and two lines and three lines."},
		{"goal heading", "# Plan\n\n## Goal\n\nUnder the heading.\n\n## Task 1: One\n", "Under the heading."},
		{"labels on the next lines", "**Goal:** One thing.\n**Spec:** `a.md`\n**Needs:** none", "One thing."},
		{"a goal over two lines before a label", "**Goal:** One thing\nand another.\n**Spec:** `a.md`\n", "One thing and another."},
		{"bold words inside the goal", "**Goal:** One thing\n**Only** this stays.\n**Spec:** `a.md`\n", "One thing **Only** this stays."},
		{"none", "## Task 1: One\n", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryPlanGoal(tc.plan); got != tc.want {
				t.Fatalf("goal = %q, want %q", got, tc.want)
			}
		})
	}
	long := "First sentence is here. " + strings.Repeat("This is a sentence. ", 40)
	got := factoryPlanGoal("**Goal.** " + long + "\n")
	if len([]rune(got)) > 400 {
		t.Fatalf("long goal is %d runes, want at most 400", len([]rune(got)))
	}
	if !strings.HasSuffix(got, ".") {
		t.Fatalf("long goal cut mid-sentence: %q", got)
	}
}

func TestFactoryFirstSentencesKeepsPathsWhole(t *testing.T) {
	text := "Changed web/bridge/http.go to fix it. Left the rest untouched."
	if got := factoryFirstSentences(text, 2); got != text {
		t.Fatalf("sentences = %q, want whole text", got)
	}
	text2 := "Changed `web/bridge/http.go` to fix it. Left the rest untouched."
	if got := factoryFirstSentences(text2, 2); got != text2 {
		t.Fatalf("sentences = %q, want whole text", got)
	}
	if got := factoryFirstSentences(text, 1); got != "Changed web/bridge/http.go to fix it." {
		t.Fatalf("first sentence = %q", got)
	}
}

func TestOverviewRoundTimes(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{
		ID: "item-1", CreatedAt: t0,
		Rounds: []FactoryRound{
			{Number: 1, StartedAt: t0, Review: &FactoryReport{Outcome: "complete", OperationID: "e-rv"}},
			{Number: 2, StartedAt: t0.Add(200 * time.Second)},
		},
		Effects: []FactoryEffect{
			{ID: "e1", Kind: "implement", Status: "completed", Round: 1, CreatedAt: t0},
			{ID: "e-pub", Kind: "publish", Status: "completed", Round: 0, CreatedAt: t0.Add(60 * time.Second)},
			{ID: "e-rv", Kind: "review", Status: "completed", Round: 0, CreatedAt: t0.Add(90 * time.Second)},
		},
		History: []FactoryEvent{
			{Kind: "effect_completed", EffectID: "e1", At: t0.Add(60 * time.Second), Message: "implement"},
			{Kind: "effect_completed", EffectID: "e-pub", At: t0.Add(80 * time.Second), Message: "publish"},
			{Kind: "effect_completed", EffectID: "e-rv", At: t0.Add(110 * time.Second), Message: "review"},
			{Kind: "question", At: t0.Add(110 * time.Second)},
			{Kind: "answer", At: t0.Add(140 * time.Second)},
		},
	}
	rounds := factoryOverviewRounds(item, t0.Add(300*time.Second))
	if len(rounds) != 2 {
		t.Fatalf("rounds = %+v", rounds)
	}
	r1 := rounds[1]
	if r1.Number != 1 {
		t.Fatalf("newest first order: %+v", rounds)
	}
	if r1.BuildSeconds != 80 || r1.ChecksSeconds != 10 || r1.ReviewSeconds != 20 || r1.PersonSeconds != 30 {
		t.Fatalf("round 1 times = %+v", r1)
	}
	if !r1.EndedAt.Equal(t0.Add(200 * time.Second)) {
		t.Fatalf("round 1 ended = %v", r1.EndedAt)
	}
}

func TestOverviewRoundSentBackByChecksEndsAtTheNext(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{
		ID: "item-1", CreatedAt: t0,
		Rounds: []FactoryRound{
			{Number: 1, StartedAt: t0},
			{Number: 2, StartedAt: t0.Add(60 * time.Second), Causes: []string{contract.FactoryRoundCauseCI}},
		},
	}
	rounds := factoryOverviewRounds(item, t0.Add(120*time.Second))
	if len(rounds) != 2 || rounds[1].Number != 1 {
		t.Fatalf("rounds = %+v", rounds)
	}
	if !rounds[1].EndedAt.Equal(t0.Add(60 * time.Second)) {
		t.Fatalf("round 1 ended = %v, want next round start", rounds[1].EndedAt)
	}
	if rounds[1].Line != "Its checks failed." {
		t.Fatalf("round 1 line = %q", rounds[1].Line)
	}
}

func TestOverviewRoundLines(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	twoFaults := &FactoryReport{Outcome: "complete", Summary: "s", Findings: []ReviewFinding{
		{Severity: "blocking", Title: "A"}, {Severity: "blocking", Title: "B"},
	}}
	cases := []struct {
		name string
		r    FactoryRound
		next *FactoryRound
		want string
	}{
		{"one fault", FactoryRound{Number: 1, Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{{Severity: "blocking", Title: "A"}}}}, &FactoryRound{Number: 2, Causes: []string{contract.FactoryRoundCauseReview}}, "Sent back: 1 fault. A"},
		{"two faults", FactoryRound{Number: 1, Review: twoFaults}, &FactoryRound{Number: 2, Causes: []string{contract.FactoryRoundCauseReview}}, "Sent back: 2 faults. The first: A"},
		{"checks failed", FactoryRound{Number: 1}, &FactoryRound{Number: 2, Causes: []string{contract.FactoryRoundCauseCI}}, "Its checks failed."},
		{"conflict", FactoryRound{Number: 1}, &FactoryRound{Number: 2, Causes: []string{contract.FactoryRoundCauseConflict}}, "It conflicted with the target branch."},
		{"continued", FactoryRound{Number: 1}, &FactoryRound{Number: 2, Causes: []string{contract.FactoryRoundCauseContinuation}}, "Continued in round 2."},
		{"passed", FactoryRound{Number: 1, Review: &FactoryReport{Outcome: "complete"}}, nil, "Passed review."},
		{"passed with one nit", FactoryRound{Number: 1, Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{{Severity: "nit"}}}}, nil, "Passed review with 1 small note."},
		{"passed with nits", FactoryRound{Number: 1, Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{{Severity: "nit"}, {Severity: "nit"}}}}, nil, "Passed review with 2 small notes."},
		{"fixing review", FactoryRound{Number: 2, Causes: []string{contract.FactoryRoundCauseReview}}, nil, "Fixes what round 1 found."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := FactoryItem{Rounds: []FactoryRound{tc.r}}
			if tc.next != nil {
				item.Rounds = append(item.Rounds, *tc.next)
			}
			running := tc.r.Review == nil && len(item.Rounds) == 1 && tc.r.Causes != nil
			got := factoryOverviewRoundLine(item, tc.r, running)
			if got != tc.want {
				t.Fatalf("line = %q, want %q", got, tc.want)
			}
		})
	}
	_ = t0
}

func TestOverviewWorkers(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	impl := &FactoryWorker{AgentID: "impl", SessionID: "s-impl", Role: "implementer"}
	rev := &FactoryWorker{AgentID: "rev", SessionID: "s-rev", Role: "reviewer"}
	ocrRev := &FactoryWorker{AgentID: "ocr-rev", SessionID: "s-ocr", Role: "reviewer"}
	// A review is journalled with round 0; its round is the one whose review
	// names it, or else the newest round started when it was made.
	item := FactoryItem{
		ID: "item-1", CreatedAt: t0,
		Workers: []FactoryWorker{
			{AgentID: "impl", SessionID: "s-impl", Role: "implementer"},
			{AgentID: "rev", SessionID: "s-rev", Role: "reviewer"},
			{AgentID: "ocr-rev", SessionID: "s-ocr", Role: "reviewer"},
			{AgentID: "idle", SessionID: "s-idle", Role: "reviewer"},
		},
		Rounds: []FactoryRound{
			{Number: 1, StartedAt: t0},
			{Number: 2, StartedAt: t0.Add(time.Hour), Review: &FactoryReport{Outcome: "complete", OperationID: "e3", Findings: []ReviewFinding{{Severity: "blocking", Title: "bad"}}}},
			{Number: 3, StartedAt: t0.Add(2 * time.Hour), OCRRun: &FactoryOCRRun{State: factoryOCRStateRunning}},
		},
		Effects: []FactoryEffect{
			{ID: "e1", Kind: "implement", Status: "completed", Round: 1, Worker: impl, CreatedAt: t0},
			{ID: "e2", Kind: "implement", Status: "completed", Round: 2, Worker: impl, CreatedAt: t0.Add(time.Hour)},
			{ID: "e3", Kind: "review", Status: "completed", Round: 0, Worker: rev, CreatedAt: t0.Add(90 * time.Minute)},
			{ID: "e4", Kind: "review", Status: "dispatched", Round: 0, Worker: ocrRev, CreatedAt: t0.Add(2 * time.Hour)},
		},
	}
	got := factoryOverviewWorkers(item, nil, t0.Add(2*time.Hour+30*time.Second))
	byAgent := map[string]contract.FactoryOverviewWorker{}
	for _, w := range got {
		byAgent[w.AgentID] = w
	}
	if len(got) != 4 {
		t.Fatalf("workers = %+v", got)
	}
	if w := byAgent["impl"]; w.Round != 2 || w.State != contract.FactoryOverviewWorkerFinished || w.Line != "Finished round 2" {
		t.Fatalf("implementer row = %+v", w)
	}
	if w := byAgent["rev"]; w.Round != 2 || w.State != contract.FactoryOverviewWorkerFinished || w.Line != "Finished, sent it back" {
		t.Fatalf("reviewer row = %+v", w)
	}
	if w := byAgent["ocr-rev"]; w.Round != 3 || w.State != contract.FactoryOverviewWorkerWorking || w.Line != "Waiting for the automated review" {
		t.Fatalf("ocr reviewer row = %+v", w)
	}
	if w := byAgent["idle"]; w.State != contract.FactoryOverviewWorkerWaiting || w.Line != "Not started yet" {
		t.Fatalf("idle row = %+v", w)
	}
	// Newest worker first.
	if got[0].AgentID != "idle" {
		t.Fatalf("worker order = %+v, want newest first", got)
	}
}

// reviewedRound is a round whose review finished on its own, as a real item
// records it: the review's operation id is the effect that made it.
func reviewedRound(number int, started time.Time, operationID string, findings ...ReviewFinding) FactoryRound {
	return FactoryRound{
		Number: number, StartedAt: started,
		Review: &FactoryReport{Outcome: "complete", OperationID: operationID, Findings: findings},
	}
}

// A review's effect carries round 0 and the Overview names the round it
// belongs to: round 2 while round 2 is being reviewed.
func TestReviewingNamesItsRound(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	item := FactoryItem{
		State: "checking",
		Rounds: []FactoryRound{
			reviewedRound(1, t0, "rev-1", ReviewFinding{Severity: "blocking", Title: "bad"}),
			{Number: 2, StartedAt: t0.Add(time.Hour)},
		},
		Effects: []FactoryEffect{
			{ID: "rev-2", Kind: "review", Status: "dispatched", Round: 0, CreatedAt: t0.Add(90 * time.Minute)},
		},
	}
	now := factoryOverviewNow(item, nil, nil, nil, "", time.Time{})
	if now.Title != "Reviewing round 2" {
		t.Fatalf("title = %q, want %q", now.Title, "Reviewing round 2")
	}
}

func TestReviewingSaysTheAutomatedReviewIsRunning(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	reviewer := &FactoryWorker{AgentID: "rev", SessionID: "s-rev", Role: "reviewer"}
	item := FactoryItem{
		State:   "checking",
		Workers: []FactoryWorker{{AgentID: "rev", SessionID: "s-rev", Role: "reviewer"}},
		Rounds: []FactoryRound{
			{Number: 1, StartedAt: t0, OCRRun: &FactoryOCRRun{State: factoryOCRStateRunning}},
		},
		Effects: []FactoryEffect{
			{ID: "rev-1", Kind: "review", Status: "dispatched", Round: 0, Worker: reviewer, CreatedAt: t0.Add(time.Minute)},
		},
	}
	now := factoryOverviewNow(item, nil, nil, nil, "", time.Time{})
	if want := "Reviewing round 1: the automated review is running"; now.Title != want {
		t.Fatalf("title = %q, want %q", now.Title, want)
	}
	workers := factoryOverviewWorkers(item, nil, t0.Add(2*time.Minute))
	if len(workers) != 1 {
		t.Fatalf("workers = %+v", workers)
	}
	if w := workers[0]; w.Round != 1 || w.Line != "Waiting for the automated review" {
		t.Fatalf("reviewer row = %+v, want round 1 waiting for the automated review", w)
	}
}

// Each reviewer says whether its round sent the work back, and which round it
// reviewed.
func TestAReviewerThatSentItBackSaysSo(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	first := &FactoryWorker{AgentID: "rev-a", SessionID: "s-a", Role: "reviewer"}
	second := &FactoryWorker{AgentID: "rev-b", SessionID: "s-b", Role: "reviewer"}
	item := FactoryItem{
		ID: "item-1", CreatedAt: t0,
		Workers: []FactoryWorker{
			{AgentID: "rev-a", SessionID: "s-a", Role: "reviewer"},
			{AgentID: "rev-b", SessionID: "s-b", Role: "reviewer"},
		},
		Rounds: []FactoryRound{
			reviewedRound(1, t0, "rv-1", ReviewFinding{Severity: "blocking", Title: "bad"}),
			reviewedRound(2, t0.Add(time.Hour), "rv-2"),
		},
		Effects: []FactoryEffect{
			{ID: "rv-1", Kind: "review", Status: "completed", Round: 0, Worker: first, CreatedAt: t0.Add(10 * time.Minute)},
			{ID: "rv-2", Kind: "review", Status: "completed", Round: 0, Worker: second, CreatedAt: t0.Add(70 * time.Minute)},
		},
	}
	byAgent := map[string]contract.FactoryOverviewWorker{}
	for _, w := range factoryOverviewWorkers(item, nil, t0.Add(2*time.Hour)) {
		byAgent[w.AgentID] = w
	}
	if w := byAgent["rev-a"]; w.Round != 1 || w.Line != "Finished, sent it back" {
		t.Fatalf("round 1 reviewer = %+v, want round 1 sent it back", w)
	}
	if w := byAgent["rev-b"]; w.Round != 2 || w.Line != "Finished, passed it" {
		t.Fatalf("round 2 reviewer = %+v, want round 2 passed it", w)
	}
}

// A review whose round no record names is never given round 0.
func TestTheOverviewNeverSaysRoundZero(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	reviewer := &FactoryWorker{AgentID: "rev", SessionID: "s-rev", Role: "reviewer"}
	item := FactoryItem{
		ID: "item-1", State: "checking", CreatedAt: t0,
		Workers: []FactoryWorker{{AgentID: "rev", SessionID: "s-rev", Role: "reviewer"}},
		Effects: []FactoryEffect{
			{ID: "rv-1", Kind: "review", Status: "completed", Round: 0, Worker: reviewer, CreatedAt: t0},
			{ID: "rv-2", Kind: "review", Status: "dispatched", Round: 0, Worker: reviewer, CreatedAt: t0.Add(time.Minute)},
		},
	}
	now := t0.Add(2 * time.Minute)
	ov := factoryOverview(item, nil, "", time.Time{}, now)
	if ov.Now.Title != "Reviewing the change" {
		t.Fatalf("title = %q, want %q", ov.Now.Title, "Reviewing the change")
	}
	workers := factoryOverviewWorkers(item, nil, now)
	if len(workers) != 1 || workers[0].Round != 0 || workers[0].Line != "Reviewing the change" {
		t.Fatalf("worker = %+v, want no round and reviewing the change", workers)
	}
	data, err := json.Marshal(ov)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(data)), "round 0") {
		t.Fatalf("overview says round 0: %s", data)
	}
}

// A review that carries a number gets the same answer as the statistics: a
// number no round matches (here, another approval revision) names no round,
// and a number that matches names it.
func TestANumberedReviewGetsTheSharedAnswer(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	reviewer := &FactoryWorker{AgentID: "rev", SessionID: "s-rev", Role: "reviewer"}
	item := FactoryItem{
		ID: "item-1", CreatedAt: t0,
		Workers: []FactoryWorker{{AgentID: "rev", SessionID: "s-rev", Role: "reviewer"}},
		Rounds:  []FactoryRound{{Number: 2, ApprovalRevision: 2, StartedAt: t0}},
		Effects: []FactoryEffect{
			{ID: "rv-mismatch", Kind: "review", Status: "dispatched", Round: 2, ApprovalRevision: 1, Worker: reviewer, CreatedAt: t0.Add(time.Minute)},
		},
	}
	now := t0.Add(2 * time.Minute)
	if got := factoryOverviewNow(item, nil, nil, nil, "", time.Time{}); got.Title != "Reviewing the change" {
		t.Fatalf("mismatched revision title = %q, want %q", got.Title, "Reviewing the change")
	}
	if w := factoryOverviewWorkers(item, nil, now); len(w) != 1 || w[0].Round != 0 {
		t.Fatalf("mismatched revision row = %+v, want no round", w)
	}
	item.Effects[0].ApprovalRevision = 2
	if got := factoryOverviewNow(item, nil, nil, nil, "", time.Time{}); got.Title != "Reviewing round 2" {
		t.Fatalf("matching revision title = %q, want %q", got.Title, "Reviewing round 2")
	}
}

// One note and one fault are each counted and worded for one.
func TestOverviewCountsOneThing(t *testing.T) {
	t0 := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	note := ReviewFinding{Severity: "nit", Title: "tidy"}
	ready := FactoryItem{
		State:  "ready",
		Rounds: []FactoryRound{reviewedRound(1, t0, "rv-1", note)},
	}
	if got, want := factoryOverviewReadyDetail(ready), "Reviewed once. 1 small note was left open."; got != want {
		t.Fatalf("ready detail = %q, want %q", got, want)
	}
	passed := FactoryRound{Number: 1, Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{note}}}
	if got, want := factoryOverviewRoundLine(FactoryItem{Rounds: []FactoryRound{passed}}, passed, false), "Passed review with 1 small note."; got != want {
		t.Fatalf("passed line = %q, want %q", got, want)
	}
	sent := FactoryRound{Number: 1, Review: &FactoryReport{Outcome: "complete", Findings: []ReviewFinding{{Severity: "blocking", Title: "A"}}}}
	item := FactoryItem{Rounds: []FactoryRound{sent, {Number: 2, Causes: []string{contract.FactoryRoundCauseReview}}}}
	if got, want := factoryOverviewRoundLine(item, sent, false), "Sent back: 1 fault. A"; got != want {
		t.Fatalf("sent back line = %q, want %q", got, want)
	}
}

func overviewRoute(t *testing.T) (*FactoryStore, *Server, time.Time) {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	controller := NewFactoryController(store, nil, func() time.Time { return now })
	srv := &Server{mux: http.NewServeMux()}
	api := NewFactoryAPI(store, controller, nil)
	srv.factoryRoutes(api)
	srv.factoryItemOverviewRoute(api)
	return store, srv, now
}

func overviewGet(t *testing.T, srv *Server, id string) (int, contract.FactoryItemOverview) {
	t.Helper()
	resp := doReq(t, srv, http.MethodGet, "/api/factory/items/"+url.PathEscape(id)+"/overview", nil, nil)
	var ov contract.FactoryItemOverview
	if resp.Code == http.StatusOK {
		if err := json.Unmarshal(resp.Body.Bytes(), &ov); err != nil {
			t.Fatalf("decode overview: %v\n%s", err, resp.Body.String())
		}
	}
	return resp.Code, ov
}

func TestOverviewRoute(t *testing.T) {
	store, srv, _ := overviewRoute(t)
	item := statusItem(t, store, "ov-draft", func(dst *FactoryItem) error {
		dst.State = "draft"
		return nil
	})
	code, ov := overviewGet(t, srv, item.ID)
	if code != http.StatusOK {
		t.Fatalf("overview answered %d", code)
	}
	if ov.Steps == nil || ov.Rounds == nil || ov.Workers == nil {
		t.Fatalf("empty lists encoded as null: %+v", ov)
	}
	if len(ov.Steps) != 0 || len(ov.Rounds) != 0 || len(ov.Workers) != 0 {
		t.Fatalf("draft overview = %+v", ov)
	}
	if code, _ := overviewGet(t, srv, "nope"); code != http.StatusNotFound {
		t.Fatalf("unknown item answered %d, want 404", code)
	}
}

func TestOverviewRouteReadsNoCheckoutWhenNothingIsBuilding(t *testing.T) {
	store, srv, now := overviewRoute(t)
	dir := t.TempDir()
	mustGit(t, dir, "init", "--initial-branch=main")
	mustGit(t, dir, "config", "user.email", "test@example.com")
	mustGit(t, dir, "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustGit(t, dir, "add", "a.go")
	mustGit(t, dir, "commit", "-m", "step one\n\nPlan-step: 1")
	out, err := exec.Command("git", "-C", dir, "rev-parse", "HEAD~0").Output()
	if err != nil {
		t.Fatal(err)
	}
	head := strings.TrimSpace(string(out))
	// A base commit before the numbered one.
	if err := os.WriteFile(filepath.Join(dir, "b.go"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	item := statusItem(t, store, "ov-idle", func(dst *FactoryItem) error {
		dst.State = "queued"
		dst.BaseSHA = head
		dst.Draft.Plan = "## Task 1: One\n**Files.** `a.go`\n"
		dst.Workers = []FactoryWorker{{AgentID: "impl-idle", Role: "implementer"}}
		return nil
	})
	// The controller's fleet has no agent named impl-idle, so a read would also
	// find nothing; the point is the item's steps come from the journal only.
	code, ov := overviewGet(t, srv, item.ID)
	if code != http.StatusOK {
		t.Fatalf("overview answered %d", code)
	}
	if len(ov.Steps) != 1 || ov.Steps[0].State != contract.FactoryOverviewStepPending {
		t.Fatalf("steps = %+v, want pending from the journal alone", ov.Steps)
	}
	_ = now
}

func TestOverviewReviewListsPlanCommandsWithoutChecks(t *testing.T) {
	plan := "# Plan\n\n## Task 1: one\n\n**Verify:** `go test ./pkg` and `go test ./... && go vet ./...`\n"
	item := FactoryItem{ID: "item", State: "queued"}
	rv := factoryOverviewReview(item, plan, FactoryConfig{})
	if rv == nil {
		t.Fatal("Review part is absent for a draft")
	}
	if len(rv.Commands) != 1 || rv.Commands[0] != "go test ./pkg" {
		t.Fatalf("commands = %v, want the runnable plan command", rv.Commands)
	}
	if len(rv.Unrunnable) != 1 || !strings.Contains(rv.Unrunnable[0], "&&") {
		t.Fatalf("unrunnable = %v, want the shell command listed", rv.Unrunnable)
	}
	if rv.CanChange != true {
		t.Fatal("CanChange = false for an item that is not ready")
	}
	// A configured check means the factory does not run the plan's commands.
	rv = factoryOverviewReview(item, plan, FactoryConfig{PrePushCheck: &FactoryPrePushCheck{Command: []string{"check.sh"}}})
	if len(rv.Commands) != 0 || len(rv.Unrunnable) != 0 {
		t.Fatalf("commands = %v unrunnable = %v, want none beside a configured check", rv.Commands, rv.Unrunnable)
	}
}

func TestOverviewReviewSuggestedByThePlan(t *testing.T) {
	item := FactoryItem{ID: "item", State: "draft"}
	yes := factoryOverviewReview(item, "**Review:** skip if everything passes\n\n## Task 1: one\n", FactoryConfig{})
	if yes == nil || !yes.Suggested {
		t.Fatalf("Suggested = %v, want true for the plan's line", yes)
	}
	no := factoryOverviewReview(item, "## Task 1: one\n\n**Review:** skip if everything passes\n", FactoryConfig{})
	if no == nil || no.Suggested {
		t.Fatalf("Suggested = %v, want false when the line is after the first task", no)
	}
}

func TestOverviewRoundSaysNotReviewed(t *testing.T) {
	r := FactoryRound{Number: 1, HeadSHA: "head", ReviewSkip: &FactoryReviewSkip{HeadSHA: "head", At: time.Now().UTC()}}
	if got := factoryOverviewRoundLine(FactoryItem{Rounds: []FactoryRound{r}}, r, false); got != "Not reviewed, by your choice." {
		t.Fatalf("round line = %q", got)
	}
	item := FactoryItem{State: "ready", Rounds: []FactoryRound{{Number: 1, HeadSHA: "head", CI: &FactoryCI{HeadSHA: "head", Checks: []FactoryCheck{{Conclusion: "success"}}}, ReviewSkip: &FactoryReviewSkip{HeadSHA: "head"}}}}
	if got := factoryOverviewReadyDetail(item); !strings.Contains(got, "Not reviewed, by your choice.") {
		t.Fatalf("ready detail = %q, want the skip said", got)
	}
}
