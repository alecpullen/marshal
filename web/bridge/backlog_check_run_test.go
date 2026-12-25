package bridge

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type backlogCheckFixture struct {
	t       *testing.T
	fleet   *Fleet
	source  *sourceFixture
	store   *BacklogStore
	factory *FactoryStore
	ctl     *FactoryController
	root    string
	now     time.Time
	mu      sync.Mutex
	calls   []backlogCheckCall
	onCall  func(backlogCheckCall) (string, error)
}

func newBacklogCheckFixture(t *testing.T) *backlogCheckFixture {
	t.Helper()
	sf := newSourceFixture(t)
	fx := &backlogCheckFixture{
		t:      t,
		fleet:  sf.fleet,
		source: sf,
		now:    time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC),
	}
	clock := func() time.Time { return fx.now }
	fx.fleet.clock = clock
	fx.root = t.TempDir()
	if err := fx.fleet.ws.AddProject(fx.root); err != nil {
		t.Fatal(err)
	}
	if err := fx.fleet.ws.PutProjectSettings(fx.root, ProjectSettings{Intake: ProjectIntake{RepoID: "repo-1"}}); err != nil {
		t.Fatal(err)
	}
	factoryStore, err := OpenFactoryStore(filepath.Join(t.TempDir(), "factory"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = factoryStore.Close() })
	fx.factory = factoryStore
	fx.ctl = NewFactoryController(factoryStore, nil, clock)
	fx.fleet.factory = fx.ctl
	store, err := OpenBacklogStore(filepath.Join(t.TempDir(), "backlog"), clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	fx.store = store
	fx.fleet.setBacklog(store, nil)
	fx.fleet.backlogCheckPoll = 5 * time.Millisecond
	fx.fleet.backlogCheckTimeout = 2 * time.Second
	fx.fleet.backlogCheckAnswerCall = func(ctx context.Context, p backlogCheckCall) (string, error) {
		fx.mu.Lock()
		fx.calls = append(fx.calls, p)
		cb := fx.onCall
		fx.mu.Unlock()
		if cb != nil {
			return cb(p)
		}
		return backlogReplyAll(p.Prompt, backlogCheckAnswerStill, "", "still true"), nil
	}
	fx.source.commit(t, "main", map[string]string{
		"web/bridge/a.go": "package bridge\n\nfunc a() {\n    value := compute()\n}\n",
	})
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model", Daily: 200}, 2)
	return fx
}

func (fx *backlogCheckFixture) setSettings(bc *FactoryBacklogCheck, turns int) {
	fx.t.Helper()
	settings := FactoryHostSettings{
		Lanes:           1,
		ProviderBudgets: map[string]FactoryProviderBudget{"spare": {Kind: "unlimited", Turns: turns}},
		BacklogCheck:    bc,
	}
	if _, _, err := fx.factory.PutHostSettings(settings, ""); err != nil {
		fx.t.Fatalf("put host settings: %v", err)
	}
}

func (fx *backlogCheckFixture) addNote(id, title, path string, line int, severity string) BacklogEntry {
	fx.t.Helper()
	entry, err := fx.store.Create(BacklogEntryCreate{
		RequestID: "note-" + id, ProjectRoot: fx.root, Title: title,
		Notes: backlogNoteBody("a finding", path+":"+strconv.Itoa(line), severity),
	}, BacklogSource{Kind: backlogSourceFactory})
	if err != nil {
		fx.t.Fatalf("create note: %v", err)
	}
	return entry
}

func (fx *backlogCheckFixture) callCount() int {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return len(fx.calls)
}

var backlogPromptID = regexp.MustCompile(`(?m)^- id: (.+)$`)

func backlogPromptIDs(prompt string) []string {
	var ids []string
	for _, m := range backlogPromptID.FindAllStringSubmatch(prompt, -1) {
		ids = append(ids, strings.TrimSpace(m[1]))
	}
	return ids
}

func backlogReplyAll(prompt, answer, quote, reason string) string {
	type item struct {
		ID     string `json:"id"`
		Answer string `json:"answer"`
		Quote  string `json:"quote,omitempty"`
		Reason string `json:"reason"`
	}
	var answers []item
	for _, id := range backlogPromptIDs(prompt) {
		answers = append(answers, item{ID: id, Answer: answer, Quote: quote, Reason: reason})
	}
	raw, _ := json.Marshal(map[string]any{"answers": answers})
	return string(raw)
}

func TestBacklogCheckIsOffByDefault(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	if _, _, err := fx.factory.PutHostSettings(FactoryHostSettings{
		Lanes:           1,
		ProviderBudgets: map[string]FactoryProviderBudget{"spare": {Kind: "unlimited", Turns: 2}},
	}, ""); err != nil {
		t.Fatal(err)
	}
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	if fx.fleet.runBacklogCheckOnce(context.Background()) {
		t.Fatal("the check ran with no setting")
	}
	if fx.callCount() != 0 {
		t.Fatalf("calls = %d, want none", fx.callCount())
	}
}

func TestBacklogCheckWaitsForAFreeLane(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model"}, 1)
	route := FactoryProviderPoolRoute{Model: "spare/model"}
	item := FactoryItem{
		ID: "item-1", Version: 1, State: "implementing", RepoID: "repo-1", ProjectRoot: fx.root,
		Effects: []FactoryEffect{{ID: "e1", Kind: "implement", Status: "dispatched", PoolRoute: &route}},
	}
	fx.factory.mu.Lock()
	_, err := fx.factory.append("setup", "hash-1", item)
	fx.factory.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	if fx.fleet.runBacklogCheckOnce(context.Background()) {
		t.Fatal("the check ran with no free lane")
	}
	if got := fx.fleet.backlogCheckWaitingSentence(); !strings.Contains(got, "Waiting for a free lane on spare") {
		t.Fatalf("waiting = %q, want a free-lane sentence", got)
	}
	if fx.callCount() != 0 {
		t.Fatalf("calls = %d, want none", fx.callCount())
	}
}

func TestBacklogCheckGivesWayToABuild(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	started := make(chan struct{})
	fx.onCall = func(p backlogCheckCall) (string, error) {
		close(started)
		time.Sleep(300 * time.Millisecond)
		return backlogReplyAll(p.Prompt, backlogCheckAnswerStill, "", "still true"), nil
	}
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model"}, 1)
	done := make(chan bool, 1)
	go func() { done <- fx.fleet.runBacklogCheckOnce(context.Background()) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the check never started its call")
	}
	route := FactoryProviderPoolRoute{Model: "spare/model"}
	item := FactoryItem{
		ID: "item-1", Version: 1, State: "implementing", RepoID: "repo-1", ProjectRoot: fx.root,
		Effects: []FactoryEffect{{ID: "e1", Kind: "implement", Status: "dispatched", PoolRoute: &route}},
	}
	fx.factory.mu.Lock()
	_, err := fx.factory.append("setup", "hash-1", item)
	fx.factory.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the check did not give way to the build")
	}
	entries, err := fx.store.List(fx.root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	if entries[0].Check != nil {
		t.Fatalf("a cancelled call recorded an answer: %+v", entries[0].Check)
	}
}

// TestBacklogCheckLeavesAProviderAnItemWaitsFor: an item waiting for a route of
// either of its pools keeps the check off every provider those pools name.
func TestBacklogCheckLeavesAProviderAnItemWaitsFor(t *testing.T) {
	routes := []FactoryProviderPoolRoute{{Model: "spare/model"}}
	for name, approval := range map[string]FactoryApproval{
		"implementer": {ImplementerPoolRoutes: routes},
		"reviewer":    {ReviewerPoolRoutes: routes},
	} {
		t.Run(name, func(t *testing.T) {
			fx := newBacklogCheckFixture(t)
			item := FactoryItem{
				ID: "item-1", Version: 1, State: "checking", RepoID: "repo-1", ProjectRoot: fx.root,
				Approvals: []FactoryApproval{approval},
			}
			fx.factory.mu.Lock()
			_, err := fx.factory.append("setup", "hash-1", item)
			fx.factory.mu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			if fx.fleet.backlogCheckItemWaitsForProvider("spare") {
				t.Fatal("an item that is not waiting holds the provider")
			}
			fx.fleet.factory.notePoolWant(item, "spawn", name)
			if !fx.fleet.backlogCheckItemWaitsForProvider("spare") {
				t.Fatal("the provider a waiting item needs is not left to it")
			}
			if fx.fleet.backlogCheckItemWaitsForProvider("other") {
				t.Fatal("a provider the item's pools do not name is held")
			}
		})
	}
}

func TestBacklogCheckStopsAtItsDailyLimit(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model", Daily: 1}, 2)
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	fx.addNote("n2", "Another nit", "web/bridge/a.go", 4, "nit")
	fx.fleet.runBacklogCheckOnce(context.Background())
	if fx.callCount() != 1 {
		t.Fatalf("calls = %d, want 1", fx.callCount())
	}
	// Free the lane and try again: the daily limit holds.
	fx.fleet.runBacklogCheckOnce(context.Background())
	if fx.callCount() != 1 {
		t.Fatalf("calls = %d, want still 1", fx.callCount())
	}
}

func TestBacklogCheckOnlySuggestsAtFirst(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model", Closes: true}, 2)
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	fx.onCall = func(p backlogCheckCall) (string, error) {
		return backlogReplyAll(p.Prompt, backlogCheckAnswerFixed, "value := compute()", "gone"), nil
	}
	fx.fleet.runBacklogCheckOnce(context.Background())
	entry, err := fx.store.Get(mustNoteID(t, fx, "A nit"))
	if err != nil {
		t.Fatal(err)
	}
	if entry.State != backlogOpen {
		t.Fatalf("state = %q, want open until trusted", entry.State)
	}
	if entry.Check == nil || entry.Check.Answer != backlogCheckAnswerFixed {
		t.Fatalf("check = %+v, want the fixed suggestion", entry.Check)
	}
}

func mustNoteID(t *testing.T, fx *backlogCheckFixture, title string) string {
	t.Helper()
	entries, err := fx.store.List(fx.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Title == title {
			return e.ID
		}
	}
	t.Fatalf("no note titled %q", title)
	return ""
}

func (fx *backlogCheckFixture) seedTrust() {
	fx.t.Helper()
	for i := 0; i < 20; i++ {
		entry := fx.addNote("trust-"+strconv.Itoa(i), "Trust note "+strconv.Itoa(i), "web/bridge/a.go", 4, "nit")
		check := BacklogCheck{Answer: backlogCheckAnswerFixed, Judged: backlogCheckJudgedAgreed, Commit: "abc", Model: "spare/model", At: fx.now}
		if _, err := fx.store.RecordCheck(entry.ID, entry.Version, check, false); err != nil {
			fx.t.Fatalf("seed trust: %v", err)
		}
	}
}

func TestBacklogCheckClosesWhenTrusted(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.seedTrust()
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model", Closes: true}, 2)
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	fx.onCall = func(p backlogCheckCall) (string, error) {
		return backlogReplyAll(p.Prompt, backlogCheckAnswerFixed, "value := compute()", "gone"), nil
	}
	fx.fleet.runBacklogCheckOnce(context.Background())
	entry, err := fx.store.Get(mustNoteID(t, fx, "A nit"))
	if err != nil {
		t.Fatal(err)
	}
	if entry.State != backlogDropped || entry.Note != "Fixed: gone" {
		t.Fatalf("entry = %+v, want closed with the reason", entry)
	}
}

func TestBacklogCheckLeavesShouldFixOpen(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.seedTrust()
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model", Closes: true}, 2)
	fx.addNote("n1", "A should fix", "web/bridge/a.go", 4, "should-fix")
	fx.onCall = func(p backlogCheckCall) (string, error) {
		return backlogReplyAll(p.Prompt, backlogCheckAnswerFixed, "value := compute()", "gone"), nil
	}
	fx.fleet.runBacklogCheckOnce(context.Background())
	entry, err := fx.store.Get(mustNoteID(t, fx, "A should fix"))
	if err != nil {
		t.Fatal(err)
	}
	if entry.State != backlogOpen {
		t.Fatalf("should-fix state = %q, want open", entry.State)
	}
}

func TestBacklogCheckAnswersForAFileThatIsGone(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.addNote("n1", "A gone nit", "docs/gone.md", 10, "nit")
	fx.fleet.runBacklogCheckOnce(context.Background())
	if fx.callCount() != 0 {
		t.Fatalf("calls = %d, want no model call for a gone file", fx.callCount())
	}
	entry, err := fx.store.Get(mustNoteID(t, fx, "A gone nit"))
	if err != nil {
		t.Fatal(err)
	}
	if entry.Check == nil || entry.Check.Answer != backlogCheckAnswerOutdated ||
		entry.Check.Reason != "The file docs/gone.md is gone." {
		t.Fatalf("check = %+v, want outdated with the gone-file reason", entry.Check)
	}
}

func TestBacklogCheckBacksOffAfterFailures(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	fx.onCall = func(backlogCheckCall) (string, error) {
		return "", context.DeadlineExceeded
	}
	fx.fleet.runBacklogCheckOnce(context.Background())
	if fx.callCount() != 1 {
		t.Fatalf("calls = %d, want 1", fx.callCount())
	}
	// Five minutes later the check is still backing off.
	fx.now = fx.now.Add(5 * time.Minute)
	fx.fleet.runBacklogCheckOnce(context.Background())
	if fx.callCount() != 1 {
		t.Fatalf("calls after 5m = %d, want still 1", fx.callCount())
	}
	// Ten minutes later it tries again.
	fx.now = fx.now.Add(6 * time.Minute)
	fx.fleet.runBacklogCheckOnce(context.Background())
	if fx.callCount() != 2 {
		t.Fatalf("calls after 11m = %d, want 2", fx.callCount())
	}
	for i := 0; i < 3; i++ {
		fx.now = fx.now.Add(11 * time.Minute)
		fx.fleet.runBacklogCheckOnce(context.Background())
	}
	if fx.callCount() != 5 {
		t.Fatalf("calls = %d, want 5", fx.callCount())
	}
	fx.now = fx.now.Add(time.Hour)
	fx.fleet.runBacklogCheckOnce(context.Background())
	if fx.callCount() != 5 {
		t.Fatalf("calls an hour after five failures = %d, want still 5", fx.callCount())
	}
	fx.now = fx.now.Add(24 * time.Hour)
	fx.fleet.runBacklogCheckOnce(context.Background())
	if fx.callCount() != 6 {
		t.Fatalf("calls a day later = %d, want 6", fx.callCount())
	}
}

func TestBacklogCheckStopsWhenSwitchedOff(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	started := make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	fx.onCall = func(p backlogCheckCall) (string, error) {
		close(started)
		<-release
		return backlogReplyAll(p.Prompt, backlogCheckAnswerFixed, "value := compute()", "gone"), nil
	}
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model", Closes: true}, 2)
	done := make(chan bool, 1)
	go func() { done <- fx.fleet.runBacklogCheckOnce(context.Background()) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the check never started its call")
	}
	// A person turns the check off while the call is in flight.
	fx.setSettings(nil, 2)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the check kept running after it was switched off")
	}
	entries, err := fx.store.List(fx.root)
	if err != nil || len(entries) != 1 {
		t.Fatalf("entries = %+v, %v", entries, err)
	}
	if entries[0].Check != nil {
		t.Fatalf("a call cancelled by the switch recorded an answer: %+v", entries[0].Check)
	}
	if entries[0].State != backlogOpen {
		t.Fatalf("state = %q, want open", entries[0].State)
	}
}

func TestBacklogCheckStatusReportsClosingInEffect(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model", Closes: true}, 2)
	srv := NewServer(fx.fleet)
	srv.backlogRoutes(fx.store, nil)
	read := func() BacklogCheckStatus {
		t.Helper()
		r := testRequest(http.MethodGet, "/api/factory/backlog/check?project="+fx.root, nil)
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d: %s", w.Code, w.Body.String())
		}
		var status BacklogCheckStatus
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		return status
	}
	if status := read(); status.Closes {
		t.Fatalf("status = %+v, want closes false until trusted", status)
	}
	fx.seedTrust()
	if status := read(); !status.Closes {
		t.Fatalf("status = %+v, want closes true once trusted", status)
	}
}

func TestBacklogCheckStatusRoute(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	fx.onCall = func(p backlogCheckCall) (string, error) {
		return backlogReplyAll(p.Prompt, backlogCheckAnswerStill, "", "still true"), nil
	}
	fx.fleet.runBacklogCheckOnce(context.Background())
	srv := NewServer(fx.fleet)
	srv.backlogRoutes(fx.store, nil)
	r := testRequest(http.MethodGet, "/api/factory/backlog/check?project="+fx.root, nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var status BacklogCheckStatus
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
		t.Fatal(err)
	}
	if !status.On || status.Checked != 1 || status.Unchecked != 0 {
		t.Fatalf("status = %+v, want on with one checked", status)
	}
}

func TestBacklogCheckRechecksClosingAtRecordTime(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.seedTrust()
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model", Closes: true}, 2)
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	started := make(chan struct{})
	proceed := make(chan struct{})
	fx.onCall = func(p backlogCheckCall) (string, error) {
		close(started)
		<-proceed
		return backlogReplyAll(p.Prompt, backlogCheckAnswerFixed, "value := compute()", "gone"), nil
	}
	done := make(chan bool, 1)
	go func() { done <- fx.fleet.runBacklogCheckOnce(context.Background()) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the check never started its call")
	}
	// A person turns closing off while the call is in flight.
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model"}, 2)
	close(proceed)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the check did not finish its call")
	}
	entry, err := fx.store.Get(mustNoteID(t, fx, "A nit"))
	if err != nil {
		t.Fatal(err)
	}
	if entry.State != backlogOpen {
		t.Fatalf("state = %q, want open after closing was switched off mid-call", entry.State)
	}
	if entry.Check == nil || entry.Check.Answer != backlogCheckAnswerFixed {
		t.Fatalf("check = %+v, want the fixed suggestion recorded", entry.Check)
	}
}

func TestBacklogCheckRechecksTrustAtRecordTime(t *testing.T) {
	fx := newBacklogCheckFixture(t)
	fx.seedTrust()
	fx.setSettings(&FactoryBacklogCheck{Model: "spare/model", Closes: true}, 2)
	fx.addNote("n1", "A nit", "web/bridge/a.go", 4, "nit")
	started := make(chan struct{})
	proceed := make(chan struct{})
	fx.onCall = func(p backlogCheckCall) (string, error) {
		close(started)
		<-proceed
		return backlogReplyAll(p.Prompt, backlogCheckAnswerFixed, "value := compute()", "gone"), nil
	}
	done := make(chan bool, 1)
	go func() { done <- fx.fleet.runBacklogCheckOnce(context.Background()) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("the check never started its call")
	}
	// A person refuses suggestions while the call is in flight, so the check
	// loses trust before recording the batch.
	entries, err := fx.store.List(fx.root)
	if err != nil {
		t.Fatal(err)
	}
	later := fx.now.Add(time.Minute)
	refused := 0
	for _, entry := range entries {
		if refused >= 8 {
			break
		}
		if !strings.HasPrefix(entry.Title, "Trust note ") {
			continue
		}
		check := BacklogCheck{Answer: backlogCheckAnswerFixed, Judged: backlogCheckJudgedRefused, Commit: "abc", Model: "spare/model", At: later}
		if _, err := fx.store.RecordCheck(entry.ID, entry.Version, check, false); err != nil {
			t.Fatalf("record refused suggestion %q: %v", entry.ID, err)
		}
		refused++
	}
	if refused != 8 {
		t.Fatalf("refused %d seeded suggestions, want 8", refused)
	}
	close(proceed)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("the check did not finish its call")
	}
	entry, err := fx.store.Get(mustNoteID(t, fx, "A nit"))
	if err != nil {
		t.Fatal(err)
	}
	if entry.State != backlogOpen {
		t.Fatalf("state = %q, want open after trust was lost mid-call", entry.State)
	}
}
