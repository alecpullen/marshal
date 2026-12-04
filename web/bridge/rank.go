package bridge

import "strings"

// A rank orders a project's queue and its backlog (queue specification §2.1,
// decision 1). It is a fractional index over factoryRankDigits, compared
// bytewise: between any two ranks there is always room for another, so a move
// rewrites one record and never renumbers its neighbours.

// factoryRankDigits is the alphabet a rank is written over. It is in ASCII
// order, so a digit-wise comparison of two ranks is their bytewise comparison.
const factoryRankDigits = "0123456789abcdefghijklmnopqrstuvwxyz"

// factoryRankBetween answers a rank that sorts strictly between before and
// after, either of which may be empty: an empty before is the open bottom of
// the list and an empty after its open top.
//
// Ranks are compared bytewise and factoryRankDigits is in ASCII order, so a
// digit-wise midpoint over that alphabet is a midpoint in that order too. A
// generated rank never ends in the smallest digit, which is what keeps room
// below it: no rank sorts between "a" and "a0".
//
// The answer is empty when there is none: an out-of-order pair, or a rank
// carrying a byte outside the alphabet, cannot be placed, and a caller that
// computed its neighbours itself must refuse that rather than write a rank that
// does not sort where it was meant to.
func factoryRankBetween(before, after string) string {
	if !factoryRankValid(before) || !factoryRankValid(after) {
		return ""
	}
	if before != "" && after != "" && before >= after {
		return ""
	}
	return factoryRankMid(before, after)
}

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

// factoryRankDigit indexes one byte of the alphabet, or -1 for a byte that is
// not one of its digits.
func factoryRankDigit(c byte) int {
	return strings.IndexByte(factoryRankDigits, c)
}

// factoryRankDigitAt is before's digit at i, padded with the smallest digit
// because a rank that ran out sorts first at that position.
func factoryRankDigitAt(before string, i int) int {
	if i < len(before) {
		return factoryRankDigit(before[i])
	}
	return 0
}

// factoryRankMid answers a rank strictly between before and after, where an
// empty after is the open top. It is a digit-wise midpoint: a shared prefix is
// kept, and the first position with room between the two digits takes their
// middle. Two adjacent digits have no middle, so the prefix is extended by one
// position instead, which is why a rank only grows when there is no room.
func factoryRankMid(before, after string) string {
	if after != "" {
		n := 0
		for n < len(after) && factoryRankDigitAt(before, n) == factoryRankDigit(after[n]) {
			n++
		}
		if n > 0 {
			return after[:n] + factoryRankMid(before[min(n, len(before)):], after[n:])
		}
	}
	low := 0
	if before != "" {
		low = factoryRankDigit(before[0])
	}
	high := len(factoryRankDigits)
	if after != "" {
		high = factoryRankDigit(after[0])
	}
	if high-low > 1 {
		mid := (low + high) / 2
		return factoryRankDigits[mid : mid+1]
	}
	if len(after) > 1 {
		// before's digit and after's are adjacent, and after has more digits:
		// after's first digit alone is above before and below after.
		return after[:1]
	}
	// Both digits are adjacent and after is at most one digit long, so the
	// answer shares before's first digit and sits above the rest of it.
	return factoryRankDigits[low:low+1] + factoryRankMid(before[min(1, len(before)):], "")
}
