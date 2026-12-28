package bridge

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"marshal/web/bridge/contract"
)

// FactoryItemSummary is contract.FactoryItemSummary: one work item as the list
// surfaces read it. Its doc comment holds the audit of which reader uses which
// field.
type FactoryItemSummary = contract.FactoryItemSummary

// FactoryItemPage is contract.FactoryItemPage: the summary list's answer.
type FactoryItemPage = contract.FactoryItemPage

const (
	// factorySummaryHistoryFloor and factorySummaryHistoryCap bound the journal
	// tail a summary carries: at least the last entries, never more than the cap.
	factorySummaryHistoryFloor = 20
	factorySummaryHistoryCap   = 200
	// factorySummaryMessage is the longest journal message a summary carries.
	factorySummaryMessage = 240
	// factorySummaryPlanHead is the longest first plan line a summary carries.
	factorySummaryPlanHead = 240
	// factoryClosedPageDefault and factoryClosedPageMax bound the paged request
	// for closed items.
	factoryClosedPageDefault = 50
	factoryClosedPageMax     = 200
)

// factorySummaryMarkers are the journal entries a list surface reads the
// position of: a wait for checks that has run long, and a conflict being found
// or answered. A summary keeps the journal from the oldest of their latest
// occurrences, so what a reader looks for after one is still there.
var factorySummaryMarkers = map[string]bool{
	"ci_wait":                   true,
	"pr_conflicting":            true,
	"restack_conflict":          true,
	"ready_conflicting":         true,
	"completion_merge_conflict": true,
}

var factoryPlanTaskHeading = regexp.MustCompile(`(?m)^ {0,3}##\s+Task\s+(\d+)\b`)

// factorySummarize reduces an item to its summary. It reads the item and never
// changes it: every slice it keeps is a copy, so the journal record is not
// shared with the answer.
func factorySummarize(item FactoryItem) FactoryItemSummary {
	plan := item.Draft.Plan
	if n := len(item.Approvals); n > 0 {
		plan = item.Approvals[n-1].Plan
	}
	draft := item.Draft
	draft.Plan, draft.Spec = "", ""
	draft.PlanFrom, draft.SpecFrom, draft.EditSnapshot = nil, nil, nil
	draft.Brief = nil
	// The issue reference is short and a card shows it, so the summary keeps
	// it; it is copied so the answer never shares the journal's pointer.
	draft.Issue = factoryCloneIssue(draft.Issue)
	draft.Config = factorySummaryConfig(draft.Config)

	approvals := []FactoryApproval{}
	if n := len(item.Approvals); n > 0 {
		last := item.Approvals[n-1]
		last.Plan, last.Spec = "", ""
		last.PlanFrom, last.SpecFrom, last.EditSnapshot = nil, nil, nil
		last.Config = factorySummaryConfig(last.Config)
		approvals = append(approvals, last)
	}

	rounds := []FactoryRound{}
	if n := len(item.Rounds); n > 0 {
		rounds = append(rounds, factorySummaryRound(item.Rounds[n-1]))
	}

	var placement *FactoryPlacement
	if item.Placement != nil {
		p := *item.Placement
		placement = &p
	}
	var reviewChoice *FactoryReviewChoice
	if item.ReviewChoice != nil {
		c := *item.ReviewChoice
		reviewChoice = &c
	}
	return FactoryItemSummary{
		ID: item.ID, Title: item.Title, State: item.State, Stage: item.Stage,
		RepoID: item.RepoID, ProjectRoot: item.ProjectRoot,
		HostID: factoryItemHost(item), Placement: placement, Hold: item.Hold,
		Branch: item.Branch, BaseSHA: item.BaseSHA, Version: item.Version,
		Priority:   item.Priority,
		Draft:      draft,
		Approvals:  approvals,
		Grants:     append([]FactoryGrant{}, item.Grants...),
		Rounds:     rounds,
		Workers:    append([]contract.FactoryWorker{}, item.Workers...),
		PRs:        append([]contract.FactoryPR{}, item.PRs...),
		Effects:    factorySummaryEffects(item),
		Decision:   item.Decision,
		History:    factorySummaryHistory(item.History),
		Completion: item.Completion, Delivery: item.Delivery,
		CreatedAt: item.CreatedAt, ApprovedAt: item.ApprovedAt, UpdatedAt: item.UpdatedAt,
		Rank: item.Rank, Needs: item.Needs, NotAlongside: item.NotAlongside,
		BacklogEntryID: item.BacklogEntryID, Submission: item.Submission, Stack: item.Stack,
		RoundCount:   len(item.Rounds),
		PlanHead:     factoryPlanHead(plan),
		PlanTasks:    factoryPlanTasks(plan),
		RoundCauses:  factoryRoundCauseCounts(item),
		ReviewChoice: reviewChoice,
	}
}

// factoryRoundCauseCounts counts the item's rounds by what each was for, for the
// summary a list reads (design D7): the repairs that spend the allowance, the
// current approval's conflict merges, the answered questions and the resumes. A
// round journalled before causes existed counts as a repair, as it spends the
// allowance (design D1). It returns nil when no round records a cause, so an
// item from before causes existed reads as it always did.
func factoryRoundCauseCounts(item FactoryItem) *contract.FactoryRoundCauseCounts {
	caused := false
	for _, r := range item.Rounds {
		if len(r.Causes) > 0 {
			caused = true
			break
		}
	}
	if !caused {
		return nil
	}
	return &contract.FactoryRoundCauseCounts{
		Repairs:   factoryRepairRounds(item),
		Merges:    factoryConflictMerges(item),
		Questions: factoryRoundCauseCount(item, contract.FactoryRoundCauseQuestion),
		Resumes:   factoryRoundCauseCount(item, contract.FactoryRoundCauseResume),
	}
}

// factoryRoundCauseCount counts the item's rounds that name cause.
func factoryRoundCauseCount(item FactoryItem, cause string) int {
	n := 0
	for _, r := range item.Rounds {
		if factoryCauseNamed(r.Causes, cause) {
			n++
		}
	}
	return n
}

func factorySummaryConfig(c contract.FactoryConfig) contract.FactoryConfig {
	c.ReviewerInstructions = ""
	return c
}

// factorySummaryRound keeps what a list reads of a round: its identity, its
// checks and the review's verdict and findings, without the narration, the
// check log tails and the findings' bodies.
func factorySummaryRound(r FactoryRound) FactoryRound {
	if r.CI != nil {
		ci := *r.CI
		ci.Checks = append([]contract.FactoryCheck{}, ci.Checks...)
		for i := range ci.Checks {
			ci.Checks[i].LogTail = ""
		}
		r.CI = &ci
	}
	r.Implementation = factorySummaryReport(r.Implementation)
	r.Review = factorySummaryReport(r.Review)
	r.PlanEvidence = nil
	if r.Acceptance != nil {
		acceptance := *r.Acceptance
		acceptance.Findings = factorySummaryFindings(acceptance.Findings)
		r.Acceptance = &acceptance
	}
	return r
}

func factorySummaryReport(r *contract.FactoryReport) *contract.FactoryReport {
	if r == nil {
		return nil
	}
	report := *r
	report.Narration = nil
	report.Findings = factorySummaryFindings(report.Findings)
	return &report
}

func factorySummaryFindings(in []contract.ReviewFinding) []contract.ReviewFinding {
	out := make([]contract.ReviewFinding, len(in))
	for i, f := range in {
		f.Body = ""
		out[i] = f
	}
	return out
}

// factorySummaryEffects keeps the effects a list reads: the latest, any still in
// flight, each worker's spawn effect and each worker's latest delegated turn.
// An outcome keeps its verdict and error and loses its report.
func factorySummaryEffects(item FactoryItem) []FactoryEffect {
	keep := map[int]bool{}
	spawn := map[string]bool{}
	for _, w := range item.Workers {
		spawn[w.SpawnEffectID] = true
	}
	delegated := map[string]int{}
	for i, e := range item.Effects {
		if i == len(item.Effects)-1 || e.Status == "prepared" || e.Status == "dispatched" || spawn[e.ID] {
			keep[i] = true
		}
		if e.Delegated != nil {
			delegated[e.Delegated.WorkerID] = i
		}
	}
	for _, i := range delegated {
		keep[i] = true
	}
	out := []FactoryEffect{}
	for i, e := range item.Effects {
		if !keep[i] {
			continue
		}
		if e.Outcome != nil {
			outcome := *e.Outcome
			if outcome.Report != nil {
				outcome.Report = &contract.FactoryReport{Outcome: outcome.Report.Outcome}
			}
			outcome.ChangedPaths = nil
			outcome.PlanEvidence = nil
			e.Outcome = &outcome
		}
		out = append(out, e)
	}
	return out
}

// factorySummaryHistory keeps the journal's tail: from the oldest of the latest
// occurrences of the entries a list reads the position of, or the last
// entries when they are nearer, and never more than the cap.
func factorySummaryHistory(history []FactoryEvent) []FactoryEvent {
	start := len(history) - factorySummaryHistoryFloor
	seen := map[string]int{}
	for i, e := range history {
		if factorySummaryMarkers[e.Kind] {
			seen[e.Kind] = i
		}
	}
	for _, i := range seen {
		if i < start {
			start = i
		}
	}
	if start < len(history)-factorySummaryHistoryCap {
		start = len(history) - factorySummaryHistoryCap
	}
	if start < 0 {
		start = 0
	}
	tail := append([]FactoryEvent{}, history[start:]...)
	for i := range tail {
		if r := []rune(tail[i].Message); len(r) > factorySummaryMessage {
			tail[i].Message = string(r[:factorySummaryMessage])
		}
	}
	return tail
}

// factoryPlanHead is the first line of the plan that is not a heading.
func factoryPlanHead(plan string) string {
	for _, line := range strings.Split(plan, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if r := []rune(line); len(r) > factorySummaryPlanHead {
			line = string(r[:factorySummaryPlanHead])
		}
		return line
	}
	return ""
}

// factoryPlanTasks is the task numbers the plan's `## Task N` headings name, in
// order and each once.
func factoryPlanTasks(plan string) []int {
	out := []int{}
	seen := map[int]bool{}
	for _, m := range factoryPlanTaskHeading.FindAllStringSubmatch(plan, -1) {
		n, err := strconv.Atoi(m[1])
		if err != nil || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

// factorySummaryList answers the items a summary request asks for. The default
// list is the live work and what closed within factoryArchiveAfter of now, so a
// client can say what merged today. An older closed item stays out, except one
// a listed item needs, so an edge to finished work still resolves, and one an
// archived request asked for through `include=closed` (spec D3). `state=closed`
// answers the closed items alone, newest first, a page at a time from the
// `before` cursor the previous page returned.
func factorySummaryList(items []FactoryItem, closedOnly, includeClosed bool, before string, limit int, signals map[string][]FactorySignal, now time.Time) (FactoryItemPage, error) {
	if closedOnly {
		return factoryClosedPage(items, before, limit, signals)
	}
	needed := map[string]bool{}
	for _, item := range items {
		if item.State == "closed" {
			continue
		}
		for _, id := range item.Needs {
			needed[id] = true
		}
	}
	page := FactoryItemPage{Items: []FactoryItemSummary{}}
	blockedCounts, blockedIDs := factoryBlockedQueuedCounts(items)
	seen := map[string]bool{}
	for _, item := range items {
		if item.State == "closed" && !needed[item.ID] && !includeClosed && factoryArchived(item, now) {
			for _, w := range item.Workers {
				if w.AgentID != "" && !seen[w.AgentID] {
					seen[w.AgentID] = true
					page.ClosedWorkerIDs = append(page.ClosedWorkerIDs, w.AgentID)
				}
			}
			continue
		}
		summary := factorySummarize(item)
		summary.BlockedQueuedCount, summary.BlockedQueuedIDs = blockedCounts[item.ID], blockedIDs[item.ID]
		summary.Signals = signals[item.ID]
		page.Items = append(page.Items, summary)
	}
	page.Total = len(page.Items)
	return page, nil
}

func factoryClosedPage(items []FactoryItem, before string, limit int, signals map[string][]FactorySignal) (FactoryItemPage, error) {
	closed := []FactoryItem{}
	for _, item := range items {
		if item.State == "closed" {
			closed = append(closed, item)
		}
	}
	sort.SliceStable(closed, func(i, j int) bool {
		if !closed[i].UpdatedAt.Equal(closed[j].UpdatedAt) {
			return closed[i].UpdatedAt.After(closed[j].UpdatedAt)
		}
		return closed[i].ID > closed[j].ID
	})
	start := 0
	if before != "" {
		at, id, ok := factoryClosedCursorParts(before)
		if !ok {
			return FactoryItemPage{}, fmt.Errorf("%w: before is not a cursor this route returned", errFactoryInput)
		}
		start = len(closed)
		for i, item := range closed {
			if item.UpdatedAt.UnixNano() < at || (item.UpdatedAt.UnixNano() == at && item.ID < id) {
				start = i
				break
			}
		}
	}
	end := start + limit
	if end > len(closed) {
		end = len(closed)
	}
	page := FactoryItemPage{Items: []FactoryItemSummary{}, Total: len(closed)}
	blockedCounts, blockedIDs := factoryBlockedQueuedCounts(items)
	for _, item := range closed[start:end] {
		summary := factorySummarize(item)
		summary.BlockedQueuedCount, summary.BlockedQueuedIDs = blockedCounts[item.ID], blockedIDs[item.ID]
		summary.Signals = signals[item.ID]
		page.Items = append(page.Items, summary)
	}
	if end < len(closed) && end > start {
		last := closed[end-1]
		page.NextBefore = fmt.Sprintf("%d:%s", last.UpdatedAt.UnixNano(), last.ID)
	}
	return page, nil
}

func factoryClosedCursorParts(cursor string) (int64, string, bool) {
	head, id, ok := strings.Cut(cursor, ":")
	if !ok || id == "" {
		return 0, "", false
	}
	at, err := strconv.ParseInt(head, 10, 64)
	if err != nil {
		return 0, "", false
	}
	return at, id, true
}

// factoryListLimit reads the page size of a closed request.
func factoryListLimit(raw string) (int, error) {
	if raw == "" {
		return factoryClosedPageDefault, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > factoryClosedPageMax {
		return 0, fmt.Errorf("%w: limit takes 1 to %d", errFactoryInput, factoryClosedPageMax)
	}
	return n, nil
}

// writeJSONConditional answers a read whose body a client can revalidate: it
// marshals the answer, derives a validator from the bytes, and answers 304 with
// no body when the request's If-None-Match names it.
//
// The validator is a hash of the content, not of a version counter, because the
// answer carries computed fields (a submission's size, an assessment's
// freshness) that change with no item version moving. It is strong here; the
// web listener's gzip wrapper weakens it on the way out, and the comparison
// below is the weak one so a client that echoes the weakened validator matches.
func writeJSONConditional(w http.ResponseWriter, r *http.Request, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not encode the answer"})
		return
	}
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	// The type is set before the 304 too: the gzip wrapper reads it to weaken the
	// validator the same way on both answers.
	w.Header().Set("Content-Type", "application/json")
	if etagMatches(r.Header.Values("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(append(body, '\n'))
}

// etagMatches reports whether an If-None-Match header names etag, by weak
// comparison (RFC 9110 8.8.3.2): the W/ prefix is ignored on both sides, and
// `*` matches any current representation.
func etagMatches(headers []string, etag string) bool {
	want := strings.TrimPrefix(etag, "W/")
	for _, header := range headers {
		for _, candidate := range strings.Split(header, ",") {
			candidate = strings.TrimSpace(candidate)
			if candidate == "*" || strings.TrimPrefix(candidate, "W/") == want {
				return true
			}
		}
	}
	return false
}
