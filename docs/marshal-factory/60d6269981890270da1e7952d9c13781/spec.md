# Factory floor signals — spec

## Problem

Trouble is visible only once an item stops. The journal already holds early
signs: the same finding re-raised; review turns hitting the request ceiling or
taking more than twice the median; a model whose reviews fail CI more often; the
host's temp filesystem filling. A by-hand analysis on 2026-12-21 (reviewer
model comparison, `/tmp` at 80%) found all of these after the fact.

## Requirements

- R1 The bridge computes per-item signals, served additively on the item
  summary as `signals: [{kind, text, severity}]`:
  - `finding_repeat`: the same sending-back finding in two or more reviews;
  - `slow_turn`: a running turn longer than twice the 7-day median for its role
    and model, or past 80% of `agent.request_ceiling_seconds`;
  - `round_budget`: one round left before the cap.
- R2 Host-level signals, served on `GET /api/factory/health` (or the
  `factory_health` tool):
  - `tmp_space`: the temp filesystem above 85% used;
  - `model_failures`: a route whose turns failed (stall, ceiling, invalid
    report) more than 3 times in the last hour;
  - `review_escape`: per reviewer model over 7 days, the share of reviews with
    no sending-back findings whose round's CI failed, flagged above 35%.

  All are computed from the journal plus `statfs`, cached for 60s.
- R3 A pure function computes per-model review statistics over a window (reviews,
  must-fix per review, clean rate, fixed rate from `findingAnswers`, CI escapes,
  median and p90 duration). It's served by a new read-only MCP tool,
  `factory_review_stats`, and drawn on a Studio Settings › Factory panel as a
  table (kit).
- R4 The Studio Floor shows item signals as small status chips on the item's
  row, and host signals in the factory header, using existing kit components.
- R5 Read-only; no journal writes; additive contract.

## Acceptance

- Unit tests for each signal from synthetic items and a fake statfs.
- `factory_review_stats` reproduces the 2026-12-21 manual comparison's shape on
  a fixture journal.
- Studio fixtures for rows with signals and the header signal; goldens.
