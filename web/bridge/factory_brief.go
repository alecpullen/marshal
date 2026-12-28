package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// A draft's brief is its plan in plain words, for the person who approves it:
// what is wrong, what changes, what they will notice, what is left out, the
// main risk, and the decisions the plan rests on. A person's change to a
// decision is recorded on the decision and holds approval until the plan is
// rewritten to follow it.
const (
	factoryBriefTextLimit = 1000 // bytes of Problem, Notice, Risk, one entry, one Why
	factoryBriefListLimit = 12   // entries of Changes and of LeftOut
	factoryBriefDecisions = 20
	factoryBriefOptions   = 5
	factoryBriefIDLimit   = 40 // bytes
)

// factoryBriefKind is the kind a thread's agent is woken with for a change.
const factoryBriefKind = "assumption_changed"

// factoryNormalizeBrief answers a trimmed copy of b, or a refusal that names the
// field. It drops every Change, sets every Source to assumed, and answers nil
// for a brief with nothing in it.
func factoryNormalizeBrief(b *FactoryBrief) (*FactoryBrief, error) {
	if b == nil {
		return nil, nil
	}
	out := &FactoryBrief{}
	var err error
	if out.Problem, err = factoryBriefText(b.Problem, "brief.problem"); err != nil {
		return nil, err
	}
	if out.Notice, err = factoryBriefText(b.Notice, "brief.notice"); err != nil {
		return nil, err
	}
	if out.Risk, err = factoryBriefText(b.Risk, "brief.risk"); err != nil {
		return nil, err
	}
	if out.Changes, err = factoryBriefList(b.Changes, "brief.changes"); err != nil {
		return nil, err
	}
	if out.LeftOut, err = factoryBriefList(b.LeftOut, "brief.leftOut"); err != nil {
		return nil, err
	}
	if len(b.Decisions) > factoryBriefDecisions {
		return nil, factoryInputRefusal("brief.decisions", fmt.Sprintf("a brief holds at most %d decisions", factoryBriefDecisions))
	}
	seen := make(map[string]bool, len(b.Decisions))
	for n := range b.Decisions {
		in := b.Decisions[n]
		prefix := fmt.Sprintf("brief.decisions[%d]", n)
		id := strings.TrimSpace(in.ID)
		if id == "" || len(id) > factoryBriefIDLimit || !factoryBriefIDValid(id) {
			return nil, factoryInputRefusal(prefix+".id", fmt.Sprintf("an id is required, at most %d bytes, and holds only a-z, 0-9 and -", factoryBriefIDLimit))
		}
		if seen[id] {
			return nil, factoryInputRefusal(prefix+".id", fmt.Sprintf("decision id %q is used more than once", id))
		}
		seen[id] = true
		question, err := factoryBriefText(in.Question, prefix+".question")
		if err != nil {
			return nil, err
		}
		if question == "" {
			return nil, factoryInputRefusal(prefix+".question", "a decision needs a question")
		}
		answer, err := factoryBriefText(in.Answer, prefix+".answer")
		if err != nil {
			return nil, err
		}
		if answer == "" {
			return nil, factoryInputRefusal(prefix+".answer", "a decision needs an answer")
		}
		why, err := factoryBriefText(in.Why, prefix+".why")
		if err != nil {
			return nil, err
		}
		if len(in.Options) > factoryBriefOptions {
			return nil, factoryInputRefusal(prefix+".options", fmt.Sprintf("a decision holds at most %d options", factoryBriefOptions))
		}
		var options []string
		for _, option := range in.Options {
			option = strings.TrimSpace(option)
			if option == "" || option == answer {
				continue
			}
			if len(option) > factoryBriefTextLimit {
				return nil, factoryInputRefusal(prefix+".options", fmt.Sprintf("an option is at most %d bytes", factoryBriefTextLimit))
			}
			options = append(options, option)
		}
		out.Decisions = append(out.Decisions, FactoryBriefDecision{
			ID: id, Question: question, Answer: answer, Why: why,
			Options: options, Source: FactoryBriefAssumed,
		})
	}
	if out.Problem == "" && out.Notice == "" && out.Risk == "" && len(out.Changes) == 0 && len(out.LeftOut) == 0 && len(out.Decisions) == 0 {
		return nil, nil
	}
	return out, nil
}

// factoryBriefText trims one bounded text field and refuses one over its limit.
func factoryBriefText(s, field string) (string, error) {
	s = strings.TrimSpace(s)
	if len(s) > factoryBriefTextLimit {
		return "", factoryInputRefusal(field, fmt.Sprintf("at most %d bytes", factoryBriefTextLimit))
	}
	return s, nil
}

// factoryBriefList trims one bounded list and drops empty entries.
func factoryBriefList(items []string, field string) ([]string, error) {
	if len(items) > factoryBriefListLimit {
		return nil, factoryInputRefusal(field, fmt.Sprintf("at most %d entries", factoryBriefListLimit))
	}
	var out []string
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		if len(item) > factoryBriefTextLimit {
			return nil, factoryInputRefusal(field, fmt.Sprintf("an entry is at most %d bytes", factoryBriefTextLimit))
		}
		out = append(out, item)
	}
	return out, nil
}

// factoryBriefIDValid reports whether id holds only a-z, 0-9 and -.
func factoryBriefIDValid(id string) bool {
	for _, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-':
		default:
			return false
		}
	}
	return true
}

// factoryBriefCarried answers the brief a rewritten draft keeps: next with the
// person's decisions carried over from prev, or prev when next is nil. It
// refuses a rewrite that drops or contradicts one.
func factoryBriefCarried(prev, next *FactoryBrief) (*FactoryBrief, error) {
	if prev == nil {
		return factoryCloneBrief(next), nil
	}
	var carried []FactoryBriefDecision
	for _, d := range prev.Decisions {
		if d.Change != nil || d.Source == FactoryBriefAnswered {
			carried = append(carried, d)
		}
	}
	if len(carried) == 0 {
		if next == nil {
			return factoryCloneBrief(prev), nil
		}
		return factoryCloneBrief(next), nil
	}
	refuse := func(d FactoryBriefDecision) error {
		wanted := strings.TrimSpace(d.Answer)
		if d.Change != nil {
			wanted = strings.TrimSpace(d.Change.Answer)
		}
		return fmt.Errorf(`%w: the person decided "%s": %s. Follow it in the plan and send the brief with that decision`, ErrFactoryConflict, d.Question, wanted)
	}
	if next == nil {
		return nil, refuse(carried[0])
	}
	out := factoryCloneBrief(next)
	for _, d := range carried {
		wanted := strings.TrimSpace(d.Answer)
		if d.Change != nil {
			wanted = strings.TrimSpace(d.Change.Answer)
		}
		found := false
		for n := range out.Decisions {
			nd := &out.Decisions[n]
			if nd.ID != d.ID {
				continue
			}
			found = true
			if strings.TrimSpace(nd.Answer) != wanted {
				return nil, refuse(d)
			}
			nd.Source = FactoryBriefAnswered
			nd.Change = nil
			break
		}
		if !found {
			return nil, refuse(d)
		}
	}
	return out, nil
}

// factoryBriefPending answers the decisions whose change the plan does not
// follow yet.
func factoryBriefPending(b *FactoryBrief) []FactoryBriefDecision {
	if b == nil {
		return nil
	}
	var out []FactoryBriefDecision
	for _, d := range b.Decisions {
		if d.Change != nil {
			out = append(out, d)
		}
	}
	return out
}

// factoryApplyDecisionChange records a person's new answer on a draft.
func factoryApplyDecisionChange(i *FactoryItem, c FactoryCommand, p *factoryPrincipal, now time.Time) error {
	if p != nil && p.authorized() {
		return fmt.Errorf("%w: only a person can change a decision", errFactoryDenied)
	}
	if i.State != "draft" {
		return fmt.Errorf("%w: the item is %s, and only a draft's decisions can be changed", ErrFactoryConflict, i.State)
	}
	if c.DecisionChange == nil {
		return fmt.Errorf("%w: decisionChange required", errFactoryInput)
	}
	id := strings.TrimSpace(c.DecisionChange.ID)
	answer := strings.TrimSpace(c.DecisionChange.Answer)
	if answer == "" {
		return fmt.Errorf("%w: an answer is required", errFactoryInput)
	}
	if len(answer) > factoryBriefTextLimit {
		return fmt.Errorf("%w: an answer is at most %d bytes", errFactoryInput, factoryBriefTextLimit)
	}
	var decision *FactoryBriefDecision
	if i.Draft.Brief != nil {
		for n := range i.Draft.Brief.Decisions {
			if i.Draft.Brief.Decisions[n].ID == id {
				decision = &i.Draft.Brief.Decisions[n]
				break
			}
		}
	}
	if decision == nil {
		return fmt.Errorf("%w: the brief has no decision %q", ErrFactoryConflict, id)
	}
	if answer == strings.TrimSpace(decision.Answer) {
		if decision.Change == nil {
			return nil
		}
		decision.Change = nil
	} else {
		var by *Actor
		if p != nil {
			by = p.journalledActor()
		}
		decision.Change = &FactoryBriefChange{Answer: answer, By: by, At: now.UTC()}
	}
	if p == nil {
		p = &factoryPrincipal{}
	}
	i.History = append(i.History, p.event("decision_changed",
		fmt.Sprintf("decision changed: %s: %s", decision.Question, answer), "", now))
	return nil
}

// factoryBriefWake answers the question a thread's agent is woken with for a
// draft with pending changes, nil when there is none.
func factoryBriefWake(item FactoryItem) *FactoryDecision {
	pending := factoryBriefPending(item.Draft.Brief)
	if len(pending) == 0 {
		return nil
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\n", item.ID)
	lines := make([]string, 0, len(pending))
	var newest time.Time
	for _, d := range pending {
		answer := strings.TrimSpace(d.Change.Answer)
		fmt.Fprintf(h, "%s\x00%s\x00%s\x00%s\n", d.ID, answer, d.Change.At.UTC().Format(time.RFC3339Nano), d.Answer)
		lines = append(lines, fmt.Sprintf("%s → %s (was: %s)", d.Question, answer, d.Answer))
		if d.Change.At.After(newest) {
			newest = d.Change.At
		}
	}
	return &FactoryDecision{
		ID:        "chg-" + hex.EncodeToString(h.Sum(nil))[:16],
		Kind:      factoryBriefKind,
		Question:  strings.Join(lines, "; "),
		CreatedAt: newest,
	}
}

// factoryThreadCanUpdate reports whether the item's thread is open and has not
// failed, so it can bring a plan up to date.
func (a *factoryAPI) factoryThreadCanUpdate(item FactoryItem) bool {
	if a == nil || a.fleet == nil {
		return false
	}
	svc := a.fleet.threads.Load()
	if svc == nil || svc.store == nil {
		return false
	}
	threadID := factoryItemThreadID(item)
	if threadID == "" {
		return false
	}
	rec, err := svc.store.Get(threadID)
	if err != nil {
		return false
	}
	return threadFollows(rec)
}

// factoryItemThreadID answers the thread whose plan made item, "" for one no
// thread made.
func factoryItemThreadID(item FactoryItem) string {
	if len(item.History) == 0 || item.History[0].Provenance == nil {
		return ""
	}
	return strings.TrimSpace(item.History[0].Provenance.ThreadID)
}

// factoryCloneBrief answers a copy that shares nothing with b.
func factoryCloneBrief(b *FactoryBrief) *FactoryBrief {
	if b == nil {
		return nil
	}
	out := &FactoryBrief{
		Problem: b.Problem,
		Changes: append([]string(nil), b.Changes...),
		Notice:  b.Notice,
		LeftOut: append([]string(nil), b.LeftOut...),
		Risk:    b.Risk,
	}
	for _, d := range b.Decisions {
		copied := d
		copied.Options = append([]string(nil), d.Options...)
		if d.Change != nil {
			change := *d.Change
			if d.Change.By != nil {
				by := *d.Change.By
				change.By = &by
			}
			copied.Change = &change
		}
		out.Decisions = append(out.Decisions, copied)
	}
	return out
}
