package bridge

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
