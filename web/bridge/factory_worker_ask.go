package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The history kinds a worker's wait for a permission is journalled under. Both
// carry the step's effect id.
const (
	factoryEventWorkerPermission        = "worker_permission"
	factoryEventWorkerPermissionSettled = "worker_permission_settled"
)

// A factory worker's agent can park on a request only a person answers: the
// model-cost consent a subagent asks for before it runs on a different model,
// a tool approval, or a question. The request lives on the agent in the fleet
// and the item's journal knows nothing of it, so before this the queue
// reported such an item as running: it holds its lane, its effect stays
// dispatched, and nothing said a person was needed. With one lane, one such
// reviewer starves the whole factory.
//
// The wait is read, never stored. The controller asks the fleet (the seam
// below) for each live worker's pending request when the queue or an item's
// status is derived, so it ends the moment the request is answered or the
// agent goes away, on this daemon or the next.

// factoryWorkerAskText is the longest line a request's text is clipped to.
const factoryWorkerAskText = 200

// SetWorkerAsk installs the reader of a worker agent's pending request. A nil
// reader reports none, which is every controller built without a fleet.
func (c *FactoryController) SetWorkerAsk(fn func(agentID string) (FactoryWorkerAsk, bool)) {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	c.workerAsk = fn
}

// factoryWorkerAsking reports the request one of the item's workers is parked
// on, or nil: the one a queue entry names. Only a worker that is live on the
// item counts: a parked or retired worker has no runtime to hold a request.
func (c *FactoryController) factoryWorkerAsking(i FactoryItem) *FactoryWorkerAsk {
	asks := c.factoryWorkersAsking(i)
	if len(asks) == 0 {
		return nil
	}
	return asks[0]
}

// factoryWorkersAsking reports every request the item's live workers are parked
// on, newest worker first — the reverse of the order the item lists them — or
// none. An implementer and a reviewer can both be live on an item at once, so
// an item page draws a card for each rather than naming one and hiding the
// rest.
func (c *FactoryController) factoryWorkersAsking(i FactoryItem) []*FactoryWorkerAsk {
	if c == nil || len(i.Workers) == 0 {
		return nil
	}
	read := factoryLockedRead(&c.obsMu, func() func(string) (FactoryWorkerAsk, bool) { return c.workerAsk })
	if read == nil {
		return nil
	}
	var asks []*FactoryWorkerAsk
	for n := len(i.Workers) - 1; n >= 0; n-- {
		w := i.Workers[n]
		if w.Parked || factoryWorkerRetired(i, w.AgentID) {
			continue
		}
		if ask, ok := read(w.AgentID); ok {
			ask.AgentID, ask.Role = w.AgentID, w.Role
			asks = append(asks, &ask)
		}
	}
	return asks
}

// factoryWorkerAsk is the fleet's reading of one agent's pending request. It
// reads the registry's own record of what the agent is parked on, as the
// agent list does, and never starts a runtime.
func (f *Fleet) factoryWorkerAsk(agentID string) (FactoryWorkerAsk, bool) {
	if f == nil {
		return FactoryWorkerAsk{}, false
	}
	rt, err := f.runtimeForAgent(agentID)
	if err != nil || rt == nil || rt.reg == nil {
		return FactoryWorkerAsk{}, false
	}
	sid := f.sessionIDFor(rt)
	if rt.reg.Pending(sid) == "" {
		return FactoryWorkerAsk{}, false
	}
	req, ok := rt.reg.PendingRequest(sid)
	if !ok {
		return FactoryWorkerAsk{}, false
	}
	// The registry cannot say when the bridge first saw the request or keep a
	// payload it was not given; the live state supplies both, as it does for
	// the agent list.
	live := f.live.get(agentID)
	if live.pending != nil && live.pending.id == req.ID {
		if req.Params == nil {
			req.Params = live.pending.params
		}
		if !live.pending.at.IsZero() {
			req.At = live.pending.at.UnixMilli()
		}
	}
	ask := FactoryWorkerAsk{
		Kind:      req.Kind,
		SessionID: sid,
		RequestID: req.ID,
		Text:      factoryWorkerAskLine(req),
		Questions: factoryWorkerAskQuestions(req),
	}
	if req.At > 0 {
		ask.Since = time.UnixMilli(req.At).UTC()
	}
	return ask, true
}

// factoryWorkerAskQuestions reads a question request's own questions, so the
// card offers the options the agent framed instead of a free-text box for a
// choice it already named. The payload is the agent's ACP request and nothing
// here can fail the queue: one it cannot read answers no questions, which a
// card reads as a question asked in the agent's words.
func factoryWorkerAskQuestions(req contract.PendingRequest) []FactoryWorkerAskQuestion {
	if req.Kind != contract.PendingQuestion || len(req.Params) == 0 {
		return nil
	}
	var params struct {
		Questions []struct {
			Question string                     `json:"question"`
			Options  []factoryWorkerAskOptionIn `json:"options"`
			Multi    bool                       `json:"multi"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(req.Params, &params); err != nil {
		return nil
	}
	out := make([]FactoryWorkerAskQuestion, 0, len(params.Questions))
	for _, q := range params.Questions {
		question := FactoryWorkerAskQuestion{Text: strings.TrimSpace(q.Question), Multi: q.Multi}
		for _, option := range q.Options {
			question.Options = append(question.Options, FactoryWorkerAskOption{
				Label:       option.Label,
				Value:       option.Label,
				Description: option.Description,
			})
		}
		out = append(out, question)
	}
	return out
}

// factoryWorkerAskOptionIn accepts an option as the agent may write it: an
// object with a label and description, or the bare string the simpler form
// sends (`internal/app/session`'s QuestionOption decodes both).
type factoryWorkerAskOptionIn struct {
	Label       string
	Description string
}

func (o *factoryWorkerAskOptionIn) UnmarshalJSON(b []byte) error {
	var label string
	if json.Unmarshal(b, &label) == nil {
		o.Label = strings.TrimSpace(label)
		return nil
	}
	var object struct {
		Label       string `json:"label"`
		Description string `json:"description,omitempty"`
	}
	if err := json.Unmarshal(b, &object); err != nil {
		return err
	}
	o.Label = strings.TrimSpace(object.Label)
	o.Description = strings.TrimSpace(object.Description)
	return nil
}

// factoryWorkerAskLine is what a pending request asks, in its own words and on
// one line: an approval's reason, else the command or tool it is for; a
// question's first question. The payload is the agent's own ACP request and its
// shape varies by tool, so every field is read defensively and nothing here can
// fail the queue.
func factoryWorkerAskLine(req contract.PendingRequest) string {
	var params map[string]any
	if len(req.Params) > 0 {
		_ = json.Unmarshal(req.Params, &params)
	}
	text := ""
	str := func(v any) string {
		s, _ := v.(string)
		return strings.TrimSpace(s)
	}
	if req.Kind == contract.PendingQuestion {
		if qs, ok := params["questions"].([]any); ok && len(qs) > 0 {
			if first, ok := qs[0].(map[string]any); ok {
				text = str(first["question"])
			}
		}
		if text == "" {
			text = "A question for you"
		}
	} else {
		for _, key := range []string{"reason", "command", "toolName"} {
			if text = str(params[key]); text != "" {
				break
			}
		}
		if text == "" {
			text = "An approval for you"
		}
	}
	text = strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	if len(text) > factoryWorkerAskText {
		text = text[:factoryWorkerAskText] + "…"
	}
	return text
}

// recordWorkerPermissions journals, for every item the factory owns, a
// permission its worker started or stopped waiting for since the last pass.
//
// The wait is read live from the fleet, so the journal only records when the
// pass saw it start and stop: the timeline cuts that stretch out of the step
// the worker was dispatched for and counts it as the person's time, rather
// than as work.
func (c *FactoryController) recordWorkerPermissions(ctx context.Context) error {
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
		if err := c.recordWorkerPermission(item); err != nil {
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

// recordWorkerPermission journals at most one entry on one item: the start of
// a wait a worker's approval parked it on, or the end of the wait the journal
// already holds. The next pass records anything that remains.
func (c *FactoryController) recordWorkerPermission(item FactoryItem) error {
	approvalAsk := func() *FactoryWorkerAsk {
		for _, ask := range c.factoryWorkersAsking(item) {
			if ask.Kind == contract.PendingApproval {
				return ask
			}
		}
		return nil
	}
	var last *FactoryEffect
	if len(item.Effects) > 0 {
		last = &item.Effects[len(item.Effects)-1]
	}
	// Open when the newest entry of either kind is a start.
	open := false
	var openEffectID string
	for n := len(item.History) - 1; n >= 0; n-- {
		ev := item.History[n]
		if ev.Kind != factoryEventWorkerPermission && ev.Kind != factoryEventWorkerPermissionSettled {
			continue
		}
		open = ev.Kind == factoryEventWorkerPermission
		openEffectID = ev.EffectID
		break
	}
	if !open {
		ask := approvalAsk()
		if ask == nil || last == nil || last.Status != "dispatched" || last.Worker == nil || last.Worker.AgentID != ask.AgentID {
			return nil
		}
		_, err := c.internalUpdate(item, factoryEventWorkerPermission, func(dst *FactoryItem) error {
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryEventWorkerPermission, EffectID: last.ID, Message: ask.Text})
			return nil
		})
		return err
	}
	// Open: it settles when no worker holds an approval any more, or when the
	// effect the entry names is no longer the item's last.
	if approvalAsk() != nil && last != nil && last.ID == openEffectID {
		return nil
	}
	_, err := c.internalUpdate(item, factoryEventWorkerPermissionSettled, func(dst *FactoryItem) error {
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryEventWorkerPermissionSettled, EffectID: openEffectID})
		return nil
	})
	return err
}
