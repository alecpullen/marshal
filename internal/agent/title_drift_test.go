package agent

import (
	"context"
	"strings"
	"testing"
	"time"

	"marshal/internal/app/session"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
)

func TestParseNewTaskMessage(t *testing.T) {
	tests := []struct {
		name      string
		goal      string
		wantTitle string
		wantNew   bool
	}{
		{name: "exact prefix", goal: "new task: fix the auth bug", wantTitle: "fix the auth bug", wantNew: true},
		{name: "case insensitive", goal: "New Task: fix the auth bug", wantTitle: "fix the auth bug", wantNew: true},
		{name: "no colon", goal: "new task fix the auth bug", wantTitle: "fix the auth bug", wantNew: true},
		{name: "leading whitespace", goal: "  new task: fix the auth bug", wantTitle: "fix the auth bug", wantNew: true},
		{name: "empty candidate", goal: "new task:", wantTitle: "", wantNew: false},
		{name: "whitespace candidate", goal: "new task:   ", wantTitle: "", wantNew: false},
		{name: "mid-message", goal: "start a new task after this", wantTitle: "", wantNew: false},
		{name: "not a prefix", goal: "a new task would help", wantTitle: "", wantNew: false},
		{name: "ordinary message", goal: "where is the parser?", wantTitle: "", wantNew: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			title, isNew := parseNewTaskMessage(tt.goal)
			if isNew != tt.wantNew {
				t.Fatalf("isNew = %v, want %v", isNew, tt.wantNew)
			}
			if title != tt.wantTitle {
				t.Fatalf("title = %q, want %q", title, tt.wantTitle)
			}
		})
	}
}

func TestTitleManagerInitialTitle(t *testing.T) {
	p := &recordingProvider{responses: []string{"Fix parser bug"}}
	state := newTestState(t)
	tm := NewTitleManager(p, "tiny", state, time.Second)

	tm.OnUserTurn(context.Background(), "where is the parser?")

	if got := state.Title(); got != "Fix parser bug" {
		t.Fatalf("title = %q, want %q", got, "Fix parser bug")
	}
}

// The lag fix: an ordinary turn on a titled session must make zero provider
// calls. The old design ran a drift-classification LLM round-trip on every
// message, which delayed every turn.
func TestTitleManagerOrdinaryTurnMakesNoProviderCall(t *testing.T) {
	p := &recordingProvider{responses: []string{"irrelevant"}}
	state := newTestState(t)
	state.SetTitle("keep me")
	tm := NewTitleManager(p, "tiny", state, time.Second)

	tm.OnUserTurn(context.Background(), "more of the same")

	if got := state.Title(); got != "keep me" {
		t.Fatalf("title = %q, want %q", got, "keep me")
	}
	if got := p.calls.Load(); got != 0 {
		t.Fatalf("provider calls = %d, want 0 (ordinary turns must not call the title model)", got)
	}
}

func TestTitleManagerNewTaskRegenerates(t *testing.T) {
	p := &recordingProvider{responses: []string{"Fix auth bug"}}
	state := newTestState(t)
	state.SetTitle("old")
	before := len(state.Messages())
	tm := NewTitleManager(p, "tiny", state, time.Second)

	tm.OnUserTurn(context.Background(), "new task: fix the auth flow")

	if got := state.Title(); got != "Fix auth bug" {
		t.Fatalf("title = %q, want %q", got, "Fix auth bug")
	}
	if after := len(state.Messages()); after != before {
		t.Fatalf("transcript grew from %d to %d messages on silent update", before, after)
	}
	if got := p.calls.Load(); got != 1 {
		t.Fatalf("provider calls = %d, want 1", got)
	}
}

func TestTitleManagerNewTaskProposesOnManual(t *testing.T) {
	p := &recordingProvider{responses: []string{"Better"}}
	state := newTestState(t)
	state.SetTitleManual("mine")
	tm := NewTitleManager(p, "tiny", state, time.Second)

	tm.OnUserTurn(context.Background(), "new task: fix the auth flow")

	if got := state.Title(); got != "mine" {
		t.Fatalf("manual title overwritten: %q", got)
	}
	found := false
	for _, m := range state.Messages() {
		if m.Role == session.RoleSystem && strings.Contains(m.Content, "Suggested title") {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("transcript did not gain a system message suggesting a title")
	}
}

// The re-titling request must follow the same {system, user} convention as
// the initial-title request and the task classifier.
func TestTitleManagerNewTaskRequestOrdering(t *testing.T) {
	var got schema.ChatRequest
	p := &requestCaptureProvider{recordingProvider: recordingProvider{responses: []string{"Fix auth bug"}}, capture: &got}
	state := newTestState(t)
	state.SetTitle("old")
	tm := NewTitleManager(p, "tiny", state, time.Second)

	tm.OnUserTurn(context.Background(), "new task: fix the auth flow")

	if len(got.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(got.Messages))
	}
	if got.Messages[0].Role != schema.RoleSystem || got.Messages[0].Content != titleDirectiveText {
		t.Fatalf("messages[0] = role %v content %q, want {system, titleDirectiveText}", got.Messages[0].Role, got.Messages[0].Content)
	}
	if got.Messages[1].Role != schema.RoleUser || !strings.Contains(got.Messages[1].Content, "fix the auth flow") {
		t.Fatalf("messages[1] = role %v content %q, want {user, new task body}", got.Messages[1].Role, got.Messages[1].Content)
	}
}

// A failed regeneration keeps the old title and adds no transcript noise.
func TestTitleManagerNewTaskFailureKeepsTitle(t *testing.T) {
	p := &failProvider{}
	state := newTestState(t)
	state.SetTitle("keep me")
	before := len(state.Messages())
	tm := NewTitleManager(p, "tiny", state, time.Second)

	tm.OnUserTurn(context.Background(), "new task: fix the auth flow")

	if got := state.Title(); got != "keep me" {
		t.Fatalf("title = %q, want %q", got, "keep me")
	}
	if after := len(state.Messages()); after != before {
		t.Fatalf("transcript grew from %d to %d messages on failure", before, after)
	}
}

// Ensure the initial-title request shape reaches the provider unchanged.
func TestTitleManagerInitialRequestOrdering(t *testing.T) {
	var got schema.ChatRequest
	p := &requestCaptureProvider{recordingProvider: recordingProvider{responses: []string{"Fix parser bug"}}, capture: &got}
	state := newTestState(t)
	tm := NewTitleManager(p, "tiny", state, time.Second)

	tm.OnUserTurn(context.Background(), "where is the parser?")

	if len(got.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(got.Messages))
	}
	if got.Messages[0].Role != schema.RoleSystem || got.Messages[0].Content != titleDirectiveText {
		t.Fatalf("messages[0] = role %v content %q, want {system, titleDirectiveText}", got.Messages[0].Role, got.Messages[0].Content)
	}
	if got.Messages[1].Role != schema.RoleUser || got.Messages[1].Content != "where is the parser?" {
		t.Fatalf("messages[1] = role %v content %q, want {user, first message}", got.Messages[1].Role, got.Messages[1].Content)
	}
}

type requestCaptureProvider struct {
	recordingProvider
	capture *schema.ChatRequest
}

func (p *requestCaptureProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	*p.capture = req
	return p.recordingProvider.Chat(ctx, req)
}

// renamingProvider models a /rename landing while the title request is in
// flight: the manual guard must win, so the attempt reports "kept" rather than
// overwriting the person's title.
type renamingProvider struct {
	recordingProvider
	state *session.State
}

func (p *renamingProvider) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	p.state.SetTitleManual("raced")
	return p.recordingProvider.Chat(ctx, req)
}

// ctxErrProvider fails the way a provider gives up when the caller's context is
// already done: an expired deadline must read as "timeout" and a cancelled turn
// as "cancelled", never as a generic error.
type ctxErrProvider struct{ recordingProvider }

func (p *ctxErrProvider) Chat(ctx context.Context, _ schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	return nil, ctx.Err()
}

// callCount lets the outcome table assert how many title requests a situation
// made. It is promoted through embedding by every provider used there.
func (r *recordingProvider) callCount() int64 { return r.calls.Load() }

// TestTitleManagerReportsOutcome pins the outcome vocabulary the off-path sample
// is built on: one row per situation in the design's table, so a behaviour
// change shows up as a changed outcome instead of a silently different title.
func TestTitleManagerReportsOutcome(t *testing.T) {
	type row struct {
		name string
		seed func(*session.State)
		goal string
		mk   func(*session.State) provider.Provider
		ctx  func() (context.Context, context.CancelFunc)
		want TitleOutcome
		// title is the session title expected after the attempt.
		title   string
		calls   int64
		propose bool
	}
	tests := []row{
		{
			name:  "untitled applies",
			goal:  "where is the parser?",
			mk:    func(*session.State) provider.Provider { return &recordingProvider{responses: []string{"Fresh title"}} },
			want:  TitleApplied,
			title: "Fresh title",
			calls: 1,
		},
		{
			name: "rename wins keeps",
			goal: "where is the parser?",
			mk: func(s *session.State) provider.Provider {
				return &renamingProvider{state: s, recordingProvider: recordingProvider{responses: []string{"Fresh title"}}}
			},
			want:  TitleKept,
			title: "raced",
			calls: 1,
		},
		{
			name:  "ordinary turn on a titled session keeps",
			seed:  func(s *session.State) { s.SetTitle("Keep me") },
			goal:  "more of the same",
			mk:    func(*session.State) provider.Provider { return &recordingProvider{responses: []string{"Unused"}} },
			want:  TitleKept,
			title: "Keep me",
			calls: 0,
		},
		{
			name:  "new task applies",
			seed:  func(s *session.State) { s.SetTitle("Old") },
			goal:  "new task: fix the auth flow",
			mk:    func(*session.State) provider.Provider { return &recordingProvider{responses: []string{"Fix auth bug"}} },
			want:  TitleApplied,
			title: "Fix auth bug",
			calls: 1,
		},
		{
			name:    "new task on a manual title proposes",
			seed:    func(s *session.State) { s.SetTitleManual("Mine") },
			goal:    "new task: fix the auth flow",
			mk:      func(*session.State) provider.Provider { return &recordingProvider{responses: []string{"Better"}} },
			want:    TitleKept,
			title:   "Mine",
			calls:   1,
			propose: true,
		},
		{
			name:  "provider error",
			seed:  func(s *session.State) { s.SetTitle("Old") },
			goal:  "new task: fix the auth flow",
			mk:    func(*session.State) provider.Provider { return &failProvider{} },
			want:  TitleError,
			title: "Old",
			calls: 0,
		},
		{
			name: "expired deadline times out",
			goal: "where is the parser?",
			mk:   func(*session.State) provider.Provider { return &ctxErrProvider{} },
			ctx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
				return ctx, cancel
			},
			want:  TitleTimeout,
			title: "",
		},
		{
			name: "cancelled turn cancels",
			goal: "where is the parser?",
			mk:   func(*session.State) provider.Provider { return &ctxErrProvider{} },
			ctx: func() (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return ctx, cancel
			},
			want:  TitleCancelled,
			title: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := newTestState(t)
			if tt.seed != nil {
				tt.seed(state)
			}
			p := tt.mk(state)
			tm := NewTitleManager(p, "tiny", state, time.Second)

			ctx, cancel := context.Background(), context.CancelFunc(func() {})
			if tt.ctx != nil {
				ctx, cancel = tt.ctx()
			}
			defer cancel()

			if got := tm.OnUserTurn(ctx, tt.goal); got != tt.want {
				t.Fatalf("outcome = %q, want %q", got, tt.want)
			}
			if got := state.Title(); got != tt.title {
				t.Fatalf("title = %q, want %q", got, tt.title)
			}
			if c, ok := p.(interface{ callCount() int64 }); ok {
				if got := c.callCount(); got != tt.calls {
					t.Fatalf("title requests = %d, want %d", got, tt.calls)
				}
			}
			if tt.propose {
				found := false
				for _, m := range state.Messages() {
					if m.Role == session.RoleSystem && strings.Contains(m.Content, "Suggested title") {
						found = true
						break
					}
				}
				if !found {
					t.Fatal("transcript did not gain a system message suggesting a title")
				}
			}
		})
	}
}
