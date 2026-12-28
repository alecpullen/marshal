package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// A model provider's limit is not an uncertain outcome.
//
// A worker's turn runs on a model provider. When the provider stops answering
// because the account has reached a rate, usage or quota limit, the agent ends
// the turn and answers the prompt with the provider's HTTP error: the turn is
// over, and it did nothing beyond what the worker had already committed. That
// is not a turn whose outcome nobody knows, and it is not a question for a
// person: every item running on that provider fails the same way, and the cure
// is time. So the factory pauses the provider, not the item. The turn is
// recorded as stopped by the limit, the worker is parked so the item gives its
// lane and agent slot back while it waits, and when the pause ends the worker
// is resumed into the same step (factorySettleProviderLimited).
//
// The bridge cannot import the agent's typed provider error (web/ is standard
// library only), and the agent's session/prompt answers a failed turn with a
// bare JSON-RPC server error whose message is the typed error's rendering:
//
//	server error: turn failed: provider "<name>" returned HTTP <status>: <body>
//
// (internal/acp/turn.go, internal/llm/provider.ProviderError). The
// classification reads that rendering and nothing looser: the JSON-RPC error
// must be the agent's own answer (code -32000), the message must name the
// failed turn and the provider, and the status must be 429 or the body must
// name a rate, usage or quota limit. A transport break, a crash or any other
// failure carries none of that, and stays on the uncertain path.
//
// A provider that reports its limit inside the response (an SSE error chunk,
// an error object in a 200 body) has no HTTP status; the agent renders that as
//
//	server error: turn failed: provider "<name>" returned stream error (code "<code>", type "<type>"): <message>
//
// (provider.StreamError), and it is a limit when the code, type or message
// names a rate, usage or quota limit or says the model is at capacity or
// overloaded. Older agents dropped the provider's name and answered a bare
// "turn failed: <message>"; that is read only for the same phrases, and the
// provider is then taken from the item's implementer route, never guessed.
const (
	// factoryProviderPauseMin is the first pause a provider limit asks for
	// when the provider names no time: long enough that a burst of turns does
	// not hammer a provider that has just said no, short enough that a brief
	// rate limit costs little.
	factoryProviderPauseMin = 5 * time.Minute
	// factoryProviderPauseMax caps the pause. A usage limit that resets on a
	// longer window is looked at again every hour, which costs one turn.
	factoryProviderPauseMax = time.Hour
	// factoryProviderRetryAfterMin is the shortest pause a Retry-After the
	// provider names is held to, so a "retry after 1 second" does not turn
	// every worker's park into an immediate resume.
	factoryProviderRetryAfterMin = 30 * time.Second
	// factoryAgentPauseSlack is how long after an external agent's reset time
	// the pause on its account lifts: it can run again a moment after the time
	// it named.
	factoryAgentPauseSlack = time.Minute
	// factoryAgentPauseMax bounds an external agent's pause. The account's own
	// reset time is honoured even when it is days away, but never beyond eight
	// days from now.
	factoryAgentPauseMax = 8 * 24 * time.Hour
	// factoryEventProviderLimited is the history kind a worker turn the
	// provider's limit stopped is journalled under.
	factoryEventProviderLimited = "provider_limited"
	// factoryEventProviderLimitSettled is the history kind of an older
	// journal's uncertain turn that recovery recognised as a provider limit.
	factoryEventProviderLimitSettled = "provider_limit_settled"
)

// factoryProviderTurnFailure matches the agent's rendering of a turn its
// provider refused: the provider's name, the HTTP status and the body.
var factoryProviderTurnFailure = regexp.MustCompile(`(?s)turn failed: provider "([^"\s]+)" returned HTTP (\d{3}): ?(.*)`)

// factoryProviderStreamFailure matches the rendering of a provider's in-stream
// error (internal/llm/provider.StreamError): an SSE error chunk or an error
// object in a 200 body, which has no HTTP status. The parenthesised code and
// type are optional.
var factoryProviderStreamFailure = regexp.MustCompile(`(?s)turn failed: provider "([^"\s]+)" returned stream error(?: \(([^)]*)\))?: ?(.*)`)

// factoryBareTurnFailure matches a turn failure that names no provider: the
// rendering older agents gave an in-stream provider error, which dropped the
// provider's name.
var factoryBareTurnFailure = regexp.MustCompile(`(?s)turn failed: ?(.*)`)

// factoryProviderCapacityMarkers are the phrases of a provider that is full
// rather than limiting an account: matched in an in-stream error, in the bare
// legacy form, and in the body of an HTTP error that is not a 429.
var factoryProviderCapacityMarkers = []string{
	"at capacity",
	"over capacity",
	"overloaded",
	"temporarily unavailable",
	"server busy",
	"server_busy",
}

// factoryProviderLimitMarkers are the phrases a provider's body uses for a
// limit when it is not sent as a 429.
var factoryProviderLimitMarkers = []string{
	"rate limit",
	"rate_limit",
	"ratelimit",
	"usage limit",
	"usage_limit",
	"quota",
	"too many requests",
}

// factoryProviderRetryAfter reads a wait a provider's body names: a
// retry_after / Retry-After number of seconds, or "try again in 30s" / "in 5m".
var (
	factoryProviderRetryAfterField = regexp.MustCompile(`(?i)retry[-_ ]?after["'\s:=]*(\d+(?:\.\d+)?)`)
	factoryProviderTryAgainIn      = regexp.MustCompile(`(?i)try again in (\d+(?:\.\d+)?)\s*(ms|s|sec|secs|seconds?|m|min|mins|minutes?|h|hours?)\b`)
)

// FactoryProviderLimitedError is a worker turn the model provider's limit
// ended. The turn is over and nothing is in doubt; the provider is paused.
type FactoryProviderLimitedError struct {
	// Provider is the provider the agent named.
	Provider string
	// RetryAfter is the wait the provider named, or zero when it named none.
	RetryAfter time.Duration
	// Until is when an external agent's account can run again, or zero. It is
	// the account's own time, so it is not held to factoryProviderPauseMax.
	Until time.Time
	// Cause is the error the turn answered with.
	Cause error
}

// factoryAgentProvider is the name an external agent is paused under:
// "agent:claude", or "agent:claude/opus" for one model of it. No provider's
// configured name holds a colon.
func factoryAgentProvider(agent, model string) string {
	if model == "" {
		return "agent:" + agent
	}
	return "agent:" + agent + "/" + model
}

// factoryRoutePauses are the names a pause of any of which stops the role's
// route: its provider, or its agent and its agent's model, and for Antigravity
// also the model's own quota group.
func factoryRoutePauses(i FactoryItem, role string) []string {
	if len(i.Approvals) == 0 {
		return nil
	}
	route := factoryUnsetRoute(factoryApprovedRoute(i.Approvals[len(i.Approvals)-1].Config, role))
	if len(route) == 0 {
		return nil
	}
	if agent, ok := factoryAgentRouteOf(route); ok {
		pauses := []string{factoryAgentProvider(agent.Agent, "")}
		if model := agent.Options["model"]; model != "" {
			pauses = append(pauses, factoryAgentProvider(agent.Agent, model))
			if group := factoryAgentGroupPauseName(agent.Agent, model); group != "" {
				pauses = append(pauses, group)
			}
		}
		return pauses
	}
	if provider := factoryRouteProvider(i, role); provider != "" {
		return []string{provider}
	}
	return nil
}

// factoryRouteModel is the model part of the item's latest approval route for
// role, or "" when the route names none.
func factoryRouteModel(i FactoryItem, role string) string {
	if len(i.Approvals) == 0 {
		return ""
	}
	route := factoryUnsetRoute(factoryApprovedRoute(i.Approvals[len(i.Approvals)-1].Config, role))
	if len(route) == 0 {
		return ""
	}
	var read factoryRouteRead
	if err := json.Unmarshal(route, &read); err != nil {
		return ""
	}
	_, model, ok := parseBridgeModelRef(read.Model)
	if !ok {
		return ""
	}
	return model
}

func (e *FactoryProviderLimitedError) Error() string {
	return fmt.Sprintf("provider %q limited the worker turn: %v", e.Provider, e.Cause)
}

func (e *FactoryProviderLimitedError) Unwrap() error { return e.Cause }

// factoryProviderLimitOf classifies a worker turn's error, and is nil for any
// error that is not the agent's answer that its provider limited the turn.
func factoryProviderLimitOf(err error) *FactoryProviderLimitedError {
	if err == nil {
		return nil
	}
	var limited *FactoryProviderLimitedError
	if errors.As(err, &limited) {
		return limited
	}
	// An external agent reports its account's or service's limit in structured
	// data rather than in the wording of its message: the turn failure is a
	// -32000 whose data holds {"agentLimit": …}.
	var child *childError
	if errors.As(err, &child) && child.Code == -32000 && len(child.Data) > 0 {
		var data struct {
			AgentLimit *struct {
				Agent    string          `json:"agent"`
				Model    string          `json:"model"`
				ResetsAt json.RawMessage `json:"resetsAt"`
			} `json:"agentLimit"`
		}
		if json.Unmarshal(child.Data, &data) == nil && data.AgentLimit != nil && data.AgentLimit.Agent != "" {
			var until time.Time
			if len(data.AgentLimit.ResetsAt) > 0 {
				var raw string
				if json.Unmarshal(data.AgentLimit.ResetsAt, &raw) == nil {
					if at, err := time.Parse(time.RFC3339, raw); err == nil {
						until = at
					}
				}
			}
			return &FactoryProviderLimitedError{
				Provider: factoryAgentProvider(data.AgentLimit.Agent, data.AgentLimit.Model),
				Until:    until,
				Cause:    err,
			}
		}
	}
	var rpc *rpcError
	if !errors.As(err, &rpc) || rpc.Code != -32000 {
		return nil
	}
	provider, retryAfter, ok := factoryProviderLimitText(rpc.Message)
	if !ok {
		return nil
	}
	return &FactoryProviderLimitedError{Provider: provider, RetryAfter: retryAfter, Cause: err}
}

// factoryProviderLimitText reads the agent's turn-failure message: the
// provider and any wait it named, and whether the failure is a limit.
//
// A bare "turn failed: ..." that names no provider is read only when it says
// the model is at capacity or limiting the caller; the provider it returns is
// then empty, and the caller derives it from the item's route
// (factoryResolveProviderLimit) rather than guessing.
func factoryProviderLimitText(message string) (string, time.Duration, bool) {
	if m := factoryProviderStreamFailure.FindStringSubmatch(message); m != nil {
		text := strings.ToLower(m[2] + " " + m[3])
		if factoryHasMarker(text, factoryProviderLimitMarkers) || factoryHasMarker(text, factoryProviderCapacityMarkers) {
			return m[1], factoryProviderRetryAfterIn(m[3]), true
		}
		return "", 0, false
	}
	m := factoryProviderTurnFailure.FindStringSubmatch(message)
	if m == nil {
		if b := factoryBareTurnFailure.FindStringSubmatch(message); b != nil && !strings.Contains(b[1], "provider \"") {
			text := strings.ToLower(b[1])
			if factoryHasMarker(text, factoryProviderLimitMarkers) || factoryHasMarker(text, factoryProviderCapacityMarkers) {
				return "", factoryProviderRetryAfterIn(b[1]), true
			}
		}
		return "", 0, false
	}
	status, err := strconv.Atoi(m[2])
	if err != nil {
		return "", 0, false
	}
	body := strings.ToLower(m[3])
	limited := factoryProviderHTTPLimit(status, body)
	if !limited {
		return "", 0, false
	}
	return m[1], factoryProviderRetryAfterIn(m[3]), true
}

// factoryProviderHTTPLimit reports whether an HTTP status and body are a
// provider limit or capacity refusal: a 429, or a 4xx/5xx whose body names a
// rate, usage or quota limit, or a 5xx whose body says the provider is full.
// The report classification and the worker turn classification share this test
// so the two cannot disagree about the same status and body.
func factoryProviderHTTPLimit(status int, body string) bool {
	if status == 429 {
		return true
	}
	if status < 400 {
		return false
	}
	body = strings.ToLower(body)
	return factoryHasMarker(body, factoryProviderLimitMarkers) ||
		(status >= 500 && factoryHasMarker(body, factoryProviderCapacityMarkers))
}

// factoryProviderStreamLimit reports whether an in-stream error's code, type
// and message name a limit or capacity refusal.
func factoryProviderStreamLimit(codeType, message string) bool {
	text := strings.ToLower(codeType + " " + message)
	return factoryHasMarker(text, factoryProviderLimitMarkers) ||
		factoryHasMarker(text, factoryProviderCapacityMarkers)
}

// factoryHasMarker reports whether lowered text contains any marker.
func factoryHasMarker(text string, markers []string) bool {
	for _, marker := range markers {
		if strings.Contains(text, marker) {
			return true
		}
	}
	return false
}

// factoryResolveProviderLimit names the provider of a classified limit that
// the agent's message left unnamed, from the item's implementer route. A limit
// whose provider cannot be derived is not classified: the turn stays on the
// uncertain path rather than pausing a provider the factory guessed.
func factoryResolveProviderLimit(limited *FactoryProviderLimitedError, item FactoryItem) *FactoryProviderLimitedError {
	if limited == nil || limited.Provider != "" {
		return limited
	}
	provider := factoryRouteProvider(item, "implementer")
	if provider == "" {
		return nil
	}
	resolved := *limited
	resolved.Provider = provider
	return &resolved
}

// factoryProviderRetryAfterIn is the wait a provider's body names, or zero.
func factoryProviderRetryAfterIn(body string) time.Duration {
	if m := factoryProviderRetryAfterField.FindStringSubmatch(body); m != nil {
		if secs, err := strconv.ParseFloat(m[1], 64); err == nil && secs > 0 {
			return time.Duration(secs * float64(time.Second))
		}
	}
	if m := factoryProviderTryAgainIn.FindStringSubmatch(body); m != nil {
		n, err := strconv.ParseFloat(m[1], 64)
		if err != nil || n <= 0 {
			return 0
		}
		unit := strings.ToLower(m[2])
		switch {
		case unit == "ms":
			return time.Duration(n * float64(time.Millisecond))
		case strings.HasPrefix(unit, "s"):
			return time.Duration(n * float64(time.Second))
		case strings.HasPrefix(unit, "m"):
			return time.Duration(n * float64(time.Minute))
		case strings.HasPrefix(unit, "h"):
			return time.Duration(n * float64(time.Hour))
		}
	}
	return 0
}

// factoryLegacyProviderLimit reads an older journal's recovery event: the
// message a provider-limited turn was journalled uncertain with, which is
// ErrFactoryUncertain's text followed by the JSON-RPC error's rendering.
func factoryLegacyProviderLimit(message string) (string, bool) {
	const wire = "jsonrpc error -32000: "
	n := strings.Index(message, wire)
	if n < 0 {
		return "", false
	}
	provider, _, ok := factoryProviderLimitText(message[n+len(wire):])
	return provider, ok
}

// factoryProviderPause is one provider's pause, held in memory: a restart
// starts with no pause, and the first limited turn sets one again.
type factoryProviderPause struct {
	// until is when the pause lifts.
	until time.Time
	// strikes is how many pauses in a row the provider has asked for: a limit
	// that comes back as soon as a pause lifts doubles the next one.
	strikes int
	// reason is the provider's own words for the limit, as the turn failed.
	reason string
}

// factoryProviderBackoff is the pause after the nth limit in a row when the
// provider names no time: 5m, 10m, 20m, 40m, then every hour.
func factoryProviderBackoff(strikes int) time.Duration {
	if strikes < 1 {
		strikes = 1
	}
	d := float64(factoryProviderPauseMin) * math.Pow(2, float64(strikes-1))
	if d > float64(factoryProviderPauseMax) {
		return factoryProviderPauseMax
	}
	return time.Duration(d)
}

// pauseProvider records that the provider limited a turn of itemID's worker and
// returns when the pause lifts. A limit that arrives while the provider is
// already paused — a turn that was running when the first one failed — does not
// lengthen the backoff; only a limit after a pause lifted counts as another
// strike. A strike long after the last pause lifted starts the backoff over.
//
// A pause that starts while the provider's plan says which window is full and
// when it resets ends a minute after that reset, not at the guessed backoff
// (subscription usage design U6, plan 4 decision 1): the provider has already
// said when it will answer again, and asking it sooner only spends a turn on
// the same refusal.
func (c *FactoryController) pauseProvider(itemID string, limited *FactoryProviderLimitedError) (until time.Time) {
	now := c.now()
	// The reading is consulted before the observation lock: the holder is the
	// fleet's and is never asked for while obsMu is held.
	resetWait, haveReset := c.providerResetWait(limited.Provider, now)
	groupKey := factoryAntigravityGroupPauseFor(limited.Provider)
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	defer func() {
		if groupKey == "" {
			return
		}
		// A pause of one of Antigravity's models pauses every model of the
		// same quota group, and none of the other.
		g := c.obs.providers[groupKey]
		if g == nil || now.After(g.until.Add(factoryProviderPauseMax)) {
			g = &factoryProviderPause{}
			c.obs.providers[groupKey] = g
		}
		if until.After(g.until) {
			g.until = until
		}
		if g.strikes < 1 {
			g.strikes = 1
		}
		g.reason = factoryProviderReason(limited)
	}()
	if c.obs.providers == nil {
		c.obs.providers = map[string]*factoryProviderPause{}
	}
	if c.obs.providerItems == nil {
		c.obs.providerItems = map[string]string{}
	}
	c.obs.providerItems[itemID] = limited.Provider
	p := c.obs.providers[limited.Provider]
	if p == nil || now.After(p.until.Add(factoryProviderPauseMax)) {
		p = &factoryProviderPause{}
		c.obs.providers[limited.Provider] = p
	}
	p.reason = factoryProviderReason(limited)
	wait := time.Duration(0)
	if limited.RetryAfter > 0 {
		wait = min(max(limited.RetryAfter, factoryProviderRetryAfterMin), factoryProviderPauseMax)
	}
	if !limited.Until.IsZero() {
		// An external agent's account named when it can run again. The pause
		// ends a minute after that time, whether or not the agent is already
		// paused, but a pause is never shortened; the strikes count as usual.
		until := factoryAgentPauseUntil(limited.Until, now)
		if now.Before(p.until) {
			if until.After(p.until) {
				p.until = until
			}
			return p.until
		}
		p.strikes++
		p.until = until
		return p.until
	}
	if now.Before(p.until) {
		if wait > 0 && now.Add(wait).After(p.until) {
			p.until = now.Add(wait)
		}
		return p.until
	}
	p.strikes++
	if haveReset {
		// The plan's own reset outlasts both the guessed backoff and the wait
		// the provider named: it is the time the window comes back, and the
		// provider named it.
		p.until = resetWait
		return p.until
	}
	if wait == 0 {
		wait = factoryProviderBackoff(p.strikes)
	}
	p.until = now.Add(wait)
	return p.until
}

// factoryAgentPauseUntil is when an external agent's pause lifts: one minute
// after the reset it named, held to eight days from now.
func factoryAgentPauseUntil(reset time.Time, now time.Time) time.Time {
	until := reset.Add(factoryAgentPauseSlack)
	if limit := now.Add(factoryAgentPauseMax); until.After(limit) {
		until = limit
	}
	return until
}

// factoryProviderReason is the provider's sentence a pause reports: the body
// the turn failed with, clipped to a line.
func factoryProviderReason(limited *FactoryProviderLimitedError) string {
	text := limited.Cause.Error()
	if m := factoryProviderTurnFailure.FindStringSubmatch(text); m != nil {
		text = "HTTP " + m[2] + ": " + m[3]
	}
	// An external agent's sentence the agent itself wrote sits behind the
	// JSON-RPC and turn-failure rendering; the pause reports its own words.
	const agentPrefix = "jsonrpc error -32000: server error: turn failed: "
	if strings.HasPrefix(text, agentPrefix) {
		text = strings.TrimPrefix(text, agentPrefix)
	}
	text = strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	if len(text) > 300 {
		text = text[:300] + "…"
	}
	return text
}

// providerWait reports whether the item waits on a paused provider, and which
// and until when: its own worker's last turn was limited by a provider that is
// still paused, or — for a queued item that has not started — the provider its
// implementer's route names is paused, so starting it would only spawn a
// worker to wait. A pause that has lifted forgets the item, so a later pause
// of the same provider holds it only once its own turn is limited again.
func (c *FactoryController) providerWait(i FactoryItem) (string, time.Time, bool) {
	if c == nil {
		return "", time.Time{}, false
	}
	now := c.now()
	// The pool that waits is the one the item's next step draws from, not the
	// one its state or its last effect names: a reviewer park is followed by the
	// implementer's repair, not another review.
	if kind, role := c.factoryNextWorkerTurn(i); factoryPooledTurn(factoryProviderStepKind(kind, role)) {
		if routes := c.factoryWaitRoutes(i, factoryProviderStepKind(kind, role)); len(routes) > 0 {
			return c.poolProviderWait(routes, i, now)
		}
	}
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	if provider, ok := c.obs.providerItems[i.ID]; ok {
		if p := c.obs.providers[provider]; p != nil && now.Before(p.until) && !factoryLimitedWorkerMoved(i) {
			return provider, p.until, true
		}
		delete(c.obs.providerItems, i.ID)
	}
	if !factoryLaneStarted(i) {
		var provider string
		var until time.Time
		for _, name := range factoryRoutePauses(i, "implementer") {
			if p := c.obs.providers[name]; p != nil && now.Before(p.until) {
				if provider == "" || p.until.After(until) {
					provider, until = name, p.until
				}
			}
		}
		if provider != "" {
			return provider, until, true
		}
	}
	return "", time.Time{}, false
}

// factoryLimitedWorkerMoved reports whether the worker of the item's last step
// was started under a route the latest approval no longer names. The limit it
// met then says nothing about the worker that replaces it, so the item does not
// wait for that provider.
func factoryLimitedWorkerMoved(i FactoryItem) bool {
	last := factoryLastEffect(i)
	if last == nil {
		return false
	}
	if last.WorkerRole == "reviewer" {
		w := factoryWorker(i, "reviewer")
		return w != nil && w.ApprovalRevision > 0 && factoryReviewerRouteChanged(i, w.ApprovalRevision)
	}
	return factoryParkedOnAnOldRoute(i)
}

// poolProviderWait reports whether every route of the item's approved pool is
// unavailable, and for a timed pause the earliest lifting one: a pooled item
// fails over to a healthy overflow route instead of waiting on the paused one.
func (c *FactoryController) poolProviderWait(routes []FactoryProviderPoolRoute, item FactoryItem, now time.Time) (string, time.Time, bool) {
	paused := map[string]time.Time{}
	c.obsMu.Lock()
	for _, route := range routes {
		profile := factoryPoolRouteProfile(route)
		if profile == "" {
			continue
		}
		if until, held := c.poolRoutePausedLocked(route, now); held {
			paused[factoryPoolRouteCapacityKey(route)] = until
		}
	}
	c.obsMu.Unlock()
	settings := c.factoryHostSettings()
	tier := c.itemTier(item)
	var earliest time.Time
	provider := ""
	for _, route := range routes {
		profile := factoryPoolRouteProfile(route)
		if profile == "" {
			continue
		}
		key := factoryPoolRouteCapacityKey(route)
		if until, ok := paused[key]; ok {
			if provider == "" || until.Before(earliest) {
				provider, earliest = profile, until
			}
			continue
		}
		hold, stopped := c.providerStop(settings, profile, factoryPoolRouteModel(route), tier, now)
		if stopped {
			if provider == "" || (!hold.until.IsZero() && (earliest.IsZero() || hold.until.Before(earliest))) {
				provider, earliest = profile, hold.until
			}
			continue
		}
		return "", time.Time{}, false
	}
	if provider == "" {
		return "", time.Time{}, false
	}
	return provider, earliest, true
}

// factoryProviderHold reports whether the scheduler is holding the item back
// for a paused provider right now, and which and until when. It is providerWait
// read the way the scheduler acts on it: only a step the pause really holds
// counts. A prepared step that runs whatever the provider's state — a park,
// which gives the worker's lane back — is not held, a running turn is not
// waiting, and an item a decision or a stop owns is not the provider's.
func (c *FactoryController) factoryProviderHold(i FactoryItem) (string, time.Time, bool) {
	if i.Decision != nil || i.State == "stopping" {
		return "", time.Time{}, false
	}
	if e := factoryLastEffect(i); e != nil {
		switch {
		case e.Delegated != nil && e.Delegated.State == factoryDelegatedPrepared:
			// A continuation is sent when the pause lifts.
		case e.Status == "prepared" && factoryProviderTurnSteps[e.Kind]:
		case e.Status == "prepared" || e.Status == "dispatched":
			return "", time.Time{}, false
		}
	}
	return c.providerWait(i)
}

// providerPauses are the pauses still in force, the one lifting last first.
func (c *FactoryController) providerPauses() []FactoryProviderPause {
	now := c.now()
	c.obsMu.Lock()
	defer c.obsMu.Unlock()
	out := []FactoryProviderPause{}
	for name, p := range c.obs.providers {
		if p.until.After(now) {
			out = append(out, FactoryProviderPause{Provider: name, Until: p.until, Reason: p.reason})
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].Until.Equal(out[b].Until) {
			return out[a].Until.After(out[b].Until)
		}
		return out[a].Provider < out[b].Provider
	})
	return out
}

// factoryRouteProvider is the provider the item's latest approval routes role
// to, or "" when the route names none (the project's default model, or a
// preset-era profile).
func factoryRouteProvider(i FactoryItem, role string) string {
	if len(i.Approvals) == 0 {
		return ""
	}
	route := factoryUnsetRoute(factoryApprovedRoute(i.Approvals[len(i.Approvals)-1].Config, role))
	if len(route) == 0 {
		return ""
	}
	var read factoryRouteRead
	if err := json.Unmarshal(route, &read); err != nil {
		return ""
	}
	provider, _, ok := parseBridgeModelRef(read.Model)
	if !ok {
		return ""
	}
	return provider
}

// isFactoryProviderLimited reports whether err is a worker turn a provider's
// limit ended, which a worker adapter returns as it is.
func isFactoryProviderLimited(err error) bool {
	var limited *FactoryProviderLimitedError
	return errors.As(err, &limited)
}

// settleProviderLimited records a worker turn the provider's limit ended. The
// provider is paused; nothing is asked of a person, and the outcome is not
// uncertain. The turn's step is sent again once the pause lifts:
//
//   - An ordinary turn is recorded as stopped by the limit, and the worker is
//     parked with the step it resumes into, so the item gives its lane and its
//     agent slot back for as long as the provider is paused. A round the turn
//     opened and never published is given back too, so the turn the resume
//     leads to runs the same round again (factorySettleProviderLimited).
//   - A continuation goes back to a prepared continuation, which
//     advanceDelegated sends once the pause lifts.
//
// The caller holds c.mu.
func (c *FactoryController) settleProviderLimited(item FactoryItem, e FactoryEffect, limited *FactoryProviderLimitedError) error {
	until := c.pauseProvider(item.ID, limited)
	slog.Default().Warn("webbridge: model provider limit; factory turns on it paused", "provider", limited.Provider, "item", item.ID, "effect", e.ID, "until", until.UTC().Format(time.RFC3339), "err", limited.Cause)
	now := c.now()
	msg := fmt.Sprintf("provider %q limited the %s turn, so the factory paused the provider until %s and sends the turn again then: %s",
		limited.Provider, e.Kind, until.UTC().Format(time.RFC3339), factoryProviderReason(limited))
	_, err := c.internalUpdate(item, "provider_limited", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "dispatched" {
			return ErrFactoryConflict
		}
		if d := last.Delegated; d != nil && d.State == factoryDelegatedDispatched {
			next := *d
			next.State = factoryDelegatedPrepared
			last.Delegated = &next
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventProviderLimited, EffectID: e.ID, Message: msg})
			return nil
		}
		if dst.State == "stopping" {
			// A stop owns the item: the turn is over, so it is recorded as
			// stopped by the limit and the stop parks the worker itself.
			last.Status = "completed"
			last.Outcome = &FactoryOutcome{EffectID: e.ID, Error: msg, Confirmed: true}
			dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventProviderLimited, EffectID: e.ID, Message: msg})
			return nil
		}
		factorySettleProviderLimited(dst, msg, now)
		return nil
	})
	if err == nil {
		c.Wake()
	}
	return err
}

// factorySettleProviderLimited settles the item's last effect, an implement
// or review turn the provider's limit ended, in place.
//
// When the turn's worker is live, the turn is completed as stopped by the
// limit (a round it opened and never published is dropped, as
// factoryDropFailedRound drops a repair attempt that never ran) and a park of
// that worker is prepared with the turn's kind as the step it resumes into.
// The scheduler dispatches the park; the resume that follows the pause is a
// lane effect like any other, and the turn after it is the same step on the
// same round. That is only done when the derivation proves it: a resume after
// the park must derive a step of the same kind, round and expected commits.
// Where it would not — a turn whose step depends on the effect before it, such
// as a conflict repair's — or where there is no live worker to park, the turn
// is simply prepared again, as a drain refusal is, and sent when the pause
// lifts.
func factorySettleProviderLimited(dst *FactoryItem, msg string, now time.Time) {
	last := dst.Effects[len(dst.Effects)-1]
	dst.History = append(dst.History, FactoryEvent{At: now, Kind: factoryEventProviderLimited, EffectID: last.ID, Message: msg})
	if factorySettleParkedTurn(dst, last, msg, now, false) {
		return
	}
	fallback := &dst.Effects[len(dst.Effects)-1]
	fallback.Status = "prepared"
	// Release the limited route's reservation so the next admission selects
	// from the approved pool again instead of reusing the saturated route.
	fallback.PoolRoute = nil
	fallback.PoolReason = ""
}

// factorySettleParkedTurn settles the item's last effect as stopped by a
// limit and prepares its live worker's park, with the turn's kind as the step
// it resumes into, only when the derivation proves the resume leads back to
// the same step. It reports whether the park was prepared; when it was not,
// dst is unchanged and the caller settles the turn its own way.
//
// A provider pause gives the round its implement turn opened back, so the
// resumed turn opens it again; a capacity refusal after the turn progressed is
// a failure of work in its round, so the round is kept and the resumed turn
// continues it.
func factorySettleParkedTurn(dst *FactoryItem, last FactoryEffect, msg string, now time.Time, keepRound bool) bool {
	var worker *FactoryWorker
	if last.Worker != nil {
		for n := range dst.Workers {
			if dst.Workers[n].AgentID == last.Worker.AgentID && !dst.Workers[n].Parked {
				w := dst.Workers[n]
				worker = &w
			}
		}
	}
	if worker == nil {
		return false
	}
	candidate := factoryCopy(*dst)
	stopped := &candidate.Effects[len(candidate.Effects)-1]
	stopped.Status = "completed"
	stopped.Outcome = &FactoryOutcome{EffectID: last.ID, Error: msg, Confirmed: true}
	candidate.Stage = last.Kind
	if last.Kind == "implement" && !keepRound {
		if n := len(candidate.Rounds); n > 0 && candidate.Rounds[n-1].ImplementEffectID == last.ID && candidate.Rounds[n-1].HeadSHA == "" {
			candidate.Rounds = candidate.Rounds[:n-1]
		}
	}
	park := factoryNext(&candidate, "park", worker.Role, 0, now)
	parked := &candidate.Effects[len(candidate.Effects)-1]
	parked.Worker = worker
	parked.ResumeTo = last.Kind
	park.Worker, park.ResumeTo = worker, last.Kind
	if !factoryProviderParkKeepsStep(candidate, last, *worker, now) {
		return false
	}
	*dst = candidate
	return true
}

// factoryProviderParkKeepsStep reports whether the item, with its limited turn
// stopped and its worker's park prepared, comes back to the same step: once the
// park completes and the worker is resumed, the derivation must yield a turn of
// the same kind on the same round, standing on the same commits.
func factoryProviderParkKeepsStep(candidate FactoryItem, turn FactoryEffect, worker FactoryWorker, now time.Time) bool {
	sim := factoryCopy(candidate)
	park := &sim.Effects[len(sim.Effects)-1]
	park.Status = "completed"
	park.Outcome = &FactoryOutcome{EffectID: park.ID, Confirmed: true}
	resumed := worker
	resume := FactoryEffect{ID: park.ID + "-resume", Kind: "resume", Status: "completed", WorkerRole: worker.Role, Worker: &resumed, CreatedAt: now,
		Outcome: &FactoryOutcome{EffectID: park.ID + "-resume", Confirmed: true}}
	if len(sim.Approvals) > 0 {
		resume.ApprovalRevision = sim.Approvals[len(sim.Approvals)-1].Revision
	}
	sim.Effects = append(sim.Effects, resume)
	_, next, err := AdvanceFactory(sim, FactoryObservation{}, now)
	if err != nil || next == nil {
		return false
	}
	return next.Kind == turn.Kind && next.Round == turn.Round && next.ExpectedBase == turn.ExpectedBase && next.ExpectedHead == turn.ExpectedHead
}

// factoryProviderLimitedDispatch reports whether effect e, which an older
// journal calls uncertain, is a worker turn the provider's limit ended: the
// recovery event the failed turn raised carries the agent's rendering of the
// provider's limit (factoryLegacyProviderLimit). The history is read rather
// than the decision, because a later check replaces the decision's sentence.
func factoryProviderLimitedDispatch(item FactoryItem, e FactoryEffect) (string, bool) {
	if e.Status != "uncertain" || e.Outcome != nil || (e.Kind != "implement" && e.Kind != "describe" && e.Kind != "review") || e.Delegated != nil {
		return "", false
	}
	for n := len(item.History) - 1; n >= 0; n-- {
		h := item.History[n]
		if h.At.Before(e.CreatedAt) {
			break
		}
		if h.Kind != "recovery" {
			continue
		}
		if provider, ok := factoryLegacyProviderLimit(h.Message); ok {
			if provider == "" {
				provider = factoryRouteProvider(item, "implementer")
			}
			if provider != "" {
				return provider, true
			}
		}
	}
	return "", false
}

// settleProviderLimitRecovery returns an older journal's provider-limited turn
// to the scheduler: the effect is prepared again, the recovery decision is
// cleared and the item goes back to the state its step runs in, exactly as a
// drain refusal is settled. No provider is paused, because the limit is long
// past; if it still holds, the turn the scheduler sends is limited again and
// pauses the provider then.
func (c *FactoryController) settleProviderLimitRecovery(item FactoryItem, e FactoryEffect, provider string) (FactoryItem, error) {
	return c.internalUpdate(item, "provider_limit_settled", func(dst *FactoryItem) error {
		last := &dst.Effects[len(dst.Effects)-1]
		if last.ID != e.ID || last.Status != "uncertain" {
			return ErrFactoryConflict
		}
		last.Status = "prepared"
		if dst.Decision != nil && dst.Decision.Kind == "recovery" {
			dst.Decision = nil
		}
		if dst.State == "needs_input" || dst.State == "recovering" {
			dst.State = factoryStateAfterRecovery(*last)
		}
		dst.History = append(dst.History, FactoryEvent{At: c.now(), Kind: factoryEventProviderLimitSettled, EffectID: e.ID,
			Message: fmt.Sprintf("provider %q refused the %s turn with a limit, so the turn ended without an outcome to confirm; it is sent again, with no round used", provider, e.Kind)})
		return nil
	})
}
