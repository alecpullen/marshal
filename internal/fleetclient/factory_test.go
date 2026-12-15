package fleetclient

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"marshal/internal/acpclient"
	"marshal/web/bridge/contract"
)

// factoryBridge is a bridge that serves the fleet stream and the factory's
// routes, so a client can connect and poll it. The summary list is answered
// with a validator derived from the body, as the real bridge's is, so a client
// that sends it back gets a 304.
type factoryBridge struct {
	t   *testing.T
	srv *httptest.Server

	mu sync.Mutex
	// items is the summary list, and statuses, health and queue are the reads
	// beside it.
	items    []contract.FactoryItemSummary
	statuses map[string]contract.FactoryItemStatus
	health   *contract.FactoryHealth
	queue    *contract.FactoryQueueStatus

	// summaryStatus, when set, is the summary route's answer instead of a list:
	// a 500 for a failed read, or a 404 for a bridge with no factory at all.
	summaryStatus int
	// summaryReads counts the summary requests, and conditionals records every
	// If-None-Match the route was sent.
	summaryReads int
	conditionals []string
	// detailReads counts the requests to each of the three detail routes.
	detailReads map[string]int
	// timelines is each item's answer to GET /api/factory/items/{id}/timeline,
	// and timelineReads counts the requests per item id. An item with no entry
	// answers 404, as a bridge whose journal does not hold it does.
	timelines     map[string]contract.FactoryTimeline
	timelineReads map[string]int
	// timelineStatus, when set, is the timeline route's answer instead of the
	// item's spans: a 500 for a failed read.
	timelineStatus int
	// item is the answer to GET /api/factory/items/{id}, itemStatus its status.
	item       acpclient.FactoryItemView
	itemStatus int
	// command is the answer to POST /api/factory/items/{id}/commands:
	// commandStatus its status and commandBody its body. commandIDs and
	// commandBodies record what it was sent.
	command       contract.FactoryItem
	commandStatus int
	commandBody   string
	commandIDs    []string
	commandBodies [][]byte
}

// newFactoryBridge starts the bridge.
func newFactoryBridge(t *testing.T) *factoryBridge {
	t.Helper()
	b := &factoryBridge{
		t:             t,
		statuses:      map[string]contract.FactoryItemStatus{},
		detailReads:   map[string]int{},
		timelines:     map[string]contract.FactoryTimeline{},
		timelineReads: map[string]int{},
		itemStatus:    http.StatusOK,
		commandStatus: http.StatusOK,
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/agents", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, []contract.AgentStatus{})
	})
	mux.HandleFunc("/api/inbox", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, contract.Inbox{})
	})
	mux.HandleFunc("/api/projects", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, []contract.ProjectStatus{})
	})
	mux.HandleFunc("/api/budgets", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, contract.BudgetReport{})
	})
	mux.HandleFunc("/api/events", b.serveStream)
	mux.HandleFunc("/api/factory/items", b.serveSummaries)
	mux.HandleFunc("/api/factory/statuses", b.serveStatuses)
	mux.HandleFunc("/api/factory/health", b.serveHealth)
	mux.HandleFunc("/api/factory/queue", b.serveQueue)
	mux.HandleFunc("/api/factory/items/", b.serveItem)

	b.srv = httptest.NewServer(mux)
	t.Cleanup(b.srv.Close)
	return b
}

// serveStream holds the fleet stream open until the request ends, so the client
// stays connected and its poll runs.
func (b *factoryBridge) serveStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()
	<-r.Context().Done()
}

// serveSummaries is GET /api/factory/items?view=summary: the list, its
// validator, and a 304 when the caller's validator is the one held.
func (b *factoryBridge) serveSummaries(w http.ResponseWriter, r *http.Request) {
	if got := r.URL.Query().Get("view"); got != "summary" {
		http.Error(w, `{"error":"view takes summary"}`, http.StatusBadRequest)
		return
	}

	b.mu.Lock()
	b.summaryReads++
	b.conditionals = append(b.conditionals, r.Header.Get("If-None-Match"))
	status, items := b.summaryStatus, b.items
	b.mu.Unlock()

	if status != 0 {
		http.Error(w, `{"error":"the factory could not be read"}`, status)
		return
	}

	body, err := json.Marshal(contract.FactoryItemPage{Items: items, Total: len(items)})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:6]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("If-None-Match") == etag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (b *factoryBridge) serveStatuses(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	b.detailReads["statuses"]++
	statuses := b.statuses
	b.mu.Unlock()
	writeJSON(w, contract.FactoryStatuses{Statuses: statuses})
}

func (b *factoryBridge) serveHealth(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	b.detailReads["health"]++
	health := b.health
	b.mu.Unlock()
	if health == nil {
		http.Error(w, `{"error":"factory health is not available"}`, http.StatusNotFound)
		return
	}
	writeJSON(w, *health)
}

func (b *factoryBridge) serveQueue(w http.ResponseWriter, _ *http.Request) {
	b.mu.Lock()
	b.detailReads["queue"]++
	queue := b.queue
	b.mu.Unlock()
	if queue == nil {
		writeJSON(w, contract.FactoryQueueStatus{})
		return
	}
	writeJSON(w, *queue)
}

// serveItem answers one item's read and its command, which share a path prefix.
func (b *factoryBridge) serveItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/factory/items/")

	if r.Method == http.MethodPost && strings.HasSuffix(rest, "/commands") {
		id := strings.TrimSuffix(rest, "/commands")
		body, _ := io.ReadAll(r.Body)
		b.mu.Lock()
		b.commandIDs = append(b.commandIDs, id)
		b.commandBodies = append(b.commandBodies, body)
		status, item, answer := b.commandStatus, b.command, b.commandBody
		b.mu.Unlock()

		if answer != "" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = io.WriteString(w, answer)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"item": item})
		return
	}

	// The timeline route shares the item's path prefix: one item's journalled
	// spans, or a 404 for an item the journal does not hold.
	if r.Method == http.MethodGet && strings.HasSuffix(rest, "/timeline") {
		id := strings.TrimSuffix(rest, "/timeline")
		b.mu.Lock()
		b.timelineReads[id]++
		timeline, ok := b.timelines[id]
		status := b.timelineStatus
		b.mu.Unlock()
		if status != 0 {
			http.Error(w, `{"error":"the item's timeline could not be read"}`, status)
			return
		}
		if !ok {
			http.Error(w, `{"error":"unknown factory item"}`, http.StatusNotFound)
			return
		}
		writeJSON(w, timeline)
		return
	}

	b.mu.Lock()
	status, item := b.itemStatus, b.item
	b.mu.Unlock()
	if status != http.StatusOK {
		http.Error(w, `{"error":"unknown factory item"}`, status)
		return
	}
	writeJSON(w, item)
}

// client connects a client to the bridge with the paces a test asks for,
// closing it after the test.
func (b *factoryBridge) client(t *testing.T, opts ...Option) *Client {
	t.Helper()
	return startTransport(t, Transport{
		Server:  "factory",
		BaseURL: b.srv.URL,
		HTTP:    b.srv.Client(),
	}, opts...)
}

// setItems replaces the summary list.
func (b *factoryBridge) setItems(items ...contract.FactoryItemSummary) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.items = items
}

// failSummaries makes the summary route answer status instead of a list.
func (b *factoryBridge) failSummaries(status int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.summaryStatus = status
}

// setTimeline makes one item's timeline route answer timeline. An item it is
// never set for answers 404, as a bridge whose journal does not hold the item
// does.
func (b *factoryBridge) setTimeline(id string, timeline contract.FactoryTimeline) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.timelines[id] = timeline
}

// timelineReadsFor is how many times one item's timeline route was asked.
func (b *factoryBridge) timelineReadsFor(id string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.timelineReads[id]
}

// reads is how many times the summary route was asked, and what each request
// carried as its validator.
func (b *factoryBridge) reads() (int, []string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.summaryReads, append([]string(nil), b.conditionals...)
}

// details is how many times each of the three detail routes was asked.
func (b *factoryBridge) details(route string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.detailReads[route]
}

// factoryFixture is the summary list two tests start from.
func factoryFixture() []contract.FactoryItemSummary {
	return []contract.FactoryItemSummary{
		{ID: "item-1", Title: "the first item", State: "running", Stage: "implement"},
		{ID: "item-2", Title: "the second item", State: "waiting", Stage: "review"},
	}
}

// statusesFixture is the derived status of the fixture's items.
func statusesFixture() map[string]contract.FactoryItemStatus {
	return map[string]contract.FactoryItemStatus{
		"item-1": {ItemID: "item-1", WaitingOn: contract.FactoryWaitingWorker},
		"item-2": {ItemID: "item-2", WaitingOn: contract.FactoryWaitingPerson, Cause: "question"},
	}
}

// healthFixture is the factory's health line.
func healthFixture() *contract.FactoryHealth {
	return &contract.FactoryHealth{Scheduler: "running", Failures: 0}
}

// queueFixture is the host's queue.
func queueFixture() *contract.FactoryQueueStatus {
	until := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	return &contract.FactoryQueueStatus{
		Lanes: 2,
		Held:  1,
		Items: []contract.FactoryQueueEntry{
			{ItemID: "item-1", Lane: true},
			{ItemID: "item-2", Waiting: "person", On: []string{"item-1"}, Until: &until},
		},
	}
}

// loaded waits for the factory's summary read to land.
func loaded(t *testing.T, c *Client) {
	t.Helper()
	waitFor(t, "the factory's first read", func() bool { return c.State().Factory.Loaded })
}

// firstPass waits for the factory's first complete poll and discards the change
// signals it fired. The second summary request proves the first poll returned:
// one goroutine reads one pass at a time, so a pass that has asked again has
// installed everything it read.
func firstPass(t *testing.T, b *factoryBridge, c *Client) {
	t.Helper()
	waitFor(t, "the factory's second read", func() bool {
		n, _ := b.reads()
		return n >= 2
	})
	drainAll(c)
}

// waitDetails waits for the three detail reads of a poll to be installed.
func waitDetails(t *testing.T, c *Client) {
	t.Helper()
	waitFor(t, "the factory's details", func() bool {
		f := c.State().Factory
		return f.Statuses != nil && f.Health != nil && f.Queue != nil
	})
}

// drainAll consumes every buffered change signal.
func drainAll(c *Client) {
	for {
		select {
		case <-c.Changed():
		default:
			return
		}
	}
}

// summaryKeys is what these tests compare of a summary list: the id, state and
// stage of each item. A summary carries the item's whole draft, and a JSON
// round trip normalises the raw fields this fixture leaves unset, so comparing
// the records whole would test the encoder rather than the poll.
func summaryKeys(items []contract.FactoryItemSummary) []string {
	out := make([]string, len(items))
	for i, item := range items {
		out[i] = item.ID + " " + item.State + " " + item.Stage
	}
	return out
}

// TestTheFactoryFirstReadLoadsEverything: one poll reads the summaries, the
// statuses, the health and the queue.
func TestTheFactoryFirstReadLoadsEverything(t *testing.T) {
	b := newFactoryBridge(t)
	b.setItems(factoryFixture()...)
	b.mu.Lock()
	b.statuses, b.health, b.queue = statusesFixture(), healthFixture(), queueFixture()
	b.mu.Unlock()

	c := b.client(t, WithFactoryPace(5*time.Millisecond, 5*time.Millisecond, time.Hour))
	loaded(t, c)
	waitDetails(t, c)

	s := c.State().Factory
	if got, want := summaryKeys(s.Items), summaryKeys(factoryFixture()); !reflect.DeepEqual(got, want) {
		t.Errorf("Items = %v, want %v", got, want)
	}
	if want := statusesFixture(); !reflect.DeepEqual(s.Statuses, want) {
		t.Errorf("Statuses = %+v, want %+v", s.Statuses, want)
	}
	if got := s.Health; got == nil || got.Scheduler != "running" {
		t.Errorf("Health = %+v, want the bridge's running scheduler", got)
	}
	if got := s.Queue; got == nil || got.Lanes != 2 || got.Held != 1 {
		t.Errorf("Queue = %+v, want the bridge's lanes and held count", got)
	}
	if s.Err != "" {
		t.Errorf("Err = %q, want none after a good read", s.Err)
	}
	if s.Absent {
		t.Error("Absent = true, want false: the bridge serves a factory")
	}
}

// TestAFactoryThreeOhFourChangesNothing: the list the client holds is the one
// the bridge answers with, so the poll costs a request and no signal.
func TestAFactoryThreeOhFourChangesNothing(t *testing.T) {
	b := newFactoryBridge(t)
	b.setItems(factoryFixture()...)

	c := b.client(t, WithFactoryPace(5*time.Millisecond, 5*time.Millisecond, time.Hour))
	firstPass(t, b, c)
	before := c.State().Factory

	// The reads after the first carry the validator the first one answered, so
	// they are 304s.
	waitFor(t, "two more reads", func() bool {
		n, _ := b.reads()
		return n >= 3
	})
	_, conditionals := b.reads()
	if len(conditionals) < 3 {
		t.Fatalf("validators = %v, want at least three requests", conditionals)
	}
	if conditionals[0] != "" {
		t.Errorf("the first request sent If-None-Match %q, want none", conditionals[0])
	}
	for i, got := range conditionals[1:] {
		if got == "" {
			t.Fatalf("request %d sent no validator, want the one the last read answered", i+2)
		}
	}

	if after := c.State().Factory; !reflect.DeepEqual(after, before) {
		t.Errorf("Factory = %+v, want the state the first read left", after)
	}
	if n := len(c.Changed()); n != 0 {
		t.Errorf("buffered change signals = %d, want 0: a 304 changes nothing", n)
	}
}

// TestAFactoryTwoHundredWithANewEtagReplacesTheSummaries: a list that moved is
// installed, and the screen is told once.
func TestAFactoryTwoHundredWithANewEtagReplacesTheSummaries(t *testing.T) {
	b := newFactoryBridge(t)
	b.setItems(factoryFixture()...)

	c := b.client(t, WithFactoryPace(5*time.Millisecond, 5*time.Millisecond, time.Hour))
	firstPass(t, b, c)

	moved := []contract.FactoryItemSummary{
		{ID: "item-1", Title: "the first item", State: "running", Stage: "review"},
		{ID: "item-2", Title: "the second item", State: "closed", Stage: "done"},
		{ID: "item-3", Title: "a new item", State: "draft", Stage: ""},
	}
	b.setItems(moved...)

	waitFor(t, "the new summaries", func() bool {
		return reflect.DeepEqual(summaryKeys(c.State().Factory.Items), summaryKeys(moved))
	})
	waitFor(t, "the change signal", func() bool { return len(c.Changed()) > 0 })
	drainAll(c)

	// The reads after the change are 304s again: the signal was fired once, not
	// once a tick.
	time.Sleep(30 * time.Millisecond)
	if n := len(c.Changed()); n != 0 {
		t.Errorf("buffered change signals = %d after the change, want 0: it fires once", n)
	}
}

// TestAFailedFactoryReadKeepsTheLastGoodState: a read that fails records why
// and leaves what the last good read installed.
func TestAFailedFactoryReadKeepsTheLastGoodState(t *testing.T) {
	b := newFactoryBridge(t)
	b.setItems(factoryFixture()...)

	c := b.client(t, WithFactoryPace(5*time.Millisecond, 5*time.Millisecond, time.Hour))
	firstPass(t, b, c)

	b.failSummaries(http.StatusInternalServerError)
	waitFor(t, "the recorded error", func() bool { return c.State().Factory.Err != "" })

	s := c.State().Factory
	if !strings.Contains(s.Err, "500") {
		t.Errorf("Err = %q, want the read's 500", s.Err)
	}
	if got, want := summaryKeys(s.Items), summaryKeys(factoryFixture()); !reflect.DeepEqual(got, want) {
		t.Errorf("Items = %v, want the last good read's", got)
	}
	if !s.Loaded {
		t.Error("Loaded = false, want true: the last good read still stands")
	}

	// The bridge answers again: the error clears and the state is current.
	b.failSummaries(0)
	waitFor(t, "the error clearing", func() bool { return c.State().Factory.Err == "" })
}

// TestABridgeWithoutAFactoryIsNotAnError: a 404 is this host having no factory,
// which a screen says in its own words rather than drawing as a failure.
func TestABridgeWithoutAFactoryIsNotAnError(t *testing.T) {
	b := newFactoryBridge(t)
	b.failSummaries(http.StatusNotFound)

	c := b.client(t, WithFactoryPace(5*time.Millisecond, 5*time.Millisecond, time.Hour))
	waitFor(t, "the absent state", func() bool { return c.State().Factory.Absent })

	s := c.State().Factory
	if !s.Loaded {
		t.Error("Loaded = false, want true: the bridge answered")
	}
	if s.Err != "" {
		t.Errorf("Err = %q, want none: a host with no factory is not a failure", s.Err)
	}
	if len(s.Items) != 0 {
		t.Errorf("Items = %+v, want none", s.Items)
	}
}

// TestTheFloorShownReadsAtOnce: the factory is not read on connect, showing the
// Floor reads it without waiting for the slow pace, and hiding it slows the poll
// again without stopping it.
func TestTheFloorShownReadsAtOnce(t *testing.T) {
	b := newFactoryBridge(t)
	b.setItems(factoryFixture()...)

	// The shown pace is the fast one and the hidden pace is slow enough to
	// measure, so each half of the test pins the pace it is about.
	c := b.client(t, WithFactoryPace(5*time.Millisecond, 50*time.Millisecond, time.Hour))
	waitConnected(t, c)

	if n, _ := b.reads(); n != 0 {
		t.Fatalf("summary reads = %d while the Floor is hidden, want 0", n)
	}

	c.ShowFloor(true)
	loaded(t, c)

	if s := c.State().Factory; len(s.Items) != 2 {
		t.Errorf("Items = %+v, want the bridge's two", s.Items)
	}

	// While it is shown the poll is quick: a second read arrives on its own,
	// with nothing hiding the Floor or nudging the client again.
	waitFor(t, "a second read at the shown pace", func() bool {
		n, _ := b.reads()
		return n >= 2
	})

	// Hiding it slows the poll and stops nothing: a read still comes, and the
	// reads after it are the hidden pace's few rather than the shown pace's
	// dozens. Waiting for the read and then measuring a window keeps both
	// claims off the timer's scheduling.
	c.ShowFloor(false)
	before, _ := b.reads()
	waitFor(t, "a read at the hidden pace", func() bool {
		n, _ := b.reads()
		return n > before
	})

	const window = 250 * time.Millisecond
	start, _ := b.reads()
	time.Sleep(window)
	got, _ := b.reads()
	allowed := int(window/(50*time.Millisecond)) + 5
	if got-start > allowed {
		t.Errorf("summary reads after hiding = %d in %s, want at most %d at the hidden pace",
			got-start, window, allowed)
	}
}

// TestTheTimelineIsReadOnlyWhileItsViewIsShown pins Floor D5: each item's spans
// are read while the Timeline view is shown, the read lands in the state, and
// nothing is read while the view is hidden.
func TestTheTimelineIsReadOnlyWhileItsViewIsShown(t *testing.T) {
	b := newFactoryBridge(t)
	b.setItems(factoryFixture()...)
	since := time.Date(2027, 1, 2, 1, 0, 0, 0, time.UTC)
	until := since.Add(3 * time.Hour)
	b.setTimeline("item-1", contract.FactoryTimeline{
		ItemID: "item-1",
		Since:  since,
		Until:  until,
		Spans: []contract.FactoryTimelineSpan{
			{Kind: contract.FactorySpanWorking, Start: since.Add(time.Hour), End: until},
		},
		Totals: map[string]int64{contract.FactorySpanWorking: 7200},
	})

	// The detail interval is long, so the only thing that can make a timeline
	// read due is the view being shown.
	c := b.client(t, WithFactoryPace(5*time.Millisecond, 50*time.Millisecond, time.Hour))
	waitConnected(t, c)
	c.ShowFloor(true)
	loaded(t, c)
	firstPass(t, b, c)

	if n := b.timelineReadsFor("item-1"); n != 0 {
		t.Fatalf("timeline reads while the view is hidden = %d, want 0", n)
	}
	if got := c.State().Factory.Timelines; len(got) != 0 {
		t.Fatalf("Timelines while the view is hidden = %+v, want none", got)
	}

	c.ShowTimeline(true)
	waitFor(t, "the item's timeline", func() bool {
		return len(c.State().Factory.Timelines) == 1
	})

	s := c.State().Factory
	if got := s.Timelines["item-1"]; len(got.Spans) != 1 || got.Spans[0].Kind != contract.FactorySpanWorking {
		t.Errorf("Timelines[item-1] = %+v, want the bridge's working span", got)
	}
	if _, ok := s.Timelines["item-2"]; ok {
		t.Error("Timelines[item-2] is held: an item the bridge answered 404 for has no spans")
	}

	// Hiding the view stops the reads: no item is asked for again.
	c.ShowTimeline(false)
	before := b.timelineReadsFor("item-1")
	time.Sleep(100 * time.Millisecond)
	if got := b.timelineReadsFor("item-1"); got != before {
		t.Errorf("timeline reads after hiding = %d, want the %d already made", got, before)
	}
}

// TestTheDetailsAreReadOnlyWhenDue: an unchanged list is one 304 a tick, and the
// statuses, health and queue are read on their own slower interval.
func TestTheDetailsAreReadOnlyWhenDue(t *testing.T) {
	b := newFactoryBridge(t)
	b.setItems(factoryFixture()...)
	b.mu.Lock()
	b.statuses, b.health, b.queue = statusesFixture(), healthFixture(), queueFixture()
	b.mu.Unlock()

	c := b.client(t, WithFactoryPace(5*time.Millisecond, 5*time.Millisecond, time.Hour))
	firstPass(t, b, c)

	// The first read read all three.
	if got := b.details("statuses"); got != 1 {
		t.Errorf("statuses reads = %d after the first read, want 1", got)
	}

	// The list does not move: several more ticks read the summaries and not the
	// details, because their own interval has not come round.
	waitFor(t, "four more reads", func() bool {
		n, _ := b.reads()
		return n >= 5
	})
	for _, route := range []string{"statuses", "health", "queue"} {
		if got := b.details(route); got != 1 {
			t.Errorf("%s reads = %d, want 1: an unchanged list does not reread it", route, got)
		}
	}

	// Their interval comes round: they are read again.
	c.mu.Lock()
	c.factoryDetail = time.Nanosecond
	c.mu.Unlock()
	waitFor(t, "the details reread", func() bool { return b.details("statuses") >= 2 })
}

// TestAClosedClientStopsPollingTheFactory: the poll is the connection's, so
// Close ends it.
func TestAClosedClientStopsPollingTheFactory(t *testing.T) {
	b := newFactoryBridge(t)
	b.setItems(factoryFixture()...)

	c := b.client(t, WithFactoryPace(5*time.Millisecond, 5*time.Millisecond, time.Hour))
	firstPass(t, b, c)

	if err := c.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	count, _ := b.reads()
	time.Sleep(40 * time.Millisecond)
	if after, _ := b.reads(); after != count {
		t.Fatalf("%d factory reads after Close, want none", after-count)
	}
}

// TestFactoryItemNamesItsRoute: the read is GET /api/factory/items/{id}, with
// the id escaped, and it answers the item and its routing.
func TestFactoryItemNamesItsRoute(t *testing.T) {
	b := newFactoryBridge(t)
	b.mu.Lock()
	b.item = acpclient.FactoryItemView{
		Item: contract.FactoryItem{ID: "item/1", Title: "the item", State: "running"},
		Routing: &contract.FactoryEffectiveRouting{
			Implementer: &contract.FactoryEffectiveRoute{Model: "ollama-cloud/glm-5.4"},
		},
	}
	b.mu.Unlock()

	c := b.client(t, WithFactoryPace(time.Hour, time.Hour, time.Hour))
	got, err := c.FactoryItem(context.Background(), "item/1")
	if err != nil {
		t.Fatalf("FactoryItem: %v", err)
	}
	if got.Item.ID != "item/1" {
		t.Errorf("item id = %q, want item/1", got.Item.ID)
	}
	if got.Routing == nil || got.Routing.Implementer == nil || got.Routing.Implementer.Model != "ollama-cloud/glm-5.4" {
		t.Errorf("Routing = %+v, want the bridge's implementer route", got.Routing)
	}
}

// TestAFactoryItemRefusalIsTheBridgesSentence: the bridge decides what an item
// read returns, and its words are what a screen shows.
func TestAFactoryItemRefusalIsTheBridgesSentence(t *testing.T) {
	b := newFactoryBridge(t)
	b.mu.Lock()
	b.itemStatus = http.StatusNotFound
	b.mu.Unlock()

	c := b.client(t, WithFactoryPace(time.Hour, time.Hour, time.Hour))
	_, err := c.FactoryItem(context.Background(), "gone")

	var refusal *acpclient.FleetError
	if !errors.As(err, &refusal) {
		t.Fatalf("err = %v, want a *FleetError", err)
	}
	if refusal.Status != http.StatusNotFound {
		t.Errorf("status = %d, want 404", refusal.Status)
	}
	if !strings.Contains(refusal.Message, "unknown factory item") {
		t.Errorf("message = %q, want the bridge's own sentence", refusal.Message)
	}
}

// TestAFactoryCommandSendsItsRouteAndReadsAgain: the command is posted to the
// item's commands route, and the factory is read again at once rather than at
// the next tick.
func TestAFactoryCommandSendsItsRouteAndReadsAgain(t *testing.T) {
	b := newFactoryBridge(t)
	b.setItems(factoryFixture()...)
	b.mu.Lock()
	b.command = contract.FactoryItem{ID: "item-1", State: "stopped"}
	b.mu.Unlock()

	// The pace is long, so only a command's own read can explain a second one.
	c := b.client(t, WithFactoryPace(time.Hour, time.Hour, time.Hour))
	c.ShowFloor(true)
	loaded(t, c)
	before, _ := b.reads()

	cmd := contract.FactoryCommand{
		RequestID: "req-1",
		Kind:      "stop",
		Reason:    "the item is done",
	}
	got, err := c.FactoryCommand(context.Background(), "item/1", cmd)
	if err != nil {
		t.Fatalf("FactoryCommand: %v", err)
	}
	if got.ID != "item-1" || got.State != "stopped" {
		t.Errorf("answer = %+v, want the item the bridge left", got)
	}

	b.mu.Lock()
	ids, bodies := append([]string(nil), b.commandIDs...), append([][]byte(nil), b.commandBodies...)
	b.mu.Unlock()
	if len(ids) != 1 || ids[0] != "item/1" {
		t.Fatalf("command ids = %v, want [item/1]", ids)
	}
	if !sameJSON(t, bodies[0], cmd) {
		t.Errorf("command body = %s, want the command", bodies[0])
	}

	// The command asked for a read, so the factory does not wait for the tick.
	waitFor(t, "the read after the command", func() bool {
		n, _ := b.reads()
		return n > before
	})
}

// TestAFactoryCommandRefusalIsTheBridgesSentence: a refusal answers the bridge's
// words, and the factory is still read again, because the refusal is usually
// this client's read having moved on.
func TestAFactoryCommandRefusalIsTheBridgesSentence(t *testing.T) {
	b := newFactoryBridge(t)
	b.setItems(factoryFixture()...)
	b.mu.Lock()
	b.commandStatus = http.StatusConflict
	b.commandBody = `{"error":"the item is recovering","reason":"the item is recovering","code":"conflict"}`
	b.mu.Unlock()

	c := b.client(t, WithFactoryPace(time.Hour, time.Hour, time.Hour))
	c.ShowFloor(true)
	loaded(t, c)
	before, _ := b.reads()

	_, err := c.FactoryCommand(context.Background(), "item-1", contract.FactoryCommand{Kind: "retry"})

	var refusal *acpclient.FleetError
	if !errors.As(err, &refusal) {
		t.Fatalf("err = %v, want a *FleetError", err)
	}
	if refusal.Message != "the item is recovering" {
		t.Errorf("message = %q, want the bridge's own sentence", refusal.Message)
	}

	waitFor(t, "the read after the refusal", func() bool {
		n, _ := b.reads()
		return n > before
	})
}

// factoryStateWithEveryReference is a factory state whose summary record fills
// every reference a caller can reach through it: each slice, each value a
// pointer points at, and the references those carry in turn.
func factoryStateWithEveryReference() acpclient.FactoryState {
	yes := true
	model := "a-model"
	concurrency := 2
	finding := contract.ReviewFinding{Severity: "should-fix", Title: "a finding"}

	return acpclient.FactoryState{
		Items: []contract.FactoryItemSummary{{
			ID:    "item-1",
			Title: "an item",
			Draft: contract.FactoryCreate{
				Title: "a draft",
				Config: contract.FactoryConfig{
					ExpectedChecks:     []contract.FactoryCheckKey{{Kind: "check", Name: "build"}},
					ImplementerRouting: json.RawMessage(`{"model":"one"}`),
					ImplementerSubagents: &contract.FactorySubagentOverrides{
						Enabled: &yes, Model: &model, Concurrency: &concurrency,
					},
				},
				EditSnapshot: &contract.EditSnapshot{
					BaseCommit: "abc",
					Files:      []contract.SelectedFile{{Path: "a.go"}},
				},
				Needs:        []string{"item-2"},
				NotAlongside: []string{"item-3"},
				PlanSource:   &contract.FactorySourceRef{Ref: "main", Path: "plan.md"},
				SpecSource:   &contract.FactorySourceRef{Ref: "main", Path: "spec.md"},
				PlanFrom:     &contract.FactorySource{Ref: "main", Path: "plan.md"},
				SpecFrom:     &contract.FactorySource{Ref: "main", Path: "spec.md"},
			},
			Approvals: []contract.FactoryApproval{{
				Revision:     1,
				PlanFrom:     &contract.FactorySource{Path: "plan.md"},
				SpecFrom:     &contract.FactorySource{Path: "spec.md"},
				Config:       contract.FactoryConfig{ExpectedChecks: []contract.FactoryCheckKey{{Name: "test"}}},
				EditSnapshot: &contract.EditSnapshot{Files: []contract.SelectedFile{{Path: "b.go"}}},
			}},
			Grants: []contract.FactoryGrant{{ID: "grant-1"}},
			Rounds: []contract.FactoryRound{{
				Number: 1,
				CI: &contract.FactoryCI{
					Checks: []contract.FactoryCheck{{Key: contract.FactoryCheckKey{Name: "build"}, ID: "check-1"}},
				},
				Implementation: &contract.FactoryReport{
					Summary:  "done",
					Findings: []contract.ReviewFinding{finding},
					Narration: &contract.FactoryNarration{
						Issue:    "the issue",
						Excerpts: []contract.FactoryExcerpt{{Path: "a.go", Code: "x := 1"}},
					},
					Choices:   []contract.FactoryChoice{{Label: "one"}},
					Remaining: []string{"the rest"},
				},
				Review: &contract.FactoryReport{Findings: []contract.ReviewFinding{finding}},
				Acceptance: &contract.FactoryAcceptance{
					Findings:   []contract.ReviewFinding{finding},
					Provenance: &contract.FactoryProvenance{ClientID: "client-1"},
				},
			}},
			Workers: []contract.FactoryWorker{{AgentID: "worker-1"}},
			PRs:     []contract.FactoryPR{{Number: 7, URL: "https://example.invalid/pr/7"}},
			Effects: []contract.FactoryEffect{{
				ID: "effect-1",
				Outcome: &contract.FactoryOutcome{
					Worker:        &contract.FactoryWorker{AgentID: "worker-1"},
					PR:            &contract.FactoryPR{Number: 7},
					Report:        &contract.FactoryReport{Findings: []contract.ReviewFinding{finding}},
					Delegated:     &contract.FactoryDelegatedTurn{ChildIDs: []int64{1, 2}},
					ChangedPaths:  []string{"a.go"},
					StackConflict: []string{"item-2"},
				},
				Worker:    &contract.FactoryWorker{AgentID: "worker-1"},
				Delegated: &contract.FactoryDelegatedTurn{ChildIDs: []int64{3}},
			}},
			Decision: &contract.FactoryDecision{ID: "decision-1", Choices: []contract.FactoryChoice{{Label: "one"}}},
			History: []contract.FactoryEvent{{
				Sequence:   1,
				Provenance: &contract.FactoryProvenance{ClientID: "client-1"},
			}},
			Completion: &contract.FactoryCompletion{
				Links:      []contract.FactoryPRLink{{PR: contract.FactoryPR{Number: 7}}},
				Assessment: &contract.FactoryAssessment{Summary: "fine"},
				Records: []contract.FactoryCompletionRecord{{
					ID:         "record-1",
					Assessment: &contract.FactoryAssessment{Summary: "fine"},
					Links:      []contract.FactoryPRLink{{PR: contract.FactoryPR{Number: 7}}},
				}},
				Batch: &contract.FactoryMergeBatch{Steps: []contract.FactoryMergeStep{{Number: 7}}},
			},
			Delivery:     &contract.FactoryDeliveryRecord{Choice: "merge", Branch: "a-branch"},
			Needs:        []string{"item-2"},
			NotAlongside: []string{"item-3"},
			Submission:   &contract.FactorySubmissionRef{ID: "submission-1"},
			Stack:        &contract.FactoryStack{Needs: []contract.FactoryStackNeed{{ItemID: "item-2"}}},
			PlanTasks:    []int{1, 2},
		}},
	}
}

// TestTheFactoryStateIsTheCallersOwn: the copy a caller is handed shares nothing
// with the client's own state, down to the records inside a summary. The Floor's
// screens hand a summary's data around, so a screen that writes through its copy
// must not be able to change what the poll installed.
func TestTheFactoryStateIsTheCallersOwn(t *testing.T) {
	state := factoryStateWithEveryReference()
	got := copyFactory(state)

	item := &got.Items[0]
	item.Title = "written"
	item.PlanTasks[0] = 99
	item.Needs[0] = "written"
	item.NotAlongside[0] = "written"
	item.Draft.Config.ExpectedChecks[0].Name = "written"
	item.Draft.Config.ImplementerRouting[0] = 'X'
	item.Draft.Config.ImplementerSubagents.Enabled = new(bool)
	item.Draft.EditSnapshot.Files[0].Path = "written"
	item.Draft.PlanSource.Path = "written"
	item.Draft.PlanFrom.Path = "written"
	item.Approvals[0].Config.ExpectedChecks[0].Name = "written"
	item.Approvals[0].EditSnapshot.Files[0].Path = "written"
	item.Approvals[0].SpecFrom.Path = "written"
	item.Rounds[0].CI.Checks[0].Key.Name = "written"
	item.Rounds[0].Implementation.Findings[0].Title = "written"
	item.Rounds[0].Implementation.Narration.Excerpts[0].Code = "written"
	item.Rounds[0].Implementation.Choices[0].Label = "written"
	item.Rounds[0].Implementation.Remaining[0] = "written"
	item.Rounds[0].Review.Findings[0].Title = "written"
	item.Rounds[0].Acceptance.Findings[0].Title = "written"
	item.Rounds[0].Acceptance.Provenance.ClientID = "written"
	item.Effects[0].Outcome.Worker.AgentID = "written"
	item.Effects[0].Outcome.PR.URL = "written"
	item.Effects[0].Outcome.Report.Findings[0].Title = "written"
	item.Effects[0].Outcome.Delegated.ChildIDs[0] = 99
	item.Effects[0].Outcome.ChangedPaths[0] = "written"
	item.Effects[0].Outcome.StackConflict[0] = "written"
	item.Effects[0].Worker.AgentID = "written"
	item.Effects[0].Delegated.ChildIDs[0] = 99
	item.Decision.Choices[0].Label = "written"
	item.History[0].Provenance.ClientID = "written"
	item.Completion.Links[0].PR.URL = "written"
	item.Completion.Assessment.Summary = "written"
	item.Completion.Records[0].Assessment.Summary = "written"
	item.Completion.Records[0].Links[0].PR.URL = "written"
	item.Completion.Batch.Steps[0].State = "written"
	item.Delivery.Branch = "written"
	item.Submission.Title = "written"
	item.Stack.Needs[0].ItemID = "written"

	if want := factoryStateWithEveryReference(); !reflect.DeepEqual(state, want) {
		t.Errorf("writing through the copy changed the client's own state:\n got %+v\nwant %+v", state, want)
	}
}
