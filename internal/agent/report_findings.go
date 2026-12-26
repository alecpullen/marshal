package agent

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"marshal/internal/acpwire"
)

// synthesizeFindingCounts is how many standing findings the model counted in
// the reviewer's message before it listed them. It is read from the answer
// and never leaves the host.
type synthesizeFindingCounts struct {
	Blocking  int `json:"blocking"`
	ShouldFix int `json:"shouldFix"`
	Nit       int `json:"nit"`
}

// synthesizeReviewCheck is what the answer says about its own completeness.
type synthesizeReviewCheck struct {
	// FindingCounts is nil when a provider that ignores the schema left it out.
	FindingCounts *synthesizeFindingCounts `json:"findingCounts"`
	// NoFindingsReason is why nothing stands, when the list is empty.
	NoFindingsReason string `json:"noFindingsReason"`
}

// The words a review uses for standing findings, and the words that say a
// match was about findings that no longer stand.
var (
	synthesizeFindingWords    = regexp.MustCompile(`(?i)\b(?:blocking|should-fix|should\s+fix|nits?)\b`)
	synthesizeNoStandingWords = regexp.MustCompile(`(?i)\b(?:none|no|without|fixed|resolved|closed|dismissed)\b`)
)

// synthesizeCheckFindings says what a completed review's list left out, or
// nil. last is true for the final attempt, when a list short only of nits is
// accepted. turn is the reviewer's own text.
func synthesizeCheckFindings(check synthesizeReviewCheck, findings []acpwire.SynthesizeFinding, summary, turn string, last bool) error {
	var blocking, shouldFix, nit int
	for _, finding := range findings {
		switch strings.TrimSpace(finding.Severity) {
		case acpwire.FindingBlocking:
			blocking++
		case acpwire.FindingShouldFix:
			shouldFix++
		case acpwire.FindingNit:
			nit++
		}
	}
	if counts := check.FindingCounts; counts != nil {
		if blocking < counts.Blocking {
			return fmt.Errorf("findingCounts says %d blocking, but findings lists %d: list every finding the review reports as standing", counts.Blocking, blocking)
		}
		// A finding listed under the more serious of blocking and should-fix
		// is not missing merely because the other count looks short.
		if shouldFix < counts.ShouldFix && blocking+shouldFix < counts.Blocking+counts.ShouldFix {
			return fmt.Errorf("findingCounts says %d should-fix, but findings lists %d: list every finding the review reports as standing", counts.ShouldFix, shouldFix)
		}
		// A list short only of nits is asked about once and then accepted.
		if nit < counts.Nit && !last {
			return fmt.Errorf("findingCounts says %d nit, but findings lists %d: list every finding the review reports as standing", counts.Nit, nit)
		}
	}
	if len(findings) > 0 || strings.TrimSpace(check.NoFindingsReason) != "" {
		return nil
	}
	if counts := check.FindingCounts; counts != nil && (counts.Blocking != 0 || counts.ShouldFix != 0 || counts.Nit != 0) {
		// A non-zero count was already compared above; the list is not a list
		// that silently lost a standing finding of a zero count.
		return nil
	}
	if last {
		// The doubt is a question about an answer with no counts behind it,
		// never a reason to refuse a clean review on its wording alone.
		return nil
	}
	lines := synthesizeDoubtLines(summary, turn)
	if len(lines) == 0 {
		return nil
	}
	return fmt.Errorf("The turn names findings, but findings is empty. List each one that still stands, or set noFindingsReason to why none does: %s", strings.Join(lines, "; "))
}

// synthesizeDoubtLines returns at most five lines from the summary and the
// review's own text that speak of standing findings, each cut to 200
// characters.
func synthesizeDoubtLines(summary, turn string) []string {
	var lines []string
	seen := make(map[string]bool)
	for _, text := range []string{summary, turn} {
		if strings.TrimSpace(text) == "" {
			continue
		}
		for _, raw := range strings.Split(text, "\n") {
			line := strings.TrimSpace(raw)
			if line == "" || !synthesizeDoubtLine(line) {
				continue
			}
			quoted := synthesizeQuoteDoubtLine(line)
			if seen[quoted] {
				continue
			}
			seen[quoted] = true
			lines = append(lines, quoted)
			if len(lines) == 5 {
				return lines
			}
		}
	}
	return lines
}

// synthesizeDoubtLine reports whether one line names standing findings without
// saying they are gone. A table row is one sentence; prose is split into
// sentences so a negated sentence beside a positive one does not hide it.
func synthesizeDoubtLine(line string) bool {
	if strings.Contains(line, "|") {
		return synthesizeFindingWords.MatchString(line) && !synthesizeNoStandingWords.MatchString(line)
	}
	for _, sentence := range synthesizeSentences(line) {
		if synthesizeFindingWords.MatchString(sentence) && !synthesizeNoStandingWords.MatchString(sentence) {
			return true
		}
	}
	return false
}

// synthesizeSentences splits one line at sentence-ending punctuation.
func synthesizeSentences(line string) []string {
	var sentences []string
	var b strings.Builder
	for _, r := range line {
		b.WriteRune(r)
		if r == '.' || r == '!' || r == '?' {
			if sentence := strings.TrimSpace(b.String()); sentence != "" {
				sentences = append(sentences, sentence)
			}
			b.Reset()
		}
	}
	if sentence := strings.TrimSpace(b.String()); sentence != "" {
		sentences = append(sentences, sentence)
	}
	return sentences
}

// synthesizeQuoteDoubtLine cuts one matching line to 200 characters, marking
// a cut with an ellipsis inside the bound.
func synthesizeQuoteDoubtLine(line string) string {
	if utf8.RuneCountInString(line) <= 200 {
		return line
	}
	return synthesizeTruncateRunes(line, 199) + "…"
}
