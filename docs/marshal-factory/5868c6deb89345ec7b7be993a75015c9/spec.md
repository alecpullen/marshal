# Factory stop recovery: keep complete work moving and explain real uncertainty

Proposal • 18 December 2026 • baseline `origin/main` at `b3b1d41ab`

## Purpose

Make factory failures distinguish a missing piece of optional narration from a
failed worker turn, settle a review that is provably on the wrong checkout
without asking a person to attest to an unknown outcome, and give the Studio,
Floor and TUI accurate recovery language instead of a catch-all claim that the
factory lost a worker.

This specification records three confirmed code issues. It does not change any
item's approval or grant, and it does not ask a person to attest that a worker
stopped unless the runtime is genuinely unconfirmed.

## Incident evidence

The live factory item records show two copies of the round-note refusal:

- Studio polish 3 (`23b5504399d65936ca51b93f8a2b76a8`) completed implementer
  effect `-13` with `factory worker result invalid: factory: a later
  implementer round report requires a round note on what this round did and
  why`; a retry dispatched a later implementer effect.
- Factory polish 4 (`743016d1af86b906d50c066e990c2c3f`) completed implementer
  effect `-30` with the same error; a retry dispatched another implementer
  effect.

The report synthesizer says to leave `roundNote` empty if the worker wrote no
separate note and never invent one (`internal/agent/report_synth.go:1143`), but
both the synthesis and legacy-report paths reject an otherwise complete later
round when it is empty (`web/bridge/factory_synthesize.go:714-715, 1043-1044`).
The existing `factoryDescriptionOwed` path can request a separate description
step when a later narration has no round note; a missing note need not invalidate
committed work (`web/bridge/factory_narrated_round.go:41-63`).

Two other items share the stale-reviewer incident:

- Factory polish 2 (`757d30071914d7fcc279446e32105a95`) adopted a newer head after
  its reviewer had been spawned on the older head, then resumed and reviewed
  using the retained checkout. Its history records
  `factory: reviewer checkout head changed`; after the person stopped that
  worker, the item waits on `worker_failed` with “Previous worker stopped; the
  retry resumes the work it held”.
- Multi-host factory 5 (`82e0d1360ec030467d6f801475f29b58`) had the same
  reviewer-checkout mismatch after its earlier park problem was reconciled. Its
  current unresolved review effect is uncertain with reason
  `factory effect outcome uncertain: factory: reviewer checkout head changed`.

Current `main` (#577) already prevents a *parked* reviewer whose spawn-time
head differs from the round head from being resumed: it derives a fresh reviewer
(`web/bridge/factory_controller.go:2971-2995`). It does not settle an already
uncertain ordinary review effect. `completeWorkerTurn` and `Continue` return an
untyped error for the mismatch (`factory_workers.go:448-450, 1592-1594`), the
worker wrapper classifies errors after dispatch as `ErrFactoryUncertain`
(`factory_workers.go:594-604`), and recovery refuses to settle ordinary
non-delegated worker prompts (`factory_recovery.go:423-429`). This leaves an
observed, deterministic stale review waiting for a person's “worker stopped”
attestation, even though its findings cannot be used.

The Studio still says “The factory lost track of the worker” for every
`recovery` whose step is `implement` or `review` (`app/lib/src/model/work_item_model.dart:1309-1320`). The same title is used in recovery occurrences and the TUI
(`web/bridge/occurrences.go:1179-1180`,
`internal/app/tui/fleet/floordetail.go:54`). An earlier legibility fix removed
that wording for bridge-only recovery steps, but worker-step recovery retained
the catch-all. The reason is not a useful substitute: the UI's copy describes a
worker whose running state is unknown, even when the actual reason is a
reviewer checkout on the wrong head.

At the last live summary check (18 December, 13:02 UTC), the factory scheduler
was running with no pass failures. The full summary contained the two original
items still waiting on a person and no additional newly stopped item IDs; the
two round-note items were active again. If another two items appear after this
snapshot, their IDs and decisions should be added before implementation rather
than inferred from a title or a stale report.

## Findings

### F1 — An absent round note invalidates an otherwise complete implementation

`RoundNote` is described by the synthesizer as optional metadata, while two
validators turn its absence into `ErrFactoryInvalidResult`. This rejects the
entire completed turn and work already committed to the checkout. The prompt
asks for a note, but the synthesizer correctly refuses to invent one when the
worker did not write it. Round narration and PR description are separate
requirements: `factoryDescriptionOwed` already requests a `describe` step when
the latest repair narration lacks a note.

### F2 — A stale reviewer checkout is treated as an unknown outcome

A report made from a different head than the review effect names is unusable,
but it is not evidence that the worker's outcome is unknown once the matching
reviewer's turn is idle and the checkout is readable. Wrapping that mismatch as
`ErrFactoryUncertain` blocks automatic recovery and asks a person to attest to
a worker state they cannot infer from the stale report. The fix for parked
reviewers in #577 must remain; this work covers the already-dispatched effect
and the evidence required to settle it safely.

### F3 — Worker recovery copy hides the actual reason

The recovery vocabulary has a stable cause for report rejection, worker stop,
and ordinary step failure, but worker-step `recovery` falls back to “lost
track”. A person cannot tell a deterministic stale-head mismatch from a genuinely
unreadable runtime outcome. The bridge should persist structured reason codes;
clients must not parse internal error prose. Legacy decisions without a code
must still render an accurate, conservative message.

## Requirements

- **R1 — Optional round note.** A complete later implementer report with an
  empty `roundNote` is accepted if its required narration and other report
  fields validate. A non-empty invalid/oversized note remains invalid. Never
  invent a note. If the description is owed, the existing description step
  must run before readiness.
- **R2 — Prove stale-review mismatch before settling.** A review mismatch may
  self-recover only when the worker/role/spawn/session match the journal, the
  worker's turn and active work are proven idle, and the checkout head is
  readable and differs from the review effect's expected head. Discard its
  findings, record the specific failure, park the obsolete reviewer, and
  derive a fresh reviewer for the round's current head without spending a new
  repair round. If any identity or idle evidence is missing, keep the recovery
  decision; never guess that the worker stopped or launch a second reviewer
  beside a live one.
- **R3 — Structured recovery reason.** Persist an optional, stable
  `FailureCode` on the journaled effect (including `review_checkout_changed`
  and `outcome_unconfirmed`) and project it through the existing
  `FactoryItemStatus.Cause`. Preserve old effects whose code is absent. Do not
  derive the code by parsing the `Reason` string.
- **R4 — Accurate copy on every surface.** The Studio work-item ask, Floor
  occurrence and TUI use the structured cause. A stale-checkout case says that
  the review was on an older checkout and that the Factory is replacing it.
  Unknown worker outcomes say which step could not be confirmed, explain the
  safe check-again action, and preserve the warning not to attest “stopped”
  without knowing. Remove the phrase “The factory lost track of the worker”
  from recovery copy.
- **R5 — Compatibility and scope.** Append optional contract fields with
  `omitempty`, regenerate Dart, preserve old journal reads and the stdlib-only
  `web/` boundary. Do not duplicate the already-merged parked-reviewer fix
  (#577) or the stop-worker row-parking fix (#573); extend and test those paths.

## Decisions

- **D1 — Do not manufacture narration.** Missing round notes are accepted as
  empty metadata. The PR body may say no note was recorded, and the existing
  `describe` path repairs the whole-change description when owed.
- **D2 — Only self-resolve a proved idle stale review.** A completed stale
  review is invalid and can be discarded. A still-running or unreadable turn
  remains a recovery decision. The controller does not silently attest that a
  worker stopped.
- **D3 — Cause codes are data; reasons are prose.** Add a small optional
  machine-readable `FailureCode` to the effect journal. Keep the existing
  decision reason for history and diagnostics; `FactoryItemStatus.Cause`
  projects the code and clients select copy only from that closed vocabulary.
- **D4 — No generic “lost track” wording.** A genuinely unknown outcome may
  still need a person, but its copy states the uncertain step and what the
  available actions do instead of claiming the system lost a worker.

## Non-goals

- Retrying or changing any live item in this specification.
- Deploying the already-merged #573/#577 changes; deployment is a separate
  operation. The daemon currently reports `dev+97b0ced899f6`, before those
  changes.
- Redesigning generic worker failure handling, adding a new worker protocol,
  or changing approval, round, merge, or attestation policy.
- Making an unobserved worker outcome look confirmed.

## Acceptance

All report paths agree that an absent round note is optional; the stale-review
path settles only on exact ownership plus idle and head evidence; every recovery
surface uses stable cause codes and no longer claims the Factory “lost track”
of a worker. Tests prove both the safe recovery and its conservative unknown
fallback. Update this specification if implementation changes any decision.
