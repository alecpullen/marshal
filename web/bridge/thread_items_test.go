package bridge

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// seedWorkItem creates one work item with the given thread provenance, state
// and first event time, so a test can read it as a thread's item.
func (fx *threadAccessFixture) seedWorkItem(t *testing.T, threadID, title, state string, at time.Time, fn func(*FactoryItem)) FactoryItem {
	t.Helper()
	fx.seq++
	req := factoryReqNamed(fmt.Sprintf("items-%d", fx.seq), title)
	req.Config.ProjectRoot = fx.root
	item, err := fx.store.Create(req, at)
	if err != nil {
		t.Fatalf("create work item %s: %v", title, err)
	}
	history := []FactoryEvent{{At: at, Kind: "approve"}}
	if threadID != "" {
		history[0].Provenance = &FactoryProvenance{ThreadID: threadID}
	}
	saved, err := fx.store.Update(item.ID, fmt.Sprintf("items-seed-%d", fx.seq), item.Version, []byte(`{}`), func(dst *FactoryItem) error {
		dst.Title = title
		dst.State = state
		dst.History = history
		if fn != nil {
			fn(dst)
		}
		return nil
	}, at.Add(time.Minute))
	if err != nil {
		t.Fatalf("seed work item %s: %v", title, err)
	}
	return saved
}

func TestThreadItemsAreTheThreadsOwn(t *testing.T) {
	fx := newThreadReadyFixture(t)
	base := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	early := fx.seedWorkItem(t, "thread-a", "A early", "checking", base, nil)
	late := fx.seedWorkItem(t, "thread-a", "A late", "checking", base.Add(time.Hour), nil)
	other := fx.seedWorkItem(t, "thread-b", "B", "checking", base, nil)
	fx.seedWorkItem(t, "", "Nobody", "checking", base, nil)

	a := fx.srv.threadItemsFor("thread-a")
	if len(a) != 2 || a[0].view.ID != early.ID || a[1].view.ID != late.ID {
		t.Fatalf("thread-a items = %+v, want its two, oldest first", a)
	}
	b := fx.srv.threadItemsFor("thread-b")
	if len(b) != 1 || b[0].view.ID != other.ID {
		t.Fatalf("thread-b items = %+v, want only its own", b)
	}
	if none := fx.srv.threadItemsFor("thread-c"); len(none) != 0 {
		t.Fatalf("thread-c items = %+v, want none", none)
	}
}

func TestThreadItemsLeaveOutDiscarded(t *testing.T) {
	fx := newThreadReadyFixture(t)
	base := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	fx.seedWorkItem(t, "thread-a", "Thrown away", "discarded", base, nil)
	kept := fx.seedWorkItem(t, "thread-a", "Kept", "checking", base.Add(time.Minute), nil)

	items := fx.srv.threadItemsFor("thread-a")
	if len(items) != 1 || items[0].view.ID != kept.ID {
		t.Fatalf("items = %+v, want only the kept one", items)
	}
}

func TestThreadItemOutcome(t *testing.T) {
	fx := newThreadReadyFixture(t)
	base := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	merged := fx.seedWorkItem(t, "thread-a", "Merged", "closed", base, func(dst *FactoryItem) {
		dst.History = append(dst.History, FactoryEvent{
			At: base.Add(time.Minute), Kind: "completion_merge_confirmed",
		})
	})
	closed := fx.seedWorkItem(t, "thread-a", "Closed", "closed", base.Add(2*time.Minute), func(dst *FactoryItem) {
		dst.History = append(dst.History, FactoryEvent{
			At: base.Add(3 * time.Minute), Kind: "closed_by_person",
		})
	})
	running := fx.seedWorkItem(t, "thread-a", "Running", "checking", base.Add(4*time.Minute), nil)

	items := fx.srv.threadItemsFor("thread-a")
	if len(items) != 3 {
		t.Fatalf("items = %d, want 3", len(items))
	}
	got := map[string]threadItem{}
	for _, item := range items {
		got[item.view.ID] = item
	}
	if outcome := got[merged.ID].view.Outcome; outcome != contract.ThreadItemMerged {
		t.Fatalf("merged outcome = %q, want merged", outcome)
	}
	if outcome := got[closed.ID].view.Outcome; outcome != contract.ThreadItemClosed {
		t.Fatalf("closed outcome = %q, want closed", outcome)
	}
	if outcome := got[running.ID].view.Outcome; outcome != "" {
		t.Fatalf("running outcome = %q, want none", outcome)
	}
}

func TestThreadDone(t *testing.T) {
	ended := threadItem{view: contract.ThreadItem{ID: "one", Outcome: contract.ThreadItemMerged}}
	open := threadItem{view: contract.ThreadItem{ID: "two", State: "checking"}}
	if threadItemsDone(nil) {
		t.Fatal("no items reported done")
	}
	if threadItemsDone([]threadItem{ended, open}) {
		t.Fatal("one open item reported done")
	}
	if !threadItemsDone([]threadItem{ended, {view: contract.ThreadItem{ID: "three", Outcome: contract.ThreadItemClosed}}}) {
		t.Fatal("all ended items not reported done")
	}
}

func TestThreadItemsLine(t *testing.T) {
	item := func(state, outcome string) threadItem {
		return threadItem{view: contract.ThreadItem{State: state, Outcome: outcome}}
	}
	cases := []struct {
		name  string
		items []threadItem
		want  string
	}{
		{"one needs you", []threadItem{item("needs_input", "")}, "1 needs you"},
		{"two need you", []threadItem{item("needs_input", ""), item("needs_input", "")}, "2 need you"},
		{"one ready", []threadItem{item("ready", "")}, "1 ready to merge"},
		{"two ready", []threadItem{item("ready", ""), item("ready", "")}, "2 ready to merge"},
		{"one in progress", []threadItem{item("checking", "")}, "1 in progress"},
		{"two in progress", []threadItem{item("checking", ""), item("repairing", "")}, "2 in progress"},
		{"one draft", []threadItem{item("draft", "")}, "1 waiting for your approval"},
		{"two draft", []threadItem{item("draft", ""), item("draft", "")}, "2 waiting for your approval"},
		{"one paused", []threadItem{item("stopped", "")}, "1 paused"},
		{"two paused", []threadItem{item("stopped", ""), item("stopped", "")}, "2 paused"},
		{"one merged", []threadItem{item("closed", contract.ThreadItemMerged)}, "1 merged"},
		{"two merged", []threadItem{item("closed", contract.ThreadItemMerged), item("closed", contract.ThreadItemMerged)}, "2 merged"},
		{"one closed", []threadItem{item("closed", contract.ThreadItemClosed)}, "1 closed"},
		{"two closed", []threadItem{item("closed", contract.ThreadItemClosed), item("closed", contract.ThreadItemClosed)}, "2 closed"},
		{"mix", []threadItem{
			item("needs_input", ""),
			item("ready", ""),
			item("checking", ""),
			item("draft", ""),
			item("stopped", ""),
			item("closed", contract.ThreadItemMerged),
			item("closed", contract.ThreadItemClosed),
		}, "1 needs you, 1 ready to merge, 1 in progress, 1 waiting for your approval, 1 paused, 1 merged, 1 closed"},
		{"done", []threadItem{
			item("closed", contract.ThreadItemMerged),
			item("closed", contract.ThreadItemClosed),
		}, "1 merged, 1 closed"},
	}
	for _, tc := range cases {
		if got := threadItemsLine(tc.items); got != tc.want {
			t.Errorf("%s: line = %q, want %q", tc.name, got, tc.want)
		}
	}
	if line := threadItemsLine(nil); line != "" {
		t.Fatalf("no items line = %q, want empty", line)
	}
}

func TestThreadLineFollowsItsItems(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	token := fx.enroll(t, rec)
	cardID, _, _, _ := fx.makeTwoPlanCard(t, rec, token)
	fx.clearPending(t, rec)

	before := fx.srv.threadView(rec)
	if before.State != contract.ThreadPlansReady || before.Line != "2 plans ready for you" {
		t.Fatalf("open card view = %q %q, want the card's own line", before.State, before.Line)
	}
	resp, _ := fx.pressCard(t, rec, cardID, contract.ThreadPressStart)
	if resp.Code != http.StatusOK {
		t.Fatalf("press = %d %s", resp.Code, resp.Body.String())
	}
	current, err := fx.threads().store.Get(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	after := fx.srv.threadView(current)
	items := fx.srv.threadItemsFor(rec.ID)
	want := threadItemsLine(items)
	if want == "" {
		t.Fatal("the pressed thread has no items")
	}
	if after.State != contract.ThreadIdle || after.Line != want {
		t.Fatalf("pressed view = %q %q, want idle %q", after.State, after.Line, want)
	}
}

func TestThreadProgressRoute(t *testing.T) {
	fx := newThreadReadyFixture(t)
	rec := fx.newThread(fx.projectID)
	base := time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)
	old := fx.seedWorkItem(t, rec.ID, "Old story", "checking", base, nil)
	recent := fx.seedWorkItem(t, rec.ID, "Recent story", "checking", base.Add(48*time.Hour), nil)

	resp := doReq(t, fx.srv, http.MethodGet, "/api/threads/"+rec.ID+"/progress", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("progress = %d %s", resp.Code, resp.Body.String())
	}
	var out contract.ThreadProgress
	if err := json.Unmarshal(resp.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode progress: %v", err)
	}
	if len(out.Stories) != 2 || out.Stories[0].ID != old.ID || out.Stories[1].ID != recent.ID {
		t.Fatalf("stories = %+v, want both, oldest first", out.Stories)
	}
	if len(out.Stories[0].Lines) == 0 {
		t.Fatalf("old story = %+v, want its lines", out.Stories[0])
	}

	empty := fx.newThread(fx.projectID)
	resp = doReq(t, fx.srv, http.MethodGet, "/api/threads/"+empty.ID+"/progress", nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("empty progress = %d %s", resp.Code, resp.Body.String())
	}
	if got := resp.Body.String(); !containsJSONStoriesEmpty(got) {
		t.Fatalf("empty progress body = %s, want an empty stories list", got)
	}

	unknown := doReq(t, fx.srv, http.MethodGet, "/api/threads/no-such-thread/progress", nil, nil)
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown progress = %d %s, want 404", unknown.Code, unknown.Body.String())
	}
}

func containsJSONStoriesEmpty(body string) bool {
	var out contract.ThreadProgress
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		return false
	}
	return out.Stories != nil && len(out.Stories) == 0
}

// failRoot is never used here; keep helpers local to this file.
var _ = httptest.ResponseRecorder{}

func TestThreadItemCacheReadsOnlyChanges(t *testing.T) {
	fx := newThreadReadyFixture(t)
	base := time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	item := fx.seedWorkItem(t, "thread-a", "Cached item", "checking", base, nil)

	reader := &countingStoryReader{inner: fx.store}
	cache := &threadItemCache{}
	all, rev := cache.read(reader)
	if len(reader.seqs) != 1 || reader.seqs[0] != 0 {
		t.Fatalf("first read asked from %v, want one read from 0", reader.seqs)
	}
	if len(all["thread-a"]) != 1 || all["thread-a"][0].view.ID != item.ID {
		t.Fatalf("first read answered %+v, want the item", all)
	}
	seq := cache.seq

	_, again := cache.read(reader)
	if len(reader.seqs) != 2 || reader.seqs[1] != seq {
		t.Fatalf("second read asked from %v, want from %d", reader.seqs, seq)
	}
	if again != rev {
		t.Fatalf("second read revision = %d, want %d unchanged", again, rev)
	}

	fx.store.Update(item.ID, "cache-move", item.Version, []byte(`{}`), func(dst *FactoryItem) error {
		dst.State = "ready"
		return nil
	}, base.Add(time.Minute))
	all, moved := cache.read(reader)
	if moved == rev {
		t.Fatalf("revision = %d after a change, want it to move", moved)
	}
	if got := all["thread-a"][0].view.State; got != "ready" {
		t.Fatalf("state = %q, want ready", got)
	}
}
