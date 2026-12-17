package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"marshal/web/bridge/contract"
)

// A factory worker's agent can still park on a request the factory itself should
// answer: a mode request from a reviewer that already holds the verify grant
// (design D5), or a subagent model-cost consent for a model the approval does not
// allow (design D7). Left alone, either parks the item on a person — and with one
// lane, one such worker starves the whole factory.
//
// The factory reads the request and answers it through the same resolve path the
// person's own answer takes, so the agent sees an ordinary refusal. Nothing here
// invents a second answer shape. The wait is read, never stored: it ends the
// moment the request is answered or the agent goes away.

// reviewerModeRefusal is why a reviewer's request for Act is refused. It names
// what the reviewer may do instead, because the grant it holds is what makes the
// request unnecessary.
const reviewerModeRefusal = "a reviewer cannot edit; run checks with your verify grant"

// FactoryWorkerRequest is one worker agent's pending request as the factory has
// to read it: what kind it is, and the tool and risk it names, so a request that
// is the factory's own to answer can be told from one that is the person's.
type FactoryWorkerRequest struct {
	// Kind is "approval" or "question". Only an approval is ever answered here:
	// a question is the person's, always.
	Kind contract.PendingKind
	// SessionID and RequestID name the request an answer is posted to. A
	// tool call's id is unique only within its session, so both travel.
	SessionID string
	RequestID string
	// Tool is the tool the approval is for (mode.request, agent.run, ...).
	Tool string
	// Risk is the risk the approval carries; a subagent model-cost consent is
	// recognised by it.
	Risk string
	// Reason is the request in its own words, and Model the model a consent
	// names. Both are advisory: a payload this cannot read answers empty fields
	// rather than failing the pass.
	Reason string
	Model  string
}

// factoryWorkerRequest reads the request one worker's agent is parked on, with
// the payload the person's card would show. It reads the registry's own record,
// as factoryWorkerAsk does, and never starts a runtime.
func (f *Fleet) factoryWorkerRequest(agentID string) (FactoryWorkerRequest, bool) {
	if f == nil {
		return FactoryWorkerRequest{}, false
	}
	rt, err := f.runtimeForAgent(agentID)
	if err != nil || rt == nil || rt.reg == nil {
		return FactoryWorkerRequest{}, false
	}
	sid := f.sessionIDFor(rt)
	if sid == "" || rt.reg.Pending(sid) == "" {
		return FactoryWorkerRequest{}, false
	}
	req, ok := rt.reg.PendingRequest(sid)
	if !ok {
		return FactoryWorkerRequest{}, false
	}
	out := FactoryWorkerRequest{Kind: req.Kind, SessionID: req.SessionID, RequestID: req.ID}
	if out.SessionID == "" {
		// An older child names the request without its session; the runtime's own
		// session is the one that issued it.
		out.SessionID = sid
	}
	if len(req.Params) > 0 {
		var params struct {
			ToolName string `json:"toolName"`
			Risk     string `json:"risk"`
			Reason   string `json:"reason"`
			Model    string `json:"model"`
		}
		if json.Unmarshal(req.Params, &params) == nil {
			out.Tool, out.Risk, out.Reason, out.Model = params.ToolName, params.Risk, params.Reason, params.Model
		}
	}
	return out, true
}

// factoryRefuseWorkerRequest answers one worker's pending approval as a denial,
// by the path the person's own answer takes (ResolvePermission), so the agent
// cannot tell the factory's refusal from a person's.
func (f *Fleet) factoryRefuseWorkerRequest(sessionID, requestID string) error {
	if f == nil {
		return fmt.Errorf("webbridge: no fleet to answer a worker's request")
	}
	return f.ResolvePermission(sessionID, requestID, Decision{Approved: false})
}

// SetWorkerRequest installs the factory's own reader of a worker's pending
// request and the refuser that answers it. A nil pair answers nothing, which is
// every controller built without a fleet.
func (c *FactoryController) SetWorkerRequest(read func(agentID string) (FactoryWorkerRequest, bool), refuse func(sessionID, requestID string) error) {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	c.workerRequest, c.workerRefuse = read, refuse
}

// refuseWorkerRequests answers, for every item the factory owns, the pending
// requests that are the factory's own to answer. It runs before the rest of a
// pass reads the journal, so the pass that follows sees the answered item: an
// item whose reviewer asked for Act is dispatched work, not a person's wait.
func (c *FactoryController) refuseWorkerRequests(ctx context.Context) error {
	if c == nil || c.store == nil {
		return nil
	}
	for _, item := range c.store.List() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if !factoryOwnsState(item.State) {
			continue
		}
		if err := c.refuseWorkerRequest(item); err != nil {
			if errors.Is(err, ErrFactoryConflict) {
				// The item moved under this pass. It is read again next pass, and
				// the items beside it are still visited.
				continue
			}
			c.logItemError(item.ID, err)
		}
	}
	return nil
}

// refuseWorkerRequest answers at most one request on one item, so an item whose
// journal moved cannot have a second refusal journalled against a stale version.
// The next pass answers any that remain.
func (c *FactoryController) refuseWorkerRequest(item FactoryItem) error {
	read, refuse := func() (func(agentID string) (FactoryWorkerRequest, bool), func(sessionID, requestID string) error) {
		c.obsMu.Lock()
		defer c.obsMu.Unlock()
		return c.workerRequest, c.workerRefuse
	}()
	if read == nil || refuse == nil {
		return nil
	}
	for n := len(item.Workers) - 1; n >= 0; n-- {
		w := item.Workers[n]
		// Only a live worker holds a request. A parked or retired one has no
		// runtime to hold it.
		if w.Parked || factoryWorkerRetired(item, w.AgentID) {
			continue
		}
		req, ok := read(w.AgentID)
		if !ok || req.Kind != contract.PendingApproval {
			// A question is the person's, always.
			continue
		}
		kind, reason := "", ""
		switch {
		case req.Tool == "mode.request" && w.Role == "reviewer":
			// An implementer runs in Act already, so only a reviewer's mode
			// request is the factory's to refuse (design D5).
			kind, reason = "reviewer_mode_refused", reviewerModeRefusal
		case req.Risk == "model-cost-consent":
			// A worker's children run on the model its approval allows, so a
			// consent asking about any other model is the factory's to refuse
			// rather than the person's to weigh (design D7).
			kind, reason = "worker_model_refused", factoryWorkerModelRefusal(factoryWorkerChildModel(item, w))
		default:
			continue
		}
		if err := refuse(req.SessionID, req.RequestID); err != nil {
			if errors.Is(err, ErrGone) {
				// Already answered, by a person or by the agent itself: nothing
				// here is left to journal.
				continue
			}
			return err
		}
		_, err := c.internalUpdate(item, kind, func(dst *FactoryItem) error {
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: kind, Message: reason})
			return nil
		})
		return err
	}
	return nil
}

// factoryWorkerChildModel is the model one factory worker's children may run on:
// the approval's own subagent model when it names one, and otherwise the model
// the worker itself runs on, which its children inherit (design D7).
func factoryWorkerChildModel(item FactoryItem, w FactoryWorker) string {
	if len(item.Approvals) == 0 {
		return ""
	}
	approval := item.Approvals[len(item.Approvals)-1]
	settings := approval.ImplementerSubagents
	routing := approval.Config.ImplementerRouting
	if w.Role == "reviewer" {
		settings = approval.ReviewerSubagents
		routing = factoryReviewerRouteFor(item, approval.Revision, 0, approval.Config)
	}
	if settings.Model != "" {
		return settings.Model
	}
	var route struct {
		Model string `json:"model"`
	}
	if json.Unmarshal(factoryWorkerRoute(routing, w.Role), &route) == nil {
		return route.Model
	}
	return ""
}

// factoryWorkerModelRefusal is why a child on another model is refused, naming
// the model the approval allows. A worker whose route names no model runs on the
// engine's default, which this cannot name, so the reason says what the rule is
// instead of inventing one.
func factoryWorkerModelRefusal(allowed string) string {
	if allowed == "" {
		return "a child runs on the model this worker runs on; it may not run on another"
	}
	return "children run on " + allowed + "; a child may not run on another model"
}
