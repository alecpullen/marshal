package bridge

import (
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// The daily share of a provider's week or month (docs/provider-daily-share):
// the ledger records what each window used on each day, and spreads what is
// left over the days that remain. Nothing here decides whether the factory
// holds a turn: factory_provider_usage.go asks day for that.

// planDaysFile is the ledger's name in the daemon's state directory.
const planDaysFile = "plan-days.json"

// planDayMinReset is how much of the reset's own day has to come before the
// reset for that day to count.
const planDayMinReset = 6 * time.Hour

// planDayWindow is what the ledger keeps of one window of one provider.
type planDayWindow struct {
	Label   string                    `json:"label"`
	ResetAt time.Time                 `json:"resetAt"`
	Date    string                    `json:"date"`  // the day Start belongs to
	Start   float64                   `json:"start"` // used when that day began
	Used    float64                   `json:"used"`  // the newest figure
	Past    []contract.ProviderDayUse `json:"past,omitempty"`
}

// planDayProvider is a provider's windows and a person's choices.
type planDayProvider struct {
	Windows map[string]planDayWindow `json:"windows,omitempty"`
	// AddedOn is the day Added counts for.
	AddedOn string `json:"addedOn,omitempty"`
	Added   int    `json:"added,omitempty"`
	// IgnoredUntil is the reset the share is ignored until.
	IgnoredUntil time.Time `json:"ignoredUntil,omitzero"`
}

// planDays is the ledger. Its methods may be called from any goroutine. A
// ledger with no path keeps everything in memory, which is what tests use.
type planDays struct {
	path string
	loc  *time.Location
	mu   sync.Mutex
	// writeMu serialises the file writes, so a slow write holds no reader of
	// the records back.
	writeMu sync.Mutex
	recs    map[string]planDayProvider
}

// planDaysDocument is the ledger's file: every provider's record.
type planDaysDocument struct {
	Providers map[string]planDayProvider `json:"providers,omitempty"`
}

// openPlanDays reads the ledger in stateDir. A missing file is an empty one. A
// file it cannot read is moved aside with the suffix .damaged and logged.
func openPlanDays(stateDir string, loc *time.Location) *planDays {
	if loc == nil {
		loc = time.Local
	}
	d := &planDays{loc: loc, recs: map[string]planDayProvider{}}
	if stateDir == "" {
		return d
	}
	d.path = filepath.Join(stateDir, planDaysFile)
	raw, err := os.ReadFile(d.path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Default().Warn("webbridge: cannot read the plan-days ledger", "path", d.path, "err", err)
		}
		return d
	}
	var doc planDaysDocument
	if err := json.Unmarshal(raw, &doc); err != nil {
		slog.Default().Warn("webbridge: the plan-days ledger is damaged; moving it aside", "path", d.path, "err", err)
		if renameErr := os.Rename(d.path, d.path+".damaged"); renameErr != nil {
			slog.Default().Warn("webbridge: cannot move the damaged plan-days ledger aside", "path", d.path, "err", renameErr)
		}
		return d
	}
	if doc.Providers != nil {
		d.recs = doc.Providers
	}
	return d
}

// dayOf names the day now falls on in loc, as 2006-01-02.
func planDayDate(now time.Time, loc *time.Location) string {
	return now.In(loc).Format("2006-01-02")
}

// observe takes a new reading's figures.
func (d *planDays) observe(usage contract.ProviderUsage, now time.Time) {
	now = now.In(d.loc)
	today := planDayDate(now, d.loc)
	type fresh struct {
		key   string
		label string
		reset time.Time
		used  float64
	}
	var windows []fresh
	for _, w := range usage.Windows {
		label := strings.ToLower(strings.TrimSpace(w.Label))
		// The group suffix keeps `week` and `week, Claude and GPT` apart in
		// the ledger, while both count as the same base window.
		key := label
		base := strings.TrimSuffix(label, ", claude and gpt")
		if base != "week" && base != "month" {
			continue
		}
		reset, err := time.Parse(time.RFC3339, w.ResetAt)
		if err != nil || !reset.After(now) {
			continue
		}
		windows = append(windows, fresh{key: key, label: w.Label, reset: reset, used: w.Used})
	}
	if len(windows) == 0 || usage.Provider == "" {
		return
	}

	d.mu.Lock()
	if d.recs == nil {
		d.recs = map[string]planDayProvider{}
	}
	rec := d.recs[usage.Provider]
	if rec.Windows == nil {
		rec.Windows = map[string]planDayWindow{}
	}
	changed := false
	for _, w := range windows {
		held, ok := rec.Windows[w.key]
		isNew := !ok ||
			!held.ResetAt.After(now) ||
			w.reset.Sub(held.ResetAt) > 12*time.Hour
		if isNew {
			start := 0.0
			if !ok {
				// Use from before the first reading belongs to no day.
				start = w.used
			}
			rec.Windows[w.key] = planDayWindow{
				Label:   w.label,
				ResetAt: w.reset,
				Date:    today,
				Start:   start,
				Used:    w.used,
			}
			changed = true
			continue
		}
		next := held
		next.Label = w.label
		next.ResetAt = w.reset
		next.Used = w.used
		if held.Date != today {
			if used := held.Used - held.Start; used > 0 {
				next.Past = append(append([]contract.ProviderDayUse(nil), held.Past...), contract.ProviderDayUse{
					Date: held.Date,
					Used: used,
				})
			}
			next.Date = today
			next.Start = w.used
		} else if w.used < next.Start {
			next.Start = w.used
		}
		if planDayWindowEqual(held, next) {
			continue
		}
		rec.Windows[w.key] = next
		changed = true
	}
	if !changed {
		d.mu.Unlock()
		return
	}
	d.recs[usage.Provider] = rec
	d.mu.Unlock()
	d.save()
}

// planDayWindowEqual reports whether two records of a window are the same, so
// an unchanged reading is not written out again.
func planDayWindowEqual(a, b planDayWindow) bool {
	if a.Label != b.Label || !a.ResetAt.Equal(b.ResetAt) || a.Date != b.Date ||
		a.Start != b.Start || a.Used != b.Used || len(a.Past) != len(b.Past) {
		return false
	}
	for i := range a.Past {
		if a.Past[i] != b.Past[i] {
			return false
		}
	}
	return true
}

// save writes the ledger when it has a path, without holding the records'
// mutex across the write: the file is marshalled under it, then written under
// writeMu so two writes cannot land out of order. A failed write is logged
// once and does not stop the caller.
func (d *planDays) save() {
	if d.path == "" {
		return
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	d.mu.Lock()
	raw, err := json.Marshal(planDaysDocument{Providers: d.recs})
	d.mu.Unlock()
	if err != nil {
		slog.Default().Warn("webbridge: cannot encode the plan-days ledger", "err", err)
		return
	}
	if err := os.MkdirAll(filepath.Dir(d.path), 0o755); err != nil {
		slog.Default().Warn("webbridge: cannot create the plan-days directory", "err", err)
		return
	}
	if err := coordinatorWriteAtomic(d.path, raw); err != nil {
		slog.Default().Warn("webbridge: cannot write the plan-days ledger", "err", err)
	}
}

// tighterWindowLocked picks the window day answers: when a provider has both a
// week and a month, the one with less room today. When the provider reports
// Antigravity's separate Claude and GPT windows and model names one quota
// group, only that group's windows count. It answers the key and whether there
// is a window at all.
func (d *planDays) tighterWindowLocked(p planDayProvider, model string, now time.Time) (string, planDayWindow, bool) {
	hasGroups := false
	for key := range p.Windows {
		if strings.HasSuffix(key, ", claude and gpt") {
			hasGroups = true
			break
		}
	}
	wantGroup := ""
	if hasGroups && model != "" {
		wantGroup = factoryModelUsageGroup(model)
	}
	var bestKey string
	var best planDayWindow
	bestLeft := 0.0
	bestBase := ""
	found := false
	for key, w := range p.Windows {
		base := key
		isClaude := strings.HasSuffix(key, ", claude and gpt")
		if isClaude {
			base = strings.TrimSuffix(key, ", claude and gpt")
		}
		if base != "week" && base != "month" {
			continue
		}
		if wantGroup == "claude" && !isClaude {
			continue
		}
		if wantGroup == "gemini" && isClaude {
			continue
		}
		if !w.ResetAt.After(now) {
			// The window's reset has passed: the provider no longer reports
			// this window, and what it held is spent.
			continue
		}
		day := planDayOf(w, p, now, d.loc)
		left := day.Room - day.Today
		// Ties are broken deterministically: week before month, then by key so
		// the group windows do not depend on map iteration order.
		if !found || left < bestLeft || (left == bestLeft && planDayWindowBefore(base, key, bestBase, bestKey)) {
			bestKey, best, bestLeft, bestBase, found = key, w, left, base, true
		}
	}
	return bestKey, best, found
}

// planDayWindowBefore orders equal-room windows: week before month, then by
// key, so the answer is the same whichever map order the windows are visited.
func planDayWindowBefore(base, key, bestBase, bestKey string) bool {
	if base != bestBase {
		return base == "week"
	}
	return key < bestKey
}

// day answers how the provider's plan is spread now, with On and Used false.
// When it has both a week and a month, it answers the one with less room. A
// model names the quota group whose windows count, or "" for all of them.
func (d *planDays) day(provider, model string, now time.Time) (contract.ProviderDay, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	rec, ok := d.recs[provider]
	if !ok {
		return contract.ProviderDay{}, false
	}
	now = now.In(d.loc)
	_, w, ok := d.tighterWindowLocked(rec, model, now)
	if !ok {
		return contract.ProviderDay{}, false
	}
	day := planDayOf(w, rec, now, d.loc)
	day.On = false
	day.Used = false
	return day, true
}

// choose applies a person's action. It is false for a provider with no window.
func (d *planDays) choose(provider, action string, now time.Time) bool {
	d.mu.Lock()
	rec, ok := d.recs[provider]
	if !ok {
		d.mu.Unlock()
		return false
	}
	now = now.In(d.loc)
	_, w, ok := d.tighterWindowLocked(rec, "", now)
	if !ok {
		d.mu.Unlock()
		return false
	}
	switch action {
	case contract.ProviderShareMore:
		if rec.AddedOn == planDayDate(now, d.loc) {
			rec.Added++
		} else {
			rec.AddedOn = planDayDate(now, d.loc)
			rec.Added = 1
		}
	case contract.ProviderShareIgnore:
		rec.IgnoredUntil = w.ResetAt
	case contract.ProviderShareBack:
		rec.Added = 0
		rec.AddedOn = ""
		rec.IgnoredUntil = time.Time{}
	default:
		d.mu.Unlock()
		return false
	}
	d.recs[provider] = rec
	d.mu.Unlock()
	d.save()
	return true
}

// planDaysLeft counts the days from now's own day to the reset, today included,
// and at least 1.
func planDaysLeft(now, reset time.Time, loc *time.Location) int {
	if loc == nil {
		loc = time.Local
	}
	n := now.In(loc)
	cutoff := reset.In(loc).Add(-planDayMinReset)
	days := 1
	for i := 1; ; i++ {
		midnight := time.Date(n.Year(), n.Month(), n.Day()+i, 0, 0, 0, 0, loc)
		if midnight.After(cutoff) {
			break
		}
		days++
	}
	return days
}

// planDayOf fills in the amounts of one window for now.
func planDayOf(w planDayWindow, p planDayProvider, now time.Time, loc *time.Location) contract.ProviderDay {
	if loc == nil {
		loc = time.Local
	}
	now = now.In(loc)
	today := planDayDate(now, loc)
	start := w.Start
	past := append([]contract.ProviderDayUse(nil), w.Past...)
	if w.Date != today {
		// Nothing has been read today: Start counts as Used, so today's use is 0,
		// and the day the record still belongs to is an earlier day of the window.
		if used := w.Used - w.Start; used > 0 {
			past = append(past, contract.ProviderDayUse{Date: w.Date, Used: used})
		}
		start = w.Used
	}
	left := 1 - start
	if left < 0 {
		left = 0
	}
	daysLeft := planDaysLeft(now, w.ResetAt, loc)
	if daysLeft < 1 {
		daysLeft = 1
	}
	share := left / float64(daysLeft)
	added := 0
	if p.AddedOn == today && p.Added > 0 {
		added = p.Added
	}
	room := share * float64(1+added)
	if room > left {
		room = left
	}
	if room < 0 {
		room = 0
	}
	later := 0.0
	if daysLeft > 1 {
		later = (left - room) / float64(daysLeft-1)
		if later < 0 {
			later = 0
		}
	}
	y, m, day := now.Date()
	until := time.Date(y, m, day+1, 0, 0, 0, 0, loc)
	if !w.ResetAt.IsZero() && w.ResetAt.Before(until) {
		until = w.ResetAt.In(loc)
	}
	return contract.ProviderDay{
		Window:   w.Label,
		Share:    share,
		Room:     room,
		Today:    w.Used - start,
		Later:    later,
		DaysLeft: daysLeft,
		Past:     past,
		Added:    added,
		Ignored:  !p.IgnoredUntil.IsZero() && p.IgnoredUntil.After(now),
		Until:    until,
	}
}
