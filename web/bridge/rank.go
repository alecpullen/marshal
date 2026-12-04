package bridge

// A rank orders a project's queue and its backlog (queue specification §2.1,
// decision 1). It is a fractional index over factoryRankDigits, compared
// bytewise: between any two ranks there is always room for another, so a move
// rewrites one record and never renumbers its neighbours.
//
// factoryRankBetween itself is plan 2's, in factory_queue.go, because the queue
// and the backlog share one alphabet and one ordering. What the backlog store
// needs beyond it is the validity check below: a stored rank is read back from
// the journal, so it has to be proved writable over the alphabet before it is
// compared with anything.

// factoryRankValid reports whether rank is writable over the alphabet. The
// empty rank is valid: it names an open end.
func factoryRankValid(rank string) bool {
	for i := 0; i < len(rank); i++ {
		if factoryRankDigit(rank[i]) < 0 {
			return false
		}
	}
	return true
}
