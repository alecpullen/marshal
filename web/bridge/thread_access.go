package bridge

// thread_access.go limits a Marshal thread on the daemon. Whatever tools an
// agent claims to have, /mcp allows a thread only the names in threadTools, and
// only within its projects and its own drafts (T16, T17).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"marshal/web/bridge/contract"
)

const (
	threadToolDocuments      = "thread_documents"
	threadToolReadDocument   = "thread_read_document"
	threadToolSaveDocument   = "thread_save_document"
	threadToolRemoveDocument = "thread_remove_document"
)

// threadTools is every tool a thread may call on /mcp. A name not here is refused before
// it reaches the tool, whatever the thread's capabilities are.
var threadTools = map[string]bool{
	factoryToolProjects:      true,
	factoryToolDefaults:      true,
	factoryToolList:          true,
	factoryToolGet:           true,
	factoryToolStatus:        true,
	factoryToolHealth:        true,
	factoryToolActivity:      true,
	factoryToolTranscript:    true,
	factoryToolTimeline:      true,
	factoryToolQueue:         true,
	factoryToolCreateDraft:   true,
	factoryToolUpdateDraft:   true,
	threadToolDocuments:      true,
	threadToolReadDocument:   true,
	threadToolSaveDocument:   true,
	threadToolRemoveDocument: true,
	threadToolReady:          true,
	threadToolAnswer:         true,
	threadToolRevise:         true,
	threadToolPulls:          true,
	threadToolAsk:            true,
	threadToolSkipIssue:      true,
}

var (
	errThreadToolNotAllowed = errors.New("bridge: tool not available to a thread")
	errThreadItemNotFound   = errors.New("bridge: unknown thread item")
)

// threadForRoot finds the thread whose daemon-managed working directory is
// root.
func (s *Server) threadForRoot(root string) (threadRecord, bool) {
	if s == nil || strings.TrimSpace(root) == "" {
		return threadRecord{}, false
	}
	svc, err := s.threadAvailable()
	if err != nil || svc.store == nil {
		return threadRecord{}, false
	}
	return svc.store.ByWorkDir(root)
}

// threadRecordByID loads one thread's record.
func (s *Server) threadRecordByID(threadID string) (threadRecord, error) {
	svc, err := s.threadAvailable()
	if err != nil {
		return threadRecord{}, err
	}
	return svc.store.Get(threadID)
}

// threadProjectsFor names the projects a thread reaches, as first project
// onward: its own list when it named projects, otherwise every project this
// daemon registered now.
func (s *Server) threadProjectsFor(rec threadRecord) []string {
	if s == nil || s.fleet == nil || s.fleet.ws == nil {
		return nil
	}
	if len(rec.ProjectIDs) > 0 {
		out := make([]string, 0, len(rec.ProjectIDs))
		for _, id := range rec.ProjectIDs {
			if _, ok := s.fleet.ws.ProjectRootByID(id); ok {
				out = append(out, id)
			}
		}
		return out
	}
	var out []string
	for _, root := range s.fleet.ws.Projects() {
		if id, ok := s.fleet.ws.ProjectID(root); ok {
			out = append(out, id)
		}
	}
	return out
}

// marshalThreadFactoryAccess is a thread's base access: read, create a draft, edit a draft.
func marshalThreadFactoryAccess() MarshalFactoryAccess {
	none := factoryAuthorityNone
	return MarshalFactoryAccess{
		Read:              boolPtr(true),
		CreateDraft:       boolPtr(true),
		EditDraft:         boolPtr(true),
		AnswerQuestion:    boolPtr(false),
		ApproveAndQueue:   boolPtr(false),
		ApprovalAuthority: &none,
		Operate:           boolPtr(false),
		OperateAuthority:  &none,
		Merge:             boolPtr(false),
		MergeAuthority:    &none,
	}
}

// limitThreadAccess turns off everything a thread may never do, after a project's or a
// session's own settings were applied, so no setting can widen a thread.
func limitThreadAccess(access MarshalFactoryAccess) MarshalFactoryAccess {
	none := factoryAuthorityNone
	access.AnswerQuestion = boolPtr(false)
	access.ApproveAndQueue = boolPtr(false)
	access.ApprovalAuthority = &none
	access.Operate = boolPtr(false)
	access.OperateAuthority = &none
	access.Merge = boolPtr(false)
	access.MergeAuthority = &none
	access.MergeStanding = nil
	return access
}

// threadToolFailure maps a thread admission refusal to the domain failure a
// caller reads.
func threadToolFailure(err error) factoryToolFailure {
	var skipRefusal issuePlanSkipFailure
	if errors.As(err, &skipRefusal) {
		return skipRefusal.failure
	}
	switch {
	case errors.Is(err, errThreadToolNotAllowed):
		return factoryToolFailure{Code: factoryCodeDenied, Message: "not available for a thread"}
	case errors.Is(err, errThreadItemNotFound), errors.Is(err, errThreadDocumentUnknown), errors.Is(err, errThreadNotFound):
		return factoryToolFailure{Code: factoryCodeNotFound, Message: "not found"}
	case errors.Is(err, errThreadDocumentStale):
		return factoryToolFailure{Code: factoryCodeConflict, Message: "the document changed since it was read"}
	case errors.Is(err, errThreadDocument):
		return factoryToolFailure{Code: factoryCodeInvalidInput, Message: "invalid request"}
	case errors.Is(err, errThreadClosed):
		return factoryToolFailure{Code: factoryCodeDenied, Message: "the thread is closed"}
	case errors.Is(err, ErrCoordinatorUnavailable):
		return factoryToolFailure{Code: factoryCodeUnavailable, Message: "threads unavailable"}
	default:
		return factoryToolFailure{Code: factoryCodeInvalidInput, Message: "invalid request"}
	}
}

// admitThreadCall checks one thread tool call before it reaches a tool: the
// thread is open, the name is one a thread may use, and its arguments are
// valid for a thread.
func (s *Server) admitThreadCall(threadID, name string, args json.RawMessage) (threadRecord, json.RawMessage, error) {
	svc, err := s.threadAvailable()
	if err != nil {
		return threadRecord{}, nil, err
	}
	rec, err := svc.store.Get(threadID)
	if err != nil {
		return threadRecord{}, nil, err
	}
	if rec.Closed {
		return threadRecord{}, nil, errThreadClosed
	}
	if !threadTools[name] {
		return threadRecord{}, nil, errThreadToolNotAllowed
	}
	updated, err := s.threadToolArgs(rec, name, args)
	if err != nil {
		return threadRecord{}, nil, err
	}
	return rec, updated, nil
}

// threadToolArgs checks one call against the thread and returns the arguments to run it
// with, planDocument and specDocument replaced by the documents' texts.
func (s *Server) threadToolArgs(rec threadRecord, name string, args json.RawMessage) (json.RawMessage, error) {
	switch name {
	case factoryToolCreateDraft, factoryToolUpdateDraft:
		return s.threadDraftArgs(rec, name, args)
	default:
		return args, nil
	}
}

// threadDraftArgs resolves a draft's planDocument and specDocument arguments
// into plan and spec text, refuses both forms for one field, and refuses an
// update of a draft this thread did not make.
func (s *Server) threadDraftArgs(rec threadRecord, name string, args json.RawMessage) (json.RawMessage, error) {
	if name == factoryToolCreateDraft {
		// A create names the plan document (if any) for this call alone: a
		// plain plan must not inherit an earlier call's document.
		if svc, serr := s.threadAvailable(); serr == nil && svc != nil {
			svc.clearPendingDoc(rec.ID)
		}
	}
	fields := map[string]json.RawMessage{}
	trimmed := bytes.TrimSpace(args)
	if len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null")) {
		if err := json.Unmarshal(trimmed, &fields); err != nil {
			return nil, fmt.Errorf("%w: arguments are not readable", errThreadDocument)
		}
	}
	if name == factoryToolCreateDraft && rec.Issue != nil {
		var dryRun bool
		if raw, ok := fields["dryRun"]; ok {
			_ = json.Unmarshal(raw, &dryRun)
		}
		if !dryRun {
			return nil, issuePlanSkipInvalid("Call thread_ready. It saves the plans as drafts.")
		}
	}
	resolve := func(docKey, textKey, sourceKey string, kind contract.ThreadDocumentKind) error {
		rawDoc, given := fields[docKey]
		if !given {
			return nil
		}
		var docID string
		if err := json.Unmarshal(rawDoc, &docID); err != nil {
			return fmt.Errorf("%w: %s must be a string", errThreadDocument, docKey)
		}
		docID = strings.TrimSpace(docID)
		if docID == "" {
			return fmt.Errorf("%w: %s is empty", errThreadDocument, docKey)
		}
		if _, ok := fields[textKey]; ok {
			return fmt.Errorf("%w: give %s or %s, not both", errThreadDocument, docKey, textKey)
		}
		if _, ok := fields[sourceKey]; ok {
			return fmt.Errorf("%w: give %s or %s, not both", errThreadDocument, docKey, sourceKey)
		}
		svc, err := s.threadAvailable()
		if err != nil {
			return err
		}
		doc, text, err := svc.store.Document(rec.ID, docID, 0)
		if err != nil {
			return err
		}
		if doc.Kind != kind {
			return fmt.Errorf("%w: %s is not a %s", errThreadDocument, docKey, kind)
		}
		encoded, err := json.Marshal(text)
		if err != nil {
			return err
		}
		fields[textKey] = encoded
		delete(fields, docKey)
		if kind == contract.ThreadPlan && name == factoryToolCreateDraft {
			// Remember which plan document the draft is being made from so the
			// item it becomes is recorded on that document (T26).
			svc.setPendingDoc(rec.ID, docID)
		}
		return nil
	}
	if err := resolve("planDocument", "plan", "planSource", contract.ThreadPlan); err != nil {
		return nil, err
	}
	if err := resolve("specDocument", "spec", "specSource", contract.ThreadSpec); err != nil {
		return nil, err
	}
	if name == factoryToolUpdateDraft {
		var itemID string
		if raw, ok := fields["itemId"]; ok {
			_ = json.Unmarshal(raw, &itemID)
		}
		itemID = strings.TrimSpace(itemID)
		if itemID != "" {
			if s.factory == nil {
				return nil, errThreadItemNotFound
			}
			item, err := s.factory.Get(itemID)
			if err != nil || !threadItemOwnedBy(item, rec.ID) {
				return nil, errThreadItemNotFound
			}
		}
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// threadItemOwnedBy reports whether the item's first event was made by this
// thread.
func threadItemOwnedBy(item FactoryItem, threadID string) bool {
	if strings.TrimSpace(threadID) == "" || len(item.History) == 0 {
		return false
	}
	provenance := item.History[0].Provenance
	return provenance != nil && provenance.ThreadID == threadID
}

// threadToolCall serves one tool that belongs to the thread itself, reporting
// whether the name was one.
func (s *Server) threadToolCall(w http.ResponseWriter, id json.RawMessage, rec threadRecord, name string, args json.RawMessage) bool {
	switch name {
	case threadToolDocuments, threadToolReadDocument, threadToolSaveDocument, threadToolRemoveDocument, threadToolReady, threadToolAnswer, threadToolRevise, threadToolPulls, threadToolAsk, threadToolSkipIssue:
	default:
		return false
	}
	svc, err := s.threadAvailable()
	if err != nil {
		writeFactoryToolFailure(w, id, threadToolFailure(err))
		return true
	}
	rawArgs := bytes.TrimSpace(args)
	if len(rawArgs) == 0 || bytes.Equal(rawArgs, []byte("null")) {
		rawArgs = []byte("{}")
	}
	switch name {
	case threadToolDocuments:
		var a struct{}
		if err := decodeFactoryToolArgs(rawArgs, &a); err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(errThreadDocument))
			return true
		}
		docs, err := svc.store.Documents(rec.ID)
		if err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(err))
			return true
		}
		if docs == nil {
			docs = []contract.ThreadDocument{}
		}
		out := contract.ThreadDocuments{Documents: docs}
		if card := s.threadReadyView(rec); card != nil {
			state := card.State
			out.Ready = &state
		}
		writeFactoryToolResult(w, id, out)
	case threadToolReadDocument:
		var a struct {
			Document string `json:"document"`
			Version  int    `json:"version"`
		}
		if err := decodeFactoryToolArgs(rawArgs, &a); err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(errThreadDocument))
			return true
		}
		doc, text, err := svc.store.Document(rec.ID, a.Document, a.Version)
		if err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(err))
			return true
		}
		writeFactoryToolResult(w, id, contract.ThreadDocumentText{Document: doc, Text: text})
	case threadToolSaveDocument:
		var a struct {
			Document string `json:"document"`
			Kind     string `json:"kind"`
			Title    string `json:"title"`
			Text     string `json:"text"`
			Order    int    `json:"order"`
			Expected int    `json:"expected"`
		}
		if err := decodeFactoryToolArgs(rawArgs, &a); err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(errThreadDocument))
			return true
		}
		doc, err := svc.store.SaveDocument(rec.ID, a.Document, contract.ThreadDocumentKind(a.Kind), a.Title, a.Text, a.Order, a.Expected)
		if err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(err))
			return true
		}
		s.threadUpdated()
		writeFactoryToolResult(w, id, map[string]any{"document": doc})
	case threadToolRemoveDocument:
		var a struct {
			Document string `json:"document"`
		}
		if err := decodeFactoryToolArgs(rawArgs, &a); err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(errThreadDocument))
			return true
		}
		if err := svc.store.RemoveDocument(rec.ID, a.Document); err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(err))
			return true
		}
		s.threadUpdated()
		writeFactoryToolResult(w, id, map[string]any{"removed": a.Document})
	case threadToolReady:
		var a struct {
			Title string                `json:"title"`
			Plans []threadReadyPlanArgs `json:"plans"`
		}
		if err := decodeFactoryToolArgs(rawArgs, &a); err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(errThreadDocument))
			return true
		}
		card, err := s.threadReadyMake(context.Background(), rec, a.Title, a.Plans)
		if err != nil {
			var refusal threadReadyRefusal
			if errors.As(err, &refusal) {
				writeFactoryToolFailure(w, id, refusal.failure)
			} else {
				writeFactoryToolFailure(w, id, factoryFailureOf(err))
			}
			return true
		}
		if rec.Issue != nil {
			// An issue's plans need no press: the card's drafts are made here,
			// low priority and tied to the issue. Nothing approves them.
			release := svc.lockThread(rec.ID)
			pressed, perr := s.threadReadyPress(context.Background(), rec, card.ID, contract.ThreadPressRequest{
				Press:       contract.ThreadPressDrafts,
				Fingerprint: card.Fingerprint,
			}, rec.StartedBy)
			release()
			if perr != nil {
				var refusal threadReadyRefusal
				if errors.As(perr, &refusal) {
					writeFactoryToolFailure(w, id, refusal.failure)
				} else {
					writeFactoryToolFailure(w, id, factoryFailureOf(perr))
				}
				return true
			}
			if problem := threadReadyFirstProblem(pressed); problem != "" {
				writeFactoryToolFailure(w, id, factoryToolFailure{Code: factoryCodeInvalidInput, Message: problem})
				return true
			}
			writeFactoryToolResult(w, id, map[string]any{
				"card":    pressed,
				"plans":   pressed.Plans,
				"message": "The plans are saved as drafts for the person. Say in one line what they hold, and stop.",
			})
			return true
		}
		writeFactoryToolResult(w, id, map[string]any{
			"card":    card,
			"plans":   card.Plans,
			"message": "The card is shown. Say in one line what it holds, and stop.",
		})
	case threadToolAnswer:
		var a struct {
			ItemID     string `json:"itemId"`
			DecisionID string `json:"decisionId"`
			Answer     string `json:"answer"`
		}
		if err := decodeFactoryToolArgs(rawArgs, &a); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return true
		}
		if err := s.threadAnswer(context.Background(), rec, a.ItemID, a.DecisionID, a.Answer); err != nil {
			var refusal threadFailure
			switch {
			case errors.As(err, &refusal):
				writeFactoryToolFailure(w, id, refusal.failure)
			case errors.Is(err, errThreadItemNotFound), errors.Is(err, errThreadClosed):
				writeFactoryToolFailure(w, id, threadToolFailure(err))
			default:
				writeFactoryToolFailure(w, id, factoryFailureOf(err))
			}
			return true
		}
		writeFactoryToolResult(w, id, map[string]any{"answered": true})
	case threadToolRevise:
		var a threadReviseArgs
		if err := decodeFactoryToolArgs(rawArgs, &a); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return true
		}
		proposalID, err := s.threadRevise(context.Background(), rec, a)
		if err != nil {
			var refusal threadFailure
			switch {
			case errors.As(err, &refusal):
				writeFactoryToolFailure(w, id, refusal.failure)
			case errors.Is(err, errThreadItemNotFound), errors.Is(err, errThreadClosed),
				errors.Is(err, errThreadDocumentUnknown), errors.Is(err, errThreadDocument),
				errors.Is(err, ErrCoordinatorUnavailable):
				writeFactoryToolFailure(w, id, threadToolFailure(err))
			default:
				writeFactoryToolFailure(w, id, factoryFailureOf(err))
			}
			return true
		}
		writeFactoryToolResult(w, id, map[string]any{"proposalId": proposalID})
	case threadToolPulls:
		s.threadPulls(w, id, rec, rawArgs)
	case threadToolAsk:
		var a struct {
			Intro     string                    `json:"intro"`
			Questions []contract.ThreadQuestion `json:"questions"`
		}
		if err := decodeFactoryToolArgs(rawArgs, &a); err != nil {
			writeFactoryToolFailure(w, id, factoryFailureOf(err))
			return true
		}
		set, err := s.threadAsk(rec, a.Intro, a.Questions)
		if err != nil {
			var refusal threadQuestionsRefusal
			switch {
			case errors.As(err, &refusal):
				writeFactoryToolFailure(w, id, refusal.failure)
			case errors.Is(err, errThreadClosed):
				writeFactoryToolFailure(w, id, threadToolFailure(err))
			default:
				writeFactoryToolFailure(w, id, factoryFailureOf(err))
			}
			return true
		}
		if set == nil {
			writeFactoryToolResult(w, id, map[string]any{"withdrawn": true})
			return true
		}
		writeFactoryToolResult(w, id, map[string]any{
			"asked":   len(set.Questions),
			"message": "Saved. End your turn now. The answers start your next turn.",
		})
	case threadToolSkipIssue:
		var a struct {
			Kind   string `json:"kind"`
			Reason string `json:"reason"`
		}
		if err := decodeFactoryToolArgs(rawArgs, &a); err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(err))
			return true
		}
		if err := s.threadSkipIssue(rec, a.Kind, a.Reason); err != nil {
			writeFactoryToolFailure(w, id, threadToolFailure(err))
			return true
		}
		writeFactoryToolResult(w, id, map[string]any{"skipped": true})
	}
	return true
}

// threadMCPToolDefinitions returns exactly the tools a thread is offered: the
// factory reads and drafts it may call, with planDocument and specDocument on
// the draft tools, and the four document tools.
func threadMCPToolDefinitions() []map[string]any {
	out := []map[string]any{}
	for _, def := range factoryMCPToolDefinitions() {
		name, _ := def["name"].(string)
		if !threadTools[name] {
			continue
		}
		if name == factoryToolCreateDraft || name == factoryToolUpdateDraft {
			if schema, ok := def["inputSchema"].(map[string]any); ok {
				if props, ok := schema["properties"].(map[string]any); ok {
					props["planDocument"] = map[string]any{
						"type":        "string",
						"description": "Opaque id of one of this thread's plan documents; replaces plan and planSource",
					}
					props["specDocument"] = map[string]any{
						"type":        "string",
						"description": "Opaque id of this thread's spec document; replaces spec and specSource",
					}
				}
			}
		}
		out = append(out, def)
	}
	out = append(out, threadDocumentToolDefinitions()...)
	out = append(out, threadReadyToolDefinitions()...)
	out = append(out, threadAnswerToolDefinition())
	out = append(out, threadReviseToolDefinition())
	out = append(out, threadPullsToolDefinition())
	out = append(out, threadQuestionsToolDefinitions()...)
	out = append(out, threadSkipIssueToolDefinition())
	return out
}

// threadDocumentToolDefinitions returns the four tools a thread reads and
// writes its own documents with.
func threadDocumentToolDefinitions() []map[string]any {
	document := map[string]any{"type": "string", "description": "Opaque thread document id"}
	return []map[string]any{
		{
			"name":        threadToolDocuments,
			"description": "List this thread's documents: the spec, then the plans in build order.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			"name":        threadToolReadDocument,
			"description": "Read one version of this thread's document, newest by default.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"document": document,
					"version":  map[string]any{"type": "integer", "minimum": 1, "description": "The version to read; omit for the newest"},
				},
				"required":             []string{"document"},
				"additionalProperties": false,
			},
		},
		{
			"name":        threadToolSaveDocument,
			"description": "Save a new document or a new version of one of this thread's documents. A new document omits document and expected; an update names the id and the version it last read.",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"document": map[string]any{"type": "string", "description": "The document id; omit for a new document"},
					"kind":     map[string]any{"type": "string", "enum": []string{"spec", "plan"}},
					"title":    map[string]any{"type": "string"},
					"text":     map[string]any{"type": "string", "description": "The Markdown text"},
					"order":    map[string]any{"type": "integer", "minimum": 1, "description": "A plan's build order from 1"},
					"expected": map[string]any{"type": "integer", "minimum": 0, "description": "The version last read, 0 for a new document"},
				},
				"required":             []string{"kind", "title", "text"},
				"additionalProperties": false,
			},
		},
		{
			"name":        threadToolRemoveDocument,
			"description": "Take one of this thread's documents off its list; its saved versions stay on disk.",
			"inputSchema": map[string]any{
				"type":                 "object",
				"properties":           map[string]any{"document": document},
				"required":             []string{"document"},
				"additionalProperties": false,
			},
		},
	}
}

// noteThreadDraft adds a draft a thread created to its record, for display.
// The record is never what allows a change: ownership is the provenance on the
// item's first event.
func (s *Server) noteThreadDraft(c MCPClient, item FactoryItem) {
	binding, ok := s.marshalBindingFor(c.ID)
	if !ok || strings.TrimSpace(binding.ThreadID) == "" {
		return
	}
	svc, err := s.threadAvailable()
	if err != nil {
		return
	}
	if docID, pending := svc.takePendingDoc(binding.ThreadID); pending {
		if derr := svc.store.SetDocumentItem(binding.ThreadID, docID, item.ID); derr != nil {
			slog.Default().Warn("webbridge: thread document item could not be recorded", "thread", binding.ThreadID, "document", docID, "item", item.ID, "err", derr)
		}
	}
	if _, err := svc.store.Update(binding.ThreadID, func(r *threadRecord) bool {
		for _, id := range r.ItemIDs {
			if id == item.ID {
				return false
			}
		}
		r.ItemIDs = append(r.ItemIDs, item.ID)
		return true
	}); err != nil {
		slog.Default().Warn("webbridge: thread draft could not be recorded", "thread", binding.ThreadID, "item", item.ID, "err", err)
	}
}
