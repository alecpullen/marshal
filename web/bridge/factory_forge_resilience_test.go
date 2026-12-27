package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests pin how the factory scheduler treats a failed observation of an
// item: a forge outage, a rate limit or a cancelled call is waited out and
// never becomes a question for the person; a rejected credential still does;
// each item is read once per tick, and an item waiting on a person is read
// rarely; and one failing pass never ends the scheduler.

type resilienceClock struct {
	mu sync.Mutex
	t  time.Time
}

func newResilienceClock() *resilienceClock {
	return &resilienceClock{t: time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)}
}
func (c *resilienceClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}
func (c *resilienceClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// scriptedObserveEffects answers each Observe from a script and counts them.
type scriptedObserveEffects struct {
	loopEffects
	smu    sync.Mutex
	calls  int
	script func(call int, i FactoryItem) (FactoryObservation, error)
}

func (f *scriptedObserveEffects) Observe(_ context.Context, i FactoryItem) (FactoryObservation, error) {
	f.smu.Lock()
	f.calls++
	n := f.calls
	script := f.script
	f.smu.Unlock()
	return script(n, i)
}
func (f *scriptedObserveEffects) observed() int {
	f.smu.Lock()
	defer f.smu.Unlock()
	return f.calls
}
func (f *scriptedObserveEffects) setScript(s func(call int, i FactoryItem) (FactoryObservation, error)) {
	f.smu.Lock()
	f.script = s
	f.smu.Unlock()
}

// resilienceItem is an item waiting for CI on a draft pull request, its
// implementer parked: the state every case below starts from.
func resilienceItem(t *testing.T, s *FactoryStore, request string, mutate func(*FactoryItem)) FactoryItem {
	t.Helper()
	req := factoryReq()
	req.RequestID = request
	req.Config.TargetBranch = "main"
	req.Config.CIWaitSeconds = 3600
	i, err := s.Create(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	i, err = s.Update(i.ID, request+"-fixture", i.Version, json.RawMessage(`{"fixture":true}`), func(dst *FactoryItem) error {
		dst.Approvals = []FactoryApproval{{Revision: 1, Plan: req.Plan, Spec: req.Spec, PlanHash: FactoryPlanHash(req.Plan, req.Spec), Config: req.Config, ApprovedAt: time.Now()}}
		dst.Grants = []FactoryGrant{{ID: "initial", AdditionalRounds: 5}}
		dst.State = "checking"
		dst.ApprovedAt = time.Now().Add(-time.Hour)
		dst.Branch = "marshal/factory/" + request
		dst.BaseSHA = "base"
		dst.Workers = []FactoryWorker{{AgentID: "w-" + request, SessionID: "s", Role: "implementer", Parked: true}}
		dst.PRs = []FactoryPR{{Number: 1, NodeID: "node", HeadRef: dst.Branch, BaseRef: "main", State: "open", Draft: true, HeadSHA: "head", BaseSHA: "base"}}
		dst.Rounds = []FactoryRound{{Number: 1, ApprovalRevision: 1, HeadSHA: "head", BaseSHA: "base"}}
		dst.Effects = []FactoryEffect{{ID: "park", Kind: "park", WorkerRole: "implementer", Status: "completed"}}
		if mutate != nil {
			mutate(dst)
		}
		return nil
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return i
}

func resilienceGoodObservation(i FactoryItem) FactoryObservation {
	p := i.PRs[len(i.PRs)-1]
	return FactoryObservation{PR: &p, CI: &FactoryCI{HeadSHA: p.HeadSHA, Complete: true}, RuntimeKnown: true, TurnIdle: true, ActiveWorkKnown: true, WorkIdle: true}
}

type resilienceFixture struct {
	s     *FactoryStore
	clock *resilienceClock
	f     *scriptedObserveEffects
	c     *FactoryController
}

func newResilienceFixture(t *testing.T, script func(call int, i FactoryItem) (FactoryObservation, error)) *resilienceFixture {
	t.Helper()
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	clock := newResilienceClock()
	f := &scriptedObserveEffects{loopEffects: loopEffects{store: s}, script: script}
	c := NewFactoryController(s, f, clock.now)
	c.admitAfterRecovery()
	return &resilienceFixture{s: s, clock: clock, f: f, c: c}
}

func (x *resilienceFixture) tick(t *testing.T) {
	t.Helper()
	if err := x.c.tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
}
func (x *resilienceFixture) item(t *testing.T, id string) FactoryItem {
	t.Helper()
	i, err := x.s.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	return i
}

// failFor is a script that fails every observation with err.
func failFor(err error) func(int, FactoryItem) (FactoryObservation, error) {
	return func(int, FactoryItem) (FactoryObservation, error) { return FactoryObservation{}, err }
}

type timeoutError struct{}

func (timeoutError) Error() string   { return "i/o timeout" }
func (timeoutError) Timeout() bool   { return true }
func (timeoutError) Temporary() bool { return true }

var _ net.Error = timeoutError{}

func TestFactoryTransientObserveErrorWritesNoDecision(t *testing.T) {
	cases := map[string]error{
		"502":              &forgeAPIError{statusCode: 502},
		"503":              &forgeAPIError{statusCode: 503, message: "unavailable"},
		"timeout":          fmt.Errorf("forge API call: %w", timeoutError{}),
		"deadline":         fmt.Errorf("forge API call: %w", context.DeadlineExceeded),
		"connection reset": fmt.Errorf("forge API call: Get \"https://api.github.com/x\": %w", errors.New("read tcp: connection reset by peer")),
		"cancelled call":   fmt.Errorf("forge API call: Get \"https://api.github.com/repos/o/r/commits/x/check-runs\": %w", context.Canceled),
	}
	for name, failure := range cases {
		t.Run(name, func(t *testing.T) {
			x := newResilienceFixture(t, failFor(failure))
			i := resilienceItem(t, x.s, "plan", nil)
			for n := 0; n < 3; n++ {
				x.tick(t)
				x.clock.advance(factoryTransientBackoffMax)
			}
			got := x.item(t, i.ID)
			if got.Decision != nil || got.State != "checking" || got.Version != i.Version {
				t.Fatalf("a transient failure changed the item: state=%s decision=%+v version %d -> %d", got.State, got.Decision, i.Version, got.Version)
			}
		})
	}
}

// The failure reaches the scheduler without an error when Observe could not
// read the pull request: it comes back as Error beside a nil PR, which is the
// shape advanceFactory raises ci_unavailable from.
func TestFactoryTransientObservationErrorFieldWritesNoDecision(t *testing.T) {
	cause := &forgeAPIError{statusCode: 502}
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: cause.Error(), ErrorCause: cause}, nil
	})
	i := resilienceItem(t, x.s, "plan", nil)
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision != nil || got.Version != i.Version {
		t.Fatalf("a 502 on the pull request became %+v", got.Decision)
	}
	// With the cause text alone (a fake, or git's stderr) it is still read.
	x.f.setScript(func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: "forge API returned 502"}, nil
	})
	x.clock.advance(factoryTransientBackoffMax)
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision != nil {
		t.Fatalf("a 502 described only by its text became %+v", got.Decision)
	}
}

func TestFactoryTransientObserveErrorKeepsTheItemsOwnDecision(t *testing.T) {
	x := newResilienceFixture(t, failFor(&forgeAPIError{statusCode: 502}))
	i := resilienceItem(t, x.s, "plan", func(dst *FactoryItem) {
		factoryDecision(dst, "recovery", "the worker failed; decide what next", time.Now())
	})
	before := x.item(t, i.ID)
	// Well past the failure window: the question still stands as it was.
	for n := 0; n < 12; n++ {
		x.tick(t)
		x.clock.advance(factoryTransientBackoffMax)
	}
	got := x.item(t, i.ID)
	if got.Decision == nil || got.Decision.Kind != "recovery" || got.Decision.ID != before.Decision.ID || got.Version != before.Version {
		t.Fatalf("the person's question was replaced: %+v", got.Decision)
	}
}

func TestFactorySustainedTransientFailureRaisesCIUnavailableThenClearsItself(t *testing.T) {
	x := newResilienceFixture(t, failFor(&forgeAPIError{statusCode: 502}))
	i := resilienceItem(t, x.s, "plan", nil)
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision != nil {
		t.Fatalf("the first failure raised %+v", got.Decision)
	}
	// Failing for just under the window raises nothing.
	x.clock.advance(factoryTransientWindow - time.Minute)
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision != nil {
		t.Fatalf("a failure inside the window raised %+v", got.Decision)
	}
	x.clock.advance(2 * time.Minute)
	x.tick(t)
	raised := x.item(t, i.ID)
	if raised.Decision == nil || raised.Decision.Kind != "ci_unavailable" || !factoryTransientDecision(raised.Decision) || raised.State != "needs_input" {
		t.Fatalf("a sustained failure raised %+v in state %s", raised.Decision, raised.State)
	}
	// The raised decision is not rewritten on every later failed attempt.
	x.clock.advance(factoryTransientBackoffMax)
	x.tick(t)
	if again := x.item(t, i.ID); again.Version != raised.Version {
		t.Fatalf("a repeated failure rewrote the decision: version %d -> %d", raised.Version, again.Version)
	}
	// The forge answers again: the decision clears and the item continues,
	// with no Retry and no granted rounds.
	x.f.setScript(func(_ int, it FactoryItem) (FactoryObservation, error) { return resilienceGoodObservation(it), nil })
	x.clock.advance(factoryTransientBackoffMax)
	x.tick(t)
	got := x.item(t, i.ID)
	if got.Decision != nil {
		t.Fatalf("the transient decision did not clear: %+v", got.Decision)
	}
	if !itemHasEvent(got, "ci_unavailable_cleared") {
		t.Fatalf("clearing left no history: %+v", got.History)
	}
	last := got.Effects[len(got.Effects)-1]
	if last.Kind != "spawn" || last.WorkerRole != "reviewer" {
		t.Fatalf("the item did not continue into its review: %+v", last)
	}
	if len(got.Grants) != 1 {
		t.Fatalf("clearing granted rounds: %+v", got.Grants)
	}
}

func itemHasEvent(i FactoryItem, kind string) bool {
	for _, e := range i.History {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

// A decision raised for a permanent failure is not the factory's to clear: a
// success does not take a question the person was asked away from them.
func TestFactoryPermanentCIUnavailableDecisionIsNotAutoCleared(t *testing.T) {
	x := newResilienceFixture(t, failFor(&forgeAPIError{statusCode: 401, message: "Bad credentials"}))
	i := resilienceItem(t, x.s, "plan", nil)
	x.tick(t)
	raised := x.item(t, i.ID)
	if raised.Decision == nil || raised.Decision.Kind != "ci_unavailable" || factoryTransientDecision(raised.Decision) {
		t.Fatalf("a 401 raised %+v", raised.Decision)
	}
	x.f.setScript(func(_ int, it FactoryItem) (FactoryObservation, error) { return resilienceGoodObservation(it), nil })
	x.clock.advance(time.Hour)
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision == nil || got.Decision.ID != raised.Decision.ID {
		t.Fatalf("a success cleared a question raised for a rejected credential: %+v", got.Decision)
	}
}

func TestFactoryAuthErrorRaisesCIUnavailablePromptly(t *testing.T) {
	for _, status := range []int{401, 403, 404} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			x := newResilienceFixture(t, failFor(&forgeAPIError{statusCode: status, message: "denied"}))
			i := resilienceItem(t, x.s, "plan", nil)
			x.tick(t)
			got := x.item(t, i.ID)
			if got.Decision == nil || got.Decision.Kind != "ci_unavailable" || got.State != "needs_input" {
				t.Fatalf("%d raised %+v", status, got.Decision)
			}
			// Raised once: later ticks neither rewrite it nor grow the history.
			x.clock.advance(time.Hour)
			x.tick(t)
			if again := x.item(t, i.ID); again.Version != got.Version {
				t.Fatalf("the decision was rewritten: version %d -> %d", got.Version, again.Version)
			}
		})
	}
}

func TestFactoryAuthErrorDoesNotReplaceAnotherDecision(t *testing.T) {
	x := newResilienceFixture(t, failFor(&forgeAPIError{statusCode: 401}))
	i := resilienceItem(t, x.s, "plan", func(dst *FactoryItem) {
		factoryDecision(dst, "worker_failed", "the worker failed", time.Now())
	})
	before := x.item(t, i.ID)
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision == nil || got.Decision.Kind != "worker_failed" || got.Version != before.Version {
		t.Fatalf("the question was replaced: %+v", got.Decision)
	}
}

func TestFactoryCancelledObservationJournalsNothingWhileClosing(t *testing.T) {
	x := newResilienceFixture(t, failFor(&forgeAPIError{statusCode: 502}))
	i := resilienceItem(t, x.s, "plan", nil)
	x.tick(t)
	// The forge has been failing for longer than the window, so the next
	// failed read would raise a decision, had the daemon not been shutting down
	// and cancelled the request.
	x.clock.advance(factoryTransientWindow + time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	x.f.setScript(func(int, FactoryItem) (FactoryObservation, error) {
		cancel()
		return FactoryObservation{}, fmt.Errorf("forge API call: Get \"https://api.github.com/x\": %w", context.Canceled)
	})
	_ = x.c.tick(ctx)
	if got := x.item(t, i.ID); got.Decision != nil || got.Version != i.Version {
		t.Fatalf("shutdown wrote %+v", got.Decision)
	}
}

func rateLimitedError(reset time.Time) error {
	return &forgeAPIError{statusCode: 403, message: "API rate limit exceeded", rateRemaining: "0", rateReset: strconv.FormatInt(reset.Unix(), 10)}
}

func TestFactoryRateLimitPausesObservationUntilReset(t *testing.T) {
	x := newResilienceFixture(t, nil)
	x.f.setScript(failFor(rateLimitedError(x.clock.now().Add(20 * time.Minute))))
	a := resilienceItem(t, x.s, "plan-a", nil)
	b := resilienceItem(t, x.s, "plan-b", nil)
	x.tick(t)
	// The first limited answer pauses the others: one call, not one per item.
	if calls := x.f.observed(); calls != 1 {
		t.Fatalf("%d observations in the tick that met the limit, want 1", calls)
	}
	for _, id := range []string{a.ID, b.ID} {
		if got := x.item(t, id); got.Decision != nil {
			t.Fatalf("a rate limit raised %+v", got.Decision)
		}
	}
	// Inside the pause the forge is not asked, however often the tick runs.
	x.clock.advance(10 * time.Minute)
	x.tick(t)
	x.tick(t)
	if calls := x.f.observed(); calls != 1 {
		t.Fatalf("the forge was asked %d times while rate limited", calls)
	}
	if d := x.c.pollDelay(); d < time.Minute-time.Second {
		t.Fatalf("pollDelay %s ignores the pause", d)
	}
	// Past the reset it observes again, and the limit lifted.
	x.f.setScript(func(_ int, it FactoryItem) (FactoryObservation, error) { return resilienceGoodObservation(it), nil })
	x.clock.advance(11 * time.Minute)
	x.tick(t)
	if calls := x.f.observed(); calls < 2 {
		t.Fatalf("observation did not resume after the reset: %d", calls)
	}
	for _, id := range []string{a.ID, b.ID} {
		if got := x.item(t, id); got.Decision != nil {
			t.Fatalf("raised %+v", got.Decision)
		}
	}
}

func TestForgeRateLimitedUntil(t *testing.T) {
	now := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	reset := strconv.FormatInt(now.Add(10*time.Minute).Unix(), 10)
	cases := []struct {
		name string
		err  error
		want time.Duration // 0 means not rate limited
	}{
		{"primary 403", &forgeAPIError{statusCode: 403, rateRemaining: "0", rateReset: reset}, 10*time.Minute + time.Second},
		{"primary 429", &forgeAPIError{statusCode: 429, rateRemaining: "0", rateReset: reset}, 10*time.Minute + time.Second},
		{"primary, reset in the past", &forgeAPIError{statusCode: 403, rateRemaining: "0", rateReset: "1"}, factoryRateLimitFallback},
		{"primary, absurd reset is capped", &forgeAPIError{statusCode: 403, rateRemaining: "0", rateReset: strconv.FormatInt(now.Add(72*time.Hour).Unix(), 10)}, factoryRateLimitCeiling},
		{"retry-after", &forgeAPIError{statusCode: 429, retryAfter: "90"}, 90 * time.Second},
		{"secondary 403 by message", &forgeAPIError{statusCode: 403, message: "You have exceeded a secondary rate limit."}, factoryRateLimitFallback},
		{"secondary with retry-after", &forgeAPIError{statusCode: 403, message: "secondary rate limit", retryAfter: "30"}, 30 * time.Second},
		{"bare 429", &forgeAPIError{statusCode: 429}, factoryRateLimitFallback},
		{"wrapped", fmt.Errorf("evidence: %w", &forgeAPIError{statusCode: 403, rateRemaining: "0", rateReset: reset}), 10*time.Minute + time.Second},
		{"permission 403 is not a limit", &forgeAPIError{statusCode: 403, message: "Resource not accessible by integration", rateRemaining: "4000"}, 0},
		{"401", &forgeAPIError{statusCode: 401}, 0},
		{"502", &forgeAPIError{statusCode: 502}, 0},
		{"not a forge error", errors.New("boom"), 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			until, ok := forgeRateLimitedUntil(tc.err, now)
			if tc.want == 0 {
				if ok {
					t.Fatalf("read a limit until %s", until)
				}
				return
			}
			if !ok || until.Sub(now) != tc.want {
				t.Fatalf("until %s (ok %v), want %s from now", until.Sub(now), ok, tc.want)
			}
		})
	}
}

// The limit's headers survive from the HTTP response to the scheduler's
// decision, through both of the forge's request paths and the message of a
// secondary limit's body.
func TestGitHubForgeCapturesRateLimitHeaders(t *testing.T) {
	reset := time.Now().Add(15 * time.Minute).Unix()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-RateLimit-Remaining", "0")
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(reset, 10))
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"API rate limit exceeded for user ID 1."}`)
	}))
	defer srv.Close()
	g := &githubForge{client: srv.Client()}
	repo := Repo{URL: "https://github.com/o/r", APIBase: srv.URL}
	_, prErr := g.GetFactoryPR(context.Background(), repo, 1, Credential{})
	_, ciErr := g.ObserveFactoryCI(context.Background(), repo, "sha", Credential{})
	for name, err := range map[string]error{"pull request": prErr, "ci": ciErr} {
		var fae *forgeAPIError
		if !errors.As(err, &fae) || fae.rateRemaining != "0" || fae.rateReset != strconv.FormatInt(reset, 10) {
			t.Fatalf("%s: headers not captured: %#v", name, err)
		}
		until, ok := forgeRateLimitedUntil(err, time.Now())
		if !ok || until.Before(time.Unix(reset, 0)) {
			t.Fatalf("%s: read pause %s ok=%v, want at least the reset", name, time.Until(until), ok)
		}
		if class, _ := classifyObservationFailure(context.Background(), err, time.Now()); class != observeRateLimited {
			t.Fatalf("%s: classed %d", name, class)
		}
	}
}

func TestClassifyObservationFailure(t *testing.T) {
	now := time.Now()
	live := context.Background()
	closed, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name string
		ctx  context.Context
		err  error
		want factoryObserveClass
	}{
		{"none", live, nil, observeOK},
		{"502", live, &forgeAPIError{statusCode: 502}, observeTransient},
		{"408", live, &forgeAPIError{statusCode: 408}, observeTransient},
		{"401", live, &forgeAPIError{statusCode: 401}, observePermanent},
		{"404", live, &forgeAPIError{statusCode: 404}, observePermanent},
		{"403 permission", live, &forgeAPIError{statusCode: 403, message: "Resource not accessible"}, observePermanent},
		{"timeout", live, timeoutError{}, observeTransient},
		{"git unreachable", live, errors.New("fatal: unable to access 'https://x/': Could not resolve host: x"), observeTransient},
		{"git auth", live, errors.New("fatal: Authentication failed for 'https://x/'"), observePermanent},
		{"git 500 text", live, errors.New("fatal: unable to access: The requested URL returned error: 502"), observeTransient},
		{"unknown", live, errors.New("something unexpected"), observePermanent},
		{"cancelled with the context done", closed, fmt.Errorf("forge API call: %w", context.Canceled), observeCancelled},
	}
	for _, tc := range cases {
		if got, _ := classifyObservationFailure(tc.ctx, tc.err, now); got != tc.want {
			t.Errorf("%s: class %d, want %d", tc.name, got, tc.want)
		}
	}
}

func TestFactoryTransientBackoffIsBounded(t *testing.T) {
	want := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 2 * time.Minute, 2 * time.Minute}
	for n, w := range want {
		if got := factoryTransientBackoff(n + 1); got != w {
			t.Fatalf("attempt %d waits %s, want %s", n+1, got, w)
		}
	}
	// A failing item is not asked again until its backoff passes.
	x := newResilienceFixture(t, failFor(&forgeAPIError{statusCode: 502}))
	resilienceItem(t, x.s, "plan", nil)
	x.tick(t)
	x.clock.advance(10 * time.Second)
	x.tick(t)
	if calls := x.f.observed(); calls != 1 {
		t.Fatalf("%d observations inside the backoff, want 1", calls)
	}
	x.clock.advance(factoryTransientBackoffMin)
	x.tick(t)
	if calls := x.f.observed(); calls != 2 {
		t.Fatalf("%d observations after the backoff, want 2", calls)
	}
}

func TestFactoryTickObservesAnItemOnce(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		o := resilienceGoodObservation(it)
		o.CI = nil // no run reported yet: the item waits and nothing is dispatched
		return o, nil
	})
	resilienceItem(t, x.s, "plan", nil)
	x.tick(t)
	if calls := x.f.observed(); calls != 1 {
		t.Fatalf("one tick observed the item %d times, want 1 (the closure pass and the scheduler share a read)", calls)
	}
	// Each tick reads it again: the share is within a tick, not across.
	x.clock.advance(15 * time.Second)
	x.tick(t)
	if calls := x.f.observed(); calls != 2 {
		t.Fatalf("%d observations over two ticks, want 2", calls)
	}
}

// The closure pass still sees a closed pull request through the shared read.
// The item is a run that is still going, so the merge it reads is the person's
// to decide about rather than a closure (factoryClosureModeOf): what the shared
// read has to prove is that the pass noticed it at all.
func TestFactoryTickStillNoticesAClosedPullRequest(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		o := resilienceGoodObservation(it)
		p := *o.PR
		p.State = "merged"
		o.PR = &p
		return o, nil
	})
	i := resilienceItem(t, x.s, "plan", nil)
	x.tick(t)
	got := x.item(t, i.ID)
	if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "delivery_decision" {
		t.Fatalf("a merged pull request left the item %s with decision %+v, want the delivery question", got.State, got.Decision)
	}
	if calls := x.f.observed(); calls != 1 {
		t.Fatalf("%d observations, want 1", calls)
	}
}

func TestFactoryWaitingItemIsObservedOnTheSlowCadence(t *testing.T) {
	merged := false
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		o := resilienceGoodObservation(it)
		if merged {
			p := *o.PR
			p.State = "closed"
			o.PR = &p
		}
		return o, nil
	})
	i := resilienceItem(t, x.s, "plan", func(dst *FactoryItem) {
		factoryDecision(dst, "recovery", "decide", time.Now())
	})
	x.tick(t)
	if calls := x.f.observed(); calls != 1 {
		t.Fatalf("first tick observed %d times, want 1", calls)
	}
	// The ordinary pace is 15s; for an item that waits on a person that is
	// four ticks a minute of nothing.
	for n := 0; n < 19; n++ {
		x.clock.advance(15 * time.Second)
		x.tick(t)
	}
	if calls := x.f.observed(); calls != 1 {
		t.Fatalf("a waiting item was observed %d times in under five minutes, want 1", calls)
	}
	// Its pull request closing is still noticed, on the slow cadence.
	merged = true
	x.clock.advance(15 * time.Second)
	x.tick(t)
	if calls := x.f.observed(); calls != 2 {
		t.Fatalf("a waiting item was not observed after the slow interval: %d", calls)
	}
	if got := x.item(t, i.ID); got.State != "closed" && got.State != "stopping" {
		t.Fatalf("the closure of a waiting item's pull request was missed: %s", got.State)
	}
}

// An item waiting on a person whose worker is still live is not on the slow
// cadence: observing it is what parks the worker and gives back its lane.
func TestFactoryWaitingItemWithALiveWorkerIsObservedAtTheOrdinaryPace(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		o := resilienceGoodObservation(it)
		o.RuntimeKnown = false // the worker cannot be shown idle, so it stays live
		return o, nil
	})
	resilienceItem(t, x.s, "plan", func(dst *FactoryItem) {
		dst.Workers[0].Parked = false
		factoryDecision(dst, "recovery", "decide", time.Now())
	})
	x.tick(t)
	x.clock.advance(15 * time.Second)
	x.tick(t)
	if calls := x.f.observed(); calls < 2 {
		t.Fatalf("a waiting item with a live worker was observed %d times over two ticks", calls)
	}
}

// The ready monitor and the tick both watch a ready item; the monitor stands
// aside for a read the tick just made.
func TestFactoryReadyMonitorSkipsAnItemTheTickJustObserved(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) { return resilienceGoodObservation(it), nil })
	resilienceItem(t, x.s, "plan", func(dst *FactoryItem) {
		dst.State = "ready"
		dst.PRs[0].Draft = false
		dst.Effects = []FactoryEffect{{ID: "ready", Kind: "set_ready", Status: "completed", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "ready", Confirmed: true}}}
	})
	x.tick(t)
	before := x.f.observed()
	x.c.monitorReadyOnce(context.Background())
	if after := x.f.observed(); after != before {
		t.Fatalf("the monitor read an item the tick had just read: %d -> %d", before, after)
	}
	x.clock.advance(15 * time.Second)
	x.c.monitorReadyOnce(context.Background())
	if after := x.f.observed(); after != before+1 {
		t.Fatalf("the monitor did not read the item after the interval: %d -> %d", before, after)
	}
}

// A transient failure must not send a ready item back to draft.
func TestFactoryReadyMonitorKeepsAReadyItemThroughATransientFailure(t *testing.T) {
	cause := &forgeAPIError{statusCode: 502}
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		p := it.PRs[0]
		return FactoryObservation{PR: &p, Error: cause.Error(), ErrorCause: cause}, cause
	})
	i := resilienceItem(t, x.s, "plan", func(dst *FactoryItem) {
		dst.State = "ready"
		dst.PRs[0].Draft = false
	})
	x.c.monitorReadyOnce(context.Background())
	if got := x.item(t, i.ID); got.State != "ready" || got.Version != i.Version {
		t.Fatalf("a 502 revoked readiness: %+v", got.Effects)
	}
}

// readyResilienceItem is an item whose pull request is ready: the state a
// ready read failure must leave in place.
func readyResilienceItem(t *testing.T, s *FactoryStore, request string) FactoryItem {
	t.Helper()
	return resilienceItem(t, s, request, func(dst *FactoryItem) {
		dst.State = "ready"
		dst.PRs[0].Draft = false
		dst.Effects = []FactoryEffect{{ID: "ready", Kind: "set_ready", Status: "completed", ApprovalRevision: 1, Outcome: &FactoryOutcome{EffectID: "ready", Confirmed: true}}}
	})
}

func itemHasEffectKind(i FactoryItem, kind string) bool {
	for _, e := range i.Effects {
		if e.Kind == kind {
			return true
		}
	}
	return false
}

// A ready item waits out a read failure the factory cannot sort, through the
// tick and through the ready monitor alike: neither drafts the pull request.
func TestFactoryReadyItemWaitsOutAnUnclearReadFailure(t *testing.T) {
	unclear := errors.New("git ls-remote: exit status 128")
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: unclear.Error(), ErrorCause: unclear}, nil
	})
	i := readyResilienceItem(t, x.s, "plan")
	x.tick(t)
	got := x.item(t, i.ID)
	if got.State != "ready" || got.Decision != nil || got.Version != i.Version || itemHasEffectKind(got, "set_draft") {
		t.Fatalf("a tick's unclear failure moved a ready item: state=%s decision=%+v version %d -> %d effects=%+v", got.State, got.Decision, i.Version, got.Version, got.Effects)
	}
	x.clock.advance(2 * time.Minute)
	x.c.monitorReadyOnce(context.Background())
	got = x.item(t, i.ID)
	if got.State != "ready" || got.Decision != nil || got.Version != i.Version || itemHasEffectKind(got, "set_draft") {
		t.Fatalf("the ready monitor's unclear failure moved a ready item: state=%s decision=%+v version %d -> %d effects=%+v", got.State, got.Decision, i.Version, got.Version, got.Effects)
	}
}

func TestFactoryReadyItemAsksOnceAnUnclearFailurePersists(t *testing.T) {
	unclear := errors.New("git ls-remote: exit status 128")
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: unclear.Error(), ErrorCause: unclear}, nil
	})
	i := readyResilienceItem(t, x.s, "plan")
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision != nil {
		t.Fatalf("the first unclear failure raised %+v", got.Decision)
	}
	x.clock.advance(factoryTransientWindow - time.Minute)
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision != nil {
		t.Fatalf("an unclear failure inside the window raised %+v", got.Decision)
	}
	x.clock.advance(2 * time.Minute)
	x.tick(t)
	raised := x.item(t, i.ID)
	if raised.Decision == nil || raised.Decision.Kind != "ci_unavailable" || !factoryTransientDecision(raised.Decision) {
		t.Fatalf("a sustained unclear failure raised %+v", raised.Decision)
	}
	if itemHasEffectKind(raised, "set_draft") {
		t.Fatalf("a sustained unclear failure drafted the ready pull request: %+v", raised.Effects)
	}
	// A read that succeeds clears the question and leaves the pull request
	// ready.
	x.f.setScript(func(_ int, it FactoryItem) (FactoryObservation, error) { return resilienceGoodObservation(it), nil })
	x.clock.advance(factoryTransientBackoffMax)
	x.tick(t)
	got := x.item(t, i.ID)
	if got.Decision != nil {
		t.Fatalf("the transient decision did not clear: %+v", got.Decision)
	}
	if itemHasEffectKind(got, "set_draft") {
		t.Fatalf("clearing drafted the ready pull request: %+v", got.Effects)
	}
	if got.State != "ready" {
		t.Fatalf("the item is %q after the read succeeded, want ready", got.State)
	}
}

func TestFactoryReadyItemStillActsOnARefusal(t *testing.T) {
	fae := &forgeAPIError{statusCode: 404, message: "Not Found"}
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: fae.Error(), ErrorCause: fae}, nil
	})
	i := readyResilienceItem(t, x.s, "plan")
	x.tick(t)
	got := x.item(t, i.ID)
	if got.State == "ready" || !itemHasEffectKind(got, "set_draft") {
		t.Fatalf("a refused read did not return a ready item to draft: state=%s effects=%+v", got.State, got.Effects)
	}
}

func TestFactoryReadyItemStillActsOnChangedChecks(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		o := resilienceGoodObservation(it)
		o.CI = &FactoryCI{HeadSHA: o.PR.HeadSHA, Complete: true, Checks: []FactoryCheck{{Key: FactoryCheckKey{Kind: "check_run", Name: "build", AppID: 1}, SHA: o.PR.HeadSHA, Status: "completed", Conclusion: "failure"}}}
		return o, nil
	})
	i := readyResilienceItem(t, x.s, "plan")
	x.tick(t)
	got := x.item(t, i.ID)
	if got.State == "ready" || !itemHasEffectKind(got, "set_draft") {
		t.Fatalf("failed checks did not return a ready item to draft: state=%s effects=%+v", got.State, got.Effects)
	}
}

// loopFailEffects makes a scheduler pass fail for one item and works for the
// others.
func TestFactoryRunSurvivesATickErrorAndKeepsScheduling(t *testing.T) {
	s, err := OpenFactoryStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	f := &loopEffects{store: s, observation: FactoryObservation{}}
	c := NewFactoryController(s, f, time.Now)
	c.after = func(time.Duration) <-chan time.Time { return time.After(time.Millisecond) }
	c.admitAfterRecovery()

	// An item whose journal cannot be advanced: the derivation refuses it.
	bad := resilienceItem(t, s, "bad", func(dst *FactoryItem) {
		dst.Effects = []FactoryEffect{{ID: "odd", Kind: "never-heard-of-it", Status: "completed"}}
	})
	good := blockedFactoryItem(t, s, "good-1")

	if err := c.tick(context.Background()); err == nil || !strings.Contains(err.Error(), bad.ID) {
		t.Fatalf("the tick did not report the item it could not advance: %v", err)
	}
	// ...but the item behind it was scheduled in that same tick.
	waitForEffectDispatched(t, s, good.ID)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	select {
	case err := <-done:
		t.Fatalf("Run ended on a tick error: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	// A later item is still scheduled by the running loop.
	later := blockedFactoryItem(t, s, "good-2")
	c.Wake()
	waitForEffectDispatched(t, s, later.ID)
	select {
	case err := <-done:
		t.Fatalf("Run ended: %v", err)
	default:
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Run returned %v on cancel", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return on cancel")
	}
}

func waitForEffectDispatched(t *testing.T, s *FactoryStore, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := s.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Effects) > 0 && got.Effects[len(got.Effects)-1].Status != "prepared" {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("item %s was never scheduled: %+v", id, got.Effects)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestFactoryTickErrorBackoffIsBounded(t *testing.T) {
	want := []time.Duration{5 * time.Second, 10 * time.Second, 20 * time.Second, 40 * time.Second, time.Minute, time.Minute}
	for n, w := range want {
		if got := factoryTickErrorBackoff(n + 1); got != w {
			t.Fatalf("failure %d waits %s, want %s", n+1, got, w)
		}
	}
}

// queuedResilienceItem is an approved item that has not started: queued, with
// no base, workers, pull requests, rounds or effects.
func queuedResilienceItem(t *testing.T, s *FactoryStore, request string) FactoryItem {
	t.Helper()
	return resilienceItem(t, s, request, func(dst *FactoryItem) {
		dst.State = "queued"
		dst.BaseSHA = ""
		dst.Workers = nil
		dst.PRs = nil
		dst.Rounds = nil
		dst.Effects = nil
	})
}

func TestFactoryQueuedItemAsksWhenTheForgeRefusesTheRepository(t *testing.T) {
	for _, status := range []int{401, 403, 404} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			fae := &forgeAPIError{statusCode: status, message: "denied"}
			x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
				return FactoryObservation{Error: fae.Error(), ErrorCause: fae}, nil
			})
			i := queuedResilienceItem(t, x.s, "plan")
			x.tick(t)
			got := x.item(t, i.ID)
			if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "ci_unavailable" {
				t.Fatalf("%d left the item %s with decision %+v", status, got.State, got.Decision)
			}
			if !strings.HasPrefix(got.Decision.Reason, factoryRepositoryUnreadablePrefix) || !strings.Contains(got.Decision.Reason, fae.Error()) {
				t.Fatalf("%d raised reason %q", status, got.Decision.Reason)
			}
		})
	}
}

func TestFactoryQueuedItemAsksOnceForARefusedRepository(t *testing.T) {
	fae := &forgeAPIError{statusCode: 404, message: "Not Found"}
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: fae.Error(), ErrorCause: fae}, nil
	})
	i := queuedResilienceItem(t, x.s, "plan")
	x.tick(t)
	raised := x.item(t, i.ID)
	if raised.Decision == nil {
		t.Fatal("the first refused read asked nothing")
	}
	for n := 0; n < 3; n++ {
		x.clock.advance(factoryWaitingObserveEvery)
		x.tick(t)
	}
	if again := x.item(t, i.ID); again.Version != raised.Version || again.Decision == nil || again.Decision.ID != raised.Decision.ID {
		t.Fatalf("a repeated refusal rewrote the question: version %d -> %d, decision %+v", raised.Version, again.Version, again.Decision)
	}
}

func TestFactoryQueuedItemAsksWhenTheTargetBranchIsMissing(t *testing.T) {
	x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{BaseMissing: true}, nil
	})
	i := queuedResilienceItem(t, x.s, "plan")
	x.tick(t)
	got := x.item(t, i.ID)
	if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "ci_unavailable" {
		t.Fatalf("a missing branch left the item %s with decision %+v", got.State, got.Decision)
	}
	if !strings.HasPrefix(got.Decision.Reason, factoryRepositoryUnreadablePrefix) || !strings.Contains(got.Decision.Reason, "main") {
		t.Fatalf("the reason does not name the branch: %q", got.Decision.Reason)
	}
}

// A journal written by the previous build can hold a not-started item in
// `checking` (an old transient clear) or `repairing` (an old retry). It still
// needs its base read, so a missing branch asks for it as for a queued one.
func TestFactoryNotStartedItemOutsideTheQueueAsksWhenTheTargetBranchIsMissing(t *testing.T) {
	for _, state := range []string{"checking", "repairing"} {
		t.Run(state, func(t *testing.T) {
			x := newResilienceFixture(t, func(_ int, it FactoryItem) (FactoryObservation, error) {
				return FactoryObservation{BaseMissing: true}, nil
			})
			i := queuedResilienceItem(t, x.s, "plan")
			if _, err := x.s.Update(i.ID, "legacy_state", i.Version, json.RawMessage(`{"fixture":true}`), func(dst *FactoryItem) error {
				dst.State = state
				return nil
			}, x.clock.now()); err != nil {
				t.Fatalf("place the item in %s: %v", state, err)
			}
			x.tick(t)
			got := x.item(t, i.ID)
			if got.State != "needs_input" || got.Decision == nil || got.Decision.Kind != "ci_unavailable" {
				t.Fatalf("a missing branch left a %s item %s with decision %+v", state, got.State, got.Decision)
			}
			if !strings.HasPrefix(got.Decision.Reason, factoryRepositoryUnreadablePrefix) || !strings.Contains(got.Decision.Reason, "main") {
				t.Fatalf("the reason does not name the branch: %q", got.Decision.Reason)
			}
		})
	}
}

func TestFactoryQueuedItemWaitsOutAnUnclearReadFailure(t *testing.T) {
	unclear := errors.New("git ls-remote: exit status 128")
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: unclear.Error(), ErrorCause: unclear}, nil
	})
	i := queuedResilienceItem(t, x.s, "plan")
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision != nil {
		t.Fatalf("the first unclear failure raised %+v", got.Decision)
	}
	x.clock.advance(factoryTransientWindow - time.Minute)
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision != nil {
		t.Fatalf("an unclear failure inside the window raised %+v", got.Decision)
	}
	x.clock.advance(2 * time.Minute)
	x.tick(t)
	raised := x.item(t, i.ID)
	if raised.Decision == nil || raised.Decision.Kind != "ci_unavailable" || !factoryTransientDecision(raised.Decision) {
		t.Fatalf("a sustained unclear failure raised %+v", raised.Decision)
	}
}

func TestFactoryHeldQueuedItemAsksNothing(t *testing.T) {
	fae := &forgeAPIError{statusCode: 404, message: "Not Found"}
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: fae.Error(), ErrorCause: fae}, nil
	})
	i := queuedResilienceItem(t, x.s, "plan")
	i, err := x.s.Update(i.ID, "hold", i.Version, json.RawMessage(`{"fixture":true}`), func(dst *FactoryItem) error {
		dst.Hold = heldFact()
		return nil
	}, x.clock.now())
	if err != nil {
		t.Fatal(err)
	}
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision != nil || got.Version != i.Version {
		t.Fatalf("a held item asked %+v (version %d -> %d)", got.Decision, i.Version, got.Version)
	}
}

func TestFactoryQueuedItemWithNoBaseAndNoFailureStaysQueued(t *testing.T) {
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{}, nil
	})
	i := queuedResilienceItem(t, x.s, "plan")
	x.tick(t)
	if got := x.item(t, i.ID); got.Decision != nil || got.State != "queued" || got.Version != i.Version {
		t.Fatalf("an empty observation changed the item: state=%s decision=%+v version %d -> %d", got.State, got.Decision, i.Version, got.Version)
	}
}

func TestFactoryUnreadableRepositoryClearsWhenTheBaseIsRead(t *testing.T) {
	fae := &forgeAPIError{statusCode: 404, message: "Not Found"}
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: fae.Error(), ErrorCause: fae}, nil
	})
	i := queuedResilienceItem(t, x.s, "plan")
	x.tick(t)
	raised := x.item(t, i.ID)
	if raised.Decision == nil || !factoryRepositoryUnreadable(raised.Decision) {
		t.Fatalf("the refused read raised %+v", raised.Decision)
	}
	x.f.setScript(func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{BaseSHA: "base-sha"}, nil
	})
	x.clock.advance(factoryWaitingObserveEvery + time.Minute)
	x.tick(t)
	got := x.item(t, i.ID)
	if got.Decision != nil {
		t.Fatalf("a successful base read kept the question: %+v", got.Decision)
	}
	if got.BaseSHA != "base-sha" {
		t.Fatalf("the item's base is %q, want base-sha", got.BaseSHA)
	}
	if !itemHasEvent(got, "ci_unavailable_cleared") {
		t.Fatalf("clearing left no history: %+v", got.History)
	}
	if len(got.Effects) == 0 || got.Effects[len(got.Effects)-1].Kind != "spawn" {
		t.Fatalf("the item did not go on to its first spawn: %+v", got.Effects)
	}
}

func TestFactoryUnreadableRepositoryStaysWhileTheReadFails(t *testing.T) {
	fae := &forgeAPIError{statusCode: 404, message: "Not Found"}
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: fae.Error(), ErrorCause: fae}, nil
	})
	i := queuedResilienceItem(t, x.s, "plan")
	x.tick(t)
	raised := x.item(t, i.ID)
	x.clock.advance(factoryWaitingObserveEvery + time.Minute)
	x.tick(t)
	again := x.item(t, i.ID)
	if again.Decision == nil || again.Decision.ID != raised.Decision.ID || again.Version != raised.Version {
		t.Fatalf("a repeated refusal changed the question: %+v (version %d -> %d)", again.Decision, raised.Version, again.Version)
	}
}

func TestFactoryTransientStartFailureReturnsToTheQueue(t *testing.T) {
	unclear := errors.New("git ls-remote: exit status 128")
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: unclear.Error(), ErrorCause: unclear}, nil
	})
	i := queuedResilienceItem(t, x.s, "plan")
	x.tick(t)
	x.clock.advance(factoryTransientWindow - time.Minute)
	x.tick(t)
	x.clock.advance(2 * time.Minute)
	x.tick(t)
	raised := x.item(t, i.ID)
	if raised.Decision == nil || !factoryTransientDecision(raised.Decision) {
		t.Fatalf("the outage raised %+v", raised.Decision)
	}
	x.f.setScript(func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{BaseSHA: "base-sha"}, nil
	})
	x.clock.advance(factoryTransientBackoffMax)
	x.tick(t)
	got := x.item(t, i.ID)
	if got.Decision != nil {
		t.Fatalf("the transient decision did not clear: %+v", got.Decision)
	}
	if !itemHasEvent(got, "ci_unavailable_cleared") {
		t.Fatalf("clearing left no history: %+v", got.History)
	}
	if got.BaseSHA != "base-sha" {
		t.Fatalf("the item's base is %q, want base-sha", got.BaseSHA)
	}
	if len(got.Effects) == 0 || got.Effects[len(got.Effects)-1].Kind != "spawn" {
		t.Fatalf("the item did not go on to its first spawn: %+v", got.Effects)
	}
}

func TestFactoryRetryBeforeStartReturnsToTheQueue(t *testing.T) {
	fae := &forgeAPIError{statusCode: 404, message: "Not Found"}
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{Error: fae.Error(), ErrorCause: fae}, nil
	})
	i := queuedResilienceItem(t, x.s, "plan")
	x.tick(t)
	raised := x.item(t, i.ID)
	if raised.Decision == nil {
		t.Fatal("the refused read asked nothing")
	}
	retried, err := x.c.Command(context.Background(), i.ID, FactoryCommand{
		Kind: "retry", RequestID: "retry", ExpectedVersion: raised.Version,
		DecisionID: raised.Decision.ID, Reason: "try again",
	})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if retried.State != "queued" || retried.Decision != nil {
		t.Fatalf("a retry before start left the item %s with decision %+v, want queued", retried.State, retried.Decision)
	}
	if len(retried.Effects) != 0 {
		t.Fatalf("a retry before start prepared an effect: %+v", retried.Effects)
	}
	x.f.setScript(func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{BaseMissing: true}, nil
	})
	x.clock.advance(factoryWaitingObserveEvery + time.Minute)
	x.tick(t)
	got := x.item(t, i.ID)
	if len(got.Effects) != 0 {
		t.Fatalf("a spawn was prepared before a base was read: %+v", got.Effects)
	}
	if got.Decision == nil || !factoryRepositoryUnreadable(got.Decision) {
		t.Fatalf("the missing branch did not ask again: %+v", got.Decision)
	}
}

func TestFactoryRetryAfterStartStillRepairs(t *testing.T) {
	x := newResilienceFixture(t, func(int, FactoryItem) (FactoryObservation, error) {
		return FactoryObservation{}, nil
	})
	i := resilienceItem(t, x.s, "plan", func(dst *FactoryItem) {
		factoryDecision(dst, "worker_failed", "the worker failed", time.Now())
	})
	stopped := x.item(t, i.ID)
	if stopped.Decision == nil {
		t.Fatal("the fixture has no decision")
	}
	retried, err := x.c.Command(context.Background(), i.ID, FactoryCommand{
		Kind: "retry", RequestID: "retry", ExpectedVersion: stopped.Version,
		DecisionID: stopped.Decision.ID, Reason: "try again",
	})
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	if retried.State != "repairing" {
		t.Fatalf("a retry after start left the item %s, want repairing", retried.State)
	}
}
