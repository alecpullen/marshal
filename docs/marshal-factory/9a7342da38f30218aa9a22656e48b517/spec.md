# Factory stop escalation — spec

## Problem

`not_converging` (`factoryReviewsNotConverging`) and `exhausted` go straight to
a person. The person's options are to retry (same model, same approach), change
the route, accept or stop. In practice the first useful thing is almost always
"one more round with a clear instruction", and the second is "try a stronger
implementer". The factory can do both itself, within a budget.

## Requirements

- R1 A project's factory defaults may set `escalation`:
  `{"rounds": 1, "implementerFallback": <routing>, "fallbackRounds": 1}`.
  All of it is optional. When it's unset, behaviour is as today.
- R2 When `not_converging` or `exhausted` would be raised (not
  `finding_dispute`, not a person-only kind):
  1. if escalation rounds remain, grant them automatically with the retry brief
     (from `factory-retry-guidance`) as the reason, journalled as an `auto`
     grant;
  2. otherwise, if a fallback route is configured and unused for this approval,
     switch the implementer to it for `fallbackRounds`, with the brief, and
     switch it back afterwards;
  3. otherwise raise the decision, whose reason lists what was already tried.
- R3 The automatic grants count against the item's existing caps (rounds,
  merges); escalation never exceeds `maxRounds` plus the escalation budget, and
  the budget is per approval revision.
- R4 `escalation` is set through the project settings API
  (`PUT /api/projects/settings`) and reported by `factory_defaults`. The Studio
  has no factory-defaults form today, so editing it there is out of scope; the
  item page shows the ladder's steps in the timeline.
- R4a A step whose stall-retry budget is spent (`settleStreamStalled`,
  `factoryStallRetryLimit`) takes the same ladder before becoming
  `worker_failed`. This covers repeated cut-offs at the same point, as Studio
  redesign R1 (#663) hit on 2026-12-21.
- R5 Journals replay unchanged; additive contract only.

## Acceptance

- With escalation configured, a non-converging item gets one automatic round
  with the brief, then a fallback round on the configured route, then the
  decision, whose reason lists both.
- Unset: identical to today.
- Budgets survive a restart.
