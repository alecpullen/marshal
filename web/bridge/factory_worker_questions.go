package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"marshal/web/bridge/contract"
)

// A factory worker's agent can ask a question in the middle of its turn: a
// session/request_question the bridge parks in its registry. The factory's own
// recommendation path only read an item's decision, which a worker's final
// report produces, so a question asked mid-turn stayed parked unseen while the
// item held its effect.
//
// The seam below is optional on the effects host: the local host answers it
// over the fleet's registry, the peer host over the peer family, and a host
// that does not implement it (a fake, an older peer) is skipped rather than
// failing the pass.

// factoryWorkerQuestions is the optional seam on the effects host that reads
// and answers one worker's pending mid-turn question.
type factoryWorkerQuestions interface {
	// PendingQuestion reads the question a worker's agent parked mid-turn. It
	// reports false when the worker has no pending question; the error is the
	// runtime or ownership check that could not be read.
	PendingQuestion(ctx context.Context, item FactoryItem, worker FactoryWorker) (factoryWorkerQuestion, bool, error)
	// AnswerQuestion delivers the person's or the factory's answer to one
	// pending question, by the path a person's answer takes on the HTTP layer.
	AnswerQuestion(ctx context.Context, item FactoryItem, worker FactoryWorker, questionID string, a Answers) error
}

// factoryWorkerQuestion is the question a worker's agent parked mid-turn: the
// request's id and session, and the question the agent asked with the options
// it offered.
type factoryWorkerQuestion struct {
	ID        string                       `json:"id"`
	SessionID string                       `json:"sessionId,omitempty"`
	Questions []factoryWorkerQuestionEntry `json:"questions,omitempty"`
}

// factoryWorkerQuestionEntry is one question the agent asked with the options
// it offered, each labelled exactly as the agent wrote it (including any
// "(recommended)" suffix).
type factoryWorkerQuestionEntry struct {
	Question string          `json:"question"`
	Options  []FactoryChoice `json:"options,omitempty"`
}

// factoryWorkerQuestionOptionIn accepts an option as the agent may write it: an
// object with a label and description, or the bare string the simpler form
// sends. The label is kept exactly as sent, never trimmed, so an answer
// matches what the agent offered.
type factoryWorkerQuestionOptionIn struct {
	Label       string
	Description string
}

func (o *factoryWorkerQuestionOptionIn) UnmarshalJSON(b []byte) error {
	var label string
	if json.Unmarshal(b, &label) == nil {
		o.Label = label
		return nil
	}
	var object struct {
		Label       string `json:"label"`
		Description string `json:"description,omitempty"`
	}
	if err := json.Unmarshal(b, &object); err != nil {
		return err
	}
	o.Label, o.Description = object.Label, object.Description
	return nil
}

// factoryDecodeWorkerQuestion reads a question request's params into the
// question the factory handles: the question and each option's label exactly as
// sent, with its description as the choice's detail. A payload the bridge
// cannot read answers false, so the pass sees no question and never fails.
func factoryDecodeWorkerQuestion(params json.RawMessage) (factoryWorkerQuestion, bool) {
	if len(params) == 0 || string(params) == "null" {
		return factoryWorkerQuestion{}, false
	}
	var in struct {
		SessionID  string `json:"sessionId"`
		QuestionID string `json:"questionId"`
		Questions  []struct {
			Question string                          `json:"question"`
			Options  []factoryWorkerQuestionOptionIn `json:"options"`
		} `json:"questions"`
	}
	if err := json.Unmarshal(params, &in); err != nil {
		return factoryWorkerQuestion{}, false
	}
	out := factoryWorkerQuestion{ID: in.QuestionID, SessionID: in.SessionID}
	for _, q := range in.Questions {
		entry := factoryWorkerQuestionEntry{Question: strings.TrimSpace(q.Question)}
		for _, option := range q.Options {
			entry.Options = append(entry.Options, FactoryChoice{Label: option.Label, Detail: option.Description})
		}
		out.Questions = append(out.Questions, entry)
	}
	return out, len(out.Questions) > 0
}

// PendingQuestion reads the question a worker's agent parked mid-turn: the
// worker's runtime is resolved through the same ownership checks every worker
// call makes, and the registry's pending request is decoded into the question.
func (h *factoryLocalHost) PendingQuestion(_ context.Context, item FactoryItem, worker FactoryWorker) (factoryWorkerQuestion, bool, error) {
	if h.workers == nil {
		return factoryWorkerQuestion{}, false, fmt.Errorf("%w: factory runtime unavailable", ErrFactoryRefused)
	}
	rt, err := h.workers.workerRuntime(item, worker)
	if err != nil {
		return factoryWorkerQuestion{}, false, err
	}
	req, ok := rt.reg.PendingRequest(worker.SessionID)
	if !ok || req.Kind != contract.PendingQuestion {
		return factoryWorkerQuestion{}, false, nil
	}
	q, _ := factoryDecodeWorkerQuestion(req.Params)
	if q.ID == "" {
		q.ID = req.ID
	}
	if q.SessionID == "" {
		q.SessionID = worker.SessionID
	}
	return q, true, nil
}

// AnswerQuestion delivers an answer to one pending question a worker's agent
// parked, by the path the HTTP layer's own answer takes.
func (h *factoryLocalHost) AnswerQuestion(_ context.Context, _ FactoryItem, worker FactoryWorker, questionID string, a Answers) error {
	if h.fleet == nil {
		return fmt.Errorf("%w: fleet unavailable", ErrFactoryRefused)
	}
	return h.fleet.ResolveQuestion(worker.SessionID, questionID, a)
}

// PendingQuestion reads a peer host's answer for the question a worker's agent
// parked mid-turn.
func (h *factoryPeerHost) PendingQuestion(ctx context.Context, item FactoryItem, worker FactoryWorker) (factoryWorkerQuestion, bool, error) {
	var out struct {
		Question *factoryWorkerQuestion `json:"question,omitempty"`
	}
	if err := h.workerCall(ctx, "pending-question", item, worker, nil, &out); err != nil {
		return factoryWorkerQuestion{}, false, err
	}
	if out.Question == nil {
		return factoryWorkerQuestion{}, false, nil
	}
	return *out.Question, true, nil
}

// factoryPeerQuestionArgs is the payload one peer question answer carries: the
// worker the question belongs to, the question's id and the answer.
type factoryPeerQuestionArgs struct {
	Worker     *FactoryWorker `json:"worker"`
	QuestionID string         `json:"questionId"`
	Answers    *Answers       `json:"answers"`
}

// AnswerQuestion delivers the answer to a peer host's pending question.
func (h *factoryPeerHost) AnswerQuestion(ctx context.Context, item FactoryItem, worker FactoryWorker, questionID string, a Answers) error {
	return h.factoryPeerCall(ctx, "answer-question", item, factoryPeerQuestionArgs{
		Worker:     &worker,
		QuestionID: questionID,
		Answers:    &a,
	}, nil)
}

// factoryWorkerQuestionRecommended finds the option the agent marked as its own
// pick: the one label that ends with "(recommended)", matched
// case-insensitively. It returns the label the option is answered with — the
// suffix ignored — and false when no option or more than one is marked, or the
// label names nothing but the suffix.
func factoryWorkerQuestionRecommended(choices []FactoryChoice) (string, bool) {
	const suffix = "(recommended)"
	label := ""
	found := false
	for _, choice := range choices {
		trimmed := strings.TrimSpace(choice.Label)
		if len(trimmed) < len(suffix) || !strings.EqualFold(trimmed[len(trimmed)-len(suffix):], suffix) {
			continue
		}
		if found {
			return "", false
		}
		found = true
		label = strings.TrimSpace(trimmed[:len(trimmed)-len(suffix)])
	}
	if !found || label == "" {
		return "", false
	}
	return label, true
}

// handleWorkerQuestions reads each live worker's pending mid-turn question: it
// is answered with the worker's own recommendation when the project lets the
// factory do so, and otherwise surfaced on the item as a decision whose answer
// resolves the request. A decision whose request has gone is cleared.
//
// It runs each pass beside answerRecommendedQuestions, before the journal is
// listed below the pass, so the rest of the pass reads the answered item.
func (c *FactoryController) handleWorkerQuestions(ctx context.Context) error {
	if c == nil || c.store == nil {
		return nil
	}
	for _, item := range c.store.List() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if factoryHeld(item) {
			continue
		}
		if err := c.handleWorkerQuestion(ctx, item); err != nil {
			if errors.Is(err, ErrFactoryConflict) {
				// The item moved under this pass. It is read again next
				// pass, and the items beside it are still visited.
				continue
			}
			c.logItemError(item.ID, err)
		}
	}
	return nil
}

// handleWorkerQuestion handles one item at a time, so an item whose journal
// moved cannot have a second write journalled against a stale version. The next
// pass handles any that remain.
func (c *FactoryController) handleWorkerQuestion(ctx context.Context, item FactoryItem) error {
	if !factoryOwnsState(item.State) || len(item.Effects) == 0 {
		return nil
	}
	e := item.Effects[len(item.Effects)-1]
	if e.Status != "dispatched" || e.Worker == nil {
		return nil
	}
	switch e.Kind {
	case "implement", "review", "describe":
	default:
		return nil
	}
	host, err := c.hostForWorker(item, e.Worker)
	if err != nil {
		return err
	}
	questions, ok := host.(factoryWorkerQuestions)
	if !ok {
		// A host that cannot read a worker question is skipped, as the
		// optional seam says.
		return nil
	}
	q, ok, err := questions.PendingQuestion(ctx, item, *e.Worker)
	if err != nil {
		return err
	}
	if !ok {
		if item.Decision == nil || item.Decision.WorkerRequest == nil {
			return nil
		}
		// The request has gone, because the turn ended: the decision is
		// cleared at the next pass and the item goes back to the state its
		// effect runs in.
		_, err := c.internalUpdate(item, "worker_question_gone", func(dst *FactoryItem) error {
			if dst.Decision == nil || dst.Decision.WorkerRequest == nil {
				return ErrFactoryConflict
			}
			if len(dst.Effects) == 0 || dst.Effects[len(dst.Effects)-1].ID != e.ID {
				return ErrFactoryConflict
			}
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "worker_question_gone", EffectID: e.ID,
				Message: "the question the worker asked is no longer pending; the decision is cleared"})
			dst.Decision = nil
			dst.State = factoryStateAfterRecovery(e)
			return nil
		})
		return err
	}
	question := "A question for you"
	if len(q.Questions) > 0 {
		if text := strings.TrimSpace(q.Questions[0].Question); text != "" {
			question = text
		}
	}
	// The recommended option is the agent's own pick, marked with a
	// "(recommended)" suffix in its label: exactly one question, one option
	// marked, and the project's policy on answers it for the turn, which just
	// carries on.
	if len(q.Questions) == 1 {
		if label, ok := factoryWorkerQuestionRecommended(q.Questions[0].Options); ok && c.answersRecommendation(item.ProjectRoot) {
			a := Answers{Answers: []contract.Answer{{Question: question, Answer: label}}}
			if err := questions.AnswerQuestion(ctx, item, *e.Worker, q.ID, a); err != nil {
				return err
			}
			_, err := c.internalUpdate(item, "worker_question_answered", func(dst *FactoryItem) error {
				if len(dst.Effects) == 0 || dst.Effects[len(dst.Effects)-1].ID != e.ID {
					return ErrFactoryConflict
				}
				if dst.Decision != nil && dst.Decision.WorkerRequest != nil && dst.Decision.WorkerRequest.QuestionID == q.ID {
					// An earlier pass surfaced this question; the answer
					// clears the decision and restores the state the
					// effect runs in.
					dst.Decision = nil
					dst.State = factoryStateAfterRecovery(dst.Effects[len(dst.Effects)-1])
				}
				dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "worker_question_answered", EffectID: e.ID,
					Message: question + " → " + label})
				return nil
			})
			return err
		}
	}
	if item.Decision != nil {
		return nil
	}
	var choices []FactoryChoice
	if len(q.Questions) > 0 {
		choices = q.Questions[0].Options
	}
	sessionID := q.SessionID
	if sessionID == "" {
		sessionID = e.Worker.SessionID
	}
	_, err = c.internalUpdate(item, "worker_question", func(dst *FactoryItem) error {
		if dst.Decision != nil {
			return ErrFactoryConflict
		}
		if len(dst.Effects) == 0 || dst.Effects[len(dst.Effects)-1].ID != e.ID || dst.Effects[len(dst.Effects)-1].Status != "dispatched" {
			return ErrFactoryConflict
		}
		factoryQuestionDecision(dst, question, "", c.now())
		dst.Decision.EffectID = e.ID
		dst.Decision.Choices = choices
		dst.Decision.WorkerRequest = &contract.FactoryWorkerRequest{SessionID: sessionID, QuestionID: q.ID}
		dst.State = "needs_input"
		return nil
	})
	return err
}

// answerWorkerQuestion answers a question decision raised for a worker's
// mid-turn question: it resolves the pending request instead of preparing a
// new turn, then clears the decision and returns the item to the state its
// effect runs in. It reports handled false for any other answer, which the
// command path applies as it always did.
//
// The host call runs before the journal write. A request that has already gone
// clears the decision anyway, with an event saying so.
func (c *FactoryController) answerWorkerQuestion(ctx context.Context, itemID string, cmd FactoryCommand, p *factoryPrincipal) (FactoryItem, bool, error) {
	before, err := c.store.Get(itemID)
	if err != nil {
		return FactoryItem{}, true, err
	}
	if before.Decision == nil || before.Decision.WorkerRequest == nil {
		return FactoryItem{}, false, nil
	}
	if before.Decision.ID != cmd.DecisionID {
		return FactoryItem{}, true, fmt.Errorf("%w: the decision you answered was already answered; the item now asks a %s decision", ErrFactoryConflict, before.Decision.Kind)
	}
	if before.Decision.Kind != "question" {
		return FactoryItem{}, true, fmt.Errorf("%w: the decision is a %s decision, and only a question takes an answer", ErrFactoryConflict, before.Decision.Kind)
	}
	answer := strings.TrimSpace(cmd.Answer)
	if answer == "" {
		return FactoryItem{}, true, fmt.Errorf("%w: an answer needs text", ErrFactoryConflict)
	}
	var e *FactoryEffect
	for n := len(before.Effects) - 1; n >= 0; n-- {
		if before.Effects[n].ID == before.Decision.EffectID {
			e = &before.Effects[n]
			break
		}
	}
	if e == nil || e.Worker == nil {
		return FactoryItem{}, true, fmt.Errorf("%w: the step that asked the question cannot be found in the journal", ErrFactoryConflict)
	}
	host, err := c.hostForWorker(before, e.Worker)
	if err != nil {
		return FactoryItem{}, true, err
	}
	questions, ok := host.(factoryWorkerQuestions)
	if !ok {
		return FactoryItem{}, true, fmt.Errorf("%w: this factory cannot answer a worker's question", ErrFactoryUnavailable)
	}
	question := strings.TrimSpace(before.Decision.Question)
	if question == "" {
		question = "A question for you"
	}
	a := Answers{Answers: []contract.Answer{{Question: question, Answer: answer}}}
	gone := false
	if err := questions.AnswerQuestion(ctx, before, *e.Worker, before.Decision.WorkerRequest.QuestionID, a); err != nil {
		if !errors.Is(err, ErrGone) {
			return FactoryItem{}, true, err
		}
		gone = true
	}
	raw, err := factoryCommandJournal(cmd, p)
	if err != nil {
		return FactoryItem{}, true, err
	}
	saved, err := c.store.UpdateWithView(itemID, cmd.RequestID, cmd.ExpectedVersion, raw, func(dst *FactoryItem, _ factoryItemView, _ factoryItems) error {
		if dst.Decision == nil || dst.Decision.WorkerRequest == nil || dst.Decision.ID != cmd.DecisionID {
			return ErrFactoryConflict
		}
		if len(dst.Effects) == 0 || dst.Effects[len(dst.Effects)-1].ID != e.ID {
			return ErrFactoryConflict
		}
		if gone {
			dst.Decision = nil
			dst.State = factoryStateAfterRecovery(dst.Effects[len(dst.Effects)-1])
			dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: "worker_question_gone", EffectID: e.ID,
				Message: "the question the worker asked is no longer pending; the decision is cleared"})
			return nil
		}
		answered := p.event(factoryAnswerKind, answer, cmd.DecisionID, c.now())
		answered.EffectID = e.ID
		dst.History = append(dst.History, answered)
		dst.Decision = nil
		dst.State = factoryStateAfterRecovery(dst.Effects[len(dst.Effects)-1])
		return nil
	}, c.now())
	if err == nil {
		c.noteItem(saved)
		c.Wake()
	}
	return saved, true, err
}

// factoryWorkerQuestionText is the length a refusal clips a pending question
// to: the first 120 runes, as the spec's honest refusals name it.
const factoryWorkerQuestionText = 120

// factoryWorkerQuestionLine is the question a worker's request asks, on one
// line and clipped to 120 runes: what a refusal names. An unreadable payload
// answers the fallback text rather than failing.
func factoryWorkerQuestionLine(q factoryWorkerQuestion) string {
	text := ""
	if len(q.Questions) > 0 {
		text = strings.TrimSpace(q.Questions[0].Question)
	}
	text = strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	if text == "" {
		text = "A question for you"
	}
	if runes := []rune(text); len(runes) > factoryWorkerQuestionText {
		text = string(runes[:factoryWorkerQuestionText]) + "…"
	}
	return text
}

// factoryPendingQuestionRefusal is the sentence a refusal names a worker's
// pending question with, or "" when the session is not waiting on one. It
// reads the registry's own request, for the paths that hold the runtime
// rather than the effects host.
func factoryPendingQuestionRefusal(reg *Registry, sessionID string) string {
	if reg == nil {
		return ""
	}
	req, ok := reg.PendingRequest(sessionID)
	if !ok || req.Kind != contract.PendingQuestion {
		return ""
	}
	q, _ := factoryDecodeWorkerQuestion(req.Params)
	return "the worker is waiting on a question: " + factoryWorkerQuestionLine(q) + "; answer it on the item"
}

// factoryPendingQuestionNote is the same sentence through the effects host, for
// the recovery message: "" when the host lacks the seam or the worker has no
// question to show.
func (c *FactoryController) factoryPendingQuestionNote(ctx context.Context, item FactoryItem, worker *FactoryWorker) string {
	if worker == nil {
		return ""
	}
	host, err := c.hostForWorker(item, worker)
	if err != nil {
		return ""
	}
	questions, ok := host.(factoryWorkerQuestions)
	if !ok {
		return ""
	}
	q, ok, err := questions.PendingQuestion(ctx, item, *worker)
	if err != nil || !ok {
		return ""
	}
	return "the worker is waiting on a question: " + factoryWorkerQuestionLine(q) + "; answer it on the item"
}
