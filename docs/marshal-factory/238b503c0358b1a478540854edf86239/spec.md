# A repair is shown the failure, not the end of the log

## Why

When a check fails, the implementer's next round is given that check's log. It should name what failed. Often it does not.

- A stored check keeps the last 4 KB of its log, and the whole log is kept in a blob (`docs/factory-ci-log-blobs`). The prompt is
  meant to read the blob. `HydrateCheckLogs` reads it for the newest round only. A repair opens a new round before its prompt is
  written, so the newest round has no checks, and the failed check, one round earlier, keeps its 4 KB.
- The last 4 KB is mostly the runner cleaning up. `go test` prints the packages that passed after the one that failed, too.

On 2026-12-25 the store held 147 logs that name a failing Go test. In 94 of them the last 4 KB does not contain the first
failure. One item was sent back twice for the same failing test, and neither prompt named it.

## Decisions

- **L1. An excerpt is chosen by what failed.** It holds the lines that report a failure, each with a few lines around it, and then
  the lines that lead up to the step's exit. Lines left out are marked. A log that fits is given whole.
- **L2. A log with no failure line** gives the lines that lead up to the step's exit, or the end of the log when the runner printed
  no exit line.
- **L3. A prompt gets 24 KB per failed check**, cut from the whole log. All 147 logs keep every failure at that size. The whole log,
  up to 256 KB, is not sent: most of it is passing packages.
- **L4. The 4 KB kept on the item is chosen the same way.** The pull request's description shows it, so a person sees the failure.
- **L5. The whole log is read for the round that has the checks**, not only for the newest round, and after the item is read for
  the last time before the prompt.
- **L6. The CI fixer's 32 KB** is chosen the same way.

## Not included

- Items already stored keep the excerpt they have. Their prompts improve, because those read the blob.
- The log a person opens on a pull request in the Studio. It stays the end of the log.
- The direct repair, which reads the fresh log and is not affected.
