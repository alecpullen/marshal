package bridge

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// factoryRetryBriefMax bounds the brief so a prompt never grows without limit.
const factoryRetryBriefMax = 4000

// factoryRetryFindingBodyMax and factoryRetryStopTextMax bound the pieces of a
// brief the prompt is told in full: a finding's body and the stop reason with
// the last report's summary.
const (
	factoryRetryFindingBodyMax = 600
	factoryRetryStopTextMax    = 800
)

// factoryRetryBrief is the instruction a retry of item's current decision
// should carry, or "" when the decision is absent, is a recovery, or has nothing
// to say.
func factoryRetryBrief(i FactoryItem) string {
	if i.Decision == nil || i.Decision.Kind == "recovery" {
		return ""
	}
	var brief string
	switch i.Decision.Kind {
	case "not_converging":
		brief = factoryNotConvergingBrief(i)
	case "worker_failed", "no_progress", "nothing_to_repair", "exhausted":
		brief = factoryStoppedBrief(i)
	default:
		return ""
	}
	if brief == "" {
		return ""
	}
	return factoryClipUTF8(brief, factoryRetryBriefMax)
}

// factoryNotConvergingBrief names the findings the newest review still sends
// the item back for, so the worker is told what to fix rather than "Continue".
// A finding a later review marked fixed and the newest raised again is named as
// re-raised, so the worker addresses the reviewer's specific case and adds a
// test that would fail without the fix.
func factoryNotConvergingBrief(i FactoryItem) string {
	reviews := factoryApprovalReviews(i)
	if len(reviews) == 0 {
		return ""
	}
	last := reviews[len(reviews)-1]
	if last.Round.Review == nil {
		return ""
	}
	var lines []string
	for _, f := range last.Round.Review.Findings {
		if !factoryFindingSendsBack(f, last.Repeat) {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "- [%s] %s (%s:%d): %s\n",
			f.Severity, f.Title, f.Path, f.Line,
			factoryClipUTF8(factoryReviewWords(f.Body), factoryRetryFindingBodyMax))
		if a, ok := factoryFindingMarkedFixed(reviews, last, f); ok {
			fmt.Fprintf(&b, "  Marked fixed in round %d, raised again in round %d: "+
				"address the reviewer's specific case, and add a test that fails without the fix.\n",
				a, last.Round.Number)
		}
		lines = append(lines, b.String())
	}
	if len(lines) == 0 {
		return ""
	}
	return "The reviews keep finding the following. Fix each one, and say in your report how each is fixed:\n" +
		strings.Join(lines, "")
}

// factoryFindingMarkedFixed reports whether an earlier review in reviews held a
// finding with the same path and title as f, and a later review's FindingAnswers
// answered that earlier finding fixed true. The first result is the earlier
// finding's round.
func factoryFindingMarkedFixed(reviews []factoryReviewed, last factoryReviewed, f ReviewFinding) (int, bool) {
	title := strings.ToLower(strings.TrimSpace(f.Title))
	for n := 0; n < len(reviews)-1; n++ {
		r := reviews[n]
		if r.Round.Review == nil {
			continue
		}
		for index, earlier := range r.Round.Review.Findings {
			if earlier.Path != f.Path || strings.ToLower(strings.TrimSpace(earlier.Title)) != title {
				continue
			}
			id := factoryEarlierFindingID(r.Round.Number, index)
			for m := n + 1; m < len(reviews); m++ {
				later := reviews[m]
				if later.Round.Review == nil {
					continue
				}
				if factoryFindingAnswerFixed(later.Round.Review.FindingAnswers, id) {
					return r.Round.Number, true
				}
			}
		}
	}
	return 0, false
}

// factoryStoppedBrief states why the item stopped, what its last round reported
// it changed, and the instruction to continue from the committed work.
func factoryStoppedBrief(i FactoryItem) string {
	var b strings.Builder
	fmt.Fprintf(&b, "The item stopped: %s\n",
		factoryClipUTF8(strings.TrimSpace(i.Decision.Reason), factoryRetryStopTextMax))
	if len(i.Rounds) > 0 {
		last := i.Rounds[len(i.Rounds)-1]
		if last.Implementation != nil {
			if summary := strings.TrimSpace(last.Implementation.Summary); summary != "" {
				fmt.Fprintf(&b, "The last round reported: %s\n",
					factoryClipUTF8(summary, factoryRetryStopTextMax))
			}
		}
	}
	b.WriteString("Continue from the committed work. Do not redo finished tasks.")
	return b.String()
}

// factoryRetryPlaceholder reports whether reason says nothing beyond "go on".
func factoryRetryPlaceholder(reason string) bool {
	s := strings.ToLower(strings.TrimSpace(reason))
	s = strings.TrimSuffix(s, ".")
	s = strings.TrimSuffix(s, "!")
	s = strings.TrimSpace(s)
	switch s {
	case "", "continue", "retry", "go", "ok", "go on", "retry from the studio":
		return true
	}
	return false
}

// factoryClipUTF8 shortens s to at most max bytes on a UTF-8 rune boundary.
func factoryClipUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
