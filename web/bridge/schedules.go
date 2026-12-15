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
	RepoID       string            `json:"repoId,omitempty"`
	Ref          string            `json:"ref,omitempty"`
	Inputs       map[string]string `json:"inputs,omitempty"`
	Cron         string            `json:"cron"`
	Enabled      bool              `json:"enabled"`
	LastRun      time.Time         `json:"lastRun,omitzero"`
	LastRunAgent string            `json:"lastRunAgent,omitempty"`
	LastResult   string            `json:"lastResult,omitempty"`
	OwnerID      string            `json:"ownerId"`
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

// schedulerState tracks runs in flight, by schedule id.
type schedulerState struct {
	mu       sync.Mutex
	inflight map[string]string // schedule id -> agent id
	lastTick time.Time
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

// StartScheduler runs due schedules until the fleet closes. It ticks every
// minute; clock is the time source (nil means time.Now). Missed ticks, for
// instance while the bridge was down, are not made up.
func (f *Fleet) StartScheduler(clock func() time.Time) {
	if clock == nil {
		clock = time.Now
	}
	f.sched.mu.Lock()
	f.sched.lastTick = clock().UTC().Truncate(time.Minute)
	f.sched.mu.Unlock()
	go func() {
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-f.done:
				return
			case <-t.C:
				f.schedulerTick(clock().UTC())
			}
		}
	}()
}

// schedulerTick runs every enabled schedule whose next fire time falls in
// (lastTick, now].
func (f *Fleet) schedulerTick(now time.Time) {
	// A drain holds admission, so the tick does nothing at all: the window does
	// not move past a fire that could not be admitted. That is what retains the
	// due occurrence under the schedule's own delivery semantics — the next tick
	// after the drain settles sees the same fire and runs it once, rather than
	// this one claiming it or a catch-up replaying it.
	if f.intakeGateClosed() {
		return
	}
	f.sched.mu.Lock()
	last := f.sched.lastTick
	f.sched.lastTick = now.Truncate(time.Minute)
	f.sched.mu.Unlock()
	if last.IsZero() {
		return
	}
	for _, s := range f.ws.Schedules() {
		if !s.Enabled {
			continue
		}
		c, err := ParseCron(s.Cron)
		if err != nil {
			continue
		}
		if next := c.Next(last); next.IsZero() || next.After(now) {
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
			if _, err := f.runSchedule(context.Background(), id, now); err != nil {
				slog.Default().Warn("webbridge: scheduled run failed", "schedule", id, "err", err)
			}
		}()
	}
}

func (f *Fleet) updateSchedule(id string, mutate func(*Schedule)) {
	// A schedule deleted while it ran is simply gone.
	if _, err := f.ws.UpdateSchedule(id, mutate); err != nil && !errors.Is(err, ErrUnknownSchedule) {
		slog.Default().Warn("webbridge: record schedule result failed", "schedule", id, "err", err)
	}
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
	writeJSON(w, http.StatusOK, s.fleet.ws.Schedules())
}

func (s *Server) scheduleSave(create bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body Schedule
		if !decodeJSON(w, r, &body) {
			return
		}
		body.OwnerID = DefaultOwnerID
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
				*cur = body
			})
			if err != nil {
				writeErr(w, err)
				return
			}
			body = saved
		}
		s.fleet.auditf(AuditEvent{Event: AuditScheduleSaved, OwnerID: DefaultOwnerID, Detail: body.ID + " " + body.Recipe})
		status := http.StatusOK
		if create {
			status = http.StatusCreated
		}
		writeJSON(w, status, body)
	}
}

func (s *Server) scheduleDelete(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.fleet.ws.RemoveSchedule(id); err != nil {
		writeErr(w, fmt.Errorf("%w: %s", err, id))
		return
	}
	s.fleet.auditf(AuditEvent{Event: AuditScheduleDeleted, OwnerID: DefaultOwnerID, Detail: id})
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
