package schema

import "time"

// The two sources a usage reading can come from. A response reading costs
// nothing and arrives as a side effect of a turn; a poll reading is asked for.
const (
	// UsageSourceResponse is a reading read from a provider's own response.
	UsageSourceResponse = "response"
	// UsageSourcePoll is a reading a provider's usage endpoint answered.
	UsageSourcePoll = "poll"
)

// UsageReading is one provider's plan usage in the one shape every provider
// reports it in (subscription usage design U1). It belongs to a configured
// provider, and it is what a limit is reasoned about from: windows carry the
// consumption, balances the money.
//
// A field the provider did not report is absent, never zero. A window or
// balance that exists is one the provider named; a fraction of 0 is a real
// reading (nothing used), which is why the windows and balances are slices and
// the resets and allowances are pointers.
type UsageReading struct {
	// Provider is the configured provider's name, as the user sees it.
	Provider string
	// Plan is the plan the provider names, e.g. "plus". Empty when it names
	// none: a plan is never a zero-valued number, so "" is unambiguous here.
	Plan string
	// Windows are the limits consumed so far, in the provider's own order.
	Windows []UsageWindow
	// Balances are the money left, in the provider's own order.
	Balances []UsageBalance
	// ObservedAt is when the reading was taken.
	ObservedAt time.Time
	// Source is UsageSourceResponse or UsageSourcePoll.
	Source string
}

// UsageWindow is one limit's consumption. Its fraction is stored as used, not
// remaining — Codex reports used and Ollama reports remaining, and one
// direction keeps every comparison against a limit simple.
type UsageWindow struct {
	// Label names the window the provider reported, e.g. "5 hours", "week",
	// "month". It is the provider's length in words, never a Marshal invention.
	Label string
	// Used is how much of the window is consumed, from 0 (nothing) to 1 (full).
	Used float64
	// ResetsAt is when the window resets, when the provider said.
	ResetsAt *time.Time
	// Limited is the provider's own status: true when it reported the limit
	// used up. It is a pointer because "not limited" and "not reported" are
	// different answers; no reader derives it from Used == 1.
	Limited *bool
}

// UsageBalance is one balance in a currency.
type UsageBalance struct {
	// Label names the balance, e.g. "included" or "purchased".
	Label string
	// Remaining is the balance left.
	Remaining float64
	// Allowance is the amount the balance is out of, when the provider said.
	Allowance *float64
	// Currency is the balance's currency, e.g. "USD".
	Currency string
}
