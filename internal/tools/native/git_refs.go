package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"marshal/internal/tools/registry"
)

const (
	gitRefTimeout        = 30 * time.Second
	gitSearchMaxLines    = 200
	gitBranchesListLimit = 30
)

// RefTools are the read-only tools over any commit of opts.WorkspaceRoot, for
// a session that cannot run git itself. They are not part of RegisterAll.
//
//	git.branches  {"branch"?}             where branches stand
//	git.show      {"ref","path","start_line"?,"end_line"?}   one file at a commit
//	git.search    {"ref","query","path"?} fixed-text search at a commit
func RefTools(opts Options) ([]registry.Tool, error) {
	tools, err := newToolSet(opts)
	if err != nil {
		return nil, err
	}
	return []registry.Tool{
		tools.gitBranchesTool(),
		tools.gitShowTool(),
		tools.gitSearchTool(),
	}, nil
}

// gitRun runs one git command line. A non-zero exit is an answer, not a runner
// failure: it comes back in CommandResult.ExitCode. Only a failure to launch or
// finish the command (a timeout, a cancellation, a killed process) is an error.
func (t *toolSet) gitRun(ctx context.Context, command string) (CommandResult, error) {
	return t.gitRunBounded(ctx, command, 0)
}

// gitRunBounded is gitRun with an explicit capture limit in bytes; zero keeps
// the runner's default.
func (t *toolSet) gitRunBounded(ctx context.Context, command string, maxBytes int) (CommandResult, error) {
	result, err := t.runner.Run(ctx, CommandRequest{
		Command:        command,
		Dir:            t.activeRoot(),
		Timeout:        gitRefTimeout,
		MaxOutputBytes: maxBytes,
	})
	if err == nil {
		return result, nil
	}
	// A positive exit code is the command answering "no"; a cancelled context
	// killed the process group, whose exit code is -1, and a launch failure has
	// no exit code at all. Both are errors, not answers.
	if result.ExitCode > 0 && ctx.Err() == nil {
		return result, nil
	}
	return result, err
}

// refNotFoundError says the repository does not have a ref, as opposed to a git
// command that failed to run.
type refNotFoundError struct{ ref string }

func (e *refNotFoundError) Error() string {
	return fmt.Sprintf("the repository does not have %q", e.ref)
}

func isRefNotFound(err error) bool {
	var notFound *refNotFoundError
	return errors.As(err, &notFound)
}

// resolveRef answers the full commit a name stands for, or an error that says
// the repository does not have it. It refuses an empty name, one that starts
// with "-" and one with a control character.
func (t *toolSet) resolveRef(ctx context.Context, ref string) (string, error) {
	if ref == "" || strings.TrimSpace(ref) == "" {
		return "", fmt.Errorf("git: a ref is required")
	}
	if strings.HasPrefix(ref, "-") {
		return "", fmt.Errorf("git: ref %q is not a branch or commit name", ref)
	}
	for _, r := range ref {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("git: ref contains a control character")
		}
	}
	command := "git rev-parse --verify --quiet --end-of-options " + shellQuote(ref+"^{commit}")
	result, err := t.gitRun(ctx, command)
	if err != nil {
		return "", err
	}
	commit := strings.TrimSpace(result.Stdout)
	if result.ExitCode != 0 || commit == "" {
		return "", &refNotFoundError{ref: ref}
	}
	if strings.ContainsAny(commit, " \t\r\n") {
		return "", &refNotFoundError{ref: ref}
	}
	return commit, nil
}

// validateRefPath keeps a path named at a commit relative, clean and free of
// "..", so it cannot leave the repository even in another command's view.
func validateRefPath(p string) (string, error) {
	if strings.TrimSpace(p) == "" {
		return "", fmt.Errorf("a path is required")
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return "", fmt.Errorf("path contains a control character")
		}
	}
	slashed := filepath.ToSlash(p)
	if strings.HasPrefix(slashed, "/") || filepath.IsAbs(p) {
		return "", fmt.Errorf("path %q must be relative to the repository", p)
	}
	for _, seg := range strings.Split(slashed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path %q must stay inside the repository", p)
		}
	}
	if pathpkg.Clean(slashed) != slashed {
		return "", fmt.Errorf("path %q must be clean", p)
	}
	return slashed, nil
}

type gitShowArgs struct {
	Ref       string `json:"ref"`
	Path      string `json:"path"`
	StartLine int    `json:"start_line"`
	EndLine   int    `json:"end_line"`
}

func (t *toolSet) gitShowTool() registry.Tool {
	tool := registry.Tool{
		Name:        "git.show",
		Description: "Read a file at any branch or commit of the workspace repository, with line numbers. A directory lists its entries. Optionally name a line range with start_line and end_line (1-based, inclusive).",
		Schema:      json.RawMessage(`{"type":"object","properties":{"ref":{"type":"string","description":"Branch name or commit to read at"},"path":{"type":"string","description":"Repository-relative file or directory path"},"start_line":{"type":"integer","description":"1-based first line to return"},"end_line":{"type":"integer","description":"1-based last line to return"}},"required":["ref","path"],"additionalProperties":false}`),
		Risk:        registry.RiskReadOnly,
	}
	tool.Handler = func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		args, err := decodeArgs[gitShowArgs](tool, call.Args)
		if err != nil {
			return registry.ToolResult{}, err
		}
		commit, err := t.resolveRef(ctx, args.Ref)
		if err != nil {
			return registry.ToolResult{}, fmt.Errorf("git.show: %w", err)
		}
		p, err := validateRefPath(args.Path)
		if err != nil {
			return registry.ToolResult{}, fmt.Errorf("git.show: %w", err)
		}
		if strings.ContainsRune(p, '\\') {
			return registry.ToolResult{}, fmt.Errorf("git.show: path %q is not a repository path", args.Path)
		}
		object := commit + ":" + p
		kind, size, err := t.gitObjectInfo(ctx, object, p, args.Ref)
		if err != nil {
			return registry.ToolResult{}, err
		}
		if kind == "tree" {
			return t.gitShowTree(ctx, object, p, args.Ref)
		}
		return t.gitShowBlob(ctx, object, kind, size, p, args.Ref, args.StartLine, args.EndLine)
	}
	return tool
}

// gitObjectInfo answers the object kind and byte size `commit:path` names,
// refusing a path the commit does not have.
func (t *toolSet) gitObjectInfo(ctx context.Context, object, p, ref string) (string, int64, error) {
	command := "printf '%s\\n' " + shellQuote(object) +
		" | git cat-file --batch-check=" + shellQuote("%(objecttype) %(objectsize)")
	result, err := t.gitRunBounded(ctx, command, 256)
	if err != nil {
		return "", 0, err
	}
	fields := strings.Fields(strings.TrimSpace(result.Stdout))
	if result.ExitCode != 0 || len(fields) != 2 {
		msg := strings.TrimSpace(result.Stderr)
		if msg == "" {
			msg = "path does not exist at the ref"
		}
		return "", 0, fmt.Errorf("git.show %s at %s: %s", p, ref, msg)
	}
	size, err := strconv.ParseInt(fields[1], 10, 64)
	if err != nil {
		return "", 0, fmt.Errorf("git.show %s at %s: unreadable object", p, ref)
	}
	return fields[0], size, nil
}

// gitShowTree lists a directory's entries as `git show` prints them: a
// "tree <object id>:<path>" header, a blank line, then one entry per line.
func (t *toolSet) gitShowTree(ctx context.Context, object, p, ref string) (registry.ToolResult, error) {
	result, err := t.gitRun(ctx, "git show "+shellQuote(object))
	if err != nil {
		return registry.ToolResult{}, err
	}
	if result.ExitCode != 0 {
		msg := strings.TrimSpace(result.Stderr)
		if msg == "" {
			msg = "directory could not be read at the ref"
		}
		return registry.ToolResult{}, fmt.Errorf("git.show %s at %s: %s", p, ref, msg)
	}
	listing, ok := gitTreeListing(result.Stdout)
	if !ok {
		return registry.ToolResult{}, fmt.Errorf("git.show %s at %s: unexpected directory listing", p, ref)
	}
	if strings.TrimSpace(listing) == "" {
		listing = "(empty directory)"
	}
	exitCode := result.ExitCode
	return registry.ToolResult{
		Summary:         fmt.Sprintf("listed %s at %s", p, ref),
		Content:         limitOutput(listing, t.maxOutputBytes),
		CommandExitCode: &exitCode,
		Sandbox:         result.Meta,
	}, nil
}

// gitShowBlob reads a file at a commit. A file that fits the output budget is
// read whole; a larger one is cut as file.read cuts it (an oversized head when
// no range is given, the requested window when one is), so a large blob is
// never silently truncated by the capture buffer.
func (t *toolSet) gitShowBlob(ctx context.Context, object, kind string, size int64, p, ref string, startLine, endLine int) (registry.ToolResult, error) {
	// Git calls a file binary when its first 8000 bytes hold a NUL. Reading the
	// same prefix refuses a binary file without loading a large blob.
	prefixRes, err := t.gitRunBounded(ctx, "git show "+shellQuote(object)+" | head -c 8000", 16384)
	if err != nil {
		return registry.ToolResult{}, err
	}
	if strings.IndexByte(prefixRes.Stdout, 0) >= 0 {
		return registry.ToolResult{}, fmt.Errorf("git.show: %s is a binary file at %s", p, ref)
	}

	// A reversed range is swapped rather than rejected, as file.read does (the
	// intent is unambiguous and the model repeats the call).
	var rangeNotice string
	if startLine > 0 && endLine > 0 && startLine > endLine {
		requestedStart, requestedEnd := startLine, endLine
		startLine, endLine = requestedEnd, requestedStart
		rangeNotice = fmt.Sprintf("start_line/end_line swapped (requested %d-%d, read %d-%d)",
			requestedStart, requestedEnd, startLine, endLine)
	}

	oversized := kind == "blob" && size > int64(t.maxOutputBytes)
	if oversized && startLine <= 0 && endLine <= 0 {
		return t.gitShowOversizedHead(ctx, object, p, ref, size)
	}

	var raw string
	var start, end int
	if oversized {
		start = startLine
		if start <= 0 {
			start = 1
		}
		command := "git show " + shellQuote(object) + " | sed -n " + shellQuote(refSedRange(start, endLine))
		result, err := t.gitRunBounded(ctx, command, t.maxOutputBytes+1)
		if err != nil {
			return registry.ToolResult{}, err
		}
		raw = result.Stdout
		selected, _ := clipLines(raw)
		shown := countLines(selected)
		end = start + shown - 1
		if shown == 0 {
			end = start
			selected = ""
		}
		numbered := numberLines(selected, start)
		preLimit := len(numbered)
		content := limitOutput(numbered, t.maxOutputBytes)
		if len(content) != preLimit {
			content += fmt.Sprintf("\noutput truncated at %d bytes; re-issue with a narrower start_line/end_line", t.maxOutputBytes)
		}
		if rangeNotice != "" {
			content += "\n" + rangeNotice
		}
		return registry.ToolResult{
			Summary: fmt.Sprintf("show %s at %s lines %d-%d", p, ref, start, end),
			Content: content,
		}, nil
	}

	result, err := t.gitRunBounded(ctx, "git show "+shellQuote(object), t.maxOutputBytes+1)
	if err != nil {
		return registry.ToolResult{}, err
	}
	raw = result.Stdout
	selected, start, end := selectLines(raw, startLine, endLine)
	clipped, _ := clipLines(selected)
	numbered := numberLines(clipped, start)
	preLimit := len(numbered)
	content := limitOutput(numbered, t.maxOutputBytes)
	if len(content) != preLimit {
		content += fmt.Sprintf("\noutput truncated at %d bytes; re-issue with a narrower start_line/end_line", t.maxOutputBytes)
	}
	if rangeNotice != "" {
		content += "\n" + rangeNotice
	}
	exitCode := result.ExitCode
	return registry.ToolResult{
		Summary:         fmt.Sprintf("show %s at %s lines %d-%d", p, ref, start, end),
		Content:         content,
		CommandExitCode: &exitCode,
		Sandbox:         result.Meta,
	}, nil
}

// refSedRange is the address sed prints for a 1-based inclusive line range.
func refSedRange(start, end int) string {
	if end <= 0 {
		return fmt.Sprintf("%d,$p", start)
	}
	return fmt.Sprintf("%d,%dp", start, end)
}

// gitShowOversizedHead answers the head of a file over the output budget: the
// first 50 lines or 32 KiB, whichever comes first, with the footer file.read
// gives, so the caller knows how to continue.
func (t *toolSet) gitShowOversizedHead(ctx context.Context, object, p, ref string, size int64) (registry.ToolResult, error) {
	headRes, err := t.gitRunBounded(ctx, "git show "+shellQuote(object)+" | head -n "+strconv.Itoa(oversizedHeadMaxLines), t.maxOutputBytes+1)
	if err != nil {
		return registry.ToolResult{}, err
	}
	head := oversizedRefHead(headRes.Stdout)
	clipped, _ := clipLines(head)
	shown := countLines(clipped)
	content := numberLines(clipped, 1)

	countRes, err := t.gitRunBounded(ctx, "git show "+shellQuote(object)+" | awk 'END{print NR}'", 64)
	if err != nil {
		return registry.ToolResult{}, err
	}
	totalLines := 0
	if countRes.ExitCode == 0 {
		totalLines, _ = strconv.Atoi(strings.TrimSpace(countRes.Stdout))
	}
	footer := fmt.Sprintf("showing lines 1-%d of %d (%d bytes); continue with git.show start_line=%d",
		shown, totalLines, size, shown+1)
	content = strings.TrimRight(content, "\n")
	if content == "" {
		content = footer
	} else {
		content += "\n" + footer
	}
	return registry.ToolResult{
		Summary: fmt.Sprintf("show %s at %s lines 1-%d of %d (oversized head)", p, ref, shown, totalLines),
		Content: content,
	}, nil
}

// gitTreeListing answers the entries of a tree object as `git show` prints it:
// a "tree <object id>:<path>" header, a blank line, then one entry per line.
// The header must really be git's tree header: a plain file whose first
// paragraph merely begins with "tree " is not a listing.
func gitTreeListing(raw string) (string, bool) {
	header, rest, ok := strings.Cut(raw, "\n\n")
	if !ok {
		return "", false
	}
	const prefix = "tree "
	if !strings.HasPrefix(header, prefix) {
		return "", false
	}
	id, path, ok := strings.Cut(header[len(prefix):], ":")
	if !ok || path == "" || !isHexObjectID(id) {
		return "", false
	}
	return strings.TrimRight(rest, "\n"), true
}

// isHexObjectID reports whether s looks like a git object id.
func isHexObjectID(s string) bool {
	if len(s) < 7 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}

// oversizedRefHead is the head fallback for a file larger than the output
// budget: the first 50 lines or 32 KiB, whichever comes first, as file.read
// cuts an oversized file.
func oversizedRefHead(raw string) string {
	lines := strings.Split(raw, "\n")
	if len(lines) > oversizedHeadMaxLines {
		lines = lines[:oversizedHeadMaxLines]
	}
	head := strings.Join(lines, "\n")
	if len(head) > oversizedHeadMaxBytes {
		if cut := runeCutIndex(head, oversizedHeadMaxBytes); cut > 0 {
			head = head[:cut]
		} else {
			head = head[:oversizedHeadMaxBytes]
		}
	}
	return head
}

// numberLines prefixes each line of content with its number, starting at start.
func numberLines(content string, start int) string {
	if content == "" {
		return ""
	}
	trimmed := strings.TrimSuffix(content, "\n")
	lines := strings.Split(trimmed, "\n")
	var b strings.Builder
	for i, line := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%6d\t%s", start+i, line)
	}
	if strings.HasSuffix(content, "\n") {
		b.WriteByte('\n')
	}
	return b.String()
}

type gitSearchArgs struct {
	Ref   string `json:"ref"`
	Query string `json:"query"`
	Path  string `json:"path"`
}

func (t *toolSet) gitSearchTool() registry.Tool {
	tool := registry.Tool{
		Name:        "git.search",
		Description: "Search the files at any branch or commit of the workspace repository for fixed text. Answers matching lines as path:line:text, capped at 200 lines.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"ref":{"type":"string","description":"Branch name or commit to search at"},"query":{"type":"string","description":"Fixed text to find"},"path":{"type":"string","description":"Optional repository-relative path to limit the search to"}},"required":["ref","query"],"additionalProperties":false}`),
		Risk:        registry.RiskReadOnly,
	}
	tool.Handler = func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		args, err := decodeArgs[gitSearchArgs](tool, call.Args)
		if err != nil {
			return registry.ToolResult{}, err
		}
		if args.Query == "" {
			return registry.ToolResult{}, fmt.Errorf("git.search: query is required")
		}
		commit, err := t.resolveRef(ctx, args.Ref)
		if err != nil {
			return registry.ToolResult{}, fmt.Errorf("git.search: %w", err)
		}
		command := "git grep -n -I -F -e " + shellQuote(args.Query) + " " + shellQuote(commit)
		if args.Path != "" {
			p, err := validateRefPath(args.Path)
			if err != nil {
				return registry.ToolResult{}, fmt.Errorf("git.search: %w", err)
			}
			command += " -- " + shellQuote(p)
		}
		result, err := t.gitRun(ctx, command)
		if err != nil {
			return registry.ToolResult{}, err
		}
		switch result.ExitCode {
		case 0:
			stdout := capLines(result.Stdout, gitSearchMaxLines, "\n[first 200 matches shown]")
			summary := fmt.Sprintf("%d matches", countLines(result.Stdout))
			return registry.ToolResult{
				Summary:         summary,
				Content:         limitOutput(stdout, t.maxOutputBytes),
				CommandExitCode: &result.ExitCode,
				Sandbox:         result.Meta,
			}, nil
		case 1:
			return registry.ToolResult{
				Summary:         "no matches",
				Content:         "no matches",
				CommandExitCode: &result.ExitCode,
				Sandbox:         result.Meta,
			}, nil
		default:
			msg := strings.TrimSpace(result.Stderr)
			if msg == "" {
				msg = "git grep failed"
			}
			return registry.ToolResult{}, fmt.Errorf("git.search %q at %s: %s", args.Query, args.Ref, msg)
		}
	}
	return tool
}

func countLines(s string) int {
	trimmed := strings.TrimRight(s, "\n")
	if trimmed == "" {
		return 0
	}
	return strings.Count(trimmed, "\n") + 1
}

type gitBranchesArgs struct {
	Branch string `json:"branch"`
}

func (t *toolSet) gitBranchesTool() registry.Tool {
	tool := registry.Tool{
		Name:        "git.branches",
		Description: "Show where branches stand in the workspace repository: the checked-out branch and how far it is ahead of and behind the default branch, the default branch, when the repository last fetched, and whether each branch's commits are already in the default branch. Nothing is fetched and nothing changes. Pass branch to ask about one branch.",
		Schema:      json.RawMessage(`{"type":"object","properties":{"branch":{"type":"string","description":"Optional branch name to report on; omit for the 30 newest local and origin branches"}},"additionalProperties":false}`),
		Risk:        registry.RiskReadOnly,
	}
	tool.Handler = func(ctx context.Context, call registry.ToolCall) (registry.ToolResult, error) {
		args, err := decodeArgs[gitBranchesArgs](tool, call.Args)
		if err != nil {
			return registry.ToolResult{}, err
		}
		if args.Branch != "" {
			if err := validateBranchName(args.Branch); err != nil {
				return registry.ToolResult{}, err
			}
		}
		out, count, err := t.gitBranchesReport(ctx, args.Branch)
		if err != nil {
			return registry.ToolResult{}, err
		}
		return registry.ToolResult{
			Summary: gitBranchesSummary(args.Branch, count),
			Content: limitOutput(out, t.maxOutputBytes),
		}, nil
	}
	return tool
}

func validateBranchName(name string) error {
	if strings.HasPrefix(name, "-") {
		return fmt.Errorf("git.branches: branch %q is not a branch name", name)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("git.branches: branch contains a control character")
		}
	}
	return nil
}

func gitBranchesSummary(branch string, count int) string {
	if branch != "" {
		return "branch " + branch
	}
	return fmt.Sprintf("%d branches", count)
}

// gitDefaultBranch answers the name of the remote default branch (origin/HEAD,
// else origin/main, else origin/master) and its full commit, or "" when the
// repository names none.
func (t *toolSet) gitDefaultBranch(ctx context.Context) (string, string, error) {
	var candidates []string
	if res, err := t.gitRun(ctx, "git symbolic-ref --quiet --short refs/remotes/origin/HEAD"); err == nil && res.ExitCode == 0 {
		if name := strings.TrimSpace(res.Stdout); name != "" {
			candidates = append(candidates, name)
		}
	}
	candidates = append(candidates, "origin/main", "origin/master")
	for _, name := range candidates {
		commit, err := t.resolveRef(ctx, name)
		if err == nil {
			return name, commit, nil
		}
		if !isRefNotFound(err) {
			return "", "", err
		}
	}
	return "", "", nil
}

// gitBranchesReport builds the git.branches text and answers how many branches
// it lists.
func (t *toolSet) gitBranchesReport(ctx context.Context, only string) (string, int, error) {
	if check, err := t.gitRun(ctx, "git rev-parse --git-dir"); err != nil {
		return "", 0, err
	} else if check.ExitCode != 0 {
		return "", 0, fmt.Errorf("git.branches: %s is not a git repository", t.activeRoot())
	}
	var lines []string

	defaultName, defaultCommit, err := t.gitDefaultBranch(ctx)
	if err != nil {
		return "", 0, err
	}
	if defaultName != "" {
		lines = append(lines, fmt.Sprintf("default: %s at %s", defaultName, shortSHA(defaultCommit)))
	} else {
		lines = append(lines, "default: none")
	}
	// Place the checked-out line before default: assemble it after computing
	// the default, then prepend.
	checkedLine, err := t.gitCheckedOutLine(ctx, defaultName, defaultCommit)
	if err != nil {
		return "", 0, err
	}

	fetched := "last fetched: never"
	if res, err := t.gitRun(ctx, "git rev-parse --git-common-dir"); err == nil && res.ExitCode == 0 {
		dir := strings.TrimSpace(res.Stdout)
		if dir != "" {
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(t.activeRoot(), dir)
			}
			if info, statErr := os.Stat(filepath.Join(dir, "FETCH_HEAD")); statErr == nil {
				fetched = "last fetched: " + info.ModTime().Format("2006-01-02 15:04")
			}
		}
	}

	type branchRef struct {
		ref     string
		display string
	}
	var refs []branchRef
	if only != "" {
		ref, display, ok := t.resolveBranchName(ctx, only)
		if !ok {
			return "", 0, fmt.Errorf("git.branches: branch %q does not exist", only)
		}
		refs = []branchRef{{ref: ref, display: display}}
	} else {
		res, err := t.gitRun(ctx, "git for-each-ref --sort=-committerdate --format="+shellQuote("%(refname)")+" refs/heads refs/remotes/origin")
		if err != nil {
			return "", 0, err
		}
		if res.ExitCode != 0 {
			msg := strings.TrimSpace(res.Stderr)
			if msg == "" {
				msg = "git for-each-ref failed"
			}
			return "", 0, fmt.Errorf("git.branches: %s", msg)
		}
		for _, ref := range strings.Split(strings.TrimSpace(res.Stdout), "\n") {
			ref = strings.TrimSpace(ref)
			if ref == "" || ref == "refs/remotes/origin/HEAD" {
				continue
			}
			var display string
			switch {
			case strings.HasPrefix(ref, "refs/heads/"):
				display = strings.TrimPrefix(ref, "refs/heads/")
			case strings.HasPrefix(ref, "refs/remotes/"):
				display = strings.TrimPrefix(ref, "refs/remotes/")
			default:
				continue
			}
			refs = append(refs, branchRef{ref: ref, display: display})
			if len(refs) >= gitBranchesListLimit {
				break
			}
		}
	}

	lines = append([]string{checkedLine}, append(lines, fetched)...)
	if len(refs) == 0 {
		lines = append(lines, "no branches")
	}
	for _, b := range refs {
		line, err := t.gitBranchStatusLine(ctx, b.display, b.ref, defaultName, defaultCommit)
		if err != nil {
			return "", 0, err
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), len(refs), nil
}

func (t *toolSet) resolveBranchName(ctx context.Context, name string) (ref, display string, ok bool) {
	candidates := []branchRefPair{
		{ref: "refs/heads/" + name, display: name},
		{ref: "refs/remotes/origin/" + name, display: "origin/" + name},
	}
	if strings.HasPrefix(name, "origin/") {
		candidates = append(candidates, branchRefPair{ref: "refs/remotes/" + name, display: name})
	}
	for _, c := range candidates {
		if _, err := t.resolveRef(ctx, c.ref); err == nil {
			return c.ref, c.display, true
		}
	}
	return "", "", false
}

type branchRefPair struct {
	ref     string
	display string
}

func (t *toolSet) gitCheckedOutLine(ctx context.Context, defaultName, defaultCommit string) (string, error) {
	res, err := t.gitRun(ctx, "git symbolic-ref --quiet --short HEAD")
	if err != nil {
		return "", err
	}
	if res.ExitCode == 0 {
		branch := strings.TrimSpace(res.Stdout)
		if branch != "" {
			commit, err := t.resolveRef(ctx, "HEAD")
			if err != nil {
				return fmt.Sprintf("checked out: %s at no commits yet", branch), nil
			}
			short := shortSHA(commit)
			if defaultName == "" {
				return fmt.Sprintf("checked out: %s at %s", branch, short), nil
			}
			ahead, behind, err := t.gitAheadBehind(ctx, defaultCommit, commit)
			if err != nil {
				return "", err
			}
			return fmt.Sprintf("checked out: %s at %s (%d ahead of %s, %d behind)", branch, short, ahead, defaultName, behind), nil
		}
	}
	// Detached HEAD, or a repository with no commits yet.
	commit, err := t.resolveRef(ctx, "HEAD")
	if err != nil {
		return "checked out: detached (no commits yet)", nil
	}
	return fmt.Sprintf("checked out: detached at %s", shortSHA(commit)), nil
}

// gitAheadBehind counts commits only in head (ahead) and only in base (behind).
func (t *toolSet) gitAheadBehind(ctx context.Context, base, head string) (ahead, behind int, err error) {
	res, err := t.gitRun(ctx, "git rev-list --left-right --count "+shellQuote(base+"..."+head))
	if err != nil {
		return 0, 0, err
	}
	if res.ExitCode != 0 {
		return 0, 0, fmt.Errorf("git rev-list failed: %s", strings.TrimSpace(res.Stderr))
	}
	fields := strings.Fields(res.Stdout)
	if len(fields) != 2 {
		return 0, 0, nil
	}
	_, _ = fmt.Sscanf(fields[0], "%d", &behind)
	_, _ = fmt.Sscanf(fields[1], "%d", &ahead)
	return ahead, behind, nil
}

func (t *toolSet) gitBranchStatusLine(ctx context.Context, display, ref, defaultName, defaultCommit string) (string, error) {
	commit, err := t.resolveRef(ctx, ref)
	if err != nil {
		// A ref listed but unreadable is reported plainly rather than failing
		// the whole listing.
		return fmt.Sprintf("%s: could not be read", display), nil
	}
	short := shortSHA(commit)
	if defaultName == "" {
		return fmt.Sprintf("%s at %s", display, short), nil
	}
	ancestor, err := t.gitRun(ctx, "git merge-base --is-ancestor "+shellQuote(commit)+" "+shellQuote(defaultCommit))
	if err != nil {
		return "", err
	}
	switch ancestor.ExitCode {
	case 0:
		return fmt.Sprintf("%s: every commit is in %s", display, defaultName), nil
	case 1:
		countRes, err := t.gitRun(ctx, "git rev-list --count "+shellQuote(defaultCommit+".."+commit))
		if err != nil {
			return "", err
		}
		count := 0
		if countRes.ExitCode == 0 {
			_, _ = fmt.Sscanf(strings.TrimSpace(countRes.Stdout), "%d", &count)
		}
		noun := "commits are"
		if count == 1 {
			noun = "commit is"
		}
		return fmt.Sprintf("%s at %s: %d %s not in %s (a squash or rebase merge looks like this too: check its pull request)", display, short, count, noun, defaultName), nil
	default:
		msg := strings.TrimSpace(ancestor.Stderr)
		if msg == "" {
			msg = "git merge-base failed"
		}
		return "", errors.New(msg)
	}
}

func shortSHA(commit string) string {
	if len(commit) > 7 {
		return commit[:7]
	}
	return commit
}
