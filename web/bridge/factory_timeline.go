package bridge

import (
	"sort"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// factoryTimelineDecisionKinds is the set of journal kinds that open a span of
// the person's time, and it is read from what the controller writes rather than
// guessed: every kind factoryDecision and factoryQuestionDecision journal —
// question, recovery, worker_failed, invalid_result, exhausted, no_progress,
// not_converging, conflict, restack_conflict, need_conflict, need_failed,
// ci_unavailable, retarget_unavailable and delivery_decision — with the two
// exceptions noted below.
//
// ci_wait is deliberately absent. The same kind journals two different things:
// the note that the checks of a pushed head are taking longer than the wait
// allowance (factoryEventCIWait, written without a decision), and, in an older
// journal, a decision the controller raised. Today's journal writes the note,
// and the note sits inside the checks span that wait belongs to: reading it as a
// question would open a person span over the wait and split the checks span the
// item was actually in. A ci_wait decision an old journal carries therefore
// reads as the checks time it covered, which is what the item was doing.
//
// A decision-kind entry that names an effect is a note about that effect and not
// a question: restack_conflict is journalled both ways — factoryDecision writes
// it with no effect, and factoryCompleteEffect writes it naming the restack whose
// rebase git could not apply — so the event's EffectID is what tells the two
// apart.
var factoryTimelineDecisionKinds = map[string]bool{
	"question":             true,
	"recovery":             true,
	"worker_failed":        true,
	"invalid_result":       true,
	"exhausted":            true,
	"no_progress":          true,
	"not_converging":       true,
	"conflict":             true,
	"restack_conflict":     true,
	"need_conflict":        true,
	"need_failed":          true,
	"ci_unavailable":       true,
	"retarget_unavailable": true,
	"delivery_decision":    true,
}

// factoryTimelineStepKinds is what each step the controller journals counts as.
// The steps that run in the implementer's checkout or session are work, and the
// reviewer's is the review.
//
// park is absent on purpose: a park hands the item to the person, and the
// decision beside it is the span that covers the wait, so a park span of its own
// would count those seconds twice. A step kind this map does not know is still a
// step that ran, so it counts as work rather than vanishing from the timeline.
var factoryTimelineStepKinds = map[string]string{
	"review":    contract.FactorySpanReviewing,
	"implement": contract.FactorySpanWorking,
	"resume":    contract.FactorySpanWorking,
	"restack":   contract.FactorySpanWorking,
	"seed":      contract.FactorySpanWorking,
	"publish":   contract.FactorySpanWorking,
	"create_pr": contract.FactorySpanWorking,
	"spawn":     contract.FactorySpanWorking,
	"set_draft": contract.FactorySpanWorking,
	"set_ready": contract.FactorySpanWorking,
	"stack":     contract.FactorySpanWorking,
}

// factoryTimeline derives one item's spans from its journal alone, clipped to
// the window [since, until] and totalled per kind.
//
// It is a package-level function rather than a controller method because the
// answer needs nothing but the item: an item built in code — in a test, or from a
// journal read back — derives the same timeline as one the controller is holding.
//
// The journal says what ran and what the item waited on; it never says how long a
// stretch lasted, so every span below is an answer to "what can this item have
// been doing between these two entries". A stretch no rule covers stays empty
// rather than being attributed to a kind that would overstate it.
func factoryTimeline(i FactoryItem, since, until time.Time) contract.FactoryTimeline {
	decisions := factoryTimelineDecisions(i)
	spans := make([]contract.FactoryTimelineSpan, 0, len(decisions)+len(i.Effects)+2)
	// A question and the person's answer are the truth about the time they
	// cover: where the item was otherwise accounted for, that time is cut out of
	// the span beneath it (factoryTimelineCut).
	for _, span := range factoryTimelineWork(i) {
		spans = append(spans, factoryTimelineCut(span, decisions)...)
	}
	spans = append(spans, decisions...)

	tl := contract.FactoryTimeline{
		ItemID: i.ID,
		Since:  since,
		Until:  until,
		Spans:  make([]contract.FactoryTimelineSpan, 0, len(spans)),
		Totals: map[string]int64{},
	}
	for _, span := range spans {
		clipped, ok := factoryTimelineClip(span, since, until)
		if !ok {
			continue
		}
		tl.Spans = append(tl.Spans, clipped)
	}
	sort.SliceStable(tl.Spans, func(a, b int) bool {
		left, right := tl.Spans[a], tl.Spans[b]
		if !left.Start.Equal(right.Start) {
			return left.Start.Before(right.Start)
		}
		if left.End.IsZero() != right.End.IsZero() {
			// An open span is still running, so it sorts after one that
			// started at the same moment and already ended.
			return right.End.IsZero()
		}
		if !left.End.Equal(right.End) {
			return left.End.Before(right.End)
		}
		return left.Kind < right.Kind
	})
	for _, span := range tl.Spans {
		end := span.End
		if end.IsZero() {
			end = until
		}
		if !end.After(span.Start) {
			continue
		}
		tl.Totals[span.Kind] += int64(end.Sub(span.Start) / time.Second)
	}
	return tl
}

// factoryTimelineWork builds the spans the item's steps account for: the queue it
// waited in, the steps themselves, and the checks that ran after a publish with
// no step of the item's own to cover them.
func factoryTimelineWork(i FactoryItem) []contract.FactoryTimelineSpan {
	stacked := -1
	if len(i.Effects) > 0 && i.Effects[0].Kind == "stack" {
		stacked = 0
	}
	spans := make([]contract.FactoryTimelineSpan, 0, len(i.Effects)+2)
	if !i.ApprovedAt.IsZero() {
		// Approved and queued: from the approval to the first step, or — for a
		// stacked item — to the base the stack step made, because preparing a
		// base holds no lane and the item is still waiting rather than working.
		queued := contract.FactoryTimelineSpan{Kind: contract.FactorySpanQueued, Start: i.ApprovedAt}
		switch {
		case len(i.Effects) == 0:
			// Approved with nothing started yet: still queued, and open.
		case stacked == 0:
			if end, ok := factoryTimelineEffectEnd(i, 0); ok {
				queued.End = end
			}
		default:
			queued.End = i.Effects[0].CreatedAt
		}
		spans = append(spans, queued)
	}
	for n, e := range i.Effects {
		// The stack step's time is the queue wait above, and a park is the
		// person's time below.
		if n == stacked || e.Kind == "park" || e.Kind == "" {
			continue
		}
		kind, known := factoryTimelineStepKinds[e.Kind]
		if !known {
			kind = contract.FactorySpanWorking
		}
		span := contract.FactoryTimelineSpan{Kind: kind, Start: e.CreatedAt, EffectID: e.ID}
		if e.Status == "uncertain" {
			// The item dispatched this step and cannot say what became of it: the
			// time is lost until the journal proves an outcome, and it is lost
			// rather than work because nothing here shows a worker running.
			span.Kind = contract.FactorySpanLost
			if end, ok := factoryTimelineSettled(i, e); ok {
				span.End = end
			}
		} else if end, ok := factoryTimelineEffectEnd(i, n); ok {
			span.End = end
		}
		spans = append(spans, span)
	}
	// Nobody works the item while the forge reads the head it pushed, so the
	// wait for those checks is a kind of its own, derived after the steps it
	// sits between.
	return append(spans, factoryTimelineChecks(i)...)
}

// How far back a timeline may be asked for. The default is the window a person
// opens the Floor over — a night, an afternoon — and the cap is how much journal
// an item's own history is worth serving on one poll.
const (
	factoryTimelineDefaultWindow = 12 * time.Hour
	factoryTimelineMaxWindow     = 72 * time.Hour
)

// factoryTimelineSince is the start of the window a timeline request asks for:
// the caller's RFC 3339 `since`, or the default window, held to how far back a
// timeline is served. An unparsable time is the caller's mistake and is
// reported as one rather than quietly replaced by the default.
func factoryTimelineSince(raw string, until time.Time) (time.Time, error) {
	since := until.Add(-factoryTimelineDefaultWindow)
	if strings.TrimSpace(raw) != "" {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(raw))
		if err != nil {
			return time.Time{}, err
		}
		since = at
	}
	if floor := until.Add(-factoryTimelineMaxWindow); since.Before(floor) {
		since = floor
	}
	return since, nil
}

// factoryEventChecksStarted is the journal entry that says when the item began
// waiting on the forge's checks: the moment a delivery head stood pushed with
// nothing of the item's own running. The timeline starts a checks span there, so
// a wait that did not begin at a publish — a restack that pushed the rebased
// head itself, a decision the person cleared back into checking, an adopted head
// — has a start the journal proves rather than one a reader assumes.
//
// A publish completion writes no such entry: the publish is the head the checks
// read, and the timeline falls back to it for every journal written before this
// one existed.
const factoryEventChecksStarted = "checks_started"

// factoryTimelineChecks builds the spans the item spent waiting on its checks.
//
// A span starts where the wait began — the publish that pushed the head, or the
// checks_started entry the controller writes when the wait began anywhere else —
// and ends at the next step: the item's own work, a review, a restack, a park.
// An item whose last step published is waiting now, so its span stays open. A
// ci_wait note inside the wait is a fact about it and does not split it.
func factoryTimelineChecks(i FactoryItem) []contract.FactoryTimelineSpan {
	starts := make([]contract.FactoryTimelineSpan, 0, 2)
	for _, e := range i.Effects {
		if e.Kind != "publish" {
			continue
		}
		// A publish whose outcome the journal does not give a time for — one
		// still running, or one that was lost — began no wait this can date.
		if at, ok := factoryTimelineCompleted(i, e.ID); ok {
			starts = append(starts, contract.FactoryTimelineSpan{Kind: contract.FactorySpanChecks, Start: at, EffectID: e.ID})
		}
	}
	for _, ev := range i.History {
		if ev.Kind == factoryEventChecksStarted {
			starts = append(starts, contract.FactoryTimelineSpan{Kind: contract.FactorySpanChecks, Start: ev.At})
		}
	}
	sort.SliceStable(starts, func(a, b int) bool { return starts[a].Start.Before(starts[b].Start) })
	spans := make([]contract.FactoryTimelineSpan, 0, len(starts))
	for _, span := range starts {
		for _, e := range i.Effects {
			if !e.CreatedAt.After(span.Start) {
				continue
			}
			if span.End.IsZero() || e.CreatedAt.Before(span.End) {
				span.End = e.CreatedAt
			}
		}
		if last := len(spans) - 1; last >= 0 && spans[last].End.Equal(span.End) {
			// One wait told twice: the publish that pushed the head and the entry
			// that named the moment the wait began describe the same stretch, and
			// the earlier start is where it really began.
			continue
		}
		spans = append(spans, span)
	}
	return spans
}

// factoryTimelineEffectEnd is when the step at n stopped, and whether the journal
// says so at all: an open step is one the journal has not finished telling.
func factoryTimelineEffectEnd(i FactoryItem, n int) (time.Time, bool) {
	e := i.Effects[n]
	if at, ok := factoryTimelineCompleted(i, e.ID); ok {
		return at, true
	}
	switch e.Status {
	case "prepared", "dispatched", "uncertain":
		// In flight: nothing has recorded an outcome.
		return time.Time{}, false
	}
	// A step the journal completed without the `effect_completed` entry that
	// normally says when — one that failed, which raises its decision in the
	// place of the entry — ended where the next step began, or where the item
	// last changed.
	for _, next := range i.Effects[n+1:] {
		if next.CreatedAt.After(e.CreatedAt) {
			return next.CreatedAt, true
		}
	}
	if i.UpdatedAt.After(e.CreatedAt) {
		return i.UpdatedAt, true
	}
	return time.Time{}, false
}

// factoryTimelineCompleted is the `effect_completed` entry naming an effect.
func factoryTimelineCompleted(i FactoryItem, effectID string) (time.Time, bool) {
	if effectID == "" {
		return time.Time{}, false
	}
	for _, ev := range i.History {
		if ev.Kind == "effect_completed" && ev.EffectID == effectID {
			return ev.At, true
		}
	}
	return time.Time{}, false
}

// factoryTimelineSettled is when the journal settled an effect whose outcome was
// uncertain: the completion that finally named it, the restack that did not run
// (restack_not_run), or a cleared note the item wrote when a wait ended
// (`*_cleared`).
func factoryTimelineSettled(i FactoryItem, e FactoryEffect) (time.Time, bool) {
	if e.ID == "" {
		return time.Time{}, false
	}
	var at time.Time
	found := false
	for _, ev := range i.History {
		if ev.At.Before(e.CreatedAt) {
			continue
		}
		settles := ev.EffectID == e.ID && (ev.Kind == "effect_completed" || ev.Kind == "restack_not_run")
		if !settles && strings.HasSuffix(ev.Kind, "_cleared") {
			settles = true
		}
		if !settles {
			continue
		}
		if !found || ev.At.Before(at) {
			at, found = ev.At, true
		}
	}
	return at, found
}

// factoryTimelineDecisions builds a span for every entry in the journal that
// opened a question, ending it where the journal stopped the wait.
func factoryTimelineDecisions(i FactoryItem) []contract.FactoryTimelineSpan {
	held := factoryTimelineHeldDecision(i)
	spans := make([]contract.FactoryTimelineSpan, 0, 2)
	for n, ev := range i.History {
		if !factoryTimelineDecisionKinds[ev.Kind] || ev.EffectID != "" {
			continue
		}
		span := contract.FactoryTimelineSpan{Kind: contract.FactorySpanPerson, Start: ev.At}
		if ev.Kind == "recovery" {
			// A recovery is not a question anybody was asked: the factory could
			// not confirm what happened, so the time is lost rather than spent.
			span.Kind = contract.FactorySpanLost
		}
		if end, ok := factoryTimelineDecisionEnd(i, n); ok {
			span.End = end
		} else if n == held {
			// The item still holds this decision, so the journal records its id
			// and nothing has answered it. The entry itself carries no id, which
			// is why only the held decision can be named.
			span.DecisionID = i.Decision.ID
		}
		spans = append(spans, span)
	}
	sort.SliceStable(spans, func(a, b int) bool { return spans[a].Start.Before(spans[b].Start) })
	// Only one person is waited on at a time: where an entry opens a question
	// before an earlier one closed, the later entry is the wait the item was
	// actually in and the earlier span stops there.
	for n := 0; n+1 < len(spans); n++ {
		next := spans[n+1].Start
		if spans[n].End.IsZero() || spans[n].End.After(next) {
			spans[n].End = next
		}
	}
	kept := spans[:0]
	for _, span := range spans {
		if !span.End.IsZero() && !span.End.After(span.Start) {
			continue
		}
		kept = append(kept, span)
	}
	return kept
}

// factoryTimelineDecisionEnd is where the wait an entry opened stopped: the first
// later entry that answers or clears it, or — when the journal recorded no answer
// — the next step's start.
func factoryTimelineDecisionEnd(i FactoryItem, n int) (time.Time, bool) {
	at := i.History[n].At
	for _, ev := range i.History[n+1:] {
		if factoryTimelineClearsDecision(ev.Kind) {
			return ev.At, true
		}
	}
	var next time.Time
	found := false
	for _, e := range i.Effects {
		if !e.CreatedAt.After(at) {
			continue
		}
		if !found || e.CreatedAt.Before(next) {
			next, found = e.CreatedAt, true
		}
	}
	return next, found
}

// factoryTimelineClearsDecision reports whether an entry ends a wait on the
// person. The commands that answer a decision journal their own kinds — answer,
// retry, recover, approve and accept — and the controller journals restack_not_run
// or a `*_cleared` note when it ends a wait itself.
func factoryTimelineClearsDecision(kind string) bool {
	switch kind {
	case "answer", "retry", "recover", "approve", "accept", "restack_not_run":
		return true
	}
	return strings.HasSuffix(kind, "_cleared")
}

// factoryTimelineHeldDecision is the history entry the item's current decision
// was journalled as, or -1 when the item holds none: the newest entry that opens
// a decision, provided it is the same kind.
func factoryTimelineHeldDecision(i FactoryItem) int {
	if i.Decision == nil {
		return -1
	}
	for n := len(i.History) - 1; n >= 0; n-- {
		ev := i.History[n]
		if !factoryTimelineDecisionKinds[ev.Kind] || ev.EffectID != "" {
			continue
		}
		if ev.Kind != i.Decision.Kind {
			return -1
		}
		return n
	}
	return -1
}

// factoryTimelineCut removes the stretches a set of spans covers from one span,
// returning what is left of it. The person's time wins over the step beside it,
// so the step is cut where the question began and resumes where it was answered;
// a span they cover entirely disappears.
func factoryTimelineCut(span contract.FactoryTimelineSpan, covers []contract.FactoryTimelineSpan) []contract.FactoryTimelineSpan {
	pieces := []contract.FactoryTimelineSpan{span}
	for _, cover := range covers {
		next := make([]contract.FactoryTimelineSpan, 0, len(pieces)+1)
		for _, piece := range pieces {
			next = append(next, factoryTimelineSubtract(piece, cover)...)
		}
		pieces = next
	}
	return pieces
}

// factoryTimelineSubtract removes cover from one span. A zero end on either means
// "still running", so it is unbounded on that side.
func factoryTimelineSubtract(span, cover contract.FactoryTimelineSpan) []contract.FactoryTimelineSpan {
	if !span.End.IsZero() && !span.End.After(cover.Start) {
		return []contract.FactoryTimelineSpan{span}
	}
	if !cover.End.IsZero() && !cover.End.After(span.Start) {
		return []contract.FactoryTimelineSpan{span}
	}
	if !cover.Start.After(span.Start) {
		// The cover begins at or before the span: what is left starts where the
		// cover ended, if it ended inside the span.
		if cover.End.IsZero() {
			return nil
		}
		if !span.End.IsZero() && !cover.End.Before(span.End) {
			return nil
		}
		rest := span
		rest.Start = cover.End
		return []contract.FactoryTimelineSpan{rest}
	}
	head := span
	head.End = cover.Start
	if cover.End.IsZero() {
		return []contract.FactoryTimelineSpan{head}
	}
	if !span.End.IsZero() && !cover.End.Before(span.End) {
		return []contract.FactoryTimelineSpan{head}
	}
	tail := span
	tail.Start = cover.End
	return []contract.FactoryTimelineSpan{head, tail}
}

// factoryTimelineClip holds one span to the window and drops it when nothing of
// it is left. An open span stays open: the window is how far the caller looked,
// not the moment the step stopped.
func factoryTimelineClip(span contract.FactoryTimelineSpan, since, until time.Time) (contract.FactoryTimelineSpan, bool) {
	start := span.Start
	if start.Before(since) {
		start = since
	}
	if span.End.IsZero() {
		if !until.After(start) {
			return contract.FactoryTimelineSpan{}, false
		}
		span.Start = start
		return span, true
	}
	end := span.End
	if end.After(until) {
		end = until
	}
	if !end.After(start) {
		return contract.FactoryTimelineSpan{}, false
	}
	span.Start, span.End = start, end
	return span, true
}
