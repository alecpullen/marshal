package bridge

import (
	"fmt"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// The bounds of a usage read: a default 30-day window, a 90-day cap so one
// request cannot scan every month of journals, and a page of 50 items, 100 at
// most.
const (
	factoryUsageDefaultWindow = 30 * 24 * time.Hour
	factoryUsageMaxWindow     = 90 * 24 * time.Hour
	factoryUsagePageDefault   = 50
	factoryUsagePageMax       = 100
)

// Keys used when a ledger row carries no attribution or outcome. They are
// deliberately not a phase an effect can be dispatched in: a manual turn or an
// older row stays visible in the totals without being charged to an effect.
const (
	factoryUsagePhaseUnattributed = "unattributed"
	factoryUsageOutcomeUnknown    = "unknown"
)

// factoryUsageWindow parses the bounded [since, until) window of a usage read.
// An empty until is now; an empty since is the default 30 days before it. A
// window wider than 90 days is clamped to that bound, an unparsable time is an
// error, and a since after until is an error.
func factoryUsageWindow(sinceRaw, untilRaw string, now time.Time) (time.Time, time.Time, error) {
	until := now.UTC()
	if strings.TrimSpace(untilRaw) != "" {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(untilRaw))
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("until must be an RFC 3339 time")
		}
		until = at.UTC()
	}
	since := until.Add(-factoryUsageDefaultWindow)
	if strings.TrimSpace(sinceRaw) != "" {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(sinceRaw))
		if err != nil {
			return time.Time{}, time.Time{}, fmt.Errorf("since must be an RFC 3339 time")
		}
		since = at.UTC()
	}
	if since.After(until) {
		return time.Time{}, time.Time{}, fmt.Errorf("since must not be after until")
	}
	if floor := until.Add(-factoryUsageMaxWindow); since.Before(floor) {
		since = floor
	}
	return since, until, nil
}

// factoryUsageLimit reads the page size of a usage projection request.
func factoryUsageLimit(raw string) (int, error) {
	if raw == "" {
		return factoryUsagePageDefault, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > factoryUsagePageMax {
		return 0, fmt.Errorf("limit takes 1 to %d", factoryUsagePageMax)
	}
	return n, nil
}

// addUsageTotals folds one ledger row into a totals bucket. The flags carry
// coverage: an older row has no measured request count (RequestsPartial), an
// observed request with no usage report makes the tokens partial, and an
// unpriced model with no estimate is counted apart from a priced zero.
func addUsageTotals(dst *contract.FactoryUsageTotals, row UsageRow) {
	if row.Phase == UsagePhaseSynthesis {
		dst.SynthesisCalls++
	} else {
		dst.Turns++
	}
	dst.DurationMs += row.DurationMs
	if row.RequestsKnown {
		dst.Requests += row.Requests
	} else {
		dst.RequestsPartial = true
	}
	if row.UsageGaps > 0 {
		dst.TokensPartial = true
	}
	dst.PromptTokens += int64(row.PromptTokens)
	dst.CompletionTokens += int64(row.CompletionTokens)
	dst.ReasoningTokens += int64(row.ReasoningTokens)
	dst.CacheReadTokens += int64(row.CacheReadTokens)
	dst.CacheWriteTokens += int64(row.CacheWriteTokens)
	micro := row.micro()
	switch {
	case row.Priced:
		dst.CostMicroUSD += micro
	case micro != 0:
		// An older row's estimate whose priced flag predates the column: keep
		// the estimate rather than dropping it or calling it free.
		dst.CostMicroUSD += micro
	default:
		dst.UnpricedTurns++
	}
}

// mergeUsageTotals adds src into dst, keeping the coverage flags truthful: a
// partial part makes the merged total partial.
func mergeUsageTotals(dst *contract.FactoryUsageTotals, src contract.FactoryUsageTotals) {
	dst.Turns += src.Turns
	dst.SynthesisCalls += src.SynthesisCalls
	dst.Requests += src.Requests
	dst.RequestsPartial = dst.RequestsPartial || src.RequestsPartial
	dst.PromptTokens += src.PromptTokens
	dst.CompletionTokens += src.CompletionTokens
	dst.ReasoningTokens += src.ReasoningTokens
	dst.CacheReadTokens += src.CacheReadTokens
	dst.CacheWriteTokens += src.CacheWriteTokens
	dst.TokensPartial = dst.TokensPartial || src.TokensPartial
	dst.CostMicroUSD += src.CostMicroUSD
	dst.UnpricedTurns += src.UnpricedTurns
	dst.DurationMs += src.DurationMs
}

var factoryUsagePhaseOrder = map[string]int{
	UsagePhaseImplement:           0,
	UsagePhaseReview:              1,
	UsagePhaseSynthesis:           2,
	factoryUsagePhaseUnattributed: 3,
}

var factoryUsageOutcomeOrder = map[string]int{
	"answered":                 0,
	"salvaged":                 1,
	"failed":                   2,
	"cancelled":                3,
	"synthesized":              4,
	factoryUsageOutcomeUnknown: 5,
}

func sortUsageKeys(totals map[string]*contract.FactoryUsageTotals, order map[string]int) []string {
	keys := make([]string, 0, len(totals))
	for key := range totals {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		ri, oki := order[keys[i]]
		rj, okj := order[keys[j]]
		switch {
		case oki && okj && ri != rj:
			return ri < rj
		case oki != okj:
			return oki
		default:
			return keys[i] < keys[j]
		}
	})
	return keys
}

func factoryUsageOutcomes(byOutcome map[string]*contract.FactoryUsageTotals) []contract.FactoryUsageOutcome {
	out := make([]contract.FactoryUsageOutcome, 0, len(byOutcome))
	for _, key := range sortUsageKeys(byOutcome, factoryUsageOutcomeOrder) {
		out = append(out, contract.FactoryUsageOutcome{Outcome: key, Totals: *byOutcome[key]})
	}
	return out
}

// factoryUsageEffectAcc is one effect's usage in one phase while the report is
// built.
type factoryUsageEffectAcc struct {
	id       string
	phase    string
	revision uint64
	totals   contract.FactoryUsageTotals
	outcomes map[string]*contract.FactoryUsageTotals
}

// factoryUsageForItem aggregates one item's ledger rows over the window. rows
// may include duplicates; each durable row identity is counted once. A row's
// trusted driver names the item; only a row with no driver (a manual turn or an
// older row) falls back to the item's own workers, and it stays unattributed:
// counted in the item total, charged to no phase an effect runs in and to no
// effect.
func factoryUsageForItem(item FactoryItem, rows []UsageRow, since, until time.Time) contract.FactoryItemUsage {
	workers := make(map[string]bool, len(item.Workers))
	for _, worker := range item.Workers {
		if worker.AgentID != "" {
			workers[worker.AgentID] = true
		}
	}
	currentRevision := uint64(0)
	if len(item.Approvals) > 0 {
		currentRevision = item.Approvals[len(item.Approvals)-1].Revision
	}

	var total contract.FactoryUsageTotals
	var gaps contract.FactoryUsageGaps
	phases := map[string]*contract.FactoryUsageTotals{}
	phaseOutcomes := map[string]map[string]*contract.FactoryUsageTotals{}
	effects := map[string]*factoryUsageEffectAcc{}
	seen := map[string]bool{}

	for _, row := range rows {
		if seen[row.key()] {
			continue
		}
		seen[row.key()] = true
		if row.ItemID != "" {
			if row.ItemID != item.ID {
				continue
			}
		} else if !workers[row.AgentID] {
			continue
		}
		if row.ItemID == "" {
			gaps.UnattributedTurns++
		}
		if !row.RequestsKnown {
			gaps.UnknownRequestTurns++
		}
		if row.UsageGaps > 0 {
			gaps.MissingUsageRequests += row.UsageGaps
		}
		if !row.Priced && row.micro() == 0 {
			gaps.UnpricedTurns++
		}
		if currentRevision != 0 && row.ApprovalRevision != 0 && row.ApprovalRevision != currentRevision {
			gaps.StaleTurns++
		}

		addUsageTotals(&total, row)
		phase := row.Phase
		if phase == "" {
			phase = factoryUsagePhaseUnattributed
		}
		outcome := row.Outcome
		if outcome == "" {
			outcome = factoryUsageOutcomeUnknown
		}
		if phases[phase] == nil {
			phases[phase] = &contract.FactoryUsageTotals{}
			phaseOutcomes[phase] = map[string]*contract.FactoryUsageTotals{}
		}
		addUsageTotals(phases[phase], row)
		if phaseOutcomes[phase][outcome] == nil {
			phaseOutcomes[phase][outcome] = &contract.FactoryUsageTotals{}
		}
		addUsageTotals(phaseOutcomes[phase][outcome], row)

		// A row with no effect is counted in the phase and never charged to an
		// effect.
		if row.EffectID != "" {
			key := row.EffectID + "\x00" + phase
			acc := effects[key]
			if acc == nil {
				acc = &factoryUsageEffectAcc{
					id: row.EffectID, phase: phase, revision: row.ApprovalRevision,
					outcomes: map[string]*contract.FactoryUsageTotals{},
				}
				effects[key] = acc
			}
			addUsageTotals(&acc.totals, row)
			if acc.outcomes[outcome] == nil {
				acc.outcomes[outcome] = &contract.FactoryUsageTotals{}
			}
			addUsageTotals(acc.outcomes[outcome], row)
		}
	}

	phaseEntries := make([]contract.FactoryUsagePhase, 0, len(phases))
	for _, key := range sortUsageKeys(phases, factoryUsagePhaseOrder) {
		phaseEntries = append(phaseEntries, contract.FactoryUsagePhase{
			Phase:    key,
			Totals:   *phases[key],
			Outcomes: factoryUsageOutcomes(phaseOutcomes[key]),
		})
	}
	effectEntries := make([]contract.FactoryUsageEffect, 0, len(effects))
	for _, acc := range effects {
		effectEntries = append(effectEntries, contract.FactoryUsageEffect{
			EffectID:         acc.id,
			Phase:            acc.phase,
			ApprovalRevision: acc.revision,
			Totals:           acc.totals,
			Outcomes:         factoryUsageOutcomes(acc.outcomes),
		})
	}
	sort.Slice(effectEntries, func(i, j int) bool {
		if effectEntries[i].EffectID != effectEntries[j].EffectID {
			return effectEntries[i].EffectID < effectEntries[j].EffectID
		}
		return factoryUsagePhaseOrder[effectEntries[i].Phase] < factoryUsagePhaseOrder[effectEntries[j].Phase]
	})

	return contract.FactoryItemUsage{
		ItemID:           item.ID,
		Title:            item.Title,
		State:            item.State,
		ApprovalRevision: currentRevision,
		Window:           contract.FactoryUsageWindow{Since: since, Until: until},
		Totals:           total,
		Phases:           phaseEntries,
		Effects:          effectEntries,
		Gaps:             gaps,
		Timeline:         factoryUsageTimeline(item, since, until),
	}
}

// factoryUsageRepairKinds are the journal-recorded causes a repair is owed to:
// an explicit repair request, a rejected or failed turn, an exhausted or
// no-progress repair cycle, a failed pre-push check, a conflict, and an
// unavailable CI or retarget. Only kinds the journal actually records are
// counted; nothing is inferred from prose.
var factoryUsageRepairKinds = map[string]bool{
	"requested_repair":     true,
	"worker_failed":        true,
	"invalid_result":       true,
	"exhausted":            true,
	"no_progress":          true,
	"not_converging":       true,
	"repeated_failure":     true,
	"prepush_failed":       true,
	"prepush_unavailable":  true,
	"conflict":             true,
	"restack_conflict":     true,
	"ci_unavailable":       true,
	"retarget_unavailable": true,
	"need_failed":          true,
	"need_conflict":        true,
}

func factoryUsageTimeInWindow(at, since, until time.Time) bool {
	if at.IsZero() {
		return true
	}
	return !at.Before(since) && at.Before(until)
}

// factoryUsageTimeline projects the item's journal time and repair evidence:
// the checks wait from the timeline, the recorded pre-push check time and
// failures from its rounds, and the recorded repair events and causes.
func factoryUsageTimeline(item FactoryItem, since, until time.Time) contract.FactoryUsageTimeline {
	tl := factoryTimeline(item, since, until)
	out := contract.FactoryUsageTimeline{CIWaitSeconds: tl.Totals[contract.FactorySpanChecks]}
	for _, round := range item.Rounds {
		if round.PrePush == nil {
			continue
		}
		at := round.FinishedAt
		if at.IsZero() {
			at = round.StartedAt
		}
		if !factoryUsageTimeInWindow(at, since, until) {
			continue
		}
		out.PrePushMillis += round.PrePush.DurationMillis
		if !round.PrePush.Passed {
			out.PrePushFailures++
		}
	}
	causes := map[string]int{}
	for _, ev := range item.History {
		if !factoryUsageTimeInWindow(ev.At, since, until) {
			continue
		}
		if !factoryUsageRepairKinds[ev.Kind] {
			continue
		}
		causes[ev.Kind]++
		out.Repairs++
	}
	if len(causes) > 0 {
		kinds := make([]string, 0, len(causes))
		for kind := range causes {
			kinds = append(kinds, kind)
		}
		sort.Slice(kinds, func(i, j int) bool {
			if causes[kinds[i]] != causes[kinds[j]] {
				return causes[kinds[i]] > causes[kinds[j]]
			}
			return kinds[i] < kinds[j]
		})
		for _, kind := range kinds {
			out.RepairCauses = append(out.RepairCauses, contract.FactoryUsageRepairCause{Kind: kind, Count: causes[kind]})
		}
	}
	return out
}

// factoryUsageReport builds the bounded project/window projection from the
// journal items and the ledger rows in [since, until). Late or replayed rows
// are deduplicated by durable identity here too, so a report never depends on
// ingestion having blocked dispatch. Items are ordered newest id first and
// paginated with the `before` cursor.
func factoryUsageReport(items []FactoryItem, rows []UsageRow, project string, since, until time.Time, before string, limit int) contract.FactoryUsageReport {
	if limit <= 0 {
		limit = factoryUsagePageDefault
	}
	if limit > factoryUsagePageMax {
		limit = factoryUsagePageMax
	}
	seen := map[string]bool{}
	deduped := make([]UsageRow, 0, len(rows))
	for _, row := range rows {
		key := row.key()
		if seen[key] {
			continue
		}
		seen[key] = true
		deduped = append(deduped, row)
	}

	cleanProject := strings.TrimSpace(project)
	compareProject := ""
	if cleanProject != "" {
		compareProject = filepath.Clean(cleanProject)
	}
	owners := map[string]string{}
	inJournal := map[string]bool{}
	matched := make([]FactoryItem, 0, len(items))
	for _, item := range items {
		if item.State == "discarded" {
			continue
		}
		if compareProject != "" && (item.ProjectRoot == "" || filepath.Clean(item.ProjectRoot) != compareProject) {
			continue
		}
		matched = append(matched, item)
		inJournal[item.ID] = true
		for _, worker := range item.Workers {
			if worker.AgentID != "" {
				owners[worker.AgentID] = item.ID
			}
		}
	}
	byItem := map[string][]UsageRow{}
	for _, row := range deduped {
		id := row.ItemID
		if id == "" {
			id = owners[row.AgentID]
		}
		if id == "" || !inJournal[id] {
			continue
		}
		byItem[id] = append(byItem[id], row)
	}

	sort.Slice(matched, func(i, j int) bool { return matched[i].ID > matched[j].ID })
	totals := contract.FactoryUsageTotals{}
	entries := make([]contract.FactoryItemUsage, 0, len(matched))
	for _, item := range matched {
		entry := factoryUsageForItem(item, byItem[item.ID], since, until)
		mergeUsageTotals(&totals, entry.Totals)
		entries = append(entries, entry)
	}

	start := 0
	if before != "" {
		start = len(entries)
		for i, entry := range entries {
			if entry.ItemID < before {
				start = i
				break
			}
		}
	}
	end := start + limit
	if end > len(entries) {
		end = len(entries)
	}
	rep := contract.FactoryUsageReport{
		ProjectRoot: strings.TrimSpace(project),
		Window:      contract.FactoryUsageWindow{Since: since, Until: until},
		Totals:      totals,
		Items:       append([]contract.FactoryItemUsage{}, entries[start:end]...),
	}
	if end < len(entries) && end > start {
		rep.NextBefore = entries[end-1].ItemID
		rep.Truncated = true
	}
	return rep
}

// ItemUsage is one item's usage read over [since, until) from the ledger.
func (a *factoryAPI) ItemUsage(item FactoryItem, since, until time.Time) (contract.FactoryItemUsage, error) {
	if a == nil || a.fleet == nil || a.fleet.usage == nil {
		return contract.FactoryItemUsage{}, ErrFactoryUnavailable
	}
	rows, err := a.fleet.usage.Range(since, until)
	if err != nil {
		return contract.FactoryItemUsage{}, err
	}
	return factoryUsageForItem(item, rows, since, until), nil
}

// UsageReport is the bounded project/window projection over the ledger.
func (a *factoryAPI) UsageReport(items []FactoryItem, project string, since, until time.Time, before string, limit int) (contract.FactoryUsageReport, error) {
	if a == nil || a.fleet == nil || a.fleet.usage == nil {
		return contract.FactoryUsageReport{}, ErrFactoryUnavailable
	}
	rows, err := a.fleet.usage.Range(since, until)
	if err != nil {
		return contract.FactoryUsageReport{}, err
	}
	return factoryUsageReport(items, rows, project, since, until, before, limit), nil
}
