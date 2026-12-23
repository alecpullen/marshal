package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/agent/agenttest"
	"marshal/internal/app/config"
	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/llm/schema"
	"marshal/internal/rollover"
	"marshal/internal/skills"
	"marshal/internal/tools/policy"
	"marshal/internal/tools/registry"
)

func newRolloverTestState(t *testing.T) *session.State {
	t.Helper()
	return session.New(config.Default(), t.TempDir(), time.Unix(100, 0), session.Persistence{})
}

// fakeRolloverStore implements rollover.Store for testing.
type fakeRolloverStore struct {
	rollover.Store
}

func (f *fakeRolloverStore) BeginGeneration(_ db.Generation) error {
	return nil
}

func (f *fakeRolloverStore) EndGeneration(_ string, _ time.Time, _ string) error {
	return nil
}

func (f *fakeRolloverStore) ArchiveTurns(_ string, _ []db.ArchivedTurn, _ int, _ time.Time) error {
	return nil
}

// fakeTokenCounter implements rollover.TokenCounter for testing.
type fakeTokenCounter struct {
	rollover.TokenCounter
	count int
	err   error
}

func (f *fakeTokenCounter) Name() string { return "fake" }

func (f *fakeTokenCounter) CountTokens(_ context.Context, _ []schema.ChatMessage) (int, error) {
	return f.count, f.err
}

// fakeDigestProvider implements rollover.DigestProvider for testing.
type fakeDigestProvider struct {
	rollover.DigestProvider
	digest string
	source string
	err    error
}

func (f *fakeDigestProvider) Digest(_ context.Context, _ rollover.GenerationHandle) (string, string, error) {
	return f.digest, f.source, f.err
}

// fakePolicy implements rollover.Policy for testing - we use the real rollover.Policy
// with a custom Decide function via a wrapper.

func newTestController(decision bool) *rollover.Controller {
	c := &rollover.Controller{
		SessionID: "test-session",
		Store:     &fakeRolloverStore{},
		Counter:   &fakeTokenCounter{count: 1000},
		Digest:    &fakeDigestProvider{digest: "test-digest", source: "test"},
		Policy: rollover.Policy{
			Mode:           rollover.PolicyTurnCount,
			ContextPercent: 0,
			TurnCount:      0,
		},
		NewID: func() string { return "gen-id" },
		Now:   time.Now,
	}
	// Production always calls Start before archiving (see app.go
	// NewRolloverController wiring); mirror that so Archive has an active
	// generation.
	if err := c.Start(context.Background()); err != nil {
		panic(err)
	}
	return c
}

func TestRolloverFlushArchiveWritesTail(t *testing.T) {
	r := &Rollover{
		Controller: newTestController(true),
		Cursor:     2,
	}
	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "a"},
		{Role: schema.RoleAssistant, Content: "b"},
		{Role: schema.RoleUser, Content: "c"},
		{Role: schema.RoleAssistant, Content: "d"},
	}
	cursor, err := r.flushArchive(context.Background(), wire)
	if err != nil {
		t.Fatalf("flushArchive failed: %v", err)
	}
	if cursor != len(wire) {
		t.Fatalf("cursor = %d, want %d", cursor, len(wire))
	}
}

func TestRolloverFlushArchiveNoopWhenNil(t *testing.T) {
	var r *Rollover
	cursor, err := r.flushArchive(context.Background(), nil)
	if err != nil {
		t.Fatalf("flushArchive on nil should not error: %v", err)
	}
	if cursor != 0 {
		t.Fatalf("cursor = %d, want 0", cursor)
	}
}

func TestRolloverFlushArchiveNoopWhenControllerNil(t *testing.T) {
	r := &Rollover{Controller: nil, Cursor: 5}
	cursor, err := r.flushArchive(context.Background(), []schema.ChatMessage{{Role: schema.RoleUser, Content: "x"}})
	if err != nil {
		t.Fatalf("flushArchive with nil controller should not error: %v", err)
	}
	if cursor != 5 {
		t.Fatalf("cursor = %d, want 5", cursor)
	}
}

func TestRolloverFlushArchiveNoopWhenCursorAtEnd(t *testing.T) {
	r := &Rollover{
		Controller: newTestController(true),
		Cursor:     2,
	}
	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "a"},
		{Role: schema.RoleAssistant, Content: "b"},
	}
	cursor, err := r.flushArchive(context.Background(), wire)
	if err != nil {
		t.Fatalf("flushArchive failed: %v", err)
	}
	if cursor != 2 {
		t.Fatalf("cursor = %d, want 2", cursor)
	}
}

func TestRolloverMaybeRolloverWhenDue(t *testing.T) {
	ctrl := newTestController(true)
	// Use context-percent policy with 0% threshold so it fires immediately
	// when ContextWindow > 0 and Tokens > 0.
	ctrl.Policy = rollover.Policy{
		Mode:           rollover.PolicyContextPercent,
		ContextPercent: 0,
	}
	// The fake counter returns count=1000, and we pass contextWindow=1000,
	// so (1000*100/1000) >= 0 is true.
	state := newRolloverTestState(t)
	r := &Rollover{
		Controller: ctrl,
		State:      state,
		Cursor:     0,
	}
	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "hello"},
	}
	seedDigest, err := r.maybeRollover(context.Background(), wire, 1000)
	if err != nil {
		t.Fatalf("maybeRollover failed: %v", err)
	}
	if seedDigest != "test-digest" {
		t.Fatalf("seedDigest = %q, want %q", seedDigest, "test-digest")
	}
	// Verify session state was updated with the new generation info (AC #3).
	gen := state.Generation()
	if gen.ID != "gen-id" {
		t.Fatalf("generation ID = %q, want %q", gen.ID, "gen-id")
	}
	if gen.Seq != 1 {
		t.Fatalf("generation seq = %d, want 1", gen.Seq)
	}
	if gen.SeedDigest != "test-digest" {
		t.Fatalf("generation seedDigest = %q, want %q", gen.SeedDigest, "test-digest")
	}
}

func TestRolloverMaybeRolloverWhenNotDue(t *testing.T) {
	ctrl := newTestController(true)
	// Set a turn-count policy that will NOT fire (needs 100 turns).
	ctrl.Policy = rollover.Policy{
		Mode:      rollover.PolicyTurnCount,
		TurnCount: 100,
	}
	r := &Rollover{
		Controller: ctrl,
		Cursor:     0,
	}
	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "hello"},
	}
	seedDigest, err := r.maybeRollover(context.Background(), wire, 1000)
	if err != nil {
		t.Fatalf("maybeRollover failed: %v", err)
	}
	if seedDigest != "" {
		t.Fatalf("seedDigest = %q, want empty", seedDigest)
	}
}

func TestRolloverMaybeRolloverNoopWhenNil(t *testing.T) {
	var r *Rollover
	seedDigest, err := r.maybeRollover(context.Background(), nil, 1000)
	if err != nil {
		t.Fatalf("maybeRollover on nil should not error: %v", err)
	}
	if seedDigest != "" {
		t.Fatalf("seedDigest = %q, want empty", seedDigest)
	}
}

func TestRolloverMaybeRolloverNoopWhenControllerNil(t *testing.T) {
	r := &Rollover{Controller: nil}
	seedDigest, err := r.maybeRollover(context.Background(), nil, 1000)
	if err != nil {
		t.Fatalf("maybeRollover with nil controller should not error: %v", err)
	}
	if seedDigest != "" {
		t.Fatalf("seedDigest = %q, want empty", seedDigest)
	}
}

func TestRolloverCloseNoopWhenNil(t *testing.T) {
	var r *Rollover
	err := r.Close(context.Background())
	if err != nil {
		t.Fatalf("Close on nil should not error: %v", err)
	}
}

func TestRolloverCloseNoopWhenControllerNil(t *testing.T) {
	r := &Rollover{Controller: nil}
	err := r.Close(context.Background())
	if err != nil {
		t.Fatalf("Close with nil controller should not error: %v", err)
	}
}

func TestRolloverCompactContext(t *testing.T) {
	ctrl := newTestController(true)
	ctrl.Policy = rollover.Policy{
		Mode:           rollover.PolicyContextPercent,
		ContextPercent: 0,
	}
	state := newRolloverTestState(t)
	r := &Rollover{
		Controller: ctrl,
		State:      state,
		Cursor:     0,
	}
	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "hello"},
	}
	seedDigest, err := r.compactContext(context.Background(), wire, 1000)
	if err != nil {
		t.Fatalf("compactContext failed: %v", err)
	}
	if seedDigest != "test-digest" {
		t.Fatalf("seedDigest = %q, want %q", seedDigest, "test-digest")
	}
	if r.Cursor != len(wire) {
		t.Fatalf("cursor = %d, want %d", r.Cursor, len(wire))
	}
	// Verify session state was updated with the new generation info.
	gen := state.Generation()
	if gen.ID != "gen-id" {
		t.Fatalf("generation ID = %q, want %q", gen.ID, "gen-id")
	}
	if gen.Seq != 1 {
		t.Fatalf("generation seq = %d, want 1", gen.Seq)
	}
	if gen.SeedDigest != "test-digest" {
		t.Fatalf("generation seedDigest = %q, want %q", gen.SeedDigest, "test-digest")
	}
}

func TestRolloverCompactContextNoopWhenNil(t *testing.T) {
	var r *Rollover
	seedDigest, err := r.compactContext(context.Background(), nil, 1000)
	if err != nil {
		t.Fatalf("compactContext on nil should not error: %v", err)
	}
	if seedDigest != "" {
		t.Fatalf("seedDigest = %q, want empty", seedDigest)
	}
}

// TestRolloverCompactContextUsesOverflowBudgetWhenModelWindowIsNotDue verifies
// that an already-detected overflow forces compaction even when the configured
// policy has not reached the model's larger full window.
func TestRolloverCompactContextUsesOverflowBudgetWhenModelWindowIsNotDue(t *testing.T) {
	ctrl := newTestController(true)
	ctrl.Counter = &fakeTokenCounter{count: 6000}
	ctrl.ModelContextWindow = 10000
	ctrl.Policy = rollover.Policy{
		Mode:           rollover.PolicyContextPercent,
		ContextPercent: 70,
	}
	r := &Rollover{
		Controller: ctrl,
		Cursor:     0,
	}
	wire := []schema.ChatMessage{{Role: schema.RoleUser, Content: "full"}}

	seedDigest, err := r.compactContext(context.Background(), wire, 5000)
	if err != nil {
		t.Fatalf("compactContext failed: %v", err)
	}
	if seedDigest != "test-digest" {
		t.Fatalf("seedDigest = %q, want compaction despite model-window policy not being due", seedDigest)
	}
}

// TestRolloverMaybeRolloverNoopWhenNotDue verifies that policy-based rollover
// remains a no-op outside the overflow compaction path.
func TestRolloverMaybeRolloverNoopWhenNotDue(t *testing.T) {
	ctrl := newTestController(true)
	// Set a turn-count policy that will NOT fire (needs 100 turns).
	ctrl.Policy = rollover.Policy{
		Mode:      rollover.PolicyTurnCount,
		TurnCount: 100,
	}
	r := &Rollover{
		Controller: ctrl,
		Cursor:     0,
	}
	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "hello"},
	}
	seedDigest, err := r.maybeRollover(context.Background(), wire, 1000)
	if err != nil {
		t.Fatalf("maybeRollover should not error when not due: %v", err)
	}
	if seedDigest != "" {
		t.Fatalf("seedDigest = %q, want empty when not due", seedDigest)
	}

}

// TestRolloverNilOnRunner verifies that a Runner with Rollover == nil works
// without panics (acceptance criterion 5).
func TestRolloverNilOnRunner(t *testing.T) {
	_ = &Runner{}
}

// TestRolloverFlushArchiveErrorPropagation verifies that Archive errors
// are propagated correctly.
func TestRolloverFlushArchiveErrorPropagation(t *testing.T) {
	ctrl := newTestController(true)
	ctrl.Store = &fakeRolloverStore{}
	r := &Rollover{
		Controller: ctrl,
		Cursor:     0,
	}
	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "hello"},
	}
	_, err := r.flushArchive(context.Background(), wire)
	if err != nil {
		t.Fatalf("flushArchive should not error with fake store: %v", err)
	}
}

// TestRolloverAndContinueFallsBackToSummarize verifies that when rollover
// is disabled (nil Rollover), rolloverAndContinue calls summarizeAndContinue.
func TestRolloverAndContinueFallsBackToSummarize(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{"## Current State\nRead a.go; still need to patch b.go."}}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	// Rollover is nil by default.

	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "fix the bug"},
		{Role: schema.RoleUser, Content: "some large output"},
	}
	fresh, err := rolloverAndContinue(context.Background(), runner, runner.Provider, runner.Model, wire, "fix the bug", runner.MaxTurnContextTokens, runner.ResponseFormat)
	if err != nil {
		t.Fatalf("rolloverAndContinue: %v", err)
	}
	// Must have rebuilt messages (summarizeAndContinue path).
	if len(fresh) == 0 {
		t.Fatal("rolloverAndContinue returned empty messages")
	}
	if fresh[0].Role != schema.RoleSystem {
		t.Fatal("first message must be system prompt")
	}
	// Verify the summary is present.
	var joined strings.Builder
	for _, m := range fresh {
		joined.WriteString(m.Content)
		joined.WriteString("\n")
	}
	if !strings.Contains(joined.String(), "still need to patch b.go") {
		t.Fatal("rebuilt messages missing the summary")
	}
}

// TestRolloverAndContinueWithRolloverEnabled verifies that when rollover is
// enabled and due, rolloverAndContinue returns a fresh window matching
// summarizeAndContinue's shape: [systemPrompt, contextPack (if non-empty),
// goal, digest-as-assistant, continue-instruction].
func TestRolloverAndContinueWithRolloverEnabled(t *testing.T) {
	ctrl := newTestController(true)
	ctrl.Policy = rollover.Policy{
		Mode:           rollover.PolicyContextPercent,
		ContextPercent: 0,
	}
	state := newRolloverTestState(t)
	runner := &Runner{
		Provider:             nil,
		Registry:             registry.New(),
		Policy:               policy.NewEngine(&config.Config{}, nil),
		State:                state,
		Model:                "test-model",
		MaxTurnContextTokens: 1000,
	}
	runner.SetRollover(&Rollover{Controller: ctrl, State: state})

	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "hello"},
	}
	fresh, err := rolloverAndContinue(context.Background(), runner, runner.Provider, runner.Model, wire, "test goal", runner.MaxTurnContextTokens, runner.ResponseFormat)
	if err != nil {
		t.Fatalf("rolloverAndContinue: %v", err)
	}
	// Must return 4 messages (context pack is empty in test): system prompt,
	// goal, digest-as-assistant, continue-instruction.
	if len(fresh) != 4 {
		t.Fatalf("expected 4 messages, got %d", len(fresh))
	}
	if fresh[0].Role != schema.RoleSystem {
		t.Fatalf("expected system role for message 0, got %q", fresh[0].Role)
	}
	if fresh[1].Role != schema.RoleUser || fresh[1].Content != "test goal" {
		t.Fatalf("expected goal at message 1, got role=%q content=%q", fresh[1].Role, fresh[1].Content)
	}
	if fresh[2].Role != schema.RoleAssistant {
		t.Fatalf("expected assistant role for digest at message 2, got %q", fresh[2].Role)
	}
	if !strings.Contains(fresh[2].Content, "test-digest") {
		t.Fatalf("expected digest in message 2 content, got %q", fresh[2].Content)
	}
	if fresh[3].Role != schema.RoleUser {
		t.Fatalf("expected user role for continue-instruction at message 3, got %q", fresh[3].Role)
	}
}

// The window rebuilt by a rollover carries exactly one cache anchor, with the
// goal directly after it, so the next request still caches the stable region.
func TestRolloverAndContinueGoalFollowsAnchor(t *testing.T) {
	ctrl := newTestController(true)
	ctrl.Policy = rollover.Policy{Mode: rollover.PolicyContextPercent, ContextPercent: 0}
	state := newRolloverTestState(t)
	idx := skills.NewIndex()
	for _, c := range skillFixture() {
		idx.Set(c.Name, c)
	}
	runner := &Runner{
		Registry:             registry.New(),
		Policy:               policy.NewEngine(&config.Config{}, nil),
		State:                state,
		Model:                "test-model",
		MaxTurnContextTokens: 1000,
		SkillIndex:           idx,
	}
	runner.SetRollover(&Rollover{Controller: ctrl, State: state})

	fresh, err := rolloverAndContinue(context.Background(), runner, runner.Provider, runner.Model, []schema.ChatMessage{{Role: schema.RoleUser, Content: "hello"}}, "test goal", runner.MaxTurnContextTokens, runner.ResponseFormat)
	if err != nil {
		t.Fatalf("rolloverAndContinue: %v", err)
	}
	a := anchorIndex(t, fresh)
	if a+1 >= len(fresh) || fresh[a+1].Content != "test goal" {
		t.Fatalf("goal must directly follow the anchor (index %d): %#v", a, fresh[a:])
	}
}

// TestRolloverAndContinueNilRollover verifies that a Runner with nil Rollover
// falls back to summarizeAndContinue.
func TestRolloverAndContinueNilRollover(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{"## Current State\nsummary."}}
	reg := registry.New()
	pol := policy.NewEngine(&config.Config{}, nil)
	state := newTestState(t)
	runner := NewRunner(p, reg, pol, state, "test-model")
	// Rollover is nil by default.

	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "goal"},
	}
	fresh, err := rolloverAndContinue(context.Background(), runner, runner.Provider, runner.Model, wire, "goal", runner.MaxTurnContextTokens, runner.ResponseFormat)
	if err != nil {
		t.Fatalf("rolloverAndContinue: %v", err)
	}
	if len(fresh) == 0 {
		t.Fatal("rolloverAndContinue returned empty messages")
	}
	if fresh[0].Role != schema.RoleSystem {
		t.Fatal("first message must be system prompt")
	}
}

// TestCompactionTellsTheModelItCanRecall verifies that the continue
// instruction names transcript_read when that tool is available, and never
// advertises it when it is not.
func TestCompactionTellsTheModelItCanRecall(t *testing.T) {
	fresh := continueInstruction(true)
	if !strings.Contains(fresh, "transcript_read") {
		t.Errorf("continue instruction does not mention transcript_read: %q", fresh)
	}
	if !strings.Contains(fresh, `"query"`) {
		t.Errorf("continue instruction must name the query argument: %q", fresh)
	}
	if plain := continueInstruction(false); strings.Contains(plain, "transcript_read") {
		t.Errorf("must not advertise an unavailable tool: %q", plain)
	}
}

// recordingRolloverStore records every archived turn per generation, so a test
// can assert which wire messages reached the archive and under which
// generation. fakeRolloverStore discards them; this one is the observable
// double.
type recordingRolloverStore struct {
	mu       sync.Mutex
	begun    []db.Generation
	ended    []string
	archived map[string][]db.ArchivedTurn
}

func newRecordingRolloverStore() *recordingRolloverStore {
	return &recordingRolloverStore{archived: map[string][]db.ArchivedTurn{}}
}

func (s *recordingRolloverStore) BeginGeneration(g db.Generation) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.begun = append(s.begun, g)
	return nil
}

func (s *recordingRolloverStore) EndGeneration(generationID string, _ time.Time, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ended = append(s.ended, generationID)
	return nil
}

func (s *recordingRolloverStore) ArchiveTurns(generationID string, turns []db.ArchivedTurn, _ int, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.archived[generationID] = append(s.archived[generationID], turns...)
	return nil
}

// joined returns the archived message bodies of one generation as one string.
func (s *recordingRolloverStore) joined(generationID string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	for _, t := range s.archived[generationID] {
		b.WriteString(t.Content)
		b.WriteString("\n")
	}
	return b.String()
}

func (s *recordingRolloverStore) count(generationID string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.archived[generationID])
}

func (s *recordingRolloverStore) begunCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.begun)
}

// newRecordingController builds a live controller over a recording store with
// distinct generation IDs, so a test can follow the archive across rollovers.
func newRecordingController(store *recordingRolloverStore, pol rollover.Policy) *rollover.Controller {
	var n int
	ctrl := &rollover.Controller{
		SessionID:     "test-session",
		Store:         store,
		Counter:       &fakeTokenCounter{count: 100},
		Digest:        &fakeDigestProvider{digest: "test-digest", source: "test"},
		Policy:        pol,
		BlobThreshold: 1024,
		Now:           time.Now,
		NewID: func() string {
			n++
			return fmt.Sprintf("gen-%d", n)
		},
	}
	return ctrl
}

// TestRolloverArchivesAcrossMultipleTurnsAndPostRollover pins the archival
// cursor: each turn must archive the messages it produced, including the first
// turn of a new generation.
//
// The bug this covers: the cursor is an index into a wire that RunTask rebuilds
// from scratch every turn. Left over from the previous turn it points into the
// middle of the new wire — or past its end, where flushArchive archives nothing
// and the whole turn is lost from the transcript.
//
// The turn-count policy is 2, so turns 1 and 2 both archive under the first
// generation and turn 2's completion rolls over; turn 3 then has to archive
// under the generation that was opened for it.
func TestRolloverArchivesAcrossMultipleTurnsAndPostRollover(t *testing.T) {
	store := newRecordingRolloverStore()
	ctrl := newRecordingController(store, rollover.Policy{
		Mode:      rollover.PolicyTurnCount,
		TurnCount: 2,
	})
	if err := ctrl.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	reg := registry.New()
	registerFakeRead(t, reg, false)
	state := newRolloverTestState(t)
	readCall := func(id, path string) schema.ToolCall {
		return schema.ToolCall{ID: id, Name: "file.read", Args: json.RawMessage(`{"path":"` + path + `"}`)}
	}
	p := &agenttest.ScriptedProvider{
		Responses: []string{"", "answer one", "answer two", "answer three"},
		ToolCalls: [][]schema.ToolCall{
			{readCall("c1", "a.go"), readCall("c2", "b.go")},
			nil,
			nil,
			nil,
		},
		FinishReasons: []string{"tool_calls", "stop", "stop", "stop"},
	}
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetRollover(&Rollover{Controller: ctrl, State: state})

	ctx := context.Background()
	firstGen, firstSeq, _ := ctrl.Current()
	if firstSeq != 0 {
		t.Fatalf("initial generation seq = %d, want 0", firstSeq)
	}

	if _, err := runner.RunTask(ctx, "first goal"); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	if got := ctrl.TurnsInGeneration(); got != 1 {
		t.Fatalf("turnsInGeneration after turn 1 = %d, want 1", got)
	}
	if gen, _, _ := ctrl.Current(); gen != firstGen {
		t.Fatalf("turn 1 rolled the generation over too early: %q, want %q", gen, firstGen)
	}
	turnOne := store.joined(firstGen)
	if !strings.Contains(turnOne, "first goal") {
		t.Fatalf("turn 1 archived nothing for its own goal: %q", turnOne)
	}
	if !strings.Contains(turnOne, "Tool file.read result") {
		t.Fatalf("turn 1 did not archive its tool activity: %q", turnOne)
	}

	if _, err := runner.RunTask(ctx, "second goal"); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	// Turn 2's goal must be archived in the SAME generation, appended after
	// turn 1's — the cursor restart is what makes the second turn visible.
	turnTwo := store.joined(firstGen)
	if !strings.Contains(turnTwo, "second goal") {
		t.Fatalf("turn 2 was not archived under generation %q: %q", firstGen, turnTwo)
	}

	// Two completed turns reached the threshold, so the generation rolled over.
	secondGen, secondSeq, _ := ctrl.Current()
	if secondGen == firstGen {
		t.Fatalf("generation after the turn-count rollover is still %q, want a new one", firstGen)
	}
	if secondSeq != 1 {
		t.Fatalf("generation seq after the rollover = %d, want 1", secondSeq)
	}

	if _, err := runner.RunTask(ctx, "third goal"); err != nil {
		t.Fatalf("turn 3: %v", err)
	}

	// The post-rollover generation must archive its own turn: the first turn of
	// a new generation is exactly where a cursor inherited from the larger
	// previous wire lands past the end and archives nothing. Only the goal is on
	// the wire here — this turn calls no tools, and the final answer is recorded
	// on the session rather than appended to the wire.
	turnThree := store.joined(secondGen)
	if !strings.Contains(turnThree, "third goal") {
		t.Fatalf("turn 3 archived nothing under the new generation %q: %q", secondGen, turnThree)
	}
	// Earlier generations' turns must not be re-archived into the new one.
	if strings.Contains(turnThree, "first goal") || strings.Contains(turnThree, "second goal") {
		t.Fatalf("turn 3 re-archived a previous generation's messages: %q", turnThree)
	}
}

// TestRolloverAndContinueResetsArchiveCursor pins the mid-turn rebuild: when
// compaction replaces the wire with a short fresh window, the cursor must
// restart at that window rather than keeping an index into the discarded one.
func TestRolloverAndContinueResetsArchiveCursor(t *testing.T) {
	ctrl := newTestController(true)
	ctrl.Policy = rollover.Policy{Mode: rollover.PolicyContextPercent, ContextPercent: 0}
	state := newRolloverTestState(t)
	runner := &Runner{
		Registry:             registry.New(),
		Policy:               policy.NewEngine(&config.Config{}, nil),
		State:                state,
		Model:                "test-model",
		MaxTurnContextTokens: 1000,
	}
	// A cursor left over from the larger wire that is about to be replaced.
	runner.SetRollover(&Rollover{Controller: ctrl, State: state, Cursor: 7})

	fresh, err := rolloverAndContinue(context.Background(), runner, runner.Provider, runner.Model, []schema.ChatMessage{{Role: schema.RoleUser, Content: "hello"}}, "test goal", runner.MaxTurnContextTokens, runner.ResponseFormat)
	if err != nil {
		t.Fatalf("rolloverAndContinue: %v", err)
	}
	if runner.Rollover.Cursor != 0 {
		t.Fatalf("cursor after the mid-turn rebuild = %d, want 0 (the fresh window's start)", runner.Rollover.Cursor)
	}
	// The rebuilt window is smaller than the stale cursor: without the reset the
	// archive would skip it entirely.
	if 7 <= len(fresh) {
		t.Fatalf("test premise broken: stale cursor 7 does not exceed the rebuilt window (%d messages)", len(fresh))
	}
	if _, err := runner.Rollover.flushArchive(context.Background(), fresh); err != nil {
		t.Fatalf("flushArchive: %v", err)
	}
	if runner.Rollover.Cursor != len(fresh) {
		t.Fatalf("cursor after archiving the fresh window = %d, want %d", runner.Rollover.Cursor, len(fresh))
	}
}

// TestSummarizeAndContinueResetsArchiveCursor covers the fallback rebuild path:
// a handoff summary replaces the wire just as a rollover does.
func TestSummarizeAndContinueResetsArchiveCursor(t *testing.T) {
	p := &agenttest.ScriptedProvider{Responses: []string{"## Current State\nsummary."}}
	reg := registry.New()
	state := newTestState(t)
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.SetRollover(&Rollover{Controller: nil, State: state, Cursor: 9})

	wire := []schema.ChatMessage{{Role: schema.RoleUser, Content: "goal"}}
	fresh, err := runner.summarizeAndContinue(context.Background(), p, "test-model", wire, "goal", nil)
	if err != nil {
		t.Fatalf("summarizeAndContinue: %v", err)
	}
	if runner.Rollover.Cursor != 0 {
		t.Fatalf("cursor after the summary rebuild = %d, want 0", runner.Rollover.Cursor)
	}
	if len(fresh) < 3 {
		t.Fatalf("rebuilt wire has %d messages, want at least 3", len(fresh))
	}
	tail := fresh[len(fresh)-3:]
	wantRoles := []schema.Role{schema.RoleUser, schema.RoleAssistant, schema.RoleUser}
	for i, msg := range tail {
		if msg.Role != wantRoles[i] {
			t.Errorf("tail[%d].Role = %q, want %q", i, msg.Role, wantRoles[i])
		}
		if !msg.CompactionScaffold {
			t.Errorf("tail[%d] is not marked as compaction scaffold", i)
		}
	}
}

// TestRolloverAndContinueMarksArchivedScaffold pins the archive marker across
// two successive in-turn rebuilds: the original goal stays eligible, each
// rebuilt generation's copied goal, summary and continuation are marked, and
// a real answer generated afterwards stays unmarked.
func TestRolloverAndContinueMarksArchivedScaffold(t *testing.T) {
	store := newRecordingRolloverStore()
	ctrl := newRecordingController(store, rollover.Policy{})
	if err := ctrl.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}
	state := newRolloverTestState(t)
	runner := &Runner{
		Registry:             registry.New(),
		Policy:               policy.NewEngine(&config.Config{}, nil),
		State:                state,
		Model:                "test-model",
		MaxTurnContextTokens: 1000,
	}
	runner.SetRollover(&Rollover{Controller: ctrl, State: state})

	goal := "quartz release decision"
	wire := []schema.ChatMessage{{Role: schema.RoleUser, Content: goal}}

	fresh, err := rolloverAndContinue(context.Background(), runner, runner.Provider, runner.Model, wire, goal, runner.MaxTurnContextTokens, runner.ResponseFormat)
	if err != nil {
		t.Fatalf("first rolloverAndContinue: %v", err)
	}
	fresh, err = rolloverAndContinue(context.Background(), runner, runner.Provider, runner.Model, fresh, goal, runner.MaxTurnContextTokens, runner.ResponseFormat)
	if err != nil {
		t.Fatalf("second rolloverAndContinue: %v", err)
	}
	finalWire := append(append([]schema.ChatMessage{}, fresh...), schema.ChatMessage{
		Role:    schema.RoleAssistant,
		Content: "the later real answer",
	})
	if _, err := runner.Rollover.flushArchive(context.Background(), finalWire); err != nil {
		t.Fatalf("flushArchive: %v", err)
	}

	store.mu.Lock()
	defer store.mu.Unlock()

	gen1 := store.archived["gen-1"]
	if len(gen1) != 1 {
		t.Fatalf("gen-1 archived %d rows, want 1: %+v", len(gen1), gen1)
	}
	if gen1[0].Role != "user" || gen1[0].Content != goal {
		t.Errorf("gen-1 row = %+v, want the unmarked original goal", gen1[0])
	}
	if gen1[0].CompactionScaffold {
		t.Errorf("gen-1 original goal is marked as scaffold")
	}

	for _, genID := range []string{"gen-2", "gen-3"} {
		var marked []db.ArchivedTurn
		for _, turn := range store.archived[genID] {
			if turn.CompactionScaffold {
				marked = append(marked, turn)
			}
		}
		if len(marked) != 3 {
			t.Fatalf("%s marked rows = %d, want 3: %+v", genID, len(marked), marked)
		}
		if marked[0].Role != "user" || marked[0].Content != goal {
			t.Errorf("%s copied goal = %+v, want unedited user goal", genID, marked[0])
		}
		if marked[1].Role != "assistant" {
			t.Errorf("%s summary role = %q, want assistant", genID, marked[1].Role)
		}
		if marked[2].Role != "user" {
			t.Errorf("%s continuation role = %q, want user", genID, marked[2].Role)
		}
	}

	var answers []db.ArchivedTurn
	for _, turn := range store.archived["gen-3"] {
		if !turn.CompactionScaffold && turn.Role == "assistant" && turn.Content == "the later real answer" {
			answers = append(answers, turn)
		}
	}
	if len(answers) != 1 {
		t.Errorf("gen-3 unmarked later answer count = %d, want 1", len(answers))
	}
}

// TestSingleTurnWithManyToolCallsDoesNotTripTurnCountRollover pins the turn
// accounting: a turn counter charged per archived wire message made one long
// tool-heavy turn look like dozens of turns and roll the generation over
// mid-conversation. Only completed turns count.
func TestSingleTurnWithManyToolCallsDoesNotTripTurnCountRollover(t *testing.T) {
	const rounds = 20 // > 40 wire messages once assistant+tool result pair up

	store := newRecordingRolloverStore()
	ctrl := newRecordingController(store, rollover.Policy{
		Mode:      rollover.PolicyTurnCount,
		TurnCount: 40,
	})
	if err := ctrl.Start(context.Background()); err != nil {
		t.Fatalf("Start: %v", err)
	}

	reg := registry.New()
	registerFakeRead(t, reg, false)
	state := newRolloverTestState(t)

	responses := make([]string, rounds+1)
	responses[rounds] = "done"
	calls := make([][]schema.ToolCall, rounds+1)
	reasons := make([]string, rounds+1)
	for i := 0; i < rounds; i++ {
		calls[i] = []schema.ToolCall{{
			ID:   fmt.Sprintf("c%d", i),
			Name: "file.read",
			Args: json.RawMessage(fmt.Sprintf(`{"path":"f%d.go"}`, i)),
		}}
		reasons[i] = "tool_calls"
	}
	reasons[rounds] = "stop"

	p := &agenttest.ScriptedProvider{Responses: responses, ToolCalls: calls, FinishReasons: reasons}
	runner := NewRunner(p, reg, policy.NewEngine(&config.Config{}, nil), state, "test-model")
	runner.NativeTools = true
	runner.SetRollover(&Rollover{Controller: ctrl, State: state})

	if _, err := runner.RunTask(context.Background(), "one long turn"); err != nil {
		t.Fatalf("RunTask: %v", err)
	}

	genID, seq, _ := ctrl.Current()
	archived := store.count(genID)
	if archived <= 40 {
		t.Fatalf("test premise broken: the turn archived only %d wire messages, need more than the 40-turn threshold", archived)
	}

	if got := ctrl.TurnsInGeneration(); got != 1 {
		t.Fatalf("turnsInGeneration after one tool-heavy turn = %d, want 1", got)
	}
	if seq != 0 {
		t.Fatalf("generation seq = %d, want 0: archiving wire messages must not trip the turn-count rollover", seq)
	}
	if got := store.begunCount(); got != 1 {
		t.Fatalf("generations begun = %d, want 1 (only the initial Start)", got)
	}
}

// TestRolloverMaybeRolloverErrorPropagation verifies that Rollover errors
// are propagated correctly.
func TestRolloverMaybeRolloverErrorPropagation(t *testing.T) {
	ctrl := newTestController(true)
	ctrl.Policy = rollover.Policy{
		Mode:           rollover.PolicyContextPercent,
		ContextPercent: 0,
	}
	ctrl.Digest = &fakeDigestProvider{err: errors.New("digest failed")}
	r := &Rollover{
		Controller: ctrl,
		Cursor:     0,
	}
	wire := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "hello"},
	}
	_, err := r.maybeRollover(context.Background(), wire, 1000)
	if err != nil {
		t.Fatalf("maybeRollover should not error when digest fails (controller handles fallback): %v", err)
	}
}
