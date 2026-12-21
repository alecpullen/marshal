package recall

import (
	"context"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"marshal/internal/acpclient"
	"marshal/internal/acpwire"
)

// fakeSession is the whole seam a panel test needs: the panel reaches history
// only through Recall, RecallContext and RecallQuote, and the embedded nil
// Session panics if anything else is called — which is how a test proves the
// panel never sends a prompt or touches the session's runner.
type fakeSession struct {
	acpclient.Session
	id string

	recallFunc  func(ctx context.Context, query, cursor string) (acpwire.RecallResult, error)
	contextFunc func(ctx context.Context, ref acpwire.RecallRef, loadMore string) (acpwire.RecallContext, error)
	quoteFunc   func(ctx context.Context, refs []acpwire.RecallRef, existing string) (acpwire.RecallQuoteResult, error)

	searches []searchCall
	contexts []contextCall
	quotes   []quoteCall
}

type searchCall struct{ Query, Cursor string }
type contextCall struct {
	Ref      acpwire.RecallRef
	LoadMore string
}
type quoteCall struct {
	Refs  []acpwire.RecallRef
	Draft string
}

func (f *fakeSession) ID() string { return f.id }

func (f *fakeSession) Recall(_ context.Context, query, cursor string) (acpwire.RecallResult, error) {
	f.searches = append(f.searches, searchCall{Query: query, Cursor: cursor})
	if f.recallFunc != nil {
		return f.recallFunc(context.Background(), query, cursor)
	}
	return acpwire.RecallResult{}, nil
}

func (f *fakeSession) RecallContext(_ context.Context, ref acpwire.RecallRef, loadMore string) (acpwire.RecallContext, error) {
	f.contexts = append(f.contexts, contextCall{Ref: ref, LoadMore: loadMore})
	if f.contextFunc != nil {
		return f.contextFunc(context.Background(), ref, loadMore)
	}
	return acpwire.RecallContext{}, nil
}

func (f *fakeSession) RecallQuote(_ context.Context, refs []acpwire.RecallRef, existing string) (acpwire.RecallQuoteResult, error) {
	f.quotes = append(f.quotes, quoteCall{Refs: refs, Draft: existing})
	if f.quoteFunc != nil {
		return f.quoteFunc(context.Background(), refs, existing)
	}
	return acpwire.RecallQuoteResult{}, nil
}

// typeInto delivers each rune of s as a keypress to the panel, so the text
// reaches whatever the panel currently routes keys to.
func typeInto(t *testing.T, p *Model, s string) {
	t.Helper()
	for _, r := range s {
		if r == ' ' {
			p.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
			continue
		}
		p.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

// press sends one key and runs the command it returns (and any it chains),
// feeding every message back, so a stubbed async reply is handled in place.
func press(t *testing.T, p *Model, key tea.KeyPressMsg) {
	t.Helper()
	cmd := p.Update(key)
	for cmd != nil {
		msg := cmd()
		if msg == nil {
			return
		}
		cmd = p.Update(msg)
	}
}

func hit(ref acpwire.RecallRef, before, match, after string) acpwire.RecallHit {
	return acpwire.RecallHit{
		Ref:     ref,
		Snippet: acpwire.RecallSnippet{Before: before, Match: match, After: after},
		Score:   1,
	}
}

func liveRef(messageID int64) acpwire.RecallRef {
	return acpwire.RecallRef{
		SessionID: "s1",
		MessageID: messageID,
		Role:      "user",
		CreatedAt: "2026-12-21T10:00:00Z",
		Live:      true,
	}
}

func archivedRef(generationSeq, turnSeq int) acpwire.RecallRef {
	return acpwire.RecallRef{
		SessionID:     "s1",
		GenerationID:  "g1",
		GenerationSeq: generationSeq,
		TurnSeq:       turnSeq,
		Role:          "user",
		CreatedAt:     "2026-12-21T10:00:00Z",
	}
}

func TestRecallOpensWithoutSearching(t *testing.T) {
	fake := &fakeSession{id: "s1"}
	p := New(fake, nil)
	if len(fake.searches) != 0 || len(fake.contexts) != 0 || len(fake.quotes) != 0 {
		t.Fatalf("New made a call: searches=%d contexts=%d quotes=%d",
			len(fake.searches), len(fake.contexts), len(fake.quotes))
	}
	view := ansi.Strip(p.View(80, 20))
	if !strings.Contains(view, "Recall") {
		t.Fatalf("expected the Recall frame, got:\n%s", view)
	}
	if !strings.Contains(view, "recent and archived conversation") {
		t.Fatalf("expected the opening prompt, got:\n%s", view)
	}
}

func TestRecallBlankQueryMakesNoCall(t *testing.T) {
	fake := &fakeSession{id: "s1"}
	p := New(fake, nil)
	typeInto(t, p, "   ")
	press(t, p, tea.KeyPressMsg{Code: tea.KeyEnter})
	if len(fake.searches) != 0 {
		t.Fatalf("a blank query made %d search calls", len(fake.searches))
	}
	if p.mode != modeQuery {
		t.Fatalf("mode = %v, want the query prompt", p.mode)
	}
}

func TestRecallShowsPartialWarning(t *testing.T) {
	fake := &fakeSession{id: "s1"}
	fake.recallFunc = func(context.Context, string, string) (acpwire.RecallResult, error) {
		return acpwire.RecallResult{
			Hits:        []acpwire.RecallHit{hit(archivedRef(2, 3), "we ", "daemon reconnect", " again")},
			Unavailable: []string{"live"},
			Total:       1,
		}, nil
	}
	p := New(fake, nil)
	typeInto(t, p, "daemon reconnect")
	press(t, p, tea.KeyPressMsg{Code: tea.KeyEnter})

	view := ansi.Strip(p.View(80, 20))
	if !strings.Contains(view, "daemon reconnect") {
		t.Fatalf("expected the hit snippet, got:\n%s", view)
	}
	if !strings.Contains(view, "unavailable: live") {
		t.Fatalf("expected the partial-search warning naming live, got:\n%s", view)
	}
}

func TestRecallEmptyNamesCorpus(t *testing.T) {
	fake := &fakeSession{id: "s1"}
	fake.recallFunc = func(context.Context, string, string) (acpwire.RecallResult, error) {
		return acpwire.RecallResult{}, nil
	}
	p := New(fake, nil)
	typeInto(t, p, "daemon")
	press(t, p, tea.KeyPressMsg{Code: tea.KeyEnter})

	view := ansi.Strip(p.View(80, 20))
	if !strings.Contains(view, "No matches") {
		t.Fatalf("expected the empty state, got:\n%s", view)
	}
	if !strings.Contains(view, "live") || !strings.Contains(view, "archived") {
		t.Fatalf("expected the empty state to name the corpus, got:\n%s", view)
	}
}

func TestRecallInspectionLabelsNeighbours(t *testing.T) {
	fake := &fakeSession{id: "s1"}
	ref := archivedRef(2, 3)
	fake.recallFunc = func(context.Context, string, string) (acpwire.RecallResult, error) {
		return acpwire.RecallResult{
			Hits:  []acpwire.RecallHit{hit(ref, "", "daemon reconnect", "")},
			Total: 1,
		}, nil
	}
	fake.contextFunc = func(context.Context, acpwire.RecallRef, string) (acpwire.RecallContext, error) {
		return acpwire.RecallContext{
			Ref: ref,
			Turns: []acpwire.RecallTurn{
				{Ref: archivedRef(2, 2), Content: "before the phrase"},
				{Ref: ref, Content: "the matching turn", Matched: true},
				{Ref: archivedRef(2, 4), Content: "after the phrase"},
			},
		}, nil
	}
	p := New(fake, nil)
	typeInto(t, p, "daemon reconnect")
	press(t, p, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(t, p, tea.KeyPressMsg{Code: tea.KeyEnter})

	view := ansi.Strip(p.View(80, 20))
	for _, want := range []string{"before", "match", "after", "before the phrase", "the matching turn", "after the phrase"} {
		if !strings.Contains(view, want) {
			t.Fatalf("expected %q in the inspection view, got:\n%s", want, view)
		}
	}
}

func TestRecallKeepsStateAcrossReconnect(t *testing.T) {
	fake := &fakeSession{id: "s1"}
	ref := archivedRef(2, 3)
	fake.recallFunc = func(context.Context, string, string) (acpwire.RecallResult, error) {
		return acpwire.RecallResult{
			Hits:  []acpwire.RecallHit{hit(ref, "", "daemon reconnect", "")},
			Total: 1,
		}, nil
	}
	fake.contextFunc = func(context.Context, acpwire.RecallRef, string) (acpwire.RecallContext, error) {
		return acpwire.RecallContext{
			Ref:       ref,
			Turns:     []acpwire.RecallTurn{{Ref: ref, Content: "the matching turn", Matched: true}},
			MoreAfter: true,
		}, nil
	}
	p := New(fake, nil)
	typeInto(t, p, "daemon reconnect")
	press(t, p, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(t, p, tea.KeyPressMsg{Code: tea.KeyEnter})

	// A reconnect hands the panel a new handle to the same session.
	reconnected := &fakeSession{id: "s1"}
	p.SetSession(reconnected)
	if p.query.Value() != "daemon reconnect" {
		t.Fatalf("query = %q after reconnect, want the phrase kept", p.query.Value())
	}
	if len(p.hits) != 1 {
		t.Fatalf("hits = %d after reconnect, want the page kept", len(p.hits))
	}
	if p.inspecting == nil {
		t.Fatal("inspection was cleared by a reconnect to the same session")
	}
	if p.mode != modeInspect {
		t.Fatalf("mode = %v after reconnect, want inspection kept", p.mode)
	}

	// The next call goes out on the reconnected handle, not the old one.
	press(t, p, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if len(fake.contexts) != 1 {
		t.Fatalf("the old session handle was still called after reconnect")
	}
	if len(reconnected.contexts) != 1 {
		t.Fatalf("the reconnected session handle got %d calls, want 1", len(reconnected.contexts))
	}
}

func TestRecallResetsOnOtherSession(t *testing.T) {
	fake := &fakeSession{id: "s1"}
	ref := archivedRef(2, 3)
	fake.recallFunc = func(context.Context, string, string) (acpwire.RecallResult, error) {
		return acpwire.RecallResult{
			Hits:  []acpwire.RecallHit{hit(ref, "", "daemon reconnect", "")},
			Total: 1,
		}, nil
	}
	fake.contextFunc = func(context.Context, acpwire.RecallRef, string) (acpwire.RecallContext, error) {
		return acpwire.RecallContext{
			Ref:   ref,
			Turns: []acpwire.RecallTurn{{Ref: ref, Content: "the matching turn", Matched: true}},
		}, nil
	}
	p := New(fake, nil)
	typeInto(t, p, "daemon reconnect")
	press(t, p, tea.KeyPressMsg{Code: tea.KeyEnter})
	press(t, p, tea.KeyPressMsg{Code: tea.KeyEnter})
	p.toggle(ref)

	// Attaching a different session starts fresh, not on the old query.
	p.SetSession(&fakeSession{id: "s2"})
	if p.query.Value() != "" {
		t.Fatalf("query = %q after switching sessions, want cleared", p.query.Value())
	}
	if len(p.hits) != 0 {
		t.Fatalf("hits = %d after switching sessions, want cleared", len(p.hits))
	}
	if p.inspecting != nil {
		t.Fatal("inspection survived a switch to another session")
	}
	if len(p.selected) != 0 {
		t.Fatalf("selection = %d after switching sessions, want cleared", len(p.selected))
	}
	view := ansi.Strip(p.View(80, 20))
	if strings.Contains(view, "daemon reconnect") || strings.Contains(view, "the matching turn") {
		t.Fatalf("the old session's hits survived the switch:\n%s", view)
	}
}
