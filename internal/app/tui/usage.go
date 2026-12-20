package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"marshal/internal/acpwire"
	"marshal/internal/strutil"
)

// usageRefreshInterval is how often the TUI asks the host for the active
// provider's plan usage. A provider's own hold is a minute, so a shorter
// tick would only answer from the host's cache.
const usageRefreshInterval = time.Minute

// usageStaleAfter is the age at which a reading is stale (design U5). A stale
// reading is shown, with its age in place of the countdown.
const usageStaleAfter = 10 * time.Minute

// usageTickMsg asks again for the active provider's usage.
type usageTickMsg struct{}

// usageTickCmd asks for the active provider's usage after delay. Startup
// passes zero, so the first ask travels the same path as every later one.
func usageTickCmd(delay time.Duration) tea.Cmd {
	return tea.Tick(delay, func(time.Time) tea.Msg { return usageTickMsg{} })
}

// usageMsg is one answer to an ask, numbered with the generation it was
// asked for.
type usageMsg struct {
	gen     uint64
	reading *acpwire.ProviderUsage
}

// usageTime parses an RFC 3339 timestamp from a reading, returning the zero
// time for an empty or malformed one.
func usageTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

// usageWindowRank orders the labels a reading carries: the shortest window
// first, then week, then month. A label this build does not know ranks after
// every known one.
func usageWindowRank(label string) int {
	switch label {
	case "5 hours":
		return 0
	case "week":
		return 1
	case "month":
		return 2
	}
	return 3
}

// shortestUsageWindow returns the window the status line draws: the shortest
// labelled window of u, or nil when u has none.
func shortestUsageWindow(u *acpwire.ProviderUsage) *acpwire.UsageWindow {
	if u == nil || len(u.Windows) == 0 {
		return nil
	}
	best := 0
	for i := 1; i < len(u.Windows); i++ {
		if usageWindowRank(u.Windows[i].Label) < usageWindowRank(u.Windows[best].Label) {
			best = i
		}
	}
	return &u.Windows[best]
}

// usageAge is how long ago the reading was observed, or zero when the
// reading carries no observation time.
func usageAge(u *acpwire.ProviderUsage, now time.Time) time.Duration {
	if u == nil {
		return 0
	}
	observed := usageTime(u.ObservedAt)
	if observed.IsZero() {
		return 0
	}
	if age := now.Sub(observed); age > 0 {
		return age
	}
	return 0
}

// usageCountdown is the time until w resets, or zero when the window
// reported no reset or its reset has passed.
func usageCountdown(w acpwire.UsageWindow, now time.Time) time.Duration {
	reset := usageTime(w.ResetAt)
	if reset.IsZero() {
		return 0
	}
	if left := reset.Sub(now); left > 0 {
		return left
	}
	return 0
}

// usageSegment renders the active provider's shortest window for the status
// line, or "" when there is no window to draw: "⚡ 61% 4h7m plus". A
// limited window appends the word, and a stale reading swaps the countdown
// for its age.
func usageSegment(u *acpwire.ProviderUsage, now time.Time) string {
	w := shortestUsageWindow(u)
	if w == nil {
		return ""
	}
	seg := fmt.Sprintf("⚡ %d%%", int(math.Round(w.Used*100)))
	if w.Limited != nil && *w.Limited {
		seg += " limited"
	}
	if usageAge(u, now) >= usageStaleAfter {
		seg += " " + strutil.CompactDuration(usageAge(u, now)) + " ago"
	} else if left := usageCountdown(*w, now); left > 0 {
		seg += " " + strutil.CompactDuration(left)
	}
	if u.Plan != "" {
		seg += " " + u.Plan
	}
	return seg
}

// usageWindowLine renders one window for the roster's footer: "5 hours 61%
// (4h7m)", omitting the parenthesised countdown when there is no reset to
// show.
func usageWindowLine(w acpwire.UsageWindow, now time.Time) string {
	line := fmt.Sprintf("%s %d%%", w.Label, int(math.Round(w.Used*100)))
	if w.Limited != nil && *w.Limited {
		line += " limited"
	}
	if left := usageCountdown(w, now); left > 0 {
		line += " (" + strutil.CompactDuration(left) + ")"
	}
	return line
}

// usageReport is what /usage notes: the active provider's entry in full — its
// plan, a line per window, a line per balance, the age and source of the
// reading and its error sentence — then one line per other provider that has
// an entry. A configured provider with no entry is left out. A failed call
// notes its own sentence instead.
func usageReport(active string, res acpwire.ProviderUsageResult, err error, now time.Time) string {
	if err != nil {
		return "Could not read plan usage: " + err.Error()
	}
	var lines, others []string
	for _, u := range res.Providers {
		if u.Provider == active {
			lines = usageBlock(u, now)
			continue
		}
		if len(u.Windows) == 0 && len(u.Balances) == 0 && u.Error == "" {
			continue
		}
		others = append(others, usageSummaryLine(u, now))
	}
	if len(lines) == 0 && len(others) == 0 {
		return "No configured provider reports plan usage."
	}
	if len(others) > 0 {
		lines = append(lines, "Other providers:")
		lines = append(lines, others...)
	}
	return strings.Join(lines, "\n")
}

// usageBlock is the active provider's entry in full.
func usageBlock(u acpwire.ProviderUsage, now time.Time) []string {
	head := "Plan usage for " + u.Provider
	if u.Plan != "" {
		head += " (" + u.Plan + ")"
	}
	lines := []string{head}
	for _, w := range u.Windows {
		lines = append(lines, "  "+usageWindowLine(w, now))
	}
	for _, b := range u.Balances {
		lines = append(lines, fmt.Sprintf("  %s %.2f %s", b.Label, b.Remaining, b.Currency))
	}
	if u.ObservedAt != "" {
		line := "  read " + strutil.CompactDuration(usageAge(&u, now)) + " ago"
		if u.Source != "" {
			line += " from " + u.Source
		}
		lines = append(lines, line)
	}
	if u.Error != "" {
		lines = append(lines, "  "+u.Error)
	}
	return lines
}

// usageSummaryLine is one other provider's single line.
func usageSummaryLine(u acpwire.ProviderUsage, now time.Time) string {
	parts := make([]string, 0, len(u.Windows)+len(u.Balances))
	for _, w := range u.Windows {
		parts = append(parts, usageWindowLine(w, now))
	}
	for _, b := range u.Balances {
		parts = append(parts, fmt.Sprintf("%s %.2f %s", b.Label, b.Remaining, b.Currency))
	}
	line := "  " + u.Provider
	if len(parts) > 0 {
		line += " " + strings.Join(parts, " · ")
	}
	if u.Error != "" {
		line += " — " + u.Error
	}
	return line
}
