package bridge

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// factoryPlanLabel matches a line that starts one of a plan header's bold
// labels: "**Spec:** …", "**Base commit.** …".
var factoryPlanLabel = regexp.MustCompile(`^\*\*[A-Z][^*]{0,60}[.:]\*\*`)

// factoryOverview works out the item's overview at now. live is the running
// implementer's checkout, or nil. waiting and since are the queue's own answer
// to who has the next move.
func factoryOverview(item FactoryItem, live *factoryStepWork, waiting string, since, now time.Time) contract.FactoryItemOverview {
	plan, conf := factoryItemPlan(item)
	out := contract.FactoryItemOverview{ItemID: item.ID, Goal: factoryPlanGoal(plan)}

	steps := factoryPlanSteps(plan)
	overviewSteps := factoryStepStates(item, steps, live)
	if overviewSteps == nil {
		overviewSteps = []contract.FactoryOverviewStep{}
	}
	out.Steps = overviewSteps

	out.Changed = factoryOverviewChanged(item)
	out.Now = factoryOverviewNow(item, steps, overviewSteps, live, waiting, since)
	out.Rounds = factoryOverviewRounds(item, now)
	out.Workers = factoryOverviewWorkers(item, overviewSteps, now)
	out.Review = factoryOverviewReview(item, plan, conf)
	return out
}

// factoryOverviewReview builds the item's Review part: absent once the item is
// over. It lists the plan's own commands when no other check is configured, and
// the line says what happened at the newest round.
func factoryOverviewReview(item FactoryItem, plan string, conf FactoryConfig) *contract.FactoryOverviewReview {
	switch item.State {
	case "closed", "merged", "discarded":
		return nil
	}
	out := &contract.FactoryOverviewReview{CanChange: item.State != "ready"}
	if item.ReviewChoice != nil {
		out.SkipIfClean = item.ReviewChoice.SkipIfClean
	}
	out.Suggested = factoryPlanSuggestsReviewSkip(plan)
	if len(conf.ExpectedChecks) == 0 && conf.PrePushCheck == nil && strings.TrimSpace(conf.PrePublishProfile) == "" {
		commands, unrunnable := factoryPlanCommands(plan)
		for _, c := range commands {
			out.Commands = append(out.Commands, strings.Join(c, " "))
		}
		out.Unrunnable = unrunnable
	}
	if len(item.Rounds) > 0 {
		r := item.Rounds[len(item.Rounds)-1]
		out.Line = factoryOverviewReviewLine(item, r)
	}
	return out
}

// factoryPlanSuggestsReviewSkip reports whether a plan asks for the skip in a
// line before its first task heading.
func factoryPlanSuggestsReviewSkip(plan string) bool {
	for _, line := range strings.Split(plan, "\n") {
		trimmed := strings.TrimSpace(line)
		if factoryPlanTaskHeading.MatchString(trimmed) {
			break
		}
		if strings.EqualFold(strings.Join(strings.Fields(trimmed), " "), "**Review:** skip if everything passes") {
			return true
		}
	}
	return false
}

// factoryOverviewReviewLine answers what happened to the newest round's review:
// skipped by the person's choice, or the reason it ran anyway.
func factoryOverviewReviewLine(item FactoryItem, r FactoryRound) string {
	if r.ReviewSkip != nil && r.ReviewSkip.HeadSHA != "" && r.ReviewSkip.HeadSHA == r.HeadSHA {
		return "Not reviewed, by your choice."
	}
	for n := len(item.History) - 1; n >= 0; n-- {
		ev := item.History[n]
		if !r.StartedAt.IsZero() && ev.At.Before(r.StartedAt) {
			break
		}
		if ev.Kind != "review_not_skipped" {
			continue
		}
		if r.HeadSHA != "" && !strings.Contains(ev.Message, r.HeadSHA) {
			continue
		}
		if _, reason, ok := strings.Cut(ev.Message, ": "); ok {
			return "Reviewed anyway: " + reason
		}
	}
	return ""
}

// factoryPlanGoal is the plan's stated goal as one paragraph, cut at a sentence
// end to 400 characters. It answers "" when the plan states none.
func factoryPlanGoal(plan string) string {
	if strings.TrimSpace(plan) == "" {
		return ""
	}
	lines := strings.Split(plan, "\n")
	limit := len(lines)
	for i, line := range lines {
		if factoryPlanTaskHeading.MatchString(line) {
			limit = i
			break
		}
	}
	for i := 0; i < limit; i++ {
		trimmed := strings.TrimSpace(lines[i])
		var rest string
		matched := false
		for _, label := range []string{"**Goal.**", "**Goal:**", "Goal:"} {
			if strings.HasPrefix(trimmed, label) {
				rest = strings.TrimSpace(strings.TrimPrefix(trimmed, label))
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		para := []string{}
		if rest != "" {
			para = append(para, rest)
		}
		for j := i + 1; j < limit && strings.TrimSpace(lines[j]) != ""; j++ {
			if factoryPlanLabel.MatchString(strings.TrimSpace(lines[j])) {
				break
			}
			para = append(para, strings.TrimSpace(lines[j]))
		}
		if text := strings.Join(para, " "); text != "" {
			return factoryCutGoal(text)
		}
	}
	for i := 0; i < limit; i++ {
		trimmed := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.TrimSpace(strings.TrimLeft(trimmed, "#")) != "Goal" {
			continue
		}
		j := i + 1
		for j < limit && strings.TrimSpace(lines[j]) == "" {
			j++
		}
		var para []string
		for ; j < limit && strings.TrimSpace(lines[j]) != ""; j++ {
			if factoryPlanLabel.MatchString(strings.TrimSpace(lines[j])) {
				break
			}
			para = append(para, strings.TrimSpace(lines[j]))
		}
		if text := strings.Join(para, " "); text != "" {
			return factoryCutGoal(text)
		}
	}
	return ""
}

// factoryCutGoal cuts a goal paragraph at a sentence end within 400 characters.
func factoryCutGoal(text string) string {
	runes := []rune(text)
	if len(runes) <= 400 {
		return text
	}
	cut := runes[:400]
	for i := len(cut) - 1; i >= 0; i-- {
		if cut[i] != '.' && cut[i] != '!' && cut[i] != '?' {
			continue
		}
		if i == len(cut)-1 || cut[i+1] == ' ' {
			return strings.TrimSpace(string(cut[:i+1]))
		}
	}
	return strings.TrimSpace(string(cut))
}

// factoryFirstSentences is the first n sentences of text on one line. A dot
// inside a word, a path or a code span does not end a sentence.
func factoryFirstSentences(text string, n int) string {
	clean := strings.Join(strings.Fields(text), " ")
	if clean == "" || n <= 0 {
		return ""
	}
	runes := []rune(clean)
	var b strings.Builder
	count := 0
	inCode := false
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		b.WriteRune(r)
		if r == '`' {
			inCode = !inCode
			continue
		}
		if inCode {
			continue
		}
		if r != '.' && r != '!' && r != '?' {
			continue
		}
		if i+1 < len(runes) && runes[i+1] != ' ' {
			continue
		}
		count++
		if count == n {
			break
		}
	}
	return strings.TrimSpace(b.String())
}

// factoryOverviewChanged is the newest round's account of what changed.
func factoryOverviewChanged(item FactoryItem) *contract.FactoryOverviewChanged {
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		r := item.Rounds[n]
		if r.Implementation == nil {
			continue
		}
		text := strings.TrimSpace(r.Implementation.PlainSummary)
		if text == "" {
			text = factoryFirstSentences(r.Implementation.Summary, 2)
		}
		if text == "" {
			continue
		}
		return &contract.FactoryOverviewChanged{Text: text, Round: r.Number}
	}
	return nil
}

// factoryOverviewInFlightEffect is the newest effect when it is in flight.
func factoryOverviewInFlightEffect(item FactoryItem) *FactoryEffect {
	if len(item.Effects) == 0 {
		return nil
	}
	e := item.Effects[len(item.Effects)-1]
	if !factoryTimelineInFlight(e) {
		return nil
	}
	return &e
}

// factoryOverviewEffectRound is the round an effect belongs to, or 0 when no
// record names one. Every review effect takes its round from
// factoryRoundForEffect, the one answer the statistics use too, so a review
// that carries a number is still checked against its round and its approval
// revision. Any other effect keeps its journalled number.
func factoryOverviewEffectRound(item FactoryItem, e FactoryEffect) int {
	if e.Kind == "review" {
		if r, ok := factoryRoundForEffect(item, e); ok {
			return r.Number
		}
		return 0
	}
	return e.Round
}

// factoryOverviewRoundCauses is a round's recorded causes, derived from the
// journal when the record names none.
func factoryOverviewRoundCauses(item FactoryItem, round int) []string {
	if round <= 0 {
		return nil
	}
	if r, ok := factoryRoundNumbered(item, round); ok && len(r.Causes) > 0 {
		return r.Causes
	}
	at := len(item.Effects)
	if r, ok := factoryRoundNumbered(item, round); ok && r.ImplementEffectID != "" {
		at = factoryEffectAt(item, r.ImplementEffectID)
	}
	return factoryRoundCauseNames(item, round, at)
}

func factoryOverviewNow(item FactoryItem, steps []factoryPlanStep, overviewSteps []contract.FactoryOverviewStep, live *factoryStepWork, waiting string, since time.Time) contract.FactoryOverviewNow {
	inFlight := factoryOverviewInFlightEffect(item)
	causes := func() []string {
		if inFlight == nil {
			return nil
		}
		return factoryOverviewRoundCauses(item, inFlight.Round)
	}
	if item.State == "closed" || item.State == "merged" {
		title := "Closed without merging"
		if factoryOverviewMerged(item) {
			title = "Merged"
		}
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowOver, Title: title, Since: since}
	}
	if item.State == "draft" {
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowPerson, Title: "Waiting for your approval", Since: since}
	}
	if item.Hold != nil {
		at := item.Hold.Since
		if at.IsZero() {
			at = item.UpdatedAt
		}
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowPerson, Title: "On hold", Since: at}
	}
	if item.Decision != nil {
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowPerson, Title: "It needs you", Since: item.Decision.CreatedAt}
	}
	if item.State == "stopped" {
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowPerson, Title: "Paused", Since: since}
	}
	if item.State == "ready" {
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowReady, Title: "Ready to merge", Detail: factoryOverviewReadyDetail(item), Since: since}
	}
	if inFlight != nil && inFlight.Kind == "implement" {
		detail := factoryOverviewLastStepDetail(item, steps, live)
		switch {
		case factoryCauseNamed(causes(), contract.FactoryRoundCauseReview):
			return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: "Fixing what the review found", Detail: detail, Since: inFlight.CreatedAt}
		case factoryCauseNamed(causes(), contract.FactoryRoundCauseCI):
			return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: "Fixing the failed checks", Detail: detail, Since: inFlight.CreatedAt}
		case factoryCauseNamed(causes(), contract.FactoryRoundCauseConflict):
			return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: "Resolving a conflict with the target branch", Detail: detail, Since: inFlight.CreatedAt}
		}
		for _, step := range overviewSteps {
			if step.State == contract.FactoryOverviewStepDoing {
				return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: fmt.Sprintf("Building step %d of %d: %s", step.Number, len(overviewSteps), step.Title), Detail: detail, Since: inFlight.CreatedAt}
			}
		}
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: "Building the change", Detail: detail, Since: inFlight.CreatedAt}
	}
	if inFlight != nil && inFlight.Kind == "review" {
		round := factoryOverviewEffectRound(item, *inFlight)
		if round == 0 {
			return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: "Reviewing the change", Since: inFlight.CreatedAt}
		}
		if r, ok := factoryRoundNumbered(item, round); ok && r.OCRRun != nil && r.OCRRun.State == factoryOCRStateRunning {
			return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: fmt.Sprintf("Reviewing round %d: the automated review is running", round), Detail: "The reviewer starts when it is done.", Since: inFlight.CreatedAt}
		}
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: fmt.Sprintf("Reviewing round %d", round), Since: inFlight.CreatedAt}
	}
	if inFlight != nil {
		switch inFlight.Kind {
		case "spawn", "resume":
			role := strings.TrimSpace(inFlight.WorkerRole)
			if role == "" {
				role = "worker"
			}
			return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: "Starting the " + role, Since: inFlight.CreatedAt}
		case "publish", "create_pr":
			return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: "Sending the change to its pull request", Since: inFlight.CreatedAt}
		case "stack", "restack", "update", "freshrun":
			return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: "Bringing the branch up to date", Since: inFlight.CreatedAt}
		default:
			return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWorking, Title: "Finishing the round", Since: inFlight.CreatedAt}
		}
	}
	switch waiting {
	case contract.FactoryWaitingChecks, contract.FactoryWaitingTarget:
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWaiting, Title: "Waiting for its checks", Since: since}
	case contract.FactoryWaitingNeed, contract.FactoryWaitingNotAlongside:
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWaiting, Title: "Waiting for another work item", Since: since}
	case contract.FactoryWaitingLane, contract.FactoryWaitingSlot:
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWaiting, Title: "Waiting for a free worker", Since: since}
	case contract.FactoryWaitingDisk:
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWaiting, Title: "Waiting for disk space", Since: since}
	case contract.FactoryWaitingProvider:
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWaiting, Title: "Waiting for the model provider", Since: since}
	case contract.FactoryWaitingForge:
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWaiting, Title: "Waiting for the code host", Since: since}
	case contract.FactoryWaitingHost, contract.FactoryWaitingUnreachable:
		return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWaiting, Title: "Waiting for its machine", Since: since}
	}
	return contract.FactoryOverviewNow{Kind: contract.FactoryOverviewNowWaiting, Title: "Between steps", Since: since}
}

// factoryOverviewMerged reports whether the item is merged, told as
// marshalStoryEventLine tells it.
func factoryOverviewMerged(item FactoryItem) bool {
	if item.State == "merged" {
		return true
	}
	effects := map[string]string{}
	for _, e := range item.Effects {
		effects[e.ID] = e.Kind
	}
	for n := len(item.History) - 1; n >= 0; n-- {
		if line, ok := marshalStoryEventLine(item.History[n], effects); ok && line.Kind == contract.MarshalStoryMerged {
			return true
		}
	}
	return false
}

// factoryOverviewReadyDetail is what the ready item's box says under its title.
func factoryOverviewReadyDetail(item FactoryItem) string {
	reviews := 0
	for _, r := range item.Rounds {
		if r.Review != nil && r.Review.Outcome == "complete" {
			reviews++
		}
	}
	var parts []string
	if n := len(item.Rounds); n > 0 {
		r := item.Rounds[n-1]
		if r.ReviewSkip != nil && r.ReviewSkip.HeadSHA != "" && r.ReviewSkip.HeadSHA == r.HeadSHA {
			parts = append(parts, "Not reviewed, by your choice.")
		}
	}
	switch {
	case reviews == 1:
		parts = append(parts, "Reviewed once.")
	case reviews > 1:
		parts = append(parts, fmt.Sprintf("Reviewed %d times.", reviews))
	}
	var ci *FactoryCI
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		if item.Rounds[n].CI != nil && len(item.Rounds[n].CI.Checks) > 0 {
			ci = item.Rounds[n].CI
			break
		}
	}
	if ci != nil {
		passed := true
		for _, check := range ci.Checks {
			switch check.Conclusion {
			case "success", "neutral", "skipped":
			default:
				passed = false
			}
		}
		if passed {
			parts = append(parts, fmt.Sprintf("All %d checks passed.", len(ci.Checks)))
		}
	}
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		r := item.Rounds[n]
		if r.Review == nil || r.Review.Outcome != "complete" {
			continue
		}
		nits := 0
		for _, f := range r.Review.Findings {
			if f.Severity == "nit" {
				nits++
			}
		}
		if nits == 1 {
			parts = append(parts, "1 small note was left open.")
		} else if nits > 1 {
			parts = append(parts, fmt.Sprintf("%d small notes were left open.", nits))
		}
		break
	}
	return strings.Join(parts, " ")
}

// factoryOverviewLastStepDetail is the newest step commit named in the plan.
func factoryOverviewLastStepDetail(item FactoryItem, steps []factoryPlanStep, live *factoryStepWork) string {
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
	if len(commits) == 0 {
		return ""
	}
	newest := commits[0]
	for _, c := range commits[1:] {
		if c.At.After(newest.At) {
			newest = c
		}
	}
	title := fmt.Sprintf("Task %d", newest.Number)
	for _, step := range steps {
		if step.Number == newest.Number {
			title = step.Title
			break
		}
	}
	return fmt.Sprintf("Last finished step: %s.", title)
}

func factoryOverviewRoundPhase(kind string) string {
	switch kind {
	case contract.FactorySpanWorking:
		return contract.FactoryOverviewPhaseBuild
	case contract.FactorySpanChecks, contract.FactorySpanPrePublish:
		return contract.FactoryOverviewPhaseChecks
	case contract.FactorySpanReviewing:
		return contract.FactoryOverviewPhaseReview
	case contract.FactorySpanPerson:
		return contract.FactoryOverviewPhasePerson
	}
	return ""
}

// factoryOverviewRounds builds each round's times and what came of it, newest
// first.
func factoryOverviewRounds(item FactoryItem, now time.Time) []contract.FactoryOverviewRound {
	tl := factoryTimeline(item, item.CreatedAt, now)
	byNumber := map[int]*contract.FactoryOverviewRound{}
	itemRound := map[int]FactoryRound{}
	for _, r := range item.Rounds {
		itemRound[r.Number] = r
		if _, ok := byNumber[r.Number]; !ok {
			byNumber[r.Number] = &contract.FactoryOverviewRound{Number: r.Number, StartedAt: r.StartedAt}
		}
	}
	effectRound := map[string]int{}
	for _, e := range item.Effects {
		effectRound[e.ID] = factoryOverviewEffectRound(item, e)
	}
	roundForStart := func(at time.Time) int {
		best := 0
		var bestAt time.Time
		for _, r := range item.Rounds {
			if r.StartedAt.IsZero() || r.StartedAt.After(at) {
				continue
			}
			if best == 0 || !r.StartedAt.Before(bestAt) {
				best = r.Number
				bestAt = r.StartedAt
			}
		}
		return best
	}
	for _, span := range tl.Spans {
		round := 0
		if span.EffectID != "" {
			if n := effectRound[span.EffectID]; n > 0 {
				round = n
			}
		}
		if round == 0 {
			round = roundForStart(span.Start)
		}
		if round <= 0 {
			continue
		}
		target := byNumber[round]
		if target == nil {
			continue
		}
		end := span.End
		if end.IsZero() {
			end = now
		}
		if !end.After(span.Start) {
			continue
		}
		secs := int64(end.Sub(span.Start) / time.Second)
		switch span.Kind {
		case contract.FactorySpanWorking:
			target.BuildSeconds += secs
		case contract.FactorySpanChecks, contract.FactorySpanPrePublish:
			target.ChecksSeconds += secs
		case contract.FactorySpanReviewing:
			target.ReviewSeconds += secs
		case contract.FactorySpanPerson:
			target.PersonSeconds += secs
		}
		if span.End.IsZero() {
			if phase := factoryOverviewRoundPhase(span.Kind); phase != "" {
				target.Phase = phase
			}
		}
	}
	numbers := make([]int, 0, len(byNumber))
	for n := range byNumber {
		numbers = append(numbers, n)
	}
	for i := 1; i < len(numbers); i++ {
		for j := i; j > 0 && numbers[j] > numbers[j-1]; j-- {
			numbers[j], numbers[j-1] = numbers[j-1], numbers[j]
		}
	}
	out := make([]contract.FactoryOverviewRound, 0, len(numbers))
	for _, number := range numbers {
		round := byNumber[number]
		src := itemRound[number]
		ended := src.FinishedAt
		if ended.IsZero() {
			if next, ok := itemRound[number+1]; ok {
				ended = next.StartedAt
			}
		}
		if ended.IsZero() {
			if closedAt, ok := factoryTimelineClosed(item); ok {
				ended = closedAt
			}
		}
		round.EndedAt = ended
		if !ended.IsZero() {
			round.Phase = ""
		}
		round.Line = factoryOverviewRoundLine(item, src, ended.IsZero())
		out = append(out, *round)
	}
	return out
}

// factoryOverviewRoundLine is the one line on what came of a round.
func factoryOverviewRoundLine(item FactoryItem, r FactoryRound, running bool) string {
	if r.ReviewSkip != nil && r.ReviewSkip.HeadSHA != "" && r.ReviewSkip.HeadSHA == r.HeadSHA {
		return "Not reviewed, by your choice."
	}
	var next *FactoryRound
	for i := range item.Rounds {
		if item.Rounds[i].Number == r.Number+1 {
			next = &item.Rounds[i]
			break
		}
	}
	if next != nil {
		causes := factoryOverviewRoundCauses(item, next.Number)
		if len(causes) > 0 {
			switch causes[0] {
			case contract.FactoryRoundCauseReview:
				if r.Review != nil {
					repeat := factoryRoundReviewRepeat(item, r)
					var titles []string
					for _, finding := range r.Review.Findings {
						if factoryFindingSendsBack(finding, repeat) {
							titles = append(titles, finding.Title)
						}
					}
					if len(titles) == 1 {
						return "Sent back: 1 fault. " + titles[0]
					}
					if len(titles) > 1 {
						return fmt.Sprintf("Sent back: %d faults. The first: %s", len(titles), titles[0])
					}
				}
			case contract.FactoryRoundCauseCI:
				return "Its checks failed."
			case contract.FactoryRoundCauseConflict:
				return "It conflicted with the target branch."
			default:
				return fmt.Sprintf("Continued in round %d.", next.Number)
			}
		}
	}
	if r.Review != nil && r.Review.Outcome == "complete" {
		nits := 0
		for _, finding := range r.Review.Findings {
			if finding.Severity == "nit" {
				nits++
			}
		}
		switch {
		case nits == 1:
			return "Passed review with 1 small note."
		case nits > 1:
			return fmt.Sprintf("Passed review with %d small notes.", nits)
		}
		return "Passed review."
	}
	if running && factoryCauseNamed(factoryOverviewRoundCauses(item, r.Number), contract.FactoryRoundCauseReview) {
		return fmt.Sprintf("Fixes what round %d found.", r.Number-1)
	}
	return ""
}

// factoryOverviewWorkers is each worker's row, newest first.
func factoryOverviewWorkers(item FactoryItem, steps []contract.FactoryOverviewStep, now time.Time) []contract.FactoryOverviewWorker {
	tl := factoryTimeline(item, item.CreatedAt, now)
	workers := make([]contract.FactoryOverviewWorker, 0, len(item.Workers))
	seen := map[string]bool{}
	for n := len(item.Workers) - 1; n >= 0; n-- {
		w := item.Workers[n]
		if w.AgentID == "" || seen[w.AgentID] {
			continue
		}
		seen[w.AgentID] = true
		var effects []FactoryEffect
		effectIDs := map[string]bool{}
		for _, e := range item.Effects {
			if (e.Kind == "implement" || e.Kind == "review" || e.Kind == "describe") && e.Worker != nil && e.Worker.AgentID == w.AgentID {
				effects = append(effects, e)
				effectIDs[e.ID] = true
			}
		}
		var secs int64
		for _, span := range tl.Spans {
			if span.EffectID == "" || !effectIDs[span.EffectID] {
				continue
			}
			end := span.End
			if end.IsZero() {
				end = now
			}
			if end.After(span.Start) {
				secs += int64(end.Sub(span.Start) / time.Second)
			}
		}
		row := contract.FactoryOverviewWorker{AgentID: w.AgentID, SessionID: w.SessionID, Role: w.Role, Seconds: secs}
		if len(effects) == 0 {
			row.State = contract.FactoryOverviewWorkerWaiting
			row.Line = "Not started yet"
			workers = append(workers, row)
			continue
		}
		for _, e := range effects {
			if r := factoryOverviewEffectRound(item, e); r > row.Round {
				row.Round = r
			}
		}
		newest := effects[len(effects)-1]
		newestRound := factoryOverviewEffectRound(item, newest)
		if factoryTimelineInFlight(newest) {
			row.State = contract.FactoryOverviewWorkerWorking
			switch newest.Kind {
			case "implement":
				row.Line = "Building"
				for _, step := range steps {
					if step.State == contract.FactoryOverviewStepDoing {
						row.Line = fmt.Sprintf("Working on step %d", step.Number)
						break
					}
				}
			case "review":
				row.Line = "Reviewing the change"
				if r, ok := factoryRoundNumbered(item, newestRound); ok && newestRound > 0 && r.OCRRun != nil && r.OCRRun.State == factoryOCRStateRunning {
					row.Line = "Waiting for the automated review"
				}
			default:
				row.Line = "Building"
			}
			workers = append(workers, row)
			continue
		}
		row.State = contract.FactoryOverviewWorkerFinished
		switch {
		case newest.Kind == "review" && newestRound == 0:
			row.Line = "Finished the review"
		case newest.Kind == "review":
			if factoryReviewSentBack(item, newestRound) {
				row.Line = "Finished, sent it back"
			} else {
				row.Line = "Finished, passed it"
			}
		case newestRound > 0:
			row.Line = fmt.Sprintf("Finished round %d", newestRound)
		default:
			row.Line = "Finished"
		}
		workers = append(workers, row)
	}
	return workers
}

// factoryReviewSentBack reports whether the round's review failed or reported a
// finding that sends the item back.
func factoryReviewSentBack(item FactoryItem, round int) bool {
	r, ok := factoryRoundNumbered(item, round)
	if !ok || r.Review == nil {
		return false
	}
	if r.Review.Outcome != "complete" {
		return true
	}
	repeat := factoryRoundReviewRepeat(item, r)
	for _, finding := range r.Review.Findings {
		if factoryFindingSendsBack(finding, repeat) {
			return true
		}
	}
	return false
}

// factoryLiveStepWork reads the implementer's checkout with the paths it has
// touched, or answers nil when it cannot be read.
func (a *factoryAPI) factoryLiveStepWork(ctx context.Context, item FactoryItem) *factoryStepWork {
	if a == nil || a.fleet == nil || a.fleet.git == nil || a.fleet.ws == nil {
		return nil
	}
	worker := factoryWorker(item, "implementer")
	if worker == nil {
		return nil
	}
	agent, ok := a.fleet.ws.Agent(worker.AgentID)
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
	work, err := a.fleet.git.readFactoryStepWork(ctx, dir, item.BaseSHA, true)
	if err != nil {
		return nil
	}
	return &work
}

// factoryItemOverviewRoute serves GET /api/factory/items/{id}/overview.
func (s *Server) factoryItemOverviewRoute(api FactoryAPI) {
	s.mux.HandleFunc("GET /api/factory/items/{id}/overview", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		item, err := api.Get(id)
		if err != nil {
			if errors.Is(err, ErrFactoryNotFound) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "unknown factory item"})
				return
			}
			factoryWriteError(w, err, id, 0)
			return
		}
		concrete, ok := api.(*factoryAPI)
		if !ok {
			writeJSON(w, http.StatusOK, factoryOverview(item, nil, "", time.Time{}, time.Now().UTC()))
			return
		}
		now := concrete.statusNow()
		waiting, since := "", time.Time{}
		if concrete.controller != nil {
			waiting, since = concrete.controller.factoryWaitingOn(item, now)
		}
		var live *factoryStepWork
		if e := factoryOverviewInFlightEffect(item); e != nil && e.Kind == "implement" {
			live = concrete.factoryLiveStepWork(r.Context(), item)
		}
		overview := factoryOverview(item, live, waiting, since, now)
		_, conf := factoryItemPlan(item)
		repoID, root := conf.RepoID, conf.ProjectRoot
		if repoID == "" {
			repoID = item.RepoID
		}
		if root == "" {
			root = item.ProjectRoot
		}
		var defaults *FactoryConfig
		if d, err := concrete.factoryCrewDefaults(repoID, root); err == nil {
			defaults = &d
		}
		var pools []FactoryProviderPool
		if concrete.store != nil {
			if settings, _, err := concrete.store.HostSettings(); err == nil {
				pools = settings.ProviderPools
			}
		}
		overview.Crew = factoryOverviewCrew(item, conf, defaults, pools)
		if item.State == "draft" && item.Draft.Brief != nil && len(item.Draft.Brief.Decisions) > 0 {
			overview.DecisionsChange = concrete.factoryThreadCanUpdate(item)
		}
		if item.State == "draft" && overview.Crew != nil {
			cctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
			err := concrete.factoryValidateRoutes(cctx, conf)
			cancel()
			if refusal, ok := factoryRefusalOf(err); ok {
				overview.Crew.Problem = refusal.Reason
				overview.Crew.ProblemField = refusal.Field
			}
		}
		writeJSON(w, http.StatusOK, overview)
	})
}
