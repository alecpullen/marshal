package bridge

import "strings"

// factoryAwaitsPhrases are the words, in lower case, that say a commit status waits for a
// person (spec W2).
var factoryAwaitsPhrases = []string{
	"waiting for your decision",
	"waiting for your approval",
	"waiting for approval",
	"awaiting approval",
}

// factoryStatusAwaits answers the trimmed description of a commit status that waits for a
// person, cut to 512 bytes on a rune boundary, and "" for one that does not. state is the
// forge's own word; "success" and "warning" never wait.
func factoryStatusAwaits(state, description string) string {
	switch state {
	case "success", "warning":
		return ""
	}
	text := strings.TrimSpace(description)
	if text == "" {
		return ""
	}
	lower := strings.ToLower(text)
	for _, phrase := range factoryAwaitsPhrases {
		if strings.Contains(lower, phrase) {
			return backlogCutBytes(text, 512)
		}
	}
	return ""
}

// factoryAwaitedCheck answers the first check, by name, that waits for a person on the
// newest round's head when every other check would let the item go on. It answers false when
// another check is running, missing, failed or blocked, when the evidence is for another
// head, or when the item has no round or approval. Pass the last observation's CI when it is
// for that head, else the round's own.
func factoryAwaitedCheck(i FactoryItem, ci *FactoryCI) (FactoryCheck, bool) {
	if len(i.Rounds) == 0 || len(i.Approvals) == 0 || ci == nil || !ci.Complete {
		return FactoryCheck{}, false
	}
	head := i.Rounds[len(i.Rounds)-1].HeadSHA
	if head == "" || ci.HeadSHA != head {
		return FactoryCheck{}, false
	}
	hasAwaited := false
	for _, c := range ci.Checks {
		if c.Awaits != "" {
			hasAwaited = true
			break
		}
	}
	if !hasAwaited {
		return FactoryCheck{}, false
	}
	// The evidence passed in is never changed: the copy holds the awaited checks as passed
	// so the evaluation can say whether everything else would let the item go on.
	cp := *ci
	cp.Checks = make([]FactoryCheck, len(ci.Checks))
	copy(cp.Checks, ci.Checks)
	var awaited []FactoryCheck
	for n := range cp.Checks {
		c := &cp.Checks[n]
		if c.Awaits == "" {
			continue
		}
		awaited = append(awaited, *c)
		c.Status, c.Conclusion = "completed", "success"
	}
	approval := i.Approvals[len(i.Approvals)-1]
	state, _ := EvaluateFactoryCI(cp, approval.Config.ExpectedChecks, approval.Config.NoRequiredCIAcknowledged)
	if state != "passed" {
		return FactoryCheck{}, false
	}
	best := 0
	for n := 1; n < len(awaited); n++ {
		if awaited[n].Key.Name < awaited[best].Key.Name {
			best = n
		}
	}
	return awaited[best], true
}
