package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"marshal/web/bridge/contract"
)

func TestMarshalPlainText(t *testing.T) {
	cases := []struct {
		name    string
		message string
		limit   int
		want    string
	}{
		{
			name:    "two paragraphs",
			message: "First paragraph.\r\n\r\nSecond paragraph.",
			limit:   100,
			want:    "First paragraph. Second paragraph.",
		},
		{
			name:    "bold and code",
			message: "Use **bold** and `code` here.",
			limit:   100,
			want:    "Use bold and code here.",
		},
		{
			name:    "link keeps its words",
			message: "See [the plan](https://example.com/x) now.",
			limit:   100,
			want:    "See the plan now.",
		},
		{
			name:    "list",
			message: "- one\n- two\n\n1. three\n2. four",
			limit:   100,
			want:    "one two three four",
		},
		{
			name:    "heading",
			message: "## Heading\n\nBody",
			limit:   100,
			want:    "Heading Body",
		},
		{
			name:    "code block becomes nothing",
			message: "Before.\n\n```go\nfmt.Println(\"hi\")\n```\n\nAfter.",
			limit:   100,
			want:    "Before. After.",
		},
		{
			name:    "cut at a word",
			message: "alpha beta gamma delta epsilon zeta",
			limit:   16,
			want:    "alpha beta…",
		},
		{
			name:    "cut with no space at the limit",
			message: "abcdefghij",
			limit:   5,
			want:    "abcde…",
		},
		{
			name:    "characters of more than one byte",
			message: "héllo wörld again",
			limit:   10,
			want:    "héllo…",
		},
		{
			name:    "multi-byte with no space",
			message: "日本語のテキストです",
			limit:   5,
			want:    "日本語のテ…",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := marshalPlainText(tc.message, tc.limit)
			if got != tc.want {
				t.Fatalf("marshalPlainText(%q, %d) = %q, want %q", tc.message, tc.limit, got, tc.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("marshalPlainText(%q) produced invalid UTF-8: %q", tc.message, got)
			}
			if tc.limit > 0 && utf8.RuneCountInString(got) > tc.limit+1 {
				t.Fatalf("marshalPlainText(%q, %d) = %q is %d runes, want at most the limit plus the ellipsis",
					tc.message, tc.limit, got, utf8.RuneCountInString(got))
			}
		})
	}
}

func TestUpdateKeepsItsWords(t *testing.T) {
	fx := newWatcherFixture(t)
	fx.watchConversation()
	fx.setTurnText("**Shipped** the fix. See [the plan](https://example.com).")

	fx.holdOne()

	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatal(err)
	}
	store := svc.watch
	announcements := 0
	store.mu.Lock()
	previous := store.onChange
	store.onChange = func() {
		announcements++
		if previous != nil {
			previous()
		}
	}
	store.mu.Unlock()

	// The gather out, the next pass sends: the update is recorded and the turn
	// runs.
	fx.now = fx.now.Add(2 * marshalGather)
	fx.pass()
	fx.settleTurn()

	var update contract.MarshalUpdate
	eventually(t, "the update to keep its words", func() bool {
		_, watching := fx.state()
		if len(watching.Updates) != 1 || watching.Updates[0].Text == "" {
			return false
		}
		update = watching.Updates[0]
		return true
	})
	if update.Text != "Shipped the fix. See the plan." {
		t.Fatalf("update text = %q, want the plain text Marshal wrote", update.Text)
	}
	if len(update.Items) != 1 || update.Items[0] == "" {
		t.Fatalf("update = %+v, want the update that started the turn", update)
	}
	// Two visible changes: the update recorded, then its words kept.
	if announcements != 2 {
		t.Fatalf("clients were told %d times, want once for the update and once for its words", announcements)
	}

	// Keeping the same words again writes nothing and tells nobody.
	fx.srv.marshalKeepUpdateText(store, update.ID, "**Shipped** the fix. See [the plan](https://example.com).")
	if announcements != 2 {
		t.Fatalf("the same words again told clients %d times, want no new announcement", announcements-2)
	}

	// A change to the words is one visible change and reaches the update it
	// belongs to.
	fx.srv.marshalKeepUpdateText(store, update.ID, "Shipped it.")
	if announcements != 3 {
		t.Fatalf("changed words told clients %d times, want once", announcements-2)
	}
	if _, watching := fx.state(); watching.Updates[0].Text != "Shipped it." {
		t.Fatalf("update text = %q after the change, want %q", watching.Updates[0].Text, "Shipped it.")
	}
}

func TestUpdateOfAFailedTurnHasNoWords(t *testing.T) {
	fx := newWatcherFixture(t)
	fx.watchConversation()
	fx.setTurnResult(map[string]any{"last": map[string]any{
		"turnId": "turn-1", "stopReason": "cancelled", "finalMessage": "half an answer",
	}})

	fx.holdOne()
	before := len(fx.fake.calls("session/turn"))
	fx.now = fx.now.Add(2 * marshalGather)
	fx.pass()
	fx.settleTurn()
	eventually(t, "the failed turn's words to be read", func() bool {
		return len(fx.fake.calls("session/turn")) > before
	})

	_, watching := fx.state()
	if len(watching.Updates) != 1 {
		t.Fatalf("updates = %+v, want the update recorded", watching.Updates)
	}
	if watching.Updates[0].Text != "" {
		t.Fatalf("update text = %q for a failed turn, want none", watching.Updates[0].Text)
	}
}

func TestReplyToAPersonIsKept(t *testing.T) {
	fx := newWatcherFixture(t)
	session := fx.watchConversation()

	fx.setTurnText("Here is my **answer**.")
	rec := doReq(t, fx.srv, http.MethodPost, "/api/sessions/"+session+"/prompt",
		contract.PromptRequest{RequestID: "req-1", Text: "what happened?"}, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("a prompt to Factory watch = %d %s", rec.Code, rec.Body)
	}
	eventually(t, "the person's reply to be kept", func() bool {
		_, watching := fx.state()
		return watching.Reply != nil
	})
	_, watching := fx.state()
	if watching.Reply.RequestID != "req-1" {
		t.Fatalf("reply request id = %q, want req-1", watching.Reply.RequestID)
	}
	if watching.Reply.Text != "Here is my answer." {
		t.Fatalf("reply text = %q, want the plain answer", watching.Reply.Text)
	}
	if watching.Reply.At.IsZero() {
		t.Fatal("the reply carries no time")
	}

	// The next message replaces the reply before it.
	fx.setTurnText("Second **answer**.")
	rec = doReq(t, fx.srv, http.MethodPost, "/api/sessions/"+session+"/prompt",
		contract.PromptRequest{RequestID: "req-2", Text: "and now?"}, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("a second prompt to Factory watch = %d %s", rec.Code, rec.Body)
	}
	eventually(t, "the next reply to replace the first", func() bool {
		_, watching := fx.state()
		return watching.Reply != nil && watching.Reply.RequestID == "req-2"
	})
	_, watching = fx.state()
	if watching.Reply.Text != "Second answer." {
		t.Fatalf("reply text = %q, want the second answer", watching.Reply.Text)
	}
}

func TestReplyIsForFactoryWatchOnly(t *testing.T) {
	fx := newWatcherFixture(t)
	session := fx.watchConversation()
	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatal(err)
	}
	conversation, ok := fx.srv.coordinatorPrimaryConversation(svc)
	if !ok {
		t.Fatal("the primary conversation did not resolve")
	}
	other := "other-session"
	conversation.Reg.track(other, AgentPath(fx.f.stateDir))
	fx.setTurnText("Not for Factory watch.")

	rec := doReq(t, fx.srv, http.MethodPost, "/api/sessions/"+other+"/prompt",
		contract.PromptRequest{RequestID: "req-other", Text: "hello"}, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("a prompt to another session = %d %s", rec.Code, rec.Body)
	}
	eventually(t, "the other session's turn to end", func() bool {
		return !registrySessionBusy(conversation.Reg, other)
	})
	if _, watching := fx.state(); watching.Reply != nil {
		t.Fatalf("a prompt to another session wrote the watch's reply: %+v", watching.Reply)
	}
	if session == other {
		t.Fatal("the other session is Factory watch")
	}
}

// A dispatch that fails before the agent runs a turn leaves the previous
// finished turn in session/turn's Last. Its words must not be stored as this
// message's answer or this update's text.
func TestFailedDispatchKeepsNoStaleWords(t *testing.T) {
	fx := newWatcherFixture(t)
	session := fx.watchConversation()
	// Fixed answer to every session/turn read: the turn that finished before
	// this dispatch, which the failed dispatch never replaces.
	fx.fake.mu.Lock()
	fx.fake.results["session/turn"] = map[string]any{"last": map[string]any{
		"turnId": "turn-old", "stopReason": "end_turn", "finalMessage": "The previous answer.",
	}}
	fx.fake.mu.Unlock()

	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatal(err)
	}
	conversation, ok := fx.srv.coordinatorPrimaryConversation(svc)
	if !ok {
		t.Fatal("the primary conversation did not resolve")
	}
	dispatch := fx.srv.marshalReplyDispatch(conversation.Reg, session, "req-stale", func() {})
	dispatch()
	if _, watching := fx.state(); watching.Reply != nil {
		t.Fatalf("a dispatch that ran no turn stored the previous turn's words: %+v", watching.Reply)
	}
	// The same guard on the update path: with session/turn still naming the
	// turn before the read, the update gets no words.
	store := svc.watch
	fx.srv.marshalKeepUpdateText(store, "upd-stale", marshalTurnText(context.Background(), conversation.Reg, session, "turn-old"))
	if _, watching := fx.state(); len(watching.Updates) > 0 && watching.Updates[0].Text != "" {
		t.Fatalf("a stale turn gave the update words: %+v", watching.Updates[0])
	}
}

func TestWatchStateKeepsWordsAcrossARestart(t *testing.T) {
	fx := newWatcherFixture(t)
	session := fx.watchConversation()
	fx.setTurnText("An update worth keeping.")

	fx.holdOne()
	fx.now = fx.now.Add(2 * marshalGather)
	fx.pass()
	fx.settleTurn()
	eventually(t, "the update's words to be stored", func() bool {
		_, watching := fx.state()
		return len(watching.Updates) == 1 && watching.Updates[0].Text != ""
	})

	fx.setTurnText("An answer worth keeping.")
	rec := doReq(t, fx.srv, http.MethodPost, "/api/sessions/"+session+"/prompt",
		contract.PromptRequest{RequestID: "req-restart", Text: "what did you do?"}, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("a prompt to Factory watch = %d %s", rec.Code, rec.Body)
	}
	eventually(t, "the reply to be kept", func() bool {
		_, watching := fx.state()
		return watching.Reply != nil
	})

	fx.reopen()
	_, watching := fx.state()
	if len(watching.Updates) != 1 || watching.Updates[0].Text != "An update worth keeping." {
		t.Fatalf("updates after a restart = %+v, want the kept words", watching.Updates)
	}
	if watching.Reply == nil || watching.Reply.RequestID != "req-restart" || watching.Reply.Text != "An answer worth keeping." {
		t.Fatalf("reply after a restart = %+v, want the kept answer", watching.Reply)
	}
}

// setTurnText makes the conversation's fake agent answer session/turn as a
// turn that ended normally with finalMessage.
func (fx *watcherFixture) setTurnText(finalMessage string) {
	fx.t.Helper()
	fx.setTurnResult(map[string]any{"last": map[string]any{
		"turnId": "turn-1", "stopReason": "end_turn", "finalMessage": finalMessage,
	}})
}

func (fx *watcherFixture) setTurnResult(result map[string]any) {
	fx.t.Helper()
	if fx.fake == nil {
		fx.t.Fatal("the fixture has no conversation fake")
	}
	last, _ := result["last"].(map[string]any)
	fx.fake.mu.Lock()
	fx.fake.results["session/turn"] = result
	// The fake agent runs no real turn, so it derives one from the prompts it
	// received: before the first prompt session/turn answers an older finished
	// turn, and after each prompt it answers that prompt's turn. That is what
	// lets the bridge tell the dispatch's own turn from the one before it.
	fx.fake.handler = func(method string, _ json.RawMessage) (any, *rpcError, bool) {
		if method != "session/turn" {
			return nil, nil, false
		}
		fx.fake.mu.Lock()
		prompts := 0
		for _, f := range fx.fake.frames {
			if f.method == "session/prompt" {
				prompts++
			}
		}
		fx.fake.mu.Unlock()
		if last == nil {
			return result, nil, true
		}
		turn := make(map[string]any, len(last)+1)
		for k, v := range last {
			turn[k] = v
		}
		turn["turnId"] = "turn-" + strconv.Itoa(prompts)
		if prompts == 0 {
			turn["turnId"] = "turn-0"
			turn["stopReason"] = "end_turn"
			turn["finalMessage"] = "Words of the previous turn."
		}
		return map[string]any{"last": turn}, nil, true
	}
	fx.fake.mu.Unlock()
}

// TestMarshalPlainTextStaysWithinTheLimit pins that the formatter never returns
// more than its limit plus the ellipsis rune, for the two bounds the watch
// keeps.
func TestMarshalPlainTextStaysWithinTheLimit(t *testing.T) {
	long := strings.Repeat("word ", 200)
	for _, limit := range []int{marshalUpdateTextLimit, marshalReplyTextLimit} {
		got := marshalPlainText(long, limit)
		if !strings.HasSuffix(got, "…") {
			t.Fatalf("marshalPlainText(long, %d) = %q, want an ellipsis", limit, got)
		}
		if n := utf8.RuneCountInString(got); n > limit+1 {
			t.Fatalf("marshalPlainText(long, %d) is %d runes, want at most %d", limit, n, limit+1)
		}
	}
}
