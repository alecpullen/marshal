# Factory usage pilot: per-item cost and time

This note documents the measurement units and the sample selection for the two
pilots D3 names — the direct CI repair pilot and the optional OCR review pilot
— so a before/after comparison reads the same numbers both times. Nothing here
calls a model: the reporting route reads the local usage ledger, the item
journal and the timeline only.

## What is measured

- **Trusted attribution.** A Factory dispatch sends the item, approval revision,
  effect and phase as typed driver metadata with the prompt and with the report
  synthesis call. The agent stores it on the turn metrics row; the bridge keeps
  it on the usage ledger row. A manual turn carries no driver metadata, stays
  visible in the item total as `unattributed`, and is never charged to an
  effect.
- **Phases.** `implement`, `review`, `synthesis` (report synthesis), and
  `unattributed` for manual or older rows. A continuation keeps its effect's
  phase; a replacement worker dispatch carries the same effect identity.
- **Native turns versus measured requests.** `turns` counts agent turn rows;
  `synthesisCalls` counts report synthesis calls; `requests` counts observed
  provider sends at the send/retry boundary, including retries and reconnects.
  `requestsPartial` is true when an older row's attempt count is unknown, and
  the UI shows `N+ requests` rather than treating the unknown as zero.
- **Tokens and cache.** Provider-reported prompt, completion, reasoning,
  cache-read and cache-write token totals are summed once per durable row.
  `usageGaps` counts observed requests that carried no provider usage report;
  `tokensPartial` marks totals that exclude them.
- **Cost estimate.** `costMicroUsd` is a micro-USD *estimate* over priced rows
  only, reusing the existing pricing table and overrides. It is not billed
  spend and not invoice totals. Rows whose model has no known price are counted
  in `unpricedTurns` and shown separately; a priced zero is a known zero,
  while an unpriced row never reads as free.
- **Time and repairs.** `ciWaitSeconds` comes from the item's checks span in
  the timeline; `prePushMillis` and `prePushFailures` come from the rounds'
  recorded pre-push checks; `repairs` and `repairCauses` come from the
  journal's recorded repair events and causes. Nothing is inferred from prose
  or timestamps alone.
- **Quota stays separate.** Account subscription quota is account-wide (see
  `/api/models/usage`) and is never folded into an item's totals.

## Comparison units

One **item** is one Factory work item. The per-item units are:

- `turns`, `requests`, token categories, `durationMs`, and `costMicroUsd` by
  phase and outcome (`answered`, `salvaged`, `failed`, `cancelled`,
  `synthesized`, `unknown`);
- the same totals by effect and phase where an effect ID was recorded;
- the journal-time evidence: CI wait, pre-push elapsed/failures, repair count
  and causes.

For a pilot, report two headline units:

1. **Total spend across all items in the window**, including stopped,
   exhausted and failed runs. Do not drop incomplete runs: a stopped run may
   still have spent provider requests, and omitting it understates spend and
   biases the comparison.
2. **Cost per item that reaches Ready** — the priced `costMicroUsd` of items
   that reach Ready inside the window divided by the count of those items.
   Items that never reach Ready are still in total spend, but not in this
   denominator; report the count of reached-Ready and non-reached items beside
   it.

Also report `requests` per item, `requestsPartial`, `tokensPartial`,
`unpricedTurns`, and the gap counts (`unattributedTurns`, `unknownRequestTurns`,
`missingUsageRequests`, `staleTurns`) so a partial result is never presented as
complete. `staleTurns` counts rows attributed to an older approval revision;
they stay visible in totals and are marked stale.

## Sample selection

### Direct CI repair pilot

- **Cohort:** items whose journal records a repair round after a confirmed
  post-publish CI failure under the existing repair allowance. Compare the
  same project and project settings before and after, over a bounded window
  (the route caps a window at 90 days; default 30 days), using
  `GET /api/factory/usage?project=<root>&since=<RFC3339>&until=<RFC3339>`.
- **Unit of comparison:** items that reach Ready (cost, requests by phase and
  repair count/causes), plus total spend across every item in the window,
  including stopped and exhausted ones.
- **Controls to state:** model routes, max rounds and the pre-push profile in
  force; items are grouped by project and the same window length is used on
  both sides. Manual turns are reported in `unattributedTurns`, not charged to
  repair effects.

### OCR review pilot

- **Cohort:** reviews under the same approval profile with OCR evidence off
  versus on (OCR remains optional and never required for the comparison).
  Select items by the same project, window and reviewer route; compare the
  `review` phase requests, `costMicroUsd`, and the number of review turns per
  item. Synthesis (`synthesis` phase) is reported separately from review and
  implementation so transcription spend is not mistaken for review effort.
- **Unit of comparison:** `review` phase requests and cost per review turn and
  per item reaching Ready; total spend across all items in the window,
  including stopped runs.

## Reading the data

- Machine-readable per-item read: `GET /api/factory/items/{id}/usage`.
- Bounded project/window projection (paginated newest-first with `before` and
  `limit`, `limit` 1–100): `GET /api/factory/usage?project=<root>&since=<RFC3339>&until=<RFC3339>&before=<id>&limit=<n>`.
- Sources: the agent's `turn_metrics` rows (persisted once per turn), the
  bridge usage ledger (`usage/YYYY-MM.jsonl`, deduplicated by durable row
  identity so delayed telemetry and restart replay count once), and the item
  journal/timeline.

## Known gaps

- A synthesis call that fails after sending a request returns no result, so its
  spend is not recorded; the absence of a synthesis row is a gap, not a zero.
- Providers that report no token usage surface as `usageGaps` /
  `tokensRequired`-style partial flags (`tokensPartial`, `missingUsageRequests`)
  and are never counted as complete zero usage.
- An older bridge that does not serve the usage route answers 404; the Studio
  shows usage as unavailable rather than zero.
- Rows written before attribution and coverage existed have no driver, unknown
  request counts and unknown pricing; they remain readable (`CostUSD`
  converts at whole-cent precision), are counted as unattributed/unknown, and
  are charged to no effect.
- Pricing is an estimate from the configured table; it is not a provider
  invoice. Do not report dollar savings until the live pilot measures them.
