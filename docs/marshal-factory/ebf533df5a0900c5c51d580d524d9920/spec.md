# Factory describe diff: a branch that merged main can still be described

## Problem

`76afcae5` (PR #698) passed review with no findings, then failed its describe step twice, at
10:18:05Z and 10:50:37Z on 2026-12-22, with "write unix …: write: broken pipe". The outcome read
as uncertain, so the item stopped for a person, and a retry failed in the same way.

Two things combine:

1. `factoryWorkers.factoryDescribeDiff` (`web/bridge/factory_workers.go`) diffs the round's base
   against the head. The implementer had merged `main` inside its round, so the round's base was
   behind the merge. The diff held all of `main`'s new work: 1,212,245 bytes. The item's own change
   was 31,503.
2. The agent's control connection reads at most 1 MiB per line (`scanLines`,
   `internal/acp/server.go`). A longer frame ends the scanner, and the agent hangs up. The bridge's
   own limit for frames from the agent is 64 MiB (`maxFrameBytes`, `web/bridge/child.go`).

At the time, `72d64be1` was heading for the same failure with a 2,977,578-byte diff.

## Design

- **D1. Describe the item's own change.** When the branch has since merged its target, the diff
  starts at the merge base of the head and the pull request's base, not at the round's older base.
  When the round's base is the newer of the two, it stays.
- **D2. Bound the text.** The prompt always carries the full `--stat`. It carries at most 200 KiB of
  diff, cut at a file boundary, and names the files left out. The worker has the checkout and can
  read them.
- **D3. One frame limit.** The agent's default line limit becomes 64 MiB, the same as the bridge's.
  The buffer grows only when a line needs it.
- **D4. Too large is a refusal, not a mystery.** The bridge refuses to send a frame over the limit,
  before writing any of it. The step then fails as "not sent", which can be retried, and never as
  uncertain.

## Non-goals

Changing what a description says, the review's diff range, or how a branch is brought up to date.

## Acceptance

- An item that merged its target mid-round is described from its own change.
- A 5 MiB change is described without a frame over 1 MiB being sent for it.
- A 5 MiB prompt reaches the agent whole.
- An over-limit frame leaves the agent running and the effect refused, not uncertain.
