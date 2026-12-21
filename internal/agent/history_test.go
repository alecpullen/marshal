package agent

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

// TestBuildHistory_TieredAging covers the rules from Task 6/C of the
// context-management plan: 10 turns of ~2000-token assistant answers
// under a 6000-token budget. All 10 user messages must survive (rule
// 1), the oldest assistant answers must be stubs (rule 3), and the
// newest 4 exchanges stay full (rule 2).
func TestBuildHistory_TieredAging(t *testing.T) {
	big := strings.Repeat("x ", 4000) // ~8000 chars ~2000 tokens each
	prior := make([]session.Message, 0, 20)
	for i := 0; i < 10; i++ {
		prior = append(prior,
			session.Message{Role: session.RoleUser, Content: fmt.Sprintf("user-%d", i), ContentType: session.ContentTypePlain},
			session.Message{Role: session.RoleAssistant, Content: big, ContentType: session.ContentTypeMarkdown, Final: true},
		)
	}
	msgs := buildHistoryMessages(prior, 6000, session.GenerationInfo{}, nil, "")
	// Rule (1): all 10 user messages survive.
	userCount := 0
	for _, m := range msgs {
		if m.Role == schema.RoleUser {
			userCount++
		}
	}
	if userCount != 10 {
		t.Fatalf("kept %d user messages, want 10 (rule 1)", userCount)
	}
	// Rule (3): the oldest assistant answer is a stub, not full text.
	stubs := 0
	for _, m := range msgs {
		if m.Role == schema.RoleAssistant && strings.HasPrefix(m.Content, "[older assistant answer") {
			stubs++
		}
	}
	if stubs < 1 {
		t.Fatalf("expected at least one stub (oldest assistant), got %d", stubs)
	}
}

func TestTierSelectPinPassUsesDeltaCost(t *testing.T) {
	// Exchange 1 is the newest (pinned) and gets DROPPED in the first
	// pass because its full cost (8000) and stub cost (4075) both exceed
	// the remaining budget after exchange 0. Its user message is large
	// (4000 chars), so the pin-pass upgrade drop->full costs only the
	// assistant delta (4000), which the remaining budget CAN afford.
	//
	// Setup:
	//   exchange 0: user "u0" (2) + assistant 4000  -> full = 4002
	//   exchange 1: user 4000 + assistant 4000      -> full = 8000, stub = 4075
	//   budget = 8050
	// First pass: exchange 0 full, remaining = 8050-4002 = 4048.
	//   exchange 1: remaining 4048 < stub 4075 -> dropped (consumes 0).
	// Pin pass (pinned=2): exchange 1 cur=drop, curCost=4000, full=8000,
	//   delta=4000. remaining 4048 >= 4000 -> upgrade to full.
	// With the old full-cost check (remaining >= full=8000): 4048 < 8000,
	//   so exchange 1 stays dropped (bug). With delta-cost: upgrade!
	assistant := strings.Repeat("x", 4000)
	bigUser := strings.Repeat("u", 4000)
	budget := 8050

	exchanges := []exchange{
		{start: 0, end: 2}, // user + assistant
		{start: 2, end: 4},
	}
	cands := []candEntry{
		{kind: "user", content: "u0"},
		{kind: "assistant-full", content: assistant},
		{kind: "user", content: bigUser},
		{kind: "assistant-full", content: assistant},
	}

	levels := tierSelect(exchanges, cands, budget)

	// Exchange 0 should be full (first pass).
	if levels[0] != tieredFull {
		t.Fatalf("exchange 0: want full, got %d", levels[0])
	}
	// Exchange 1 should be full via the pin-pass delta upgrade. With the
	// old full-cost check it would stay dropped.
	if levels[1] != tieredFull {
		t.Fatalf("exchange 1: want full (delta-cost upgrade), got %d", levels[1])
	}
}

func TestBuildHistoryMessagesKeepsUserAndFinalAssistantTurns(t *testing.T) {
	prior := []session.Message{
		{Role: session.RoleUser, Content: "first question", ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "thinking aloud", ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "first answer", ContentType: session.ContentTypeMarkdown, Final: true},
		{Role: session.RoleSystem, Content: "Agent stopped: ...", ContentType: session.ContentTypePlain},
	}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, session.GenerationInfo{}, nil, "")
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2 (user turn + final answer): %+v", len(msgs), msgs)
	}
	if msgs[0].Role != schema.RoleUser || msgs[0].Content != "first question" {
		t.Fatalf("msgs[0] = %+v", msgs[0])
	}
	if msgs[1].Role != schema.RoleAssistant || msgs[1].Content != "first answer" {
		t.Fatalf("msgs[1] = %+v", msgs[1])
	}
}

func TestBuildHistoryMessagesAnnotatesToolBackedAnswers(t *testing.T) {
	prior := []session.Message{
		{Role: session.RoleUser, Content: "fix the bug", ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "Done, fixed it.", ContentType: session.ContentTypeMarkdown, Final: true, ToolCallCount: 3},
	}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, session.GenerationInfo{}, nil, "")
	if len(msgs) != 3 {
		t.Fatalf("got %d messages, want 3 (user turn + tool-activity note + final answer): %+v", len(msgs), msgs)
	}
	if msgs[0].Role != schema.RoleUser {
		t.Fatalf("msgs[0] = %+v, want the user turn", msgs[0])
	}
	if msgs[1].Role != schema.RoleSystem || !strings.Contains(msgs[1].Content, "3 tool call") {
		t.Fatalf("msgs[1] = %+v, want a system note mentioning 3 tool calls", msgs[1])
	}
	if msgs[2].Role != schema.RoleAssistant || msgs[2].Content != "Done, fixed it." {
		t.Fatalf("msgs[2] = %+v, want the unmodified final answer", msgs[2])
	}
}

func TestBuildHistoryMessagesDropsOldestBeyondBudget(t *testing.T) {
	long := strings.Repeat("w ", 4000) // ~2000 tokens at 4 chars/token
	prior := []session.Message{
		{Role: session.RoleUser, Content: "old " + long, ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "old answer " + long, ContentType: session.ContentTypeMarkdown, Final: true},
		{Role: session.RoleUser, Content: "recent question", ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "recent answer", ContentType: session.ContentTypeMarkdown, Final: true},
	}
	msgs := buildHistoryMessages(prior, 100, session.GenerationInfo{}, nil, "") // tiny budget: only the recent pair fits
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want the 2 most recent: %+v", len(msgs), msgs)
	}
	if msgs[0].Content != "recent question" || msgs[1].Content != "recent answer" {
		t.Fatalf("kept the wrong turns: %+v", msgs)
	}
}

func TestBuildHistoryMessagesReplaysAgentRunContent(t *testing.T) {
	prior := []session.Message{
		{Role: session.RoleUser, Content: "review this", ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "Done.", ContentType: session.ContentTypeMarkdown, Final: true, ToolCallCount: 1, DBID: 7},
	}
	audits := map[int64][]db.ToolAuditEntry{
		7: {
			{Seq: 1, Tool: "agent.run", Summary: "review", Ok: true, Tokens: 120, Content: "Looks good."},
		},
	}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, session.GenerationInfo{}, audits, "")
	if len(msgs) != 4 {
		t.Fatalf("got %d messages, want 4 (user + ledger + report + answer): %+v", len(msgs), msgs)
	}
	if msgs[0].Role != schema.RoleUser {
		t.Fatalf("msgs[0] = %+v, want user", msgs[0])
	}
	if msgs[1].Role != schema.RoleSystem || !strings.Contains(msgs[1].Content, "tool activity") {
		t.Fatalf("msgs[1] = %+v, want ledger line", msgs[1])
	}
	if msgs[2].Role != schema.RoleSystem || !strings.Contains(msgs[2].Content, "Subagent report (review): Looks good.") {
		t.Fatalf("msgs[2] = %+v, want subagent report", msgs[2])
	}
	if msgs[3].Role != schema.RoleAssistant || msgs[3].Content != "Done." {
		t.Fatalf("msgs[3] = %+v, want assistant answer", msgs[3])
	}
}

func TestBuildHistoryMessagesAgentRunWithoutContentOmitsReport(t *testing.T) {
	prior := []session.Message{
		{Role: session.RoleUser, Content: "review this", ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "Done.", ContentType: session.ContentTypeMarkdown, Final: true, ToolCallCount: 1, DBID: 7},
	}
	audits := map[int64][]db.ToolAuditEntry{
		7: {
			{Seq: 1, Tool: "agent.run", Summary: "review", Ok: true, Tokens: 120},
		},
	}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, session.GenerationInfo{}, audits, "")
	if len(msgs) != 3 {
		t.Fatalf("got %d messages, want 3 (user + ledger + answer): %+v", len(msgs), msgs)
	}
}

func TestBuildHistoryMessagesFiltersByGenerationBoundary(t *testing.T) {
	prior := []session.Message{
		{ID: 1, Role: session.RoleUser, Content: "pre-boundary question", ContentType: session.ContentTypePlain},
		{ID: 2, Role: session.RoleAssistant, Content: "pre-boundary answer", ContentType: session.ContentTypeMarkdown, Final: true},
		{ID: 3, Role: session.RoleUser, Content: "post-boundary question", ContentType: session.ContentTypePlain},
		{ID: 4, Role: session.RoleAssistant, Content: "post-boundary answer", ContentType: session.ContentTypeMarkdown, Final: true},
	}
	genInfo := session.GenerationInfo{ID: "gen-2", Seq: 2, SeedDigest: "summary of gen-1", StartMsgID: 2}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, genInfo, nil, "")
	// Expect: seed digest system message + post-boundary user + post-boundary answer = 3
	if len(msgs) != 3 {
		t.Fatalf("got %d messages, want 3 (seed digest + post-boundary user + post-boundary answer): %+v", len(msgs), msgs)
	}
	if msgs[0].Role != schema.RoleSystem || !strings.Contains(msgs[0].Content, "summary of gen-1") {
		t.Fatalf("msgs[0] should be seed digest system message, got: %+v", msgs[0])
	}
	if msgs[1].Role != schema.RoleUser || msgs[1].Content != "post-boundary question" {
		t.Fatalf("msgs[1] = %+v", msgs[1])
	}
	if msgs[2].Role != schema.RoleAssistant || msgs[2].Content != "post-boundary answer" {
		t.Fatalf("msgs[2] = %+v", msgs[2])
	}
}

func TestBuildHistoryMessagesBoundaryWithoutDigestSkipsPrepend(t *testing.T) {
	prior := []session.Message{
		{ID: 1, Role: session.RoleUser, Content: "pre", ContentType: session.ContentTypePlain},
		{ID: 2, Role: session.RoleUser, Content: "post", ContentType: session.ContentTypePlain},
	}
	genInfo := session.GenerationInfo{ID: "gen-2", Seq: 2, SeedDigest: "", StartMsgID: 1}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, genInfo, nil, "")
	if len(msgs) != 1 {
		t.Fatalf("got %d messages, want 1 (post-boundary only, no digest prepended): %+v", len(msgs), msgs)
	}
	if msgs[0].Content != "post" {
		t.Fatalf("msgs[0] = %+v, want post-boundary message", msgs[0])
	}
}

func TestBuildHistoryMessagesZeroBoundaryReplaysAll(t *testing.T) {
	prior := []session.Message{
		{ID: 1, Role: session.RoleUser, Content: "first", ContentType: session.ContentTypePlain},
		{ID: 2, Role: session.RoleAssistant, Content: "answer", ContentType: session.ContentTypeMarkdown, Final: true},
	}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, session.GenerationInfo{}, nil, "")
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2 (all messages replayed): %+v", len(msgs), msgs)
	}
}

func TestBuildHistoryMessagesOffBranchBoundaryFallsBackToFullReplay(t *testing.T) {
	prior := []session.Message{
		{ID: 1, Role: session.RoleUser, Content: "pre-boundary question", ContentType: session.ContentTypePlain},
		{ID: 2, Role: session.RoleAssistant, Content: "pre-boundary answer", ContentType: session.ContentTypeMarkdown, Final: true},
		{ID: 5, Role: session.RoleUser, Content: "post-boundary question", ContentType: session.ContentTypePlain},
		{ID: 6, Role: session.RoleAssistant, Content: "post-boundary answer", ContentType: session.ContentTypeMarkdown, Final: true},
	}
	// StartMsgID=3 is absent from the branch (IDs jump from 2 to 5).
	// The boundary must be ignored and all messages replayed.
	genInfo := session.GenerationInfo{ID: "gen-2", Seq: 2, SeedDigest: "summary of gen-1", StartMsgID: 3}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, genInfo, nil, "")
	// Expect all 4 messages replayed (no boundary filtering, no digest prepended).
	if len(msgs) != 4 {
		t.Fatalf("got %d messages, want 4 (full replay, off-branch boundary ignored): %+v", len(msgs), msgs)
	}
	if msgs[0].Content != "pre-boundary question" {
		t.Fatalf("msgs[0] = %+v, want pre-boundary question (full replay)", msgs[0])
	}
	if msgs[2].Content != "post-boundary question" {
		t.Fatalf("msgs[2] = %+v, want post-boundary question", msgs[2])
	}
}

func TestBuildHistoryMessagesSkipsSalvagedAnswers(t *testing.T) {
	prior := []session.Message{
		{Role: session.RoleUser, Content: "q", ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "half-baked salvage", ContentType: session.ContentTypeMarkdown, Final: true, Salvaged: true},
	}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, session.GenerationInfo{}, nil, "")
	for _, m := range msgs {
		if strings.Contains(m.Content, "half-baked salvage") {
			t.Fatal("salvaged answers must not be replayed as reliable history")
		}
	}
}

func TestBuildHistoryMessagesSkipsReflection(t *testing.T) {
	prior := []session.Message{
		{Role: session.RoleUser, Content: "question", ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "answer", ContentType: session.ContentTypeMarkdown, Final: true},
		{Role: session.RoleSystem, Content: "Reflection body", ContentType: session.ContentTypeReflection},
	}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, session.GenerationInfo{}, nil, "")
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2 (user + final answer): %+v", len(msgs), msgs)
	}
	for _, m := range msgs {
		if strings.Contains(m.Content, "Reflection body") {
			t.Fatalf("reflection body leaked into history: %+v", m)
		}
	}
}

func TestBuildHistoryMessagesReplaysReviewSummary(t *testing.T) {
	prior := []session.Message{
		{Role: session.RoleAssistant, Content: "review summary", ContentType: session.ContentTypeMarkdown, Final: true},
		{Role: session.RoleUser, Content: "follow-up", ContentType: session.ContentTypePlain},
	}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, session.GenerationInfo{}, nil, "")
	if len(msgs) != 2 {
		t.Fatalf("got %d messages, want 2 (review summary + follow-up user): %+v", len(msgs), msgs)
	}
	if msgs[0].Role != schema.RoleAssistant || msgs[0].Content != "review summary" {
		t.Fatalf("msgs[0] = %+v, want review summary replayed as assistant", msgs[0])
	}
	if msgs[1].Role != schema.RoleUser || msgs[1].Content != "follow-up" {
		t.Fatalf("msgs[1] = %+v, want follow-up user", msgs[1])
	}

	// Salvaged review summaries must NOT replay as reliable history.
	salvaged := []session.Message{
		{Role: session.RoleAssistant, Content: "partial review", ContentType: session.ContentTypeMarkdown, Final: true, Salvaged: true},
		{Role: session.RoleUser, Content: "follow-up", ContentType: session.ContentTypePlain},
	}
	msgs = buildHistoryMessages(salvaged, defaultHistoryBudgetTokens, session.GenerationInfo{}, nil, "")
	if len(msgs) != 1 {
		t.Fatalf("got %d messages, want 1 (only follow-up user): %+v", len(msgs), msgs)
	}
	if msgs[0].Role != schema.RoleUser {
		t.Fatalf("msgs[0] = %+v, want follow-up user; salvaged review must be dropped", msgs[0])
	}
}

// TestBuildHistoryMessagesEmitsLedgerWhenAuditPresent: a final
// assistant message whose DBID matches an entry in the audits map gets
// the "tools: ..." ledger line in place of the legacy placeholder.
func TestBuildHistoryMessagesEmitsLedgerWhenAuditPresent(t *testing.T) {
	prior := []session.Message{
		{DBID: 100, Role: session.RoleUser, Content: "fix it", ContentType: session.ContentTypePlain},
		{DBID: 101, Role: session.RoleAssistant, Content: "done", ContentType: session.ContentTypeMarkdown, Final: true, ToolCallCount: 3},
	}
	audits := map[int64][]db.ToolAuditEntry{
		101: {
			{Tool: "file.read", Summary: "a.go:1-80", Ok: true},
			{Tool: "shell.run", Summary: "go test", Ok: true},
			{Tool: "shell.run", Summary: "go vet", Ok: false},
		},
	}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, session.GenerationInfo{}, audits, "")
	// Expect: user, ledger system msg, assistant final.
	if len(msgs) != 3 {
		t.Fatalf("len(msgs) = %d, want 3: %+v", len(msgs), msgs)
	}
	if msgs[1].Role != schema.RoleSystem || !strings.Contains(msgs[1].Content, "tools: file.read a.go:1-80, shell.run go test, shell.run go vet (err)") {
		t.Fatalf("expected ledger line in system message, got %+v", msgs[1])
	}
}

// TestBuildHistoryMessagesFallsBackToPlaceholderWhenAuditMissing:
// legacy sessions (no audits map entries) keep the placeholder.
func TestBuildHistoryMessagesFallsBackToPlaceholderWhenAuditMissing(t *testing.T) {
	prior := []session.Message{
		{DBID: 100, Role: session.RoleUser, Content: "fix it", ContentType: session.ContentTypePlain},
		{DBID: 101, Role: session.RoleAssistant, Content: "done", ContentType: session.ContentTypeMarkdown, Final: true, ToolCallCount: 2},
	}
	// audits map exists but has no entry for DBID 101.
	audits := map[int64][]db.ToolAuditEntry{999: nil}
	msgs := buildHistoryMessages(prior, defaultHistoryBudgetTokens, session.GenerationInfo{}, audits, "")
	if len(msgs) != 3 {
		t.Fatalf("len(msgs) = %d, want 3: %+v", len(msgs), msgs)
	}
	if !strings.Contains(msgs[1].Content, "2 tool call") {
		t.Fatalf("expected legacy placeholder, got %+v", msgs[1])
	}
}

// TestBuildHistory_NewestAssistantAnswerNeverStubbed reproduces the
// approve-and-continue scenario: the operator's most recent proposal is
// the newest assistant answer, and under a tight budget the old aging
// logic collapsed it to a one-line stub before the user could approve
// it. Rule (5) keeps it full regardless of budget.
func TestBuildHistory_NewestAssistantAnswerNeverStubbed(t *testing.T) {
	older := strings.Repeat("x ", 4000) // ~8000 chars ~2000 tokens each
	newest := "newest-answer-marker " + strings.Repeat("y ", 4000)
	prior := make([]session.Message, 0, 14)
	for i := 0; i < 5; i++ {
		prior = append(prior,
			session.Message{Role: session.RoleUser, Content: fmt.Sprintf("user-%d", i), ContentType: session.ContentTypePlain},
			session.Message{Role: session.RoleAssistant, Content: older, ContentType: session.ContentTypeMarkdown, Final: true},
		)
	}
	prior = append(prior,
		session.Message{Role: session.RoleUser, Content: "approve the proposal", ContentType: session.ContentTypePlain},
		session.Message{Role: session.RoleAssistant, Content: newest, ContentType: session.ContentTypeMarkdown, Final: true},
	)

	// 6 exchanges of ~2000-token answers under a 6000-token budget. The
	// first pass can only afford the two oldest in full and the
	// pinned-window upgrade pass exhausts its budget, so the newest
	// answer would be stubbed without rule (5).
	msgs := buildHistoryMessages(prior, 6000, session.GenerationInfo{}, nil, "")

	joined := make([]string, 0, len(msgs))
	for _, m := range msgs {
		joined = append(joined, m.Content)
	}
	all := strings.Join(joined, "\n")
	if !strings.Contains(all, newest) {
		t.Fatalf("newest assistant answer was not emitted in full (rule 5)")
	}

	stubs := 0
	for _, m := range msgs {
		if m.Role == schema.RoleAssistant && strings.HasPrefix(m.Content, "[older assistant answer") {
			stubs++
		}
	}
	if stubs < 1 {
		t.Fatalf("expected at least one older assistant answer stubbed, got %d", stubs)
	}
}

// TestNewestAssistantExchangeWithTrailingOrphanTurn covers the
// approve-and-continue boundary directly: when the operator's latest
// message is an orphan user turn with no answer yet, the "newest
// assistant answer" is the previous (answered) exchange.
func TestNewestAssistantExchangeWithTrailingOrphanTurn(t *testing.T) {
	cands := []candEntry{
		{role: schema.RoleUser, content: "propose something", kind: "user"},
		{role: schema.RoleAssistant, content: "here is the proposal", kind: "assistant-full"},
		{role: schema.RoleUser, content: "approved, continue", kind: "user"},
	}
	exchanges := []exchange{{start: 0, end: 2}, {start: 2, end: 3}}

	if got := newestAssistantExchange(exchanges, cands); got != 0 {
		t.Fatalf("newestAssistantExchange = %d, want 0 (previous answered exchange)", got)
	}

	// No answered exchange at all: an orphan-only history yields -1.
	onlyOrphan := []exchange{{start: 0, end: 1}}
	orphanCands := []candEntry{{role: schema.RoleUser, content: "hello?", kind: "user"}}
	if got := newestAssistantExchange(onlyOrphan, orphanCands); got != -1 {
		t.Fatalf("newestAssistantExchange (no answer) = %d, want -1", got)
	}
}

// TestBuildHistoryMessagesTrailingOrphanUserTurn asserts an orphan
// trailing user turn does not panic and survives aging intact.
func TestBuildHistoryMessagesTrailingOrphanUserTurn(t *testing.T) {
	big := strings.Repeat("z ", 4000)
	prior := make([]session.Message, 0, 14)
	for i := 0; i < 5; i++ {
		prior = append(prior,
			session.Message{Role: session.RoleUser, Content: fmt.Sprintf("q-%d", i), ContentType: session.ContentTypePlain},
			session.Message{Role: session.RoleAssistant, Content: big, ContentType: session.ContentTypeMarkdown, Final: true},
		)
	}
	prior = append(prior, session.Message{Role: session.RoleUser, Content: "the orphan approval", ContentType: session.ContentTypePlain})

	msgs := buildHistoryMessages(prior, 6000, session.GenerationInfo{}, nil, "")

	found := false
	for _, m := range msgs {
		if m.Role == schema.RoleUser && m.Content == "the orphan approval" {
			found = true
		}
	}
	if !found {
		t.Fatalf("trailing orphan user turn was lost: %+v", msgs)
	}
}

// reasoningTranscript is a two-turn transcript whose final answers carry
// stored reasoning text. Used by the reasoning-replay tests.
func reasoningTranscript() []session.Message {
	return []session.Message{
		{Role: session.RoleUser, Content: "q1", ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "a1", ContentType: session.ContentTypeMarkdown, Final: true, Reasoning: "think-1"},
		{Role: session.RoleUser, Content: "q2", ContentType: session.ContentTypePlain},
		{Role: session.RoleAssistant, Content: "a2", ContentType: session.ContentTypeMarkdown, Final: true, Reasoning: "think-2"},
	}
}

// TestHistoryReasoningDefaultUnchanged pins the pre-change behaviour: with
// an empty reasoningHistory the output is exactly the stored history with
// no reasoning attached anywhere (byte-identical to today).
func TestHistoryReasoningDefaultUnchanged(t *testing.T) {
	msgs := buildHistoryMessages(reasoningTranscript(), defaultHistoryBudgetTokens, session.GenerationInfo{}, nil, "")

	want := []schema.ChatMessage{
		{Role: schema.RoleUser, Content: "q1"},
		{Role: schema.RoleAssistant, Content: "a1"},
		{Role: schema.RoleUser, Content: "q2"},
		{Role: schema.RoleAssistant, Content: "a2"},
	}
	if !reflect.DeepEqual(msgs, want) {
		t.Fatalf("default output changed: got %+v, want %+v", msgs, want)
	}
	for _, m := range msgs {
		if m.Reasoning != nil {
			t.Fatalf("default mode must not attach reasoning, got %+v", m.Reasoning)
		}
	}
}

// TestHistoryReasoningFinalAnswersCarriesText: with final_answers, each kept
// full final answer replays its stored reasoning text.
func TestHistoryReasoningFinalAnswersCarriesText(t *testing.T) {
	msgs := buildHistoryMessages(reasoningTranscript(), defaultHistoryBudgetTokens, session.GenerationInfo{}, nil, routing.ReasoningHistoryFinalAnswers)
	if len(msgs) != 4 {
		t.Fatalf("got %d messages, want 4: %+v", len(msgs), msgs)
	}
	if msgs[0].Reasoning != nil || msgs[2].Reasoning != nil {
		t.Fatalf("user messages must carry no reasoning: %+v", msgs)
	}
	if msgs[1].Reasoning == nil || msgs[1].Reasoning.Text != "think-1" {
		t.Fatalf("msgs[1].Reasoning = %+v, want text think-1", msgs[1].Reasoning)
	}
	if msgs[3].Reasoning == nil || msgs[3].Reasoning.Text != "think-2" {
		t.Fatalf("msgs[3].Reasoning = %+v, want text think-2", msgs[3].Reasoning)
	}
}

// TestHistoryReasoningStubbedAnswerCarriesNone: an aged answer collapsed to a
// stub must not carry reasoning, even in final_answers mode, while the kept
// full answers do.
func TestHistoryReasoningStubbedAnswerCarriesNone(t *testing.T) {
	big := strings.Repeat("x ", 4000) // ~8000 chars ~2000 tokens each
	prior := make([]session.Message, 0, 20)
	for i := 0; i < 10; i++ {
		prior = append(prior,
			session.Message{Role: session.RoleUser, Content: fmt.Sprintf("user-%d", i), ContentType: session.ContentTypePlain},
			session.Message{Role: session.RoleAssistant, Content: big, ContentType: session.ContentTypeMarkdown, Final: true, Reasoning: fmt.Sprintf("reason-%d", i)},
		)
	}
	msgs := buildHistoryMessages(prior, 6000, session.GenerationInfo{}, nil, routing.ReasoningHistoryFinalAnswers)

	stubs := 0
	withReasoning := 0
	for _, m := range msgs {
		if m.Role != schema.RoleAssistant {
			continue
		}
		if strings.HasPrefix(m.Content, "[older assistant answer") {
			stubs++
			if m.Reasoning != nil {
				t.Fatalf("stub carried reasoning: %+v", m.Reasoning)
			}
			continue
		}
		if m.Reasoning != nil {
			withReasoning++
		}
	}
	if stubs < 1 {
		t.Fatalf("expected at least one stubbed answer, got %d", stubs)
	}
	if withReasoning < 1 {
		t.Fatalf("expected at least one kept full answer to carry reasoning")
	}
}
