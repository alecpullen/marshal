package bridge

import (
	"encoding/json"
	"testing"
	"time"
)

// incidentCapacityMessage is the journalled recovery text of the turns that
// stopped on an in-stream capacity error from an OpenAI-compatible provider
// whose chunk carried no HTTP 429: the agent's rendering then dropped the
// provider's name.
const incidentCapacityMessage = `factory effect outcome uncertain: jsonrpc error -32000: server error: turn failed: The model is temporarily at capacity. Retry after the Retry-After interval with backoff.`

func routedItem(model string) FactoryItem {
	return FactoryItem{Approvals: []FactoryApproval{{Revision: 1, Config: FactoryConfig{
		ImplementerRouting: json.RawMessage(`{"model":"` + model + `"}`),
	}}}}
}

func TestProviderStreamErrorClassification(t *testing.T) {
	cases := []struct {
		name, msg, provider string
		after               time.Duration
		ok                  bool
	}{
		{name: "typed capacity stream error", msg: `server error: turn failed: provider "openscale" returned stream error (code "capacity", type "server_error"): The model is temporarily at capacity.`, provider: "openscale", ok: true},
		{name: "stream error with no code", msg: `server error: turn failed: provider "openscale" returned stream error: model overloaded, retry_after: 12`, provider: "openscale", after: 12 * time.Second, ok: true},
		{name: "anthropic overloaded", msg: `server error: turn failed: provider "anthropic" returned stream error (type "overloaded_error"): Overloaded`, provider: "anthropic", ok: true},
		{name: "stream rate limit", msg: `server error: turn failed: provider "x" returned stream error (code "rate_limit_exceeded"): slow down`, provider: "x", ok: true},
		{name: "an HTTP 503 at capacity", msg: `server error: turn failed: provider "x" returned HTTP 503: model at capacity`, provider: "x", ok: true},
		{name: "legacy bare form", msg: `server error: turn failed: The model is temporarily at capacity. Retry after the Retry-After interval with backoff.`, provider: "", ok: true},
		{name: "a stream error that is not a limit", msg: `server error: turn failed: provider "x" returned stream error (code "invalid_request"): bad schema`},
		{name: "a bare failure that is not a limit", msg: `server error: turn failed: tool loop detected`},
		{name: "an HTTP 400 mentioning capacity", msg: `server error: turn failed: provider "x" returned HTTP 400: at capacity of the schema`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			provider, after, ok := factoryProviderLimitText(tc.msg)
			if ok != tc.ok || provider != tc.provider || after != tc.after {
				t.Fatalf("got (%q, %s, %v), want (%q, %s, %v)", provider, after, ok, tc.provider, tc.after, tc.ok)
			}
		})
	}
	if limited := factoryProviderLimitOf(&rpcError{Code: -32603, Message: `turn failed: The model is at capacity`}); limited != nil {
		t.Fatal("a non-agent JSON-RPC code was classified as a limit")
	}
	if limited := factoryProviderLimitOf(&rpcError{Code: -32000, Message: `the model is at capacity`}); limited != nil {
		t.Fatal("a message that is not a failed turn was classified as a limit")
	}
}

func TestProviderLimitResolvesTheBareFormFromTheRoute(t *testing.T) {
	limited := factoryProviderLimitOf(&rpcError{Code: -32000, Message: `server error: turn failed: The model is temporarily at capacity.`})
	if limited == nil || limited.Provider != "" {
		t.Fatalf("bare form classified as %+v, want a limit with no provider yet", limited)
	}
	got := factoryResolveProviderLimit(limited, routedItem("openscale/deepseek-v4"))
	if got == nil || got.Provider != "openscale" {
		t.Fatalf("resolved to %+v, want the route's provider openscale", got)
	}
	if factoryResolveProviderLimit(limited, FactoryItem{}) != nil {
		t.Fatal("a limit with no derivable provider must stay unclassified, not guessed")
	}
}

func TestLegacyUncertainCapacityTurnIsRecognisedAsProviderLimited(t *testing.T) {
	at := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	item := routedItem("openscale/deepseek-v4")
	item.Effects = []FactoryEffect{{ID: "e1", Kind: "implement", Status: "uncertain", CreatedAt: at}}
	item.History = []FactoryEvent{{At: at.Add(time.Hour), Kind: "recovery", EffectID: "e1", Message: incidentCapacityMessage}}
	provider, ok := factoryProviderLimitedDispatch(item, item.Effects[0])
	if !ok || provider != "openscale" {
		t.Fatalf("got (%q, %v), want the journalled capacity failure settled against openscale", provider, ok)
	}
	// Without a route the provider is unknown: the turn stays a person's decision.
	bare := item
	bare.Approvals = nil
	if _, ok := factoryProviderLimitedDispatch(bare, bare.Effects[0]); ok {
		t.Fatal("settled a bare capacity failure with no route to name the provider")
	}
	// A named-provider journal settles on its own.
	named := item
	named.History = []FactoryEvent{{At: at.Add(time.Hour), Kind: "recovery", Message: `factory effect outcome uncertain: jsonrpc error -32000: server error: turn failed: provider "openscale" returned stream error (code "capacity"): at capacity`}}
	if p, ok := factoryProviderLimitedDispatch(named, named.Effects[0]); !ok || p != "openscale" {
		t.Fatalf("named form got (%q, %v)", p, ok)
	}
}
