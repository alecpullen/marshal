package bridge

import (
	"fmt"
	"strings"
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
