package native

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	pathpkg "path"
	"path/filepath"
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
// failure: it comes back in CommandResult.ExitCode. Only a failure to launch the
// command is an error.
func (t *toolSet) gitRun(ctx context.Context, command string) (CommandResult, error) {
	result, err := t.runner.Run(ctx, CommandRequest{
		Command: command,
		Dir:     t.activeRoot(),
		Timeout: gitRefTimeout,
	})
	if err != nil && result.ExitCode == 0 {
		return result, err
	}
	return result, nil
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
		return "", fmt.Errorf("the repository does not have %q", ref)
	}
	if strings.ContainsAny(commit, " \t\r\n") {
		return "", fmt.Errorf("the repository does not have %q", ref)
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
		command := "git show " + shellQuote(commit+":"+p)
		result, err := t.gitRun(ctx, command)
		if err != nil {
			return registry.ToolResult{}, err
		}
		if result.ExitCode != 0 {
			msg := strings.TrimSpace(result.Stderr)
			if msg == "" {
				msg = "path does not exist at the ref"
			}
			return registry.ToolResult{}, fmt.Errorf("git.show %s at %s: %s", p, args.Ref, msg)
		}
		raw := result.Stdout
		if strings.IndexByte(raw, 0) >= 0 {
			return registry.ToolResult{}, fmt.Errorf("git.show: %s is a binary file at %s", p, args.Ref)
		}
		if listing, ok := gitTreeListing(raw); ok {
			if strings.TrimSpace(listing) == "" {
				listing = "(empty directory)"
			}
			return registry.ToolResult{
				Summary:         fmt.Sprintf("listed %s at %s", p, args.Ref),
				Content:         limitOutput(listing, t.maxOutputBytes),
				CommandExitCode: &result.ExitCode,
				Sandbox:         result.Meta,
			}, nil
		}
		if strings.ContainsRune(p, '\\') {
			return registry.ToolResult{}, fmt.Errorf("git.show: path %q is not a repository path", args.Path)
		}
		hasRange := args.StartLine > 0 || args.EndLine > 0
		if !hasRange && len(raw) > t.maxOutputBytes {
			raw = oversizedRefHead(raw)
		}
		selected, start, end := selectLines(raw, args.StartLine, args.EndLine)
		clipped, _ := clipLines(selected)
		numbered := numberLines(clipped, start)
		preLimit := len(numbered)
		content := limitOutput(numbered, t.maxOutputBytes)
		if len(content) != preLimit {
			content += fmt.Sprintf("\noutput truncated at %d bytes; re-issue with a narrower start_line/end_line", t.maxOutputBytes)
		}
		return registry.ToolResult{
			Summary:         fmt.Sprintf("show %s at %s lines %d-%d", p, args.Ref, start, end),
			Content:         content,
			CommandExitCode: &result.ExitCode,
			Sandbox:         result.Meta,
		}, nil
	}
	return tool
}

// gitTreeListing answers the entries of a tree object as `git show` prints it:
// a "tree <commit>:<path>" header, a blank line, then one entry per line.
func gitTreeListing(raw string) (string, bool) {
	if !strings.HasPrefix(raw, "tree ") {
		return "", false
	}
	header, rest, ok := strings.Cut(raw, "\n\n")
	if !ok {
		return "", true
	}
	if !strings.Contains(header, ":") {
		return "", false
	}
	return strings.TrimRight(rest, "\n"), true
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
		out, err := t.gitBranchesReport(ctx, args.Branch)
		if err != nil {
			return registry.ToolResult{}, err
		}
		return registry.ToolResult{
			Summary: gitBranchesSummary(args.Branch, out),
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

func gitBranchesSummary(branch, report string) string {
	if branch != "" {
		return "branch " + branch
	}
	return fmt.Sprintf("%d branches", strings.Count(report, "\n"))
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
	}
	return "", "", nil
}

// gitBranchesReport builds the git.branches text.
func (t *toolSet) gitBranchesReport(ctx context.Context, only string) (string, error) {
	if check, err := t.gitRun(ctx, "git rev-parse --git-dir"); err != nil {
		return "", err
	} else if check.ExitCode != 0 {
		return "", fmt.Errorf("git.branches: %s is not a git repository", t.activeRoot())
	}
	var lines []string

	defaultName, defaultCommit, err := t.gitDefaultBranch(ctx)
	if err != nil {
		return "", err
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
		return "", err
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
			return "", fmt.Errorf("git.branches: branch %q does not exist", only)
		}
		refs = []branchRef{{ref: ref, display: display}}
	} else {
		res, err := t.gitRun(ctx, "git for-each-ref --sort=-committerdate --format="+shellQuote("%(refname)")+" refs/heads refs/remotes/origin")
		if err != nil {
			return "", err
		}
		if res.ExitCode == 0 {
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
	}

	lines = append([]string{checkedLine}, append(lines, fetched)...)
	if len(refs) == 0 {
		lines = append(lines, "no branches")
	}
	for _, b := range refs {
		line, err := t.gitBranchStatusLine(ctx, b.display, b.ref, defaultName, defaultCommit)
		if err != nil {
			return "", err
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), nil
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
