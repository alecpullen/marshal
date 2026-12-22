package native

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"marshal/internal/repo"
	"marshal/internal/skilldraft"
)

// NewSkillLearner returns the bounded read-only repository view one /learn
// run inspects. It uses the same workspace-root resolution, ignore rules
// and symlink policy repo.search and file.read apply, and it writes
// nothing: no file-ledger entry, no approval prompt and no tool result.
func NewSkillLearner(opts Options) (skilldraft.SkillLearner, error) {
	ts, err := newToolSet(opts)
	if err != nil {
		return nil, err
	}
	return &skillLearner{t: ts}, nil
}

type skillLearner struct{ t *toolSet }

var _ skilldraft.SkillLearner = (*skillLearner)(nil)

// Search returns at most limit matches for pattern, in the workspace's own
// order. It walks the active root under the gitignore rules and symlink
// policy repo.search uses.
func (l *skillLearner) Search(pattern string, limit int) ([]skilldraft.Match, error) {
	if pattern == "" || limit <= 0 {
		return nil, nil
	}
	start := l.t.activeRoot()
	workspaceRoot := start
	if resolved, err := filepath.EvalSymlinks(workspaceRoot); err == nil {
		workspaceRoot = resolved
	}
	gitignoreRoot := start
	if rel, err := filepath.Rel(workspaceRoot, start); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		gitignoreRoot = workspaceRoot
	}
	rootGitignore, giErr := repo.LoadGitignore(filepath.Join(gitignoreRoot, ".gitignore"))
	if giErr != nil {
		return nil, fmt.Errorf("gitignore %s: %w", filepath.Join(gitignoreRoot, ".gitignore"), giErr)
	}
	stack := repo.NewGitignoreStack(rootGitignore)

	var matches []skilldraft.Match
	err := filepath.WalkDir(start, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			if entry != nil && entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if len(matches) >= limit {
			return filepath.SkipAll
		}
		if path == start {
			return nil
		}
		// The walk does not follow symlinks, matching repo.search.
		if entry.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, relErr := filepath.Rel(start, path)
		if relErr != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		giRel, giRelErr := filepath.Rel(gitignoreRoot, path)
		if giRelErr != nil {
			return nil
		}
		giRel = filepath.ToSlash(giRel)

		if filepath.Base(rel) == ".gitignore" {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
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
			stack.PopTo(giRel)
			giPath := filepath.Join(gitignoreRoot, giRel, ".gitignore")
			if gi, err := repo.LoadGitignore(giPath); err == nil && gi.Patterns() > 0 {
				stack.Push(giRel, gi)
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		fileMatches := l.searchFile(path, start, pattern, limit-len(matches))
		matches = append(matches, fileMatches...)
		if len(matches) >= limit {
			return filepath.SkipAll
		}
		return nil
	})
	if errors.Is(err, filepath.SkipAll) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	return matches, nil
}

// searchFile returns up to remaining matching lines of path, displayed by
// their workspace-relative path, as repo.search reports them.
func (l *skillLearner) searchFile(path, start, pattern string, remaining int) []skilldraft.Match {
	if remaining <= 0 {
		return nil
	}
	t := l.t
	if t.maxSearchableFileBytes > 0 {
		if info, err := os.Stat(path); err == nil && info.Size() > t.maxSearchableFileBytes {
			return nil
		}
	}
	resolvedPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil
	}
	rel, err := workspaceRel(start, resolvedPath)
	if err != nil {
		if !t.systemAccess() {
			return nil
		}
		rel = filepath.ToSlash(resolvedPath)
	}

	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var out []skilldraft.Match
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := scanner.Text()
		if strings.Contains(line, pattern) {
			out = append(out, skilldraft.Match{Path: rel, Line: lineNo, Text: line})
			if len(out) >= remaining {
				break
			}
		}
	}
	return out
}

// ReadFile returns the excerpt of path: lines startLine-endLine (1-based,
// inclusive; 0 means the whole file within the caller's bound). It refuses
// a path outside the workspace root and records no file-ledger entry.
func (l *skillLearner) ReadFile(path string, startLine, endLine int) (skilldraft.FileExcerpt, error) {
	resolved, err := l.t.resolveToolPath(path, true)
	if err != nil {
		return skilldraft.FileExcerpt{}, err
	}
	rel, err := workspaceRel(l.t.activeRoot(), resolved)
	if err != nil {
		return skilldraft.FileExcerpt{}, fmt.Errorf("%w: %s is outside the workspace root", ErrPathEscapes, path)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return skilldraft.FileExcerpt{}, err
	}
	if !info.Mode().IsRegular() {
		return skilldraft.FileExcerpt{}, fmt.Errorf("%s is not a regular file", path)
	}

	f, err := os.Open(resolved)
	if err != nil {
		return skilldraft.FileExcerpt{}, fmt.Errorf("read %s: %w", path, err)
	}
	defer f.Close()

	const maxBytes = skilldraft.MaxExcerptBytes
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	var lines []string
	total, first, last, lineNo := 0, 0, 0, 0
	for scanner.Scan() {
		lineNo++
		if startLine > 0 && lineNo < startLine {
			continue
		}
		if endLine > 0 && lineNo > endLine {
			break
		}
		line := scanner.Text()
		if len(lines) > 0 && total+len(line)+1 > maxBytes {
			break
		}
		if first == 0 {
			first = lineNo
		}
		last = lineNo
		lines = append(lines, line)
		total += len(line) + 1
	}
	if err := scanner.Err(); err != nil {
		return skilldraft.FileExcerpt{}, fmt.Errorf("read %s: %w", path, err)
	}
	text := ""
	if len(lines) > 0 {
		text = strings.Join(lines, "\n") + "\n"
	} else {
		first, last = startLine, endLine
	}
	return skilldraft.FileExcerpt{
		Path:      rel,
		StartLine: first,
		EndLine:   last,
		Text:      text,
	}, nil
}
