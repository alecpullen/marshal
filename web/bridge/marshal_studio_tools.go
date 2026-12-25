package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The factory tools serve two kinds of authenticated principal, and the same
// tool must authorize whichever one is calling it.
//
// An external MCP client is authorized by its stored grant and repository
// allowlist. A built-in session is authorized by the binding the owner-only
// socket established: its project is the binding's, and its capabilities are
// that session's effective access — the project defaults with the session's or
// worker's override applied — resolved under the policy lock on every call, so
// a changed default or a revocation takes effect at the next operation.
//
// These helpers are where that choice is made, once, so no tool can pick the
// wrong authority by forgetting to branch. The identity is never read from a
// tool argument: it is the client the transport authenticated, resolved against
// the live enrollment the same way authenticateMCPPrincipal resolved it.

// The coordinator conversation's tools. Each is offered only to a verified
// built-in session whose session a coordinated task minted (see
// coordinatorToolDefinitions), so no external client and no ordinary project
// session is shown one, and none carries a task argument a caller could forge:
// the task is resolved from the session the transport authenticated.
const (
	// coordinatorToolAttention is the read-only attention summary.
	coordinatorToolAttention = "coordinator_attention"
	// coordinatorToolAssign dispatches a task's work to its target projects.
	coordinatorToolAssign = "coordinator_assign"
	// coordinatorToolAssignments reads the task's assignments and how far each
	// got.
	coordinatorToolAssignments = "coordinator_assignments"
	// coordinatorToolHandoff is the structured handoff a built-in project
	// session hands work to Marshal with. Its source is the invoking session,
	// never an argument.
	coordinatorToolHandoff = "marshal_handoff"
	// coordinatorToolCommit records what Marshal is watching until it is done,
	// or updates one it already watches (marshal-always-on D12, MA-2).
	coordinatorToolCommit = "marshal_commit"
	// coordinatorToolDecide raises one question for the person, with its
	// recommendation and its options (marshal-always-on D12, MA-2).
	coordinatorToolDecide = "marshal_decide"
)

// coordinatorMCPToolDefinitions returns every tool a coordinator conversation
// is offered: its task-scoped reads and dispatches, plus the two watching tools
// the host's one primary conversation carries.
func coordinatorMCPToolDefinitions() []map[string]any {
	return append(coordinatorTaskToolDefinitions(), coordinatorWatchToolDefinitions()...)
}

// coordinatorTaskToolDefinitions returns the tools every coordinated task's
// session is offered: the attention read and the task's own assignments.
//
// The list is separate from the fleet and factory tools on purpose. The
// attention read is read-only, and the assignment pair is task-scoped: a client
// that is not a coordinator session is refused the call rather than shown a tool
// it cannot use. None of them carries a task argument — the task is the session
// the transport authenticated.
func coordinatorTaskToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        coordinatorToolAttention,
			"description": "Read what needs a person across this host's accessible projects: pending asks, submissions awaiting confirmation and reviews that are ready, each with where it opens, plus per-source freshness. Read-only: it starts no work and changes nothing. An allClear answer means every source was read and fresh; partial means the answer covers less than the whole scope.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"name":        coordinatorToolAssign,
			"description": "Hand this coordinated task's work to its target projects. Each target names a canonical project id and the instruction for it; a target may instead name an existing thread in that project to link for observation. A target the task's access does not cover fails on its own and its siblings still dispatch. A project whose policy authorises this session to start work begins immediately; otherwise the instruction is stored as a submission awaiting the user's confirmation and the assignment reports pending, never running. Linking is observation: an existing thread is given the instruction only when the user explicitly directed it.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"requestId": map[string]any{"type": "string", "description": "This dispatch's idempotency key. Reuse it for every retry of the same targets."},
					"targets": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"projectId":   map[string]any{"type": "string", "description": "The target project's canonical id"},
								"instruction": map[string]any{"type": "string", "description": "What that project should do"},
								"threadId":    map[string]any{"type": "string", "description": "Link this existing thread in the project instead of starting a worker"},
								"steer":       map[string]any{"type": "boolean", "description": "Give the linked thread the instruction. Only valid when the user directed that thread; the bridge verifies the direction and refuses otherwise."},
							},
							"required": []string{"projectId", "instruction"},
						},
					},
				},
				"required": []string{"requestId", "targets"},
			},
		},
		{
			"name":        coordinatorToolAssignments,
			"description": "Read this coordinated task's assignments: each target project, what it was asked, whether it created a worker or linked an existing thread, its state (dispatching, pending, running, linked, failed or expired), the worker or submission it resolved to, and the revision of its newest observed result. Read-only: it starts no work.",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
	}
}

// coordinatorWatchToolDefinitions returns the two tools the host's one primary
// Marshal conversation is offered: what it is watching, and what it asks the
// person.
//
// They are the conversation's own writing hand — nothing but this conversation
// holds them, and a coordinated task that is not primary is offered neither. The
// bridge fills what a model cannot be trusted with: a commitment's identity and
// timestamps, and the state of every item a question rests on.
func coordinatorWatchToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        coordinatorToolCommit,
			"description": "Record what Marshal is watching until it is done: a title, a goal, the work items it concerns, what it waits on and what happens next. Call it again with the id of a commitment you already hold to update it — to say what it waits on now, or to settle it as done with an outcome. Every item it names must be readable in this conversation's scope; one that is not is refused, never stored.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"id":        map[string]any{"type": "string", "description": "The commitment to update; omit to record a new one"},
					"title":     map[string]any{"type": "string", "description": "What is being watched, at most 80 characters; a new commitment needs one"},
					"goal":      map[string]any{"type": "string", "description": "What has to be true for it to be done, at most 500 characters"},
					"waitingOn": map[string]any{"type": "string", "description": "One sentence saying what it waits on, at most 160 characters"},
					"next":      map[string]any{"type": "string", "description": "What happens next, at most 160 characters"},
					"itemIds":   map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "The factory work items this commitment concerns, at most 30"},
					"status":    map[string]any{"type": "string", "enum": []string{"watching", "done", "dropped"}, "description": "watching until it is done; done or dropped settles it"},
					"outcome":   map[string]any{"type": "string", "description": "What happened, when it is settled"},
				},
			},
		},
		{
			"name":        coordinatorToolDecide,
			"description": "Ask the person one question, with the option you recommend. Give the question, why it matters, the recommendation and two or three options, each of which does exactly one thing: runs a factory command as the person, opens a place (which leaves the question open), or replies to you. Name the items the question rests on in basisItemIds: the bridge records each one's state as it is now, and the question lapses by itself when one of them changes. Ask one question at a time, and only what is the person's to decide.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"question":    map[string]any{"type": "string", "description": "The question, at most 120 characters"},
					"why":         map[string]any{"type": "string", "description": "Why it matters, at most 400 characters"},
					"recommended": map[string]any{"type": "string", "description": "The id of the option you recommend"},
					"options": map[string]any{
						"type":     "array",
						"minItems": 2,
						"maxItems": 3,
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"id":    map[string]any{"type": "string", "description": "This option's id, unique in the question"},
								"label": map[string]any{"type": "string", "description": "A verb and an object, at most 32 characters"},
								"command": map[string]any{
									"type":        "object",
									"description": "Runs this factory command as the person who presses it",
									"properties": map[string]any{
										"kind":   map[string]any{"type": "string", "enum": []string{"approve", "retry", "reconcile", "stop", "merge_pr"}},
										"itemId": map[string]any{"type": "string"},
										"reason": map[string]any{"type": "string", "description": "Why, in the person's words"},
									},
									"required": []string{"kind", "itemId", "reason"},
								},
								"openItem": map[string]any{"type": "string", "description": "The item to open; opening is not answering, so the question stays open"},
								"reply":    map[string]any{"type": "string", "description": "A message sent to you as the person's own"},
							},
							"required": []string{"id", "label"},
						},
					},
					"basisItemIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "The factory items this question rests on; the bridge reads each one's state as it is now"},
				},
				"required": []string{"question", "why", "recommended", "options"},
			},
		},
	}
}

// coordinatorHandoffToolDefinitions is the handoff a built-in Studio project
// session is offered, and nothing else: it hands work to Marshal, it cannot read
// another task's assignments, and it cannot act as one.
//
// The source is not an argument. It is the session the transport authenticated,
// so a model cannot hand work off from a thread it does not hold, and the only
// identity the call resolves against is that binding.
func coordinatorHandoffToolDefinitions() []map[string]any {
	return []map[string]any{
		{
			"name":        coordinatorToolHandoff,
			"description": "Hand this thread's work to Marshal, so a coordinated task can carry it into the projects it names. Give the outcome you need and the projects it belongs to; the source is this conversation, which the bridge links itself. A target names a canonical project id or the project's name as a person says it (\"the CLI\"); a name that could be more than one project is answered with one question and nothing is dispatched. A target the task's access does not cover fails on its own and its siblings still dispatch. Marshal reports the eventual result back into this thread as an update, without starting another turn here.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"requestId": map[string]any{"type": "string", "description": "This handoff's idempotency key. Reuse it for every retry of the same handoff."},
					"outcome":   map[string]any{"type": "string", "description": "What the handoff must achieve, in this thread's words"},
					"findings":  map[string]any{"type": "string", "description": "What the targets need to know: the evidence this thread gathered"},
					"targets": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"projectId":   map[string]any{"type": "string", "description": "The target project's canonical id, when one is known"},
								"project":     map[string]any{"type": "string", "description": "The target project's name, as a person says it"},
								"instruction": map[string]any{"type": "string", "description": "What that project should do; the outcome when it states none"},
								"threadId":    map[string]any{"type": "string", "description": "Link this existing thread in the project instead of starting a worker"},
								"steer":       map[string]any{"type": "boolean", "description": "Give the linked thread the instruction. Only valid when the user directed it; the bridge verifies the direction and refuses otherwise."},
							},
						},
					},
				},
				"required": []string{"requestId", "outcome", "targets"},
			},
		},
	}
}

func (s *Server) coordinatorToolDefinitions(principal mcpPrincipal) []map[string]any {
	if !principal.Builtin {
		return nil
	}
	svc := s.coordinator
	if svc == nil || svc.store == nil || svc.openErr != nil {
		return nil
	}
	if task, ok := svc.store.BySession(principal.Binding.SessionID); ok {
		if task.Primary {
			return coordinatorMCPToolDefinitions()
		}
		// A coordinated task that is not this host's one Marshal conversation
		// reads and dispatches; the watching tools are the primary's alone.
		return coordinatorTaskToolDefinitions()
	}
	// A built-in session no task minted is an ordinary project conversation: it
	// is offered the handoff — the one way it can ask Marshal to carry work into
	// other projects — and nothing task-scoped, because it has no task to act on.
	return coordinatorHandoffToolDefinitions()
}

// coordinatorToolCall serves one coordinator tool, reporting whether the name
// was one.
//
// The only identity it accepts is the one the transport established: the
// caller's verified built-in binding. Its session is resolved to the task this
// daemon minted for it, and that task supplies the project scope, the session
// the access policy is checked against, and the scope of every assignment
// operation. An external MCP client holds no binding, so it cannot name a task at
// all — there is no task argument to forge, which is what keeps a dispatch from
// being widened by a request body.
func (s *Server) coordinatorToolCall(w http.ResponseWriter, r *http.Request, c MCPClient, id json.RawMessage, name string, args json.RawMessage) bool {
	switch name {
	case coordinatorToolAttention, coordinatorToolAssign, coordinatorToolAssignments, coordinatorToolHandoff,
		coordinatorToolCommit, coordinatorToolDecide:
	default:
		return false
	}
	binding, ok := s.marshalBindingFor(c.ID)
	if !ok {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeDenied, Message: "not a coordinator session"})
		return true
	}
	svc, err := s.coordinatorAvailable()
	if err != nil {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeUnavailable, Message: "coordinator unavailable"})
		return true
	}
	if name == coordinatorToolHandoff {
		// A handoff is the one coordinator tool an ordinary project session is
		// offered: the source is the binding's own thread, and the task it
		// joins (or opens) is resolved here rather than named by the caller.
		s.coordinatorHandoffTool(w, r, id, binding, args)
		return true
	}
	task, ok := svc.store.BySession(binding.SessionID)
	if !ok {
		// A bound session no task minted is refused rather than answered with an
		// empty all-clear: there is no scope to read, so there is nothing to
		// report and nothing to dispatch.
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeDenied, Message: "this session is not a coordinated task"})
		return true
	}
	task.Host = s.coordinatorHost()
	switch name {
	case coordinatorToolAttention:
		s.coordinatorAttentionTool(w, id, task)
	case coordinatorToolAssign:
		s.coordinatorAssignTool(w, r, id, task, args)
	case coordinatorToolAssignments:
		s.coordinatorAssignmentsTool(w, id, task)
	case coordinatorToolCommit, coordinatorToolDecide:
		// The watching tools belong to the host's one Marshal conversation and
		// to no other task, whatever its scope: a coordinated task a person
		// opened for something else is not the one that watches the host.
		if !task.Primary {
			writeFactoryToolFailure(w, id, factoryToolFailure{
				Code:    factoryCodeDenied,
				Message: "this is not the primary Marshal conversation",
			})
			return true
		}
		if name == coordinatorToolCommit {
			s.coordinatorCommitTool(w, id, task, args)
		} else {
			s.coordinatorDecideTool(w, id, task, args)
		}
	}
	return true
}

// marshalCommitArgs is one marshal_commit call: what Marshal is watching.
type marshalCommitArgs struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Goal      string   `json:"goal"`
	WaitingOn string   `json:"waitingOn"`
	Next      string   `json:"next"`
	ItemIDs   []string `json:"itemIds"`
	Status    string   `json:"status"`
	Outcome   string   `json:"outcome"`
}

// marshalDecideArgs is one marshal_decide call: one question, its options, and
// the items it rests on.
type marshalDecideArgs struct {
	Question     string                           `json:"question"`
	Why          string                           `json:"why"`
	Recommended  string                           `json:"recommended"`
	Options      []contract.MarshalDecisionOption `json:"options"`
	BasisItemIDs []string                         `json:"basisItemIds"`
}

// coordinatorCommitTool records or updates one commitment (marshal_commit).
//
// The commitment is the conversation's own record of what it is watching. What
// a model cannot be trusted with is the bridge's: the identity, the creation
// time, and the readability of every item it names — each one is resolved in the
// task's scope before anything is stored, so a commitment never points at work
// this conversation cannot read.
//
// An update starts from what is stored, so a call that says only what changed
// does not erase what it did not name.
func (s *Server) coordinatorCommitTool(w http.ResponseWriter, id json.RawMessage, task contract.CoordinatorTask, args json.RawMessage) {
	var a marshalCommitArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "parse arguments"})
			return
		}
	}
	store, err := s.marshalWatchAvailable()
	if err != nil {
		writeMarshalToolFailure(w, id, err)
		return
	}
	commitment := contract.MarshalCommitment{}
	if commitmentID := strings.TrimSpace(a.ID); commitmentID != "" {
		found := false
		for _, existing := range store.Snapshot().Commitments {
			if existing.ID == commitmentID {
				commitment, found = existing, true
				break
			}
		}
		if !found {
			writeFactoryToolFailure(w, id, factoryToolFailure{
				Code:    factoryCodeInvalidInput,
				Message: fmt.Sprintf("no commitment %s is being watched", commitmentID),
			})
			return
		}
	}
	if strings.TrimSpace(a.Title) != "" {
		commitment.Title = a.Title
	}
	if strings.TrimSpace(a.Goal) != "" {
		commitment.Goal = a.Goal
	}
	if strings.TrimSpace(a.WaitingOn) != "" {
		commitment.WaitingOn = a.WaitingOn
	}
	if strings.TrimSpace(a.Next) != "" {
		commitment.Next = a.Next
	}
	if strings.TrimSpace(a.Status) != "" {
		commitment.Status = contract.MarshalCommitmentStatus(strings.TrimSpace(a.Status))
	}
	if strings.TrimSpace(a.Outcome) != "" {
		commitment.Outcome = a.Outcome
	}
	if a.ItemIDs != nil {
		commitment.ItemIDs = a.ItemIDs
	}
	if _, err := s.coordinatorItemsForTask(task, commitment.ItemIDs); err != nil {
		writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeDenied, Message: err.Error()})
		return
	}
	saved, err := store.PutCommitment(commitment)
	if err != nil {
		writeMarshalToolFailure(w, id, err)
		return
	}
	writeFactoryToolResult(w, id, saved)
}

// coordinatorDecideTool raises one question for the person (marshal_decide).
//
// The model writes the question, its options and its recommendation. The bridge
// writes what a model must not be trusted with: the identity, the open status,
// and the state of every item the question rests on — read here, now, from the
// factory, which is what lets the question lapse by itself when one of them
// changes (D14).
func (s *Server) coordinatorDecideTool(w http.ResponseWriter, id json.RawMessage, task contract.CoordinatorTask, args json.RawMessage) {
	var a marshalDecideArgs
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "parse arguments"})
			return
		}
	}
	store, err := s.marshalWatchAvailable()
	if err != nil {
		writeMarshalToolFailure(w, id, err)
		return
	}
	basis := make([]contract.MarshalDecisionBasis, 0, len(a.BasisItemIDs))
	for _, itemID := range a.BasisItemIDs {
		itemID = strings.TrimSpace(itemID)
		if itemID == "" {
			continue
		}
		items, err := s.coordinatorItemsForTask(task, []string{itemID})
		if err != nil {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeDenied, Message: err.Error()})
			return
		}
		basis = append(basis, contract.MarshalDecisionBasis{ItemID: items[0].ID, State: items[0].State})
	}
	saved, err := store.PutDecision(contract.MarshalDecision{
		Question:    a.Question,
		Why:         a.Why,
		Recommended: a.Recommended,
		Options:     a.Options,
		Basis:       basis,
	})
	if err != nil {
		writeMarshalToolFailure(w, id, err)
		return
	}
	writeFactoryToolResult(w, id, saved)
}

// coordinatorItemsForTask resolves each factory item in the task's own scope, and
// refuses the whole call when one cannot be read.
//
// It is the rule that keeps a commitment or a question from naming work this
// conversation cannot read: the item is fetched from the factory, its project is
// this daemon's, and the task's read access is resolved for that project under
// the policy lock. An item the factory does not know and an item outside the
// scope are one refusal — what a model needs to know is that it cannot name it.
func (s *Server) coordinatorItemsForTask(task contract.CoordinatorTask, itemIDs []string) ([]FactoryItem, error) {
	if len(itemIDs) == 0 {
		return nil, nil
	}
	if s.factory == nil {
		return nil, fmt.Errorf("this daemon holds no factory, so no item can be read")
	}
	out := make([]FactoryItem, 0, len(itemIDs))
	for _, itemID := range itemIDs {
		itemID = strings.TrimSpace(itemID)
		if itemID == "" {
			return nil, fmt.Errorf("an item id cannot be empty")
		}
		item, err := s.factory.Get(itemID)
		if err != nil {
			return nil, fmt.Errorf("item %s cannot be read in this conversation's scope", itemID)
		}
		projectID := ""
		if s.fleet != nil && s.fleet.ws != nil {
			if id, ok := s.fleet.ws.ProjectID(item.ProjectRoot); ok {
				projectID = id
			}
		}
		if projectID == "" || !s.coordinatorReadAllowed(task, projectID) {
			return nil, fmt.Errorf("item %s cannot be read in this conversation's scope", itemID)
		}
		out = append(out, item)
	}
	return out, nil
}

// writeMarshalToolFailure answers one watch tool call with the bridge's refusal,
// in the words a model can act on: the sixth decision says to settle one first,
// and an option that sets the wrong fields says which.
func writeMarshalToolFailure(w http.ResponseWriter, id json.RawMessage, err error) {
	failure := factoryToolFailure{
		Code:    factoryCodeInvalidInput,
		Message: strings.TrimPrefix(err.Error(), errMarshalWatchInput.Error()+": "),
	}
	switch {
	case errors.Is(err, errMarshalWatchUnavailable):
		failure = factoryToolFailure{Code: factoryCodeUnavailable, Message: "the watch store is unavailable"}
	case errors.Is(err, errMarshalWatchNotFound):
		failure = factoryToolFailure{Code: factoryCodeInvalidInput, Message: strings.TrimPrefix(err.Error(), errMarshalWatchNotFound.Error()+": ")}
	case errors.Is(err, errMarshalWatchSettled):
		failure = factoryToolFailure{Code: factoryCodeConflict, Message: errMarshalWatchSettled.Error()}
	case errors.Is(err, errMarshalWatchDuplicateDecision):
		failure = factoryToolFailure{Code: factoryCodeConflict, Message: errMarshalWatchDuplicateDecision.Error()}
	case errors.Is(err, errMarshalWatchDecisionsFull):
		failure = factoryToolFailure{Code: factoryCodeConflict, Message: errMarshalWatchDecisionsFull.Error()}
	}
	writeFactoryToolFailure(w, id, failure)
}

// coordinatorHandoffTool answers one structured handoff from a built-in project
// session.
//
// The only identity it accepts is the one the transport verified: the caller's
// binding, whose session is the source thread. A steering receipt travels beside
// the arguments in the header the trusted transport sets, exactly as the
// coordinator's own dispatch reads it — a model cannot write one, which is why a
// linked thread is only steered when a person actually directed it.
func (s *Server) coordinatorHandoffTool(w http.ResponseWriter, r *http.Request, id json.RawMessage, binding MarshalSessionBinding, args json.RawMessage) {
	var req contract.CoordinatorHandoffRequest
	if len(args) > 0 {
		if err := json.Unmarshal(args, &req); err != nil {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "parse arguments"})
			return
		}
	}
	result, err := s.coordinatorHandoff(r.Context(), binding, req, marshalUserDirectionReceiptID(r))
	if err != nil {
		writeFactoryToolFailure(w, id, coordinatorAssignmentFailureOf(err))
		return
	}
	out := map[string]any{
		"host":        result.Host,
		"assignments": coordinatorAssignmentRows(result.Assignments),
	}
	if result.TaskID != "" {
		out["taskId"] = result.TaskID
	}
	if result.Source != nil {
		out["source"] = map[string]any{
			"projectId": result.Source.ProjectID,
			"kind":      result.Source.Kind,
			"id":        result.Source.ID,
		}
	}
	if result.Clarification != nil {
		candidates := make([]map[string]any, 0, len(result.Clarification.Candidates))
		for _, candidate := range result.Clarification.Candidates {
			candidates = append(candidates, map[string]any{"projectId": candidate.ProjectID, "name": candidate.Name})
		}
		out["clarification"] = map[string]any{
			"name":       result.Clarification.Name,
			"question":   result.Clarification.Question,
			"candidates": candidates,
		}
	}
	if result.Delivery != nil {
		out["delivery"] = coordinatorDeliveryRow(*result.Delivery)
	}
	writeFactoryToolResult(w, id, out)
}

// coordinatorDeliveryRow renders one delivered result for a tool result, so the
// source's conversation reads the same fields the Studio does.
func coordinatorDeliveryRow(delivery contract.CoordinatorDelivery) map[string]any {
	row := map[string]any{
		"taskId":  delivery.TaskID,
		"eventId": delivery.EventID,
		"text":    delivery.Text,
		"at":      delivery.At.Format(time.RFC3339),
	}
	if delivery.Source != nil {
		row["source"] = map[string]any{
			"projectId": delivery.Source.ProjectID,
			"kind":      delivery.Source.Kind,
			"id":        delivery.Source.ID,
		}
	}
	return row
}

// coordinatorAttentionTool answers the attention read.
func (s *Server) coordinatorAttentionTool(w http.ResponseWriter, id json.RawMessage, task contract.CoordinatorTask) {
	attention := s.coordinatorAttention(task)
	entries := make([]map[string]any, 0, len(attention.Entries))
	for _, entry := range attention.Entries {
		row := map[string]any{
			"kind":        string(entry.Kind),
			"text":        entry.Text,
			"ageSeconds":  entry.AgeSeconds,
			"source":      map[string]any{"projectId": entry.Source.ProjectID, "kind": entry.Source.Kind, "id": entry.Source.ID},
			"destination": entry.Destination,
		}
		entries = append(entries, row)
	}
	sources := make([]map[string]any, 0, len(attention.Sources))
	for _, source := range attention.Sources {
		row := map[string]any{"projectId": source.ProjectID, "state": string(source.State)}
		if source.Reason != "" {
			row["reason"] = source.Reason
		}
		if source.ObservedAt > 0 {
			row["observedAt"] = source.ObservedAt
		}
		sources = append(sources, row)
	}
	writeFactoryToolResult(w, id, map[string]any{
		"taskId":     attention.TaskID,
		"host":       attention.Host,
		"entries":    entries,
		"sources":    sources,
		"allClear":   attention.AllClear,
		"partial":    attention.Partial,
		"observedAt": attention.ObservedAt.Format(time.RFC3339),
	})
}

// coordinatorAssignTool answers one task-scoped dispatch.
//
// The steering receipt travels beside the arguments, in the header the trusted
// transport sets, and is read from there: a model cannot write one, which is why
// a linked thread is only steered when a person actually directed it.
func (s *Server) coordinatorAssignTool(w http.ResponseWriter, r *http.Request, id json.RawMessage, task contract.CoordinatorTask, args json.RawMessage) {
	var req contract.CoordinatorAssignRequest
	if len(args) > 0 {
		if err := json.Unmarshal(args, &req); err != nil {
			writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: "parse arguments"})
			return
		}
	}
	result, err := s.coordinatorDispatch(r.Context(), task, req, marshalUserDirectionReceiptID(r))
	if err != nil {
		writeFactoryToolFailure(w, id, coordinatorAssignmentFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, map[string]any{
		"taskId":      result.TaskID,
		"assignments": coordinatorAssignmentRows(result.Assignments),
	})
}

// coordinatorAssignmentsTool answers the task's assignment list.
func (s *Server) coordinatorAssignmentsTool(w http.ResponseWriter, id json.RawMessage, task contract.CoordinatorTask) {
	assignments, err := s.coordinatorTaskAssignments(context.Background(), task)
	if err != nil {
		writeFactoryToolFailure(w, id, coordinatorAssignmentFailureOf(err))
		return
	}
	writeFactoryToolResult(w, id, map[string]any{
		"taskId":      task.ID,
		"host":        task.Host,
		"assignments": coordinatorAssignmentRows(assignments),
	})
}

// toolPrincipal is the identity a tool call from this client acts as: a built-in
// session when the client holds a live enrollment, and an external client
// otherwise.
func (s *Server) toolPrincipal(c MCPClient) mcpPrincipal {
	if binding, ok := s.marshalBindingFor(c.ID); ok {
		return mcpPrincipal{Client: c, Binding: binding, Builtin: true}
	}
	return mcpPrincipal{Client: c}
}

// The coordinator attention read.
//
// This is the one place Marshal's own conversation answers "what needs me?". It
// is a pure read of what the fleet already holds: it starts no worker, prompts
// no agent, and calls no mutation path, so an attention-only turn costs a
// projection of state and nothing else.
//
// The task is the identity. Its daemon-minted coordinator session is what the
// access policy is resolved for on every read, so a revoked grant arrives here
// as an unauthorized source — never as a quiet project. A source that could not
// be read (unavailable or unauthorized) or whose evidence has aged (stale) can
// never produce an all-clear: "nothing needs you" would then be a claim the
// evidence does not support, and the caller gets Partial instead.

// coordinatorNow is the clock the coordinator reads use, so a test can age
// evidence without sleeping.
func (s *Server) coordinatorNow() time.Time {
	if s != nil && s.coordinator != nil && s.coordinator.now != nil {
		return s.coordinator.now().UTC()
	}
	return time.Now().UTC()
}

// coordinatorAttention is the read-only attention summary for one task.
//
// The read itself is host-qualified and lives beside the destinations it reports
// on (coordinator_attention.go): a target on another daemon is a decision that
// daemon owns, so this home reports the last evidence it holds for that host and
// never a verdict. Both surfaces that answer from it — the browser's route and
// the coordinator's own tool — read this one function, so they cannot disagree.
func (s *Server) coordinatorAttention(task contract.CoordinatorTask) contract.CoordinatorAttention {
	return s.coordinatorAttentionScoped(task)
}

// coordinatorScope is the projects one task may read, whatever daemon owns them:
// those its qualified scope names, those it was bound to, or every project this
// host registered when it named none. Both are project IDs, never paths, and the
// list is sorted so a read is reproducible.
//
// A project on another daemon is in this list and is not readable here: the
// attention read reports it as an unavailable source, which is what keeps a
// disconnected destination from contributing an all-clear.
func (s *Server) coordinatorScope(task contract.CoordinatorTask) []string {
	entries := s.coordinatorScopeEntries(task)
	seen := make(map[string]bool, len(entries))
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		if seen[entry.ProjectID] {
			continue
		}
		seen[entry.ProjectID] = true
		out = append(out, entry.ProjectID)
	}
	sort.Strings(out)
	return out
}

// coordinatorReadAllowed checks one project's read capability for the task's
// bound session, through the one policy the built-in tools use: the project's
// stored defaults, then any override for this session. Resolved on every read,
// so a revocation needs no invalidation to take effect.
func (s *Server) coordinatorReadAllowed(task contract.CoordinatorTask, projectID string) bool {
	status, err := s.coordinatorTargetStatus(task, projectID)
	if err != nil {
		return false
	}
	return marshalAccessAllows(status.Access, factoryCapabilityRead)
}

// coordinatorEvidence projects what the fleet already holds into attention
// entries, keyed by the project root each one belongs to, together with the
// newest evidence each root contributed.
//
// It reads the same projections the Studio's Needs you screen does — the inbox
// queue (a pending agent, an unconfirmed submission, a fix that could not
// finish) and the pull records, including a review whose checks have settled —
// so the conversation and the screen cannot disagree about what is waiting.
// A source that cannot be attributed to a registered project is left out: a
// scoped read never widens to reach it.
func (s *Server) coordinatorEvidence(now time.Time) (map[string][]contract.CoordinatorAttentionEntry, map[string]time.Time) {
	byRoot := map[string][]contract.CoordinatorAttentionEntry{}
	observed := map[string]time.Time{}
	add := func(root string, at, evidence time.Time, entry contract.CoordinatorAttentionEntry) {
		if root == "" {
			return
		}
		if id, ok := s.fleet.ws.ProjectID(root); ok {
			entry.Source.ProjectID = id
		} else {
			return
		}
		entry.AgeSeconds = int64(now.Sub(at).Seconds())
		if entry.AgeSeconds < 0 {
			entry.AgeSeconds = 0
		}
		byRoot[root] = append(byRoot[root], entry)
		if evidence.After(observed[root]) {
			observed[root] = evidence
		}
	}

	// A pending agent ask. The registry is what says it is still outstanding,
	// so the evidence here is this read.
	for _, st := range s.fleet.Snapshot() {
		if st.Pending == nil {
			continue
		}
		at := st.UpdatedAt
		if st.Pending.At > 0 {
			at = time.UnixMilli(st.Pending.At).UTC()
		}
		add(st.Project, at, now, contract.CoordinatorAttentionEntry{
			Source:      contract.CoordinatorThreadRef{Kind: "agent", ID: st.ID},
			Kind:        contract.CoordinatorAttentionAsk,
			Text:        coordinatorAgentAskText(st),
			Destination: "/thread/" + st.ID,
		})
	}
	// An intake submission awaiting confirmation. It names a repo, which this
	// host maps to a project; one it cannot attribute is not reported.
	for _, p := range s.fleet.ws.Pending() {
		// A coordinated assignment's submission names the project it targets
		// directly (task 6); every other submission names the repository it
		// clones, which this host maps to a project.
		root := p.Project
		if root == "" {
			root = s.fleet.ws.ProjectRootByRepo(p.RepoID)
		}
		add(root, p.CreatedAt, now, contract.CoordinatorAttentionEntry{
			Source:      contract.CoordinatorThreadRef{Kind: "intake", ID: p.ID},
			Kind:        contract.CoordinatorAttentionAsk,
			Text:        fmt.Sprintf("Submission %q is waiting for confirmation", p.Title),
			Destination: "/inbox",
		})
	}
	// A fix that could not finish leaves the ask the Inbox carries. Its
	// evidence is when the pull request was last observed, which is what makes
	// an answer that has aged visibly stale.
	for _, ask := range s.fleet.ws.PullAsks() {
		rec, ok := s.fleet.pull(ask.Pull)
		if !ok {
			continue
		}
		at := pullUpdated(rec)
		if ask.At > 0 {
			at = time.UnixMilli(ask.At).UTC()
		}
		add(rec.ProjectRoot, at, pullEvidence(rec), contract.CoordinatorAttentionEntry{
			Source:      contract.CoordinatorThreadRef{Kind: "pull", ID: rec.ID},
			Kind:        contract.CoordinatorAttentionAsk,
			Text:        coordinatorPullAskText(rec, ask),
			Destination: "/pulls",
		})
	}
	// A review ready for a person: its checks have settled on the head the
	// record holds. A pull request already carrying an ask is not counted
	// twice.
	asked := map[string]bool{}
	for _, ask := range s.fleet.ws.PullAsks() {
		asked[ask.Pull] = true
	}
	for _, rec := range s.fleet.pulls() {
		if rec.State != contract.PullReady || asked[rec.ID] {
			continue
		}
		add(rec.ProjectRoot, pullUpdated(rec), pullEvidence(rec), contract.CoordinatorAttentionEntry{
			Source:      contract.CoordinatorThreadRef{Kind: "review", ID: rec.ID},
			Kind:        contract.CoordinatorAttentionReview,
			Text:        coordinatorReviewText(rec),
			Destination: "/pulls",
		})
	}
	// A factory item stopped on a decision: its next move is the person's, so
	// it is one of the things that need them (factory-manager design D1). The
	// waiting party is asked through the rule the served status asks, so an
	// item the Floor shows as waiting on a person is one the conversation
	// reports and never the other way round.
	if s.factory != nil {
		for _, item := range s.factory.List() {
			waiting, since := s.coordinatorFactoryWaiting(item, now)
			if !waiting {
				continue
			}
			if since.IsZero() {
				// A decision journalled before its wait was dated is still
				// waiting: the item's own update is the oldest evidence there
				// is for when it began.
				since = item.UpdatedAt
			}
			add(item.ProjectRoot, since, now, contract.CoordinatorAttentionEntry{
				Source: contract.CoordinatorThreadRef{Kind: "item", ID: item.ID},
				Kind:   contract.CoordinatorAttentionDecision,
				Text:   coordinatorDecisionText(item),
				// The Floor, where the item opens with its ask (factory-manager
				// design D10). The host is left out because the evidence read
				// is local: a remote item is another host's decision and never
				// contributes an entry here.
				Destination: factoryFloorLink(occurrenceLocalHost, item.ID),
			})
		}
	}
	return byRoot, observed
}

// coordinatorFactoryWaiting reports whether a factory item's next move is the
// person's, and since when, through the rule the served status asks.
//
// It is deliberately not the whole status read: a status derives each item's
// worker and checkout from local git, which an attention poll must not pay for.
// factoryWaitingOn is the one function that decides this for the status route,
// so asking it here answers the same question the Floor answers, at no cost.
func (s *Server) coordinatorFactoryWaiting(item FactoryItem, now time.Time) (bool, time.Time) {
	api, ok := s.factory.(*factoryAPI)
	if !ok {
		return false, time.Time{}
	}
	waiting, since := api.controller.factoryWaitingOn(item, now)
	return waiting == contract.FactoryWaitingPerson, since
}

// coordinatorDecisionText is the display text for an item waiting on a person:
// its title, a colon, and the decision's own words — the worker's question when
// the decision is one, and the bridge's reason otherwise.
//
// It is bounded like every other string this surface reports: a worker writes
// the question, and an attention read is what a local model spends context on.
func coordinatorDecisionText(item FactoryItem) string {
	words := ""
	if d := item.Decision; d != nil {
		words = d.Reason
		if d.Kind == "question" && strings.TrimSpace(d.Question) != "" {
			words = d.Question
		}
	}
	words = factoryToolClip(strings.TrimSpace(words), factoryToolTextLimit)
	if words == "" {
		return item.Title
	}
	return item.Title + ": " + words
}

// pullUpdated is when a pull request record itself last changed.
func pullUpdated(rec contract.PullRecord) time.Time {
	return time.UnixMilli(rec.UpdatedAt).UTC()
}

// pullEvidence is when a pull request's evidence was last read: the observation
// time when the bridge has one, else the record's own update.
func pullEvidence(rec contract.PullRecord) time.Time {
	if rec.ObservedAt > 0 {
		return time.UnixMilli(rec.ObservedAt).UTC()
	}
	return pullUpdated(rec)
}

// coordinatorAgentAskText is the display text for a pending agent ask.
func coordinatorAgentAskText(st AgentStatus) string {
	label := firstNonEmpty(st.Title, st.Name, st.ID)
	if st.Pending.Kind == contract.PendingApproval {
		return fmt.Sprintf("%s is waiting for approval", label)
	}
	return fmt.Sprintf("%s is waiting for an answer", label)
}

// coordinatorPullAskText is the display text for a fix that could not finish.
func coordinatorPullAskText(rec contract.PullRecord, ask contract.PullAsk) string {
	label := firstNonEmpty(rec.Title, "#"+strconv.Itoa(rec.Number))
	if strings.TrimSpace(ask.Check) == "" {
		return fmt.Sprintf("%s needs a decision", label)
	}
	return fmt.Sprintf("%s: check %q needs a decision", label, ask.Check)
}

// coordinatorReviewText is the display text for a review that is ready.
func coordinatorReviewText(rec contract.PullRecord) string {
	return fmt.Sprintf("Pull request #%d %s is ready for review", rec.Number, firstNonEmpty(rec.Title, rec.HeadRef))
}

// authorizeToolRoot resolves the project root one read may act on and checks the
// read capability that gates it. A built-in session may name only the project
// its binding names; an external client only a project its grant covers. An
// unknown project and a project the principal holds nothing on are one answer,
// and no root leaves this function.
func (s *Server) authorizeToolRoot(clientID, projectID string) (string, error) {
	if strings.TrimSpace(projectID) == "" {
		return "", errFactoryToolInput
	}
	if s.factoryAuth == nil || s.fleet == nil || s.fleet.ws == nil {
		return "", ErrFactoryUnavailable
	}
	if binding, ok := s.marshalBindingFor(clientID); ok {
		binding, ok = s.marshalBindingIn(binding, projectID)
		if !ok {
			// A session is scoped by the project its binding names, or by a
			// project a coordinator task's scope covers; a tool argument
			// may not move it anywhere else.
			return "", errFactoryDenied
		}
		if err := s.factoryAuth.AuthorizeMarshalCapability(binding, "", factoryCapabilityRead); err != nil {
			return "", err
		}
		root, ok := s.fleet.ws.ProjectRootByID(projectID)
		if !ok {
			return "", errFactoryDenied
		}
		return root, nil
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

// authorizeToolRead checks the read capability for one item's repository. The
// project is checked with it, so a built-in session cannot read another
// project's item through an id it guessed.
func (s *Server) authorizeToolRead(clientID, projectID, repoID string) error {
	if binding, ok := s.marshalBindingFor(clientID); ok {
		binding, ok = s.marshalBindingIn(binding, projectID)
		if !ok {
			return errFactoryDenied
		}
		return s.factoryAuth.AuthorizeMarshalCapability(binding, repoID, factoryCapabilityRead)
	}
	return s.factoryAuth.AuthorizeRead(clientID, projectID, repoID)
}

// marshalBindingIn answers the binding to authorize one project under: the
// binding itself when it names that project, or a coordinator's binding moved
// to a project its task's scope covers (D3). A project outside the scope, or a
// task that cannot be read, has no binding.
func (s *Server) marshalBindingIn(binding MarshalSessionBinding, projectID string) (MarshalSessionBinding, bool) {
	if strings.TrimSpace(projectID) == "" {
		return MarshalSessionBinding{}, false
	}
	if binding.ProjectID == projectID {
		return binding, true
	}
	if threadID := strings.TrimSpace(binding.ThreadID); threadID != "" {
		rec, err := s.threadRecordByID(threadID)
		if err != nil || rec.Closed {
			return MarshalSessionBinding{}, false
		}
		if len(rec.ProjectIDs) > 0 {
			allowed := false
			for _, id := range rec.ProjectIDs {
				if id == projectID {
					allowed = true
					break
				}
			}
			if !allowed {
				return MarshalSessionBinding{}, false
			}
		} else {
			if s == nil || s.fleet == nil || s.fleet.ws == nil {
				return MarshalSessionBinding{}, false
			}
			if _, ok := s.fleet.ws.ProjectRootByID(projectID); !ok {
				return MarshalSessionBinding{}, false
			}
		}
		moved := binding
		moved.ProjectID = projectID
		return moved, true
	}
	if strings.TrimSpace(binding.CoordinatorTaskID) == "" {
		return MarshalSessionBinding{}, false
	}
	if s == nil || s.coordinator == nil || s.coordinator.store == nil {
		return MarshalSessionBinding{}, false
	}
	task, err := s.coordinator.store.Get(binding.CoordinatorTaskID)
	if err != nil {
		return MarshalSessionBinding{}, false
	}
	for _, scoped := range s.coordinatorScopedProjects(task) {
		if scoped != projectID {
			continue
		}
		moved := binding
		moved.ProjectID = projectID
		return moved, true
	}
	return MarshalSessionBinding{}, false
}

// withAuthorizedToolMutation authorizes one durable mutation for whichever
// principal this client is and, only when it holds, runs fn while the policy
// lock is still held — so the journal append is the linearization point for a
// grant or an access change, and a revocation lands entirely before the
// operation was admitted or entirely after it committed.
//
// fn receives the principal to journal under. For an external client that is
// its client identity and claimed authority; for a built-in session it is the
// instance, project, session and worker the binding verified.
func (s *Server) withAuthorizedToolMutation(c MCPClient, projectID, repoID, capability, requestID, authority string, fn func(factoryPrincipal) (FactoryItem, error)) (FactoryItem, error) {
	if binding, ok := s.marshalBindingFor(c.ID); ok {
		binding, ok = s.marshalBindingIn(binding, projectID)
		if !ok {
			return FactoryItem{}, errFactoryDenied
		}
		return s.factoryAuth.WithAuthorizedMarshalMutation(binding, repoID, capability, func(p factoryPrincipal) (FactoryItem, error) {
			p.RequestID = requestID
			return fn(p)
		})
	}
	return s.factoryAuth.WithAuthorizedMutation(c.ID, projectID, repoID, capability, func() (FactoryItem, error) {
		return fn(factoryToolPrincipal(c.ID, projectID, capability, requestID, authority))
	})
}

// withAuthorizedToolDiscard is withAuthorizedToolMutation for the one tool that
// writes several items in one call: editDraft is checked on every repository the
// call names, under the policy lock the append commits under.
//
// The single-item wrapper's shape cannot carry it — it authorizes one repository
// and answers one item — and checking the repositories one at a time outside the
// lock would let a grant change land between two of them.
func (s *Server) withAuthorizedToolDiscard(c MCPClient, projectID, requestID string, repoIDs []string, fn func(factoryPrincipal) ([]FactoryItem, error)) ([]FactoryItem, error) {
	if binding, ok := s.marshalBindingFor(c.ID); ok {
		binding, ok = s.marshalBindingIn(binding, projectID)
		if !ok {
			return nil, errFactoryDenied
		}
		return s.factoryAuth.WithAuthorizedMarshalDiscard(binding, func(p factoryPrincipal) ([]FactoryItem, error) {
			p.RequestID = requestID
			return fn(p)
		})
	}
	return s.factoryAuth.WithAuthorizedDiscard(c.ID, projectID, repoIDs, func(authority string) ([]FactoryItem, error) {
		return fn(factoryToolPrincipal(c.ID, projectID, factoryCapabilityEditDraft, requestID, authority))
	})
}

// factoryToolProjectsBuiltin lists the projects a verified built-in session
// acts on and the capabilities its effective access holds in each.
//
// A project session lists its binding's one project; a coordinator
// conversation lists each project its task's scope covers on this daemon (D4).
// Each project's capabilities are resolved from the stored default plus this
// session's override, under the policy lock, so what a session is told it may
// do is what the next call will enforce. A session whose access is being
// changed therefore sees the change at its next listing.
func (s *Server) factoryToolProjectsBuiltin(w http.ResponseWriter, principal mcpPrincipal, id json.RawMessage) {
	bindings := []MarshalSessionBinding{principal.Binding}
	if threadID := strings.TrimSpace(principal.Binding.ThreadID); threadID != "" {
		rec, err := s.threadRecordByID(threadID)
		if err != nil || rec.Closed {
			writeFactoryToolFailure(w, id, factoryFailureOf(errFactoryDenied))
			return
		}
		bindings = bindings[:0]
		for _, projectID := range s.threadProjectsFor(rec) {
			moved, ok := s.marshalBindingIn(principal.Binding, projectID)
			if !ok {
				continue
			}
			bindings = append(bindings, moved)
		}
	} else if strings.TrimSpace(principal.Binding.CoordinatorTaskID) != "" {
		bindings = bindings[:0]
		svc, err := s.coordinatorAvailable()
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
			return
		}
		task, err := svc.store.Get(principal.Binding.CoordinatorTaskID)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(ErrFactoryUnavailable))
			return
		}
		for _, projectID := range s.coordinatorScopedProjects(task) {
			moved, ok := s.marshalBindingIn(principal.Binding, projectID)
			if !ok {
				continue
			}
			bindings = append(bindings, moved)
		}
	}
	projects := []map[string]any{}
	for _, binding := range bindings {
		status, err := s.factoryAuth.marshalStatus(binding)
		if err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return
		}
		if status.ProjectID == "" {
			continue
		}
		capabilities := []string{}
		for _, capability := range []string{
			factoryCapabilityRead, factoryCapabilityCreateDraft, factoryCapabilityEditDraft,
			factoryCapabilityAnswerQuestion, factoryCapabilityApproveAndQueue,
			factoryCapabilityOperate,
		} {
			if marshalAccessAllows(status.Access, capability) {
				capabilities = append(capabilities, capability)
			}
		}
		entry := map[string]any{"projectId": status.ProjectID, "capabilities": capabilities}
		entry["connected"] = false
		if root, ok := s.fleet.ws.ProjectRootByID(status.ProjectID); ok {
			identity := s.factoryProjectIdentityOf(context.Background(), root)
			entry["name"] = identity.Name
			if identity.Repository != "" {
				entry["repository"] = identity.Repository
			}
			connectedRepo, connected := s.connectedRepo(context.Background(), root)
			entry["connected"] = connected
			if connected {
				entry["repoId"] = connectedRepo.ID
			}
		}
		if marshalAccessAllows(status.Access, factoryCapabilityApproveAndQueue) && status.Access.ApprovalAuthority != nil {
			// The authority an approval acts under, so a caller can see it
			// without guessing. It is the stored policy, never the request's.
			entry["approvalAuthority"] = *status.Access.ApprovalAuthority
		}
		if marshalAccessAllows(status.Access, factoryCapabilityOperate) && status.Access.OperateAuthority != nil {
			// The run controls' authority, reported the same way: a client
			// reads what it may do rather than inferring it from approval's.
			entry["operateAuthority"] = *status.Access.OperateAuthority
		}
		projects = append(projects, entry)
	}
	writeFactoryToolResult(w, id, map[string]any{"projects": projects})
}
