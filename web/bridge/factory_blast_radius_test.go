package bridge

import "testing"

// blastItem builds one journal item for the blast-radius tests: an id, a state,
// and the items it needs.
func blastItem(id, state string, needs ...string) FactoryItem {
	return FactoryItem{ID: id, State: state, Needs: needs}
}

// TestQueueContextBlockedQueuedCount proves the queue context answers how many
// distinct queued items transitively need an item, and names them, without
// looping on a cycle and without counting closed or stopped items (blast radius
// spec D1).
func TestQueueContextBlockedQueuedCount(t *testing.T) {
	cases := []struct {
		name  string
		items []FactoryItem
		// want maps an item id to the queued items blocked by it, sorted.
		want map[string][]string
	}{
		{
			name: "linear chain",
			items: []FactoryItem{
				blastItem("a", "needs_input"),
				blastItem("b", "queued", "a"),
				blastItem("c", "queued", "b"),
			},
			want: map[string][]string{
				"a": {"b", "c"},
				"b": {"c"},
				"c": nil,
			},
		},
		{
			name: "diamond",
			items: []FactoryItem{
				blastItem("a", "recovering"),
				blastItem("b", "queued", "a"),
				blastItem("c", "queued", "a"),
				blastItem("d", "queued", "b", "c"),
			},
			want: map[string][]string{
				"a": {"b", "c", "d"},
				"b": {"d"},
				"c": {"d"},
				"d": nil,
			},
		},
		{
			name: "cycle guard",
			items: []FactoryItem{
				blastItem("a", "queued", "b"),
				blastItem("b", "queued", "a"),
			},
			want: map[string][]string{
				"a": {"b"},
				"b": {"a"},
			},
		},
		{
			name: "closed and non-queued excluded",
			items: []FactoryItem{
				blastItem("a", "needs_input"),
				blastItem("b", "queued", "a"),
				blastItem("c", "closed", "a"),
				blastItem("d", "stopped", "a"),
				blastItem("e", "implementing", "a"),
				blastItem("f", "queued", "c"),
			},
			want: map[string][]string{
				"a": {"b"},
				"b": nil,
				"c": {"f"},
				"d": nil,
				"e": nil,
				"f": nil,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := &FactoryController{}
			q := c.queueContextFor(tc.items)
			for _, item := range tc.items {
				count, ids := q.blockedQueued(item.ID)
				want := tc.want[item.ID]
				if count != len(want) {
					t.Errorf("item %s: blockedQueuedCount = %d, want %d (%v)", item.ID, count, len(want), want)
				}
				if len(ids) != len(want) {
					t.Errorf("item %s: blockedQueuedIds = %v, want %v", item.ID, ids, want)
					continue
				}
				for n := range want {
					if ids[n] != want[n] {
						t.Errorf("item %s: blockedQueuedIds = %v, want %v", item.ID, ids, want)
						break
					}
				}
			}
		})
	}
}
