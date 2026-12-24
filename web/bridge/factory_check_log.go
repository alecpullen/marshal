package bridge

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	// factoryCheckLogPrompt is how much of one failed check's log a prompt shows.
	factoryCheckLogPrompt = 24 << 10
	// factoryCheckLogBefore and factoryCheckLogAfter are how many lines around a
	// failure line the excerpt keeps.
	factoryCheckLogBefore = 3
	factoryCheckLogAfter  = 15
	// factoryCheckLogLine is the most of one line the excerpt keeps, in bytes.
	factoryCheckLogLine = 400
	// factoryCheckLogGap stands where lines were left out.
	factoryCheckLogGap = "[...]"
)

// factoryCheckLogFailure matches a line that reports a failure: a Go or Dart
// test, a compile error, a panic, or the runner's own error annotation.
var factoryCheckLogFailure = regexp.MustCompile(`--- FAIL: |\bpanic: |^(?:\S+Z )?FAIL[\t ]\S|##\[error\]|\[E\]\s*$|\.(?:go|dart):\d+:\d+: |\bfatal: |Traceback \(most recent call last\)|\bAssertionError\b`)

// factoryCheckLogExit matches the runner's line that ends a failed step. It
// says that a step failed, never why, so it is not a failure line.
var factoryCheckLogExit = regexp.MustCompile(`##\[error\]Process completed with exit code`)

// checkExcerptCut cuts one line at n bytes on a rune boundary.
func checkExcerptCut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := n
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// checkExcerpt is the set of log lines an excerpt keeps, with the cost of
// rendering them accounted as it grows: each line is its length plus one for
// its newline, and each gap marker likewise, so the rendered answer is never
// longer than the limit.
type checkExcerpt struct {
	cut      []string
	taken    []bool
	lineCost int
	gaps     int
	lines    int
}

func newCheckExcerpt(lines []string) *checkExcerpt {
	cut := make([]string, len(lines))
	for i, line := range lines {
		cut[i] = checkExcerptCut(line, factoryCheckLogLine)
	}
	return &checkExcerpt{cut: cut, taken: make([]bool, len(lines))}
}

func (e *checkExcerpt) clone() *checkExcerpt {
	out := &checkExcerpt{
		cut:      e.cut,
		taken:    append([]bool(nil), e.taken...),
		lineCost: e.lineCost,
		gaps:     e.gaps,
		lines:    e.lines,
	}
	return out
}

// cost is the rendered length: every taken line and every gap marker followed
// by its newline.
func (e *checkExcerpt) cost() int {
	return e.lineCost + e.gaps*(len(factoryCheckLogGap)+1)
}

func (e *checkExcerpt) add(i int) {
	if e.taken[i] {
		return
	}
	hadPrev := i > 0 && e.taken[i-1]
	hadNext := i+1 < len(e.taken) && e.taken[i+1]
	// A line with no taken predecessor starts a new group. A group that does
	// not start at line 0 is preceded by a gap marker.
	if !hadPrev {
		if i > 0 {
			e.gaps++
		}
		if hadNext {
			// The group that followed loses the marker it carried.
			e.gaps--
		}
	} else if hadNext {
		// This line joins the group before it to the group after it, which
		// loses the marker it carried.
		e.gaps--
	}
	e.taken[i] = true
	e.lines++
	e.lineCost += len(e.cut[i]) + 1
}

func (e *checkExcerpt) addIfFits(i, budget int) bool {
	if e.taken[i] {
		return true
	}
	gaps, lines, lineCost := e.gaps, e.lines, e.lineCost
	e.add(i)
	if e.cost() > budget {
		e.taken[i] = false
		e.gaps, e.lines, e.lineCost = gaps, lines, lineCost
		return false
	}
	return true
}

// factoryCheckLogExcerpt answers at most limit bytes of log, chosen to show
// what failed: the failure lines with the lines around them, first to last, and
// then the lines that lead up to the step's exit, or up to the log's end when
// there is no exit line. Lines keep their order, and factoryCheckLogGap marks
// each place where lines were left out. A log no longer than limit is answered
// unchanged. When not one line fits, it answers tailString(log, limit).
func factoryCheckLogExcerpt(log string, limit int) string {
	if len(log) <= limit {
		return log
	}
	lines := strings.Split(log, "\n")
	e := newCheckExcerpt(lines)

	var failures []int
	exitAt := -1
	for i, line := range lines {
		if exitAt < 0 && factoryCheckLogExit.MatchString(line) {
			exitAt = i
		}
		if factoryCheckLogFailure.MatchString(line) && !factoryCheckLogExit.MatchString(line) {
			failures = append(failures, i)
		}
	}

	// The failure window share: three quarters of the limit, so that the lines
	// leading up to the exit always have room.
	share := limit * 3 / 4
	for k, f := range failures {
		lo := f - factoryCheckLogBefore
		if lo < 0 {
			lo = 0
		}
		hi := f + factoryCheckLogAfter
		if hi >= len(lines) {
			hi = len(lines) - 1
		}
		snapshot := e.clone()
		for i := lo; i <= hi; i++ {
			e.add(i)
		}
		if e.cost() <= share {
			continue
		}
		*e = *snapshot
		// The very first failure keeps its own line and as many of the lines
		// after it as fit, so a log with one huge failure still names it.
		if k == 0 {
			e.addIfFits(f, share)
			for i := f + 1; i <= hi; i++ {
				if !e.addIfFits(i, share) {
					break
				}
			}
		}
		break
	}

	// Fill what is left with the lines that lead up to the exit, or to the end
	// of the log when the runner printed no exit line, going backwards.
	end := len(lines) - 1
	if exitAt >= 0 {
		end = exitAt
	}
	for i := end; i >= 0; i-- {
		if e.taken[i] {
			continue
		}
		if !e.addIfFits(i, limit) {
			break
		}
	}

	if e.lines == 0 {
		return tailString(log, limit)
	}

	var b strings.Builder
	prev := -1
	for i := range lines {
		if !e.taken[i] {
			continue
		}
		if prev < 0 {
			if i != 0 {
				b.WriteString(factoryCheckLogGap)
				b.WriteString("\n")
			}
		} else if i != prev+1 {
			b.WriteString(factoryCheckLogGap)
			b.WriteString("\n")
		}
		b.WriteString(e.cut[i])
		b.WriteString("\n")
		prev = i
	}
	return b.String()
}
