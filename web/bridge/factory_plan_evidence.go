package bridge

import (
	"context"
	"path"
	"strings"
)

// factoryPlanCommands reads the plan's own test commands: every task's
// `**Verify` paragraph (outside code fences, to the next blank line), and each
// code span in it of two or more words. A span is split on spaces honouring
// single and double quotes; a span with an unclosed quote, a shell metacharacter
// outside quotes, or one a pre-push check refuses cannot run by itself, and is
// returned in unrunnable. Repeats are dropped.
func factoryPlanCommands(plan string) (commands [][]string, unrunnable []string) {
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
	seenCmd := map[string]bool{}
	seenBad := map[string]bool{}
	addBad := func(span string) {
		if span == "" || seenBad[span] {
			return
		}
		seenBad[span] = true
		unrunnable = append(unrunnable, span)
	}
	inTask := false
	for n := 0; n < len(lines); n++ {
		if fenced[n] {
			continue
		}
		trimmed := strings.TrimSpace(lines[n])
		if strings.HasPrefix(trimmed, "## ") || strings.HasPrefix(trimmed, "##\t") {
			inTask = factoryPlanTaskHeading.MatchString(lines[n])
			continue
		}
		if !inTask || !strings.HasPrefix(trimmed, "**Verify") {
			continue
		}
		para := []string{}
		for j := n; j < len(lines) && strings.TrimSpace(lines[j]) != ""; j++ {
			para = append(para, lines[j])
		}
		for _, line := range para {
			for _, m := range factoryStepBacktick.FindAllStringSubmatch(line, -1) {
				span := strings.TrimSpace(m[1])
				if len(strings.Fields(span)) < 2 {
					continue
				}
				args, ok := factorySplitCommandSpan(span)
				if !ok || factoryValidatePrePushCheck(&FactoryPrePushCheck{Command: args}) != nil {
					addBad(span)
					continue
				}
				key := strings.Join(args, "\x00")
				if seenCmd[key] {
					continue
				}
				seenCmd[key] = true
				commands = append(commands, args)
			}
		}
	}
	return commands, unrunnable
}

// factorySplitCommandSpan splits one code span into a command and its
// arguments on spaces, honouring single and double quotes. It answers false for
// an unclosed quote, a shell metacharacter outside quotes, or an empty command.
func factorySplitCommandSpan(span string) ([]string, bool) {
	var args []string
	var cur strings.Builder
	inArg := false
	var quote rune
	flush := func() {
		if inArg {
			args = append(args, cur.String())
			cur.Reset()
			inArg = false
		}
	}
	for _, r := range span {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
				continue
			}
			cur.WriteRune(r)
			inArg = true
		case r == '\'' || r == '"':
			quote = r
			inArg = true
		case r == ' ' || r == '\t':
			flush()
		case strings.ContainsRune("|&;<>$*`", r):
			return nil, false
		default:
			cur.WriteRune(r)
			inArg = true
		}
	}
	if quote != 0 {
		return nil, false
	}
	flush()
	if len(args) == 0 {
		return nil, false
	}
	return args, true
}

// factoryUnplannedPaths lists the changed files no step's Files line and no
// declared touch allows. The item's own factory folder (the plan, spec and
// approved inputs the seed commit writes) is always allowed, because the diff
// against the target base includes it and no step names it. An entry ending in
// "/" is a directory and everything under it; a line reference on an entry is
// stripped; an entry the touch normaliser refuses is skipped rather than
// allowed to match everything.
func factoryUnplannedPaths(itemID, plan string, touches, changed []string) []string {
	var allowed []string
	if itemID = strings.TrimSpace(itemID); itemID != "" {
		allowed = append(allowed, "docs/marshal-factory/"+itemID+"/**")
	}
	for _, step := range factoryPlanSteps(plan) {
		for _, raw := range step.Files {
			entry := strings.TrimSpace(factoryPlanLineRef.ReplaceAllString(strings.TrimSpace(raw), ""))
			if entry == "" {
				continue
			}
			if strings.HasSuffix(entry, "/") {
				entry += "**"
			}
			allowed = append(allowed, entry)
		}
	}
	allowed = append(allowed, touches...)
	var patterns []string
	for _, raw := range allowed {
		cleaned, err := factoryNormalizeTouch(raw)
		if err != nil {
			continue
		}
		patterns = append(patterns, cleaned)
	}
	var unplanned []string
	for _, file := range changed {
		file = path.Clean(strings.TrimSpace(file))
		if file == "" || file == "." {
			continue
		}
		if !factoryChangedPathAllowed(patterns, file) {
			unplanned = append(unplanned, file)
		}
	}
	return unplanned
}

// factoryChangedPathAllowed reports whether one repository-relative file matches
// any allowed pattern: an exact path, a "dir/**" prefix, or path.Match per
// segment.
func factoryChangedPathAllowed(patterns []string, file string) bool {
	for _, pattern := range patterns {
		if prefix, ok := factoryPathPrefix(pattern); ok {
			if prefix == "" || strings.HasPrefix(file, prefix+"/") {
				return true
			}
			continue
		}
		ps, fs := strings.Split(pattern, "/"), strings.Split(file, "/")
		if len(ps) != len(fs) {
			continue
		}
		matched := true
		for n := range ps {
			ok, err := path.Match(ps[n], fs[n])
			if err != nil || !ok {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

// factoryPrePushPlanEvidence builds the plan evidence for one pushed head when
// the item's review choice is on. It answers nil when the changed files cannot
// be read or the checkout moved or is dirty after running the plan's commands.
func (h *factoryLocalHost) factoryPrePushPlanEvidence(ctx context.Context, item FactoryItem, dir, base, head string, out *FactoryOutcome) *FactoryPlanEvidence {
	plan, config := factoryItemPlan(item)
	changed, err := h.git.publishChangedPaths(ctx, dir, base, head)
	if err != nil {
		return nil
	}
	unplanned := factoryUnplannedPaths(item.ID, plan, config.Touches, changed)
	ev := &FactoryPlanEvidence{BaseSHA: base, HeadSHA: head, UnplannedCount: len(unplanned)}
	if len(unplanned) > 20 {
		ev.Unplanned = append([]string(nil), unplanned[:20]...)
	} else if len(unplanned) > 0 {
		ev.Unplanned = append([]string(nil), unplanned...)
	}
	ev.Checked = out.PrePush != nil && out.PrePush.Passed
	approval := factoryPrePushApproval(item)
	if approval == nil || len(approval.Config.ExpectedChecks) != 0 ||
		approval.Config.PrePushCheck != nil || strings.TrimSpace(approval.Config.PrePublishProfile) != "" {
		return ev
	}
	commands, unrunnable := factoryPlanCommands(plan)
	ev.Checked = false
	// The runnable commands still run when another cannot: the list of what
	// ran is what the item's page and the pull request show, and Checked stays
	// false because one command could not run by itself.
	allPassed := len(commands) > 0
	for _, argv := range commands {
		res := factoryRunPrePushCheck(ctx, dir, &FactoryPrePushCheck{Command: argv}, base)
		passed := res.Ran && res.Passed && !res.Unrunnable
		ev.Commands = append(ev.Commands, FactoryPrePush{Command: append([]string(nil), argv...), DurationMillis: res.Duration.Milliseconds(), Passed: passed})
		if !passed {
			allPassed = false
			break
		}
	}
	ev.Checked = allPassed && len(unrunnable) == 0
	stateHead, _, _, dirty, err := h.git.state(ctx, dir)
	if err != nil || stateHead != head || dirty {
		return nil
	}
	return ev
}
