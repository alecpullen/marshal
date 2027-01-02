package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"marshal/internal/app/session"
	"marshal/internal/db"
	"marshal/internal/hooks"
	"marshal/internal/llm/schema"
	"marshal/internal/redact"
)

// ErrCompletionBusy reports that another retry already claimed the blocked
// turn.
var ErrCompletionBusy = errors.New("completion retry busy")

// ErrCompletionStale reports that a blocked turn can no longer be retried:
// its branch, leaf, phase or workspace moved, or the old draft is obsolete.
var ErrCompletionStale = errors.New("completion retry stale")

// hookCheckpoint is the versioned, harness-private state preserved while a
// completion is blocked. It is never part of the public transcript and never
// stored in activity.
type hookCheckpoint struct {
	Version   int         `json:"version"`
	Phase     string      `json:"phase"`
	Draft     string      `json:"draft,omitempty"`
	Workspace string      `json:"workspace,omitempty"`
	Leaf      string      `json:"leaf,omitempty"`
	State     hooks.State `json:"state"`
	Ledger    Evidence    `json:"ledger"`
	Keys      []string    `json:"keys,omitempty"`
	Uncertain bool        `json:"uncertain,omitempty"`
	// LedgerSeq and the last-change/last-attempt counters preserve the
	// ledger's ordering invariant across a reconnect so later observations
	// compute freshness against the original sequence.
	LedgerSeq       int `json:"ledgerSeq,omitempty"`
	LastChangeSeq   int `json:"lastChangeSeq,omitempty"`
	LastChangeStep  int `json:"lastChangeStep,omitempty"`
	LastAttemptSeq  int `json:"lastAttemptSeq,omitempty"`
	LastAttemptStep int `json:"lastAttemptStep,omitempty"`
	// Activity keeps the turn's ordered local hook activity across reconnect:
	// the retry starts from the original records instead of an empty slice.
	Activity     []hooks.Activity  `json:"activity,omitempty"`
	Findings     []hooks.Finding   `json:"findings,omitempty"`
	Failed       []hooks.Key       `json:"failed,omitempty"`
	Fingerprints map[string]string `json:"fingerprints,omitempty"`
}

// ledgerCounters carries the ledger's sequencing state alongside an Evidence
// view so a private checkpoint can restore it exactly.
type ledgerCounters struct {
	Seq             int
	LastChangeSeq   int
	LastChangeStep  int
	LastAttemptSeq  int
	LastAttemptStep int
}

// Public v1 records. Field names are lower camel case by contract.
type hookPublicEvidence struct {
	Summary      string            `json:"summary"`
	Freshness    string            `json:"freshness"`
	Checks       []hookPublicCheck `json:"checks"`
	ChangesSince []string          `json:"changesSince"`
	ChangesKnown bool              `json:"changesKnown"`
}

type hookPublicCheck struct {
	DisplayCommand string   `json:"displayCommand"`
	Identity       string   `json:"identity"`
	Directory      string   `json:"directory,omitempty"`
	Step           int      `json:"step"`
	Tool           string   `json:"tool,omitempty"`
	Outcome        string   `json:"outcome"`
	DurationMS     *int64   `json:"durationMs,omitempty"`
	ExitCode       *int     `json:"exitCode,omitempty"`
	Superseded     bool     `json:"superseded"`
	Paths          []string `json:"paths,omitempty"`
	PathsKnown     bool     `json:"pathsKnown"`
}

type hookPublicActivity struct {
	TurnID       string `json:"turnId"`
	ID           string `json:"id"`
	Source       string `json:"source"`
	Event        string `json:"event"`
	Time         string `json:"time"`
	Category     string `json:"category"`
	Reason       string `json:"reason"`
	Intervention bool   `json:"intervention"`
	Step         int    `json:"step"`
	DurationMS   int64  `json:"durationMs"`
	Used         int    `json:"used"`
	Limit        int    `json:"limit"`
}

type hookPublicKeyRef struct {
	Source string `json:"source"`
	ID     string `json:"id"`
}

type hookPublicBlocked struct {
	TurnID           string             `json:"turnId"`
	Failed           []hookPublicKeyRef `json:"failed"`
	Cause            string             `json:"cause"`
	Draft            string             `json:"draft"`
	Freshness        string             `json:"freshness"`
	PreservedChanges []string           `json:"preservedChanges"`
	ChangesKnown     bool               `json:"changesKnown"`
	CanRetry         bool               `json:"canRetry"`
}

type hookPublicRecord struct {
	Version  int                  `json:"version"`
	Phase    string               `json:"phase"`
	Evidence hookPublicEvidence   `json:"evidence"`
	Activity []hookPublicActivity `json:"activity"`
	Blocked  *hookPublicBlocked   `json:"blocked,omitempty"`
}

// evidenceDetailedSnapshot returns an isolated evidence view together with the
// private check-identity keys that correspond to its check rows.
func (r *Runner) evidenceDetailedSnapshot() (Evidence, []string, bool, ledgerCounters) {
	r.evidenceMu.Lock()
	e := r.evidence
	r.evidenceMu.Unlock()
	if e == nil {
		return Evidence{Status: statusNotApplicable}, nil, false, ledgerCounters{}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	out := Evidence{Status: e.view.Status}
	if out.Status == "" {
		out.Status = statusNotApplicable
	}
	if e.view.AfterLastEdit != nil {
		b := *e.view.AfterLastEdit
		out.AfterLastEdit = &b
	}
	if len(e.view.Changes) > 0 {
		out.Changes = make([]Change, len(e.view.Changes))
		for i, c := range e.view.Changes {
			out.Changes[i] = Change{Step: c.Step, Hook: c.Hook, Paths: append([]string(nil), c.Paths...)}
		}
	}
	if len(e.view.Checks) > 0 {
		out.Checks = make([]Check, len(e.view.Checks))
		for i, c := range e.view.Checks {
			out.Checks[i] = Check{
				Step:        c.Step,
				Tool:        c.Tool,
				Command:     c.Command,
				Dir:         c.Dir,
				Outcome:     c.Outcome,
				Duration:    copyDuration(c.Duration),
				Exit:        copyInt(c.Exit),
				Outstanding: c.Outstanding,
				Superseded:  c.Superseded,
			}
		}
	}
	keys := append([]string(nil), e.keys...)
	counters := ledgerCounters{
		Seq:             e.seq,
		LastChangeSeq:   e.lastChangeSeq,
		LastChangeStep:  e.lastChangeStep,
		LastAttemptSeq:  e.lastAttemptSeq,
		LastAttemptStep: e.lastAttemptStep,
	}
	return out, keys, e.uncertain, counters
}

// restoreEvidence rebuilds the per-turn evidence ledger from a private
// checkpoint so a retry starts from the preserved record.
func (r *Runner) restoreEvidence(ev Evidence, keys []string, uncertain bool, counters ledgerCounters) {
	copied := Evidence{Status: ev.Status}
	if copied.Status == "" {
		copied.Status = statusNotApplicable
	}
	if ev.AfterLastEdit != nil {
		b := *ev.AfterLastEdit
		copied.AfterLastEdit = &b
	}
	if len(ev.Changes) > 0 {
		copied.Changes = make([]Change, len(ev.Changes))
		for i, c := range ev.Changes {
			copied.Changes[i] = Change{Step: c.Step, Hook: c.Hook, Paths: append([]string(nil), c.Paths...)}
		}
	}
	if len(ev.Checks) > 0 {
		copied.Checks = make([]Check, len(ev.Checks))
		for i, c := range ev.Checks {
			copied.Checks[i] = Check{
				Step:        c.Step,
				Tool:        c.Tool,
				Command:     c.Command,
				Dir:         c.Dir,
				Outcome:     c.Outcome,
				Duration:    copyDuration(c.Duration),
				Exit:        copyInt(c.Exit),
				Outstanding: c.Outstanding,
				Superseded:  c.Superseded,
			}
		}
	}
	e := &turnEvidence{
		view:            copied,
		keys:            append([]string(nil), keys...),
		uncertain:       uncertain,
		seq:             counters.Seq,
		lastChangeSeq:   counters.LastChangeSeq,
		lastChangeStep:  counters.LastChangeStep,
		lastAttemptSeq:  counters.LastAttemptSeq,
		lastAttemptStep: counters.LastAttemptStep,
	}
	r.evidenceMu.Lock()
	r.evidence = e
	r.evidenceMu.Unlock()
}

func freshnessValue(after *bool) string {
	switch {
	case after == nil:
		return "unknown"
	case *after:
		return "fresh"
	default:
		return "stale"
	}
}

func buildPublicEvidence(ev Evidence, keys []string, uncertain bool) hookPublicEvidence {
	out := hookPublicEvidence{
		Summary:      ev.Status,
		Freshness:    freshnessValue(ev.AfterLastEdit),
		ChangesKnown: !uncertain,
		Checks:       []hookPublicCheck{},
		ChangesSince: []string{},
	}
	if out.Summary == "" {
		out.Summary = statusNotApplicable
	}
	lastCheckStep := 0
	hasCheck := false
	for i, c := range ev.Checks {
		identity := ""
		if i < len(keys) && keys[i] != "" {
			// Opaque display identity, unrelated to the private digest.
			identity = "check-" + strconv.Itoa(i+1)
		}
		var paths []string
		for _, ch := range ev.Changes {
			if ch.Step == c.Step {
				paths = append(paths, ch.Paths...)
			}
		}
		out.Checks = append(out.Checks, hookPublicCheck{
			DisplayCommand: redact.Secrets(c.Command),
			Identity:       identity,
			Directory:      redact.Secrets(c.Dir),
			Step:           c.Step,
			Tool:           c.Tool,
			Outcome:        c.Outcome,
			DurationMS:     durationMillis(c.Duration),
			ExitCode:       copyInt(c.Exit),
			Superseded:     c.Superseded,
			Paths:          append([]string(nil), paths...),
			PathsKnown:     !uncertain,
		})
		if c.Outcome == outcomePassed || c.Outcome == outcomeFailed {
			if !hasCheck || c.Step > lastCheckStep {
				lastCheckStep = c.Step
			}
			hasCheck = true
		}
	}
	seen := map[string]bool{}
	for _, ch := range ev.Changes {
		if hasCheck && ch.Step <= lastCheckStep {
			continue
		}
		for _, p := range ch.Paths {
			p = redact.Secrets(p)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			out.ChangesSince = append(out.ChangesSince, p)
		}
	}
	sort.Strings(out.ChangesSince)
	return out
}

func buildPublicActivity(activity []hooks.Activity, turnID string) []hookPublicActivity {
	out := make([]hookPublicActivity, 0, len(activity))
	for _, a := range activity {
		out = append(out, hookPublicActivity{
			TurnID:       turnID,
			ID:           a.Key.ID,
			Source:       a.Key.Source,
			Event:        a.Event,
			Time:         a.Time.UTC().Format(time.RFC3339Nano),
			Category:     a.Category,
			Reason:       redact.Secrets(a.Reason),
			Intervention: a.Intervention,
			Step:         a.Step,
			DurationMS:   a.Duration.Milliseconds(),
			Used:         a.Used,
			Limit:        a.Limit,
		})
	}
	return out
}

func changePaths(ev Evidence) []string {
	seen := map[string]bool{}
	var paths []string
	for _, c := range ev.Changes {
		for _, p := range c.Paths {
			p = redact.Secrets(p)
			if p == "" || seen[p] {
				continue
			}
			seen[p] = true
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	return paths
}

func blockedCause(report hooks.Report) string {
	for _, f := range report.Findings {
		if f.Failure != "" && f.Required {
			return redact.Secrets(f.Failure)
		}
	}
	for _, f := range report.Findings {
		if f.Failure != "" {
			return redact.Secrets(f.Failure)
		}
		if f.Output.Decision == hooks.DecisionBlock || f.Output.Decision == hooks.DecisionHalt {
			if f.Output.Reason != "" {
				return redact.Secrets(f.Output.Reason)
			}
			return "completion blocked by hook " + f.Key.Source + ":" + f.Key.ID
		}
	}
	if report.Feedback != "" {
		return redact.Secrets(report.Feedback)
	}
	return "completion blocked"
}

func buildPublicBlocked(turnID string, p *proposal, ev Evidence, uncertain bool) *hookPublicBlocked {
	if p == nil {
		return nil
	}
	failed := make([]hookPublicKeyRef, 0, len(p.Report.Failed))
	for _, k := range p.Report.Failed {
		failed = append(failed, hookPublicKeyRef{Source: k.Source, ID: k.ID})
	}
	paths := changePaths(ev)
	return &hookPublicBlocked{
		TurnID:           turnID,
		Failed:           failed,
		Cause:            blockedCause(p.Report),
		Draft:            p.Answer,
		Freshness:        freshnessValue(ev.AfterLastEdit),
		PreservedChanges: paths,
		ChangesKnown:     !uncertain,
		CanRetry:         true,
	}
}

// hookFingerprints resolves the current engine's per-entry configuration
// fingerprints, including whether each entry is active. A disabled entry is
// retained with an inactive marker so retry can distinguish disabling from an
// absent definition.
func (r *Runner) hookFingerprints(ctx context.Context) map[string]string {
	out := map[string]string{}
	if r.HooksDisabled {
		return out
	}
	eng, err := r.resolveHookEngine(ctx)
	if err != nil || eng == nil {
		return out
	}
	for _, e := range eng.Catalog.Entries {
		state := "inactive"
		if e.Active {
			state = "active"
		}
		out[e.Key.Source+":"+e.Key.ID] = e.Fingerprint + "|" + state
	}
	return out
}

// workspaceRevision returns a workspace-scoped content revision identifier
// through the session snapshotter, or false when the comparison is unsafe
// (no snapshotter, failed or empty snapshot).
func (r *Runner) workspaceRevision(ctx context.Context) (string, bool) {
	if r.Snapshotter == nil {
		return "", false
	}
	if err := ctx.Err(); err != nil {
		return "", false
	}
	hash, err := r.Snapshotter.Track(ctx)
	if err != nil || strings.TrimSpace(hash) == "" {
		return "", false
	}
	return hash, true
}

// setHookTurnAnchor captures the stable turn identity from the most recent
// user prompt. Called at the start of a turn after the prompt is appended.
func (r *Runner) setHookTurnAnchor() {
	if r.State == nil {
		return
	}
	turnID, msgID, ok := r.State.LatestHookTurnAnchor()
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	if !ok {
		r.hookTurnID, r.hookTurnUserMsgID, r.hookTurnRevision = "", 0, 0
		return
	}
	r.hookTurnID, r.hookTurnUserMsgID, r.hookTurnRevision = turnID, msgID, 0
}

func (r *Runner) hookRevision() int64 {
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	return r.hookTurnRevision
}

func (r *Runner) setHookRevision(rev int64) {
	r.hookMu.Lock()
	r.hookTurnRevision = rev
	r.hookMu.Unlock()
}

func (r *Runner) currentHookTurn() (string, int64) {
	r.hookMu.Lock()
	defer r.hookMu.Unlock()
	return r.hookTurnID, r.hookTurnUserMsgID
}

// checkpoint persists the current turn's public evidence/activity and, while
// not settled, the private recovery payload. A nil proposal persists a
// settled answer with no draft and clears private state.
func (r *Runner) checkpoint(ctx context.Context, p *proposal, phase string) error {
	if r.State == nil {
		return nil
	}
	r.hookStoreMu.Lock()
	defer r.hookStoreMu.Unlock()

	turnID, userMsgID := r.currentHookTurn()
	if turnID == "" {
		if id, msgID, ok := r.State.LatestHookTurnAnchor(); ok {
			turnID, userMsgID = id, msgID
			r.hookMu.Lock()
			r.hookTurnID, r.hookTurnUserMsgID = id, msgID
			r.hookMu.Unlock()
		}
	}
	if turnID == "" || userMsgID <= 0 {
		return nil
	}

	ev, keys, uncertain, counters := r.evidenceDetailedSnapshot()
	leaf := strconv.FormatInt(r.State.BranchTipID(), 10)
	state := r.hookStateSnapshot()
	activity := r.hookActivitySnapshot()

	evPub := buildPublicEvidence(ev, keys, uncertain)
	actPub := buildPublicActivity(activity, turnID)
	var blocked *hookPublicBlocked
	if phase == "blocked" {
		blocked = buildPublicBlocked(turnID, p, ev, uncertain)
	}
	pub := hookPublicRecord{
		Version:  1,
		Phase:    phase,
		Evidence: evPub,
		Activity: actPub,
		Blocked:  blocked,
	}
	pubJSON, err := json.Marshal(pub)
	if err != nil {
		return err
	}

	// Keep the private recovery payload only while the turn can still be
	// retried or reconciled: a settled or cancelled turn has no use for it.
	keepPrivate := phase == "blocked" || phase == "retrying" || phase == "settling"
	var recJSON json.RawMessage
	if keepPrivate {
		workspace, _ := r.workspaceRevision(ctx)
		cp := hookCheckpoint{
			Version:         1,
			Phase:           phase,
			Workspace:       workspace,
			Leaf:            leaf,
			State:           state,
			Ledger:          ev,
			Keys:            keys,
			Uncertain:       uncertain,
			LedgerSeq:       counters.Seq,
			LastChangeSeq:   counters.LastChangeSeq,
			LastChangeStep:  counters.LastChangeStep,
			LastAttemptSeq:  counters.LastAttemptSeq,
			LastAttemptStep: counters.LastAttemptStep,
			Activity:        activity,
		}
		if p != nil {
			cp.Draft = p.Answer
			cp.Findings = p.Report.Findings
			cp.Failed = p.Report.Failed
		}
		cp.Fingerprints = r.hookFingerprints(ctx)
		recJSON, err = json.Marshal(cp)
		if err != nil {
			return err
		}
	}

	view := session.HookTurnView{}
	if pubJSON != nil {
		var projected struct {
			Evidence json.RawMessage `json:"evidence"`
			Activity json.RawMessage `json:"activity"`
			Blocked  json.RawMessage `json:"blocked"`
		}
		if err := json.Unmarshal(pubJSON, &projected); err != nil {
			return err
		}
		view = session.HookTurnView{
			Evidence: projected.Evidence,
			Activity: projected.Activity,
			Blocked:  projected.Blocked,
		}
	}
	rev, err := r.State.StoreHookTurn(db.HookTurn{
		SessionID:     r.State.SessionID(),
		TurnID:        turnID,
		UserMessageID: userMsgID,
		Revision:      r.hookRevision(),
		Public:        pubJSON,
		Recovery:      recJSON,
	}, view)
	if err != nil {
		return err
	}
	r.setHookRevision(rev)
	return nil
}

// ---------------------------------------------------------------------------
// Task 3: RetryCompletion

func parseCheckpoint(raw json.RawMessage) (hookCheckpoint, error) {
	var cp hookCheckpoint
	if len(raw) == 0 {
		return cp, ErrCompletionStale
	}
	if err := json.Unmarshal(raw, &cp); err != nil {
		return cp, fmt.Errorf("%w: malformed checkpoint: %v", ErrCompletionStale, err)
	}
	if cp.Version != 1 {
		return cp, fmt.Errorf("%w: unsupported checkpoint version %d", ErrCompletionStale, cp.Version)
	}
	return cp, nil
}

// RetryCompletion retries one blocked draft under current authority. It never
// accepts on cancellation, stale input or an ongoing failure, and spends no
// inference unless a consolidated correction is eligible within the shared
// budget.
func (r *Runner) RetryCompletion(ctx context.Context, turnID string) error {
	if r.State == nil {
		return errors.New("completion retry: no session")
	}
	// Acquire the session's one run slot like any turn admission: a retry
	// never interleaves with a live turn on this session.
	releaseRun, claimed := r.State.ClaimRun()
	if !claimed {
		return ErrCompletionBusy
	}
	defer releaseRun()
	if !r.hookRecoverMu.TryLock() {
		return ErrCompletionBusy
	}
	defer r.hookRecoverMu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}

	restored, err := r.State.RestoreHookTurn(turnID)
	if err != nil {
		return err
	}
	cp, err := parseCheckpoint(restored.Recovery)
	if err != nil {
		return err
	}
	if cp.Phase == "settling" {
		return r.reconcileSettling(ctx, turnID, restored, cp)
	}
	if cp.Phase == "retrying" {
		// An interrupted retry must not auto-retry or auto-accept.
		return fmt.Errorf("%w: retry was interrupted", ErrCompletionStale)
	}
	if cp.Phase != "blocked" {
		return fmt.Errorf("%w: phase %q is not blocked", ErrCompletionStale, cp.Phase)
	}
	// Validate branch/leaf ownership.
	leafNow := strconv.FormatInt(r.State.BranchTipID(), 10)
	if cp.Leaf != "" && cp.Leaf != leafNow {
		return fmt.Errorf("%w: branch leaf moved", ErrCompletionStale)
	}
	// Validate the originating user message is still the active turn anchor.
	if _, msgID, ok := r.State.LatestHookTurnAnchor(); !ok || msgID != restored.UserMessageID {
		return fmt.Errorf("%w: turn anchor moved", ErrCompletionStale)
	}

	// Claim by CAS before running any command. Concurrent callers see busy.
	claim := cp
	claim.Phase = "retrying"
	claimJSON, err := json.Marshal(claim)
	if err != nil {
		return err
	}
	// Preserve the existing public evidence and activity while claiming, but
	// withdraw the retry affordance: an interrupted attempt stays visibly
	// unresolved rather than advertising a retry that can no longer claim.
	pubPhase := hookPublicRecord{Version: 1, Phase: "retrying"}
	_ = json.Unmarshal(restored.Public, &pubPhase)
	pubPhase.Version = 1
	pubPhase.Phase = "retrying"
	if pubPhase.Blocked != nil {
		pubPhase.Blocked.CanRetry = false
	}
	pubJSON, err := json.Marshal(pubPhase)
	if err != nil {
		return err
	}
	var existingView struct {
		Evidence json.RawMessage `json:"evidence"`
		Activity json.RawMessage `json:"activity"`
		Blocked  json.RawMessage `json:"blocked"`
	}
	_ = json.Unmarshal(pubJSON, &existingView)
	rev, err := r.State.StoreHookTurn(db.HookTurn{
		SessionID:     r.State.SessionID(),
		TurnID:        turnID,
		UserMessageID: restored.UserMessageID,
		Revision:      restored.Revision,
		Public:        pubJSON,
		Recovery:      claimJSON,
	}, session.HookTurnView{
		Evidence: existingView.Evidence,
		Activity: existingView.Activity,
		Blocked:  existingView.Blocked,
	})
	if err != nil {
		if errors.Is(err, db.ErrHookRevision) {
			return ErrCompletionBusy
		}
		return err
	}

	// Restore runner turn state from the checkpoint.
	r.hookMu.Lock()
	r.hookTurnID = turnID
	r.hookTurnUserMsgID = restored.UserMessageID
	r.hookTurnRevision = rev
	r.hookState = hooks.State{Used: cp.State.Used}
	if len(cp.State.Spent) > 0 {
		r.hookState.Spent = make(map[string]bool, len(cp.State.Spent))
		for k, v := range cp.State.Spent {
			r.hookState.Spent[k] = v
		}
	}
	if len(cp.Activity) > 0 {
		r.hookActivity = append([]hooks.Activity(nil), cp.Activity...)
	}
	r.hookMu.Unlock()
	r.restoreEvidence(cp.Ledger, cp.Keys, cp.Uncertain, ledgerCounters{
		Seq:             cp.LedgerSeq,
		LastChangeSeq:   cp.LastChangeSeq,
		LastChangeStep:  cp.LastChangeStep,
		LastAttemptSeq:  cp.LastAttemptSeq,
		LastAttemptStep: cp.LastAttemptStep,
	})

	// Re-resolve configuration and workspace under current authority.
	engine, err := r.retryEngine(ctx)
	if err != nil {
		return r.reblockAfterError(ctx, turnID, restored, cp, "hook configuration unavailable: "+redact.Secrets(err.Error()))
	}
	limit := engine.Catalog.Limit
	if limit <= 0 {
		limit = 1
	}
	r.hookMu.Lock()
	r.hookLimit = limit
	r.hookMu.Unlock()

	wsNow, wsKnown := r.workspaceRevision(ctx)
	wsUnchanged := wsKnown && cp.Workspace != "" && wsNow == cp.Workspace
	wsChanged := !wsUnchanged // changed or unknown

	fresh := r.hookFingerprintsFromCatalog(engine)
	reuse := map[hooks.Key]hooks.Finding{}
	if !wsChanged {
		for _, f := range cp.Findings {
			if f.Failure != "" {
				continue // failed checks run again
			}
			key := f.Key.Source + ":" + f.Key.ID
			old, ok := cp.Fingerprints[key]
			if !ok || old != fresh[key] {
				continue // changed definition/approval: never reuse
			}
			// Only reuse when the entry is still active in the fresh catalog.
			if !catalogEntryActive(engine.Catalog, f.Key) {
				continue
			}
			reuse[f.Key] = f
		}
	}

	in := r.hookInput(hooks.EventTurnEnd)
	in.ProposedResponse = cp.Draft
	in.Continuation = &hooks.Continuation{Used: r.hookStateSnapshot().Used, Limit: limit}
	if wsChanged {
		// Invalidate cached freshness: an unverifiable or changed workspace can
		// never claim an old result as fresh.
		r.markEvidenceUncertain()
	}

	report, evalErr := r.evaluateRetryHooks(ctx, engine, in, reuse)
	if evalErr != nil {
		if ctx.Err() != nil || errors.Is(evalErr, context.Canceled) || errors.Is(evalErr, context.DeadlineExceeded) {
			// Cancellation overrides policy and never accepts or auto-retries.
			_ = r.persistBlocked(ctx, turnID, restored, cp, report)
			return ctx.Err()
		}
		return r.reblockAfterError(ctx, turnID, restored, cp, "completion retry failed: "+redact.Secrets(evalErr.Error()))
	}

	// Recheck the workspace and leaf after commands ran.
	wsAfter, wsAfterKnown := r.workspaceRevision(ctx)
	leafAfter := strconv.FormatInt(r.State.BranchTipID(), 10)
	if leafAfter != leafNow {
		_ = r.persistBlocked(ctx, turnID, restored, cp, report)
		return fmt.Errorf("%w: branch leaf moved during retry", ErrCompletionStale)
	}
	if !wsUnchanged || !wsAfterKnown || wsAfter != cp.Workspace {
		wsChanged = true
	}

	p := proposal{Answer: cp.Draft, Report: report, State: r.hookStateSnapshot(), Input: in}

	if report.Blocked {
		return r.persistBlocked(ctx, turnID, restored, cp, report)
	}
	if wsChanged {
		// The old draft is obsolete: rerun evaluation (done) but require a new
		// proposal before acceptance.
		return r.persistStaleBlocked(ctx, turnID, restored, cp, &p)
	}
	if report.Continue {
		if ctx.Err() != nil {
			_ = r.persistBlocked(ctx, turnID, restored, cp, report)
			return ctx.Err()
		}
		// Dispatch one eligible consolidated correction within the budget.
		return r.dispatchRetryCorrection(ctx, turnID, restored, cp, p)
	}
	// Accepted without further inference: settle the unchanged draft once.
	return r.settleRetry(ctx, turnID, restored, cp, cp.Draft, report)
}

func (r *Runner) retryEngine(ctx context.Context) (*hooks.Engine, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if r.HooksDisabled {
		// A deliberate disable removes every hook requirement on reevaluation.
		return &hooks.Engine{}, nil
	}
	engine, err := r.resolveHookEngine(ctx)
	if err != nil {
		return nil, err
	}
	if engine == nil {
		return nil, errors.New("hook engine unavailable")
	}
	if engine.Executor != nil {
		if _, ok := engine.Executor.(trackedExecutor); !ok {
			engine.Executor = trackedExecutor{runner: r, next: engine.Executor}
		}
	}
	return engine, nil
}

func (r *Runner) hookFingerprintsFromCatalog(eng *hooks.Engine) map[string]string {
	out := map[string]string{}
	if eng == nil {
		return out
	}
	for _, e := range eng.Catalog.Entries {
		state := "inactive"
		if e.Active {
			state = "active"
		}
		out[e.Key.Source+":"+e.Key.ID] = e.Fingerprint + "|" + state
	}
	return out
}

func catalogEntryActive(cat hooks.Catalog, key hooks.Key) bool {
	for _, e := range cat.Entries {
		if e.Key == key {
			return e.Active
		}
	}
	return false
}

func (r *Runner) evaluateRetryHooks(ctx context.Context, engine *hooks.Engine, in hooks.Input, reuse map[hooks.Key]hooks.Finding) (hooks.Report, error) {
	in.Version = 1
	engine.Reuse = reuse
	report := engine.Evaluate(ctx, in, r.hookStateSnapshot())
	r.hookMu.Lock()
	r.hookActivity = append(r.hookActivity, report.Activity...)
	r.hookMu.Unlock()
	if err := ctx.Err(); err != nil {
		return report, err
	}
	if report.Cancelled {
		return report, context.Canceled
	}
	return report, nil
}

// persistBlocked stores another blocked checkpoint from the current state.
func (r *Runner) persistBlocked(ctx context.Context, turnID string, restored db.HookTurn, cp hookCheckpoint, report hooks.Report) error {
	r.hookMu.Lock()
	if r.hookTurnID == "" {
		r.hookTurnID = turnID
		r.hookTurnUserMsgID = restored.UserMessageID
	}
	r.hookTurnRevision = restored.Revision
	r.hookMu.Unlock()
	p := proposal{Answer: cp.Draft, Report: report, State: r.hookStateSnapshot()}
	// The claim advanced the durable revision; read it back from state view is
	// not possible, so use the session's stored revision via RestoreHookTurn.
	if cur, err := r.State.RestoreHookTurn(turnID); err == nil {
		r.setHookRevision(cur.Revision)
	} else {
		r.setHookRevision(restored.Revision + 1)
	}
	if err := r.checkpoint(ctx, &p, "blocked"); err != nil {
		return err
	}
	return ErrCompletionBlocked
}

func (r *Runner) persistStaleBlocked(ctx context.Context, turnID string, restored db.HookTurn, cp hookCheckpoint, p *proposal) error {
	r.hookMu.Lock()
	r.hookTurnID = turnID
	r.hookTurnUserMsgID = restored.UserMessageID
	r.hookMu.Unlock()
	if cur, err := r.State.RestoreHookTurn(turnID); err == nil {
		r.setHookRevision(cur.Revision)
	} else {
		r.setHookRevision(restored.Revision + 1)
	}
	cp.Phase = "blocked"
	if err := r.checkpoint(ctx, p, "blocked"); err != nil {
		return err
	}
	return fmt.Errorf("%w: workspace changed or unverifiable; a new proposal is required", ErrCompletionStale)
}

func (r *Runner) reblockAfterError(ctx context.Context, turnID string, restored db.HookTurn, cp hookCheckpoint, cause string) error {
	// Stay blocked with a diagnostic rather than silently accepting.
	blockedReport := hooks.Report{Blocked: true, Feedback: cause}
	return r.persistBlocked(ctx, turnID, restored, cp, blockedReport)
}

// settleRetry appends the accepted draft exactly once and clears private state.
func (r *Runner) settleRetry(ctx context.Context, turnID string, restored db.HookTurn, cp hookCheckpoint, answer string, report hooks.Report) error {
	r.hookMu.Lock()
	r.hookTurnID = turnID
	r.hookTurnUserMsgID = restored.UserMessageID
	r.hookMu.Unlock()
	if cur, err := r.State.RestoreHookTurn(turnID); err == nil {
		r.setHookRevision(cur.Revision)
	} else {
		r.setHookRevision(restored.Revision + 1)
	}
	// Persist a settling phase before the final append so a restart can
	// reconcile against the original leaf and avoid duplicate publication.
	p := proposal{Answer: answer, Report: report, State: r.hookStateSnapshot()}
	if err := r.checkpoint(ctx, &p, "settling"); err != nil {
		return err
	}
	if !r.hasSettledFinal(cp.Leaf, answer) {
		r.State.AddMessageFinal(session.RoleAssistant, answer, session.ContentTypeMarkdown)
	}
	// Clear private state now that the answer is published.
	if cur, err := r.State.RestoreHookTurn(turnID); err == nil {
		r.setHookRevision(cur.Revision)
	}
	if err := r.checkpoint(ctx, nil, "accepted"); err != nil {
		return err
	}
	return nil
}

func (r *Runner) hasSettledFinal(originalLeaf, answer string) bool {
	leaf, err := strconv.ParseInt(originalLeaf, 10, 64)
	if err != nil || leaf <= 0 {
		// A memory-only session has no durable message ids to anchor a
		// settlement against, so an identical earlier answer is never proof
		// that this turn was already published.
		return false
	}
	for _, m := range r.State.Messages() {
		if m.Role != session.RoleAssistant || !m.Final || m.Content != answer {
			continue
		}
		if m.DBID > leaf {
			return true
		}
	}
	return false
}

// reconcileSettling finishes a crash-interrupted settlement exactly once.
func (r *Runner) reconcileSettling(ctx context.Context, turnID string, restored db.HookTurn, cp hookCheckpoint) error {
	if r.hasSettledFinal(cp.Leaf, cp.Draft) {
		r.hookMu.Lock()
		r.hookTurnID = turnID
		r.hookTurnUserMsgID = restored.UserMessageID
		r.hookTurnRevision = restored.Revision
		r.hookMu.Unlock()
		if err := r.checkpoint(ctx, nil, "accepted"); err != nil {
			return err
		}
		return nil
	}
	// Not yet published: publish once and clear.
	return r.settleRetry(ctx, turnID, restored, cp, cp.Draft, hooks.Report{})
}

// dispatchRetryCorrection spends one shared unit, sends the consolidated
// correction to the model once and settles or re-blocks the result.
func (r *Runner) dispatchRetryCorrection(ctx context.Context, turnID string, restored db.HookTurn, cp hookCheckpoint, p proposal) error {
	// Charge one unit before dispatching.
	r.hookMu.Lock()
	if r.hookState.Spent == nil {
		r.hookState.Spent = map[string]bool{}
	}
	r.hookState.Used++
	for _, id := range p.Report.Participants {
		r.hookState.Spent[id] = true
	}
	limit := r.hookLimit
	r.hookMu.Unlock()
	if limit <= 0 {
		limit = 1
	}
	snapshot := r.hookStateSnapshot()
	if snapshot.Used > limit {
		return ErrCompletionStale
	}

	// Resolve provider/model for the one correction call.
	prov := r.Provider
	model := r.Model
	if r.RouteResolver != nil {
		tp, tm, _ := r.resolveRoute(ctx, NewTask("", r.Now()))
		if tp != nil {
			prov = tp
			model = tm
		}
	}
	if prov == nil {
		return r.reblockAfterError(ctx, turnID, restored, cp, "no model provider is available for the requested correction")
	}

	notice := harnessNotice(p.Report.Feedback)
	if strings.TrimSpace(p.Report.Feedback) != "" {
		r.State.AddMessage(session.RoleSystem, notice, session.ContentTypePlain)
	}
	messages := buildHistoryMessages(r.State.Messages(), 0, r.State.Generation(), nil, "")
	if strings.TrimSpace(cp.Draft) != "" {
		messages = append(messages, schema.ChatMessage{Role: schema.RoleAssistant, Content: cp.Draft})
	}
	if strings.TrimSpace(p.Report.Feedback) != "" {
		messages = append(messages, schema.ChatMessage{Role: schema.RoleSystem, Content: notice, Volatile: true})
	}
	res, err := r.chatWithRetry(ctx, prov, model, messages, nil)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			_ = r.persistBlocked(ctx, turnID, restored, cp, p.Report)
			return ctx.Err()
		}
		return r.reblockAfterError(ctx, turnID, restored, cp, "correction dispatch failed: "+redact.Secrets(err.Error()))
	}
	answer := strings.TrimSpace(res.Text)
	if !r.NativeTools {
		if action, perr := ParseAction(res.Text); perr == nil && (action.Type == ActionAnswer || action.Type == ActionFinal) {
			answer = action.Content
		}
	}
	if answer == "" {
		return r.reblockAfterError(ctx, turnID, restored, cp, "correction produced no answer")
	}

	// Evaluate the new answer once under the same restored budget. Spent
	// built-ins or an exhausted limit cannot continue again.
	engine, err := r.retryEngine(ctx)
	if err != nil {
		return r.reblockAfterError(ctx, turnID, restored, cp, "hook configuration unavailable: "+redact.Secrets(err.Error()))
	}
	in := r.hookInput(hooks.EventTurnEnd)
	in.ProposedResponse = answer
	in.Continuation = &hooks.Continuation{Used: r.hookStateSnapshot().Used, Limit: limit}
	report, evalErr := r.evaluateRetryHooks(ctx, engine, in, nil)
	if evalErr != nil {
		if ctx.Err() != nil {
			_ = r.persistBlocked(ctx, turnID, restored, cp, p.Report)
			return ctx.Err()
		}
		return r.reblockAfterError(ctx, turnID, restored, cp, "completion retry failed: "+redact.Secrets(evalErr.Error()))
	}
	newP := proposal{Answer: answer, Report: report, State: r.hookStateSnapshot(), Input: in}
	if report.Blocked {
		cp.Draft = answer
		return r.persistBlocked(ctx, turnID, restored, cp, report)
	}
	if report.Continue {
		// Budget or spend state did not allow another correction: keep the new
		// draft visibly unresolved for user action.
		cp.Draft = answer
		return r.persistBlocked(ctx, turnID, restored, cp, report)
	}
	cp.Draft = answer
	_ = newP
	return r.settleRetry(ctx, turnID, restored, cp, answer, report)
}
