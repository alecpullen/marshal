package bridge

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func watchThread(t *testing.T, fx *watcherFixture, requestID string) threadRecord {
	t.Helper()
	svc, err := fx.srv.threadAvailable()
	if err != nil {
		t.Fatalf("threads unavailable: %v", err)
	}
	rec, created, err := svc.store.Create(contract.ThreadCreateRequest{
		Message: contract.PromptRequest{RequestID: requestID, Text: "plan the thing"},
	}, nil)
	if err != nil || !created {
		t.Fatalf("create thread = (%+v, %v, %v)", rec, created, err)
	}
	return rec
}

func watchOwnedItem(t *testing.T, fx *watcherFixture, id, title, threadID, state string) FactoryItem {
	t.Helper()
	item := fx.item(id, title, state)
	return fx.move(item.ID, func(dst *FactoryItem) error {
		dst.History = []FactoryEvent{{
			At:         fx.now,
			Kind:       "approve",
			Provenance: &FactoryProvenance{ThreadID: threadID},
		}}
		return nil
	})
}

func TestWatchLeavesAThreadsItems(t *testing.T) {
	fx := newWatcherFixture(t)
	rec := watchThread(t, fx, "watch-req-1")
	item := watchOwnedItem(t, fx, "watch-a", "Plan item", rec.ID, "checking")
	fx.pass()

	// A ready item on a followed thread is the thread's to report.
	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "ready"; return nil })
	fx.pass()
	if state, _ := fx.state(); len(state.Held) != 0 {
		t.Fatalf("a ready thread item was held: %+v", state.Held)
	}
	// A question the thread's agent can answer is the thread's too.
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "dec-1", Kind: "question", Question: "Which branch?", Reason: "r", CreatedAt: fx.now}
		return nil
	})
	fx.pass()
	if state, _ := fx.state(); len(state.Held) != 0 {
		t.Fatalf("a thread question was held: %+v", state.Held)
	}
	// A closed item on a followed thread is the thread's as well.
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "closed"
		dst.Decision = nil
		return nil
	})
	fx.pass()
	if state, _ := fx.state(); len(state.Held) != 0 {
		t.Fatalf("a closed thread item was held: %+v", state.Held)
	}
}

func TestWatchKeepsMechanicalStops(t *testing.T) {
	fx := newWatcherFixture(t)
	rec := watchThread(t, fx, "watch-req-1")
	item := watchOwnedItem(t, fx, "watch-a", "Plan item", rec.ID, "checking")
	fx.pass()

	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "recovering"; return nil })
	fx.pass()
	state, _ := fx.state()
	if len(state.Held) != 1 || state.Held[0].To != "recovering" {
		t.Fatalf("recovering held = %+v, want the item", state.Held)
	}
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "dec-ci", Kind: "ci_wait", Question: "checks?", Reason: "waiting on CI", CreatedAt: fx.now}
		return nil
	})
	fx.pass()
	state, _ = fx.state()
	if len(state.Held) != 1 || state.Held[0].To != "needs_input" {
		t.Fatalf("ci_wait held = %+v, want the item at needs_input", state.Held)
	}
}

func TestWatchKeepsItemsItWasAskedAbout(t *testing.T) {
	fx := newWatcherFixture(t)
	rec := watchThread(t, fx, "watch-req-1")
	item := watchOwnedItem(t, fx, "watch-a", "Plan item", rec.ID, "checking")
	fx.pass()

	svc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.watch.PutCommitment(contract.MarshalCommitment{
		Title: "Watch the plan item", ItemIDs: []string{item.ID},
	}); err != nil {
		t.Fatalf("put commitment: %v", err)
	}
	fx.move(item.ID, func(dst *FactoryItem) error { dst.State = "ready"; return nil })
	fx.pass()
	state, _ := fx.state()
	if len(state.Held) != 1 {
		t.Fatalf("held = %+v, want the item the person asked about", state.Held)
	}
}

func TestWatchTakesAClosedThreadsQuestion(t *testing.T) {
	fx := newWatcherFixture(t)
	rec := watchThread(t, fx, "watch-req-1")
	item := watchOwnedItem(t, fx, "watch-a", "Plan item", rec.ID, "checking")
	fx.pass()

	svc, err := fx.srv.threadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.Update(rec.ID, func(r *threadRecord) bool {
		r.Closed = true
		return true
	}); err != nil {
		t.Fatal(err)
	}
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "dec-1", Kind: "question", Question: "Which branch?", Reason: "r", CreatedAt: fx.now}
		return nil
	})
	fx.pass()
	state, _ := fx.state()
	if len(state.Held) != 1 {
		t.Fatalf("held = %+v, want one notable for the closed thread's question", state.Held)
	}
	if state.Held[0].Detail != "its thread could not take its question" {
		t.Fatalf("held detail = %q, want the hand-back's words", state.Held[0].Detail)
	}
	follow, err := svc.store.Follow(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := follow.HandedBack["dec-1"]; !ok {
		t.Fatalf("follow record = %+v, want dec-1 handed back", follow)
	}

	fx.pass()
	if state, _ := fx.state(); len(state.Held) != 1 {
		t.Fatalf("next pass held = %+v, want no second notable", state.Held)
	}
}

func TestWatchTakesAFailedThreadsQuestion(t *testing.T) {
	fx := newWatcherFixture(t)
	rec := watchThread(t, fx, "watch-req-1")
	item := watchOwnedItem(t, fx, "watch-a", "Plan item", rec.ID, "checking")
	fx.pass()

	// The question comes while the thread can still take it: Factory watch
	// leaves it to the thread.
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "dec-1", Kind: "question", Question: "Which branch?", Reason: "r", CreatedAt: fx.now}
		return nil
	})
	fx.pass()
	if state, _ := fx.state(); len(state.Held) != 0 {
		t.Fatalf("a followed thread's question was held: %+v", state.Held)
	}

	// Then the thread fails: the question is Factory watch's now.
	svc, err := fx.srv.threadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.Update(rec.ID, func(r *threadRecord) bool {
		r.Failure = "the agent could not start"
		return true
	}); err != nil {
		t.Fatal(err)
	}
	fx.pass()
	state, _ := fx.state()
	if len(state.Held) != 1 || state.Held[0].To != "needs_input" {
		t.Fatalf("held = %+v, want the failed thread's question", state.Held)
	}
	if state.Held[0].Detail != "its thread could not take its question" {
		t.Fatalf("held detail = %q, want the hand-back's words", state.Held[0].Detail)
	}
	fx.pass()
	if state, _ := fx.state(); len(state.Held) != 1 {
		t.Fatalf("next pass held = %+v, want no second notable", state.Held)
	}
}

func TestWatchHandsBackOnlyWhatWasKept(t *testing.T) {
	fx := newWatcherFixture(t)
	rec := watchThread(t, fx, "watch-req-1")
	item := watchOwnedItem(t, fx, "watch-a", "Plan item", rec.ID, "checking")
	fx.pass()

	svc, err := fx.srv.threadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.Update(rec.ID, func(r *threadRecord) bool {
		r.Closed = true
		return true
	}); err != nil {
		t.Fatal(err)
	}
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "dec-1", Kind: "question", Question: "Which branch?", Reason: "r", CreatedAt: fx.now}
		return nil
	})

	watchSvc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatal(err)
	}
	// A regular file where the watch directory would be makes the write fail.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	goodPath := watchSvc.watch.path
	watchSvc.watch.path = filepath.Join(blocker, "watch.json")
	fx.pass()
	follow, err := svc.store.Follow(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(follow.HandedBack) != 0 {
		t.Fatalf("a pass whose state was not kept marked %+v handed back", follow.HandedBack)
	}
	if state, _ := fx.state(); len(state.Held) != 0 {
		t.Fatalf("a pass whose state was not kept left held = %+v", state.Held)
	}

	watchSvc.watch.path = goodPath
	fx.pass()
	follow, err = svc.store.Follow(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := follow.HandedBack["dec-1"]; !ok {
		t.Fatalf("follow record = %+v, want the question handed back on the next pass", follow)
	}
	if state, _ := fx.state(); len(state.Held) != 1 {
		t.Fatalf("held = %+v, want the question held", state.Held)
	}
}

var _ = time.Time{}

// TestAHandBackAlreadyInTheStateIsRecorded: a pass whose computed state already
// holds the hand-back writes nothing, and still records it once.
func TestAHandBackAlreadyInTheStateIsRecorded(t *testing.T) {
	fx := newWatcherFixture(t)
	rec := watchThread(t, fx, "watch-req-1")
	item := watchOwnedItem(t, fx, "watch-a", "Plan item", rec.ID, "checking")
	fx.pass()

	svc, err := fx.srv.threadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.Update(rec.ID, func(r *threadRecord) bool {
		r.Closed = true
		return true
	}); err != nil {
		t.Fatal(err)
	}
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "dec-1", Kind: "question", Question: "Which branch?", Reason: "r", CreatedAt: fx.now}
		return nil
	})
	// The state already carries the hand-back (as after a pass whose follow
	// write was lost), but the follow record has none.
	fx.pass()
	if err := svc.store.UpdateFollow(rec.ID, func(r *threadFollowRecord) bool {
		if len(r.HandedBack) == 0 {
			return false
		}
		r.HandedBack = nil
		return true
	}); err != nil {
		t.Fatal(err)
	}

	fx.pass()
	follow, err := svc.store.Follow(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := follow.HandedBack["dec-1"]; !ok {
		t.Fatalf("follow record = %+v, want the already-held hand-back recorded", follow)
	}
	if state, _ := fx.state(); len(state.Held) != 1 {
		t.Fatalf("held = %+v, want the one hand-back", state.Held)
	}
}

func TestAFailedWriteRecordsNoHandBack(t *testing.T) {
	fx := newWatcherFixture(t)
	rec := watchThread(t, fx, "watch-req-1")
	item := watchOwnedItem(t, fx, "watch-a", "Plan item", rec.ID, "checking")
	fx.pass()

	svc, err := fx.srv.threadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.Update(rec.ID, func(r *threadRecord) bool {
		r.Closed = true
		return true
	}); err != nil {
		t.Fatal(err)
	}
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "dec-1", Kind: "question", Question: "Which branch?", Reason: "r", CreatedAt: fx.now}
		return nil
	})
	watchSvc, err := fx.srv.coordinatorAvailable()
	if err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	watchSvc.watch.path = filepath.Join(blocker, "watch.json")
	fx.pass()
	follow, err := svc.store.Follow(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(follow.HandedBack) != 0 {
		t.Fatalf("a failed write recorded %+v handed back", follow.HandedBack)
	}
}

func TestAHandBackIsToldOnce(t *testing.T) {
	fx := newWatcherFixture(t)
	rec := watchThread(t, fx, "watch-req-1")
	item := watchOwnedItem(t, fx, "watch-a", "Plan item", rec.ID, "checking")
	fx.pass()

	svc, err := fx.srv.threadAvailable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.store.Update(rec.ID, func(r *threadRecord) bool {
		r.Closed = true
		return true
	}); err != nil {
		t.Fatal(err)
	}
	fx.move(item.ID, func(dst *FactoryItem) error {
		dst.State = "needs_input"
		dst.Decision = &FactoryDecision{ID: "dec-1", Kind: "question", Question: "Which branch?", Reason: "r", CreatedAt: fx.now}
		return nil
	})
	fx.pass()
	follow, err := svc.store.Follow(rec.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := follow.HandedBack["dec-1"]; !ok {
		t.Fatalf("follow record = %+v, want dec-1 handed back", follow)
	}
	state, _ := fx.state()
	if len(state.Held) != 1 {
		t.Fatalf("held = %+v, want the one hand-back", state.Held)
	}
	fx.pass()
	if state, _ := fx.state(); len(state.Held) != 1 {
		t.Fatalf("next pass held = %+v, want no second hand-back", state.Held)
	}
}
