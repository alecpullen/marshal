package bridge

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// factoryNormalizeTouches normalizes an item's touched path globs to repository-
// relative POSIX paths, sorted and de-duplicated. It is called where a draft is
// made (factoryNormalize), so a traversal or an absolute path is refused on
// intake rather than stored for a lease to trust. A nil list stays nil, so a
// draft that declares no touches keeps the bytes it always wrote.
func factoryNormalizeTouches(touches []string) ([]string, error) {
	if touches == nil {
		return nil, nil
	}
	out := make([]string, 0, len(touches))
	seen := make(map[string]bool, len(touches))
	for _, raw := range touches {
		cleaned, err := factoryNormalizeTouch(raw)
		if err != nil {
			return nil, err
		}
		if seen[cleaned] {
			continue
		}
		seen[cleaned] = true
		out = append(out, cleaned)
	}
	sort.Strings(out)
	return out, nil
}

// factoryNormalizeTouch normalizes one touched path glob. A path that is
// absolute, holds a ".." segment, or is not a valid glob (path.Match's own
// syntax, per segment) is refused: a lease never trusts a pattern that would
// leave the repository or match nothing silently.
func factoryNormalizeTouch(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("a touch names no path")
	}
	if strings.Contains(trimmed, "\\") {
		return "", fmt.Errorf("touch %q is not a slash-separated repository path", raw)
	}
	if path.IsAbs(trimmed) {
		return "", fmt.Errorf("touch %q is absolute", raw)
	}
	for _, segment := range strings.Split(trimmed, "/") {
		if segment == ".." {
			return "", fmt.Errorf("touch %q leaves the repository", raw)
		}
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == "" || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("touch %q names no path in the repository", raw)
	}
	segments := strings.Split(cleaned, "/")
	for n, segment := range segments {
		if segment == "**" {
			if n == len(segments)-1 {
				// A trailing "/**" is a directory prefix, matched by prefix
				// rather than path.Match.
				continue
			}
			return "", fmt.Errorf("touch %q has a \"**\" segment before the end; only a trailing \"/**\" is a directory prefix", raw)
		}
		if _, err := path.Match(segment, ""); err != nil {
			return "", fmt.Errorf("touch %q is not a valid glob: %v", raw, err)
		}
	}
	return cleaned, nil
}

// factoryPathsOverlap reports whether any pattern in a overlaps any pattern in
// b. It uses stdlib path only: exact paths, a "dir/**" prefix, and path.Match
// per segment. The check is conservative: two globs in one segment are taken
// to overlap rather than proven disjoint.
func factoryPathsOverlap(a, b []string) bool {
	for _, rawA := range a {
		p, err := factoryNormalizeTouch(rawA)
		if err != nil {
			// A pattern that cannot be read cannot be shown disjoint, so it
			// overlaps conservatively.
			return true
		}
		for _, rawB := range b {
			q, err := factoryNormalizeTouch(rawB)
			if err != nil {
				return true
			}
			if factoryPathPatternsOverlap(p, q) {
				return true
			}
		}
	}
	return false
}

// factoryPathPatternsOverlap reports whether two normalized path patterns can
// match one repository-relative path.
func factoryPathPatternsOverlap(p, q string) bool {
	if p == q {
		return true
	}
	if factoryPathHasMidDoubleWildcard(p) || factoryPathHasMidDoubleWildcard(q) {
		// A "**" that is not a trailing directory prefix cannot be compared
		// segment by segment; treat the pair as overlapping conservatively.
		return true
	}
	if prefix, ok := factoryPathPrefix(p); ok {
		return factoryPathMatchesUnder(q, prefix)
	}
	if prefix, ok := factoryPathPrefix(q); ok {
		return factoryPathMatchesUnder(p, prefix)
	}
	ps, qs := strings.Split(p, "/"), strings.Split(q, "/")
	if len(ps) != len(qs) {
		return false
	}
	for n := range ps {
		if !factoryPathSegmentsOverlap(ps[n], qs[n]) {
			return false
		}
	}
	return true
}

// factoryPathPrefix answers the directory a pattern's trailing "/**" names, or
// "" when the pattern reaches the repository root that way.
func factoryPathPrefix(pattern string) (string, bool) {
	if pattern == "**" {
		return "", true
	}
	prefix, ok := strings.CutSuffix(pattern, "/**")
	return prefix, ok
}

// factoryPathMatchesUnder reports whether pattern can match a path under the
// directory prefix.
func factoryPathMatchesUnder(pattern, prefix string) bool {
	if prefix == "" {
		return true
	}
	if other, ok := factoryPathPrefix(pattern); ok {
		return factoryPathPrefixesOverlap(prefix, other)
	}
	ps, qs := strings.Split(pattern, "/"), strings.Split(prefix, "/")
	if len(ps) <= len(qs) {
		// A path under prefix has more segments than prefix, so a pattern
		// with no room for them cannot match one.
		return false
	}
	for n := range qs {
		if !factoryPathSegmentsOverlap(ps[n], qs[n]) {
			return false
		}
	}
	return true
}

// factoryPathPrefixesOverlap reports whether two directory prefixes name
// nested or equal directories. Prefix segments are compared with
// factoryPathSegmentsOverlap, so a glob segment in one prefix ("web/*")
// covers a literal directory under it ("web/bridge/sub").
func factoryPathPrefixesOverlap(a, b string) bool {
	if a == "" || b == "" {
		return true
	}
	if factoryPathHasDoubleWildcard(a) || factoryPathHasDoubleWildcard(b) {
		// A prefix cannot be compared segment by segment if it still holds a
		// "**" segment, so the pair overlaps conservatively.
		return true
	}
	as, bs := strings.Split(a, "/"), strings.Split(b, "/")
	if len(as) > len(bs) {
		as, bs = bs, as
	}
	for n := range as {
		if !factoryPathSegmentsOverlap(as[n], bs[n]) {
			return false
		}
	}
	return true
}

// factoryPathSegmentsOverlap reports whether two path segments can match one
// segment's text.
func factoryPathSegmentsOverlap(a, b string) bool {
	if a == b {
		return true
	}
	if !factorySegmentIsGlob(a) {
		ok, err := path.Match(b, a)
		return err == nil && ok
	}
	if !factorySegmentIsGlob(b) {
		ok, err := path.Match(a, b)
		return err == nil && ok
	}
	return true
}

// factorySegmentIsGlob reports whether a path segment holds a wildcard.
func factorySegmentIsGlob(segment string) bool {
	return strings.ContainsAny(segment, "*?[")
}

// factoryPathHasMidDoubleWildcard reports whether a pattern holds a "**"
// segment before its last one. A trailing "/**" is a directory prefix;
// a "**" anywhere else cannot be matched segment by segment, so overlap
// treats it conservatively rather than guessing.
func factoryPathHasMidDoubleWildcard(pattern string) bool {
	segments := strings.Split(pattern, "/")
	for n, segment := range segments {
		if segment == "**" && n != len(segments)-1 {
			return true
		}
	}
	return false
}

// factoryPathHasDoubleWildcard reports whether a pattern or directory prefix
// holds any "**" segment. A prefix never legitimately holds one, so a caller
// that passes one gets the conservative answer.
func factoryPathHasDoubleWildcard(pattern string) bool {
	for _, segment := range strings.Split(pattern, "/") {
		if segment == "**" {
			return true
		}
	}
	return false
}

// factoryItemPathLeases returns the normalized path set an item is leased on:
// the paths and globs its draft declares it touches, plus the paths the
// latest round's effects observed changed. A path that cannot be normalized is
// left out; an item with no readable path is one with no path set.
func factoryItemPathLeases(i FactoryItem) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(i.Draft.Config.Touches))
	add := func(raw string) {
		cleaned, err := factoryNormalizeTouch(raw)
		if err != nil || seen[cleaned] {
			return
		}
		seen[cleaned] = true
		out = append(out, cleaned)
	}
	for _, raw := range i.Draft.Config.Touches {
		add(raw)
	}
	if n := len(i.Rounds); n > 0 {
		round := i.Rounds[n-1].Number
		for _, e := range i.Effects {
			if e.Round != round || e.Outcome == nil {
				continue
			}
			for _, raw := range e.Outcome.ChangedPaths {
				add(raw)
			}
		}
	}
	sort.Strings(out)
	return out
}

// factoryPathLeasesConflict reports whether two not-alongside items conflict
// under their path leases. When both carry a path set, they conflict only when
// the sets overlap. An item with no path set falls back to the item-level
// serialization the not-alongside edge always had.
func factoryPathLeasesConflict(self, other FactoryItem) bool {
	a, b := factoryItemPathLeases(self), factoryItemPathLeases(other)
	if len(a) == 0 || len(b) == 0 {
		return true
	}
	return factoryPathsOverlap(a, b)
}

// factoryPathConflicts returns the sorted path patterns from either side that
// overlap a pattern on the other side. Two sets with no overlap answer nil.
func factoryPathConflicts(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(paths []string, other []string) {
		for _, p := range paths {
			if seen[p] || !factoryPathsOverlap([]string{p}, other) {
				continue
			}
			seen[p] = true
			out = append(out, p)
		}
	}
	add(a, b)
	add(b, a)
	sort.Strings(out)
	return out
}
