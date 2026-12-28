package bridge

// thread_questions.go is a thread's saved questions: a short set an agent leaves
// for the person when nobody is in the talk, stored with the thread so its turn
// can end and the answers can start a later one. No turn is held open.

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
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

	// threadAnswerPicturesMax is how many pictures one answer request holds.
	threadAnswerPicturesMax = 4
	// threadAnswersBodyLimit is what the picture uploads of one request add to
	// its body: four pictures at the size limit, base64-encoded, with room for
	// their names and descriptions and the answers.
	threadAnswersBodyLimit = threadAnswerPicturesMax*(factoryPictureMaxBytes/3*4+1024) + 64<<10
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
	// Order keeps the order the questions were asked in, across sets.
	Order int `json:"order,omitempty"`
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

// threadAnswersDigest is the canonical identity of one answers request.
func threadAnswersDigest(req contract.ThreadAnswersRequest) string {
	payload, _ := json.Marshal(req)
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// threadAnswerSet records the person's answers. The caller holds the thread's lock.
func (s *Server) threadAnswerSet(rec threadRecord, set string, req contract.ThreadAnswersRequest) error {
	svc, err := s.threadAvailable()
	if err != nil {
		return err
	}
	stored, err := svc.store.Questions(rec.ID)
	if err != nil {
		return err
	}
	digest := threadAnswersDigest(req)
	if stored.AnsweredID != "" && stored.AnsweredID == set {
		if stored.AnsweredDigest == digest {
			// The same set answered again with the same content: nothing changes.
			return nil
		}
		return errThreadConflict
	}
	if stored.Open == nil || stored.Open.ID != set {
		return errThreadNotFound
	}
	open := *stored.Open
	questionByID := map[string]contract.ThreadQuestion{}
	for _, q := range open.Questions {
		questionByID[q.ID] = q
	}
	answerByID := map[string]contract.ThreadQuestionAnswer{}
	for _, a := range req.Answers {
		id := strings.TrimSpace(a.ID)
		if id == "" {
			return fmt.Errorf("%w: every answer names its question", errThreadInput)
		}
		if _, dup := answerByID[id]; dup {
			return fmt.Errorf("%w: question %q is answered more than once", errThreadInput, id)
		}
		if _, ok := questionByID[id]; !ok {
			return fmt.Errorf("%w: the set has no question %q", errThreadInput, id)
		}
		if answerForms(a) > 1 {
			return fmt.Errorf("%w: answer %q gives more than one of choice, text and decide", errThreadInput, id)
		}
		answerByID[id] = a
	}
	for _, q := range open.Questions {
		a, ok := answerByID[q.ID]
		if !ok {
			return fmt.Errorf("%w: question %q is not answered", errThreadInput, q.ID)
		}
		if forms := answerForms(a); forms == 0 && len(a.Pictures) == 0 {
			return fmt.Errorf("%w: answer %q needs a choice, text, decide or a picture", errThreadInput, q.ID)
		}
		if len(strings.TrimSpace(a.Text)) > threadQuestionTextLimit {
			return fmt.Errorf("%w: answer %q is at most %d bytes", errThreadInput, q.ID, threadQuestionTextLimit)
		}
		if a.Choice != nil && (*a.Choice < 0 || *a.Choice >= len(q.Choices)) {
			return fmt.Errorf("%w: answer %q names a choice that is not one of its choices", errThreadInput, q.ID)
		}
	}

	// Collect the pictures in question order, validate them together, and
	// store each by digest as a draft's are.
	var uploads []contract.FactoryPictureUpload
	counts := map[string]int{}
	total := 0
	for _, q := range open.Questions {
		a := answerByID[q.ID]
		counts[q.ID] = len(a.Pictures)
		total += len(a.Pictures)
		uploads = append(uploads, a.Pictures...)
	}
	if total > threadAnswerPicturesMax {
		return fmt.Errorf("%w: an answer request carries at most %d pictures", errThreadInput, threadAnswerPicturesMax)
	}
	var storedPictures []FactoryPicture
	if len(uploads) > 0 {
		if err := factoryNormalizePictureUploads(uploads); err != nil {
			return fmt.Errorf("%w: %s", errThreadInput, err.Error())
		}
		api, ok := s.factory.(*factoryAPI)
		if !ok || api == nil || api.store == nil {
			return fmt.Errorf("%w: picture store unavailable", ErrCoordinatorUnavailable)
		}
		create := FactoryCreate{PictureUploads: uploads}
		if err := api.factoryStorePictures(&create); err != nil {
			return err
		}
		storedPictures = create.Pictures
	}

	now := svc.now().UTC()
	decisions := map[string]threadAnswered{}
	for k, v := range stored.Decisions {
		decisions[k] = v
	}
	nextOrder := 0
	for _, d := range stored.Decisions {
		if d.Order >= nextOrder {
			nextOrder = d.Order + 1
		}
	}
	at := 0
	for _, q := range open.Questions {
		a := answerByID[q.ID]
		answer, assumed, options := threadResolveAnswer(q, a)
		entry := threadAnswered{
			Question: q.Question,
			Answer:   answer,
			Options:  options,
			Assumed:  assumed,
			At:       now,
			Order:    nextOrder,
		}
		nextOrder++
		if n := counts[q.ID]; n > 0 {
			entry.Pictures = append([]FactoryPicture(nil), storedPictures[at:at+n]...)
			at += n
		}
		decisions[q.ID] = entry
	}

	msg := contract.PromptRequest{
		RequestID: threadAnswerIDPrefix + open.ID,
		Text:      threadAnswerText(open, req),
	}
	return svc.store.UpdateQuestions(rec.ID, func(r *threadQuestionsRecord) error {
		if r.Open == nil || r.Open.ID != open.ID {
			return errThreadNotFound
		}
		r.Open = nil
		r.AnsweredID = open.ID
		r.AnsweredDigest = digest
		if r.Decisions == nil {
			r.Decisions = map[string]threadAnswered{}
		}
		for id, entry := range decisions {
			r.Decisions[id] = entry
		}
		outbox := msg
		r.Outbox = &outbox
		return nil
	})
}

// answerForms counts how many of Choice, Text and Decide an answer sets.
func answerForms(a contract.ThreadQuestionAnswer) int {
	forms := 0
	if a.Choice != nil {
		forms++
	}
	if strings.TrimSpace(a.Text) != "" {
		forms++
	}
	if a.Decide {
		forms++
	}
	return forms
}

// threadResolveAnswer turns one answer into what a draft's decision records:
// the answer text, whether the person left it to Marshal, and the other choices.
func threadResolveAnswer(q contract.ThreadQuestion, a contract.ThreadQuestionAnswer) (string, bool, []string) {
	answer := ""
	assumed := false
	switch {
	case a.Decide:
		if q.Recommended >= 0 && q.Recommended < len(q.Choices) {
			answer = q.Choices[q.Recommended].Label
		}
		assumed = true
	case a.Choice != nil:
		if *a.Choice >= 0 && *a.Choice < len(q.Choices) {
			answer = q.Choices[*a.Choice].Label
		}
	default:
		answer = strings.TrimSpace(a.Text)
	}
	if answer == "" && len(a.Pictures) > 0 {
		names := make([]string, 0, len(a.Pictures))
		for _, p := range a.Pictures {
			if name := strings.TrimSpace(p.Name); name != "" {
				names = append(names, name)
			}
		}
		answer = "see the picture " + strings.Join(names, ", ")
	}
	var options []string
	for _, ch := range q.Choices {
		if ch.Label != answer {
			options = append(options, ch.Label)
		}
	}
	return answer, assumed, options
}

// threadAnswerText is the message the agent gets.
func threadAnswerText(set contract.ThreadQuestions, req contract.ThreadAnswersRequest) string {
	byID := map[string]contract.ThreadQuestionAnswer{}
	for _, a := range req.Answers {
		byID[strings.TrimSpace(a.ID)] = a
	}
	var b strings.Builder
	b.WriteString("Here are my answers.")
	var pictureNames []string
	for _, q := range set.Questions {
		a := byID[q.ID]
		answer, _, _ := threadResolveAnswer(q, a)
		if a.Decide && q.Recommended >= 0 && q.Recommended < len(q.Choices) {
			answer = "you decide; take your recommendation: " + q.Choices[q.Recommended].Label
		}
		fmt.Fprintf(&b, "\n- %s \u2192 %s", q.Question, answer)
		for _, p := range a.Pictures {
			if name := strings.TrimSpace(p.Name); name != "" {
				pictureNames = append(pictureNames, name)
				fmt.Fprintf(&b, "\n  Picture: %s", name)
			}
		}
	}
	if len(pictureNames) > 0 {
		b.WriteString("\nPictures: " + strings.Join(pictureNames, ", ") +
			". The builder will see it. Refer to it by its name in the plan.")
	}
	return b.String()
}

// threadSendAnswers moves an answered set's message to the waiting message. It
// leaves it in the outbox while another message waits.
func (s *Server) threadSendAnswers(threadID string) error {
	svc, err := s.threadAvailable()
	if err != nil {
		return err
	}
	rec, err := svc.store.Get(threadID)
	if err != nil {
		return err
	}
	if rec.Closed {
		return nil
	}
	stored, err := svc.store.Questions(threadID)
	if err != nil {
		return err
	}
	if stored.Outbox == nil {
		return nil
	}
	outbox := *stored.Outbox
	if err := svc.store.PutPending(threadID, outbox); err != nil {
		if errors.Is(err, errThreadBusy) {
			return nil
		}
		return err
	}
	return svc.store.UpdateQuestions(threadID, func(r *threadQuestionsRecord) error {
		if r.Outbox != nil && r.Outbox.RequestID == outbox.RequestID {
			r.Outbox = nil
		}
		return nil
	})
}

// threadOrderedAnswers answers the thread's answers in the order the questions
// were asked.
func threadOrderedAnswers(decisions map[string]threadAnswered) []threadAnsweredWithID {
	out := make([]threadAnsweredWithID, 0, len(decisions))
	for id, rec := range decisions {
		out = append(out, threadAnsweredWithID{ID: id, Answer: rec})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Answer.Order != out[j].Answer.Order {
			return out[i].Answer.Order < out[j].Answer.Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

type threadAnsweredWithID struct {
	ID     string
	Answer threadAnswered
}

// threadBriefWithAnswers answers brief with the thread's own answers among its
// decisions, which replace the agent's words for the same id.
func threadBriefWithAnswers(brief *FactoryBrief, decisions map[string]threadAnswered) *FactoryBrief {
	if len(decisions) == 0 {
		return factoryCloneBrief(brief)
	}
	out := factoryCloneBrief(brief)
	if out == nil {
		out = &FactoryBrief{}
	}
	whys := map[string]string{}
	if brief != nil {
		for _, d := range brief.Decisions {
			whys[d.ID] = d.Why
		}
	}
	answered := map[string]bool{}
	var list []FactoryBriefDecision
	for _, item := range threadOrderedAnswers(decisions) {
		// A brief holds at most factoryBriefDecisions decisions. The person's
		// answers come first and stay; the agent's own assumptions give way.
		if len(list) >= factoryBriefDecisions {
			break
		}
		answered[item.ID] = true
		source := FactoryBriefAnswered
		if item.Answer.Assumed {
			source = FactoryBriefAssumed
		}
		list = append(list, FactoryBriefDecision{
			ID:       item.ID,
			Question: item.Answer.Question,
			Answer:   item.Answer.Answer,
			Why:      whys[item.ID],
			Options:  append([]string(nil), item.Answer.Options...),
			Source:   source,
		})
	}
	for _, own := range out.Decisions {
		if len(list) >= factoryBriefDecisions {
			break
		}
		if answered[own.ID] {
			continue
		}
		copied := own
		copied.Options = append([]string(nil), own.Options...)
		copied.Source = FactoryBriefAssumed
		list = append(list, copied)
	}
	out.Decisions = list
	return out
}

// threadAnsweredDecisionIDs answers the ids of a brief's decisions a person
// answered, in the brief's order.
func threadAnsweredDecisionIDs(brief *FactoryBrief) []string {
	if brief == nil {
		return nil
	}
	var out []string
	for _, d := range brief.Decisions {
		if d.Source == FactoryBriefAnswered {
			out = append(out, d.ID)
		}
	}
	return out
}

// threadAnswerPictures answers the stored pictures of the thread's answers, in
// the order the questions were asked and without repeats.
func threadAnswerPictures(decisions map[string]threadAnswered) []FactoryPicture {
	seen := map[string]bool{}
	var out []FactoryPicture
	for _, item := range threadOrderedAnswers(decisions) {
		for _, p := range item.Answer.Pictures {
			if p.SHA256 == "" || seen[p.SHA256] {
				continue
			}
			seen[p.SHA256] = true
			out = append(out, p)
		}
	}
	return out
}

// threadAnswersRoute is POST /api/threads/{id}/questions/{set}/answers.
func (s *Server) threadAnswersRoute(w http.ResponseWriter, r *http.Request) {
	if s.threadReadyRefusesAgent(w, r) {
		return
	}
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	raw, readErr := readBoundedBodyLimit(r, threadAnswersBodyLimit)
	var body contract.ThreadAnswersRequest
	if readErr != nil || decodeInto(raw, &body) != nil {
		writeThreadError(w, fmt.Errorf("%w: invalid JSON body", errThreadInput))
		return
	}
	id := r.PathValue("id")
	// The runner and the projects' permission are asked before the per-thread
	// lock, as threadMessage asks, so the control-agent reads do not stall
	// this thread's delivery while they run.
	pre, preErr := svc.store.Get(id)
	var senderErr error
	if preErr == nil {
		senderErr = s.checkThreadSender(r.Context(), pre.Runner, pre.ProjectIDs, requestActor(r.Context()))
	}
	release := svc.lockThread(id)
	defer release()
	rec, err := svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	if rec.Closed {
		writeThreadError(w, errThreadClosed)
		return
	}
	if senderErr == nil && preErr != nil {
		senderErr = s.checkThreadSender(r.Context(), rec.Runner, rec.ProjectIDs, requestActor(r.Context()))
	}
	if senderErr != nil {
		writeThreadError(w, senderErr)
		return
	}
	if err := s.threadAnswerSet(rec, r.PathValue("set"), body); err != nil {
		writeThreadError(w, err)
		return
	}
	if err := s.threadSendAnswers(id); err != nil {
		writeThreadError(w, err)
		return
	}
	svc.reset(id)
	s.threadUpdated()
	s.threadWake()
	if rec, err = svc.store.Get(id); err != nil {
		writeThreadError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, s.threadView(rec))
}
