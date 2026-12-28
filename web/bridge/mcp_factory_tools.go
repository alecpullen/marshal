package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

// The factory tools. Their names are prefixed because the fleet tools already
// own "list" and "status", and a tool name is a contract a client compiled
// against.
const (
	factoryToolProjects = "factory_projects"
	// factoryToolDefaults answers what a draft inherits in one project before
	// it is written: each inheritable field's effective value and the layer
	// that supplies it, the fields a draft must state itself, the repositories
	// and models it may name, and the settings version an approval checks. It
	// is the read a client makes before a create, so a create never has to
	// guess which fields the project fills.
	factoryToolDefaults        = "factory_defaults"
	factoryToolList            = "factory_list"
	factoryToolGet             = "factory_get"
	factoryToolCreateDraft     = "factory_create_draft"
	factoryToolUpdateDraft     = "factory_update_draft"
	factoryToolApproveAndQueue = "factory_approve_and_queue"
	factoryToolAnswerQuestion  = "factory_answer_question"
	// factoryToolAccept answers one open stop with a person's readiness
	// decision: the known findings are accepted and the item carries on to
	// ready (design C4). It is one command per tool, like approve and answer,
	// and it is admitted only under the approval authority.
	factoryToolAccept = "factory_accept"
	// factoryToolSubmitPlans writes a feature's plans as one set: the plans in
	// the order they run, their needs written against each other by key, and
	// every draft of the call carrying one submission identity.
	factoryToolSubmitPlans = "factory_submit_plans"
	// The plan-revision tools. A proposal's assessment is a two-step
	// handshake — claim, then deliver — so a client that disappears between
	// the two leaves a journalled attempt rather than an unrecorded one.
	factoryToolRevisionPending = "factory_revision_pending"
	factoryToolRevisionClaim   = "factory_revision_claim"
	factoryToolRevisionAssess  = "factory_revision_assess"
	// The backlog tools. They are the one part of the surface that is not
	// about an item: an entry is work that is not a plan yet, and the project
	// it belongs to is the whole scope. No tool deletes: a tombstone is the
	// person's, through the Studio's routes.
	factoryToolBacklogList   = "factory_backlog_list"
	factoryToolBacklogAdd    = "factory_backlog_add"
	factoryToolBacklogUpdate = "factory_backlog_update"
	// The queue tools. A client reads the queue with read and moves one item,
	// or rewrites its edges, with editDraft. Nothing here approves: approving
	// is factory_approve_and_queue's, and a queue tool acts on work that is
	// already approved.
	factoryToolQueue    = "factory_queue"
	factoryToolRank     = "factory_rank"
	factoryToolSetEdges = "factory_set_edges"
	// factoryToolDiscard ends one or more drafts that were never approved. It
	// is the one tool for work that will never run: it cannot be undone, and a
	// draft the caller needs again is made with a new request id.
	factoryToolDiscard = "factory_discard"
	// factoryToolSetPriority moves one item — or a whole submission, in one
	// request — between the queue's priority tiers, all or nothing, and answers
	// each item's own tier, its effective tier and the donor that raises it
	// (queue priority design D7). It is a queue-organization command like
	// rank and set_edges, so it is neither a run control nor a stop-card
	// action.
	factoryToolSetPriority = "factory_set_priority"
	// factoryToolAct runs the run controls the status serves for an item:
	// retry, stop, reconcile, drop a need, adopt a head, recover and discard
	// (factory-manager design D4). One tool for them keeps the list a
	// conversation reads short; the bridge, not the schema, says which of them
	// the item takes now.
	factoryToolAct = "factory_act"
	// The manager's read tools (factory-manager design D3). Each is a thin
	// view over the route the Studio reads: factory_status over the served
	// statuses, factory_health over the health route, factory_timeline over the
	// item's timeline route, factory_activity over the journal's own history,
	// and factory_transcript over the function the worker transcript route
	// serves. None of them derives a fact the route would not.
	factoryToolStatus      = "factory_status"
	factoryToolHealth      = "factory_health"
	factoryToolReviewStats = "factory_review_stats"
	factoryToolActivity    = "factory_activity"
	factoryToolTranscript  = "factory_transcript"
	factoryToolTimeline    = "factory_timeline"
	// factoryToolChanges answers what changed since a cursor the conversation
	// holds, so "what happened while I was away?" needs no re-reading of every
	// item (factory-manager design D9). It is the one read whose point of view
	// is the journal's own order rather than an item's.
	factoryToolChanges = "factory_changes"
	// The business-outcome tools (factory-manager design D6). Merging a
	// reviewed set and stating the outcome are the person's decisions, so each
	// keeps a tool of its own and they share one capability, merge, with its
	// own authority. Both are admitted by the bridge: a receipt for this exact
	// item and head, or a standing grant recorded for merge itself.
	factoryToolMerge    = "factory_merge"
	factoryToolComplete = "factory_complete"
)

// Bounds on what a manager read answers. A status list is a navigation
// surface like factory_list; an activity answer is the newest few entries of a
// journal that holds up to factoryRecordLimit; a transcript tail is the last
// few turns of a session that can be megabytes. Compact by default is design
// D3: a conversation spends context only when it asks for more.
const (
	factoryToolActivityDefault    = 5
	factoryToolActivityLimit      = 50
	factoryToolTranscriptTurns    = 3
	factoryToolTranscriptMaxTurns = 20
	factoryToolTranscriptBytes    = 16 << 10
)

// factoryAuthorityDelegated is the one answer authority that is not a stored
// grant's approval authority: it names the delegation capability instead, and
// it is the only client-supplied value that selects a different check.
const factoryAuthorityDelegated = "delegated"

// factoryBuiltinInlineLimit is the most inline plan and spec text one built-in
// session may carry in a submission. A built-in session works in a project's
// checkout, so its plans are files named by a ref, and a call that carries them
// inline instead is the failure the authoring flow exists to prevent: a
// submission this large is truncated, or cut down to placeholders, and nobody
// sees what was stored until it runs (factory-manager design D7). External
// clients are unaffected — one may have no checkout to commit from.
const factoryBuiltinInlineLimit = 64 << 10

// Domain failure codes. The envelope carries no other detail than a code and a
// fixed message, so no failure names a project, an item, a path or a version.
const (
	factoryCodeInvalidInput = "invalid_input"
	factoryCodeNotFound     = "not_found"
	factoryCodeConflict     = "conflict"
	factoryCodeUnsupported  = "unsupported"
	factoryCodeUnavailable  = "unavailable"
	factoryCodeDenied       = "denied"
	// factoryCodeUserDirectionRequired is the one failure a caller can answer:
	// the operation acts on a person's instruction, the bridge minted a receipt
	// for exactly it, and the caller must present that receipt after the
	// trusted confirmation. Without it the model's own "user_directed" claim
	// proves nothing and nothing is journalled.
	factoryCodeUserDirectionRequired = "user_direction_required"
)

// Bounds on the projections. The journal holds up to factoryRecordLimit per
// item; a tool result is a view of it, not a copy, so the list and the history
// it returns are capped.
const (
	factoryToolListLimit    = 100
	factoryToolHistoryLimit = 50
	factoryToolTextLimit    = 4000
)

var (
	// errFactoryToolInput is a request whose shape this bridge refuses: an
	// unknown field, trailing data, a missing required argument, a
	// client-supplied project root or an authority value this tool does not
	// accept.
	errFactoryToolInput = errors.New("invalid factory tool arguments")
	// errFactoryToolAuthority is an approval claiming an authority the grant
	// does not carry. It is a denial: the stored authority is never echoed.
	errFactoryToolAuthority = errors.New("factory approval authority does not match the grant")
)

// factoryToolFailure is the domain failure an MCP factory tool reports inside
// its result. It is a value, not an error string, so a caller can branch on it.
//
// Field is the request's own JSON path the refusal is about, when the bridge
// knows one: it is what lets a client put the reason under the control it
// rendered. Every failure that names no field omits it, so those results
// marshal exactly as they always did.
//
// Receipt and ReceiptExpiresAt are present only on a user_direction_required
// failure: the opaque receipt this bridge minted for exactly the refused
// operation, and when it lapses. Every other failure carries neither, so those
// results marshal exactly as they always did.
type factoryToolFailure struct {
	Code             string `json:"code"`
	Message          string `json:"message"`
	Field            string `json:"field,omitempty"`
	Receipt          string `json:"receipt,omitempty"`
	ReceiptExpiresAt string `json:"receiptExpiresAt,omitempty"`
	// Summary is the operation in the bridge's own words, present only on a
	// user_direction_required failure: one sentence naming the action and the
	// items it acts on, so the confirmation a person reads says what it does
	// (factory-manager design D5). Every other failure carries none, so those
	// results marshal exactly as they always did.
	Summary string `json:"summary,omitempty"`
}

// marshalDeniedCapability is the capability a capability denial carries, or
// "" for any other error.
func marshalDeniedCapability(err error) string {
	var denied marshalCapabilityDeniedError
	if errors.As(err, &denied) {
		return denied.capability
	}
	return ""
}

// factoryFailureOf classifies one service error into the domain failure a
// client sees. Unauthorised access and a nonexistent indirect id are the same
// answer on purpose: no failure may be used to learn which ids exist.
func factoryFailureOf(err error) factoryToolFailure {
	// A refusal says why, in the bridge's own words, and names the field it is
	// about. This is the whole point of the type: the reason travels, and the
	// cause behind it does not.
	if refusal, ok := factoryRefusalOf(err); ok {
		code, message := factoryCodeInvalidInput, "invalid request"
		if errors.Is(refusal.sentinel, errFactoryConfig) || errors.Is(refusal.sentinel, ErrFactoryForgeUnsupported) {
			code, message = factoryCodeUnsupported, "configuration unsupported"
		}
		if refusal.Reason != "" {
			message += ": " + refusal.Reason
		}
		return factoryToolFailure{Code: code, Message: message, Field: refusal.Field}
	}
	switch {
	case errors.Is(err, errMarshalUserDirectionRequired):
		failure := factoryToolFailure{
			Code:    factoryCodeUserDirectionRequired,
			Message: "the user must confirm this operation",
		}
		var challenge *marshalUserDirectionChallenge
		if errors.As(err, &challenge) {
			failure.Receipt = challenge.Receipt
			failure.ReceiptExpiresAt = challenge.ExpiresAt.UTC().Format(time.RFC3339)
			failure.Summary = challenge.Summary
		}
		return failure
	case errors.Is(err, errMarshalCapabilityDenied):
		return factoryToolFailure{
			Code: factoryCodeDenied,
			Message: "this session's Studio access does not allow " +
				marshalCapabilityWords(marshalDeniedCapability(err)) +
				"; a person can change it in the Studio's Library under Sessions",
		}
	case errors.Is(err, errFactoryDenied), errors.Is(err, ErrFactoryNotFound):
		return factoryToolFailure{Code: factoryCodeNotFound, Message: "not found"}
	case errors.Is(err, errFactoryToolAuthority):
		return factoryToolFailure{Code: factoryCodeDenied, Message: "authority does not match the configured grant"}
	case errors.Is(err, ErrFactoryConflict):
		// The reason is the refusal's own: composed by the journal from the
		// item's state and the command's kind, never from the caller's text,
		// so a client can say why it was refused (and an agent can act on it).
		message := "conflict with the item's current state or version"
		if reason := factoryConflictReason(err); reason != factoryConflictReasonFallback {
			message += ": " + reason
		}
		return factoryToolFailure{Code: factoryCodeConflict, Message: message}
	case errors.Is(err, ErrFactoryUnavailable), errors.Is(err, ErrFactoryLocked), errors.Is(err, ErrFactoryCorrupt):
		return factoryToolFailure{Code: factoryCodeUnavailable, Message: "factory unavailable"}
	case errors.Is(err, errFactoryConfig), errors.Is(err, ErrFactoryForgeUnsupported):
		return factoryToolFailure{Code: factoryCodeUnsupported, Message: "configuration unsupported"}
	default:
		// Everything else is a rejected request — malformed arguments, a plan
		// and specification over the import limit, an identity the draft may
		// not move — and its own text may name fields or state, so it is not
		// passed through.
		return factoryToolFailure{Code: factoryCodeInvalidInput, Message: "invalid request"}
	}
}

// factoryToolCall serves one factory tool, reporting whether the name was one.
func (s *Server) factoryToolCall(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, name string, args json.RawMessage) bool {
	switch name {
	case factoryToolProjects, factoryToolDefaults, factoryToolList, factoryToolGet, factoryToolCreateDraft,
		factoryToolSubmitPlans, factoryToolUpdateDraft, factoryToolApproveAndQueue,
		factoryToolAccept, factoryToolAnswerQuestion, factoryToolRevisionPending,
		factoryToolRevisionClaim, factoryToolRevisionAssess, factoryToolBacklogList,
		factoryToolBacklogAdd, factoryToolBacklogUpdate, factoryToolQueue, factoryToolRank,
		factoryToolSetEdges, factoryToolDiscard, factoryToolSetPriority, factoryToolAct, factoryToolStatus, factoryToolHealth,
		factoryToolReviewStats,
		factoryToolActivity, factoryToolTranscript, factoryToolTimeline, factoryToolChanges,
		factoryToolMerge, factoryToolComplete:
	default:
		return false
	}
	if s.factory == nil {
		// A bridge without a factory answers explicitly: an unavailable domain
		// result, never an unauthenticated or unaccounted path around it.
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeUnavailable, Message: "factory is not enabled on this bridge"})
		return true
	}
	switch name {
	case factoryToolProjects:
		s.factoryToolProjects(w, c, id)
	case factoryToolDefaults:
		s.factoryToolDefaults(w, r, c, id, args)
	case factoryToolList:
		s.factoryToolList(w, c, id, args)
	case factoryToolGet:
		s.factoryToolGet(w, c, id, args)
	case factoryToolCreateDraft:
		s.factoryToolCreateDraft(w, c, id, args)
	case factoryToolSubmitPlans:
		s.factoryToolSubmitPlans(w, r, c, id, args)
	case factoryToolUpdateDraft:
		s.factoryToolUpdateDraft(w, c, id, args)
	case factoryToolApproveAndQueue:
		s.factoryToolApproveAndQueue(w, r, c, id, args)
	case factoryToolAnswerQuestion:
		s.factoryToolAnswerQuestion(w, r, c, id, args)
	case factoryToolAccept:
		s.factoryToolAccept(w, r, c, id, args)
	case factoryToolRevisionPending:
		s.factoryToolRevisionPending(w, c, id, args)
	case factoryToolRevisionClaim:
		s.factoryToolRevisionClaim(w, r, c, id, args)
	case factoryToolRevisionAssess:
		s.factoryToolRevisionAssess(w, r, c, id, args)
	case factoryToolBacklogList:
		s.factoryToolBacklogList(w, c, id, args)
	case factoryToolBacklogAdd:
		s.factoryToolBacklogAdd(w, c, id, args)
	case factoryToolBacklogUpdate:
		s.factoryToolBacklogUpdate(w, c, id, args)
	case factoryToolQueue:
		s.factoryToolQueue(w, c, id, args)
	case factoryToolRank:
		s.factoryToolRank(w, r, c, id, args)
	case factoryToolSetEdges:
		s.factoryToolSetEdges(w, r, c, id, args)
	case factoryToolDiscard:
		s.factoryToolDiscard(w, c, id, args)
	case factoryToolSetPriority:
		s.factoryToolSetPriority(w, c, id, args)
	case factoryToolAct:
		s.factoryToolAct(w, r, c, id, args)
	case factoryToolStatus:
		s.factoryToolStatus(w, r, c, id, args)
	case factoryToolHealth:
		s.factoryToolHealth(w, c, id, args)
	case factoryToolReviewStats:
		s.factoryToolReviewStats(w, c, id, args)
	case factoryToolActivity:
		s.factoryToolActivity(w, c, id, args)
	case factoryToolTranscript:
		s.factoryToolTranscript(w, r, c, id, args)
	case factoryToolTimeline:
		s.factoryToolTimeline(w, r, c, id, args)
	case factoryToolChanges:
		s.factoryToolChanges(w, c, id, args)
	case factoryToolMerge:
		s.factoryToolMerge(w, r, c, id, args)
	case factoryToolComplete:
		s.factoryToolComplete(w, r, c, id, args)
	}
	return true
}

// factoryToolProjects lists this client's project ids and the capabilities it
// holds on each. Nothing here is fleet policy: a grant is the only authority.
func (s *Server) factoryToolProjects(w http.ResponseWriter, c MCPClient, id json.RawMessage) {
	if principal := s.toolPrincipal(c); principal.Builtin {
		// A built-in session holds no client grant: its authority is the
		// access the store holds for the project its binding names.
		s.factoryToolProjectsBuiltin(w, principal, id)
		return
	}
	client, ok := s.fleet.ws.Client(c.ID)
	if !ok {
		writeFactoryToolFailure(w, id, factoryFailureOf(errFactoryDenied))
		return
	}
	projects := []map[string]any{}
	for _, grant := range client.FactoryGrants {
		root, ok := s.fleet.ws.ProjectRootByID(grant.ProjectID)
		if !ok {
			// A removed project's id no longer resolves, so its grant names
			// nothing and is not listed.
			continue
		}
		capabilities := []string{}
		for _, capability := range []string{
			factoryCapabilityRead, factoryCapabilityCreateDraft, factoryCapabilityEditDraft,
			factoryCapabilityAnswerQuestion, factoryCapabilityApproveAndQueue,
			factoryCapabilityBacklog, factoryCapabilityOperate,
		} {
			if s.factoryAuth.grantAllows(grant, capability) {
				capabilities = append(capabilities, capability)
			}
		}
		if grant.AnswerQuestion {
			if ps := s.fleet.ws.ProjectSettingsFor(root); ps.PlannerDelegationEnabled && ps.DesignatedMCPClientID == c.ID {
				capabilities = append(capabilities, factoryCapabilityDelegatedAnswer)
			}
		}
		identity := s.factoryProjectIdentityOf(context.Background(), root)
		entry := map[string]any{"projectId": grant.ProjectID, "capabilities": capabilities, "name": identity.Name}
		if identity.Repository != "" {
			entry["repository"] = identity.Repository
		}
		connectedRepo, connected := s.connectedRepo(context.Background(), root)
		entry["connected"] = connected
		if connected {
			entry["repoId"] = connectedRepo.ID
		}
		if s.factoryAuth.grantAllows(grant, factoryCapabilityApproveAndQueue) {
			// The authority an approve call must claim, so the assertion can
			// match the configuration instead of guessing.
			entry["approvalAuthority"] = grant.ApprovalAuthority
		}
		projects = append(projects, entry)
	}
	writeFactoryToolResult(w, id, map[string]any{"projects": projects})
}

// factoryToolDefaults answers what a draft inherits in one project, before one
// is written: each inheritable field's effective value and the layer that
// supplies it, the fields a draft must state itself, the repositories and
// models it may name, and the settings version an approval checks.
//
// It needs the read capability, the same as factory_get. The repositories it
// lists are exactly the ones this client's grant allows on the project: the
// filter is the authorizer a create's own repository is checked against, so a
// repository the answer offers is one a draft may name.
func (s *Server) factoryToolDefaults(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolProjectArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.authorizeToolRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	reader, ok := s.factory.(factoryDefaultsReader)
	if !ok {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeUnavailable, Message: "factory unavailable"})
		return
	}
	ctx := context.Background()
	if r != nil {
		ctx = r.Context()
	}
	view, err := reader.Defaults(ctx, root, func(repoID string) bool {
		return s.authorizeToolRead(c.ID, a.ProjectID, repoID) == nil
	})
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, view)
}

// factoryToolList returns this project's item summaries. A discarded draft is in
// no list unless the call asks for it, which is what IncludeDiscarded is for: a
// client can see what it threw away without the default list carrying it
// (spec 1 D4).
func (s *Server) factoryToolList(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolListArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.authorizeToolRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	listed := s.factory.List()
	if a.IncludeDiscarded || a.IncludeClosed {
		// The include options are asked of the concrete service: a transport
		// that only serves the read surface answers the default list.
		if reader, ok := s.factory.(factoryListAllReader); ok {
			listed = reader.ListAll()
		}
	}
	if !a.IncludeDiscarded {
		// The full read carries archived discarded items too; the default
		// list still leaves a discarded draft out.
		kept := make([]FactoryItem, 0, len(listed))
		for _, item := range listed {
			if item.State != "discarded" {
				kept = append(kept, item)
			}
		}
		listed = kept
	}
	items := []factoryToolItemSummary{}
	// One derivation pass over the listed items answers every item's effective
	// tier and donor, so a list never derives them once per row (queue
	// priority design D7).
	eff := factoryEffectivePriorities(listed)
	for _, item := range listed {
		if item.ProjectRoot != root {
			continue
		}
		// The grant scopes the project; the client's repository allowlist
		// scopes the items inside it, exactly as the authorizer checks it.
		if err := s.authorizeToolRead(c.ID, a.ProjectID, item.RepoID); err != nil {
			continue
		}
		items = append(items, s.factoryToolSummary(item, eff))
	}
	// Newest first: the store orders by ID, which is random hex, so a
	// truncated list would otherwise drop an arbitrary subset and drop a
	// different one only when an unrelated item was added.
	sort.Slice(items, func(i, j int) bool {
		if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
			return items[i].UpdatedAt.After(items[j].UpdatedAt)
		}
		return items[i].ItemID < items[j].ItemID
	})
	result := map[string]any{"projectId": a.ProjectID, "items": items, "total": len(items)}
	if len(items) > factoryToolListLimit {
		// A truncated list says so: without the marker and the total, a
		// client cannot tell a dropped item from a deleted one.
		result["items"] = items[:factoryToolListLimit]
		result["truncated"] = true
	}
	writeFactoryToolResult(w, id, result)
}

// factoryToolGet returns one stored item: its plan, specification, effective
// configuration, version, state, decision, latest outcome and history.
func (s *Server) factoryToolGet(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolItemArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.authorizeToolRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	item, err := s.factoryToolRead(c.ID, a.ProjectID, root, a.ItemID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, s.factoryToolDetail(a.ProjectID, item))
}

// factoryToolStatus answers one item's or every item's served status: why it
// stopped, what it continues into, who it waits on and since when, and what its
// worker holds (factory-manager design D3).
//
// It is a thin view over the projection the status route serves, read through
// the same interface, so the conversation and the Studio cannot describe an
// item differently. Nothing is re-derived here: the cause, the next step and
// the waiting party are the bridge's answers, and this tool only drops the
// fields a manager does not read by default.
func (s *Server) factoryToolStatus(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolStatusArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.authorizeToolRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	reader, ok := s.factory.(factoryStatusReader)
	if !ok {
		// A service that derives no statuses has none to describe. An empty
		// list would read as "nothing is stopped", so it says what it knows.
		writeFactoryToolResult(w, id, map[string]any{"unavailable": "factory status is not available"})
		return
	}
	statuses := reader.Statuses(r.Context()).Statuses

	var items []FactoryItem
	if strings.TrimSpace(a.ItemID) != "" {
		// One item: another project's is not found, exactly as factory_get
		// decides, and the repository allowlist is checked with it.
		item, err := s.factoryToolRead(c.ID, a.ProjectID, root, a.ItemID)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		items = []FactoryItem{item}
	} else {
		for _, item := range s.factory.List() {
			if item.ProjectRoot != root {
				continue
			}
			if err := s.authorizeToolRead(c.ID, a.ProjectID, item.RepoID); err != nil {
				continue
			}
			items = append(items, item)
		}
		sort.Slice(items, func(i, j int) bool {
			if !items[i].UpdatedAt.Equal(items[j].UpdatedAt) {
				return items[i].UpdatedAt.After(items[j].UpdatedAt)
			}
			return items[i].ID < items[j].ID
		})
	}

	views := make([]factoryToolStatusView, 0, len(items))
	for _, item := range items {
		views = append(views, s.factoryToolStatusView(item, statuses[item.ID], a.Detail))
	}
	writeFactoryToolResult(w, id, map[string]any{
		"projectId": a.ProjectID, "items": views, "total": len(views),
	})
}

// factoryToolStatusView is the compact status of one item: the stop card in
// the words the bridge serves, without the checkout and merge fields a
// conversation asks for only when it is explaining a stopped item. Detail
// carries the whole served status when the caller asked for it.
func (s *Server) factoryToolStatusView(item FactoryItem, status FactoryItemStatus, detail bool) factoryToolStatusView {
	priority, effective := factoryToolPriorityTiers(status.Priority, status.EffectivePriority)
	view := factoryToolStatusView{
		ItemID: item.ID, Title: item.Title, State: item.State,
		WaitingOn: status.WaitingOn, WaitingItems: status.WaitingItems,
		Cause: status.Cause, Next: status.Next,
		RetryNeedsRounds:  status.RetryNeedsRounds,
		Actions:           status.Actions,
		Priority:          priority,
		EffectivePriority: effective,
		InheritedFrom:     status.InheritedFrom,
		Link:              s.factoryToolLink(item.ID),
	}
	// WaitingSince is a pointer so an item that has never waited omits the
	// field: encoding/json does not apply omitempty to a zero time.Time, and a
	// served zero would read as a wait that began in year one.
	if !status.WaitingSince.IsZero() {
		since := status.WaitingSince
		view.WaitingSince = &since
	}
	if status.Worker != nil {
		view.WorkerRole, view.WorkerState = status.Worker.Role, status.Worker.State
	}
	if detail {
		served := status
		view.Detail = &served
	}
	return view
}

// factoryToolHealth answers how the factory's own machinery is doing: the
// scheduler, the forge's pause, the items it cannot read, and the daemon's
// pending restart (factory-manager design D3, decision 7).
//
// A service that derives no health is a fact the conversation can carry on
// without, so it is answered as an unavailable result rather than as a
// failure: "this bridge does not say" is not "the factory is healthy", and it
// is not an error either.
func (s *Server) factoryToolHealth(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolProjectArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	if _, err := s.authorizeToolRoot(c.ID, a.ProjectID); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	reader, ok := s.factory.(factoryHealthReader)
	if !ok {
		writeFactoryToolResult(w, id, map[string]any{"unavailable": "factory health is not available"})
		return
	}
	writeFactoryToolResult(w, id, reader.Health())
}

// factoryToolReviewStats answers per reviewer model review statistics over a
// window: reviews, sending-back findings per review, the clean rate, the fixed
// rate from finding answers, CI escapes, and median and p90 duration. days
// defaults to 7 and is clamped to 30.
func (s *Server) factoryToolReviewStats(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolReviewStatsArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.authorizeToolRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	days := a.Days
	if days <= 0 {
		days = 7
	}
	if days > 30 {
		days = 30
	}
	reader, ok := s.factory.(factoryReviewStatsReader)
	if !ok {
		writeFactoryToolResult(w, id, map[string]any{"stats": []FactoryReviewStats{}})
		return
	}
	stats := reader.ReviewStats(days)
	if root != "" {
		// The reader answers every item the journal holds; the tool scopes
		// the answer to the project the grant authorizes and the client's
		// repository allowlist.
		items := s.factory.List()
		if all, ok := s.factory.(factoryListAllReader); ok {
			items = all.ListAll()
		}
		scoped := make([]FactoryItem, 0, len(items))
		for _, item := range items {
			if item.ProjectRoot != root {
				continue
			}
			if err := s.authorizeToolRead(c.ID, a.ProjectID, item.RepoID); err != nil {
				continue
			}
			scoped = append(scoped, item)
		}
		now := time.Now().UTC()
		if concrete, ok := s.factory.(*factoryAPI); ok && concrete.controller != nil {
			now = concrete.controller.now()
		}
		stats = factoryReviewStatsOf(scoped, now.Add(-time.Duration(days)*24*time.Hour))
	}
	writeFactoryToolResult(w, id, map[string]any{"stats": stats})
}

// factoryToolActivity answers one item's newest history entries, newest first
// (factory-manager design D3, decision 4).
//
// The entries are served as the facts the journal holds — when, what kind, the
// bridge's own message, and the effect or decision the entry names. Nothing is
// reworded: legibility 3 words history in the surface that draws it
// (activitySentence), and Marshal is a second client doing its own wording from
// the same facts, never a second copy of the sentences.
func (s *Server) factoryToolActivity(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolActivityArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.authorizeToolRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	item, err := s.factoryToolRead(c.ID, a.ProjectID, root, a.ItemID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	limit := a.Limit
	if limit <= 0 {
		limit = factoryToolActivityDefault
	}
	if limit > factoryToolActivityLimit {
		// A cap rather than a refusal: the newest entries are what the caller
		// asked for, and a bounded answer still answers.
		limit = factoryToolActivityLimit
	}
	if limit > len(item.History) {
		limit = len(item.History)
	}
	entries := make([]factoryToolActivityEntry, 0, limit)
	for n := len(item.History) - 1; n >= 0 && len(entries) < limit; n-- {
		entries = append(entries, factoryToolActivityEntryOf(item, item.History[n]))
	}
	writeFactoryToolResult(w, id, map[string]any{
		"projectId": a.ProjectID, "itemId": item.ID, "title": item.Title,
		"entries": entries, "total": len(item.History), "link": s.factoryToolLink(item.ID),
	})
}

// factoryToolActivityEntryOf projects one history entry as a fact: the time,
// the kind and the message the bridge wrote, and what the entry names.
//
// An entry names an effect when it carries an effect id, and the effect's kind,
// role and status are read from the item's own journal. One names a decision
// when it carries no effect and its kind is one the controller journals a
// decision under — the same closed set the timeline reads — and then the
// decision's kind is the entry's own kind, said as a fact so a caller does not
// have to know that convention.
func factoryToolActivityEntryOf(item FactoryItem, event FactoryEvent) factoryToolActivityEntry {
	entry := factoryToolActivityEntry{
		At: event.At, Kind: event.Kind, Message: factoryToolClip(event.Message, factoryToolTextLimit),
	}
	if event.EffectID != "" {
		for n := len(item.Effects) - 1; n >= 0; n-- {
			if item.Effects[n].ID != event.EffectID {
				continue
			}
			entry.EffectKind = item.Effects[n].Kind
			entry.EffectRole = item.Effects[n].WorkerRole
			entry.EffectStatus = item.Effects[n].Status
			entry.EffectCheckpoint = item.Effects[n].Checkpoint
			break
		}
		return entry
	}
	if factoryTimelineDecisionKinds[event.Kind] {
		entry.DecisionKind = event.Kind
	}
	return entry
}

// factoryChangesReader is a factory service that answers what changed since a
// journal sequence (factory-manager design D9). A service that keeps no journal
// is not one, and the changes read says so rather than answering an empty list
// that would read as "nothing happened".
type factoryChangesReader interface {
	ChangedSince(uint64) ([]FactoryItem, uint64, time.Time)
}

// factoryToolChanges answers what changed since the cursor a conversation holds
// (factory-manager design D9): the project's items whose last write is above the
// cursor's sequence, in journal order, each with the state and waiting party it
// has now and the history entries the cursor has not seen.
//
// A call with no cursor changes nothing and answers a cursor, so a first call
// establishes the point to read from instead of replaying a journal the
// conversation never saw. Nothing here is proactive: the answer is served when
// it is asked for, and telling the person that something happened stays with the
// notifications.
func (s *Server) factoryToolChanges(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolChangesArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.authorizeToolRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	reader, ok := s.factory.(factoryChangesReader)
	if !ok {
		writeFactoryToolResult(w, id, map[string]any{"unavailable": "factory changes are not available"})
		return
	}
	// A conversation keeps its cursor with its task (factory-manager design D9,
	// decision 4): a built-in session bound to one that asks with no cursor
	// resumes from the task's, and the cursor this answer carries is stored back
	// on it. A cursor the caller states is its own, and is stored on nothing.
	task, tasks := s.factoryToolCursorTask(c)
	explicit := strings.TrimSpace(a.Cursor) != ""
	cursor := a.Cursor
	if !explicit && task.ID != "" {
		cursor = task.FactoryCursor
	}
	first := strings.TrimSpace(cursor) == ""
	seq, since, err := factoryCursorDecode(cursor)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	if first {
		// A first call asks from the end of the journal: every item's last
		// sequence is at or below it, so the answer carries no changes and the
		// current sequence is the cursor to read from.
		seq = ^uint64(0)
	}
	items, next, at := reader.ChangedSince(seq)

	changes := make([]factoryToolChange, 0, len(items))
	for _, item := range items {
		if item.ProjectRoot != root {
			continue
		}
		// Another repository this principal cannot read is outside the answer,
		// exactly as factory_status's list is.
		if err := s.authorizeToolRead(c.ID, a.ProjectID, item.RepoID); err != nil {
			continue
		}
		changes = append(changes, s.factoryToolChangeOf(item, since))
	}
	nextCursor := factoryCursorEncode(next, at)
	if !explicit && tasks != nil && task.ID != "" && nextCursor != "" {
		// The read already happened, so bookkeeping that failed must not lose
		// the answer: a person's catch-up is worth more than the write, and the
		// next call re-establishes the cursor from the journal anyway.
		if _, _, err := tasks.SetTaskFactoryCursor(task.ID, nextCursor); err != nil {
			slog.Warn("factory changes: recording the task's cursor", "task", task.ID, "error", err)
		}
	}
	writeFactoryToolResult(w, id, map[string]any{
		"projectId": a.ProjectID,
		"cursor":    nextCursor,
		"changes":   changes,
		"total":     len(changes),
	})
}

// factoryToolCursorTask is the coordinator task, and the store holding it, that
// the calling built-in session carries its catch-up for (factory-manager design
// D9, decision 4).
//
// An external client, a built-in session no task names, and a bridge with no
// coordinator store all answer none: their cursor is the caller's own to keep,
// and nothing here invents a task to write it under.
func (s *Server) factoryToolCursorTask(c MCPClient) (contract.CoordinatorTask, *coordinatorStore) {
	binding, ok := s.marshalBindingFor(c.ID)
	if !ok {
		return contract.CoordinatorTask{}, nil
	}
	svc, err := s.coordinatorAvailable()
	if err != nil {
		return contract.CoordinatorTask{}, nil
	}
	task, ok := svc.store.BySession(binding.SessionID)
	if !ok {
		return contract.CoordinatorTask{}, nil
	}
	return task, svc.store
}

// factoryToolChangeOf is one changed item: what it is now, and the journal
// entries it holds that are newer than the cursor's bridge time. The entries
// are the activity read's own facts, so the two answers cannot describe one
// entry differently.
func (s *Server) factoryToolChangeOf(item FactoryItem, since time.Time) factoryToolChange {
	entries := make([]factoryToolActivityEntry, 0, len(item.History))
	for n := len(item.History) - 1; n >= 0; n-- {
		event := item.History[n]
		if !event.At.After(since) {
			continue
		}
		entries = append(entries, factoryToolActivityEntryOf(item, event))
	}
	return factoryToolChange{
		ItemID: item.ID, Title: item.Title, State: item.State,
		WaitingOn: s.factoryToolWaitingOn(item), Link: s.factoryToolLink(item.ID),
		Entries: entries,
	}
}

// factoryToolWaitingOn reports who has an item's next move now, through the one
// rule the served status and the attention read both ask, so a change and a
// status cannot disagree about who is holding an item.
func (s *Server) factoryToolWaitingOn(item FactoryItem) string {
	api, ok := s.factory.(*factoryAPI)
	if !ok {
		return ""
	}
	waiting, _ := api.controller.factoryWaitingOn(item, time.Now().UTC())
	return waiting
}

// factoryToolChange is one item a changes answer reports: what it is now, where
// it opens, and the entries the cursor had not seen.
type factoryToolChange struct {
	ItemID    string `json:"itemId"`
	Title     string `json:"title"`
	State     string `json:"state"`
	WaitingOn string `json:"waitingOn,omitempty"`
	Link      string `json:"link"`
	// Entries are newest first, as factory_activity answers them.
	Entries []factoryToolActivityEntry `json:"entries"`
}

// factoryToolTranscript answers the tail of the item's worker transcript
// (factory-manager design D3, decision 5).
//
// The worker is the item's current one, or the newest effect's when the status
// derives none. The transcript is read through the same function the worker
// transcript route serves, so the two cannot disagree, and it never starts a
// runtime: a parked worker answers its stored transcript.
func (s *Server) factoryToolTranscript(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolTranscriptArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.authorizeToolRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	item, err := s.factoryToolRead(c.ID, a.ProjectID, root, a.ItemID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	turns := a.Turns
	if turns <= 0 {
		turns = factoryToolTranscriptTurns
	}
	if turns > factoryToolTranscriptMaxTurns {
		turns = factoryToolTranscriptMaxTurns
	}
	view := factoryToolTranscriptView{
		ProjectID: a.ProjectID, ItemID: item.ID, Title: item.Title,
		Link: s.factoryToolLink(item.ID), Turns: turns,
	}
	worker, ok := s.factoryToolTranscriptWorker(item)
	if !ok {
		// No worker is a state, not a failure: an item that never spawned one
		// has no tail to read, and saying so is the honest answer.
		view.Note = "this item has no worker"
		writeFactoryToolResult(w, id, view)
		return
	}
	view.Worker, view.Role = worker.AgentID, worker.Role
	if s.fleet == nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
		return
	}
	read, err := s.fleet.FactoryWorkerTranscript(r.Context(), worker.AgentID)
	if err != nil {
		if errors.Is(err, ErrUnknownSession) {
			writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryNotFound))
			return
		}
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	view.State, view.Reason, view.ReadAt = read.State, read.Reason, read.ReadAt
	if read.Stack != nil {
		view.Stack = factoryToolTranscriptTail(*read.Stack, turns)
		view.Turns = len(view.Stack.Roots)
	}
	writeFactoryToolResult(w, id, view)
}

// factoryToolTranscriptWorker is the worker whose transcript an item's tail is
// read from: the current one the status serves, or the newest effect's worker
// when it derives none (factory-manager design D3, decision 5).
func (s *Server) factoryToolTranscriptWorker(item FactoryItem) (FactoryWorkerStatus, bool) {
	if reader, ok := s.factory.(factoryStatusReader); ok {
		if status, ok := reader.Statuses(context.Background()).Statuses[item.ID]; ok && status.Worker != nil {
			return *status.Worker, true
		}
	}
	for n := len(item.Effects) - 1; n >= 0; n-- {
		if w := item.Effects[n].Worker; w != nil && w.AgentID != "" {
			// The state is the transcript read's to serve, not this fallback's
			// to guess: an answer that named a state here would be a second
			// rule for the same fact, and one that said "live" for a parked
			// worker. Who to read is all this decides.
			return FactoryWorkerStatus{AgentID: w.AgentID, Role: w.Role}, true
		}
	}
	return FactoryWorkerStatus{}, false
}

// factoryToolTranscriptTail cuts a stored transcript to its last turns, then
// to the byte bound from the end (factory-manager design D3, decision 5).
//
// A turn is a root of the stack, and the nodes reachable from it are that
// turn's. Keeping the last roots and their nodes is what "the tail" means for a
// client that reads the end of a conversation. The byte bound drops the oldest
// turn first and then the oldest steps of the turn that remains, so what
// survives is always the newest end and never a row whose turn or parent is
// gone. A stack whose newest turn alone exceeds the bound is answered empty
// rather than as half a JSON document.
func factoryToolTranscriptTail(stack contract.StackSnapshot, turns int) *contract.StackSnapshot {
	tail := contract.StackSnapshot{SessionID: stack.SessionID, SubagentID: stack.SubagentID, Rev: stack.Rev}
	roots := stack.Roots
	if turns > 0 && len(roots) > turns {
		roots = roots[len(roots)-turns:]
	}
	tail.Roots = append([]string{}, roots...)
	tail.Nodes = factoryToolTranscriptReach(stack, tail.Roots)
	return factoryToolTranscriptBound(&tail)
}

// factoryToolTranscriptReach answers the nodes reachable from the given roots,
// in the stack's own order.
//
// A stack may name each node's children or its parent, and both forms are
// followed: walking only children would keep a parents-form turn's root and
// discard every step that hangs from it, which is most of the answer.
func factoryToolTranscriptReach(stack contract.StackSnapshot, roots []string) []contract.WireNode {
	byID := make(map[string]contract.WireNode, len(stack.Nodes))
	for _, n := range stack.Nodes {
		byID[n.ID] = n
	}
	kept := make(map[string]bool, len(stack.Nodes))
	queue := make([]string, 0, len(roots))
	for _, root := range roots {
		kept[root] = true
		queue = append(queue, root)
	}
	for len(queue) > 0 {
		id := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		node, ok := byID[id]
		if !ok {
			continue
		}
		for _, child := range node.Children {
			if kept[child] {
				continue
			}
			kept[child] = true
			queue = append(queue, child)
		}
	}
	for _, n := range stack.Nodes {
		if kept[n.ID] || n.Parent == "" {
			continue
		}
		// A parents-form node names no chain of children, so it is found by
		// walking its parent chain up to a node this answer keeps.
		for parent, hops := n.Parent, 0; parent != "" && hops <= len(stack.Nodes); hops++ {
			if kept[parent] {
				kept[n.ID] = true
				break
			}
			next, ok := byID[parent]
			if !ok {
				break
			}
			parent = next.Parent
		}
	}
	out := make([]contract.WireNode, 0, len(kept))
	for _, n := range stack.Nodes {
		if kept[n.ID] {
			out = append(out, n)
		}
	}
	return out
}

// factoryToolTranscriptSteps splits a turn into the subtrees that hang from its
// root, oldest first, in the stack's own order.
//
// A step is a subtree and not a row: a step dropped on its own would leave its
// children naming a parent the answer no longer carries, so the bound drops a
// step together with everything that hangs from it.
func factoryToolTranscriptSteps(stack contract.StackSnapshot, root string) [][]contract.WireNode {
	byID := make(map[string]contract.WireNode, len(stack.Nodes))
	for _, n := range stack.Nodes {
		byID[n.ID] = n
	}
	var kids []string
	if node, ok := byID[root]; ok && len(node.Children) > 0 {
		kids = node.Children
	} else {
		for _, n := range stack.Nodes {
			if n.Parent == root {
				kids = append(kids, n.ID)
			}
		}
	}
	out := make([][]contract.WireNode, 0, len(kids))
	for _, kid := range kids {
		out = append(out, factoryToolTranscriptReach(stack, []string{kid}))
	}
	return out
}

// factoryToolTranscriptKeep answers the nodes a tail holds when it keeps the
// given turns and has cut the first cut of the last turn's steps. A kept turn's
// root always stays: a root that no node answers is a row a caller cannot
// place, so the root is only given up with its whole turn.
func factoryToolTranscriptKeep(stack contract.StackSnapshot, turns []string, steps [][]contract.WireNode, cut int) []contract.WireNode {
	dropped := make(map[string]bool, len(stack.Nodes))
	for n := 0; n < cut && n < len(steps); n++ {
		for _, node := range steps[n] {
			dropped[node.ID] = true
		}
	}
	out := make([]contract.WireNode, 0, len(stack.Nodes))
	for _, node := range factoryToolTranscriptReach(stack, turns) {
		if !dropped[node.ID] {
			out = append(out, node)
		}
	}
	return out
}

// factoryToolTranscriptBound drops the oldest of what a tail holds until it
// fits the byte bound, which is what "cut to the bound from the end" means: a
// client that keeps only the tail always keeps the newest end of it.
//
// The oldest turn goes whole — its root and every node that hangs from it.
// When one turn is left, its oldest steps go one at a time, each with the nodes
// that hang from it, and its root stays until the turn itself is given up. So a
// root is never left without its node and a step is never left without its
// parent: either would be a row the caller cannot place. When there is nothing
// left to give up, the tail is answered empty, because half a node is not a row
// a caller could read.
func factoryToolTranscriptBound(tail *contract.StackSnapshot) *contract.StackSnapshot {
	turns := append([]string{}, tail.Roots...)
	var steps [][]contract.WireNode
	cut := 0
	for {
		raw, err := json.Marshal(tail)
		if err != nil || len(raw) <= factoryToolTranscriptBytes {
			return tail
		}
		switch {
		case len(turns) > 1:
			turns = turns[1:]
			steps, cut = nil, 0
		case len(turns) == 1:
			if steps == nil {
				steps = factoryToolTranscriptSteps(*tail, turns[0])
			}
			if cut >= len(steps) {
				return factoryToolTranscriptEmpty(*tail)
			}
			cut++
		default:
			return factoryToolTranscriptEmpty(*tail)
		}
		tail.Roots = append([]string{}, turns...)
		tail.Nodes = factoryToolTranscriptKeep(*tail, turns, steps, cut)
	}
}

// factoryToolTranscriptEmpty is the tail with nothing left in it: the session
// it came from, and no rows.
func factoryToolTranscriptEmpty(stack contract.StackSnapshot) *contract.StackSnapshot {
	return &contract.StackSnapshot{SessionID: stack.SessionID, SubagentID: stack.SubagentID, Rev: stack.Rev, Roots: []string{}}
}

// factoryToolTimeline answers one item's spans and totals over a window
// (factory-manager design D3, decision 6).
//
// It answers what the timeline route answers, derived by the same function at
// the same instant, so a conversation and the Floor cannot disagree about where
// an item's time went. The window is held to three days back, as the route
// holds it: a span that long is a chart nobody asked for.
func (s *Server) factoryToolTimeline(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolTimelineArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.authorizeToolRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	item, err := s.factoryToolRead(c.ID, a.ProjectID, root, a.ItemID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	until := s.factoryToolTimelineNow()
	since, err := factoryTimelineSince(a.Since, until)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "since must be an RFC 3339 time"})
		return
	}
	writeFactoryToolResult(w, id, factoryTimeline(item, since, until))
}

// factoryToolTimelineNow is the instant a timeline is derived at: the
// controller's clock whenever this bridge derives statuses, because the route
// derives at that same instant and the two answers must match. A bridge with no
// status reader reads the wall clock, which is all it has.
func (s *Server) factoryToolTimelineNow() time.Time {
	if api, ok := s.factory.(*factoryAPI); ok {
		return api.statusNow()
	}
	return time.Now().UTC()
}

// factoryToolCreateDraft proposes a draft. The order is the approved one:
// decode strictly, prepare outside the policy lock (resolution, normalisation
// and preflight may do external work), then authorize and append under it.
func (s *Server) factoryToolCreateDraft(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolCreateArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	if strings.TrimSpace(a.RequestID) == "" {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	}
	req, err := s.factoryToolProposal(a.ProjectID, a.RequestID, a.Title, a.Plan, a.Spec, a.Priority, a.PlanSource, a.SpecSource, a.Config, a.Needs, a.NotAlongside, a.AcceptanceCriteria, a.PictureUploads)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	// A create that names a submission joins it as its last member. On a create
	// the id is part of the request, so it is part of the replay identity: the
	// draft a create makes is the one that call described (decision 4).
	req.SubmissionID = strings.TrimSpace(a.SubmissionID)
	req.Brief = a.Brief
	if err := s.factoryToolCheckEdges(FactoryItem{RepoID: req.Config.RepoID}, req.Needs, req.NotAlongside); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	// A dry run stops here: the capability, the configuration's resolution,
	// normalisation and preflight, the edges just checked, the backlog entry
	// and the answer — and nothing is written, so the request id can be sent
	// again for real (spec 2 D3).
	if a.DryRun {
		s.factoryToolDryRunDraft(w, id, c, a.ProjectID, factoryCapabilityCreateDraft, req, a.RequestID, a.BacklogEntryID, "", 0)
		return
	}
	// A create that starts a backlog entry checks the entry before the draft is
	// made, so a started, deleted or missing entry refuses the request and
	// leaves nothing behind. The start is not a backlog capability: the plan's
	// rule is that a client which may create a draft may start an entry, and
	// the entry is only reachable through the draft's own project.
	var (
		start BacklogEntry
		store *BacklogStore
	)
	if entryID := strings.TrimSpace(a.BacklogEntryID); entryID != "" {
		if s.fleet == nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
			return
		}
		store = s.fleet.backlogStore()
		if store == nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
			return
		}
		if start, err = s.factoryToolStartBacklog(store, req.Config.ProjectRoot, entryID); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		// The item carries the entry it came from, exactly as a conversion
		// does, so the link survives the request that made it.
		req.BacklogEntryID = start.ID
	}
	// A request that already committed needs no preparation: the store replays
	// it by what it sent, so a branch deleted or a forge unreachable since the
	// first call cannot turn a retry into a refusal (spec 4 D3). A request id
	// spent on different contents still reaches the store, which refuses it as
	// the conflict it is.
	resolved := req
	if _, spent := s.factoryToolSpentItem(c, a.ProjectID, a.RequestID); !spent {
		resolved, err = s.factory.PrepareDraft(req)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
	}
	item, err := s.withAuthorizedToolMutation(c, a.ProjectID, req.Config.RepoID, factoryCapabilityCreateDraft, a.RequestID, "",
		func(p factoryPrincipal) (FactoryItem, error) {
			p.RequestID = a.RequestID
			created, err := s.factory.CreateDraftAuthorized(req, resolved, p)
			if err != nil {
				return FactoryItem{}, err
			}
			if start.ID == "" {
				return created, nil
			}
			// The start rides the same admission as the draft, so a client
			// that may create the draft may mark the entry started with it —
			// and a start that cannot be recorded reports the failure rather
			// than a draft the entry does not name. A retry replays both: the
			// create by its request id and the start by the one derived here.
			if _, err := store.Start(start.ID, backlogItemStartRequestID(a.RequestID), start.Version, BacklogStart{ItemID: created.ID}); err != nil {
				return FactoryItem{}, err
			}
			return created, nil
		})
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	// A draft the primary conversation created is one of the things the bridge
	// records Marshal did on its own (D11): the journal accepted it, so it is the
	// record, once per request id. A thread's own draft is added to its record
	// for display.
	s.recordMarshalDraftAction(c, a.RequestID, item)
	s.noteThreadDraft(c, item)
	result := factoryToolStored(a.ProjectID, s.factoryToolLink(item.ID), item)
	result.PlanCheck = s.factoryToolPlanCheck(item)
	writeFactoryToolResult(w, id, result)
}

// factorySubmissionIsInline reports whether a submission carries its own text:
// no plan names a source and the call names no submission-level spec source. A
// call that names any source is a sourced call, and the built-in inline guard
// does not apply to it — its text is read from a ref, which is the flow the
// guard exists to point at.
func factorySubmissionIsInline(a factoryToolSubmitArgs) bool {
	if a.SpecSource != nil {
		return false
	}
	for _, plan := range a.Plans {
		if plan.PlanSource != nil || plan.SpecSource != nil {
			return false
		}
	}
	return true
}

// factorySubmissionInlineBytes is how much plan and spec text a submission
// carries as arguments, in bytes. It is measured on what the call sent, not on
// what a source would read: the guard is about text the caller wrote.
func factorySubmissionInlineBytes(a factoryToolSubmitArgs) int {
	total := len(a.Spec)
	for _, plan := range a.Plans {
		total += len(plan.Plan) + len(plan.Spec)
	}
	return total
}

// factoryToolSubmitPlans writes one feature's plans as drafts in a single call.
// The order is a create's, carried out for the whole set: decode and normalise
// each plan outside the policy lock, refuse the call whole unless its shape is
// one the store can write, authorize createDraft on every repository it names
// and — when the call asks to approve — the approval authority those plans will
// be approved under, and only then hand the submission to the store, which
// appends every draft or none of them. An approval asked for is applied after
// all the drafts are written, in the call's order.
func (s *Server) factoryToolSubmitPlans(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolSubmitArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.ProjectID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "projectId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	}
	// The count the caller states is checked first, before the shape check and
	// before any plan is resolved: a submission whose plan list is not the one
	// the caller meant is refused before anything else happens, and nothing is
	// written (spec 2 D5).
	if a.ExpectedPlans != nil && *a.ExpectedPlans != len(a.Plans) {
		writeFactoryToolFailure(w, id, factoryFailureOf(factoryInputRefusal("plans",
			fmt.Sprintf("the submission names %d plans and expected %d", len(a.Plans), *a.ExpectedPlans))))
		return
	}
	// The submission's own tier is validated before any plan is resolved, so
	// an unknown value is refused on the field the caller has to change:
	// "priority" at the top level, and "plans[N].priority" for a plan's own
	// (queue priority design D5).
	if _, _, err := factoryNormalizePriority(a.Priority); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(factoryInputRefusal("priority", err.Error())))
		return
	}
	// A built-in session submits by reference, and a call that carries its plans
	// inline instead is refused once the text is too large to be the text it
	// meant to send (design D7). The check is an input check, so it comes before
	// any source is read and before anything is written, and it applies to this
	// bridge's own sessions only: an external client may have no checkout to
	// commit from.
	if s.toolPrincipal(c).Builtin && factorySubmissionIsInline(a) &&
		factorySubmissionInlineBytes(a) > factoryBuiltinInlineLimit {
		writeFactoryToolFailure(w, id, factoryFailureOf(factoryInputRefusal("plans",
			"submit plans by reference (planSource/specSource) from a pushed branch; inline text this large is refused for built-in sessions")))
		return
	}
	authority := ""
	if a.Approve != nil {
		// The authority the call asks for is the one factory_approve_and_queue
		// takes, and a value this bridge does not know is a rejected request
		// rather than a silent downgrade to whatever is stored.
		authority = strings.TrimSpace(a.Approve.Authority)
		if authority != factoryAuthorityUserDirected && authority != factoryAuthorityStanding {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "authority must be user_directed or standing"})
			return
		}
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	// A dry run answers every plan and writes nothing: the shape first, answered
	// alone, then each plan's own refusal (spec 2 D3, D4).
	if a.DryRun {
		s.factoryToolDryRunSubmit(w, id, c, a, root, authority)
		return
	}
	plans := make([]factorySubmissionPlan, 0, len(a.Plans))
	// starts holds the backlog entry each plan starts, so the entries are
	// checked before anything is written and started with the items the store
	// answers.
	starts := make([]BacklogEntry, len(a.Plans))
	// The work answers, per plan, whether that plan's request already committed:
	// a repeat of the call is replayed by what each plan sent, so its sources are
	// not read again (spec 4 D3). A plan's journal identity is the scoped call id
	// and the plan's key, exactly as the store derives it — and a call that grows
	// an existing submission keys its plans under that submission too, so the
	// question is asked of the identity the store will use (decision 2).
	scopedCall := s.factoryToolJournalRequest(c, a.ProjectID, a.RequestID)
	if submissionID := strings.TrimSpace(a.SubmissionID); submissionID != "" {
		scopedCall = factorySubmissionAppendRequest(submissionID, scopedCall)
	}
	work := &factoryToolSubmissionWork{root: root, spent: func(key string) bool {
		return s.factoryToolSpentJournal(factorySubmissionPlanRequest(scopedCall, key))
	}}
	for at, plan := range a.Plans {
		prepared, err := s.factoryToolSubmissionPlan(work, a, at, plan, s.factorySubmissionPrepare)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryToolSubmitRefusal(strings.TrimSpace(plan.Key), err))
			return
		}
		// One plan's whole read-only half is factoryToolSubmissionPlan, shared
		// with a dry run: the sources it names are read there, outside the
		// policy lock, exactly as a create's are.
		plans = append(plans, prepared.Plan)
		starts[at] = prepared.Start
	}
	sub := factorySubmission{RequestID: a.RequestID, Title: a.Title, Plans: plans}
	// A call that names a submission grows it instead of starting one: its plans
	// follow that submission's last member, and it keeps the submission's own id
	// and title (spec 4 D5).
	planCall := a.RequestID
	if submissionID := strings.TrimSpace(a.SubmissionID); submissionID != "" {
		sub.ID, sub.Append = submissionID, true
		// The identities derived from this call's own request id are namespaced by
		// the submission too, so one request id used against two submissions is
		// two calls here as it is in the journal.
		planCall = factorySubmissionAppendRequest(submissionID, planCall)
	}
	// The shape is checked before any store is touched, so a call that names a
	// key twice, needs a plan that has not run yet, or names no plan at all is
	// refused whole and writes nothing.
	if err := factoryCheckSubmissionShape(sub); err != nil {
		writeFactoryToolFailure(w, id, factoryToolSubmitShapeFailure(err))
		return
	}
	// createDraft is authorized on every repository the plans name, before the
	// first append, so one plan this client may not create in refuses the call
	// instead of leaving the plans before it written.
	principal, err := s.factoryToolSubmissionPrincipal(c, a.ProjectID, plans)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	// An approval the call asks for is admitted before the first append: the
	// client's stored authority has to be the one the call claims, in every
	// repository the plans name, so a call that may not approve is refused
	// whole instead of answered with drafts its caller would read as approved.
	if authority != "" {
		if err := s.factoryToolSubmissionApproval(c, a.ProjectID, plans, authority); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
	}
	// An approval the call asks for needs every plan's resolved CI
	// configuration settled before anything is written (factory manager
	// design D2): a call whose approval would be refused is refused whole,
	// so nothing is appended and nothing is approved.
	if authority != "" {
		for at := range plans {
			conf := plans[at].Resolved.Config
			if !factoryChecksSettled(conf) {
				writeFactoryToolFailure(w, id, factoryToolSubmitRefusal(plans[at].Key, factoryChecksRefusal()))
				return
			}
			if err := factoryUnreportableRefusalFor(conf.ExpectedChecks, s.factoryServerForgeKinds(conf.RepoID)); err != nil {
				writeFactoryToolFailure(w, id, factoryToolSubmitRefusal(plans[at].Key, err))
				return
			}
		}
	}
	submitter, ok := s.factory.(factorySubmitter)
	if !ok {
		writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
		return
	}
	items, err := submitter.SubmitAuthorized(sub, principal)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	for at, entry := range starts {
		if entry.ID == "" {
			continue
		}
		// A start rides the submission the plan was written in, so a repeat of
		// the call replays it by the same derived request identity.
		request := backlogItemStartRequestID(factorySubmissionPlanRequest(planCall, plans[at].Key))
		if _, err := work.store.Start(entry.ID, request, entry.Version, BacklogStart{ItemID: items[at].ID}); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
	}
	result := factoryToolSubmitResult{ProjectID: a.ProjectID, Plans: make([]factoryToolSubmittedPlan, 0, len(items))}
	// An approval the call asked for is applied here, in the order the list
	// gives: each plan is still a draft until its own approval commits, so the
	// items are queued in list order and take their ranks in that order. An
	// item a repeat finds already approved is skipped, and the first refusal
	// stops the run — the drafts before it stay approved and the rest stay
	// drafts, which is what a repeat of the call continues from.
	stopped := false
	for at, item := range items {
		// The item as the journal holds it now: a repeat of this call, or a
		// draft edited between two attempts, is approved at the version it has
		// reached, and an item that is no longer a draft — approved by an
		// earlier attempt — is skipped rather than approved twice.
		if current, err := s.factory.Get(item.ID); err == nil {
			item = current
		}
		state := item.State
		if state != "draft" {
			// The answer speaks of a plan as a draft or approved; anything past
			// the draft is an item that was approved, here or by an earlier
			// attempt of this same call.
			state = "approved"
		}
		plan := factoryToolSubmittedPlan{
			Key: plans[at].Key, ItemID: item.ID, Version: item.Version, State: state,
			Link:                 s.factoryToolLink(item.ID),
			FactoryContentDigest: factoryDigestOf(item.Draft.Plan, item.Draft.Spec),
		}
		if authority != "" && !stopped && item.State == "draft" {
			request := factorySubmissionPlanRequest(planCall, plans[at].Key) + ":approve"
			saved, err := s.factoryToolSubmissionApprove(r, c, a.ProjectID, item, request, authority)
			if err != nil {
				// The refusal is reported on the plan it stopped at, and nothing
				// is written for it: the failure's own text names no item.
				stopped = true
				plan.Refused = factoryFailureOf(err).Message
			} else {
				plan.Version, plan.State = saved.Version, "approved"
			}
		}
		result.Plans = append(result.Plans, plan)
		if result.SubmissionID == "" && item.Submission != nil {
			result.SubmissionID = item.Submission.ID
		}
	}
	writeFactoryToolResult(w, id, result)
}

// factoryToolSubmissionApproval refuses a submission's approval before anything
// is written. The authority the call claims has to be the stored one in every
// repository its plans name, exactly as factory_approve_and_queue requires for
// one item; a built-in session may only approve a set under a standing
// authority, because a user-directed approval needs a receipt minted for one
// operation (decision 5).
func (s *Server) factoryToolSubmissionApproval(c MCPClient, projectID string, plans []factorySubmissionPlan, authority string) error {
	if binding, builtin := s.marshalBindingFor(c.ID); builtin {
		binding, ok := s.marshalBindingIn(binding, projectID)
		if !ok {
			// A session is scoped by the project its binding names, or by a
			// project a coordinator task's scope covers; an argument may not
			// move it anywhere else.
			return errFactoryDenied
		}
		if authority != factoryAuthorityStanding {
			return errFactoryToolAuthority
		}
		status, err := s.factoryAuth.marshalStatus(binding)
		if err != nil {
			return err
		}
		if !marshalAccessAllows(status.Access, factoryCapabilityApproveAndQueue) {
			return errFactoryDenied
		}
		if status.Access.ApprovalAuthority == nil || *status.Access.ApprovalAuthority != authority {
			return errFactoryToolAuthority
		}
		return nil
	}
	seen := make(map[string]bool, len(plans))
	for _, plan := range plans {
		repoID := plan.Create.Config.RepoID
		if seen[repoID] {
			continue
		}
		seen[repoID] = true
		stored, err := s.factoryAuth.MutationAuthority(c.ID, projectID, repoID, factoryCapabilityApproveAndQueue)
		if err != nil {
			return err
		}
		if stored != authority {
			// The call's assertion is matched against what is stored, exactly
			// as an approval's is: a mismatch is a denial, not a downgrade.
			return errFactoryToolAuthority
		}
	}
	return nil
}

// factoryToolSubmissionApprove approves one plan of a submission, through the
// admission factory_approve_and_queue takes: the stored authority is read under
// the policy lock and the approval is journalled under it, so the assertion the
// call made is checked again at the append that acts on it.
func (s *Server) factoryToolSubmissionApprove(r *http.Request, c MCPClient, projectID string, item FactoryItem, requestID, authority string) (FactoryItem, error) {
	// The inputs the draft records are checked here, as factory_approve_and_queue
	// and the command route check them: a submit that approves is one more place
	// a draft can be approved, and a repeat of the call — whose plan-create is
	// spent, so its sources were not read again — would otherwise approve a
	// commit the mirror can no longer supply (design D5). The check runs before
	// the policy lock, so its refusal reaches the caller with the reason rather
	// than from inside an append.
	if checker, ok := s.factory.(factoryApprovalInputChecker); ok {
		if err := checker.CheckApprovalInputs(r.Context(), item); err != nil {
			return FactoryItem{}, err
		}
	}
	cmd := FactoryCommand{RequestID: requestID, Kind: "approve", ExpectedVersion: item.Version}
	if binding, builtin := s.marshalBindingFor(c.ID); builtin {
		binding, ok := s.marshalBindingIn(binding, projectID)
		if !ok {
			return FactoryItem{}, errFactoryDenied
		}
		return s.factoryAuth.WithAuthorizedMarshalUserDirection(binding, item.RepoID,
			factoryCapabilityApproveAndQueue, marshalUserDirectionReceiptID(r),
			marshalUserDirectionTarget(item.ID, item.Version, ""), requestID,
			factoryActSummary("approve", []FactoryItem{item}, factorySummaryArgs{}),
			func(p factoryPrincipal) (FactoryItem, error) {
				p.RequestID = requestID
				return s.factory.CommandAuthorized(r.Context(), item.ID, cmd, p)
			})
	}
	return s.factoryAuth.WithAuthorizedMutationAuthority(c.ID, projectID, item.RepoID, factoryCapabilityApproveAndQueue,
		func(stored string) (FactoryItem, error) {
			if stored != authority {
				return FactoryItem{}, errFactoryToolAuthority
			}
			return s.factory.CommandAuthorized(r.Context(), item.ID, cmd,
				factoryToolPrincipal(c.ID, projectID, factoryCapabilityApproveAndQueue, requestID, stored))
		})
}

// factoryToolSubmissionWork is one call's shared read-only state while its plans
// are prepared: the project the plans belong to, the backlog store their
// entries come from (opened once, by the first plan that names one), and the
// question a plan asks before its sources are read.
type factoryToolSubmissionWork struct {
	root  string
	store *BacklogStore
	// spent answers whether one plan's request already committed, so a repeat
	// of the call is replayed by what each plan sent instead of reading its
	// sources again (spec 4 D3). It is asked by key, because the journal's plan
	// identity is the scoped call id and the key. A dry run leaves it nil: a dry
	// run answers what a call would store, so it reads what the call would read.
	spent func(key string) bool
}

// factoryToolSubmissionPrepared is one plan as the shared read-only half leaves
// it: the plan the store would write, the layer each configuration field came
// from, and the backlog entry it starts, if any.
type factoryToolSubmissionPrepared struct {
	Plan    factorySubmissionPlan
	Sources map[string]string
	Start   BacklogEntry
}

// factorySubmissionPrepare is the real call's prepare: the service's own
// PrepareDraft, which drops the source map only a dry run needs. A dry run
// passes PrepareDraftWithSources instead, so both paths resolve through one
// function.
func (s *Server) factorySubmissionPrepare(req FactoryCreate) (FactoryCreate, map[string]string, error) {
	resolved, err := s.factory.PrepareDraft(req)
	return resolved, nil, err
}

// factoryToolSubmissionPlan prepares one plan of a submission: the configuration
// the plan and the call's defaults state, the edges it names that refer to items
// the journal already holds, the backlog entry it starts, and the resolved
// candidate.
//
// It is the whole read-only half of one plan, shared by the real call and a dry
// run so the two check the same things in the same order; only the answer
// differs. A refusal is field-prefixed for the plan it belongs to — plans[at],
// or defaults.<field> when the call's defaults supplied the value — because one
// call carries many plans and the caller has to know which one to change.
func (s *Server) factoryToolSubmissionPlan(work *factoryToolSubmissionWork, a factoryToolSubmitArgs, at int, plan factoryToolSubmitPlanArgs, prepare func(FactoryCreate) (FactoryCreate, map[string]string, error)) (factoryToolSubmissionPrepared, error) {
	key := strings.TrimSpace(plan.Key)
	config, err := factoryToolSubmissionConfig(a.Defaults, plan.Config)
	if err != nil {
		return factoryToolSubmissionPrepared{}, factorySubmissionRefusalField(err, at, plan.Config, a.Defaults)
	}
	// A plan that states neither a spec nor a source for one inherits the
	// submission's own (spec 4 D4). The inheritance happens here, before
	// resolution, so the reader a source goes through runs once for every plan
	// that inherits it — and every draft still stores the text it ended up
	// with, so a draft read alone is complete. The repeated reads are cheap:
	// the mirror holds the commit after the first.
	planSpec, planSpecSource := plan.Spec, plan.SpecSource
	if strings.TrimSpace(planSpec) == "" && planSpecSource == nil {
		planSpec, planSpecSource = a.Spec, a.SpecSource
	}
	// A plan that states no priority inherits the submission's own, exactly as
	// it inherits a spec it states neither of (queue priority design D5). The
	// inheritance happens here, before resolution, so a plan that overrides its
	// submission keeps that tier.
	planPriority := strings.TrimSpace(plan.Priority)
	if planPriority == "" {
		planPriority = strings.TrimSpace(a.Priority)
	}
	// The plan's request identity is the call's and its key, so a repeat of the
	// call names the drafts the first attempt wrote (plan 6, finding 2).
	req, err := s.factoryToolProposal(a.ProjectID, factorySubmissionPlanRequest(a.RequestID, key),
		plan.Title, plan.Plan, planSpec, planPriority, plan.PlanSource, planSpecSource, config, plan.Needs, plan.NotAlongside, plan.AcceptanceCriteria, plan.PictureUploads)
	if err != nil {
		return factoryToolSubmissionPrepared{}, factorySubmissionRefusalField(err, at, plan.Config, a.Defaults)
	}
	req.Brief = plan.Brief
	// The edges that name items this journal already holds are answered here,
	// so a plan naming an item it cannot see is invalid input rather than the
	// store's conflict. A "key:" edge names a plan of the submission and is the
	// shape check's and the store's to answer.
	if err := s.factoryToolCheckEdges(FactoryItem{RepoID: req.Config.RepoID},
		factorySubmissionItemEdges(plan.Needs), factorySubmissionItemEdges(plan.NotAlongside)); err != nil {
		return factoryToolSubmissionPrepared{}, err
	}
	var start BacklogEntry
	if entryID := strings.TrimSpace(plan.BacklogEntryID); entryID != "" {
		if work.store == nil {
			if s.fleet == nil {
				return factoryToolSubmissionPrepared{}, ErrFactoryUnavailable
			}
			if work.store = s.fleet.backlogStore(); work.store == nil {
				return factoryToolSubmissionPrepared{}, ErrFactoryUnavailable
			}
		}
		// The entry is checked before the draft is made, exactly as a create's
		// is: a started, deleted or missing entry refuses the whole call and
		// leaves nothing behind.
		entry, err := s.factoryToolStartBacklog(work.store, work.root, entryID)
		if err != nil {
			return factoryToolSubmissionPrepared{}, err
		}
		req.BacklogEntryID = entry.ID
		start = entry
	}
	// A plan whose request already committed needs no preparation: the store
	// replays it by what it sent, so a branch deleted or a file removed since the
	// first attempt cannot turn a repeat into a refusal (spec 4 D3). A request id
	// spent on different contents still reaches the store, which refuses it as
	// the conflict it is.
	resolved, sources := req, map[string]string(nil)
	if work.spent == nil || !work.spent(key) {
		resolved, sources, err = prepare(req)
		if err != nil {
			return factoryToolSubmissionPrepared{}, factorySubmissionRefusalField(err, at, plan.Config, a.Defaults)
		}
	}
	return factoryToolSubmissionPrepared{
		Plan: factorySubmissionPlan{
			Key: key, Create: req, Resolved: resolved,
			Needs: plan.Needs, NotAlongside: plan.NotAlongside,
		},
		Sources: sources,
		Start:   start,
	}, nil
}

// factorySubmissionShapeOf is the submission the shape check reads: the call's
// own content, before any plan is resolved, so a dry run answers a shape refusal
// alone rather than after resolution it cannot use (spec 2 D3).
func factorySubmissionShapeOf(a factoryToolSubmitArgs) factorySubmission {
	sub := factorySubmission{RequestID: a.RequestID, Title: a.Title, Plans: make([]factorySubmissionPlan, len(a.Plans))}
	for at, plan := range a.Plans {
		sub.Plans[at] = factorySubmissionPlan{
			Key:          strings.TrimSpace(plan.Key),
			Create:       FactoryCreate{BacklogEntryID: plan.BacklogEntryID},
			Needs:        plan.Needs,
			NotAlongside: plan.NotAlongside,
		}
	}
	return sub
}

// factoryDryRunItemOfArgs answers one plan a dry run could not resolve: what the
// call sent — its title, its digests and its edges — and why it was refused.
// The configuration and the sources are left blank, because resolution did not
// complete: a guessed layer would be worse than none.
func factoryDryRunItemOfArgs(key string, plan factoryToolSubmitPlanArgs) FactoryDryRunItem {
	return FactoryDryRunItem{
		Key: key, Title: plan.Title,
		Digest:       factoryDigestOf(plan.Plan, plan.Spec),
		Sources:      map[string]string{},
		Needs:        plan.Needs,
		NotAlongside: plan.NotAlongside,
	}
}

// factoryToolDryRunSubmit answers what a submission would store, without storing
// anything.
//
// The shape is checked first and answered alone: a plan list the shape check
// cannot read has no per-plan answers to give. Each plan is then resolved
// independently, so a refusal is recorded on the plan it belongs to and one dry
// run lists everything to fix. The capabilities the real call needs are checked
// last, on the plans that resolved: a denial is the whole call's answer and
// names no plan, exactly as it does on the real path.
func (s *Server) factoryToolDryRunSubmit(w http.ResponseWriter, id json.RawMessage, c MCPClient, a factoryToolSubmitArgs, root, authority string) {
	if err := factoryCheckSubmissionShape(factorySubmissionShapeOf(a)); err != nil {
		writeFactoryToolFailure(w, id, factoryToolSubmitShapeFailure(err))
		return
	}
	// The submission's own tier is refused after the shape check and before
	// any plan is resolved, exactly as the real path refuses it: an unknown
	// value is a refused argument naming the field, not a plan refusal.
	if _, _, err := factoryNormalizePriority(a.Priority); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(factoryInputRefusal("priority", err.Error())))
		return
	}
	dry, ok := s.factory.(factoryDryRunAPI)
	if !ok {
		writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
		return
	}
	work := &factoryToolSubmissionWork{root: root}
	result := FactoryDryRunResult{Items: make([]FactoryDryRunItem, 0, len(a.Plans))}
	resolved := make([]factorySubmissionPlan, 0, len(a.Plans))
	for at, plan := range a.Plans {
		prepared, err := s.factoryToolSubmissionPlan(work, a, at, plan, dry.PrepareDraftWithSources)
		if err != nil {
			item := factoryDryRunItemOfArgs(strings.TrimSpace(plan.Key), plan)
			item.Refusal = factoryRefusalViewOf(err)
			result.Items = append(result.Items, item)
			continue
		}
		// A dry run that asks to approve answers the same refusal the real
		// call gives on the plan whose resolved configuration leaves the
		// approval unsettled, without resolving anything further for it.
		kinds := s.factoryServerForgeKinds(prepared.Plan.Resolved.Config.RepoID)
		if authority != "" && !factoryChecksSettled(prepared.Plan.Resolved.Config) {
			item := factoryDryRunItem(prepared.Plan.Key, prepared.Plan.Resolved, prepared.Sources, kinds)
			item.Refusal = factoryRefusalViewOf(factoryChecksRefusal())
			result.Items = append(result.Items, item)
			continue
		}
		if authority != "" {
			if err := factoryUnreportableRefusalFor(prepared.Plan.Resolved.Config.ExpectedChecks, kinds); err != nil {
				item := factoryDryRunItem(prepared.Plan.Key, prepared.Plan.Resolved, prepared.Sources, kinds)
				item.Refusal = factoryRefusalViewOf(err)
				result.Items = append(result.Items, item)
				continue
			}
		}
		resolved = append(resolved, prepared.Plan)
		// The plan's edges are answered as sent: a "key:" edge names a plan of
		// this submission, and nothing has been written that could give it an
		// id (spec 2 D4).
		item := factoryDryRunItem(prepared.Plan.Key, prepared.Plan.Resolved, prepared.Sources, kinds)
		if len(prepared.Plan.Resolved.AcceptanceCriteria) > 0 {
			evidence, evidenceErr := dry.DryRunAcceptanceCriteria(prepared.Plan.Resolved.Config.ProjectRoot, prepared.Plan.Resolved.AcceptanceCriteria)
			if evidenceErr != nil {
				refused := factoryDryRunItemOfArgs(strings.TrimSpace(plan.Key), plan)
				refused.Refusal = factoryRefusalViewOf(evidenceErr)
				result.Items = append(result.Items, refused)
				continue
			}
			item.AcceptanceCriteria = evidence
		}
		result.Items = append(result.Items, item)
	}
	if len(resolved) > 0 {
		if _, err := s.factoryToolSubmissionPrincipal(c, a.ProjectID, resolved); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
	}
	if authority != "" {
		if err := s.factoryToolSubmissionApproval(c, a.ProjectID, resolved, authority); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
	}
	writeFactoryToolResult(w, id, result)
}

// factoryToolSubmissionConfig answers one plan's configuration: the call's
// defaults with the plan's own config laid over them field by field. Both are
// decoded only as field maps here, so a field the plan does not name inherits
// the default and one it does name replaces it; the merged object is then
// decoded by factoryToolProposal's rules, which refuse an unknown field and a
// client-supplied project root exactly as a single create does.
func factoryToolSubmissionConfig(defaults, config json.RawMessage) (json.RawMessage, error) {
	fields := map[string]json.RawMessage{}
	for _, raw := range []json.RawMessage{defaults, config} {
		trimmed := bytes.TrimSpace(raw)
		if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
			continue
		}
		var own map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &own); err != nil {
			return nil, errFactoryToolInput
		}
		for name, value := range own {
			fields[name] = value
		}
	}
	if len(fields) == 0 {
		return nil, nil
	}
	merged, err := json.Marshal(fields)
	if err != nil {
		return nil, errFactoryToolInput
	}
	return merged, nil
}

// factorySubmissionItemEdges answers the edges of one plan that name items the
// journal already holds: a "key:" edge names a plan of the submission, and
// whether that plan exists and runs earlier is the shape check's question.
func factorySubmissionItemEdges(edges []string) []string {
	if len(edges) == 0 {
		return nil
	}
	out := make([]string, 0, len(edges))
	for _, edge := range edges {
		if _, isKey := factorySubmissionKeyTarget(edge); isKey {
			continue
		}
		out = append(out, edge)
	}
	return out
}

// factoryToolSubmitRefusal answers one plan's refusal. A rejection names the
// plan's key, because one call carries many plans and its caller has to know
// which one was refused; the error's own text is still not passed through. A
// denial — an authority the grant does not carry — names nothing at all, as
// every other tool's denial does.
func factoryToolSubmitRefusal(key string, err error) factoryToolFailure {
	failure := factoryFailureOf(err)
	if key != "" && (failure.Code == factoryCodeInvalidInput || failure.Code == factoryCodeUnsupported) {
		failure.Message = fmt.Sprintf("plan %q: %s", key, failure.Message)
	}
	return failure
}

// factorySubmissionRefusalField rewrites one plan's refusal so its field names
// the value where the call wrote it: a plan's own value is plans[<at>].<field>,
// and a configuration field the call's defaults supplied is defaults.<field>,
// because that is the layer the caller has to change.
//
// An error that names no field, or is not a refusal, is returned untouched.
func factorySubmissionRefusalField(err error, at int, planConfig, defaults json.RawMessage) error {
	refusal, ok := factoryRefusalOf(err)
	if !ok || refusal.Field == "" {
		return err
	}
	name, isConfig := strings.CutPrefix(refusal.Field, "config.")
	if isConfig && !factoryJSONNamesField(planConfig, name) && factoryJSONNamesField(defaults, name) {
		return factoryRefusalFielded(err, "defaults."+name)
	}
	return factoryRefusalIn(err, fmt.Sprintf("plans[%d]", at))
}

// factoryJSONNamesField reports whether the JSON object in raw states field. A
// submission's defaults and each plan's configuration are field maps, so the
// tool can tell which layer a value came from without decoding either into a
// configuration.
func factoryJSONNamesField(raw json.RawMessage, field string) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(trimmed, &fields) != nil {
		return false
	}
	_, ok := fields[field]
	return ok
}

// factoryToolSubmitShapeFailure answers a submission the shape check refused.
// Its text is composed by factoryCheckSubmissionShape from the call's own
// content — the plan keys and the edge names the client wrote — so it names the
// plan that refused while echoing nothing the journal holds, which is why this
// one rejection carries its reason instead of the fixed text.
func factoryToolSubmitShapeFailure(err error) factoryToolFailure {
	return factoryToolFailure{
		Code:    factoryCodeInvalidInput,
		Message: strings.TrimPrefix(err.Error(), ErrFactoryConflict.Error()+": "),
	}
}

// factoryToolSubmissionPrincipal authorizes createDraft on every distinct
// repository the submission's plans name and answers the principal the drafts
// are journalled under.
//
// The check runs before anything is written and reads the grant or the access
// as it stands; the store then writes the whole set under its own lock. A plan
// in a repository this principal may not create in refuses the call, and the
// answer names no plan and no repository.
func (s *Server) factoryToolSubmissionPrincipal(c MCPClient, projectID string, plans []factorySubmissionPlan) (factoryPrincipal, error) {
	binding, builtin := s.marshalBindingFor(c.ID)
	if builtin {
		var ok bool
		binding, ok = s.marshalBindingIn(binding, projectID)
		if !ok {
			// A session is scoped by the project its binding names, or by a
			// project a coordinator task's scope covers; an argument may not
			// move it anywhere else.
			return factoryPrincipal{}, errFactoryDenied
		}
	}
	seen := make(map[string]bool, len(plans))
	for _, plan := range plans {
		repoID := plan.Create.Config.RepoID
		if seen[repoID] {
			continue
		}
		seen[repoID] = true
		if builtin {
			if err := s.factoryAuth.AuthorizeMarshalCapability(binding, repoID, factoryCapabilityCreateDraft); err != nil {
				return factoryPrincipal{}, err
			}
			continue
		}
		if err := s.factoryAuth.AuthorizeCapability(c.ID, projectID, repoID, factoryCapabilityCreateDraft); err != nil {
			return factoryPrincipal{}, err
		}
	}
	if !builtin {
		return factoryToolPrincipal(c.ID, projectID, factoryCapabilityCreateDraft, "", ""), nil
	}
	status, err := s.factoryAuth.marshalStatus(binding)
	if err != nil {
		return factoryPrincipal{}, err
	}
	return binding.principal(factoryCapabilityCreateDraft, status.Access), nil
}

// factorySubmitter is the part of the factory service a submission needs: the
// durable, authorized append of a whole call. It is kept apart from FactoryAPI
// because the read and prepare surface is what every factory caller holds,
// while a submission is one operation with its own lock and its own identity.
type factorySubmitter interface {
	SubmitAuthorized(factorySubmission, factoryPrincipal) ([]FactoryItem, error)
}

// factoryDiscarder is the part of the factory service a multi-item discard
// needs: the durable, authorized end of a whole call. It is kept apart from
// FactoryAPI for the same reason factorySubmitter is — a discard is one
// operation with its own lock and its own request identity.
type factoryDiscarder interface {
	DiscardAuthorized(FactoryDiscardRequest, factoryPrincipal) ([]FactoryItem, error)
}

// factoryReplayer answers the item a journalled request already produced.
//
// A run control's command carries facts only the item could supply — the
// decision it answers, the worker it attests — so once the item has moved, a
// repeat of the same call cannot rebuild the identical bytes the journal
// replays by. The request id is the operation's identity, and this is how a
// repeat is answered from the record that identity already made instead of
// being refused by the admission that follows the move.
type factoryReplayer interface {
	ItemForRequest(requestID string) (FactoryItem, bool)
}

// factoryToolUpdateDraft replaces one unapproved draft's content.
func (s *Server) factoryToolUpdateDraft(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolUpdateArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.ItemID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "itemId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case a.ExpectedVersion == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "expectedVersion is required"})
		return
	}
	// An omitted priority keeps the draft's current tier: a replacement
	// restates the draft it writes, so the tier the caller did not name is the
	// one the item already carries, and "normal" explicitly resets a
	// prioritized draft back to normal (queue priority design D5, D7).
	priority := ""
	if a.Priority != nil {
		priority = *a.Priority
	} else {
		current, getErr := s.factory.Get(a.ItemID)
		if getErr != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(getErr))
			return
		}
		priority = current.Priority
	}
	req, err := s.factoryToolProposal(a.ProjectID, a.RequestID, a.Title, a.Plan, a.Spec, priority, a.PlanSource, a.SpecSource, a.Config, a.Needs, a.NotAlongside, a.AcceptanceCriteria, a.PictureUploads)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	req.RefreshSources = a.RefreshSources
	req.Brief = a.Brief
	// sent is the replacement as the client sent it, and it is the journal's
	// request identity: a repeat after a branch moved must be answered by what
	// it sent, so the identity is taken before a refresh or a read fills it.
	// An omitted priority is not part of what was sent, so the tier it kept
	// from the live item is kept out of the identity: a retry after that tier
	// moved is still the request the first call sent and replays by it, while
	// the resolved candidate carries the preserved tier (design D5, D7).
	sent := req
	if a.Priority == nil {
		sent.Priority = ""
	}
	// The item is resolved before its edges are answered, so an id this project
	// does not hold stays not_found rather than becoming a rejected edge set.
	if err := s.factoryToolOwned(a.ItemID, req.Config.ProjectRoot); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	// A request that already committed is answered by the item it made before
	// anything is prepared (spec 4 D3): a retry is replayed by what it sent, so
	// it must not re-read its sources — and a source that has since become
	// unreadable must not turn a retry into a refusal.
	_, spentOK := s.factoryToolSpentItem(c, a.ProjectID, a.RequestID)
	// A refresh re-reads the sources this draft records, at the refs they
	// recorded, before anything else reads the request: the text it produces is
	// what default resolution and normalisation then see, so the draft that is
	// written is the one this call described. A field the draft records no
	// source for stays the update's own (decision 5). A dry run reads for the
	// answer it is asked for; a spent request has nothing left to read for.
	refreshed := []FactorySourceRefresh(nil)
	if req.RefreshSources && !spentOK {
		refresher, ok := s.factory.(factorySourceRefresher)
		if !ok {
			writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
			return
		}
		current, getErr := s.factory.Get(a.ItemID)
		if getErr != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(getErr))
			return
		}
		fresh, list, refreshErr := refresher.RefreshSources(context.Background(), current.Draft)
		if refreshErr != nil {
			writeFactoryToolFailure(w, id, factoryToolRuleFailure(refreshErr))
			return
		}
		if req, err = factoryMergeRefreshed(req, fresh); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		refreshed = list
	}
	if err := s.factoryToolCheckEdges(FactoryItem{ID: a.ItemID, RepoID: req.Config.RepoID}, req.Needs, req.NotAlongside); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	// A dry run stops here: the capability, the item's ownership, the edges
	// just checked, the backlog entry, the store's own state and version
	// checks, and the resolved answer — and nothing is written, so the request
	// id can be sent again for real (spec 2 D3).
	if a.DryRun {
		s.factoryToolDryRunDraft(w, id, c, a.ProjectID, factoryCapabilityEditDraft, req, a.RequestID, a.BacklogEntryID, a.ItemID, a.ExpectedVersion)
		return
	}
	// A replacement that starts a backlog entry checks the entry before the
	// draft moves, exactly as a create does: a started, deleted or missing
	// entry refuses the request and leaves the draft as it was. The start is
	// not a backlog capability — a client which may edit a draft may start an
	// entry — and it is the same checked request a create's is: the replacement
	// and the start carry one derived request identity, so a repeat replays
	// both. The entry's own start record is the link the reconciler follows; a
	// replacement moves a draft's content and leaves the item's identity alone.
	var (
		start BacklogEntry
		store *BacklogStore
	)
	if entryID := strings.TrimSpace(a.BacklogEntryID); entryID != "" {
		if s.fleet == nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
			return
		}
		store = s.fleet.backlogStore()
		if store == nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
			return
		}
		entry, err := s.factoryToolStartBacklog(store, req.Config.ProjectRoot, entryID)
		if err != nil {
			// A repeat of a replacement that already started this entry finds
			// it started by this very item: there is nothing left to start, and
			// the replacement replays on the identity the first call wrote. An
			// entry started by any other work still refuses.
			current, getErr := store.Get(entryID)
			if getErr != nil || current.ProjectRoot != req.Config.ProjectRoot ||
				current.Started == nil || current.Started.ItemID != a.ItemID {
				writeFactoryToolFailure(w, id, factoryFailureOf(err))
				return
			}
			entry = current
		}
		// The entry rides the replacement's identity whether it is started here
		// or already was, so a repeat hashes the candidate the first call did.
		req.BacklogEntryID = entry.ID
		if entry.State == backlogOpen {
			start = entry
		}
	}
	// A request that already committed needs no preparation: the store replays
	// it by what it sent, so a branch deleted or a forge unreachable since the
	// first call cannot turn a retry into a refusal (spec 4 D3). A request id
	// spent on different contents still reaches the store, which refuses it as
	// the conflict it is.
	resolved := req
	if !spentOK {
		resolved, err = s.factory.PrepareDraft(req)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
	}
	// The entry the replacement starts is resolved here, and it is part of the
	// request the journal replays: a repeat names the entry it started, so the
	// identity carries the same id the first call wrote.
	sent.BacklogEntryID = req.BacklogEntryID
	item, err := s.withAuthorizedToolMutation(c, a.ProjectID, req.Config.RepoID, factoryCapabilityEditDraft, a.RequestID, "",
		func(p factoryPrincipal) (FactoryItem, error) {
			// Only this project's items are reachable: the store refuses a
			// moved identity, and this refuses to look across projects at all.
			if err := s.factoryToolOwned(a.ItemID, req.Config.ProjectRoot); err != nil {
				return FactoryItem{}, err
			}
			p.RequestID = a.RequestID
			saved, err := s.factory.ReplaceDraftAuthorized(a.ItemID, sent, resolved, a.ExpectedVersion, a.SubmissionID, p)
			if err != nil {
				return FactoryItem{}, err
			}
			if start.ID == "" {
				return saved, nil
			}
			// The start rides the same admission as the replacement, so the
			// entry names this item the moment the draft it describes is the
			// stored one, and a repeat replays it by the same derived identity.
			if _, err := store.Start(start.ID, backlogItemStartRequestID(a.RequestID), start.Version, BacklogStart{ItemID: saved.ID}); err != nil {
				return FactoryItem{}, err
			}
			return saved, nil
		})
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	result := factoryToolStored(a.ProjectID, s.factoryToolLink(item.ID), item)
	result.Refreshed = refreshed
	result.PlanCheck = s.factoryToolPlanCheck(item)
	writeFactoryToolResult(w, id, result)
}

// factoryToolApproveAndQueue records provenance and queues the exact stored
// draft through the existing approve command.
func (s *Server) factoryToolApproveAndQueue(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolApproveArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	// One call approves one draft by itemId or a list by items. Naming both is
	// refused rather than guessed at, so a caller that means the list says so.
	switch {
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case strings.TrimSpace(a.ItemID) != "" && len(a.Items) > 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "name itemId or items, not both"})
		return
	case strings.TrimSpace(a.ItemID) == "" && len(a.Items) == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "itemId is required"})
		return
	case len(a.Items) == 0 && a.ExpectedVersion == 0:
		// The single-draft form names one version, and a missing one is a bad
		// request rather than a stale one: answering it as a version conflict
		// would describe a race that never happened.
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "expectedVersion is required"})
		return
	}
	authority := strings.TrimSpace(a.Authority)
	if authority != factoryAuthorityUserDirected && authority != factoryAuthorityStanding {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "authority must be user_directed or standing"})
		return
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	entries := a.entries()
	items := make([]FactoryItem, 0, len(entries))
	repos := make([]string, 0, len(entries))
	seenRepo := make(map[string]bool, len(entries))
	for at, entry := range entries {
		item, err := s.factoryToolActionable(entry.ItemID, root)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		// Every draft is checked before the first is written: a list that names
		// one item it cannot approve is refused whole, so a person's single
		// confirmation never half applies.
		//
		// The checks are about the draft as the caller read it. A version that
		// has moved is a repeat the journal replays or a stale request it
		// answers itself, so neither is turned into a state refusal here.
		if item.Version != entry.ExpectedVersion {
			items = append(items, item)
			if !seenRepo[item.RepoID] {
				seenRepo[item.RepoID] = true
				repos = append(repos, item.RepoID)
			}
			continue
		}
		if item.State != "draft" {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeConflict, Field: entries.field(at),
				Message: fmt.Sprintf("item %s is %s, and only a draft can be approved", item.ID, item.State)})
			return
		}
		if !factoryChecksSettled(item.Draft.Config) {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeUnsupported, Field: entries.field(at),
				Message: factoryChecksRefusalText})
			return
		}
		if err := factoryUnreportableRefusalFor(item.Draft.Config.ExpectedChecks, s.factoryServerForgeKinds(item.Draft.Config.RepoID)); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		// The inputs the draft read from the repository are checked here, with
		// the other checks a draft passes before it is approved. This loop runs
		// before the policy lock, so the refusal reaches the caller with its
		// reason while the draft is still fixable (design D5).
		if checker, ok := s.factory.(factoryApprovalInputChecker); ok {
			if err := checker.CheckApprovalInputs(r.Context(), item); err != nil {
				writeFactoryToolFailure(w, id, factoryFailureOf(err))
				return
			}
		}
		items = append(items, item)
		if !seenRepo[item.RepoID] {
			seenRepo[item.RepoID] = true
			repos = append(repos, item.RepoID)
		}
	}
	// One target over the whole list, so the confirmation a person gives covers
	// exactly this call (design D5).
	target := marshalUserDirectionListTarget(entries.ids(), entries.versions(), "approve")
	apply := func(p factoryPrincipal) ([]FactoryItem, error) {
		out := make([]FactoryItem, 0, len(items))
		for n, item := range items {
			// A call naming one draft keeps the request identity it has always
			// journalled; a call naming several gives each item its own,
			// derived from the call's, so one confirmation's operation is still
			// one replay per item.
			requestID := a.RequestID
			if len(a.Items) > 0 {
				requestID = factoryActRequestID(a.RequestID, item.ID)
			}
			cmd := FactoryCommand{RequestID: requestID, Kind: "approve", ExpectedVersion: entries[n].ExpectedVersion}
			saved, err := s.factory.CommandAuthorized(r.Context(), item.ID, cmd, p)
			if err != nil {
				return out, err
			}
			out = append(out, saved)
		}
		return out, nil
	}
	var saved []FactoryItem
	// A built-in session acts on a person's direction only when the store's own
	// effective authority says so and, for a user-directed one, a receipt this
	// bridge minted for exactly this operation is presented. The authority
	// argument above is a claim in both cases: it selects nothing and is never
	// the evidence.
	if principal, ok := mcpPrincipalFrom(r); ok && principal.Builtin {
		binding, bound := s.marshalBindingIn(principal.Binding, a.ProjectID)
		if !bound {
			// A session is scoped by the project its binding names, or by a
			// project a coordinator task's scope covers; an argument may not
			// move it anywhere else.
			writeFactoryToolFailure(w, id, factoryFailureOf(errFactoryDenied))
			return
		}
		saved, err = s.factoryAuth.WithAuthorizedMarshalUserDirectionList(binding, factoryCapabilityApproveAndQueue,
			marshalUserDirectionReceiptID(r), target, a.RequestID,
			factoryActSummary("approve", items, factorySummaryArgs{}), apply)
	} else {
		saved, err = s.factoryAuth.WithAuthorizedListMutation(c.ID, a.ProjectID, repos, factoryCapabilityApproveAndQueue,
			func(stored string) ([]FactoryItem, error) {
				// An approval is journalled under the authority that admitted
				// it, so the client's assertion has to be the configured
				// authority. A mismatch is a denial, not a silent downgrade.
				if stored != authority {
					return nil, errFactoryToolAuthority
				}
				return apply(factoryToolPrincipal(c.ID, a.ProjectID, factoryCapabilityApproveAndQueue, a.RequestID, stored))
			})
	}
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	if len(a.Items) == 0 {
		// The single-draft call answers exactly as it always did.
		writeFactoryToolResult(w, id, factoryToolStored(a.ProjectID, s.factoryToolLink(saved[0].ID), saved[0]))
		return
	}
	result := factoryToolCommanded{ProjectID: a.ProjectID, Action: "approve", Items: make([]factoryToolCommandedItem, 0, len(saved))}
	for _, item := range saved {
		result.Items = append(result.Items, factoryToolCommandedItemOf(s.factoryToolLink(item.ID), item))
	}
	writeFactoryToolResult(w, id, result)
}

// factoryToolApproveEntries is one approval call's items, however the call named
// them: the single itemId form and the items list are the same list of one or
// many from here on.
type factoryToolApproveEntries []factoryToolApproveItemArg

// entries is the call's items, with the single-draft form read as a list of
// one. The single form's own version is the one the caller read.
func (a factoryToolApproveArgs) entries() factoryToolApproveEntries {
	if len(a.Items) > 0 {
		return factoryToolApproveEntries(a.Items)
	}
	return factoryToolApproveEntries{{ItemID: a.ItemID, ExpectedVersion: a.ExpectedVersion}}
}

// ids and versions are the entry list in the shape a user-direction target
// takes.
func (e factoryToolApproveEntries) ids() []string {
	out := make([]string, 0, len(e))
	for _, entry := range e {
		out = append(out, entry.ItemID)
	}
	return out
}

func (e factoryToolApproveEntries) versions() []uint64 {
	out := make([]uint64, 0, len(e))
	for _, entry := range e {
		out = append(out, entry.ExpectedVersion)
	}
	return out
}

// field names one entry's path in the call's own arguments, so a refusal lands
// under the control the caller rendered.
func (e factoryToolApproveEntries) field(at int) string {
	return fmt.Sprintf("items[%d].itemId", at)
}

// factoryToolAnswerQuestion answers the open decision on one item. A
// user-directed answer is the client's own assertion; a delegated one is only
// admitted for the project's designated client while the toggle is on.
func (s *Server) factoryToolAnswerQuestion(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolAnswerArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.ItemID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "itemId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case a.ExpectedVersion == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "expectedVersion is required"})
		return
	case strings.TrimSpace(a.DecisionID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "decisionId is required"})
		return
	case strings.TrimSpace(a.Answer) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "answer is required"})
		return
	}
	authority := strings.TrimSpace(a.Authority)
	capability := ""
	switch authority {
	case factoryAuthorityUserDirected:
		capability = factoryCapabilityAnswerQuestion
	case factoryAuthorityDelegated:
		capability = factoryCapabilityDelegatedAnswer
	default:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "authority must be user_directed or delegated"})
		return
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	item, err := s.factoryToolActionable(a.ItemID, root)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	cmd := FactoryCommand{
		RequestID:       a.RequestID,
		Kind:            "answer",
		DecisionID:      a.DecisionID,
		Answer:          a.Answer,
		ExpectedVersion: a.ExpectedVersion,
	}
	// A built-in session is scoped by its verified binding, and it carries no
	// planner designation, so a delegated answer is never its to give: only the
	// user-directed answer is, and only with the store's authority and, for a
	// user-directed one, a receipt this bridge minted for exactly this
	// decision and answer request.
	if principal, ok := mcpPrincipalFrom(r); ok && principal.Builtin {
		binding, bound := s.marshalBindingIn(principal.Binding, a.ProjectID)
		if !bound || capability != factoryCapabilityAnswerQuestion {
			writeFactoryToolFailure(w, id, factoryFailureOf(errFactoryDenied))
			return
		}
		saved, err := s.factoryAuth.WithAuthorizedMarshalUserDirection(binding, item.RepoID, capability,
			marshalUserDirectionReceiptID(r),
			marshalUserDirectionTarget(a.ItemID, a.ExpectedVersion, a.DecisionID), a.RequestID,
			factoryActSummary("answer", []FactoryItem{item}, factorySummaryArgs{}),
			func(p factoryPrincipal) (FactoryItem, error) {
				p.RequestID = a.RequestID
				return s.factory.CommandAuthorized(r.Context(), a.ItemID, cmd, p)
			})
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		writeFactoryToolResult(w, id, factoryToolStored(a.ProjectID, s.factoryToolLink(saved.ID), saved))
		return
	}
	saved, err := s.factoryAuth.WithAuthorizedMutation(c.ID, a.ProjectID, item.RepoID, capability, func() (FactoryItem, error) {
		p := factoryToolPrincipal(c.ID, a.ProjectID, capability, a.RequestID, authority)
		return s.factory.CommandAuthorized(r.Context(), a.ItemID, cmd, p)
	})
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, factoryToolStored(a.ProjectID, s.factoryToolLink(saved.ID), saved))
}

// factoryToolAccept accepts the newest round's known findings on one item: a
// person's readiness decision, not a way past CI, a need or a blocking finding
// (design C4). Accepting is an approval-shaped act, so it needs the approval
// capability and a configured authority: a grant holding read, createDraft,
// editDraft or answerQuestion alone is refused, exactly as it is for
// factory_approve_and_queue.
func (s *Server) factoryToolAccept(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolAcceptArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.ItemID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "itemId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case a.ExpectedVersion == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "expectedVersion is required"})
		return
	case strings.TrimSpace(a.DecisionID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "decisionId is required"})
		return
	case strings.TrimSpace(a.Reason) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "reason is required"})
		return
	}
	authority := strings.TrimSpace(a.Authority)
	if authority != factoryAuthorityUserDirected && authority != factoryAuthorityStanding {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "authority must be user_directed or standing"})
		return
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	item, err := s.factoryToolActionable(a.ItemID, root)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	cmd := FactoryCommand{
		RequestID:       a.RequestID,
		Kind:            "accept",
		DecisionID:      a.DecisionID,
		Reason:          a.Reason,
		ExpectedVersion: a.ExpectedVersion,
	}
	// A built-in session acts on a person's direction only when the store's own
	// effective authority says so and, for a user-directed one, a receipt this
	// bridge minted for exactly this operation is presented. The authority
	// argument above is a claim in both cases: it selects nothing and is never
	// the evidence.
	if principal, ok := mcpPrincipalFrom(r); ok && principal.Builtin {
		binding, bound := s.marshalBindingIn(principal.Binding, a.ProjectID)
		if !bound {
			// A session is scoped by the project its binding names, or by a
			// project a coordinator task's scope covers; an argument may not
			// move it anywhere else.
			writeFactoryToolFailure(w, id, factoryFailureOf(errFactoryDenied))
			return
		}
		saved, err := s.factoryAuth.WithAuthorizedMarshalUserDirection(binding, item.RepoID,
			factoryCapabilityApproveAndQueue, marshalUserDirectionReceiptID(r),
			marshalUserDirectionTarget(a.ItemID, a.ExpectedVersion, a.DecisionID), a.RequestID,
			factoryActSummary("accept", []FactoryItem{item}, factorySummaryArgs{}),
			func(p factoryPrincipal) (FactoryItem, error) {
				p.RequestID = a.RequestID
				return s.factory.CommandAuthorized(r.Context(), a.ItemID, cmd, p)
			})
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		writeFactoryToolResult(w, id, factoryToolStored(a.ProjectID, s.factoryToolLink(saved.ID), saved))
		return
	}
	saved, err := s.factoryAuth.WithAuthorizedMutationAuthority(c.ID, a.ProjectID, item.RepoID, factoryCapabilityApproveAndQueue,
		func(stored string) (FactoryItem, error) {
			// The acceptance is journalled under the authority that admitted it,
			// so the client's assertion has to be the configured authority. A
			// mismatch is a denial, not a silent downgrade.
			if stored != authority {
				return FactoryItem{}, errFactoryToolAuthority
			}
			return s.factory.CommandAuthorized(r.Context(), a.ItemID, cmd,
				factoryToolPrincipal(c.ID, a.ProjectID, factoryCapabilityApproveAndQueue, a.RequestID, stored))
		})
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, factoryToolStored(a.ProjectID, s.factoryToolLink(saved.ID), saved))
}

// factoryToolRevisionPending lists the proposals of one project whose
// assessment is waiting for a planner: the attempt intent, the candidate it is
// bound to and the item version to act against. It requires the read and
// assessPlanChanges capabilities, and it contacts no planner itself.
func (s *Server) factoryToolRevisionPending(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolProjectArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.factoryToolRevisionRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	proposals := []factoryToolRevisionPendingView{}
	for _, item := range s.factory.List() {
		if item.ProjectRoot != root {
			continue
		}
		// The grant scopes the project; the client's repository allowlist
		// scopes the items inside it, exactly as every other factory read does.
		if err := s.factoryAuth.AuthorizeAssessPlanChanges(c.ID, a.ProjectID, item.RepoID); err != nil {
			continue
		}
		for _, p := range item.Proposals {
			if !factoryRevisionAssessmentAwaiting(p) {
				continue
			}
			proposals = append(proposals, factoryToolRevisionPendingView{
				ItemID: item.ID, ItemVersion: item.Version,
				ProposalID: p.ID, ProposalVersion: p.Version,
				CandidateHash: p.CandidateHash, BaseRevision: p.BaseRevision,
				AttemptID: p.AssessmentAttemptID, AutoAssess: p.AutoAssess,
				UpdatedAt: p.UpdatedAt,
			})
		}
	}
	sort.Slice(proposals, func(i, j int) bool {
		if !proposals[i].UpdatedAt.Equal(proposals[j].UpdatedAt) {
			return proposals[i].UpdatedAt.After(proposals[j].UpdatedAt)
		}
		return proposals[i].ProposalID < proposals[j].ProposalID
	})
	writeFactoryToolResult(w, id, map[string]any{
		"projectId": a.ProjectID, "proposals": proposals, "total": len(proposals),
	})
}

// factoryToolRevisionClaim journals this client's claim on one proposal's
// assessment attempt and returns the assignment it is to judge. The claim is
// durable before the tool answers, so a client that disappears while assessing
// leaves an attempt the journal knows about.
func (s *Server) factoryToolRevisionClaim(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolRevisionClaimArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	if msg := a.validate(); msg != "" {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: msg})
		return
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	item, err := s.factoryToolActionable(a.ItemID, root)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	cmd := FactoryCommand{
		RequestID: a.RequestID, Kind: "revision_assess_claim", ExpectedVersion: a.ExpectedVersion,
		Revision: &FactoryRevisionCommand{ProposalID: a.ProposalID, ProposalVersion: a.ProposalVersion, AttemptID: a.AttemptID},
	}
	saved, err := s.factoryAuth.WithAuthorizedRevisionMutation(c.ID, a.ProjectID, item.RepoID, func() (FactoryItem, error) {
		return s.factory.CommandAuthorized(r.Context(), a.ItemID, cmd,
			factoryToolPrincipal(c.ID, a.ProjectID, factoryCapabilityAssessPlanChanges, a.RequestID, ""))
	})
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	assignment, err := factoryToolRevisionAssignment(a.ProjectID, saved, a.ProposalID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, assignment)
}

// factoryToolRevisionAssess delivers the assessment the claiming client
// produced. Routine authorization is decided under the policy lock by the
// authorizer and journalled with the result; a classification this client may
// not act on is recorded and left for an authenticated Studio user.
func (s *Server) factoryToolRevisionAssess(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolRevisionAssessArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	if msg := a.factoryToolRevisionClaimArgs.validate(); msg != "" {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: msg})
		return
	}
	// The assertion is decoded strictly as the journal stores it: a field this
	// bridge does not read — an authority, a status — is refused rather than
	// ignored, so no client can talk itself into authority.
	var assessment FactoryRevisionAssessment
	if err := decodeFactoryToolArgs(a.Assessment, &assessment); err != nil {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "assessment must be an assessment object"})
		return
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	item, err := s.factoryToolActionable(a.ItemID, root)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	cmd := FactoryCommand{
		RequestID: a.RequestID, Kind: "revision_assess_result", ExpectedVersion: a.ExpectedVersion,
		Revision: &FactoryRevisionCommand{
			ProposalID: a.ProposalID, ProposalVersion: a.ProposalVersion, AttemptID: a.AttemptID,
			CandidateHash: assessment.CandidateHash, BaseRevision: assessment.BaseRevision,
			Assessment: &assessment,
		},
	}
	saved, err := s.factoryAuth.WithAuthorizedRevisionAssessment(c.ID, a.ProjectID, item.RepoID, func(routine bool) (FactoryItem, error) {
		p := factoryToolPrincipal(c.ID, a.ProjectID, factoryCapabilityAssessPlanChanges, a.RequestID, "")
		if routine {
			// One of the four facts the authorizer rechecked under the policy
			// lock, and the only way this authority is ever set.
			p.Authority = factoryAuthorityRoutineRevision
		}
		return s.factory.CommandAuthorized(r.Context(), a.ItemID, cmd, p)
	})
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, factoryToolRevisionAssessed(a.ProjectID, s.factoryToolLink(saved.ID), saved, a.ProposalID))
}

// factoryToolBacklogList returns one project's backlog entries in rank order.
// It is the only read of an entry a client has: a list is what a planner scans
// before deciding what to start, so it carries the notes as well as the title.
// The backlog is what someone wrote; the review notes the factory filed are
// listed only when the caller asks for them by kind, and the result always says
// how many open review notes the project holds.
func (s *Server) factoryToolBacklogList(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolBacklogListArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	kind := strings.TrimSpace(a.Kind)
	switch kind {
	case "", "written":
		kind = "written"
	case "notes":
	default:
		writeFactoryToolFailure(w, id, factoryToolFailure{
			Code: factoryCodeInvalidInput, Message: `kind must be "written" or "notes"`,
		})
		return
	}
	root, store, err := s.factoryToolBacklogScope(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	all, err := store.List(root)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	openNotes := 0
	entries := make([]BacklogEntry, 0, len(all))
	for _, entry := range all {
		isNote := backlogIsNote(entry)
		if isNote && entry.State == backlogOpen {
			openNotes++
		}
		if kind == "notes" && !isNote {
			continue
		}
		if kind == "written" && isNote {
			continue
		}
		entries = append(entries, entry)
	}
	views := make([]factoryToolBacklogEntry, 0, len(entries))
	for _, entry := range entries {
		views = append(views, factoryToolBacklogView(entry))
	}
	result := map[string]any{"projectId": a.ProjectID, "entries": views, "total": len(views), "notes": openNotes}
	if len(views) > factoryToolListLimit {
		// A rank order is what the caller asked for, so the cut is taken from
		// the top and named: without the total and the marker a client cannot
		// tell a truncated list from a short one.
		result["entries"] = views[:factoryToolListLimit]
		result["truncated"] = true
	}
	writeFactoryToolResult(w, id, result)
}

// factoryToolBacklogAdd records a new entry at the bottom of the project's
// list. The source is the calling client, never an argument: an entry says who
// asked for the work.
func (s *Server) factoryToolBacklogAdd(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolBacklogAddArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	if strings.TrimSpace(a.RequestID) == "" {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	}
	root, store, err := s.factoryToolBacklogScope(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	entry, err := store.Create(BacklogEntryCreate{
		RequestID: a.RequestID, ProjectRoot: root,
		Title: a.Title, Notes: a.Notes, Tags: a.Tags, Links: a.Links,
		Priority: a.Priority,
	}, BacklogSource{Kind: backlogSourceClient, ClientID: c.ID})
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, map[string]any{"projectId": a.ProjectID, "entry": factoryToolBacklogView(entry)})
}

// factoryToolBacklogUpdate conditionally edits one entry: the fields it names,
// the state open or dropped, and a move beside a neighbour. It cannot delete —
// there is no tombstone here at all — and it may not start an entry: starting
// is factory_create_draft's, so that the work a start makes is one operation.
func (s *Server) factoryToolBacklogUpdate(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolBacklogUpdateArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.EntryID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "entryId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case a.ExpectedVersion == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "expectedVersion is required"})
		return
	}
	root, store, err := s.factoryToolBacklogScope(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	// The entry's own project is the only scope: another project's entry and a
	// missing one are one answer, so an entry id can never be used to learn
	// what else this bridge holds.
	if err := s.factoryToolBacklogOwned(store, a.EntryID, root); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	entry, err := store.Update(a.EntryID, BacklogEntryUpdate{
		RequestID: a.RequestID, ExpectedVersion: a.ExpectedVersion,
		Title: a.Title, Notes: a.Notes, Tags: a.Tags, Links: a.Links,
		Priority: a.Priority,
		State:    a.State, Before: a.Before, After: a.After,
	})
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, map[string]any{"projectId": a.ProjectID, "entry": factoryToolBacklogView(entry)})
}

// factoryToolBacklogScope resolves the project a backlog tool names, checks the
// backlog capability on it, and answers the store the entries live in. An
// unknown project, a project this client holds nothing on and a project whose
// grant carries no backlog are one answer, and no project root leaves this
// function: an entry's project is the store's own identity for it.
func (s *Server) factoryToolBacklogScope(clientID, projectID string) (string, *BacklogStore, error) {
	if strings.TrimSpace(projectID) == "" {
		return "", nil, errFactoryToolInput
	}
	if s.factoryAuth == nil || s.fleet == nil || s.fleet.ws == nil {
		return "", nil, ErrFactoryUnavailable
	}
	if err := s.factoryAuth.AuthorizeBacklog(clientID, projectID); err != nil {
		return "", nil, err
	}
	root, ok := s.fleet.ws.ProjectRootByID(projectID)
	if !ok {
		return "", nil, errFactoryDenied
	}
	store := s.fleet.backlogStore()
	if store == nil {
		// A bridge whose backlog never opened answers explicitly rather than
		// taking a second path to the journal.
		return "", nil, ErrFactoryUnavailable
	}
	return root, store, nil
}

// factoryToolBacklogOwned reports whether entryID names an entry of the
// authorized project. A missing entry and another project's entry are the same
// answer.
func (s *Server) factoryToolBacklogOwned(store *BacklogStore, entryID, root string) error {
	if strings.TrimSpace(entryID) == "" {
		return errFactoryToolInput
	}
	entry, err := store.Get(entryID)
	if err != nil || entry.ProjectRoot != root {
		return ErrFactoryNotFound
	}
	return nil
}

// factoryToolStartBacklog resolves the entry a draft creation names and
// requires it to be this project's and still open. It is called under the
// policy lock and before the draft is made, so a started, deleted or missing
// entry refuses the draft and leaves nothing behind. The root is the one the
// create resolved server-side, never the client's.
func (s *Server) factoryToolStartBacklog(store *BacklogStore, root, entryID string) (BacklogEntry, error) {
	if strings.TrimSpace(entryID) == "" {
		return BacklogEntry{}, errFactoryToolInput
	}
	entry, err := store.Get(entryID)
	if err != nil {
		return BacklogEntry{}, err
	}
	if entry.ProjectRoot != root || entry.State == backlogDeleted {
		return BacklogEntry{}, ErrFactoryNotFound
	}
	if entry.State != backlogOpen {
		return BacklogEntry{}, fmt.Errorf("%w: entry is %s, and only an open entry can start a draft", ErrFactoryConflict, entry.State)
	}
	return entry, nil
}

// backlogItemStartRequestID derives the start's request identity from the
// create's, so one factory create is one start: a start whose response was
// lost replays with the create that made its item.
func backlogItemStartRequestID(requestID string) string {
	return "factory-draft:" + requestID
}

// factoryToolQueue reads one project's queue: the lanes the host runs, the
// lanes this project's items hold, and one entry per item in the order the
// queue runs in. An entry says the rank it is ordered by, whether it holds a
// lane, the first reason it waits — and the items that reason names — the needs
// it was approved against with the state each derives, and the submission it
// came from.
//
// The answer is plan 1's Queue(), the journal read through the scheduler,
// filtered to what this client may see: nothing about it is journalled, so a
// client that reads it twice reads the work the controller would dispatch next
// both times.
func (s *Server) factoryToolQueue(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolProjectArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	root, err := s.authorizeToolRoot(c.ID, a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	// The queue is the controller's own derivation, so it is read from the
	// controller the Studio's queue route reads rather than re-derived here:
	// two derivations of one queue would eventually disagree.
	concrete, ok := s.factory.(*factoryAPI)
	if !ok || concrete.store == nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
		return
	}
	status := concrete.controller.Queue()
	entries := make([]factoryToolQueueItem, 0, len(status.Items))
	held := 0
	for _, entry := range status.Items {
		item, err := s.factory.Get(entry.ItemID)
		if err != nil || item.ProjectRoot != root {
			// The grant scopes the project: another project's item is not this
			// client's queue at all.
			continue
		}
		// The grant scopes the project; the client's repository allowlist
		// scopes the items inside it, exactly as every other factory read does.
		if err := s.authorizeToolRead(c.ID, a.ProjectID, item.RepoID); err != nil {
			continue
		}
		if entry.Lane {
			held++
		}
		entries = append(entries, s.factoryToolQueueItem(entry, item))
	}
	result := map[string]any{
		"projectId": a.ProjectID, "lanes": status.Lanes, "held": held,
		"items": entries, "total": len(entries),
	}
	if len(entries) > factoryToolListLimit {
		// The queue runs in order, so the cut is taken from its front and
		// named: without the total and the marker a client cannot tell the
		// work still waiting from the work that is not there.
		result["items"] = entries[:factoryToolListLimit]
		result["truncated"] = true
	}
	writeFactoryToolResult(w, id, result)
}

// factoryToolRank moves one item of the client's project in its queue: before
// or after the neighbour it names, or to the bottom of the queue when it names
// neither.
func (s *Server) factoryToolRank(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolRankArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.ItemID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "itemId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case a.ExpectedVersion == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "expectedVersion is required"})
		return
	}
	cmd := FactoryCommand{
		RequestID: a.RequestID, Kind: "rank", ExpectedVersion: a.ExpectedVersion,
		Queue: &FactoryQueueCommand{Before: a.Before, After: a.After},
	}
	saved, err := s.factoryToolQueueCommand(r, c, a.ItemID, a.ProjectID, cmd, a.Before, a.After)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryToolRuleFailure(err))
		return
	}
	writeFactoryToolResult(w, id, s.factoryToolQueueStored(a.ProjectID, s.factoryToolLink(saved.ID), saved))
}

// factoryToolSetEdges replaces one item's needs and not-alongside edges. It is
// the command's own rules that decide what an item may carry — a need that
// would make a cycle, or a started item whose needs no longer move — and a
// refusal of theirs is reported with the reason it states.
func (s *Server) factoryToolSetEdges(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolSetEdgesArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.ItemID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "itemId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case a.ExpectedVersion == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "expectedVersion is required"})
		return
	}
	cmd := FactoryCommand{
		RequestID: a.RequestID, Kind: "set_edges", ExpectedVersion: a.ExpectedVersion,
		Queue: &FactoryQueueCommand{Needs: a.Needs, NotAlongside: a.NotAlongside},
	}
	var named []string
	named = append(append(named, a.Needs...), a.NotAlongside...)
	saved, err := s.factoryToolQueueCommand(r, c, a.ItemID, a.ProjectID, cmd, named...)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryToolRuleFailure(err))
		return
	}
	writeFactoryToolResult(w, id, s.factoryToolQueueStored(a.ProjectID, s.factoryToolLink(saved.ID), saved))
}

// factoryToolDiscard ends one or more drafts that were never approved.
//
// It is the tool for work that will never run: a draft thrown away before it was
// approved, and a discard cannot be undone. Every item is checked before any is
// written — this project's, a draft, never approved, and not needed by a live
// item outside the call — so a refusal leaves the journal exactly as it was and
// names the item that blocked it (spec 1 D3).
//
// The client needs editDraft on every repository the call names: a client that
// can replace a draft's whole content, edges included, can already make it say
// anything, so a separate capability would add a grant step without adding
// protection (spec 1 §4.2).
func (s *Server) factoryToolDiscard(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolDiscardArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.ProjectID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "projectId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case len(a.Items) == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "items is required"})
		return
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	discarder, ok := s.factory.(factoryDiscarder)
	if !ok {
		writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
		return
	}
	// Every item has to be this project's, which is answered here rather than
	// from the refusal's prose: an id in another project is not found, exactly
	// as the single-item tools answer it. The repositories the call names are
	// collected so the whole call is authorized under one policy lock.
	req := FactoryDiscardRequest{RequestID: a.RequestID, Reason: a.Reason}
	repos := make([]string, 0, len(a.Items))
	seen := make(map[string]bool, len(a.Items))
	for at, entry := range a.Items {
		if strings.TrimSpace(entry.ItemID) == "" {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: fmt.Sprintf("items[%d].itemId is required", at)})
			return
		}
		if entry.ExpectedVersion == 0 {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: fmt.Sprintf("items[%d].expectedVersion is required", at)})
			return
		}
		if err := s.factoryToolProjectItem(entry.ItemID, root); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		item, err := s.factory.Get(entry.ItemID)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		if !seen[item.RepoID] {
			seen[item.RepoID] = true
			repos = append(repos, item.RepoID)
		}
		req.Items = append(req.Items, FactoryDiscardItem{ID: entry.ItemID, ExpectedVersion: entry.ExpectedVersion})
	}
	items, err := s.withAuthorizedToolDiscard(c, a.ProjectID, a.RequestID, repos, func(p factoryPrincipal) ([]FactoryItem, error) {
		p.RequestID = a.RequestID
		return discarder.DiscardAuthorized(req, p)
	})
	if err != nil {
		// A refusal states why — the item is queued, this draft is still needed,
		// the version moved on — and that reason is the answer a client can act
		// on, as the queue tools answer theirs.
		writeFactoryToolFailure(w, id, factoryToolRuleFailure(err))
		return
	}
	result := factoryToolDiscardResult{ProjectID: a.ProjectID, Items: make([]factoryToolDiscardedItem, 0, len(items))}
	for _, item := range items {
		result.Items = append(result.Items, factoryToolDiscardedItem{
			ItemID: item.ID, Version: item.Version, State: item.State,
			Link: s.factoryToolLink(item.ID),
		})
	}
	writeFactoryToolResult(w, id, result)
}

// factoryToolSetPriority moves one or more items into one queue tier in one
// all-or-nothing call (queue priority design D5, D7).
//
// It mirrors factory_discard: every named item has to be this project's (a
// foreign id is not found, never revealing existence), the whole call is
// authorized for editDraft across every repository it names under one policy
// lock, a built-in Marshal session follows the same path, and the store checks
// every item's version and state before the first record is appended. Each
// item's effective tier and donor are derived from the committed journal, so a
// caller reads at once whether an item remains elevated by a dependent.
func (s *Server) factoryToolSetPriority(w http.ResponseWriter, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolSetPriorityArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.ProjectID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "projectId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case strings.TrimSpace(a.Priority) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "priority is required"})
		return
	case len(a.Items) == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "items is required"})
		return
	}
	priority, canonical, err := factoryNormalizePriority(a.Priority)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(factoryInputRefusal("priority", err.Error())))
		return
	}
	if len(a.Items) > factorySubmissionMaxPlans {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: fmt.Sprintf("items names %d items, and at most %d may move in one call", len(a.Items), factorySubmissionMaxPlans)})
		return
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	setter, ok := s.factory.(factoryPriorityAuthorizer)
	if !ok {
		writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
		return
	}
	req := FactorySetPriorityRequest{RequestID: a.RequestID, Priority: priority, Reason: a.Reason}
	repos := make([]string, 0, len(a.Items))
	seen := make(map[string]bool, len(a.Items))
	named := make(map[string]bool, len(a.Items))
	for at, entry := range a.Items {
		if strings.TrimSpace(entry.ItemID) == "" {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: fmt.Sprintf("items[%d].itemId is required", at)})
			return
		}
		if entry.ExpectedVersion == 0 {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: fmt.Sprintf("items[%d].expectedVersion is required", at)})
			return
		}
		if named[entry.ItemID] {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: fmt.Sprintf("items[%d].itemId names an item twice in one request", at)})
			return
		}
		named[entry.ItemID] = true
		if err := s.factoryToolProjectItem(entry.ItemID, root); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		item, err := s.factory.Get(entry.ItemID)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		if !seen[item.RepoID] {
			seen[item.RepoID] = true
			repos = append(repos, item.RepoID)
		}
		req.Items = append(req.Items, FactorySetPriorityItem{ID: entry.ItemID, ExpectedVersion: entry.ExpectedVersion})
	}
	// The multi-repository policy lock is factory_discard's: both are batch
	// editDraft calls, so one admission covers every repository the call names
	// and the append commits under it.
	items, err := s.withAuthorizedToolDiscard(c, a.ProjectID, a.RequestID, repos, func(p factoryPrincipal) ([]FactoryItem, error) {
		p.RequestID = a.RequestID
		return setter.SetPriorityAuthorized(context.Background(), req, p, time.Now().UTC())
	})
	if err != nil {
		writeFactoryToolFailure(w, id, factoryToolRuleFailure(err))
		return
	}
	// The effective tier and its root donor are derived from the committed
	// journal, never guessed from the items this call moved: a dependent left
	// untouched can still hold an item elevated.
	eff := factoryEffectivePriorities(s.factory.List())
	result := factoryToolSetPriorityResult{ProjectID: a.ProjectID, Priority: canonical, Items: make([]factoryToolSetPriorityItem, 0, len(items))}
	for _, item := range items {
		view := factoryToolSetPriorityItem{
			ItemID: item.ID, Title: item.Title, State: item.State, Stage: item.Stage,
			Version: item.Version, Rank: item.Rank,
			Priority:          factoryPriorityTier(item.Priority),
			EffectivePriority: factoryPriorityTier(item.Priority),
			Link:              s.factoryToolLink(item.ID),
		}
		if derived, ok := eff[item.ID]; ok {
			view.EffectivePriority = derived.Effective
			view.InheritedFrom = derived.InheritedFrom
		}
		result.Items = append(result.Items, view)
	}
	writeFactoryToolResult(w, id, result)
}

// factoryToolAct runs the run controls on one or more items: retry, stop,
// reconcile, drop a need, adopt a head, recover and discard (factory-manager
// design D4, decision 3).
//
// What the item takes now is the bridge's answer, not this tool's schema: the
// served status carries the admitted actions, and an action it does not name is
// refused with the status's own cause. Approve, answer and accept keep their own
// tools — they are the consequences a person decides — so a call naming one of
// them is refused with the tool that runs it.
//
// Several items are one call and one confirmation: the whole list is checked
// before the first item is written, so a refusal leaves the journal as it was,
// and each item's command carries a request id derived from the call's, so a
// repeat replays instead of acting twice.
func (s *Server) factoryToolAct(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolActArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	action := strings.TrimSpace(a.Action)
	switch {
	case strings.TrimSpace(a.ProjectID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "projectId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case action == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "action is required"})
		return
	case len(a.Items) == 0 && !factoryIsHostAction(action):
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "items is required"})
		return
	}
	if factoryHostActionCall(action, a.Items) {
		// A host-scoped action names no item: it runs against the host's
		// factory, so the item list and every item check below do not apply to
		// it. It is answered through the same bridge entry point HTTP uses, so
		// the two surfaces cannot drift.
		result, err := s.factoryToolHostAction(r.Context(), c, action, a)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		writeFactoryToolResult(w, id, result)
		return
	}
	if failure, refused := factoryActHostArgsRefusal(action, a); refused {
		writeFactoryToolFailure(w, id, failure)
		return
	}
	if !factoryIsRunControl(action) {
		message := fmt.Sprintf("%q is not an action factory_act runs", action)
		if tool := factoryActionToolOf(action); tool != "" {
			// The person's decisions keep their own tools (design D4), so the
			// refusal says which one instead of only saying no.
			message = fmt.Sprintf("%s is not an action factory_act runs; use %s for %s", action, tool, action)
		}
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: message})
		return
	}
	routeCall := FactoryCommand{ImplementerRouting: a.ImplementerRouting, ReviewerRouting: a.ReviewerRouting, FollowUpReviewerRouting: a.FollowUpReviewerRouting}
	routes, err := factoryRouteSelectionOf(routeCall)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: strings.TrimPrefix(err.Error(), errFactoryInput.Error()+": ")})
		return
	}
	named := routes.hasImplementer || routes.hasReviewer || routes.hasFollowUpReviewer
	switch {
	case action == "set_route" && !named:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "set_route names no route; give implementerRouting, reviewerRouting or followUpReviewerRouting"})
		return
	case action != "set_route" && named:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "implementerRouting, reviewerRouting and followUpReviewerRouting are the arguments a set_route takes"})
		return
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}

	// Every item is resolved and checked before anything is written: the call is
	// all or nothing at the check.
	now := time.Now().UTC()
	all := func() []FactoryItem { return s.factory.List() }
	items := make([]FactoryItem, 0, len(a.Items))
	commands := make([]FactoryCommand, 0, len(a.Items))
	repos := make([]string, 0, len(a.Items))
	seenItem := make(map[string]bool, len(a.Items))
	seenRepo := make(map[string]bool, len(a.Items))
	for at, entry := range a.Items {
		if strings.TrimSpace(entry.ItemID) == "" {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Field: fmt.Sprintf("items[%d].itemId", at), Message: "itemId is required"})
			return
		}
		if entry.ExpectedVersion == 0 {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Field: fmt.Sprintf("items[%d].expectedVersion", at), Message: "expectedVersion is required"})
			return
		}
		if seenItem[entry.ItemID] {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeConflict, Field: fmt.Sprintf("items[%d].itemId", at),
				Message: fmt.Sprintf("item %s is named twice in one call", entry.ItemID)})
			return
		}
		seenItem[entry.ItemID] = true
		if err := s.factoryToolOwned(entry.ItemID, root); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		item, err := s.factory.Get(entry.ItemID)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		// The item's own admission decides, so a refusal says why in the
		// bridge's words rather than in the caller's.
		//
		// It is asked only of the item as the caller read it. Once the version
		// has moved, the call is either a repeat of one already journalled —
		// which the journal replays rather than refuses — or a stale request,
		// which the journal answers with the version it holds. Checking the
		// moved item here would refuse the repeat the design promises to
		// replay.
		if item.Version == entry.ExpectedVersion && !factoryActionOffered(factoryAdmittedActions(item, nil, all, now), action) {
			writeFactoryToolFailure(w, id, factoryToolFailure{
				Code:    factoryCodeConflict,
				Field:   fmt.Sprintf("items[%d].itemId", at),
				Message: factoryActRefusal(item, action),
			})
			return
		}
		if failure, refused := factoryActArgsRefusal(action, entry, item, at); refused {
			writeFactoryToolFailure(w, id, failure)
			return
		}
		cmd := factoryActCommand(action, entry, item, a.Reason, a.RequestID)
		if action == "set_route" {
			cmd.ImplementerRouting, cmd.ReviewerRouting, cmd.FollowUpReviewerRouting = a.ImplementerRouting, a.ReviewerRouting, a.FollowUpReviewerRouting
			cmd.Reason = factoryActReason(strings.TrimSpace(a.Reason), action)
		}
		commands = append(commands, cmd)
		items = append(items, item)
		if !seenRepo[item.RepoID] {
			seenRepo[item.RepoID] = true
			repos = append(repos, item.RepoID)
		}
	}

	if action == "set_route" {
		// The route rules read the model configuration, which is the fleet's to
		// answer, so they run here, before the policy lock the apply holds.
		if err := s.factoryToolValidateRoutes(r.Context(), items, commands, a.Items); err != nil {
			writeFactoryToolFailure(w, id, factoryToolRuleFailure(err))
			return
		}
	}

	// One target over the whole list: the confirmation the person gives covers
	// exactly this call and no other. The action's own arguments are part of it,
	// so a receipt minted for one retry's rounds is no evidence for another's —
	// the confirmation names what it does, and the receipt binds what it said.
	ids := make([]string, 0, len(items))
	versions := make([]uint64, 0, len(items))
	for n, item := range items {
		ids = append(ids, item.ID)
		versions = append(versions, a.Items[n].ExpectedVersion)
	}
	target := marshalUserDirectionListTarget(ids, versions, factoryActTargetArguments(action, a)...)
	// The sentence the person's confirmation shows: the action and the items,
	// in the bridge's words (design D5). A call naming one item also says how
	// many rounds it grants, which head it adopts or which delivery choice it
	// makes, because those are what the person is agreeing to.
	summaryArgs := factorySummaryArgs{}
	if len(a.Items) == 1 {
		summaryArgs = factorySummaryArgs{Rounds: a.Items[0].Rounds, Merges: a.Items[0].Merges, Head: a.Items[0].Head, Choice: a.Items[0].Choice}
	}
	summaryArgs.Routes = factoryRouteWords(routes)
	summary := factoryActSummary(action, items, summaryArgs)
	apply := func(p factoryPrincipal) ([]FactoryItem, error) {
		if p.ClientID != "" && strings.TrimSpace(c.Person) != "" {
			// An MCP client registered with a person shows it as the hold's
			// For when the call names none, so a team can tell whose hold it is.
			// A person the proxy verified wins over the client's registered one.
			if actor, ok := ActorFrom(r.Context()); !ok || actor.Kind != contract.ActorPerson {
				p.ActorFor = strings.TrimSpace(c.Person)
			}
		}
		return s.factoryToolActApply(r.Context(), action, a, items, commands, p)
	}
	// Taking over a person's hold always needs a user-direction receipt, even
	// when the stored authority would otherwise let the caller act alone.
	takeOverFromPerson := factoryActTakeOverNeedsReceipt(items, commands)
	var saved []FactoryItem
	var actingBinding MarshalSessionBinding
	actingPrimary, actedAlone := false, false
	if principal, ok := mcpPrincipalFrom(r); ok && principal.Builtin {
		binding, bound := s.marshalBindingIn(principal.Binding, a.ProjectID)
		if !bound {
			// A session is scoped by the project its binding names, or by a
			// project a coordinator task's scope covers; an argument may not
			// move it anywhere else.
			writeFactoryToolFailure(w, id, factoryFailureOf(errFactoryDenied))
			return
		}
		actingBinding, actingPrimary = binding, s.marshalBindingPrimary(binding)
		if !takeOverFromPerson && s.marshalCallMayActAlone(binding, items, commands) {
			// Every command is one the bridge's own limits let Marshal run with
			// no person behind it (D10): admitted without a receipt, and
			// journalled under the limits' own standing authority.
			actedAlone = true
			saved, err = s.factoryAuth.WithAuthorizedMarshalLimitsList(binding, factoryCapabilityOperate, apply)
		} else if takeOverFromPerson {
			saved, err = s.factoryAuth.WithAuthorizedMarshalReceiptList(binding, factoryCapabilityOperate,
				marshalUserDirectionReceiptID(r), target, a.RequestID, summary, apply)
		} else {
			saved, err = s.factoryAuth.WithAuthorizedMarshalUserDirectionList(binding, factoryCapabilityOperate,
				marshalUserDirectionReceiptID(r), target, a.RequestID, summary, apply)
		}
	} else {
		saved, err = s.factoryAuth.WithAuthorizedListMutation(c.ID, a.ProjectID, repos, factoryCapabilityOperate,
			func(authority string) ([]FactoryItem, error) {
				if takeOverFromPerson && authority != factoryAuthorityUserDirected {
					return nil, fmt.Errorf("%w: taking over a person's hold needs a user-direction receipt", ErrFactoryConflict)
				}
				return apply(factoryToolPrincipal(c.ID, a.ProjectID, factoryCapabilityOperate, a.RequestID, authority))
			})
	}
	if err != nil {
		// A journal refusal says why — the version moved, a need is still
		// named — and that reason is the answer a client can act on.
		writeFactoryToolFailure(w, id, factoryToolRuleFailure(err))
		return
	}
	// The bridge records what it applied on Marshal's own behalf, where it
	// happened: the *Did on its own* list is this record and never the model's
	// summary of one (D11). Only what the journal accepted is recorded, once per
	// request id.
	if actingPrimary {
		s.recordMarshalCommandActions(actingBinding, commands, saved, a.Reason, actedAlone)
	}
	result := factoryToolCommanded{ProjectID: a.ProjectID, Action: action, Items: make([]factoryToolCommandedItem, 0, len(saved))}
	for _, item := range saved {
		entry := factoryToolCommandedItemOf(s.factoryToolLink(item.ID), item)
		if action == "hold" || action == "take_over" {
			// A hold and a take over answer what the owner now needs to work
			// on the branch, so the caller never has to read it from a status.
			entry.Handover = factoryHoldHandover(item)
		}
		result.Items = append(result.Items, entry)
	}
	writeFactoryToolResult(w, id, result)
}

// factoryToolHostAction runs one host-scoped action: a control that names no
// item and reaches the bridge's own entry point, the same one the HTTP route
// uses, so the two surfaces answer the same object and cannot drift.
//
// A host-scoped action still belongs to one project for an MCP client: the
// grant that admits it names a project, so the change is scoped to that
// project's root and a request naming another project's root is refused rather
// than quietly narrowed.
func (s *Server) factoryToolHostAction(ctx context.Context, c MCPClient, action string, a factoryToolActArgs) (any, error) {
	root, err := s.factoryToolHostRoot(c, a.ProjectID, factoryCapabilityOperate)
	if err != nil {
		return nil, err
	}
	concrete, ok := s.factory.(*factoryAPI)
	if !ok || concrete.store == nil {
		return nil, fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	// The arguments each kind does not take are refused rather than ignored, so
	// a call that swaps two host-scoped actions learns that it did.
	switch action {
	case "set_routes":
		if named := strings.TrimSpace(a.ProjectRoot); named != "" && named != root {
			return nil, errFactoryDenied
		}
		if strings.TrimSpace(a.By) != "" {
			return nil, fmt.Errorf("%w: by belongs to pause, and set_routes re-points models", errFactoryInput)
		}
		if a.Routes.ImplementerDefault || a.Routes.ReviewerDefault {
			return nil, fmt.Errorf("%w: giving a role back to the default is a person's choice, not an agent's", errFactoryInput)
		}
		return concrete.changeFactoryRoutes(ctx, contract.FactoryRouteChangeRequest{
			RequestID:   a.RequestID,
			Routes:      a.Routes,
			ProjectRoot: root,
			ItemIDs:     a.ItemIDs,
			Reason:      a.Reason,
		})
	case "pause":
		if named := strings.TrimSpace(a.ProjectRoot); named != "" && named != root {
			return nil, errFactoryDenied
		}
		return concrete.setFactoryPause(true, a.By, a.Reason)
	case "resume":
		if named := strings.TrimSpace(a.ProjectRoot); named != "" && named != root {
			return nil, errFactoryDenied
		}
		if strings.TrimSpace(a.By) != "" {
			return nil, fmt.Errorf("%w: by belongs to pause, and resume clears the record", errFactoryInput)
		}
		return concrete.setFactoryPause(false, "", a.Reason)
	}
	return nil, fmt.Errorf("%w: %q is not a host action", errFactoryInput, action)
}

// factoryToolHostRoot resolves the project a host-scoped action runs for and
// proves the caller holds capability on it.
//
// It is authorizeToolRoot's shape with the capability the caller names: a
// host-scoped action has no item and therefore no repository, so the project's
// own authority is what decides, exactly as the project-scoped reads do.
func (s *Server) factoryToolHostRoot(c MCPClient, projectID, capability string) (string, error) {
	if strings.TrimSpace(projectID) == "" {
		return "", errFactoryToolInput
	}
	if s.factoryAuth == nil || s.fleet == nil || s.fleet.ws == nil {
		return "", ErrFactoryUnavailable
	}
	if binding, ok := s.marshalBindingFor(c.ID); ok {
		binding, ok = s.marshalBindingIn(binding, projectID)
		if !ok {
			return "", errFactoryDenied
		}
		if err := s.factoryAuth.AuthorizeMarshalCapability(binding, "", capability); err != nil {
			return "", err
		}
	} else {
		state, err := s.factoryAuth.grantState(c.ID, projectID)
		if err != nil || !s.factoryAuth.grantAllows(state.Grant, capability) {
			return "", errFactoryDenied
		}
	}
	root, ok := s.fleet.ws.ProjectRootByID(projectID)
	if !ok {
		return "", errFactoryDenied
	}
	return root, nil
}

// factoryHostActionCall reports whether one factory_act call is host-scoped:
// the host's own kinds, and `resume` only when it names no item.
//
// `resume` names two controls (factory pause and close D1): the host's pause
// release, which names no item, and an item's run control, which names the
// items it continues. A call that names items reaches the item path, so neither
// verb shadows the other, and a call that names none is the host's.
func factoryHostActionCall(action string, items []factoryToolActItemArg) bool {
	if !factoryIsHostAction(action) {
		return false
	}
	if action == "resume" && len(items) > 0 {
		return false
	}
	return true
}

// factoryActHostArgsRefusal refuses the host-scoped arguments on a call that
// names items.
//
// The rule is the item arguments' rule (factoryActArgsRefusal): a field the
// action does not take is refused rather than ignored, so a call that reaches
// for the wrong one learns that it did instead of having it silently dropped.
func factoryActHostArgsRefusal(action string, a factoryToolActArgs) (factoryToolFailure, bool) {
	if factoryHostActionCall(action, a.Items) {
		return factoryToolFailure{}, false
	}
	for _, named := range []struct {
		field string
		used  bool
	}{
		{"routes", len(a.Routes.Implementer) > 0 || len(a.Routes.Reviewer) > 0 || len(a.Routes.FollowUpReviewer) > 0},
		{"projectRoot", strings.TrimSpace(a.ProjectRoot) != ""},
		{"itemIds", len(a.ItemIDs) > 0},
		{"by", strings.TrimSpace(a.By) != ""},
	} {
		if named.used {
			return factoryToolFailure{
				Code:    factoryCodeInvalidInput,
				Field:   named.field,
				Message: fmt.Sprintf("%s belongs to a host-scoped action, and %s names items", named.field, action),
			}, true
		}
	}
	return factoryToolFailure{}, false
}

// factoryToolActApply runs one checked call, under the policy lock the admission
// holds: a discard as the one set it is, and every other run control item by
// item, in the call's order.
func (s *Server) factoryToolActApply(ctx context.Context, action string, a factoryToolActArgs, items []FactoryItem, commands []FactoryCommand, p factoryPrincipal) ([]FactoryItem, error) {
	if p.ActorFor == "" {
		// An agent's hold names the person it acts for when the request knows
		// one: the proxy's verified person (D15). The caller's own `for` stays
		// the fallback in factoryApplyHold.
		if actor, ok := ActorFrom(ctx); ok && actor.Kind == contract.ActorPerson {
			p.ActorFor = strings.TrimSpace(actor.Name)
		}
	}
	if action == "discard" {
		// Discard ends a whole set in one request, which is the path the
		// authoring tools use, so a call that discards goes through it rather
		// than through one command per item.
		discarder, ok := s.factory.(factoryDiscarder)
		if !ok {
			return nil, ErrFactoryUnavailable
		}
		req := FactoryDiscardRequest{RequestID: a.RequestID, Reason: a.Reason}
		for n, item := range items {
			req.Items = append(req.Items, FactoryDiscardItem{ID: item.ID, ExpectedVersion: a.Items[n].ExpectedVersion})
		}
		p.RequestID = a.RequestID
		return discarder.DiscardAuthorized(req, p)
	}
	out := make([]FactoryItem, 0, len(commands))
	replayer, _ := s.factory.(factoryReplayer)
	for n, cmd := range commands {
		if a.Items[n].ExpectedVersion != items[n].Version && replayer != nil {
			// The item has moved since the caller read it, so this is a repeat of
			// a call already journalled or a stale request. A request id this
			// journal already answered is that operation: it is answered again
			// rather than refused, because the command that produced it cannot be
			// rebuilt from an item the operation itself changed.
			if saved, ok := replayer.ItemForRequest(p.scoped(cmd.RequestID)); ok && saved.ID == items[n].ID {
				out = append(out, saved)
				continue
			}
		}
		saved, err := s.factory.CommandAuthorized(ctx, items[n].ID, cmd, p)
		if err != nil {
			return out, err
		}
		out = append(out, saved)
	}
	return out, nil
}

// factoryRouteValidator is the part of the factory service that checks a
// configuration's routes against the provider and model configuration the fleet
// serves. It is its own interface because it reaches the fleet, which the
// transport-free service interface does not.
type factoryRouteValidator interface {
	ValidateRoutes(ctx context.Context, conf FactoryConfig) error
}

// factoryToolValidateRoutes runs the route rules over the configuration each
// item of a set_route call would be left with, once per distinct
// configuration of routes: moving forty items to one model reads the model
// configuration once, not forty times.
//
// An item whose version has moved is a repeat of a call already journalled, or
// a stale one the journal answers itself, so it is not checked here — the same
// rule the admission check follows.
func (s *Server) factoryToolValidateRoutes(ctx context.Context, items []FactoryItem, commands []FactoryCommand, entries []factoryToolActItemArg) error {
	validator, ok := s.factory.(factoryRouteValidator)
	if !ok {
		return fmt.Errorf("%w: the model configuration cannot be read here", ErrFactoryUnavailable)
	}
	checked := make(map[string]bool, len(items))
	for n, item := range items {
		if item.Version != entries[n].ExpectedVersion {
			continue
		}
		candidate, named, err := factoryRouteCandidate(item, commands[n])
		if err != nil {
			return err
		}
		if !named {
			continue
		}
		key := string(candidate.ImplementerRouting) + "\x00" + string(candidate.ReviewerRouting) + "\x00" + string(candidate.FollowUpReviewerRouting)
		if checked[key] {
			continue
		}
		if err := validator.ValidateRoutes(ctx, candidate); err != nil {
			return err
		}
		checked[key] = true
	}
	return nil
}

// factoryRouteWords says which routes a selection moves and to what, as a
// person reads it in a confirmation: "reviewer ollama-cloud/glm-5.3-flash".
func factoryRouteWords(sel factoryRouteSelection) string {
	parts := []string{}
	if sel.hasImplementer {
		parts = append(parts, "implementer "+factoryRouteLabel(sel.implementer))
	}
	if sel.hasReviewer {
		parts = append(parts, "reviewer "+factoryRouteLabel(sel.reviewer))
	}
	if sel.hasFollowUpReviewer {
		parts = append(parts, "follow-up reviewer "+factoryRouteLabel(sel.followUpReviewer))
	}
	return strings.Join(parts, ", ")
}

// factoryActRefusal is why an item does not take one run control now, in the
// words the served status uses: the stop cause it is waiting on.
func factoryActRefusal(item FactoryItem, action string) string {
	message := fmt.Sprintf("item %s does not admit %s now", item.ID, action)
	if cause := factoryStopCause(item); cause != "" {
		message += fmt.Sprintf(": it stopped for %s", cause)
	} else if item.State != "" {
		message += fmt.Sprintf(": it is %s", item.State)
	}
	return message
}

// factoryActionOffered reports whether a served action list names one kind.
func factoryActionOffered(actions []string, kind string) bool {
	for _, action := range actions {
		if action == kind {
			return true
		}
	}
	return false
}

// factoryActArgsRefusal refuses the arguments that do not belong to the action,
// or that the item cannot take. It names the item's field, so a client puts the
// reason under the control it rendered.
func factoryActArgsRefusal(action string, entry factoryToolActItemArg, item FactoryItem, at int) (factoryToolFailure, bool) {
	field := func(name string) string { return fmt.Sprintf("items[%d].%s", at, name) }
	refuse := func(name, message string) (factoryToolFailure, bool) {
		return factoryToolFailure{Code: factoryCodeInvalidInput, Field: field(name), Message: message}, true
	}
	if entry.Rounds < 0 {
		return refuse("rounds", "rounds cannot be negative")
	}
	if action != "retry" && entry.Rounds != 0 {
		return refuse("rounds", "rounds is the argument a retry takes")
	}
	if entry.Merges < 0 {
		return refuse("merges", "merges cannot be negative")
	}
	if action != "retry" && entry.Merges != 0 {
		return refuse("merges", "merges is the argument a retry takes")
	}
	if action != "drop_need" && strings.TrimSpace(entry.NeedID) != "" {
		return refuse("needId", "needId is the argument a drop_need takes")
	}
	if action != "adopt_head" && strings.TrimSpace(entry.Head) != "" {
		return refuse("head", "head is the argument an adopt_head takes")
	}
	if action != "delivery_choice" && strings.TrimSpace(entry.Choice) != "" {
		return refuse("choice", "choice is the argument a delivery_choice takes")
	}
	if action != "delivery_choice" && strings.TrimSpace(entry.Brief) != "" {
		return refuse("brief", "brief is the argument a delivery_choice takes")
	}
	switch action {
	case "recover", "stop_worker":
		if len(item.Workers) == 0 {
			return refuse("itemId", "the item has no worker whose stop could be confirmed")
		}
	case "adopt_head":
		if len(item.PRs) == 0 {
			return refuse("itemId", "the item has no pull request whose head could be adopted")
		}
		// The forge remains the authority on the head; a caller that names one
		// the journal already recorded is asking for the one case the adoption
		// refuses, so it is answered here rather than after a forge call.
		if head := strings.TrimSpace(entry.Head); head != "" && item.PRs[len(item.PRs)-1].HeadSHA == head {
			return refuse("head", "the pull request already stands on the head the journal recorded")
		}
	case "delivery_choice":
		// The choice is checked here, as an adoption's head is, so a caller
		// learns of a typo before any item is read rather than from the
		// controller's refusal after the whole call was checked.
		if choice := strings.TrimSpace(entry.Choice); choice == "" {
			return refuse("choice", "the delivery choice names no choice; choose finish, new_pr or hand_over")
		} else if !factoryDeliveryChoiceKnown(choice) {
			return refuse("choice", fmt.Sprintf("%q is not a delivery choice; choose finish, new_pr or hand_over", choice))
		}
	case "drop_need":
		if need := strings.TrimSpace(entry.NeedID); need == "" && factoryDecisionNeed(item) == "" {
			return refuse("needId", "the item names no need to drop")
		}
	}
	return factoryToolFailure{}, false
}

// factoryActCommand renders one item's command for the call's action, with the
// arguments the action takes and the item supplies.
func factoryActCommand(action string, entry factoryToolActItemArg, item FactoryItem, reason, requestID string) FactoryCommand {
	cmd := FactoryCommand{
		Kind:            action,
		RequestID:       factoryActRequestID(requestID, item.ID),
		ExpectedVersion: entry.ExpectedVersion,
	}
	if item.Decision != nil {
		cmd.DecisionID = item.Decision.ID
	}
	reason = strings.TrimSpace(reason)
	switch action {
	case "retry":
		cmd.AdditionalRounds = entry.Rounds
		cmd.AdditionalMerges = entry.Merges
		cmd.Reason = factoryActReason(reason, action)
	case "adopt_head":
		// The head the person confirmed travels with the command, so the apply
		// can refuse an adoption of a head that moved between the status read
		// and the write (factory-manager design D5).
		cmd.Head = strings.TrimSpace(entry.Head)
		cmd.Reason = factoryActReason(reason, action)
	case "delivery_choice":
		// The choice and the brief travel with the command, as an adoption's
		// head does, so the apply refuses a choice the factory does not know
		// rather than the tool guessing one.
		cmd.Delivery = &FactoryDeliveryChoice{Choice: strings.TrimSpace(entry.Choice), Brief: strings.TrimSpace(entry.Brief)}
		cmd.Reason = factoryActReason(reason, action)
	case "drop_need":
		need := strings.TrimSpace(entry.NeedID)
		if need == "" {
			need = factoryDecisionNeed(item)
		}
		cmd.Queue = &FactoryQueueCommand{ItemID: need}
	case "stop_worker":
		// The factory ends the worker's runtime on the person's word and then
		// records the attestation, which names the worker and so needs no
		// argument of its own: the command carries the decision it answers and
		// the person's words. The controller refuses a worker that is busy.
		cmd.Reason = factoryActReason(reason, action)
	case "recover":
		// The attestation is a person's word that a named worker stopped, so
		// the reason names it: the controller refuses one that does not, and
		// the journal records which worker it was about. The worker is the one
		// the attestation is about — the worker the unconfirmed effect names,
		// otherwise the item's last (factoryAttestationWorker, factory-polish
		// R4).
		cmd.ConfirmPreviousWorkerStopped = true
		cmd.Reason = "The worker " + factoryAttestationWorker(item).AgentID + " has stopped"
		if reason != "" {
			cmd.Reason += ": " + reason
		}
	case "hold", "take_over", "extend_hold", "release_hold":
		cmd.Hold = &FactoryHoldCommand{
			HoldID: strings.TrimSpace(entry.HoldID), Until: entry.Until,
			For: strings.TrimSpace(entry.For), Mode: contract.FactoryReleaseMode(strings.TrimSpace(entry.Mode)),
			StopStep: entry.StopStep,
		}
		cmd.Reason = factoryActReason(reason, action)
	}
	return cmd
}

// factoryActRequestID is one item's journal identity in a call that names
// several: the call's own id and the item. A repeat of the same call replays
// each item instead of acting twice, and two calls cannot share one identity.
func factoryActRequestID(callRequestID, itemID string) string {
	return callRequestID + "/" + itemID
}

// factoryActTakeOverNeedsReceipt reports whether this call takes over a hold a
// person owns, which always needs a user-direction receipt even under the
// stored authority that would let the caller act alone (D19).
func factoryActTakeOverNeedsReceipt(items []FactoryItem, commands []FactoryCommand) bool {
	for n, cmd := range commands {
		if cmd.Kind == "take_over" && n < len(items) && items[n].Hold != nil && items[n].Hold.Owner.Kind == contract.ActorPerson {
			return true
		}
	}
	return false
}

// factoryActTargetArguments is what a user-direction receipt for one call binds
// beyond the items and their versions: the action, the caller's reason, and
// each item's own arguments in the call's order. A receipt minted for two more
// rounds is no evidence for five, nor for another head, so the arguments the
// confirmation words are the arguments the receipt covers (design D5).
func factoryActTargetArguments(action string, a factoryToolActArgs) []string {
	out := make([]string, 0, 6+6*len(a.Items))
	out = append(out, action, strings.TrimSpace(a.Reason),
		string(bytes.TrimSpace(a.ImplementerRouting)), string(bytes.TrimSpace(a.ReviewerRouting)), string(bytes.TrimSpace(a.FollowUpReviewerRouting)))
	for _, entry := range a.Items {
		out = append(out,
			strconv.Itoa(entry.Rounds),
			strconv.Itoa(entry.Merges),
			strings.TrimSpace(entry.NeedID),
			strings.TrimSpace(entry.Head),
			strings.TrimSpace(entry.Choice),
			strings.TrimSpace(entry.Brief),
		)
	}
	return out
}

// factoryActReason is the reason a run control journals, for the actions whose
// command demands one. The caller's own words are kept when it gave them; a
// call that gave none still records that the person directed this operation.
func factoryActReason(reason, action string) string {
	if reason != "" {
		return reason
	}
	return "the person directed this " + action
}

// factoryToolCommanded is one run-control call's answer: the items it acted on,
// in the call's order, each in the state the command left it.
type factoryToolCommanded struct {
	ProjectID string                     `json:"projectId"`
	Action    string                     `json:"action"`
	Items     []factoryToolCommandedItem `json:"items"`
}

// factoryToolCommandedItem is one item a run-control call moved.
type factoryToolCommandedItem struct {
	ItemID  string `json:"itemId"`
	Title   string `json:"title"`
	State   string `json:"state"`
	Version uint64 `json:"version"`
	Link    string `json:"link,omitempty"`
	// Handover is what a hold or a take over answers its owner: the branch,
	// its head and base, the pull request and the checkout line (design D4).
	Handover *contract.FactoryHoldHandover `json:"handover,omitempty"`
}

// factoryToolCommandedItemOf renders one item one call moved.
func factoryToolCommandedItemOf(link string, item FactoryItem) factoryToolCommandedItem {
	return factoryToolCommandedItem{
		ItemID: item.ID, Title: item.Title, State: item.State, Version: item.Version, Link: link,
	}
}

// factoryToolQueueCommand runs one queue command for an item of the client's
// project. Every item the command names — the item itself and the neighbour or
// edges beside it — has to be one this project holds: the command's own queue
// ordering spans the whole journal, so the project's scope is checked here,
// where it can be answered without naming anything the client may not see.
//
// The command is authorized and committed under the same policy lock every
// other mutation takes, so a grant that is revoked between the check and the
// append lands entirely before or entirely after it.
func (s *Server) factoryToolQueueCommand(r *http.Request, c MCPClient, itemID, projectID string, cmd FactoryCommand, named ...string) (FactoryItem, error) {
	root, err := s.factoryToolMutationRoot(projectID)
	if err != nil {
		return FactoryItem{}, err
	}
	item, err := s.factoryToolActionable(itemID, root)
	if err != nil {
		return FactoryItem{}, err
	}
	for _, other := range named {
		if err := s.factoryToolProjectItem(other, root); err != nil {
			return FactoryItem{}, err
		}
	}
	return s.withAuthorizedToolMutation(c, projectID, item.RepoID, factoryCapabilityEditDraft, cmd.RequestID, "",
		func(p factoryPrincipal) (FactoryItem, error) {
			// Only this project's items are reachable, and the journal is read
			// under the same lock the command commits under.
			if err := s.factoryToolOwned(itemID, root); err != nil {
				return FactoryItem{}, err
			}
			p.RequestID = cmd.RequestID
			return s.factory.CommandAuthorized(r.Context(), itemID, cmd, p)
		})
}

// factoryToolProjectItem refuses one item a queue command names when this
// journal holds it in another project. An id the journal does not hold at all
// is left to the command's own rules, which answer it with the reason a client
// can act on; an id that exists elsewhere is not found, because this project is
// the whole of what the client may see.
func (s *Server) factoryToolProjectItem(itemID, root string) error {
	if strings.TrimSpace(itemID) == "" {
		return nil
	}
	item, err := s.factory.Get(itemID)
	if err != nil {
		return nil
	}
	if item.ProjectRoot != root {
		return ErrFactoryNotFound
	}
	return nil
}

// factoryToolRuleFailure answers a queue command's refusal. The queue commands
// state why they refused — the item has started, the need would make a cycle,
// the neighbour is not in the queue — and that reason is composed from what the
// caller sent, so it is the answer a client can act on: a rejected argument
// rather than the fixed conflict an unstated refusal gets. A refusal with no
// reason of its own, such as a stale version, keeps the answer every other tool
// gives it.
func factoryToolRuleFailure(err error) factoryToolFailure {
	if stale := (*factoryStaleError)(nil); errors.As(err, &stale) {
		return factoryFailureOf(err)
	}
	for _, stated := range []error{ErrFactoryConflict, errFactoryInput} {
		if !errors.Is(err, stated) {
			continue
		}
		if reason := strings.TrimPrefix(err.Error(), stated.Error()+": "); reason != err.Error() {
			return factoryToolFailure{Code: factoryCodeInvalidInput, Message: reason}
		}
	}
	return factoryFailureOf(err)
}

// factoryToolQueueItem renders one item's place in the queue.
func (s *Server) factoryToolQueueItem(entry FactoryQueueEntry, item FactoryItem) factoryToolQueueItem {
	priority, effective := factoryToolPriorityTiers(entry.Priority, entry.EffectivePriority)
	return factoryToolQueueItem{
		ItemID: item.ID, Title: item.Title, State: item.State, Stage: item.Stage,
		Version: item.Version, Rank: entry.Rank, Lane: entry.Lane,
		Waiting: entry.Waiting, On: entry.On, OnPaths: entry.OnPaths,
		Provider: entry.Provider, Until: entry.Until, Ask: entry.Ask,
		Needs:             s.factoryToolNeeds(item),
		Submission:        item.Submission,
		Priority:          priority,
		EffectivePriority: effective,
		InheritedFrom:     entry.InheritedFrom,
		Link:              s.factoryToolLink(item.ID),
	}
}

// factoryToolRevisionRoot resolves the project a plan-revision read names and
// requires both the read and the assessment capability. A client holding one
// but not the other is told nothing about the project rather than shown an
// empty list.
func (s *Server) factoryToolRevisionRoot(clientID, projectID string) (string, error) {
	root, err := s.factoryToolRoot(clientID, projectID)
	if err != nil {
		return "", err
	}
	state, err := s.factoryAuth.grantState(clientID, projectID)
	if err != nil || !s.factoryAuth.grantAllows(state.Grant, factoryCapabilityAssessPlanChanges) {
		return "", errFactoryDenied
	}
	return root, nil
}

// factoryToolRevisionAssignment projects the assignment one claim returned:
// the journal's candidate and base, the approved revision it was written
// against, and the work running now. Nothing here is client supplied.
func factoryToolRevisionAssignment(projectID string, i FactoryItem, proposalID string) (factoryToolRevisionAssignmentView, error) {
	for n := range i.Proposals {
		p := i.Proposals[n]
		if p.ID != proposalID {
			continue
		}
		view := factoryToolRevisionAssignmentView{
			ProjectID: projectID, ItemID: i.ID, ItemVersion: i.Version,
			ProposalID: p.ID, ProposalVersion: p.Version, AttemptID: p.AssessmentAttemptID,
			BaseRevision: p.BaseRevision, CandidateHash: p.CandidateHash,
			ApprovedPlan: "", ApprovedSpec: "", ProposedPlan: p.Plan, ProposedSpec: p.Spec,
		}
		if len(i.Approvals) > 0 {
			active := i.Approvals[len(i.Approvals)-1]
			view.ApprovedPlan, view.ApprovedSpec = active.Plan, active.Spec
		}
		if e := factoryLastEffect(i); e != nil {
			view.EffectID = e.ID
		}
		for w := len(i.Workers) - 1; w >= 0; w-- {
			if !i.Workers[w].Parked {
				view.WorkerID = i.Workers[w].AgentID
				break
			}
		}
		return view, nil
	}
	return factoryToolRevisionAssignmentView{}, ErrFactoryNotFound
}

// factoryToolRevisionAssessed projects the result of one delivered assessment.
func factoryToolRevisionAssessed(projectID, link string, i FactoryItem, proposalID string) factoryToolRevisionAssessedView {
	view := factoryToolRevisionAssessedView{ProjectID: projectID, ItemID: i.ID, ItemVersion: i.Version, ProposalID: proposalID, Link: link}
	for n := range i.Proposals {
		p := i.Proposals[n]
		if p.ID != proposalID {
			continue
		}
		view.ProposalVersion = p.Version
		view.Status = p.Status
		view.AssessmentState = p.AssessmentState
		view.AttemptID = p.AssessmentAttemptID
		view.Routing = p.Routing
		view.Authority = p.Authority
		view.PauseState = p.PauseState
		if a := p.Assessment; a != nil {
			view.Classification = a.Classification
			view.Recommendation = a.Recommendation
			view.Strategy = a.Strategy
			view.Reason = factoryToolClip(a.Reason, factoryToolTextLimit)
			view.AssessorID = a.AssessorID
			view.AffectedEffectID = a.AffectedEffectID
			view.AffectedWorkerID = a.AffectedWorkerID
		}
		break
	}
	return view
}

// factoryToolRoot resolves the project a read names and checks the read
// capability that gates it. An unknown project and a project this client holds
// nothing on are one answer, and no root leaves this function.
func (s *Server) factoryToolRoot(clientID, projectID string) (string, error) {
	if strings.TrimSpace(projectID) == "" {
		return "", errFactoryToolInput
	}
	if s.factoryAuth == nil || s.fleet == nil || s.fleet.ws == nil {
		return "", ErrFactoryUnavailable
	}
	state, err := s.factoryAuth.grantState(clientID, projectID)
	if err != nil || !s.factoryAuth.grantAllows(state.Grant, factoryCapabilityRead) {
		return "", errFactoryDenied
	}
	root, ok := s.fleet.ws.ProjectRootByID(projectID)
	if !ok {
		return "", errFactoryDenied
	}
	return root, nil
}

// factoryToolMutationRoot resolves the project a mutation names. The write
// capability is checked under the policy lock at the append itself; only the
// mapping is read here, because the project root a draft is stored against is
// resolved server-side and never supplied by the client.
func (s *Server) factoryToolMutationRoot(projectID string) (string, error) {
	if strings.TrimSpace(projectID) == "" {
		return "", errFactoryToolInput
	}
	if s.fleet == nil || s.fleet.ws == nil {
		return "", ErrFactoryUnavailable
	}
	root, ok := s.fleet.ws.ProjectRootByID(projectID)
	if !ok {
		return "", errFactoryDenied
	}
	return root, nil
}

// factoryToolProposal assembles the draft a create or update proposes, edges
// included: they ride the same FactoryCreate the store checks and writes. The
// sources are request options the same record carries, so the bridge reads them
// once, outside the policy lock, exactly as it reads the text.
func (s *Server) factoryToolProposal(projectID, requestID, title, plan, spec, priority string, planSource, specSource *FactorySourceRef, rawConfig json.RawMessage, needs, notAlongside []string, criteria []FactoryAcceptanceCriterion, pictures []FactoryPictureUpload) (FactoryCreate, error) {
	root, err := s.factoryToolMutationRoot(projectID)
	if err != nil {
		return FactoryCreate{}, err
	}
	// The tier is validated here, outside the policy lock, and stored sparsely
	// exactly as the store stores it: an unknown value is a refused argument
	// naming its field rather than a tier coerced to a neighbour (queue
	// priority design D1).
	normalizedPriority, _, err := factoryNormalizePriority(priority)
	if err != nil {
		return FactoryCreate{}, factoryInputRefusal("priority", err.Error())
	}
	config, err := decodeFactoryToolConfig(rawConfig)
	if err != nil {
		return FactoryCreate{}, err
	}
	config.ProjectRoot = root
	return FactoryCreate{
		RequestID: requestID, Title: title, Plan: plan, Spec: spec, Config: config,
		Priority:   normalizedPriority,
		PlanSource: planSource, SpecSource: specSource,
		Needs: needs, NotAlongside: notAlongside,
		AcceptanceCriteria: criteria,
		PictureUploads:     pictures,
	}, nil
}

// factoryToolCheckEdges answers a draft's edges before the store does. The store
// checks them again under its own lock with every item visible, and that check
// is what admits them; this one only decides how a refusal is reported. An edge
// the journal cannot carry is a rejected argument to this tool, so it answers
// invalid_input rather than the conflict the store's ErrFactoryConflict would
// map to — and, like every other rejection, it names no item.
//
// self carries the repository the draft belongs to and, for a replacement, the
// id being edited, so a need may not be the item itself and no cycle may close.
// The view is this bridge's journal, read outside the lock: a write racing this
// check cannot slip an invalid edge in, because the store rechecks.
func (s *Server) factoryToolCheckEdges(self FactoryItem, needs, notAlongside []string) error {
	if len(needs) == 0 && len(notAlongside) == 0 {
		return nil
	}
	held := map[string]FactoryItem{}
	if s.factory != nil {
		// Every item the journal holds, discarded ones included: this check's
		// job is to word a refusal, and an edge to a discarded item must say the
		// item was discarded rather than that this factory does not hold it
		// (spec 1 D4).
		items := s.factory.List()
		if reader, ok := s.factory.(factoryListAllReader); ok {
			items = reader.ListAll()
		}
		for _, item := range items {
			held[item.ID] = item
		}
	}
	view := func(id string) (FactoryItem, bool) {
		item, ok := held[id]
		return item, ok
	}
	if err := factoryCheckEdges(view, self, needs, notAlongside); err != nil {
		return errFactoryToolInput
	}
	return nil
}

// factoryToolDryRunDraft answers a dry run of one create or replacement: the
// capability it would be admitted under, the backlog entry it would start, the
// resolved configuration with each field's source, the edges, and — for a
// replacement — the state and version checks the store makes. It writes
// nothing, so the request id can be sent again for real.
//
// itemID names the draft a replacement edits and is "" for a create;
// expectedVersion is that replacement's version.
func (s *Server) factoryToolDryRunDraft(w http.ResponseWriter, id json.RawMessage, c MCPClient, projectID, capability string, req FactoryCreate, requestID, backlogEntryID, itemID string, expectedVersion uint64) {
	// A dry run needs the same capability the real call does: it can reveal
	// whether a repository, workspace or model is usable, and that is the same
	// information the real call reveals (spec 2 D3).
	if err := s.factoryToolDryRunCapability(c, projectID, req.Config.RepoID, capability); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	if itemID != "" {
		// Only this project's items are reachable, exactly as the real
		// replacement checks before it prepares anything.
		if err := s.factoryToolOwned(itemID, req.Config.ProjectRoot); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
	}
	if err := s.factoryToolDryRunBacklog(req.Config.ProjectRoot, backlogEntryID, itemID); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	dry, ok := s.factory.(factoryDryRunAPI)
	if !ok {
		writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
		return
	}
	journal, err := s.factoryToolJournalRequestID(c, projectID, requestID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	var replace *factoryDryRunReplace
	if itemID != "" {
		replace = &factoryDryRunReplace{ItemID: itemID, ExpectedVersion: expectedVersion}
	}
	result, err := dry.DryRunDraft(req, journal, replace, s.factoryToolDryRunPrincipal(c, projectID, capability, requestID))
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, result)
}

// factoryToolDryRunCapability checks the capability a create or replacement is
// admitted under, for whichever principal this client is, without the policy
// lock and without writing anything. It is the read-only half of
// withAuthorizedToolMutation: a dry run holds no lock because it appends
// nothing, and it must not be a weaker check than the real call.
func (s *Server) factoryToolDryRunCapability(c MCPClient, projectID, repoID, capability string) error {
	if binding, ok := s.marshalBindingFor(c.ID); ok {
		binding, ok = s.marshalBindingIn(binding, projectID)
		if !ok {
			return errFactoryDenied
		}
		return s.factoryAuth.AuthorizeMarshalCapability(binding, repoID, capability)
	}
	return s.factoryAuth.AuthorizeCapability(c.ID, projectID, repoID, capability)
}

// factoryToolDryRunBacklog checks the backlog entry a create or replacement
// would start, without starting it: the same read the real call makes before
// anything is written, so a dry run refuses an entry the real call would.
//
// A replacement may already have started the entry it names — that is a repeat
// of the replacement, which the real call replays — so an entry started by this
// very item is not a refusal.
func (s *Server) factoryToolDryRunBacklog(root, entryID, itemID string) error {
	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		return nil
	}
	if s.fleet == nil {
		return ErrFactoryUnavailable
	}
	store := s.fleet.backlogStore()
	if store == nil {
		return ErrFactoryUnavailable
	}
	_, err := s.factoryToolStartBacklog(store, root, entryID)
	if err == nil || itemID == "" {
		return err
	}
	current, getErr := store.Get(entryID)
	if getErr != nil || current.ProjectRoot != root || current.Started == nil || current.Started.ItemID != itemID {
		return err
	}
	return nil
}

// factoryToolJournalRequestID answers the journal request identity a create or
// replacement by this client would take, so a dry run asks about exactly the
// request the real call would make: the principal-scoped id that
// CreateDraftAuthorized and ReplaceDraftAuthorized hash.
func (s *Server) factoryToolJournalRequestID(c MCPClient, projectID, requestID string) (string, error) {
	if binding, ok := s.marshalBindingFor(c.ID); ok {
		binding, ok = s.marshalBindingIn(binding, projectID)
		if !ok {
			return "", errFactoryDenied
		}
		return marshalScopedRequestID(binding.InstanceID, binding.ProjectID, binding.SessionID, binding.WorkerID, requestID), nil
	}
	return factoryScopedRequestID(c.ID, requestID), nil
}

// factoryToolRead resolves one item the calling client may read.
func (s *Server) factoryToolRead(clientID, projectID, root, itemID string) (FactoryItem, error) {
	if strings.TrimSpace(itemID) == "" {
		return FactoryItem{}, errFactoryToolInput
	}
	item, err := s.factory.Get(itemID)
	if err != nil {
		return FactoryItem{}, err
	}
	if item.ProjectRoot != root {
		return FactoryItem{}, ErrFactoryNotFound
	}
	if err := s.authorizeToolRead(clientID, projectID, item.RepoID); err != nil {
		return FactoryItem{}, err
	}
	return item, nil
}

// factoryToolActionable resolves one item a mutation names, before the lock.
func (s *Server) factoryToolActionable(itemID, root string) (FactoryItem, error) {
	if strings.TrimSpace(itemID) == "" {
		return FactoryItem{}, errFactoryToolInput
	}
	item, err := s.factory.Get(itemID)
	if err != nil {
		return FactoryItem{}, err
	}
	if item.ProjectRoot != root {
		return FactoryItem{}, ErrFactoryNotFound
	}
	return item, nil
}

// factoryToolOwned reports whether itemID names an item of the authorized
// project. A missing item and another project's item are the same answer, so
// an item id can never be used to learn what else this bridge holds.
func (s *Server) factoryToolOwned(itemID, root string) error {
	item, err := s.factory.Get(itemID)
	if err != nil || item.ProjectRoot != root {
		return ErrFactoryNotFound
	}
	return nil
}

// factoryToolPrincipal is the server-authenticated identity of one MCP call.
// The request id it carries is the caller's own; the service scopes it into
// the journal namespace itself.
func factoryToolPrincipal(clientID, projectID, action, requestID, authority string) factoryPrincipal {
	return factoryPrincipal{ClientID: clientID, ProjectID: projectID, Action: action, RequestID: requestID, Authority: authority}
}

// factoryToolDryRunPrincipal is the principal a dry run would be journalled
// under, so a replacement's hold gate answers the same question the real call
// does. It reads the identity and grants no capability: the dry run's own
// capability check has already run.
func (s *Server) factoryToolDryRunPrincipal(c MCPClient, projectID, capability, requestID string) *factoryPrincipal {
	if binding, ok := s.marshalBindingFor(c.ID); ok {
		binding, ok = s.marshalBindingIn(binding, projectID)
		if !ok {
			return nil
		}
		status, err := s.factoryAuth.marshalStatus(binding)
		if err != nil {
			return nil
		}
		p := binding.principal(capability, status.Access)
		p.RequestID = requestID
		return &p
	}
	p := factoryToolPrincipal(c.ID, projectID, capability, requestID, "")
	return &p
}

// factoryToolJournalRequest is the journal request identity this call's request
// will take, derived the way withAuthorizedToolMutation derives it: a client's
// own identity, or the instance, project, session and worker a verified
// built-in session was bound to. It answers "" when the call cannot be scoped —
// another project than the binding's — so a caller never asks about a request
// this session could not have made.
//
// The scoping rule lives in factoryToolJournalRequestID, which a dry run asks
// with; this is that answer with a caller that has nobody to refuse to.
func (s *Server) factoryToolJournalRequest(c MCPClient, projectID, requestID string) string {
	if strings.TrimSpace(requestID) == "" {
		return ""
	}
	id, err := s.factoryToolJournalRequestID(c, projectID, requestID)
	if err != nil {
		return ""
	}
	return id
}

// factoryToolSpentItem answers the item one of this call's requests already
// committed, before anything is prepared.
//
// A request that committed is replayed by what it sent (spec 4 D3), so a retry
// must not read its sources again: a branch deleted, a file removed or a forge
// unreachable since the first call would otherwise turn a retry into a refusal
// instead of the item the first call made. It reads the journal and nothing
// else, and a service that cannot answer it — a transport serving only the
// journal routes — reports no spent request, leaving the store's own replay to
// answer the retry as it always has.
func (s *Server) factoryToolSpentItem(c MCPClient, projectID, requestID string) (FactoryItem, bool) {
	reader, ok := s.factory.(interface {
		priorRequestItem(string) (string, bool)
	})
	if !ok {
		return FactoryItem{}, false
	}
	scoped := s.factoryToolJournalRequest(c, projectID, requestID)
	if scoped == "" {
		return FactoryItem{}, false
	}
	id, used := reader.priorRequestItem(scoped)
	if !used || id == "" {
		return FactoryItem{}, false
	}
	item, err := s.factory.Get(id)
	if err != nil {
		return FactoryItem{}, false
	}
	return item, true
}

// factoryToolSpentJournal reports whether a journal request id already
// committed, for a caller that has nothing to answer with but the fact — one
// plan of a submission, whose drafts the store replays itself. The id is taken
// as the journal holds it, so a caller that derives its own must derive it the
// way the store does.
func (s *Server) factoryToolSpentJournal(request string) bool {
	reader, ok := s.factory.(interface {
		priorRequestItem(string) (string, bool)
	})
	if !ok || request == "" {
		return false
	}
	_, used := reader.priorRequestItem(request)
	return used
}

// factoryFloorLink is the Studio link that opens one work item on the Floor
// (factory-manager design D10): `/floor?item=<id>`, or `/floor?item=<host>/<id>`
// for another host.
//
// It is the same string the Studio's `Place.floorWithItem`/`Place.floorItem`
// build and read — one link format with a test on each side of it, pinned
// against a shared fixture — so "every item Marshal mentions is a link that
// opens it on the Floor" is a property of the format rather than of two
// writers agreeing by hand.
//
// The value is one query value, encoded once: the Studio splits the decoded
// value at its first slash, so the host and the id stay separable for an id the
// journal mints (hex, with no slash of its own).
func factoryFloorLink(host, id string) string {
	value := id
	if host != "" && host != occurrenceLocalHost {
		value = host + "/" + id
	}
	return "/floor?" + factoryFloorLinkItemKey + "=" + url.QueryEscape(value)
}

// factoryFloorLinkItemKey is the query key a Floor link names its item under,
// which is the Studio's linkItemKey.
const factoryFloorLinkItemKey = "item"

// factoryToolLink is the Studio URL for one item: the Floor link, on the
// operator's view of this same bridge, and it names nothing on disk.
func (s *Server) factoryToolLink(itemID string) string {
	return s.publicURL(factoryFloorLink("", itemID))
}

// factoryToolItemSummary is the list view of one item: no plan, no
// specification and no configuration, because a list is a navigation surface.
type factoryToolItemSummary struct {
	ItemID    string    `json:"itemId"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	Stage     string    `json:"stage,omitempty"`
	Version   uint64    `json:"version"`
	RepoID    string    `json:"repoId"`
	Branch    string    `json:"branch,omitempty"`
	UpdatedAt time.Time `json:"updatedAt"`
	// Rank is where the item sits in its project's queue, and Submission is the
	// submission it was created by. Both are absent where they do not apply — a
	// draft holds no rank yet, and an item created one at a time carries no
	// submission — so an item that has neither reads as it always did.
	Rank       string                         `json:"rank,omitempty"`
	Submission *contract.FactorySubmissionRef `json:"submission,omitempty"`
	// Priority, EffectivePriority and InheritedFrom are the item's own tier,
	// the tier the scheduler uses, and the root donor that raises it when a
	// dependent it needs runs at a higher tier (queue priority design D2, D7).
	// Both tiers are canonical, and inheritedFrom is absent when nothing
	// raised the item.
	Priority          string `json:"priority"`
	EffectivePriority string `json:"effectivePriority"`
	InheritedFrom     string `json:"inheritedFrom,omitempty"`
	Link              string `json:"link"`
}

// factoryToolStatusView is the compact status of one item: the stop card as
// the bridge serves it. Detail carries the whole served status when the caller
// asked for it, so the long fields — the checkout head, the unpushed count, the
// forge's mergeability — are read only by a conversation that needs them
// (factory-manager design D3).
//
// WaitingSince is a pointer so an item that has never waited omits the field:
// encoding/json does not apply omitempty to a zero time.Time, and a served
// zero instant would read as a wait that began in year one.
type factoryToolStatusView struct {
	ItemID           string     `json:"itemId"`
	Title            string     `json:"title"`
	State            string     `json:"state"`
	WaitingOn        string     `json:"waitingOn,omitempty"`
	WaitingItems     []string   `json:"waitingItems,omitempty"`
	WaitingSince     *time.Time `json:"waitingSince,omitempty"`
	Cause            string     `json:"cause,omitempty"`
	Next             string     `json:"next,omitempty"`
	RetryNeedsRounds bool       `json:"retryNeedsRounds"`
	WorkerRole       string     `json:"workerRole,omitempty"`
	WorkerState      string     `json:"workerState,omitempty"`
	Link             string     `json:"link"`
	// Actions is what the item admits now, always served: it is what a caller
	// acts on, so it is not a long field a conversation has to ask twice for
	// (factory-manager design D3, D4). Detail repeats it inside the whole
	// served status.
	Actions []string `json:"actions,omitempty"`
	// Priority, EffectivePriority and InheritedFrom are the item's own tier,
	// the tier the scheduler uses, and the root donor that raises it when a
	// dependent it needs runs at a higher tier (queue priority design D2, D7).
	// They are served straight from the item's status, so the stop card and
	// the queue can never disagree.
	Priority          string `json:"priority"`
	EffectivePriority string `json:"effectivePriority"`
	InheritedFrom     string `json:"inheritedFrom,omitempty"`
	// Detail is the whole served status, present only when the caller asked
	// for it.
	Detail *FactoryItemStatus `json:"detail,omitempty"`
}

// factoryToolActivityEntry is one history entry as a fact: when it was written,
// the journal's kind, the bridge's own message, and what the entry names.
// Nothing here is a sentence the bridge composed for a screen.
type factoryToolActivityEntry struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Message string    `json:"message"`
	// The effect the entry names, when it names one.
	EffectKind   string `json:"effectKind,omitempty"`
	EffectRole   string `json:"effectRole,omitempty"`
	EffectStatus string `json:"effectStatus,omitempty"`
	// EffectCheckpoint is the WIP checkpoint head a stalled effect recorded,
	// when it has one, so factory_changes shows the work preserved.
	EffectCheckpoint string `json:"effectCheckpoint,omitempty"`
	// DecisionKind is the kind of the decision the entry journals, when it
	// journals one.
	DecisionKind string `json:"decisionKind,omitempty"`
}

// factoryToolTranscriptView is the tail of one worker's transcript, with the
// state the read answered and what a caller needs to place it.
type factoryToolTranscriptView struct {
	ProjectID string `json:"projectId"`
	ItemID    string `json:"itemId"`
	Title     string `json:"title"`
	Worker    string `json:"worker,omitempty"`
	Role      string `json:"role,omitempty"`
	// State is the read's own: live, parked or unavailable.
	State  string `json:"state,omitempty"`
	Reason string `json:"reason,omitempty"`
	ReadAt string `json:"readAt,omitempty"`
	// Turns is how many turns the tail holds after it was cut.
	Turns int `json:"turns"`
	// Stack is the cut tail, for a read that answered one.
	Stack *contract.StackSnapshot `json:"stack,omitempty"`
	// Note is the bridge's words for an item there is nothing to read for.
	Note string `json:"note,omitempty"`
	Link string `json:"link"`
}

// factoryToolDecisionView is the get view of the open decision. The question
// and the reason are worker- and runtime-authored text, so they are bounded
// like every other string this surface reports. Choices are already trimmed and
// bounded by the report's own cleaning, so an MCP client sees the same labels
// the Studio draws (factory-question-choices C7).
type factoryToolDecisionView struct {
	ID        string          `json:"id"`
	Kind      string          `json:"kind"`
	Question  string          `json:"question"`
	Reason    string          `json:"reason"`
	Choices   []FactoryChoice `json:"choices,omitempty"`
	EffectID  string          `json:"effectId,omitempty"`
	CreatedAt time.Time       `json:"createdAt"`
}

// factoryToolDraftView is a stored draft with the server-resolved project root
// removed: it is a host path, and it is not the client's to see.
type factoryToolDraftView struct {
	Title  string        `json:"title"`
	Plan   string        `json:"plan"`
	Spec   string        `json:"spec"`
	Config FactoryConfig `json:"config"`
	// Priority is the tier the draft is authored at (queue priority design
	// D7), stored sparsely: a draft authored at normal omits it.
	Priority string `json:"priority,omitempty"`
}

// factoryToolPRView is the part of a pull request a client acts on.
type factoryToolPRView struct {
	Number int    `json:"number"`
	URL    string `json:"url,omitempty"`
	State  string `json:"state,omitempty"`
	Draft  bool   `json:"draft"`
}

// factoryToolOutcomeView is the latest settled outcome, summarised: the error
// text a failed effect carries can name hosts and endpoints, so it is not
// projected.
type factoryToolOutcomeView struct {
	EffectID   string             `json:"effectId"`
	StopReason string             `json:"stopReason,omitempty"`
	Confirmed  bool               `json:"confirmed"`
	HeadSHA    string             `json:"headSha,omitempty"`
	PR         *factoryToolPRView `json:"pr,omitempty"`
	Outcome    string             `json:"outcome,omitempty"`
	Summary    string             `json:"summary,omitempty"`
	Question   string             `json:"question,omitempty"`
	Reason     string             `json:"reason,omitempty"`
}

// factoryToolDetail is the get view of one item.
type factoryToolDetail struct {
	ProjectID string               `json:"projectId"`
	ItemID    string               `json:"itemId"`
	Title     string               `json:"title"`
	State     string               `json:"state"`
	Stage     string               `json:"stage,omitempty"`
	Version   uint64               `json:"version"`
	RepoID    string               `json:"repoId"`
	Branch    string               `json:"branch,omitempty"`
	Approvals int                  `json:"approvals"`
	CreatedAt time.Time            `json:"createdAt"`
	UpdatedAt time.Time            `json:"updatedAt"`
	Draft     factoryToolDraftView `json:"draft"`
	// Rank is where the item sits in its project's queue, and Submission is the
	// submission it came from. Both are absent where they do not apply, so an
	// item that has neither reads exactly as it always did.
	Rank       string                         `json:"rank,omitempty"`
	Submission *contract.FactorySubmissionRef `json:"submission,omitempty"`
	// Priority, EffectivePriority and InheritedFrom are the item's own tier,
	// the tier the scheduler uses, and the root donor that raises it when a
	// dependent it needs runs at a higher tier (queue priority design D2, D7).
	Priority          string `json:"priority"`
	EffectivePriority string `json:"effectivePriority"`
	InheritedFrom     string `json:"inheritedFrom,omitempty"`
	// Needs carries each need's id with the state derived from the item it
	// names, and NotAlongside the ids this item never runs beside. Both are
	// absent on an item with none, so a draft with no edges reads exactly as
	// it always did.
	Needs        []factoryToolNeedView    `json:"needs,omitempty"`
	NotAlongside []string                 `json:"notAlongside,omitempty"`
	Decision     *factoryToolDecisionView `json:"decision,omitempty"`
	Outcome      *factoryToolOutcomeView  `json:"outcome,omitempty"`
	History      []FactoryEvent           `json:"history"`
	// Completion is what the item's delivery pull request and its merge batch
	// say, so a client sees a merge that failed and a pull request that
	// conflicts without reading the journal. Conflict is present while the
	// delivery pull request conflicts with its base and the factory has not
	// finished answering it: "repairing" when the factory is resolving it on
	// its own, "needs_you" when a person has to act.
	Completion *factoryToolCompletionView `json:"completion,omitempty"`
	Conflict   *factoryToolConflictView   `json:"conflict,omitempty"`
	// Held is present while the daemon is being updated and the item's next
	// step is journalled but has not started: the item is waiting, not running,
	// and the new daemon starts the step. It is absent otherwise.
	Held *factoryToolHeldView `json:"held,omitempty"`
	// EffectiveRouting is both of the item's routes in the shape the tools take
	// — {model, thinking} — resolved from whatever shape the item stored. It is
	// computed on read and never journalled, so an older item's route can be
	// sent back as it is. It is absent only when the item has no routes at all.
	EffectiveRouting *FactoryEffectiveRouting `json:"effectiveRouting,omitempty"`
	Link             string                   `json:"link"`
}

// factoryToolHeldView says that a daemon update holds an item's next step.
type factoryToolHeldView struct {
	Reason  string `json:"reason"`
	Step    string `json:"step"`
	DrainID string `json:"drainId,omitempty"`
	Message string `json:"message"`
}

// factoryToolCompletionView is the part of an item's completion a client acts
// on: the forge's last word on merging the delivery pull request and the merge
// batch the person authorized.
type factoryToolCompletionView struct {
	Status    string                `json:"status,omitempty"`
	Mergeable string                `json:"mergeable,omitempty"`
	Batch     *factoryToolBatchView `json:"batch,omitempty"`
}

// factoryToolBatchView is one merge batch: its state and each step's result,
// which is where a merge the forge refused says why.
type factoryToolBatchView struct {
	State string                `json:"state"`
	Steps []factoryToolStepView `json:"steps"`
}

type factoryToolStepView struct {
	Number int    `json:"number"`
	State  string `json:"state"`
	Result string `json:"result,omitempty"`
}

// factoryToolConflictView names a conflict with the base and who has it.
type factoryToolConflictView struct {
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// factoryToolNeedView is one need as a client reads it: the item it names and
// the state that item gives it — ready, merged, waiting or failed.
type factoryToolNeedView struct {
	ItemID string `json:"itemId"`
	State  string `json:"state"`
}

// factoryToolQueueItem is one item's place in a project's queue as a client
// reads it: the rank the queue orders it by, whether it holds a lane, the first
// reason it waits — with the items that reason names — the needs it was
// approved against with their derived states, and the submission it came from.
// It repeats the item's identity and state because a queue is read on its own,
// without a factory_list beside it.
type factoryToolQueueItem struct {
	ItemID     string                         `json:"itemId"`
	Title      string                         `json:"title"`
	State      string                         `json:"state"`
	Stage      string                         `json:"stage,omitempty"`
	Version    uint64                         `json:"version"`
	Rank       string                         `json:"rank,omitempty"`
	Lane       bool                           `json:"lane"`
	Waiting    string                         `json:"waiting,omitempty"`
	On         []string                       `json:"on,omitempty"`
	OnPaths    []string                       `json:"onPaths,omitempty"`
	Provider   string                         `json:"provider,omitempty"`
	Until      *time.Time                     `json:"until,omitempty"`
	Ask        *contract.FactoryWorkerAsk     `json:"ask,omitempty"`
	Needs      []factoryToolNeedView          `json:"needs,omitempty"`
	Submission *contract.FactorySubmissionRef `json:"submission,omitempty"`
	// Priority, EffectivePriority and InheritedFrom are the item's own tier,
	// the tier the scheduler uses, and the root donor that raises it when a
	// dependent it needs runs at a higher tier (queue priority design D2,
	// D7), served straight from the queue entry the queue orders by.
	Priority          string `json:"priority"`
	EffectivePriority string `json:"effectivePriority"`
	InheritedFrom     string `json:"inheritedFrom,omitempty"`
	Link              string `json:"link"`
}

// factoryToolQueueStoredView is the result of a queue edit: the item as stored,
// the rank the queue now orders it by, and the edges it carries — what the
// caller needs to read to know where its move landed and what it now holds.
type factoryToolQueueStoredView struct {
	ProjectID    string                         `json:"projectId"`
	ItemID       string                         `json:"itemId"`
	Title        string                         `json:"title"`
	State        string                         `json:"state"`
	Stage        string                         `json:"stage,omitempty"`
	Version      uint64                         `json:"version"`
	Rank         string                         `json:"rank,omitempty"`
	Needs        []factoryToolNeedView          `json:"needs,omitempty"`
	NotAlongside []string                       `json:"notAlongside,omitempty"`
	Submission   *contract.FactorySubmissionRef `json:"submission,omitempty"`
	// Priority, EffectivePriority and InheritedFrom are what the edit left:
	// a cross-tier rank moves the item's own tier, and set_edges can change
	// the effective tier a dependent raises it to (queue priority design
	// D2, D4, D7).
	Priority          string `json:"priority"`
	EffectivePriority string `json:"effectivePriority"`
	InheritedFrom     string `json:"inheritedFrom,omitempty"`
	Link              string `json:"link"`
}

// factoryToolStoredItem is the result of a mutation: what was stored, its id
// and version, and where the operator can look at it.
//
// Refreshed is present only on an update that asked for its sources to be
// re-read: it names each field whose file moved, with the commit the draft
// recorded and the commit it now reads.
type factoryToolStoredItem struct {
	ProjectID string               `json:"projectId"`
	ItemID    string               `json:"itemId"`
	Title     string               `json:"title"`
	State     string               `json:"state"`
	Stage     string               `json:"stage,omitempty"`
	Version   uint64               `json:"version"`
	Draft     factoryToolDraftView `json:"draft"`
	Link      string               `json:"link"`
	// Priority is the item's own tier as stored (queue priority design D7),
	// sparse like the draft's: normal omits it.
	Priority string `json:"priority,omitempty"`
	// The four digest members are flattened beside the item, not nested under
	// it: the answer says what was stored about the text without repeating it,
	// so a client checks the plan and spec it meant to send (spec 2 D4).
	FactoryContentDigest
	Refreshed []FactorySourceRefresh `json:"refreshed,omitempty"`
	// PlanCheck is which names the stored plan has that its target branch
	// does not; absent when the check could not run.
	PlanCheck *contract.FactoryPlanCheck `json:"planCheck,omitempty"`
}

// factoryToolPlanCheck is the stored draft's plan check, or nil when it could
// not run: the draft is already written, so a check that fails says nothing.
func (s *Server) factoryToolPlanCheck(item FactoryItem) *contract.FactoryPlanCheck {
	api, ok := s.factory.(*factoryAPI)
	if !ok || item.State != "draft" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	check, err := api.PlanCheck(ctx, item)
	if err != nil {
		slog.Default().Warn("webbridge: factory plan check", "item", item.ID, "err", err)
		return nil
	}
	return &check
}

// factoryToolSummary renders the list view of one item.
func (s *Server) factoryToolSummary(item FactoryItem, eff map[string]factoryEffectivePriority) factoryToolItemSummary {
	derived, ok := eff[item.ID]
	priority, effective := factoryToolPriorityTiers(item.Priority, derived.Effective)
	summary := factoryToolItemSummary{
		ItemID: item.ID, Title: item.Title, State: item.State, Stage: item.Stage,
		Version: item.Version, RepoID: item.RepoID, Branch: item.Branch,
		UpdatedAt: item.UpdatedAt, Rank: item.Rank, Submission: item.Submission,
		Priority: priority, EffectivePriority: effective,
		Link: s.factoryToolLink(item.ID),
	}
	if ok {
		summary.InheritedFrom = derived.InheritedFrom
	}
	return summary
}

// factoryToolPriorityTiers answers the canonical own and effective tiers one
// derived pair reports (queue priority design D7). An effective tier a double
// left empty reads as the own tier, so a caller never sees an empty tier.
func factoryToolPriorityTiers(own, effective string) (string, string) {
	ownTier := factoryPriorityTier(own)
	if effective == "" {
		return ownTier, ownTier
	}
	return ownTier, factoryPriorityTier(effective)
}

// factoryToolPriorityDerivation derives the effective tier of one item from one
// pass over this bridge's journal. A server with no factory to read — a test
// reading one projection alone — answers no derivation, so the caller reports
// the item's own tier.
func (s *Server) factoryToolPriorityDerivation(itemID string) (factoryEffectivePriority, bool) {
	if s.factory == nil {
		return factoryEffectivePriority{}, false
	}
	derived, ok := factoryEffectivePriorities(s.factory.List())[itemID]
	return derived, ok
}

// factoryToolDetail renders the get view of one item.
func (s *Server) factoryToolDetail(projectID string, item FactoryItem) factoryToolDetail {
	view := factoryToolDetail{
		ProjectID: projectID, ItemID: item.ID, Title: item.Title, State: item.State,
		Stage: item.Stage, Version: item.Version, RepoID: item.RepoID, Branch: item.Branch,
		Approvals: len(item.Approvals), CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt,
		Draft:        factoryToolDraftView{Title: item.Draft.Title, Plan: item.Draft.Plan, Spec: item.Draft.Spec, Config: factoryToolConfigView(item.Draft.Config), Priority: item.Draft.Priority},
		Rank:         item.Rank,
		Submission:   item.Submission,
		Needs:        s.factoryToolNeeds(item),
		NotAlongside: factoryEdges(item.NotAlongside),
		Decision:     factoryToolDecision(item.Decision),
		Outcome:      factoryToolOutcome(item),
		History:      factoryToolHistory(item.History),
		Link:         s.factoryToolLink(item.ID),
	}
	// The own tier, the effective tier and the root donor are derived from one
	// pass over this bridge's journal, exactly as the queue reports them
	// (queue priority design D2, D7).
	derived, derivedOK := s.factoryToolPriorityDerivation(item.ID)
	view.Priority, view.EffectivePriority = factoryToolPriorityTiers(item.Priority, derived.Effective)
	if derivedOK {
		view.InheritedFrom = derived.InheritedFrom
	}
	view.Completion = factoryToolCompletion(item)
	// effectiveRouting is added on read, from the same API that serves the
	// item, and never stored: a route an older item wrote in the preset era's
	// shape comes back in the shape the tools take, so a client can send it
	// again as it is. A transport that only serves the journal routes answers
	// no effectiveRouting, which is what a fake in a test wants.
	if reader, ok := s.factory.(factoryEffectiveRoutingReader); ok {
		view.EffectiveRouting = reader.EffectiveRouting(item)
	}
	if state, reason := factoryConflictStatus(item); state != "" {
		view.Conflict = &factoryToolConflictView{State: state, Reason: factoryToolClip(reason, factoryToolTextLimit)}
	}
	if s.fleet != nil {
		var pause *contract.FactoryPause
		if concrete, ok := s.factory.(*factoryAPI); ok && concrete.controller != nil {
			pause = concrete.controller.factoryPause()
		}
		if hold := s.fleet.factoryHold(item, pause); hold != nil {
			message := "Waiting for the daemon update: the " + hold.Step + " step is recorded and has not started. " +
				"Nothing is running for this item; the updated daemon starts the step."
			if hold.Reason == contract.FactoryHoldPaused {
				message = hold.Detail + ": the " + hold.Step + " step is recorded and has not started. " +
					"Nothing is dispatched for this item until the factory is resumed."
			}
			view.Held = &factoryToolHeldView{
				Reason: hold.Reason, Step: hold.Step, DrainID: hold.DrainID,
				Message: message,
			}
		}
	}
	return view
}

// factoryToolCompletion renders the completion facts of one item, or nothing
// when it has none.
func factoryToolCompletion(item FactoryItem) *factoryToolCompletionView {
	if item.Completion == nil {
		return nil
	}
	out := &factoryToolCompletionView{Status: factoryCompletionStatus(item)}
	if len(item.PRs) > 0 {
		for _, l := range item.Completion.Links {
			if l.PR.Number == item.PRs[len(item.PRs)-1].Number {
				out.Mergeable = l.PR.Mergeable
			}
		}
	}
	if b := item.Completion.Batch; b != nil {
		batch := &factoryToolBatchView{State: b.State, Steps: make([]factoryToolStepView, 0, len(b.Steps))}
		for _, st := range b.Steps {
			batch.Steps = append(batch.Steps, factoryToolStepView{Number: st.Number, State: st.State, Result: factoryToolClip(st.Result, factoryToolTextLimit)})
		}
		out.Batch = batch
	}
	return out
}

// factoryToolNeeds answers one item's needs with the state each derives from
// the item it names (spec §4.1). Nothing is stored on this item, so a need that
// reaches ready, or whose delivery pull request merges, answers so the moment it
// does — and one this journal no longer holds is failed, because an item that
// was deleted never becomes ready.
func (s *Server) factoryToolNeeds(item FactoryItem) []factoryToolNeedView {
	if len(item.Needs) == 0 {
		return nil
	}
	needs := make([]factoryToolNeedView, 0, len(item.Needs))
	for _, id := range factoryEdges(item.Needs) {
		need, ok := FactoryItem{}, false
		if s.factory != nil {
			if got, err := s.factory.Get(id); err == nil {
				need, ok = got, true
			}
		}
		needs = append(needs, factoryToolNeedView{ItemID: id, State: factoryToolNeedState(need, ok)})
	}
	return needs
}

// factoryToolNeedState names one need's derived state in the words a client
// reads. factoryNeedStateOf decides the three answers the scheduler acts on; a
// met need is reported as merged when a delivery pull request is what closed
// it, because that is the fact the person is looking for.
func factoryToolNeedState(need FactoryItem, ok bool) string {
	switch factoryNeedStateOf(need, ok) {
	case factoryNeedMet:
		if len(need.PRs) > 0 && need.PRs[len(need.PRs)-1].State == "merged" {
			return "merged"
		}
		return "ready"
	case factoryNeedFailed:
		return "failed"
	default:
		return "waiting"
	}
}

// factoryToolStored renders the mutation result for one item.
func factoryToolStored(projectID, link string, item FactoryItem) factoryToolStoredItem {
	return factoryToolStoredItem{
		ProjectID: projectID, ItemID: item.ID, Title: item.Title, State: item.State,
		Stage: item.Stage, Version: item.Version,
		Draft:                factoryToolDraftView{Title: item.Draft.Title, Plan: item.Draft.Plan, Spec: item.Draft.Spec, Config: factoryToolConfigView(item.Draft.Config), Priority: item.Draft.Priority},
		Link:                 link,
		Priority:             item.Priority,
		FactoryContentDigest: factoryDigestOf(item.Draft.Plan, item.Draft.Spec),
	}
}

// factoryToolQueueStored renders the result of a queue edit: what the command
// stored, the rank the queue now orders it by, and the edges it carries. Each
// need keeps the state the item it names gives it, exactly as factory_get
// reports it.
func (s *Server) factoryToolQueueStored(projectID, link string, item FactoryItem) factoryToolQueueStoredView {
	view := factoryToolQueueStoredView{
		ProjectID: projectID, ItemID: item.ID, Title: item.Title, State: item.State,
		Stage: item.Stage, Version: item.Version, Rank: item.Rank,
		Needs:        s.factoryToolNeeds(item),
		NotAlongside: factoryEdges(item.NotAlongside),
		Submission:   item.Submission,
		Link:         link,
	}
	// A rank across tiers moves the item's own tier and set_edges can change
	// the effective tier a dependent raises it to, so both are derived from
	// the journal the edit committed (queue priority design D2, D4, D7).
	derived, derivedOK := s.factoryToolPriorityDerivation(item.ID)
	view.Priority, view.EffectivePriority = factoryToolPriorityTiers(item.Priority, derived.Effective)
	if derivedOK {
		view.InheritedFrom = derived.InheritedFrom
	}
	return view
}

// factoryToolRevisionPendingView is one proposal whose assessment is waiting
// for a planner.
type factoryToolRevisionPendingView struct {
	ItemID          string    `json:"itemId"`
	ItemVersion     uint64    `json:"itemVersion"`
	ProposalID      string    `json:"proposalId"`
	ProposalVersion uint64    `json:"proposalVersion"`
	CandidateHash   string    `json:"candidateHash"`
	BaseRevision    uint64    `json:"baseRevision"`
	AttemptID       string    `json:"attemptId"`
	AutoAssess      bool      `json:"autoAssess"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

// factoryToolRevisionAssignmentView is what one claim hands back: the exact
// candidate and base it is bound to, the approved revision it was written
// against, and the work running now.
type factoryToolRevisionAssignmentView struct {
	ProjectID       string `json:"projectId"`
	ItemID          string `json:"itemId"`
	ItemVersion     uint64 `json:"itemVersion"`
	ProposalID      string `json:"proposalId"`
	ProposalVersion uint64 `json:"proposalVersion"`
	AttemptID       string `json:"attemptId"`
	BaseRevision    uint64 `json:"baseRevision"`
	CandidateHash   string `json:"candidateHash"`
	ApprovedPlan    string `json:"approvedPlan"`
	ApprovedSpec    string `json:"approvedSpec"`
	ProposedPlan    string `json:"proposedPlan"`
	ProposedSpec    string `json:"proposedSpec"`
	EffectID        string `json:"effectId,omitempty"`
	WorkerID        string `json:"workerId,omitempty"`
}

// factoryToolRevisionAssessedView is the result of one delivered assessment:
// what was recorded, and the state the proposal moved to — which authority
// authorized it, if any, and whether a pause is recorded (a recommendation
// never is).
type factoryToolRevisionAssessedView struct {
	ProjectID        string `json:"projectId"`
	ItemID           string `json:"itemId"`
	ItemVersion      uint64 `json:"itemVersion"`
	ProposalID       string `json:"proposalId"`
	ProposalVersion  uint64 `json:"proposalVersion"`
	Status           string `json:"status"`
	AssessmentState  string `json:"assessmentState"`
	AttemptID        string `json:"attemptId"`
	Classification   string `json:"classification"`
	Recommendation   string `json:"recommendation"`
	Strategy         string `json:"strategy"`
	Routing          string `json:"routing,omitempty"`
	Authority        string `json:"authority,omitempty"`
	PauseState       string `json:"pauseState,omitempty"`
	Reason           string `json:"reason,omitempty"`
	AssessorID       string `json:"assessorId"`
	AffectedEffectID string `json:"affectedEffectId,omitempty"`
	AffectedWorkerID string `json:"affectedWorkerId,omitempty"`
	Link             string `json:"link"`
}

// factoryToolConfigView removes the fields a client may not see.
func factoryToolConfigView(c FactoryConfig) FactoryConfig {
	c.ProjectRoot = ""
	return c
}

// factoryToolBacklogEntry is one backlog entry as a client reads it. It is the
// stored record with every field a client acts on: the rank it was listed in,
// the state, who asked for the work, and what it became when it started. The
// project root is not here — it is a host path, exactly as it is not in
// factoryToolConfigView.
type factoryToolBacklogEntry struct {
	EntryID   string        `json:"entryId"`
	Title     string        `json:"title"`
	Notes     string        `json:"notes,omitempty"`
	Tags      []string      `json:"tags,omitempty"`
	Links     []BacklogLink `json:"links,omitempty"`
	Rank      string        `json:"rank"`
	Priority  string        `json:"priority,omitempty"`
	State     string        `json:"state"`
	Source    BacklogSource `json:"source"`
	Started   *BacklogStart `json:"started,omitempty"`
	Note      string        `json:"note,omitempty"`
	Version   uint64        `json:"version"`
	CreatedAt time.Time     `json:"createdAt"`
	UpdatedAt time.Time     `json:"updatedAt"`
}

// factoryToolBacklogView renders one entry for a client.
func factoryToolBacklogView(e BacklogEntry) factoryToolBacklogEntry {
	return factoryToolBacklogEntry{
		EntryID: e.ID, Title: e.Title, Notes: e.Notes, Tags: e.Tags, Links: e.Links,
		Rank: e.Rank, Priority: e.Priority, State: e.State, Source: e.Source, Started: e.Started, Note: e.Note,
		Version: e.Version, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
	}
}

// factoryToolDecision bounds the open decision. Its question and reason are
// authored by a worker or a runtime failure, so they get the same clip as
// every other reported string rather than being passed through whole.
func factoryToolDecision(d *FactoryDecision) *factoryToolDecisionView {
	if d == nil {
		return nil
	}
	return &factoryToolDecisionView{
		ID: d.ID, Kind: d.Kind,
		Question: factoryToolClip(d.Question, factoryToolTextLimit),
		Reason:   factoryToolClip(d.Reason, factoryToolTextLimit),
		Choices:  d.Choices,
		EffectID: d.EffectID, CreatedAt: d.CreatedAt,
	}
}

// factoryToolOutcome summarises the latest effect that settled with an
// outcome. An effect still in flight contributes nothing.
func factoryToolOutcome(item FactoryItem) *factoryToolOutcomeView {
	for n := len(item.Effects) - 1; n >= 0; n-- {
		e := item.Effects[n]
		if e.Outcome == nil {
			continue
		}
		o := e.Outcome
		view := &factoryToolOutcomeView{
			EffectID: e.ID, StopReason: factoryToolClip(o.StopReason, factoryToolTextLimit),
			Confirmed: o.Confirmed, HeadSHA: o.HeadSHA,
		}
		if o.PR != nil {
			view.PR = &factoryToolPRView{Number: o.PR.Number, URL: o.PR.URL, State: o.PR.State, Draft: o.PR.Draft}
		}
		if o.Report != nil {
			view.Outcome = factoryToolClip(o.Report.Outcome, factoryToolTextLimit)
			view.Summary = factoryToolClip(o.Report.Summary, factoryToolTextLimit)
			view.Question = factoryToolClip(o.Report.Question, factoryToolTextLimit)
			view.Reason = factoryToolClip(o.Report.Reason, factoryToolTextLimit)
		}
		return view
	}
	return nil
}

// factoryToolHistory renders the tail of an item's journal, so a long-running
// item cannot turn one tool result into its whole history.
func factoryToolHistory(events []FactoryEvent) []FactoryEvent {
	if len(events) > factoryToolHistoryLimit {
		events = events[len(events)-factoryToolHistoryLimit:]
	}
	out := make([]FactoryEvent, 0, len(events))
	for _, e := range events {
		out = append(out, FactoryEvent{
			Sequence: e.Sequence, At: e.At, Kind: e.Kind,
			Message:  factoryToolClip(e.Message, factoryToolTextLimit),
			EffectID: e.EffectID, Provenance: factoryToolProvenance(e.Provenance),
		})
	}
	return out
}

// factoryToolProvenance is the attribution one client is shown for a journal
// entry. InstanceID names the daemon instance a mutation came through — a
// socket path locally, an origin remotely — which is a host detail and not the
// client's to see, so it is dropped here exactly as factoryToolConfigView drops
// ProjectRoot. The session, worker and role stay: they are the attribution a
// client is meant to read. The journal itself keeps the instance, so the
// operator surfaces still attribute an entry fully.
func factoryToolProvenance(p *FactoryProvenance) *FactoryProvenance {
	if p == nil {
		return nil
	}
	view := *p
	view.InstanceID = ""
	return &view
}

// factoryToolClip bounds one string without splitting a rune.
func factoryToolClip(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

// factoryToolProjectArgs, factoryToolItemArgs, factoryToolCreateArgs,
// factoryToolUpdateArgs, factoryToolApproveArgs, factoryToolAnswerArgs and the
// two revision shapes are the argument shapes of the ten tools. They are
// separate types because a field one tool does not take must be refused by it,
// not ignored.
type factoryToolProjectArgs struct {
	ProjectID string `json:"projectId"`
}

// factoryToolBacklogListArgs is the argument shape factory_backlog_list takes:
// one project, and which list — the written backlog by default, or the review
// notes the factory filed when asked for by name.
type factoryToolBacklogListArgs struct {
	ProjectID string `json:"projectId"`
	Kind      string `json:"kind"`
}

type factoryToolItemArgs struct {
	ProjectID string `json:"projectId"`
	ItemID    string `json:"itemId"`
}

// factoryToolStatusArgs is the argument shape factory_status takes: one
// project, an optional item, and whether the whole served status is wanted.
// ItemID is optional so one call answers either question design D3 names.
type factoryToolStatusArgs struct {
	ProjectID string `json:"projectId"`
	ItemID    string `json:"itemId"`
	Detail    bool   `json:"detail"`
}

// factoryToolActivityArgs is the argument shape factory_activity takes. Limit
// is the caller's request for more than the default few entries; the bridge
// caps it.
type factoryToolActivityArgs struct {
	ProjectID string `json:"projectId"`
	ItemID    string `json:"itemId"`
	Limit     int    `json:"limit"`
}

// factoryToolReviewStatsArgs is the argument shape factory_review_stats
// takes: one project and the window in days, default 7 and at most 30.
type factoryToolReviewStatsArgs struct {
	ProjectID string `json:"projectId"`
	Days      int    `json:"days"`
}

// factoryToolTranscriptArgs is the argument shape factory_transcript takes:
// how many turns of the tail the caller wants, capped by the bridge.
type factoryToolTranscriptArgs struct {
	ProjectID string `json:"projectId"`
	ItemID    string `json:"itemId"`
	Turns     int    `json:"turns"`
}

// factoryToolTimelineArgs is the argument shape factory_timeline takes: the
// item and the start of a window, RFC 3339.
type factoryToolTimelineArgs struct {
	ProjectID string `json:"projectId"`
	ItemID    string `json:"itemId"`
	Since     string `json:"since"`
}

// factoryToolChangesArgs is the argument shape factory_changes takes: the
// project, and the opaque cursor to resume from. No cursor is a first call,
// which establishes the point to read from rather than replaying the journal.
type factoryToolChangesArgs struct {
	ProjectID string `json:"projectId"`
	Cursor    string `json:"cursor"`
}

type factoryToolCreateArgs struct {
	ProjectID string          `json:"projectId"`
	RequestID string          `json:"requestId"`
	Title     string          `json:"title"`
	Plan      string          `json:"plan"`
	Spec      string          `json:"spec"`
	Config    json.RawMessage `json:"config"`
	// PlanSource and SpecSource name a file in this item's repository to read
	// the plan or the spec from, instead of sending its text. They are optional
	// and mutually exclusive with the text of the same field (spec 4 D1).
	PlanSource *FactorySourceRef `json:"planSource"`
	SpecSource *FactorySourceRef `json:"specSource"`
	// Needs and NotAlongside are the queue's edges, named by item id from
	// factory_list. They are optional, so a draft with no edges is exactly the
	// request it always was.
	Needs        []string `json:"needs"`
	NotAlongside []string `json:"notAlongside"`
	// BacklogEntryID names the backlog entry this draft starts, if any. It is
	// optional, so every create written before the backlog existed decodes
	// exactly as it did, and a create that names one starts it in the same
	// request (plan 4, decision 2).
	BacklogEntryID string `json:"backlogEntryId"`
	// DryRun asks what this call would store without storing it: resolution's
	// result with each field's source, the digests, and the edges. It is a
	// request option, never part of the draft, so it does not reach the replay
	// identity (factory-authoring 2 D5).
	DryRun bool `json:"dryRun"`
	// SubmissionID names an existing submission this draft joins as its last
	// member (spec 4 D5). It is optional and, unlike an update's, part of the
	// request: the draft a create makes is the one that call described.
	SubmissionID string `json:"submissionId,omitempty"`
	// AcceptanceCriteria are the draft's structured acceptance criteria (design
	// D4). They are optional, so a prose-only plan is exactly the request it
	// always was.
	AcceptanceCriteria []FactoryAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	// Priority is the tier the draft is authored at (queue priority design
	// D5, D7). It is optional, so a draft that states none is exactly the
	// request it always was.
	Priority string `json:"priority"`
	// PictureUploads are the pictures the draft carries (pictures P1). They are
	// optional and, as a create's, part of the request it described.
	PictureUploads []FactoryPictureUpload `json:"pictureUploads,omitempty"`
	// Brief is the draft in plain words, with the decisions behind it.
	Brief *FactoryBrief `json:"brief,omitempty"`
}

type factoryToolUpdateArgs struct {
	ProjectID       string          `json:"projectId"`
	ItemID          string          `json:"itemId"`
	RequestID       string          `json:"requestId"`
	ExpectedVersion uint64          `json:"expectedVersion"`
	Title           string          `json:"title"`
	Plan            string          `json:"plan"`
	Spec            string          `json:"spec"`
	Config          json.RawMessage `json:"config"`
	// PlanSource and SpecSource name a file to read the plan or the spec from,
	// exactly as a create does.
	PlanSource *FactorySourceRef `json:"planSource"`
	SpecSource *FactorySourceRef `json:"specSource"`
	// RefreshSources re-reads every source the draft records, at the ref each
	// recorded, and replaces the text where it moved. It may be combined with a
	// source for a field the draft does not record one for, but not with the
	// text or a source of a field it does (decision 5).
	RefreshSources bool     `json:"refreshSources"`
	Needs          []string `json:"needs"`
	NotAlongside   []string `json:"notAlongside"`
	// BacklogEntryID names the backlog entry this replacement starts, if any.
	// It is the create's field, applied as a replacement applies its edges: the
	// entry is checked first, and the start rides the same admission as the
	// draft it describes (spec §7.2).
	BacklogEntryID string `json:"backlogEntryId"`
	// DryRun asks what this replacement would store without storing it. It is
	// a request option, never part of the candidate, so it does not reach the
	// replay identity (factory-authoring 2 D5).
	DryRun bool `json:"dryRun"`
	// SubmissionID moves the draft between submissions: an existing submission's
	// id joins it as that submission's last member, "" takes the draft out of its
	// submission, and an absent field leaves the ref where it is (spec 4 D5). It
	// is a pointer because those three are different requests, and it is a request
	// option outside the replacement's hashed content (decision 4).
	SubmissionID *string `json:"submissionId,omitempty"`
	// AcceptanceCriteria replaces the draft's structured criteria (design D4).
	// An absent list leaves the draft with none, as a replacement restates the
	// draft it writes.
	AcceptanceCriteria []FactoryAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	// Priority is the tier the draft is set to (queue priority design D5,
	// D7). It is a pointer because the two states are different requests: an
	// omitted priority keeps the draft's current tier, and "normal" resets a
	// prioritized draft back to normal.
	Priority *string `json:"priority"`
	// PictureUploads are the pictures a replacement sends with the draft
	// (pictures P1). An omitted field keeps the draft's pictures; an empty list
	// removes them. It is a slice rather than a pointer so JSON's nil and empty
	// list keep the two apart.
	PictureUploads []FactoryPictureUpload `json:"pictureUploads,omitempty"`
	// Brief is the draft in plain words, with the decisions behind it. Omitted
	// keeps the draft's own.
	Brief *FactoryBrief `json:"brief,omitempty"`
}

type factoryToolRankArgs struct {
	ProjectID       string `json:"projectId"`
	ItemID          string `json:"itemId"`
	RequestID       string `json:"requestId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
	Before          string `json:"before"`
	After           string `json:"after"`
}

// factoryToolSetEdgesArgs is the argument shape factory_set_edges takes: the
// whole edge set the item should carry, because the command replaces it.
type factoryToolSetEdgesArgs struct {
	ProjectID       string   `json:"projectId"`
	ItemID          string   `json:"itemId"`
	RequestID       string   `json:"requestId"`
	ExpectedVersion uint64   `json:"expectedVersion"`
	Needs           []string `json:"needs"`
	NotAlongside    []string `json:"notAlongside"`
}

// factoryToolListArgs is the argument shape factory_list takes. IncludeDiscarded
// and IncludeClosed are its options: a discarded draft is in no list by default,
// and an archived item is left out by default, so a client asks for them
// explicitly (spec 1 D4, D2).
type factoryToolListArgs struct {
	ProjectID        string `json:"projectId"`
	IncludeDiscarded bool   `json:"includeDiscarded"`
	IncludeClosed    bool   `json:"includeClosed"`
}

// factoryToolDiscardArgs is the argument shape factory_discard takes: the
// drafts it ends, each at the version the caller read it at, and an optional
// reason journalled with the discard.
//
// One request id identifies the whole call, so a repeat after a lost response
// answers the same items instead of discarding anything twice.
type factoryToolDiscardArgs struct {
	ProjectID string                      `json:"projectId"`
	RequestID string                      `json:"requestId"`
	Items     []factoryToolDiscardItemArg `json:"items"`
	Reason    string                      `json:"reason"`
}

// factoryToolDiscardItemArg is one draft of a discard call.
type factoryToolDiscardItemArg struct {
	ItemID          string `json:"itemId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
}

// factoryToolSetPriorityArgs is the argument shape factory_set_priority takes:
// one queue tier for the whole call, an optional reason, and the items it moves,
// each at the version the caller read it at. One request id identifies the
// whole call, so a repeat after a lost response answers the items the first
// call moved instead of moving them twice (queue priority design D5, D7).
type factoryToolSetPriorityArgs struct {
	ProjectID string                     `json:"projectId"`
	RequestID string                     `json:"requestId"`
	Priority  string                     `json:"priority"`
	Reason    string                     `json:"reason"`
	Items     []factoryToolVersionedItem `json:"items"`
}

// factoryToolVersionedItem is one item of a batch call and the version the
// caller read it at: the item this call moves or ends, and the version that
// keeps the call safe against an item that changed between the read and the
// call.
type factoryToolVersionedItem struct {
	ItemID          string `json:"itemId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
}

// factoryToolSetPriorityResult is one priority call's answer: the project, the
// tier the call set, and the items it moved, in the call's order, each with
// its own tier and the effective tier a dependent may still raise.
type factoryToolSetPriorityResult struct {
	ProjectID string                       `json:"projectId"`
	Priority  string                       `json:"priority"`
	Items     []factoryToolSetPriorityItem `json:"items"`
}

// factoryToolSetPriorityItem is one item a priority call moved: what was
// stored, and the effective tier and root donor derived from the committed
// journal, so a caller reads at once whether an item remains elevated by a
// dependent it needs (queue priority design D2, D7).
type factoryToolSetPriorityItem struct {
	ItemID            string `json:"itemId"`
	Title             string `json:"title"`
	State             string `json:"state"`
	Stage             string `json:"stage,omitempty"`
	Version           uint64 `json:"version"`
	Rank              string `json:"rank,omitempty"`
	Priority          string `json:"priority"`
	EffectivePriority string `json:"effectivePriority"`
	InheritedFrom     string `json:"inheritedFrom,omitempty"`
	Link              string `json:"link"`
}

// factoryPriorityAuthorizer is the part of the factory service the
// factory_set_priority tool needs: the batch priority move as an authenticated
// MCP client takes it, under the principal the policy lock admitted, so the
// journal's priority_changed event carries its provenance.
//
// It is asked of the service rather than declared on FactoryAPI, so every
// narrow fake standing in for one keeps implementing FactoryAPI unchanged and
// the tool answers unavailable rather than guessing.
type factoryPriorityAuthorizer interface {
	SetPriorityAuthorized(context.Context, FactorySetPriorityRequest, factoryPrincipal, time.Time) ([]FactoryItem, error)
}

// factoryToolActArgs is the argument shape factory_act takes: one run control,
// and the items it is applied to. One request id names the whole call, so a
// repeat replays each item instead of acting twice (factory-manager decision 3).
//
// The items carry the arguments the action takes and the item supplies: Rounds
// for a retry, NeedID for a drop of a need, Head for an adoption. A field the
// action does not take is refused rather than ignored, so a call that swaps two
// actions learns that it did.
type factoryToolActArgs struct {
	ProjectID string                  `json:"projectId"`
	RequestID string                  `json:"requestId"`
	Action    string                  `json:"action"`
	Reason    string                  `json:"reason"`
	Items     []factoryToolActItemArg `json:"items"`
	// ImplementerRouting, ReviewerRouting and FollowUpReviewerRouting are the
	// routes a set_route moves every item of the call to. They belong to the
	// call, not to an item, because moving a set of items to one model is what
	// the action is for. A route a call does not name stays as it is on every
	// item; an action other than set_route takes none of them.
	ImplementerRouting      json.RawMessage `json:"implementerRouting,omitempty"`
	ReviewerRouting         json.RawMessage `json:"reviewerRouting,omitempty"`
	FollowUpReviewerRouting json.RawMessage `json:"followUpReviewerRouting,omitempty"`
	// The host-scoped actions' arguments. Routes names the model routes a
	// set_routes re-points. ItemIDs is separate from Items on purpose: an Items
	// entry carries the expectedVersion of an item-scoped action, and a
	// host-scoped action must not demand a version for an item it may not
	// change. ProjectRoot narrows a host-scoped action to one project.
	Routes      contract.FactoryRouteSet `json:"routes"`
	ProjectRoot string                   `json:"projectRoot"`
	ItemIDs     []string                 `json:"itemIds"`
	// By is who set a pause. A resume carries none: it clears the record rather
	// than making one.
	By string `json:"by"`
}

// factoryToolActItemArg is one item of a factory_act call, at the version the
// caller read it at.
type factoryToolActItemArg struct {
	ItemID          string     `json:"itemId"`
	ExpectedVersion uint64     `json:"expectedVersion"`
	Rounds          int        `json:"rounds"`
	Merges          int        `json:"merges"`
	NeedID          string     `json:"needId"`
	Head            string     `json:"head"`
	Choice          string     `json:"choice"`
	Brief           string     `json:"brief"`
	HoldID          string     `json:"holdId"`
	Until           *time.Time `json:"until"`
	For             string     `json:"for"`
	Mode            string     `json:"mode"`
	StopStep        bool       `json:"stopStep"`
}

type factoryToolApproveArgs struct {
	ProjectID       string `json:"projectId"`
	ItemID          string `json:"itemId"`
	RequestID       string `json:"requestId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
	Authority       string `json:"authority"`
	// Items approves several drafts in one call, so one confirmation covers the
	// whole set (factory-manager design D5). It is optional, and naming both it
	// and itemId is refused rather than guessed at.
	Items []factoryToolApproveItemArg `json:"items"`
}

// factoryToolApproveItemArg is one draft of an approval call that names several.
type factoryToolApproveItemArg struct {
	ItemID          string `json:"itemId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
}

// factoryToolBacklogAddArgs is the argument shape factory_backlog_add takes. A
// backlog entry carries no item and no configuration, so this is the content
// the person and the client both author, plus the request identity a replay is
// answered from.
type factoryToolBacklogAddArgs struct {
	ProjectID string        `json:"projectId"`
	RequestID string        `json:"requestId"`
	Title     string        `json:"title"`
	Notes     string        `json:"notes"`
	Tags      []string      `json:"tags"`
	Links     []BacklogLink `json:"links"`
	Priority  string        `json:"priority"`
}

// factoryToolBacklogUpdateArgs is the argument shape factory_backlog_update
// takes. The editable fields are pointers because "absent" and "set to empty"
// are different edits: an update names only what it changes.
type factoryToolBacklogUpdateArgs struct {
	ProjectID       string         `json:"projectId"`
	EntryID         string         `json:"entryId"`
	RequestID       string         `json:"requestId"`
	ExpectedVersion uint64         `json:"expectedVersion"`
	Title           *string        `json:"title"`
	Notes           *string        `json:"notes"`
	Tags            *[]string      `json:"tags"`
	Links           *[]BacklogLink `json:"links"`
	Priority        *string        `json:"priority"`
	State           string         `json:"state"`
	Before          string         `json:"before"`
	After           string         `json:"after"`
}

// factoryToolSubmitArgs is the argument shape factory_submit_plans takes: one
// call's plans, in the order they are to run, with the configuration they share
// and, optionally, the approval the whole set should receive. Approve is a
// pointer because "not asked" and "asked with no authority" are different
// requests: a call that asks to approve is approved in that order by a client
// whose grant carries the authority it names, and refused whole by one whose
// does not.
type factoryToolSubmitArgs struct {
	ProjectID string                      `json:"projectId"`
	RequestID string                      `json:"requestId"`
	Title     string                      `json:"title"`
	Defaults  json.RawMessage             `json:"defaults"`
	Plans     []factoryToolSubmitPlanArgs `json:"plans"`
	Approve   *factoryToolSubmitApprove   `json:"approve,omitempty"`
	// Spec and SpecSource are the submission's own specification: a plan that
	// states neither a spec nor a source for one inherits it, so a feature's
	// design document is sent once instead of once per plan (spec 4 D4). They
	// are optional, and a submission with neither leaves a plan that states
	// none exactly as a single create leaves it.
	Spec       string            `json:"spec,omitempty"`
	SpecSource *FactorySourceRef `json:"specSource,omitempty"`
	// SubmissionID names an existing submission to grow: the call's plans join it
	// after its last member instead of starting one of their own, and the call's
	// title is ignored in favour of the submission's (spec 4 D5). It is optional,
	// so a call that starts a submission is exactly the request it always was.
	SubmissionID string `json:"submissionId,omitempty"`
	// ExpectedPlans is how many plans the caller believes it is sending. It is
	// a pointer because "not stated" and "stated as zero" are different
	// requests: a call that states a count is refused when the count is wrong,
	// before anything else happens (factory-authoring 2 D5).
	ExpectedPlans *int `json:"expectedPlans,omitempty"`
	// DryRun asks what this submission would store without storing it. It is a
	// request option, never part of a plan, so it does not reach the replay
	// identity (factory-authoring 2 D5).
	DryRun bool `json:"dryRun"`
	// Priority is the tier every plan of the submission inherits: a plan that
	// states no priority of its own takes this one, so a feature's urgency is
	// sent once instead of once per plan (queue priority design D5, D7). It is
	// optional, and a submission with none leaves a plan that states none
	// exactly as a single create leaves it.
	Priority string `json:"priority,omitempty"`
}

// factoryToolSubmitPlanArgs is one plan of a submission. Its configuration is
// laid over the call's defaults, so the fields it does not carry inherit them.
// Needs and NotAlongside name another plan of the same call as "key:<key>", or
// an item the journal already holds by its id.
type factoryToolSubmitPlanArgs struct {
	Key   string `json:"key"`
	Title string `json:"title"`
	Plan  string `json:"plan"`
	Spec  string `json:"spec"`
	// PlanSource and SpecSource name a file in this item's repository to read
	// the plan or the spec from, exactly as a create does.
	PlanSource     *FactorySourceRef `json:"planSource"`
	SpecSource     *FactorySourceRef `json:"specSource"`
	Config         json.RawMessage   `json:"config"`
	Needs          []string          `json:"needs"`
	NotAlongside   []string          `json:"notAlongside"`
	BacklogEntryID string            `json:"backlogEntryId"`
	// AcceptanceCriteria are this plan's structured acceptance criteria (design
	// D4), optional like a create's.
	AcceptanceCriteria []FactoryAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	// Priority is this plan's own tier (queue priority design D5, D7). A plan
	// that states none inherits the submission's priority instead, exactly as it
	// inherits a spec it states neither of.
	Priority string `json:"priority,omitempty"`
	// PictureUploads are this plan's pictures (pictures P1), optional like a
	// create's.
	PictureUploads []FactoryPictureUpload `json:"pictureUploads,omitempty"`
	// Brief is the plan in plain words, with the decisions behind it.
	Brief *FactoryBrief `json:"brief,omitempty"`
}

// factoryToolSubmitApprove is the approval a submission asks for. The authority
// is the client's assertion, matched against the stored grant exactly as
// factory_approve_and_queue's is.
type factoryToolSubmitApprove struct {
	Authority string `json:"authority"`
}

// factoryToolSubmitResult is one submission's answer: the plans in the order
// the call gave them, each with the draft it became.
type factoryToolSubmitResult struct {
	ProjectID    string                     `json:"projectId"`
	SubmissionID string                     `json:"submissionId"`
	Plans        []factoryToolSubmittedPlan `json:"plans"`
}

// factoryToolSubmittedPlan is one plan of the answer. State is draft or
// approved; Refused carries the reason the approval stopped at this plan, and
// is absent on an accepted one.
type factoryToolSubmittedPlan struct {
	Key     string `json:"key"`
	ItemID  string `json:"itemId"`
	Version uint64 `json:"version"`
	State   string `json:"state"`
	Refused string `json:"refused,omitempty"`
	Link    string `json:"link"`
	// The four digest members are flattened beside the plan, not nested under
	// it: the answer says what was stored about the text without repeating it,
	// so a client checks the plan and spec it meant to send (spec 2 D4).
	FactoryContentDigest
}

// factoryToolDiscardResult is one discard call's answer: the items it ended, in
// the call's order.
type factoryToolDiscardResult struct {
	ProjectID string                     `json:"projectId"`
	Items     []factoryToolDiscardedItem `json:"items"`
}

// factoryToolDiscardedItem is one draft a discard call ended. State is the
// terminal `discarded`, and the version is the one the discard wrote, so a
// client can read the item again or refer to it from the journal.
type factoryToolDiscardedItem struct {
	ItemID  string `json:"itemId"`
	Version uint64 `json:"version"`
	State   string `json:"state"`
	Link    string `json:"link,omitempty"`
}

type factoryToolAnswerArgs struct {
	ProjectID       string `json:"projectId"`
	ItemID          string `json:"itemId"`
	RequestID       string `json:"requestId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
	DecisionID      string `json:"decisionId"`
	Answer          string `json:"answer"`
	Authority       string `json:"authority"`
}

// factoryToolAcceptArgs is the argument shape factory_accept takes: the stop it
// answers, the person's reason, and the authority the call is admitted under.
// The authority is the client's assertion, matched against the stored grant
// exactly as factory_approve_and_queue's is.
type factoryToolAcceptArgs struct {
	ProjectID       string `json:"projectId"`
	ItemID          string `json:"itemId"`
	RequestID       string `json:"requestId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
	DecisionID      string `json:"decisionId"`
	Reason          string `json:"reason"`
	Authority       string `json:"authority"`
}

// factoryToolRevisionClaimArgs is the argument shape the claim tool takes, and
// the shape the assess tool repeats: an assessment answers the assignment a
// claim named, so both name the same item, proposal, proposal version and
// attempt. Neither takes an authority or a state — what the claim is admitted
// under comes from the stored grant, never from the caller.
type factoryToolRevisionClaimArgs struct {
	ProjectID       string `json:"projectId"`
	ItemID          string `json:"itemId"`
	RequestID       string `json:"requestId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
	ProposalID      string `json:"proposalId"`
	ProposalVersion uint64 `json:"proposalVersion"`
	AttemptID       string `json:"attemptId"`
}

// factoryToolRevisionAssessArgs is that shape plus the assessment a planner
// produced.
type factoryToolRevisionAssessArgs struct {
	factoryToolRevisionClaimArgs
	Assessment json.RawMessage `json:"assessment"`
}

// validate reports the first required argument this shape is missing, so both
// tools answer the same way about the same arguments.
func (a factoryToolRevisionClaimArgs) validate() string {
	switch {
	case strings.TrimSpace(a.ItemID) == "":
		return "itemId is required"
	case strings.TrimSpace(a.RequestID) == "":
		return "requestId is required"
	case a.ExpectedVersion == 0:
		return "expectedVersion is required"
	case strings.TrimSpace(a.ProposalID) == "":
		return "proposalId is required"
	case a.ProposalVersion == 0:
		return "proposalVersion is required"
	case strings.TrimSpace(a.AttemptID) == "":
		return "attemptId is required"
	}
	return ""
}

// decodeFactoryToolArgs decodes one tool's arguments strictly: unknown fields,
// trailing data and an oversized argument object are refused rather than
// trimmed. The size bound is the MCP envelope limit, which the transport also
// enforces on the whole request.
func decodeFactoryToolArgs(raw json.RawMessage, dst any) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) || len(trimmed) > factoryCreateBodyLimit {
		return errFactoryToolInput
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return errFactoryToolInput
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		return errFactoryToolInput
	}
	return nil
}

// decodeFactoryToolConfig decodes the config argument. projectRoot is resolved
// server-side from the authorized project, so a client that supplies it is
// refused rather than quietly overridden, and every other unknown field is
// refused with it.
func decodeFactoryToolConfig(raw json.RawMessage) (FactoryConfig, error) {
	var config FactoryConfig
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return config, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return FactoryConfig{}, errFactoryToolInput
	}
	if _, ok := fields["projectRoot"]; ok {
		return FactoryConfig{}, errFactoryToolInput
	}
	if err := decodeFactoryToolArgs(trimmed, &config); err != nil {
		return FactoryConfig{}, err
	}
	return config, nil
}

// writeFactoryToolResult writes one standard MCP tool result: a single text
// content block holding the JSON projection.
func writeFactoryToolResult(w http.ResponseWriter, id json.RawMessage, v any) {
	raw, err := json.Marshal(v)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeUnavailable, Message: "factory unavailable"})
		return
	}
	writeRPC(w, id, map[string]any{
		"content": []map[string]any{{"type": "text", "text": string(raw)}},
		"isError": false,
	}, nil)
}

// writeFactoryToolFailure writes one domain failure as a standard MCP tool
// result with isError set; the code and message stay inside the text block.
func writeFactoryToolFailure(w http.ResponseWriter, id json.RawMessage, failure factoryToolFailure) {
	raw, err := json.Marshal(failure)
	if err != nil {
		raw = []byte(`{"code":"unavailable","message":"factory unavailable"}`)
	}
	writeRPC(w, id, map[string]any{
		"content": []map[string]any{{"type": "text", "text": string(raw)}},
		"isError": true,
	}, nil)
}

// The business-outcome tools (factory-manager design D6).
//
// factory_merge and factory_complete state the person's decision about the
// work, so they are admitted exactly as approval is: the store's merge
// authority, read under the policy lock, with a receipt this bridge minted for
// the exact item and heads under user-directed authority, or a standing grant
// the bridge recorded for merge itself. The factory's own gates — required
// checks, review evidence, readiness, order — run unchanged underneath, so a
// standing merge is refused exactly where the Studio's button is.

// factoryToolMergeArgs is one factory_merge call: the item, the version it was
// read at, and the reviewed pull requests in the order they merge.
type factoryToolMergeArgs struct {
	ProjectID       string                  `json:"projectId"`
	ItemID          string                  `json:"itemId"`
	ExpectedVersion uint64                  `json:"expectedVersion"`
	RequestID       string                  `json:"requestId"`
	PullRequests    []factoryToolMergePRArg `json:"pullRequests"`
	Strategy        string                  `json:"strategy"`
	Complete        bool                    `json:"complete"`
	RunChoice       string                  `json:"runChoice"`
	Authority       string                  `json:"authority"`
}

// factoryToolMergePRArg is one reviewed pull request: the identity the item's
// link recorded, at the head and base the person reviewed.
type factoryToolMergePRArg struct {
	RepoID string `json:"repoId"`
	Number int    `json:"number"`
	NodeID string `json:"nodeId"`
	// ForgeID is the forge's own id for the pull request. NodeID is read in its
	// place for a client that names only that.
	ForgeID string `json:"forgeId"`
	HeadSHA string `json:"headSha"`
	BaseRef string `json:"baseRef"`
}

// factoryToolMerge merges one item's reviewed pull requests, and completes the
// item when the call asks for it.
func (s *Server) factoryToolMerge(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolMergeArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.ProjectID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "projectId is required"})
		return
	case strings.TrimSpace(a.ItemID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "itemId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case a.ExpectedVersion == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "expectedVersion is required"})
		return
	case len(a.PullRequests) == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "pullRequests is required: name the reviewed pull requests in the order they merge"})
		return
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	if err := s.factoryToolOwned(a.ItemID, root); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	item, err := s.factory.Get(a.ItemID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	prs := make([]FactoryCompletionPR, 0, len(a.PullRequests))
	for at, pr := range a.PullRequests {
		entry := FactoryCompletionPR{
			RepoID: pr.RepoID, Number: pr.Number, NodeID: pr.NodeID, ForgeID: pr.ForgeID,
			HeadSHA: pr.HeadSHA, BaseRef: pr.BaseRef,
		}
		if pr.Number <= 0 || factoryCompletionPRID(entry) == "" ||
			strings.TrimSpace(pr.HeadSHA) == "" || strings.TrimSpace(pr.BaseRef) == "" {
			writeFactoryToolFailure(w, id, factoryToolFailure{
				Code:    factoryCodeInvalidInput,
				Field:   fmt.Sprintf("pullRequests[%d]", at),
				Message: "every reviewed pull request names its number, identity, head and base",
			})
			return
		}
		prs = append(prs, entry)
	}
	kind := "merge_pr"
	if a.Complete {
		kind = "merge_and_complete"
	}
	// The factory's own gates decide the refusal, and they live in one place:
	// the journal's apply checks the reviewed set, the heads, the order, the
	// strategy and the run choice, and answers with the reason the Studio's
	// button shows. A coarser pre-check here would replace that reason.
	cmd := FactoryCommand{
		RequestID: a.RequestID, Kind: kind, ExpectedVersion: a.ExpectedVersion,
		Completion: &FactoryCompletionCommand{
			PRs:      prs,
			Strategy: strings.TrimSpace(a.Strategy),
			// The kind decides the intent, so the flag must agree with it.
			CompleteAfter: a.Complete,
			RunChoice:     strings.TrimSpace(a.RunChoice),
		},
	}
	// The receipt covers the exact heads: a confirmation given for one head is
	// no evidence for a merge of another (design D6).
	parts := []string{kind, cmd.Completion.Strategy, strconv.FormatBool(a.Complete), cmd.Completion.RunChoice}
	for _, pr := range prs {
		parts = append(parts, factoryCompletionPRID(pr), pr.HeadSHA)
	}
	target := marshalUserDirectionListTarget([]string{item.ID}, []uint64{a.ExpectedVersion}, parts...)
	saved, err := s.factoryBusinessOutcome(r, c, a.ProjectID, item, a.RequestID, a.Authority, target,
		factoryMergeSummary(item, a.Complete, len(prs)), cmd)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryToolRuleFailure(err))
		return
	}
	result := factoryToolCommanded{ProjectID: a.ProjectID, Action: kind,
		Items: []factoryToolCommandedItem{factoryToolCommandedItemOf(s.factoryToolLink(saved.ID), saved)}}
	writeFactoryToolResult(w, id, result)
}

// factoryToolCompleteArgs is one factory_complete call.
type factoryToolCompleteArgs struct {
	ProjectID       string `json:"projectId"`
	ItemID          string `json:"itemId"`
	ExpectedVersion uint64 `json:"expectedVersion"`
	RequestID       string `json:"requestId"`
	Reopen          bool   `json:"reopen"`
	Authority       string `json:"authority"`
}

// factoryToolComplete declares one item's business outcome: complete it, or
// reopen a completed one.
func (s *Server) factoryToolComplete(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, args json.RawMessage) {
	var a factoryToolCompleteArgs
	if err := decodeFactoryToolArgs(args, &a); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	switch {
	case strings.TrimSpace(a.ProjectID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "projectId is required"})
		return
	case strings.TrimSpace(a.ItemID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "itemId is required"})
		return
	case strings.TrimSpace(a.RequestID) == "":
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "requestId is required"})
		return
	case a.ExpectedVersion == 0:
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "expectedVersion is required"})
		return
	}
	root, err := s.factoryToolMutationRoot(a.ProjectID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	if err := s.factoryToolOwned(a.ItemID, root); err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	item, err := s.factory.Get(a.ItemID)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryFailureOf(err))
		return
	}
	kind := "complete"
	if a.Reopen {
		kind = "reopen"
	}
	// As with a merge, the journal's own check answers "already complete" or
	// "not complete" in the item's words; a coarser pre-check here would hide it.
	cmd := FactoryCommand{RequestID: a.RequestID, Kind: kind, ExpectedVersion: a.ExpectedVersion}
	target := marshalUserDirectionListTarget([]string{item.ID}, []uint64{a.ExpectedVersion}, kind)
	saved, err := s.factoryBusinessOutcome(r, c, a.ProjectID, item, a.RequestID, a.Authority, target,
		factoryCompleteSummary(item, a.Reopen), cmd)
	if err != nil {
		writeFactoryToolFailure(w, id, factoryToolRuleFailure(err))
		return
	}
	result := factoryToolCommanded{ProjectID: a.ProjectID, Action: kind,
		Items: []factoryToolCommandedItem{factoryToolCommandedItemOf(s.factoryToolLink(saved.ID), saved)}}
	writeFactoryToolResult(w, id, result)
}

// factoryBusinessOutcome admits and runs one business-outcome command — a merge
// or a completion — under the merge capability.
//
// A built-in session is admitted against the store's own merge authority and,
// for a user-directed one, a receipt this bridge minted for exactly this item,
// heads and call. An MCP client states the authority it believes it holds and
// is refused when that is not the configured one, exactly as approval is; the
// grant is re-read under the policy lock, so a revocation a moment earlier
// refuses the merge.
func (s *Server) factoryBusinessOutcome(r *http.Request, c MCPClient, projectID string, item FactoryItem, requestID, authority, target, summary string, cmd FactoryCommand) (FactoryItem, error) {
	apply := func(p factoryPrincipal) (FactoryItem, error) {
		return s.factory.CommandAuthorized(r.Context(), item.ID, cmd, p)
	}
	if principal, ok := mcpPrincipalFrom(r); ok && principal.Builtin {
		if projectID != principal.Binding.ProjectID {
			// A session is scoped by the project its binding names; an argument
			// may not move it to another one.
			//
			// This check stays on the binding's own project even for a
			// coordinator binding whose scope covers other projects: a merge or
			// completion is always the person's own act (D10), so Marshal must
			// not merge in any scoped project either.
			return FactoryItem{}, errFactoryDenied
		}
		return s.factoryAuth.WithAuthorizedMarshalUserDirection(principal.Binding, item.RepoID,
			factoryCapabilityMerge, marshalUserDirectionReceiptID(r), target, requestID, summary, apply)
	}
	claimed := strings.TrimSpace(authority)
	saved, err := s.factoryAuth.WithAuthorizedListMutation(c.ID, projectID, []string{item.RepoID}, factoryCapabilityMerge,
		func(stored string) ([]FactoryItem, error) {
			// The outcome is journalled under the authority that admitted it, so
			// the client's assertion has to be the configured authority. A
			// mismatch is a denial, not a silent downgrade.
			if stored != claimed {
				return nil, errFactoryToolAuthority
			}
			p := factoryToolPrincipal(c.ID, projectID, factoryCapabilityMerge, requestID, stored)
			p.MergeStanding = s.factoryAuth.mergeStandingLocked(c.ID, projectID)
			out, err := apply(p)
			if err != nil {
				return nil, err
			}
			return []FactoryItem{out}, nil
		})
	if err != nil {
		return FactoryItem{}, err
	}
	if len(saved) == 0 {
		return FactoryItem{}, ErrFactoryNotFound
	}
	return saved[0], nil
}

// factoryBriefToolSchema is the shared schema of a draft's brief, used by every
// tool that takes one.
func factoryBriefToolSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"description":          "The draft in plain words, for the person who approves it: the problem, what changes, what they will notice, what is left out and the main risk. In decisions list each choice you made for them, with the answer, why, and other answers that would work. Leave out what the code settles.",
		"additionalProperties": false,
		"properties": map[string]any{
			"problem": map[string]any{"type": "string", "description": "What is wrong or missing now"},
			"changes": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "What will be different, one entry each"},
			"notice":  map[string]any{"type": "string", "description": "What a person using the product will see or notice"},
			"leftOut": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "What the work does not do, one entry each"},
			"risk":    map[string]any{"type": "string", "description": "The main thing that could go wrong"},
			"decisions": map[string]any{
				"type":        "array",
				"description": "Choices the plan rests on; the daemon sets each decision's source",
				"items": map[string]any{
					"type":                 "object",
					"additionalProperties": false,
					"properties": map[string]any{
						"id":       map[string]any{"type": "string", "description": "Short and stable when the draft is rewritten: a-z, 0-9 and -"},
						"question": map[string]any{"type": "string", "description": "What was chosen"},
						"answer":   map[string]any{"type": "string", "description": "The answer the plan rests on"},
						"why":      map[string]any{"type": "string", "description": "The reason for the answer"},
						"options":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Other answers that would work, without the answer"},
						// These two are the daemon's: every brief read back carries
						// source, and one with a waiting change carries change. They
						// are accepted here so a brief just read with factory_get can
						// be sent back, and ignored on the way in; the daemon sets
						// both itself.
						"source": map[string]any{"type": "string", "description": "Set by the daemon (assumed or answered); a value sent here is ignored"},
						"change": map[string]any{"type": "object", "description": "A person's waiting answer, set by the daemon; a value sent here is ignored"},
					},
					"required": []string{"id", "question", "answer"},
				},
			},
		},
	}
}

// factoryMCPToolDefinitions returns the ten factory tools. Each accepts only
// the arguments it is documented with: the schema is what a client validates
// against, and the decoder refuses anything else.
func factoryMCPToolDefinitions() []map[string]any {
	projectID := map[string]any{"type": "string", "description": "Opaque project id from factory_projects"}
	itemID := map[string]any{"type": "string", "description": "Opaque work item id"}
	requestID := map[string]any{"type": "string", "description": "Caller-generated nonempty request id; a replay of the same request returns the original result"}
	expectedVersion := map[string]any{"type": "integer", "minimum": 1, "description": "The item version this request was made against"}
	// dryRun is a request option, never part of the stored draft: a dry run
	// checks the whole call and answers what it would store, so it can reveal
	// whether a repository, workspace or model is usable without writing
	// anything (factory-authoring 2 D3, D5).
	dryRunArg := map[string]any{
		"type":        "boolean",
		"description": "Check this call without writing anything: answer what would be stored, with each field's source and the plan and spec digests, and record nothing. The request id can then be sent again for real",
	}
	// routing is the canonical {model, thinking} route both passes carry, so a
	// client that validates against this schema is told which model it must
	// name and that the effort is optional. additionalProperties stays open:
	// a preset-era client may still send a profile, which the bridge reads for
	// compatibility until M6.
	routing := map[string]any{
		"type":        "object",
		"description": "The model this pass runs on and the effort it starts at",
		"properties": map[string]any{
			"model":    map[string]any{"type": "string", "description": "A canonical \"<provider>/<model>\" reference"},
			"thinking": map[string]any{"type": "string", "description": "Thinking level the turn starts at; omit for the model's own default"},
		},
	}
	// implementerRouting is the draft's implementer route: a model and its
	// effort, or an external agent from the user's settings and its first
	// options, never both.
	implementerRouting := map[string]any{
		"type":        "object",
		"description": "The implementer's route: a model and its effort, or an external agent from the user's settings and its first options, never both",
		"properties": map[string]any{
			"model":    map[string]any{"type": "string", "description": "A canonical \"<provider>/<model>\" reference"},
			"thinking": map[string]any{"type": "string", "description": "Thinking level the turn starts at; omit for the model's own default"},
			"agent":    map[string]any{"type": "string", "description": "An external agent from the user's settings, as a conversation names one"},
			"options": map[string]any{
				"type":                 "object",
				"description":          "The agent's own first options for the worker's session, option id to value",
				"additionalProperties": map[string]any{"type": "string"},
			},
		},
	}
	// priorityArg is the closed four-tier vocabulary every queue priority
	// surface shares (queue priority design D1, D7), so the tiers a schema
	// admits and the tiers the bridge accepts cannot disagree. An omitted
	// priority means normal wherever a call creates a draft, item or entry.
	priorityArg := map[string]any{
		"type":        "string",
		"enum":        []string{contract.FactoryPriorityUrgent, contract.FactoryPriorityHigh, contract.FactoryPriorityNormal, contract.FactoryPriorityLow},
		"description": "Queue priority tier; defaults to normal",
	}
	// backlogUpdatePriorityArg shares that vocabulary, but an omitted priority
	// on an edit leaves the entry's tier unchanged rather than resetting it.
	backlogUpdatePriorityArg := map[string]any{
		"type":        "string",
		"enum":        priorityArg["enum"],
		"description": "Queue priority tier; omit to leave the entry's tier unchanged",
	}
	draftArgs := map[string]any{
		"title":    map[string]any{"type": "string"},
		"priority": priorityArg,
		"brief":    factoryBriefToolSchema(),
		"plan":     map[string]any{"type": "string", "description": "Markdown plan (plan and spec together stay under 1 MiB); give this or planSource, not both"},
		"spec":     map[string]any{"type": "string", "description": "The design document the plan was written from; give this or specSource, not both"},
		"pictureUploads": map[string]any{
			"type":        "array",
			"description": "Up to six PNG or JPEG pictures the plan is built from, each at most 2 MiB, with a unique file name and a one-line description. On an update, omit to keep the draft's pictures and send an empty list to remove them",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"properties": map[string]any{
					"name":  map[string]any{"type": "string", "description": "File name: letters, digits, dots and dashes ending in .png, .jpg or .jpeg"},
					"about": map[string]any{"type": "string", "description": "One line saying what the picture shows"},
					"data":  map[string]any{"type": "string", "description": "The file, base64-encoded"},
				},
				"required": []string{"name", "data"},
			},
		},
		"planSource": map[string]any{
			"type":                 "object",
			"description":          "A file in this item's repository to read the plan from, instead of sending it; give this or plan, not both",
			"additionalProperties": false,
			"properties": map[string]any{
				"ref":  map[string]any{"type": "string", "description": "A branch on the forge, or a full commit id"},
				"path": map[string]any{"type": "string", "description": "A path relative to the repository root"},
			},
			"required": []string{"ref", "path"},
		},
		"specSource": map[string]any{
			"type":                 "object",
			"description":          "A file in this item's repository to read the spec from, instead of sending it; give this or spec, not both",
			"additionalProperties": false,
			"properties": map[string]any{
				"ref":  map[string]any{"type": "string", "description": "A branch on the forge, or a full commit id"},
				"path": map[string]any{"type": "string", "description": "A path relative to the repository root"},
			},
			"required": []string{"ref", "path"},
		},
		"needs": map[string]any{
			"type": "array", "items": map[string]any{"type": "string"},
			"description": "Item ids from factory_list: this item starts once each of them is ready and is built on its work",
		},
		"notAlongside": map[string]any{
			"type": "array", "items": map[string]any{"type": "string"},
			"description": "Item ids from factory_list this item never runs at the same time as, for contention that is not about code",
		},
		"config": map[string]any{
			"type":                 "object",
			"description":          "Execution choices; the project root is resolved server-side and may not be supplied",
			"additionalProperties": false,
			"properties": map[string]any{
				"repoId":                   map[string]any{"type": "string", "description": "A registered repository this client may target"},
				"hostId":                   map[string]any{"type": "string"},
				"targetBranch":             map[string]any{"type": "string"},
				"workspace":                map[string]any{"type": "string"},
				"native":                   map[string]any{"type": "boolean"},
				"implementerRouting":       implementerRouting,
				"reviewerRouting":          implementerRouting,
				"followUpReviewerRouting":  implementerRouting,
				"reviewerInstructions":     map[string]any{"type": "string"},
				"implementerAuto":          map[string]any{"type": "boolean"},
				"expectedChecks":           map[string]any{"type": "array", "items": map[string]any{"type": "object", "additionalProperties": false, "properties": map[string]any{"kind": map[string]any{"type": "string"}, "name": map[string]any{"type": "string"}, "appId": map[string]any{"type": "integer"}}, "required": []string{"kind", "name"}}},
				"noRequiredCiAcknowledged": map[string]any{"type": "boolean"},
				"maxRounds":                map[string]any{"type": "integer", "minimum": 0},
				"maxMerges":                map[string]any{"type": "integer", "minimum": 0},
				"ciPollSeconds":            map[string]any{"type": "integer", "minimum": 0},
				"ciWaitSeconds":            map[string]any{"type": "integer", "minimum": 0},
				"ocr": map[string]any{
					"type":                 "object",
					"description":          "Optional Open Code Review setting: off by default, shadow (evidence kept outside the prompt) or assisted (matching quoted evidence in the reviewer prompt); the host resolves the named profile",
					"additionalProperties": false,
					"properties": map[string]any{
						"mode":    map[string]any{"type": "string", "enum": []string{"off", "shadow", "assisted"}},
						"profile": map[string]any{"type": "string", "description": "A user-global OCR profile allowed on this host"},
					},
				},
			},
			"required": []string{"repoId"},
		},
	}
	// A submission's plans share their configuration: each plan's own config is
	// laid over these defaults field by field, so neither carries the other's
	// fields and the project root is resolved server-side in both.
	submissionConfigProperties, _ := draftArgs["config"].(map[string]any)["properties"].(map[string]any)
	planConfig := map[string]any{
		"type":                 "object",
		"description":          "Execution choices for this plan, laid over the submission's defaults field by field; the project root is resolved server-side and may not be supplied",
		"additionalProperties": false,
		"properties":           submissionConfigProperties,
	}
	defaultsConfig := map[string]any{
		"type":                 "object",
		"description":          "Execution choices every plan of the submission inherits; a plan's own config is laid over these field by field",
		"additionalProperties": false,
		"properties":           submissionConfigProperties,
	}
	submitPlanConfig := map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"properties": map[string]any{
			"key":            map[string]any{"type": "string", "description": "a-z, 0-9 and -; another plan of this submission names it as key:<key>"},
			"title":          draftArgs["title"],
			"plan":           draftArgs["plan"],
			"spec":           draftArgs["spec"],
			"brief":          draftArgs["brief"],
			"planSource":     draftArgs["planSource"],
			"specSource":     draftArgs["specSource"],
			"pictureUploads": draftArgs["pictureUploads"],
			"config":         planConfig,
			"needs":          map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "An item id from factory_list, or key:<key> for an earlier plan of this submission"},
			"notAlongside":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "An item id from factory_list, or key:<key> for another plan of this submission"},
			"backlogEntryId": map[string]any{"type": "string", "description": "Opaque backlog entry id from factory_backlog_list; the entry must still be open and is marked started with this plan's item"},
			"priority":       priorityArg,
		},
		"required": []string{"key", "title"},
	}
	revisionArgs := map[string]any{
		"projectId": projectID, "itemId": itemID, "requestId": requestID,
		"expectedVersion": expectedVersion,
		"proposalId":      map[string]any{"type": "string", "description": "Opaque proposal id from factory_revision_pending"},
		"proposalVersion": map[string]any{"type": "integer", "minimum": 1, "description": "The proposal version this request was made against"},
		"attemptId":       map[string]any{"type": "string", "description": "The assessment attempt the journal recorded, as factory_revision_pending or the claim reported it"},
	}
	backlogLinkArgs := map[string]any{
		"type":        "array",
		"description": "References the entry carries; an issue or a url is the common case",
		"items": map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"properties": map[string]any{
				"kind":  map[string]any{"type": "string", "enum": []string{backlogLinkIssue, backlogLinkPR, backlogLinkItem, backlogLinkFinding, backlogLinkEntry, backlogLinkURL}},
				"ref":   map[string]any{"type": "string", "description": "An issue or item reference, or an https URL for kind url"},
				"title": map[string]any{"type": "string"},
			},
			"required": []string{"kind", "ref"},
		},
	}
	revisionRequired := []string{"projectId", "itemId", "requestId", "expectedVersion", "proposalId", "proposalVersion", "attemptId"}
	readItem := func(extra map[string]any, required ...string) map[string]any {
		properties := map[string]any{"projectId": projectID, "itemId": itemID}
		for name, schema := range extra {
			properties[name] = schema
		}
		return map[string]any{
			"type":                 "object",
			"properties":           properties,
			"required":             append([]string{"projectId", "itemId"}, required...),
			"additionalProperties": false,
		}
	}
	return []map[string]any{
		{
			"name":        factoryToolProjects,
			"description": "List the opaque project ids this client holds factory authority on, with the capabilities it holds on each. Call factory_defaults on a project for what a draft there inherits and which fields a draft must send itself. Each entry also carries the project's name and, when its origin remote is known, its repository as host/owner/repo, to match against a checkout's own remote.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolDefaults,
			"description": "Read what a draft inherits in one project before you write one: each inheritable field's effective value and where it comes from, the fields nothing fills and a draft must state itself, the repositories and models a route may name, and the settings version an approval is checked against. Requires the read capability.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"projectId": projectID},
				"required":             []string{"projectId"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolList,
			"description": "List one project's work items and their versions. A discarded draft is left out unless includeDiscarded is set, and an archived item (closed or discarded more than a day ago) is left out unless includeClosed is set. Requires the read capability.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId":        projectID,
					"includeDiscarded": map[string]any{"type": "boolean", "description": "List the drafts that were discarded too; the default list leaves them out"},
					"includeClosed":    map[string]any{"type": "boolean", "description": "List the closed and discarded items archived more than a day ago too; the default list leaves them out"},
				},
				"required":             []string{"projectId"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolGet,
			"description": "Read one work item: its plan, spec, effective configuration, version, state, decision, latest outcome and recent history. A stopped item's explain says what happened, its cause, what was tried and the recommended action. Requires the read capability.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"projectId": projectID, "itemId": itemID},
				"required":             []string{"projectId", "itemId"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolStatus,
			"description": "Read why work items stopped and who has their next move: per item its state, cause, next step, who it waits on and since when, and its worker. A stopped item's explain says what happened, its cause, what was tried and the recommended action. Name one item, or none for every item of the project. Set detail to include the checkout and merge fields. Requires the read capability.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID,
					"itemId":    map[string]any{"type": "string", "description": "Opaque work item id; omit for every item of the project"},
					"detail":    map[string]any{"type": "boolean", "description": "Include the whole served status: checkout head, unpushed commits, mergeability and the rest"},
				},
				"required":             []string{"projectId"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolHealth,
			"description": "Read how the factory's own machinery is doing: the scheduler, the forge's pause, the items it cannot read, and any pending daemon restart. Requires the read capability. An answer of unavailable means this bridge does not derive it, not that the factory is well.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"projectId": projectID},
				"required":             []string{"projectId"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolReviewStats,
			"description": "Read per reviewer model review statistics over a window: reviews, sending-back findings per review, the clean rate, the fixed rate from finding answers, CI escapes, and median and p90 duration. Requires the read capability. days defaults to 7 and is at most 30.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID,
					"days":      map[string]any{"type": "integer", "minimum": 1, "description": "The window in days; default 7, at most 30"},
				},
				"required":             []string{"projectId"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolActivity,
			"description": "Read the newest of one item's journal entries, newest first: each entry's time, kind, message, and the effect or decision it names. Requires the read capability.",
			"inputSchema": readItem(map[string]any{
				"limit": map[string]any{"type": "integer", "minimum": 0, "description": "How many entries to answer, newest first; default 5, at most 50"},
			}),
		},
		{
			"name":        factoryToolTranscript,
			"description": "Read the tail of one item's worker transcript: the last turns of the conversation, cut to a bounded size. Requires the read capability. It starts no worker, so a parked worker answers its stored transcript.",
			"inputSchema": readItem(map[string]any{
				"turns": map[string]any{"type": "integer", "minimum": 0, "description": "How many of the newest turns to answer; default 3, at most 20"},
			}),
		},
		{
			"name":        factoryToolTimeline,
			"description": "Read where one item's time went: the spans its journal accounts for and their totals, over a window of at most three days back. Requires the read capability.",
			"inputSchema": readItem(map[string]any{
				"since": map[string]any{"type": "string", "description": "Start of the window as RFC 3339; default 12 hours ago, at most 3 days ago"},
			}),
		},
		{
			"name":        factoryToolChanges,
			"description": "Read what changed since the cursor you last held: the items whose journal entries moved, each with its state, who it waits on now and the entries that are new, plus the cursor to send next time. Call it with no cursor first to establish the point to read from; that call answers no changes. Requires the read capability.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID,
					"cursor":    map[string]any{"type": "string", "description": "The cursor an earlier call answered; omit on the first call"},
				},
				"required":             []string{"projectId"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolCreateDraft,
			"description": "Create a draft work item from a plan and spec, optionally naming the items it needs and the items it never runs beside. The plan and the spec may be given as text or as a file in the item's repository (planSource, specSource), not both for one field. Call factory_defaults first to see which fields this project fills and which you must send. Requires the createDraft capability. Returns the stored draft, its id and version, and a Studio link, with the plan and spec byte counts and digests. The answer's planCheck lists files and symbols the plan names that are not on the target branch. With backlogEntryId, the draft starts that backlog entry: it must be this project's and still open, and the entry is marked started with the item in the same request. With dryRun, checks the whole call and answers what it would store — the resolved configuration with each field's source, the digests and the edges — without writing anything, so the request id can be sent again for real.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "requestId": requestID,
					"title": draftArgs["title"], "plan": draftArgs["plan"], "spec": draftArgs["spec"],
					"brief":      draftArgs["brief"],
					"planSource": draftArgs["planSource"], "specSource": draftArgs["specSource"],
					"pictureUploads": draftArgs["pictureUploads"],
					"needs":          draftArgs["needs"], "notAlongside": draftArgs["notAlongside"],
					"config":         draftArgs["config"],
					"priority":       draftArgs["priority"],
					"backlogEntryId": map[string]any{"type": "string", "description": "Opaque backlog entry id from factory_backlog_list; the entry is marked started with this item"},
					"submissionId":   map[string]any{"type": "string", "description": "An existing submission's id: this draft joins it as its last member"},
					"dryRun":         dryRunArg,
				},
				"required":             []string{"projectId", "requestId", "title", "config"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolSubmitPlans,
			"description": "Submit a feature's plans in one call: list them in the order they should run, and each becomes a draft, in that order. Call factory_defaults first to see which fields this project fills and which you must send. Write a need on another plan of the submission as key:<key>; a need on an item that already exists uses its id from factory_list. Give the feature's spec once at the top level and every plan inherits it; a plan that states its own uses that one. A plan with no spec at all is allowed but gives its worker only the plan, with nothing to check the work against. Requires createDraft on every repository the plans name, and nothing is written unless every plan is accepted. State expectedPlans — the number of plans you mean to send — and a plan list that is not that length is refused before anything happens; a plan count is the cheapest guard against a truncated submission. Returns each plan with the plan and spec byte counts and digests. approve is only for a client allowed to approve, and a draft is approved only when it states expectedChecks or sets noRequiredCIAcknowledged: a call asking to approve is refused whole when any plan's resolved configuration leaves both unstated. With dryRun, checks the whole submission and answers what it would store, each plan's refusal included and a plan whose resolved configuration leaves both unstated answering approvalRefusal, without writing anything.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "requestId": requestID,
					"title":    map[string]any{"type": "string", "description": "The feature the plans belong to"},
					"defaults": defaultsConfig,
					"plans":    map[string]any{"type": "array", "items": submitPlanConfig, "description": "The plans, in the order they run"},
					"spec": map[string]any{
						"type":        "string",
						"description": "The design document every plan of this submission inherits; a plan that gives neither spec nor specSource takes this one. Send it once here rather than once per plan",
					},
					"specSource": map[string]any{
						"type":                 "object",
						"description":          "A file in this item's repository to read the submission's spec from, instead of sending it; a plan that gives neither spec nor specSource takes this one",
						"additionalProperties": false,
						"properties": map[string]any{
							"ref":  map[string]any{"type": "string", "description": "A branch on the forge, or a full commit id"},
							"path": map[string]any{"type": "string", "description": "A path relative to the repository root"},
						},
						"required": []string{"ref", "path"},
					},
					"expectedPlans": map[string]any{
						"type":        "integer",
						"minimum":     0,
						"description": "How many plans this call means to send; a different number is refused before anything is written",
					},
					"submissionId": map[string]any{
						"type":        "string",
						"description": "An existing submission's id from a previous call: these plans join it after its last member, in this order. The call's title is ignored and the submission keeps its own, and its edges may name the call's own earlier plans as key:<key> or a member by item id",
					},
					"priority": priorityArg,
					"dryRun":   dryRunArg,
					"approve": map[string]any{
						"type":                 "object",
						"description":          "Only for a client allowed to approve",
						"additionalProperties": false,
						"properties": map[string]any{
							"authority": map[string]any{"type": "string", "enum": []string{factoryAuthorityUserDirected, factoryAuthorityStanding}, "description": "Must match the authority configured on this client's grant"},
						},
						"required": []string{"authority"},
					},
				},
				"required":             []string{"projectId", "requestId", "title", "plans"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolUpdateDraft,
			"description": "Replace an unapproved draft's content, edges included, after normal validation. The plan and the spec may be given as text or as a file in the item's repository, not both for one field, and refreshSources re-reads the files the draft already records. Requires the editDraft capability. The item's identity, project and repository cannot move, and a queued item cannot be edited. Returns the stored draft with the plan and spec byte counts and digests. The answer's planCheck lists files and symbols the plan names that are not on the target branch. With backlogEntryId, the replacement starts that backlog entry: it must be this project's and still open, and the entry is marked started with the item in the same request. With dryRun, checks the whole call and answers what it would store, without writing anything.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "itemId": itemID, "requestId": requestID,
					"expectedVersion": expectedVersion,
					"title":           draftArgs["title"], "plan": draftArgs["plan"], "spec": draftArgs["spec"],
					"brief":      draftArgs["brief"],
					"planSource": draftArgs["planSource"], "specSource": draftArgs["specSource"],
					"pictureUploads": draftArgs["pictureUploads"],
					"refreshSources": map[string]any{"type": "boolean", "description": "Re-read every file this draft records, at the ref it recorded, and replace the text where the file moved"},
					"needs":          draftArgs["needs"], "notAlongside": draftArgs["notAlongside"],
					"config":         draftArgs["config"],
					"priority":       draftArgs["priority"],
					"backlogEntryId": map[string]any{"type": "string", "description": "Opaque backlog entry id from factory_backlog_list; the entry is marked started with this item"},
					"submissionId":   map[string]any{"type": "string", "description": "An existing submission's id: this draft joins it as its last member, or an empty string takes it out of its submission; omit to leave the draft where it is"},
					"dryRun":         dryRunArg,
				},
				"required":             []string{"projectId", "itemId", "requestId", "expectedVersion", "title", "config"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolApproveAndQueue,
			"description": "Approve the exact stored draft and queue it, recording this client's provenance. Requires the approveAndQueue capability and the configured approval authority.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "itemId": itemID, "requestId": requestID,
					"expectedVersion": expectedVersion,
					"authority":       map[string]any{"type": "string", "enum": []string{factoryAuthorityUserDirected, factoryAuthorityStanding}, "description": "Must match the authority configured on this client's grant"},
				},
				"required":             []string{"projectId", "itemId", "requestId", "expectedVersion", "authority"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolAccept,
			"description": "Accept the newest round's known findings and carry the item on to ready: a person's readiness decision, never a way past CI, a need or a blocking finding. Requires the approveAndQueue capability and the configured approval authority; read, createDraft, editDraft or answerQuestion alone cannot accept.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "itemId": itemID, "requestId": requestID,
					"expectedVersion": expectedVersion,
					"decisionId":      map[string]any{"type": "string", "description": "The stop this acceptance answers, from factory_get"},
					"reason":          map[string]any{"type": "string", "description": "The person's reason for accepting the known findings"},
					"authority":       map[string]any{"type": "string", "enum": []string{factoryAuthorityUserDirected, factoryAuthorityStanding}, "description": "Must match the authority configured on this client's grant"},
				},
				"required":             []string{"projectId", "itemId", "requestId", "expectedVersion", "decisionId", "reason", "authority"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolAnswerQuestion,
			"description": "Answer the open question on one item. A user_directed answer asserts the operator's instruction; a delegated answer is only admitted while the project's delegation toggle is on and this client is the designated one. When the question offers choices (factory_get's decision.choices), answering with a choice's label takes that choice.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "itemId": itemID, "requestId": requestID,
					"expectedVersion": expectedVersion,
					"decisionId":      map[string]any{"type": "string"},
					"answer":          map[string]any{"type": "string"},
					"authority":       map[string]any{"type": "string", "enum": []string{factoryAuthorityUserDirected, factoryAuthorityDelegated}},
				},
				"required":             []string{"projectId", "itemId", "requestId", "expectedVersion", "decisionId", "answer", "authority"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolRevisionPending,
			"description": "List one project's plan revisions whose assessment is waiting for a planner, with the candidate hash, base revision and attempt id each is bound to. Requires the read and assessPlanChanges capabilities.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"projectId": projectID},
				"required":             []string{"projectId"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolRevisionClaim,
			"description": "Claim one proposal's assessment attempt and receive the assignment to judge. The claim is journalled before this returns, so an attempt whose answer is lost stays uncertain until the user retries it. Requires the assessPlanChanges capability.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"properties":           revisionArgs,
				"required":             revisionRequired,
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolRevisionAssess,
			"description": "Deliver the assessment of the attempt this client claimed. A routine clarification is authorized only while the project delegates planners to this client and its grant carries approveRoutineRevision; anything else is recorded and left for the operator. Requires the assessPlanChanges capability.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "itemId": itemID, "requestId": requestID,
					"expectedVersion": expectedVersion,
					"proposalId":      revisionArgs["proposalId"],
					"proposalVersion": revisionArgs["proposalVersion"],
					"attemptId":       revisionArgs["attemptId"],
					"assessment": map[string]any{
						"type":                 "object",
						"description":          "The planner's judgement, bound to the exact candidate it judged",
						"additionalProperties": false,
						"properties": map[string]any{
							"classification":   map[string]any{"type": "string", "enum": []string{"routine_clarification", "scope_change", "needs_user"}},
							"reason":           map[string]any{"type": "string"},
							"affectedEffectId": map[string]any{"type": "string", "description": "An effect this item already carries, if the planner believes one is affected"},
							"affectedWorkerId": map[string]any{"type": "string", "description": "A worker this item already carries, if the planner believes one is affected"},
							"recommendation":   map[string]any{"type": "string", "enum": []string{"amend", "follow_up"}},
							"strategy":         map[string]any{"type": "string", "enum": []string{"wait_safe", "interrupt", "hold"}, "description": "A recommendation only: it interrupts nothing and claims no pause"},
							"assessorId":       map[string]any{"type": "string"},
							"candidateHash":    map[string]any{"type": "string", "description": "Must equal the candidate the claim named"},
							"baseRevision":     map[string]any{"type": "integer", "minimum": 1, "description": "Must equal the base revision the claim named"},
						},
						"required": []string{"classification", "reason", "recommendation", "strategy", "assessorId", "candidateHash", "baseRevision"},
					},
				},
				"required": append(append([]string{}, revisionRequired...), "assessment"),
			},
		},
		{
			"name":        factoryToolBacklogList,
			"description": "List one project's backlog entries in rank order: work that is not a plan yet. The backlog is what a person, a thread or another agent wrote. Review notes are findings the factory filed from a review — the nits it did not repair and the findings a person accepted, carrying the review tag, a finding link and source kind factory — and are listed only when asked for with kind notes. The result's notes is the number of open review notes the project holds. Requires the backlog capability.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID,
					"kind": map[string]any{
						"type":        "string",
						"enum":        []string{"written", "notes"},
						"description": "Which list: written (the default) is the backlog someone wrote; notes is the review notes the factory filed",
					},
				},
				"required":             []string{"projectId"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolBacklogAdd,
			"description": "Add an entry to the bottom of one project's backlog, recorded as this client's. Requires the backlog capability.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "requestId": requestID,
					"title":    map[string]any{"type": "string", "description": "At most 200 runes"},
					"notes":    map[string]any{"type": "string", "description": "Markdown, at most 64 KiB"},
					"tags":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"links":    backlogLinkArgs,
					"priority": priorityArg,
				},
				"required":             []string{"projectId", "requestId", "title"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolBacklogUpdate,
			"description": "Edit, drop or reopen one backlog entry, or move it beside a neighbour. Only the fields it names change, and it cannot delete. Requires the backlog capability; use factory_create_draft with backlogEntryId to start it.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "requestId": requestID,
					"entryId":         map[string]any{"type": "string", "description": "Opaque backlog entry id"},
					"expectedVersion": map[string]any{"type": "integer", "minimum": 1, "description": "The entry version this request was made against"},
					"title":           map[string]any{"type": "string"},
					"notes":           map[string]any{"type": "string"},
					"tags":            map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"links":           backlogLinkArgs,
					"priority":        backlogUpdatePriorityArg,
					"state":           map[string]any{"type": "string", "enum": []string{backlogOpen, backlogDropped}, "description": "Drop or reopen; a start is factory_create_draft's"},
					"before":          map[string]any{"type": "string", "description": "Move above this entry id"},
					"after":           map[string]any{"type": "string", "description": "Move below this entry id"},
				},
				"required":             []string{"projectId", "entryId", "requestId", "expectedVersion"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolQueue,
			"description": "Read one project's queue in the order it runs: the lanes the host runs, how many this project's items hold, and per item its rank, whether it holds a lane, why it waits, the needs it was approved against with their states, and the submission it came from. Requires the read capability.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"projectId": projectID},
				"required":             []string{"projectId"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolRank,
			"description": "Move one item in its project's queue: immediately before or after the neighbour it names, or to the bottom of the queue when it names neither. A neighbour must be an item of the same project. Requires the editDraft capability.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "itemId": itemID, "requestId": requestID,
					"expectedVersion": expectedVersion,
					"before":          map[string]any{"type": "string", "description": "Item id from factory_queue to place this item immediately before"},
					"after":           map[string]any{"type": "string", "description": "Item id from factory_queue to place this item immediately after"},
				},
				"required":             []string{"projectId", "itemId", "requestId", "expectedVersion"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolSetEdges,
			"description": "Replace one item's needs and not-alongside edges. A need may only change while the item has not started, edges stay inside one project and repository, and a need may not make a cycle. Requires the editDraft capability.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "itemId": itemID, "requestId": requestID,
					"expectedVersion": expectedVersion,
					"needs":           draftArgs["needs"],
					"notAlongside":    draftArgs["notAlongside"],
				},
				"required":             []string{"projectId", "itemId", "requestId", "expectedVersion"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolAct,
			"description": "Run one control on one or more factory items. A stop pauses an item — its checks and review wait while it is paused and resume continues it — and close is the one manual end, with an optional closePR that also closes the pull request. The controls are retry, stop, resume, close, reconcile, drop_need, adopt_head, delivery_choice, recover, stop_worker, discard or set_route, and the holds are hold, extend_hold, release_hold and take_over. Hold an item before changing its branch outside the factory: while the hold stands the factory starts nothing on it, and only its owner may act on it. extend_hold moves the end time while the owner is still working, release_hold hands the work back to the factory with mode continue or finished, and take_over passes the hold to another person. A hold must never be left behind, so release it when the outside work is done. set_route moves the implementer, reviewer or follow-up reviewer route of approved items that are not waiting on a decision (queued, checking, reviewing, implementing, repairing, recovering, ready) without a retry or any rounds: pass the new route(s) once on the call and list every item to move. A worker that is running keeps its model; the next worker the factory starts for the role uses the new route. Items that are over, drafts and items with an authorized plan amendment waiting are refused, which refuses the whole call, so leave them out. The status's actions list is what the item admits now; an action it does not name is refused with the reason. Naming several items is one call and one confirmation: every item is checked before any is written, and a repeat of the same request id replays. Two kinds are host-scoped instead and name no item: set_routes re-points the named model routes on every item in flight (or the items its itemIds and projectRoot narrow it to) and answers one result per item, and pause and a resume that names no item halt and release the host's factory. A resume that names items is the item control above: it continues the paused items and leaves the host's factory alone. Requires the operate capability. Approve, answer and accept have tools of their own.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "requestId": requestID,
					"action": map[string]any{
						"type":        "string",
						"enum":        factoryActActions(),
						"description": "The control to run, named by the item's actions; set_routes, pause and the host resume are host-scoped and take no item",
					},
					"reason": map[string]any{"type": "string", "description": "Why this was done; optional where the action does not demand it, and recorded in the bridge log. A retry's reason is shown to the worker that continues the item. Say what you observed. Do not say the review is clean or tell the worker what to skip: the worker has the review's findings and goes by them."},
					"implementerRouting": map[string]any{
						"type":        "object",
						"description": "set_route only: the route new implementer workers start on, {\"model\": \"<provider>/<model>\", \"thinking\": \"<level>\"} or {\"agent\": \"<name>\", \"options\": {\"model\": \"<value>\"}} for an external agent from the user's settings, never both; omit to leave the implementer route as it is",
					},
					"reviewerRouting": map[string]any{
						"type":        "object",
						"description": "set_route only: the route new reviewer workers start on, {\"model\": \"<provider>/<model>\", \"thinking\": \"<level>\"} or {\"agent\": \"<name>\", \"options\": {\"model\": \"<value>\"}} for an external agent from the user's settings, never both; omit to leave the reviewer route as it is",
					},
					"followUpReviewerRouting": map[string]any{
						"type":        "object",
						"description": "set_route only: the route reviewers of later rounds start on, a model or an external agent as reviewerRouting takes; omit to leave it as it is",
					},
					"routes": map[string]any{
						"type":                 "object",
						"description":          "For set_routes: the model routes to re-point. Only the roles named change, and an absent role keeps its route",
						"additionalProperties": false,
						"properties": map[string]any{
							"implementer":      routing,
							"reviewer":         routing,
							"followUpReviewer": routing,
						},
					},
					"projectRoot": map[string]any{"type": "string", "description": "For set_routes: narrow the change to one project's items; the project this call names by default"},
					"by":          map[string]any{"type": "string", "description": "For pause: who set it, recorded with the reason the factory is held; an empty name reads as the operator"},
					"itemIds": map[string]any{
						"type":        "array",
						"items":       map[string]any{"type": "string"},
						"description": "For set_routes: narrow the change to these items; an id naming nothing is skipped, not an error",
					},
					"items": map[string]any{
						"type":        "array",
						"description": "The items to act on, each at the version it was read at; all of them are checked before any is written. Required for every item-scoped action, and refused on a host-scoped one",
						"items": map[string]any{
							"type":                 "object",
							"additionalProperties": false,
							"properties": map[string]any{
								"itemId":          itemID,
								"expectedVersion": expectedVersion,
								"rounds":          map[string]any{"type": "integer", "minimum": 0, "description": "Additional retry rounds a retry grants"},
								"merges":          map[string]any{"type": "integer", "minimum": 0, "description": "Additional conflict merges a retry grants past the merge cap"},
								"needId":          map[string]any{"type": "string", "description": "The need a drop_need drops; omit for the one the decision names"},
								"head":            map[string]any{"type": "string", "description": "The head an adopt_head adopts: the call is refused if the pull request's head is no longer this one"},
								"choice":          map[string]any{"type": "string", "enum": factoryDeliveryChoices, "description": "The delivery choice a delivery_choice makes: finish ends the run where the merged pull request left it, new_pr continues it in a new pull request, hand_over moves its work to a new draft"},
								"brief":           map[string]any{"type": "string", "description": "The person's words for what a new_pr round does, or the plan a hand_over draft starts from; optional"},
								"holdId":          map[string]any{"type": "string", "description": "The hold a take_over, extend_hold or release_hold names, as the status served it"},
								"until":           map[string]any{"type": "string", "format": "date-time", "description": "When a hold ends; an agent's hold is at most 24 hours ahead"},
								"for":             map[string]any{"type": "string", "description": "The person an agent's hold acts for, when known"},
								"mode":            map[string]any{"type": "string", "enum": []string{"continue", "finished"}, "description": "What a release_hold says: carry on from the branch, or review finished work"},
								"stopStep":        map[string]any{"type": "boolean", "description": "On hold: cancel the running step now instead of waiting for it to end"},
							},
							"required": []string{"itemId", "expectedVersion"},
						},
					},
				},
				"required":             []string{"projectId", "requestId", "action"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolDiscard,
			"description": "Discard one or more drafts that were never approved, in one all-or-nothing call. Only a draft can be discarded: an item that has started or finished is stopped, not discarded, and a discard cannot be undone — a draft you need again is made with a new request id. A draft a live item still needs must be discarded together with that item, or the request is refused naming it. Requires the editDraft capability on every item's repository. Answers each item's id, version and state.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "requestId": requestID,
					"reason": map[string]any{"type": "string", "description": "Why the drafts were thrown away; optional, at most 500 characters, journalled with the discard"},
					"items": map[string]any{
						"type":        "array",
						"description": "The drafts to discard, each at the version it was read at; all of them end or none does",
						"items": map[string]any{
							"type":                 "object",
							"additionalProperties": false,
							"properties": map[string]any{
								"itemId":          itemID,
								"expectedVersion": expectedVersion,
							},
							"required": []string{"itemId", "expectedVersion"},
						},
					},
				},
				"required":             []string{"projectId", "requestId", "items"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolSetPriority,
			"description": "Move one or more work items into one queue priority tier in a single all-or-nothing call, and answer each item's own tier, effective tier and the donor that raises it. Requires the editDraft capability on every item's repository. A stale version or an ending item refuses the whole call, and a move to normal resets a prioritized item.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId": projectID, "requestId": requestID,
					"priority": map[string]any{
						"type":        "string",
						"enum":        []string{contract.FactoryPriorityUrgent, contract.FactoryPriorityHigh, contract.FactoryPriorityNormal, contract.FactoryPriorityLow},
						"description": "The queue tier every named item moves to",
					},
					"reason": map[string]any{"type": "string", "description": "Why the items were moved; optional, at most 500 characters, journalled with the change"},
					"items": map[string]any{
						"type":        "array",
						"description": "The items to move, each at the version it was read at; all of them move or none does",
						"items": map[string]any{
							"type":                 "object",
							"additionalProperties": false,
							"properties": map[string]any{
								"itemId":          itemID,
								"expectedVersion": expectedVersion,
							},
							"required": []string{"itemId", "expectedVersion"},
						},
					},
				},
				"required":             []string{"projectId", "requestId", "priority", "items"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolMerge,
			"description": "Merge one item's reviewed pull requests, in the order given, and optionally complete the item afterwards. The pull requests must be the ones the item linked, at exactly the heads and bases reviewed: a head that moved is refused with a conflict and needs a fresh review and a fresh confirmation. The factory's own gates are unchanged — required checks, review evidence, readiness, order and conflicts are all rechecked, so this refuses exactly as the Studio's button does. Requires the merge capability. Under user_directed it needs a confirmation for this exact item and set of heads; under standing merge authority it runs without one.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId":       projectID,
					"itemId":          itemID,
					"requestId":       requestID,
					"expectedVersion": expectedVersion,
					"pullRequests": map[string]any{
						"type":        "array",
						"description": "The reviewed pull requests, in the order they merge; name each pull request's forgeId, or its GitHub nodeId when forgeId is not given",
						"items": map[string]any{
							"type":                 "object",
							"additionalProperties": false,
							"properties": map[string]any{
								"repoId":  map[string]any{"type": "string", "description": "The repository id the pull request is in"},
								"number":  map[string]any{"type": "integer", "minimum": 1},
								"forgeId": map[string]any{"type": "string", "description": "The pull request's id on its forge, as the item's link recorded it"},
								"nodeId":  map[string]any{"type": "string", "description": "GitHub's node id for the pull request, needed only when forgeId is not given"},
								"headSha": map[string]any{"type": "string", "description": "The head that was reviewed"},
								"baseRef": map[string]any{"type": "string", "description": "The base that was reviewed"},
							},
							"required": []string{"repoId", "number", "headSha", "baseRef"},
						},
					},
					"strategy": map[string]any{
						"type":        "string",
						"enum":        []string{"merge", "squash", "rebase"},
						"description": "The reviewed merge strategy; required, and the factory applies nothing else",
					},
					"complete": map[string]any{
						"type":        "boolean",
						"description": "Complete the item once every reviewed merge confirms",
					},
					"runChoice": map[string]any{
						"type":        "string",
						"enum":        []string{"continue", "request_stop"},
						"description": "What happens to the item's own run while the batch merges: required when the item's run is active, refused when it names neither",
					},
					"authority": map[string]any{
						"type":        "string",
						"enum":        []string{factoryAuthorityUserDirected, factoryAuthorityStanding},
						"description": "The authority this call believes it holds; ignored for a built-in session, and checked against the configured grant for an MCP client",
					},
				},
				"required":             []string{"projectId", "itemId", "requestId", "expectedVersion", "pullRequests", "strategy"},
				"additionalProperties": false,
			},
		},
		{
			"name":        factoryToolComplete,
			"description": "Declare one item's business outcome: complete it, or reopen a completed item. Completion snapshots the goal, the criteria the latest approval bound it to, and the assessment and pull-request links the item carries, into an append-only record; it neither starts nor stops the item's run. Reopening retires that record without rewriting it. Requires the merge capability, with the same authority as merging: a confirmation for this exact item, or a standing grant recorded for merge itself.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"projectId":       projectID,
					"itemId":          itemID,
					"requestId":       requestID,
					"expectedVersion": expectedVersion,
					"reopen": map[string]any{
						"type":        "boolean",
						"description": "Reopen a completed item instead of completing it",
					},
					"authority": map[string]any{
						"type":        "string",
						"enum":        []string{factoryAuthorityUserDirected, factoryAuthorityStanding},
						"description": "The authority this call believes it holds; ignored for a built-in session, and checked against the configured grant for an MCP client",
					},
				},
				"required":             []string{"projectId", "itemId", "requestId", "expectedVersion"},
				"additionalProperties": false,
			},
		},
	}
}
