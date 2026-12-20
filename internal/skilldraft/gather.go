package skilldraft

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

// excerptWindow is the number of context lines read on each side of a search
// hit, so an excerpt shows the hit in its surroundings.
const excerptWindow = 2

// GatherResult is what the bounded inspection gathered: the captured
// excerpts, the exact counts and, when a step failed, which step.
type GatherResult struct {
	Files      []FileCitation
	Searches   int
	FilesRead  int
	Bytes      int
	Failed     string
}

// Gather runs the bounded inspection: at most MaxSearches searches, at most
// MaxFiles distinct files and at most MaxExcerptBytes of selected excerpts.
// It stops at a cap and reports the exact counts, and a failed search or read
// names that step in Failed while keeping what earlier steps gathered.
func Gather(learner SkillLearner, seeds []string) GatherResult {
	var res GatherResult
	if learner == nil {
		return res
	}
	seen := make(map[string]bool)
	for _, seed := range seeds {
		if res.Searches >= MaxSearches || len(res.Files) >= MaxFiles || res.Bytes >= MaxExcerptBytes {
			break
		}
		pattern := strings.TrimSpace(seed)
		if pattern == "" {
			continue
		}
		matches, err := learner.Search(pattern, MaxFiles)
		res.Searches++
		if err != nil {
			res.Failed = fmt.Sprintf("search %q: %v", pattern, err)
			return res
		}
		for _, m := range matches {
			if len(res.Files) >= MaxFiles || res.Bytes >= MaxExcerptBytes {
				break
			}
			if m.Path == "" || seen[m.Path] {
				continue
			}
			seen[m.Path] = true
			start, end := excerptRange(m.Line)
			excerpt, err := learner.ReadFile(m.Path, start, end)
			if err != nil {
				res.Failed = fmt.Sprintf("read %q: %v", m.Path, err)
				return res
			}
			if len(excerpt.Text) > MaxExcerptBytes-res.Bytes {
				// Stop at the byte cap: this excerpt and any older one
				// are not selected.
				return res
			}
			path := excerpt.Path
			if path == "" {
				path = m.Path
			}
			startLine, endLine := excerpt.StartLine, excerpt.EndLine
			if startLine == 0 && endLine == 0 {
				startLine, endLine = start, end
			}
			sum := sha256.Sum256([]byte(excerpt.Text))
			res.FilesRead++
			res.Bytes += len(excerpt.Text)
			res.Files = append(res.Files, FileCitation{
				Path:      path,
				StartLine: startLine,
				EndLine:   endLine,
				Text:      excerpt.Text,
				Hash:      hex.EncodeToString(sum[:]),
			})
		}
	}
	return res
}

// excerptRange returns the line window around a matched line: a match with no
// line asks for the whole file (0, 0).
func excerptRange(line int) (start, end int) {
	if line <= 0 {
		return 0, 0
	}
	start = line - excerptWindow
	if start < 1 {
		start = 1
	}
	end = line + excerptWindow
	return start, end
}
