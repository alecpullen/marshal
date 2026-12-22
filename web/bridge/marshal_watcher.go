package bridge

// The watcher's pure half (docs/marshal-always-on D5, D6, D7, MA-3 task 1):
// what in one factory read is worth telling, and whether an update is due now.
//
// It is pure so tests can pin it exactly: no store, no clock of its own, no
// reach into the factory. The pass that calls it owns the durable state, in
// watch.json, and the impure half of the work.

import (
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The pacing rules, the only constants a caller of the pure half needs (D6,
// D7).
const (
	// marshalCheckInterval is how often a check counts as one quiet check. A
	// check itself is every coordinator pass, and most of them find nothing,
	// so counting each would say "quiet" a hundred and forty-one times an
	// hour; counting one every five minutes is the line D18 draws.
	marshalCheckInterval = 5 * time.Minute
	// marshalGather is how long changes gather before they are told at all
	// (D6). An urgent skip below needs no gather: a stopped factory is worth
	// a second of silence, not sixty.
	marshalGather = 60 * time.Second
	// marshalUpdateGap is how long at least passes between two updates (D6).
	marshalUpdateGap = 5 * time.Minute
	// marshalPersonQuiet is how long the person must have said nothing before
	// an update may start (D7). A change that arrives while they are
	// mid-conversation waits for the quiet that follows.
	marshalPersonQuiet = 10 * time.Minute
)

// marshalUpdateRequestPrefix opens the request id the bridge sends an update
// under, so its own sends are told apart from a person's words at the one
// place the receipt is written.
const marshalUpdateRequestPrefix = "upd-"

// marshalNotableMax is how many changes one update names in full. The rest are
// counted rather than listed, so a busy hour is one readable turn, not a
// journal dump.
const marshalNotableMax = 20

// marshalNotable is one change worth telling Marshal about, in the bridge's
// own words. ItemID and Title name the work; From and To are the states the
// change moved it through, both empty when it was made rather than moved;
// Detail is why this is notable, the bridge's words. Urgent marks the two
// that skip the wait: the scheduler stopping, and a pass stuck.
type marshalNotable struct {
	ItemID string
	Title  string
	From   string
	To     string
	Detail string
	Urgent bool
}

// marshalNotableEnter is the closed set of states entering which is worth a
// sentence (D5); a non-committed item moving between every other state is the
// factory working, and does not wake the model.
var marshalNotableEnter = map[string]bool{
	"needs_input": true,
	"recovering":  true,
	"stopped":     true,
	"ready":       true,
	"closed":      true,
}

// marshalPace is the state the pacing rules read. FirstHeldAt is when the
// oldest change Marshal has not yet spoken was held; Busy is a turn of the
// conversation in flight; Paused is the person's pause of the watch (D9).
type marshalPace struct {
	FirstHeldAt, LastUpdateAt, LastPersonAt time.Time
	Busy, Paused                            bool
}

// marshalNotableChanges compares one factory read with what was read before,
// and answers what in it is worth telling (D5).
//
// prev is the last state read per item; items is what the journal says moved
// since; committed names the items an open commitment watches. Entering a
// notable state is notable; any state change of a committed item is; the
// scheduler stopping or a pass being stuck is one urgent notable. An item read
// back at the state it was last read at came back within the window and is
// dropped; an item whose latest change was Marshal's own is not notable unless
// it is committed, because it does not need to hear about itself.
func marshalNotableChanges(prev map[string]string, items []FactoryItem, committed map[string]bool, health contract.FactoryHealth) []marshalNotable {
	out := []marshalNotable{}
	for _, item := range items {
		id := item.ID
		if strings.TrimSpace(id) == "" {
			continue
		}
		was := prev[id]
		now := item.State
		if now == was {
			// Read back where it was: a flap inside the window is not a story.
			continue
		}
		var n marshalNotable
		switch {
		case committed[id]:
			// Anything at all an open commitment watches is worth the person
			// knowing the model had it.
			n = marshalItemNotable(item, was)
		case marshalNotableEnter[now] && !marshalOwnChange(item):
			n = marshalItemNotable(item, was)
		default:
			continue
		}
		out = append(out, n)
	}
	if urgent, ok := marshalSchedulerNotable(health); ok {
		out = append(out, urgent)
	}
	return out
}

// marshalItemNotable words one item's change.
func marshalItemNotable(item FactoryItem, was string) marshalNotable {
	return marshalNotable{
		ItemID: item.ID,
		Title:  strings.TrimSpace(item.Title),
		From:   was,
		To:     item.State,
		Detail: marshalChangeWords(item.State, was),
	}
}

// marshalChangeWords is what the bridge says one state change is for, in its
// own words rather than the item's history.
func marshalChangeWords(to, was string) string {
	switch to {
	case "needs_input":
		return "it needs input from the person"
	case "recovering":
		return "the factory is recovering it"
	case "stopped":
		return "the work stopped"
	case "ready":
		return "its pull request is ready for review"
	case "closed":
		return "its work is closed"
	}
	if was == "" {
		return "it is " + to
	}
	return "it moved from " + was + " to " + to
}

// marshalOwnChange reports whether the item's latest change was Marshal's own
// act, and so needs no telling (D5): an operation the bridge's own limits
// admitted, with no person behind it, or a press of a card Marshal itself
// raised. The newest entry with a provenance is the one that made this read.
func marshalOwnChange(item FactoryItem) bool {
	for n := len(item.History) - 1; n >= 0; n-- {
		p := item.History[n].Provenance
		if p == nil {
			continue
		}
		return p.AuthorityOrigin == factoryAuthorityOriginMarshalLimits ||
			strings.HasPrefix(p.RequestID, "marshal-answer-")
	}
	return false
}

// marshalSchedulerNotable is the one urgent notable a health read makes (D5,
// D6): the scheduler stopped, or a pass is stuck. A scheduler that is paused
// is a person's own halt of it and waiting is a start-up moment between the
// two, so neither wakes the model.
func marshalSchedulerNotable(health contract.FactoryHealth) (marshalNotable, bool) {
	switch health.Scheduler {
	case factorySchedulerStopped:
		return marshalNotable{
			Title:  "the factory scheduler",
			Detail: "the factory scheduler stopped: nothing moves until the daemon restarts",
			Urgent: true,
		}, true
	case factorySchedulerStuck:
		return marshalNotable{
			Title:  "the factory scheduler",
			Detail: "a factory pass is stuck and a person must look",
			Urgent: true,
		}, true
	}
	return marshalNotable{}, false
}

// marshalSchedulerClears reports whether one health read says the urgent
// scheduler condition is over, so its mention may be told again the next time
// it recurs.
func marshalSchedulerClears(health contract.FactoryHealth) bool {
	switch health.Scheduler {
	case factorySchedulerStopped, factorySchedulerStuck, "":
		return false
	}
	return true
}

// marshalUpdateDue answers whether an update should start now (D6, D7).
//
// Paused says no. Busy — a turn in flight — says no, urgently included: the
// changes are held and delivered together afterwards. The rest are due when
// the oldest change has waited out the gather, the last update is far enough
// in the past, and the person has been quiet long enough. An urgent change
// skips the wait, never the person.
func marshalUpdateDue(st marshalPace, held []marshalNotable, now time.Time) bool {
	if st.Paused || len(held) == 0 {
		return false
	}
	if st.Busy {
		return false
	}
	for _, n := range held {
		if n.Urgent {
			if !personQuietSince(st.LastPersonAt, now) {
				return false
			}
			return true
		}
	}
	if st.FirstHeldAt.IsZero() || now.Sub(st.FirstHeldAt) < marshalGather {
		return false
	}
	if !st.LastUpdateAt.IsZero() && now.Sub(st.LastUpdateAt) < marshalUpdateGap {
		return false
	}
	return personQuietSince(st.LastPersonAt, now)
}

// personQuietSince reports whether the person's last word to the conversation
// is far enough behind now (D7). A person unknown to the conversation yet is
// quiet by definition.
func personQuietSince(lastPersonAt, now time.Time) bool {
	if lastPersonAt.IsZero() {
		return true
	}
	return now.Sub(lastPersonAt) >= marshalPersonQuiet
}
