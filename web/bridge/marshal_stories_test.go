package bridge

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// These tests pin one item's story (docs/studio-transcripts M1 to M4): the
// bridge's words for what the journal records, and nothing else.

func TestMarshalStoryOfARepairedItem(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	item := FactoryItem{
		ID:    "item-a",
		Title: "Ship the parser fix",
		State: "closed",
		Effects: []FactoryEffect{
			{ID: "e-review-1", Kind: "review", CreatedAt: at.Add(5 * time.Minute)},
			{ID: "e-ready", Kind: "set_ready", CreatedAt: at.Add(20 * time.Minute)},
			{ID: "e-review-2", Kind: "review", CreatedAt: at.Add(15 * time.Minute)},
		},
		Rounds: []FactoryRound{
			{Number: 1, StartedAt: at, Causes: []string{"first"}},
			{Number: 2, StartedAt: at.Add(10 * time.Minute), Causes: []string{"review"}},
		},
		History: []FactoryEvent{
			{Kind: "approve", At: at.Add(1 * time.Minute)},
			{Kind: "effect_completed", EffectID: "e-ready", At: at.Add(20 * time.Minute)},
			{Kind: "completion_merge_confirmed", At: at.Add(25 * time.Minute)},
			{Kind: "pr_closed", Message: "external PR merged #12", At: at.Add(26 * time.Minute)},
		},
	}
	story, ok := marshalStoryOf(item)
	if !ok {
		t.Fatal("a repaired and merged item made no story")
	}
	want := []string{
		"Work started",
		"Approved",
		"Review started",
		"The reviewer sent it back",
		"Review started",
		"Ready to merge",
		"Merged",
	}
	got := make([]string, 0, len(story.Lines))
	merged := 0
	for _, line := range story.Lines {
		got = append(got, line.Text)
		if line.Text == "Merged" {
			merged++
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("texts = %q, want %q", got, want)
	}
	if merged != 1 {
		t.Fatalf("Merged appears %d times, want one", merged)
	}
	if story.Repairs != 1 {
		t.Fatalf("repairs = %d, want 1", story.Repairs)
	}
	if story.SettledAt == nil || !story.SettledAt.Equal(story.UpdatedAt) {
		t.Fatalf("settledAt = %v, updatedAt = %v, want the item settled when it closed", story.SettledAt, story.UpdatedAt)
	}
	if story.ID != "item-a" || story.ItemID != "item-a" || story.Title != "Ship the parser fix" {
		t.Fatalf("story identity = %+v", story)
	}
	if !story.OpenedAt.Equal(at) || !story.UpdatedAt.Equal(at.Add(25*time.Minute)) {
		t.Fatalf("openedAt = %v updatedAt = %v", story.OpenedAt, story.UpdatedAt)
	}
}

func TestMarshalStorySkipsInternalEntries(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	item := FactoryItem{
		ID:    "item-b",
		Title: "Harden the CLI",
		State: "checking",
		History: []FactoryEvent{
			{Kind: "park", At: at},
			{Kind: "spawn", At: at.Add(time.Minute)},
			{Kind: "retirement_due", At: at.Add(2 * time.Minute)},
			{Kind: "turn_collecting", At: at.Add(3 * time.Minute)},
			{Kind: "recovery", At: at.Add(4 * time.Minute)},
			{Kind: "route_changed", At: at.Add(5 * time.Minute)},
		},
	}
	if story, ok := marshalStoryOf(item); ok {
		t.Fatalf("internal entries made a story: %+v", story)
	}
}

func TestMarshalStoryBy(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		ev   FactoryEvent
		want string
	}{
		{"the person", FactoryEvent{Kind: "approve", At: at}, contract.MarshalStoryByPerson},
		{"an MCP client", FactoryEvent{Kind: "approve", At: at,
			Provenance: &FactoryProvenance{ClientID: "c-1", Action: "approve"}}, contract.MarshalStoryByAgent},
		{"a session", FactoryEvent{Kind: "approve", At: at,
			Provenance: &FactoryProvenance{SessionID: "s-1"}}, contract.MarshalStoryByAgent},
		{"Marshal's limits", FactoryEvent{Kind: "retry", At: at,
			Provenance: &FactoryProvenance{ClientID: "c-1", AuthorityOrigin: factoryAuthorityOriginMarshalLimits}}, contract.MarshalStoryByMarshal},
		{"Marshal's card", FactoryEvent{Kind: "approve", At: at,
			Provenance: &FactoryProvenance{ClientID: "c-1", RequestID: "marshal-answer-dec-1"}}, contract.MarshalStoryByMarshal},
	}
	for _, row := range cases {
		if got := marshalStoryBy(row.ev); got != row.want {
			t.Errorf("%s: by = %q, want %q", row.name, got, row.want)
		}
	}
	// The by reaches the line the event makes too.
	line, ok := marshalStoryEventLine(cases[1].ev, nil)
	if !ok || line.By != contract.MarshalStoryByAgent {
		t.Errorf("an MCP client's approval line = %+v (ok=%v), want by agent", line, ok)
	}
}

func TestMarshalStoryNeedsYou(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		ev   FactoryEvent
		text string
	}{
		{"a question", FactoryEvent{Kind: "question", At: at}, "It asked a question"},
		{"a failure", FactoryEvent{Kind: "worker_failed", At: at}, "It stopped and needs you"},
	}
	for _, row := range cases {
		line, ok := marshalStoryEventLine(row.ev, nil)
		if !ok {
			t.Errorf("%s made no line", row.name)
			continue
		}
		if line.Kind != contract.MarshalStoryNeedsYou || line.Text != row.text || line.By != contract.MarshalStoryByFactory {
			t.Errorf("%s = %+v, want a factory needs_you line %q", row.name, line, row.text)
		}
	}
	// A conflict that names an effect is a note about it, not a question.
	if line, ok := marshalStoryEventLine(FactoryEvent{Kind: "restack_conflict", EffectID: "e-1", At: at}, nil); ok {
		t.Errorf("a restack_conflict naming an effect made a line: %+v", line)
	}
	// The three decision kinds the factory settles itself make no line.
	for _, kind := range []string{"recovery", "ci_unavailable", "delivery_decision"} {
		if line, ok := marshalStoryEventLine(FactoryEvent{Kind: kind, At: at}, nil); ok {
			t.Errorf("%s made a line: %+v", kind, line)
		}
	}
}

func TestAPlanChangeIsAStoryLine(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		ev   FactoryEvent
		kind string
		text string
	}{
		{"approved", FactoryEvent{Kind: "revision_authorized", EffectID: "rev-1", At: at},
			contract.MarshalStoryPlanChangeApproved, "Plan change approved"},
		{"declined", FactoryEvent{Kind: "revision_rejected", EffectID: "rev-1", At: at},
			contract.MarshalStoryPlanChangeDeclined, "Plan change declined"},
	}
	for _, row := range cases {
		t.Run(row.name, func(t *testing.T) {
			line, ok := marshalStoryEventLine(row.ev, nil)
			if !ok {
				t.Fatalf("%s made no line", row.name)
			}
			if line.Kind != row.kind || line.Text != row.text || line.By != contract.MarshalStoryByPerson {
				t.Fatalf("%s = %+v, want %q by the person", row.name, line, row.text)
			}
		})
	}
	// A proposal merely withdrawn is not an answer by the person, and makes no
	// approved or declined line.
	if line, ok := marshalStoryEventLine(FactoryEvent{Kind: "revision_superseded", EffectID: "rev-1", At: at}, nil); ok {
		t.Fatalf("superseded made a line: %+v", line)
	}
}

func TestMarshalStoryNone(t *testing.T) {
	at := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	draft := FactoryItem{ID: "item-draft", Title: "A draft", State: "draft", Draft: FactoryCreate{Title: "A draft"}}
	if story, ok := marshalStoryOf(draft); ok {
		t.Fatalf("a draft made a story: %+v", story)
	}
	discarded := FactoryItem{
		ID:      "item-thrown-away",
		Title:   "Thrown away",
		State:   "discarded",
		History: []FactoryEvent{{Kind: "approve", At: at}},
	}
	if story, ok := marshalStoryOf(discarded); ok {
		t.Fatalf("a discarded item made a story: %+v", story)
	}
}

// countingStoryReader records the sequence each read asks from, so a test says
// what the cache reread rather than hoping.
type countingStoryReader struct {
	inner factoryChangesReader
	seqs  []uint64
}

func (r *countingStoryReader) ChangedSince(seq uint64) ([]FactoryItem, uint64, time.Time) {
	r.seqs = append(r.seqs, seq)
	return r.inner.ChangedSince(seq)
}

func storiesOfFixture(t *testing.T, fx *watcherFixture, path string) contract.MarshalStories {
	t.Helper()
	rec := doReq(t, fx.srv, http.MethodGet, path, nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
	}
	var out contract.MarshalStories
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode stories: %v", err)
	}
	return out
}

func TestMarshalStoriesWindow(t *testing.T) {
	fx := newWatcherFixture(t)
	base := fx.now
	oldItem := fx.item("story-old", "Old story", "checking")
	fx.move(oldItem.ID, func(dst *FactoryItem) error {
		dst.History = append(dst.History, FactoryEvent{Kind: "approve", At: base.Add(-48 * time.Hour)})
		return nil
	})
	newItem := fx.item("story-new", "New story", "checking")
	fx.move(newItem.ID, func(dst *FactoryItem) error {
		dst.State = "closed"
		dst.History = append(dst.History,
			FactoryEvent{Kind: "approve", At: base.Add(-48 * time.Hour)},
			FactoryEvent{Kind: "completion_merge_confirmed", At: base.Add(-time.Hour)})
		return nil
	})

	got := storiesOfFixture(t, fx, "/api/marshal/stories")
	if len(got.Stories) != 1 || got.Stories[0].ID != newItem.ID {
		t.Fatalf("stories = %+v, want only the one updated inside the window", got.Stories)
	}
	story := got.Stories[0]
	if !story.OpenedAt.Equal(base.Add(-48 * time.Hour)) {
		t.Fatalf("openedAt = %v, want the first line kept even before the window", story.OpenedAt)
	}
	texts := make([]string, 0, len(story.Lines))
	for _, line := range story.Lines {
		texts = append(texts, line.Text)
	}
	if !reflect.DeepEqual(texts, []string{"Approved", "Merged"}) {
		t.Fatalf("lines = %q, want the story in full", texts)
	}
}

func TestMarshalStoriesReadsOnlyChanges(t *testing.T) {
	fx := newWatcherFixture(t)
	base := fx.now
	first := fx.item("cache-a", "Cache A", "checking")
	fx.move(first.ID, func(dst *FactoryItem) error {
		dst.History = append(dst.History, FactoryEvent{Kind: "approve", At: base})
		return nil
	})
	second := fx.item("cache-b", "Cache B", "checking")
	fx.move(second.ID, func(dst *FactoryItem) error {
		dst.History = append(dst.History, FactoryEvent{Kind: "approve", At: base})
		return nil
	})

	reader := &countingStoryReader{inner: fx.store}
	cache := &marshalStoryCache{}
	one := cache.read(reader)
	if len(reader.seqs) != 1 || reader.seqs[0] != 0 {
		t.Fatalf("first read asked from %v, want one read from 0", reader.seqs)
	}
	if len(one) != 2 {
		t.Fatalf("first read answered %d stories, want 2", len(one))
	}
	seq := cache.seq
	two := cache.read(reader)
	if len(reader.seqs) != 2 || reader.seqs[1] != seq {
		t.Fatalf("second read asked from %v, want from %d", reader.seqs, seq)
	}
	if len(two) != 2 {
		t.Fatalf("second read answered %d stories, want 2", len(two))
	}
	var firstBefore contract.MarshalStory
	for _, story := range two {
		if story.ID == first.ID {
			firstBefore = story
		}
	}
	if len(firstBefore.Lines) != 1 {
		t.Fatalf("cache-a story = %+v, want one line", firstBefore)
	}

	// Only the moved item's story changes.
	fx.move(second.ID, func(dst *FactoryItem) error {
		dst.History = append(dst.History, FactoryEvent{Kind: "completion_merge_confirmed", At: fx.now})
		return nil
	})
	three := cache.read(reader)
	if len(reader.seqs) != 3 || reader.seqs[2] != seq {
		t.Fatalf("third read asked from %v, want from %d", reader.seqs, seq)
	}
	for _, story := range three {
		switch story.ID {
		case first.ID:
			if len(story.Lines) != 1 || !story.UpdatedAt.Equal(firstBefore.UpdatedAt) {
				t.Errorf("cache-a changed without moving: %+v", story)
			}
		case second.ID:
			if len(story.Lines) != 2 {
				t.Errorf("cache-b story = %+v, want both lines", story)
			}
		default:
			t.Errorf("unexpected story %q", story.ID)
		}
	}
}

func TestMarshalStoriesCarryMarshalsActions(t *testing.T) {
	fx := newWatcherFixture(t)
	base := fx.now
	item := fx.item("action-a", "Retry the parser fix", "stopped")
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.History = append(dst.History, FactoryEvent{Kind: "retry", At: base,
			Provenance: &FactoryProvenance{ClientID: "c", AuthorityOrigin: factoryAuthorityOriginMarshalLimits}})
		return nil
	})
	untouched := fx.item("action-b", "A draft", "draft")
	store, err := fx.srv.marshalWatchAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if err := store.RecordAction(contract.MarshalAction{
		Kind: "retry", ItemID: item.ID, Title: item.Title,
		Reason: "the provider timed out", At: base,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.RecordAction(contract.MarshalAction{
		Kind: "create_draft", ItemID: untouched.ID, Title: "A new draft", At: base,
	}); err != nil {
		t.Fatal(err)
	}

	got := storiesOfFixture(t, fx, "/api/marshal/stories")
	var retried, made *contract.MarshalStory
	for i := range got.Stories {
		switch got.Stories[i].ID {
		case item.ID:
			retried = &got.Stories[i]
		case untouched.ID:
			made = &got.Stories[i]
		}
	}
	if retried == nil {
		t.Fatalf("no story for %s: %+v", item.ID, got.Stories)
	}
	if len(retried.Lines) != 1 {
		t.Fatalf("retry story lines = %+v, want the action line alone", retried.Lines)
	}
	line := retried.Lines[0]
	if line.Kind != contract.MarshalStoryMarshal || line.By != contract.MarshalStoryByMarshal ||
		line.Text != "Marshal tried it again: the provider timed out" {
		t.Fatalf("retry line = %+v", line)
	}
	if made == nil {
		t.Fatalf("an action on an item with no story made none: %+v", got.Stories)
	}
	if made.Title != "A new draft" || len(made.Lines) != 1 || made.Lines[0].Text != "Marshal wrote this plan" {
		t.Fatalf("made story = %+v", made)
	}
}

func TestMarshalStoriesFactoryStopped(t *testing.T) {
	fx := newWatcherFixture(t)
	base := fx.now
	store, err := fx.srv.marshalWatchAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.WatcherApply(func(w *marshalWatcherEdit) (bool, bool) {
		w.Watching.Updates = append([]contract.MarshalUpdate{{
			ID: "upd-stop-1", At: base, Cause: contract.MarshalUpdateFactoryStopped,
		}}, w.Watching.Updates...)
		return true, true
	}); err != nil {
		t.Fatal(err)
	}

	got := storiesOfFixture(t, fx, "/api/marshal/stories")
	var found *contract.MarshalStory
	for i := range got.Stories {
		if got.Stories[i].ID == "upd-stop-1" {
			found = &got.Stories[i]
		}
	}
	if found == nil {
		t.Fatalf("no story for the factory stop: %+v", got.Stories)
	}
	if found.Title != "The factory" || found.ItemID != "" {
		t.Fatalf("factory story = %+v, want the factory itself", found)
	}
	if len(found.Lines) != 1 || found.Lines[0].Kind != contract.MarshalStoryScheduler ||
		found.Lines[0].Text != "The factory stopped, or a pass was stuck" ||
		found.Lines[0].By != contract.MarshalStoryByFactory {
		t.Fatalf("factory line = %+v", found.Lines)
	}
}

func TestMarshalStoriesBadSince(t *testing.T) {
	fx := newWatcherFixture(t)
	rec := doReq(t, fx.srv, http.MethodGet, "/api/marshal/stories?since=not-a-time", nil, nil)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a bad since = %d %s, want 400", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "invalid_input") {
		t.Fatalf("bad since body = %s, want invalid_input", rec.Body)
	}
}
