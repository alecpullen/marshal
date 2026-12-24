package native

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"marshal/internal/repo"
	"marshal/internal/tools/registry"
)

const defaultSearchMaxResults = 50

// hardSearchMaxResults is a var (not a const) so tests can lower it and
// exercise the capped-results notice without generating 200 matches.
var hardSearchMaxResults = 200

// lineMatcher reports whether a single line of text is a search hit. It is
// either a substring check or a compiled RE2 regexp, built by repoSearchTool.
type lineMatcher func(line string) bool

type repoSearchArgs struct {
	Query      string `json:"query"`
	Path       string `json:"path"`
	MaxResults int    `json:"max_results"`
	Mode       string `json:"mode"`
	Include    string `json:"include"`
	Context    int    `json:"context"`
}

func (t *toolSet) repoSearchTool() registry.Tool {
	tool := registry.Tool{
		Name:        "repo.search",
		Description: "Search workspace files for matching lines. Default mode=auto: bare words do a case-sensitive substring match, pattern-shaped queries are compiled as RE2. context adds 0-3 surrounding lines; results cap at 200 with guidance. Use symbols for declarations; use file.read for whole files.",
		Schema: json.RawMessage(`{"type":"object","properties":{"query":{"type":"string"},"path":{"type":"string","description":` +
			t.pathDescription("directory or file to search, relative to the workspace") +
			`},"max_results":{"type":"integer"},"mode":{"type":"string","enum":["auto","substring","regex"]},"include":{"type":"string","description":"glob matched against the path from the workspace root, also when path narrows the search; ** matches any number of folders. Examples: *.go, app/**/*.dart, internal/app"},"context":{"type":"integer"}},"required":["query"],"additionalProperties":false}`),
		Risk: registry.RiskReadOnly,
	}
	tool.ResolvePath = t.resolveReadOnlyPathFunc
	tool.Handler = func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		args, err := decodeArgs[repoSearchArgs](tool, call.Args)
		if err != nil {
			return registry.ToolResult{}, err
		}

		if args.Query == "" {
			return registry.ToolResult{}, fmt.Errorf("repo.search query is required")
		}

		limit := args.MaxResults
		if limit <= 0 {
			limit = defaultSearchMaxResults
		}
		if limit > hardSearchMaxResults {
			limit = hardSearchMaxResults
		}

		var match lineMatcher
		actualMode := "substring"
		switch args.Mode {
		case "", "auto":
			// Auto: treat pattern-shaped queries as RE2 when they compile,
			// otherwise fall back to a literal substring match. A query that
			// looks like a regex but does not compile is a soft error: fall
			// back silently rather than failing the call.
			if re, err := regexp.Compile(args.Query); err == nil && looksLikeRegex(args.Query) {
				match = re.MatchString
				actualMode = "regex"
			} else {
				query := args.Query
				match = func(line string) bool { return strings.Contains(line, query) }
				actualMode = "substring"
			}
		case "substring":
			query := args.Query
			match = func(line string) bool { return strings.Contains(line, query) }
			actualMode = "substring"
		case "regex":
			re, err := regexp.Compile(args.Query)
			if err != nil {
				return registry.ToolResult{}, fmt.Errorf("repo.search invalid regex %q: %w", args.Query, err)
			}
			match = re.MatchString
			actualMode = "regex"
		default:
			return registry.ToolResult{}, fmt.Errorf("repo.search mode must be auto|substring|regex, got %q", args.Mode)
		}

		// Out-of-range context is clamped into the supported [0, 3] window
		// rather than erroring: postmortems showed agents repeatedly re-issuing
		// the same over-cap call after the hard error, so the call now succeeds
		// and a context_clamped notice carries the remediation instead.
		var clampNotice *registry.ToolNotice
		if args.Context < 0 || args.Context > 3 {
			requested := args.Context
			clamped := requested
			if clamped < 0 {
				clamped = 0
			} else {
				clamped = 3
			}
			args.Context = clamped
			footer := fmt.Sprintf("context clamped to %d (requested %d)", clamped, requested)
			clampNotice = &registry.ToolNotice{
				Kind: registry.NoticeContextClamped,
				Text: footer,
				Data: map[string]any{"requested_context": requested, "clamped_context": clamped},
			}
		}
		if args.Include != "" {
			if err := validateInclude(args.Include); err != nil {
				return registry.ToolResult{}, fmt.Errorf("repo.search invalid include glob %q: %w", args.Include, err)
			}
		}

		start := t.activeRoot()
		if args.Path != "" {
			start, err = t.resolveReadToolPath(args.Path)
			if err != nil {
				return registry.ToolResult{}, err
			}
		}

		matches, capped, walkErrs, symlinksSkipped, includeFiles, err := t.searchFiles(ctx, start, match, args.Include, args.Context, limit)
		if err != nil {
			return registry.ToolResult{}, err
		}

		content := limitOutput(strings.Join(matches, "\n"), t.maxOutputBytes)
		summary := fmt.Sprintf("found %d matches", len(matches))
		if capped {
			summary += " (capped)"
		}
		if len(walkErrs) > 0 {
			summary += fmt.Sprintf(", %d walk errors", len(walkErrs))
		}
		// Echo the chosen mode only when the caller left it to auto; explicit
		// modes need no explanation.
		if args.Mode == "" || args.Mode == "auto" {
			summary += fmt.Sprintf(" (mode: %s)", actualMode)
		}

		notice := clampNotice
		if len(matches) == 0 {
			// Zero matches: coach the caller toward the other mode when the
			// query shape suggests they picked the wrong one. A plain literal
			// zero-match gets no footer and no notice.
			footer := ""
			switch {
			case args.Include != "" && includeFiles == 0:
				footer = fmt.Sprintf(`no matches; no file matches include %q`, args.Include)
			case actualMode == "substring" && looksLikeRegex(args.Query):
				footer = `no matches; query looks like a regex — retry with mode:"regex"`
			case actualMode == "regex":
				footer = `no matches; regex matched nothing — check escaping or try mode:"substring"`
				// A query like `func (m Model) Update` is a valid regex whose
				// parentheses are groups, so it matches nothing even though the
				// literal line exists. Probe the literal text and name the hit
				// count: a vague "try substring" is what the model ignored
				// before it fled to shell grep.
				if args.Query != "" {
					literal := args.Query
					litMatch := func(line string) bool { return strings.Contains(line, literal) }
					if litHits, litCapped, _, _, _, lerr := t.searchFiles(ctx, start, litMatch, args.Include, 0, hardSearchMaxResults); lerr == nil && len(litHits) > 0 {
						if litCapped {
							footer = fmt.Sprintf(`no matches; regex matched nothing, but the literal text matches at least %d line(s) — retry with mode:"substring"`, len(litHits))
						} else {
							footer = fmt.Sprintf(`no matches; regex matched nothing, but the literal text matches %d line(s) — retry with mode:"substring"`, len(litHits))
						}
					}
				}
			}
			// A subtree made of symlinks (a worktree's seeded .docs-archive is a
			// real directory holding one link per entry) yields zero matches
			// without any error, because the walk deliberately does not follow
			// symlinks. Say so, or a model concludes the content is absent.
			if footer == "" && symlinksSkipped > 0 {
				footer = fmt.Sprintf("no matches; %d symlinked path(s) were skipped (the search walk does not follow symlinks) — search the link target's real path instead", symlinksSkipped)
			}
			if footer != "" {
				if content == "" {
					content = footer
				} else {
					content += "\n" + footer
				}
				notice = &registry.ToolNotice{
					Kind: registry.NoticeZeroMatchCoach,
					Text: footer,
					Data: map[string]any{"query": args.Query, "mode": actualMode},
				}
				if clampNotice != nil {
					content += "\n" + clampNotice.Text
				}
			} else if clampNotice != nil {
				// Zero matches with no coaching footer: the clamp notice is the
				// only signal, so surface its footer in Content too.
				if content == "" {
					content = clampNotice.Text
				} else {
					content += "\n" + clampNotice.Text
				}
			}
		} else if capped {
			footer := fmt.Sprintf("result capped at %d matches; narrow with path/include or a more specific query", limit)
			if content == "" {
				content = footer
			} else {
				content += "\n" + footer
			}
			notice = &registry.ToolNotice{
				Kind: registry.NoticeCappedResults,
				Text: footer,
				Data: map[string]any{"limit": limit},
			}
			if clampNotice != nil {
				content += "\n" + clampNotice.Text
			}
		}

		if notice == clampNotice && clampNotice != nil && !strings.Contains(content, clampNotice.Text) {
			// Clamped but neither zero-match nor capped: the footer has not been
			// added to Content yet. The containment check guards the composed
			// branches above against double-appending.
			if content == "" {
				content = clampNotice.Text
			} else {
				content += "\n" + clampNotice.Text
			}
		}
		return registry.ToolResult{Summary: summary, Content: content, Notice: notice}, nil
	}
	return tool
}

// looksLikeRegex reports whether q contains any RE2 metacharacter. Auto mode
// uses it to guess whether the caller meant a pattern or a literal string.
func looksLikeRegex(q string) bool {
	return strings.ContainsAny(q, `[]{}()\\^$|*+?.`)
}

// cleanIncludePattern drops a leading "./" and trailing "/", and collapses
// runs of "**" so a pattern of many cannot take exponential time to match.
func cleanIncludePattern(pattern string) string {
	for strings.HasPrefix(pattern, "./") {
		pattern = pattern[2:]
	}
	pattern = strings.TrimRight(pattern, "/")
	if pattern == "" {
		return ""
	}
	parts := strings.Split(pattern, "/")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		part = collapseIncludeStars(part)
		if part == "**" && len(out) > 0 && out[len(out)-1] == "**" {
			continue
		}
		out = append(out, part)
	}
	return strings.Join(out, "/")
}

// collapseIncludeStars turns a segment made only of stars into "**" and a run
// of stars inside a longer segment into one "*".
func collapseIncludeStars(segment string) string {
	if len(segment) >= 2 && strings.Trim(segment, "*") == "" {
		return "**"
	}
	var b strings.Builder
	prevStar := false
	for _, r := range segment {
		if r == '*' {
			if prevStar {
				continue
			}
			prevStar = true
		} else {
			prevStar = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

// validateInclude refuses a malformed include glob segment by segment, so a
// bad pattern still fails with the same message the old path.Match check gave.
func validateInclude(pattern string) error {
	cleaned := cleanIncludePattern(pattern)
	if cleaned == "" {
		return nil
	}
	for _, segment := range strings.Split(cleaned, "/") {
		if _, err := path.Match(segment, ""); err != nil {
			return err
		}
	}
	return nil
}

// matchInclude reports whether rel (a slash-separated workspace-relative
// path) matches the include pattern. It tries the whole path segment by
// segment (where "**" stands for any number of segments, none included), then
// the base name when the pattern has no "/", then the pattern as a folder
// holding the file when it has no glob character.
func matchInclude(pattern, rel string) (bool, error) {
	cleaned := cleanIncludePattern(pattern)
	if cleaned == "" {
		return true, nil
	}
	if err := validateInclude(cleaned); err != nil {
		return false, err
	}
	if matchIncludeSegments(strings.Split(cleaned, "/"), strings.Split(rel, "/")) {
		return true, nil
	}
	if !strings.Contains(cleaned, "/") {
		if ok, err := path.Match(cleaned, path.Base(rel)); ok || err != nil {
			return ok, err
		}
	}
	if !strings.ContainsAny(cleaned, `*?[\\`) {
		if strings.HasPrefix(rel, cleaned+"/") {
			return true, nil
		}
	}
	return false, nil
}

// matchIncludeSegments matches a pattern's segments against a path's segments,
// where a "**" pattern segment consumes any number of path segments, none
// included.
func matchIncludeSegments(patterns, parts []string) bool {
	m, n := len(patterns), len(parts)
	match := make([][]bool, m+1)
	for i := range match {
		match[i] = make([]bool, n+1)
	}
	match[0][0] = true
	for i := 0; i <= m; i++ {
		for j := 0; j <= n; j++ {
			if !match[i][j] || i == m {
				continue
			}
			if patterns[i] == "**" {
				match[i+1][j] = true
				if j < n {
					match[i][j+1] = true
				}
				continue
			}
			if j < n {
				if ok, _ := path.Match(patterns[i], parts[j]); ok {
					match[i+1][j+1] = true
				}
			}
		}
	}
	return match[m][n]
}

func (t *toolSet) searchFiles(ctx context.Context, start string, match lineMatcher, include string, ctxLines int, limit int) ([]string, bool, []error, int, int, error) {
	var walkErrs []error
	var matches []string
	matchCount := 0
	capped := false
	symlinksSkipped := 0
	includeFiles := 0

	// Anchor gitignore rules at the workspace root when the search is scoped
	// to a subdirectory, so root-level patterns like "*.log" still apply.
	workspaceRoot := t.activeRoot()
	if resolved, err := filepath.EvalSymlinks(workspaceRoot); err == nil {
		workspaceRoot = resolved
	}
	gitignoreRoot := start
	if rel, err := filepath.Rel(workspaceRoot, start); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		gitignoreRoot = workspaceRoot
	}

	// Load the root .gitignore that anchors the stack for this walk.
	rootGitignore, rootGiErr := repo.LoadGitignore(filepath.Join(gitignoreRoot, ".gitignore"))
	if rootGiErr != nil {
		walkErrs = append(walkErrs, fmt.Errorf("gitignore %s: %w", filepath.Join(gitignoreRoot, ".gitignore"), rootGiErr))
	}
	stack := repo.NewGitignoreStack(rootGitignore)

	err := filepath.WalkDir(start, func(path string, entry fs.DirEntry, walkErr error) error {
		// Collect walk errors instead of swallowing them.
		if walkErr != nil {
			walkErrs = append(walkErrs, fmt.Errorf("%s: %w", path, walkErr))
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		// Short-circuit once the cap is reached.
		if matchCount >= limit {
			return filepath.SkipAll
		}
		// The path argument may name a single file. WalkDir visits that file
		// as the root entry too, so only a root *directory* is skipped here:
		// returning early for every root entry made an explicit file path
		// answer "found 0 matches" even when the queried lines were in the
		// file the caller had just read (search.go's own docstring promises
		// "directory or file").
		if isRoot := path == start; isRoot {
			if entry.IsDir() {
				return nil
			}
			// An explicitly named file is an explicit instruction, so the
			// walk's filters do not apply to it: a .gitignore pattern, the
			// .gitignore-name rule, and the symlink refusal would each turn
			// the request into a silent "found 0 matches". searchFile
			// resolves a symlink target and reports the workspace-relative
			// path, and the include glob still filters it.
			if entry.Type().IsRegular() || entry.Type()&os.ModeSymlink != 0 {
				fileLines, n, includeOK := t.searchFile(path, match, include, ctxLines, limit-matchCount)
				if include != "" && includeOK {
					includeFiles++
				}
				matches = append(matches, fileLines...)
				matchCount += n
				if matchCount >= limit {
					capped = true
				}
			}
			return nil
		}

		// Skip all symlinks — WalkDir does not follow directory symlinks on
		// most platforms, but this explicit check is an extra
		// defense so we never accidentally descend into or read a symlink.
		if entry.Type()&os.ModeSymlink != 0 {
			symlinksSkipped++
			return nil
		}

		rel, relErr := filepath.Rel(start, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)

		// Path relative to the gitignore root for stack operations.
		giRel, giRelErr := filepath.Rel(gitignoreRoot, path)
		if giRelErr != nil {
			return nil
		}
		giRel = filepath.ToSlash(giRel)

		// Never search inside .gitignore files themselves, matching scanner
		// semantics. Skip the file before applying include/gitignore checks.
		if filepath.Base(rel) == ".gitignore" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		// Check gitignore
		if stack != nil && stack.Match(giRel, entry.IsDir()) {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		if entry.IsDir() {
			if repo.IsDefaultIgnoredDir(entry.Name()) && path != start {
				return filepath.SkipDir
			}
			// Push per-directory .gitignore, using the gitignore-relative path.
			stack.PopTo(giRel)
			giPath := filepath.Join(gitignoreRoot, giRel, ".gitignore")
			if gi, giErr := repo.LoadGitignore(giPath); giErr != nil {
				walkErrs = append(walkErrs, fmt.Errorf("gitignore %s: %w", giPath, giErr))
			} else if gi.Patterns() > 0 {
				stack.Push(giRel, gi)
			}
			return nil
		}
		if entry.Type().IsRegular() {
			fileLines, n, includeOK := t.searchFile(path, match, include, ctxLines, limit-matchCount)
			if include != "" && includeOK {
				includeFiles++
			}
			matches = append(matches, fileLines...)
			matchCount += n
			if matchCount >= limit {
				capped = true
			}
		}
		return nil
	})
	if errors.Is(err, filepath.SkipAll) {
		err = nil
	}
	if err != nil {
		return nil, false, walkErrs, 0, 0, err
	}

	return matches, capped, walkErrs, symlinksSkipped, includeFiles, nil
}

// contextLine is a remembered pre-match line, kept so it can be emitted as
// leading context if a later match lands within ctxLines of it.
type contextLine struct {
	no   int
	text string
}

// searchFile returns the formatted lines to emit (matches as
// "rel:line:text", context as "rel-line-text") and the number of actual
// matches, which is what counts against remaining.
func (t *toolSet) searchFile(path string, match lineMatcher, include string, ctxLines int, remaining int) ([]string, int, bool) {
	if remaining <= 0 {
		return nil, 0, false
	}

	// Re-verify the file is under the workspace root (F-SEC-123).
	// This is a layered defense: the walk already skips symlinks, but
	// workspaceRel provides a second check against any path that might
	// have escaped the root (e.g. on platforms where WalkDir follows
	// directory symlinks, or for any other unforeseen traversal path).
	// Resolve the path through symlinks first so the rel computation
	// matches the resolved root that workspaceRel uses.
	resolvedPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil, 0, false
	}
	rel, err := workspaceRel(t.activeRoot(), resolvedPath)
	if err != nil {
		// System access widens reads past the workspace root, so a file
		// outside it is searched rather than skipped. Display it by its
		// absolute path so matches remain attributable. Without the flag
		// this layered defense is unchanged.
		if !t.systemAccess() {
			return nil, 0, false
		}
		rel = filepath.ToSlash(resolvedPath)
	}

	// The include pattern is checked before the size cap and open so a file
	// the pattern admits still counts as an admitted file when it is then
	// skipped as too large or unreadable.
	includeOK := true
	if include != "" {
		ok, err := matchInclude(include, rel)
		if err != nil || !ok {
			return nil, 0, false
		}
	}

	// Skip files that exceed the configurable size cap for searching.
	if t.maxSearchableFileBytes > 0 {
		if info, err := os.Stat(path); err == nil && info.Size() > t.maxSearchableFileBytes {
			return nil, 0, includeOK
		}
	}

	file, err := os.Open(path)
	if err != nil {
		return nil, 0, includeOK
	}
	defer file.Close()

	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)

	var lines []string
	matchCount := 0
	lineNo := 0
	after := 0       // trailing context lines still owed to the previous match
	emittedUpTo := 0 // highest line number already emitted (match or context)
	var prev []contextLine
	for scanner.Scan() {
		lineNo++
		line := scanner.Text()
		if match(line) {
			for _, p := range prev {
				if p.no > emittedUpTo {
					lines = append(lines, fmt.Sprintf("%s-%d-%s", rel, p.no, p.text))
				}
			}
			lines = append(lines, fmt.Sprintf("%s:%d:%s", rel, lineNo, line))
			emittedUpTo = lineNo
			matchCount++
			after = ctxLines
			if matchCount >= remaining {
				return lines, matchCount, includeOK
			}
		} else if after > 0 {
			lines = append(lines, fmt.Sprintf("%s-%d-%s", rel, lineNo, line))
			emittedUpTo = lineNo
			after--
		}
		if ctxLines > 0 {
			prev = append(prev, contextLine{no: lineNo, text: line})
			if len(prev) > ctxLines {
				prev = prev[1:]
			}
		}
	}

	return lines, matchCount, includeOK
}
