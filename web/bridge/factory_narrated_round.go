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
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		r := item.Rounds[n]
		if r.Implementation != nil && r.Implementation.Narration != nil {
			return r, true
		}
	}
	return FactoryRound{}, false
}
