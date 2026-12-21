package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/llm/schema"
)

func newReflectState(t *testing.T, id string) (*session.State, *db.DB) {
	t.Helper()
	dbConn, err := db.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = dbConn.Close() })
	if err := dbConn.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	projectID, err := dbConn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	if err := dbConn.CreateSession(id, projectID, "reflect", time.Unix(100, 0)); err != nil {
		t.Fatalf("create session: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{DB: dbConn, SessionID: id, Logger: logger})
	state.SetActiveRoute(session.RouteInfo{Provider: "test", Model: "reflection-model"})
	return state, dbConn
}

// reflectProjectID returns the project newReflectState created, so a reflection
// can queue its lessons into the project the session belongs to.
func reflectProjectID(t *testing.T, dbConn *db.DB) int64 {
	t.Helper()
	projectID, err := dbConn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	return projectID
}

// addReflectTurn appends one completed turn and returns its user message ID.
func addReflectTurn(t *testing.T, state *session.State, user, answer string) int64 {
	t.Helper()
	state.AddMessage(session.RoleUser, user, session.ContentTypePlain)
	state.AddMessageFinal(session.RoleAssistant, answer, session.ContentTypeMarkdown)
	msgs := state.Messages()
	if len(msgs) < 2 {
		t.Fatalf("messages = %d, want a completed turn", len(msgs))
	}
	return msgs[len(msgs)-2].ID
}

func citedReply(t *testing.T, ref, lesson, rationale string) string {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"lessons": []map[string]any{{
			"lesson":    lesson,
			"rationale": rationale,
			"turns":     []string{ref},
		}},
	})
	if err != nil {
		t.Fatalf("marshal reply: %v", err)
	}
	return string(raw)
}

type reflectStub struct {
	mu           sync.Mutex
	reqs         []schema.ChatRequest
	reply        string
	err          error
	toolCalls    []schema.ToolCall
	block        bool
	ignoreCancel bool
	timeout      bool
	onCall       func()
	started      chan struct{}
	once         sync.Once
}

func newReflectStub(reply string) *reflectStub {
	return &reflectStub{reply: reply, started: make(chan struct{})}
}

func (p *reflectStub) Call(ctx context.Context, req schema.ChatRequest) (schema.ChatMessage, error) {
	p.mu.Lock()
	p.reqs = append(p.reqs, req)
	reply, err, toolCalls, block, ignoreCancel, timeout, onCall := p.reply, p.err, p.toolCalls, p.block, p.ignoreCancel, p.timeout, p.onCall
	p.mu.Unlock()
	if p.started != nil {
		p.once.Do(func() { close(p.started) })
	}
	if block {
		<-ctx.Done()
		if ignoreCancel {
			// A provider that ignores its context: it returns a valid reply
			// after a Stop or the inference deadline.
			return schema.ChatMessage{Role: schema.RoleAssistant, Content: reply, ToolCalls: toolCalls}, nil
		}
		return schema.ChatMessage{}, ctx.Err()
	}
	if timeout {
		return schema.ChatMessage{}, context.DeadlineExceeded
	}
	if onCall != nil {
		onCall()
	}
	if err != nil {
		return schema.ChatMessage{}, err
	}
	return schema.ChatMessage{Role: schema.RoleAssistant, Content: reply, ToolCalls: toolCalls}, nil
}

func (p *reflectStub) setReply(reply string) {
	p.mu.Lock()
	p.reply = reply
	p.mu.Unlock()
}

func (p *reflectStub) setBlock(block bool) {
	p.mu.Lock()
	p.block = block
	p.mu.Unlock()
}

func (p *reflectStub) setOnCall(fn func()) {
	p.mu.Lock()
	p.onCall = fn
	p.mu.Unlock()
}

func (p *reflectStub) waitStarted(t *testing.T) {
	t.Helper()
	select {
	case <-p.started:
	case <-time.After(5 * time.Second):
		t.Fatal("the reflection stub was never called")
	}
}

func (p *reflectStub) calls() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.reqs)
}

func (p *reflectStub) lastRequest(t *testing.T) schema.ChatRequest {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.reqs) == 0 {
		t.Fatal("no reflection request recorded")
	}
	return p.reqs[len(p.reqs)-1]
}

func reflectionMessages(state *session.State) []session.Message {
	var out []session.Message
	for _, m := range state.Messages() {
		if m.ContentType == session.ContentTypeReflection {
			out = append(out, m)
		}
	}
	return out
}

func TestReflectSavesOneCitedEntry(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "verify in isolation", "done"), 10)
	stub := newReflectStub(citedReply(t, ref, "verify in isolation", "user asked and test passed"))
	_, sess := New(Deps{State: state, ProjectID: reflectProjectID(t, dbConn), Reflect: stub.Call})

	res, err := sess.Reflect(context.Background())
	if err != nil {
		t.Fatalf("Reflect: %v", err)
	}
	if !strings.Contains(res.Text, "Candidate: verify in isolation") {
		t.Fatalf("result text = %q, want the cited candidate", res.Text)
	}
	if !strings.HasSuffix(res.Text, "Advisory only. No knowledge changed.") {
		t.Fatalf("result text = %q, want the advisory line", res.Text)
	}
	if got := stub.calls(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
	req := stub.lastRequest(t)
	if req.Model != "reflection-model" {
		t.Fatalf("model = %q, want reflection-model", req.Model)
	}
	if len(req.Tools) != 0 || req.ToolChoice != "" {
		t.Fatalf("tools = %+v tool_choice = %q, want none", req.Tools, req.ToolChoice)
	}
	if req.MaxTokens == nil || *req.MaxTokens != 1024 {
		t.Fatalf("MaxTokens = %v, want 1024", req.MaxTokens)
	}
	if len(req.Messages) != 2 {
		t.Fatalf("request messages = %d, want 2", len(req.Messages))
	}
	if !strings.Contains(req.Messages[1].Content, `"Ref":"`+ref+`"`) {
		t.Fatalf("evidence message = %s, want turn ref %s", req.Messages[1].Content, ref)
	}

	reflections := reflectionMessages(state)
	if len(reflections) != 1 {
		t.Fatalf("reflection entries = %d, want 1", len(reflections))
	}
	saved := reflections[0]
	if saved.Role != session.RoleSystem || saved.Content != res.Text {
		t.Fatalf("saved entry = %+v, want the rendered body under system", saved)
	}
	if state.LeafID() != saved.ID {
		t.Fatalf("LeafID = %d, want the reflection %d", state.LeafID(), saved.ID)
	}
	var cand session.ReflectionCandidate
	if err := json.Unmarshal([]byte(saved.ReflectionJSON), &cand); err != nil {
		t.Fatalf("ReflectionJSON: %v", err)
	}
	if len(cand.Lessons) != 1 || cand.Lessons[0].Lesson != "verify in isolation" {
		t.Fatalf("candidate lessons = %+v", cand.Lessons)
	}
	if len(cand.Lessons[0].Turns) != 1 || cand.Lessons[0].Turns[0] != ref {
		t.Fatalf("candidate citations = %+v, want [%s]", cand.Lessons[0].Turns, ref)
	}
	if cand.FirstTurn != ref || cand.LastTurn != ref {
		t.Fatalf("candidate range = %q..%q, want %s", cand.FirstTurn, cand.LastTurn, ref)
	}
}

func TestReflectRefusesWhileTurnIsBusy(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	addReflectTurn(t, state, "q", "a")
	stub := newReflectStub(`{"lessons":[]}`)
	fake := newFakeRunner()
	b := newBlocker()
	fake.setBody(b.run)
	_, sess := New(Deps{
		State:   state,
		Runner:  func() Runner { return fake },
		Reflect: stub.Call,
	})
	done := make(chan struct{}, 1)
	go func() {
		_, _ = sess.Prompt(context.Background(), acpwire.PromptParams{Text: "hello"})
		done <- struct{}{}
	}()
	b.waitStart(t)

	before := len(state.Messages())
	if _, err := sess.Reflect(context.Background()); !acpclient.IsCode(err, acpwire.CodeBusy) {
		t.Fatalf("Reflect error = %v, want CodeBusy", err)
	}
	if got := stub.calls(); got != 0 {
		t.Fatalf("provider calls = %d, want 0", got)
	}
	if got := len(state.Messages()); got != before {
		t.Fatalf("messages = %d, want unchanged %d", got, before)
	}
	close(b.release)
	<-done
}

func TestReflectSavesNothingOnInvalidReply(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	addReflectTurn(t, state, "q", "a")
	stub := newReflectStub(`{"lessons":[{"lesson":"l","rationale":"r","turns":["99"]}]}`)
	_, sess := New(Deps{State: state, Reflect: stub.Call})
	before := len(state.Messages())
	if _, err := sess.Reflect(context.Background()); err == nil {
		t.Fatal("Reflect accepted an invalid reply, want error")
	}
	if got := len(state.Messages()); got != before {
		t.Fatalf("messages = %d, want unchanged %d", got, before)
	}
	if got := stub.calls(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
}

func TestReflectSavesNothingOnProviderFailure(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	addReflectTurn(t, state, "q", "a")
	stub := newReflectStub("")
	stub.err = errors.New("provider failed")
	_, sess := New(Deps{State: state, Reflect: stub.Call})
	before := len(state.Messages())
	if _, err := sess.Reflect(context.Background()); err == nil {
		t.Fatal("Reflect succeeded on a provider failure, want error")
	}
	if got := len(state.Messages()); got != before {
		t.Fatalf("messages = %d, want unchanged %d", got, before)
	}
}

func TestReflectSavesNothingOnTimeout(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub("")
	stub.timeout = true
	_, sess := New(Deps{State: state, ProjectID: reflectProjectID(t, dbConn), Reflect: stub.Call})
	before := len(state.Messages())
	if _, err := sess.Reflect(context.Background()); err == nil {
		t.Fatal("Reflect succeeded on a timeout, want error")
	}
	if got := len(state.Messages()); got != before {
		t.Fatalf("messages = %d, want unchanged %d", got, before)
	}

	stub.mu.Lock()
	stub.timeout = false
	stub.reply = citedReply(t, ref, "lesson", "why")
	stub.mu.Unlock()
	if _, err := sess.Reflect(context.Background()); err != nil {
		t.Fatalf("a later reflection failed: %v", err)
	}
	if got := len(reflectionMessages(state)); got != 1 {
		t.Fatalf("reflection entries = %d, want 1", got)
	}
}

func TestReflectDiscardsStaleEvidence(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(citedReply(t, ref, "lesson", "why"))
	stub.setOnCall(func() {
		state.AddMessage(session.RoleUser, "changed mid-run", session.ContentTypePlain)
	})
	_, sess := New(Deps{State: state, Reflect: stub.Call})
	if _, err := sess.Reflect(context.Background()); !errors.Is(err, errReflectionStale) {
		t.Fatalf("Reflect error = %v, want the stale refusal", err)
	}
	if got := len(reflectionMessages(state)); got != 0 {
		t.Fatalf("reflection entries = %d, want none for stale evidence", got)
	}
}

func TestReflectCommitsOneNoCandidateEntry(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	addReflectTurn(t, state, "q", "a")
	stub := newReflectStub(`{"lessons":[]}`)
	_, sess := New(Deps{State: state, Reflect: stub.Call})
	res, err := sess.Reflect(context.Background())
	if err != nil {
		t.Fatalf("Reflect: %v", err)
	}
	if !strings.Contains(res.Text, "No project lessons or preference candidates found") {
		t.Fatalf("result text = %q, want the no-candidate sentence", res.Text)
	}
	if got := len(reflectionMessages(state)); got != 1 {
		t.Fatalf("reflection entries = %d, want exactly one", got)
	}
}

func TestReflectMakesNoCallWithoutEvidence(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	stub := newReflectStub(`{"lessons":[]}`)
	_, sess := New(Deps{State: state, Reflect: stub.Call})
	if _, err := sess.Reflect(context.Background()); err == nil {
		t.Fatal("Reflect with no completed turns = nil, want error")
	}
	if got := stub.calls(); got != 0 {
		t.Fatalf("provider calls = %d, want 0", got)
	}
	if got := len(state.Messages()); got != 0 {
		t.Fatalf("messages = %d, want none", got)
	}
}

func TestReflectNeedsPersistence(t *testing.T) {
	state := newState(t, "s1")
	stub := newReflectStub(`{"lessons":[]}`)
	_, sess := New(Deps{State: state, Reflect: stub.Call})
	if _, err := sess.Reflect(context.Background()); !acpclient.IsCode(err, acpwire.CodeNoDatabase) {
		t.Fatalf("Reflect error = %v, want CodeNoDatabase", err)
	}
	if got := stub.calls(); got != 0 {
		t.Fatalf("provider calls = %d, want 0", got)
	}
}

func TestReflectWithoutModelIsUnavailable(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	addReflectTurn(t, state, "q", "a")
	_, sess := New(Deps{State: state})
	before := len(state.Messages())
	if _, err := sess.Reflect(context.Background()); !acpclient.IsCode(err, acpwire.CodeNoRunner) {
		t.Fatalf("Reflect error = %v, want CodeNoRunner", err)
	}
	if got := len(state.Messages()); got != before {
		t.Fatalf("messages = %d, want unchanged %d", got, before)
	}
}

func TestStopCancelsReflection(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub("")
	stub.block = true
	_, sess := New(Deps{State: state, ProjectID: reflectProjectID(t, dbConn), Reflect: stub.Call})

	type outcome struct {
		res acpwire.ReflectResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := sess.Reflect(context.Background())
		done <- outcome{res: res, err: err}
	}()
	stub.waitStarted(t)
	if err := sess.Stop(context.Background(), "the user stopped it"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case out := <-done:
		if out.err == nil {
			t.Fatal("Reflect after Stop = nil error, want cancelled")
		}
		if out.res.Text != "" {
			t.Fatalf("Reflect after Stop returned text %q, want none", out.res.Text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Reflect did not return after Stop")
	}
	if got := len(reflectionMessages(state)); got != 0 {
		t.Fatalf("reflection entries = %d, want none after stop", got)
	}

	stub.setBlock(false)
	stub.setReply(citedReply(t, ref, "lesson", "why"))
	if _, err := sess.Reflect(context.Background()); err != nil {
		t.Fatalf("a later reflection failed: %v", err)
	}
	if got := len(reflectionMessages(state)); got != 1 {
		t.Fatalf("reflection entries = %d, want 1", got)
	}
}

// citedReplies builds one reply with a lesson per entry, each citing ref.
func citedReplies(t *testing.T, ref string, lessons ...string) string {
	t.Helper()
	items := make([]map[string]any, 0, len(lessons))
	for _, lesson := range lessons {
		items = append(items, map[string]any{
			"lesson":    lesson,
			"rationale": "user asked and test passed",
			"turns":     []string{ref},
		})
	}
	raw, err := json.Marshal(map[string]any{"lessons": items})
	if err != nil {
		t.Fatalf("marshal reply: %v", err)
	}
	return string(raw)
}

func TestReflectQueuesLessonsAndReportsTheSummary(t *testing.T) {
	state, dbConn := newReflectState(t, "reflect-queue")
	projectID := reflectProjectID(t, dbConn)
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(citedReplies(t, ref, "check the package first", "run the tests twice"))
	_, sess := New(Deps{State: state, ProjectID: projectID, Reflect: stub.Call})

	res, err := sess.Reflect(context.Background())
	if err != nil {
		t.Fatalf("Reflect: %v", err)
	}
	if !strings.Contains(res.SuggestionSummary, "queued 2 new") {
		t.Fatalf("summary = %q, want queued 2 new", res.SuggestionSummary)
	}
	reflections := reflectionMessages(state)
	if len(reflections) != 1 {
		t.Fatalf("reflection entries = %d, want 1", len(reflections))
	}
	saved := reflections[0]
	if state.LeafID() != saved.ID {
		t.Fatalf("LeafID = %d, want the reflection %d", state.LeafID(), saved.ID)
	}
	rows, err := dbConn.ListSuggestions(context.Background(), projectID)
	if err != nil {
		t.Fatalf("ListSuggestions: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("suggestions = %d, want 2", len(rows))
	}
	for _, s := range rows {
		if s.State != db.SuggestionStatePending {
			t.Fatalf("state = %q, want pending", s.State)
		}
		if len(s.Sources) != 1 || s.Sources[0].ReflectionID != saved.DBID {
			t.Fatalf("sources = %+v, want the reflection row id %d", s.Sources, saved.DBID)
		}
		if len(s.Sources[0].Turns) != 1 || s.Sources[0].Turns[0] != ref {
			t.Fatalf("turns = %+v, want [%s]", s.Sources[0].Turns, ref)
		}
	}
}

func TestReflectReportsCoveredWithoutASuggestion(t *testing.T) {
	state, dbConn := newReflectState(t, "reflect-covered")
	projectID := reflectProjectID(t, dbConn)
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	now := time.Unix(100, 0)
	if err := dbConn.SaveMemory(projectID, "fact", "check the package first", "", now); err != nil {
		t.Fatalf("SaveMemory: %v", err)
	}
	mems, err := dbConn.GetMemories(projectID)
	if err != nil || len(mems) != 1 {
		t.Fatalf("memories = %+v, %v, want one", mems, err)
	}
	if err := dbConn.SetMemoryConfidence(mems[0].ID, db.MemoryConfidenceConfirmed, now); err != nil {
		t.Fatalf("SetMemoryConfidence: %v", err)
	}
	stub := newReflectStub(citedReplies(t, ref, "check the package first", "run the tests twice"))
	_, sess := New(Deps{State: state, ProjectID: projectID, Reflect: stub.Call})

	res, err := sess.Reflect(context.Background())
	if err != nil {
		t.Fatalf("Reflect: %v", err)
	}
	if !strings.Contains(res.SuggestionSummary, "already covered 1") {
		t.Fatalf("summary = %q, want already covered 1", res.SuggestionSummary)
	}
	rows, err := dbConn.ListSuggestions(context.Background(), projectID)
	if err != nil {
		t.Fatalf("ListSuggestions: %v", err)
	}
	if len(rows) != 1 || rows[0].Lesson != "run the tests twice" {
		t.Fatalf("suggestions = %+v, want only the new lesson", rows)
	}
}

func TestReflectQueuesNothingOnAnInvalidReply(t *testing.T) {
	state, dbConn := newReflectState(t, "reflect-invalid")
	projectID := reflectProjectID(t, dbConn)
	addReflectTurn(t, state, "q", "a")
	stub := newReflectStub(citedReply(t, "99", "verify in isolation", "why"))
	_, sess := New(Deps{State: state, ProjectID: projectID, Reflect: stub.Call})
	before := len(state.Messages())
	res, err := sess.Reflect(context.Background())
	if err == nil {
		t.Fatal("Reflect accepted an invalid reply, want error")
	}
	if res.SuggestionSummary != "" {
		t.Fatalf("summary = %q, want empty on a refused reply", res.SuggestionSummary)
	}
	if got := len(state.Messages()); got != before {
		t.Fatalf("messages = %d, want unchanged %d", got, before)
	}
	rows, err := dbConn.ListSuggestions(context.Background(), projectID)
	if err != nil || len(rows) != 0 {
		t.Fatalf("suggestions = %+v, %v, want none", rows, err)
	}
}

func TestReflectLeavesSuggestionsOutOfTheContextPack(t *testing.T) {
	state, dbConn := newReflectState(t, "reflect-pack")
	projectID := reflectProjectID(t, dbConn)
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(citedReply(t, ref, "verify in isolation", "user asked and test passed"))
	_, sess := New(Deps{State: state, ProjectID: projectID, Reflect: stub.Call})
	if _, err := sess.Reflect(context.Background()); err != nil {
		t.Fatalf("Reflect: %v", err)
	}
	scoped, err := dbConn.GetScopedMemories(projectID, "")
	if err != nil {
		t.Fatalf("GetScopedMemories: %v", err)
	}
	for _, m := range scoped {
		if db.MemoryContentHash(m.Content) == db.MemoryContentHash("verify in isolation") {
			t.Fatalf("a pending suggestion entered the context pack: %+v", m)
		}
	}
	listed, err := sess.Memories(context.Background())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	for _, m := range listed {
		if m.Content == "verify in isolation" {
			t.Fatalf("Memories returned a pending suggestion: %+v", m)
		}
	}
}

func TestReflectCommitsNoPartialStateOnSuggestionFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "project.db")
	dbConn, err := db.Open(path)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := dbConn.Migrate(); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	projectID, err := dbConn.GetOrCreateProject("/repo", "repo")
	if err != nil {
		t.Fatalf("project: %v", err)
	}
	if err := dbConn.CreateSession("s1", projectID, "reflect", time.Unix(100, 0)); err != nil {
		t.Fatalf("create session: %v", err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	state := session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{DB: dbConn, SessionID: "s1", Logger: logger})
	state.SetActiveRoute(session.RouteInfo{Provider: "test", Model: "reflection-model"})
	if err := dbConn.Close(); err != nil {
		t.Fatalf("close db: %v", err)
	}

	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(citedReply(t, ref, "verify in isolation", "user asked and test passed"))
	_, sess := New(Deps{State: state, ProjectID: projectID, Reflect: stub.Call})
	beforeMsgs := len(state.Messages())
	beforeLeaf := state.LeafID()
	res, err := sess.Reflect(context.Background())
	if err == nil {
		t.Fatal("Reflect succeeded with a closed database, want error")
	}
	if res.SuggestionSummary != "" {
		t.Fatalf("summary = %q, want empty on a failed commit", res.SuggestionSummary)
	}
	if len(state.Messages()) != beforeMsgs || state.LeafID() != beforeLeaf {
		t.Fatalf("state changed on a failed commit: messages %d -> %d, leaf %d -> %d",
			beforeMsgs, len(state.Messages()), beforeLeaf, state.LeafID())
	}

	reopened, err := db.Open(path)
	if err != nil {
		t.Fatalf("reopen db: %v", err)
	}
	defer reopened.Close()
	rows, err := reopened.ListSuggestions(context.Background(), projectID)
	if err != nil || len(rows) != 0 {
		t.Fatalf("suggestions = %+v, %v, want none persisted", rows, err)
	}
	persisted, err := reopened.GetMessages("s1")
	if err != nil {
		t.Fatalf("GetMessages: %v", err)
	}
	if len(persisted) != 0 {
		t.Fatalf("persisted messages = %+v, want none", persisted)
	}
}

func TestReflectSummaryIsTheOnlyResultTimeReport(t *testing.T) {
	state, dbConn := newReflectState(t, "reflect-summary")
	projectID := reflectProjectID(t, dbConn)
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(citedReply(t, ref, "verify in isolation", "user asked and test passed"))
	_, sess := New(Deps{State: state, ProjectID: projectID, Reflect: stub.Call})
	res, err := sess.Reflect(context.Background())
	if err != nil {
		t.Fatalf("Reflect: %v", err)
	}
	want := "queued 1 new, merged 0, already covered 0, already reviewed 0"
	if res.SuggestionSummary != want {
		t.Fatalf("summary = %q, want %q", res.SuggestionSummary, want)
	}
	saved := reflectionMessages(state)[0]
	rows, err := dbConn.ListSuggestions(context.Background(), projectID)
	if err != nil || len(rows) != 1 {
		t.Fatalf("suggestions = %+v, %v, want one", rows, err)
	}
	if _, err := sess.ApproveSuggestion(context.Background(), rows[0].ID, rows[0].Revision); err != nil {
		t.Fatalf("ApproveSuggestion: %v", err)
	}
	listed, err := sess.Memories(context.Background())
	if err != nil {
		t.Fatalf("Memories: %v", err)
	}
	found := false
	for _, m := range listed {
		if m.Content == "verify in isolation" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Memories = %+v, want the approved lesson", listed)
	}
	if res.SuggestionSummary != want {
		t.Fatalf("result-time summary = %q, want unchanged %q", res.SuggestionSummary, want)
	}
	if after := reflectionMessages(state); len(after) != 1 || after[0].ReflectionJSON != saved.ReflectionJSON {
		t.Fatalf("saved reflection entry changed: %+v", after)
	}
}

// TestStopWinsOverLateProviderSuccess pins that a provider ignoring its
// context cannot commit a reflection after Stop: the late success is discarded
// and the slot is released for a later run.
func TestStopWinsOverLateProviderSuccess(t *testing.T) {
	state, dbConn := newReflectState(t, "s1")
	ref := strconv.FormatInt(addReflectTurn(t, state, "q", "a"), 10)
	stub := newReflectStub(citedReply(t, ref, "lesson", "why"))
	stub.block = true
	stub.ignoreCancel = true
	_, sess := New(Deps{State: state, ProjectID: reflectProjectID(t, dbConn), Reflect: stub.Call})

	type outcome struct {
		res acpwire.ReflectResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := sess.Reflect(context.Background())
		done <- outcome{res: res, err: err}
	}()
	stub.waitStarted(t)
	if err := sess.Stop(context.Background(), "the user stopped it"); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	select {
	case out := <-done:
		if out.err == nil {
			t.Fatal("Reflect after Stop = nil error, want cancelled")
		}
		if out.res.Text != "" {
			t.Fatalf("Reflect after Stop returned text %q, want none", out.res.Text)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Reflect did not return after Stop")
	}
	if got := len(reflectionMessages(state)); got != 0 {
		t.Fatalf("reflection entries = %d, want none after stop", got)
	}

	stub.setBlock(false)
	if _, err := sess.Reflect(context.Background()); err != nil {
		t.Fatalf("a later reflection failed: %v", err)
	}
	if got := len(reflectionMessages(state)); got != 1 {
		t.Fatalf("reflection entries = %d, want 1", got)
	}
}

// TestReflectSavesNothingOnToolCallReply pins that a provider tool call is
// rejected as a whole rather than read as an empty (no-candidate) answer.
func TestReflectSavesNothingOnToolCallReply(t *testing.T) {
	state, _ := newReflectState(t, "s1")
	addReflectTurn(t, state, "q", "a")
	stub := newReflectStub(`{"lessons":[]}`)
	stub.toolCalls = []schema.ToolCall{{ID: "call_1", Name: "file.read", Args: []byte(`{"path":"README.md"}`)}}
	_, sess := New(Deps{State: state, Reflect: stub.Call})
	before := len(state.Messages())
	if _, err := sess.Reflect(context.Background()); err == nil {
		t.Fatal("Reflect accepted a tool-call reply, want error")
	}
	if got := len(state.Messages()); got != before {
		t.Fatalf("messages = %d, want unchanged %d", got, before)
	}
	if got := len(reflectionMessages(state)); got != 0 {
		t.Fatalf("reflection entries = %d, want none for a tool-call reply", got)
	}
}
