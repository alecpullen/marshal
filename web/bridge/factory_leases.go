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
		if segment == "**" && n == len(segments)-1 {
			// A trailing "/**" is a directory prefix, matched by prefix
			// rather than path.Match.
			continue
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
// nested or equal directories.
func factoryPathPrefixesOverlap(a, b string) bool {
	if a == "" || b == "" {
		return true
	}
	return a == b || strings.HasPrefix(a, b+"/") || strings.HasPrefix(b, a+"/")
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
