package bridge

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// The review findings the factory will not act on are filed into the backlog
// (docs/factory-backlog/design.md): every nit a recorded review carries, every
// should-fix finding outside the repair on a repeat review that clears (design
// D5, which sends it here instead of back to the implementer), and every
// non-nit finding a person accepted at readiness. The reconciler files them
// after every item change and once over every item at start-up, so whatever
// happened while no bridge was running is filed when it next starts.

// The tags a filed entry carries, and the request-ID forms that make a
// repeated filing replay the entry it first answered.
const (
	backlogTagReview       = "review"
	backlogTagNit          = "nit"
	backlogTagShouldFix    = "should-fix"
	backlogTagAccepted     = "accepted"
	backlogRequestFinding  = "review-finding:%s:%d:%d"
	backlogRequestAccepted = "review-accepted:%s:%d:%d"
)

// backlogReviewCandidate is one finding the filing pass may file: its round,
// its index in that round's review, the finding, and whether the round's
// acceptance rather than its review is what carries it. OutsideRepair marks a
// should-fix finding outside the repair that the clearing review filed, and
// Deferred marks a should-fix finding whose deferral the reviewer accepted.
type backlogReviewCandidate struct {
	Round         FactoryRound
	Index         int
	Finding       ReviewFinding
	Accepted      bool
	OutsideRepair bool
	Deferred      bool
}

// backlogReviewCandidates lists the findings of an item the pass may file, in
// the order they are filed: rounds by number, and within a round the review's
// nits by index, the should-fix findings outside the repair when that review
// clears, then the acceptance's non-nit findings by index. A nameless finding
// is left out: the store refuses an empty title, and a finding with no title
// says nothing a person could act on.
func backlogReviewCandidates(item FactoryItem) []backlogReviewCandidate {
	rounds := make([]FactoryRound, len(item.Rounds))
	copy(rounds, item.Rounds)
	sort.Slice(rounds, func(i, j int) bool { return rounds[i].Number < rounds[j].Number })
	var out []backlogReviewCandidate
	for _, round := range rounds {
		if round.Review != nil {
			for n, f := range round.Review.Findings {
				if f.Severity == "nit" && strings.TrimSpace(f.Title) != "" {
					out = append(out, backlogReviewCandidate{Round: round, Index: n, Finding: f})
				}
			}
			for n, f := range round.Review.Findings {
				if f.Severity != "should-fix" || strings.TrimSpace(f.Title) == "" {
					continue
				}
				if factoryFindingDeferralAccepted(item, factoryEarlierFindingID(round.Number, n)) {
					out = append(out, backlogReviewCandidate{Round: round, Index: n, Finding: f, Deferred: true})
					continue
				}
				if round.Review.Outcome == "complete" && f.OutsideRepair && factoryRoundReviewClears(item, round) {
					out = append(out, backlogReviewCandidate{Round: round, Index: n, Finding: f, OutsideRepair: true})
				}
			}
		}
		if round.Acceptance != nil {
			for n, f := range round.Acceptance.Findings {
				if f.Severity != "nit" && strings.TrimSpace(f.Title) != "" {
					out = append(out, backlogReviewCandidate{Round: round, Index: n, Finding: f, Accepted: true})
				}
			}
		}
	}
	return out
}

// backlogFindingRef is a finding's link reference: the item, the round and the
// index, in the form the Studio's own "Add to backlog" writes
// (BacklogModel._findingRef), so a finding the person filed by hand is
// recognised.
func backlogFindingRef(itemID string, round, index int) string {
	return fmt.Sprintf("%s/%d/%d", itemID, round, index)
}

// backlogReviewRequestID is the filing's request ID. It names the finding, so
// the store's replay answers a repeated filing with the entry it first
// answered, and an entry the person deleted is not filed again.
func backlogReviewRequestID(itemID string, c backlogReviewCandidate) string {
	if c.Accepted {
		return fmt.Sprintf(backlogRequestAccepted, itemID, c.Round.Number, c.Index)
	}
	return fmt.Sprintf(backlogRequestFinding, itemID, c.Round.Number, c.Index)
}

// backlogFoldTitle is how two titles are compared: trimmed and case-folded,
// the factory's own rule for a finding re-worded between rounds.
func backlogFoldTitle(title string) string {
	return strings.ToLower(strings.TrimSpace(title))
}

// backlogCutRunes cuts s to at most max runes. The ellipsis truncateRunes adds
// would put a 200-rune title over the store's limit, so the cut is exact.
func backlogCutRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// backlogCutBytes cuts s to at most max bytes, on a rune boundary.
func backlogCutBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// backlogReviewNotes is the entry's notes: the finding's body, then the lines
// that say where it is, how severe it was, which item and round it came from
// and, for an accepted finding, why the person accepted it. They are built
// from the finding and the item alone, so the same finding always yields the
// same bytes and a repeated filing replays.
func backlogReviewNotes(item FactoryItem, c backlogReviewCandidate) string {
	var b strings.Builder
	if body := strings.TrimSpace(c.Finding.Body); body != "" {
		b.WriteString(body)
		b.WriteString("\n\n")
	}
	if path := strings.TrimSpace(c.Finding.Path); path != "" {
		b.WriteString("- Where: " + path)
		if c.Finding.Line > 0 {
			fmt.Fprintf(&b, ":%d", c.Finding.Line)
		}
		b.WriteString("\n")
	}
	b.WriteString("- Severity: " + c.Finding.Severity)
	if c.Finding.ReportedSeverity != "" {
		b.WriteString(" (reported as " + c.Finding.ReportedSeverity + ")")
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "- Item: %s (%s)\n", item.Title, item.ID)
	fmt.Fprintf(&b, "- Round: %d, head %s\n", c.Round.Number, c.Round.HeadSHA)
	if c.Accepted && c.Round.Acceptance != nil {
		if reason := strings.TrimSpace(c.Round.Acceptance.Reason); reason != "" {
			fmt.Fprintf(&b, "- Accepted: %s\n", reason)
		}
	}
	return backlogCutBytes(strings.TrimSuffix(b.String(), "\n"), backlogNotesBytes)
}

// backlogReviewCreate is the entry a candidate files: the finding's title, its
// notes, the review tag and nit, should-fix or accepted, the two links that say
// which finding on which item it came from, and the bridge as its source.
func backlogReviewCreate(item FactoryItem, c backlogReviewCandidate) BacklogEntryCreate {
	title := backlogCutRunes(strings.TrimSpace(c.Finding.Title), backlogTitleRunes)
	tag := backlogTagNit
	if c.Accepted {
		tag = backlogTagAccepted
	} else if c.OutsideRepair || c.Deferred {
		tag = backlogTagShouldFix
	}
	return BacklogEntryCreate{
		RequestID:   backlogReviewRequestID(item.ID, c),
		ProjectRoot: item.ProjectRoot,
		Title:       title,
		Notes:       backlogReviewNotes(item, c),
		Tags:        []string{backlogTagReview, tag},
		Links: []BacklogLink{
			{Kind: backlogLinkFinding, Ref: backlogFindingRef(item.ID, c.Round.Number, c.Index), Title: title},
			{Kind: backlogLinkItem, Ref: item.ID, Title: item.Title},
		},
	}
}

// backlogReviewFiles reports whether an item's review findings are the ones the
// pass files. The findings of an item a person stopped or discarded stay on the
// item, and so do those of one parked on an exhausted round allowance until a
// person answers that decision — with a retry that continues the work, or with
// an acceptance, which files the findings it accepted when it lands
// (docs/factory-backlog/design.md §2).
//
// "stopping" is excluded as well as "stopped", because a stop is two-phase: the
// action sets "stopping" and clears the decision, and only the next advance
// settles the item to "stopped" (or to "closed"). Filing between the two would
// put the findings of the item a stop ends in the backlog for good, since
// entries are never retracted. An item that settles to "closed" files at that
// update — its pull request merged, or closed unmerged — so nothing delivered
// is lost to the exclusion.
func backlogReviewFiles(item FactoryItem) bool {
	switch item.State {
	case "stopping", "stopped", "discarded":
		return false
	}
	return item.Decision == nil || item.Decision.Kind != "exhausted"
}

// fileReviews files the review findings of one item the factory will not act
// on. A finding already linked by an entry of the project — the Studio's "Add
// to backlog" wrote it, or an earlier pass did — is not filed again, and
// neither is one whose title a finding already filed from the same item
// carries, whether that finding is in an earlier round of the item or in an
// entry whose link names the item, so a review a restack carried onto a new
// round files nothing a second time. A finding the store refuses is skipped
// and the others are filed; the errors are joined for the caller to log.
func (r *backlogReconciler) fileReviews(item FactoryItem) error {
	if r == nil || r.store == nil || !backlogReviewFiles(item) {
		return nil
	}
	candidates := backlogReviewCandidates(item)
	if len(candidates) == 0 {
		return nil
	}
	entries, err := r.store.List(item.ProjectRoot)
	if err != nil {
		return err
	}
	linked := make(map[string]bool)
	filedTitles := make(map[string]bool)
	// What the project's review notes already say, by the file they are about:
	// an open note, or one closed as not worth doing. It is read once for the
	// whole call and grows with what this call files, so two findings of the
	// same review are compared with each other too.
	notesByPath := make(map[string][]BacklogNote)
	for _, entry := range entries {
		for _, link := range entry.Links {
			if link.Kind != backlogLinkFinding {
				continue
			}
			linked[link.Ref] = true
			if strings.HasPrefix(link.Ref, item.ID+"/") {
				filedTitles[backlogFoldTitle(entry.Title)] = true
			}
		}
		if !backlogIsNote(entry) {
			continue
		}
		if entry.State != backlogOpen &&
			!(entry.State == backlogDropped && strings.HasPrefix(entry.Note, backlogClosedNotWorth)) {
			continue
		}
		note := backlogNoteOf(entry)
		notesByPath[note.Path] = append(notesByPath[note.Path], note)
	}
	var errs []error
	for _, c := range candidates {
		title := backlogFoldTitle(c.Finding.Title)
		if linked[backlogFindingRef(item.ID, c.Round.Number, c.Index)] || filedTitles[title] {
			continue
		}
		if backlogReviewNit(c) && backlogNoteSaysAny(notesByPath, backlogFilingNote(c)) {
			continue
		}
		// The title counts as filed before the write, so a later finding with
		// the same title is not filed in place of one the store refused.
		filedTitles[title] = true
		created, err := r.store.Create(backlogReviewCreate(item, c), BacklogSource{Kind: backlogSourceFactory})
		if err != nil {
			errs = append(errs, fmt.Errorf("round %d finding %d: %w", c.Round.Number, c.Index, err))
			continue
		}
		if backlogReviewNit(c) {
			note := backlogNoteOf(created)
			notesByPath[note.Path] = append(notesByPath[note.Path], note)
		}
	}
	return errors.Join(errs...)
}

// backlogReviewNit reports whether a candidate is a review nit. Only nits are
// skipped when a note already says the same; a should-fix, deferred or accepted
// finding is always filed.
func backlogReviewNit(c backlogReviewCandidate) bool {
	return !c.Accepted && !c.Deferred && !c.OutsideRepair && c.Finding.Severity == "nit"
}

// backlogFilingNote is the note a candidate would file, as backlogSameNote
// compares it: its title and the file it is about.
func backlogFilingNote(c backlogReviewCandidate) BacklogNote {
	return BacklogNote{
		Entry: BacklogEntry{Title: backlogCutRunes(strings.TrimSpace(c.Finding.Title), backlogTitleRunes)},
		Path:  strings.TrimSpace(c.Finding.Path),
	}
}

// backlogNoteSaysAny reports whether any note about the same file says what
// candidate says.
func backlogNoteSaysAny(notesByPath map[string][]BacklogNote, candidate BacklogNote) bool {
	for _, note := range notesByPath[candidate.Path] {
		if backlogSameNote(note, candidate) {
			return true
		}
	}
	return false
}
