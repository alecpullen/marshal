package bridge

import (
	"maps"
	"slices"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// timelineClock is the fixed time the timeline tests count from, so a span's
// bounds are read at a glance and never depend on when the suite runs.
var timelineClock = time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)

// timelineAt is minutes after timelineClock.
func timelineAt(minutes int) time.Time {
	return timelineClock.Add(time.Duration(minutes) * time.Minute)
}

// timelineText renders spans as "kind start-end [effectId] [decisionId]", with an
// open end read as "open", so a failing assertion reads as the timeline it
// expected rather than as two slices of structs.
func timelineText(spans []contract.FactoryTimelineSpan) []string {
	out := make([]string, 0, len(spans))
	for _, s := range spans {
		end := "open"
		if !s.End.IsZero() {
			end = s.End.Format("15:04")
		}
		line := s.Kind + " " + s.Start.Format("15:04") + "-" + end
		if s.EffectID != "" {
			line += " " + s.EffectID
		}
		if s.DecisionID != "" {
			line += " " + s.DecisionID
		}
		out = append(out, line)
	}
	return out
}

// requireTimelineSpans holds the derived spans to exactly want, in order.
func requireTimelineSpans(t *testing.T, got contract.FactoryTimeline, want ...string) {
	t.Helper()
	if have := timelineText(got.Spans); !slices.Equal(have, want) {
		t.Fatalf("spans = %v, want %v", have, want)
	}
}

// requireTimelineTotals holds the per-kind seconds to exactly want.
func requireTimelineTotals(t *testing.T, got contract.FactoryTimeline, want map[string]int64) {
	t.Helper()
	if !maps.Equal(got.Totals, want) {
		t.Fatalf("totals = %v, want %v", got.Totals, want)
	}
}

// TestTimelineEffectSpans proves the three steps of a round read as what they
// are: the implementer's and the reviewer's time are told apart, and each span
// runs from the step's creation to the entry that completed it. The publish
// completes at the edge of the window, so the checks it opens fall outside it.
func TestTimelineEffectSpans(t *testing.T) {
	i := FactoryItem{
		ID: "item-spans",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "completed", CreatedAt: timelineAt(0)},
			{ID: "e-review", Kind: "review", Status: "completed", CreatedAt: timelineAt(10)},
			{ID: "e-publish", Kind: "publish", Status: "completed", CreatedAt: timelineAt(20)},
		},
		History: []FactoryEvent{
			{At: timelineAt(10), Kind: "effect_completed", EffectID: "e-implement"},
			{At: timelineAt(20), Kind: "effect_completed", EffectID: "e-review"},
			{At: timelineAt(30), Kind: "effect_completed", EffectID: "e-publish"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(30))
	requireTimelineSpans(t, got,
		"working 09:00-09:10 e-implement",
		"reviewing 09:10-09:20 e-review",
		"working 09:20-09:30 e-publish",
	)
	requireTimelineTotals(t, got, map[string]int64{"working": 1200, "reviewing": 600})
	if got.ItemID != "item-spans" {
		t.Fatalf("itemId = %q, want %q", got.ItemID, "item-spans")
	}
	if !got.Since.Equal(timelineAt(0)) || !got.Until.Equal(timelineAt(30)) {
		t.Fatalf("window = %v..%v, want it echoed as asked", got.Since, got.Until)
	}
}

// TestTimelineQuestionIsPersonUntilAnswered proves a question is the person's
// time and not the step's: the implementer's span stops where the question was
// journalled, and the time runs on until the answer was recorded.
func TestTimelineQuestionIsPersonUntilAnswered(t *testing.T) {
	i := FactoryItem{
		ID: "item-question",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "completed", CreatedAt: timelineAt(0)},
			{ID: "e-resume", Kind: "resume", Status: "dispatched", CreatedAt: timelineAt(20)},
		},
		History: []FactoryEvent{
			{At: timelineAt(10), Kind: "effect_completed", EffectID: "e-implement"},
			{At: timelineAt(10), Kind: "question", Message: "which branch should this merge into?"},
			{At: timelineAt(20), Kind: "answer", Message: "main"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(30))
	requireTimelineSpans(t, got,
		"working 09:00-09:10 e-implement",
		"person 09:10-09:20",
		"working 09:20-open e-resume",
	)
	requireTimelineTotals(t, got, map[string]int64{"working": 1200, "person": 600})
}

// TestTimelinePolicyAnswerEndsThePersonWait proves a question the factory
// answered itself stops being the person's time at the answer, not at the first
// step after it (factory reliability finding 9). The two differ whenever the
// resume has to wait — for a free lane, or for a paused provider — and the tail
// between the answer and the resume is nobody's waiting on the person.
func TestTimelinePolicyAnswerEndsThePersonWait(t *testing.T) {
	i := FactoryItem{
		ID: "item-policy-answer",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "completed", CreatedAt: timelineAt(0)},
			{ID: "e-resume", Kind: "resume", Status: "dispatched", CreatedAt: timelineAt(35)},
		},
		History: []FactoryEvent{
			{At: timelineAt(10), Kind: "effect_completed", EffectID: "e-implement"},
			{At: timelineAt(10), Kind: "question", Message: "should the guard cover the batch path?"},
			{At: timelineAt(20), Kind: "answer_by_policy", Message: "leave the batch path alone"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(40))
	requireTimelineSpans(t, got,
		"working 09:00-09:10 e-implement",
		"person 09:10-09:20",
		"working 09:35-open e-resume",
	)
	requireTimelineTotals(t, got, map[string]int64{"working": 900, "person": 600})
}

// TestTimelineUncertainRestackIsLostUntilSettled proves an effect the item
// dispatched and could not account for reads as lost time, not as work: the
// restack ran uncertain, and the entry that settled it (restack_not_run) closes
// the span. The retry that follows is work again.
func TestTimelineUncertainRestackIsLostUntilSettled(t *testing.T) {
	i := FactoryItem{
		ID: "item-uncertain",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "completed", CreatedAt: timelineAt(0)},
			{ID: "e-restack", Kind: "restack", Status: "uncertain", CreatedAt: timelineAt(15)},
			{ID: "e-resume", Kind: "resume", Status: "dispatched", CreatedAt: timelineAt(30)},
		},
		History: []FactoryEvent{
			{At: timelineAt(5), Kind: "effect_completed", EffectID: "e-implement"},
			{At: timelineAt(5), Kind: "question", Message: "the checks failed; retry or stop?"},
			{At: timelineAt(10), Kind: "answer", Message: "retry"},
			{At: timelineAt(25), Kind: "restack_not_run", EffectID: "e-restack"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(35))
	requireTimelineSpans(t, got,
		"working 09:00-09:05 e-implement",
		"person 09:05-09:10",
		"lost 09:15-09:25 e-restack",
		"working 09:30-open e-resume",
	)
	requireTimelineTotals(t, got, map[string]int64{"working": 600, "person": 300, "lost": 600})
}

// TestTimelineChecksAfterPublish proves the wait after a publish belongs to
// nobody: it runs from the publish's completion to the next step, and the ci_wait
// note the controller journals inside it is a fact about the wait rather than a
// question, so it does not split the span.
func TestTimelineChecksAfterPublish(t *testing.T) {
	i := FactoryItem{
		ID: "item-checks",
		Effects: []FactoryEffect{
			{ID: "e-publish", Kind: "publish", Status: "completed", CreatedAt: timelineAt(0)},
			{ID: "e-review", Kind: "review", Status: "completed", CreatedAt: timelineAt(40)},
		},
		History: []FactoryEvent{
			{At: timelineAt(10), Kind: "effect_completed", EffectID: "e-publish"},
			{At: timelineAt(20), Kind: factoryEventCIWait, Message: "required checks are still pending"},
			{At: timelineAt(50), Kind: "effect_completed", EffectID: "e-review"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(50))
	requireTimelineSpans(t, got,
		"working 09:00-09:10 e-publish",
		"checks 09:10-09:40 e-publish",
		"reviewing 09:40-09:50 e-review",
	)
	requireTimelineTotals(t, got, map[string]int64{"working": 600, "checks": 1800, "reviewing": 600})
}

// TestTimelineQueuedBeforeTheFirstSpawn proves an approved item that has not
// started is queued until its first step begins, and that a stacked item's base
// is prepared while it is still queued rather than counted as work.
func TestTimelineQueuedBeforeTheFirstSpawn(t *testing.T) {
	spawned := FactoryItem{
		ID:         "item-queued",
		ApprovedAt: timelineAt(0),
		Effects: []FactoryEffect{
			{ID: "e-spawn", Kind: "spawn", Status: "completed", CreatedAt: timelineAt(5)},
		},
		History: []FactoryEvent{{At: timelineAt(15), Kind: "effect_completed", EffectID: "e-spawn"}},
	}
	got := factoryTimeline(spawned, timelineAt(0), timelineAt(15))
	requireTimelineSpans(t, got,
		"queued 09:00-09:05",
		"working 09:05-09:15 e-spawn",
	)
	requireTimelineTotals(t, got, map[string]int64{"queued": 300, "working": 600})

	stacked := FactoryItem{
		ID:         "item-stacked",
		ApprovedAt: timelineAt(0),
		Effects: []FactoryEffect{
			{ID: "e-stack", Kind: "stack", Status: "completed", CreatedAt: timelineAt(5)},
		},
		History: []FactoryEvent{{At: timelineAt(15), Kind: "effect_completed", EffectID: "e-stack"}},
	}
	stackedTimeline := factoryTimeline(stacked, timelineAt(0), timelineAt(15))
	requireTimelineSpans(t, stackedTimeline, "queued 09:00-09:15")
	requireTimelineTotals(t, stackedTimeline, map[string]int64{"queued": 900})
}

// TestTimelineOpenSpanHasZeroEnd proves a step still in flight, and a question
// the item still holds, have no end: an open end is what a client draws to the
// right edge, and only the decision the item holds carries its id, because the
// journal entry itself does not record one.
func TestTimelineOpenSpanHasZeroEnd(t *testing.T) {
	running := FactoryItem{
		ID: "item-open",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "dispatched", CreatedAt: timelineAt(5)},
		},
	}
	got := factoryTimeline(running, timelineAt(0), timelineAt(20))
	requireTimelineSpans(t, got, "working 09:05-open e-implement")
	if !got.Spans[0].End.IsZero() {
		t.Fatalf("end = %v, want the zero time on an open span", got.Spans[0].End)
	}
	requireTimelineTotals(t, got, map[string]int64{"working": 900})

	held := FactoryItem{
		ID: "item-held",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "completed", CreatedAt: timelineAt(0)},
		},
		History: []FactoryEvent{
			{At: timelineAt(5), Kind: "effect_completed", EffectID: "e-implement"},
			{At: timelineAt(5), Kind: "question", Message: "which branch should this merge into?"},
		},
		Decision: &FactoryDecision{ID: "decision-item-held-2", Kind: "question", CreatedAt: timelineAt(5)},
	}
	heldTimeline := factoryTimeline(held, timelineAt(0), timelineAt(20))
	requireTimelineSpans(t, heldTimeline,
		"working 09:00-09:05 e-implement",
		"person 09:05-open decision-item-held-2",
	)
}

// TestTimelineClipsAndTotals proves the window is what the totals count: a range
// that starts and ends inside two spans reports the clipped bounds and totals the
// seconds actually inside it.
func TestTimelineClipsAndTotals(t *testing.T) {
	i := FactoryItem{
		ID: "item-clipped",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "completed", CreatedAt: timelineAt(0)},
			{ID: "e-review", Kind: "review", Status: "completed", CreatedAt: timelineAt(10)},
		},
		History: []FactoryEvent{
			{At: timelineAt(10), Kind: "effect_completed", EffectID: "e-implement"},
			{At: timelineAt(30), Kind: "effect_completed", EffectID: "e-review"},
		},
	}
	got := factoryTimeline(i, timelineAt(5), timelineAt(20))
	requireTimelineSpans(t, got,
		"working 09:05-09:10 e-implement",
		"reviewing 09:10-09:20 e-review",
	)
	requireTimelineTotals(t, got, map[string]int64{"working": 300, "reviewing": 600})
	if !got.Since.Equal(timelineAt(5)) || !got.Until.Equal(timelineAt(20)) {
		t.Fatalf("window = %v..%v, want it echoed as asked", got.Since, got.Until)
	}
}

// TestTimelineLeavesUnaccountedGapsEmpty proves a stretch no rule covers gets no
// span: between the step that finished and any step that follows, and across a
// park the journal recorded with no question beside it, the item is attributed
// nothing rather than being guessed at.
func TestTimelineLeavesUnaccountedGapsEmpty(t *testing.T) {
	i := FactoryItem{
		ID: "item-gaps",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "completed", CreatedAt: timelineAt(0)},
			{ID: "e-park", Kind: "park", Status: "completed", CreatedAt: timelineAt(20)},
		},
		History: []FactoryEvent{
			{At: timelineAt(10), Kind: "effect_completed", EffectID: "e-implement"},
			{At: timelineAt(30), Kind: "effect_completed", EffectID: "e-park"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(40))
	requireTimelineSpans(t, got, "working 09:00-09:10 e-implement")
	requireTimelineTotals(t, got, map[string]int64{"working": 600})
}

// TestTimelineChecksStartAtTheRecordedEntry proves a wait on checks that did not
// begin at a publish is dated by the entry the controller writes when it begins:
// a restack pushes the rebased head itself, so without checks_started the item's
// wait for that head's checks would be a gap the journal could not close.
func TestTimelineChecksStartAtTheRecordedEntry(t *testing.T) {
	i := FactoryItem{
		ID:         "item-checks-start",
		State:      "checking",
		ApprovedAt: timelineAt(-60),
		Effects: []FactoryEffect{
			{ID: "e-restack", Kind: "restack", Status: "completed", CreatedAt: timelineAt(0)},
		},
		History: []FactoryEvent{
			{At: timelineAt(30), Kind: "effect_completed", EffectID: "e-restack"},
			{At: timelineAt(30), Kind: factoryEventChecksStarted, Message: "the restack pushed the rebased head; the item waits on its checks"},
		},
	}
	got := factoryTimeline(i, timelineAt(-60), timelineAt(120))
	requireTimelineSpans(t, got,
		"queued 08:00-09:00",
		"working 09:00-09:30 e-restack",
		"checks 09:30-open",
	)
	requireTimelineTotals(t, got, map[string]int64{"queued": 3600, "working": 1800, "checks": 5400})
}

// TestTimelineSettledRestackIsLost is the same night's journal as the uncertain
// case above, as production writes it: recovery settles a restack that never ran
// by marking it completed and recording restack_not_run beside it. The status
// alone then says the step finished, and only the entry says its hours were lost.
func TestTimelineSettledRestackIsLost(t *testing.T) {
	i := FactoryItem{
		ID: "item-restack-settled",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "completed", CreatedAt: timelineAt(0)},
			{ID: "e-restack", Kind: "restack", Status: "completed", CreatedAt: timelineAt(15)},
			{ID: "e-resume", Kind: "resume", Status: "dispatched", CreatedAt: timelineAt(30)},
		},
		History: []FactoryEvent{
			{At: timelineAt(5), Kind: "effect_completed", EffectID: "e-implement"},
			{At: timelineAt(5), Kind: "question", Message: "the checks failed; retry or stop?"},
			{At: timelineAt(10), Kind: "answer", Message: "retry"},
			{At: timelineAt(25), Kind: "restack_not_run", EffectID: "e-restack", Message: "the restack did not run"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(35))
	requireTimelineSpans(t, got,
		"working 09:00-09:05 e-implement",
		"person 09:05-09:10",
		"lost 09:15-09:25 e-restack",
		"working 09:30-open e-resume",
	)
	requireTimelineTotals(t, got, map[string]int64{"working": 600, "person": 300, "lost": 600})
}

// TestTimelineRecoveryClearedByAWatcherEndsThere proves a wait on the person ends
// when recovery cleared it itself rather than at an answer: a stop that found the
// turn and its child work terminal clears the recovery decision and records that
// it did, and the lost time stops at that entry instead of running on.
func TestTimelineRecoveryClearedByAWatcherEndsThere(t *testing.T) {
	i := FactoryItem{
		ID:    "item-stop-cleared",
		State: "stopping",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "completed", CreatedAt: timelineAt(0)},
		},
		History: []FactoryEvent{
			{At: timelineAt(5), Kind: "effect_completed", EffectID: "e-implement"},
			{At: timelineAt(10), Kind: "recovery", Message: "the item's outcome could not be confirmed"},
			{At: timelineAt(20), Kind: "stop_observed_idle", EffectID: "e-implement", Message: "turn and active work observed idle; prompt outcome unknown"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(60))
	requireTimelineSpans(t, got,
		"working 09:00-09:05 e-implement",
		"lost 09:10-09:20",
	)
	requireTimelineTotals(t, got, map[string]int64{"working": 300, "lost": 600})
}

// TestTimelineClosureEndsTheWaits proves an item that closed under its pull
// request stops accruing time: the checks it was waiting on ended with the pull
// request, and the question that was open when it closed ended there too, so
// neither span runs to the right edge of the window.
func TestTimelineClosureEndsTheWaits(t *testing.T) {
	i := FactoryItem{
		ID:    "item-closed-under-it",
		State: "closed",
		Effects: []FactoryEffect{
			{ID: "e-publish", Kind: "publish", Status: "completed", CreatedAt: timelineAt(0)},
		},
		History: []FactoryEvent{
			{At: timelineAt(10), Kind: "effect_completed", EffectID: "e-publish"},
			{At: timelineAt(20), Kind: "question", Message: "the checks failed; retry or stop?"},
			{At: timelineAt(30), Kind: "pr_closed", Message: "external PR closed; cleaning up owned workers"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(120))
	requireTimelineSpans(t, got,
		"working 09:00-09:10 e-publish",
		"checks 09:10-09:20 e-publish",
		"person 09:20-09:30",
	)
	requireTimelineTotals(t, got, map[string]int64{"working": 600, "checks": 600, "person": 600})

	// An item approved and then closed before it ever ran was queued until it
	// closed, and is not still queued now.
	closed := FactoryItem{
		ID:         "item-queued-closed",
		State:      "closed",
		ApprovedAt: timelineAt(0),
		UpdatedAt:  timelineAt(20),
	}
	queued := factoryTimeline(closed, timelineAt(0), timelineAt(120))
	requireTimelineSpans(t, queued, "queued 09:00-09:20")
	requireTimelineTotals(t, queued, map[string]int64{"queued": 1200})
}

// TestTimelineStepWithNoRecordedEndHasNoSpan proves a step the journal neither
// completed nor still has running is served as no span at all: a prepared step a
// stop retires is marked completed with no completion entry, and reading the next
// entry as its end would bill the item for work no worker did.
func TestTimelineStepWithNoRecordedEndHasNoSpan(t *testing.T) {
	i := FactoryItem{
		ID: "item-never-ran",
		Effects: []FactoryEffect{
			{ID: "e-implement", Kind: "implement", Status: "completed", CreatedAt: timelineAt(0)},
			{ID: "e-publish", Kind: "publish", Status: "completed", CreatedAt: timelineAt(10)},
		},
		History: []FactoryEvent{
			{At: timelineAt(5), Kind: "effect_completed", EffectID: "e-implement"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(60))
	requireTimelineSpans(t, got, "working 09:00-09:05 e-implement")
	requireTimelineTotals(t, got, map[string]int64{"working": 300})
}

// TestTimelinePermissionWaitIsAPersons proves a worker's wait for a permission
// is cut out of the step it was dispatched for: a 30-minute review with a
// 10-minute wait is 20 minutes reviewing and 10 minutes the person's.
func TestTimelinePermissionWaitIsAPersons(t *testing.T) {
	i := FactoryItem{
		ID: "item-permission",
		Effects: []FactoryEffect{
			{ID: "e-review", Kind: "review", Status: "dispatched", CreatedAt: timelineAt(0)},
		},
		History: []FactoryEvent{
			{At: timelineAt(10), Kind: factoryEventWorkerPermission, EffectID: "e-review", Message: "Run go test?"},
			{At: timelineAt(20), Kind: factoryEventWorkerPermissionSettled, EffectID: "e-review"},
			{At: timelineAt(30), Kind: "effect_completed", EffectID: "e-review"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(30))
	requireTimelineSpans(t, got,
		"reviewing 09:00-09:10 e-review",
		"person 09:10-09:20 e-review",
		"reviewing 09:20-09:30 e-review",
	)
	requireTimelineTotals(t, got, map[string]int64{"reviewing": 1200, "person": 600})
}

// TestTimelineAnOpenPermissionWaitEndsWithItsStep proves a permission wait the
// journal never saw settle still ends where the step it belonged to ended,
// rather than running on into the item's later life.
func TestTimelineAnOpenPermissionWaitEndsWithItsStep(t *testing.T) {
	i := FactoryItem{
		ID: "item-permission-open",
		Effects: []FactoryEffect{
			{ID: "e-review", Kind: "review", Status: "completed", CreatedAt: timelineAt(0)},
		},
		History: []FactoryEvent{
			{At: timelineAt(10), Kind: factoryEventWorkerPermission, EffectID: "e-review", Message: "Run go test?"},
			{At: timelineAt(30), Kind: "effect_completed", EffectID: "e-review"},
		},
	}
	got := factoryTimeline(i, timelineAt(0), timelineAt(45))
	requireTimelineSpans(t, got,
		"reviewing 09:00-09:10 e-review",
		"person 09:10-09:30 e-review",
	)
	requireTimelineTotals(t, got, map[string]int64{"reviewing": 600, "person": 1200})
}
