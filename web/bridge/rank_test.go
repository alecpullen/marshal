package bridge

import (
	"math/rand"
	"strings"
	"testing"
)

// rankTestRandom answers a rank this store could have generated: one or more
// digits of factoryRankDigits, never ending in the smallest one, because a
// rank that ends in "0" has no room below it.
func rankTestRandom(rng *rand.Rand) string {
	n := 1 + rng.Intn(6)
	b := make([]byte, n)
	for i := range b {
		b[i] = factoryRankDigits[rng.Intn(len(factoryRankDigits))]
	}
	if b[n-1] == factoryRankDigits[0] {
		b[n-1] = factoryRankDigits[1]
	}
	return string(b)
}

// TestRankBetweenSortsBetween holds factoryRankBetween to its one promise: the
// answer sorts strictly between the two ranks it was given, so a drag always
// lands where it was dropped.
func TestRankBetweenSortsBetween(t *testing.T) {
	rng := rand.New(rand.NewSource(20261204))
	for i := 0; i < 2000; i++ {
		before, after := rankTestRandom(rng), rankTestRandom(rng)
		if before == after {
			continue
		}
		if before > after {
			before, after = after, before
		}
		got := factoryRankBetween(before, after)
		if got == "" {
			t.Fatalf("factoryRankBetween(%q, %q) found no rank", before, after)
		}
		if !(before < got && got < after) {
			t.Fatalf("factoryRankBetween(%q, %q) = %q, which is not between them", before, after, got)
		}
	}

	// Ten thousand insertions at one spot: every insert tightens the gap it was
	// put in, alternately from each side, so the ranks only grow when there is
	// truly no room left.
	low, high := "i", "j"
	for i := 0; i < 10000; i++ {
		mid := factoryRankBetween(low, high)
		if !(low < mid && mid < high) {
			t.Fatalf("insertion %d: factoryRankBetween(%q, %q) = %q", i, low, high, mid)
		}
		if i%2 == 0 {
			low = mid
		} else {
			high = mid
		}
	}

	// Appending at the bottom opens the top end: every new rank is above the
	// last one, without the list being renumbered.
	last := ""
	for i := 0; i < 1000; i++ {
		next := factoryRankBetween(last, "")
		if next == "" || next <= last {
			t.Fatalf("append %d: factoryRankBetween(%q, \"\") = %q", i, last, next)
		}
		last = next
	}

	// Both open ends: the first entry of an empty project, and a single rank
	// with open ends on both sides of an existing one.
	if got := factoryRankBetween("", ""); got == "" {
		t.Fatal("factoryRankBetween(\"\", \"\") found no rank")
	}
	if got := factoryRankBetween("", "1"); !(got != "" && got < "1") {
		t.Fatalf("factoryRankBetween(\"\", \"1\") = %q", got)
	}
	if got := factoryRankBetween("z", ""); got <= "z" {
		t.Fatalf("factoryRankBetween(\"z\", \"\") = %q, which is not above \"z\"", got)
	}
}

// TestRankBetweenNeverEqualsANeighbour is the failure that would make two
// entries sort as one: an answer equal to either end of the gap it was asked
// to fill.
func TestRankBetweenNeverEqualsANeighbour(t *testing.T) {
	for _, pair := range [][2]string{
		{"", ""},
		{"", "1"},
		{"", "0i"},
		{"", "i"},
		{"a", "b"},
		{"a", "a1"},
		{"az", "b"},
		{"i", "j"},
		{"i", "i1"},
		{"z", ""},
		{"zz", ""},
		{"0i", "0j"},
		{"ai", "b"},
	} {
		before, after := pair[0], pair[1]
		got := factoryRankBetween(before, after)
		if got == before || got == after {
			t.Fatalf("factoryRankBetween(%q, %q) = %q, which is one of its neighbours", before, after, got)
		}
		if before != "" && !(before < got) || after != "" && !(got < after) {
			t.Fatalf("factoryRankBetween(%q, %q) = %q, which is not between them", before, after, got)
		}
	}
}

// TestRankBetweenIsBytewiseSorted holds a rank the store generated to the order
// the store sorts by: an answer below a neighbour sorts before it, so the
// journal's bytewise comparison and the rank arithmetic agree.
func TestRankBetweenIsBytewiseSorted(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	first := rankTestRandom(rng)
	second := rankTestRandom(rng)
	if first > second {
		first, second = second, first
	}
	mid := factoryRankBetween(first, second)
	if strings.Compare(first, mid) >= 0 || strings.Compare(mid, second) >= 0 {
		t.Fatalf("%q < %q < %q does not hold bytewise", first, mid, second)
	}
}

// TestFactoryRankValidAcceptsOnlyTheAlphabet is the guard the backlog store
// puts in front of a rank it read back from its journal: a byte outside the
// alphabet is a corrupted record, not a rank, and must be refused before
// anything is compared with it.
func TestFactoryRankValidAcceptsOnlyTheAlphabet(t *testing.T) {
	for _, rank := range []string{"", "0", "i", "z", "a1z0"} {
		if !factoryRankValid(rank) {
			t.Fatalf("factoryRankValid(%q) = false, want true", rank)
		}
	}
	for _, rank := range []string{"A", "a b", "a-", "é"} {
		if factoryRankValid(rank) {
			t.Fatalf("factoryRankValid(%q) = true, want false", rank)
		}
	}
}
