package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"

	"marshal/internal/app/config"
	"marshal/internal/llm/schema"
	"marshal/internal/oauth"
	"marshal/internal/redact"
)

// Codex wire constants. Every value here is transcribed from the codex CLI
// source tree (openai/codex @ 44fe510c) and confirmed against the live
// endpoint by the spike — see docs/codex-spike-findings-2026-09-14.md §3.
// Do not re-derive these from the article: the article's "whisker" header
// family and its "hardcoded system prompt" claim were both wrong.
const (
	// codexResponsesPath is appended to the provider base URL. The default
	// base URL is https://chatgpt.com/backend-api, giving the pinned
	// endpoint https://chatgpt.com/backend-api/codex/responses.
	codexResponsesPath = "/codex/responses"

	// codexOriginatorHeader and codexOriginator identify the client to the
	// endpoint. Codex sends codex_cli_rs; the endpoint accepts it and does
	// not reject marshal.
	codexOriginatorHeader = "originator"
	codexOriginator       = "codex_cli_rs"

	// codexAccountIDHeader carries the ChatGPT account id from the access
	// token's namespaced claim.
	codexAccountIDHeader = "ChatGPT-Account-ID"

	// codexSessionHeader names the conversation. ChatGPT picks the machine
	// that holds a conversation's cache from it (OpenAI's Codex client,
	// codex-rs/core/src/client.rs), so without it a session's requests keep
	// landing on cold ones.
	codexSessionHeader = "session-id"

	// codexAuthClaimPath is the namespaced claim holding the account id.
	codexAuthClaimPath = "https://api.openai.com/auth"

	// codexAccountIDClaim is the account-id key inside that claim.
	codexAccountIDClaim = "chatgpt_account_id"

	// codexPlanTypeClaim is the subscription plan key beside the account id.
	codexPlanTypeClaim = "chatgpt_plan_type"

	// codexErrorCodeHeader carries the machine-readable 401 reason, e.g.
	// "token_expired" or "invalid_token".
	codexErrorCodeHeader = "X-Openai-Ide-Error-Code"

	// codexIncludeReasoning is required on every request: the endpoint
	// returns 400 without it (spike §3).
	codexIncludeReasoning = "reasoning.encrypted_content"
	// codexSystemRole is the role ChatGPT takes runtime guidance under: it
	// refuses system-role input items.
	codexSystemRole = "developer"
)

// OpenAICodex is the ChatGPT-subscription backend. It speaks the Responses
// API (reusing the shared wire codec) against a pinned endpoint, with an
// OAuth bearer token instead of an API key.
//
// The endpoint is streaming-only and stateless: store=false and stream=true
// are hardcoded, matching codex itself.
type OpenAICodex struct {
	name             string
	baseURL          string
	engine           *oauth.Engine
	httpClient       *http.Client
	capabilities     schema.ProviderCapabilities
	reasoningSummary bool
	// staticModels is the template's fallback list. Models() prefers the
	// live catalog, then the disk cache, then this.
	staticModels []schema.ModelInfo
	// dataDir is the shared data directory holding the model cache. Empty
	// disables caching (the live fetch and static list still work).
	dataDir string
	// provCfg is the provider's config, used to hash the cache entry so a
	// repointed provider invalidates its cached list.
	provCfg config.ProviderConfig
	// sessionID seeds prompt_cache_key.
	sessionID string
	// cacheKeyRejected latches once the endpoint answers 400 naming
	// prompt_cache_key. Acceptance of the field is not live-verified, so a
	// rejection degrades to uncached requests instead of failing every call.
	cacheKeyRejected atomic.Bool
	// replayOff disables reasoning-item replay entirely (ReasoningFieldOff).
	replayOff bool
	// itemsRejected latches once the endpoint answers 400 naming a replayed
	// reasoning item, disabling replay for the rest of the process.
	itemsRejected atomic.Bool
}

// CodexOptions configures NewOpenAICodex.
type CodexOptions struct {
	Name             string
	BaseURL          string
	Engine           *oauth.Engine
	HTTPClient       *http.Client
	Capabilities     *schema.ProviderCapabilities
	ReasoningSummary bool
	StaticModels     []string
	// DataDir is the shared data directory for the model cache. Empty
	// disables caching.
	DataDir string
	// ProviderConfig is the config this provider was built from, used for
	// cache hashing.
	ProviderConfig config.ProviderConfig
	// SessionID is the stable per-conversation identifier; it seeds
	// prompt_cache_key so a session's requests reach a warm cache.
	SessionID string
	// ReasoningField chooses how prior reasoning is replayed. ReasoningFieldOff
	// disables replay entirely.
	ReasoningField string
}

// NewOpenAICodex constructs the codex backend. The engine must be non-nil:
// without it there is no way to obtain a token, and the provider would fail
// on every call.
func NewOpenAICodex(opts CodexOptions) (*OpenAICodex, error) {
	if opts.Name == "" {
		return nil, errors.New("openai_codex: name is required")
	}
	if opts.BaseURL == "" {
		return nil, errors.New("openai_codex: base URL is required")
	}
	if opts.Engine == nil {
		return nil, errors.New("openai_codex: OAuth engine is required")
	}
	hc := opts.HTTPClient
	if hc == nil {
		hc = defaultHTTPClient()
	}
	hc = withStaticHeaders(hc, opts.BaseURL, opts.ProviderConfig.Headers)
	caps := DefaultCapabilities()
	if opts.Capabilities != nil {
		caps = *opts.Capabilities
	}
	// The Codex endpoint rejects temperature overrides regardless of model.
	// Advertise the restriction even when constructed without config.
	caps.TemperatureLocked = true
	models := make([]schema.ModelInfo, 0, len(opts.StaticModels))
	for _, id := range opts.StaticModels {
		models = append(models, schema.ModelInfo{ID: id, OwnedBy: opts.Name, Fallback: true})
	}
	return &OpenAICodex{
		name:             opts.Name,
		baseURL:          strings.TrimRight(opts.BaseURL, "/"),
		engine:           opts.Engine,
		httpClient:       hc,
		capabilities:     caps,
		reasoningSummary: opts.ReasoningSummary,
		staticModels:     models,
		dataDir:          opts.DataDir,
		provCfg:          opts.ProviderConfig,
		sessionID:        opts.SessionID,
		replayOff:        opts.ReasoningField == ReasoningFieldOff,
	}, nil
}

func (p *OpenAICodex) Name() string { return p.name }

func (p *OpenAICodex) Capabilities(ctx context.Context) schema.ProviderCapabilities {
	return p.capabilities
}

// Models returns the model list via the live catalog → disk cache → static
// fallback chain. It never fails: an unreachable catalog degrades to the
// cached or static list rather than breaking the picker.
func (p *OpenAICodex) Models(ctx context.Context) ([]schema.ModelInfo, error) {
	return p.resolveModels(ctx), nil
}

// Chat posts a Responses request to the codex endpoint and streams the
// result back as ChatEvents.
//
// Error contract matches the other backends: HTTP-level failures return
// synchronously, in-stream failures arrive as one ChatEventError followed by
// channel close. A 401 is retried once through a forced token refresh before
// being surfaced as *oauth.ErrAuthRequired. A 400 naming prompt_cache_key is
// retried once without the key, and the key is dropped for later requests.
// A 400 naming a replayed reasoning item latches item replay off and retries
// once without them.
func (p *OpenAICodex) Chat(ctx context.Context, req schema.ChatRequest) (<-chan schema.ChatEvent, error) {
	// Filter once, at the top: every retry below re-posts the same req, so
	// this keeps them consistent. Reasoning items are replayed only to the
	// provider and model that produced them, and not at all when replay is
	// off or the endpoint has rejected them.
	req.Messages = schema.ReasoningItemsFor(req.Messages, p.name, req.Model)
	if p.replayOff || p.itemsRejected.Load() {
		req.Messages = schema.WithoutReasoningItems(req.Messages)
	}
	token, err := p.engine.TokenSource(ctx)
	if err != nil {
		return nil, err
	}

	resp, err := p.post(ctx, req, token)
	if err != nil {
		return nil, err
	}

	// A 401 on a token the engine still believes is valid means the server
	// disagrees (revoked, or expired early). Force one refresh and retry
	// before telling the user to log in again — unless another process has
	// already rotated the pair, in which case that token is used as is.
	if resp.StatusCode == http.StatusUnauthorized {
		_ = resp.Body.Close()
		token, err = p.engine.ForceRefreshAfterRejection(ctx, token)
		if err != nil {
			return nil, err
		}
		resp, err = p.post(ctx, req, token)
		if err != nil {
			return nil, err
		}
	}

	// The endpoint is strict about unknown fields. If it rejects
	// prompt_cache_key, remember that and retry the same request without it.
	if resp.StatusCode == http.StatusBadRequest && !p.cacheKeyRejected.Load() && p.sessionID != "" {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if strings.Contains(string(body), "prompt_cache_key") {
			p.cacheKeyRejected.Store(true)
			resp, err = p.post(ctx, req, token)
			if err != nil {
				return nil, err
			}
		} else {
			// Not ours: hand the body back so mapError reports it.
			resp.Body = io.NopCloser(bytes.NewReader(body))
		}
	}

	// Same shape for replayed reasoning items: a 400 that names one means
	// this endpoint will not take them, so drop them for the process and
	// retry the request once without them.
	sentItems := false
	for _, m := range req.Messages {
		if m.Reasoning != nil && len(m.Reasoning.Items) > 0 {
			sentItems = true
			break
		}
	}
	if resp.StatusCode == http.StatusBadRequest && sentItems && !p.itemsRejected.Load() {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		if isReasoningItemRejection(body) {
			if p.itemsRejected.CompareAndSwap(false, true) {
				slog.Default().Warn("provider rejected reasoning item replay; disabling it for this session",
					"provider", p.name)
			}
			req.Messages = schema.WithoutReasoningItems(req.Messages)
			resp, err = p.post(ctx, req, token)
			if err != nil {
				return nil, err
			}
		} else {
			// Not ours: hand the body back so mapError reports it.
			resp.Body = io.NopCloser(bytes.NewReader(body))
		}
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return nil, p.mapError(resp)
	}

	quota := quotaFromHeaders(resp.Header)
	// The quota headers are also the response reading: each answer updates the
	// process's newest reading for this provider, so an idle session still has
	// something to report and the status line keeps its own copy untouched.
	recordResponseUsage(p.name, quota)
	events := make(chan schema.ChatEvent)
	capture := newWireCapture(p.name)
	go p.stream(capture.wrap(resp.Body), capture, events, quota)
	return events, nil
}

// isReasoningItemRejection reports whether a 400 body names a replayed
// reasoning item. The accepted field names are not live-verified, so the
// match is deliberately broad: the opaque payload marker, a plain-language
// mention, and a reasoning-item id all count. The id is matched at a token
// boundary — a bare "rs_" substring also occurs inside unrelated words (for
// example "parameters_count"), and treating that as a reasoning-item
// rejection would disable item replay for the session over an unrelated 400.
func isReasoningItemRejection(body []byte) bool {
	s := string(body)
	return strings.Contains(s, "encrypted_content") ||
		strings.Contains(s, "reasoning item") ||
		responsesItemIDPattern.MatchString(s)
}

// responsesItemIDPattern matches a Responses item id such as rs_abc123.
var responsesItemIDPattern = regexp.MustCompile(`(^|[^a-zA-Z0-9_])rs_[a-zA-Z0-9]+`)

// post builds and sends one request. The body is rebuilt per attempt so the
// retry after a forced refresh is byte-identical.
func (p *OpenAICodex) post(ctx context.Context, req schema.ChatRequest, token string) (*http.Response, error) {
	// The endpoint is streaming-only; a caller asking for a non-streaming
	// response still gets an SSE body, so force the flag rather than
	// letting the wire disagree with the transport.
	req.Stream = true

	// Enforce the endpoint restriction for direct provider callers as well
	// as the agent loop, which gates temperature using our capabilities.
	req.Temperature = nil
	// The Codex backend keys server-side prompt caching on
	// prompt_cache_key (docs/codex-spike-findings-2026-09-14.md §3), as
	// the codex CLI does with its conversation id.
	// Skipped once the endpoint has rejected the field (see Chat).
	if p.cacheKeyRejected.Load() {
		req.PromptCacheKey = ""
	} else {
		req.PromptCacheKey = promptCacheKey(p.sessionID)
	}
	// Codex rejects system-role input items. Keep the leading harness prompt
	// in instructions and send later runtime guidance as developer messages.
	body, err := buildResponsesRequestBodyWithSystemRole(ctx, req, p.reasoningSummary, []string{codexIncludeReasoning}, codexSystemRole)
	if err != nil {
		return nil, fmt.Errorf("provider %q: %w", p.name, err)
	}
	writeRequestCapture(p.name, body)

	url := p.baseURL + codexResponsesPath
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("provider %q: build chat request: %w", p.name, err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "text/event-stream")
	httpReq.Header.Set("Authorization", "Bearer "+token)
	httpReq.Header.Set(codexOriginatorHeader, codexOriginator)
	if acct := accountIDFromAccessToken(token); acct != "" {
		httpReq.Header.Set(codexAccountIDHeader, acct)
	}
	// The cache-affinity header is separate from the body key: it is sent
	// even after the endpoint has rejected prompt_cache_key in the body.
	if key := promptCacheKey(p.sessionID); key != "" {
		httpReq.Header.Set(codexSessionHeader, key)
	}

	resp, err := p.httpClient.Do(httpReq)
	if err != nil {
		return nil, &RequestError{Provider: p.name, Op: "chat request failed", Err: err}
	}
	return resp, nil
}

// stream forwards the shared Responses stream, attaching quota state to the
// terminal Done event. The intermediate channel keeps the shared decoder
// unaware of quota entirely.
func (p *OpenAICodex) stream(body io.ReadCloser, capture *wireCapture, out chan<- schema.ChatEvent, quota *schema.QuotaInfo) {
	defer close(out)
	inner := make(chan schema.ChatEvent)
	go streamResponsesEvents(p.name, body, capture, inner)
	for ev := range inner {
		if ev.Type == schema.ChatEventDone && quota != nil {
			ev.Quota = quota
		}
		out <- ev
	}
}

// mapError converts a non-2xx response into a typed error.
//
// The codex endpoint uses two different error shapes (spike §3): 400s return
// {"detail":"..."} rather than the Responses-standard {"error":{...}}, and
// 401s return {"error":{...}} plus an X-Openai-Ide-Error-Code header. Both
// are handled, and a 401 becomes *oauth.ErrAuthRequired so the runner can
// offer re-authentication.
func (p *OpenAICodex) mapError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	text := strings.TrimSpace(string(body))

	if resp.StatusCode == http.StatusUnauthorized {
		reason := resp.Header.Get(codexErrorCodeHeader)
		if reason == "" {
			reason = "token rejected"
		}
		if text != "" {
			reason += ": " + text
		}
		return &oauth.ErrAuthRequired{ServerName: p.name, Reason: reason}
	}

	// 400-style {"detail": "..."} — surface the detail alone, since the raw
	// JSON wrapper is noise in the transcript.
	var detail struct {
		Detail string `json:"detail"`
	}
	if json.Unmarshal(body, &detail) == nil && detail.Detail != "" {
		return &ProviderError{Provider: p.name, StatusCode: resp.StatusCode, Body: detail.Detail}
	}
	return &ProviderError{Provider: p.name, StatusCode: resp.StatusCode, Body: text}
}

// accountIDFromAccessToken extracts chatgpt_account_id from the access
// token's namespaced claim. The token is a JWT; only the payload is decoded
// (base64url, no signature verification) because the value is used as a
// request header, not as a trust decision.
//
// Returns "" for an opaque token or any malformed input — the caller omits
// the header rather than failing the request.
func accountIDFromAccessToken(token string) string {
	acct := codexAuthClaimString(token, codexAccountIDClaim)
	if acct == "" {
		return ""
	}
	// The account id is a stable account identifier; mask it in logs and
	// exports the same way the token itself is masked.
	redact.RegisterSecret(acct)
	return acct
}

// codexAuthClaimString extracts one string value from the namespaced auth
// claim in an access token's payload. Only the payload is decoded (base64url,
// no signature verification), and a malformed token or a missing value yields
// "".
func codexAuthClaimString(token, key string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		return ""
	}
	auth, ok := claims[codexAuthClaimPath].(map[string]any)
	if !ok {
		return ""
	}
	v, _ := auth[key].(string)
	return v
}
