package acpclient

import (
	"context"
	"errors"
	"fmt"

	"marshal/web/bridge/contract"
)

// FleetConn is the fleet stream's connection state (P5 F3).
type FleetConn int

const (
	FleetConnecting   FleetConn = iota // before the first connect
	FleetConnected                     // the stream is up
	FleetReconnecting                  // retrying, for under a minute
	FleetDown                          // retries have failed for a minute; still retrying every 30s
)

// FleetState is the fleet as the client last read it. Every slice and map is
// the caller's own copy.
type FleetState struct {
	Server   string // the bridge's name on screen: "local" for the daemon
	Conn     FleetConn
	ConnErr  string                 // why the stream is not connected; "" when it is
	Loaded   bool                   // a full read has landed
	Epoch    uint64                 // bumped by every full read: a connect, a reconnect, an overflow
	Agents   []contract.AgentStatus // GET /api/agents' order, kept current by deltas
	Inbox    contract.Inbox
	Projects []contract.ProjectStatus
	Budgets  *contract.BudgetReport         // nil until read, or after a failed read
	Gates    map[string]contract.GateRecord // the latest gate per agent ID, from gate deltas
	Daemon   *contract.DaemonInfo           // the local daemon's info; nil for a server
	Factory  FactoryState                   // the factory, polled (Floor D6)
}

// FactoryState is the factory as the client last read it (Floor D6): the slim
// item list the Floor draws, each item's derived status, the health line and
// the host's queue. Every slice and map is the caller's own copy.
//
// The factory has no event stream of its own, so it is polled rather than
// pushed: Loaded says a read has landed, and Err says the last one failed
// without discarding the good state before it.
type FactoryState struct {
	Items    []contract.FactoryItemSummary
	Statuses map[string]contract.FactoryItemStatus // by item ID
	Health   *contract.FactoryHealth               // nil until read, or when the bridge does not say
	Queue    *contract.FactoryQueueStatus          // nil until read
	// Timelines is each item's journalled spans by item ID, read only while the
	// Timeline view is shown (Floor D5, D6): the item's own journal over the
	// window its row's track draws. An item with no entry has not been read
	// yet, and its row is drawn empty rather than added late.
	Timelines map[string]contract.FactoryTimeline
	Loaded    bool   // a summary read has landed
	Err       string // why the last read failed; "" when it did not
	// Absent is this host having no factory at all: an older daemon, or a route
	// that answers 404. It is not an error — the host simply has none — so a
	// screen says so instead of drawing a failure.
	Absent bool
}

// Fleet is the fleet the TUI renders (P5 decision 3). Reads never block.
type Fleet interface {
	// State is the fleet as the client last read it.
	//
	// Routes: GET /api/agents, GET /api/inbox, GET /api/projects,
	// GET /api/budgets, GET /api/daemon, GET /api/events?stream=fleet,
	// GET /api/factory/items?view=summary, GET /api/factory/statuses,
	// GET /api/factory/health, GET /api/factory/queue.
	State() FleetState

	// Changed fires after anything State returns may have changed. It is a
	// coalescing signal with a buffer of 1. It is closed when the client
	// closes, so a reader learns there is nothing more to wait for.
	//
	// Routes: none.
	Changed() <-chan struct{}

	// Spawn starts an agent.
	//
	// Routes: POST /api/agents.
	Spawn(ctx context.Context, req contract.SpawnRequest) (contract.SpawnResult, error)

	// AnswerPermission answers an agent's approval. One settled elsewhere
	// answers ErrSettled.
	//
	// Routes: POST /api/permissions/{id}.
	AnswerPermission(ctx context.Context, id string, d contract.Decision) error

	// AnswerQuestion answers an agent's question, as AnswerPermission does.
	//
	// Routes: POST /api/questions/{id}.
	AnswerQuestion(ctx context.Context, id string, a contract.Answers) error

	// Cancel stops an agent's turn.
	//
	// Routes: POST /api/sessions/{id}/cancel.
	Cancel(ctx context.Context, agentID string) error

	// ApproveIntake spawns a submission's agent.
	//
	// Routes: POST /api/pending/{id}/approve.
	ApproveIntake(ctx context.Context, id string) (contract.ApproveResult, error)

	// DenyIntake discards a submission without spawning.
	//
	// Routes: POST /api/pending/{id}/deny.
	DenyIntake(ctx context.Context, id string) error

	// RecentPrompts is a project's last prompts, newest first.
	//
	// Routes: GET /api/prompts/recent.
	RecentPrompts(ctx context.Context, project string, limit int) ([]string, error)

	// Diff is an agent's changed files and, when path is not "", that
	// file's diff.
	//
	// Routes: GET /api/agents/{id}/diff.
	Diff(ctx context.Context, agentID, path string) (contract.DiffResult, error)

	// CommitDraft is the agent's suggested commit message.
	//
	// Routes: GET /api/agents/{id}/commit-draft.
	CommitDraft(ctx context.Context, agentID string) (contract.CommitDraft, error)

	// Verify runs the agent's gate and answers its record.
	//
	// Routes: POST /api/agents/{id}/verify.
	Verify(ctx context.Context, agentID string) (contract.GateRecord, error)

	// Merge merges a local agent's branch. A refusal is a result with
	// Merged false and its reason, not an error.
	//
	// Routes: POST /api/agents/{id}/merge.
	Merge(ctx context.Context, agentID string, req contract.MergeRequest) (contract.MergeResult, error)

	// Exit commits, verifies and pushes a git agent's work.
	//
	// Routes: POST /api/agents/{id}/exit.
	Exit(ctx context.Context, agentID string, req contract.ExitRequest) (contract.ExitResult, error)

	// Discard throws the agent's work away and retires it.
	//
	// Routes: POST /api/agents/{id}/discard.
	Discard(ctx context.Context, agentID string) error

	// FactoryItem is one work item in full, with the routing the bridge
	// derived for it. A missing item is a *FleetError carrying the bridge's
	// words.
	//
	// Routes: GET /api/factory/items/{id}.
	FactoryItem(ctx context.Context, id string) (FactoryItemView, error)

	// FactoryCommand sends one command to a work item and answers the item as
	// the bridge left it. A refusal is the bridge's own sentence, in a
	// *FleetError: the bridge decides what an item allows, and this seam only
	// carries the words (Floor D2).
	//
	// Routes: POST /api/factory/items/{id}/commands.
	FactoryCommand(ctx context.Context, id string, cmd contract.FactoryCommand) (contract.FactoryItem, error)

	// ShowFloor says whether the Floor is on screen, so the factory is polled
	// quickly only while somebody is looking at it (Floor D6).
	//
	// Routes: none.
	ShowFloor(shown bool)

	// ShowTimeline says whether the Floor's Timeline view is on screen, so each
	// item's spans are read only while somebody is looking at them, and read
	// again when somebody starts (Floor D5, D6). It reads nothing itself: the
	// next factory poll does, and State's Factory.Timelines carries what that
	// read answered.
	//
	// Routes: GET /api/factory/items/{id}/timeline.
	ShowTimeline(shown bool)
}

// FactoryItemView is one factory item as GET /api/factory/items/{id} answers
// it: the item's own record, and the routing the bridge resolved for it. The
// routing is computed on read and is never part of the record, so an older
// item whose routes were written in the preset era's shape comes back in the
// shape the tools take.
type FactoryItemView struct {
	Item    contract.FactoryItem              `json:"item"`
	Routing *contract.FactoryEffectiveRouting `json:"effectiveRouting,omitempty"`
}

// FleetError is a refused action (decision 2).
type FleetError struct {
	Status  int    // the HTTP status; 0 when the bridge was not reached
	Message string // the bridge's sentence, or the budget's
}

// Error is the bridge's sentence, or the status alone when it sent none.
func (e *FleetError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("status %d", e.Status)
}

// ErrSettled is an answer to a request settled elsewhere (a 410).
var ErrSettled = errors.New("already answered")

// FleetRoute is one row of the fleet's route table.
type FleetRoute struct {
	Name   string   // the Fleet method
	Routes []string // "METHOD /path[?query]" as the doc's Routes: line lists them; empty for none
}

// FleetRoutes maps every Fleet method to the bridge routes that serve it.
var FleetRoutes = []FleetRoute{
	{
		Name: "State",
		Routes: []string{
			"GET /api/agents",
			"GET /api/inbox",
			"GET /api/projects",
			"GET /api/budgets",
			"GET /api/daemon",
			"GET /api/events?stream=fleet",
			// The factory is polled rather than streamed (Floor D6): the summary
			// list is the read that decides whether the other three are due, and
			// State returns what they last answered.
			"GET /api/factory/items?view=summary",
			"GET /api/factory/statuses",
			"GET /api/factory/health",
			"GET /api/factory/queue",
		},
	},
	{Name: "Changed"},
	{Name: "Spawn", Routes: []string{"POST /api/agents"}},
	{Name: "AnswerPermission", Routes: []string{"POST /api/permissions/{id}"}},
	{Name: "AnswerQuestion", Routes: []string{"POST /api/questions/{id}"}},
	{Name: "Cancel", Routes: []string{"POST /api/sessions/{id}/cancel"}},
	{Name: "ApproveIntake", Routes: []string{"POST /api/pending/{id}/approve"}},
	{Name: "DenyIntake", Routes: []string{"POST /api/pending/{id}/deny"}},
	{Name: "RecentPrompts", Routes: []string{"GET /api/prompts/recent"}},
	{Name: "Diff", Routes: []string{"GET /api/agents/{id}/diff"}},
	{Name: "CommitDraft", Routes: []string{"GET /api/agents/{id}/commit-draft"}},
	{Name: "Verify", Routes: []string{"POST /api/agents/{id}/verify"}},
	{Name: "Merge", Routes: []string{"POST /api/agents/{id}/merge"}},
	{Name: "Exit", Routes: []string{"POST /api/agents/{id}/exit"}},
	{Name: "Discard", Routes: []string{"POST /api/agents/{id}/discard"}},
	{Name: "FactoryItem", Routes: []string{"GET /api/factory/items/{id}"}},
	{Name: "FactoryCommand", Routes: []string{"POST /api/factory/items/{id}/commands"}},
	{Name: "ShowFloor"},
	{Name: "ShowTimeline", Routes: []string{"GET /api/factory/items/{id}/timeline"}},
}
