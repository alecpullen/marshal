# Factory CI log blobs — spec

## Context

Each failed CI check's log tail, up to `checkLogLimit` (256 KB, `forge.go`), is
stored inside the item in `Rounds[n].CI.Checks[k].LogTail`. On 2026-12-21:
- CI data was 32 MB of the 89 MB of serialized items;
- one item ("Unified usage tracking") carried 708 KB of it across 7 rounds.

The whole item is copied on every read (`factoryCopy`) and written in full to
every journal record. So every event on such an item writes its CI logs again:
about 200 KB per record on average, and a 527 MB journal after 9 hours.

The log is read in three places:
- the round-causes section of a worker prompt (`factoryRoundCausesSection`,
  reached from `buildFactoryPrompt`);
- the CI-repair Go test parser (`factoryDirectCIFailures`), which reads the
  fresh observation, not the stored round;
- the PR body (`factory_prbody.go`), which pastes the log into the description.

## Design

- **D1 — logs are blobs.** The store writes each log tail longer than
  `factoryLogExcerpt` (4 KB) once, to
  `<factory state>/blobs/<sha256>.log` (mode 0600, written to a temp file then
  renamed, skipped when the file already exists).
  - In the item, `LogTail` becomes the last 4 KB of the log, and the new
    `LogRef` is `sha256:<hex>`.
  - A log of 4 KB or less stays inline, with no ref.
- **D2 — one place does it.** `FactoryStore.append` externalizes before the
  record is serialized, after `factoryBoundCheckLogs`. Replay externalizes
  items loaded from older records, so memory shrinks straight away, and the
  next compaction writes the small items. The journal format doesn't change:
  `LogRef` is an additive field.
- **D3 — readers that need the full log hydrate.**
  `FactoryStore.CheckLog(c FactoryCheck) string` returns the blob's text when
  `LogRef` is set and the blob exists, and otherwise `LogTail`.
  - Before a worker prompt is built, the dispatch path hydrates the item's
    newest round's checks, a one-item copy. So the round-causes section gets
    the full log, as today.
  - The PR body keeps using `LogTail`, which is now the 4 KB excerpt. GitHub
    caps PR descriptions at 65,536 characters, so the full log never fit
    anyway.
  - CI repair reads the fresh observation, so nothing changes there.
- **D4 — garbage collection.** After each compaction, blobs no item
  references are deleted, as long as they are older than one hour, so a blob
  written for an append in flight is never removed.

## Decisions and trade-offs

- Lowering the limit to 32 KB was rejected: the repair prompt would see 8×
  less log.
- Blobs are content-addressed, so a re-run with an identical log costs nothing
  extra.
- A missing blob degrades to the excerpt; it is never an error. A worker gets
  less context, and the factory keeps working.

## Assumptions

- A 4 KB excerpt is enough for a person reading the Studio, or the PR, to see
  the failure. The full log stays in the blob, and at the check's URL.

## Non-goals

- Other large fields (narration, plan, spec). Measured, they are small next to
  CI: rounds' narration is 42 KB on the largest item, against 708 KB of CI.
- Serving blobs over HTTP. The Studio's pull detail fetches logs from the
  forge itself (`pulls_http.go`).

## Acceptance

- After replaying the 2026-12-21 journal fixture shape, no stored check holds a
  `LogTail` longer than 4 KB. A check whose log was longer has a `LogRef`, and
  `CheckLog` returns the original text.
- A worker prompt built for a round after a CI failure contains the same log
  text as before the change.
- GC removes an unreferenced blob older than an hour, and keeps a referenced
  one.
