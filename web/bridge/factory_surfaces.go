package bridge

// Factory surface parity (factory-manager design D2).
//
// The MCP surface fell behind the Studio because nothing noticed. A command the
// controller accepts could be reachable from a Studio click and from no tool,
// and the gap stayed invisible until somebody wanted it — which is how the run
// controls, the stop card's reasons and the factory's health all went missing.
//
// These two tables are the record, and the tests beside them hold the tables to
// the controller and to the tools that exist. A command kind that arrives
// without a surface fails a test rather than quietly going missing, and a table
// that names a tool nobody defines fails too.
//
// Every kind is one of three things:
//
//   - served by a named tool of its own;
//   - run through factory_act, the one tool the run controls share (design D4),
//     so nine actions do not become nine tool descriptions in a local model's
//     context;
//   - Studio-only, with a written reason, because a client's authority is a
//     grant over named actions of a run and something about this one is not
//     that.
//
// The reads are recorded the same way, so "the Studio reads this and Marshal
// cannot" is a line in a table with a reason rather than a discovery.

// factorySurface is where one command kind or one read route is reachable from
// an agent: the MCP tool that serves it, or the reason it is the Studio's alone.
// Exactly one of the two is set.
type factorySurface struct {
	// Tool is an MCP tool name: factory_act for a run control, the tool's own
	// name for a kind that keeps one.
	Tool string
	// StudioOnly is the reason a client may not take this, in the bridge's
	// words. It is empty when Tool names a tool.
	StudioOnly string
}

// factoryCommandSurfaces maps every command kind factoryApplyCommandFrom's
// switch accepts to the surface that serves it, or to the reason it has none.
//
// TestEveryCommandKindHasASurface reads that switch with go/ast and fails on a
// kind missing here, so this table cannot drift from the controller the way the
// tool list once drifted from the Studio.
var factoryCommandSurfaces = map[string]factorySurface{
	// Decisions, each with its own tool and its own description: these are the
	// consequential ones, and each deserves a grant of its own rather than a
	// case inside factory_act (design D4).
	"approve": {Tool: factoryToolApproveAndQueue},
	"accept":  {Tool: factoryToolAccept},
	"answer":  {Tool: factoryToolAnswerQuestion},

	// Authoring. A draft is created, changed and thrown away by the three tools
	// the authoring specs already serve; a discard is the batch tool rather
	// than a factory_act action, so a set of drafts ends all-or-nothing (spec 1
	// D1). Both surfaces exist for it and the dedicated one is the wider.
	"discard": {Tool: factoryToolDiscard},

	// The run controls, all through factory_act: retry, stop, drop a need,
	// adopt a head, reconcile, recover, answer a continued run's delivery
	// decision, stop a stuck worker's runtime, and change an approved item's
	// routes (design D4). What an item admits now is its status's `actions`, so
	// one tool with one action argument is the whole surface. The set is
	// factoryRunControls', which is also that tool's own `action` enum, so the
	// two cannot disagree about how many controls there are. The last three
	// arrived with the commands themselves (#416, #421, #433) and this record
	// was not brought with them, which is the drift
	// TestEveryCommandKindHasASurface exists to catch.
	"retry":           {Tool: factoryToolAct},
	"stop":            {Tool: factoryToolAct},
	"resume":          {Tool: factoryToolAct},
	"close":           {Tool: factoryToolAct},
	"drop_need":       {Tool: factoryToolAct},
	"adopt_head":      {Tool: factoryToolAct},
	"soft_start":      {Tool: factoryToolAct},
	"reconcile":       {Tool: factoryToolAct},
	"recover":         {Tool: factoryToolAct},
	"delivery_choice": {Tool: factoryToolAct},
	"stop_worker":     {Tool: factoryToolAct},
	// set_route changes an approved item's routes without a retry, so it
	// is a run control too, offered wherever the item is not over.
	"set_route":    {Tool: factoryToolAct},
	"hold":         {Tool: factoryToolAct},
	"extend_hold":  {Tool: factoryToolAct},
	"release_hold": {Tool: factoryToolAct},
	"take_over":    {Tool: factoryToolAct},
	// move changes which host an item runs on between rounds: it is an
	// operator's placement decision made from the Studio's Floor, not a client's
	// action over a run it was granted (multi-host factory design H5).
	"move": {
		StudioOnly: "moving an item between hosts is an operator's placement decision made from the Studio's Floor; no client capability covers moving it",
	},
	// set_review is whether a review is skipped when everything passes: the
	// person's decision, which an agent may only suggest in the plan.
	"set_review": {
		StudioOnly: "whether a review is skipped is the person's decision; an agent may only suggest it in the plan",
	},
	// change_decision is a person's new answer to a decision the draft rests
	// on: the decision is the person's, and the plan follows it.
	"change_decision": {
		StudioOnly: "the decision is the person's",
	},
	// set_crew is who builds and who reviews a draft: the person's choice,
	// which an agent proposes in the draft it writes.
	"set_crew": {
		StudioOnly: "who builds and reviews a draft is the person's choice; an agent proposes one in the draft it writes",
	},

	// The queue's order, its edges and its tiers. Three commands a person
	// makes about how work is ordered, each with the tool named for it.
	"rank":         {Tool: factoryToolRank},
	"set_edges":    {Tool: factoryToolSetEdges},
	"set_priority": {Tool: factoryToolSetPriority},

	// Plan revisions. A client may claim an assessment and deliver its result —
	// those are the two the authoring tools carry — and the rest of the
	// revision lifecycle is the Studio's, for the reasons their own code
	// states.
	"revision_assess_claim":  {Tool: factoryToolRevisionClaim},
	"revision_assess_result": {Tool: factoryToolRevisionAssess},
	"revision_authorize": {
		StudioOnly: "a plan revision is authorized by an authenticated Studio user or by a delegated routine assessment; a client cannot authorize one on its own account",
	},
	"revision_delivery_choice": {
		StudioOnly: "the delivery strategy of a revision belongs to an authenticated Studio user; a client's grant covers the assessment, not the choice it recommends",
	},
	"revision_follow_up_confirm": {
		StudioOnly: "a follow-up draft is confirmed by an authenticated Studio user; a client authors a draft with factory_create_draft instead",
	},
	"revision_propose": {
		StudioOnly: "the candidate plan and specification are written by the Studio's revision planner; a client's grant is over assessing one, not over authoring it",
	},
	"revision_supersede": {
		StudioOnly: "retiring a proposal is a person's decision about a candidate they were shown; no client capability covers it",
	},
	"revision_reject": {
		StudioOnly: "rejecting a proposal is a person's decision about a candidate they were shown; no client capability covers it",
	},
	"revision_assess_request": {
		StudioOnly: "the assessment intent is journalled by the bridge when the Studio's planner is asked for one; a client claims a pending assessment instead",
	},
	"revision_assess_retry": {
		StudioOnly: "retrying an assessment attempt is the planner's own bookkeeping of an attempt it claimed; a client claims a fresh assessment instead",
	},

	// The business outcome (factory-manager design D6, plan 6). Merging a
	// reviewed set and declaring the outcome are one capability with its own
	// authority: a receipt for the exact item and head, or a standing grant the
	// bridge recorded for merge itself. Nothing else implies either.
	"complete":           {Tool: factoryToolComplete},
	"reopen":             {Tool: factoryToolComplete},
	"merge_pr":           {Tool: factoryToolMerge},
	"merge_and_complete": {Tool: factoryToolMerge},
	// link_pr and refresh_pr_evidence do not depend on Studio-only state — the
	// forge evidence is resolved by the controller for whoever asks. They are
	// deliberately not run controls, and the reason is the served action list:
	// factory_act refuses an action the item's `actions` does not name, that
	// list is derived by applying each kind to a copy of the item with no forge
	// evidence (so a status makes no forge call, legibility D1), and both of
	// these need a resolved pull request before they can be applied at all.
	// Carrying them on factory_act would therefore advertise an action the item
	// can never offer. Reaching them needs either a status that reads the forge
	// or a second evidence-carrying path, and neither belongs in a plan about
	// parity.
	"link_pr": {
		StudioOnly: "linking a pull request resolves it through the forge before the apply, and factory_act only runs the actions the status's `actions` list offers — a list derived without a forge call, so this action could never be listed",
	},
	"refresh_pr_evidence": {
		StudioOnly: "refreshing evidence is a forge read taken before the apply, and factory_act only runs the actions the item's `actions` offer, which are derived without a forge call",
	},
}

// factoryReadSurfaces maps each factory GET route the Studio reads — the whole
// registered set — to the tool that answers it for an agent, or to the reason
// it does not.
//
// TestEveryFactoryReadHasASurface collects the routes from the package's own
// registration calls, so a new read route fails the test until it is recorded
// here.
var factoryReadSurfaces = map[string]factorySurface{
	"GET /api/factory/items":                   {Tool: factoryToolList},
	"GET /api/factory/items/{id}":              {Tool: factoryToolGet},
	"GET /api/factory/items/{id}/timeline":     {Tool: factoryToolTimeline},
	"GET /api/factory/statuses":                {Tool: factoryToolStatus},
	"GET /api/factory/health":                  {Tool: factoryToolHealth},
	"GET /api/factory/review-stats":            {Tool: factoryToolReviewStats},
	"GET /api/factory/queue":                   {Tool: factoryToolQueue},
	"GET /api/factory/defaults":                {Tool: factoryToolDefaults},
	"GET /api/factory/backlog":                 {Tool: factoryToolBacklogList},
	"GET /api/factory/workers/{id}/transcript": {Tool: factoryToolTranscript},

	// A single backlog entry is read out of the list tool's answer, which
	// returns every entry of the project: the Studio's editor needs one row,
	// and a client asking for one reads the same set.
	"GET /api/factory/backlog/{id}": {Tool: factoryToolBacklogList},

	// Review notes are the entries the factory filed from a review (spec B1),
	// read apart from the written backlog. The Studio's notes page reads one
	// page grouped by area; an agent asks factory_backlog_list for kind notes.
	"GET /api/factory/backlog/notes": {
		StudioOnly: "the review notes page groups and pages notes by area; an agent lists them whole through factory_backlog_list with kind notes",
	},

	// The background check's status is the Studio's own view of a host setting
	// and its open suggestions; an agent reads the notes through
	// factory_backlog_list with kind notes.
	"GET /api/factory/backlog/check": {
		StudioOnly: "the background check's status reports the host setting and its suggestion counts; a client reads the review notes through factory_backlog_list with kind notes",
	},

	// What pressing Merge stack on an item covers, in merge order. A stack
	// merge is a person's press; an agent merges one item at a time through
	// factory_merge.
	"GET /api/factory/items/{id}/merge-stack": {
		StudioOnly: "a stack merge is a person's press; an agent merges one item at a time through factory_merge",
	},

	// One item's status is read out of the status tool's answer, which returns
	// every item's status of the project: the same function derives both (fast
	// statuses spec D1), so a client asking for one item reads the same set.
	"GET /api/factory/items/{id}/status": {Tool: factoryToolStatus},

	// The work item's pictures (pictures P5): the Studio's screen shows the
	// approved pictures and the before and after screens a round left behind.
	// No client tool reads them; a client submits pictures with a draft.
	"GET /api/factory/items/{id}/pictures": {
		StudioOnly: "the work item's Pictures part shows the approved pictures and the screens its last round rendered; a client submits pictures with a draft through factory_create_draft and has no tool for reading them",
	},
	"GET /api/factory/items/{id}/pictures/{sha}": {
		StudioOnly: "one picture's bytes for the work item's Pictures part, served only for a digest the item names; no client tool reads a picture's bytes",
	},

	// What quick decisions said about the latest review's nits (spec O5): the
	// item's page marks the raised ones and, in record only, names them. No
	// client tool reads the second look.
	"GET /api/factory/items/{id}/second-look": {
		StudioOnly: "the work item's findings show which nits quick decisions raised; no client tool reads a second look",
	},

	// The Studio's own surfaces. Each is about the screen rather than the work:
	// the settings version a form polls, the host settings it writes, the local
	// drafts it edits, and the live progress line of a running worker.
	"GET /api/factory/settings-version": {
		StudioOnly: "the Studio's staleness poll for the settings form it is editing; a client reads factory_defaults, which carries the version it checks",
	},
	"GET /api/factory/host-settings": {
		StudioOnly: "host settings are the Studio's operator surface, and its PUT is the only writer; no client tool reads or changes them",
	},
	"GET /api/factory/hosts/capacity": {
		StudioOnly: "the Floor's group by host reads each host's last capacity report, as the operator sees the home's hosts; a client lists the work and reads each item's status rather than the hosts' room",
	},
	"GET /api/factory/items/{id}/progress": {
		StudioOnly: "the live progress line of a worker's checkout for the Studio's item view; a client reads the same facts from factory_status and factory_activity",
	},
	"GET /api/factory/items/{id}/overview": {
		StudioOnly: "the Studio's Overview of one item in the daemon's words; a client reads the same facts from factory_get, factory_status and factory_timeline",
	},
	"GET /api/factory/working-drafts": {
		StudioOnly: "working drafts are the Studio's local editor state for a draft not yet created; a client creates one with factory_create_draft",
	},
	"GET /api/factory/working-drafts/{id}": {
		StudioOnly: "a single working draft is the Studio's local editor state for a draft not yet created",
	},
	"GET /api/factory/working-drafts/installation": {
		StudioOnly: "whether the Studio has an installation to draft against is a browser-side setup question; a client's draft names its repository in config",
	},
	// Usage and cost are the Studio's item-view breakdown for one item and for a
	// bounded project window; a client reads the same item's status and journal,
	// and the reporting seam is deliberately local to the Studio's ledger.
	"GET /api/factory/items/{id}/usage": {
		StudioOnly: "the Studio's compact per-item cost and time breakdown; an agent answers the same question through the item status and its own local reporting rather than a provider call",
	},
	"GET /api/factory/usage": {
		StudioOnly: "the Studio's bounded project/window usage projection over the local usage ledger; it is a human-facing report, not a work command",
	},
	// The plan check is the Studio's line beside Approve (background lanes
	// 5.1); a client reads the same check on the factory_create_draft and
	// factory_update_draft answers, which carry planCheck.
	"GET /api/factory/items/{id}/plan-check": {
		StudioOnly: "the plan check beside the Studio's Approve button; a client reads the same check on the factory_create_draft and factory_update_draft answers rather than its own read tool",
	},
}

// factoryToolCapability is the capability each factory tool needs, which is what
// tools/list filters by (design D8). A tool absent from it needs none and is
// always listed: factory_projects is the answer to "what may I do", so a caller
// that holds nothing still has to be able to read it.
var factoryToolCapability = map[string]string{
	// The reads.
	factoryToolDefaults:    factoryCapabilityRead,
	factoryToolList:        factoryCapabilityRead,
	factoryToolGet:         factoryCapabilityRead,
	factoryToolStatus:      factoryCapabilityRead,
	factoryToolHealth:      factoryCapabilityRead,
	factoryToolReviewStats: factoryCapabilityRead,
	factoryToolActivity:    factoryCapabilityRead,
	factoryToolTranscript:  factoryCapabilityRead,
	factoryToolTimeline:    factoryCapabilityRead,
	factoryToolChanges:     factoryCapabilityRead,
	factoryToolQueue:       factoryCapabilityRead,

	// Authoring: creating and submitting a draft, then changing or ending one.
	factoryToolCreateDraft: factoryCapabilityCreateDraft,
	factoryToolSubmitPlans: factoryCapabilityCreateDraft,
	factoryToolUpdateDraft: factoryCapabilityEditDraft,
	factoryToolDiscard:     factoryCapabilityEditDraft,
	factoryToolRank:        factoryCapabilityEditDraft,
	factoryToolSetEdges:    factoryCapabilityEditDraft,
	factoryToolSetPriority: factoryCapabilityEditDraft,

	// The person's decisions, each under its own capability.
	factoryToolApproveAndQueue: factoryCapabilityApproveAndQueue,
	factoryToolAccept:          factoryCapabilityApproveAndQueue,
	factoryToolAnswerQuestion:  factoryCapabilityAnswerQuestion,

	// The run controls share one authority (design D4).
	factoryToolAct: factoryCapabilityOperate,

	// The business outcome shares one authority of its own (design D6).
	factoryToolMerge:    factoryCapabilityMerge,
	factoryToolComplete: factoryCapabilityMerge,

	// Assessments and the backlog keep their own capabilities.
	factoryToolRevisionPending: factoryCapabilityAssessPlanChanges,
	factoryToolRevisionClaim:   factoryCapabilityAssessPlanChanges,
	factoryToolRevisionAssess:  factoryCapabilityAssessPlanChanges,
	factoryToolBacklogList:     factoryCapabilityBacklog,
	factoryToolBacklogAdd:      factoryCapabilityBacklog,
	factoryToolBacklogUpdate:   factoryCapabilityBacklog,
}

// factoryListedCapabilities is every capability tools/list filters by, in the
// order the capability reports read them.
var factoryListedCapabilities = []string{
	factoryCapabilityRead, factoryCapabilityCreateDraft, factoryCapabilityEditDraft,
	factoryCapabilityAnswerQuestion, factoryCapabilityApproveAndQueue,
	factoryCapabilityAssessPlanChanges, factoryCapabilityBacklog, factoryCapabilityOperate,
	factoryCapabilityMerge,
}

// factoryToolsFor returns the factory tools this principal may call on at least
// one of its projects: the ones whose capability it holds, and the ones that
// need none.
//
// The list is presentation only (design D8, decision 5). A tool that is not
// listed is still authorised — or refused — by the authorizer when it is
// called, exactly as before, because a list is a hint and a grant is the
// authority. Filtering therefore never widens what a caller may do; it stops
// advertising what it may not, which costs a local model context and invites
// refusals it could have avoided.
//
// A principal whose authority cannot be resolved is shown only the tools that
// need no capability, which is a closed answer rather than an open one.
func factoryToolsFor(p mcpPrincipal, auth *factoryMCPAuthorizer) []map[string]any {
	held := factoryHeldCapabilities(p, auth)
	out := make([]map[string]any, 0, len(factoryToolCapability)+1)
	for _, definition := range factoryMCPToolDefinitions() {
		name, _ := definition["name"].(string)
		capability, filtered := factoryToolCapability[name]
		if filtered && !held[capability] {
			continue
		}
		out = append(out, definition)
	}
	return out
}

// factoryHeldCapabilities is the set of capabilities this principal holds on at
// least one project.
//
// One project is enough: the list is a property of the caller rather than of a
// project, and a client granted read on one project and operate on another is
// offered both tools. The authorizer still checks the project its call names,
// so an offering that does not hold for this project answers a refusal.
func factoryHeldCapabilities(p mcpPrincipal, auth *factoryMCPAuthorizer) map[string]bool {
	held := map[string]bool{}
	if auth == nil {
		return held
	}
	if p.Builtin {
		// A built-in session's authority is the access its project's defaults
		// and its own override resolve to, read under the policy lock like
		// every other check.
		status, err := auth.marshalStatus(p.Binding)
		if err != nil {
			return held
		}
		for _, capability := range factoryListedCapabilities {
			if marshalAccessAllows(status.Access, capability) {
				held[capability] = true
			}
		}
		return held
	}
	if auth.ws == nil {
		return held
	}
	client, ok := auth.ws.Client(p.Client.ID)
	if !ok {
		return held
	}
	for _, grant := range client.FactoryGrants {
		for _, capability := range factoryListedCapabilities {
			if auth.grantAllows(grant, capability) {
				held[capability] = true
			}
		}
	}
	return held
}
