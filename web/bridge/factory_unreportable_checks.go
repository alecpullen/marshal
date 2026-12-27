package bridge

import (
	"fmt"
	"strings"
	"time"
)

// factoryUnreportableKind is the decision an item asks when it requires a check
// its forge can never report.
const factoryUnreportableKind = "checks_cannot_report"

// The two choices a checks_cannot_report decision offers.
const (
	factoryUnreportableGoOn = "Go on without these checks"
	factoryUnreportableStop = "Stop"
)

// factoryForgeCheckKinds is the kinds of check a forge can report, or nil when
// it can report every kind.
func factoryForgeCheckKinds(forge string) []string {
	switch strings.ToLower(strings.TrimSpace(forge)) {
	case "gitea", "forgejo":
		return []string{"commit_status"}
	}
	return nil
}

// factoryUnreportableChecks is the expected checks whose kind is not in kinds.
// Nil kinds means every kind can be reported.
func factoryUnreportableChecks(expected []FactoryCheckKey, kinds []string) []FactoryCheckKey {
	if kinds == nil {
		return nil
	}
	allowed := make(map[string]bool, len(kinds))
	for _, k := range kinds {
		allowed[k] = true
	}
	var out []FactoryCheckKey
	for _, k := range expected {
		if !allowed[k.Kind] {
			out = append(out, k)
		}
	}
	return out
}

// factoryRequiredChecks is what the item requires now: its newest approval's
// expected checks without the waived ones, and whether requiring none is
// acknowledged. Waiving the last one acknowledges it.
func factoryRequiredChecks(i FactoryItem) (expected []FactoryCheckKey, acknowledged bool) {
	if len(i.Approvals) == 0 {
		return nil, false
	}
	conf := i.Approvals[len(i.Approvals)-1].Config
	waived := make(map[FactoryCheckKey]bool, len(i.ChecksWaived))
	for _, k := range i.ChecksWaived {
		waived[k] = true
	}
	for _, k := range conf.ExpectedChecks {
		if !waived[k] {
			expected = append(expected, k)
		}
	}
	acknowledged = conf.NoRequiredCIAcknowledged
	if len(conf.ExpectedChecks) > 0 && len(expected) == 0 {
		acknowledged = true
	}
	return expected, acknowledged
}

// factoryCheckKeyNames names the checks in a refusal or a decision, kind and
// name together.
func factoryCheckKeyNames(keys []FactoryCheckKey) []string {
	names := make([]string, 0, len(keys))
	for _, k := range keys {
		names = append(names, strings.TrimSpace(k.Kind+" "+k.Name))
	}
	return names
}

// factoryUnreportableRefusal is the refusal an approval gets when it requires
// checks of a kind its forge can never report. It is a configuration refusal
// on config.expectedChecks, naming the checks and the one thing to change.
func factoryUnreportableRefusal(names []string) error {
	text := fmt.Sprintf("the approval requires checks this forge cannot report (%s): "+
		"Forgejo and Gitea report commit statuses, never GitHub check runs. "+
		"Name them as commit_status, or set config.noRequiredCIAcknowledged when the repository requires none",
		strings.Join(names, ", "))
	return factoryConfigRefusal("config.expectedChecks", text, nil)
}

// factoryUnreportableRefusalFor is factoryUnreportableRefusal for the checks
// that are unreportable on kinds, or nil when every check can be reported.
func factoryUnreportableRefusalFor(expected []FactoryCheckKey, kinds []string) error {
	bad := factoryUnreportableChecks(expected, kinds)
	if len(bad) == 0 {
		return nil
	}
	return factoryUnreportableRefusal(factoryCheckKeyNames(bad))
}

// factoryForgeKindsForRepo answers the kinds of check the registered repository
// with this id can report, and whether the repository is registered. A
// repository that is not registered answers nil kinds and false, so a caller
// leaves it to its own refusal.
func factoryWorkspaceForgeKinds(ws *Workspace, repoID string) ([]string, bool) {
	if ws == nil || strings.TrimSpace(repoID) == "" {
		return nil, false
	}
	repo, ok := ws.Repo(strings.TrimSpace(repoID))
	if !ok {
		return nil, false
	}
	return factoryForgeCheckKinds(repo.Forge), true
}

// factoryServerForgeKinds is factoryWorkspaceForgeKinds for the server's own
// workspace, for the MCP and thread surfaces.
func (s *Server) factoryServerForgeKinds(repoID string) []string {
	if s == nil || s.fleet == nil {
		return nil
	}
	kinds, _ := factoryWorkspaceForgeKinds(s.fleet.ws, repoID)
	return kinds
}

// factoryUnreportableChecksRefusal is the approval refusal for c, looked up
// through the API's own workspace.
func (a *factoryAPI) factoryUnreportableChecksRefusal(c FactoryConfig) error {
	var kinds []string
	if a.fleet != nil {
		kinds, _ = factoryWorkspaceForgeKinds(a.fleet.ws, c.RepoID)
	}
	return factoryUnreportableRefusalFor(c.ExpectedChecks, kinds)
}

// factoryUnreportableReason words the checks_cannot_report decision.
func factoryUnreportableReason(checks []FactoryCheckKey) string {
	return fmt.Sprintf("This plan requires checks that this project's Git host cannot report: %s. They can never arrive.",
		strings.Join(factoryCheckKeyNames(checks), ", "))
}

// factoryUnreportableLabels are the two choices a checks_cannot_report decision
// offers, in the order the card shows them.
func factoryUnreportableLabels() []FactoryChoice {
	return []FactoryChoice{
		{Label: factoryUnreportableGoOn, Detail: "Every other check still has to pass", Recommended: true},
		{Label: factoryUnreportableStop},
	}
}

// factoryUnreportableChoice reports whether the answer is one of the two labels
// a checks_cannot_report decision offers, and which stored label it is.
func factoryUnreportableChoice(answer string) (string, bool) {
	answer = strings.TrimSpace(answer)
	for _, label := range []string{factoryUnreportableGoOn, factoryUnreportableStop} {
		if answer == label {
			return label, true
		}
	}
	return "", false
}

// factoryUnreportableDecision raises the decision an item asks when its newest
// round's published head requires a check its forge can never report. It reads
// only the fresh observation's CI, never the round's stored evidence, so an old
// record without Kinds raises nothing. It answers true when it raised one.
func factoryUnreportableDecision(i *FactoryItem, observed FactoryObservation, now time.Time) bool {
	if len(i.Approvals) == 0 || len(i.Rounds) == 0 || observed.CI == nil {
		return false
	}
	r := i.Rounds[len(i.Rounds)-1]
	if strings.TrimSpace(r.HeadSHA) == "" || !observed.CI.Complete || observed.CI.HeadSHA != r.HeadSHA {
		return false
	}
	expected, _ := factoryRequiredChecks(*i)
	bad := factoryUnreportableChecks(expected, observed.CI.Kinds)
	if len(bad) == 0 {
		return false
	}
	factoryDecision(i, factoryUnreportableKind, factoryUnreportableReason(bad), now)
	i.Decision.Choices = factoryUnreportableLabels()
	i.Decision.PersonOnly = true
	return true
}

// factoryUnreportableKeysInReason reads back the checks a checks_cannot_report
// decision named, so answering it waives exactly those.
func factoryUnreportableKeysInReason(expected []FactoryCheckKey, reason string) []FactoryCheckKey {
	const prefix = "cannot report: "
	const suffix = ". They can never arrive."
	start := strings.Index(reason, prefix)
	end := strings.Index(reason, suffix)
	if start < 0 || end < start {
		return nil
	}
	named := map[string]bool{}
	for _, name := range strings.Split(reason[start+len(prefix):end], ", ") {
		if name = strings.TrimSpace(name); name != "" {
			named[name] = true
		}
	}
	var out []FactoryCheckKey
	for _, k := range expected {
		if named[strings.TrimSpace(k.Kind+" "+k.Name)] {
			out = append(out, k)
		}
	}
	return out
}

// factoryApplyUnreportableChecks answers a checks_cannot_report decision. Going
// on waives the unreportable checks for this item and returns it to checking;
// Stop applies the stop command's body. Only a person (or a thread, which is a
// person's agent) may answer it: an authenticated MCP client or session
// principal is refused, because the factory never takes the recommendation
// itself.
func factoryApplyUnreportableChecks(i *FactoryItem, decisionID, answer, kind string, p *factoryPrincipal, now time.Time, requestID ...string) error {
	label, ok := factoryUnreportableChoice(answer)
	if !ok {
		return fmt.Errorf("%w: a checks_cannot_report decision takes one of its two labels", ErrFactoryConflict)
	}
	if kind != factoryAnswerPolicyKind && p != nil &&
		(strings.TrimSpace(p.ClientID) != "" || strings.TrimSpace(p.SessionID) != "" || strings.TrimSpace(p.InstanceID) != "") {
		return fmt.Errorf("%w: only a person can waive required checks", ErrFactoryConflict)
	}
	if label == factoryUnreportableStop {
		return factoryApplyStopCommand(i, now)
	}
	expected, _ := factoryRequiredChecks(*i)
	bad := factoryUnreportableKeysInReason(expected, i.Decision.Reason)
	if len(bad) == 0 {
		return fmt.Errorf("%w: the unreportable checks are not in the item's approval", ErrFactoryConflict)
	}
	seen := map[FactoryCheckKey]bool{}
	for _, k := range i.ChecksWaived {
		seen[k] = true
	}
	for _, k := range bad {
		if !seen[k] {
			i.ChecksWaived = append(i.ChecksWaived, k)
			seen[k] = true
		}
	}
	names := strings.Join(factoryCheckKeyNames(bad), ", ")
	i.History = append(i.History, p.event(kind, factoryUnreportableGoOn+": "+names, decisionID, now))
	i.Decision = nil
	i.State = "checking"
	return nil
}
