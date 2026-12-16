package bridge

import "strings"

// factoryNarratedRound is the round whose narration describes the work the head
// carries: the newest round that recorded an implementation with a narration.
//
// A round that recorded neither described nothing — the journal opened it and
// no implementer filled it, or a repair ended in a decision before it ran — so
// it cannot describe the pull request. Readiness is never refused over such a
// round while an earlier one did the work: nothing rewrites a round, and a
// retry resumes into the same step, so a refusal there is permanent.
func factoryNarratedRound(item FactoryItem) (FactoryRound, bool) {
	return factoryNarratedRoundIn(item.Rounds)
}

// factoryNarratedRoundIn is factoryNarratedRound over a slice of rounds, so a
// caller holding the item's rounds rather than the item itself reads the same
// newest narration.
func factoryNarratedRoundIn(rounds []FactoryRound) (FactoryRound, bool) {
	for n := len(rounds) - 1; n >= 0; n-- {
		r := rounds[n]
		if r.Implementation != nil && r.Implementation.Narration != nil {
			return r, true
		}
	}
	return FactoryRound{}, false
}

// factoryCurrentDescription renders the narration factoryNarratedRound selects
// now: the whole-change account the pull request description currently carries.
// An item with no narration has no description to show.
func factoryCurrentDescription(item FactoryItem) string {
	narrated, ok := factoryNarratedRound(item)
	if !ok || narrated.Implementation == nil || narrated.Implementation.Narration == nil {
		return ""
	}
	return factoryNarrationText(*narrated.Implementation.Narration)
}

// factoryDescriptionOwed reports whether the item's pull request description
// was written by a repair round under the old prompt and must be described again
// as the whole change before it can become ready (design D7): the newest
// narration came from a round greater than 1 and carries no round note. A
// narration a describe step already recorded is never asked for again.
func factoryDescriptionOwed(item FactoryItem) bool {
	narrated, ok := factoryNarratedRound(item)
	if !ok || narrated.Number <= 1 {
		return false
	}
	if narrated.Implementation != nil && strings.TrimSpace(narrated.Implementation.RoundNote) != "" {
		return false
	}
	for _, e := range item.Effects {
		if e.Kind != "describe" || e.Status != "completed" || e.Outcome == nil || e.Outcome.Report == nil {
			continue
		}
		if e.Outcome.Report.Outcome == "complete" && e.Outcome.Report.Narration != nil {
			return false
		}
	}
	return true
}
