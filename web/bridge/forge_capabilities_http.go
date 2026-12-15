package bridge

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"marshal/web/bridge/contract"
)

// forgeReportsRoutes registers the two read-only answers a person needs when
// connecting a repository to the factory: what its forge can do, and which
// commit status contexts its branch's recent commits carry.
//
// Both answer 200 with an `error` field when the forge could not be asked.
// That is deliberate: "the instance did not answer" is one of the states the
// Studio draws beside a repository, not a transport failure that would hide
// the rest of the sheet.
func (s *Server) forgeReportsRoutes() {
	s.mux.HandleFunc("GET /api/repos/{id}/factory-capabilities", s.repoFactoryCapabilities)
	s.mux.HandleFunc("GET /api/repos/{id}/status-contexts", s.repoStatusContexts)
}

// repoFactoryCapabilities answers the repository's factory capability report.
func (s *Server) repoFactoryCapabilities(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	repo, ok := s.fleet.ws.Repo(r.PathValue("id"))
	if !ok {
		writeErr(w, ErrUnknownRepo)
		return
	}
	writeJSON(w, http.StatusOK, s.fleet.factoryCapabilityReport(r.Context(), repo))
}

// factoryCapabilityReport asks the repository's forge what it does for the
// factory and indexes the answer by operation, keeping the order and the
// required flag the factory itself uses. A forge that is not declared, cannot
// be reached with a token credential, or failed its report names why in Error
// rather than guessing at capabilities.
func (f *Fleet) factoryCapabilityReport(ctx context.Context, repo Repo) contract.ForgeCapabilities {
	report := contract.ForgeCapabilities{Forge: repo.Forge, Operations: []contract.ForgeCapability{}}
	if repo.Forge == "" {
		report.Error = "repository forge required"
		return report
	}
	forge, cred, err := f.forgeFor(ctx, repo)
	if err != nil {
		if errors.Is(err, errNoForge) {
			report.Error = repo.Forge + " credential unavailable"
		} else {
			report.Error = err.Error()
		}
		return report
	}
	set, err := FactoryCapabilities(ctx, forge, repo, cred)
	if err != nil {
		report.Error = repo.Forge + " capabilities unavailable: " + err.Error()
		return report
	}
	required := make(map[FactoryForgeOperation]bool, len(FactoryRequiredOperations))
	for _, op := range FactoryRequiredOperations {
		required[op] = true
	}
	for _, op := range FactoryForgeOperations {
		reason, known := set.Reason(op)
		if !known {
			reason = "not reported by this forge"
		}
		report.Operations = append(report.Operations, contract.ForgeCapability{
			Operation: string(op),
			Supported: known && reason == "",
			Reason:    reason,
			Required:  required[op],
		})
	}
	return report
}

// repoStatusContexts answers the commit status contexts seen on the branch's
// recent commits. The branch is the caller's, or the repository's own when
// none is given; a repository with neither says so.
func (s *Server) repoStatusContexts(w http.ResponseWriter, r *http.Request) {
	if !s.requireFleet(w) {
		return
	}
	repo, ok := s.fleet.ws.Repo(r.PathValue("id"))
	if !ok {
		writeErr(w, ErrUnknownRepo)
		return
	}
	branch := strings.TrimSpace(r.URL.Query().Get("branch"))
	if branch == "" {
		branch = repo.Branch
	}
	answer := contract.CommitStatusContexts{Branch: branch, Contexts: []string{}}
	if branch == "" {
		answer.Error = "a branch is required to read its recent commits"
		writeJSON(w, http.StatusOK, answer)
		return
	}
	probe, err := DiscoveryForgeFor(repo, forgeHTTPClient)
	if err != nil {
		answer.Error = repo.Forge + " does not report commit statuses"
		writeJSON(w, http.StatusOK, answer)
		return
	}
	reader, ok := probe.(DiscoveryStatusContexts)
	if !ok {
		answer.Error = repo.Forge + " does not report commit status contexts"
		writeJSON(w, http.StatusOK, answer)
		return
	}
	cred, err := s.fleet.creds.Resolve(r.Context(), repo.OwnerID, repo.CredRef)
	if err != nil {
		answer.Error = "the credential could not be resolved"
		writeJSON(w, http.StatusOK, answer)
		return
	}
	if cred.Kind != "pat" {
		answer.Error = repo.Forge + " credential unavailable"
		writeJSON(w, http.StatusOK, answer)
		return
	}
	contexts, err := reader.StatusContexts(r.Context(), repo, branch, cred)
	if err != nil {
		answer.Error = err.Error()
		writeJSON(w, http.StatusOK, answer)
		return
	}
	answer.Contexts = contexts
	writeJSON(w, http.StatusOK, answer)
}
