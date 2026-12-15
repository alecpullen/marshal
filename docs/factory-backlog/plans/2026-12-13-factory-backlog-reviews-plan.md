# Factory backlog from reviews — implementation plan

- **Spec**: `docs/factory-backlog/design.md`
- **Authored against**: `373e81f64` on `fix/factory-worker-tracking`, 2026-12-13
- **Plan slug** (the commit prefix): `factory-backlog-reviews`
- **Seeded files**: this run is seeded with its plan and spec as
  `docs/marshal-factory/<item id>/plan.md` and `spec.md`; tasks 2 and 5 copy
  them into `docs/factory-backlog/`.

## Goal

The bridge files the review findings the factory will not act on — every nit
a recorded review carries, and every blocking or uncapped should-fix finding a
person accepted at readiness — into the project backlog, where the Studio's
Backlog tab and the `factory_backlog_*` MCP tools already show entries. A
person sees them and decides on them as on any entry; an agent pointed at the
backlog over MCP reads them.

## Non-goals

The findings of stopped, exhausted or discarded items; postmortem observations;
retracting an entry when a later repair fixes its finding; a Studio filter or
bulk actions; a new MCP tool; a TUI surface.

## Assumptions

From the spec: filing is automatic with no toggle; a new entry goes to the
bottom; the checks tab's manual "Add to backlog" stays; the Studio gains no
filter.

One detail of the approved spec is amended in the spec and here: the sheet
offers "Open the item" as a kit `Btn` in its action row, not as a tappable
pill. `docs/studio-flutter/design-system.md` §5 reserves a `Pill` for "a fact
or a setting, never an action that leaves the screen", and opening the item
leaves the screen.

## Contracts

Declarations more than one task uses. Package `bridge` aliases the contract
types it names here unqualified (`FactoryItem`, `FactoryRound`, `FactoryReport`,
`ReviewFinding`, `BacklogEntryCreate`, `BacklogLink`, `BacklogSource`); an
acceptance is `contract.FactoryAcceptance`, imported from
`marshal/web/bridge/contract`.

```go
// web/bridge/backlog_store.go — beside backlogSourcePerson and backlogSourceClient
const backlogSourceFactory = "factory"

// web/bridge/backlog_reviews.go (new)
type backlogReviewCandidate struct {
	Round    FactoryRound
	Index    int
	Finding  ReviewFinding
	Accepted bool // from the round's acceptance rather than its review
}

// Rounds by number; within a round the review's nits by index, then the
// acceptance's non-nit findings by index. A nameless finding is left out.
func backlogReviewCandidates(item FactoryItem) []backlogReviewCandidate

// "<itemId>/<round>/<index>": the form the Studio's manual action writes.
func backlogFindingRef(itemID string, round, index int) string

// "review-finding:<itemId>:<round>:<index>" or "review-accepted:…".
func backlogReviewRequestID(itemID string, c backlogReviewCandidate) string

// Trimmed and lower-cased.
func backlogFoldTitle(title string) string

// At most max bytes, cut on a rune boundary.
func backlogCutBytes(s string, max int) string

func backlogReviewNotes(item FactoryItem, c backlogReviewCandidate) string
func backlogReviewCreate(item FactoryItem, c backlogReviewCandidate) BacklogEntryCreate

// Files the item's candidates not already filed. A closed store, or a rank
// with no room below, fails the pass; a finding the store refuses is skipped
// and the errors are joined.
func (r *backlogReconciler) fileReviews(item FactoryItem) error
```

```dart
// app/lib/src/ui/project/backlog_tab.dart
static String BacklogTab.sourceWords(String kind, String? clientID)
    // 'factory' → 'From a review'
// _EntrySheet gains, and _open passes widget.onOpenItem to it:
final void Function(String itemID)? onOpenItem;
```

## Task 1: The contract and store accept the `factory` source kind

**Goal**: an entry can be created with source kind `factory`, the journal
round-trips it, and the Dart contract carries the updated comment.

**Files**: `web/bridge/contract/backlog.go`, `web/bridge/backlog_store.go`,
`web/bridge/backlog_store_test.go`, `app/lib/src/client/contract.g.dart`
(regenerated).

**Steps**:

1. In `web/bridge/contract/backlog.go`, replace:

```go
// BacklogSource is who asked for an entry: the person, or an MCP client by its
// id.
type BacklogSource struct {
	Kind     string `json:"kind"` // person | client
	ClientID string `json:"clientId,omitempty"`
}
```

with:

```go
// BacklogSource is who asked for an entry: the person, an MCP client by its
// id, or the bridge itself for an entry it filed from a review finding.
type BacklogSource struct {
	Kind     string `json:"kind"` // person | client | factory
	ClientID string `json:"clientId,omitempty"`
}
```

2. In `web/bridge/backlog_store.go`, replace the source constants:

```go
const (
	backlogSourcePerson = "person"
	backlogSourceClient = "client"
)
```

with:

```go
const (
	backlogSourcePerson = "person"
	backlogSourceClient = "client"
	// backlogSourceFactory is the bridge filing a review finding it will not
	// act on (docs/factory-backlog/design.md).
	backlogSourceFactory = "factory"
)
```

3. In the same file, `backlogCheckSource` (the `switch source.Kind` whose
   first case is `backlogSourcePerson`): change that case to
   `case backlogSourcePerson, backlogSourceFactory:`, reword its doc comment's
   first sentence to "holds one entry's source to the kinds of caller spec §6.1
   allows: the person, an MCP client, or the bridge filing a review finding.",
   and change the default's message to
   `"backlog source kind %q is not one of person, client, factory"`. No test
   pins the old message (`grep -rn "is not one of person, client" web/bridge`
   finds only the store).

4. Append to `web/bridge/backlog_store_test.go`:

```go
func TestBacklogStoreFactorySourceRoundTrips(t *testing.T) {
	s, dir := openBacklogStore(t)
	created, err := s.Create(
		BacklogEntryCreate{RequestID: "factory-1", ProjectRoot: backlogTestRoot, Title: "name it plainly"},
		BacklogSource{Kind: backlogSourceFactory},
	)
	if err != nil {
		t.Fatalf("create with a factory source: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := OpenBacklogStore(dir, backlogTestClock())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	entry, err := reopened.Get(created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if entry.Source != (BacklogSource{Kind: backlogSourceFactory}) {
		t.Fatalf("source = %+v, want factory", entry.Source)
	}
	if err := backlogCheckSource(BacklogSource{Kind: "reviewer"}); err == nil {
		t.Fatal("an unknown source kind was accepted")
	}
}
```

5. Regenerate the Dart module (the `BacklogSource` doc comment is copied
   into it):

```bash
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update
```

**Verify**:

```bash
go test ./web/bridge/ -run 'TestBacklogStore'
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
```

Both pass; `git status` shows `contract.g.dart` modified.

Commit: `factory-backlog-reviews: task 1 — accept the factory backlog source kind`

## Task 2: The reconciler files review findings

**Goal**: after every item change and once at start-up, the backlog
reconciler files the item's nits and accepted findings as entries, once each.

**Files**: `web/bridge/backlog_reviews.go` (new),
`web/bridge/backlog_reconcile.go`, `web/bridge/backlog_reviews_test.go` (new),
`docs/factory-backlog/design.md` (created from this run's seeded spec and
committed with this task, per AGENTS.md).

**Steps**:

1. Create `web/bridge/backlog_reviews.go`:

```go
package bridge

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"
)

// The review findings the factory will not act on are filed into the backlog
// (docs/factory-backlog/design.md): every nit a recorded review carries,
// which includes a should-fix the cap turned into a nit, and every non-nit
// finding a person accepted at readiness. The reconciler files them after
// every item change and once over every item at start-up, so whatever happened
// while no bridge was running is filed when it next starts.

// The tags a filed entry carries, and the request-ID forms that make a
// repeated filing replay the entry it first answered.
const (
	backlogTagReview        = "review"
	backlogTagNit           = "nit"
	backlogTagAccepted      = "accepted"
	backlogRequestFinding   = "review-finding:%s:%d:%d"
	backlogRequestAccepted  = "review-accepted:%s:%d:%d"
)

// backlogReviewCandidate is one finding the filing pass may file: its round,
// its index in that round's review, the finding, and whether the round's
// acceptance rather than its review is what carries it.
type backlogReviewCandidate struct {
	Round    FactoryRound
	Index    int
	Finding  ReviewFinding
	Accepted bool
}

// backlogReviewCandidates lists the findings of an item the pass may file, in
// the order they are filed: rounds by number, and within a round the review's
// nits by index, then the acceptance's non-nit findings by index. A nameless
// finding is left out: the store refuses an empty title, and a finding with no
// title says nothing a person could act on.
func backlogReviewCandidates(item FactoryItem) []backlogReviewCandidate {
	rounds := make([]FactoryRound, len(item.Rounds))
	copy(rounds, item.Rounds)
	sort.Slice(rounds, func(i, j int) bool { return rounds[i].Number < rounds[j].Number })
	var out []backlogReviewCandidate
	for _, round := range rounds {
		if round.Review != nil {
			for n, f := range round.Review.Findings {
				if f.Severity == "nit" && strings.TrimSpace(f.Title) != "" {
					out = append(out, backlogReviewCandidate{Round: round, Index: n, Finding: f})
				}
			}
		}
		if round.Acceptance != nil {
			for n, f := range round.Acceptance.Findings {
				if f.Severity != "nit" && strings.TrimSpace(f.Title) != "" {
					out = append(out, backlogReviewCandidate{Round: round, Index: n, Finding: f, Accepted: true})
				}
			}
		}
	}
	return out
}

// backlogFindingRef is a finding's link reference: the item, the round and the
// index, in the form the Studio's own "Add to backlog" writes
// (BacklogModel._findingRef), so a finding the person filed by hand is
// recognised.
func backlogFindingRef(itemID string, round, index int) string {
	return fmt.Sprintf("%s/%d/%d", itemID, round, index)
}

// backlogReviewRequestID is the filing's request ID. It names the finding, so
// the store's replay answers a repeated filing with the entry it first
// answered, and an entry the person deleted is not filed again.
func backlogReviewRequestID(itemID string, c backlogReviewCandidate) string {
	if c.Accepted {
		return fmt.Sprintf(backlogRequestAccepted, itemID, c.Round.Number, c.Index)
	}
	return fmt.Sprintf(backlogRequestFinding, itemID, c.Round.Number, c.Index)
}

// backlogFoldTitle is how two titles are compared: trimmed and case-folded,
// the factory's own rule for a finding re-worded between rounds.
func backlogFoldTitle(title string) string {
	return strings.ToLower(strings.TrimSpace(title))
}

// backlogCutBytes cuts s to at most max bytes, on a rune boundary.
func backlogCutBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}

// backlogReviewNotes is the entry's notes: the finding's body, then the lines
// that say where it is, how severe it was, which item and round it came from
// and, for an accepted finding, why the person accepted it. They are built
// from the finding and the item alone, so the same finding always yields the
// same bytes and a repeated filing replays.
func backlogReviewNotes(item FactoryItem, c backlogReviewCandidate) string {
	var b strings.Builder
	if body := strings.TrimSpace(c.Finding.Body); body != "" {
		b.WriteString(body)
		b.WriteString("\n\n")
	}
	if path := strings.TrimSpace(c.Finding.Path); path != "" {
		b.WriteString("- Where: " + path)
		if c.Finding.Line > 0 {
			fmt.Fprintf(&b, ":%d", c.Finding.Line)
		}
		b.WriteString("\n")
	}
	b.WriteString("- Severity: " + c.Finding.Severity)
	if c.Finding.ReportedSeverity != "" {
		b.WriteString(" (reported as " + c.Finding.ReportedSeverity + ")")
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "- Item: %s (%s)\n", item.Title, item.ID)
	fmt.Fprintf(&b, "- Round: %d, head %s\n", c.Round.Number, c.Round.HeadSHA)
	if c.Accepted && c.Round.Acceptance != nil {
		if reason := strings.TrimSpace(c.Round.Acceptance.Reason); reason != "" {
			fmt.Fprintf(&b, "- Accepted: %s\n", reason)
		}
	}
	return backlogCutBytes(strings.TrimSuffix(b.String(), "\n"), backlogNotesBytes)
}

// backlogReviewCreate is the entry a candidate files: the finding's title, its
// notes, the review tag and nit or accepted, the two links that say which
// finding on which item it came from, and the bridge as its source.
func backlogReviewCreate(item FactoryItem, c backlogReviewCandidate) BacklogEntryCreate {
	title := backlogCutRunes(strings.TrimSpace(c.Finding.Title), backlogTitleRunes)
	tag := backlogTagNit
	if c.Accepted {
		tag = backlogTagAccepted
	}
	return BacklogEntryCreate{
		RequestID:   backlogReviewRequestID(item.ID, c),
		ProjectRoot: item.ProjectRoot,
		Title:      title,
		Notes:      backlogReviewNotes(item, c),
		Tags:       []string{backlogTagReview, tag},
		Links: []BacklogLink{
			{Kind: backlogLinkFinding, Ref: backlogFindingRef(item.ID, c.Round.Number, c.Index), Title: title},
			{Kind: backlogLinkItem, Ref: item.ID, Title: item.Title},
		},
	}
}

// fileReviews files the review findings of one item the factory will not act
// on. A finding already linked by an entry of the project — the Studio's "Add
// to backlog" wrote it, or an earlier pass did — is not filed again, and
// neither is one whose title a finding already filed from the same item
// carries, whether that finding is in an earlier round of the item or in an
// entry whose link names the item, so a review a restack carried onto a new
// round files nothing a second time. A finding the store refuses is skipped
// and the others are filed; the errors are joined for the caller to log.
func (r *backlogReconciler) fileReviews(item FactoryItem) error {
	if r == nil || r.store == nil {
		return nil
	}
	candidates := backlogReviewCandidates(item)
	if len(candidates) == 0 {
		return nil
	}
	entries, err := r.store.List(item.ProjectRoot)
	if err != nil {
		return err
	}
	linked := make(map[string]bool)
	filedTitles := make(map[string]bool)
	for _, entry := range entries {
		for _, link := range entry.Links {
			if link.Kind != backlogLinkFinding {
				continue
			}
			linked[link.Ref] = true
			if strings.HasPrefix(link.Ref, item.ID+"/") {
				filedTitles[backlogFoldTitle(entry.Title)] = true
			}
		}
	}
	var errs []error
	for _, c := range candidates {
		title := backlogFoldTitle(c.Finding.Title)
		if linked[backlogFindingRef(item.ID, c.Round.Number, c.Index)] || filedTitles[title] {
			continue
		}
		// The title counts as filed before the write, so a later finding with
		// the same title is not filed in place of one the store refused.
		filedTitles[title] = true
		if _, err := r.store.Create(backlogReviewCreate(item, c), BacklogSource{Kind: backlogSourceFactory}); err != nil {
			errs = append(errs, fmt.Errorf("round %d finding %d: %w", c.Round.Number, c.Index, err))
		}
	}
	return errors.Join(errs...)
}
```

   *Amended in execution:* the title is cut with `backlogCutRunes`, an exact
   rune-boundary cut added beside `backlogCutBytes`, not `truncateRunes` as
   written above. `truncateRunes` (`web/bridge/runs.go`) appends an ellipsis,
   which would make a 201-rune title that the store refuses at its 200-rune
   limit, so a long title would have been skipped silently instead of filed.

2. In `web/bridge/backlog_reconcile.go`, `Observe` gains the filing as its
   first step. Replace:

```go
func (r *backlogReconciler) Observe(item FactoryItem) {
	if err := r.adopt(item); err != nil {
```

with:

```go
func (r *backlogReconciler) Observe(item FactoryItem) {
	if err := r.fileReviews(item); err != nil {
		slog.Default().Warn("webbridge: file the review findings the factory set aside", "item", item.ID, "err", err)
	}
	if err := r.adopt(item); err != nil {
```

3. In the same file, `Reconcile`'s loop over `r.all()` files each item before
   adopting from it. Replace:

```go
		for _, item := range r.all() {
			if err := r.adopt(item); err != nil {
```

with:

```go
		for _, item := range r.all() {
			if err := r.fileReviews(item); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", item.ID, err))
			}
			if err := r.adopt(item); err != nil {
```

4. Create `web/bridge/backlog_reviews_test.go`:

```go
package bridge

import (
	"errors"
	"strings"
	"testing"

	"marshal/web/bridge/contract"
)

// reviewedItem is an item with one reviewed round whose review carries the
// findings a test names.
func reviewedItem(findings ...ReviewFinding) FactoryItem {
	item := FactoryItem{ID: "item-1", ProjectRoot: backlogTestRoot, Title: "Reliable session recovery"}
	item.Rounds = []FactoryRound{{Number: 1, HeadSHA: "head-1", Review: &FactoryReport{Outcome: "needs_input", Findings: findings}}}
	return item
}

// filedEntries is the project's backlog, in rank order.
func filedEntries(t *testing.T, env *backlogReconcileEnv) []BacklogEntry {
	t.Helper()
	entries, err := env.store.List(backlogTestRoot)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	return entries
}

func TestBacklogReviewsFilesTheNitsOfAReview(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(
		ReviewFinding{Severity: "blocking", Title: "the retry loop", Path: "internal/x.go", Line: 42, Body: "It never ends."},
		ReviewFinding{Severity: "nit", Title: "name it plainly", Path: "internal/x.go", Line: 42, Body: "call it done"},
		ReviewFinding{Severity: "nit", Title: "tidy the note", Path: "docs/note.md", ReportedSeverity: "should-fix"},
	)
	env.item(item)

	env.follow.Observe(item)

	entries := filedEntries(t, env)
	if len(entries) != 2 {
		t.Fatalf("filed %d entries, want the two nits and not the blocker: %+v", len(entries), entries)
	}
	first := entries[0]
	if first.Title != "name it plainly" || first.State != backlogOpen || first.Source != (BacklogSource{Kind: backlogSourceFactory}) {
		t.Fatalf("first entry = %+v", first)
	}
	if got, want := strings.Join(first.Tags, ","), "review,nit"; got != want {
		t.Fatalf("tags = %q, want %q", got, want)
	}
	wantLinks := []BacklogLink{
		{Kind: "finding", Ref: "item-1/1/1", Title: "name it plainly"},
		{Kind: "item", Ref: "item-1", Title: "Reliable session recovery"},
	}
	if len(first.Links) != 2 || first.Links[0] != wantLinks[0] || first.Links[1] != wantLinks[1] {
		t.Fatalf("links = %+v, want %+v", first.Links, wantLinks)
	}
	wantNotes := "call it done\n\n- Where: internal/x.go:42\n- Severity: nit\n- Item: Reliable session recovery (item-1)\n- Round: 1, head head-1"
	if first.Notes != wantNotes {
		t.Fatalf("notes = %q, want %q", first.Notes, wantNotes)
	}
	second := entries[1]
	if second.Title != "tidy the note" {
		t.Fatalf("second entry = %+v", second)
	}
	// A capped should-fix is a nit whose notes keep the severity the reviewer stated.
	wantNotes = "- Where: docs/note.md\n- Severity: nit (reported as should-fix)\n- Item: Reliable session recovery (item-1)\n- Round: 1, head head-1"
	if second.Notes != wantNotes {
		t.Fatalf("capped nit notes = %q, want %q", second.Notes, wantNotes)
	}
}

func TestBacklogReviewsFilesAcceptedFindingsOnce(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(
		ReviewFinding{Severity: "blocking", Title: "the retry loop", Body: "It never ends."},
		ReviewFinding{Severity: "should-fix", Title: "log the retry"},
		ReviewFinding{Severity: "nit", Title: "name it plainly"},
	)
	item.Rounds[0].Acceptance = &contract.FactoryAcceptance{
		DecisionID: "decision-1", HeadSHA: "head-1", Reason: "read it, it can ship",
		Findings: item.Rounds[0].Review.Findings,
	}
	env.item(item)

	env.follow.Observe(item)

	entries := filedEntries(t, env)
	if len(entries) != 3 {
		t.Fatalf("filed %d entries, want the nit and the two accepted findings: %+v", len(entries), entries)
	}
	byTitle := map[string]BacklogEntry{}
	for _, e := range entries {
		byTitle[e.Title] = e
	}
	if got, want := strings.Join(byTitle["name it plainly"].Tags, ","), "review,nit"; got != want {
		t.Fatalf("nit tags = %q, want %q", got, want)
	}
	accepted := byTitle["the retry loop"]
	if got, want := strings.Join(accepted.Tags, ","), "review,accepted"; got != want {
		t.Fatalf("accepted tags = %q, want %q", got, want)
	}
	wantNotes := "It never ends.\n\n- Severity: blocking\n- Item: Reliable session recovery (item-1)\n- Round: 1, head head-1\n- Accepted: read it, it can ship"
	if accepted.Notes != wantNotes {
		t.Fatalf("accepted notes = %q, want %q", accepted.Notes, wantNotes)
	}
	if _, ok := byTitle["log the retry"]; !ok {
		t.Fatal("the accepted should-fix finding was not filed")
	}
}

func TestBacklogReviewsObserveTwiceFilesNothing(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	env.item(item)

	env.follow.Observe(item)
	before := filedEntries(t, env)
	env.follow.Observe(item)
	after := filedEntries(t, env)

	if len(before) != 1 || len(after) != 1 || after[0].ID != before[0].ID {
		t.Fatalf("a second pass filed again: before %+v after %+v", before, after)
	}
}

func TestBacklogReviewsLeavesAFindingTheStudioAdded(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(
		ReviewFinding{Severity: "nit", Title: "name it plainly"},
		ReviewFinding{Severity: "nit", Title: "tidy the note"},
	)
	env.item(item)
	// The checks tab's "Add to backlog": the person's entry, linked to the first finding.
	_, err := env.store.Create(BacklogEntryCreate{
		RequestID: "studio-1", ProjectRoot: backlogTestRoot, Title: "name it plainly",
		Links: []BacklogLink{{Kind: backlogLinkFinding, Ref: "item-1/1/0", Title: "name it plainly"}, {Kind: backlogLinkItem, Ref: "item-1"}},
	}, backlogTestPerson)
	if err != nil {
		t.Fatal(err)
	}

	env.follow.Observe(item)

	entries := filedEntries(t, env)
	if len(entries) != 2 || entries[1].Title != "tidy the note" || entries[1].Source.Kind != backlogSourceFactory {
		t.Fatalf("entries = %+v, want the person's and one filed for the second nit", entries)
	}
}

func TestBacklogReviewsFilesAReReportOnce(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "Tidy the comment"})
	item.Rounds = append(item.Rounds, FactoryRound{Number: 2, HeadSHA: "head-2", Review: &FactoryReport{
		Outcome: "needs_input",
		Findings: []ReviewFinding{
			{Severity: "nit", Title: "tidy the comment  "},
			{Severity: "nit", Title: "name it plainly"},
		},
	}})
	env.item(item)

	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 2 || got[0] != "Tidy the comment" || got[1] != "name it plainly" {
		t.Fatalf("titles = %v, want the re-report filed once", got)
	}
}

func TestBacklogReviewsSkipsATitleAnEntryFromTheItemCarries(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	// A restack carried the review onto round 2 and the item no longer holds
	// round 1; the entry round 1's pass filed still names the item.
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	item.Rounds[0].Number = 2
	env.item(item)
	_, err := env.store.Create(BacklogEntryCreate{
		RequestID: "review-finding:item-1:1:0", ProjectRoot: backlogTestRoot, Title: "name it plainly",
		Links: []BacklogLink{{Kind: backlogLinkFinding, Ref: "item-1/1/0"}},
	}, BacklogSource{Kind: backlogSourceFactory})
	if err != nil {
		t.Fatal(err)
	}

	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 1 {
		t.Fatalf("titles = %v, want the carried review's nit filed once", got)
	}
}

func TestBacklogReviewsSkipsANamelessFinding(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "  "}, ReviewFinding{Severity: "nit", Title: "name it plainly"})
	env.item(item)

	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 1 || got[0] != "name it plainly" {
		t.Fatalf("titles = %v, want only the named nit", got)
	}
}

func TestBacklogReviewsReconcileFilesUnobservedItems(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	env.item(reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"}))

	if err := env.follow.Reconcile(); err != nil {
		t.Fatalf("reconcile: %v", err)
	}

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 1 || got[0] != "name it plainly" {
		t.Fatalf("titles = %v, want the start-up pass to file the nit", got)
	}
}

func TestBacklogReviewsFailsWhenTheStoreIsClosed(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	env.item(item)
	if err := env.store.Close(); err != nil {
		t.Fatal(err)
	}

	err := env.follow.fileReviews(item)

	if !errors.Is(err, ErrFactoryUnavailable) {
		t.Fatalf("fileReviews on a closed store = %v, want ErrFactoryUnavailable", err)
	}
}

func TestBacklogReviewsKeepsADeletedEntryDeleted(t *testing.T) {
	env := newBacklogReconcileEnv(t)
	item := reviewedItem(ReviewFinding{Severity: "nit", Title: "name it plainly"})
	env.item(item)
	env.follow.Observe(item)
	entries := filedEntries(t, env)
	if len(entries) != 1 {
		t.Fatalf("filed %d entries, want one", len(entries))
	}
	if _, err := env.store.Delete(entries[0].ID, "delete-1", entries[0].Version); err != nil {
		t.Fatal(err)
	}

	env.follow.Observe(item)

	if got := backlogTestTitles(t, env.store, backlogTestRoot); len(got) != 0 {
		t.Fatalf("titles = %v, want the deleted entry to stay deleted", got)
	}
}
```

5. `gofmt -w web/bridge/backlog_reviews.go web/bridge/backlog_reviews_test.go`
   (the const block above is aligned by hand; gofmt settles it).
6. Create `docs/factory-backlog/design.md` with the content of the spec this
   run was seeded with, the one `spec.md` under `docs/marshal-factory/<this
   item's id>/`, so the design is committed with the code it describes.

**Verify**:

```bash
go test ./web/bridge/ -run 'TestBacklogReviews'
go vet ./web/bridge/
```

All eleven tests pass. The existing reconciler tests still pass:
`go test ./web/bridge/ -run 'TestBacklog'`.

Commit (with `docs/factory-backlog/design.md`):
`factory-backlog-reviews: task 2 — file review findings from the backlog reconciler`

## Task 3: The MCP list tool says what a review filed

**Goal**: an agent reading `tools/list` learns that entries filed from a
review carry the `review` tag, a `finding` link and source kind `factory`.

**Files**: `web/bridge/mcp_factory_tools.go`, `web/bridge/mcp_backlog_tools_test.go`.

**Steps**:

1. In `web/bridge/mcp_factory_tools.go`, the `factoryToolBacklogList`
   definition (the `"name": factoryToolBacklogList` entry of the tool
   definitions), replace the description:

```go
			"description": "List one project's backlog entries in rank order: work that is not a plan yet. Requires the backlog capability.",
```

with:

```go
			"description": "List one project's backlog entries in rank order: work that is not a plan yet. Entries the bridge filed from a review — the nits it did not repair and the findings a person accepted — carry the review tag, a finding link and source kind factory. Requires the backlog capability.",
```

2. In `web/bridge/mcp_backlog_tools_test.go`, add `"strings"` to the import
   block (it has `bytes`, `encoding/json`, `net/http`, `testing`) and append:

```go
func TestMCPBacklogListDescribesReviewEntries(t *testing.T) {
	f := newMCPFactoryToolFixture(t, backlogGrant())

	out := callMCPRaw(t, f.srv, f.token, `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`)
	if out.Error != nil {
		t.Fatalf("tools/list: %s", out.Error.Message)
	}
	raw, err := json.Marshal(out.Result)
	if err != nil {
		t.Fatal(err)
	}
	var listed struct {
		Tools []struct {
			Name        string `json:"name"`
			Description string `json:"description"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		t.Fatal(err)
	}
	for _, tool := range listed.Tools {
		if tool.Name != factoryToolBacklogList {
			continue
		}
		for _, want := range []string{"review", "finding", "factory"} {
			if !strings.Contains(tool.Description, want) {
				t.Fatalf("%s description %q does not say %q", tool.Name, tool.Description, want)
			}
		}
		return
	}
	t.Fatalf("tools/list is missing %s", factoryToolBacklogList)
}
```

**Verify**:

```bash
go test ./web/bridge/ -run 'TestMCPBacklog'
```

Passes, including the existing `TestMCPBacklogNeedsItsCapability`.

Commit: `factory-backlog-reviews: task 3 — describe review-filed entries in the backlog list tool`

## Task 4: The Studio names a review as the source and opens the item

**Goal**: the Backlog tab says "From a review" for an entry the bridge filed,
its sheet offers "Open the item" for an entry linked to one, and the fixture
shows such an entry.

**Files**: `app/lib/src/ui/project/backlog_tab.dart`,
`app/test/support/screens.dart`, `app/test/ui/project/backlog_tab_test.dart`.

**Steps**:

1. In `backlog_tab.dart`, `sourceWords` (and its doc comment). Replace:

```dart
  /// Who asked for an entry, in the design's words (§8): the person, or the
  /// client by its id.
  static String sourceWords(String kind, String? clientID) {
    if (kind != 'client') return 'Added by you';
```

with:

```dart
  /// Who asked for an entry, in the design's words (§8): the person, the
  /// client by its id, or the bridge for one it filed from a review.
  static String sourceWords(String kind, String? clientID) {
    if (kind == 'factory') return 'From a review';
    if (kind != 'client') return 'Added by you';
```

2. `_EntrySheet` gains the callback. Replace:

```dart
  const _EntrySheet({
    required this.model,
    required this.entryID,
    this.now,
    this.onOpenDraft,
  });

  final BacklogModel model;
  final String entryID;
  final DateTime? now;

  /// Opens the working draft a start created, as the composer's Drafts menu
  /// does.
  final void Function(DraftVersion draft)? onOpenDraft;
```

with:

```dart
  const _EntrySheet({
    required this.model,
    required this.entryID,
    this.now,
    this.onOpenDraft,
    this.onOpenItem,
  });

  final BacklogModel model;
  final String entryID;
  final DateTime? now;

  /// Opens the working draft a start created, as the composer's Drafts menu
  /// does.
  final void Function(DraftVersion draft)? onOpenDraft;

  /// Opens the work item an entry's item link names, when the tab can.
  final void Function(String itemID)? onOpenItem;
```

3. `_open` passes it. Replace:

```dart
        now: widget.now,
        onOpenDraft: widget.onOpenDraft,
      ),
```

with:

```dart
        now: widget.now,
        onOpenDraft: widget.onOpenDraft,
        onOpenItem: widget.onOpenItem,
      ),
```

4. In `_EntrySheetState.build`, find the item link beside the other locals.
   Replace:

```dart
    final links = entry.links;
    final open = entry.state == 'open';
```

with:

```dart
    final links = entry.links;
    String? itemRef;
    for (final link in links ?? const []) {
      if (link.kind == 'item') itemRef = link.ref;
    }
    final open = entry.state == 'open';
```

5. In the same `build`, the action row (the `Wrap` whose first child is
   `if (open) Btn('Start it', …)`) offers the item first. Replace:

```dart
          children: [
            if (open)
              Btn(
                'Start it',
```

with:

```dart
          children: [
            if (itemRef != null && widget.onOpenItem != null)
              Btn(
                'Open the item',
                onTap: () => widget.onOpenItem!(itemRef!),
              ),
            if (open)
              Btn(
                'Start it',
```

6. In `app/test/support/screens.dart`, the backlog fixture gains an entry the
   bridge filed. Replace:

```dart
/// The bridge's answer for the fixture's backlog, as JSON: two entries the
/// person and a client added, one started and one finished.
const _backlogEntries =
```

with:

```dart
/// The bridge's answer for the fixture's backlog, as JSON: two entries the
/// person and a client added, one started, one finished, and one the bridge
/// filed from a review finding.
const _backlogEntries =
```

and replace the fixture's last entry and closing:

```dart
    '{"id":"entry-4","projectRoot":"/home/u/alpha","title":"Ship the intake",'
    '"rank":"a3","state":"done","source":{"kind":"person"},"version":3,'
    '"createdAt":"2026-11-14T04:00:00Z","updatedAt":"2026-11-16T04:00:00Z"}'
    ']}';
```

with:

```dart
    '{"id":"entry-4","projectRoot":"/home/u/alpha","title":"Ship the intake",'
    '"rank":"a3","state":"done","source":{"kind":"person"},"version":3,'
    '"createdAt":"2026-11-14T04:00:00Z","updatedAt":"2026-11-16T04:00:00Z"},'
    '{"id":"entry-5","projectRoot":"/home/u/alpha","title":"Name it plainly",'
    '"notes":"call it done\\n\\n- Where: internal/x.go:42\\n- Severity: nit\\n'
    '- Item: Draft the intake (item-1)\\n- Round: 1, head head-1",'
    '"tags":["review","nit"],"rank":"a4","state":"open",'
    '"links":[{"kind":"finding","ref":"item-1/1/0","title":"Name it plainly"},'
    '{"kind":"item","ref":"item-1","title":"Draft the intake"}],'
    '"source":{"kind":"factory"},"version":1,'
    '"createdAt":"2026-11-16T06:00:00Z","updatedAt":"2026-11-16T06:00:00Z"}'
    ']}';
```

7. In `app/test/ui/project/backlog_tab_test.dart`, the `entry` helper takes
   links. Replace:

```dart
  Map<String, Object?>? source,
  Map<String, Object?>? started,
}) => {
```

with:

```dart
  Map<String, Object?>? source,
  Map<String, Object?>? started,
  List<Map<String, Object?>>? links,
}) => {
```

and replace:

```dart
  'started': ?started,
```

with:

```dart
  'started': ?started,
  'links': ?links,
```

8. In the same file, `_pump` takes the callback. Replace:

```dart
Future<void> _pump(
  WidgetTester tester,
  BacklogModel model, {
  void Function(DraftVersion draft)? onOpenDraft,
}) async {
  await pumpKit(
    tester,
    BacklogTab(backlog: model, now: _now, onOpenDraft: onOpenDraft),
```

with:

```dart
Future<void> _pump(
  WidgetTester tester,
  BacklogModel model, {
  void Function(DraftVersion draft)? onOpenDraft,
  void Function(String itemID)? onOpenItem,
}) async {
  await pumpKit(
    tester,
    BacklogTab(
      backlog: model,
      now: _now,
      onOpenDraft: onOpenDraft,
      onOpenItem: onOpenItem,
    ),
```

9. Insert before the closing brace of `main` (the file's last line):

```dart
  test('a review is named as the source', () {
    expect(BacklogTab.sourceWords('factory', null), 'From a review');
  });

  testWidgets('an entry from a review can open its item', (tester) async {
    final bridge = _Backlog(
      entries: [
        entry(
          id: 'entry-1',
          title: 'Name it plainly',
          tags: ['review', 'nit'],
          source: {'kind': 'factory'},
          links: [
            {'kind': 'finding', 'ref': 'item-1/1/0', 'title': 'Name it plainly'},
            {'kind': 'item', 'ref': 'item-1', 'title': 'Draft the intake'},
          ],
        ),
      ],
    );
    final model = _model(bridge);
    addTearDown(model.dispose);
    final opened = <String>[];

    await _pump(tester, model, onOpenItem: opened.add);
    await tester.tap(find.text('Name it plainly'));
    await tester.pumpAndSettle();

    expect(find.text('Backlog entry'), findsOneWidget);
    // The row's description and the sheet's heading both carry the source words.
    expect(find.textContaining('From a review'), findsWidgets);
    await tester.tap(find.text('Open the item'));
    await tester.pump();

    expect(opened, ['item-1']);
  });
```

**Verify**:

```bash
cd app && flutter test test/ui/project/backlog_tab_test.dart test/states_test.dart test/tooltips_test.dart test/design_rules_test.dart test/overflow_test.dart
```

All pass: the two new tests, and the fixture's new entry renders in every
state of `project · backlog` without an overflow or a design-rule finding.

Commit: `factory-backlog-reviews: task 4 — name a review as an entry's source and offer its item`

## Task 5: The queue specification describes the automatic filing

**Goal**: the queue spec and design name the `factory` source and the
automatic filing beside the manual action, and the plan joins the tree.

**Files**: `docs/studio-fleet-factory/factory-queue-spec.md`,
`docs/studio-fleet-factory/factory-queue-design.md`,
`docs/factory-backlog/plans/2026-12-13-factory-backlog-reviews-plan.md` (created
from this run's seeded plan).

**Steps**:

1. In `factory-queue-spec.md` §6.1, replace:

```markdown
- The source is the person or an MCP client by its id.
```

with:

```markdown
- The source is the person, an MCP client by its id, or the bridge (`factory`)
  for an entry it filed from a review (§6.4).
```

2. In the same file's §6.4, replace:

```markdown
The item page offers "Add to backlog" on a review finding. It creates an entry
whose title is the finding's title, whose notes are its body and path, and
which links the finding and its item.
```

with:

```markdown
The item page offers "Add to backlog" on a review finding. It creates an entry
whose title is the finding's title, whose notes are its body and path, and
which links the finding and its item.

The bridge also files what it will not act on, without being asked: every nit
a recorded review carries, and every blocking or should-fix finding a person
accepted at readiness. The backlog reconciler files them after each item
change and once at start-up, one entry per finding, tagged `review` and `nit`
or `accepted`, linked to the finding and its item, with the bridge as the
source. A finding already linked by an entry, or whose title one filed from
the same item carries, is not filed again, and nothing is retracted when a
later repair fixes it. `docs/factory-backlog/design.md` holds the design.
```

3. In `factory-queue-design.md`, decision 5, replace:

```markdown
   creating a draft that names it. A reviewer's `nit` or `should-fix` finding can
   be sent to the backlog from the item page in one action.
```

with:

```markdown
   creating a draft that names it. A reviewer's `nit` or `should-fix` finding can
   be sent to the backlog from the item page in one action, and the bridge files
   the nits and the findings a person accepted itself
   (`docs/factory-backlog/design.md`).
```

4. Create `docs/factory-backlog/plans/2026-12-13-factory-backlog-reviews-plan.md`
   with the content of the plan this run was seeded with, the `plan.md` beside
   that `spec.md`, so the plan is committed with the docs it amends.

**Verify**:

```bash
grep -n 'factory' docs/studio-fleet-factory/factory-queue-spec.md
grep -n 'factory-backlog/design.md' docs/studio-fleet-factory/factory-queue-design.md
go test ./web/bridge/...
```

The first grep finds the §6.1 and §6.4 lines; the second finds decision 5; the
suite still passes.

Commit (with the plan file):
`factory-backlog-reviews: task 5 — describe the automatic filing in the queue specification`

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/bridge/...
go test ./web/bridge/...
go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
cd app && flutter test
```

`gofmt -l` prints nothing; every test passes; the Dart contract is current.

## Integration notes

- The filing runs on the controller's goroutines through
  `Fleet.observeFactoryItem` → `backlogReconciler.Observe`, which the fleet
  guards with `followBacklog() != nil`; a bridge whose backlog store has not
  opened yet files nothing until `backlogSetup` runs `Reconcile`, which covers
  every item.
- A bridge that already ran the factory before this change files the nits and
  accepted findings of its existing items on its first start-up pass.
- An MCP client needs the `backlog` capability on its grant for the project to
  list, add or update entries; the Studio's access editor writes it.
