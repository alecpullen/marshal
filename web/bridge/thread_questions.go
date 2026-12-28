package bridge

// thread_questions.go is a thread's saved questions: a short set an agent leaves
// for the person when nobody is in the talk, stored with the thread so its turn
// can end and the answers can start a later one. No turn is held open.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

const (
	threadToolAsk            = "thread_ask"
	threadQuestionsName      = "questions.json"
	threadAnswerIDPrefix     = "thr-ans-"
	threadQuestionsMax       = 5
	threadQuestionChoicesMax = 5
	threadQuestionTextLimit  = 1000 // bytes of one text
)

// threadQuestionsRefusal is a refusal worded for the agent: it carries the
// failure the tool answers with.
type threadQuestionsRefusal struct{ failure factoryToolFailure }

func (e threadQuestionsRefusal) Error() string { return e.failure.Message }

func threadQuestionsInvalid(message string) error {
	return threadQuestionsRefusal{failure: factoryToolFailure{Code: factoryCodeInvalidInput, Message: message}}
}

// threadQuestionsRecord is what questions.json holds.
type threadQuestionsRecord struct {
	Version int                       `json:"version"`
	Open    *contract.ThreadQuestions `json:"open,omitempty"`
	// Outbox is the composed message of an answered set, until it is waiting for
	// the agent.
	Outbox *contract.PromptRequest `json:"outbox,omitempty"`
	// Answered is the last answered set's request, for a repeat.
	AnsweredID     string `json:"answeredId,omitempty"`
	AnsweredDigest string `json:"answeredDigest,omitempty"`
	// Decisions are every answer given in this thread, by question ID.
	Decisions map[string]threadAnswered `json:"decisions,omitempty"`
}

// threadAnswered is one answer as a draft's decision needs it.
type threadAnswered struct {
	Question string   `json:"question"`
	Answer   string   `json:"answer"`
	Options  []string `json:"options,omitempty"`
	Assumed  bool     `json:"assumed,omitempty"` // the person left it to Marshal
	// Pictures are the answer's pictures, as the picture store holds them.
	Pictures []FactoryPicture `json:"pictures,omitempty"`
	At       time.Time        `json:"at"`
}

func (s *threadStore) questionsPath(threadID string) string {
	return filepath.Join(s.dir, threadID, threadQuestionsName)
}

// Questions reads a thread's record, an empty one when there is none.
func (s *threadStore) Questions(threadID string) (threadQuestionsRecord, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[threadID]; !ok {
		return threadQuestionsRecord{}, errThreadNotFound
	}
	return s.readQuestionsLocked(threadID)
}

func (s *threadStore) readQuestionsLocked(threadID string) (threadQuestionsRecord, error) {
	data, err := os.ReadFile(s.questionsPath(threadID))
	if errors.Is(err, os.ErrNotExist) {
		return threadQuestionsRecord{}, nil
	}
	if err != nil {
		return threadQuestionsRecord{}, fmt.Errorf("%w: read thread questions: %v", ErrCoordinatorUnavailable, err)
	}
	var rec threadQuestionsRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return threadQuestionsRecord{}, fmt.Errorf("%w: decode thread questions: %v", ErrCoordinatorUnavailable, err)
	}
	return rec, nil
}

// UpdateQuestions applies change and writes the record in one step. change
// returning an error writes nothing.
func (s *threadStore) UpdateQuestions(threadID string, change func(*threadQuestionsRecord) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[threadID]; !ok {
		return errThreadNotFound
	}
	rec, err := s.readQuestionsLocked(threadID)
	if err != nil {
		return err
	}
	if err := change(&rec); err != nil {
		return err
	}
	if rec.Version == 0 {
		rec.Version = 1
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("%w: encode thread questions: %v", ErrCoordinatorUnavailable, err)
	}
	return coordinatorWriteAtomic(s.questionsPath(threadID), data)
}

// threadAsk stores a new set in place of an open one. An empty list withdraws
// the open set.
func (s *Server) threadAsk(rec threadRecord, intro string, questions []contract.ThreadQuestion) (*contract.ThreadQuestions, error) {
	svc, err := s.threadAvailable()
	if err != nil {
		return nil, err
	}
	release := svc.lockThread(rec.ID)
	defer release()
	current, err := svc.store.Get(rec.ID)
	if err != nil {
		return nil, err
	}
	if current.Closed {
		return nil, errThreadClosed
	}
	intro = strings.TrimSpace(intro)
	if len(intro) > threadQuestionTextLimit {
		return nil, threadQuestionsInvalid(fmt.Sprintf("The intro is at most %d bytes.", threadQuestionTextLimit))
	}
	if len(questions) == 0 {
		if err := svc.store.UpdateQuestions(rec.ID, func(r *threadQuestionsRecord) error {
			r.Open = nil
			return nil
		}); err != nil {
			return nil, err
		}
		s.threadUpdated()
		return nil, nil
	}
	if len(questions) > threadQuestionsMax {
		return nil, threadQuestionsInvalid(fmt.Sprintf("Ask at most %d questions, and %d were given.", threadQuestionsMax, len(questions)))
	}
	seen := map[string]bool{}
	out := make([]contract.ThreadQuestion, 0, len(questions))
	for at, q := range questions {
		label := fmt.Sprintf("Question %d", at+1)
		if id := strings.TrimSpace(q.ID); id != "" {
			label = fmt.Sprintf("Question %q", id)
		}
		id := strings.TrimSpace(q.ID)
		if id == "" || len(id) > factoryBriefIDLimit || !factoryBriefIDValid(id) {
			return nil, threadQuestionsInvalid(fmt.Sprintf("%s: an id is required, at most %d bytes, and holds only a-z, 0-9 and -.", label, factoryBriefIDLimit))
		}
		if seen[id] {
			return nil, threadQuestionsInvalid(fmt.Sprintf("%s: the id %q is used more than once.", label, id))
		}
		seen[id] = true
		question := strings.TrimSpace(q.Question)
		if question == "" {
			return nil, threadQuestionsInvalid(fmt.Sprintf("%s: a question is required.", label))
		}
		if len(question) > threadQuestionTextLimit {
			return nil, threadQuestionsInvalid(fmt.Sprintf("%s: the question is at most %d bytes.", label, threadQuestionTextLimit))
		}
		why := strings.TrimSpace(q.Why)
		if len(why) > threadQuestionTextLimit {
			return nil, threadQuestionsInvalid(fmt.Sprintf("%s: why is at most %d bytes.", label, threadQuestionTextLimit))
		}
		if len(q.Choices) < 2 || len(q.Choices) > threadQuestionChoicesMax {
			return nil, threadQuestionsInvalid(fmt.Sprintf("%s: give between 2 and %d choices.", label, threadQuestionChoicesMax))
		}
		choices := make([]contract.ThreadQuestionChoice, 0, len(q.Choices))
		for _, ch := range q.Choices {
			text := strings.TrimSpace(ch.Label)
			if text == "" {
				return nil, threadQuestionsInvalid(fmt.Sprintf("%s: every choice needs a label.", label))
			}
			if len(text) > threadQuestionTextLimit {
				return nil, threadQuestionsInvalid(fmt.Sprintf("%s: a choice label is at most %d bytes.", label, threadQuestionTextLimit))
			}
			effect := strings.TrimSpace(ch.Effect)
			if len(effect) > threadQuestionTextLimit {
				return nil, threadQuestionsInvalid(fmt.Sprintf("%s: a choice effect is at most %d bytes.", label, threadQuestionTextLimit))
			}
			choices = append(choices, contract.ThreadQuestionChoice{Label: text, Effect: effect})
		}
		if q.Recommended < 0 || q.Recommended >= len(choices) {
			return nil, threadQuestionsInvalid(fmt.Sprintf("%s: the recommended choice is not one of its choices.", label))
		}
		out = append(out, contract.ThreadQuestion{
			ID:          id,
			Question:    question,
			Why:         why,
			Choices:     choices,
			Recommended: q.Recommended,
			Look:        q.Look,
		})
	}
	id, err := coordinatorRandomID()
	if err != nil {
		return nil, err
	}
	set := contract.ThreadQuestions{
		ID:        id,
		Intro:     intro,
		Questions: out,
		AskedAt:   svc.now().UTC(),
	}
	if err := svc.store.UpdateQuestions(rec.ID, func(r *threadQuestionsRecord) error {
		r.Open = &set
		return nil
	}); err != nil {
		return nil, err
	}
	s.threadUpdated()
	return &set, nil
}

// threadQuestionsToolDefinitions is the thread_ask tool's definition.
func threadQuestionsToolDefinitions() []map[string]any {
	return []map[string]any{{
		"name":        threadToolAsk,
		"description": "Leave the person up to five questions, normally three at most, and end your turn. Use it when nobody is in the talk. Each question has choices, the one you recommend, and what each leads to. An empty list takes back what you asked.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"intro": map[string]any{"type": "string", "description": "One or two sentences on why you ask"},
				"questions": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"id":       map[string]any{"type": "string", "description": "Short id for the draft's decision: a-z, 0-9 and -"},
							"question": map[string]any{"type": "string"},
							"why":      map[string]any{"type": "string", "description": "What depends on the answer"},
							"choices": map[string]any{
								"type":        "array",
								"description": "Two to five choices",
								"items": map[string]any{
									"type": "object",
									"properties": map[string]any{
										"label":  map[string]any{"type": "string"},
										"effect": map[string]any{"type": "string", "description": "What the choice leads to"},
									},
									"required":             []string{"label"},
									"additionalProperties": false,
								},
							},
							"recommended": map[string]any{"type": "integer", "minimum": 0, "description": "Index of the choice you would take"},
							"look":        map[string]any{"type": "boolean", "description": "The question is about how something looks, so the person may answer with a picture"},
						},
						"required":             []string{"id", "question", "choices", "recommended"},
						"additionalProperties": false,
					},
				},
			},
			"required":             []string{"questions"},
			"additionalProperties": false,
		},
	}}
}
