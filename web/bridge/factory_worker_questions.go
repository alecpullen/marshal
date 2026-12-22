package bridge

import (
	"context"
	"encoding/json"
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
