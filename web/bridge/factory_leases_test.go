package bridge

import (
	"reflect"
	"testing"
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
