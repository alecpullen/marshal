package bridge

import (
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// Sharing the work between a model group's providers (model groups G11 to G18).
//
// A model sold by several providers is one group, and a pool draws its routes
// from the group. Instead of spending the first provider until it is full, the
// factory gives the next turn to the metered provider of the group with the
// most of today's share left. The order between kinds of provider stays: an
// unlimited full-speed lane still comes first, and sharing only decides between
// metered routes of one group that stand next to each other in the order.

const (
	// factoryShareTurnCost is the part of today's share one running turn is
	// taken to use before the provider's figure shows it (G13).
	factoryShareTurnCost = 0.03
	// factoryShareStay is how far behind the best provider an item's own may
	// be before the item moves (G15).
	factoryShareStay = 0.20
)

// factoryProviderRoom is what one metered provider has left today.
type factoryProviderRoom struct {
	Known bool
	Left  float64 // of today's share, 0 to 1, less the cost of running turns
	Tight bool    // another window is at the spill percentage or over
}

// factoryShareGroupOf maps each model of a sharing group to its group name. A
// group that keeps its order (InOrder) is left out, so its routes are never
// reordered (G18).
func factoryShareGroupOf(settings FactoryHostSettings) map[string]string {
	groupOf := map[string]string{}
	for _, g := range settings.ModelGroups {
		if g.Name == "" || g.InOrder {
			continue
		}
		for _, m := range g.Models {
			if model := strings.TrimSpace(m.Model); model != "" {
				groupOf[model] = g.Name
			}
		}
	}
	return groupOf
}

// factoryShareRouteGroup is the sharing group route belongs to, or "" when the
// route takes part in no run: an unlimited provider, a route of no group and a
// route whose model is not in a sharing group all end a run (G11, G18).
func factoryShareRouteGroup(route FactoryProviderPoolRoute, settings FactoryHostSettings, groupOf map[string]string) string {
	profile := factoryPoolRouteProfile(route)
	if profile == "" {
		return ""
	}
	if settings.ProviderBudgets[profile].Kind == contract.FactoryProviderUnlimited {
		return ""
	}
	group := groupOf[strings.TrimSpace(route.Model)]
	if group == "" {
		return ""
	}
	return group
}

// factoryShareRoutes reorders each run of neighbouring metered routes that
// belong to one sharing group, best first. Every other route keeps its place.
// last is the provider of the item's newest turn in the same role, or "".
func factoryShareRoutes(planned []factoryPlannedRoute, settings FactoryHostSettings, room func(provider, model string) factoryProviderRoom, last string) []factoryPlannedRoute {
	out, _ := factoryShareOrder(planned, settings, room, last)
	return out
}

// factoryShareOrder is factoryShareRoutes, and also names the provider that
// stayed first because it was within factoryShareStay of the best one, or ""
// when no provider stayed by that rule.
func factoryShareOrder(planned []factoryPlannedRoute, settings FactoryHostSettings, room func(provider, model string) factoryProviderRoom, last string) ([]factoryPlannedRoute, string) {
	out := make([]factoryPlannedRoute, len(planned))
	copy(out, planned)
	groupOf := factoryShareGroupOf(settings)
	stayed := ""
	for i := 0; i < len(out); {
		group := factoryShareRouteGroup(out[i].Route, settings, groupOf)
		if group == "" {
			i++
			continue
		}
		j := i + 1
		for j < len(out) && factoryShareRouteGroup(out[j].Route, settings, groupOf) == group {
			j++
		}
		if j-i >= 2 {
			if provider := reorderShareRun(out[i:j], room, last); provider != "" {
				stayed = provider
			}
		}
		i = j
	}
	return out, stayed
}

// reorderShareRun orders one run of metered routes of one group best first and
// answers the provider that stayed first by the stay rule, or "". Within the
// run: a known figure before an unknown one (G16), a provider that is not near
// another window's limit before one that is (G14), then more of today's share
// left first (G12). Equal ones keep the order they had. When last is in the run,
// is known and not tight, and has more than nothing left within factoryShareStay
// of the best one, it stays first (G15).
func reorderShareRun(run []factoryPlannedRoute, room func(provider, model string) factoryProviderRoom, last string) string {
	type shareEntry struct {
		plan     factoryPlannedRoute
		provider string
		room     factoryProviderRoom
	}
	entries := make([]shareEntry, len(run))
	for n, p := range run {
		provider := factoryPoolRouteProfile(p.Route)
		var r factoryProviderRoom
		if room != nil {
			r = room(provider, factoryPoolRouteModel(p.Route))
		}
		entries[n] = shareEntry{plan: p, provider: provider, room: r}
	}
	sort.SliceStable(entries, func(a, b int) bool {
		ra, rb := entries[a].room, entries[b].room
		if ra.Known != rb.Known {
			return ra.Known
		}
		if !ra.Known {
			return false
		}
		if ra.Tight != rb.Tight {
			return !ra.Tight
		}
		if math.Abs(ra.Left-rb.Left) < 0.005 {
			return false
		}
		return ra.Left > rb.Left
	})
	stayed := ""
	if last != "" {
		best := entries[0].room
		if best.Known && !best.Tight {
			for n := 1; n < len(entries); n++ {
				if entries[n].provider != last {
					continue
				}
				lr := entries[n].room
				if lr.Known && !lr.Tight && lr.Left > 0 && best.Left-lr.Left < factoryShareStay {
					entry := entries[n]
					copy(entries[1:n+1], entries[0:n])
					entries[0] = entry
					stayed = last
				}
				break
			}
		}
	}
	for n := range run {
		run[n] = entries[n].plan
	}
	return stayed
}

// factoryShareRunGroups names, for each model in a run of two or more
// neighbouring metered routes of one sharing group, that group's name. A route
// outside any run stands alone and is absent.
func factoryShareRunGroups(planned []factoryPlannedRoute, settings FactoryHostSettings) map[string]string {
	out := map[string]string{}
	groupOf := factoryShareGroupOf(settings)
	for i := 0; i < len(planned); {
		group := factoryShareRouteGroup(planned[i].Route, settings, groupOf)
		if group == "" {
			i++
			continue
		}
		j := i + 1
		for j < len(planned) && factoryShareRouteGroup(planned[j].Route, settings, groupOf) == group {
			j++
		}
		if j-i >= 2 {
			for n := i; n < j; n++ {
				if model := strings.TrimSpace(planned[n].Route.Model); model != "" {
					out[model] = group
				}
			}
		}
		i = j
	}
	return out
}

// factoryProviderRoom reads what a provider has left today, given the settings,
// the items whose running turns count against it, and the clock. The returned
// function reads each provider at most once, so a health answer that asks about
// the same provider for several rows reads its plan once.
func (c *FactoryController) factoryProviderRoom(settings FactoryHostSettings, items []FactoryItem, now time.Time) func(provider, model string) factoryProviderRoom {
	seam := c.planUsageSeam()
	reserved := factoryPoolReservedTurns(items)
	percent := settings.ProviderSpillPercent
	if percent == 0 {
		percent = factoryProviderSpillPercentDefault
	}
	threshold := float64(percent) / 100
	var mu sync.Mutex
	cache := map[string]factoryProviderRoom{}
	return func(provider, model string) factoryProviderRoom {
		if provider == "" {
			return factoryProviderRoom{}
		}
		key := provider + "\x00" + model
		mu.Lock()
		if r, ok := cache[key]; ok {
			mu.Unlock()
			return r
		}
		mu.Unlock()
		r := factoryProviderRoomOf(seam, provider, model, reserved[factoryProviderCapacityKey(provider, model)], threshold, now)
		mu.Lock()
		cache[key] = r
		mu.Unlock()
		return r
	}
}

// factoryProviderRoomOf computes one provider's room: its daily share when the
// ledger has one (whether or not the host holds turns to it, G12), else what is
// left of the fullest of its windows (G16's comparison), less the cost of its
// running turns (G13). Tight is another window at the spill percentage (G14).
func factoryProviderRoomOf(seam factoryPlanUsage, provider, model string, running int, threshold float64, now time.Time) factoryProviderRoom {
	if seam.reading == nil {
		return factoryProviderRoom{}
	}
	usage, fresh := seam.reading(provider)
	if !fresh {
		return factoryProviderRoom{}
	}
	usage = factoryUsageForModel(usage, model)
	dayWindow := ""
	known := false
	left := 0.0
	if seam.day != nil {
		if day, ok := seam.day(provider, model); ok {
			known = true
			dayWindow = day.Window
			if day.Room > 0 {
				left = (day.Room - day.Today) / day.Room
			} else {
				left = 0
			}
		}
	}
	if !known {
		fullest := 0.0
		haveWindow := false
		for _, w := range usage.Windows {
			reset, _ := time.Parse(time.RFC3339, w.ResetAt)
			if !reset.IsZero() && !reset.After(now) {
				continue
			}
			haveWindow = true
			if w.Used > fullest {
				fullest = w.Used
			}
		}
		if !haveWindow {
			return factoryProviderRoom{}
		}
		known = true
		left = 1 - fullest
	}
	left -= factoryShareTurnCost * float64(running)
	if left < 0 {
		left = 0
	}
	if left > 1 {
		left = 1
	}
	tight := false
	skip := strings.ToLower(strings.TrimSpace(dayWindow))
	for _, w := range usage.Windows {
		if skip != "" && strings.ToLower(strings.TrimSpace(w.Label)) == skip {
			continue
		}
		reset, _ := time.Parse(time.RFC3339, w.ResetAt)
		if !reset.IsZero() && !reset.After(now) {
			continue
		}
		if w.Used >= threshold {
			tight = true
			break
		}
	}
	return factoryProviderRoom{Known: known, Left: left, Tight: tight}
}
