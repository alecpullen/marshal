// web/bridge/factory_restack_did_not_run_test.go — the proof that settles a
// restack which refused on its own clean-branch precondition.
package bridge

import "testing"

// restackProofItem is an item whose delivery pull request records head.
func restackProofItem(head string) FactoryItem {
	return FactoryItem{
		ID:     "restack-proof",
		Branch: "marshal/factory/restack-proof",
		PRs:    []FactoryPR{{Number: 12, HeadRef: "marshal/factory/restack-proof", BaseRef: "main", HeadSHA: head}},
	}
}

func TestFactoryRestackDidNotRunProvesTheRefusal(t *testing.T) {
	const recorded = "de439b757f815bfa5b97b81bcc0c4263f4615a85"

	cases := []struct {
		name string
		item FactoryItem
		obs  FactoryObservation
		want bool
	}{
		{
			// The case on the live box: the implementer left one file
			// uncommitted, Restack refused before touching anything, and the
			// checkout still stands at the head the journal recorded.
			name: "clean checkout at the recorded head",
			item: restackProofItem(recorded),
			obs:  FactoryObservation{HeadSHA: recorded},
			want: true,
		},
		{
			// A rebase that could not be applied was aborted, which leaves the
			// checkout exactly as it was: nothing was rewritten, so the item
			// retries instead of waiting on an outcome nobody can read.
			name: "clean checkout after an aborted rebase",
			item: restackProofItem(recorded),
			obs:  FactoryObservation{HeadSHA: recorded, TreeSHA: "tree"},
			want: true,
		},
		{
			// The precondition's whole point: a checkout with work in it could
			// have been mid-rebase, so its outcome is not this proof's to read.
			name: "dirty checkout",
			item: restackProofItem(recorded),
			obs:  FactoryObservation{HeadSHA: recorded, Dirty: true},
			want: false,
		},
		{
			// A rebased head is the restack's own, unpublished work: the item
			// publishes it next and must not be settled as a non-event.
			name: "head moved off the recorded one",
			item: restackProofItem(recorded),
			obs:  FactoryObservation{HeadSHA: "af63c3aedb8c44e3f507fb9bae93c593832ca6d8"},
			want: false,
		},
		{
			name: "no recorded head to compare with",
			item: restackProofItem(""),
			obs:  FactoryObservation{HeadSHA: recorded},
			want: false,
		},
		{
			name: "no pull request yet",
			item: FactoryItem{ID: "restack-proof"},
			obs:  FactoryObservation{HeadSHA: recorded},
			want: false,
		},
		{
			// An observation that could not be taken proves nothing.
			name: "observation failed",
			item: restackProofItem(recorded),
			obs:  FactoryObservation{HeadSHA: recorded, Error: "factory: checkout Git state unavailable"},
			want: false,
		},
		{
			name: "checkout state unavailable",
			item: restackProofItem(recorded),
			obs:  FactoryObservation{},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryRestackDidNotRun(tc.item, tc.obs); got != tc.want {
				t.Fatalf("factoryRestackDidNotRun = %v, want %v", got, tc.want)
			}
		})
	}
}
