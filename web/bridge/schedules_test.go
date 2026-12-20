package bridge

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marshal/web/bridge/contract"
)

func scheduleRecipe(t *testing.T, f *Fleet) {
	t.Helper()
	if err := f.recipes.Put(Recipe{Name: "nightly", Kind: RecipePrompt, Prompt: "Summarize since {{since}}.",
		Inputs: []RecipeInput{{Name: "since", Required: true}}}); err != nil {
		t.Fatal(err)
	}
}

func putSchedule(t *testing.T, f *Fleet, s Schedule) {
	t.Helper()
	if s.Recipe == "" {
		s.Recipe = "nightly"
	}
	if s.Inputs == nil {
		s.Inputs = map[string]string{"since": "yesterday"}
	}
	s.OwnerID, s.Name = DefaultOwnerID, "n-"+s.ID
	if err := f.ws.PutSchedule(s); err != nil {
		t.Fatal(err)
	}
}

func scheduleAgents(f *Fleet) []Agent {
	var out []Agent
	for _, a := range f.ws.Agents() {
		if a.Origin == OriginSchedule {
			out = append(out, a)
		}
	}
	return out
}

func TestSchedulerFiresAtTheRightMinute(t *testing.T) {
	f, _ := recipeFleet(t, nil)
	scheduleRecipe(t, f)
	putSchedule(t, f, Schedule{ID: "s1", Project: t.TempDir(), Cron: "*/5 * * * *", Enabled: true})
	putSchedule(t, f, Schedule{ID: "off", Project: t.TempDir(), Cron: "* * * * *", Enabled: false})

	f.sched.lastTick = utc("2026-03-02 12:03")
	f.schedulerTick(utc("2026-03-02 12:04"))
	if n := len(scheduleAgents(f)); n != 0 {
		t.Fatalf("%d runs before the due minute", n)
	}
	f.schedulerTick(utc("2026-03-02 12:05"))
	waitFor(t, 5*time.Second, "the run to finish", func() bool {
		s, _ := f.ws.Schedule("s1")
		return s.LastResult == "ok"
	})
	agents := scheduleAgents(f)
	if len(agents) != 1 || agents[0].Recipe != "nightly" {
		t.Fatalf("agents = %+v", agents)
	}
	s, _ := f.ws.Schedule("s1")
	if !s.LastRun.Equal(utc("2026-03-02 12:05")) || s.LastRunAgent != agents[0].ID {
		t.Errorf("schedule = %+v", s)
	}
	// Not due again until 12:10, and a disabled schedule never fires.
	f.schedulerTick(utc("2026-03-02 12:06"))
	f.schedulerTick(utc("2026-03-02 12:09"))
	if n := len(scheduleAgents(f)); n != 1 {
		t.Errorf("%d runs, want 1", n)
	}
	// A tick that spans several minutes still fires a schedule due inside it.
	f.schedulerTick(utc("2026-03-02 12:21"))
	waitFor(t, 5*time.Second, "the catch-up run", func() bool { return len(scheduleAgents(f)) == 2 })
}

func TestSchedulerSkipsWhileThePreviousRunIsActive(t *testing.T) {
	release := make(chan struct{})
	f, _ := recipeFleet(t, blockPrompt(release))
	scheduleRecipe(t, f)
	putSchedule(t, f, Schedule{ID: "s1", Project: t.TempDir(), Cron: "* * * * *", Enabled: true})

	f.sched.lastTick = utc("2026-03-02 12:00")
	f.schedulerTick(utc("2026-03-02 12:01"))
	waitFor(t, 5*time.Second, "the first run to start", func() bool { return len(scheduleAgents(f)) == 1 })
	f.schedulerTick(utc("2026-03-02 12:02"))
	if n := len(scheduleAgents(f)); n != 1 {
		t.Fatalf("overlapping run started: %d agents", n)
	}
	// A due run is dispatched on its own goroutine, so the skip is recorded
	// asynchronously rather than before the tick returns.
	waitFor(t, 5*time.Second, "the overlapping run to be skipped", func() bool {
		s, _ := f.ws.Schedule("s1")
		return s.LastResult == "skipped: previous run active"
	})
	close(release)
	waitFor(t, 5*time.Second, "the first run to end", func() bool {
		f.sched.mu.Lock()
		defer f.sched.mu.Unlock()
		return len(f.sched.inflight) == 0
	})
	waitFor(t, 5*time.Second, "its result", func() bool { s, _ := f.ws.Schedule("s1"); return s.LastResult == "ok" })
	f.schedulerTick(utc("2026-03-02 12:03"))
	waitFor(t, 5*time.Second, "the next run", func() bool { return len(scheduleAgents(f)) == 2 })
}

func TestSchedulerRecordsAFailureToStart(t *testing.T) {
	f, _ := recipeFleet(t, nil)
	scheduleRecipe(t, f)
	putSchedule(t, f, Schedule{ID: "s1", Project: t.TempDir(), Cron: "* * * * *", Enabled: true, Recipe: "gone"})
	f.sched.lastTick = utc("2026-03-02 12:00")
	f.schedulerTick(utc("2026-03-02 12:01"))
	// The tick dispatches its due runs on their own goroutines, so the failure
	// is recorded asynchronously.
	waitFor(t, 5*time.Second, "the failed start to be recorded", func() bool {
		s, _ := f.ws.Schedule("s1")
		return strings.HasPrefix(s.LastResult, "failed to start:")
	})
	s, _ := f.ws.Schedule("s1")
	if !strings.HasPrefix(s.LastResult, "failed to start:") || !s.LastRun.Equal(utc("2026-03-02 12:01")) {
		t.Errorf("schedule = %+v", s)
	}
	// The slot is free again: the next minute tries again rather than skipping.
	f.schedulerTick(utc("2026-03-02 12:02"))
	waitFor(t, 5*time.Second, "the retry to run", func() bool {
		s, _ := f.ws.Schedule("s1")
		return s.LastRun.Equal(utc("2026-03-02 12:02")) && !strings.HasPrefix(s.LastResult, "skipped")
	})
}

// TestSchedulerTickDoesNotBlockOnSlowSchedule pins the asynchronous dispatch: a
// due schedule whose start is held must not hold the tick, so the schedules
// sorted behind it still start in the same minute. A synchronous tick would run
// the held schedule's start inline, never reach the one behind it, and never
// return.
func TestSchedulerTickDoesNotBlockOnSlowSchedule(t *testing.T) {
	f, _ := recipeFleet(t, nil)
	scheduleRecipe(t, f)
	slowRoot, fastRoot := t.TempDir(), t.TempDir()
	// Schedules are sorted by id, so the held one is reached first.
	putSchedule(t, f, Schedule{ID: "a-slow", Project: slowRoot, Cron: "* * * * *", Enabled: true})
	putSchedule(t, f, Schedule{ID: "b-fast", Project: fastRoot, Cron: "* * * * *", Enabled: true})

	release := make(chan struct{})
	// Closed on every exit path, so a failing assertion never leaves the held
	// start parked: the fixture's cleanup would wait its full timeout for the
	// in-flight run before closing the fleet.
	defer close(release)
	started := make(chan struct{}, 1)
	buildChild := f.newProjectChild
	f.newProjectChild = func(root, socket string) (*Child, error) {
		if filepath.Clean(root) == filepath.Clean(slowRoot) {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
		}
		return buildChild(root, socket)
	}

	f.sched.lastTick = utc("2026-03-02 12:00")
	tickDone := make(chan struct{})
	go func() {
		f.schedulerTick(utc("2026-03-02 12:01"))
		close(tickDone)
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("the held schedule's start never began")
	}
	// The start is still holding, so the tick can only have returned if it
	// dispatched it rather than running it inline.
	select {
	case <-tickDone:
	case <-time.After(5 * time.Second):
		t.Fatal("schedulerTick was held by one schedule's blocked start")
	}
	waitFor(t, 5*time.Second, "the schedule behind the held one to start", func() bool {
		for _, a := range scheduleAgents(f) {
			if filepath.Clean(a.Project) == filepath.Clean(fastRoot) {
				return true
			}
		}
		return false
	})
}

func TestScheduleRunNowRoute(t *testing.T) {
	release := make(chan struct{})
	f, _ := recipeFleet(t, blockPrompt(release))
	scheduleRecipe(t, f)
	putSchedule(t, f, Schedule{ID: "s1", Project: t.TempDir(), Cron: "@daily", Enabled: false})
	s := NewServer(f)

	rec := doReq(t, s, http.MethodPost, "/api/schedules/s1/run", nil, nil)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("run now = %d %s", rec.Code, rec.Body.String())
	}
	if a := scheduleAgents(f); len(a) != 1 {
		t.Fatalf("agents = %+v", a)
	}
	if rec := doReq(t, s, http.MethodPost, "/api/schedules/s1/run", nil, nil); rec.Code != http.StatusConflict {
		t.Errorf("run now while active = %d", rec.Code)
	}
	close(release)
	if rec := doReq(t, s, http.MethodPost, "/api/schedules/zzz/run", nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("run now unknown = %d", rec.Code)
	}
}

func TestScheduleRoutesAndValidation(t *testing.T) {
	f, _ := recipeFleet(t, nil)
	scheduleRecipe(t, f)
	s := NewServer(f)
	root := t.TempDir()
	good := map[string]any{"name": "Nightly", "recipe": "nightly", "project": root, "cron": "0 3 * * *",
		"inputs": map[string]string{"since": "1d"}, "enabled": true}

	rec := doReq(t, s, http.MethodPost, "/api/schedules", good, nil)
	var created Schedule
	decodeBody(t, rec, &created)
	if rec.Code != http.StatusCreated || created.ID == "" || created.OwnerID != DefaultOwnerID {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	if findEvent(auditTail(t, f), AuditScheduleSaved) == nil {
		t.Error("save not audited")
	}
	var list []Schedule
	decodeBody(t, doReq(t, s, http.MethodGet, "/api/schedules", nil, nil), &list)
	if len(list) != 1 || list[0].ID != created.ID {
		t.Fatalf("list = %+v", list)
	}

	mutate := func(k string, v any) map[string]any {
		m := map[string]any{}
		for kk, vv := range good {
			m[kk] = vv
		}
		m[k] = v
		return m
	}
	for name, tc := range map[string]struct {
		body map[string]any
		want int
	}{
		"bad cron":       {mutate("cron", "61 * * * *"), http.StatusBadRequest},
		"seconds field":  {mutate("cron", "0 0 3 * * *"), http.StatusBadRequest},
		"unknown recipe": {mutate("recipe", "nope"), http.StatusNotFound},
		"missing input":  {mutate("inputs", map[string]string{}), http.StatusBadRequest},
		"relative path":  {mutate("project", "rel"), http.StatusBadRequest},
		"unknown repo":   {mutate("repoId", "ghost"), http.StatusBadRequest},
		"no name":        {mutate("name", ""), http.StatusBadRequest},
	} {
		if rec := doReq(t, s, http.MethodPost, "/api/schedules", tc.body, nil); rec.Code != tc.want {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body.String(), tc.want)
		}
	}

	// A PUT cannot rewrite run history.
	_ = f.ws.PutSchedule(func() Schedule { c := created; c.LastResult = "ok"; c.LastRunAgent = "a9"; return c }())
	put := mutate("cron", "@hourly")
	put["lastResult"], put["lastRunAgent"] = "forged", "forged"
	rec = doReq(t, s, http.MethodPut, "/api/schedules/"+created.ID, put, nil)
	var updated Schedule
	decodeBody(t, rec, &updated)
	if rec.Code != http.StatusOK || updated.Cron != "@hourly" || updated.LastResult != "ok" || updated.LastRunAgent != "a9" || updated.ID != created.ID {
		t.Fatalf("put = %d %+v", rec.Code, updated)
	}
	if rec := doReq(t, s, http.MethodPut, "/api/schedules/zzz", good, nil); rec.Code != http.StatusNotFound {
		t.Errorf("put unknown = %d", rec.Code)
	}
	if rec := doReq(t, s, http.MethodDelete, "/api/schedules/"+created.ID, nil, nil); rec.Code != http.StatusOK {
		t.Errorf("delete = %d", rec.Code)
	}
	if findEvent(auditTail(t, f), AuditScheduleDeleted) == nil {
		t.Error("delete not audited")
	}
	if rec := doReq(t, s, http.MethodDelete, "/api/schedules/"+created.ID, nil, nil); rec.Code != http.StatusNotFound {
		t.Errorf("second delete = %d", rec.Code)
	}
}

func TestSchedulerTimezoneValidationAndFiring(t *testing.T) {
	if _, err := time.LoadLocation("Australia/Sydney"); err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	f, _ := recipeFleet(t, nil)
	scheduleRecipe(t, f)
	putSchedule(t, f, Schedule{ID: "s1", Project: t.TempDir(), Cron: "0 9 * * *",
		Timezone: "Australia/Sydney", Enabled: true})
	// 2026-04-02 09:00 in Sydney (AEDT) is 2026-04-01 22:00 UTC: a UTC
	// schedule would not fire at 22:00 UTC, its fire being 09:00 UTC.
	f.sched.lastTick = utc("2026-04-01 21:59")
	f.schedulerTick(utc("2026-04-01 22:00"))
	waitFor(t, 5*time.Second, "the Sydney run to finish", func() bool {
		s, _ := f.ws.Schedule("s1")
		return s.LastResult == "ok"
	})
	if s, _ := f.ws.Schedule("s1"); !s.LastRun.Equal(utc("2026-04-01 22:00")) {
		t.Errorf("LastRun = %s, want 2026-04-01 22:00 UTC", s.LastRun)
	}
	f.schedulerTick(utc("2026-04-01 22:01"))
	if n := len(scheduleAgents(f)); n != 1 {
		t.Errorf("%d runs, want the one Sydney fire", n)
	}

	f2, _ := recipeFleet(t, nil)
	scheduleRecipe(t, f2)
	s := NewServer(f2)
	good := map[string]any{"name": "Nightly", "recipe": "nightly", "project": t.TempDir(),
		"cron": "0 3 * * *", "inputs": map[string]string{"since": "1d"}, "enabled": true}
	for _, tz := range []string{"Not/AZone", "Local", "Mars/Olympus"} {
		body := map[string]any{}
		for k, v := range good {
			body[k] = v
		}
		body["timezone"] = tz
		if rec := doReq(t, s, http.MethodPost, "/api/schedules", body, nil); rec.Code != http.StatusBadRequest {
			t.Errorf("timezone %q = %d %s, want 400", tz, rec.Code, rec.Body.String())
		}
	}
	good["timezone"] = "Australia/Sydney"
	rec := doReq(t, s, http.MethodPost, "/api/schedules", good, nil)
	var created Schedule
	decodeBody(t, rec, &created)
	if rec.Code != http.StatusCreated || created.Timezone != "Australia/Sydney" {
		t.Fatalf("create with timezone = %d %s", rec.Code, rec.Body.String())
	}
}

func TestSchedulerDrainCatchUpBounded(t *testing.T) {
	x := newDrainIntakeFixture(t)
	f := x.f
	scheduleRecipe(t, f)
	putSchedule(t, f, Schedule{ID: "s1", Project: t.TempDir(), Cron: "*/5 * * * *", Enabled: true})
	f.sched.lastTick = utc("2026-03-02 12:03")

	opID := x.start(t)
	// A short drain keeps the window: the due fire at 12:05 is still the
	// scheduler's to make when admission reopens.
	f.schedulerTick(utc("2026-03-02 12:05"))
	f.sched.mu.Lock()
	last := f.sched.lastTick
	f.sched.mu.Unlock()
	if !last.Equal(utc("2026-03-02 12:03")) {
		t.Fatalf("lastTick advanced to %s inside the catch-up window", last)
	}
	// A drain that outlasts the cap advances the window to the current
	// minute, so reopening does not replay every fire the outage missed.
	f.schedulerTick(utc("2026-03-02 12:40"))
	f.sched.mu.Lock()
	last = f.sched.lastTick
	f.sched.mu.Unlock()
	if !last.Equal(utc("2026-03-02 12:40")) {
		t.Fatalf("lastTick = %s after a prolonged drain, want 2026-03-02 12:40", last)
	}
	// Once a drain is past the cap the window keeps moving with the clock:
	// two more ticks of the same drain do not leave it up to a cap plus a
	// tick behind.
	for _, tick := range []string{"2026-03-02 12:42", "2026-03-02 12:43"} {
		f.schedulerTick(utc(tick))
		f.sched.mu.Lock()
		last = f.sched.lastTick
		f.sched.mu.Unlock()
		if !last.Equal(utc(tick)) {
			t.Fatalf("lastTick = %s inside a prolonged drain, want %s", last, tick)
		}
	}
	x.withdraw(t, opID)
	f.schedulerTick(utc("2026-03-02 12:44"))
	if n := len(scheduleAgents(f)); n != 0 {
		t.Fatalf("%d stale fires replayed after the drain", n)
	}
	// The next fire after the drain is still the scheduler's to make.
	f.schedulerTick(utc("2026-03-02 12:45"))
	waitFor(t, 5*time.Second, "the fire after the drain", func() bool {
		return len(scheduleAgents(f)) == 1
	})
}

func TestSchedulerReconcilesStaleRunningOnStart(t *testing.T) {
	f, _ := recipeFleet(t, nil)
	scheduleRecipe(t, f)
	root := t.TempDir()
	// "0 0 30 2 *" never fires, so no tick of the real clock can run it.
	putSchedule(t, f, Schedule{ID: "s-gone", Project: root, Cron: "0 0 30 2 *", Enabled: false,
		LastRun: utc("2026-03-02 03:00"), LastRunAgent: "a-gone", LastResult: "running"})
	putSchedule(t, f, Schedule{ID: "s-skipped", Project: root, Cron: "0 0 30 2 *", Enabled: false,
		LastRun: utc("2026-03-02 03:00"), LastRunAgent: "a-skipped",
		LastResult: skippedResultPrefix + "previous run active"})
	putSchedule(t, f, Schedule{ID: "s-live", Project: root, Cron: "0 0 30 2 *", Enabled: false,
		LastRun: utc("2026-03-02 03:00"), LastRunAgent: "a-live", LastResult: "running"})
	putSchedule(t, f, Schedule{ID: "s-ok", Project: root, Cron: "0 0 30 2 *", Enabled: false,
		LastRun: utc("2026-03-02 03:00"), LastRunAgent: "a-ok", LastResult: "ok"})
	// A run recorded before its spawn returned an agent id — the window in
	// which a second tick is skipped behind it — has nothing live behind it
	// either: an empty id is tracked by neither the in-flight table nor the
	// runtimes, so it is reconciled too.
	putSchedule(t, f, Schedule{ID: "s-unnamed", Project: root, Cron: "0 0 30 2 *", Enabled: false,
		LastRun: utc("2026-03-02 03:00"), LastResult: "running"})
	putSchedule(t, f, Schedule{ID: "s-unnamed-skipped", Project: root, Cron: "0 0 30 2 *", Enabled: false,
		LastRun: utc("2026-03-02 03:00"), LastResult: skippedResultPrefix + "previous run active"})
	// The fleet still holds a runtime for one recorded agent: that run is
	// this image's own, and is left alone.
	f.mu.Lock()
	f.runtimes["a-live"] = &agentRuntime{id: "a-live"}
	f.mu.Unlock()

	f.StartScheduler(nil)

	gone, _ := f.ws.Schedule("s-gone")
	if gone.LastResult != "interrupted: daemon restarted" || !gone.LastRun.Equal(utc("2026-03-02 03:00")) ||
		gone.LastRunAgent != "a-gone" {
		t.Errorf("s-gone = %+v, want interrupted with its history kept", gone)
	}
	if s, _ := f.ws.Schedule("s-skipped"); s.LastResult != "interrupted: daemon restarted" {
		t.Errorf("s-skipped = %q, want interrupted", s.LastResult)
	}
	if s, _ := f.ws.Schedule("s-live"); s.LastResult != "running" {
		t.Errorf("s-live = %q, want running for a live run", s.LastResult)
	}
	if s, _ := f.ws.Schedule("s-ok"); s.LastResult != "ok" {
		t.Errorf("s-ok = %q, want ok", s.LastResult)
	}
	for _, id := range []string{"s-unnamed", "s-unnamed-skipped"} {
		s, _ := f.ws.Schedule(id)
		if s.LastResult != "interrupted: daemon restarted" {
			t.Errorf("%s = %q, want interrupted: an empty agent id has nothing live behind it", id, s.LastResult)
		}
		if !s.LastRun.Equal(utc("2026-03-02 03:00")) {
			t.Errorf("%s LastRun = %s, want its history kept", id, s.LastRun)
		}
	}
}

func TestScheduleListComputesNextRunAndDiagnostic(t *testing.T) {
	if _, err := time.LoadLocation("Australia/Sydney"); err != nil {
		t.Skipf("no tzdata: %v", err)
	}
	f, _ := recipeFleet(t, nil)
	scheduleRecipe(t, f)
	root := t.TempDir()
	now := utc("2026-03-02 12:00")
	f.clock = func() time.Time { return now }
	s := NewServer(f)

	putSchedule(t, f, Schedule{ID: "s-on", Project: root, Cron: "0 3 * * *",
		Timezone: "Australia/Sydney", Enabled: true})
	putSchedule(t, f, Schedule{ID: "s-off", Project: root, Cron: "0 3 * * *", Enabled: false})
	putSchedule(t, f, Schedule{ID: "s-recipe", Project: root, Cron: "0 3 * * *", Enabled: true, Recipe: "gone"})
	putSchedule(t, f, Schedule{ID: "s-repo", RepoID: "ghost", Cron: "0 3 * * *", Enabled: true})
	putSchedule(t, f, Schedule{ID: "s-cron", Project: root, Cron: "nope", Enabled: true})
	putSchedule(t, f, Schedule{ID: "s-tz", Project: root, Cron: "0 3 * * *", Timezone: "Not/AZone", Enabled: true})

	rec := doReq(t, s, http.MethodGet, "/api/schedules", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body.String())
	}
	var list []Schedule
	decodeBody(t, rec, &list)
	byID := map[string]Schedule{}
	for _, sc := range list {
		byID[sc.ID] = sc
	}
	// 03:00 on 2026-03-03 in Sydney (AEDT) is 2026-03-02 16:00 UTC.
	on := byID["s-on"]
	if !on.NextRun.Equal(utc("2026-03-02 16:00")) || on.Diagnostic != "" {
		t.Errorf("s-on = %+v, want nextRun 2026-03-02 16:00 UTC and no diagnostic", on)
	}
	if off := byID["s-off"]; !off.NextRun.IsZero() || off.Diagnostic != "" {
		t.Errorf("s-off = %+v, want no nextRun and no diagnostic", off)
	}
	for _, id := range []string{"s-recipe", "s-repo", "s-cron", "s-tz"} {
		sc := byID[id]
		if sc.Diagnostic == "" {
			t.Errorf("%s has no diagnostic: %+v", id, sc)
		}
		if !sc.NextRun.IsZero() {
			t.Errorf("%s computed nextRun %s for a broken schedule", id, sc.NextRun)
		}
	}
	// The computed fields never reach the stored schedules or fleet.json.
	for _, sc := range f.ws.Schedules() {
		if !sc.NextRun.IsZero() || sc.Diagnostic != "" {
			t.Errorf("%s stored its computed fields: %+v", sc.ID, sc)
		}
	}
	data, err := os.ReadFile(f.ws.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "nextRun") || strings.Contains(string(data), "diagnostic") {
		t.Errorf("fleet.json carries computed schedule fields: %s", data)
	}
}

func TestScheduleMutationsEmitDelta(t *testing.T) {
	release := make(chan struct{})
	f, _ := recipeFleet(t, blockPrompt(release))
	scheduleRecipe(t, f)
	s := NewServer(f)
	root := t.TempDir()

	deltas := func() []contract.SchedulesDelta {
		var out []contract.SchedulesDelta
		for _, ev := range f.fleetLog.Tail(fleetStreamKey) {
			var d contract.SchedulesDelta
			if json.Unmarshal(ev.Data, &d) == nil && d.Kind == contract.DeltaSchedules {
				out = append(out, d)
			}
		}
		return out
	}

	body := map[string]any{"name": "Nightly", "recipe": "nightly", "project": root,
		"cron": "@daily", "inputs": map[string]string{"since": "1d"}, "enabled": true}
	rec := doReq(t, s, http.MethodPost, "/api/schedules", body, nil)
	var created Schedule
	decodeBody(t, rec, &created)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", rec.Code, rec.Body.String())
	}
	if got := deltas(); len(got) != 1 || got[0].ScheduleID != created.ID {
		t.Fatalf("save deltas = %+v", got)
	}
	// A run's start and completion each emit a delta.
	if _, err := f.runSchedule(t.Context(), created.ID, f.now()); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitFor(t, 5*time.Second, "the run's result", func() bool {
		sc, _ := f.ws.Schedule(created.ID)
		return sc.LastResult == "ok"
	})
	if got := deltas(); len(got) < 3 || got[len(got)-1].ScheduleID != created.ID {
		t.Fatalf("run deltas = %+v", got)
	}
	body["cron"] = "@hourly"
	if rec := doReq(t, s, http.MethodPut, "/api/schedules/"+created.ID, body, nil); rec.Code != http.StatusOK {
		t.Fatalf("put = %d %s", rec.Code, rec.Body.String())
	}
	beforeDelete := len(deltas())
	if rec := doReq(t, s, http.MethodDelete, "/api/schedules/"+created.ID, nil, nil); rec.Code != http.StatusOK {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body.String())
	}
	if got := deltas(); len(got) != beforeDelete+1 || got[len(got)-1].ScheduleID != created.ID {
		t.Fatalf("delete deltas = %+v", got)
	}
}

func TestScheduleHistoryWritesDoNotUndoAConcurrentEdit(t *testing.T) {
	f, _ := recipeFleet(t, nil)
	scheduleRecipe(t, f)
	root := t.TempDir()
	putSchedule(t, f, Schedule{ID: "s1", Project: root, Cron: "@daily", Enabled: true})
	s := NewServer(f)

	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				f.updateSchedule("s1", func(sc *Schedule) { sc.LastResult = "tick" })
			}
		}
	}()
	body := map[string]any{"name": "n", "recipe": "nightly", "project": root, "cron": "@hourly",
		"inputs": map[string]string{"since": "x"}, "enabled": false}
	for i := 0; i < 30; i++ {
		if rec := doReq(t, s, http.MethodPut, "/api/schedules/s1", body, nil); rec.Code != http.StatusOK {
			t.Fatalf("put = %d %s", rec.Code, rec.Body.String())
		}
		if got, _ := f.ws.Schedule("s1"); got.Enabled || got.Cron != "@hourly" {
			t.Fatalf("a history write undid the edit on round %d: %+v", i, got)
		}
	}
	close(stop)
	<-done
}
