package contract

// The plan usage each provider on a host reports (subscription usage design U4,
// plan 2 decisions 4 and 5): what turns are spending against a subscription —
// a five-hour window, a week, a monthly allowance — instead of against tokens.
// The daemon asks its agents for it and answers it at GET /api/models/usage.

// ProviderUsageList is GET /api/models/usage's answer: one entry per provider
// that reported a reading on this host, in provider-name order. A provider with
// no reading is absent rather than present with an empty meter.
type ProviderUsageList struct {
	Providers []ProviderUsage `json:"providers"`
}

// ProviderUsage is one provider's newest reading on this host, how old it is,
// and the sentence of the attempt that failed beside the last good reading.
type ProviderUsage struct {
	Provider string `json:"provider"`
	// Plan names the subscription, when the provider names one.
	Plan string `json:"plan,omitempty"`
	// Windows are the limits the plan counts against, each used as a fraction
	// from 0 (nothing spent) to 1 (full).
	Windows []UsageWindow `json:"windows,omitempty"`
	// Balances are the credit the plan holds, each in its own currency.
	Balances []UsageBalance `json:"balances,omitempty"`
	// ObservedAt is when the reading was made, RFC 3339.
	ObservedAt string `json:"observedAt,omitempty"`
	// Source is where the reading came from: "response" for one a provider's
	// own answer carried, "poll" for one its endpoint was asked for.
	Source string `json:"source,omitempty"`
	// AgeSeconds is how old the reading was when this answer was built, so a
	// client shows a stale reading as stale instead of as current. It is
	// measured here rather than sent by the agent: the bridge is the party
	// that knows when its own holdings were last refilled.
	AgeSeconds int64 `json:"ageSeconds"`
	// Error is the sentence of the newest attempt that failed, if it did. The
	// reading beside it is still the last one that succeeded.
	Error string `json:"error,omitempty"`
}

// UsageWindow is one limit's consumption. Used is stored as used rather than
// remaining because Codex reports used and Ollama Cloud reports remaining, and
// one direction keeps every comparison simple.
type UsageWindow struct {
	Label string `json:"label"`
	// Used runs from 0 (nothing spent) to 1 (the window is full).
	Used float64 `json:"used"`
	// ResetAt is when the window resets, RFC 3339, when the provider says.
	ResetAt string `json:"resetsAt,omitempty"`
}

// UsageBalance is one balance a reading reports. Allowance is a pointer because
// "nothing left" and "out of an amount the provider did not report" are
// different answers.
type UsageBalance struct {
	Label     string   `json:"label"`
	Remaining float64  `json:"remaining"`
	Allowance *float64 `json:"allowance,omitempty"`
	Currency  string   `json:"currency,omitempty"`
}
