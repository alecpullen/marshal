# Factory decision cards — spec

## Problem

A stopped item shows the raw decision reason: synthesizer text, git command
lines, "factory effect outcome uncertain: …". It leaves the person to work out
what happened, what was already tried and what to press. On 2026-12-21:
- `need_conflict` asked the person to "resolve it in one of them" while the
  right answer was to wait;
- `worker_failed` showed "synthesizer reported an incomplete turn: … disk
  exhaustion", although the fix was cleaning `/tmp` and retrying.

## Requirements

- R1 The bridge serves, for every decision, a structured `explain` object (an
  additive contract field):
  - `what`: one plain sentence;
  - `cause`: one of `environment | model | code | plan | external | conflict |
    unknown`;
  - `tried`: a list of automatic actions already taken, from history events
    marked `auto` when present, plus stall retries and so on;
  - `recommend`: the one command the person should most likely send, with
    prefilled fields such as a retry brief;
  - `alternatives`: other admitted commands, each with a one-line consequence.

  It's derived per decision kind by a pure function over the item, with the raw
  reason kept as `detail`.
- R2 Cause classification: disk, permission and network errors are
  `environment`; request ceiling, stream stall and provider limits are `model`;
  review findings and failing CI are `code`; plan or criteria questions are
  `plan`; forge errors are `external`; need, restack and ownership conflicts
  are `conflict`.
- R3 The Studio decision card (`AskCard`) renders it: `what` as the title,
  `cause` as a status chip, `tried` collapsed, `recommend` as the one primary
  action, alternatives as secondary actions with their consequence as helper
  text, and the raw `detail` behind a disclosure.
- R4 A decision that the factory will settle by itself (a need conflict with a
  need still moving) is shown as waiting ("waiting for <need> (<state>)") with
  no primary action, if `factory-self-resolving-stops` hasn't already turned it
  into a non-decision.
- R5 Additive contract only; the MCP `factory_get` and `factory_status` include
  `explain` so agents get the same guidance.

## Acceptance

- Table tests: each decision kind and cause produce the expected `explain`.
- Studio: `AskCard` renders each state, with goldens and fixtures; no raw git
  text is visible without opening the detail.
