package bridge

// thread_ready.go is a thread's card of ready plans: the agent marks them with
// thread_ready, the daemon checks them and keeps one card in the thread's
// folder, and a person's press creates the drafts and, for start, approves them
// (T26 to T29).

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

const (
	threadReadyName        = "ready.json"
	threadToolReady        = "thread_ready"
	threadReadyMaxPlans    = 16
	threadReadyCheckWindow = 15 * time.Second
)

var (
	errThreadReadyUnknown = errors.New("bridge: unknown card")
	errThreadReadyChanged = errors.New("bridge: the plans changed since the card was shown")
	errThreadReadyPressed = errors.New("bridge: the card was pressed already")
)

// threadReadyPlanArgs is one plan as the agent names it.
type threadReadyPlanArgs struct {
	Document           string                       `json:"document"` // a plan document's ID
	Key                string                       `json:"key"`
	ProjectID          string                       `json:"projectId,omitempty"` // may be left out with one project
	Config             json.RawMessage              `json:"config"`              // as factory_create_draft takes it
	Needs              []string                     `json:"needs,omitempty"`
	NotAlongside       []string                     `json:"notAlongside,omitempty"`
	AcceptanceCriteria []FactoryAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	Brief              *FactoryBrief                `json:"brief,omitempty"`
}

// threadReadyRecord is what ready.json holds: the card as it was made, the
// arguments its drafts are built from, and what a press did so far.
type threadReadyRecord struct {
	Version  int                   `json:"version"`
	Card     contract.ThreadReady  `json:"card"`
	Args     []threadReadyPlanArgs `json:"args"`
	Settings map[string]string     `json:"settings"` // project ID to settings version
	// Resolved is, for each project, a digest of the configuration its plans
	// would be approved with when the card was made. A record from before it
	// existed has none, and is compared by Settings as it always was.
	Resolved map[string]string `json:"resolved,omitempty"`
	// Crew is what a person chose, by plan key. A card made again keeps it.
	Crew map[string]threadReadyCrew `json:"crew,omitempty"`
	// Issue is the issue reference the card was made with. It is read from here
	// on a press: the thread's own reference may move on, and a repeated press
	// has to send the same request.
	Issue  *FactoryIssueRef `json:"issue,omitempty"`
	Closed bool             `json:"closed,omitempty"`
}

// threadReadyRefusal is a card refusal worded for the agent: it carries the
// failure the tool answers with.
type threadReadyRefusal struct{ failure factoryToolFailure }

func (e threadReadyRefusal) Error() string { return e.failure.Message }

func threadReadyInvalid(message string) error {
	return threadReadyRefusal{failure: factoryToolFailure{Code: factoryCodeInvalidInput, Message: message}}
}

// threadReadyProblemText is the refusal text of one factory error as a plan's
// Problem.
func threadReadyProblemText(err error) string {
	if err == nil {
		return ""
	}
	if refusal, ok := factoryRefusalOf(err); ok && strings.TrimSpace(refusal.Reason) != "" {
		return refusal.Reason
	}
	return err.Error()
}

// threadReadyFirstProblem answers the first problem a press left on a plan of
// the card, "" when it left none.
func threadReadyFirstProblem(card contract.ThreadReady) string {
	for _, plan := range card.Plans {
		if strings.TrimSpace(plan.Problem) != "" {
			return plan.Problem
		}
	}
	return ""
}

// ---------------------------------------------------------------------------
// Store: ready.json and a document's item
// ---------------------------------------------------------------------------

func (s *threadStore) readyPath(threadID string) string {
	return filepath.Join(s.dir, threadID, threadReadyName)
}

// Ready reads a thread's card record.
func (s *threadStore) Ready(threadID string) (threadReadyRecord, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[threadID]; !ok {
		return threadReadyRecord{}, false, errThreadNotFound
	}
	return s.readReadyLocked(threadID)
}

func (s *threadStore) readReadyLocked(threadID string) (threadReadyRecord, bool, error) {
	data, err := os.ReadFile(s.readyPath(threadID))
	if errors.Is(err, os.ErrNotExist) {
		return threadReadyRecord{}, false, nil
	}
	if err != nil {
		return threadReadyRecord{}, false, fmt.Errorf("%w: read thread card: %v", ErrCoordinatorUnavailable, err)
	}
	var rec threadReadyRecord
	if err := json.Unmarshal(data, &rec); err != nil {
		return threadReadyRecord{}, false, fmt.Errorf("%w: decode thread card: %v", ErrCoordinatorUnavailable, err)
	}
	return rec, true, nil
}

// PutReady stores a thread's card record.
func (s *threadStore) PutReady(threadID string, rec threadReadyRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[threadID]; !ok {
		return errThreadNotFound
	}
	data, err := json.Marshal(rec)
	if err != nil {
		return fmt.Errorf("%w: encode thread card: %v", ErrCoordinatorUnavailable, err)
	}
	return coordinatorWriteAtomic(s.readyPath(threadID), data)
}

// SetDocumentItem records the item a document was made into.
func (s *threadStore) SetDocumentItem(threadID, docID, itemID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.records[threadID]; !ok {
		return errThreadNotFound
	}
	if !validThreadDocumentID(docID) {
		return errThreadDocumentUnknown
	}
	entry, err := s.readDocumentEntryLocked(threadID, docID)
	if err != nil {
		return err
	}
	if entry.ItemID == itemID {
		return nil
	}
	entry.ItemID = itemID
	data, err := json.Marshal(entry)
	if err != nil {
		return fmt.Errorf("%w: encode thread document: %v", ErrCoordinatorUnavailable, err)
	}
	return coordinatorWriteAtomic(filepath.Join(s.documentDir(threadID, docID), threadDocumentEntryName), data)
}

// ---------------------------------------------------------------------------
// Fingerprint and submissions
// ---------------------------------------------------------------------------

type threadReadyFingerprintPlan struct {
	Key          string                       `json:"key"`
	DocumentID   string                       `json:"documentId"`
	Version      int                          `json:"version"`
	SHA256       string                       `json:"sha256"`
	ProjectID    string                       `json:"projectId"`
	Config       json.RawMessage              `json:"config"`
	Needs        []string                     `json:"needs,omitempty"`
	NotAlongside []string                     `json:"notAlongside,omitempty"`
	Criteria     []FactoryAcceptanceCriterion `json:"acceptanceCriteria,omitempty"`
	Brief        *FactoryBrief                `json:"brief,omitempty"`
}

// threadReadyFingerprint covers the title, the spec's and each plan's
// document, version and SHA-256, and each plan's key, project, resolved config,
// edges and criteria, in order.
func threadReadyFingerprint(rec threadReadyRecord) string {
	type specPart struct {
		ID      string `json:"id"`
		Version int    `json:"version"`
		SHA256  string `json:"sha256"`
	}
	var spec *specPart
	if rec.Card.Spec != nil {
		spec = &specPart{ID: rec.Card.Spec.ID, Version: rec.Card.Spec.Version, SHA256: rec.Card.Spec.SHA256}
	}
	plans := make([]threadReadyFingerprintPlan, 0, len(rec.Card.Plans))
	for i, p := range rec.Card.Plans {
		config, _ := json.Marshal(p.Config)
		var criteria []FactoryAcceptanceCriterion
		if i < len(rec.Args) {
			criteria = rec.Args[i].AcceptanceCriteria
		}
		plans = append(plans, threadReadyFingerprintPlan{
			Key: p.Key, DocumentID: p.DocumentID, Version: p.Version, SHA256: p.SHA256,
			ProjectID: p.ProjectID, Config: config, Needs: p.Needs, NotAlongside: p.NotAlongside,
			Criteria: criteria, Brief: factoryCloneBrief(p.Brief),
		})
	}
	payload, _ := json.Marshal(struct {
		Title string                       `json:"title"`
		Spec  *specPart                    `json:"spec,omitempty"`
		Plans []threadReadyFingerprintPlan `json:"plans"`
	}{Title: rec.Card.Title, Spec: spec, Plans: plans})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

// threadReadySubmission is one project's plans, with the indices in the card
// they come from.
type threadReadySubmission struct {
	projectID string
	indexes   []int
	sub       factorySubmission
}

// threadReadySubmissions rebuilds one submission per project, in the card's
// order, from the stored versions of the documents. It answers the same bytes
// each time it is called.
func (s *Server) threadReadySubmissions(rec threadRecord, ready threadReadyRecord) ([]threadReadySubmission, error) {
	svc, err := s.threadAvailable()
	if err != nil {
		return nil, err
	}
	specText := ""
	if ready.Card.Spec != nil {
		specDoc, text, derr := svc.store.Document(rec.ID, ready.Card.Spec.ID, ready.Card.Spec.Version)
		if derr != nil {
			return nil, derr
		}
		if specDoc.SHA256 != ready.Card.Spec.SHA256 && ready.Card.Spec.SHA256 != "" {
			return nil, errThreadReadyChanged
		}
		specText = text
	}
	var order []string
	groups := map[string]*threadReadySubmission{}
	// An issue's thread makes its drafts low priority and ties each plan of the
	// issue's repository to the issue, closing it on the last such plan only.
	issue := ready.Issue
	lastIssuePlan := -1
	if issue != nil {
		for at, plan := range ready.Card.Plans {
			if plan.Config.RepoID == issue.RepoID {
				lastIssuePlan = at
			}
		}
	}
	var answerPictures []FactoryPicture
	qrec, err := svc.store.Questions(rec.ID)
	if err != nil {
		return nil, err
	}
	answerPictures = threadAnswerPictures(qrec.Decisions)
	for at, plan := range ready.Card.Plans {
		doc, text, derr := svc.store.Document(rec.ID, plan.DocumentID, plan.Version)
		if derr != nil {
			return nil, derr
		}
		if plan.SHA256 != "" && doc.SHA256 != plan.SHA256 {
			return nil, errThreadReadyChanged
		}
		var criteria []FactoryAcceptanceCriterion
		if at < len(ready.Args) {
			criteria = ready.Args[at].AcceptanceCriteria
		}
		chosen := ready.Crew[plan.Key]
		create := FactoryCreate{
			RequestID:          factorySubmissionPlanRequest(ready.Card.ID+":"+plan.ProjectID, plan.Key),
			Title:              plan.Title,
			Plan:               text,
			Spec:               specText,
			Config:             plan.Config,
			Needs:              append([]string(nil), plan.Needs...),
			NotAlongside:       append([]string(nil), plan.NotAlongside...),
			AcceptanceCriteria: criteria,
			Brief:              factoryCloneBrief(plan.Brief),
			CrewChoice:         threadReadyCrewChoiceOf(chosen),
			BriefAnswered:      threadAnsweredDecisionIDs(plan.Brief),
			Pictures:           factoryClonePictures(answerPictures),
		}
		if issue != nil && plan.Config.RepoID == issue.RepoID {
			create.Priority = contract.FactoryPriorityLow
			ref := factoryCloneIssue(issue)
			ref.Closes = at == lastIssuePlan
			create.Issue = ref
		}
		group := groups[plan.ProjectID]
		if group == nil {
			group = &threadReadySubmission{projectID: plan.ProjectID}
			groups[plan.ProjectID] = group
			order = append(order, plan.ProjectID)
		}
		group.indexes = append(group.indexes, at)
		group.sub.Plans = append(group.sub.Plans, factorySubmissionPlan{
			Key:          plan.Key,
			Create:       create,
			Resolved:     create,
			Needs:        append([]string(nil), plan.Needs...),
			NotAlongside: append([]string(nil), plan.NotAlongside...),
		})
	}
	out := make([]threadReadySubmission, 0, len(order))
	for _, projectID := range order {
		group := groups[projectID]
		group.sub.RequestID = ready.Card.ID + ":" + projectID
		group.sub.Title = ready.Card.Title
		out = append(out, *group)
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// The card's state
// ---------------------------------------------------------------------------

// threadSettingsVersion reads a project's settings version, or "" when the
// factory service is not present or cannot answer.
func (s *Server) threadSettingsVersion(root string) (string, error) {
	reader, ok := s.factory.(interface {
		FactorySettingsVersion(string) (string, error)
	})
	if !ok || reader == nil {
		return "", nil
	}
	return reader.FactorySettingsVersion(root)
}

// threadReadyCardView works out the card's state now from the record and the
// documents as they are.
func (s *Server) threadReadyCardView(rec threadRecord, stored threadReadyRecord) contract.ThreadReady {
	card := stored.Card
	card.Plans = append([]contract.ThreadReadyPlan(nil), stored.Card.Plans...)
	if stored.Card.Spec != nil {
		spec := *stored.Card.Spec
		card.Spec = &spec
	}
	fillCrew := func() {
		open := card.State == contract.ThreadReadyOpen
		for i := range card.Plans {
			card.Plans[i].Crew = s.threadReadyCrewView(card.Plans[i], stored.Crew[card.Plans[i].Key], open)
		}
	}
	if stored.Closed || rec.Closed {
		card.State = contract.ThreadReadyClosed
		fillCrew()
		return card
	}
	svc, err := s.threadAvailable()
	if err != nil || svc.store == nil {
		card.State = stored.Card.State
		fillCrew()
		return card
	}
	if card.Press == "" {
		changed := s.threadReadyChanged(rec, stored)
		card.Changed = changed
		if len(changed) > 0 {
			card.State = contract.ThreadReadyChanged
		} else {
			card.State = contract.ThreadReadyOpen
		}
		fillCrew()
		return card
	}
	// Pressed: done when every plan has an item and, for start, is started or
	// changed on the Work page since; else partial. Changed still names what
	// moved since the card was made, so a refused repeat explains itself.
	card.Changed = s.threadReadyChanged(rec, stored)
	done := true
	for i := range card.Plans {
		plan := &card.Plans[i]
		if plan.ItemID == "" {
			done = false
			continue
		}
		if card.Press != contract.ThreadPressStart {
			continue
		}
		if plan.Started {
			continue
		}
		if plan.Problem == threadReadyEditedDraft {
			continue
		}
		if s.factory != nil {
			if item, ierr := s.factory.Get(plan.ItemID); ierr == nil {
				if item.State != "draft" {
					plan.Started = true
					continue
				}
			}
		}
		done = false
	}
	if done {
		card.State = contract.ThreadReadyDone
	} else {
		card.State = contract.ThreadReadyPartial
	}
	fillCrew()
	return card
}

const threadReadyEditedDraft = "The draft was changed. Approve it on the Work page."

// threadReadyChanged names the documents (and "settings") that moved since the
// card was made.
func (s *Server) threadReadyChanged(rec threadRecord, stored threadReadyRecord) []string {
	svc, err := s.threadAvailable()
	if err != nil || svc.store == nil {
		return nil
	}
	changed := []string{}
	seen := map[string]bool{}
	add := func(name string) {
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		changed = append(changed, name)
	}
	if spec := stored.Card.Spec; spec != nil {
		doc, _, derr := svc.store.Document(rec.ID, spec.ID, 0)
		if derr != nil || doc.Version != spec.Version || doc.SHA256 != spec.SHA256 {
			add(spec.ID)
		}
	}
	for _, plan := range stored.Card.Plans {
		doc, _, derr := svc.store.Document(rec.ID, plan.DocumentID, 0)
		if derr != nil || doc.Version != plan.Version || doc.SHA256 != plan.SHA256 {
			add(plan.DocumentID)
		}
	}
	if s.threadReadySettingsMoved(stored) {
		add("settings")
	}
	return changed
}

// threadReadyRepeatNeedsApproval reports whether a repeat press still has an
// approval to attempt: a start press with a plan not yet started that either
// has no item yet or has one still a draft on the Work page.
func (s *Server) threadReadyRepeatNeedsApproval(stored threadReadyRecord) bool {
	if stored.Card.Press != contract.ThreadPressStart {
		return false
	}
	for _, plan := range stored.Card.Plans {
		if plan.Started || plan.Problem == threadReadyEditedDraft {
			continue
		}
		if plan.ItemID == "" {
			return true
		}
		if s.factory != nil {
			if item, gerr := s.factory.Get(plan.ItemID); gerr == nil && item.State == "draft" {
				return true
			}
		}
	}
	return false
}

// threadResolvedFreezeReader is the part of the factory a card's settings
// digest reads beyond the plans' own configuration: the subagent settings an
// approval would freeze and the verification catalog's digest.
type threadResolvedFreezeReader interface {
	ThreadResolvedFreeze(ctx context.Context, root string, configs []FactoryConfig) ([]factorySubagentFreeze, string, error)
}

// threadReadyDigestSubmissions groups a card's plans by project into the
// submissions a press would approve, without reading any document.
func threadReadyDigestSubmissions(stored threadReadyRecord) []threadReadySubmission {
	var order []string
	groups := map[string]*threadReadySubmission{}
	for _, plan := range stored.Card.Plans {
		group := groups[plan.ProjectID]
		if group == nil {
			group = &threadReadySubmission{projectID: plan.ProjectID}
			groups[plan.ProjectID] = group
			order = append(order, plan.ProjectID)
		}
		create := FactoryCreate{
			Title:        plan.Title,
			Config:       plan.Config,
			Needs:        append([]string(nil), plan.Needs...),
			NotAlongside: append([]string(nil), plan.NotAlongside...),
		}
		group.sub.Plans = append(group.sub.Plans, factorySubmissionPlan{
			Key:          plan.Key,
			Create:       create,
			Resolved:     create,
			Needs:        append([]string(nil), plan.Needs...),
			NotAlongside: append([]string(nil), plan.NotAlongside...),
		})
	}
	out := make([]threadReadySubmission, 0, len(order))
	for _, projectID := range order {
		out = append(out, *groups[projectID])
	}
	return out
}

// threadResolvedDigest is a digest of what approving this project's plans
// would freeze: each plan's configuration after the project's defaults, the
// resolved subagent settings, and the verification catalog. Two settings files
// that resolve alike have one digest.
func (s *Server) threadResolvedDigest(ctx context.Context, projectID string, plans []threadReadySubmission) (string, error) {
	if s.fleet == nil || s.fleet.ws == nil {
		return "", fmt.Errorf("%w: fleet unavailable", ErrFactoryUnavailable)
	}
	root, ok := s.fleet.ws.ProjectRootByID(projectID)
	if !ok {
		return "", fmt.Errorf("%w: project %s is not registered", ErrFactoryUnavailable, projectID)
	}
	reader, ok := s.factory.(threadResolvedFreezeReader)
	if !ok || reader == nil {
		return "", fmt.Errorf("%w: the factory cannot resolve a project's settings", ErrFactoryUnavailable)
	}
	configs := make([]FactoryConfig, 0)
	for _, sub := range plans {
		if sub.projectID != projectID {
			continue
		}
		for _, plan := range sub.sub.Plans {
			configs = append(configs, plan.Resolved.Config)
		}
	}
	freezes, catalog, err := reader.ThreadResolvedFreeze(ctx, root, configs)
	if err != nil {
		return "", err
	}
	type freezePart struct {
		Implementer FactorySubagentSettings `json:"implementer"`
		Reviewer    FactorySubagentSettings `json:"reviewer"`
	}
	frozen := make([]freezePart, 0, len(freezes))
	for _, f := range freezes {
		frozen = append(frozen, freezePart{Implementer: f.implementer, Reviewer: f.reviewer})
	}
	payload, err := json.Marshal(struct {
		Configs      []FactoryConfig `json:"configs"`
		Subagents    []freezePart    `json:"subagents"`
		Verification string          `json:"verification,omitempty"`
	}{Configs: configs, Subagents: frozen, Verification: catalog})
	if err != nil {
		return "", fmt.Errorf("%w: encode resolved settings: %v", ErrFactoryUnavailable, err)
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

// threadReadySettingsMoved reports whether any project's settings moved in a
// way that changes what its plans would be approved with. A record with a
// resolved digest is compared by it; an older record, or one whose digest
// cannot be read, is compared by settings version as it always was.
func (s *Server) threadReadySettingsMoved(stored threadReadyRecord) bool {
	// The digest reaches the control agent (session/status), the same read
	// FactorySettingsVersion bounds with factorySettingsRecheckTimeout: a
	// control session that stopped answering would otherwise hold a thread
	// read, or a press under the thread's lock, until it recovered. One
	// deadline covers every project on the card.
	ctx, cancel := context.WithTimeout(context.Background(), factorySettingsRecheckTimeout)
	defer cancel()
	digestPlans := threadReadyDigestSubmissions(stored)
	for projectID, want := range stored.Settings {
		if recorded := stored.Resolved[projectID]; recorded != "" {
			digest, derr := s.threadResolvedDigest(ctx, projectID, digestPlans)
			if derr != nil || digest != recorded {
				return true
			}
			continue
		}
		root := ""
		if s.fleet != nil && s.fleet.ws != nil {
			if r, ok := s.fleet.ws.ProjectRootByID(projectID); ok {
				root = r
			}
		}
		version, verr := s.threadSettingsVersion(root)
		if verr != nil || version != want {
			return true
		}
	}
	return false
}

// threadReadyView is the stored card with its state worked out now, nil when
// there is none or it is closed. It reads documents and settings versions, and
// starts nothing.
func (s *Server) threadReadyView(rec threadRecord) *contract.ThreadReady {
	svc, err := s.threadAvailable()
	if err != nil || svc.store == nil {
		return nil
	}
	stored, ok, rerr := svc.store.Ready(rec.ID)
	if rerr != nil || !ok || stored.Closed || rec.Closed {
		return nil
	}
	card := s.threadReadyCardView(rec, stored)
	return &card
}

// ---------------------------------------------------------------------------
// thread_ready: the card is made
// ---------------------------------------------------------------------------

// threadBindingFor builds a thread's verified binding for one project.
func (s *Server) threadBindingFor(rec threadRecord, projectID string) (MarshalSessionBinding, bool) {
	instanceID, generation, ok := s.marshalInstance()
	if !ok || strings.TrimSpace(rec.SessionID) == "" {
		return MarshalSessionBinding{}, false
	}
	if s.fleet == nil || s.fleet.ws == nil {
		return MarshalSessionBinding{}, false
	}
	if _, ok := s.fleet.ws.ProjectRootByID(projectID); !ok {
		return MarshalSessionBinding{}, false
	}
	return MarshalSessionBinding{
		InstanceID: instanceID,
		ProjectID:  projectID,
		SessionID:  rec.SessionID,
		Generation: generation,
		ThreadID:   rec.ID,
	}, true
}

type threadReadyCheckedPlan struct {
	args      threadReadyPlanArgs
	doc       contract.ThreadDocument
	text      string
	projectID string
	title     string
	config    FactoryConfig
	key       string
}

// threadReadyMake checks the plans and stores the card, in place of an earlier
// one that was not pressed. When a plan cannot be a card it stores nothing and
// answers a factoryToolFailure whose message says, plan by plan, what to fix.
func (s *Server) threadReadyMake(ctx context.Context, rec threadRecord, title string, plans []threadReadyPlanArgs) (contract.ThreadReady, error) {
	svc, err := s.threadAvailable()
	if err != nil {
		return contract.ThreadReady{}, err
	}
	// The card is read, checked and written under the thread's lock, as the
	// press and close routes are, so a press that lands while the plans are
	// being checked is seen by the state check below and never overwritten.
	release := svc.lockThread(rec.ID)
	defer release()
	answers, err := svc.store.Questions(rec.ID)
	if err != nil {
		return contract.ThreadReady{}, err
	}
	if answers.Open != nil {
		return contract.ThreadReady{}, threadReadyInvalid("Your questions are not answered yet. Wait for the answers, or take the questions back with an empty thread_ask.")
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return contract.ThreadReady{}, threadReadyInvalid("The card needs a title.")
	}
	// A card that was pressed and is not done cannot be replaced. A card that
	// cannot be read is not overwritten either: its crew choices would be lost.
	var keptCrew map[string]threadReadyCrew
	stored, ok, rerr := svc.store.Ready(rec.ID)
	if rerr != nil {
		return contract.ThreadReady{}, rerr
	}
	if ok {
		if !stored.Closed {
			view := s.threadReadyCardView(rec, stored)
			if view.State == contract.ThreadReadyPartial {
				return contract.ThreadReady{}, threadReadyInvalid("The person's last press is not finished. They can finish it, or put the rest away, on the card.")
			}
		}
		if stored.Card.Press == "" {
			keptCrew = stored.Crew
		}
	}

	var problems []string
	if len(plans) == 0 {
		problems = append(problems, "Name at least one plan.")
	}
	if len(plans) > threadReadyMaxPlans {
		problems = append(problems, fmt.Sprintf("A card holds at most %d plans, and %d were named.", threadReadyMaxPlans, len(plans)))
		return contract.ThreadReady{}, threadReadyInvalid("The card was not made: " + strings.Join(problems, " "))
	}

	allowed := map[string]bool{}
	threadProjects := s.threadProjectsFor(rec)
	for _, id := range threadProjects {
		allowed[id] = true
	}

	// The spec every plan carries.
	var specDoc *contract.ThreadDocument
	specText := ""
	if docs, derr := svc.store.Documents(rec.ID); derr == nil {
		for i := range docs {
			if docs[i].Kind == contract.ThreadSpec {
				if _, text, terr := svc.store.Document(rec.ID, docs[i].ID, 0); terr == nil {
					d := docs[i]
					specDoc = &d
					specText = text
				}
				break
			}
		}
	}

	seenDocs := map[string]int{}
	seenKeys := map[string]int{}
	checked := make([]threadReadyCheckedPlan, 0, len(plans))
	for at, a := range plans {
		label := fmt.Sprintf("Plan %d", at+1)
		key := strings.TrimSpace(a.Key)
		if key != "" {
			label = fmt.Sprintf("Plan %q", key)
		}
		doc, text, derr := svc.store.Document(rec.ID, strings.TrimSpace(a.Document), 0)
		if derr != nil {
			problems = append(problems, fmt.Sprintf("%s names a document that is not in this thread.", label))
			continue
		}
		if doc.Kind != contract.ThreadPlan {
			problems = append(problems, fmt.Sprintf("%s is not a plan document.", doc.Title))
			continue
		}
		if first, dup := seenDocs[doc.ID]; dup {
			problems = append(problems, fmt.Sprintf("%s uses %q, which Plan %d already names.", label, doc.Title, first+1))
			continue
		}
		seenDocs[doc.ID] = at
		if doc.ItemID != "" {
			problems = append(problems, fmt.Sprintf("It is already item %s. Change that draft with factory_update_draft.", doc.ItemID))
			continue
		}
		if key == "" {
			problems = append(problems, fmt.Sprintf("%s has no key.", label))
			continue
		}
		if first, dup := seenKeys[key]; dup {
			problems = append(problems, fmt.Sprintf("Key %q is used by more than one plan (Plan %d and %s).", key, first+1, label))
			continue
		}
		seenKeys[key] = at
		projectID := strings.TrimSpace(a.ProjectID)
		if projectID == "" {
			if len(threadProjects) == 1 {
				projectID = threadProjects[0]
			} else {
				problems = append(problems, fmt.Sprintf("%s names no project.", label))
				continue
			}
		}
		if !allowed[projectID] {
			problems = append(problems, fmt.Sprintf("%s names a project this thread does not have.", label))
			continue
		}
		brief, berr := factoryNormalizeBrief(a.Brief)
		if berr != nil {
			problems = append(problems, fmt.Sprintf("%s: %s", label, threadReadyProblemText(berr)))
			continue
		}
		brief = threadBriefWithAnswers(brief, answers.Decisions)
		a.Brief = brief
		checked = append(checked, threadReadyCheckedPlan{args: a, doc: doc, text: text, projectID: projectID, title: doc.Title, key: key})
	}

	// A plan names another plan of the card by its key alone or with the "key:"
	// prefix; write both as the prefix, before the cross-project check and
	// everything after it reads the edges.
	byIndexKey := map[string]int{}
	for at, p := range checked {
		byIndexKey[p.key] = at
	}
	for at := range checked {
		checked[at].args.Needs = threadReadyEdges(checked[at].args.Needs, byIndexKey)
		checked[at].args.NotAlongside = threadReadyEdges(checked[at].args.NotAlongside, byIndexKey)
	}

	// A key: need on a plan of another project is refused.
	for _, p := range checked {
		for _, need := range p.args.Needs {
			target, isKey := factorySubmissionKeyTarget(need)
			if !isKey {
				continue
			}
			other, ok := byIndexKey[target]
			if ok && checked[other].projectID != p.projectID {
				problems = append(problems, fmt.Sprintf("Plan %q needs key %q: A plan can wait only for plans of its own project.", p.key, target))
			}
		}
	}

	if len(problems) > 0 {
		return contract.ThreadReady{}, threadReadyInvalid("The card was not made:\n- " + strings.Join(problems, "\n- "))
	}

	// Keys and edges, with the shape check, per project.
	groupOrder := []string{}
	grouped := map[string][]int{}
	for at, p := range checked {
		if grouped[p.projectID] == nil {
			groupOrder = append(groupOrder, p.projectID)
		}
		grouped[p.projectID] = append(grouped[p.projectID], at)
	}
	for _, projectID := range groupOrder {
		indexes := grouped[projectID]
		sub := factorySubmission{Title: title}
		for _, at := range indexes {
			p := checked[at]
			sub.Plans = append(sub.Plans, factorySubmissionPlan{
				Key: p.key,
				Create: FactoryCreate{
					Title: p.title, Plan: p.text, Spec: specText, Config: p.config,
					Needs: append([]string(nil), p.args.Needs...), NotAlongside: append([]string(nil), p.args.NotAlongside...),
				},
				Needs:        append([]string(nil), p.args.Needs...),
				NotAlongside: append([]string(nil), p.args.NotAlongside...),
			})
		}
		if serr := factoryCheckSubmissionShape(sub); serr != nil {
			problems = append(problems, strings.TrimPrefix(serr.Error(), ErrFactoryConflict.Error()+": "))
		}
	}
	if len(problems) > 0 {
		return contract.ThreadReady{}, threadReadyInvalid("The card was not made:\n- " + strings.Join(problems, "\n- "))
	}

	// createDraft must be allowed in each project.
	for _, projectID := range groupOrder {
		binding, ok := s.threadBindingFor(rec, projectID)
		if !ok || s.factoryAuth == nil {
			problems = append(problems, "Marshal may not create drafts in one of this card's projects.")
			continue
		}
		if aerr := s.factoryAuth.AuthorizeMarshalCapability(binding, "", factoryCapabilityCreateDraft); aerr != nil {
			problems = append(problems, "Marshal may not create drafts in this card's project.")
		}
	}
	if len(problems) > 0 {
		return contract.ThreadReady{}, threadReadyInvalid("The card was not made:\n- " + strings.Join(problems, "\n- "))
	}

	// Resolve each plan: proposal, edges, the project's defaults and every
	// missing setting, and only then prepare and settle the CI choice.
	resolved := make([]FactoryCreate, len(checked))
	asksPerson := false
	// The project's repositories are read once per project, and only for a plan
	// that states none: an intake lookup can fall through to the origin remote.
	projectRepos := map[string][]string{}
	for at := range checked {
		p := &checked[at]
		// The plan's configuration is decoded strictly, filled with the repository
		// that has one answer, and stored back into the arguments the card keeps
		// so the press sends the same settings the check read.
		config, derr := decodeFactoryToolConfig(p.args.Config)
		if derr != nil {
			problems = append(problems, fmt.Sprintf("Plan %q: %s", p.key, threadReadyProblemText(derr)))
			continue
		}
		if strings.TrimSpace(config.RepoID) == "" {
			repos, cached := projectRepos[p.projectID]
			if !cached {
				repos = s.threadReadyProjectRepos(ctx, p.projectID)
				projectRepos[p.projectID] = repos
			}
			config = s.threadReadyFillRepo(config, repos)
		}
		raw, merr := threadReadyRawConfig(config)
		if merr != nil {
			problems = append(problems, fmt.Sprintf("Plan %q: %s", p.key, threadReadyProblemText(merr)))
			continue
		}
		p.args.Config = raw
		req, perr := s.factoryToolProposal(p.projectID, rec.ID+":"+p.key, p.title, p.text, specText, "",
			nil, nil, p.args.Config, p.args.Needs, p.args.NotAlongside, p.args.AcceptanceCriteria, nil)
		if perr != nil {
			problems = append(problems, fmt.Sprintf("Plan %q: %s", p.key, threadReadyProblemText(perr)))
			continue
		}
		// An edge that names neither a plan on this card nor an item of this
		// project is named here with the plan that wrote it, before the journal's
		// own check answers an unknown item id for both.
		edgeProblems := append(
			s.threadReadyEdgeProblems("needs", p.args.Needs, byIndexKey, p.projectID),
			s.threadReadyEdgeProblems("not-alongside", p.args.NotAlongside, byIndexKey, p.projectID)...,
		)
		for _, sentence := range edgeProblems {
			problems = append(problems, fmt.Sprintf("Plan %q %s.", p.key, sentence))
		}
		// Lay the project's defaults under the filled configuration and list
		// every setting the plan still lacks, before PrepareDraft runs.
		resolvedConfig, missing, rerr := s.threadReadyPlanConfig(req)
		if rerr != nil {
			problems = append(problems, fmt.Sprintf("Plan %q: %s", p.key, threadReadyProblemText(rerr)))
			continue
		}
		// Fill what still has one answer only after the project's defaults are
		// under the plan: a workspace the project states at either precedence
		// level is a workspace, and native beside it would conflict. The branch
		// comes from its repository's default only when neither the plan nor the
		// project states one, and native only when neither native nor a workspace
		// is resolved.
		filled := false
		if strings.TrimSpace(resolvedConfig.TargetBranch) == "" {
			if before := req.Config.TargetBranch; before == "" {
				req.Config = s.threadReadyFillBranch(req.Config)
				if req.Config.TargetBranch != before {
					filled = true
				}
			}
		}
		if !resolvedConfig.Native && strings.TrimSpace(resolvedConfig.Workspace) == "" {
			req.Config.Native = true
			filled = true
		}
		if filled {
			raw, merr = threadReadyRawConfig(req.Config)
			if merr != nil {
				problems = append(problems, fmt.Sprintf("Plan %q: %s", p.key, threadReadyProblemText(merr)))
				continue
			}
			p.args.Config = raw
			_, missing, rerr = s.threadReadyPlanConfig(req)
			if rerr != nil {
				problems = append(problems, fmt.Sprintf("Plan %q: %s", p.key, threadReadyProblemText(rerr)))
				continue
			}
		}
		if len(missing) > 0 {
			phrases := make([]string, 0, len(missing))
			for _, m := range missing {
				phrases = append(phrases, m.phrase)
				switch m.field {
				case "implementerRouting", "reviewerRouting", "expectedChecks":
					asksPerson = true
				}
			}
			problems = append(problems, fmt.Sprintf("Plan %q still needs: %s.", p.key, strings.Join(phrases, ", ")))
			continue
		}
		if len(edgeProblems) > 0 {
			continue
		}
		if eerr := s.factoryToolCheckEdges(FactoryItem{RepoID: req.Config.RepoID},
			factorySubmissionItemEdges(p.args.Needs), factorySubmissionItemEdges(p.args.NotAlongside)); eerr != nil {
			problems = append(problems, fmt.Sprintf("Plan %q: %s", p.key, threadReadyProblemText(eerr)))
			continue
		}
		if s.factory == nil {
			problems = append(problems, fmt.Sprintf("Plan %q: the factory is unavailable.", p.key))
			continue
		}
		prepared, derr := s.factory.PrepareDraft(req)
		if derr != nil {
			problems = append(problems, fmt.Sprintf("Plan %q: %s", p.key, threadReadyProblemText(derr)))
			continue
		}
		if !factoryChecksSettled(prepared.Config) {
			problems = append(problems, fmt.Sprintf("Plan %q: %s", p.key, factoryChecksRefusalText))
			continue
		}
		if err := factoryUnreportableRefusalFor(prepared.Config.ExpectedChecks, s.factoryServerForgeKinds(prepared.Config.RepoID)); err != nil {
			problems = append(problems, fmt.Sprintf("Plan %q: %s", p.key, threadReadyProblemText(err)))
			continue
		}
		if chosen, held := keptCrew[p.key]; held {
			api, ok := s.factory.(*factoryAPI)
			if !ok || api == nil {
				problems = append(problems, fmt.Sprintf("Plan %q: the factory is unavailable.", p.key))
				continue
			}
			crewConf, cerr := api.factoryCrewConfig(ctx, prepared.Config, &chosen.Crew, chosen.By)
			if cerr != nil {
				problems = append(problems, fmt.Sprintf("Plan %q: the person chose who works on it, and that cannot run now: %s Ask them.", p.key, threadReadyProblemText(cerr)))
				continue
			}
			prepared.Config = *crewConf
		}
		resolved[at] = prepared
		checked[at].config = prepared.Config
	}
	if len(problems) > 0 {
		if asksPerson {
			problems = append(problems, "Ask the person which to use. They can also set them for the project on the project page's Defaults tab.")
		}
		return contract.ThreadReady{}, threadReadyInvalid("The card was not made:\n- " + strings.Join(problems, "\n- "))
	}

	// Plan checks: one per plan, against an unstored draft, 15s each.
	missingByPlan := make([][]contract.FactoryPlanCheckName, len(checked))
	uncheckedByPlan := make([]bool, len(checked))
	textByKey := map[string]string{}
	needsByKey := map[string][]string{}
	for _, p := range checked {
		textByKey[p.key] = p.text
		needsByKey[p.key] = p.args.Needs
	}
	for at, p := range checked {
		checker, ok := s.factory.(interface {
			PlanCheck(context.Context, FactoryItem) (contract.FactoryPlanCheck, error)
		})
		if !ok || checker == nil {
			uncheckedByPlan[at] = true
			continue
		}
		item := FactoryItem{Draft: resolved[at]}
		checkCtx, cancel := context.WithTimeout(ctx, threadReadyCheckWindow)
		check, cerr := checker.PlanCheck(checkCtx, item)
		cancel()
		if cerr != nil {
			uncheckedByPlan[at] = true
			continue
		}
		// Drop a missing name that a plan this one waits for, directly or
		// through others, mentions in its text.
		neededText := threadReadyNeededTexts(p.key, needsByKey, textByKey)
		for _, missing := range check.Missing {
			covered := false
			for _, text := range neededText {
				if strings.Contains(text, missing.Name) {
					covered = true
					break
				}
			}
			if !covered {
				missingByPlan[at] = append(missingByPlan[at], missing)
			}
		}
	}

	// The settings version of each project at the card's making.
	settings := map[string]string{}
	for _, projectID := range groupOrder {
		root := ""
		if s.fleet != nil && s.fleet.ws != nil {
			root, _ = s.fleet.ws.ProjectRootByID(projectID)
		}
		version, verr := s.threadSettingsVersion(root)
		if verr != nil {
			return contract.ThreadReady{}, threadReadyInvalid(fmt.Sprintf("The card was not made:\n- The project's settings version could not be read: %s", verr.Error()))
		}
		settings[projectID] = version
	}

	id, iderr := coordinatorRandomID()
	if iderr != nil {
		return contract.ThreadReady{}, iderr
	}
	card := contract.ThreadReady{
		ID:        id,
		State:     contract.ThreadReadyOpen,
		Title:     title,
		Spec:      specDoc,
		Plans:     make([]contract.ThreadReadyPlan, 0, len(checked)),
		CreatedAt: svc.now().UTC(),
	}
	for at, p := range checked {
		card.Plans = append(card.Plans, contract.ThreadReadyPlan{
			Key:          p.key,
			DocumentID:   p.doc.ID,
			Version:      p.doc.Version,
			SHA256:       p.doc.SHA256,
			Title:        p.title,
			ProjectID:    p.projectID,
			Config:       p.config,
			Needs:        append([]string(nil), p.args.Needs...),
			NotAlongside: append([]string(nil), p.args.NotAlongside...),
			Brief:        factoryCloneBrief(p.args.Brief),
			Missing:      missingByPlan[at],
			Unchecked:    uncheckedByPlan[at],
		})
	}
	storedArgs := make([]threadReadyPlanArgs, len(checked))
	for at, p := range checked {
		storedArgs[at] = p.args
	}
	record := threadReadyRecord{Version: 1, Card: card, Args: storedArgs, Settings: settings, Issue: factoryCloneIssue(rec.Issue)}
	if len(keptCrew) > 0 {
		crew := map[string]threadReadyCrew{}
		for _, p := range checked {
			if chosen, ok := keptCrew[p.key]; ok {
				crew[p.key] = chosen
			}
		}
		if len(crew) > 0 {
			record.Crew = crew
		}
	}
	digestPlans := threadReadyDigestSubmissions(record)
	digests := map[string]string{}
	for _, projectID := range groupOrder {
		digest, derr := s.threadResolvedDigest(ctx, projectID, digestPlans)
		if derr != nil {
			return contract.ThreadReady{}, threadReadyInvalid(fmt.Sprintf("The card was not made:\n- The project's settings could not be read: %s", derr.Error()))
		}
		digests[projectID] = digest
	}
	record.Resolved = digests
	record.Card.Fingerprint = threadReadyFingerprint(record)
	if perr := svc.store.PutReady(rec.ID, record); perr != nil {
		return contract.ThreadReady{}, perr
	}
	s.threadUpdated()
	return record.Card, nil
}

// threadReadyEdges answers a plan's edges with each bare name that is the key of a plan
// on the card written as a "key:" edge. An edge that already has the prefix, and a name
// that is no key of the card, are returned as they are. keys holds the card's keys.
func threadReadyEdges(edges []string, keys map[string]int) []string {
	if len(edges) == 0 {
		return nil
	}
	out := make([]string, len(edges))
	for i, edge := range edges {
		if _, isKey := factorySubmissionKeyTarget(edge); isKey {
			out[i] = edge
			continue
		}
		name := strings.TrimSpace(edge)
		if _, ok := keys[name]; ok {
			out[i] = factorySubmissionKeyPrefix + name
			continue
		}
		out[i] = edge
	}
	return out
}

// threadReadyEdgeProblems answers one sentence for each edge that is neither a key of
// the card nor an item of the plan's own project: `needs "x", which is not a plan on this
// card or a work item of this project`. An item of another project gets the same words, so
// the answer does not say whether it exists.
func (s *Server) threadReadyEdgeProblems(kind string, edges []string, keys map[string]int, projectID string) []string {
	if len(edges) == 0 {
		return nil
	}
	root := ""
	if s != nil && s.fleet != nil && s.fleet.ws != nil {
		root, _ = s.fleet.ws.ProjectRootByID(projectID)
	}
	// Read the journal on the first edge that is not a key of the card, so a
	// plan whose edges are all valid keys reads nothing; one read answers every
	// later edge of this call.
	var itemProjects map[string]string
	var out []string
	for _, edge := range edges {
		name := strings.TrimSpace(edge)
		if target, isKey := factorySubmissionKeyTarget(name); isKey {
			if _, ok := keys[target]; ok {
				continue
			}
		}
		if itemProjects == nil {
			itemProjects = s.threadReadyItemProjects()
		}
		if itemRoot, ok := itemProjects[name]; ok && itemRoot == root {
			continue
		}
		out = append(out, fmt.Sprintf("%s %q, which is not a plan on this card or a work item of this project", kind, name))
	}
	return out
}

// threadReadyItemProjects answers every item the journal holds, live or
// archived, by its id and project root: one copy of the journal per call that
// needs to look an edge up.
func (s *Server) threadReadyItemProjects() map[string]string {
	out := map[string]string{}
	if s == nil || s.factory == nil {
		return out
	}
	var items []FactoryItem
	if reader, ok := s.factory.(factoryListAllReader); ok {
		items = reader.ListAll()
	} else {
		items = s.factory.List()
	}
	for _, item := range items {
		if item.ID != "" {
			out[item.ID] = item.ProjectRoot
		}
	}
	return out
}

// threadReadyConfigResolver is the part of the factory a card asks for a plan's
// configuration after the project's defaults are laid under it and the settings
// it still lacks.
type threadReadyConfigResolver interface {
	ThreadResolvePlanConfig(FactoryCreate) (FactoryConfig, []factoryMissingSetting, error)
}

func (s *Server) threadReadyPlanConfig(req FactoryCreate) (FactoryConfig, []factoryMissingSetting, error) {
	if resolver, ok := s.factory.(threadReadyConfigResolver); ok && resolver != nil {
		return resolver.ThreadResolvePlanConfig(req)
	}
	return req.Config, nil, nil
}

// threadReadyFillRepo fills the repository when repoIDs holds exactly one and c
// states none. It runs before resolution, because the project's defaults are
// chosen by the project and the repository only bounds what the plan sends.
func (s *Server) threadReadyFillRepo(c FactoryConfig, repoIDs []string) FactoryConfig {
	if strings.TrimSpace(c.RepoID) == "" && len(repoIDs) == 1 {
		c.RepoID = repoIDs[0]
	}
	return c
}

// threadReadyRepoBranch answers the default branch of a registered repository, or
// "" when it is unknown or has none.
func (s *Server) threadReadyRepoBranch(repoID string) string {
	if strings.TrimSpace(repoID) == "" || s == nil || s.fleet == nil || s.fleet.ws == nil {
		return ""
	}
	if repo, ok := s.fleet.ws.Repo(strings.TrimSpace(repoID)); ok {
		return strings.TrimSpace(repo.Branch)
	}
	return ""
}

// threadReadyFillBranch fills an unstated target branch from its repository's default.
func (s *Server) threadReadyFillBranch(c FactoryConfig) FactoryConfig {
	if strings.TrimSpace(c.TargetBranch) == "" {
		c.TargetBranch = s.threadReadyRepoBranch(c.RepoID)
	}
	return c
}

// threadReadyProjectRepos answers the registered repositories that belong to a
// plan's project: the one the project's intake names, or else every registered
// repository whose URL names the project's own origin remote, as factory_defaults
// and factory_projects read it. A project that names neither answers none; the
// only repository on the host is never taken for the project's.
func (s *Server) threadReadyProjectRepos(ctx context.Context, projectID string) []string {
	if s == nil || s.fleet == nil || s.fleet.ws == nil {
		return nil
	}
	root, ok := s.fleet.ws.ProjectRootByID(projectID)
	if !ok || root == "" {
		return nil
	}
	if intake := strings.TrimSpace(s.fleet.ws.ProjectSettingsFor(root).Intake.RepoID); intake != "" {
		if _, ok := s.fleet.ws.Repo(intake); ok {
			return []string{intake}
		}
		return nil
	}
	identity := s.factoryProjectIdentityOf(ctx, root)
	if identity.Repository == "" {
		return nil
	}
	var out []string
	for _, repo := range s.fleet.ws.Repos() {
		if name, ok := factoryRemoteName(repo.URL); ok && strings.EqualFold(name, identity.Repository) {
			out = append(out, repo.ID)
		}
	}
	return out
}

// threadReadyRawConfig encodes a filled configuration back as tool arguments,
// without projectRoot: a caller's projectRoot is refused by
// decodeFactoryToolConfig, and the bridge resolves it from the project.
func threadReadyRawConfig(c FactoryConfig) (json.RawMessage, error) {
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, err
	}
	delete(fields, "projectRoot")
	return json.Marshal(fields)
}

// threadReadyNeededTexts returns the texts of the plans key waits for, directly
// or through others.
func threadReadyNeededTexts(key string, needsByKey map[string][]string, textByKey map[string]string) []string {
	var out []string
	seen := map[string]bool{}
	var walk func(k string)
	walk = func(k string) {
		for _, need := range needsByKey[k] {
			target, isKey := factorySubmissionKeyTarget(need)
			if !isKey || seen[target] {
				continue
			}
			seen[target] = true
			if text, ok := textByKey[target]; ok {
				out = append(out, text)
			}
			walk(target)
		}
	}
	walk(key)
	return out
}

// ---------------------------------------------------------------------------
// The press
// ---------------------------------------------------------------------------

type threadReadyPressable interface {
	SubmitAuthorized(factorySubmission, factoryPrincipal) ([]FactoryItem, error)
}

// threadReadyPress does what the person chose, or the rest of it. The caller
// holds the thread's lock.
func (s *Server) threadReadyPress(ctx context.Context, rec threadRecord, card string, req contract.ThreadPressRequest, by *contract.Actor) (contract.ThreadReady, error) {
	svc, err := s.threadAvailable()
	if err != nil {
		return contract.ThreadReady{}, err
	}
	stored, ok, rerr := svc.store.Ready(rec.ID)
	if rerr != nil {
		return contract.ThreadReady{}, rerr
	}
	if !ok || stored.Card.ID != card {
		return contract.ThreadReady{}, errThreadReadyUnknown
	}
	if stored.Closed || rec.Closed {
		return contract.ThreadReady{}, errThreadClosed
	}
	if req.Press != contract.ThreadPressStart && req.Press != contract.ThreadPressDrafts {
		return contract.ThreadReady{}, threadReadyInvalid("press must be start or drafts")
	}
	if stored.Card.Press == "" {
		if req.Fingerprint != stored.Card.Fingerprint || threadReadyFingerprint(stored) != stored.Card.Fingerprint {
			return contract.ThreadReady{}, errThreadReadyChanged
		}
		if changed := s.threadReadyChanged(rec, stored); len(changed) > 0 {
			return contract.ThreadReady{}, errThreadReadyChanged
		}
		now := svc.now().UTC()
		stored.Card.Press = req.Press
		actor := contract.Actor{}
		if by != nil {
			actor = *by
		}
		stored.Card.PressedBy = &actor
		stored.Card.PressedAt = &now
		if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
			return contract.ThreadReady{}, perr
		}
		s.threadUpdated()
	} else {
		if stored.Card.Press != req.Press || req.Fingerprint != stored.Card.Fingerprint {
			return contract.ThreadReady{}, errThreadReadyPressed
		}
		// Settings moved since the card was made: approving at the stored
		// version would be refused for good, so the repeat says the card is
		// changed instead and leaves everything as it is. A drafts press and a
		// finished card attempt no approval, so they repeat as they are.
		if s.threadReadyRepeatNeedsApproval(stored) && s.threadReadySettingsMoved(stored) {
			return contract.ThreadReady{}, errThreadReadyChanged
		}
	}

	// From here the card's versions are fixed.
	subs, serr := s.threadReadySubmissions(rec, stored)
	if serr != nil {
		return contract.ThreadReady{}, serr
	}
	submitter, ok := s.factory.(threadReadyPressable)
	if !ok || s.factory == nil {
		return contract.ThreadReady{}, ErrFactoryUnavailable
	}
	// Clear the problems of an earlier attempt, then try what is left.
	for i := range stored.Card.Plans {
		stored.Card.Plans[i].Problem = ""
	}
	if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
		return contract.ThreadReady{}, perr
	}
	actor := contract.Actor{}
	if by != nil {
		actor = *by
	}
	projectIndex := map[string][]int{}
	for _, sub := range subs {
		projectIndex[sub.projectID] = sub.indexes
	}
	for _, sub := range subs {
		principal := factoryPrincipal{
			ClientID:  "thread:" + rec.ID,
			ProjectID: sub.projectID,
			Action:    factoryCapabilityCreateDraft,
			ThreadID:  rec.ID,
			Actor:     actor,
		}
		items, ierr := submitter.SubmitAuthorized(sub.sub, principal)
		if ierr != nil {
			problem := threadReadyProblemText(ierr)
			for _, at := range sub.indexes {
				stored.Card.Plans[at].Problem = problem
			}
			// Every plan after this project's too: they were not reached.
			for at := range stored.Card.Plans {
				if stored.Card.Plans[at].ItemID == "" && stored.Card.Plans[at].Problem == "" {
					stored.Card.Plans[at].Problem = problem
				}
			}
			if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
				return contract.ThreadReady{}, perr
			}
			s.threadUpdated()
			break
		}
		for i, at := range sub.indexes {
			if i >= len(items) {
				break
			}
			itemID := items[i].ID
			stored.Card.Plans[at].ItemID = itemID
			if derr := svc.store.SetDocumentItem(rec.ID, stored.Card.Plans[at].DocumentID, itemID); derr != nil {
				slog.Default().Warn("webbridge: thread document item could not be recorded", "thread", rec.ID, "document", stored.Card.Plans[at].DocumentID, "item", itemID, "err", derr)
			}
			if _, uerr := svc.store.Update(rec.ID, func(r *threadRecord) bool {
				for _, held := range r.ItemIDs {
					if held == itemID {
						return false
					}
				}
				r.ItemIDs = append(r.ItemIDs, itemID)
				return true
			}); uerr != nil {
				slog.Default().Warn("webbridge: thread item could not be recorded", "thread", rec.ID, "item", itemID, "err", uerr)
			}
		}
		if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
			return contract.ThreadReady{}, perr
		}
		s.threadUpdated()
	}

	if stored.Card.Press == contract.ThreadPressStart {
		// Approve each plan in card order, and the plans that wait for one that
		// was not started.
		blockedBy := map[string]string{} // key -> title of the plan it waits for
		for at := range stored.Card.Plans {
			p := &stored.Card.Plans[at]
			// A plan waiting for one that did not start is not tried.
			waiting := false
			for _, need := range p.Needs {
				if target, isKey := factorySubmissionKeyTarget(need); isKey {
					if title, blocked := blockedBy[target]; blocked {
						p.Problem = fmt.Sprintf("Waits for %s, which was not started.", title)
						blockedBy[p.Key] = p.Title
						waiting = true
						break
					}
				}
			}
			if waiting {
				if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
					return contract.ThreadReady{}, perr
				}
				continue
			}
			if p.ItemID == "" {
				if p.Key != "" && p.Problem != "" {
					blockedBy[p.Key] = p.Title
				}
				continue
			}
			if p.Started {
				continue
			}
			item, gerr := s.factory.Get(p.ItemID)
			if gerr != nil {
				p.Problem = threadReadyProblemText(gerr)
				blockedBy[p.Key] = p.Title
				if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
					return contract.ThreadReady{}, perr
				}
				continue
			}
			if item.State != "draft" {
				p.Started = true
				if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
					return contract.ThreadReady{}, perr
				}
				continue
			}
			planText, specText, terr := s.threadReadyPlanTexts(rec, stored, at)
			if terr != nil {
				p.Problem = threadReadyProblemText(terr)
				blockedBy[p.Key] = p.Title
				if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
					return contract.ThreadReady{}, perr
				}
				continue
			}
			if item.Draft.Plan != planText || item.Draft.Spec != specText {
				p.Problem = threadReadyEditedDraft
				blockedBy[p.Key] = p.Title
				if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
					return contract.ThreadReady{}, perr
				}
				continue
			}
			root := ""
			if s.fleet != nil && s.fleet.ws != nil {
				root, _ = s.fleet.ws.ProjectRootByID(p.ProjectID)
			}
			version, verr := s.threadSettingsVersion(root)
			if verr != nil {
				p.Problem = threadReadyProblemText(verr)
				blockedBy[p.Key] = p.Title
				if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
					return contract.ThreadReady{}, perr
				}
				continue
			}
			cmd := FactoryCommand{
				RequestID:       stored.Card.ID + ":" + p.Key + ":approve",
				Kind:            "approve",
				ExpectedVersion: item.Version,
				SettingsVersion: version,
			}
			if _, cerr := s.factory.Command(ctx, item.ID, cmd); cerr != nil {
				p.Problem = threadReadyProblemText(cerr)
				blockedBy[p.Key] = p.Title
				if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
					return contract.ThreadReady{}, perr
				}
				continue
			}
			p.Started = true
			if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
				return contract.ThreadReady{}, perr
			}
		}
	}
	if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
		return contract.ThreadReady{}, perr
	}
	s.threadUpdated()
	return s.threadReadyCardView(rec, stored), nil
}

// threadReadyPlanTexts reads the card's versions of one plan and the spec.
func (s *Server) threadReadyPlanTexts(rec threadRecord, stored threadReadyRecord, at int) (string, string, error) {
	svc, err := s.threadAvailable()
	if err != nil {
		return "", "", err
	}
	plan := stored.Card.Plans[at]
	_, planText, derr := svc.store.Document(rec.ID, plan.DocumentID, plan.Version)
	if derr != nil {
		return "", "", derr
	}
	specText := ""
	if stored.Card.Spec != nil {
		_, specText, derr = svc.store.Document(rec.ID, stored.Card.Spec.ID, stored.Card.Spec.Version)
		if derr != nil {
			return "", "", derr
		}
	}
	return planText, specText, nil
}

// threadReadyClose puts a card away: one that was not pressed ("keep talking"), or one whose
// press left something undone. What a press already submitted or started is kept as it is. A
// card whose press is finished answers errThreadReadyPressed.
func (s *Server) threadReadyClose(rec threadRecord, card string) error {
	svc, err := s.threadAvailable()
	if err != nil {
		return err
	}
	stored, ok, rerr := svc.store.Ready(rec.ID)
	if rerr != nil {
		return rerr
	}
	if !ok || stored.Card.ID != card {
		return errThreadReadyUnknown
	}
	if stored.Closed {
		return nil
	}
	if stored.Card.Press != "" {
		// The route holds the thread's lock, so a press cannot be running.
		if view := s.threadReadyCardView(rec, stored); view.State != contract.ThreadReadyPartial {
			return errThreadReadyPressed
		}
	}
	stored.Closed = true
	if perr := svc.store.PutReady(rec.ID, stored); perr != nil {
		return perr
	}
	s.threadUpdated()
	return nil
}

// ---------------------------------------------------------------------------
// Routes
// ---------------------------------------------------------------------------

// threadReadyRefusesAgent refuses a request that carries an MCP client's or a
// thread's credential: a person presses the card, never an agent.
func (s *Server) threadReadyRefusesAgent(w http.ResponseWriter, r *http.Request) bool {
	if _, ok := s.authenticateMCPPrincipal(r); ok {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "not_allowed"})
		return true
	}
	return false
}

// threadReadyPressRoute is POST /api/threads/{id}/ready/{card}/press.
func (s *Server) threadReadyPressRoute(w http.ResponseWriter, r *http.Request) {
	if s.threadReadyRefusesAgent(w, r) {
		return
	}
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	var body contract.ThreadPressRequest
	if !decodeJSON(w, r, &body) {
		return
	}
	noteRequestDetail(r, string(body.Press), "")
	id := r.PathValue("id")
	release := svc.lockThread(id)
	defer release()
	rec, err := svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	by := requestActor(r.Context())
	if _, err := s.threadReadyPress(r.Context(), rec, r.PathValue("card"), body, by); err != nil {
		if errors.Is(err, errThreadReadyChanged) {
			// 409 changed carries the thread as it is now, so the client shows
			// the card's Changed names without a second request.
			fresh, gerr := svc.store.Get(id)
			if gerr != nil {
				writeThreadError(w, gerr)
				return
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":  "changed",
				"thread": s.threadView(fresh),
			})
			return
		}
		writeThreadError(w, err)
		return
	}
	rec, err = svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.threadView(rec))
}

// threadReadyCloseRoute is POST /api/threads/{id}/ready/{card}/close.
func (s *Server) threadReadyCloseRoute(w http.ResponseWriter, r *http.Request) {
	if s.threadReadyRefusesAgent(w, r) {
		return
	}
	svc, err := s.threadAvailable()
	if err != nil {
		writeThreadError(w, err)
		return
	}
	id := r.PathValue("id")
	release := svc.lockThread(id)
	defer release()
	rec, err := svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	if err := s.threadReadyClose(rec, r.PathValue("card")); err != nil {
		writeThreadError(w, err)
		return
	}
	rec, err = svc.store.Get(id)
	if err != nil {
		writeThreadError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, s.threadView(rec))
}

// threadReadyToolDefinitions is the thread_ready tool's definition.
func threadReadyToolDefinitions() []map[string]any {
	return []map[string]any{{
		"name":        threadToolReady,
		"description": "Show the person your finished plans as one card, in build order. They choose to start them, to keep them as drafts, or to go on talking. Call it once the person agrees with the documents. Call it again after you change one.",
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title": map[string]any{"type": "string", "description": "The card's title"},
				"plans": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"document":     map[string]any{"type": "string", "description": "A plan document's id"},
							"key":          map[string]any{"type": "string", "description": "A short name for this plan: a-z, 0-9 and -"},
							"projectId":    map[string]any{"type": "string", "description": "The project; may be left out with one project"},
							"config":       map[string]any{"type": "object", "description": "As factory_create_draft takes it"},
							"brief":        factoryBriefToolSchema(),
							"needs":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Keys of plans on this card, listed earlier, or work item ids, that must finish first"},
							"notAlongside": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Keys of plans on this card, or work item ids, that must not run at the same time"},
							"acceptanceCriteria": map[string]any{
								"type":  "array",
								"items": map[string]any{"type": "object"},
							},
						},
						"required":             []string{"document", "key"},
						"additionalProperties": false,
					},
				},
			},
			"required":             []string{"title", "plans"},
			"additionalProperties": false,
		},
	}}
}
