package agent

import (
	"fmt"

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

// synthesizeCheckFindings says what a completed review's list left out, or
// nil. last is true for the final attempt, when a list short only of nits is
// accepted. turn is the reviewer's own text.
func synthesizeCheckFindings(check synthesizeReviewCheck, findings []acpwire.SynthesizeFinding, summary, turn string, last bool) error {
	var blocking, shouldFix, nit int
	for _, finding := range findings {
		switch finding.Severity {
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
	_ = summary
	_ = turn
	return nil
}
