package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os/exec"
	"path"
	"strings"
	"sync"
	"time"
)

// The background check of review notes (docs/backlog-care/feature-spec.md B6
// to B11, docs/background-lanes/feature-spec.md D6 to D13). It is off until a
// person turns it on in the host's settings, runs one call at a time on a
// provider marked unlimited only while a lane is free, and gives way at once
// when a build needs the lane.

const (
	backlogCheckIntervalDefault = time.Minute
	backlogCheckPollDefault     = 5 * time.Second
	backlogCheckCallTimeout     = 5 * time.Minute
	backlogCheckFailureWait     = 10 * time.Minute
	backlogCheckFailureDay      = 24 * time.Hour
	backlogCheckFailureLimit    = 5
	backlogCheckDailyDefault    = 200
)

// backlogCheckCall is one question sent to the configured model.
type backlogCheckCall struct {
	Provider  string
	Model     string
	Thinking  string
	System    string
	Prompt    string
	MaxTokens int
}

// backlogCheckRunState is the check's memory: its calls in the last 24 hours,
// failure backoff, the sentence a person sees when it is waiting, and which
// project's turn is next.
type backlogCheckRunState struct {
	mu          sync.Mutex
	calls       []time.Time
	failures    int
	retryAt     time.Time
	waiting     string
	nextProject int
}

// RunBacklogCheck looks for work every minute until ctx ends.
func (f *Fleet) RunBacklogCheck(ctx context.Context) {
	if f == nil {
		return
	}
	interval := f.backlogCheckTick
	if interval <= 0 {
		interval = backlogCheckIntervalDefault
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-f.done:
			return
		case <-ticker.C:
			f.runBacklogCheckOnce(ctx)
		}
	}
}

// backlogCheckHostSettings reads the host settings the check is configured in.
func (f *Fleet) backlogCheckHostSettings() (FactoryHostSettings, bool) {
	if f == nil || f.factory == nil || f.factory.store == nil {
		return FactoryHostSettings{}, false
	}
	settings, _, err := f.factory.store.HostSettings()
	if err != nil {
		return FactoryHostSettings{}, false
	}
	return settings, true
}

// backlogCheckPruneCalls drops call times older than a day and answers how many
// remain. state.mu is held.
func backlogCheckPruneCalls(state *backlogCheckRunState, now time.Time) int {
	cutoff := now.Add(-24 * time.Hour)
	kept := state.calls[:0]
	for _, at := range state.calls {
		if at.After(cutoff) {
			kept = append(kept, at)
		}
	}
	state.calls = kept
	return len(kept)
}

// backlogCheckWaiting answers the one plain sentence a person sees when the
// check cannot run now, or "" when every lane condition holds.
func (f *Fleet) backlogCheckWaiting(settings FactoryHostSettings, bc *FactoryBacklogCheck, now time.Time) string {
	if bc == nil {
		return "The check is off."
	}
	provider, _, ok := parseBridgeModelRef(strings.TrimSpace(bc.Model))
	if !ok {
		return "The check's model is not configured."
	}
	daily := bc.Daily
	if daily == 0 {
		daily = backlogCheckDailyDefault
	}
	state := &f.backlogCheckState
	state.mu.Lock()
	calls := backlogCheckPruneCalls(state, now)
	retryAt := state.retryAt
	state.mu.Unlock()
	if calls >= daily {
		return "The daily check limit is reached."
	}
	if now.Before(retryAt) {
		return "Waiting to try again."
	}
	if waiting := f.providerLaneWaiting(settings, provider, 0, false, now); waiting != "" {
		return waiting
	}
	return ""
}

// providerLaneWaiting answers why a background turn cannot use provider now, ""
// when it can: paused, cooling down, no lane free, or an item waits for it.
// taken is how many lanes other background work holds. fullSpeed counts only the
// lanes the provider runs at full speed.
func (f *Fleet) providerLaneWaiting(settings FactoryHostSettings, provider string, taken int, fullSpeed bool, now time.Time) string {
	if c := f.factory; c != nil && c.factoryPause() != nil {
		return "The factory is paused."
	}
	if f.drainOwners().busy() {
		return "The daemon is draining."
	}
	if f.backlogCheckProviderPaused(provider, now) {
		return fmt.Sprintf("Waiting for %s to be available again", provider)
	}
	if c := f.factory; c != nil {
		budget := settings.ProviderBudgets[provider]
		if budget.Turns > 0 {
			limit := budget.Turns
			if fullSpeed {
				if budget.FullSpeedTurns > 0 {
					limit = budget.FullSpeedTurns
				} else {
					limit = budget.Turns
				}
			}
			reserved := factoryPoolReservedForProfile(factoryPoolReservedTurns(c.Items()), provider)
			if reserved+taken >= limit {
				return fmt.Sprintf("Waiting for a free lane on %s", provider)
			}
		}
		if f.backlogCheckItemWaitsForProvider(provider) {
			return fmt.Sprintf("Waiting for a free lane on %s", provider)
		}
	}
	return ""
}

// backlogCheckProviderPaused reports whether a provider profile is paused or
// its route is cooling down.
func (f *Fleet) backlogCheckProviderPaused(provider string, now time.Time) bool {
	c := f.factory
	if c == nil {
		return false
	}
	if _, held := c.providerRouteUnavailable(provider); held {
		return true
	}
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	if p := c.obs.providers[provider]; p != nil && now.Before(p.until) {
		return true
	}
	return false
}

// backlogCheckItemWaitsForProvider reports whether any item is waiting for a
// provider pool that names provider.
func (f *Fleet) backlogCheckItemWaitsForProvider(provider string) bool {
	c := f.factory
	if c == nil || c.store == nil {
		return false
	}
	c.obsMu.Lock()
	waits := make([]string, 0, len(c.obs.poolWants))
	for id := range c.obs.poolWants {
		waits = append(waits, id)
	}
	c.obsMu.Unlock()
	if len(waits) == 0 {
		return false
	}
	items := c.Items()
	byID := make(map[string]FactoryItem, len(items))
	for _, item := range items {
		byID[item.ID] = item
	}
	for _, id := range waits {
		item, ok := byID[id]
		if !ok {
			continue
		}
		// The provider is left to the item whichever of its turns waits, so
		// both of its pools count.
		for _, kind := range []string{"implement", "review"} {
			for _, route := range factoryApprovedPoolRoutes(item, kind) {
				if factoryPoolRouteProfile(route) == provider {
					return true
				}
			}
		}
	}
	return false
}

// runBacklogCheckOnce tries to run one batch, at most one per call.
func (f *Fleet) runBacklogCheckOnce(ctx context.Context) bool {
	if f == nil || ctx.Err() != nil {
		return false
	}
	store := f.backlogStore()
	if store == nil || f.ws == nil {
		return false
	}
	settings, ok := f.backlogCheckHostSettings()
	if !ok {
		return false
	}
	bc := settings.BacklogCheck
	if bc == nil {
		f.setBacklogCheckWaiting("")
		return false
	}
	now := f.now()
	if waiting := f.backlogCheckWaiting(settings, bc, now); waiting != "" {
		f.setBacklogCheckWaiting(waiting)
		return false
	}
	roots := f.ws.Projects()
	if len(roots) == 0 {
		f.setBacklogCheckWaiting("No project to check.")
		return false
	}
	state := &f.backlogCheckState
	state.mu.Lock()
	start := state.nextProject
	state.mu.Unlock()
	for n := 0; n < len(roots); n++ {
		idx := (start + n) % len(roots)
		root := roots[idx]
		repoID := f.projectRepoID(root)
		if repoID == "" {
			continue
		}
		entries, err := store.List(root)
		if err != nil {
			continue
		}
		var openNotes []BacklogNote
		for _, entry := range entries {
			if entry.State == backlogOpen && backlogIsNote(entry) {
				openNotes = append(openNotes, backlogNoteOf(entry))
			}
		}
		if len(openNotes) == 0 {
			continue
		}
		api := &factoryAPI{fleet: f}
		config := FactoryConfig{RepoID: repoID, ProjectRoot: root}
		mirror, _, commit, err := api.factoryTargetCommit(ctx, config)
		if err != nil {
			continue
		}
		changed := func(file, oldCommit string) bool {
			return f.backlogCheckChanged(ctx, mirror, oldCommit, commit, file)
		}
		batch, due := backlogCheckNext(openNotes, changed, now)
		if !due {
			continue
		}
		state.mu.Lock()
		state.nextProject = (idx + 1) % len(roots)
		state.mu.Unlock()
		f.runBacklogCheckBatch(ctx, store, bc, root, mirror, commit, openNotes, batch, now)
		return true
	}
	f.setBacklogCheckWaiting("No review note is due.")
	return false
}

func (f *Fleet) setBacklogCheckWaiting(sentence string) {
	state := &f.backlogCheckState
	state.mu.Lock()
	state.waiting = sentence
	state.mu.Unlock()
}

func (f *Fleet) backlogCheckWaitingSentence() string {
	state := &f.backlogCheckState
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.waiting
}

// backlogCheckRecordCall adds one call to the daily count.
func (f *Fleet) backlogCheckRecordCall(now time.Time) {
	state := &f.backlogCheckState
	state.mu.Lock()
	defer state.mu.Unlock()
	backlogCheckPruneCalls(state, now)
	state.calls = append(state.calls, now)
}

// backlogCheckFailed records one failed call: a ten minute wait, and a day
// after five failures in a row.
func (f *Fleet) backlogCheckFailed(now time.Time, root string) {
	state := &f.backlogCheckState
	state.mu.Lock()
	state.failures++
	failures := state.failures
	if failures >= backlogCheckFailureLimit {
		state.retryAt = now.Add(backlogCheckFailureDay)
	} else {
		state.retryAt = now.Add(backlogCheckFailureWait)
	}
	state.mu.Unlock()
	slog.Default().Warn("webbridge: backlog check call failed", "project", root, "failures", failures)
}

// backlogCheckSucceeded clears the failure backoff.
func (f *Fleet) backlogCheckSucceeded() {
	state := &f.backlogCheckState
	state.mu.Lock()
	state.failures = 0
	state.retryAt = time.Time{}
	state.mu.Unlock()
}

// backlogCheckChanged reports whether path differs between oldCommit and
// newCommit in mirror.
func (f *Fleet) backlogCheckChanged(ctx context.Context, mirror, oldCommit, newCommit, file string) bool {
	if oldCommit == "" || oldCommit == newCommit || f.git == nil {
		return false
	}
	if _, err := f.git.runCtx(ctx, mirror, Credential{}, "cat-file", "-e", oldCommit+"^{commit}"); err != nil {
		return true
	}
	_, err := f.git.runCtx(ctx, mirror, Credential{}, "diff", "--quiet", oldCommit, newCommit, "--", file)
	if err == nil {
		return false
	}
	var exit *exec.ExitError
	return !errors.As(err, &exit) || exit.ExitCode() != 0
}

// backlogCheckTree lists every file in commit's tree.
func (f *Fleet) backlogCheckTree(ctx context.Context, mirror, commit string) ([]string, error) {
	if f.git == nil {
		return nil, fmt.Errorf("git is unavailable")
	}
	out, err := f.git.runCtx(ctx, mirror, Credential{}, "ls-tree", "-r", "--name-only", commit)
	if err != nil {
		return nil, err
	}
	text := strings.TrimSpace(string(out))
	if text == "" {
		return nil, nil
	}
	return strings.Split(text, "\n"), nil
}

// backlogCheckReadFile answers one file's text at commit.
func (f *Fleet) backlogCheckReadFile(ctx context.Context, mirror, commit, file string) (string, error) {
	if f.git == nil {
		return "", fmt.Errorf("git is unavailable")
	}
	out, err := f.git.runCtx(ctx, mirror, Credential{}, "show", commit+":"+file)
	if err != nil {
		return "", err
	}
	return string(out), nil
}

// backlogCheckOlderDuplicate finds the older open note that note repeats, if
// any.
func backlogCheckOlderDuplicate(note BacklogNote, openNotes []BacklogNote) (BacklogNote, bool) {
	for _, other := range openNotes {
		if other.Entry.ID == note.Entry.ID || !backlogSameNote(note, other) {
			continue
		}
		if other.Entry.CreatedAt.Before(note.Entry.CreatedAt) ||
			(other.Entry.CreatedAt.Equal(note.Entry.CreatedAt) && other.Entry.ID < note.Entry.ID) {
			return other, true
		}
	}
	return BacklogNote{}, false
}

// backlogCheckAnswer asks the configured model one question, through the
// control agent's config/answer_once unless a test seam replaces it.
func (f *Fleet) backlogCheckAnswer(ctx context.Context, p backlogCheckCall) (string, error) {
	if f.backlogCheckAnswerCall != nil {
		return f.backlogCheckAnswerCall(ctx, p)
	}
	raw, err := f.controlCall(ctx, "config/answer_once", map[string]any{
		"provider":  p.Provider,
		"model":     p.Model,
		"thinking":  p.Thinking,
		"system":    p.System,
		"prompt":    p.Prompt,
		"maxTokens": p.MaxTokens,
	}, true)
	if err != nil {
		return "", err
	}
	var res struct {
		Text string `json:"text"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return "", fmt.Errorf("decode config/answer_once: %w", err)
	}
	return res.Text, nil
}

// backlogCheckCallLane runs one model call with a five-minute bound, checking
// the lane conditions every five seconds and cancelling as soon as one no
// longer holds. The host settings are read again on each poll, so a person
// turning the check off, lowering its daily limit or changing a provider's
// budget cancels a call already in flight. cancelled says the call was
// cancelled, so it records nothing and does not count against Daily.
func (f *Fleet) backlogCheckCallLane(ctx context.Context, call backlogCheckCall) (text string, err error, cancelled bool) {
	timeout := f.backlogCheckTimeout
	if timeout <= 0 {
		timeout = backlogCheckCallTimeout
	}
	poll := f.backlogCheckPoll
	if poll <= 0 {
		poll = backlogCheckPollDefault
	}
	callCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	type reply struct {
		text string
		err  error
	}
	done := make(chan reply, 1)
	go func() {
		text, err := f.backlogCheckAnswer(callCtx, call)
		done <- reply{text, err}
	}()
	ticker := time.NewTicker(poll)
	defer ticker.Stop()
	for {
		select {
		case r := <-done:
			if callCtx.Err() != nil && errors.Is(r.err, context.Canceled) {
				return "", nil, true
			}
			return r.text, r.err, false
		case <-ticker.C:
			settings, ok := f.backlogCheckHostSettings()
			if !ok {
				cancel()
				return "", nil, true
			}
			if waiting := f.backlogCheckWaiting(settings, settings.BacklogCheck, f.now()); waiting != "" {
				cancel()
				f.setBacklogCheckWaiting(waiting)
				return "", nil, true
			}
		case <-ctx.Done():
			cancel()
			return "", nil, true
		}
	}
}

// runBacklogCheckBatch answers one batch's notes: the ones needing no model
// first, then one call for the rest.
func (f *Fleet) runBacklogCheckBatch(ctx context.Context, store *BacklogStore, bc *FactoryBacklogCheck, root, mirror, commit string, openNotes []BacklogNote, batch backlogCheckBatch, now time.Time) {
	provider, _, _ := parseBridgeModelRef(strings.TrimSpace(bc.Model))
	record := func(note BacklogNote, check BacklogCheck) {
		// Read the switch and the judged history when the answer is written,
		// not when the batch started: the model call may run for minutes, and a
		// person may have switched the check or closing off, or refused
		// suggestions in the meantime. B9 and B10 ask closing to follow the
		// switch and trust as they are at that moment.
		settings, ok := f.backlogCheckHostSettings()
		if !ok || settings.BacklogCheck == nil {
			return
		}
		check.Commit = commit
		check.Model = bc.Model
		check.At = now
		closeNote := false
		if settings.BacklogCheck.Closes && note.Severity == "nit" &&
			check.Answer != backlogCheckAnswerStill && check.Answer != backlogCheckAnswerUnsure {
			if entries, err := store.List(root); err == nil {
				closeNote = backlogCheckTrusted(entries)
			}
		}
		if _, err := store.RecordCheck(note.Entry.ID, note.Entry.Version, check, closeNote); err != nil {
			slog.Default().Warn("webbridge: record backlog check answer", "project", root, "entry", note.Entry.ID, "err", err)
		}
	}

	tree, err := f.backlogCheckTree(ctx, mirror, commit)
	if err != nil {
		f.backlogCheckFailed(now, root)
		return
	}
	treeSet := make(map[string]bool, len(tree))
	byBase := map[string][]string{}
	for _, file := range tree {
		treeSet[file] = true
		base := path.Base(file)
		byBase[base] = append(byBase[base], file)
	}

	var modelNotes []BacklogNote
	for _, note := range batch.Notes {
		if strings.TrimSpace(note.Path) == "" {
			record(note, BacklogCheck{Answer: backlogCheckAnswerUnsure, Reason: "The note names no file."})
			continue
		}
		if treeSet[note.Path] {
			modelNotes = append(modelNotes, note)
			continue
		}
		matches := byBase[path.Base(note.Path)]
		if len(matches) == 1 {
			note.Path = matches[0]
			modelNotes = append(modelNotes, note)
			continue
		}
		record(note, BacklogCheck{Answer: backlogCheckAnswerOutdated, Reason: fmt.Sprintf("The file %s is gone.", note.Path)})
	}

	remaining := modelNotes[:0]
	for _, note := range modelNotes {
		if older, ok := backlogCheckOlderDuplicate(note, openNotes); ok {
			record(note, BacklogCheck{
				Answer: backlogCheckAnswerDuplicate,
				Of:     older.Entry.ID,
				Reason: fmt.Sprintf("It repeats the open note %q.", older.Entry.Title),
			})
			continue
		}
		remaining = append(remaining, note)
	}
	modelNotes = remaining
	if len(modelNotes) == 0 {
		f.setBacklogCheckWaiting("")
		return
	}
	// A basename match may have moved a note to another file. The call asks
	// about one file, so notes on a different file wait for the next batch.
	file := modelNotes[0].Path
	kept := modelNotes[:0]
	for _, note := range modelNotes {
		if note.Path == file {
			kept = append(kept, note)
		}
	}
	modelNotes = kept
	if len(modelNotes) == 0 {
		return
	}
	content, err := f.backlogCheckReadFile(ctx, mirror, commit, file)
	if err != nil {
		f.backlogCheckFailed(now, root)
		return
	}
	modelBatch := backlogCheckBatch{Path: file, Notes: modelNotes}
	system, prompt := backlogCheckPrompt(modelBatch, backlogCheckExcerpt(content, modelNotes))
	reply, err, cancelled := f.backlogCheckCallLane(ctx, backlogCheckCall{
		Provider: provider, Model: parseModelOnly(bc.Model), Thinking: bc.Thinking,
		System: system, Prompt: prompt, MaxTokens: 8192,
	})
	if cancelled {
		return
	}
	callNow := f.now()
	f.backlogCheckRecordCall(callNow)
	if err != nil {
		f.backlogCheckFailed(callNow, root)
		return
	}
	answers, err := backlogCheckAnswers(reply, content, modelBatch)
	if err != nil {
		f.backlogCheckFailed(callNow, root)
		return
	}
	f.backlogCheckSucceeded()
	f.setBacklogCheckWaiting("")
	for _, note := range modelNotes {
		check, ok := answers[note.Entry.ID]
		if !ok {
			check = BacklogCheck{Answer: backlogCheckAnswerUnsure, Reason: "The model gave no answer for this note."}
		}
		record(note, check)
	}
}

// parseModelOnly answers the model part of a canonical "<provider>/<model>"
// reference.
func parseModelOnly(ref string) string {
	_, model, _ := parseBridgeModelRef(strings.TrimSpace(ref))
	return model
}

// backlogCheckStatus answers GET /api/factory/backlog/check: whether the check
// is on and why it is not running, what it did in the last 24 hours, and its
// open suggestions by answer.
func (s *Server) backlogCheckStatus(w http.ResponseWriter, r *http.Request, store *BacklogStore) {
	if store == nil {
		backlogWriteError(w, ErrFactoryUnavailable, nil)
		return
	}
	root := strings.TrimSpace(r.URL.Query().Get("project"))
	if root == "" {
		backlogWriteError(w, fmt.Errorf("%w: project required", errBacklogInput), nil)
		return
	}
	if err := s.backlogScope(root); err != nil {
		backlogWriteError(w, err, nil)
		return
	}
	status := BacklogCheckStatus{Suggested: map[string]int{}}
	settings, ok := s.fleet.backlogCheckHostSettings()
	if ok && settings.BacklogCheck != nil {
		bc := settings.BacklogCheck
		now := s.fleet.now()
		status.On = true
		status.Waiting = s.fleet.backlogCheckWaiting(settings, bc, now)
		entries, err := store.List(root)
		if err != nil {
			backlogWriteError(w, err, nil)
			return
		}
		// Closes reports whether closing is in effect, not just whether the
		// switch is on: a check that has not earned trust yet (or has lost it)
		// is still only suggesting, and B10 asks it to say so.
		status.Closes = bc.Closes && backlogCheckTrusted(entries)
		cutoff := now.Add(-24 * time.Hour)
		for _, entry := range entries {
			if !backlogIsNote(entry) || entry.Check == nil {
				if backlogIsNote(entry) && entry.State == backlogOpen {
					status.Unchecked++
				}
				continue
			}
			check := entry.Check
			if !check.At.Before(cutoff) {
				status.Checked++
				if entry.State == backlogDropped && backlogCheckCloseNote(*check) != "" {
					status.Closed++
				}
			}
			if entry.State == backlogOpen && check.Judged == "" &&
				check.Answer != backlogCheckAnswerStill && check.Answer != backlogCheckAnswerUnsure {
				status.Suggested[check.Answer]++
			}
		}
	} else {
		entries, err := store.List(root)
		if err != nil {
			backlogWriteError(w, err, nil)
			return
		}
		for _, entry := range entries {
			if backlogIsNote(entry) && entry.State == backlogOpen && entry.Check == nil {
				status.Unchecked++
			}
		}
	}
	writeJSON(w, http.StatusOK, status)
}
