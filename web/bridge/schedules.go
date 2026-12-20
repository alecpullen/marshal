package bridge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

var (
	// ErrUnknownSchedule is returned when no schedule has the id.
	ErrUnknownSchedule = errors.New("bridge: unknown schedule")
	errInvalidSchedule = errors.New("bridge: invalid schedule")
	// errScheduleActive is returned by run-now while the previous run is
	// still going.
	errScheduleActive = errors.New("bridge: the previous run of this schedule is still active")
)

// Schedule runs a recipe on a UTC cron.
type Schedule struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Recipe  string `json:"recipe"`
	Project string `json:"project,omitempty"`
	// RepoID and Ref run the recipe on a fresh checkout of a registered
	// repo instead of a local project.
	RepoID string            `json:"repoId,omitempty"`
	Ref    string            `json:"ref,omitempty"`
	Inputs map[string]string `json:"inputs,omitempty"`
	Cron   string            `json:"cron"`
	// Timezone is the optional IANA timezone the cron is evaluated in
	// (for example "Australia/Sydney"). Empty or "UTC" means UTC, which is
	// what a schedule stored before the field existed runs in.
	Timezone string `json:"timezone,omitempty"`
	Enabled  bool   `json:"enabled"`
	// NextRun and Diagnostic are computed on read for an API answer and
	// never stored: NextRun is the next UTC fire of an enabled schedule
	// that is valid, and Diagnostic names what is broken about one that
	// cannot run. The stored copy carries neither.
	NextRun      time.Time `json:"nextRun,omitzero"`
	Diagnostic   string    `json:"diagnostic,omitempty"`
	LastRun      time.Time `json:"lastRun,omitzero"`
	LastRunAgent string    `json:"lastRunAgent,omitempty"`
	LastResult   string    `json:"lastResult,omitempty"`
	OwnerID      string    `json:"ownerId"`
}

// Schedules returns every schedule, sorted by id.
func (w *Workspace) Schedules() []Schedule {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := make([]Schedule, 0, len(w.schedules))
	for _, s := range w.schedules {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Schedule returns one schedule by id.
func (w *Workspace) Schedule(id string) (Schedule, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	s, ok := w.schedules[id]
	return s, ok
}

// PutSchedule stores a schedule, replacing any with the same id.
func (w *Workspace) PutSchedule(s Schedule) error {
	if s.ID == "" {
		return errors.New("schedule id is required")
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.schedules[s.ID] = s
	return w.save()
}

// UpdateSchedule applies mutate to the stored schedule under the workspace
// lock, so a read-modify-write cannot overwrite a concurrent edit. It
// returns the stored result, or ErrUnknownSchedule.
func (w *Workspace) UpdateSchedule(id string, mutate func(*Schedule)) (Schedule, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	cur, ok := w.schedules[id]
	if !ok {
		return Schedule{}, ErrUnknownSchedule
	}
	mutate(&cur)
	cur.ID = id
	w.schedules[id] = cur
	return cur, w.save()
}

// RemoveSchedule deletes a schedule.
func (w *Workspace) RemoveSchedule(id string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if _, ok := w.schedules[id]; !ok {
		return ErrUnknownSchedule
	}
	delete(w.schedules, id)
	return w.save()
}

// skippedResultPrefix starts the LastResult of a run skipped because the
// previous run was still active.
const skippedResultPrefix = "skipped: "

// interruptedResult is the LastResult written for a run a daemon restart
// interrupted: the run was still marked active when this image started, and
// nothing in this image is tracking it.
const interruptedResult = "interrupted: daemon restarted"

// scheduleDrainCatchUpMax bounds how long a drain's window is retained. A
// drain up to this long is the short gap a restart or a staged build
// makes, and the due occurrence stays for the tick after admission
// reopens. A longer one is an outage: keeping its window would fire every
// occurrence that came due during it at once, so the window is moved to the
// current minute instead.
const scheduleDrainCatchUpMax = 5 * time.Minute

// schedulerState tracks runs in flight, by schedule id.
type schedulerState struct {
	mu       sync.Mutex
	inflight map[string]string // schedule id -> agent id
	lastTick time.Time
	// ctx is what due runs are started under: cancelled when the fleet
	// closes, so a start still in flight is cancelled with the daemon
	// instead of starting work behind its back. Nil (a fleet whose
	// scheduler was never started) means context.Background().
	ctx context.Context
	// drainOverflow records a drain that has already outlasted
	// scheduleDrainCatchUpMax. From there the window is moved up on every
	// tick, so a long drain leaves a window of one tick behind the current
	// minute rather than a cap plus a tick.
	drainOverflow bool
}

// scheduleLocation resolves a schedule's Timezone. Empty and "UTC" are UTC;
// anything else must be an IANA timezone name. "Local" is refused: the
// schedule's zone belongs to the schedule, not to the daemon's machine.
func scheduleLocation(tz string) (*time.Location, error) {
	if tz == "" || strings.EqualFold(tz, "UTC") {
		return time.UTC, nil
	}
	if strings.EqualFold(tz, "Local") {
		return nil, fmt.Errorf("timezone %q is not an IANA timezone", tz)
	}
	loc, err := time.LoadLocation(tz)
	if err != nil {
		return nil, fmt.Errorf("timezone %q is not an IANA timezone", tz)
	}
	return loc, nil
}

// validateSchedule checks everything a schedule needs to run later, so a
// bad one is refused when saved rather than failing silently at 3am.
func (f *Fleet) validateSchedule(s Schedule) error {
	bad := func(format string, a ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{errInvalidSchedule}, a...)...)
	}
	if s.Name == "" {
		return bad("name is required")
	}
	if _, err := ParseCron(s.Cron); err != nil {
		return bad("%v", err)
	}
	if _, err := scheduleLocation(s.Timezone); err != nil {
		return bad("%v", err)
	}
	rec, err := f.recipes.Get(s.Recipe)
	if err != nil {
		return err
	}
	if _, err := render(rec.Prompt, s.Inputs, rec.Inputs); err != nil {
		return bad("%v", err)
	}
	if s.RepoID != "" {
		if _, ok := f.ws.Repo(s.RepoID); !ok {
			return bad("repo %q is not registered", s.RepoID)
		}
	} else if err := ValidateProjectRoot(s.Project); err != nil {
		return bad("%v", err)
	}
	return nil
}

// StartScheduler runs due schedules until the fleet closes. It reconciles the
// schedules a previous image left marked as running, then ticks on each UTC
// minute boundary; clock is the time source (nil means time.Now). Missed
// ticks, for instance while the bridge was down, are not made up.
func (f *Fleet) StartScheduler(clock func() time.Time) {
	if clock == nil {
		clock = time.Now
	}
	f.reconcileSchedulesOnStart()
	// A due run is started under this context: a daemon shutdown cancels a
	// start still waiting on admission or capacity rather than letting it
	// begin work behind the exit's back.
	ctx, cancel := context.WithCancel(context.Background())
	f.sched.mu.Lock()
	f.sched.lastTick = clock().UTC().Truncate(time.Minute)
	f.sched.drainOverflow = false
	f.sched.ctx = ctx
	f.sched.mu.Unlock()
	go func() {
		select {
		case <-f.done:
			cancel()
		case <-ctx.Done():
		}
	}()
	go func() {
		for {
			// Each tick is timed to the next UTC minute boundary from
			// clock, never from a ticker's start offset: a fire then lands
			// at its minute instead of up to a minute late, and a clock
			// that moved or a timer that drifted cannot walk the window
			// out of step, because every boundary is computed afresh.
			now := clock().UTC()
			t := time.NewTimer(now.Truncate(time.Minute).Add(time.Minute).Sub(now))
			select {
			case <-f.done:
				t.Stop()
				return
			case <-t.C:
			}
			f.schedulerTick(clock().UTC())
		}
	}()
}

// reconcileSchedulesOnStart repairs the schedules a previous daemon image left
// marked as running. The in-flight table is memory-only, so a schedule whose
// LastResult still says "running" (or says a tick was skipped behind a run
// that was active) belongs to a run this image does not have unless its
// recorded agent is live. A run the restart lost is written as interrupted,
// rather than leaving the schedule showing "running" until its next fire.
func (f *Fleet) reconcileSchedulesOnStart() {
	for _, s := range f.ws.Schedules() {
		if s.LastResult != "running" && !strings.HasPrefix(s.LastResult, skippedResultPrefix) {
			continue
		}
		if f.scheduleRunLive(s.ID, s.LastRunAgent) {
			continue
		}
		f.updateSchedule(s.ID, func(s *Schedule) { s.LastResult = interruptedResult })
	}
}

// scheduleRunLive reports whether a schedule's recorded run is still live in
// this image: the schedule has an in-flight entry, or the recorded agent is one
// the in-flight table names or the fleet still holds a runtime for. An empty
// agent id is nothing to be live — a run recorded before the spawn returned an
// id, which a restart lost with the rest of the in-flight table — so it falls
// through rather than counting as live.
func (f *Fleet) scheduleRunLive(scheduleID, agentID string) bool {
	f.sched.mu.Lock()
	if _, live := f.sched.inflight[scheduleID]; live {
		f.sched.mu.Unlock()
		return true
	}
	named := false
	if agentID != "" {
		for _, id := range f.sched.inflight {
			if id == agentID {
				named = true
				break
			}
		}
	}
	f.sched.mu.Unlock()
	if named {
		return true
	}
	if agentID == "" {
		return false
	}
	f.mu.Lock()
	_, live := f.runtimes[agentID]
	f.mu.Unlock()
	return live
}

// schedulerTick runs every enabled schedule whose next fire time falls in
// (lastTick, now].
func (f *Fleet) schedulerTick(now time.Time) {
	// A drain holds admission, so the tick starts nothing: the window does
	// not move past a fire that could not be admitted. That is what retains
	// the due occurrence under the schedule's own delivery semantics — the
	// next tick after the drain settles sees the same fire and runs it once,
	// rather than this one claiming it or a catch-up replaying it.
	//
	// A drain that outlasts scheduleDrainCatchUpMax stops being the short
	// gap a restart makes: the window is moved up to the current minute, so
	// reopening admission does not fire every occurrence that came due
	// during the outage at once.
	if f.intakeGateClosed() {
		f.sched.mu.Lock()
		if f.sched.drainOverflow || now.Sub(f.sched.lastTick) > scheduleDrainCatchUpMax {
			f.sched.drainOverflow = true
			f.sched.lastTick = now.Truncate(time.Minute)
		}
		f.sched.mu.Unlock()
		return
	}
	f.sched.mu.Lock()
	last := f.sched.lastTick
	f.sched.lastTick = now.Truncate(time.Minute)
	f.sched.drainOverflow = false
	ctx := f.sched.ctx
	f.sched.mu.Unlock()
	if last.IsZero() {
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	for _, s := range f.ws.Schedules() {
		if !s.Enabled {
			continue
		}
		loc, err := scheduleLocation(s.Timezone)
		if err != nil {
			continue
		}
		c, err := ParseCron(s.Cron)
		if err != nil {
			continue
		}
		if next := c.NextIn(last, loc); next.IsZero() || next.After(now) {
			continue
		}
		// Each due run is dispatched on its own goroutine: a start that waits
		// on admission or capacity — a drain, a full slot pool — would
		// otherwise hold the tick for its whole duration, drop the other due
		// schedules behind it, and skip the following minute's tick. The
		// schedule's own inflight entry is what keeps one schedule from
		// running twice, so a duplicate fire still skips rather than doubling.
		id := s.ID
		go func() {
			if _, err := f.runSchedule(ctx, id, now); err != nil {
				slog.Default().Warn("webbridge: scheduled run failed", "schedule", id, "err", err)
			}
		}()
	}
}

func (f *Fleet) updateSchedule(id string, mutate func(*Schedule)) {
	// A schedule deleted while it ran is simply gone.
	if _, err := f.ws.UpdateSchedule(id, mutate); err != nil {
		if !errors.Is(err, ErrUnknownSchedule) {
			slog.Default().Warn("webbridge: record schedule result failed", "schedule", id, "err", err)
		}
		return
	}
	f.emitSchedulesDelta(id)
}

// emitSchedulesDelta announces that a schedule's row changed: it was saved or
// deleted, or a run's result was recorded. The delta carries no rows, so a
// reader asks GET /api/schedules again.
func (f *Fleet) emitSchedulesDelta(id string) {
	f.emit(contract.SchedulesDelta{Kind: contract.DeltaSchedules, ScheduleID: id})
}

// decorateSchedule fills in a schedule's computed fields — NextRun and
// Diagnostic — for an API answer. Neither is stored: the stored copy is the
// record, and these describe that record as it stands now.
func (f *Fleet) decorateSchedule(s Schedule, now time.Time) Schedule {
	s.NextRun, s.Diagnostic = time.Time{}, ""
	loc, err := scheduleLocation(s.Timezone)
	if err != nil {
		s.Diagnostic = err.Error()
		return s
	}
	c, err := ParseCron(s.Cron)
	if err != nil {
		s.Diagnostic = err.Error()
		return s
	}
	rec, err := f.recipes.Get(s.Recipe)
	if err != nil {
		s.Diagnostic = fmt.Sprintf("recipe %q: %v", s.Recipe, err)
		return s
	}
	if _, err := render(rec.Prompt, s.Inputs, rec.Inputs); err != nil {
		s.Diagnostic = err.Error()
		return s
	}
	if s.RepoID != "" {
		if _, ok := f.ws.Repo(s.RepoID); !ok {
			s.Diagnostic = fmt.Sprintf("repo %q is not registered", s.RepoID)
			return s
		}
	} else if err := ValidateProjectRoot(s.Project); err != nil {
		s.Diagnostic = err.Error()
		return s
	}
	if s.Enabled {
		s.NextRun = c.NextIn(now, loc)
	}
	return s
}

// runSchedule runs one schedule's recipe now. A run that is still active
// is skipped and recorded as such.
func (f *Fleet) runSchedule(ctx context.Context, id string, now time.Time) (string, error) {
	s, ok := f.ws.Schedule(id)
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrUnknownSchedule, id)
	}
	if f.factoryOwnsBranch(s.RepoID, s.Ref) {
		return "", fmt.Errorf("%w: schedule targets factory branch %s", ErrFactoryConflict, s.Ref)
	}
	// Admission comes before the dispatch is claimed and before capacity is
	// taken: a drain refuses the run, records nothing about it, and leaves the
	// schedule exactly as it was, so the fire is still the scheduler's to make.
	admission, err := f.admitIntake(intakeKey{Surface: intakeSurfaceSchedule, ID: s.ID})
	if err != nil {
		return "", err
	}
	defer admission.released()
	f.sched.mu.Lock()
	if f.sched.inflight == nil {
		f.sched.inflight = map[string]string{}
	}
	if _, running := f.sched.inflight[id]; running {
		f.sched.mu.Unlock()
		f.updateSchedule(id, func(s *Schedule) { s.LastResult = skippedResultPrefix + "previous run active" })
		return "", errScheduleActive
	}
	f.sched.inflight[id] = "starting"
	f.sched.mu.Unlock()
	release := func() {
		f.sched.mu.Lock()
		delete(f.sched.inflight, id)
		f.sched.mu.Unlock()
	}

	agentID, err := f.RunRecipe(ctx, s.Recipe, RecipeRunRequest{
		Project: s.Project, RepoID: s.RepoID, Ref: s.Ref, Inputs: s.Inputs, Origin: OriginSchedule,
		OnDone: func(res RecipeResult) {
			release()
			f.updateSchedule(id, func(s *Schedule) {
				if res.Err != "" {
					s.LastResult = "error: " + res.Err
				} else {
					s.LastResult = "ok"
				}
			})
		},
	})
	if err != nil {
		release()
		f.updateSchedule(id, func(s *Schedule) { s.LastRun, s.LastResult = now, "failed to start: "+err.Error() })
		return "", err
	}
	f.updateSchedule(id, func(s *Schedule) {
		s.LastRun, s.LastRunAgent = now, agentID
		// OnDone releases the slot before it records its result, so a slot
		// still held means the result has not been written yet. A very
		// short run that already finished keeps its own result.
		//
		// An overlapping tick can record its skip before this write runs
		// (the skip needs only the in-flight entry, which is already set),
		// so the skip is kept rather than replaced by "running": the run is
		// active either way, and the skip is the fact that was observed.
		f.sched.mu.Lock()
		defer f.sched.mu.Unlock()
		if _, running := f.sched.inflight[id]; running {
			f.sched.inflight[id] = agentID
			if !strings.HasPrefix(s.LastResult, skippedResultPrefix) {
				s.LastResult = "running"
			}
		}
	})
	return agentID, nil
}

func (s *Server) scheduleList(w http.ResponseWriter, r *http.Request) {
	now := s.fleet.now()
	list := s.fleet.ws.Schedules()
	for i := range list {
		list[i] = s.fleet.decorateSchedule(list[i], now)
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) scheduleSave(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body Schedule
		if !decodeJSON(w, r, &body) {
			return
		}
		body.OwnerID = DefaultOwnerID
		// NextRun and Diagnostic are computed on read: a client that
		// echoes them back is not writing them into the record.
		body.NextRun, body.Diagnostic = time.Time{}, ""
		if create {
			body.ID = newAgentID()
			if err := s.fleet.validateSchedule(body); err != nil {
				writeErr(w, err)
				return
			}
			if err := s.fleet.ws.PutSchedule(body); err != nil {
				writeErr(w, err)
				return
			}
		} else {
			id := r.PathValue("id")
			body.ID = id
			if _, ok := s.fleet.ws.Schedule(id); !ok {
				writeErr(w, fmt.Errorf("%w: %s", ErrUnknownSchedule, id))
				return
			}
			if err := s.fleet.validateSchedule(body); err != nil {
				writeErr(w, err)
				return
			}
			// Atomic with the scheduler's history writes: run history
			// belongs to the server, so it is kept from the stored copy.
			saved, err := s.fleet.ws.UpdateSchedule(id, func(cur *Schedule) {
				body.LastRun, body.LastRunAgent, body.LastResult = cur.LastRun, cur.LastRunAgent, cur.LastResult
				body.NextRun, body.Diagnostic = time.Time{}, ""
				*cur = body
			})
			if err != nil {
				writeErr(w, err)
				return
			}
			body = saved
		}
		s.fleet.auditf(AuditEvent{Event: AuditScheduleSaved, OwnerID: DefaultOwnerID, Detail: body.ID + " " + body.Recipe})
		s.fleet.emitSchedulesDelta(body.ID)
		status := http.StatusOK
		if create {
			status = http.StatusCreated
		}
		writeJSON(w, status, s.fleet.decorateSchedule(body, s.fleet.now()))
	}
}

func (s *Server) scheduleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.fleet.ws.RemoveSchedule(id); err != nil {
		writeErr(w, fmt.Errorf("%w: %s", err, id))
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditScheduleDeleted, OwnerID: DefaultOwnerID, Detail: id})
	s.fleet.emitSchedulesDelta(id)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (s *Server) scheduleRunNow(w http.ResponseWriter, r *http.Request) {
	agentID, err := s.fleet.runSchedule(r.Context(), r.PathValue("id"), s.fleet.now())
	if errors.Is(err, errScheduleActive) {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]string{"agentId": agentID})
}

func (s *Server) scheduleRoutes() {
	s.mux.HandleFunc("GET /api/schedules", s.scheduleList)
	s.mux.HandleFunc("POST /api/schedules", s.scheduleSave(true))
	s.mux.HandleFunc("PUT /api/schedules/{id}", s.scheduleSave(false))
	s.mux.HandleFunc("DELETE /api/schedules/{id}", s.scheduleDelete)
	s.mux.HandleFunc("POST /api/schedules/{id}/run", s.scheduleRunNow)
}
