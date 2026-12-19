# Factory approval checks: a draft that cannot be approved says so when it is written

**Factory key** `factory-approval-checks`

An approval of a factory draft is refused until the draft's CI configuration is
settled: it names the checks it expects, or it acknowledges the repository
requires none. The rule is the factory manager design's D4, and the draft it
refuses is one the authoring path itself wrote a moment earlier: a
`factory_submit_plans` call whose configuration resolves through the project's
factory defaults inherits `expectedChecks: null` and
`noRequiredCIAcknowledged: false` when the project states neither, and the
draft is born unapprovable. Nothing on the authoring path says so. The refusal
arrives at the approval, on whichever surface is asked, in one of three
wordings, and a submission that asked to approve has already written every
draft before it reaches the first refusal.

This is a legibility and ordering fix: one rule, one message, and a refusal
that happens before the write instead of after it.

## The rule, as five copies in three wordings

`len(config.ExpectedChecks) > 0 || config.NoRequiredCIAcknowledged` is spelled
out five times, in four messages:

- `web/bridge/factory_actions.go:145`, `factoryActionAdmitted`'s probe: no
  message, so the Studio simply withholds `approve` from the actions it offers.
- `web/bridge/factory_controller.go:4600`, `CommandAuthorized`: "select
  expected CI checks or acknowledge none are required".
- `web/bridge/factory_http.go:646`, the HTTP route: the same wording.
- `web/bridge/mcp_factory_tools.go:1833`, `factory_approve_and_queue`: the
  same wording again, reported as `factoryCodeUnsupported` with the entry's
  field.
- `web/bridge/factory_store.go:1566`, the approval import's validation:
  "expected checks or explicit no-required-CI acknowledgement required". This
  one is the journal's own corruption check, not an operator refusal, and keeps
  its wording.

None of the operator-facing messages names the fields a caller can state. A
person who reads "select expected CI checks or acknowledge none are required"
learns the rule, not the spelling of `config.expectedChecks` and
`config.noRequiredCIAcknowledged` on the draft a `factory_submit_plans` call
writes.

## The authoring path writes the draft it cannot approve

`factory_submit_plans` resolves each plan's configuration through the layers
`factoryMergeDefaults` applies: the call's `defaults`, the plan's own `config`,
then the project's factory defaults. The resolution reports, per field, which
layer stated it (`factoryRequestSources` / `factoryRecordFilledSources` in
`web/bridge/factory_defaults.go`): a field no layer states is `unset`.

For a project whose factory defaults state no expected checks, a dry run of a
submission answers `sources: {"expectedChecks": "unset"}` and passes. The field
is in the tool's schema (`expectedChecks` and `noRequiredCiAcknowledged` are
both accepted in `defaults` and in a plan's `config`), and this is the first
plan call that would have learned it: the tool's description says only "Call
factory_defaults first to see which fields this project fills and which you must
send". It does not say that an approval needs one of these two fields.

A call that asks to approve is worse ordered still: `factoryToolSubmitPlans`
authorizes the client's approval authority (`factoryToolSubmissionApproval`
reads the grant, not the draft), then calls `SubmitAuthorized`, which appends
every draft, and only then walks the items to approve them — "the first refusal
stops the run — the drafts before it stay approved and the rest stay drafts".
The refusal for an unsettled configuration is that first refusal, so the call
writes every draft of a submission it cannot approve.

## D1 — One predicate and one refusal text

`factoryChecksSettled(c FactoryConfig) bool` and `factoryChecksRefusal() error`
live in one new file, `web/bridge/factory_approval_checks.go`, and every surface
that takes an approval asks the predicate. The refusal text is one constant and
it names both fields a caller or a person can state:
`state expectedChecks, or set noRequiredCIAcknowledged when the repository
requires none`. The store's import validation keeps its own wording and asks the
same predicate.

## D2 — A submission that asks to approve refuses before it writes

`factory_submit_plans` with `approve` is refused whole, before the first append,
when any plan's resolved configuration leaves the approval unsettled: the
refusal names the plan's key and carries D1's text, and nothing is written. A
dry run that asks to approve answers the same refusal on the plan's item.

## D3 — A dry run names the approval a draft cannot take

A dry run's answer for a plan whose resolved configuration leaves the approval
unsettled carries `approvalRefusal`: the same refusal view a refused plan's
`refusal` is, in a field of its own, because the draft itself is a legal draft.
This is what a plain (non-approving) submission reads before it writes, and it
is the one place a caller sees the rule without asking to approve.

## What this does not change

- The project's factory defaults still state no expected checks, and nothing
  here fills one in: a project whose repository requires checks states them in
  its own factory defaults, or each submission states them. Inferring a check
  set from the repository's workflows or from observed check runs is a later
  design, not this one.
- The Studio's draft editor (`workingDraftExpectedChecks`,
  `web/bridge/working_draft_convert.go`) keeps its three modes, and its
  `inherit` mode still leaves the list nil.
- The store's import validation keeps its wording: a stored approval that
  carries neither is corruption, not a refusal a person can act on.
- No wire change beyond the one new optional field on a dry run's item.

## Constraints

- `web/` is standard library only; the one contract addition is in
  `web/bridge/contract`, and the app's Dart module
  (`app/lib/src/client/contract.g.dart`) is regenerated with it.
- Old journals stay byte-stable: no new stored field, no reordering of recorded
  history.
- The error and refusal texts already journalled are unchanged in wording: this
  change reads and reuses them, and the one message it rewrites is an
  operator-facing refusal, not a journalled one.
- No new forge or provider call.
- Tests use fixtures, injected clocks and `testenv.Run`; no real daemon.

## Not alongside

- `factory-queue-priority-2` (`5a59e95a8238632ba38f5fa49324dca7`): the MCP
  surface and the authoring tool list.
- `factory-unsettled-recovery` (`0aa9c01330e2a047f568c85780dda6c9`): the
  recovery pass on a refused restack and a turn with no new report.
- `factory-stalled-worker` (`140afecead16291e18627b3491f8888b`): the provider
  stall retry path and the synthesis request.
- `studio-recovery-cause-copy` (`cc30b3e61ef18322c289dd1c0bc82c19`): the
  Studio's rendering of a recovery decision.
- `factory-round-note-optional` (`5868c6deb89345ec7b7be993a75015c9`): the round
  note on a later implementer round.
- `multi-host-factory-5` (`82e0d1360ec030467d6f801475f29b58`),
  `multi-host-factory-6` (`2a7db2f907199786083832d59861b07b`) and
  `multi-host-factory-7` (`c34ee7eef44f946378c51cd065625251`): the project's
  factory defaults, the store and the controller on another host's placement.
- `factory-queue-page-4` (`12d37f12c63218c272b9afed1413d2c9`) and
  `work-cards-shared-transcript` (`2c97abc1f6a248d3961fc03792e53ee9`): other
  tools in `mcp_factory_tools.go`.
