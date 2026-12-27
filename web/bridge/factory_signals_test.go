package bridge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// signalTestItem is a live item with one approval and the routes a signal test
// names.
func signalTestItem(id string, maxRounds int) FactoryItem {
	req := factoryReqNamed(id, "Item "+id)
	req.Config.RepoID = "repo-1"
	req.Config.ProjectRoot = "/repo"
	req.Config.MaxRounds = maxRounds
	req.Config.ImplementerRouting = factoryModelRouting("vendor/implementer", "")
	req.Config.ReviewerRouting = factoryModelRouting("vendor/reviewer", "")
	return FactoryItem{
		ID: id, Title: req.Title, State: "implementing", Stage: "implement",
		ProjectRoot: "/repo", RepoID: "repo-1",
		Draft: req,
		Approvals: []FactoryApproval{{
			Revision: 1, Plan: req.Plan, Spec: req.Spec, Config: req.Config,
			PlanHash: FactoryPlanHash(req.Plan, req.Spec), ApprovedAt: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC),
		}},
		Grants: []FactoryGrant{{ID: "initial", AdditionalRounds: maxRounds}},
	}
}

func signalReviewRound(number int, findings []ReviewFinding) FactoryRound {
	return FactoryRound{
		Number:           number,
		ApprovalRevision: 1,
		HeadSHA:          "head-" + string(rune('0'+number)),
		Review: &FactoryReport{
			Outcome:          "complete",
			InputsAccessible: true,
			Findings:         findings,
		},
	}
}

func signalReviewEffect(id string, round int, model string, start, end time.Time) FactoryEffect {
	return FactoryEffect{
		ID:               id,
		Kind:             "review",
		Status:           "completed",
		WorkerRole:       "reviewer",
		Round:            round,
		ApprovalRevision: 1,
		CreatedAt:        start,
		PoolRoute:        &FactoryProviderPoolRoute{Model: model},
		Outcome: &FactoryOutcome{
			EffectID:  id,
			Confirmed: true,
			Report:    &FactoryReport{Outcome: "complete"},
		},
	}
}

func TestItemSignalFindingRepeat(t *testing.T) {
	item := signalTestItem("signal-repeat", 5)
	finding := ReviewFinding{Severity: "should-fix", Title: " Missing test ", Path: "a.go"}
	item.Rounds = []FactoryRound{
		signalReviewRound(1, []ReviewFinding{finding}),
		signalReviewRound(2, []ReviewFinding{finding}),
	}
	got := factoryItemSignals(item, factorySignalBase{}, time.Now().UTC())
	var repeat *FactorySignal
	for n := range got {
		if got[n].Kind == "finding_repeat" {
			repeat = &got[n]
		}
	}
	if repeat == nil {
		t.Fatalf("no finding_repeat signal in %+v", got)
	}
	if repeat.Severity != "warn" {
		t.Fatalf("finding_repeat severity = %q, want warn", repeat.Severity)
	}
	if repeat.Reviews != 2 {
		t.Fatalf("finding_repeat reviews = %d, want 2", repeat.Reviews)
	}
	if want := `"Missing test" raised in 2 reviews`; repeat.Text != want {
		t.Fatalf("finding_repeat text = %q, want %q", repeat.Text, want)
	}

	// A finding raised once is not repeated.
	item.Rounds = item.Rounds[:1]
	if got := factoryItemSignals(item, factorySignalBase{}, time.Now().UTC()); hasSignal(got, "finding_repeat") {
		t.Fatalf("one review raised finding_repeat: %+v", got)
	}
}

func TestItemSignalSlowTurn(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	item := signalTestItem("signal-slow", 5)
	item.Effects = []FactoryEffect{{
		ID: "e1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
		Round: 1, ApprovalRevision: 1, CreatedAt: now.Add(-11 * time.Minute),
		PoolRoute: &FactoryProviderPoolRoute{Model: "vendor/model-a"},
	}}
	base := factorySignalBase{Median: map[string]int{"implementer/vendor/model-a": 300}}
	got := factoryItemSignals(item, base, now)
	var slow *FactorySignal
	for n := range got {
		if got[n].Kind == "slow_turn" {
			slow = &got[n]
		}
	}
	if slow == nil {
		t.Fatalf("no slow_turn signal in %+v", got)
	}
	if slow.Severity != "info" {
		t.Fatalf("slow_turn severity = %q, want info", slow.Severity)
	}
	if want := "implementer turn running 11m (usual 5m)"; slow.Text != want {
		t.Fatalf("slow_turn text = %q, want %q", slow.Text, want)
	}

	// Past 80% of a known request ceiling it warns.
	base.Ceiling = 12 * time.Minute
	item.Effects[0].CreatedAt = now.Add(-11 * time.Minute)
	got = factoryItemSignals(item, base, now)
	if !hasSignal(got, "slow_turn") {
		t.Fatalf("no slow_turn past 80%% of the ceiling: %+v", got)
	}
	for _, s := range got {
		if s.Kind == "slow_turn" && s.Severity != "warn" {
			t.Fatalf("slow_turn past 80%% of the ceiling is %q, want warn", s.Severity)
		}
	}

	// Without a median for the role and model it is skipped.
	item.Effects[0].PoolRoute.Model = "vendor/other"
	if got := factoryItemSignals(item, base, now); hasSignal(got, "slow_turn") {
		t.Fatalf("a turn with no usual duration raised slow_turn: %+v", got)
	}
}

func TestItemSignalRoundBudget(t *testing.T) {
	item := signalTestItem("signal-budget", 2)
	item.Rounds = []FactoryRound{{
		Number: 1, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseFirst},
	}}
	got := factoryItemSignals(item, factorySignalBase{}, time.Now().UTC())
	var budget *FactorySignal
	for n := range got {
		if got[n].Kind == "round_budget" {
			budget = &got[n]
		}
	}
	if budget == nil {
		t.Fatalf("one round left raised no round_budget in %+v", got)
	}
	if budget.Severity != "info" {
		t.Fatalf("round_budget severity = %q, want info", budget.Severity)
	}

	// Two rounds left is not a warning.
	item.Grants[0].AdditionalRounds = 3
	if got := factoryItemSignals(item, factorySignalBase{}, time.Now().UTC()); hasSignal(got, "round_budget") {
		t.Fatalf("two rounds left raised round_budget: %+v", got)
	}
}

func TestItemSignalsNoneForHealthyItem(t *testing.T) {
	item := signalTestItem("signal-healthy", 5)
	item.Rounds = []FactoryRound{signalReviewRound(1, nil)}
	item.Effects = []FactoryEffect{{
		ID: "e1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer",
		Round: 1, ApprovalRevision: 1, CreatedAt: time.Now().UTC(),
		PoolRoute: &FactoryProviderPoolRoute{Model: "vendor/model-a"},
	}}
	if got := factoryItemSignals(item, factorySignalBase{Median: map[string]int{"implementer/vendor/model-a": 300}}, time.Now().UTC()); len(got) != 0 {
		t.Fatalf("a healthy item carries signals %+v", got)
	}
	// A closed item carries none even when it would otherwise warn.
	closed := item
	closed.State = "closed"
	closed.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 2}}
	if got := factoryItemSignals(closed, factorySignalBase{}, time.Now().UTC()); len(got) != 0 {
		t.Fatalf("a closed item carries signals %+v", got)
	}
}

func hasSignal(signals []FactorySignal, kind string) bool {
	for _, s := range signals {
		if s.Kind == kind {
			return true
		}
	}
	return false
}

func TestHostSignalTmpSpace(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	got := factoryHostSignals(nil, factoryDiskUse{UsedPercent: 91, OK: true}, now)
	if !hasSignal(got, "tmp_space") {
		t.Fatalf("91%% used raised no tmp_space: %+v", got)
	}
	for _, s := range got {
		if s.Kind == "tmp_space" && s.Severity != "warn" {
			t.Fatalf("tmp_space severity = %q, want warn", s.Severity)
		}
		if s.Kind == "tmp_space" && s.Text != "Temporary storage is 91% full" {
			t.Fatalf("tmp_space text = %q, want %q", s.Text, "Temporary storage is 91% full")
		}
	}
	if got := factoryHostSignals(nil, factoryDiskUse{UsedPercent: 85, OK: true}, now); hasSignal(got, "tmp_space") {
		t.Fatalf("85%% used raised tmp_space: %+v", got)
	}
	if got := factoryHostSignals(nil, factoryDiskUse{UsedPercent: 95, OK: false}, now); hasSignal(got, "tmp_space") {
		t.Fatalf("an unreadable filesystem raised tmp_space: %+v", got)
	}
}

func TestHostSignalModelFailures(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	item := signalTestItem("signal-fail", 5)
	for n := 0; n < 4; n++ {
		item.Effects = append(item.Effects, FactoryEffect{
			ID: "fail-" + string(rune('a'+n)), Kind: "implement", Status: "completed",
			WorkerRole: "implementer", Round: 1, ApprovalRevision: 1,
			CreatedAt: now.Add(-time.Duration(n+1) * 5 * time.Minute),
			PoolRoute: &FactoryProviderPoolRoute{Model: "vendor/flaky"},
			Outcome: &FactoryOutcome{
				EffectID: "fail", Confirmed: true,
				Error: "request ceiling exceeded: no completion within 15m",
			},
		})
	}
	got := factoryHostSignals([]FactoryItem{item}, factoryDiskUse{}, now)
	var failure *FactorySignal
	for n := range got {
		if got[n].Kind == "model_failures" {
			failure = &got[n]
		}
	}
	if failure == nil {
		t.Fatalf("four failures in an hour raised no model_failures: %+v", got)
	}
	if failure.Severity != "warn" {
		t.Fatalf("model_failures severity = %q, want warn", failure.Severity)
	}
	if failure.Text != "vendor/flaky failed 4 turns in the last hour" {
		t.Fatalf("model_failures text = %q, want %q", failure.Text, "vendor/flaky failed 4 turns in the last hour")
	}

	// Three in the last hour is not more than 3.
	item.Effects = item.Effects[:3]
	if got := factoryHostSignals([]FactoryItem{item}, factoryDiskUse{}, now); hasSignal(got, "model_failures") {
		t.Fatalf("three failures raised model_failures: %+v", got)
	}
	// A failure an hour ago is outside the window.
	item.Effects = append(item.Effects, FactoryEffect{
		ID: "old", Kind: "implement", Status: "completed", WorkerRole: "implementer",
		Round: 1, ApprovalRevision: 1, CreatedAt: now.Add(-2 * time.Hour),
		PoolRoute: &FactoryProviderPoolRoute{Model: "vendor/flaky"},
		Outcome:   &FactoryOutcome{EffectID: "old", Confirmed: true, Error: "factory: malformed report: bad json"},
	})
	if got := factoryHostSignals([]FactoryItem{item}, factoryDiskUse{}, now); hasSignal(got, "model_failures") {
		t.Fatalf("an old failure raised model_failures: %+v", got)
	}
}

// signalReviewFixture builds an item with n clean or sending-back review
// effects for one model, the last escapes CI-checks as escapeCount counts. Each
// round's failing check has a name of its own, so each escaping round counts
// once.
func signalReviewFixture(id, model string, reviewCount, escapeCount int, baseTime time.Time) FactoryItem {
	item := signalTestItem(id, 10)
	for n := 1; n <= reviewCount; n++ {
		start := baseTime.Add(time.Duration(n*100) * time.Second)
		end := start.Add(time.Duration(n*10) * time.Second)
		round := signalReviewRound(n, nil)
		round.HeadSHA = "head-" + string(rune('a'+n))
		round.Review.Findings = []ReviewFinding{}
		if n <= escapeCount {
			round.CI = &FactoryCI{
				HeadSHA:  round.HeadSHA,
				Complete: true,
				Checks: []FactoryCheck{{
					Key: FactoryCheckKey{Kind: "check", Name: fmt.Sprintf("test-%d", n)}, SHA: round.HeadSHA,
					Status: "completed", Conclusion: "failure",
				}},
			}
		}
		item.Rounds = append(item.Rounds, round)
		item.Effects = append(item.Effects, signalReviewEffect(
			"review-"+string(rune('a'+n)), n, model, start, end))
		item.History = append(item.History, FactoryEvent{
			At: end, Kind: "effect_completed", EffectID: "review-" + string(rune('a'+n)), Message: "review",
		})
	}
	return item
}

// signalReviewKeyItem builds an item with one clean review per round from 1 to
// rounds, each round failing the checks failed names on its head.
func signalReviewKeyItem(id, model string, rounds int, failed map[int][]FactoryCheckKey, baseTime time.Time) FactoryItem {
	item := signalTestItem(id, 10)
	for n := 1; n <= rounds; n++ {
		start := baseTime.Add(time.Duration(n*100) * time.Second)
		end := start.Add(10 * time.Second)
		round := signalReviewRound(n, nil)
		round.HeadSHA = "head-" + string(rune('a'+n))
		round.Review.HeadSHA = round.HeadSHA
		round.Review.Findings = []ReviewFinding{}
		if keys := failed[n]; len(keys) > 0 {
			checks := make([]FactoryCheck, 0, len(keys))
			for _, key := range keys {
				checks = append(checks, FactoryCheck{
					Key: key, SHA: round.HeadSHA,
					Status: "completed", Conclusion: "failure",
				})
			}
			round.CI = &FactoryCI{HeadSHA: round.HeadSHA, Complete: true, Checks: checks}
		}
		item.Rounds = append(item.Rounds, round)
		item.Effects = append(item.Effects, signalReviewEffect(
			"review-"+string(rune('a'+n)), n, model, start, end))
		item.History = append(item.History, FactoryEvent{
			At: end, Kind: "effect_completed", EffectID: "review-" + string(rune('a'+n)), Message: "review",
		})
	}
	return item
}

// signalEscapingItem builds an item whose rounds each fail a check of their
// own, so every review is a clean review that escaped.
func signalEscapingItem(id, model string, rounds int, baseTime time.Time) FactoryItem {
	failed := map[int][]FactoryCheckKey{}
	for n := 1; n <= rounds; n++ {
		failed[n] = []FactoryCheckKey{{Kind: "check", Name: fmt.Sprintf("check-%s-%d", id, n)}}
	}
	return signalReviewKeyItem(id, model, rounds, failed, baseTime)
}

func TestReviewStatsFixture(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	item := signalTestItem("stats-fixture", 10)
	item.Draft.Config.ReviewerRouting = factoryModelRouting("vendor/a", "")
	// Model vendor/a: four reviews over rounds 1..4, one sending back, one
	// CI escape, a fixed finding answered in round 3.
	item.Rounds = []FactoryRound{
		signalReviewRound(1, []ReviewFinding{}),
		signalReviewRound(2, []ReviewFinding{{Severity: "should-fix", Title: "Bad thing", Path: "a.go"}}),
		signalReviewRound(3, []ReviewFinding{}),
		signalReviewRound(4, []ReviewFinding{}),
	}
	item.Rounds[0].CI = &FactoryCI{HeadSHA: item.Rounds[0].HeadSHA, Complete: true, Checks: []FactoryCheck{{
		Key: FactoryCheckKey{Kind: "check", Name: "test"}, SHA: item.Rounds[0].HeadSHA,
		Status: "completed", Conclusion: "failure",
	}}}
	item.Rounds[2].Review.FindingAnswers = []FindingAnswer{{ID: "2/0", Fixed: true}}
	for n := range item.Rounds {
		idx := n + 1
		start := now.Add(-time.Duration(idx) * time.Hour)
		end := start.Add(time.Duration(idx*100) * time.Second)
		item.Rounds[n].HeadSHA = "head-" + string(rune('0'+idx))
		item.Rounds[n].Review.HeadSHA = item.Rounds[n].HeadSHA
		if item.Rounds[n].CI != nil {
			item.Rounds[n].CI.HeadSHA = item.Rounds[n].HeadSHA
			item.Rounds[n].CI.Checks[0].SHA = item.Rounds[n].HeadSHA
		}
		effectID := "review-a-" + string(rune('0'+idx))
		item.Effects = append(item.Effects, signalReviewEffect(effectID, idx, "vendor/a", start, end))
		item.History = append(item.History, FactoryEvent{
			At: end, Kind: "effect_completed", EffectID: effectID, Message: "review",
		})
	}
	item.Rounds[2].Review.FindingAnswers = []FindingAnswer{{ID: "2/0", Fixed: true}}
	// Model vendor/b: two clean reviews, grouped separately and sorted after
	// vendor/a.
	second := signalReviewFixture("stats-fixture-b", "vendor/b", 2, 0, now.Add(-30*time.Minute))
	got := factoryReviewStatsOf([]FactoryItem{item, second}, now.Add(-7*24*time.Hour))
	if len(got) != 2 {
		t.Fatalf("stats = %+v, want two models", got)
	}
	if got[0].Model != "vendor/a" || got[1].Model != "vendor/b" {
		t.Fatalf("models = %s, %s, want vendor/a, vendor/b", got[0].Model, got[1].Model)
	}
	if got[1].Reviews != 2 || got[1].CleanRate != 1 {
		t.Fatalf("vendor/b = %+v, want 2 clean reviews", got[1])
	}
	s := got[0]
	if s.Model != "vendor/a" || s.Reviews != 4 {
		t.Fatalf("stats = %+v, want vendor/a with 4 reviews", s)
	}
	if s.SendBackPerReview != 0.25 {
		t.Fatalf("sendBackPerReview = %v, want 0.25", s.SendBackPerReview)
	}
	if s.CleanRate != 0.75 {
		t.Fatalf("cleanRate = %v, want 0.75", s.CleanRate)
	}
	if s.FixedRate != 1 {
		t.Fatalf("fixedRate = %v, want 1", s.FixedRate)
	}
	if s.CIEscapes != 1 {
		t.Fatalf("ciEscapes = %d, want 1", s.CIEscapes)
	}
	if s.MedianSeconds != 250 || s.P90Seconds != 400 {
		t.Fatalf("median/p90 = %d/%d, want 250/400", s.MedianSeconds, s.P90Seconds)
	}
}

func TestHostSignalReviewEscape(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	base := now.Add(-24 * time.Hour)
	items := []FactoryItem{
		signalReviewFixture("signal-escape-a", "vendor/sloppy", 2, 1, base),
		signalReviewFixture("signal-escape-b", "vendor/sloppy", 2, 1, base),
		signalReviewFixture("signal-escape-c", "vendor/sloppy", 1, 0, base),
	}
	got := factoryHostSignals(items, factoryDiskUse{}, now)
	if !hasSignal(got, "review_escape") {
		t.Fatalf("two of five clean reviews escaping raised no review_escape: %+v", got)
	}
	for _, s := range got {
		if s.Kind == "review_escape" && s.Severity != "warn" {
			t.Fatalf("review_escape severity = %q, want warn", s.Severity)
		}
		if s.Kind == "review_escape" && s.Text != "2 of 5 reviews by vendor/sloppy passed work that then failed its checks" {
			t.Fatalf("review_escape text = %q, want %q", s.Text, "2 of 5 reviews by vendor/sloppy passed work that then failed its checks")
		}
	}
	// One of five is 20%, below 35%.
	low := []FactoryItem{
		signalReviewFixture("signal-escape-low-a", "vendor/sloppy", 2, 1, base),
		signalReviewFixture("signal-escape-low-b", "vendor/sloppy", 2, 0, base),
		signalReviewFixture("signal-escape-low-c", "vendor/sloppy", 1, 0, base),
	}
	if got := factoryHostSignals(low, factoryDiskUse{}, now); hasSignal(got, "review_escape") {
		t.Fatalf("one escape in five raised review_escape: %+v", got)
	}
	// Four reviews never warn, even with all four escaping.
	few := []FactoryItem{
		signalReviewFixture("signal-escape-few-a", "vendor/sloppy", 2, 2, base),
		signalReviewFixture("signal-escape-few-b", "vendor/sloppy", 1, 1, base),
		signalReviewFixture("signal-escape-few-c", "vendor/sloppy", 1, 1, base),
	}
	if got := factoryHostSignals(few, factoryDiskUse{}, now); hasSignal(got, "review_escape") {
		t.Fatalf("four reviews raised review_escape: %+v", got)
	}
}

func TestReviewEscapeCountsAStandingFailureOnce(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	since := now.Add(-7 * 24 * time.Hour)
	testCheck := FactoryCheckKey{Kind: "check", Name: "Go tests"}
	lintCheck := FactoryCheckKey{Kind: "check", Name: "Lint"}
	// One check failing in rounds 2, 3 and 4 is one escape, not three.
	item := signalReviewKeyItem("escape-standing", "vendor/x", 4, map[int][]FactoryCheckKey{
		2: {testCheck}, 3: {testCheck}, 4: {testCheck},
	}, now.Add(-2*time.Hour))
	stats := factoryReviewStatsOf([]FactoryItem{item}, since)
	if len(stats) != 1 || stats[0].CIEscapes != 1 {
		t.Fatalf("stats = %+v, want one escape", stats)
	}
	// A different check that fails in round 4 makes a second.
	item = signalReviewKeyItem("escape-two", "vendor/x", 4, map[int][]FactoryCheckKey{
		2: {testCheck}, 3: {testCheck}, 4: {testCheck, lintCheck},
	}, now.Add(-2*time.Hour))
	stats = factoryReviewStatsOf([]FactoryItem{item}, since)
	if len(stats) != 1 || stats[0].CIEscapes != 2 {
		t.Fatalf("stats = %+v, want two escapes", stats)
	}
}

func TestReviewEscapeIgnoresAFailureTheReviewSentBack(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	testCheck := FactoryCheckKey{Kind: "check", Name: "Go tests"}
	item := signalReviewKeyItem("escape-sent-back", "vendor/x", 2, map[int][]FactoryCheckKey{
		1: {testCheck}, 2: {testCheck},
	}, now.Add(-2*time.Hour))
	// Round 1 sent the work back; round 2 is clean but still fails the check.
	item.Rounds[0].Review.Findings = []ReviewFinding{{Severity: "should-fix", Title: "Bug", Path: "a.go"}}
	stats := factoryReviewStatsOf([]FactoryItem{item}, now.Add(-7*24*time.Hour))
	if len(stats) != 1 || stats[0].CIEscapes != 0 {
		t.Fatalf("stats = %+v, want no escape", stats)
	}
}

func TestReviewEscapeLeavesOutVisualChecks(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	since := now.Add(-7 * 24 * time.Hour)
	argos := FactoryCheckKey{Kind: "check", Name: "Argos / Visual regression (1/4) (pull_request)"}
	picture := FactoryCheckKey{Kind: factoryPictureCheckKind, Name: factoryPictureCheckName}
	tests := FactoryCheckKey{Kind: "check", Name: "Go tests"}
	visualOnly := signalReviewKeyItem("escape-visual", "vendor/x", 1, map[int][]FactoryCheckKey{
		1: {argos, picture},
	}, now.Add(-2*time.Hour))
	stats := factoryReviewStatsOf([]FactoryItem{visualOnly}, since)
	if len(stats) != 1 || stats[0].CIEscapes != 0 {
		t.Fatalf("stats = %+v, want visual checks to count for nothing", stats)
	}
	withTests := signalReviewKeyItem("escape-visual-test", "vendor/x", 1, map[int][]FactoryCheckKey{
		1: {argos, picture, tests},
	}, now.Add(-2*time.Hour))
	stats = factoryReviewStatsOf([]FactoryItem{withTests}, since)
	if len(stats) != 1 || stats[0].CIEscapes != 1 {
		t.Fatalf("stats = %+v, want the Go tests failure to count once", stats)
	}
}

func TestHostSignalReviewEscapeNeedsThreeItems(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	base := now.Add(-24 * time.Hour)
	// Five escaping reviews over two items.
	two := []FactoryItem{
		signalEscapingItem("escape-two-a", "vendor/x", 3, base),
		signalEscapingItem("escape-two-b", "vendor/x", 2, base),
	}
	if got := factoryHostSignals(two, factoryDiskUse{}, now); hasSignal(got, "review_escape") {
		t.Fatalf("two items raised review_escape: %+v", got)
	}
	// Five escaping reviews over three items.
	three := []FactoryItem{
		signalEscapingItem("escape-three-a", "vendor/x", 2, base),
		signalEscapingItem("escape-three-b", "vendor/x", 2, base),
		signalEscapingItem("escape-three-c", "vendor/x", 1, base),
	}
	if got := factoryHostSignals(three, factoryDiskUse{}, now); !hasSignal(got, "review_escape") {
		t.Fatalf("three items raised no review_escape: %+v", got)
	}
}

func TestHostSignalReviewEscapeNeedsARecentReview(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	items := func(base time.Time) []FactoryItem {
		return []FactoryItem{
			signalEscapingItem("escape-old-a", "vendor/x", 2, base),
			signalEscapingItem("escape-old-b", "vendor/x", 2, base),
			signalEscapingItem("escape-old-c", "vendor/x", 1, base),
		}
	}
	if got := factoryHostSignals(items(now.Add(-49*time.Hour)), factoryDiskUse{}, now); hasSignal(got, "review_escape") {
		t.Fatalf("a newest review 49 hours old raised review_escape: %+v", got)
	}
	if got := factoryHostSignals(items(now.Add(-24*time.Hour)), factoryDiskUse{}, now); !hasSignal(got, "review_escape") {
		t.Fatalf("a recent review raised no review_escape: %+v", got)
	}
}

func TestHostSignalReviewEscapeNamesItsEvidence(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	items := []FactoryItem{
		signalEscapingItem("escape-newest", "vendor/sloppy", 1, now.Add(-1*time.Hour)),
		signalEscapingItem("escape-newer", "vendor/sloppy", 1, now.Add(-2*time.Hour)),
		signalEscapingItem("escape-mid", "vendor/sloppy", 1, now.Add(-3*time.Hour)),
		signalEscapingItem("escape-oldest", "vendor/sloppy", 1, now.Add(-4*time.Hour)),
		signalReviewFixture("escape-clean", "vendor/sloppy", 1, 0, now.Add(-5*time.Hour)),
	}
	got := factoryHostSignals(items, factoryDiskUse{}, now)
	var escape *FactorySignal
	for n := range got {
		if got[n].Kind == "review_escape" {
			escape = &got[n]
		}
	}
	if escape == nil {
		t.Fatalf("four escapes in five raised no review_escape: %+v", got)
	}
	if escape.Text != "4 of 5 reviews by vendor/sloppy passed work that then failed its checks" {
		t.Fatalf("text = %q", escape.Text)
	}
	if escape.Model != "vendor/sloppy" || escape.Reviews != 5 || escape.Escapes != 4 {
		t.Fatalf("evidence = %+v, want vendor/sloppy, 5 reviews, 4 escapes", escape)
	}
	if len(escape.Items) != 3 {
		t.Fatalf("items = %+v, want three", escape.Items)
	}
	want := []string{"escape-newest", "escape-newer", "escape-mid"}
	for n, id := range want {
		if escape.Items[n].ID != id {
			t.Fatalf("items[%d] = %+v, want %s", n, escape.Items[n], id)
		}
		if escape.Items[n].Title != "Item "+id {
			t.Fatalf("items[%d] title = %q, want %q", n, escape.Items[n].Title, "Item "+id)
		}
	}
}

func signalSeedItem(t *testing.T, store *FactoryStore, id string, mutate func(*FactoryItem)) FactoryItem {
	t.Helper()
	item, err := store.Create(factoryReqNamed(id, "Item "+id), time.Now().UTC())
	if err != nil {
		t.Fatalf("create %s: %v", id, err)
	}
	saved, err := store.Update(item.ID, "seed-"+id, item.Version, json.RawMessage(`{}`), func(dst *FactoryItem) error {
		mutate(dst)
		return nil
	}, time.Now().UTC())
	if err != nil {
		t.Fatalf("update %s: %v", id, err)
	}
	return saved
}

func TestSignalsCachedForTTL(t *testing.T) {
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	clock := newResilienceClock()
	controller := NewFactoryController(store, nil, clock.now)
	controller.SetTmpUse(func() factoryDiskUse { return factoryDiskUse{} })
	item := signalSeedItem(t, store, "cached-item", func(dst *FactoryItem) {
		dst.State = "implementing"
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: dst.Draft.Plan, Spec: dst.Draft.Spec, Config: dst.Draft.Config, PlanHash: FactoryPlanHash(dst.Draft.Plan, dst.Draft.Spec), ApprovedAt: clock.now()}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 2, At: clock.now()}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, Causes: []string{contract.FactoryRoundCauseFirst}}}
	})

	first, _ := controller.factorySignalsAt(clock.now())
	if len(first[item.ID]) == 0 {
		t.Fatalf("the seeded item carries no signals: %+v", first)
	}

	// The item changes within the TTL: the cache keeps the signals it holds.
	_, err = store.Update(item.ID, "change", item.Version, json.RawMessage(`{}`), func(dst *FactoryItem) error {
		dst.Grants = append(dst.Grants, FactoryGrant{ID: "more", AdditionalRounds: 5, At: clock.now()})
		return nil
	}, clock.now())
	if err != nil {
		t.Fatal(err)
	}
	clock.advance(30 * time.Second)
	cached, _ := controller.factorySignalsAt(clock.now())
	if len(cached[item.ID]) == 0 {
		t.Fatalf("the cache recomputed inside its TTL: %+v", cached)
	}

	// Past the TTL it recomputes from the journal.
	clock.advance(31 * time.Second)
	fresh, _ := controller.factorySignalsAt(clock.now())
	if len(fresh[item.ID]) != 0 {
		t.Fatalf("the cache did not recompute after its TTL: %+v", fresh)
	}
}

func TestMCPReviewStatsTool(t *testing.T) {
	f := newMCPFactoryToolFixture(t, fullGrant())
	now := time.Now().UTC()
	f.seedItem(t, "review-stats", func(dst *FactoryItem) error {
		fixture := signalReviewFixture("review-stats", "vendor/a", 3, 1, now.Add(-time.Hour))
		dst.State = "implementing"
		dst.Rounds = fixture.Rounds
		dst.Effects = fixture.Effects
		dst.History = fixture.History
		return nil
	})
	out := factoryToolOK(t, f.srv, f.token, factoryToolReviewStats, map[string]any{
		"projectId": f.projectID, "days": 7,
	})
	raw, ok := out["stats"].([]any)
	if !ok {
		t.Fatalf("factory_review_stats answered no stats array: %v", out)
	}
	found := false
	for _, entry := range raw {
		stats, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if stats["model"] == "vendor/a" {
			found = true
			if reviews, _ := stats["reviews"].(float64); int(reviews) != 3 {
				t.Fatalf("reviews = %v, want 3", stats["reviews"])
			}
			if escapes, _ := stats["ciEscapes"].(float64); int(escapes) != 1 {
				t.Fatalf("ciEscapes = %v, want 1", stats["ciEscapes"])
			}
		}
	}
	if !found {
		t.Fatalf("factory_review_stats answered no vendor/a row: %v", out)
	}
}

func TestHTTPReviewStats(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	store, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	controller := NewFactoryController(store, nil, func() time.Time { return now })
	created, err := store.Create(factoryReqNamed("http-stats", "Stats"), now)
	if err != nil {
		t.Fatal(err)
	}
	fixture := signalReviewFixture("http-stats", "vendor/a", 2, 1, now.Add(-time.Hour))
	_, err = store.Update(created.ID, "seed", created.Version, json.RawMessage(`{}`), func(dst *FactoryItem) error {
		dst.State = "implementing"
		dst.Rounds = fixture.Rounds
		dst.Effects = fixture.Effects
		dst.History = fixture.History
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(store, controller, fleet))
	rec := doReq(t, srv, http.MethodGet, "/api/factory/review-stats?days=7", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("review-stats answered %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Stats []FactoryReviewStats `json:"stats"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode: %v\n%s", err, rec.Body.String())
	}
	if len(out.Stats) != 1 || out.Stats[0].Model != "vendor/a" || out.Stats[0].Reviews != 2 {
		t.Fatalf("stats = %+v, want vendor/a with 2 reviews", out.Stats)
	}
	// An invalid days value is refused.
	if rec := doReq(t, srv, http.MethodGet, "/api/factory/review-stats?days=abc", nil, nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("days=abc answered %d, want 400", rec.Code)
	}
}

// signalEffect is a settled or dispatched effect of one kind that ran for d,
// under the role and route the journal gives it. A worker effect that is not a
// turn (spawn, park, publish) carries its worker's role too.
func signalEffect(id, kind, role, report string, start time.Time, d time.Duration) (FactoryEffect, FactoryEvent) {
	e := FactoryEffect{
		ID: id, Kind: kind, Status: "completed", WorkerRole: role, Round: 1,
		ApprovalRevision: 1, CreatedAt: start,
		PoolRoute: &FactoryProviderPoolRoute{Model: "vendor/model-a"},
	}
	if report != "" {
		e.Outcome = &FactoryOutcome{EffectID: id, Report: &FactoryReport{Outcome: report}}
	}
	return e, FactoryEvent{At: start.Add(d), Kind: "effect_completed", EffectID: id, Message: kind}
}

// The usual time is of the turns that did their work. The shapes are a live
// journal's: as many spawns as reviews, at three seconds each, under the
// reviewer's role; publishes under the implementer's; and short descriptions.
func TestSignalUsualTimeCountsOnlyWorkedTurns(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	type effect struct {
		kind, role, report string
		ran                time.Duration
	}
	cases := []struct {
		name    string
		effects []effect
		want    map[string]int
	}{
		{"spawns do not pull a review down", []effect{
			{"spawn", "reviewer", "", 3 * time.Second},
			{"review", "reviewer", "complete", 7 * time.Minute},
			{"spawn", "reviewer", "", 2 * time.Second},
			{"review", "reviewer", "complete", 9 * time.Minute},
			{"spawn", "reviewer", "", 3 * time.Second},
			{"park", "reviewer", "", 8 * time.Second},
		}, map[string]int{"reviewer/vendor/model-a": 480}},
		{"publish, restack, resume and describe are not implement turns", []effect{
			{"spawn", "implementer", "", 2 * time.Second},
			{"publish", "implementer", "", 4 * time.Second},
			{"restack", "implementer", "complete", 6 * time.Second},
			{"resume", "implementer", "", 4 * time.Second},
			{"describe", "implementer", "complete", 50 * time.Second},
			{"implement", "implementer", "complete", 15 * time.Minute},
		}, map[string]int{"implementer/vendor/model-a": 900}},
		{"a turn that did part of the work or asked counts", []effect{
			{"implement", "implementer", "partial", 30 * time.Minute},
			{"review", "reviewer", "needs_input", 11 * time.Minute},
		}, map[string]int{"implementer/vendor/model-a": 1800, "reviewer/vendor/model-a": 660}},
		{"a turn that reported nothing or failed does not count", []effect{
			{"review", "reviewer", "", 2 * time.Second},
			{"review", "reviewer", "failed", 3 * time.Second},
			{"review", "reviewer", "complete", 6 * time.Minute},
		}, map[string]int{"reviewer/vendor/model-a": 360}},
		{"no worked turn, no usual time", []effect{
			{"spawn", "reviewer", "", 3 * time.Second},
		}, map[string]int{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := signalTestItem("signal-median", 5)
			for n, x := range tc.effects {
				e, done := signalEffect("e"+string(rune('a'+n)), x.kind, x.role, x.report, now.Add(-2*time.Hour), x.ran)
				item.Effects = append(item.Effects, e)
				item.History = append(item.History, done)
			}
			got := factorySignalBaseOf([]FactoryItem{item}, now).Median
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("median = %v, want %v", got, tc.want)
			}
		})
	}
}

// A long turn is past twice the usual and ten minutes or more.
func TestItemSignalSlowTurnIsReallyLong(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name          string
		kind, role    string
		ran, usual    time.Duration
		wantElapsed   int
		wantUsualMins int
	}{
		{"two minutes, usually one", "review", "reviewer", 2 * time.Minute, 30 * time.Second, 0, 0},
		{"just under ten minutes", "review", "reviewer", 10*time.Minute - time.Second, time.Minute, 0, 0},
		{"ten minutes", "review", "reviewer", 10 * time.Minute, time.Minute, 10, 1},
		{"sixteen, usually nine, is under twice", "review", "reviewer", 16 * time.Minute, 9 * time.Minute, 0, 0},
		{"sixteen, usually five", "review", "reviewer", 16 * time.Minute, 5 * time.Minute, 16, 5},
		{"a slow description", "describe", "implementer", 40 * time.Minute, 15 * time.Minute, 40, 15},
		{"a slow spawn is not a turn", "spawn", "reviewer", 40 * time.Minute, 5 * time.Minute, 0, 0},
		{"a slow publish is not a turn", "publish", "implementer", 40 * time.Minute, 5 * time.Minute, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := signalTestItem("signal-long", 5)
			e, _ := signalEffect("e1", tc.kind, tc.role, "", now.Add(-tc.ran), 0)
			e.Status = "dispatched"
			item.Effects = []FactoryEffect{e}
			base := factorySignalBase{Median: map[string]int{tc.role + "/vendor/model-a": int(tc.usual / time.Second)}}
			got, ok := factoryItemSlowTurnSignal(item, base, now)
			if ok != (tc.wantElapsed != 0) {
				t.Fatalf("slow = %v (%+v), want %v", ok, got, tc.wantElapsed != 0)
			}
			if !ok {
				return
			}
			if got.Role != tc.role || got.ElapsedMinutes != tc.wantElapsed || got.UsualMinutes != tc.wantUsualMins {
				t.Fatalf("signal = %+v, want role %s, %dm, usual %dm", got, tc.role, tc.wantElapsed, tc.wantUsualMins)
			}
		})
	}
}

// A review effect is journalled with round 0, as real items have it, so its
// round is found from the records.
func TestAReviewBelongsToTheRoundThatNamesIt(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	item := signalTestItem("names-round", 10)
	item.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, StartedAt: t0, Review: &FactoryReport{Outcome: "complete", OperationID: "rev-1"}},
		{Number: 2, ApprovalRevision: 1, StartedAt: t0.Add(time.Hour), Review: &FactoryReport{Outcome: "complete", OperationID: "rev-2"}},
	}
	first := FactoryEffect{ID: "rev-1", Kind: "review", Round: 0, ApprovalRevision: 1, CreatedAt: t0.Add(10 * time.Minute)}
	second := FactoryEffect{ID: "rev-2", Kind: "review", Round: 0, ApprovalRevision: 1, CreatedAt: t0.Add(70 * time.Minute)}
	if r, ok := factoryRoundForEffect(item, first); !ok || r.Number != 1 {
		t.Fatalf("first review round = %d, %v; want 1", r.Number, ok)
	}
	if r, ok := factoryRoundForEffect(item, second); !ok || r.Number != 2 {
		t.Fatalf("second review round = %d, %v; want 2", r.Number, ok)
	}
}

func TestARunningReviewBelongsToTheNewestStartedRound(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	item := signalTestItem("running-review", 10)
	item.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, StartedAt: t0, Review: &FactoryReport{Outcome: "complete", OperationID: "rev-1"}},
		{Number: 2, ApprovalRevision: 1, StartedAt: t0.Add(time.Hour)},
	}
	during := FactoryEffect{ID: "rev-2", Kind: "review", ApprovalRevision: 1, CreatedAt: t0.Add(90 * time.Minute)}
	if r, ok := factoryRoundForEffect(item, during); !ok || r.Number != 2 {
		t.Fatalf("running review round = %d, %v; want 2", r.Number, ok)
	}
	before := FactoryEffect{ID: "rev-x", Kind: "review", ApprovalRevision: 1, CreatedAt: t0.Add(30 * time.Minute)}
	if r, ok := factoryRoundForEffect(item, before); !ok || r.Number != 1 {
		t.Fatalf("earlier review round = %d, %v; want 1", r.Number, ok)
	}
}

func TestAnEffectWithNoRoundFindsNone(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	item := signalTestItem("no-round", 10)
	item.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, StartedAt: t0.Add(time.Hour)}}
	early := FactoryEffect{ID: "rev-early", Kind: "review", ApprovalRevision: 1, CreatedAt: t0}
	if r, ok := factoryRoundForEffect(item, early); ok {
		t.Fatalf("effect before any round found round %d", r.Number)
	}
	unstarted := FactoryEffect{ID: "rev-zero", Kind: "review", ApprovalRevision: 1}
	if r, ok := factoryRoundForEffect(item, unstarted); ok {
		t.Fatalf("effect with no creation time found round %d", r.Number)
	}
}

// Two reviews by different models, each of a round of its own, are each
// credited with that round's findings, not the first review's.
func TestReviewSignalsCountEachRoundOnce(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	item := signalTestItem("each-round", 10)
	item.Rounds = []FactoryRound{
		{Number: 1, ApprovalRevision: 1, StartedAt: t0, Review: &FactoryReport{
			Outcome: "complete", InputsAccessible: true, OperationID: "rev-a",
			Findings: []ReviewFinding{{Severity: "blocking", Title: "Bad"}},
		}},
		{Number: 2, ApprovalRevision: 1, StartedAt: t0.Add(time.Hour), Review: &FactoryReport{
			Outcome: "complete", InputsAccessible: true, OperationID: "rev-b",
		}},
	}
	a := signalReviewEffect("rev-a", 0, "vendor/a", t0.Add(10*time.Minute), t0.Add(11*time.Minute))
	b := signalReviewEffect("rev-b", 0, "vendor/b", t0.Add(70*time.Minute), t0.Add(71*time.Minute))
	item.Effects = []FactoryEffect{a, b}
	got := factoryReviewStatsOf([]FactoryItem{item}, t0.Add(-time.Hour))
	if len(got) != 2 {
		t.Fatalf("stats = %+v, want two models", got)
	}
	for _, s := range got {
		if s.Reviews != 1 {
			t.Fatalf("%s reviews = %d, want 1", s.Model, s.Reviews)
		}
		switch s.Model {
		case "vendor/a":
			if s.SendBackPerReview != 1 {
				t.Fatalf("vendor/a send-backs per review = %v, want 1", s.SendBackPerReview)
			}
		case "vendor/b":
			if s.SendBackPerReview != 0 {
				t.Fatalf("vendor/b send-backs per review = %v, want 0", s.SendBackPerReview)
			}
		default:
			t.Fatalf("unexpected model %q", s.Model)
		}
	}
}
