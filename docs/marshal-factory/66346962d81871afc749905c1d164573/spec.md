# Factory retry guidance — spec

## Problem

A retry's reason is the person's instruction to the next step: the bridge
journals it on a grant, and `factoryRetryReasonSection`
(`web/bridge/factory_prompts.go`) puts it at the end of the next implement or
review prompt. The Studio's retry form pre-fills that reason with the literal
`Continue` (`app/lib/src/ui/factory/recovery_form.dart`, `RecoveryChoice.note`
and `_note`). Most retries are sent unchanged, so the worker gets "Continue"
and nothing about why the item stopped. On 2026-12-21, "Factory queue
parallelism 4" (#637) stopped `not_converging` on a finding that had been
re-raised after being marked fixed. It moved again only after a hand-written
reason named the finding and asked for a test for each case.

## Requirements

- R1 The bridge serves a suggested retry instruction for each decision that
  admits a retry. It is read-only, computed from the journal, and added to the
  item's served decision as `retryBrief` (an additive contract field). By kind:
  - `not_converging`: each still-open sending-back finding (severity, title,
    path:line, body shortened to about 600 chars). For one re-raised after a
    round marked it fixed, add "marked fixed in round N, re-raised in round M:
    address the reviewer's specific case and add a test that would fail without
    the fix".
  - `worker_failed`, `no_progress`, `nothing_to_repair`, `exhausted`: the
    decision reason in plain words, what the last round's implementation report
    says it changed (shortened), and what is still open.
  - recovery kinds: no brief, because a retry there continues a step, not work.
- R2 The Studio retry form pre-fills its note with `retryBrief` when there is
  one, editable, in place of `Continue`.
- R3 A retry whose reason, trimmed and case-folded, is a bare placeholder
  (`continue`, `retry`, `go`, `ok`, empty after trimming) when a brief exists
  has the brief appended to it in the grant the bridge journals. The person's
  words come first, and the event says the brief was added. The MCP/API path
  gets the same treatment.
- R4 Nothing about which commands are accepted changes; journals replay
  unchanged; the `retryBrief` field is additive and regenerated in Dart.

## Acceptance

- A `not_converging` item with a re-raised finding serves a `retryBrief` that
  names it, both round numbers and the test instruction.
- A retry sent as "Continue" journals a reason containing the brief; one sent
  with real words keeps exactly those words.
- The Studio form opens with the brief, and goldens/state tests cover brief
  and no-brief.
