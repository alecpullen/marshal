package bridge

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// The dry-run surface: what a create, replacement or submission would store,
// answered without writing anything (factory-authoring 2 D3, D4).
//
// A dry run runs the whole path a real call runs up to, and not including, the
// journal append: the capability its transport checks, the resolution of the
// configuration, normalisation and preflight — which is where the import limit
// is enforced — the edges against the journal, a submission's shape, and the
// backlog entry a create or replacement would start. It then answers each item
// as it would be stored and writes nothing: no journal record, no backlog
// start, and no request id of its own, so the same id can be sent again for
// real.
//
// It stops before the store rather than in it. The one question it asks of the
// store is whether a request id is already spent, because a dry run that
// answered a value the real call would not store would be worse than no dry
// run at all.

// factoryDryRunReplace names the draft a dry run would replace. It is nil for a
// create, which has no item to check.
type factoryDryRunReplace struct {
	ItemID          string
	ExpectedVersion uint64
}

// factoryDryRunAPI is the read-only half of the factory service a dry run asks
// for. It is asked of the concrete service with a type assertion, like
// factoryListAllReader: a transport that only serves the journal routes — and
// every fake that stands in for one — keeps implementing FactoryAPI unchanged,
// and answers a dry run with unavailable rather than a guess.
type factoryDryRunAPI interface {
	// DryRunDraft answers what a create or replacement would store.
	DryRunDraft(req FactoryCreate, journalRequestID string, replace *factoryDryRunReplace, p *factoryPrincipal) (FactoryDryRunResult, error)
	// PrepareDraftWithSources is PrepareDraft with, per field, the layer that
	// filled it.
	PrepareDraftWithSources(req FactoryCreate) (FactoryCreate, map[string]string, error)
	// DryRunAcceptanceCriteria resolves one draft's criteria into the evidence
	// a dry run reports, using the host's allowed profile descriptors.
	DryRunAcceptanceCriteria(root string, criteria []FactoryAcceptanceCriterion) ([]FactoryDryRunAcceptanceCriterion, error)
}

// DryRunDraft answers what a create or a replacement would store, without
// storing anything.
//
// journalRequestID is the journal identity the append would take — the
// caller's own id on the HTTP surface, the principal-scoped id on MCP — so a
// dry run whose id already produced an item says so instead of answering a
// value the real call would not store. replace is nil for a create and names
// the draft, with the version the caller read, for a replacement; p is the
// caller a replacement would be journalled under, which the hold gate asks.
func (a *factoryAPI) DryRunDraft(req FactoryCreate, journalRequestID string, replace *factoryDryRunReplace, p *factoryPrincipal) (FactoryDryRunResult, error) {
	if a.store == nil {
		return FactoryDryRunResult{}, ErrFactoryUnavailable
	}
	// A dry run records no request id, so an id that is spent is a refusal
	// rather than a replay: the caller asked what this call would do, and the
	// answer is that it would do nothing new (spec 2 D3).
	if used, ok := a.priorRequestItem(journalRequestID); ok {
		return FactoryDryRunResult{}, factoryInputRefusal("requestId", "request id already used by item "+used)
	}
	resolved, sources, err := a.prepareDraftWithSources(req)
	if err != nil {
		return FactoryDryRunResult{}, err
	}
	if replace != nil {
		item, err := a.dryRunReplaceCheck(*replace, resolved, p, time.Now().UTC())
		if err != nil {
			return FactoryDryRunResult{}, err
		}
		// A replacement carries the decisions a person made, exactly as the
		// store does before it writes anything.
		brief, err := factoryBriefCarried(item.Draft.Brief, resolved.Brief)
		if err != nil {
			return FactoryDryRunResult{}, err
		}
		resolved.Brief = brief
		// A replacement keeps the crew a person chose for the draft, as the
		// store does, so the dry run answers the configuration it would store.
		if item.CrewChoice != nil {
			resolved.Config = factoryCrewCopy(resolved.Config, item.Draft.Config, item.CrewChoice.Implementer, item.CrewChoice.Reviewer)
		}
	}
	if err := a.dryRunCheckEdges(FactoryItem{ID: replaceItemID(replace), RepoID: resolved.Config.RepoID}, resolved.Needs, resolved.NotAlongside); err != nil {
		return FactoryDryRunResult{}, err
	}
	var kinds []string
	if a.fleet != nil {
		kinds, _ = factoryWorkspaceForgeKinds(a.fleet.ws, resolved.Config.RepoID)
	}
	item := factoryDryRunItem("", resolved, sources, kinds)
	if len(resolved.AcceptanceCriteria) > 0 {
		_, evidence, err := a.factoryResolveAcceptanceCriteria(context.Background(), resolved.Config.ProjectRoot, resolved.AcceptanceCriteria, false)
		if err != nil {
			return FactoryDryRunResult{}, err
		}
		item.AcceptanceCriteria = evidence
	}
	return FactoryDryRunResult{Items: []FactoryDryRunItem{item}}, nil
}

// replaceItemID is the id a dry run's edge check must treat as the draft being
// edited: a replacement's own id, and "" for a create, which cannot be its own
// edge because it does not exist yet.
func replaceItemID(replace *factoryDryRunReplace) string {
	if replace == nil {
		return ""
	}
	return replace.ItemID
}

// dryRunReplaceCheck answers what the store's own replacement checks before its
// append: the item is still a draft, it is at the version the caller read, and
// the replacement does not move it to another host, project or repository. It
// reads the journal and writes nothing.
//
// The version and state are here rather than in the transport because this is
// where the store's checks live: a dry run that green-lit a stale or approved
// item would be worse than no dry run, and a second copy of the rules in a
// handler would drift from both.
func (a *factoryAPI) dryRunReplaceCheck(replace factoryDryRunReplace, candidate FactoryCreate, p *factoryPrincipal, now time.Time) (FactoryItem, error) {
	item, err := a.store.Get(replace.ItemID)
	if err != nil {
		return FactoryItem{}, err
	}
	if item.State != "draft" {
		return FactoryItem{}, fmt.Errorf("%w: the item is %s, and only a draft can be edited", ErrFactoryConflict, item.State)
	}
	if item.Version != replace.ExpectedVersion {
		return FactoryItem{}, &factoryStaleError{current: item.Version, expected: replace.ExpectedVersion}
	}
	// A held draft is edited by its owner alone, as the store checks before its
	// append: a dry run that passed an edit the store refuses would green-light
	// a call that fails.
	if err := factoryHoldAdmits(item, FactoryCommand{Kind: "edit_draft"}, p, now); err != nil {
		return FactoryItem{}, err
	}
	// The candidate is resolved and normalised, so its host is the one the
	// store would compare: normalize fills "local" for a handoff that states
	// none.
	if candidate.Config.RepoID != item.RepoID || candidate.Config.ProjectRoot != item.ProjectRoot || factoryLegacyHostID(candidate.Config.HostID) != item.HostID {
		return FactoryItem{}, fmt.Errorf("%w: an edit cannot move a draft to another host, project or repository", ErrFactoryConflict)
	}
	return item, nil
}

// dryRunCheckEdges checks a draft's edges against the journal as it stands,
// without writing: the same factoryCheckEdges the store runs under its lock, so
// a dry run refuses what the real append would refuse. The view reads each item
// by id, discarded ones included, so an edge to a discarded draft is the
// refusal it is at write time.
func (a *factoryAPI) dryRunCheckEdges(self FactoryItem, needs, notAlongside []string) error {
	if len(needs) == 0 && len(notAlongside) == 0 {
		return nil
	}
	if a.store == nil {
		return ErrFactoryUnavailable
	}
	view := func(id string) (FactoryItem, bool) {
		item, err := a.store.Get(id)
		if err != nil {
			return FactoryItem{}, false
		}
		return item, true
	}
	return factoryCheckEdges(view, self, needs, notAlongside)
}

// priorRequest answers the item a journal request id already produced, for a
// caller that has to name it rather than replay it. It is priorRequest with the
// id as well as the answer, and it reads the journal under the store's lock.
func (a *factoryAPI) priorRequestItem(requestID string) (string, bool) {
	if a.store == nil || strings.TrimSpace(requestID) == "" {
		return "", false
	}
	a.store.mu.Lock()
	defer a.store.mu.Unlock()
	payload, ok := a.store.requests[requestID]
	if !ok {
		return "", false
	}
	return payload.ItemID, true
}

// factoryDigestOf is the size and SHA-256 of one item's plan and specification:
// what a dry run answers instead of the text, and what a real create,
// replacement or submission answers beside the item it stored, so a client can
// check that the text it meant to send is the text that arrived (spec 2 D4).
func factoryDigestOf(plan, spec string) FactoryContentDigest {
	return FactoryContentDigest{
		PlanBytes:  len(plan),
		PlanSha256: factoryDigest([]byte(plan)),
		SpecBytes:  len(spec),
		SpecSha256: factoryDigest([]byte(spec)),
	}
}

// factoryDryRunItem answers one resolved item the way a dry run reports it:
// never the text, and the configuration with the host's project root blanked,
// exactly as every item view blanks it.
//
// The edges are the resolved create's own — an item id, or `key:<key>` for a
// submission's plan, which nothing written yet can turn into an id.
func factoryDryRunItem(key string, c FactoryCreate, sources map[string]string, kinds []string) FactoryDryRunItem {
	item := FactoryDryRunItem{
		Key: key, Title: c.Title,
		Digest:       factoryDigestOf(c.Plan, c.Spec),
		Config:       factoryToolConfigView(c.Config),
		Sources:      sources,
		Needs:        c.Needs,
		NotAlongside: c.NotAlongside,
		// The resolved tier rather than the sparse stored one: a dry run says
		// what the item would be, and "" is not a tier a client can render.
		Priority: factoryPriorityTier(c.Priority),
		Brief:    factoryCloneBrief(c.Brief),
	}
	// The draft is a legal draft either way; what cannot be taken is its
	// approval when the draft states no expected checks and acknowledges none
	// are required (factory manager design D3). Refusal is never set for it:
	// the draft itself is not refused.
	if !factoryChecksSettled(c.Config) {
		item.ApprovalRefusal = factoryRefusalViewOf(factoryChecksRefusal())
	} else if err := factoryUnreportableRefusalFor(c.Config.ExpectedChecks, kinds); err != nil {
		item.ApprovalRefusal = factoryRefusalViewOf(err)
	}
	return item
}

// factoryRefusalViewOf renders one refusal the way a dry run's answer reports
// it: the code a client branches on, the field it is about, and the bridge's
// own reason. The classification is factoryFailureOf's, so a dry run's refusal
// and the failure the real call would answer cannot disagree; the cause's words
// still never travel.
func factoryRefusalViewOf(err error) *FactoryRefusalView {
	failure := factoryFailureOf(err)
	view := &FactoryRefusalView{Code: failure.Code, Field: failure.Field, Reason: failure.Message}
	if refusal, ok := factoryRefusalOf(err); ok && refusal.Reason != "" {
		view.Reason = refusal.Reason
	}
	return view
}

// factoryDryRunAsked reports whether a factory route's query asks for a dry
// run. It is `?dryRun=1`, the one spelling the specification names, and
// anything else is a real call: an option is never guessed at.
func factoryDryRunAsked(r *http.Request) bool {
	return r.URL.Query().Get("dryRun") == "1"
}

// factoryWriteDryRun answers a dry run on the HTTP surface: what the call would
// store, or the refusal the real call would have given.
//
// A service that cannot answer one — every fake that stands in for FactoryAPI
// keeps implementing that interface unchanged — answers unavailable rather than
// a guess. The answer is 200, not the 201 a create takes: nothing was created.
func factoryWriteDryRun(w http.ResponseWriter, api FactoryAPI, req FactoryCreate, journalRequestID string, replace *factoryDryRunReplace, p *factoryPrincipal) {
	dry, ok := api.(factoryDryRunAPI)
	if !ok {
		factoryWriteError(w, fmt.Errorf("%w: dry runs are not available", ErrFactoryUnavailable), "", 0)
		return
	}
	result, err := dry.DryRunDraft(req, journalRequestID, replace, p)
	if err != nil {
		factoryWriteError(w, err, "", 0)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
