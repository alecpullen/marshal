package skilldraft

import (
	"regexp"
	"strings"
)

var (
	// pathTokenRe matches a candidate path-shaped token: a name followed by
	// identifier, '.' and '/' bytes.
	pathTokenRe = regexp.MustCompile(`[A-Za-z0-9_][A-Za-z0-9_./-]*`)
	// identRe matches a constraint-free identifier candidate.
	identRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	// fileExtRe matches a file-name-shaped token with an extension.
	fileExtRe = regexp.MustCompile(`^.+\.([A-Za-z0-9]{1,5})$`)
)

// Seeds derives the repository searches for one run deterministically: the
// invocation topic when given, then path-shaped and identifier-shaped tokens
// from the cited turns, newest first, deduplicated, at most MaxSearches. It
// makes no model call.
func Seeds(topic string, turns []TurnCitation) []string {
	seen := make(map[string]bool)
	out := make([]string, 0, MaxSearches)
	add := func(s string) bool {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			return len(out) < MaxSearches
		}
		seen[s] = true
		out = append(out, s)
		return len(out) < MaxSearches
	}

	if topic = strings.TrimSpace(topic); topic != "" {
		if !add(topic) {
			return out
		}
	}

	// Turns are chronological oldest first; newer turns are considered first.
	for i := len(turns) - 1; i >= 0 && len(out) < MaxSearches; i-- {
		t := turns[i]
		for _, text := range []string{t.User, t.Answer} {
			var paths, idents []string
			for _, tok := range pathTokenRe.FindAllString(text, -1) {
				tok = strings.Trim(tok, ".")
				if tok == "" {
					continue
				}
				switch {
				case isPathToken(tok):
					paths = append(paths, tok)
				case isIdentToken(tok):
					idents = append(idents, tok)
				}
			}
			for _, tok := range paths {
				if !add(tok) {
					return out
				}
			}
			for _, tok := range idents {
				if !add(tok) {
					return out
				}
			}
		}
	}
	return out
}

// isPathToken reports whether tok looks like a path or a file name: it contains
// a slash or has a file extension, and it is not a URL.
func isPathToken(tok string) bool {
	if strings.Contains(tok, "://") {
		return false
	}
	if strings.Contains(tok, "/") {
		return len(tok) >= 3
	}
	return fileExtRe.MatchString(tok) && len(tok) >= 3
}

// isIdentToken reports whether tok looks like a code identifier: it is an
// identifier of at least four bytes carrying an underscore or an inner
// capital (camelCase or PascalCase), so an ordinary English word is not one.
func isIdentToken(tok string) bool {
	if len(tok) < 4 || !identRe.MatchString(tok) {
		return false
	}
	for i := 1; i < len(tok); i++ {
		if tok[i] >= 'A' && tok[i] <= 'Z' {
			return true
		}
	}
	return strings.Contains(tok, "_")
}
