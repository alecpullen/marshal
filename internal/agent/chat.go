package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"marshal/internal/app/session"
	"marshal/internal/interaction"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/schema"
	"marshal/internal/tools/policy"
)

// defaultReconnectMaxWait bounds the total time the wait-for-connectivity
// loop will spend waiting for a dropped connection to come back before
// giving up and failing the turn with the last network error. Two minutes
// covers typical Wi-Fi roams, VPN reconnects, and sleep/wake cycles without
// hanging a turn forever when the outage is real. ReconnectMaxWait on the
// Runner overrides it.
const defaultReconnectMaxWait = 2 * time.Minute

// errIdleTimeout is the cancel cause when the watchdog decides the stream
// has gone silent. It is deliberately distinct from the ceiling so the
// caller can tell "nothing arrived" (a connectivity signal) from "too much
// arrived for too long" (a model signal).
var errIdleTimeout = errors.New("stream idle timeout")

// errRequestCeiling is the cancel cause when a request exceeds its total
// wall-clock budget. It is never retried and never treated as a
// connectivity failure: resending the same request reproduces the same
// overrun.
var errRequestCeiling = errors.New("request ceiling exceeded")

// cutOffWriteNoteMinBytes is the argument-byte threshold above which a
// cut-off tool call is treated as a large write that should be continued in
// parts on reconnect.
const cutOffWriteNoteMinBytes = 8 << 10

// toolProgressLabelInterval throttles the "writing <tool> …" activity label
// to at most one update per interval.
const toolProgressLabelInterval = time.Second

// reconnectBackoff returns the delay before the i-th reconnect attempt
// (0-based): 1s, 2s, 5s, then 10s capped. Long enough to ride out a
// network blip, short enough that the first retry lands while the
// connection is often still establishing.
func reconnectBackoff(attempt int) time.Duration {
	switch {
	case attempt <= 0:
		return 1 * time.Second
	case attempt == 1:
		return 2 * time.Second
	case attempt == 2:
		return 5 * time.Second
	default:
		return 10 * time.Second
	}
}

type chatResult struct {
	Text         string
	ToolCalls    []schema.ToolCall
	FinishReason string
	// Quota carries subscription quota state when the provider reported it
	// (OAuth-backed providers). nil for every other provider.
	Quota *schema.QuotaInfo
	// Reasoning is the step's reasoning, carried onto the assistant message
	// the runner appends so a later request can replay it. nil when the step
	// produced none.
	Reasoning *schema.Reasoning
	// PartialTool names a tool call whose arguments were still streaming when
	// the attempt ended. It is never executed; it only tells the reconnect
	// path that a large write was cut off. nil when no arguments were in
	// flight.
	PartialTool *partialToolCall
}

type partialToolCall struct {
	Name  string
	Bytes int
}

// newReasoning builds the replay value for a completed step; nil when empty.
func newReasoning(text string, items []schema.ReasoningItem) *schema.Reasoning {
	r := &schema.Reasoning{Text: text, Items: items}
	if r.Empty() {
		return nil
	}
	return r
}

// turnRequestOptions carries the resolved per-turn request limits derived from
// the active route. Nil pointers mean "unknown — leave the field unset on the
// wire request". Populated by RunTask after resolveRoute and reset before the
// turn returns; never shared across turns.
type turnRequestOptions struct {
	maxTokens       *int
	contextWindow   *int
	thinking        string
	thinkingOptions *schema.ThinkingOptions
	temperature     *float64
	// visionForced records that an explicit vision = "on" — or this session's
	// send-anyway answer for the same model — put images on this turn on
	// purpose, so a provider rejection must surface as itself instead of
	// being retried without images.
	visionForced bool
	// visionOff records that the resolved route cannot take images, so a tool
	// result's images are dropped at the request gate rather than costing a
	// rejected request and a stripped retry on every image-bearing result.
	// The zero value means "no route verdict" and leaves images alone, which
	// is the safe direction for a caller that never resolved a route.
	visionOff bool
}

func intPtr(v int) *int { return &v }

// chatWithRetry calls chatOnce up to MaxRetries+1 times, returning the first
// success. This is the loop's only retry point: transport-level failures
// (connection errors, malformed HTTP responses) are retried; malformed
// model *output* is handled separately in Run via BuildCorrectionMessage; it
// is not retried here because it is not a chatOnce failure — chatOnce
// succeeded, the text just didn't parse as an action.
func (r *Runner) chatWithRetry(ctx context.Context, p provider.Provider, model string, messages []schema.ChatMessage, responseFormat *schema.ResponseFormat) (chatResult, error) {
	return r.chatWithRetryWithNativeTools(ctx, p, model, messages, responseFormat, true)
}

func (r *Runner) toolChoiceNoneRejected(providerName string) bool {
	r.toolChoiceMu.Lock()
	defer r.toolChoiceMu.Unlock()
	return r.toolChoiceNoneOff[providerName]
}

// rejectToolChoiceNone latches providerName to tool-less tools-disabled
// calls. reason names what triggered it and is logged.
func (r *Runner) rejectToolChoiceNone(providerName, reason string) {
	r.toolChoiceMu.Lock()
	defer r.toolChoiceMu.Unlock()
	if r.toolChoiceNoneOff == nil {
		r.toolChoiceNoneOff = make(map[string]bool)
	}
	if !r.toolChoiceNoneOff[providerName] {
		r.toolChoiceNoneOff[providerName] = true
		if r.State != nil {
			r.State.Logger().Info("tool_choice none not honoured; tools-disabled calls will omit tool definitions", "provider", providerName, "reason", reason)
		}
	}
}

// isCancellation reports whether err ended the call on the caller's side
// (Esc, turn cancel, deadline), which must never be retried.
func isCancellation(err error) bool {
	return err != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
}

// chatWithRetryNoNativeTools runs a call that must not use tools: finalize,
// the handoff summary, the plan-first plan. In native-tools mode it still
// sends the loop's tool definitions, with tool_choice "none". The
// definitions head every provider's prompt cache, so dropping them made
// these calls, which include the largest request of a long session, miss
// the cache entirely. A provider that rejects tool_choice, or whose model
// calls a tool anyway (Ollama-native has no tool_choice field), gets one
// retry without tools and is latched to tool-less calls from then on.
//
// On automatic-prefix providers (OpenAI, DeepSeek, Kimi, Ollama Cloud,
// llama.cpp) these calls share the loop's whole prefix. On Anthropic,
// changing tool_choice invalidates the cached messages, so they reuse only
// the tools and system prompt.
// See docs/prompt-caching/followups-design.md (F3).
func (r *Runner) chatWithRetryNoNativeTools(ctx context.Context, p provider.Provider, model string, messages []schema.ChatMessage, responseFormat *schema.ResponseFormat) (chatResult, error) {
	sentTools := r.NativeTools && !r.toolChoiceNoneRejected(p.Name())
	res, err := r.chatWithRetryWithNativeTools(ctx, p, model, messages, responseFormat, false)
	if errors.Is(err, session.ErrSendNow) {
		// A user interruption says nothing about tool_choice. Latching the
		// provider to tool-less calls because the user typed mid-call would
		// turn their keystroke into a permanent prompt-cache regression.
		return chatResult{}, session.ErrSendNow
	}
	// Failures that say nothing about tool_choice return unchanged, with no
	// retry and no latch: cancellation, a network outage that outlasted the
	// reconnect wait (retrying would start a second wait), a thinking loop,
	// and a prompt the provider rejected as too long — resending that
	// identical wire cannot succeed, and the runner compacts instead.
	if !sentTools || isCancellation(err) || isNetworkError(err) || errors.Is(err, errThinkingLoop) || errors.Is(err, errContextOverflow) || errors.Is(err, errStreamInterrupted) || errors.Is(err, errRequestCeiling) || (err == nil && len(res.ToolCalls) == 0) {
		return res, err
	}
	// The provider failed the request, or the model called a tool
	// despite "none". Strict servers do not always name the offending
	// field, so any other failure counts: the worst a wrong latch costs is
	// the cache benefit, never the call.
	reason := "model called a tool"
	if err != nil {
		msg := err.Error()
		if len(msg) > 200 {
			msg = msg[:200] + "…"
		}
		reason = "error: " + msg
	}
	r.rejectToolChoiceNone(p.Name(), reason)
	return r.chatWithRetryWithNativeTools(ctx, p, model, messages, responseFormat, false)
}

// chatWithRetryWithNativeTools runs one logical model call — every transport
// attempt, the reconnect wait and the backoff between them — under a single
// steering operation, so an interruption cancels the call the user sees rather
// than one attempt of it. Without an eligible turn the call runs exactly as it
// did before steering existed.
func (r *Runner) chatWithRetryWithNativeTools(ctx context.Context, p provider.Provider, model string, messages []schema.ChatMessage, responseFormat *schema.ResponseFormat, includeNativeTools bool) (chatResult, error) {
	return r.withModelOperation(ctx, func(opCtx context.Context) (chatResult, error) {
		return r.chatRetryLadder(opCtx, p, model, messages, responseFormat, includeNativeTools)
	})
}

// chatRetryLadder is the transport half of one logical model call: up to
// MaxRetries+1 attempts plus the reconnect wait for a dropped connection. A
// steering interruption ends the ladder wherever it surfaces — a request the
// user interrupted is never resent, and the fragment it returned never reaches
// the caller's salvage path.
func (r *Runner) chatRetryLadder(ctx context.Context, p provider.Provider, model string, messages []schema.ChatMessage, responseFormat *schema.ResponseFormat, includeNativeTools bool) (chatResult, error) {
	attempts := r.MaxRetries + 1
	var lastErr error
	// best keeps the most substantial partial response seen across attempts,
	// so an exhausted retry loop still hands the caller something to salvage
	// rather than an empty result. See chatOnce's ChatEventError branch.
	var best chatResult
	var capacityWaited time.Duration
	capacityWaits := 0
	for i := 0; i < attempts; i++ {
		res, err := r.chatOnce(ctx, p, model, messages, responseFormat, includeNativeTools)
		// Classify here, at the one place every chat call funnels through, so
		// no caller has to re-derive "was this an oversize prompt?" from a
		// raw provider body. Classification is idempotent and preserves the
		// *provider.ProviderError in the chain, so the retry and latch
		// decisions below still see the 4xx.
		err = classifyContextOverflow(err)
		err = classifyOutputTokenLimit(err)
		if err == nil {
			return res, nil
		}
		if steeringAbortedAttempt(ctx, err) {
			return chatResult{}, session.ErrSendNow
		}
		recordBestResult(&best, res)
		if isReconnectEligible(ctx, err) {
			// A dropped connection is not a request problem: retrying the
			// normal ladder burns the whole budget in ~150ms, long before a
			// real network blip (Wi-Fi roam, VPN reconnect, sleep/wake)
			// heals. Wait for connectivity instead, resending the same
			// request until it succeeds, the outage outlasts
			// effectiveReconnectMaxWait, or the provider answers with a
			// non-network error (which falls through to the normal ladder
			// below). A per-request DeadlineExceeded with a live parent ctx
			// (device sleep, stalled stream) is also reconnect-eligible.
			res, err = r.waitForConnectivity(ctx, p, model, messages, responseFormat, includeNativeTools, err, &best)
			if err == nil {
				return res, nil
			}
			if session.IsSteeringCancellation(ctx, err) {
				return chatResult{}, session.ErrSendNow
			}
			if isNetworkError(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return best, err
			}
			// Connectivity is back but the provider answered with an HTTP or
			// decoding error — handle it like any first-attempt failure.
		}
		if !isRetryableChatError(err) {
			// A provider answer, a thinking loop, a malformed stream: what
			// ended this attempt is its own failure, so it keeps that
			// classification even while an interruption is pending. Relabelling
			// it as the user's doing would hide a real defect behind their
			// keystroke.
			return best, err
		}
		// The operation is being interrupted: a resend would be refused at
		// admission before it ever reached the provider, so skip the pointless
		// backoff. The failure that actually ended the attempt is still the
		// answer — the interruption did not cause it.
		if errors.Is(session.CheckSteering(ctx), session.ErrSendNow) {
			return best, err
		}
		lastErr = err
		if isCapacityError(err) {
			// The provider is up but full: a hiccup-sized backoff would burn
			// the budget in ~150ms and throw away a long turn. Wait on the
			// capacity schedule, which does not use up an attempt.
			if delay, ok := r.nextCapacityDelay(err, capacityWaited, capacityWaits); ok {
				if serr := r.sleepCtx(ctx, delay); serr != nil {
					if session.IsSteeringCancellation(ctx, serr) {
						return chatResult{}, session.ErrSendNow
					}
					return best, serr
				}
				capacityWaited += delay
				capacityWaits++
				i--
				continue
			}
			if r.CapacityMaxWait >= 0 {
				// The capacity budget is spent; the provider has said no for
				// minutes, so more short retries only add load.
				return best, err
			}
		}
		if i < attempts-1 {
			// Small exponential backoff so a transient provider hiccup does
			// not become a tight retry loop. Base 50ms gives 50ms/100ms/200ms.
			// Ctx-aware so Esc during the wait stops the turn immediately.
			if serr := r.sleepCtx(ctx, time.Duration(1<<i)*50*time.Millisecond); serr != nil {
				if session.IsSteeringCancellation(ctx, serr) {
					return chatResult{}, session.ErrSendNow
				}
				return best, serr
			}
		}
	}
	return best, lastErr
}

// withModelOperation runs one logical model call under the steering operation
// of the turn it belongs to, so an interruption cancels the call the user is
// waiting on rather than one transport attempt of it. With no eligible turn it
// calls run unchanged, which is every caller until a runner opts in.
//
// A context that already carries this turn's operation is reused, not
// duplicated: a nested logical call (plan-first, finalize, handoff) and a
// caller that opened a setup scope for optional old-intent work both run their
// request beneath the operation already open. The state refuses a second
// simultaneous operation anyway, and the operation's owner — not the nested
// call — is the one that joins it.
//
// The operation is registered once for the whole logical call. Retries,
// backoff and the reconnect wait all run inside it; replacing it per attempt
// would make an interruption land on an attempt whose siblings kept going.
func (r *Runner) withModelOperation(ctx context.Context, run func(context.Context) (chatResult, error)) (chatResult, error) {
	if r.steeringTurnID == "" || r.State == nil {
		return run(ctx)
	}
	if ref, ok := session.OperationFromContext(ctx); ok && ref.TurnID == r.steeringTurnID {
		return run(ctx)
	}
	opCtx, ref, err := r.State.BeginSteeringOperation(ctx, r.steeringTurnID, session.OperationModel)
	if err != nil {
		// No operation could be opened, so run the call exactly as it ran
		// before steering existed rather than failing on bookkeeping. That
		// covers the one case that must not be refused: an accepted message
		// waiting to be delivered, where the request about to be submitted IS
		// the delivery — refusing it would strand the user's text forever. A
		// request with no open operation is documented to wait for the next
		// checkpoint instead, so this call is simply not interruptible.
		r.State.Logger().Debug("model call ran without a steering operation", "error", err)
		return run(ctx)
	}
	defer r.State.FinishSteeringOperation(ref, nil)
	return run(opCtx)
}

// steeringEnvelope is the wire form of a mid-turn steering message, so the
// model can tell one apart from a fresh goal. The copy persisted for replay
// uses the same string, so restart replay matches the wire byte-for-byte.
func steeringEnvelope(msg string) string {
	return "[user steering, mid-turn]: " + msg
}

// steeringAbortedAttempt reports whether this attempt ended because the user
// interrupted the operation it belonged to, which is what makes its result
// unusable. Steering intent alone is not enough: a request whose interruption
// worker has not cancelled yet has ended nothing. What actually ended it
// decides — the turn's own signal, a context cancellation, or a transport
// failure raised while the interruption is pending (a cancelled request body
// surfaces as exactly that, whatever errno the OS reports). A nil err is the
// clean end of a request the turn already abandoned, which is no more
// acceptable than a cancelled one.
//
// A genuine provider answer that won the race — an HTTP status, a thinking
// loop, a malformed stream — is none of those. It keeps its own classification
// and the coaching that goes with it, because relabelling a real defect as the
// user's doing would hide it behind their keystroke.
func steeringAbortedAttempt(ctx context.Context, err error) bool {
	if err == nil {
		return errors.Is(session.CheckSteering(ctx), session.ErrSendNow)
	}
	if errors.Is(err, session.ErrSendNow) || session.IsSteeringCancellation(ctx, err) {
		return true
	}
	return errors.Is(session.CheckSteering(ctx), session.ErrSendNow) && isNetworkError(err)
}

// commitSteeringSubmission persists the steering the next request is about to
// carry and acknowledges it as submitted, which is what lets its receipt move
// to delivered. It runs at the last possible moment before the adapter call:
// persisting at staging time instead would put an entry in replay history
// while the same entry was still waiting in the follow-up queue, and a request
// that never reached the provider would leave the transcript claiming the model
// saw text it never received. Submission is idempotent, so a retry — which
// finds no unsubmitted IDs — writes nothing a second time.
func (r *Runner) commitSteeringSubmission() {
	if r.steeringTurnID == "" || r.State == nil {
		return
	}
	batch := r.State.SteeringToSubmit(r.steeringTurnID)
	if len(batch.Messages) == 0 && len(batch.Notes) == 0 {
		return
	}
	ids := make([]string, 0, len(batch.Messages)+len(batch.Notes))
	for _, note := range batch.Notes {
		r.State.AddMessage(session.RoleUser, note.Text, session.ContentTypeSubagentReport)
		ids = append(ids, note.ID)
	}
	for _, msg := range batch.Messages {
		r.State.AddMessage(session.RoleUser, steeringEnvelope(msg.Text), session.ContentTypeSteering)
		ids = append(ids, msg.ID)
	}
	r.State.MarkSteeringSubmitted(r.steeringTurnID, ids)
}

// waitForConnectivity resends the same chat request while the provider is
// unreachable, backing off 1s/2s/5s/10s(capped) between attempts, for up
// to effectiveReconnectMaxWait in total. It publishes an
// ActivityReconnecting status while waiting so the user sees "connection
// lost — retrying" instead of a stalled turn. It returns success, the last
// network error when the cap is reached, ctx cancellation when the user
// aborts, or the provider's first non-network error once connectivity is
// back.
func (r *Runner) waitForConnectivity(ctx context.Context, p provider.Provider, model string, messages []schema.ChatMessage, responseFormat *schema.ResponseFormat, includeNativeTools bool, firstErr error, best *chatResult) (chatResult, error) {
	started := r.Now()
	if r.State != nil {
		r.State.Logger().Warn("provider connection lost; waiting for connectivity", "error", firstErr, "max_wait", r.effectiveReconnectMaxWait())
	}
	var res chatResult
	err := firstErr
	// A large write cut off mid-stream continues in parts: tell the model
	// once for this runner step, before the resend loop. The note goes after
	// the history, which keeps the prompt prefix cache stable, as AGENTS.md
	// requires. The loop below resends this same messages slice, so the note
	// is added exactly once.
	if best != nil && best.PartialTool != nil && best.PartialTool.Bytes >= cutOffWriteNoteMinBytes {
		messages = append(slices.Clone(messages), schema.ChatMessage{
			Role:    schema.RoleUser,
			Content: cutOffWriteNote(*best.PartialTool),
		})
	}
	// giveUp reports the cap and the reason it was reached.
	giveUp := func() (chatResult, error) {
		if r.State != nil {
			r.State.Logger().Warn("provider connection did not recover; failing turn", "waited", r.Now().Sub(started).Round(time.Second), "error", err)
		}
		return *best, fmt.Errorf("no stream activity from %s for %s; reconnect budget of %s exhausted: %w",
			model, r.effectiveIdleTimeout(), r.effectiveReconnectMaxWait(), err)
	}
	for attempt := 0; ; attempt++ {
		// The budget is checked BEFORE the wait and the wait is capped to what
		// remains. Sleeping a full backoff first lets the loop overshoot the cap
		// by up to one delay — the same defect the attempt bound below fixed for
		// the request itself, one level up.
		remaining := r.effectiveReconnectMaxWait() - r.Now().Sub(started)
		if remaining <= 0 {
			return giveUp()
		}
		delay := reconnectBackoff(attempt)
		if delay > remaining {
			delay = remaining
		}
		if r.State != nil {
			r.State.SetActivity(session.Activity{
				Kind:      session.ActivityReconnecting,
				Label:     fmt.Sprintf("connection lost — retrying in %s", delay.Round(time.Second)),
				StartedAt: r.Now(),
			})
		}
		if err := r.sleepCtx(ctx, delay); err != nil {
			if errors.Is(session.CheckSteering(ctx), session.ErrSendNow) {
				// The user interrupted while this loop was waiting out an
				// outage. Resending now would be exactly the retry storm
				// steering exists to stop, and the outage error is not what
				// ended the call.
				return chatResult{}, session.ErrSendNow
			}
			return *best, err
		}
		// Re-check: the capped wait may have consumed exactly the remainder.
		// Checking before spending an attempt matters too — a single attempt can
		// consume the whole idle timeout, so a post-attempt check lets a
		// 2-minute cap become five minutes (observed: waited=5m1s against
		// max_wait=2m0s). Bounding the attempt by what remains makes the cap the
		// real ceiling on the total wait.
		remaining = r.effectiveReconnectMaxWait() - r.Now().Sub(started)
		if remaining <= 0 {
			return giveUp()
		}
		attemptCtx, cancelAttempt := context.WithTimeout(ctx, remaining)
		res, err = r.chatOnce(attemptCtx, p, model, messages, responseFormat, includeNativeTools)
		cancelAttempt()
		if err == nil {
			// chatOnce reports an interrupted attempt as ErrSendNow, never as
			// a success, so a nil error here was accepted by the turn before
			// any interruption reached it.
			if r.State != nil {
				r.State.Logger().Info("provider connection restored", "waited", r.Now().Sub(started).Round(time.Second), "attempts", attempt+1)
			}
			return res, nil
		}
		recordBestResult(best, res)
		if steeringAbortedAttempt(ctx, err) {
			return chatResult{}, session.ErrSendNow
		}
		if !isReconnectEligible(ctx, err) {
			// The network is back; this is a provider answer, not a drop. A
			// DeadlineExceeded here means a fresh per-request timeout fired
			// during this retry — still down, so keep waiting.
			return res, err
		}
	}
}

// sleepCtx sleeps for d or until ctx is done, whichever comes first, so a
// reconnect wait never outlives an Esc or a turn deadline. Runner.Sleep
// overrides it in tests.
func (r *Runner) sleepCtx(ctx context.Context, d time.Duration) error {
	if r.Sleep != nil {
		return r.Sleep(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// isNetworkError reports whether err looks like a lost or unreachable
// connection rather than a provider answer: the shapes http.Client.Do
// produces when the network is down (*url.Error wrapping *net.OpError or a
// syscall errno, *net.DNSError) and the EOF family a dropped stream
// surfaces mid-read. HTTP responses (ProviderError, any status) are
// answers — the network demonstrably worked — and context errors mean the
// caller, not the network, ended the request.
func isNetworkError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	var pe *provider.ProviderError
	if errors.As(err, &pe) {
		return false
	}
	var ue *url.Error
	if errors.As(err, &ue) {
		return true
	}
	var ne *net.OpError
	if errors.As(err, &ne) {
		return true
	}
	var de *net.DNSError
	if errors.As(err, &de) {
		return true
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	for _, errno := range []syscall.Errno{
		syscall.ECONNRESET,
		syscall.ECONNREFUSED,
		syscall.ECONNABORTED,
		syscall.ETIMEDOUT,
		syscall.ENETUNREACH,
		syscall.ENETDOWN,
		syscall.EHOSTUNREACH,
		syscall.EPIPE,
	} {
		if errors.Is(err, errno) {
			return true
		}
	}
	return false
}

// isReconnectEligible reports whether err should route into
// waitForConnectivity: a network drop, or the per-request chat timeout
// firing while the parent ctx is still alive (device sleep, stalled
// stream — chatOnce's WithTimeout at chatOnce:273 fired, not a user
// cancel). A DeadlineExceeded with a done parent ctx is a turn/esc cancel
// and is not reconnect-eligible.
func isReconnectEligible(ctx context.Context, err error) bool {
	if errors.Is(err, errRequestCeiling) {
		return false
	}
	if isNetworkError(err) {
		return true
	}
	return errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
}

// isRetryableChatError classifies errors so the retry loop stops wasting
// requests on failures that cannot succeed. Non-retryable errors are:
//   - context cancellation/timeout (the user asked to stop or we ran out of time)
//   - provider 4xx responses, except 429 Too Many Requests which is a rate-limit
//     signal worth retrying.
//   - confirmed thinking-loop aborts, which chatOnce has already handled with
//     its own nudge-retry: resending the same messages reproduces the loop.
func isRetryableChatError(err error) bool {
	if err == nil {
		return true
	}
	if errors.Is(err, errThinkingLoop) {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, errRequestCeiling) {
		return false
	}
	var pe *provider.ProviderError
	if errors.As(err, &pe) {
		if pe.StatusCode >= 400 && pe.StatusCode < 500 && pe.StatusCode != 429 {
			return false
		}
	}
	return true
}

// errContextOverflow marks a provider rejection caused by an oversized
// prompt, so the runner can compact and retry instead of failing the turn.
var errContextOverflow = errors.New("agent: provider rejected the prompt as too long")

// errStreamInterrupted marks an attempt whose provider stream ended before the
// provider's protocol announced completion (AUD-08). It is agent-internal: the
// adapters emit schema.ChatEventInterrupted with their own detail error, and
// chatOnce wraps that detail with this sentinel. It deliberately does not wrap
// io.EOF or io.ErrUnexpectedEOF, so a protocol-level truncation is retried as a
// transient failure instead of being misrouted into the reconnect wait's
// network-error path.
var errStreamInterrupted = errors.New("agent: provider stream ended before completion")

// contextOverflowError carries a classified oversize-prompt rejection. It
// unwraps to BOTH the sentinel and the original provider error. The sentinel
// is what the runner matches on to take the recovery path; keeping the
// *provider.ProviderError in the chain is what preserves
// isRetryableChatError's 4xx verdict, so the retry ladder still refuses to
// resend an oversized prompt. Dropping it would make the classified error
// look retryable and resend the identical too-large request.
type contextOverflowError struct {
	detail string
	err    error
}

func (e *contextOverflowError) Error() string { return e.detail }
func (e *contextOverflowError) Unwrap() []error {
	return []error{errContextOverflow, e.err}
}

// contextOverflowPatterns are the provider wordings that mean "prompt too
// large". Matching requires both a 400/413 status and one of these, so an
// unrelated 400 is never misread as an overflow.
var contextOverflowPatterns = []string{
	"context_length_exceeded",
	"maximum context length",
	"too many tokens",
	"prompt is too long",
	"input is too long",
}

// classifyContextOverflow wraps err with errContextOverflow when it is a
// provider 400/413 whose body matches a known oversize-prompt wording.
// Any other error is returned unchanged.
func classifyContextOverflow(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, errContextOverflow) {
		return err
	}
	var pe *provider.ProviderError
	if !errors.As(err, &pe) {
		return err
	}
	if pe.StatusCode != 400 && pe.StatusCode != 413 {
		return err
	}
	body := strings.ToLower(pe.Body)
	for _, p := range contextOverflowPatterns {
		if strings.Contains(body, p) {
			return &contextOverflowError{
				detail: fmt.Sprintf("%s: %s", errContextOverflow, overflowFirstLine(pe.Body)),
				err:    err,
			}
		}
	}
	return err
}

// outputTokenLimitPatterns are the provider wordings that mean "the requested
// max_tokens/max_completion_tokens is larger than this model allows". Marshal
// seeds remote presets with a 128K output cap, and some models accept far
// less, so this rejection is expected rather than a defect — it needs a hint
// naming the setting, not a bare 400.
var outputTokenLimitPatterns = []string{
	"max_tokens is too large",
	"max_tokens too large",
	"max_completion_tokens is too large",
	"max_completion_tokens too large",
	"maximum output tokens",
	"output token limit",
}

// classifyOutputTokenLimit adds an actionable hint to a 400/413 that rejects
// the request's output-token cap. The provider error stays in the chain, so
// the retry ladder still sees a non-retryable 4xx and refuses to resend it.
func classifyOutputTokenLimit(err error) error {
	if err == nil || errors.Is(err, errContextOverflow) {
		return err
	}
	var pe *provider.ProviderError
	if !errors.As(err, &pe) {
		return err
	}
	if pe.StatusCode != 400 && pe.StatusCode != 413 {
		return err
	}
	body := strings.ToLower(pe.Body)
	for _, p := range outputTokenLimitPatterns {
		if strings.Contains(body, p) {
			return fmt.Errorf("%w (lower max_output_tokens on the model preset, or clear it to use Marshal's default)", err)
		}
	}
	return err
}

// overflowFirstLine returns the first line of s, bounded, for an error
// message.
func overflowFirstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

// classifyStreamError maps a stream failure onto the bound that caused it.
// The adapter reports a cancelled body read as a generic stream error, so
// the cause — not the error text — is what distinguishes silence from an
// overrun. An outer deadline (the reconnect budget) falls through unchanged
// and stays reconnect-eligible.
func (r *Runner) classifyStreamError(ctx context.Context, model string, err error) error {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errIdleTimeout):
		return fmt.Errorf("read stream: %w", context.DeadlineExceeded)
	case errors.Is(cause, errRequestCeiling):
		return fmt.Errorf("%w: no completion from %s within %s (stream was active); raise agent.request_ceiling_seconds if this model legitimately needs longer",
			errRequestCeiling, model, r.effectiveRequestCeiling())
	}
	return err
}

// classifyRequestError maps a failure to establish the request — before any
// stream event — onto the bound that caused it. The adapter runs the HTTP
// request inside Chat, so an idle or ceiling abort there surfaces as a generic
// transport error ("Post ...: context canceled") that the stream loop never
// sees. Without this mapping the turn failed with a bare cancellation:
// isRetryableChatError refuses it and isReconnectEligible does not recognise
// it, so the ladder gave up instead of reconnecting. A caller cancellation
// (Esc, turn cancel) carries no such cause and falls through unchanged.
func (r *Runner) classifyRequestError(ctx context.Context, model string, err error) error {
	switch cause := context.Cause(ctx); {
	case errors.Is(cause, errIdleTimeout):
		return fmt.Errorf("no response from %s within %s (no bytes before the first event): %w",
			model, r.effectiveIdleTimeout(), context.DeadlineExceeded)
	case errors.Is(cause, errRequestCeiling):
		return fmt.Errorf("%w: no response from %s within %s; raise agent.request_ceiling_seconds if this model legitimately needs longer",
			errRequestCeiling, model, r.effectiveRequestCeiling())
	}
	return err
}

// effectiveIdleTimeout returns how long a request may go without any
// streamed bytes before it is treated as a stalled connection, falling back
// to defaultIdleTimeout when IdleTimeout is zero.
func (r *Runner) effectiveIdleTimeout() time.Duration {
	if r.IdleTimeout > 0 {
		return r.IdleTimeout
	}
	return defaultIdleTimeout
}

// effectiveRequestCeiling returns the total wall-clock bound for a single
// request, falling back to defaultRequestCeiling when RequestCeiling is
// zero. It is deliberately independent of approvals and questions, which
// carry no wall-clock timeout — a runner must not have its chat completion
// silently truncated by a separate approval ceiling.
func (r *Runner) effectiveRequestCeiling() time.Duration {
	if r.RequestCeiling > 0 {
		return r.RequestCeiling
	}
	return defaultRequestCeiling
}

// effectiveReconnectMaxWait returns the reconnect cap to use, falling back
// to defaultReconnectMaxWait if r.ReconnectMaxWait is zero.
func (r *Runner) effectiveReconnectMaxWait() time.Duration {
	if r.ReconnectMaxWait > 0 {
		return r.ReconnectMaxWait
	}
	return defaultReconnectMaxWait
}

// watchIdle cancels the attempt when no stream event has arrived for
// effectiveIdleTimeout. It samples a stamp the stream loop updates on every
// event, so any delta — content, reasoning, or tool-call — counts as
// activity. It exits when the attempt ends or the context is done.
func (r *Runner) watchIdle(ctx context.Context, cancel context.CancelCauseFunc, lastEvent *atomic.Int64, done <-chan struct{}) {
	idle := r.effectiveIdleTimeout()
	ticker := time.NewTicker(idleCheckInterval(idle))
	defer ticker.Stop()
	for {
		select {
		case <-done:
			return
		case <-ctx.Done():
			return
		case <-ticker.C:
			if r.Now().Sub(time.Unix(0, lastEvent.Load())) >= idle {
				cancel(errIdleTimeout)
				return
			}
		}
	}
}

// idleCheckInterval samples often enough that the idle bound fires within a
// fraction of its threshold, and never faster than 10ms so a short test
// timeout does not spin.
func idleCheckInterval(idle time.Duration) time.Duration {
	d := idle / 4
	if d > time.Second {
		d = time.Second
	}
	if d < 10*time.Millisecond {
		d = 10 * time.Millisecond
	}
	return d
}

// chatOnce runs one request, and — when that request was aborted because the
// model looped inside a thinking block — resends once with a system nudge
// appended. The nudge goes on a copy of messages: the conversation record and
// every other caller keep the unmodified slice. A second loop propagates
// errThinkingLoop, which isRetryableChatError refuses to retry, so the turn
// fails with a clear error rather than burning the full chat timeout again.
func (r *Runner) chatOnce(ctx context.Context, p provider.Provider, model string, messages []schema.ChatMessage, responseFormat *schema.ResponseFormat, includeNativeTools bool) (chatResult, error) {
	var lastErr error
	for attempt := 0; attempt <= maxThinkingLoopRetries; attempt++ {
		attemptMessages := messages
		if attempt > 0 {
			attemptMessages = withThinkingLoopNudge(messages)
		}
		res, err := r.chatOnceAttempt(ctx, p, model, attemptMessages, responseFormat, includeNativeTools)
		if err == nil || !errors.Is(err, errThinkingLoop) {
			return res, err
		}
		lastErr = err
	}
	return chatResult{}, lastErr
}

// chatOnceAttempt is a single request/stream cycle. It owns the per-request
// timeout context, the streaming status activity, and a fresh loop detector;
// everything here is torn down when the attempt ends, including when the
// attempt is cut short by a detected loop.
func (r *Runner) chatOnceAttempt(ctx context.Context, p provider.Provider, model string, messages []schema.ChatMessage, responseFormat *schema.ResponseFormat, includeNativeTools bool) (chatResult, error) {
	// The single dispatch point: every request (loop step, finalize,
	// handoff summary, plan) carries the current working state, and the
	// request-inspection snapshot below records it as sent.
	messages = r.withWorkingState(messages)
	// Image gate. Both drops below rewrite the wire, which the cache-prefix
	// rule otherwise forbids mid-turn — but neither is avoidable: a ref the
	// store can no longer resolve fails the whole request at the encoder, and
	// an image on a route that cannot take it costs a rejected request plus a
	// stripped retry on every step. Both conditions are permanent for the
	// rest of the turn, so the rewritten prefix is stable from here on.
	messages = r.gateRequestImages(ctx, messages)

	// Two independent bounds. The idle cause fires when the stream goes
	// silent; the ceiling fires regardless of activity. Both carry an
	// explicit cause so context.Cause distinguishes them from an outer
	// deadline — notably the reconnect budget waitForConnectivity places
	// around each attempt.
	ctx, cancelIdle := context.WithCancelCause(ctx)
	defer cancelIdle(nil)
	ctx, cancelCeiling := context.WithCancelCause(ctx)
	defer cancelCeiling(nil)
	ceilingTimer := time.AfterFunc(r.effectiveRequestCeiling(), func() { cancelCeiling(errRequestCeiling) })
	defer ceilingTimer.Stop()

	// Admission: an operation the user already interrupted must not reach the
	// provider at all. The intent is visible before the interruption worker
	// cancels the context (session_test.go's intent-precedes-signal test pins
	// that ordering), so checking here is what keeps a stale request off the
	// wire instead of racing the cancellation. A request that starts and is
	// cancelled mid-flight is handled by the stream loop's drain below.
	if err := session.CheckSteering(ctx); errors.Is(err, session.ErrSendNow) {
		return chatResult{}, session.ErrSendNow
	}

	// A fresh detector per attempt: the first attempt's verdict says nothing
	// about whether the nudge worked.
	det := newLoopDetector()
	var loopSnippet string

	var tools []schema.ToolDefinition
	toolChoice := ""
	if r.NativeTools {
		switch {
		case includeNativeTools:
			tools = r.buildToolDefinitions()
		case !r.toolChoiceNoneRejected(p.Name()):
			// A tools-disabled call keeps the definitions so its prefix
			// matches the loop's; tool_choice "none" forbids calls. See
			// chatWithRetryNoNativeTools for the fallback.
			tools = r.buildToolDefinitions()
			toolChoice = "none"
		}
	}
	// responseFormat is passed in from RunTask (or a caller in the chain)
	// so that per-turn mutations (e.g. JSON-mode escalation after parse
	// failures) do not leak across RunTask calls on the same *Runner.

	// Gate the thinking effort on the provider's reasoning capability: a
	// preset thinking value must not be sent to a backend that does not
	// accept it. The drop is logged at warn — a preset configured for a
	// backend that cannot honor it is exactly the silent-failure class the
	// footer's reasoning indicator exists to surface, so it must leave a
	// trace in the session log.
	caps := p.Capabilities(ctx)
	thinking := r.turnRequestOptions.thinking
	if thinking != "" && !caps.Reasoning {
		r.State.Logger().Warn("thinking effort dropped: provider reports no reasoning capability",
			"provider", p.Name(),
			"model", model,
			"effort", thinking)
		thinking = ""
	}
	// Gate the temperature on the provider's temperature-locked capability:
	// a backend that only accepts its own fixed sampling temperature (e.g.
	// Kimi's coding endpoint accepts only 1.0) must not receive the routed
	// role default, a preset value, or a per-agent override. Like the
	// thinking drop above, the suppression is logged — once per provider —
	// so it is diagnosable from the session log. turnRequestOptions is left
	// untouched: only the wire request sees the nil.
	requestTemperature := r.turnRequestOptions.temperature
	if requestTemperature != nil && caps.TemperatureLocked {
		r.warnTemperatureLockedOnce(p.Name(), model, *requestTemperature)
		requestTemperature = nil
	}

	// The request is built as a value so the inspection snapshot describes
	// what was actually sent, after every capability gate above.
	req := schema.ChatRequest{
		Model:           model,
		Messages:        messages,
		Stream:          true,
		MaxTokens:       r.turnRequestOptions.maxTokens,
		ContextWindow:   r.turnRequestOptions.contextWindow,
		ResponseFormat:  responseFormat,
		Tools:           tools,
		ToolChoice:      toolChoice,
		Thinking:        thinking,
		ThinkingOptions: r.turnRequestOptions.thinkingOptions,
		Temperature:     requestTemperature,
		// The same source the request gate consulted: refs that resolve there
		// resolve here, so a dropped one is genuinely gone and a kept one
		// genuinely has bytes.
		ImageSource: r.ImageSource,
	}
	attemptID := r.captureRequestInspection(p, model, req)

	// The submission point. Everything staged is persisted and acknowledged
	// here, immediately before the request goes out: this is the only instant
	// at which "the model has been given this text" is true. A cancellation
	// that lands after this leaves the entry submitted, so the retry writes
	// nothing twice.
	r.commitSteeringSubmission()
	// The watchdog starts before the request goes out so it covers
	// time-to-first-byte, not only streaming. The stream loop stamps
	// lastEvent on every event, including ChatEventProgress for tool-argument
	// pieces and heartbeats.
	var lastEvent atomic.Int64
	lastEvent.Store(r.Now().UnixNano())
	watchdogDone := make(chan struct{})
	var watchdog sync.WaitGroup
	watchdog.Add(1)
	// Joined before this attempt returns, not merely signalled. The watchdog
	// samples the runner's reloadable timing fields (IdleTimeout), and a
	// goroutine outliving the attempt would read them while a live config
	// reload (Runner.CopyFrom) writes them — a data race on any reload that
	// lands just after a request.
	defer func() {
		close(watchdogDone)
		watchdog.Wait()
	}()
	go func() {
		defer watchdog.Done()
		r.watchIdle(ctx, cancelIdle, &lastEvent, watchdogDone)
	}()
	// The send boundary: every provider request this runner sends is observed
	// here, retries and reconnects included. A request whose response carries
	// no usage report is counted as a gap so partial totals stay visible.
	var usage *schema.TokenUsage
	r.noteRequestAttempt()
	events, err := p.Chat(ctx, req)
	if err != nil {
		r.noteUsageGap()
	}
	if err != nil && !r.turnRequestOptions.visionForced && carriesImages(req.Messages) && isVisionRejection(err) {
		// A provider that refuses image input is recoverable: the turn is
		// worth more without its screenshots than not at all. Retried once,
		// here, before the failure is classified — and the learned fact is
		// persisted only when the retry actually succeeds, so a rejection
		// the text-only request shares (a bad key, a dead endpoint) is not
		// mislabelled as "this model is blind".
		if retryMsgs, ok := withoutImages(req.Messages); ok {
			retryReq := req
			retryReq.Messages = retryMsgs
			r.noteRequestAttempt()
			retryEvents, retryErr := p.Chat(ctx, retryReq)
			if retryErr != nil {
				r.noteUsageGap()
			}
			if retryErr == nil {
				// Latch the decision for the REST of this turn. The images that
				// triggered the refusal are still on the wire (this turn's own
				// tool results, a later screenshot), so without the latch every
				// subsequent step re-sends them, re-pays the refusal and re-runs
				// this retry. visionOff is what gateRequestImages reads to drop
				// image-bearing tool results before the request goes out.
				r.turnRequestOptions.visionOff = true
				r.recordVisionRejection(p.Name(), model) // persist the fact
				r.noteVisionRetry()                      // a user-visible notice
				events, err = retryEvents, nil
			} else if !isVisionRejection(retryErr) {
				// The text-only retry failed for an unrelated reason — a bad
				// key, a dead endpoint, a cancelled context. Surface THAT error
				// instead of the image refusal: the refusal no longer explains
				// the failure, and reporting it would send the user looking for
				// a vision setting that is not the problem.
				err = retryErr
			}
		}
	}
	if err != nil {
		// The adapter runs the HTTP request inside Chat, so a bound that fires
		// before the first event (time-to-first-byte, or the ceiling) surfaces
		// here as a generic transport error — "Post ...: context canceled" —
		// and never reaches the stream loop's classification. Map the cause
		// here too, or the turn dies with a bare cancellation that the retry
		// ladder refuses to retry and the reconnect wait does not recognise.
		err = r.classifyRequestError(ctx, model, err)
		r.State.SetRequestInspectionOutcome(attemptID, session.InspectionOutcome{
			Status: inspectionStatusFor(ctx, err),
			Err:    err.Error(),
		})
		return chatResult{}, err
	}
	r.State.SetRequestInspectionOutcome(attemptID, session.InspectionOutcome{
		Status: session.InspectionStreaming,
	})
	// The stream is now this attempt's response: a completion that carries no
	// provider usage report is a gap in the token totals, whichever way the
	// stream ends below.
	defer func() {
		if usage == nil {
			r.noteUsageGap()
		}
	}()

	r.State.BeginStreaming()
	started := r.Now()
	// Seed the status label with what the agent last said it was doing;
	// live thinking lines replace it as they complete below.
	label := r.State.LatestNarrationLine()
	if label == "" {
		label = "thinking..."
	}
	r.State.SetActivity(session.Activity{Kind: session.ActivityThinking, Label: label, StartedAt: started})
	defer r.State.EndStreaming()
	defer r.State.SetActivity(session.Activity{Kind: session.ActivityIdle})

	var sb strings.Builder
	var thinkingBuf strings.Builder
	var reasoningItems []schema.ReasoningItem
	var quota *schema.QuotaInfo
	var toolCalls []schema.ToolCall
	var finishReason string
	// partial names the tool call whose arguments were still streaming when
	// the attempt ended, if any. It is never executed.
	var partial *partialToolCall
	// toolProgressLabeledAt throttles the "writing <tool> …" activity label
	// to at most one update per toolProgressLabelInterval.
	var toolProgressLabeledAt time.Time
	// sawDone records a protocol completion event. A stream whose channel
	// closes without one never completed, whatever the adapter did or did not
	// emit: the defensive half of the AUD-08 contract.
	var sawDone bool
	// interruptedErr carries the adapter's detail for a stream it reported as
	// interrupted (schema.ChatEventInterrupted).
	var interruptedErr error
	// steeringAbort marks a stream the user's interruption ended. Once set the
	// loop only drains: the provider's own goroutine still has to be allowed to
	// finish its last send and close the channel, and the usage it reported on
	// the way out is real evidence worth keeping. The partial text and tool
	// calls are NOT: a response the user cancelled must contribute nothing
	// executable to the turn.
	steeringAbort := false
	for event := range events {
		lastEvent.Store(r.Now().UnixNano())
		// The first event proves the main request is in flight, which is the
		// condition for issuing the title call. Later events are no-ops.
		r.dispatchOffPathTitle()
		if loopSnippet != "" {
			// Drain rather than break. No backend selects on ctx.Done() in
			// its stream loop, so the channel closes transitively instead:
			// each request body is bound to the attempt context by
			// http.NewRequestWithContext (openai_compatible.go:250,
			// ollama_native.go:339, anthropic.go:349), so cancel() fails the
			// body read, the decode loop ends, and the goroutine makes one
			// last unconditional send on its unbuffered channel
			// (openai_compatible.go:266, ollama_native.go:355,
			// anthropic.go:365) before its deferred close(events) runs.
			// Breaking instead would leave it blocked on that send forever.
			continue
		}
		if steeringAbort {
			// Same drain rule as above, for the same reason: a break here
			// leaks the sender. Usage is still accepted — the provider really
			// reported those tokens — but a later event must not wipe what an
			// earlier one already reported.
			if event.Type == schema.ChatEventDone {
				if event.Usage != nil {
					usage = event.Usage
				}
				if event.Quota != nil {
					quota = event.Quota
				}
			}
			continue
		}
		switch event.Type {
		case schema.ChatEventDelta:
			if event.Kind == schema.DeltaThinking {
				r.State.AppendThinking(event.Delta)
				thinkingBuf.WriteString(event.Delta)
				if loopSnippet == "" {
					if looped, repeated := det.feed(event.Delta); looped {
						loopSnippet = repeated
						r.State.Logger().Warn("thinking loop detected; aborting stream",
							"provider", p.Name(),
							"model", model,
							"thinking_bytes", thinkingBuf.Len(),
							"snippet", truncateForLog(repeated))
						r.noteThinkingLoopAbort(p.Name(), model)
						// Cancelling the attempt context is the whole abort. It does
						// not reach the stream loop directly — see the drain
						// comment below for the real chain — but the ctx-bound
						// request body fails on the next read, which closes the
						// channel and ends the range. The cause is the loop
						// sentinel so the post-loop check cannot mistake this for
						// an idle or ceiling abort.
						cancelIdle(errThinkingLoop)
					}
				}
				// Update the status label only at newline boundaries: a
				// completed line is stable, while the in-progress line would
				// flicker and flood the event broker with a publish per
				// token.
				if strings.ContainsRune(event.Delta, '\n') {
					if line := lastCompleteLine(thinkingBuf.String()); line != "" {
						r.State.SetActivity(session.Activity{Kind: session.ActivityThinking, Label: line, StartedAt: started})
					}
				}
			} else {
				sb.WriteString(event.Delta)
			}
		case schema.ChatEventProgress:
			if event.ToolName != "" {
				partial = &partialToolCall{Name: event.ToolName, Bytes: event.ToolArgBytes}
				if r.State != nil && (toolProgressLabeledAt.IsZero() || r.Now().Sub(toolProgressLabeledAt) >= toolProgressLabelInterval) {
					r.State.SetActivity(session.Activity{
						Kind:      session.ActivityTool,
						Label:     fmt.Sprintf("writing %s … %d KB", event.ToolName, (event.ToolArgBytes+1023)/1024),
						StartedAt: started,
					})
					toolProgressLabeledAt = r.Now()
				}
			}
		case schema.ChatEventError:
			r.State.SetRequestInspectionOutcome(attemptID, session.InspectionOutcome{
				Status: inspectionStatusFor(ctx, event.Err),
				Err:    event.Err.Error(),
			})
			if steeringAbortedAttempt(ctx, event.Err) {
				// The user's interruption is what ended this stream, so it
				// carries the turn's distinct signal instead of the transport
				// error the cancelled request produced.
				steeringAbort = true
				continue
			}
			// Return what the stream already delivered. A single undecodable
			// SSE chunk aborts the stream (openai_compatible.go:338), and the
			// deltas before it can amount to a complete, parseable action.
			// Discarding them turns a recoverable hiccup into a failed turn.
			return chatResult{Text: sb.String(), ToolCalls: toolCalls, FinishReason: finishReason, PartialTool: partial}, r.classifyStreamError(ctx, model, event.Err)

		case schema.ChatEventInterrupted:
			// The adapter saw its stream end before the provider's protocol
			// announced completion. The text that arrived is real output, but
			// this is not an answer: no tool call and no finish reason are
			// taken from it, and the caller gets the interruption error below.
			interruptedErr = event.Err
			if event.Usage != nil {
				usage = event.Usage
			}
			if event.Quota != nil {
				quota = event.Quota
			}
		case schema.ChatEventDone:
			sawDone = true
			// A completion that arrives after the user's interruption is the
			// response of a request the turn has already abandoned: it is not
			// this turn's to take. Switch to draining instead, keeping the
			// usage it reported — those tokens were really spent — and
			// dropping the tool calls and text that came with them.
			if errors.Is(session.CheckSteering(ctx), session.ErrSendNow) {
				steeringAbort = true
				if event.Usage != nil {
					usage = event.Usage
				}
				if event.Quota != nil {
					quota = event.Quota
				}
				continue
			}
			usage = event.Usage
			toolCalls = event.ToolCalls
			finishReason = event.FinishReason
			quota = event.Quota
			// The adapter leaves Provider and Model empty: it does not know
			// which route the call resolved to. Stamp them here so replay can
			// match items to the request that produced them.
			for _, it := range event.ReasoningItems {
				it.Provider = p.Name()
				it.Model = model
				reasoningItems = append(reasoningItems, it)
			}
		}
	}
	if loopSnippet != "" {
		r.State.SetRequestInspectionOutcome(attemptID, session.InspectionOutcome{
			Status: session.InspectionCancelled,
			Err:    errThinkingLoop.Error(),
		})
		return chatResult{}, fmt.Errorf("%w: %q", errThinkingLoop, truncateForLog(loopSnippet))
	}
	// A bound fired and the channel closed without an error event: report
	// which one rather than a clean completion. Steering is excluded so a
	// user interruption is never relabelled.
	if !steeringAbort && !errors.Is(session.CheckSteering(ctx), session.ErrSendNow) {
		if cause := context.Cause(ctx); errors.Is(cause, errIdleTimeout) || errors.Is(cause, errRequestCeiling) {
			return chatResult{Text: sb.String(), ToolCalls: toolCalls, FinishReason: finishReason, PartialTool: partial}, r.classifyStreamError(ctx, model, cause)
		}
	}
	// A stream whose channel closed with no terminal event is not a
	// completion, whatever the adapter did or did not emit: the defensive
	// half of the AUD-08 contract, independent of ChatEventInterrupted.
	// Nothing buffered is executable — no tool call, no finish reason — and
	// the partial text is returned only for the runner to preserve as a
	// salvaged fragment.
	interrupted := !sawDone && !steeringAbort && !errors.Is(session.CheckSteering(ctx), session.ErrSendNow)
	interruptionDetail := "stream ended without a completion event"
	if interruptedErr != nil {
		interruptionDetail = interruptedErr.Error()
	}
	// The stream ended: completion as far as the adapter is concerned, not an
	// acknowledgement from a server. A cancelled context still wins, so a
	// provider that finishes a request the user stopped is not shown as done.
	//
	// A clean end after the user interrupted is exactly that case: the server
	// answered a request the turn has already abandoned. It is still a steering
	// end, and its response is discarded for the same reason an errored one is —
	// it was never accepted by the turn, so it must not become an executable
	// answer or tool call. The usage it reported, by contrast, is real and is
	// kept below.
	steering := steeringAbort || errors.Is(session.CheckSteering(ctx), session.ErrSendNow)
	if steering {
		// The attempt's outcome is cancellation by steering, whatever shape
		// the stream's ending took — an error, an error then a completion, or
		// just a completion. Recorded here rather than at each branch so the
		// snapshot cannot disagree with the signal the caller receives.
		r.State.SetRequestInspectionOutcome(attemptID, session.InspectionOutcome{
			Status: session.InspectionCancelled,
			Err:    session.ErrSendNow.Error(),
		})
	} else if interrupted {
		r.State.SetRequestInspectionOutcome(attemptID, session.InspectionOutcome{
			Status: session.InspectionFailed,
			Err:    interruptionDetail,
		})
	} else {
		r.State.SetRequestInspectionOutcome(attemptID, session.InspectionOutcome{
			Status: inspectionStatusFor(ctx, nil),
		})
	}
	if r.UsageObserver != nil && usage != nil {
		r.UsageObserver(*usage)
	}
	if quota != nil {
		r.withStats(func(s *turnStats) { s.quota = quota })
		if r.QuotaObserver != nil {
			r.QuotaObserver(*quota)
		}
	}
	if r.CalibrationObserver != nil && usage != nil {
		r.CalibrationObserver(messages, usage.PromptTokens)
	}
	if usage != nil && usage.PromptTokens > 0 {
		r.notePromptTokens(messages, usage.PromptTokens)
	}
	if usage != nil {
		r.withStats(func(s *turnStats) {
			s.m.PromptTokens += usage.PromptTokens
			s.m.CompletionTokens += usage.CompletionTokens
			s.m.ReasoningTokens += usage.ReasoningTokens
			s.m.CacheReadTokens += usage.CacheReadTokens
			s.m.CacheWriteTokens += usage.CacheWriteTokens
		})
	}
	if interrupted {
		// The turn does not complete: the provider never announced it. The
		// partial text is returned with the error so the runner can preserve
		// it as a salvaged, non-final fragment.
		return chatResult{Text: sb.String()}, fmt.Errorf("%w: %s", errStreamInterrupted, interruptionDetail)
	}
	if steering {
		// Usage and quota above are already recorded; only the response is
		// discarded. The caller sees the turn's distinct signal, with nothing
		// salvageable in it, so its partial-response recovery ladder cannot
		// resurrect an answer the user stopped.
		return chatResult{}, session.ErrSendNow
	}
	return chatResult{Text: sb.String(), ToolCalls: toolCalls, FinishReason: finishReason, Reasoning: newReasoning(thinkingBuf.String(), reasoningItems)}, nil
}

// cutOffWriteNote tells the model its previous response was cut off while
// streaming a large tool call, so it continues the write in parts instead of
// repeating the whole content in one call.
func cutOffWriteNote(p partialToolCall) string {
	return fmt.Sprintf(
		"Your previous response was cut off while streaming the arguments of `%s` (%d KB). Do not repeat that call whole. Write the file in parts: `file.write` with the first part, then `file.edit` calls that each add one more part.",
		p.Name, (p.Bytes+1023)/1024)
}

// recordBestResult keeps res as the best partial response when it carries more
// text, and preserves the largest partial tool call seen across attempts, so a
// reconnect after a cut-off write still knows what was in flight even when the
// cut-off attempt produced no text at all.
func recordBestResult(best *chatResult, res chatResult) {
	stale := best.PartialTool
	if len(res.Text) > len(best.Text) {
		*best = res
	}
	if res.PartialTool != nil && (best.PartialTool == nil || res.PartialTool.Bytes > best.PartialTool.Bytes) {
		best.PartialTool = res.PartialTool
	}
	if best.PartialTool == nil {
		best.PartialTool = stale
	}
}

func (r *Runner) buildToolDefinitions() []schema.ToolDefinition {
	tools := r.Registry.List()
	// Aliased to satisfy the common OpenAI-compatible function-name
	// constraint (letters/digits/underscore/dash only, no dots) enforced by
	// some providers even though Marshal's own canonical tool names use
	// dots (e.g. "file.read"). See toolalias.go; normalizeToolName in
	// execute.go reverses this when a tool call comes back using the alias.
	nameToAlias := toolNameToAlias(tools)
	deferred := make(map[string]bool)
	for _, t := range r.Registry.ListDeferred() {
		deferred[t.Name] = true
	}
	loaded := make(map[string]bool)
	if r.State != nil {
		for _, name := range r.State.LoadedToolNames() {
			loaded[name] = true
		}
	}
	askMode := r.State != nil && r.State.InteractionState().Mode == interaction.ModeAsk
	defs := make([]schema.ToolDefinition, 0, len(tools))
	for _, tool := range tools {
		if tool.Internal {
			continue
		}
		// Deferred tools — MCP tools above the disclosure threshold and
		// low-use native tools (config.read, csv.inspect, json.query, shell.sudo) — are
		// hidden from the agent's prompt by default and only revealed once
		// the agent explicitly opts in via tools.select.
		if deferred[tool.Name] && !loaded[tool.Name] {
			continue
		}
		if askMode && !policy.ToolAvailableInAsk(tool) {
			continue
		}
		parameters := tool.Schema
		if len(parameters) == 0 {
			parameters = json.RawMessage(`{"type":"object"}`)
		}
		defs = append(defs, schema.ToolDefinition{
			Name:        nameToAlias[tool.Name],
			Description: tool.Description,
			Parameters:  parameters,
		})
	}
	return defs
}

// requestAttemptSeq numbers conversation attempts process-wide, so an outcome
// can only land on the snapshot of the attempt that produced it.
var requestAttemptSeq atomic.Uint64

// captureRequestInspection copies the request into the state's inspection
// snapshot and returns the attempt ID the outcome must carry. The session
// package bounds the copy. Nothing here logs: a request's content is the
// user's conversation.
func (r *Runner) captureRequestInspection(p provider.Provider, model string, req schema.ChatRequest) uint64 {
	attemptID := requestAttemptSeq.Add(1)
	r.State.SetRequestInspection(requestInspectionFor(r, p, model, req, attemptID))
	return attemptID
}

// requestInspectionFor converts a wire request into the inspection snapshot.
func requestInspectionFor(r *Runner, p provider.Provider, model string, req schema.ChatRequest, attemptID uint64) session.RequestInspection {
	snap := session.RequestInspection{
		AttemptID:  attemptID,
		At:         r.Now(),
		Provider:   p.Name(),
		Model:      model,
		Generation: r.State.Generation().ID,
		LeafID:     r.State.LeafID(),
		Options: session.InspectionOptions{
			Thinking:    req.Thinking,
			Streaming:   req.Stream,
			MaxTokens:   req.MaxTokens,
			Temperature: req.Temperature,
			ToolChoice:  req.ToolChoice,
		},
	}
	if req.ResponseFormat != nil {
		snap.Options.ResponseFormat = req.ResponseFormat.Type
	}

	snap.Messages = make([]session.InspectionMessage, 0, len(req.Messages))
	for i := range req.Messages {
		m := req.Messages[i]
		im := session.InspectionMessage{
			Role:       string(m.Role),
			Content:    m.Content,
			ToolCallID: m.ToolCallID,
		}
		if len(m.ToolCalls) > 0 {
			calls := make([]session.InspectionToolCall, 0, len(m.ToolCalls))
			for _, tc := range m.ToolCalls {
				calls = append(calls, session.InspectionToolCall{
					ID:   tc.ID,
					Name: tc.Name,
					Args: string(tc.Args),
				})
			}
			im.ToolCalls = calls
		}
		snap.Messages = append(snap.Messages, im)
	}

	snap.Tools = make([]session.InspectionTool, 0, len(req.Tools))
	for i := range req.Tools {
		t := req.Tools[i]
		snap.Tools = append(snap.Tools, session.InspectionTool{
			Name:        t.Name,
			Description: t.Description,
			Parameters:  string(t.Parameters),
		})
	}

	// The pack as it stood at dispatch. EstimatedTokens is an estimate of the
	// pack, not the model's context window.
	pack := r.State.ContextPack()
	snap.PackKnown = true
	snap.PackTokens = pack.TokenUsage.EstimatedTokens
	snap.PackWindow = pack.TokenUsage.MaxTokens
	snap.PackTruncated = pack.TokenUsage.Truncated
	snap.PackSections = len(pack.Sections)
	return snap
}

// inspectionStatusFor classifies an attempt's end for the inspection
// snapshot. A cancellation (the user stopping the turn, or the request
// timeout) is not a failure. The error is checked first; the context is a
// backstop for an adapter that swallows the cancellation or a provider that
// finishes a request the user abandoned.
func inspectionStatusFor(ctx context.Context, err error) session.InspectionStatus {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return session.InspectionCancelled
	}
	if ctx != nil && ctx.Err() != nil {
		return session.InspectionCancelled
	}
	if err != nil {
		return session.InspectionFailed
	}
	return session.InspectionCompleted
}

// truncateForLog bounds model output for a single log line. Parse failures log
// the raw text so a malformed response can be diagnosed after the fact; the
// cap keeps a runaway response from flooding the log file.
func truncateForLog(s string) string {
	const cap = 400
	s = strings.ReplaceAll(strings.TrimSpace(s), "\n", "\\n")
	if len(s) <= cap {
		return s
	}
	return s[:cap] + "…"
}

// lastCompleteLine returns the most recent newline-terminated non-empty
// line in s, or "" when no complete line exists. The partial line after the
// final newline is deliberately ignored: it is still being written and
// would flicker in the pinned status row.
func lastCompleteLine(s string) string {
	end := strings.LastIndexByte(s, '\n')
	if end <= 0 {
		return ""
	}
	lines := strings.Split(s[:end], "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return line
		}
	}
	return ""
}

// warnTemperatureLockedOnce logs the temperature suppression for a provider
// at most once per runner (a fresh session re-warns once, which keeps the
// warning visible without spamming it every turn).
func (r *Runner) warnTemperatureLockedOnce(providerName, model string, temperature float64) {
	r.temperatureLockedMu.Lock()
	defer r.temperatureLockedMu.Unlock()
	if r.temperatureLockedWarned == nil {
		r.temperatureLockedWarned = map[string]bool{}
	}
	if r.temperatureLockedWarned[providerName] {
		return
	}
	r.temperatureLockedWarned[providerName] = true
	r.State.Logger().Warn("temperature dropped: provider reports temperature is locked",
		"provider", providerName,
		"model", model,
		"temperature", temperature)
}

const (
	// DefaultCapacityMaxWait is the total wait a model call spends on a
	// provider's capacity, overload or rate-limit answers before failing.
	DefaultCapacityMaxWait = 5 * time.Minute
	capacityDelayMin       = 3 * time.Second
	capacityDelayBase      = 5 * time.Second
	capacityDelayMax       = 2 * time.Minute
)

// capacityMarkers are the phrases, in a provider's error code, type or
// message, that say it is full or limiting the caller rather than failing.
var capacityMarkers = []string{
	"capacity", "overload", "rate limit", "rate_limit", "ratelimit",
	"too many requests", "throttl", "server_busy", "server busy",
}

// isCapacityError reports whether err is a provider saying it is at capacity,
// overloaded or rate limiting: HTTP 429, 503 and 529, or an in-stream error
// whose code, type or message says so.
func isCapacityError(err error) bool {
	if err == nil {
		return false
	}
	var pe *provider.ProviderError
	if errors.As(err, &pe) {
		switch pe.StatusCode {
		case 429, 503, 529:
			return true
		}
		return false
	}
	var se *provider.StreamError
	if errors.As(err, &se) {
		text := strings.ToLower(se.Code + " " + se.Type + " " + se.Message)
		for _, m := range capacityMarkers {
			if strings.Contains(text, m) {
				return true
			}
		}
	}
	return false
}

// providerRetryAfter is the wait the provider named for err, or zero.
func providerRetryAfter(err error) time.Duration {
	var pe *provider.ProviderError
	if errors.As(err, &pe) {
		return pe.RetryAfter
	}
	var se *provider.StreamError
	if errors.As(err, &se) {
		return se.RetryAfter
	}
	return 0
}

// nextCapacityDelay is how long to wait before resending after the n-th
// capacity answer (n counts the waits already made), and false when the
// budget cannot cover another wait. The provider's Retry-After is honoured,
// clamped to a sane range; without one the wait doubles from 5s up to 1m.
func (r *Runner) nextCapacityDelay(err error, waited time.Duration, n int) (time.Duration, bool) {
	budget := r.CapacityMaxWait
	if budget == 0 {
		budget = DefaultCapacityMaxWait
	}
	if budget < 0 {
		return 0, false
	}
	delay := providerRetryAfter(err)
	if delay > 0 {
		delay = min(max(delay, capacityDelayMin), capacityDelayMax)
	} else {
		delay = min(capacityDelayBase<<min(n, 10), time.Minute)
	}
	if waited+delay > budget {
		return 0, false
	}
	return delay, true
}
