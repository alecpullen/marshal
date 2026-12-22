package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

type closingForge struct {
	factoryCoreForge
	closes  int
	comment string
	number  int
	err     error
}

func (f *closingForge) CloseFactoryPR(_ context.Context, _ Repo, number int, comment string, _ Credential) error {
	f.closes++
	f.number, f.comment = number, comment
	return f.err
}

// openPRItem is a stopped item with one open pull request.
func openPRItem(t *testing.T, s *FactoryStore, name string) FactoryItem {
	t.Helper()
	return statusItem(t, s, "close-"+name, func(dst *FactoryItem) error {
		dst.State = "stopped"
		dst.PRs = []FactoryPR{{Number: 7, NodeID: "node-7", HeadRef: dst.Branch, BaseRef: "main", State: "open", HeadSHA: "head", BaseSHA: "base"}}
		return nil
	})
}

// TestCloseStoppedItemLeavesPROpen proves Close is the one manual end: a
// stopped item closes without closePR, leaving its pull request open, with
// closed_by_person journaled (factory pause and close D3).
func TestCloseStoppedItemLeavesPROpen(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	item := openPRItem(t, store, "leaves")
	if err := factoryApplyCommand(&item, FactoryCommand{RequestID: "close-1", Kind: "close", Reason: "done with this", Close: &contract.FactoryCloseCommand{ClosePR: false}}, now); err != nil {
		t.Fatalf("close: %v", err)
	}
	if item.State != "closed" {
		t.Fatalf("state = %q, want closed", item.State)
	}
	if item.PRs[0].State != "open" {
		t.Fatalf("the pull request state = %q, want it left open", item.PRs[0].State)
	}
	for _, e := range item.Effects {
		if e.Kind == "close_pr" {
			t.Fatalf("a close without closePR queued a close_pr effect: %+v", e)
		}
	}
	if !historyHas(item, "closed_by_person") {
		t.Fatalf("the close journaled no closed_by_person: %+v", item.History)
	}
}

// TestCloseWithClosePRClosesAndComments proves close with closePR queues a
// close_pr effect that comments the reason on the pull request and closes it
// through the forge's FactoryPRCloser (factory pause and close D3).
func TestCloseWithClosePRClosesAndComments(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	item := openPRItem(t, store, "closes")
	if err := factoryApplyCommand(&item, FactoryCommand{RequestID: "close-2", Kind: "close", Reason: "superseded", Close: &contract.FactoryCloseCommand{ClosePR: true}}, now); err != nil {
		t.Fatalf("close: %v", err)
	}
	last := item.Effects[len(item.Effects)-1]
	if last.Kind != "close_pr" || last.Status != "prepared" || last.Comment != "superseded" {
		t.Fatalf("the close queued %+v, want a prepared close_pr carrying the reason", last)
	}
	forge := &closingForge{}
	fx := &factoryEffects{openForge: openForgeWith(forge, forge)}
	out, err := fx.Execute(context.Background(), item, last)
	if err != nil {
		t.Fatalf("execute close_pr: %v", err)
	}
	if forge.closes != 1 || forge.number != 7 || forge.comment != "superseded" {
		t.Fatalf("the forge was asked %d times, #%d %q", forge.closes, forge.number, forge.comment)
	}
	if out.PR == nil {
		t.Fatalf("the close_pr outcome carries no pull request: %+v", out)
	}
}

// TestCloseOnForgeWithoutCloserSaysSo proves a forge without
// FactoryPRCloser completes the effect saying the pull request is still open
// (factory pause and close D3).
func TestCloseOnForgeWithoutCloserSaysSo(t *testing.T) {
	now := time.Date(2026, 12, 24, 11, 0, 0, 0, time.UTC)
	item := openPRItem(t, actionStore(t), "no-closer")
	item.State = "closed"
	item.Effects = []FactoryEffect{{ID: "close-1", Kind: "close_pr", Status: "prepared", Comment: "superseded", CreatedAt: now}}
	forge := &factoryCoreForge{}
	fx := &factoryEffects{openForge: openForgeWith(forge, forge)}
	out, err := fx.Execute(context.Background(), item, item.Effects[0])
	if err != nil {
		t.Fatalf("execute close_pr: %v", err)
	}
	if !out.Confirmed || !strings.Contains(out.Error, "cannot close pull requests; it is still open") {
		t.Fatalf("the outcome = %+v, want it saying the forge cannot close it", out)
	}
}

// TestCloseWithLiveEffectGoesThroughStopping proves close on an item with an
// effect in flight goes through stopping and ends closed, not stopped
// (factory pause and close D3).
func TestCloseWithLiveEffectGoesThroughStopping(t *testing.T) {
	store := actionStore(t)
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	item := statusItem(t, store, "close-stopping", func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.Effects = []FactoryEffect{{ID: "op-1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
		return nil
	})
	if err := factoryApplyCommand(&item, FactoryCommand{RequestID: "close-3", Kind: "close", Reason: "stop it"}, now); err != nil {
		t.Fatalf("close: %v", err)
	}
	if item.State != "stopping" {
		t.Fatalf("state = %q, want stopping while an effect is in flight", item.State)
	}
}

// TestCloseRefusedOnRunningItem proves close is refused on an item that is
// still running: it is admitted only on stopped, needs_input or ready.
func TestCloseRefusedOnRunningItem(t *testing.T) {
	now := time.Date(2026, 12, 24, 13, 0, 0, 0, time.UTC)
	for _, state := range []string{"draft", "queued", "implementing", "checking", "reviewing", "repairing", "stopping", "closed", "discarded"} {
		item := statusItem(t, actionStore(t), "close-refused-"+state, func(dst *FactoryItem) error {
			dst.State = state
			return nil
		})
		err := factoryApplyCommand(&item, FactoryCommand{RequestID: "close-" + state, Kind: "close", Reason: "done"}, now)
		if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "only a stopped, waiting or ready item can be closed") {
			t.Fatalf("close on a %s item = %v, want a conflict", state, err)
		}
		if item.State != state {
			t.Fatalf("the refused close changed the item to %q", item.State)
		}
	}
}

// TestCloseRequiresReason proves close refuses a blank reason (factory pause
// and close D3).
func TestCloseRequiresReason(t *testing.T) {
	now := time.Date(2026, 12, 24, 14, 0, 0, 0, time.UTC)
	item := openPRItem(t, actionStore(t), "reason")
	err := factoryApplyCommand(&item, FactoryCommand{RequestID: "close-4", Kind: "close", Reason: "   "}, now)
	if !errors.Is(err, ErrFactoryConflict) || !strings.Contains(err.Error(), "a close needs the person's reason") {
		t.Fatalf("a blank close = %v, want a conflict naming the reason", err)
	}
	if item.State != "stopped" {
		t.Fatalf("the refused close changed the item to %q", item.State)
	}
}

// TestClosedByPersonStartsRetirementGrace proves the checkout grace is
// measured from closed_by_person, as it is from pr_closed and discarded
// (factory pause and close D3).
func TestClosedByPersonStartsRetirementGrace(t *testing.T) {
	now := time.Date(2026, 12, 24, 15, 0, 0, 0, time.UTC)
	item := openPRItem(t, actionStore(t), "grace")
	if err := factoryApplyCommand(&item, FactoryCommand{RequestID: "close-5", Kind: "close", Reason: "done"}, now); err != nil {
		t.Fatalf("close: %v", err)
	}
	if got := factoryClosedAt(item); !got.Equal(now) {
		t.Fatalf("factoryClosedAt = %s, want the closed_by_person instant %s", got, now)
	}
	if factoryRetirementDue(item, now, time.Hour) {
		t.Fatal("the grace was already due at the close instant")
	}
	if !factoryRetirementDue(item, now.Add(time.Hour), time.Hour) {
		t.Fatal("the grace was not due an hour after closed_by_person")
	}
}

// TestClosePRForgeHTTP proves the GitHub and Gitea forges comment the reason
// and close the pull request through CloseFactoryPR (factory pause and close
// D3).
func TestClosePRForgeHTTP(t *testing.T) {
	var comment, patch bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues/7/comments"):
			comment = true
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":1,"body":"superseded"}`))
		case r.Method == http.MethodPatch && strings.HasSuffix(r.URL.Path, "/pulls/7"):
			patch = true
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["state"] != "closed" {
				t.Errorf("the close payload = %v, want state closed", body)
			}
			_, _ = w.Write([]byte(`{"number":7}`))
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	for _, g := range []FactoryPRCloser{&githubForge{client: srv.Client()}, &giteaForge{client: srv.Client()}} {
		comment, patch = false, false
		if err := g.CloseFactoryPR(context.Background(), repo, 7, "superseded", Credential{}); err != nil {
			t.Fatalf("CloseFactoryPR: %v", err)
		}
		if !comment || !patch {
			t.Fatalf("comment %v, patch %v: want both", comment, patch)
		}
	}
}

// TestCloseWithLiveEffectSettlesClosed proves the stop pass finishes the stop a
// person's close started as closed, not stopped (factory pause and close D3):
// the item is resumable only while it is stopped, and the person's close has no
// resume. An open pull request is its normal shape, so the close is read from
// the journal's closed_by_person and not from the pull request alone.
func TestCloseWithLiveEffectSettlesClosed(t *testing.T) {
	ctx := context.Background()
	store := actionStore(t)
	now := time.Date(2026, 12, 24, 16, 0, 0, 0, time.UTC)
	item := statusItem(t, store, "close-settle", func(dst *FactoryItem) error {
		dst.State = "ready"
		dst.PRs = []FactoryPR{{Number: 7, NodeID: "node-7", HeadRef: dst.Branch, BaseRef: "main", State: "open", HeadSHA: "head", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{ID: "op-1", Kind: "implement", Status: "dispatched", WorkerRole: "implementer", Round: 1, ApprovalRevision: 1}}
		return nil
	})
	if err := factoryApplyCommand(&item, FactoryCommand{RequestID: "close-6", Kind: "close", Reason: "stop it"}, now); err != nil {
		t.Fatalf("close: %v", err)
	}
	if item.State != "stopping" {
		t.Fatalf("state = %q, want stopping while an effect is in flight", item.State)
	}
	// The effect in flight completes, and the stop pass then settles the item.
	stopping, err := store.Update(item.ID, "close-apply", item.Version, json.RawMessage(`{"close":true}`), func(dst *FactoryItem) error {
		*dst = item
		dst.Effects[len(dst.Effects)-1].Status = "completed"
		return nil
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	c := NewFactoryController(store, &loopEffects{store: store}, func() time.Time { return now })
	if err := c.scheduleItem(ctx, stopping); err != nil {
		t.Fatalf("settle the closed item: %v", err)
	}
	final, err := store.Get(item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if final.State != "closed" {
		t.Fatalf("state = %q, want closed: a person's close is not a pause", final.State)
	}
	if last := final.History[len(final.History)-1]; last.Kind != "closed" {
		t.Fatalf("the settle journaled %q, want the closed event", last.Kind)
	}
	// The item is closed and not resumable: nothing resumes it.
	if err := factoryApplyCommand(&final, FactoryCommand{RequestID: "resume-6", Kind: "resume", Reason: "carry on"}, now); !errors.Is(err, ErrFactoryConflict) {
		t.Fatalf("resume on the closed item = %v, want a conflict", err)
	}
}

// TestClosePRRecordsForgeState proves the pull request a close_pr effect
// closed is recorded as the forge read it back, so the journal and the forge
// agree after a person's close (factory pause and close D3).
func TestClosePRRecordsForgeState(t *testing.T) {
	now := time.Date(2026, 12, 24, 17, 0, 0, 0, time.UTC)
	item := openPRItem(t, actionStore(t), "record")
	if err := factoryApplyCommand(&item, FactoryCommand{RequestID: "close-7", Kind: "close", Reason: "superseded", Close: &contract.FactoryCloseCommand{ClosePR: true}}, now); err != nil {
		t.Fatalf("close: %v", err)
	}
	last := item.Effects[len(item.Effects)-1]
	if last.Kind != "close_pr" {
		t.Fatalf("the close queued %+v, want a close_pr effect", last)
	}
	closed := item.PRs[0]
	closed.State = "closed"
	done, err := completeFactoryEffectWithView(item, last.ID, FactoryOutcome{EffectID: last.ID, Confirmed: true, PR: &closed}, now, nil)
	if err != nil {
		t.Fatalf("complete close_pr: %v", err)
	}
	if done.PRs[0].State != "closed" {
		t.Fatalf("the recorded pull request is %q, want closed", done.PRs[0].State)
	}
}
