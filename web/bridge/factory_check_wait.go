package bridge

import (
	"strings"
	"time"
)

// factoryCheckIdleAfter is how long a check stays pending before it counts as
// idle, and factoryCheckIdleHeads how many different commits it must have been
// idle on before the factory stops waiting for it (spec N1).
const (
	factoryCheckIdleAfter = 10 * time.Minute
	factoryCheckIdleHeads = 3
	factoryCheckIdleReset = 30 * 24 * time.Hour
)

// factoryCheckRun answers the workflow run a check's URL names, the part before
// "/jobs/", and "" when the URL names none.
func factoryCheckRun(c FactoryCheck) string {
	url := c.URL
	jobs := strings.LastIndex(url, "/jobs/")
	if jobs < 0 {
		return ""
	}
	if tail := url[jobs+len("/jobs/"):]; tail == "" || strings.Trim(tail, "0123456789") != "" {
		return ""
	}
	prefix := url[:jobs]
	runs := strings.LastIndex(prefix, "/actions/runs/")
	if runs < 0 {
		return ""
	}
	if run := prefix[runs+len("/actions/runs/"):]; run == "" || strings.Trim(run, "0123456789") != "" {
		return ""
	}
	return prefix
}

// factoryCheckIdle reports whether c said nothing for factoryCheckIdleAfter
// while every other check of its run finished. It answers false for a check that
// is not pending, waits for a person, has no StartedAt, names no run, or is the
// only check of its run.
func factoryCheckIdle(ci FactoryCI, c FactoryCheck) bool {
	if c.Status != "pending" || c.Awaits != "" || c.StartedAt == nil {
		return false
	}
	run := factoryCheckRun(c)
	if run == "" {
		return false
	}
	if ci.ObservedAt.Sub(*c.StartedAt) < factoryCheckIdleAfter {
		return false
	}
	siblings := 0
	for _, other := range ci.Checks {
		if other.Key == c.Key && other.SHA == c.SHA {
			continue
		}
		if factoryCheckRun(other) != run {
			continue
		}
		siblings++
		if other.Status != "completed" {
			return false
		}
	}
	return siblings > 0
}

// factoryMarkChecks stamps Idle and NotWaited on ci's pending checks. chosen is
// the project's own list; never says whether a check is known not to report and
// is asked only for a pending check outside expected, and only when expected is
// not empty. A chosen check is stamped chosen even when it is also learned. A
// stamp the evidence already carried is replaced, never kept.
func factoryMarkChecks(ci *FactoryCI, expected, chosen []FactoryCheckKey, never func(FactoryCheckKey) bool) {
	if ci == nil {
		return
	}
	required := make(map[FactoryCheckKey]bool, len(expected))
	for _, k := range expected {
		required[k] = true
	}
	chosenSet := make(map[FactoryCheckKey]bool, len(chosen))
	for _, k := range chosen {
		chosenSet[k] = true
	}
	for n := range ci.Checks {
		c := &ci.Checks[n]
		c.Idle = false
		c.NotWaited = ""
		if c.Status != "pending" {
			continue
		}
		c.Idle = factoryCheckIdle(*ci, *c)
		if required[c.Key] {
			continue
		}
		if chosenSet[c.Key] {
			c.NotWaited = FactoryNotWaitedChosen
			continue
		}
		if len(expected) > 0 && never != nil && never(c.Key) {
			c.NotWaited = FactoryNotWaitedLearned
		}
	}
}
