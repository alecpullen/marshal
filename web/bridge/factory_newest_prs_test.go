package bridge

import "testing"

// TestFactoryNewestPRsFirst: a branch's pull requests are ordered by number,
// whatever order the forge listed them in.
func TestFactoryNewestPRsFirst(t *testing.T) {
	prs := []FactoryPR{{Number: 4}, {Number: 9}, {Number: 7}}
	factoryNewestPRsFirst(prs)
	if prs[0].Number != 9 || prs[1].Number != 7 || prs[2].Number != 4 {
		t.Fatalf("order = %+v, want 9, 7, 4", prs)
	}
}
