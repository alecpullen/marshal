package bridge

import (
	"encoding/json"
	"net/http"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

// timelineRoute builds the timeline route over one journal, with the clock
// pinned: the window a request is served over is arithmetic on the controller's
// now, so a test that did not pin it would measure the wall clock.
func timelineRoute(t *testing.T) (*FactoryStore, *Server, time.Time) {
	t.Helper()
	store, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	fleet := NewFleet(NewWorkspace(t.TempDir()), "", nil, t.TempDir(), Limits{}, "")
	t.Cleanup(fleet.Close)
	controller := NewFactoryController(store, nil, func() time.Time { return timelineClock })
	srv := NewServer(fleet)
	srv.factoryRoutes(NewFactoryAPI(store, controller, fleet))
	return store, srv, timelineClock
}

// timelineGet asks the route for one item's timeline and decodes what it says.
func timelineGet(t *testing.T, srv *Server, id, query string) contract.FactoryTimeline {
	t.Helper()
	path := "/api/factory/items/" + url.PathEscape(id) + "/timeline"
	if query != "" {
		path += "?" + query
	}
	resp := doReq(t, srv, http.MethodGet, path, nil, nil)
	if resp.Code != http.StatusOK {
		t.Fatalf("timeline answered %d %s", resp.Code, resp.Body.String())
	}
	var tl contract.FactoryTimeline
	if err := json.Unmarshal(resp.Body.Bytes(), &tl); err != nil {
		t.Fatalf("decode timeline: %v\n%s", err, resp.Body.String())
	}
	return tl
}

// TestTimelineRouteAnswersTheItem proves the route serves the item's own spans:
// the queue it waited in and the step that then ran, with the totals of the
// window it answered.
func TestTimelineRouteAnswersTheItem(t *testing.T) {
	store, srv, now := timelineRoute(t)
	item := statusItem(t, store, "timeline-answers", func(dst *FactoryItem) error {
		dst.State = "checking"
		dst.ApprovedAt = now.Add(-3 * time.Hour)
		dst.Effects = []FactoryEffect{{
			ID: "effect-implement", Kind: "implement", Status: "completed", WorkerRole: "implementer", Round: 1,
			CreatedAt: now.Add(-2 * time.Hour),
		}}
		dst.History = []FactoryEvent{{At: now.Add(-90 * time.Minute), Kind: "effect_completed", EffectID: "effect-implement", Message: "implement"}}
		return nil
	})

	tl := timelineGet(t, srv, item.ID, "")
	if tl.ItemID != item.ID {
		t.Fatalf("itemId = %q, want %q", tl.ItemID, item.ID)
	}
	requireTimelineSpans(t, tl, "queued 06:00-07:00", "working 07:00-07:30 effect-implement")
	requireTimelineTotals(t, tl, map[string]int64{"queued": 3600, "working": 1800})
}

// TestTimelineRouteDefaultsToTwelveHours proves an unasked window is the night a
// person opens the Floor over, ending now: a client that names no time gets a
// range it can draw without deciding one itself.
func TestTimelineRouteDefaultsToTwelveHours(t *testing.T) {
	store, srv, now := timelineRoute(t)
	item := statusItem(t, store, "timeline-default", func(dst *FactoryItem) error {
		dst.State = "queued"
		return nil
	})

	tl := timelineGet(t, srv, item.ID, "")
	if !tl.Until.Equal(now) {
		t.Fatalf("until = %s, want the controller's now %s", tl.Until, now)
	}
	if want := now.Add(-12 * time.Hour); !tl.Since.Equal(want) {
		t.Fatalf("since = %s, want %s", tl.Since, want)
	}
}

// TestTimelineRouteRefusesABadSince proves a `since` that is not a time is the
// caller's mistake, reported rather than quietly replaced by the default: a
// client that sent one would otherwise draw a window it did not ask for.
func TestTimelineRouteRefusesABadSince(t *testing.T) {
	store, srv, _ := timelineRoute(t)
	item := statusItem(t, store, "timeline-bad-since", func(dst *FactoryItem) error {
		dst.State = "queued"
		return nil
	})

	resp := doReq(t, srv, http.MethodGet, "/api/factory/items/"+url.PathEscape(item.ID)+"/timeline?since=yesterday", nil, nil)
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("answered %d %s, want 400", resp.Code, resp.Body.String())
	}
}

// TestTimelineRouteCapsTheRangeAtThreeDays proves a window older than the cap is
// raised to it: the journal is read three days back and no further, whatever the
// caller asks for.
func TestTimelineRouteCapsTheRangeAtThreeDays(t *testing.T) {
	store, srv, now := timelineRoute(t)
	item := statusItem(t, store, "timeline-capped", func(dst *FactoryItem) error {
		dst.State = "queued"
		return nil
	})

	since := now.Add(-10 * 24 * time.Hour).Format(time.RFC3339)
	tl := timelineGet(t, srv, item.ID, "since="+url.QueryEscape(since))
	if want := now.Add(-3 * 24 * time.Hour); !tl.Since.Equal(want) {
		t.Fatalf("since = %s, want the three-day cap %s", tl.Since, want)
	}
}

// TestTimelineRouteUnknownItem proves an item the journal does not hold is a
// 404 in the words the route promises, not an empty timeline that reads as an
// item which never did anything.
func TestTimelineRouteUnknownItem(t *testing.T) {
	_, srv, _ := timelineRoute(t)

	resp := doReq(t, srv, http.MethodGet, "/api/factory/items/item-nobody-opened/timeline", nil, nil)
	if resp.Code != http.StatusNotFound {
		t.Fatalf("answered %d %s, want 404", resp.Code, resp.Body.String())
	}
	var body struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(resp.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode refusal: %v\n%s", err, resp.Body.String())
	}
	if body.Error != "unknown factory item" {
		t.Fatalf("error = %q, want %q", body.Error, "unknown factory item")
	}
}
