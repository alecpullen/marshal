package bridge

import (
	"bytes"
	"encoding/json"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// fleetDelta is the contract's FleetDelta plus the bridge's two off-wire
// fields.
type fleetDelta struct {
	contract.FleetDelta
	// accessSession is the ACP session the access state belongs to; never
	// encoded.
	accessSession string
	// usage carries a telemetry update's usage rows to the ledger; never
	// encoded.
	usage json.RawMessage
}

// contextPct is how full the context pack is. The engine reports pack
// tokens against the pack limit rather than a percentage; an explicit
// usedPct, when an agent sends one, wins.
func contextPct(usedPct, used, max int) int {
	if usedPct > 0 || max <= 0 {
		return usedPct
	}
	return min(100, used*100/max)
}

// setTodos records the agent's todo summary on the delta. The three fields
// travel together so a client replaces its summary whole.
func (d *fleetDelta) setTodos(done, total int, current string) {
	d.TodosDone, d.TodosTotal, d.TodoCurrent = &done, &total, &current
}

func classifyNotification(method string, params json.RawMessage) (fleetDelta, bool) {
	if method != "session/update" {
		return fleetDelta{}, false
	}
	var p struct {
		SessionID string `json:"sessionId"`
		Update    struct {
			Kind     string `json:"kind"`
			ToolName string `json:"toolName"`
			// Mode, Auto, System and AccessRevision are the full committed
			// interaction tuple a mode_changed update carries. Every field is
			// decoded, including an explicit false, so a revocation is never
			// mistaken for an omission.
			Mode           string `json:"mode"`
			Auto           bool   `json:"auto"`
			System         bool   `json:"system_access"`
			AccessRevision uint64 `json:"access_revision"`
			// ChangedFiles holds objects ({path, added, removed}); only the
			// count is used here, so entries stay undecoded.
			ChangedFiles []json.RawMessage `json:"changedFiles"`
			// Steps is a pointer so a payload that carries no steps key is
			// distinguishable from one that reports zero: a missing field
			// is not a zero.
			Steps *struct {
				Done int `json:"done"`
			} `json:"steps"`
			// Todos is a pointer for the same reason as Steps: a payload with
			// no todos key says nothing about the list.
			Todos *struct {
				Done    int    `json:"done"`
				Total   int    `json:"total"`
				Current string `json:"current"`
			} `json:"todos"`
			// Route is a telemetry section; Model, Provider and Preset are the
			// route update's own fields.
			Route *struct {
				Model    string `json:"model"`
				Provider string `json:"provider"`
				Preset   string `json:"preset"`
				Effort   string `json:"effort"`
			} `json:"route"`
			Model    string `json:"model"`
			Provider string `json:"provider"`
			Preset   string `json:"preset"`
			Effort   string `json:"effort"`
			// Subagents is the "subagents" update's child list, whole. It is
			// raw here so an absent key (not a subagents update) is told apart
			// from an empty list (the agent reporting it has no children).
			Subagents json.RawMessage `json:"subagents"`
			// Done, Total and Current are the todos update's own fields.
			Done      int             `json:"done"`
			Total     int             `json:"total"`
			Current   string          `json:"current"`
			ToolStats json.RawMessage `json:"toolStats"`
			Rules     json.RawMessage `json:"rules"`
			Run       json.RawMessage `json:"run"`
			Usage     json.RawMessage `json:"usage"`
			Event     json.RawMessage `json:"event"`
			Context   struct {
				UsedPct       int `json:"usedPct"`
				PackTokens    int `json:"packTokens"`
				PackMaxTokens int `json:"packMaxTokens"`
			} `json:"context"`
		} `json:"update"`
	}
	if err := json.Unmarshal(params, &p); err != nil || p.SessionID == "" {
		return fleetDelta{}, false
	}
	d := fleetDelta{FleetDelta: contract.FleetDelta{SessionID: p.SessionID}}
	switch p.Update.Kind {
	case "tool_call":
		d.Kind, d.Activity = "activity", p.Update.ToolName
	case "mode_changed":
		d.Kind = "mode"
		d.Access = &AccessState{
			Mode:     p.Update.Mode,
			Auto:     p.Update.Auto,
			System:   p.Update.System,
			Revision: p.Update.AccessRevision,
		}
		// The fleet row is keyed by agent id (attachClassifier rewrites
		// SessionID), but a revision is only comparable within the session
		// that issued it, so keep the identity the agent reported.
		d.accessSession = p.SessionID
	case "session_telemetry":
		pct := contextPct(p.Update.Context.UsedPct, p.Update.Context.PackTokens, p.Update.Context.PackMaxTokens)
		changed := len(p.Update.ChangedFiles)
		d.Kind, d.ChangedFiles, d.ContextPct = "telemetry", &changed, &pct
		// Only a payload that carried steps says how many the turn has taken;
		// the rest leave the count alone, so a keyless delta never reads as a
		// turn that went back three steps.
		if p.Update.Steps != nil {
			done := p.Update.Steps.Done
			d.StepsDone = &done
		}
		if t := p.Update.Todos; t != nil {
			d.setTodos(t.Done, t.Total, t.Current)
		}
		if r := p.Update.Route; r != nil {
			d.Model, d.Provider, d.Preset, d.Effort = r.Model, r.Provider, r.Preset, r.Effort
		}
		d.ToolStats, d.Rules = p.Update.ToolStats, p.Update.Rules
		d.usage = p.Update.Usage
	case "todos":
		d.Kind = contract.DeltaTodos
		d.setTodos(p.Update.Done, p.Update.Total, p.Update.Current)
	case "subagents":
		// The agent's child list, sent whenever it changes. It is the only
		// carrier of children for this connection: the session_status push
		// that also carries them is marshal-only, and the bridge is not a
		// marshal client. The whole list travels, so the fleet replaces its
		// copy rather than patching it.
		if len(p.Update.Subagents) == 0 {
			return fleetDelta{}, false
		}
		list, ok := workerSubagentsOf(p.Update.Subagents)
		if !ok {
			return fleetDelta{}, false
		}
		d.Kind, d.Subagents = contract.DeltaSubagents, list
	case "route":
		// A route that names no model says nothing: it is dropped rather than
		// clearing the one the row shows.
		if p.Update.Model == "" {
			return fleetDelta{}, false
		}
		d.Kind = contract.DeltaRoute
		d.Model, d.Provider, d.Preset, d.Effort = p.Update.Model, p.Update.Provider, p.Update.Preset, p.Update.Effort
	case "watch":
		if len(p.Update.Event) == 0 {
			return fleetDelta{}, false
		}
		d.Kind, d.Watch = "watch", p.Update.Event
	case "run_progress":
		if len(p.Update.Run) == 0 {
			return fleetDelta{}, false
		}
		d.Kind, d.Run = "run", p.Update.Run
	default:
		return fleetDelta{}, false
	}
	return d, true
}

// PendingRequest is contract.PendingRequest; see that declaration.
type PendingRequest = contract.PendingRequest

// workerSubagentJSON is one child as the agent reports it on a "subagents"
// update. web/ may not import internal/acpwire, so the shape is decoded here;
// the fields are the ones a worker's row and its drill need, not the whole
// status projection.
type workerSubagentJSON struct {
	ID       int64  `json:"id"`
	Label    string `json:"label"`
	Status   string `json:"status"`
	Model    string `json:"model"`
	Provider string `json:"provider"`
	Headline string `json:"headline"`
	// Drill is present only while the session keeps the child's state, which
	// is what makes its transcript readable. It is raw because the bridge
	// reads its presence, never its contents.
	Drill     json.RawMessage `json:"drill"`
	Workspace *struct {
		Mode        string `json:"mode"`
		Integration string `json:"integration"`
	} `json:"workspace"`
}

// workerSubagentsOf decodes the agent's child list into the contract's. A list
// that does not decode is refused whole: half a list would silently drop a
// child the row was showing.
func workerSubagentsOf(raw json.RawMessage) ([]contract.WorkerSubagent, bool) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || raw[0] != '[' {
		return nil, false
	}
	var list []workerSubagentJSON
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, false
	}
	out := make([]contract.WorkerSubagent, 0, len(list))
	for _, s := range list {
		child := contract.WorkerSubagent{
			ID:        s.ID,
			Label:     s.Label,
			Status:    s.Status,
			Model:     s.Model,
			Provider:  s.Provider,
			Headline:  s.Headline,
			Drillable: hasDrill(s.Drill),
		}
		if s.Workspace != nil {
			child.Mode, child.Integration = s.Workspace.Mode, s.Workspace.Integration
		}
		out = append(out, child)
	}
	return out, true
}

// hasDrill reports whether the agent sent a drill for a child. A JSON null is
// the agent saying it cannot be drilled into, which is not the same as an
// absent field only in that neither is drillable.
func hasDrill(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

// observedPending is what the classifier saw on the wire. It is a cache,
// not a source of truth: Registry.Pending decides whether anything is
// actually outstanding, so a resolved request stops being advertised even
// though its payload is still cached here.
type observedPending struct {
	kind   string
	id     string
	params json.RawMessage
	// at is when the bridge first saw this request parked. It survives a
	// repeated observation: a status delta or an access report moves
	// updatedAt, but the wait began when the ask did.
	at time.Time
}

type agentLive struct {
	activity                 string
	contextPct, changedFiles int
	stepsDone                int
	todosDone, todosTotal    int
	todoCurrent              string
	model, provider, preset  string
	effort                   string
	updatedAt                time.Time
	pending                  *observedPending
	// subagents is the session's child list as the agent last reported it,
	// whole. Nil means it has not reported children and an empty list means it
	// reported none, so a row only drops the children it showed on the second.
	subagents []contract.WorkerSubagent
	// access is the session's last committed interaction state, and
	// accessSession the ACP session it belongs to. A nil access means the
	// bridge cannot vouch for the agent's privileges — it has not reported
	// them, or the read failed — and the snapshot says so rather than
	// inferring a grant from the project's defaults or the persisted
	// starting mode.
	access        *AccessState
	accessSession string
	// run is the latest run_progress payload, kept verbatim. runErr is
	// the final error of the last run the bridge started, if it failed.
	run    json.RawMessage
	runAt  time.Time
	runErr string
	// runGen counts the runs the bridge started on this agent, so a late
	// error from an earlier run cannot overwrite a newer run's state.
	runGen uint64
}
type liveState struct {
	mu     sync.Mutex
	agents map[string]*agentLive
}

func newLiveState() *liveState { return &liveState{agents: make(map[string]*agentLive)} }
func (s *liveState) apply(d fleetDelta) {
	if d.Kind == "gate" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.agents[d.SessionID]
	if a == nil {
		a = &agentLive{}
		s.agents[d.SessionID] = a
	}
	switch d.Kind {
	case "activity":
		a.activity = d.Activity
	case "mode":
		a.applyAccess(d.accessSession, d.Access)
	case "telemetry":
		if d.ContextPct != nil {
			a.contextPct = *d.ContextPct
		}
		if d.ChangedFiles != nil {
			a.changedFiles = *d.ChangedFiles
		}
		if d.StepsDone != nil {
			a.stepsDone = *d.StepsDone
		}
		a.applyTodos(d.FleetDelta)
		a.applyRoute(d.FleetDelta)
	case "todos":
		a.applyTodos(d.FleetDelta)
	case "route":
		a.applyRoute(d.FleetDelta)
	case contract.DeltaSubagents:
		a.applySubagents(d.Subagents)
	case "run":
		a.run, a.runAt = d.Run, time.Now().UTC()
	}
	a.updatedAt = time.Now().UTC()
}

// applyTodos replaces the todo summary when the delta carries one.
func (a *agentLive) applyTodos(d contract.FleetDelta) {
	if d.TodosDone == nil || d.TodosTotal == nil {
		return
	}
	a.todosDone, a.todosTotal = *d.TodosDone, *d.TodosTotal
	a.todoCurrent = ""
	if d.TodoCurrent != nil {
		a.todoCurrent = *d.TodoCurrent
	}
}

// applyRoute replaces the route when the delta names a model. The fields
// replace together, so a preset or an effort the new route lacks does not
// linger.
func (a *agentLive) applyRoute(d contract.FleetDelta) {
	if d.Model == "" {
		return
	}
	a.model, a.provider, a.preset, a.effort = d.Model, d.Provider, d.Preset, d.Effort
}

// applySubagents replaces the child list with the one the agent reported. The
// whole list arrives every time, so nothing from the previous report survives:
// a child the report does not name is gone.
func (a *agentLive) applySubagents(list []contract.WorkerSubagent) {
	a.subagents = list
}

// applyAccess replaces the whole committed state atomically. A report from a
// replacement session starts its own revision sequence, so the comparison
// resets instead of treating its first report as stale; within one session an
// older revision is dropped, so a reordered notification cannot roll a
// revocation back.
func (a *agentLive) applyAccess(sessionID string, st *AccessState) {
	if st == nil {
		return
	}
	if a.accessSession == sessionID && a.access != nil && st.Revision < a.access.Revision {
		return
	}
	committed := *st
	a.access, a.accessSession = &committed, sessionID
}

// setAccess records the state the agent reported for a session, replacing
// whatever was cached. It is the reattach path: the bridge asks the agent what
// it actually holds instead of reconstructing privileges from the persisted
// starting mode.
func (s *liveState) setAccess(id, sessionID string, st AccessState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.agents[id]
	if a == nil {
		a = &agentLive{}
		s.agents[id] = a
	}
	// The reattach read can race a mode change that committed after the agent
	// answered. Never replace a newer committed revision with the older one it
	// reported, matching applyAccess.
	if a.accessSession == sessionID && a.access != nil && st.Revision < a.access.Revision {
		return
	}
	committed := st
	a.access, a.accessSession = &committed, sessionID
	a.updatedAt = time.Now().UTC()
}

// setSubagents records the child list a session reported, replacing whatever
// was cached. It is the reattach path: a session the bridge has just
// reattached reports no update for the children it already had, so the first
// status read is what fills the list and a reloaded Studio shows them at once.
func (s *liveState) setSubagents(id string, list []contract.WorkerSubagent) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.agents[id]
	if a == nil {
		a = &agentLive{}
		s.agents[id] = a
	}
	a.applySubagents(list)
	a.updatedAt = time.Now().UTC()
}

// beginRun starts a new run generation: it clears the previous run's error
// and returns the token the run's final error must present to be recorded.
func (s *liveState) beginRun(id string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.agents[id]
	if a == nil {
		a = &agentLive{}
		s.agents[id] = a
	}
	a.runGen++
	a.runErr = ""
	return a.runGen
}

// setRunErr records how a run the bridge started ended: the error text, or
// nothing when it finished cleanly. It is dropped when a newer run has
// begun since gen was issued.
func (s *liveState) setRunErr(id string, gen uint64, msg string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.agents[id]; a != nil && a.runGen == gen {
		a.runErr = msg
	}
}

// classifyRegistryEvent maps a bridge-originated registry event (from
// Registry.emitEvent) to an observed pending request. Permission and
// question requests arrive as child-initiated REQUESTS, not
// notifications, so they never reach classifyNotification — this is the
// only path by which the fleet learns about them.
func classifyRegistryEvent(payload any) (observedPending, bool) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return observedPending{}, false
	}
	var p struct {
		Type       string          `json:"type"`
		ToolCallID string          `json:"toolCallId"`
		QuestionID string          `json:"questionId"`
		Params     json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return observedPending{}, false
	}
	switch p.Type {
	case "permission_request":
		if p.ToolCallID == "" {
			return observedPending{}, false
		}
		return observedPending{kind: "approval", id: p.ToolCallID, params: p.Params}, true
	case "question_request":
		if p.QuestionID == "" {
			return observedPending{}, false
		}
		return observedPending{kind: "question", id: p.QuestionID, params: p.Params}, true
	default:
		return observedPending{}, false
	}
}

// observePending records the pending request seen for a session. A repeat of
// the request the session already holds is the same wait, so it keeps the time
// it was first seen rather than reading as freshly parked.
func (s *liveState) observePending(sessionID string, p observedPending) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.agents[sessionID]
	if a == nil {
		a = &agentLive{}
		s.agents[sessionID] = a
	}
	if a.pending != nil && a.pending.id == p.id && !a.pending.at.IsZero() {
		p.at = a.pending.at
	} else {
		p.at = time.Now().UTC()
	}
	a.pending = &p
	a.updatedAt = time.Now().UTC()
}

func (s *liveState) remove(id string) {
	s.mu.Lock()
	delete(s.agents, id)
	s.mu.Unlock()
}

func (s *liveState) removeProject(ids []string) {
	s.mu.Lock()
	for _, id := range ids {
		delete(s.agents, id)
	}
	s.mu.Unlock()
}

func (s *liveState) get(id string) agentLive {
	s.mu.Lock()
	defer s.mu.Unlock()
	if a := s.agents[id]; a != nil {
		return *a
	}
	return agentLive{}
}

// AgentStatus is contract.AgentStatus; see that declaration.
type AgentStatus = contract.AgentStatus
