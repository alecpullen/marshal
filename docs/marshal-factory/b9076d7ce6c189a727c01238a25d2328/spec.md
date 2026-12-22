# Factory steady checks: an unchanged item is not rewritten, and a not-alongside wait says so

## Problem

Seen on `12ec9535` on 2026-12-22, between 06:31Z and 07:16Z.

1. **Every pass rewrote the item although nothing had changed.** Its 13 checks were
   finished, yet its version went from 135 to 138 in 76 seconds. A diff of two reads
   shows only the order of `rounds[0].ci.checks` and observation times.
   `githubForge.ObserveFactoryCI` (`web/bridge/forge_github_factory.go`) collects runs
   and statuses in Go maps and appends them in map order, which is random.
   `factoryCISameInSubstance` (`web/bridge/factory_lanes.go`) compares the lists in
   order, so each read looks new. The Gitea forge sorts its contexts already.

   In the hour after journal patches landed, 162 of 361 patch records carried checks,
   103 of them for this item. The bytes are small now. The moving version is not: a
   person's command carries the version they read, so it can be refused as stale while
   nothing changed.

2. **The wait was misnamed.** The item was held by a not-alongside edge, and its status
   said `waitingOn: "need"`. It has no needs. The queue knows the difference
   (`not_alongside`, with the ids), but the status folds both into `need`
   (`web/bridge/factory_queue_context.go`).

## Design

- **D1.** The GitHub forge returns checks in a fixed order: by kind, then name, then app
  id. Both forges give the same list for the same facts.
- **D2.** `factoryCISameInSubstance` ignores order, so a list journalled before D1
  causes no write either.
- **D3.** An item status waiting on a not-alongside partner says `not_alongside`. It names
  the partners in a new optional field, `waitingItems`. `need` waits fill the same field.
- **D4.** The Studio says "Waiting for <title> to finish" for it, with a link.

## Non-goals

Changing when a not-alongside edge blocks, or how often checks are read.

## Acceptance

- Two reads of the same finished checks, in any order, write nothing.
- A changed conclusion, a new check and a removed check each still write.
- An item held only by a not-alongside edge reports `not_alongside` and its partner.
