# Factory backlog from reviews — design

## Context

The factory records every review finding on the item it reviewed. A `nit`
never starts a repair (queue design C1); a should-fix finding in code the repair
did not touch is capped to a nit that keeps the severity the reviewer stated
(decision C2); and a person who accepts a round at readiness accepts its
blocking and should-fix findings knowingly (decision C4). Today those findings
stay on the item's rounds and, for nits, in the PR body's notes. When the item
merges they are effectively lost: nothing files them where a person will meet
them again.

The project backlog (queue specification §6) is that place. It already has a
journal per project (`web/bridge/backlog_store.go`), a reconciler that runs
after every item change and once over every item at start-up
(`web/bridge/backlog_reconcile.go`), a `finding` link kind whose reference
names the item, the round and the index, the Studio's Backlog tab with Start,
Drop and reopen, and the `factory_backlog_list`, `factory_backlog_add` and
`factory_backlog_update` MCP tools under the `backlog` capability. The Studio's
checks tab can already send one finding to the backlog by hand (§6.4). What is
missing is the producer: the bridge itself filing what it decided not to act
on.

This design adds that producer. A person meets the entries in the Backlog tab
and decides on them as on any entry; an agent pointed at the backlog over MCP
reads them, edits, drops or reopens them, and starts one with
`factory_create_draft`.

Two decisions were taken with the person this design is for: the artefacts are
nits and accepted findings, and not the findings of abandoned items; and the
filing lives in the backlog reconciler, not in the factory controller.

## Design

### 1. Where the filing lives

The backlog reconciler gains a filing pass, `fileReviews(item)`. It runs as
its own step in `Observe`, beside adoption and following, each step logged
independently, and in `Reconcile`'s loop over every item, so whatever happened
while no bridge was running is filed at start-up. The factory controller, its
journal and its effects are not changed.

### 2. What is filed

For each round of the item that carries a review (`FactoryRound.Review`), every
finding whose severity is `nit`. This includes a should-fix the factory capped:
the recorded review holds the capped severity and `ReportedSeverity`.

For each round that carries an acceptance (`FactoryRound.Acceptance`), every
finding of its copy whose severity is not `nit`: the blocking and uncapped
should-fix findings the person accepted. The nits in that copy were filed when
the review was recorded and are not filed again.

Nothing else is filed: not a review's blocking and should-fix findings, which a
repair answers, and not the findings of an item a person stopped or discarded.
That exclusion is `backlogReviewFiles`: an item whose state is `stopping`,
`stopped` or `discarded` files nothing, and neither does one parked on an
unanswered `exhausted` decision — "exhausted on a blocker" is that decision
kind, not a state. `stopping` is named because a stop is two-phase: the action
sets it and clears the decision, and only the next advance settles the item to
`stopped` (or to `closed`), so filing in that window would leave the stopped
item's findings in the backlog for good, entries being unretractable. An item
that settles to `closed` files at that update whether its pull request merged
or was closed unmerged — such an item's findings are otherwise lost with it;
and a parked item files as soon as a person answers its decision, with a retry
that continues it or with an acceptance, which files the findings it accepted.

### 3. The entry

- **Title**: the finding's title, trimmed and cut to 200 runes. A finding with
  no title is not filed.
- **Notes**, markdown, built only from the finding and the item so the same
  finding always yields the same bytes: the finding's body; then, after a blank
  line, the lines below that apply, each as a markdown bullet (`- `) in this
  order:
  - `Where: <path>` or `Where: <path>:<line>`, omitted when the path is empty;
  - `Severity: <severity>`, followed by ` (reported as <reportedSeverity>)`
    only when `ReportedSeverity` is set;
  - `Item: <item title> (<itemId>)`;
  - `Round: <n>, head <headSHA>`;
  - `Accepted: <reason>`, on an accepted finding only, omitted when the person
    gave no reason.

  When the body is empty the notes are the lines alone. The result is cut to
  64 KiB in bytes on a rune boundary.
- **Tags**: `review`, and `nit` or `accepted`.
- **Links**: a `finding` link with reference `<itemId>/<round>/<index>` — the
  format the Studio's manual action writes (`BacklogModel._findingRef`) —
  titled with the finding's title; and an `item` link with reference
  `<itemId>`, titled with the item's title.
- **Source**: `{kind: factory}`.
- **Project**: the item's `ProjectRoot`. **Position**: the bottom of the rank
  order, in the order the rounds and their findings are read.

### 4. Idempotency and deduplication

The request ID is `review-finding:<itemId>:<round>:<index>` or
`review-accepted:<itemId>:<round>:<index>`. `BacklogStore.Create` answers a
request ID whose digest matches with the entry it first answered, so a repeated
pass, a replayed journal or a restarted bridge files nothing twice, and an
entry the person deleted is not filed again.

Before filing, the pass lists the project's entries once and collects the
references of their `finding` links. A finding whose reference is already there
— the Studio's "Add to backlog" wrote it, or an earlier pass did — is not filed.
The Studio's fallback reference for a finding whose round it could not read,
`<itemId>/<index>`, is recognised too, by the title rule below rather than by
its exact reference: the Studio titles that entry with the finding's own title,
and the title rule treats every reference starting with `<itemId>/` as one of
the item's, so that finding is not filed again either.

A finding whose title, trimmed and case-folded, equals the title of a finding
already filed from the same item is not filed again. "Already filed" means a
finding an earlier round of the item (`Number` lower) would file — a nit in its
review, or a non-nit finding in its acceptance — or an entry in the project's
list whose `finding` link reference starts with `<itemId>/`, whichever rounds
the item still carries, so a review a restack carried onto a new round does not
file its nits a second time. This is the factory's own rule for a re-reported
finding (`factoryEarlierReportsTitle`), so a nit re-reported across repair
rounds yields one entry.

Entries are never retracted automatically. A nit a later repair fixes
incidentally stays until a person drops it: a later review's silence is not
proof of a fix.

### 4a. Not filing what a note already says

A review nit that says what an open review note already says about the same
file is not filed again, and neither is one that matches a note dropped with a
reason starting "Not worth doing". The comparison is `backlogSameNote`
(`web/bridge/backlog_notes.go`): the same path, and titles that share at least
60% of their words, with titles of fewer than three words needing to be equal.
Only nits are held back; a should-fix, deferred or accepted finding is always
filed, and what one filing pass files counts for the rest of that pass. This
amends §4's deduplication rule; see the review-note spec (B1 to B5).

### 5. Failures

A closed or unavailable store, or a rank with no room below, fails the pass;
`Observe` logs it and the next item change retries. A finding the store refuses
is skipped with a warning and the others are filed. A request ID whose recorded
digest differs — a client pre-empted it with other content — fails that one
finding's filing and is logged; the client can add entries anyway, so nothing
is lost but the nit.

### 6. Contract

`BacklogSource.Kind` gains `factory` beside `person` and `client`, and
`backlogCheckSource` accepts it with no client id. No field is added, so the
journal schema and the contract's tag test are unchanged; the Dart module is
regenerated by the dartgen test.

### 7. Studio

- `BacklogTab.sourceWords` renders `factory` as "From a review".
- The entry sheet shows links as pills titled with each link's title, so the two
  links read as the finding's title and the item's title. When the entry carries
  an `item` link and the tab can open items, the sheet's action row offers
  "Open the item" (the kit's `Btn`), which calls the tab's existing `onOpenItem`
  with the link's reference. A pill is not made tappable: the design system
  reserves a `Pill` for a fact or a setting, never an action that leaves the
  screen (`docs/studio-flutter/design-system.md` §5).
- The checks tab's "Add to backlog" stays: it is how a person files a finding
  the automatic path does not file.
- `app/test/support/screens.dart` gains a backlog fixture whose entries include
  one filed from a review.

### 8. MCP

No new tool. `factory_backlog_list`'s description says that entries the bridge
filed from a review — nits it did not repair and findings a person accepted —
carry the `review` tag, a `finding` link and source kind `factory`. Its result
already carries each entry's source, links, tags and notes.
`factory_backlog_update` drops, reopens, edits and moves an entry;
`factory_create_draft` with `backlogEntryId` starts one. All stay under the
`backlog` capability, served at `/mcp` and through `marshal mcp`.

### 9. Documentation

`docs/studio-fleet-factory/factory-queue-spec.md` §6.1 names `factory` as a
source kind and §6.4 describes the automatic filing beside the manual action;
`factory-queue-design.md`'s decision 5 says the bridge files nits and accepted
findings itself. Both are amended with the work.

## Verification

Go, in `web/bridge`:

- one entry per nit of a review, with the exact title, notes, tags, links and
  source;
- a capped should-fix is filed as a nit whose notes name the reported
  severity;
- a review's blocking and should-fix findings file nothing;
- an acceptance files its non-nit findings and does not re-file its nits;
- a second `Observe` of the same item files nothing;
- a finding the Studio already added is not filed again;
- a same-title re-report in a later round is filed once;
- a nameless finding is skipped;
- `Reconcile` files the findings of an item no observer saw;
- a closed store fails the pass without panicking;
- a `factory` source round-trips through the journal;
- `tools/list` carries the new description.

Dart, in `app`: `sourceWords('factory', null)` is "From a review"; the "Open
the item" button opens the item; the fixture renders in every required state;
`contract.g.dart` is current.

Commands: `go test ./web/bridge/...`, `go vet ./...`, `cd app && flutter test`.

## Decisions and trade-offs

1. **The reconciler files, not the controller.** The controller is
   event-sourced, and a backlog store may open after it has started; a hook
   there would guard on that and still need a repair pass for a crash between
   its journal append and the backlog write. The reconciler already runs after
   every item change and over every item at start-up, so the filing is replay
   safe by construction and the controller's hot path is untouched. The cost is
   that an entry lands one observer call after the review is recorded.
2. **A `factory` source kind, not `person`.** A person or an agent listing the
   backlog can tell what was asked for from what a review left behind. The cost
   is one value in the contract and one label in the Studio.
3. **Deduplication by link reference and by folded title.** The reference
   recognises a finding the Studio filed by hand; the folded title recognises a
   re-report across rounds. Both are checked without reading review history at
   list time.
4. **Request-ID replay over a "filed" marker on the item.** A marker would be a
   journal field on the item and a contract change; the store's own replay gives
   the same guarantee, and keeps a deleted entry deleted.
5. **Entries are never retracted automatically.** Detecting a fix from a later
   review is unreliable, and a person's Drop is one click.

## Assumptions

These were chosen without the person's input:

- filing is automatic, with no per-project toggle;
- a new entry goes to the bottom of the rank order;
- the checks tab's manual action stays;
- the sheet offers "Open the item" as a button, not as a tappable pill;
- the Studio gains no filter by tag or source.

## Non-goals

- The findings of stopped, exhausted or discarded items.
- Postmortem observations.
- Retracting an entry when a later repair fixes its finding.
- A Studio filter by tag or source, or bulk actions on entries.
- A new MCP tool, or a TUI surface for the backlog.

## Open questions

None.
