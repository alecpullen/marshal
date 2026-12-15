package agent

import (
	"testing"

	"marshal/internal/llm/pricing"
	"marshal/internal/llm/routing"
)

// strixPrices are the two rates the live miss was observed with, keyed the way
// strix's config keys them: the provider prefix, and the `:0813` tag that is
// part of the model id.
var strixPrices = routing.Config{
	RemoteAllowed:    true,
	ProviderBaseURLs: map[string]string{"ollama-cloud": "https://ollama.com"},
	DefaultModel:     "ollama-cloud/glm-5.3-flash",
	Overrides: map[string]routing.ModelOverride{
		"ollama-cloud/glm-5.3-flash":        {Pricing: &pricing.ModelPricing{InputPerMTokCents: 15, OutputPerMTokCents: 50}},
		"ollama-cloud/deepseek-v4-pro:0813": {Pricing: &pricing.ModelPricing{InputPerMTokCents: 66, OutputPerMTokCents: 198}},
	},
}

// TestBothPricedModelsResolveToStatedRates is the first half of the missed
// consent's reproduction: with strix's two overrides, neither price lookup comes
// back unknown. The parent resolves through the implementer slot and the child
// through the explicit pair, exactly as app.go's model resolver does, so the
// cost gate below has both rates to compare.
func TestBothPricedModelsResolveToStatedRates(t *testing.T) {
	r := routing.NewStaticRouter(strixPrices)
	parent, err := r.ResolveRole(routing.RoleImplementer)
	if err != nil {
		t.Fatalf("resolve the parent: %v", err)
	}
	child, err := r.ResolveExplicitModel("ollama-cloud/deepseek-v4-pro:0813", routing.RoleSubtask)
	if err != nil {
		t.Fatalf("resolve the child: %v", err)
	}
	parentRates := pricing.Lookup(parent.Preset.Provider, parent.Preset.Model, parent.Preset.Pricing, nil)
	childRates := pricing.Lookup(child.Preset.Provider, child.Preset.Model, child.Preset.Pricing, nil)
	parentKnown := pricing.Known(parent.Preset.Provider, parent.Preset.Model, parent.Preset.Pricing)
	childKnown := pricing.Known(child.Preset.Provider, child.Preset.Model, child.Preset.Pricing)
	if !parentKnown || !childKnown {
		t.Fatalf("a price lookup came back unknown: parent %v child %v", parentKnown, childKnown)
	}
	if parentRates.InputPerMTokCents != 15 || childRates.InputPerMTokCents != 66 {
		t.Fatalf("rates = %+v and %+v, want the two stated overrides", parentRates, childRates)
	}
	if !modelChangeNeedsConsent(parent.Preset.Model, parent.Preset.Provider, child.Preset.Model, child.Preset.Provider,
		modelPrice{rates: parentRates, known: parentKnown}, modelPrice{rates: childRates, known: childKnown}) {
		t.Fatal("a child at 4.4x the parent's rate needs no consent: the gate disagrees with its own rule")
	}
}

// TestModelCostConsentIsAskedWhateverTheAutoState is the second half: the gate
// above decided to ask, and the prompt is where the request disappeared. A
// factory implementer starts with the approval's implementerAuto, and with Auto
// on requestSubagentConsent answered "approved" itself, so no consent request
// ever reached the session — which is what strix recorded.
//
// A model-cost consent is a cost decision, not a workspace write: Auto is the
// person's standing grant for tool approvals, so it must not answer this one.
func TestModelCostConsentIsAskedWhateverTheAutoState(t *testing.T) {
	for _, tc := range []struct {
		name string
		auto bool
	}{
		{name: "Auto off", auto: false},
		{name: "Auto on, as a factory implementer starts", auto: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := runAgentRun(t, nil, tc.auto, `{"prompt":"x","description":"y","model":"ollama-cloud/deepseek-v4-pro:0813"}`)
			if !got.consent {
				t.Fatal("no consent was raised for a child at 4.4x the parent's rate")
			}
			if got.consentRisk != "model-cost-consent" {
				t.Fatalf("the consent carries risk %q, want model-cost-consent", got.consentRisk)
			}
			if got.started {
				t.Fatal("the child started before the person answered the cost consent")
			}
			if got.err == nil {
				t.Fatal("the denied consent did not settle the run")
			}
		})
	}
}
