# Live updates on the Factory floor

## User outcome

When an implementer hands off to a reviewer, the operator should see the item move without reloading, losing their selection or waiting for a background Git check. Another browser should see the same change. A dropped connection should cost freshness, never correctness.

In a Chromium release session with a real local bridge and an intercepted item list, one synthetic item appeared as Implementing. Its response data changed to Reviewing at 5.83 s. The next list request started at 63.31 s and the accessible card showed Reviewing at 63.81 s. That single observation isolates a client scheduling bug. It does not measure controller execution or network latency.

## Submission order

- [studio-live-1 · Restore active polling after host discovery](plans/2026-12-13-studio-live-1-polling-plan.md) — independent
- [studio-live-2 · Bound the queue refresh delay](plans/2026-12-13-studio-live-2-queue-plan.md) — independent
- [studio-live-3 · Publish durable work item changes on the fleet stream](plans/2026-12-13-studio-live-3-events-plan.md) — independent
- [studio-live-4 · Decouple item reads from status and health](plans/2026-12-13-studio-live-4-reads-plan.md) — needs studio-live-1
- [studio-live-5 · Move work items on live events and recover gaps](plans/2026-12-13-studio-live-5-updates-plan.md) — needs studio-live-3, studio-live-4
- [studio-live-6 · Keep unchanged floor cards and bays stable](plans/2026-12-13-studio-live-6-rendering-plan.md) — needs studio-live-2, studio-live-5
- [studio-live-7 · Refresh plan progress from worker activity](plans/2026-12-13-studio-live-7-progress-plan.md) — needs studio-live-5

The first three items can run together. Start 4 after 1, then 5 after 3 and 4. Run 6 and 7 together once their needs are met. With one lane use numerical order. Each plan has its own scope and may ship separately. Use this file as the shared specification for each draft. Translate each front matter need to a `key:<key>` edge within one submission. When submitting separately use the prerequisite work item IDs.

## Decisions

1. One timer owns recovery polling. Keep five seconds active and sixty seconds idle. Starting with zero hosts must not strand newly discovered work on the idle schedule.
2. The queue belongs to the scheduler. Read its latest ranks and blockers within a bounded window after item changes. Never predict lane ownership in the browser.
3. A durable append publishes an item ID and version on the existing host fleet stream. Keep item bodies, prompts and checkout details out of the stream. Replay and failed writes produce no new change. Bounded overflow must request reconciliation.
4. An item list can render before derived status or health. Scope all work by host lifetime. Protect newer commands and live reads against stale snapshots. Preserve the last good data on transport errors.
5. For an ordinary transition of a known item, read that item only. Reconcile membership changes, missed events and reconnects from a host snapshot. Keep old clients and old bridges functional.
6. Reuse unchanged presentation work. A move updates the source and destination, the relevant counters and the selected inspector. A card click must use current data even when the card looks unchanged.
7. Worker activity is a hint to recheck committed tasks. Only the retained checkout determines completion. Keep the 15-second progress freshness check as backup.

## End-to-end acceptance

Use an isolated test daemon or scripted bridge with no production projects. Give host A and host B the same item ID. Begin with A implementing at version 8, B unchanged. After discovery, publish A version 9 reviewing, then repeat 9 and deliver 8. Confirm exactly one A card moves, its inspector follows, B stays put and the queue converges. Delay status for two seconds and repeat. Disconnect the stream, change A again, reconnect with a gap, then discard a draft. Verify eventual convergence and no resurrection. Repeat with a bridge that sends no factory events.

Measure stage latency from emitting the fixture event to the updated stage in the rendered card, using one monotonic clock. Report median and p95 over 20 isolated transitions, item/list/queue request counts, renderer, host count and any misses. Aim for p95 under 500 ms on a healthy local release build. This is a proposed performance target, separate from deterministic correctness tests. Record slow or failed samples. Check worker progress and queue latency separately.
