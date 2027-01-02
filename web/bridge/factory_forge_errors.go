package bridge

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"marshal/web/bridge/contract"
)

// What the factory scheduler does about a failed observation of an item.
//
// An observation reads the forge (the pull request, its check runs) and the
// remote (ls-remote). Those fail for reasons that say nothing about the item:
// a 502 from the forge, a connection reset, the daemon's own shutdown
// cancelling the request, a rate limit. Such a failure must not become a
// question for the person; it is waited out. Only a failure that persists, or
// one that cannot be waited out (a rejected credential, a missing repository),
// is raised as `ci_unavailable`.
const (
	// factoryTransientWindow is how long observations of one item must fail
	// back to back before the failure is raised as a `ci_unavailable`
	// decision. Forge 5xx incidents and a daemon restart's cancelled calls
	// last seconds to a few minutes; ten minutes outlasts those and still
	// tells the person within a coffee break when the forge is really down.
	factoryTransientWindow = 10 * time.Minute
	// factoryTransientBackoffMin and factoryTransientBackoffMax bound the
	// exponential wait between attempts on an item whose observation keeps
	// failing: 30s, 1m, 2m, then every 2m. The cap keeps recovery prompt after
	// an outage (the longest wait is the delay in noticing it ended) while
	// still cutting the call rate to a quarter of the 15s poll.
	factoryTransientBackoffMin = 30 * time.Second
	factoryTransientBackoffMax = 2 * time.Minute
	// factoryRateLimitFallback is the pause when the forge says it is limiting
	// us but names no time: GitHub documents waiting at least a minute for a
	// secondary limit.
	factoryRateLimitFallback = time.Minute
	// factoryRateLimitCeiling caps any pause the forge asks for. GitHub's
	// primary window is an hour, so a longer request is a bad header.
	factoryRateLimitCeiling = time.Hour
	// factoryWaitingObserveEvery is how often an item that only a person can
	// move (it holds a decision and has no worker left to park) is looked at.
	// Its pull request closing is the one thing that changes without the
	// person, and noticing that within five minutes costs 24 calls an hour
	// instead of 480.
	factoryWaitingObserveEvery = 5 * time.Minute
	// factoryTickErrorBackoffMax caps the wait the scheduler adds after
	// consecutive ticks that failed, beyond the poll delay.
	factoryTickErrorBackoffMax = time.Minute
	// factoryTransientReasonPrefix starts the reason of a `ci_unavailable`
	// decision the factory raised for a failure that persisted. It is how a
	// later successful observation tells that decision from one a permanent
	// failure raised, or one the person has been asked: only the first clears
	// itself.
	factoryTransientReasonPrefix = "forge evidence unavailable (transient, retrying): "
	// factoryRepositoryUnreadablePrefix starts the reason of a `ci_unavailable`
	// decision raised for an item that has not started because its base commit
	// cannot be read. A later read that finds the base clears it.
	factoryRepositoryUnreadablePrefix = "the repository can't be read: "
	// factoryTokenRecheckEvery is how often a repository whose token was refused is
	// tried again when nobody has saved a new one.
	factoryTokenRecheckEvery = 5 * time.Minute
)

// factoryRepositoryUnreadable reports whether the decision is the one raised
// for an item whose base commit could not be read.
func factoryRepositoryUnreadable(d *FactoryDecision) bool {
	return d != nil && d.Kind == "ci_unavailable" && strings.HasPrefix(d.Reason, factoryRepositoryUnreadablePrefix)
}

// factoryNotStarted reports whether the item has done nothing yet: it has an
// approval, and no base, stack, effect, round or pull request. Its next step
// starts by reading the target branch's head, so it belongs in `queued`.
func factoryNotStarted(i FactoryItem) bool {
	return len(i.Approvals) > 0 && i.BaseSHA == "" && i.Stack == nil &&
		len(i.Effects) == 0 && len(i.Rounds) == 0 && len(i.PRs) == 0
}

// factoryForgeUnauthorized reports whether failure is the forge's 401. False
// for nil, a 403, a 404 and every error that is not a forgeAPIError.
func factoryForgeUnauthorized(failure error) bool {
	var fae *forgeAPIError
	if !errors.As(failure, &fae) {
		return false
	}
	return fae.statusCode == http.StatusUnauthorized
}

// factoryForgeRefused reports whether the failure is the forge's own refusal of
// the repository: a forgeAPIError with status 401, 403 or 404.
func factoryForgeRefused(err error) bool {
	var fae *forgeAPIError
	if !errors.As(err, &fae) {
		return false
	}
	return fae.statusCode == http.StatusUnauthorized ||
		fae.statusCode == http.StatusForbidden ||
		fae.statusCode == http.StatusNotFound
}

type factoryObserveClass int

const (
	// observeOK: the observation carries no failure.
	observeOK factoryObserveClass = iota
	// observePermanent: waiting will not help (a rejected credential, a
	// missing repository, an unclassified error). It keeps the behaviour it
	// always had: a `ci_unavailable` decision.
	observePermanent
	// observeTransient: a 5xx, a timeout, a dropped connection.
	observeTransient
	// observeRateLimited: the forge is limiting this token until a time.
	observeRateLimited
	// observeCancelled: the observation's own context ended, which is the
	// daemon closing, not a fact about the forge.
	observeCancelled
	// observeUnauthorized: the forge refused the saved token (401). It is a fact
	// about the repository's token and never about the item.
	observeUnauthorized
)

// factoryObservationFailure is the failure an observation carries, as an
// error: Observe's own, or the cause it recorded beside the message it keeps
// in Error. Nil when the observation succeeded.
func factoryObservationFailure(o FactoryObservation, err error) error {
	if err != nil {
		return err
	}
	if o.ErrorCause != nil {
		return o.ErrorCause
	}
	if o.Error != "" {
		return errors.New(o.Error)
	}
	return nil
}

// classifyObservationFailure sorts a failed observation. The pause is the time
// a rate limit lifts, and is set only for observeRateLimited.
func classifyObservationFailure(ctx context.Context, failure error, now time.Time) (factoryObserveClass, time.Time) {
	if failure == nil {
		return observeOK, time.Time{}
	}
	if ctx != nil && ctx.Err() != nil {
		return observeCancelled, time.Time{}
	}
	if factoryForgeUnauthorized(failure) {
		return observeUnauthorized, time.Time{}
	}
	if until, ok := forgeRateLimitedUntil(failure, now); ok {
		return observeRateLimited, until
	}
	if factoryTransientFailure(failure) {
		return observeTransient, time.Time{}
	}
	return observePermanent, time.Time{}
}

// forgeRateLimitedUntil reads a rate limit out of a forge error: a Retry-After
// header, GitHub's primary limit (403 or 429 with X-RateLimit-Remaining 0 and
// X-RateLimit-Reset) or its secondary limit (403 or 429 whose message names a
// rate limit, which carries no reset and usually a Retry-After).
func forgeRateLimitedUntil(err error, now time.Time) (time.Time, bool) {
	var fae *forgeAPIError
	if !errors.As(err, &fae) {
		return time.Time{}, false
	}
	limited := fae.statusCode == http.StatusForbidden || fae.statusCode == http.StatusTooManyRequests
	if d, ok := retryAfterDuration(err); ok {
		return now.Add(clampRateLimitPause(d)), true
	}
	if !limited {
		return time.Time{}, false
	}
	if strings.TrimSpace(fae.rateRemaining) == "0" {
		if secs, perr := strconv.ParseInt(strings.TrimSpace(fae.rateReset), 10, 64); perr == nil {
			// One second past the reset: the forge's clock and ours differ.
			d := time.Unix(secs, 0).Sub(now) + time.Second
			if d < time.Second {
				d = factoryRateLimitFallback
			}
			return now.Add(clampRateLimitPause(d)), true
		}
		return now.Add(factoryRateLimitFallback), true
	}
	msg := strings.ToLower(fae.message)
	if strings.Contains(msg, "rate limit") || strings.Contains(msg, "abuse detection") || fae.statusCode == http.StatusTooManyRequests {
		return now.Add(factoryRateLimitFallback), true
	}
	return time.Time{}, false
}

func clampRateLimitPause(d time.Duration) time.Duration {
	if d < time.Second {
		return time.Second
	}
	if d > factoryRateLimitCeiling {
		return factoryRateLimitCeiling
	}
	return d
}

// factoryTransientFailure reports whether waiting is likely to cure the
// failure: a 5xx or 408 from the forge, a timeout, a dropped or refused
// connection, an unresolvable host. A forge answer in the 4xx range, and any
// error this does not recognise, is permanent: those keep raising a decision
// at once, except on an item that has not started and a ready item, whose
// unclear failure the controller waits out (factoryWaitsOutUnclear).
func factoryTransientFailure(err error) bool {
	var fae *forgeAPIError
	if errors.As(err, &fae) {
		return fae.statusCode >= 500 || fae.statusCode == http.StatusRequestTimeout
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) ||
		errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, syscall.ETIMEDOUT) || errors.Is(err, syscall.EHOSTUNREACH) || errors.Is(err, syscall.ENETUNREACH) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) {
		return true
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return true
	}
	// A failure that only has its text — the message Observe keeps in Error,
	// or what git printed — is read by what it says. Authentication and
	// permission text wins over everything: a rejected credential is not
	// cured by waiting.
	msg := strings.ToLower(err.Error())
	for _, permanent := range []string{"authentication failed", "could not read username", "permission denied", "not found", "bad credentials", "invalid credentials", "repository access blocked"} {
		if strings.Contains(msg, permanent) {
			return false
		}
	}
	for _, transient := range []string{
		"forge api returned 5", "context canceled", "context deadline exceeded", "timeout", "timed out",
		"connection reset", "connection refused", "connection closed", "broken pipe", "unexpected eof",
		"early eof", "remote end hung up", "could not resolve host", "temporary failure in name resolution",
		"no such host", "network is unreachable", "tls handshake", "http2: server sent goaway",
		"the requested url returned error: 5", "service unavailable", "bad gateway", "gateway timeout",
	} {
		if strings.Contains(msg, transient) {
			return true
		}
	}
	return false
}

// factoryObserveState is what the controller remembers about observing items,
// across ticks. It is in memory on purpose: after a restart every item is
// looked at straight away, and a failure window starts over.
type factoryObserveState struct {
	// failing is, per item, the run of consecutive transient failures.
	failing map[string]*factoryObserveFailing
	// observed is when each item was last observed against the forge.
	observed map[string]time.Time
	// last is the last observation of each item that the forge answered
	// without error. A failed, skipped or cancelled observation stores nothing,
	// so what a client is served is always evidence the forge gave: an outage
	// leaves the last good read in place rather than replacing it with the
	// failure.
	last map[string]FactoryObservation
	// lastAt is when each item's remembered observation was taken: the time
	// that goes with last. It is written with last and only with it, so a
	// served observation and its time always describe the same read. It is
	// deliberately not `observed`, which moves on every attempt, failures
	// included: that would date the evidence to an outage.
	lastAt map[string]time.Time
	// pauseUntil is the time a forge rate limit lifts; no observation reaches
	// the forge before it.
	pauseUntil time.Time
	// logged throttles scheduler error logs per item.
	logged map[string]factoryLoggedError
	// laneWants is, per item, the lane it was last found waiting for
	// (factory_lanes.go). It is memory, not journal, so it can never count as
	// a held lane, and it expires unless the item renews it.
	laneWants map[string]factoryLaneWant
	// partnerWaits is, per item, the not-alongside partner's lane it was last
	// found waiting on (factory_lanes.go). Like laneWants it is memory, and it
	// never counts as a lane or as a claim on one.
	partnerWaits map[string]factoryLaneWant
	// providers is, per model provider, the pause a limited worker turn set
	// (factory_provider_limits.go).
	providers map[string]*factoryProviderPause
	// providerItems is, per item, the provider whose limit stopped its
	// worker's last turn: the item waits while that provider is paused.
	providerItems map[string]string
	// routeCapacityUntil is, per provider profile, when a temporary capacity
	// limit on its route lifts (factory_provider_pool_schedule.go). A route
	// held here is skipped at the next admission; the wait is memory, not
	// journal, so a restart starts with the route eligible again.
	routeCapacityUntil map[string]time.Time
	// poolWants is, per item, the last implementer turn that found no route
	// of its approved provider pool free. It is the lane want's twin and stands
	// the same way: memory, and forgotten as soon as it stops being true.
	poolWants map[string]factoryLaneWant
	// stalls is, per item, since when passes have found nothing to do for it
	// (factory_stalled.go). It is memory, so a restart starts the wait again.
	stalls map[string]factoryStall
	// forgeWaiting is, per item, the words its status says while it waits for
	// the forge after Recover met a failure waiting cures. It is memory: a
	// restart rebuilds it because Recover visits every unfinished item.
	forgeWaiting map[string]factoryForgeWaitRecord
	// refused is, per repository id, the refusal of its saved token. It is
	// memory: a restart finds the refusal again with its first read.
	refused map[string]factoryTokenRefusal
	// tokensSavedAt is when a token or repository was last saved, so old
	// recovery questions raised for a refused token are checked at once.
	tokensSavedAt time.Time
}

// factoryTokenRefusal is one repository whose saved token the forge refused.
type factoryTokenRefusal struct {
	forge string    // the forge's display name
	since time.Time // the first refusal of this run
	next  time.Time // when one observation may try again
}

// noteTokenRefusalLocked records a refusal for the item's repository, keeping
// the first since, and sets next to now plus factoryTokenRecheckEvery. It logs
// one warning when the repository was not already refused. c.obsMu must be
// held. forge is read before the lock is taken.
func (c *FactoryController) noteTokenRefusalLocked(repoID, forge string, now time.Time) {
	if c.obs.refused == nil {
		c.obs.refused = map[string]factoryTokenRefusal{}
	}
	ref, ok := c.obs.refused[repoID]
	if !ok {
		ref = factoryTokenRefusal{forge: forge, since: now}
		slog.Default().Warn("webbridge: forge refused the saved token; factory items wait", "repo", repoID, "forge", forge)
	}
	ref.next = now.Add(factoryTokenRecheckEvery)
	c.obs.refused[repoID] = ref
}

// tokenRefusal answers the repository's refusal, or false when there is none.
func (c *FactoryController) tokenRefusal(repoID string) (factoryTokenRefusal, bool) {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	ref, ok := c.obs.refused[repoID]
	return ref, ok
}

// tokenRefusals answers every refusal for the health answer, sorted by
// repository id. Nil when there is none.
func (c *FactoryController) tokenRefusals() []contract.FactoryTokenRefusal {
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	if len(c.obs.refused) == 0 {
		return nil
	}
	ids := make([]string, 0, len(c.obs.refused))
	for id := range c.obs.refused {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := make([]contract.FactoryTokenRefusal, 0, len(ids))
	for _, id := range ids {
		ref := c.obs.refused[id]
		out = append(out, contract.FactoryTokenRefusal{RepoID: id, Forge: ref.forge, Since: ref.since})
	}
	return out
}

// tokenRefusedReason is the sentence a waiting item's status shows.
func tokenRefusedReason(forge string) string {
	return forge + " does not accept the saved token for this repository. Save a new one in Settings › Connections."
}

// RetryRefusedTokens forgets every refusal and wakes the scheduler, so the next
// pass tries the forge again.
func (c *FactoryController) RetryRefusedTokens() {
	if c == nil {
		return
	}
	now := c.now()
	c.obsMu.Lock()
	c.obs.refused = nil
	c.obs.tokensSavedAt = now
	c.obsMu.Unlock()
	c.Wake()
}

// factoryForgeWaitRecord is what the controller remembers about one item
// waiting for the forge to answer again.
type factoryForgeWaitRecord struct {
	reason string
	since  time.Time
	until  time.Time
}

type factoryObserveFailing struct {
	since time.Time
	count int
	next  time.Time
}

// noteObserveOutcomeLocked records what a classified observation failure means
// for the controller's memory of forge health. c.obsMu must be held.
func (c *FactoryController) noteObserveOutcomeLocked(itemID string, failure error, class factoryObserveClass, until, now time.Time) {
	switch class {
	case observeOK, observePermanent, observeUnauthorized:
		delete(c.obs.failing, itemID)
	case observeRateLimited:
		c.noteForgeRateLimitLocked(itemID, until, failure)
	case observeTransient:
		if c.obs.failing == nil {
			c.obs.failing = map[string]*factoryObserveFailing{}
		}
		f := c.obs.failing[itemID]
		if f == nil {
			f = &factoryObserveFailing{since: now}
			c.obs.failing[itemID] = f
		}
		f.count++
		f.next = now.Add(factoryTransientBackoff(f.count))
		slog.Default().Warn("webbridge: factory observation failed; will retry", "item", itemID, "attempt", f.count, "failing_for", now.Sub(f.since).Round(time.Second).String(), "err", failure)
	}
}

// noteForgeRateLimitLocked raises the forge pause for a rate limit until, and
// logs it once when the pause grows. c.obsMu must be held.
func (c *FactoryController) noteForgeRateLimitLocked(itemID string, until time.Time, failure error) {
	if until.After(c.obs.pauseUntil) {
		c.obs.pauseUntil = until
		slog.Default().Warn("webbridge: forge rate limit; factory observations paused", "item", itemID, "until", until.UTC().Format(time.RFC3339), "err", failure)
	}
}

type factoryLoggedError struct {
	message string
	at      time.Time
}

// factoryTransientBackoff is the wait after the nth consecutive failure.
func factoryTransientBackoff(n int) time.Duration {
	d := factoryTransientBackoffMin
	for k := 1; k < n && d < factoryTransientBackoffMax; k++ {
		d *= 2
	}
	if d > factoryTransientBackoffMax {
		d = factoryTransientBackoffMax
	}
	return d
}

// factoryTransientDecision reports whether the decision is one the factory
// raised for a persistent transient failure, the only kind a later successful
// observation clears by itself.
func factoryTransientDecision(d *FactoryDecision) bool {
	return d != nil && d.Kind == "ci_unavailable" && strings.HasPrefix(d.Reason, factoryTransientReasonPrefix)
}

// factoryWaitsOnPerson reports whether nothing about the item can change
// without a person: it holds a decision and every worker it has is parked, so
// there is nothing left for an observation to park, resume or advance. Its
// pull request closing is still noticed, on the slow cadence. A decision the
// factory raised for a transient failure is not waiting on anyone: it clears
// itself, so it is watched at the ordinary pace.
func factoryWaitsOnPerson(i FactoryItem) bool {
	if i.Decision == nil || factoryTransientDecision(i.Decision) {
		return false
	}
	for _, w := range i.Workers {
		if !w.Parked {
			return false
		}
	}
	return true
}
