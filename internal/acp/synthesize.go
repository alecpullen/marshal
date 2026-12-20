package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"marshal/internal/acpwire"
	"marshal/internal/agent"
	"marshal/internal/app/config"
	"marshal/internal/llm/pricing"
	"marshal/internal/llm/provider"
	"marshal/internal/llm/routing"
	"marshal/internal/llm/schema"
)

// hostSynthesizeAttemptTimeout bounds one synthesis attempt: the first answer,
// the schema downgrade, any repair turn and any transient retry each get this
// long. A model writing a ~10 KB report can legitimately take longer than a
// minute, and cutting it off surfaced as a stream that ended without a
// completion signal rather than as the deadline it was.
const hostSynthesizeAttemptTimeout = 90 * time.Second

// hostSynthesizeTimeout is the ceiling over the whole host/synthesize_report
// call, its repair retry and its transient retries included. Synthesis is
// transcription of a turn that has already finished, so a call still running
// after five minutes is a stuck provider, not slow work; the caller's own,
// possibly shorter, deadline still wins.
const hostSynthesizeTimeout = 5 * time.Minute

// SynthesizeReporter serves host/synthesize_report: it resolves which Marshal
// provider and model should answer, builds it from the user-global config, and
// runs the agent-side synthesis engine.
//
// It is deliberately not a session service. The method is stateless — it reads
// the user config, calls one model and answers — so a bridge can synthesize a
// reviewer's report without waking a parked implementer, without touching a
// worker's transcript or its cache-stable prompt prefix, and with the same path
// for a native, a containerized and an external ACP worker.
type SynthesizeReporter struct {
	// home is the user's home directory: the config manager's, so this answers
	// from exactly the config the host's other host-level methods answer from.
	home string
	// load reads the merged user-global config. It is the same load the host's
	// ConfigManager uses, and it is injectable so a test never reads the
	// developer's config.
	load func() (config.Config, error)
	// buildProvider constructs the provider the resolved route names. It
	// defaults to provider.NewFromConfigWithSession — the same wiring
	// config/probe_provider uses, credentials, OAuth refresh and the discovery
	// cache included — and is injectable so a test never opens a keychain or
	// reaches an endpoint. sessionID is the synthesis call's own conversation
	// identifier (see synthesizeSessionID).
	buildProvider func(name string, pc config.ProviderConfig, dataDir string, margin int, sessionID string) (provider.Provider, error)
}

// NewSynthesizeReporter builds the reporter over a ConfigManager, sharing its
// home directory and its config loader so both read one user config.
func NewSynthesizeReporter(m *ConfigManager) *SynthesizeReporter {
	r := &SynthesizeReporter{buildProvider: provider.NewFromConfigWithSession}
	if m != nil {
		r.home = m.home
		r.load = m.load
	}
	return r
}

// SynthesizeReport serves host/synthesize_report.
//
// The answer is the synthesized report with its Model stamped; everything else
// a FactoryReport carries — operationId, continuationId, baseSha, headSha — is
// the caller's to stamp, so no model output can invent or resurrect one.
func (r *SynthesizeReporter) SynthesizeReport(ctx context.Context, params json.RawMessage) (any, error) {
	// A $/cancel_request from the bridge ends the in-flight synthesis call,
	// so a superseded or abandoned turn's transcription does not keep a model
	// answering and spending tokens.
	runCtx, cancelReq := cancellable(ctx)
	defer cancelReq()
	var p acpwire.SynthesizeReportParams
	if err := decodeParams(params, &p, acpwire.MethodHostSynthesizeReport); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if err := validateSynthesizeParams(p); err != nil {
		return nil, invalidParamsError("%v", err)
	}
	if r.load == nil {
		return nil, serverErrorf("report synthesis: this host has no user config to resolve a provider from")
	}
	cfg, err := r.load()
	if err != nil {
		return nil, serverErrorf("report synthesis: read config: %v", err)
	}
	name, modelID, pc, err := resolveSynthesizeRoute(cfg, p.Routing)
	if err != nil {
		return nil, serverErrorf("report synthesis: %v", err)
	}
	build := r.buildProvider
	if build == nil {
		build = provider.NewFromConfigWithSession
	}
	prov, err := build(name, pc, config.DataDir(r.home), cfg.Agent.ThinkingBudgetMargin, synthesizeSessionID())
	if err != nil {
		return nil, serverErrorf("report synthesis: build provider %q: %v", name, err)
	}
	override := cfg.Models.Overrides[name+"/"+modelID]
	thinkingOpts := provider.ThinkingOptionsFor(config.DataDir(r.home), name, pc, modelID, override.ThinkingOptions)

	synthCtx, cancel := context.WithTimeout(runCtx, hostSynthesizeTimeout)
	defer cancel()
	res, err := agent.SynthesizeFactoryReport(synthCtx, prov, modelID, p, agent.SynthesizeOptions{
		ThinkingOptions: thinkingOpts,
		AttemptTimeout:  hostSynthesizeAttemptTimeout,
	})
	if err != nil {
		return nil, serverErrorf("report synthesis: %v", err)
	}
	res.Model = name + "/" + modelID
	// Price the measured synthesis usage with the same estimate the turn
	// metrics use, and give the call a durable usage identity so the bridge's
	// ledger counts it once. An unpriced model is reported as unpriced, never
	// as free; a [models.overrides.<ref>.pricing] entry prices it.
	if res.Usage != nil {
		rate := pricing.Lookup(name, modelID, override.Pricing, nil)
		res.Usage.CostMicroUSD = pricing.EstimateCostMicroUSD(schema.TokenUsage{
			PromptTokens:     res.Usage.PromptTokens,
			CompletionTokens: res.Usage.CompletionTokens,
			ReasoningTokens:  res.Usage.ReasoningTokens,
			CacheReadTokens:  res.Usage.CacheReadTokens,
			CacheWriteTokens: res.Usage.CacheWriteTokens,
		}, rate)
		res.Usage.Priced = pricing.Known(name, modelID, override.Pricing)
		res.Usage.UsageID = "synth-" + rand.Text()
	}
	return res, nil
}

// synthesizeSessionID names one synthesis call as a conversation of its own.
// A synthesis is a stateless chat request, but a provider can still require a
// conversation identifier on every chat request: OpenCode Zen refuses one
// without x-opencode-session (HTTP 400 MissingSessionID), which failed a
// factory implementer's finished turn at the report step. Each call gets a
// fresh identifier, since nothing is shared between two syntheses.
func synthesizeSessionID() string {
	return "marshal-synthesize-" + rand.Text()
}

// validateSynthesizeParams rejects a request the engine cannot answer at all,
// as invalid params rather than as a provider failure: a caller that sent no
// turn output has a bug upstream, not a model problem.
func validateSynthesizeParams(p acpwire.SynthesizeReportParams) error {
	switch strings.TrimSpace(p.Role) {
	case acpwire.SynthesizeRoleImplementer, acpwire.SynthesizeRoleReviewer:
	default:
		return errors.New(`"role" must be "implementer" or "reviewer"`)
	}
	if p.OCRContext != nil {
		if strings.TrimSpace(p.Role) != acpwire.SynthesizeRoleReviewer {
			return errors.New(`"ocrContext" is only for a reviewer: assisted OCR evidence belongs to a review`)
		}
		if strings.TrimSpace(p.OCRContext.RunID) == "" {
			return errors.New(`"ocrContext" requires a non-empty "runId"`)
		}
		if len([]byte(p.OCRContext.RunID)) > 256 {
			return errors.New(`"ocrContext.runId" exceeds its bound`)
		}
		if len(p.OCRContext.EvidenceIDs) > 40 {
			return errors.New(`"ocrContext.evidenceIds" names too many supplied ids`)
		}
		for _, id := range p.OCRContext.EvidenceIDs {
			id = strings.TrimSpace(id)
			if id == "" {
				return errors.New(`"ocrContext.evidenceIds" carries an empty id`)
			}
			if len([]byte(id)) > 64 {
				return errors.New(`"ocrContext.evidenceIds" carries an id past its bound`)
			}
		}
	}
	if strings.TrimSpace(p.FinalMessage) != "" {
		return nil
	}
	for _, msg := range p.RecentAssistantMessages {
		if strings.TrimSpace(msg) != "" {
			return nil
		}
	}
	return errors.New(`"finalMessage" is required, or at least one non-empty entry in "recentAssistantMessages"`)
}

// resolveSynthesizeRoute answers which configured Marshal provider and model
// synthesize this report.
//
// The caller's preference wins when it names a provider this host actually has
// configured. Otherwise — an empty routing, or a work item whose implementer is
// an external ACP agent rather than a Marshal provider — the host's own
// implementer slot answers, and then its default slot. Synthesis therefore
// never fails merely because the work ran on someone else's agent.
func resolveSynthesizeRoute(cfg config.Config, want *acpwire.SynthesizeRouting) (string, string, config.ProviderConfig, error) {
	router := routing.NewStaticRouter(cfg.RoutingConfig())
	if want != nil {
		if name, model, ok := routing.ParseModelRef(want.Model); ok {
			if pc, found := cfg.Providers[name]; found {
				if err := synthesizeRouteAllowed(router, name, model); err != nil {
					return "", "", config.ProviderConfig{}, err
				}
				return name, model, pc, nil
			}
		}
	}
	// The implementer role is the slot the design pins synthesis to (D2), and it
	// already falls back to [models] default when the role is unbound.
	route, err := router.ResolveRole(routing.RoleImplementer)
	if err != nil {
		// A model the privacy setting blocks is a refusal, not a reason to try
		// another slot: the turn's text — the final message, earlier messages,
		// the diff — must not reach a provider the user excluded, on a path where
		// agent runs and embeddings are refused.
		if errors.Is(err, routing.ErrRemoteProviderBlocked) {
			return "", "", config.ProviderConfig{}, fmt.Errorf("%w: the implementer model is remote and [privacy] remote_providers_allowed is false", err)
		}
	} else if pc, found := cfg.Providers[route.Preset.Provider]; found && route.Preset.Model != "" {
		return route.Preset.Provider, route.Preset.Model, pc, nil
	}
	// A config whose default names a provider the router did not resolve through
	// the role (a stale reference, an unbound role) can still answer — but under
	// the same privacy gate the router applies.
	if name, model, ok := routing.ParseModelRef(cfg.Models.Default); ok {
		if pc, found := cfg.Providers[name]; found {
			if err := synthesizeRouteAllowed(router, name, model); err != nil {
				return "", "", config.ProviderConfig{}, err
			}
			return name, model, pc, nil
		}
	}
	return "", "", config.ProviderConfig{}, errors.New("no configured Marshal provider available for report synthesis: add a model with /connect, or set [models] default")
}

// synthesizeRouteAllowed applies the remote-provider privacy gate to a model
// reference this handler resolved itself rather than through ResolveRole.
//
// The gate is the router's own, so synthesis refuses exactly what an agent run
// on the same model would refuse. Only the refusal is reported here: any other
// resolution difference (limits, overrides) is irrelevant to provider
// construction.
func synthesizeRouteAllowed(router *routing.StaticRouter, name, model string) error {
	_, err := router.ResolveExplicitModel(name+"/"+model, routing.RoleImplementer)
	if err != nil && errors.Is(err, routing.ErrRemoteProviderBlocked) {
		return fmt.Errorf("%w: report synthesis would send this turn's text to %s/%s and [privacy] remote_providers_allowed is false", err, name, model)
	}
	return nil
}
