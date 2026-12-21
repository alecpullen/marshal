package bridge

import (
	"reflect"
	"testing"
	"time"
)

// TestPathLeasesOverlapExact: two items touching the same file conflict, and
// two touching different files do not.
func TestPathLeasesOverlapExact(t *testing.T) {
	if !factoryPathsOverlap([]string{"web/bridge/factory_recovery.go"}, []string{"web/bridge/factory_recovery.go"}) {
		t.Fatal("the same path on both items did not overlap")
	}
	if !factoryPathsOverlap([]string{"web/bridge/factory_recovery.go", "web/bridge/factory_http.go"}, []string{"web/bridge/factory_http.go"}) {
		t.Fatal("a shared path among two lists did not overlap")
	}
	if factoryPathsOverlap([]string{"web/bridge/factory_recovery.go"}, []string{"web/bridge/factory_http.go"}) {
		t.Fatal("two different files in one package overlapped")
	}
}

// TestPathLeasesOverlapGlob: a glob or a directory prefix on either side
// covers a path the other side names.
func TestPathLeasesOverlapGlob(t *testing.T) {
	for _, tc := range []struct {
		name string
		a, b []string
		want bool
	}{
		{"a file matched by a glob", []string{"web/bridge/factory_*.go"}, []string{"web/bridge/factory_recovery.go"}, true},
		{"a file not matched by a glob", []string{"web/bridge/factory_*.go"}, []string{"web/bridge/recovery.go"}, false},
		{"a file under a prefix", []string{"web/bridge/**"}, []string{"web/bridge/factory_recovery.go"}, true},
		{"a file outside a prefix", []string{"web/bridge/**"}, []string{"app/lib/src/ui/floor/floor_model.dart"}, false},
		{"two overlapping prefixes", []string{"web/**"}, []string{"web/bridge/**"}, true},
		{"two disjoint prefixes", []string{"web/**"}, []string{"app/lib/**"}, false},
		{"a prefix nested under another", []string{"app/lib/src/ui/floor/**"}, []string{"app/lib/src/ui/**"}, true},
		{"a glob in a prefix covers a nested directory prefix", []string{"web/*/**"}, []string{"web/bridge/sub/**"}, true},
		{"a glob in a prefix covers a nested file", []string{"web/*/**"}, []string{"web/bridge/sub/x.go"}, true},
		{"a glob in a prefix misses another top directory", []string{"web/*/**"}, []string{"app/lib/sub/**"}, false},
		{"a glob in a middle prefix segment covers a nested directory prefix", []string{"web/*/sub/**"}, []string{"web/bridge/sub/**"}, true},
		{"a glob in a middle prefix segment covers a nested file", []string{"web/*/sub/**"}, []string{"web/bridge/sub/x.go"}, true},
		{"a glob in a middle prefix segment misses a sibling directory", []string{"web/*/sub/**"}, []string{"web/bridge/other/**"}, false},
		{"a leading glob segment in a prefix covers a literal top directory", []string{"*/bridge/**"}, []string{"web/bridge/**"}, true},
		{"a leading glob segment in a prefix misses another literal directory", []string{"*/bridge/**"}, []string{"app/lib/**"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := factoryPathsOverlap(tc.a, tc.b); got != tc.want {
				t.Fatalf("factoryPathsOverlap(%v, %v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
			if got := factoryPathsOverlap(tc.b, tc.a); got != tc.want {
				t.Fatalf("factoryPathsOverlap(%v, %v) = %v, want %v (the check is symmetric)", tc.b, tc.a, got, tc.want)
			}
		})
	}
}

// TestPathLeasesOverlapMidDoubleWildcardConservative: a mid-path "**"
// cannot be shown disjoint whatever it is compared with, so overlap answers
// true rather than letting overlapping work through.
func TestPathLeasesOverlapMidDoubleWildcardConservative(t *testing.T) {
	for _, tc := range []struct {
		name string
		a, b []string
	}{
		{"a mid-path ** against a sibling file", []string{"web/**/x.go"}, []string{"web/bridge/sub/y.go"}},
		{"a mid-path ** against an unrelated tree", []string{"web/**/x.go"}, []string{"app/lib/sub/y.go"}},
		{"a mid-path ** prefix against a deeper tree", []string{"web/**/x/**"}, []string{"web/bridge/sub/y.go"}},
		{"a mid-path ** in both patterns", []string{"web/**/x.go"}, []string{"web/**/y.go"}},
		{"a bare leading ** against a file", []string{"**/x.go"}, []string{"app/lib/sub/y.go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !factoryPathsOverlap(tc.a, tc.b) {
				t.Fatalf("factoryPathsOverlap(%v, %v) = false, want true (conservative)", tc.a, tc.b)
			}
			if !factoryPathsOverlap(tc.b, tc.a) {
				t.Fatalf("factoryPathsOverlap(%v, %v) = false, want true (the check is symmetric)", tc.b, tc.a)
			}
		})
	}
	// The pattern-level entry stays conservative too when a caller hands it an
	// unnormalized mid-path "**" directly.
	if !factoryPathPatternsOverlap("web/**/x.go", "app/lib/sub/y.go") {
		t.Fatal("factoryPathPatternsOverlap answered disjoint for a mid-path **")
	}
	// A trailing "/**" is still a directory prefix and can be shown disjoint.
	if factoryPathPatternsOverlap("web/**", "app/lib/**") {
		t.Fatal("factoryPathPatternsOverlap overlapped two disjoint trailing prefixes")
	}
}

// TestPathLeasesDisjointAllowed: two files in one package, two sibling
// directories, and a glob that matches neither side are all disjoint.
func TestPathLeasesDisjointAllowed(t *testing.T) {
	for _, tc := range []struct {
		name string
		a, b []string
	}{
		{"two files in one package", []string{"web/bridge/factory_recovery.go"}, []string{"web/bridge/factory_http.go"}},
		{"two sibling directories", []string{"app/lib/src/ui/floor/**"}, []string{"app/lib/src/ui/home/**"}},
		{"a glob the other does not match", []string{"web/bridge/factory_*.go"}, []string{"web/bridge/recovery.go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if factoryPathsOverlap(tc.a, tc.b) {
				t.Fatalf("factoryPathsOverlap(%v, %v) overlapped, want disjoint", tc.a, tc.b)
			}
		})
	}
}

// TestPathLeasesNormalizeAndRejectTraversal: paths are normalized to
// repository-relative POSIX paths, sorted and de-duplicated, and an absolute
// path or one that climbs out of the repository is refused.
func TestPathLeasesNormalizeAndRejectTraversal(t *testing.T) {
	got, err := factoryNormalizeTouches([]string{
		"./web//bridge/./factory_recovery.go",
		"web/bridge/**",
		"web/bridge/factory_recovery.go",
	})
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	want := []string{"web/bridge/**", "web/bridge/factory_recovery.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("normalized = %v, want %v", got, want)
	}
	for _, bad := range []string{
		"/web/bridge/factory_recovery.go",
		"../outside.go",
		"web/../../outside.go",
		"web/bridge/../factory_http.go",
		"",
		"web/bridge/[",
		"web/**/x.go",
		"web/**/x/**",
		"**/x.go",
	} {
		t.Run("reject "+bad, func(t *testing.T) {
			if _, err := factoryNormalizeTouches([]string{bad}); err == nil {
				t.Fatalf("factoryNormalizeTouches accepted %q", bad)
			}
		})
	}
	// Intake refuses the same traversal on a draft's configuration.
	req := factoryReq()
	req.Config.Touches = []string{"web/../outside.go"}
	if err := factoryNormalize(&req); err == nil {
		t.Fatal("factoryNormalize accepted a traversal in touches")
	}
	req = factoryReq()
	req.Config.Touches = []string{"./web//bridge/./factory_recovery.go"}
	if err := factoryNormalize(&req); err != nil {
		t.Fatalf("factoryNormalize refused an ordinary touch: %v", err)
	}
	if !reflect.DeepEqual(req.Config.Touches, []string{"web/bridge/factory_recovery.go"}) {
		t.Fatalf("normalized touches = %v, want [web/bridge/factory_recovery.go]", req.Config.Touches)
	}
}

// pathLeaseRig is a two-lane factory with a holder item actively mutating and
// a queued peer joined to it by a not-alongside edge. Each item carries the
// path set the test gives it.
func pathLeaseRig(t *testing.T, holderShape, peerShape func(*FactoryItem)) (*laneRig, FactoryItem, FactoryItem) {
	t.Helper()
	r := newLaneRig(t, 2)
	holder := scheduleFixture(t, r.c, r.s, "holder", r.clock.advance(time.Minute), func(dst *FactoryItem) {
		scheduleUncertain(dst)
		holderShape(dst)
	})
	peer := scheduleFixture(t, r.c, r.s, "peer", r.clock.advance(time.Minute), peerShape)
	r.notAlongside(peer.ID, holder.ID)
	return r, holder, peer
}

func touchesShape(globs ...string) func(*FactoryItem) {
	return func(dst *FactoryItem) {
		dst.Draft.Config.Touches = globs
	}
}

func observedShape(touched ...string) func(*FactoryItem) {
	return func(dst *FactoryItem) {
		// Round 1's review observed the paths these are, the way
		// CompleteFactoryEffect journals a review's changed paths.
		dst.Effects = append(dst.Effects, FactoryEffect{
			ID: "review-" + dst.ID, Kind: "review", Status: "completed",
			WorkerRole: "reviewer", Round: 1, ApprovalRevision: 1,
			Outcome: &FactoryOutcome{EffectID: "review-" + dst.ID, Confirmed: true, ChangedPaths: touched},
		})
	}
}

// TestNotAlongsideDisjointTouchesRunConcurrently: two not-alongside items
// that declare disjoint touched paths share the lanes instead of serializing.
func TestNotAlongsideDisjointTouchesRunConcurrently(t *testing.T) {
	r, holder, peer := pathLeaseRig(t,
		touchesShape("web/bridge/factory_recovery.go"),
		touchesShape("web/bridge/factory_http.go"))
	q := r.c.newQueueContext()
	if got := q.notAlongsideLaneHeld(peer.ID); got != "" {
		t.Fatalf("disjoint touches blocked on %q, want none", got)
	}
	if on := q.notAlongsideBlocked(peer); len(on) != 0 {
		t.Fatalf("disjoint touches blocked on %v, want none", on)
	}
	if got := r.c.factoryNotAlongsideLaneHeld(peer.ID); got != "" {
		t.Fatalf("controller blocked disjoint touches on %q, want none", got)
	}
	r.tick()
	if !r.holdsLive(peer.ID) {
		t.Fatalf("the disjoint peer did not start beside %s: %+v", holder.ID, r.get(peer.ID))
	}
}

// TestNotAlongsideOverlappingTouchesSerialize: two not-alongside items whose
// leases overlap serialize, and the queue names the conflicting paths.
func TestNotAlongsideOverlappingTouchesSerialize(t *testing.T) {
	assertSerialized := func(t *testing.T, r *laneRig, holder, peer FactoryItem, wantPaths []string) {
		t.Helper()
		q := r.c.newQueueContext()
		if got := q.notAlongsideLaneHeld(peer.ID); got != holder.ID {
			t.Fatalf("overlapping leases blocked on %q, want %s", got, holder.ID)
		}
		if got := r.c.factoryNotAlongsideLaneHeld(peer.ID); got != holder.ID {
			t.Fatalf("controller blocked overlapping leases on %q, want %s", got, holder.ID)
		}
		r.tick()
		if r.holdsLive(peer.ID) {
			t.Fatalf("the overlapping peer started beside %s: %+v", holder.ID, r.get(peer.ID))
		}
		entry := r.queueEntryOf(peer.ID)
		if entry.Waiting != "not_alongside" || len(entry.On) != 1 || entry.On[0] != holder.ID {
			t.Fatalf("queue entry = %+v, want not_alongside on %s", entry, holder.ID)
		}
		if !reflect.DeepEqual(entry.OnPaths, wantPaths) {
			t.Fatalf("conflicting paths = %v, want %v", entry.OnPaths, wantPaths)
		}
	}

	t.Run("declared globs overlap", func(t *testing.T) {
		r, holder, peer := pathLeaseRig(t,
			touchesShape("web/bridge/factory_recovery.go"),
			touchesShape("web/bridge/**"))
		assertSerialized(t, r, holder, peer, []string{"web/bridge/**", "web/bridge/factory_recovery.go"})
	})

	t.Run("observed changed paths overlap", func(t *testing.T) {
		r, holder, peer := pathLeaseRig(t,
			observedShape("web/bridge/factory_recovery.go"),
			touchesShape("web/bridge/**"))
		assertSerialized(t, r, holder, peer, []string{"web/bridge/**", "web/bridge/factory_recovery.go"})
	})
}

// TestNotAlongsideMissingTouchesFallsBackToItemLevel: when either item has no
// path set at all, the not-alongside edge serializes the pair as it always did.
func TestNotAlongsideMissingTouchesFallsBackToItemLevel(t *testing.T) {
	for _, tc := range []struct {
		name         string
		holder, peer func(*FactoryItem)
	}{
		{"neither item has paths", func(*FactoryItem) {}, func(*FactoryItem) {}},
		{"only the holder has paths", touchesShape("web/bridge/factory_recovery.go"), func(*FactoryItem) {}},
		{"only the peer has paths", func(*FactoryItem) {}, touchesShape("web/bridge/factory_http.go")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, holder, peer := pathLeaseRig(t, tc.holder, tc.peer)
			r.tick()
			if r.holdsLive(peer.ID) {
				t.Fatalf("the peer started although the pair has no path set to compare: %+v", r.get(peer.ID))
			}
			entry := r.queueEntryOf(peer.ID)
			if entry.Waiting != "not_alongside" || len(entry.On) != 1 || entry.On[0] != holder.ID {
				t.Fatalf("queue entry = %+v, want not_alongside on %s", entry, holder.ID)
			}
			if len(entry.OnPaths) != 0 {
				t.Fatalf("item-level fallback named conflicting paths %v, want none", entry.OnPaths)
			}
			r.release(holder.ID)
			r.tick()
			if !r.holdsLive(peer.ID) {
				t.Fatalf("the peer did not start once %s let go: %+v", holder.ID, r.get(peer.ID))
			}
		})
	}
}
