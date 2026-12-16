package contract

import "time"

// FactoryTimelineSpan is one stretch of a work item's time of one kind, as the
// journal alone derives it: what the item was doing from Start until End.
//
// End is zero while the span is open, which is a step that is still in flight
// rather than one that ended at the zero time, so a client reads an open span
// to the right edge of the timeline it is drawing.
//
// EffectID and DecisionID name where the span came from. A span derived from a
// step carries that step's id; a span derived from a question carries the
// decision's id when the decision is one the item still holds, and is empty for
// a question the journal recorded no id for, because the history entry itself
// carries none.
type FactoryTimelineSpan struct {
	Kind       string    `json:"kind"`
	Start      time.Time `json:"start"`
	End        time.Time `json:"end"` // zero while the span is open
	EffectID   string    `json:"effectId,omitempty"`
	DecisionID string    `json:"decisionId,omitempty"`
}

// FactoryTimeline is GET /api/factory/items/{id}/timeline: one work item's
// spans within the window the caller asked for, ordered by start.
//
// Since and Until are the window the spans were clipped to and are echoed as
// asked, so a client draws the axis it named. Totals is seconds per kind within
// that window, which is what a surface counts to say how long an item worked,
// waited for checks, or sat with a person; a span's kind is one of the
// FactorySpan* constants, and a kind no span had is absent from the map.
type FactoryTimeline struct {
	ItemID string                `json:"itemId"`
	Since  time.Time             `json:"since"`
	Until  time.Time             `json:"until"`
	Spans  []FactoryTimelineSpan `json:"spans"`
	// Totals is seconds per kind within [Since, Until].
	Totals map[string]int64 `json:"totals"`
}

// The kinds a span can be. A kind is a plain string rather than a named type
// for the reason FactoryDecision.Kind is one: the bridge's own code derives
// them and a client must render one it does not know, so an added kind is a
// span to draw rather than a parse failure.
const (
	// FactorySpanWorking is a step running in the item's checkout or session.
	FactorySpanWorking = "working"
	// FactorySpanReviewing is a reviewer step reading the item's head.
	FactorySpanReviewing = "reviewing"
	// FactorySpanChecks is the wait for the forge's checks on a head the item
	// published, which nobody is working and nobody is being asked about.
	FactorySpanChecks = "checks"
	// FactorySpanPerson is time the item spent waiting on a person: a question,
	// a conflict, a spent allowance, anything the item stopped on.
	FactorySpanPerson = "person"
	// FactorySpanLost is time whose outcome is unknown — a recovery, or a step
	// whose effect was dispatched and never accounted for — which is neither
	// work nor progress and is the span a surface points at when it says time
	// went missing.
	FactorySpanLost = "lost"
	// FactorySpanQueued is time the item was approved but not yet started: it
	// holds no lane and nothing is running.
	FactorySpanQueued = "queued"
	// FactorySpanPrePublish is time spent in an approved pre-publish check
	// before the item's push: derived from the effect's recorded check
	// duration and completion, split out of the publish or update step that
	// ran it so it is not counted twice.
	FactorySpanPrePublish = "prepublish"
)
