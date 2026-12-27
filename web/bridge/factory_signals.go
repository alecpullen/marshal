package bridge

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"marshal/web/bridge/contract"
)

// FactorySignal is contract.FactorySignal: an early warning on an item or a
// host.
type FactorySignal = contract.FactorySignal

// FactoryReviewStats is contract.FactoryReviewStats: one reviewer model's
// record over a window.
type FactoryReviewStats = contract.FactoryReviewStats

const factorySignalsTTL = 60 * time.Second

// factoryReviewStatsDays reads the days query of the review-stats route:
// empty is the default 7, a value above 30 is clamped to 30, and anything
// else that is not a positive whole number is refused.
func factoryReviewStatsDays(raw string) (int, error) {
	if strings.TrimSpace(raw) == "" {
		return 7, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n < 1 {
		return 0, fmt.Errorf("days must be a positive whole number")
	}
	if n > 30 {
		n = 30
	}
	return n, nil
}

// factorySignalBase holds the median turn duration, in seconds, keyed by
// "<role>/<model>", over 7 days.
type factorySignalBase struct {
	Median  map[string]int
	Ceiling time.Duration
}

// factoryDiskUse is the used percentage of the temp filesystem.
type factoryDiskUse struct {
	UsedPercent int
	OK          bool
}

// SetRequestCeiling tells the controller the agent's request ceiling, so the
// slow_turn signal can warn past 80% of it. A zero duration means unknown.
func (c *FactoryController) SetRequestCeiling(d time.Duration) {
	if c == nil {
		return
	}
	if d < 0 {
		d = 0
	}
	c.requestCeiling.Store(int64(d))
}

// SetTmpUse installs the seam that reads the temp filesystem's used
// percentage, so a test can state it without filling a disk.
func (c *FactoryController) SetTmpUse(fn func() factoryDiskUse) {
	if c == nil {
		return
	}
	c.tmpUse = fn
}

func (c *FactoryController) factoryRequestCeiling() time.Duration {
	return time.Duration(c.requestCeiling.Load())
}

// factorySignalsCache is the controller's read-through cache of the signals
// computed from the journal: each item's signals and the host's. mu also makes
// a recomputation one at a time.
type factorySignalsCache struct {
	mu    sync.Mutex
	at    time.Time
	items map[string][]FactorySignal
	host  []FactorySignal
}

// factorySignalsAt returns the cached item and host signals, recomputing them
// when the cache is older than factorySignalsTTL. The cache holds one
// recomputation at a time: a concurrent reader waits and then reads the cache
// the first one filled.
func (c *FactoryController) factorySignalsAt(now time.Time) (map[string][]FactorySignal, []FactorySignal) {
	c.signals.mu.Lock()
	defer c.signals.mu.Unlock()
	if !c.signals.at.IsZero() && now.Sub(c.signals.at) < factorySignalsTTL {
		return c.signals.items, c.signals.host
	}
	items := []FactoryItem{}
	if c.store != nil {
		items = c.store.List()
	}
	base := factorySignalBaseOf(items, now)
	if ceiling := c.factoryRequestCeiling(); ceiling > 0 {
		base.Ceiling = ceiling
	}
	out := map[string][]FactorySignal{}
	for _, item := range items {
		if signals := factoryItemSignals(item, base, now); len(signals) > 0 {
			out[item.ID] = signals
		}
	}
	tmp := factoryTmpUse()
	if c.tmpUse != nil {
		tmp = c.tmpUse()
	}
	host := factoryHostSignals(items, tmp, now)
	c.signals.at = now
	c.signals.items = out
	c.signals.host = host
	return out, host
}

// factoryItemSignalsOf answers the item signals a summary request asks for,
// keyed by item id. Each item the factory no longer owns has none.
func (c *FactoryController) factoryItemSignalsOf(now time.Time) map[string][]FactorySignal {
	if c == nil {
		return nil
	}
	items, _ := c.factorySignalsAt(now)
	return items
}

// factoryOwned reports whether the factory still owns the item: a closed,
// discarded or merged item is the factory's history, not its work, and carries
// no signals.
func factoryOwned(item FactoryItem) bool {
	switch item.State {
	case "closed", "discarded", "merged":
		return false
	}
	return true
}

// factoryItemSignals computes an item's early warnings: a finding raised in
// two or more reviews, a running turn past twice its usual length (or past 80%
// of the request ceiling), and one repair round left before the cap.
func factoryItemSignals(i FactoryItem, base factorySignalBase, now time.Time) []FactorySignal {
	if !factoryOwned(i) {
		return nil
	}
	var out []FactorySignal
	out = append(out, factoryItemFindingRepeatSignal(i)...)
	if s, ok := factoryItemSlowTurnSignal(i, base, now); ok {
		out = append(out, s)
	}
	if s, ok := factoryItemRoundBudgetSignal(i); ok {
		out = append(out, s)
	}
	return out
}

// factoryItemFindingRepeatSignal reports a sending-back finding whose title
// (trimmed and lowercased) and path both appear in two or more reviews under
// the item's current approval.
func factoryItemFindingRepeatSignal(i FactoryItem) []FactorySignal {
	reviews := factoryApprovalReviews(i)
	type repeated struct {
		title string
		path  string
		count int
	}
	counts := map[string]*repeated{}
	order := []string{}
	for _, r := range reviews {
		seen := map[string]bool{}
		for _, f := range factoryReviewedFindings(r) {
			title := strings.TrimSpace(f.Title)
			path := strings.TrimSpace(f.Path)
			key := strings.ToLower(title) + "\x00" + path
			if seen[key] {
				continue
			}
			seen[key] = true
			rec, ok := counts[key]
			if !ok {
				rec = &repeated{title: title, path: path}
				counts[key] = rec
				order = append(order, key)
			}
			rec.count++
		}
	}
	var out []FactorySignal
	for _, key := range order {
		rec := counts[key]
		if rec.count < 2 {
			continue
		}
		out = append(out, FactorySignal{
			Kind:     "finding_repeat",
			Text:     fmt.Sprintf("%q raised in %d reviews", rec.title, rec.count),
			Severity: "warn",
			Reviews:  rec.count,
		})
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Text < out[b].Text })
	return out
}

// factorySlowTurnFloor is how long a turn has run before it can be called
// slow: twice a short usual time is still a short turn.
const factorySlowTurnFloor = 10 * time.Minute

// factoryItemSlowTurnSignal reports the last effect when it is dispatched and
// has run longer than twice the usual turn for its role and model, and for
// factorySlowTurnFloor or more. It is info, and warn past 80% of the request
// ceiling when the ceiling is known. A spawn, a publish or any other step that
// is not a worker's turn is never reported: it has no usual turn to run past.
func factoryItemSlowTurnSignal(i FactoryItem, base factorySignalBase, now time.Time) (FactorySignal, bool) {
	if len(i.Effects) == 0 {
		return FactorySignal{}, false
	}
	e := i.Effects[len(i.Effects)-1]
	if e.Status != "dispatched" || factoryEffectRole(e.Kind) == "" {
		return FactorySignal{}, false
	}
	role := factorySignalRole(e)
	model := factoryEffectModel(i, e)
	if role == "" || model == "" {
		return FactorySignal{}, false
	}
	median, ok := base.Median[role+"/"+model]
	if !ok || median <= 0 {
		return FactorySignal{}, false
	}
	elapsed := now.Sub(e.CreatedAt)
	if elapsed <= time.Duration(2*median)*time.Second || elapsed < factorySlowTurnFloor {
		return FactorySignal{}, false
	}
	severity := "info"
	if base.Ceiling > 0 && elapsed > base.Ceiling*4/5 {
		severity = "warn"
	}
	running := factorySignalMinutes(elapsed)
	usual := factorySignalMinutes(time.Duration(median) * time.Second)
	return FactorySignal{
		Kind:           "slow_turn",
		Text:           fmt.Sprintf("%s turn running %dm (usual %dm)", role, running, usual),
		Severity:       severity,
		Role:           role,
		ElapsedMinutes: running,
		UsualMinutes:   usual,
	}, true
}

func factorySignalMinutes(d time.Duration) int {
	m := int((d + 30*time.Second) / time.Minute)
	if m < 1 && d > 0 {
		m = 1
	}
	return m
}

// factoryItemRoundBudgetSignal reports an item with one repair round left
// before the allowance the approval granted is spent. It uses the same
// arithmetic deriveFactoryEffect raises exhausted with.
func factoryItemRoundBudgetSignal(i FactoryItem) (FactorySignal, bool) {
	if len(i.Rounds) == 0 && len(i.Effects) == 0 {
		return FactorySignal{}, false
	}
	left := factoryAllowance(i) - factoryRepairRounds(i)
	if left != 1 {
		return FactorySignal{}, false
	}
	return FactorySignal{
		Kind:     "round_budget",
		Text:     "1 repair round left",
		Severity: "info",
	}, true
}

// factorySignalTurnWorked reports whether an effect is a turn in which a
// worker did an item's work: an implement or a review that reported back with
// that work, finished or not. A spawn, a publish, a restack or a park ends in
// seconds under the same role, a turn that failed reports nothing, and a
// description is a far shorter step than either, so none of them says how long
// a turn usually takes.
func factorySignalTurnWorked(e FactoryEffect) bool {
	if e.Kind != "implement" && e.Kind != "review" {
		return false
	}
	if e.Outcome == nil || e.Outcome.Report == nil {
		return false
	}
	switch e.Outcome.Report.Outcome {
	case "complete", "partial", "needs_input":
		return true
	}
	return false
}

// factorySignalBaseOf computes the median duration, in seconds, of the turns
// that did their work (factorySignalTurnWorked), keyed by "<role>/<model>",
// over the last 7 days.
func factorySignalBaseOf(items []FactoryItem, now time.Time) factorySignalBase {
	since := now.Add(-7 * 24 * time.Hour)
	durations := map[string][]int{}
	for _, item := range items {
		for _, e := range item.Effects {
			if !factorySignalTurnWorked(e) {
				continue
			}
			end, ok := factorySignalEffectEnd(item, e)
			if !ok || end.Before(since) || end.After(now) {
				continue
			}
			role := factorySignalRole(e)
			model := factoryEffectModel(item, e)
			if role == "" || model == "" {
				continue
			}
			d := int((end.Sub(e.CreatedAt)) / time.Second)
			if d <= 0 {
				continue
			}
			key := role + "/" + model
			durations[key] = append(durations[key], d)
		}
	}
	median := map[string]int{}
	for key, values := range durations {
		if len(values) == 0 {
			continue
		}
		sort.Ints(values)
		n := len(values)
		if n%2 == 1 {
			median[key] = values[n/2]
		} else {
			median[key] = (values[n/2-1] + values[n/2]) / 2
		}
	}
	return factorySignalBase{Median: median}
}

// factorySignalRole is the role a worker effect runs as.
func factorySignalRole(e FactoryEffect) string {
	if e.WorkerRole != "" {
		return e.WorkerRole
	}
	if e.Worker != nil && e.Worker.Role != "" {
		return e.Worker.Role
	}
	return factoryEffectRole(e.Kind)
}

// factoryEffectModel is the model an effect's worker ran on: the effect's
// selected pool route when it has one, and otherwise the approval's route for
// the effect's role.
func factoryEffectModel(item FactoryItem, e FactoryEffect) string {
	if e.PoolRoute != nil {
		if model := strings.TrimSpace(e.PoolRoute.Model); model != "" {
			return model
		}
	}
	if len(item.Approvals) == 0 {
		return ""
	}
	approval := item.Approvals[len(item.Approvals)-1]
	for _, a := range item.Approvals {
		if e.ApprovalRevision != 0 && a.Revision == e.ApprovalRevision {
			approval = a
			break
		}
	}
	role := factorySignalRole(e)
	var route = approval.Config.ImplementerRouting
	if role == "reviewer" {
		route = factoryReviewerRouteFor(item, approval.Revision, 0, approval.Config)
	}
	if agent, ok := factoryAgentRouteOf(route); ok {
		// An implementer on an external agent names no Marshal model: its
		// label is what repeated failures are counted against.
		return agent.label()
	}
	return factoryServiceRouteModel(route, role)
}

// factorySignalEffectEnd is when an effect completed, or its creation time
// when the journal records no completion.
func factorySignalEffectEnd(item FactoryItem, e FactoryEffect) (time.Time, bool) {
	if at, ok := factoryTimelineCompleted(item, e.ID); ok {
		return at, true
	}
	if e.Status == "completed" && !e.CreatedAt.IsZero() {
		return e.CreatedAt, true
	}
	return time.Time{}, false
}

// factoryHostSignals computes the host's early warnings: the temp filesystem
// filling, a model whose turns keep failing, and a reviewer model whose clean
// reviews fail CI.
func factoryHostSignals(items []FactoryItem, tmp factoryDiskUse, now time.Time) []FactorySignal {
	var out []FactorySignal
	if tmp.OK && tmp.UsedPercent > 85 {
		out = append(out, FactorySignal{
			Kind:     "tmp_space",
			Text:     fmt.Sprintf("Temporary storage is %d%% full", tmp.UsedPercent),
			Severity: "warn",
		})
	}
	out = append(out, factoryHostModelFailureSignals(items, now)...)
	out = append(out, factoryHostReviewEscapeSignals(items, now)...)
	return out
}

// factoryHostModelFailureSignals reports each model with more than 3 effects
// in the last hour whose outcome was a stall, a request ceiling or a malformed
// report.
func factoryHostModelFailureSignals(items []FactoryItem, now time.Time) []FactorySignal {
	since := now.Add(-time.Hour)
	counts := map[string]int{}
	for _, item := range items {
		for _, e := range item.Effects {
			if !factoryEffectModelFailure(e) {
				continue
			}
			at := e.CreatedAt
			if end, ok := factorySignalEffectEnd(item, e); ok {
				at = end
			}
			if at.Before(since) || at.After(now) {
				continue
			}
			model := factoryEffectModel(item, e)
			if model == "" {
				model = "unknown"
			}
			counts[model]++
		}
	}
	models := make([]string, 0, len(counts))
	for model, n := range counts {
		if n > 3 {
			models = append(models, model)
		}
	}
	sort.Strings(models)
	var out []FactorySignal
	for _, model := range models {
		out = append(out, FactorySignal{
			Kind:     "model_failures",
			Text:     fmt.Sprintf("%s failed %d turns in the last hour", model, counts[model]),
			Severity: "warn",
		})
	}
	return out
}

// factoryEffectModelFailure reports whether an effect's outcome was a stall, a
// request ceiling or a malformed report.
func factoryEffectModelFailure(e FactoryEffect) bool {
	if e.Outcome == nil {
		return false
	}
	text := strings.TrimSpace(e.Outcome.Error)
	if text == "" {
		return false
	}
	if _, ok := factoryStreamStalled(errors.New(text)); ok {
		return true
	}
	if e.StallCause != "" {
		return true
	}
	lower := strings.ToLower(text)
	if strings.Contains(lower, "request ceiling") {
		return true
	}
	if strings.Contains(lower, "malformed report") {
		return true
	}
	if strings.Contains(lower, ErrFactoryInvalidResult.Error()) {
		return true
	}
	return false
}

// factoryReviewEscapeMinItems is how many work items a model's reviews must
// cover before a warning is drawn from them: one item's reviews say as much
// about the item as about the reviewer.
const factoryReviewEscapeMinItems = 3

// factoryReviewEscapeRecent is how lately a model must have finished a review
// for a warning about its reviews to be of use.
const factoryReviewEscapeRecent = 48 * time.Hour

// factoryReviewRecord is one reviewer model's statistics with the evidence the
// host warning needs: the items its reviews were of, the items that escaped,
// newest first, and when its newest review ended.
type factoryReviewRecord struct {
	Stats   FactoryReviewStats
	Items   int
	Escaped []contract.FactorySignalItem
	Newest  time.Time
}

// factoryVisualCheck reports whether key is a comparison of pictures, which a
// reviewer who reads the code cannot foresee: Marshal's own picture review, or
// a check that names Argos or a visual regression.
func factoryVisualCheck(key FactoryCheckKey) bool {
	if factoryPictureCheck(key) {
		return true
	}
	lower := strings.ToLower(key.Name)
	return strings.Contains(lower, "argos") || strings.Contains(lower, "visual regression")
}

// factoryRoundEscapedChecks returns the failed checks on r that a clean review
// of it could have been expected to prevent: not a visual comparison, and not
// one an earlier round of item had already failed.
func factoryRoundEscapedChecks(item FactoryItem, r FactoryRound) []FactoryCheck {
	failed := factoryRoundFailedChecks(r)
	if len(failed) == 0 {
		return nil
	}
	earlier := map[FactoryCheckKey]bool{}
	for _, other := range item.Rounds {
		if other.Number >= r.Number {
			continue
		}
		for _, c := range factoryRoundFailedChecks(other) {
			earlier[c.Key] = true
		}
	}
	var out []FactoryCheck
	for _, c := range failed {
		if factoryVisualCheck(c.Key) || earlier[c.Key] {
			continue
		}
		out = append(out, c)
	}
	return out
}

// factoryHostReviewEscapeSignals reports each reviewer model with at least 5
// reviews over 7 days, covering at least three work items, one of them in the
// last 48 hours, whose share of clean reviews with failed CI is above 35%.
func factoryHostReviewEscapeSignals(items []FactoryItem, now time.Time) []FactorySignal {
	records := factoryReviewRecordsOf(items, now.Add(-7*24*time.Hour))
	var out []FactorySignal
	for _, rec := range records {
		s := rec.Stats
		if s.Reviews < 5 || rec.Items < factoryReviewEscapeMinItems {
			continue
		}
		if rec.Newest.Before(now.Add(-factoryReviewEscapeRecent)) {
			continue
		}
		if float64(s.CIEscapes)/float64(s.Reviews) <= 0.35 {
			continue
		}
		out = append(out, FactorySignal{
			Kind:     "review_escape",
			Text:     fmt.Sprintf("%d of %d reviews by %s passed work that then failed its checks", s.CIEscapes, s.Reviews, s.Model),
			Severity: "warn",
			Model:    s.Model,
			Reviews:  s.Reviews,
			Escapes:  s.CIEscapes,
			Items:    rec.Escaped,
		})
	}
	return out
}

// factoryReviewStatsOf computes per-reviewer-model review statistics from the
// review effects since since: reviews, sending-back findings per review, the
// clean rate, the fixed rate from later finding answers, CI escapes, and the
// median and p90 duration.
func factoryReviewStatsOf(items []FactoryItem, since time.Time) []FactoryReviewStats {
	records := factoryReviewRecordsOf(items, since)
	out := make([]FactoryReviewStats, 0, len(records))
	for _, rec := range records {
		out = append(out, rec.Stats)
	}
	return out
}

// factoryReviewRecordsOf computes per-reviewer-model review statistics from
// the review effects since since, with the evidence the escape warning needs.
func factoryReviewRecordsOf(items []FactoryItem, since time.Time) []factoryReviewRecord {
	type escapedAt struct {
		item contract.FactorySignalItem
		at   time.Time
	}
	type bucket struct {
		reviews   int
		sendBacks int
		clean     int
		escapes   int
		durations []int
		items     map[string]bool
		escaped   map[string]escapedAt
		newest    time.Time
	}
	buckets := map[string]*bucket{}
	bucketOf := func(model string) *bucket {
		b, ok := buckets[model]
		if !ok {
			b = &bucket{items: map[string]bool{}, escaped: map[string]escapedAt{}}
			buckets[model] = b
		}
		return b
	}

	// roundModels maps one item's reviewed round number to the reviewer model
	// that ran the review effect the window counts.
	roundModels := map[string]map[int]string{}
	for _, item := range items {
		seenRounds := map[int]bool{}
		for _, e := range item.Effects {
			if e.Kind != "review" || e.Status != "completed" || e.Outcome == nil || e.Outcome.Report == nil || e.Outcome.Report.Outcome != "complete" {
				continue
			}
			at, ok := factorySignalEffectEnd(item, e)
			if !ok || at.Before(since) {
				continue
			}
			round, ok := factoryRoundForEffect(item, e)
			if !ok || round.Review == nil || round.Review.Outcome != "complete" {
				continue
			}
			if seenRounds[round.Number] {
				continue
			}
			model := factoryEffectModel(item, e)
			if model == "" {
				continue
			}
			seenRounds[round.Number] = true
			b := bucketOf(model)
			b.reviews++
			b.items[item.ID] = true
			if at.After(b.newest) {
				b.newest = at
			}
			repeat := factoryRoundReviewRepeat(item, round)
			n := 0
			for _, f := range round.Review.Findings {
				if factoryFindingSendsBack(f, repeat) {
					n++
				}
			}
			b.sendBacks += n
			if n == 0 {
				b.clean++
				if len(factoryRoundEscapedChecks(item, round)) > 0 {
					b.escapes++
					if prev, ok := b.escaped[item.ID]; !ok || at.After(prev.at) {
						b.escaped[item.ID] = escapedAt{
							item: contract.FactorySignalItem{ID: item.ID, Title: item.Title},
							at:   at,
						}
					}
				}
			}
			if d := at.Sub(e.CreatedAt); d > 0 {
				b.durations = append(b.durations, int(d/time.Second))
			}
			if roundModels[item.ID] == nil {
				roundModels[item.ID] = map[int]string{}
			}
			roundModels[item.ID][round.Number] = model
		}
	}

	// Fixed rate: a later review's FindingAnswer about a finding a model
	// raised says whether the repair fixed it. The newest answer for a finding
	// is the one that counts.
	type answerState struct {
		model string
		fixed bool
		seen  bool
	}
	answers := map[string]*answerState{}
	for _, item := range items {
		models := roundModels[item.ID]
		if len(models) == 0 {
			continue
		}
		rounds := append([]FactoryRound{}, item.Rounds...)
		sort.SliceStable(rounds, func(a, b int) bool { return rounds[a].Number < rounds[b].Number })
		for _, r := range rounds {
			if r.Review == nil {
				continue
			}
			for _, answer := range r.Review.FindingAnswers {
				key := item.ID + "\x00" + answer.ID
				state, ok := answers[key]
				if !ok {
					continue
				}
				state.fixed = answer.Fixed
				state.seen = true
			}
			model, ok := models[r.Number]
			if !ok {
				continue
			}
			for idx, f := range r.Review.Findings {
				if !factoryFindingSendsBack(f, factoryRoundReviewRepeat(item, r)) {
					continue
				}
				id := factoryEarlierFindingID(r.Number, idx)
				key := item.ID + "\x00" + id
				if _, exists := answers[key]; !exists {
					answers[key] = &answerState{model: model}
				}
			}
		}
	}
	answered := map[string]int{}
	fixed := map[string]int{}
	for _, a := range answers {
		if !a.seen {
			continue
		}
		answered[a.model]++
		if a.fixed {
			fixed[a.model]++
		}
	}

	models := make([]string, 0, len(buckets))
	for model := range buckets {
		models = append(models, model)
	}
	sort.Strings(models)
	out := make([]factoryReviewRecord, 0, len(models))
	for _, model := range models {
		b := buckets[model]
		if b.reviews == 0 {
			continue
		}
		sort.Ints(b.durations)
		escaped := make([]escapedAt, 0, len(b.escaped))
		for _, e := range b.escaped {
			escaped = append(escaped, e)
		}
		sort.SliceStable(escaped, func(a, c int) bool {
			if escaped[a].at.Equal(escaped[c].at) {
				return escaped[a].item.ID < escaped[c].item.ID
			}
			return escaped[a].at.After(escaped[c].at)
		})
		if len(escaped) > 3 {
			escaped = escaped[:3]
		}
		reported := make([]contract.FactorySignalItem, 0, len(escaped))
		for _, e := range escaped {
			reported = append(reported, e.item)
		}
		out = append(out, factoryReviewRecord{
			Stats: FactoryReviewStats{
				Model:             model,
				Reviews:           b.reviews,
				SendBackPerReview: float64(b.sendBacks) / float64(b.reviews),
				CleanRate:         float64(b.clean) / float64(b.reviews),
				FixedRate:         factoryRate(fixed[model], answered[model]),
				CIEscapes:         b.escapes,
				MedianSeconds:     factoryPercentile(b.durations, 0.5),
				P90Seconds:        factoryPercentile(b.durations, 0.9),
			},
			Items:   len(b.items),
			Escaped: reported,
			Newest:  b.newest,
		})
	}
	return out
}

func factoryRate(n, total int) float64 {
	if total <= 0 {
		return 0
	}
	return float64(n) / float64(total)
}

// factoryPercentile is the nearest-rank percentile of a sorted ascending list.
func factoryPercentile(sorted []int, p float64) int {
	if len(sorted) == 0 {
		return 0
	}
	if p <= 0.5 {
		n := len(sorted)
		if n%2 == 1 {
			return sorted[n/2]
		}
		return (sorted[n/2-1] + sorted[n/2]) / 2
	}
	idx := int(float64(len(sorted))*p+0.999999) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

// factoryRoundForEffect finds the round an effect belongs to. An effect that
// carries a number belongs to that round. One that does not, as no review's
// does, belongs to the round whose review names it, or else to the newest round
// that had started when the effect was made.
func factoryRoundForEffect(item FactoryItem, e FactoryEffect) (FactoryRound, bool) {
	sameRevision := func(r FactoryRound) bool {
		return e.ApprovalRevision == 0 || r.ApprovalRevision == 0 || r.ApprovalRevision == e.ApprovalRevision
	}
	if e.Round != 0 {
		for n := len(item.Rounds) - 1; n >= 0; n-- {
			r := item.Rounds[n]
			if r.Number != e.Round {
				continue
			}
			if !sameRevision(r) {
				continue
			}
			return r, true
		}
		return FactoryRound{}, false
	}
	if e.ID != "" {
		for n := len(item.Rounds) - 1; n >= 0; n-- {
			r := item.Rounds[n]
			if r.Review == nil || r.Review.OperationID != e.ID || !sameRevision(r) {
				continue
			}
			return r, true
		}
	}
	for n := len(item.Rounds) - 1; n >= 0; n-- {
		r := item.Rounds[n]
		if r.StartedAt.IsZero() || r.StartedAt.After(e.CreatedAt) || !sameRevision(r) {
			continue
		}
		return r, true
	}
	return FactoryRound{}, false
}
