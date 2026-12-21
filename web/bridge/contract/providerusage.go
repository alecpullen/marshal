package contract

// The plan-usage route (web/bridge/models.go): what each configured model
// provider reports of its subscription's limits. The types mirror
// acpwire's, because the route passes the agent's answer through
// unwritten.

// ProviderUsageAnswer is GET /api/models/usage's answer: one entry per
// configured provider that reports plan usage.
type ProviderUsageAnswer struct {
	Providers []ProviderUsage `json:"providers"`
}

// ProviderUsage is one provider's plan usage: its plan, the windows it
// reported, its balances, the age and source of the reading, and the sentence
// its last poll failed with.
type ProviderUsage struct {
	Provider   string         `json:"provider"`
	Plan       string         `json:"plan,omitempty"`
	Windows    []UsageWindow  `json:"windows,omitempty"`
	Balances   []UsageBalance `json:"balances,omitempty"`
	ObservedAt string         `json:"observedAt,omitempty"`
	Source     string         `json:"source,omitempty"`
	Error      string         `json:"error,omitempty"`
}

// UsageWindow is one limit's consumption in a plan usage reading. Limited is
// present only when the provider reported a status: true is its rate-limited.
type UsageWindow struct {
	Label   string  `json:"label"`
	Used    float64 `json:"used"`
	ResetAt string  `json:"resetsAt,omitempty"`
	Limited *bool   `json:"limited,omitempty"`
}

// UsageBalance is one balance in a plan usage reading. Allowance is a pointer
// because "out of nothing" and "out of an amount we do not know" differ.
type UsageBalance struct {
	Label     string   `json:"label"`
	Remaining float64  `json:"remaining"`
	Allowance *float64 `json:"allowance,omitempty"`
	Currency  string   `json:"currency,omitempty"`
}
