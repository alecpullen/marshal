package bridge

import (
	"context"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// A plan step is one `## Task N` section of a plan: its number, its title and
// the repository paths its Files paragraph names. The journal records what an
// implementer's commits named by step number, and the step states are worked
// out from the journal alone.
type factoryPlanStep struct {
	Number int
	Title  string
	Files  []string
}

var (
	// factoryStepTrailer matches the trailer an implementer is asked to write:
	// `Plan-step: N` on its own line.
	factoryStepTrailer = regexp.MustCompile(`(?im)^plan-step:\s*(\d+)\s*$`)
	// factoryStepBacktick matches one backquoted word in a Files paragraph.
	factoryStepBacktick = regexp.MustCompile("`([^`]+)`")
)

// factoryPlanSteps reads the plan's steps in order, each number once. Headings
// inside a code fence are not steps. It answers nil for a plan with none.
func factoryPlanSteps(plan string) []factoryPlanStep {
	lines := strings.Split(plan, "\n")
	fenced := make([]bool, len(lines))
	in := false
	for n, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			in = !in
			fenced[n] = true
			continue
		}
		fenced[n] = in
	}
	var steps []factoryPlanStep
	seen := map[int]bool{}
	current := -1
	for n := 0; n < len(lines); n++ {
		if fenced[n] {
			continue
		}
		line := lines[n]
		if loc := factoryPlanTaskHeading.FindStringSubmatchIndex(line); loc != nil {
			num, err := strconv.Atoi(line[loc[2]:loc[3]])
			if err == nil && num > 0 && !seen[num] {
				seen[num] = true
				steps = append(steps, factoryPlanStep{Number: num, Title: factoryStepTitle(line[loc[1]:], num)})
				current = len(steps) - 1
			}
			continue
		}
		if current < 0 || len(steps[current].Files) > 0 {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "**Files.**") && !strings.HasPrefix(trimmed, "**Files:**") && !strings.HasPrefix(trimmed, "- **Files") {
			continue
		}
		var para []string
		for j := n; j < len(lines) && strings.TrimSpace(lines[j]) != ""; j++ {
			para = append(para, lines[j])
		}
		seenFile := map[string]bool{}
		for _, text := range para {
			for _, m := range factoryStepBacktick.FindAllStringSubmatch(text, -1) {
				word := strings.TrimSpace(m[1])
				if word == "" || strings.ContainsAny(word, " \t") {
					continue
				}
				if !strings.Contains(word, "/") && !strings.Contains(word, ".") {
					continue
				}
				if seenFile[word] {
					continue
				}
				seenFile[word] = true
				steps[current].Files = append(steps[current].Files, word)
			}
		}
	}
	return steps
}

// factoryStepTitle is the heading's text after the step number, with a leading
// `:`, `-`, `–` or `—` dropped, else `Task N`.
func factoryStepTitle(rest string, number int) string {
	title := strings.TrimSpace(rest)
	for _, lead := range []string{":", "-", "–", "—"} {
		if strings.HasPrefix(title, lead) {
			title = strings.TrimSpace(strings.TrimPrefix(title, lead))
			break
		}
	}
	if title == "" {
		return fmt.Sprintf("Task %d", number)
	}
	return title
}

// factoryStepNumbers is the step numbers one commit message names: every
// `Plan-step:` line, and a subject in the older "...: task N — title" form. It
// answers nil when it names none.
func factoryStepNumbers(message string) []int {
	seen := map[int]bool{}
	var out []int
	add := func(n int) {
		if n <= 0 || seen[n] {
			return
		}
		seen[n] = true
		out = append(out, n)
	}
	for _, m := range factoryStepTrailer.FindAllStringSubmatch(message, -1) {
		if n, err := strconv.Atoi(m[1]); err == nil {
			add(n)
		}
	}
	subject := message
	if at := strings.IndexByte(subject, '\n'); at >= 0 {
		subject = subject[:at]
	}
	if m := factoryTaskCommit.FindStringSubmatch(strings.TrimSpace(subject)); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			add(n)
		}
	}
	sort.Ints(out)
	return out
}

// factoryStepWork is what a checkout says of the steps: the first commit that
// named each, and the paths changed since the newest of them, committed or not.
type factoryStepWork struct {
	Commits []FactoryStepCommit
	Touched []string
}

// readFactoryStepWork reads dir's commits from base to HEAD, and, when touched
// is set, the paths changed since the newest numbered commit. It runs local git
// only. An error means the commits could not be read; paths that cannot be read
// leave Touched nil.
func (g *gitRunner) readFactoryStepWork(ctx context.Context, dir, base string, touched bool) (factoryStepWork, error) {
	if g == nil {
		return factoryStepWork{}, fmt.Errorf("factory: git unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, factoryProgressTimeout)
	defer cancel()
	args := []string{"log", "--reverse", "--no-merges", "--format=%H%x1f%ct%x1f%B%x1e"}
	if strings.TrimSpace(base) != "" {
		args = append(args, base+"..HEAD")
	} else {
		args = append(args, "HEAD")
	}
	raw, err := g.runCtx(ctx, dir, Credential{}, args...)
	if err != nil {
		return factoryStepWork{}, err
	}
	var out factoryStepWork
	seen := map[int]bool{}
	newest := ""
	for _, record := range strings.Split(string(raw), "\x1e") {
		record = strings.TrimLeft(record, "\n")
		if strings.TrimSpace(record) == "" {
			continue
		}
		parts := strings.SplitN(record, "\x1f", 3)
		if len(parts) != 3 {
			continue
		}
		sha := strings.TrimSpace(parts[0])
		sec, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64)
		if err != nil {
			continue
		}
		numbers := factoryStepNumbers(parts[2])
		if len(numbers) == 0 {
			continue
		}
		newest = sha
		at := time.Unix(sec, 0)
		for _, n := range numbers {
			if seen[n] {
				continue
			}
			seen[n] = true
			out.Commits = append(out.Commits, FactoryStepCommit{Number: n, At: at})
		}
	}
	if !touched {
		return out, nil
	}
	ref := newest
	if ref == "" {
		ref = strings.TrimSpace(base)
	}
	if ref != "" {
		if diff, err := g.runCtx(ctx, dir, Credential{}, "diff", "--name-only", ref+"..HEAD"); err == nil {
			for _, line := range strings.Split(strings.TrimSpace(string(diff)), "\n") {
				if line = strings.TrimSpace(line); line != "" {
					out.Touched = append(out.Touched, line)
				}
			}
		}
	}
	if status, err := g.runCtx(ctx, dir, Credential{}, "status", "--porcelain"); err == nil {
		for _, line := range strings.Split(strings.TrimRight(string(status), "\n"), "\n") {
			if len(line) < 4 {
				continue
			}
			path := strings.TrimSpace(line[3:])
			if at := strings.Index(path, " -> "); at >= 0 {
				path = strings.TrimSpace(path[at+4:])
			}
			if path != "" {
				out.Touched = append(out.Touched, path)
			}
		}
	}
	out.Touched = dedupeStrings(out.Touched)
	return out, nil
}

// factoryStepCommits reads the plan steps named by the worker's commits at the
// end of an implement turn. A failed read is logged once and leaves the list
// nil; it never fails the step.
func (w *factoryWorkers) factoryStepCommits(ctx context.Context, item FactoryItem, worker FactoryWorker) []FactoryStepCommit {
	if w == nil || w.fleet == nil || w.fleet.git == nil || w.fleet.ws == nil {
		return nil
	}
	agent, ok := w.fleet.ws.Agent(worker.AgentID)
	if !ok {
		return nil
	}
	dir := strings.TrimSpace(agent.Root)
	if dir == "" {
		dir = strings.TrimSpace(agent.Project)
	}
	if dir == "" || strings.TrimSpace(item.BaseSHA) == "" {
		return nil
	}
	work, err := w.fleet.git.readFactoryStepWork(ctx, dir, item.BaseSHA, false)
	if err != nil {
		slog.Default().Warn("webbridge: read plan step commits", "item", item.ID, "worker", worker.AgentID, "err", err)
		return nil
	}
	return work.Commits
}

// factoryStepReviewRepeat reports whether the newest round's review is repeat:
// from the second completed review of the item on.
func factoryStepReviewRepeat(item FactoryItem, last FactoryRound) bool {
	completed := 0
	for _, r := range item.Rounds {
		if r.Review != nil && r.Review.Outcome == "complete" {
			completed++
			if r.Number == last.Number {
				break
			}
		}
	}
	return completed >= 2
}

// factoryStepRuleOne reports whether the newest round's review is complete and
// none of its findings sends the item back, or the item is ready or merged.
func factoryStepRuleOne(item FactoryItem) bool {
	if item.State == "ready" || item.State == "merged" {
		return true
	}
	if len(item.Rounds) == 0 {
		return false
	}
	last := item.Rounds[len(item.Rounds)-1]
	if last.Review == nil || last.Review.Outcome != "complete" {
		return false
	}
	repeat := factoryStepReviewRepeat(item, last)
	for _, finding := range last.Review.Findings {
		if factoryFindingSendsBack(finding, repeat) {
			return false
		}
	}
	return true
}

// factoryStepStates is where each step stands, from the journal and, when live
// is not nil, the running implementer's checkout. It answers one entry for every
// step, in plan order.
func factoryStepStates(item FactoryItem, steps []factoryPlanStep, live *factoryStepWork) []contract.FactoryOverviewStep {
	if len(steps) == 0 {
		return nil
	}
	var commits []FactoryStepCommit
	if live != nil {
		commits = live.Commits
	} else {
		for n := len(item.Rounds) - 1; n >= 0; n-- {
			if len(item.Rounds[n].StepCommits) > 0 {
				commits = item.Rounds[n].StepCommits
				break
			}
		}
	}
	commitByNumber := map[int]FactoryStepCommit{}
	commitIndex := map[int]int{}
	for n, c := range commits {
		if _, ok := commitByNumber[c.Number]; !ok {
			commitByNumber[c.Number] = c
			commitIndex[c.Number] = n
		}
	}

	var report *FactoryReport
	reportEnd := time.Time{}
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		r := item.Rounds[n]
		if r.Implementation == nil {
			continue
		}
		if len(r.Implementation.Steps) > 0 || r.Implementation.Outcome == "complete" {
			report = r.Implementation
			if n+1 < len(item.Rounds) {
				reportEnd = item.Rounds[n+1].StartedAt
			}
			break
		}
	}
	reported := map[int]string{}
	if report != nil {
		for _, s := range report.Steps {
			if _, ok := reported[s.Number]; !ok {
				reported[s.Number] = s.State
			}
		}
	}
	ruleOne := factoryStepRuleOne(item)

	states := make([]string, len(steps))
	for i, step := range steps {
		commit, committed := commitByNumber[step.Number]
		leftAfterCommit := committed && !reportEnd.IsZero() && commit.At.After(reportEnd)
		switch {
		case ruleOne:
			states[i] = contract.FactoryOverviewStepDone
		case reported[step.Number] == "left" && !leftAfterCommit:
			states[i] = contract.FactoryOverviewStepLeft
		case committed || reported[step.Number] == "done":
			states[i] = contract.FactoryOverviewStepDone
		case live == nil && report != nil && report.Outcome == "complete":
			states[i] = contract.FactoryOverviewStepUnconfirmed
		default:
			states[i] = contract.FactoryOverviewStepPending
		}
	}

	if live != nil {
		chosen := -1
		lowestPending := -1
		for i, step := range steps {
			if states[i] != contract.FactoryOverviewStepPending {
				continue
			}
			if lowestPending == -1 {
				lowestPending = i
			}
			exclusive := false
			for _, path := range step.Files {
				if !factoryContainsString(live.Touched, path) {
					continue
				}
				shared := false
				for j, other := range steps {
					if j != i && factoryContainsString(other.Files, path) {
						shared = true
						break
					}
				}
				if !shared {
					exclusive = true
					break
				}
			}
			if exclusive && (chosen == -1 || step.Number < steps[chosen].Number) {
				chosen = i
			}
		}
		if chosen == -1 {
			chosen = lowestPending
		}
		if chosen >= 0 {
			states[chosen] = contract.FactoryOverviewStepDoing
		}
	}

	out := make([]contract.FactoryOverviewStep, len(steps))
	for i, step := range steps {
		out[i] = contract.FactoryOverviewStep{Number: step.Number, Title: step.Title, State: states[i]}
		if idx, ok := commitIndex[step.Number]; ok {
			commit := commits[idx]
			var start time.Time
			if idx > 0 {
				start = commits[idx-1].At
			} else {
				for n := len(item.Rounds) - 1; n >= 0; n-- {
					r := item.Rounds[n]
					if r.StartedAt.IsZero() || r.StartedAt.After(commit.At) {
						continue
					}
					start = r.StartedAt
					break
				}
			}
			if !start.IsZero() && !commit.At.Before(start) && !factoryRoundBoundaryBetween(item, start, commit.At) {
				out[i].Seconds = int64(commit.At.Sub(start) / time.Second)
			}
		}
	}
	return out
}

// factoryRoundBoundaryBetween reports whether any round started after start and
// at or before end.
func factoryRoundBoundaryBetween(item FactoryItem, start, end time.Time) bool {
	for _, r := range item.Rounds {
		if r.StartedAt.IsZero() {
			continue
		}
		if r.StartedAt.After(start) && !r.StartedAt.After(end) {
			return true
		}
	}
	return false
}

func factoryContainsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// factoryStepsReviewSection asks a reviewer to check the steps that are left or
// unconfirmed. It is empty when there are none.
func factoryStepsReviewSection(item FactoryItem) string {
	plan, _ := factoryItemPlan(item)
	steps := factoryPlanSteps(plan)
	if len(steps) == 0 {
		return ""
	}
	states := factoryStepStates(item, steps, nil)
	var lines []string
	for _, step := range states {
		switch step.State {
		case contract.FactoryOverviewStepLeft:
			lines = append(lines, fmt.Sprintf("- Task %d: %s (it says this is left)\n", step.Number, step.Title))
		case contract.FactoryOverviewStepUnconfirmed:
			lines = append(lines, fmt.Sprintf("- Task %d: %s (its report does not say)\n", step.Number, step.Title))
		}
	}
	if len(lines) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("The implementer did not confirm these plan steps:\n")
	for _, line := range lines {
		b.WriteString(line)
	}
	b.WriteString("Look for each in the change. One that is missing or unfinished is a blocking finding that names the task; one that is there needs no mention.\n")
	return b.String()
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}
