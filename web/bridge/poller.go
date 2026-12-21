package bridge

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// defaultPollInterval is how often watching repos are checked. Issue
// intake is not latency-sensitive, and several watchers share one
// token's rate-limit budget.
const defaultPollInterval = 5 * time.Minute

// StartPoller runs the issue watcher until the fleet closes.
//
// web/bridge cannot import internal/worker, so this is a plain goroutine
// owned by the Fleet and stopped by Close. The poller derives its
// context from f.done so an in-flight HTTP call is cancelled at shutdown
// rather than blocking indefinitely.
func (f *Fleet) StartPoller(interval time.Duration) {
	if interval <= 0 {
		interval = defaultPollInterval
	}
	go func() {
		// The index starts from what the fleet already knew: agents that
		// shipped before the bridge kept pull request records are backfilled
		// once, here and when the factory controller is wired.
		f.backfillPulls()
		t := time.NewTicker(interval)
		defer t.Stop()
		f.startPollerWithTick(t.C, interval)
	}()
	// The pull request observer keeps its own cadence: a record whose checks
	// are still running is read every 30s, and one whose checks have settled
	// every 5 minutes.
	f.startPullsObserver()
}

// startPollerWithTick polls once per tick until the fleet closes. Its root
// context comes from f.done, so an in-flight poll is cancelled at shutdown
// rather than blocking until its timeout expires.
func (f *Fleet) startPollerWithTick(ticks <-chan time.Time, timeout time.Duration) {
	rootCtx, rootCancel := f.autoContext()
	defer rootCancel()
	for {
		select {
		case <-rootCtx.Done():
			return
		case <-ticks:
			ctx, cancel := context.WithTimeout(rootCtx, timeout)
			f.pollOnce(ctx)
			cancel()
		}
	}
}

// pollOnce checks every watching repo. One repo's failure never stops
// the others.
func (f *Fleet) pollOnce(ctx context.Context) {
	// A poll is independently submitted work: while a drain holds admission the
	// pass does nothing at all. The cursor is the occurrence, so leaving
	// LastPolled and the submitted-issue record where they are means the first
	// poll after the drain settles submits each issue once — never this pass
	// acknowledging work it did not hand on.
	if f.intakeGateClosed() {
		return
	}
	for _, r := range f.ws.Repos() {
		if !r.Watch && !f.pollsAutomations(r) {
			continue
		}
		if f.rateLimited(r.ID) {
			continue
		}
		err := f.pollRepo(ctx, r)

		r, ok := f.ws.Repo(r.ID)
		if !ok {
			continue
		}
		r.LastPolled = time.Now().UTC()
		// Clear a stale error on success, so the UI does not show a
		// failure that has since resolved.
		r.LastPollErr = ""
		if err != nil {
			r.LastPollErr = err.Error()
			slog.Default().Warn("webbridge: issue poll failed", "repo", r.ID, "err", err)
		}
		if perr := f.ws.PutRepo(r); perr != nil {
			slog.Default().Warn("webbridge: persist poll state", "repo", r.ID, "err", perr)
		}
	}
}

// pollsAutomations reports whether the poller covers a repo's forge
// automations: one is enabled, and there is no webhook secret, so no
// webhook can be delivering events.
func (f *Fleet) pollsAutomations(r Repo) bool {
	_, rb, hasRB := f.reviewBotSettings(r.ID)
	_, ci, hasCI := f.ciFixerSettings(r.ID)
	if !(hasRB && rb.Enabled) && !(hasCI && ci.Enabled) {
		return false
	}
	_, err := f.secrets.Get(context.Background(), DefaultOwnerID, hookSecretPath(r.ID))
	return errors.Is(err, ErrSecretNotFound)
}

// pollRepo submits every newly-labelled issue in one repo, then runs the
// automations' polling fallback.
//
// Deduplication is by recorded issue number, not by the `since` cursor
// alone: editing an issue bumps its updated time, so a cursor-only
// design resubmits work the operator has already seen.
func (f *Fleet) pollRepo(ctx context.Context, r Repo) error {
	forge, cred, err := f.forgeFor(ctx, r)
	if err != nil {
		return err
	}
	if r.Watch {
		issues, err := forge.ListIssues(ctx, r, IssueQuery{Label: r.WatchLabel, Since: r.LastPolled}, cred)
		if err != nil {
			f.noteRateLimit(r.ID, err)
			return err
		}

		seen := make(map[int]bool)
		for _, n := range f.ws.SubmittedIssues(r.ID) {
			seen[n] = true
		}
		for _, issue := range issues {
			if seen[issue.Number] {
				continue
			}
			if _, err := f.SubmitIssue(ctx, r.ID, issue.Number); err != nil {
				return err
			}
			if err := f.ws.MarkIssueSubmitted(r.ID, issue.Number); err != nil {
				return err
			}
		}
	}

	if !f.pollsAutomations(r) {
		return nil
	}
	if _, rb, ok := f.reviewBotSettings(r.ID); ok && rb.Enabled {
		if err := f.pollReviews(ctx, r, forge, cred); err != nil {
			return err
		}
	}
	if _, ci, ok := f.ciFixerSettings(r.ID); ok && ci.Enabled {
		if err := f.pollCI(ctx, r, ci, forge, cred); err != nil {
			return err
		}
	}
	return nil
}

// rateLimited reports whether a repo is in a backoff window.
func (f *Fleet) rateLimited(repoID string) bool {
	f.rateMu.Lock()
	defer f.rateMu.Unlock()
	notBefore, ok := f.rateLimits[repoID]
	if !ok {
		return false
	}
	if time.Now().Before(notBefore) {
		return true
	}
	delete(f.rateLimits, repoID)
	return false
}

// noteRateLimit records a backoff for a repo. A 403/429 with a
// Retry-After header sets the "not before" time; other errors get a
// short fixed backoff so a transient failure does not hammer the API.
func (f *Fleet) noteRateLimit(repoID string, err error) {
	backoff := 60 * time.Second
	if d, ok := retryAfterDuration(err); ok && d > 0 {
		backoff = d
	}
	f.rateMu.Lock()
	defer f.rateMu.Unlock()
	f.rateLimits[repoID] = time.Now().Add(backoff)
}
