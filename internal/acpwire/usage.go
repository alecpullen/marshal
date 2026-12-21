package acpwire

// MethodProviderUsage is config/provider_usage: the plan usage each configured
// provider reports on the session's host (subscription usage plan 1, task 3).
//
// It is an owner call, like the other config/ methods: it spends the host's
// own provider keys, so it is off contract.ContainerViewerMethods and a
// containerized agent's viewer cannot reach it.
const MethodProviderUsage = "config/provider_usage"

// ProviderUsageParams is config/provider_usage's params. Provider names one
// provider; empty asks about every configured provider.
type ProviderUsageParams struct {
	SessionID string `json:"sessionId"`
	Provider  string `json:"provider,omitempty"`
	// NoPoll answers only what this host's responses carried, and never asks a
	// provider's endpoint. The daemon's project children answer this way: one
	// agent per host polls, so a provider's own limit is spent once per host
	// rather than once per running child (subscription usage plan 2, decision
	// 2).
	NoPoll bool `json:"noPoll,omitempty"`
}

// ProviderUsageResult is config/provider_usage's answer: one entry per
// configured provider that reports usage, or the named one. A provider with no
// reader, and one that has never reported anything, is left out rather than
// answered with an empty meter.
type ProviderUsageResult struct {
	Providers []ProviderUsage `json:"providers"`
}

// ProviderUsage is one provider's answer: its newest reading, the sentence of a
// poll that failed, or both — a failed poll reports its error beside the last
// good reading. Times are RFC 3339 and fractions are numbers from 0 (nothing
// used) to 1 (the window is full).
type ProviderUsage struct {
	Provider   string         `json:"provider"`
	Plan       string         `json:"plan,omitempty"`
	Windows    []UsageWindow  `json:"windows,omitempty"`
	Balances   []UsageBalance `json:"balances,omitempty"`
	ObservedAt string         `json:"observedAt,omitempty"`
	Source     string         `json:"source,omitempty"`
	Error      string         `json:"error,omitempty"`
}

// UsageWindow is one limit's consumption in a reading. Limited is present only
// when the provider reported a status: true is its rate-limited, false its ok,
// and absent is a provider that reports none.
type UsageWindow struct {
	Label   string  `json:"label"`
	Used    float64 `json:"used"`
	ResetAt string  `json:"resetsAt,omitempty"`
	Limited *bool   `json:"limited,omitempty"`
}

// UsageBalance is one balance in a reading. Allowance is a pointer because
// "out of nothing" and "out of an amount we do not know" are different answers.
type UsageBalance struct {
	Label     string   `json:"label"`
	Remaining float64  `json:"remaining"`
	Allowance *float64 `json:"allowance,omitempty"`
	Currency  string   `json:"currency,omitempty"`
}
