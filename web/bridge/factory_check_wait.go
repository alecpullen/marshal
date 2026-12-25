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

// factoryOptionalCheck answers the first check, by name, that is pending, not
// expected and waits for nobody, when every other check would let the item go
// on. It answers false when anything else is running, missing, failed or
// blocked, or when the evidence is for another head.
func factoryOptionalCheck(i FactoryItem, ci *FactoryCI) (FactoryCheck, bool) {
	if len(i.Rounds) == 0 || len(i.Approvals) == 0 || ci == nil || !ci.Complete {
		return FactoryCheck{}, false
	}
	head := i.Rounds[len(i.Rounds)-1].HeadSHA
	if head == "" || ci.HeadSHA != head {
		return FactoryCheck{}, false
	}
	expected := i.Approvals[len(i.Approvals)-1].Config.ExpectedChecks
	required := make(map[FactoryCheckKey]bool, len(expected))
	for _, k := range expected {
		required[k] = true
	}
	// The evidence passed in is never changed: the copy holds the optional
	// pending checks as passed so the evaluation can say whether everything
	// else would let the item go on.
	cp := *ci
	cp.Checks = make([]FactoryCheck, len(ci.Checks))
	copy(cp.Checks, ci.Checks)
	var optional []FactoryCheck
	for n := range cp.Checks {
		c := &cp.Checks[n]
		if c.Status != "pending" || c.Awaits != "" || c.NotWaited != "" || required[c.Key] {
			continue
		}
		optional = append(optional, *c)
		c.Status, c.Conclusion = "completed", "success"
	}
	if len(optional) == 0 {
		return FactoryCheck{}, false
	}
	approval := i.Approvals[len(i.Approvals)-1]
	state, _ := EvaluateFactoryCI(cp, approval.Config.ExpectedChecks, approval.Config.NoRequiredCIAcknowledged)
	if state != "passed" {
		return FactoryCheck{}, false
	}
	best := 0
	for n := 1; n < len(optional); n++ {
		if optional[n].Key.Name < optional[best].Key.Name {
			best = n
		}
	}
	return optional[best], true
}

// NeverReports reports whether key is known not to report in repoID (spec N1),
// from the rounds of every item the store holds, archived ones included. It reads
// them under the store's lock and copies nothing.
func (s *FactoryStore) NeverReports(repoID string, key FactoryCheckKey, now time.Time) bool {
	if s == nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	heads := map[string]bool{}
	for _, i := range s.items {
		if i.RepoID != repoID {
			continue
		}
		for _, r := range i.Rounds {
			if r.CI == nil {
				continue
			}
			for _, c := range r.CI.Checks {
				if c.Key != key {
					continue
				}
				if c.Status == "completed" {
					if !r.CI.ObservedAt.IsZero() && now.Sub(r.CI.ObservedAt) <= factoryCheckIdleReset {
						return false
					}
					continue
				}
				if c.Idle || factoryCheckIdle(*r.CI, c) {
					head := r.CI.HeadSHA
					if head == "" {
						head = r.HeadSHA
					}
					if head != "" {
						heads[head] = true
					}
				}
			}
		}
	}
	return len(heads) >= factoryCheckIdleHeads
}

// markChecks is factoryMarkChecks with item's own plan, project settings and
// repository. Settings that cannot be read choose nothing. A nil ci, or an item
// with no approval, is left as it is.
func (c *FactoryController) markChecks(item FactoryItem, ci *FactoryCI) {
	if c == nil || ci == nil || len(item.Approvals) == 0 {
		return
	}
	expected := item.Approvals[len(item.Approvals)-1].Config.ExpectedChecks
	var chosen []FactoryCheckKey
	if c.projectSettings != nil {
		if ps, ok := c.projectSettings(item.ProjectRoot); ok && ps.FactoryDefaults != nil {
			chosen = ps.FactoryDefaults.ChecksNotWaited
		}
	}
	never := func(k FactoryCheckKey) bool {
		return c.store != nil && c.store.NeverReports(item.RepoID, k, c.now())
	}
	factoryMarkChecks(ci, expected, chosen, never)
}
