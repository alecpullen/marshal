package contract

import "time"

// The plan-usage route (web/bridge/models.go): what each configured model
// provider reports of its subscription's limits. The types mirror
// acpwire's, because the route passes the agent's answer through
// unwritten. Day is the bridge's own: the agent reports only the windows,
// and the bridge adds how the plan's week or month is spread over its days.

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
	// Day is how the plan's week or month is spread over its days. The bridge
	// sets it. It is absent for a provider that reports neither.
	Day *ProviderDay `json:"day,omitempty"`
}

// ProviderDay is one plan window spread over its days. Every amount is a
// fraction of the window, 0 to 1.
type ProviderDay struct {
	// Window is the window's own label, "week" or "month".
	Window string `json:"window"`
	// On says the host holds the factory to the share.
	On bool `json:"on"`
	// Share is one day's share, Room what may be used today with what a person
	// added, and Today what was used so far.
	Share float64 `json:"share"`
	Room  float64 `json:"room"`
	Today float64 `json:"today"`
	// Later is about what each later day has when today's room is all used, 0 on
	// the last day.
	Later float64 `json:"later"`
	// DaysLeft counts today.
	DaysLeft int `json:"daysLeft"`
	// Past is what each earlier day of this window used, the oldest first.
	Past []ProviderDayUse `json:"past,omitempty"`
	// Added is how many more days' shares a person added for today.
	Added int `json:"added,omitempty"`
	// Ignored says a person dropped the share until the reset.
	Ignored bool `json:"ignored,omitempty"`
	// Used says today's room is used, so ordinary factory work does not start
	// here. It is false when On is.
	Used bool `json:"used"`
	// Until is when Used ends by itself: the next midnight, or the reset when
	// that is sooner.
	Until time.Time `json:"until"`
}

// ProviderDayUse is what one day used of a window.
type ProviderDayUse struct {
	Date string  `json:"date"` // 2026-12-29, in the host's own time
	Used float64 `json:"used"`
}

// The values of ProviderShareRequest.Action.
const (
	ProviderShareMore   = "more"   // one more day's share, for today
	ProviderShareIgnore = "ignore" // no share until the reset
	ProviderShareBack   = "back"   // undo both
)

// ProviderShareRequest is POST /api/models/usage/share.
type ProviderShareRequest struct {
	Provider string `json:"provider"`
	Action   string `json:"action"`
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
