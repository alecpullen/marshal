package skilldraft

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var hunkHeaderRe = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// ApplyDiff applies a unified diff to base and returns the new body, or an
// error when the diff does not apply cleanly.
func ApplyDiff(base, diff string) (string, error) {
	if strings.TrimSpace(diff) == "" {
		return "", fmt.Errorf("empty diff")
	}
	baseLines, baseTrailing := splitBaseLines(base)
	diffLines := strings.Split(strings.ReplaceAll(diff, "\r\n", "\n"), "\n")

	out := make([]string, 0, len(baseLines))
	pos := 0
	sawHunk := false
	trailing := baseTrailing

	for i := 0; i < len(diffLines); i++ {
		line := diffLines[i]
		if !strings.HasPrefix(line, "@@ ") {
			// File headers ("--- ", "+++ ") and blank lines before the
			// first hunk are ignored; any other text outside a hunk is
			// not a unified diff.
			if strings.HasPrefix(line, "--- ") || strings.HasPrefix(line, "+++ ") || line == "" {
				continue
			}
			return "", fmt.Errorf("unexpected diff line %q outside a hunk", line)
		}
		m := hunkHeaderRe.FindStringSubmatch(line)
		if m == nil {
			return "", fmt.Errorf("invalid hunk header %q", line)
		}
		sawHunk = true
		oldStart, err := strconv.Atoi(m[1])
		if err != nil {
			return "", fmt.Errorf("invalid hunk header %q", line)
		}
		oldCount := 1
		if m[2] != "" {
			if oldCount, err = strconv.Atoi(m[2]); err != nil {
				return "", fmt.Errorf("invalid hunk header %q", line)
			}
		}
		newCount := 1
		if m[4] != "" {
			if newCount, err = strconv.Atoi(m[4]); err != nil {
				return "", fmt.Errorf("invalid hunk header %q", line)
			}
		}

		startIdx := oldStart - 1
		if oldCount == 0 {
			startIdx = oldStart
		}
		if startIdx < pos || startIdx > len(baseLines) {
			return "", fmt.Errorf("hunk at line %d does not fit the file", oldStart)
		}
		out = append(out, baseLines[pos:startIdx]...)
		pos = startIdx

		oldSeen, newSeen := 0, 0
		for oldSeen < oldCount || newSeen < newCount {
			i++
			if i >= len(diffLines) {
				return "", fmt.Errorf("hunk at line %d is truncated", oldStart)
			}
			d := diffLines[i]
			if d == `\ No newline at end of file` {
				trailing = false
				if oldSeen < oldCount || newSeen < newCount {
					continue
				}
				break
			}
			if d == "" {
				return "", fmt.Errorf("hunk at line %d has an unexpected blank line", oldStart)
			}
			switch d[0] {
			case ' ':
				expect := d[1:]
				if pos >= len(baseLines) || baseLines[pos] != expect {
					return "", fmt.Errorf("context line %q does not match at line %d", expect, oldStart)
				}
				out = append(out, expect)
				pos++
				oldSeen++
				newSeen++
			case '-':
				expect := d[1:]
				if pos >= len(baseLines) || baseLines[pos] != expect {
					return "", fmt.Errorf("removed line %q does not match at line %d", expect, oldStart)
				}
				pos++
				oldSeen++
			case '+':
				out = append(out, d[1:])
				newSeen++
			default:
				return "", fmt.Errorf("unexpected diff line %q in hunk at line %d", d, oldStart)
			}
			if oldSeen > oldCount || newSeen > newCount {
				return "", fmt.Errorf("hunk at line %d exceeds its line counts", oldStart)
			}
		}
	}
	if !sawHunk {
		return "", fmt.Errorf("diff has no hunks")
	}
	out = append(out, baseLines[pos:]...)

	if len(out) == 0 {
		return "", nil
	}
	result := strings.Join(out, "\n")
	if trailing {
		result += "\n"
	}
	return result, nil
}

// splitBaseLines splits base into lines and reports whether it ended with a
// newline.
func splitBaseLines(s string) ([]string, bool) {
	if s == "" {
		return nil, false
	}
	trailing := strings.HasSuffix(s, "\n")
	if trailing {
		s = s[:len(s)-1]
	}
	return strings.Split(s, "\n"), trailing
}
