// web/bridge/factory_repeated_failure.go — the count behind the rule that a
// step failing the same way three times in a row stops the item for a person
// (journal-size design J3). The decision the count raises is in
// factory_repeated_failure_decision.go.
package bridge

import (
	"regexp"
	"strings"
)

// factoryRepeatedFailureLimit is how many identical failures in a row stop the
// item for a person. Three is the design's number: a step that fails twice may
// be a flake, and one that fails three times the same way is a situation.
const factoryRepeatedFailureLimit = 3

// factoryEventRepeatedFailureRetried is the history entry a person's retry of a
// repeated_failure decision leaves behind: the failures before it no longer
// count toward the next stop, so the count starts again from the step that
// retry sent.
const factoryEventRepeatedFailureRetried = "repeated_failure_retried"

var (
	// factoryMaskHexRun is a run of hexadecimal characters long enough to be a
	// commit ID: seven or more, which is git's shortest abbreviation.
	factoryMaskHexRun = regexp.MustCompile(`\b[0-9a-fA-F]{7,}\b`)
	// factoryMaskNumber is a run of decimal digits: a count, a line number or a
	// status code that names one attempt rather than the failure.
	factoryMaskNumber = regexp.MustCompile(`\b[0-9]+\b`)
)

// factoryMaskError is err with the parts that name one attempt — commit IDs and
// numbers — replaced, so two failures that differ only in those compare equal:
// the same rebase that conflicted on a different base is the same failure.
//
// Nothing else is masked. Two errors that name different paths, different
// branches or different checks are different failures, and the factory asks the
// person rather than guessing that they are the same.
func factoryMaskError(err string) string {
	err = factoryMaskHexRun.ReplaceAllString(err, "<sha>")
	return factoryMaskNumber.ReplaceAllString(err, "<number>")
}

// factoryRepeatedFailureFloor is the effect index the count starts at: the
// failures a person's retry of a repeated_failure decision answered are behind
// it, so the count starts again from the step that retry sent.
func factoryRepeatedFailureFloor(i FactoryItem) int {
	floor := 0
	for _, ev := range i.History {
		if ev.Kind != factoryEventRepeatedFailureRetried || ev.EffectID == "" {
			continue
		}
		for n, e := range i.Effects {
			if e.ID == ev.EffectID {
				floor = n + 1
			}
		}
	}
	return floor
}

// factoryRepeatedFailure reports how many of the item's last completed effects
// repeat next — the same kind, each with an error, all the errors the same once
// masked — and whether that run is long enough to stop the item (design J3).
//
// It is asked of the item the step is being derived for, before the step is
// journalled: the effect the derivation appends is not part of the run, and the
// caller throws the derivation away when this answers yes.
func factoryRepeatedFailure(item FactoryItem, next FactoryEffect) (count int, ok bool) {
	if strings.TrimSpace(next.Kind) == "" {
		return 0, false
	}
	floor := factoryRepeatedFailureFloor(item)
	masked := ""
	for n := len(item.Effects) - 1; n >= floor; n-- {
		e := item.Effects[n]
		if e.Kind != next.Kind || e.Status != "completed" || e.Outcome == nil || strings.TrimSpace(e.Outcome.Error) == "" {
			break
		}
		err := factoryMaskError(e.Outcome.Error)
		if count == 0 {
			masked = err
		} else if err != masked {
			break
		}
		count++
	}
	return count, count >= factoryRepeatedFailureLimit
}
