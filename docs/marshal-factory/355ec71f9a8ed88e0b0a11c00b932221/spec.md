# Factory polish 2: a second audit of the controller, the stack, the workers, the HTTP surface and the Studio

Date: 2026-12-18
Status: proposed — waiting for the person's approval in the Studio.
Observed on: the local daemon at `dev+97b0ced899f6`, `main` at `2dbe66184`
(factory OCR 6), factory OCR 5 in the journal.

Five read-only auditors traced the factory controller, the git stack, the
worker lifecycle, the factory HTTP routes and the Studio's factory screens.
Every finding below was re-read in the code at `2dbe66184` before it was
written here. Six plans under `plans/` implement the requirements:

- `2026-12-18-factory-polish-3-controller-decisions-plan.md` (R1–R3)
- `2026-12-18-factory-polish-4-restack-basis-plan.md` (R4–R6)
- `2026-12-18-factory-polish-5-worker-rows-plan.md` (R7–R9)
- `2026-12-18-factory-polish-6-http-surface-plan.md` (R10–R13)
- `2026-12-18-studio-polish-3-work-item-states-plan.md` (R14–R17)
- `2026-12-18-studio-polish-4-floor-plan-change-plan.md` (R18–R19)
- `2026-12-18-factory-polish-7-stale-reviewer-checkout-plan.md` (R20)

The two earlier plans (factory-polish 1 and 2) were approved and their draft
sources are on `docs/factory-polish-plans`; they are not merged into `main`
when this spec is authored. Anchors below are on `main` at `2dbe66184`; if
factory-polish 1 or 2 lands first, re-read the anchor on `main` before starting.

## Findings

### Controller (`web/bridge/factory_controller.go`, `factory_queue.go`)

**F1. A retried `readiness_revoked` decision dead-ends the item.**
`CompleteFactoryEffect` (`case "set_draft"`, the fallthrough at
`factory_controller.go:3964`) raises `factoryDecision(&i, "readiness_revoked",
...)` when no draft marker matches. A retry clears the decision and sets
`State = "repairing"` (`factoryApplyCommandFrom`, the `retry` case, ~7540–7620).
On the next pass the derivation's `case "set_draft"` (~2525–2671) matches none
of its markers and falls to `i.State = "needs_input"; return i, nil, nil`
(2670–2671) with `Decision == nil`. Every admitted action then refuses:
`retry` needs a decision (7544), and `answer`/`accept`/`drop_need`/
`adopt_head`/`reconcile`/`recover`/`stop_worker` all need one. Only `stop`
works. The three ready-block drafts that cause this (observed error at
1743–1748; `observed.PR == nil || observed.CI == nil` at 1875–1878; CI head or
state not passed at 1881–1884) journal no marker event naming the effect, which
is why `CompleteFactoryEffect` has no branch to match and why the derivation
after the retry has no branch either.

**F2. `stop` leaves the decision in place, so a stopping item still absorbs
decision answers.** `factoryApplyCommandFrom` `case "stop":` (7512) sets
`i.State = "stopping"` and nothing else. `retry` (7543) checks only
`i.Decision != nil` and its ID, so `factoryAdmittedActions` (which probes by
applying `factoryApplyCommandFrom`) offers `retry` on a `stopping` item;
applying it sets `State = "repairing"` (`~7626`), undoing the stop. `answer`
and `accept` have no state guard either. The recovery paths already clear the
decision when they stop (`factory_recovery.go` `stop_wait`/`attest`,
`backlog_reviews.go:188–190`: "a stop is two-phase: the action sets 'stopping'
and clears the decision").

**F3. A dropped need on a started item sets the state to `queued` while a
live worker still holds its lane.** `factoryApplyDropNeed`
(`factory_queue.go:522–561`) removes the need and, when the decision named it,
clears the decision and sets `i.State = "queued"` (557). `scheduleItem`'s
queued gate (`factory_controller.go:5805–5837`) then returns nil for any
remaining unmet need before the prepared-effect or derivation blocks run, and
`parkWaiting` (5610) only parks a worker when `i.Decision != nil`. A started
item (effects already in the journal) therefore sits `queued` with an unparked
worker (which `factoryHoldsLane` at 796 counts as a held lane) while waiting on
a need that is not failed.

### Stack (`web/bridge/factory_stack.go`, `factory_git.go`, `factory_controller.go`)

**F4. A `conflicting` forge word restacks a need or integration stack on every
tick even when its base has not moved.** `factoryRestackDue`
(`factory_stack.go:363–401`): in the `o.PR.Mergeable == "conflicting"` branch
only `factoryStackTarget && o.TargetHead != "" && o.TargetHead == i.BaseSHA`
(397–399) avoids `return true` (400). For `factoryStackNeed` and
`factoryStackIntegration` kinds the function returns true on every tick a
conflicting PR is observed, even when no need moved; for `factoryStackTarget`
with an unreadable `TargetHead == ""` it also returns true. For a need stack
`stackBase` (`factory_effects.go:681–730`) rebuilds the same base and the
effect completes with an unchanged head, clearing CI evidence
(`factory_controller.go` restack completion, ~3620–3665) and repeating; for an
integration stack `MakeIntegrationBase` (`factory_git.go:1412`) mints a new
merge commit each tick and lease-pushes it to the item's branch.

**F5. A restack whose new base could not be made freezes the stack in
`restacking` and cannot be answered with `drop_need`.**
`factory_effects.go:869–878` returns `out.StackConflict` with
`out.Error` and `out.BaseSHA == ""`. `CompleteFactoryEffect`'s restack branch
(~3584–3590) raises `factoryDecision(&i, "need_conflict", outcome.Error, now)`
and returns, leaving `i.Stack.State == factoryStackRestacking` (set by the
derivation at 1662/1702). The derivation skips `factoryStackPlan` when
`i.Stack.State == factoryStackRestacking` (1662), and `factoryRestackDue`
returns true immediately for that state (376). After a retry, the stale plan's
two conflicting heads are replayed and the identical decision is raised again.
`drop_need` refuses the item: `factoryDecisionNamesNeed` (`factory_queue.go:489`)
accepts only `need_failed`, and the decision names no `needId`; the reason text
(`factoryStackConflictReason`) itself instructs the person to drop a need.

**F6. `publishIntegrationBase` leases on the head it has just read.**
`factory_git.go:1502–1521` chooses `PushLease(dir, branch, remote, cred)` in
its default branch, where `remote` was read moments earlier by `remoteHead`.
That lease cannot fail when the branch was moved by someone else before the
read, so a foreign move is overwritten rather than refused, contrary to the
doc comment above the function ("a branch someone else moved is refused rather
than overwritten").

### Workers (`web/bridge/factory_workers.go`, `factory_recovery.go`, `factory_stop_worker.go`)

**F7. `Observe`'s idle flags are last-worker-wins, not a conjunction.**
`factoryWorkers.Observe` (`factory_workers.go:1751–1880`) assigns the four
aggregate flags for every live worker in its loop: `obs.RuntimeKnown = true`
(1849), `obs.TurnIdle = ...` (1863), `obs.ActiveWorkKnown, obs.WorkIdle =
decodeFactoryWork(raw)` (1866). With two live workers the flags are those of
whichever worker was visited last. With an implementer mid-turn and a later
idle reviewer, `obs.TurnIdle` ends true. The comment above the loop (`1738`)
and the all-parked shortcut (1780) both describe a conjunction;
`recoveryStopConfirmed` (`factory_recovery.go:336–348`), `parkWaiting` (5625
in the controller) and the retry guard (`factory_controller.go:7247–7248`)
read the aggregate flags as one.

**F8. A spawn that fails after its ownership tag is persisted leaves an effect
`uncertain` forever.** `fleet.go:2315–2320` persists the tagged agent record
(`ws.PutAgent`) before `startRuntime` can begin work; on a later failure
(startRuntime, `session/new`, decode) `stopAgent`/`releaseAgent` clears the
runtime but leaves the agent record. `factoryLocalHost.Observe`
(`factory_host.go:186–215`) reports that tagged record in `o.Workers` with its
empty `SessionID`. `factorySpawnDidNotRun` (`factory_recovery.go:324–334`)
returns false because *any* worker with that `SpawnEffectID` exists, while
`recoveryOutcome`'s `spawn` case (361) requires the worker's `SessionID != ""`;
`factoryAttestationRefusal` (1302–1305) refuses attestation for a spawn. The
effect stays `uncertain`, and `retry`/`accept` refuse while any effect is
dispatched or uncertain (`factory_controller.go:7222–7226`).

**F9. `stop_worker` stops every live worker's runtime but journals only one
row as parked.** `Fleet.StopFactoryWorkerRuntimes` (`factory_workers.go:2109`)
stops every worker with a live runtime and `endFactoryRuntime` (2009–2033)
marks each agent record `FactoryParked = true`. The journal is updated by
`stopWorker` (`factory_stop_worker.go:106–183`): the settled-worker path attests
only `saved.Workers[len-1]` (171–176 → `attestSettledWorker`,
`factory_recovery.go:1352–1373`, parks only that `AgentID`), and the reconcile
path parks only its attested worker (`factory_recovery.go:1107`, `1129–1133`).
Any other stopped row stays `Parked: false`, so `factoryHoldsLane`
(`factory_controller.go:796–806`) stays true, and the next tick's `parkWaiting`
picks the unparked row and dispatches a `park` whose `Fleet.ParkFactoryWorker`
(`factory_workers.go:1958–1977`) refuses (the agent record is already parked),
leaving an uncertain park.

### Factory HTTP surface (`web/bridge/factory_http.go`)

**F10. `POST /api/factory/priority` drops the Studio actor.** The
`factoryPrioritySetter` interface (89) has no principal parameter,
`factoryAPI.SetPriorityBatch` (96–100) passes `nil` to
`store.SetPriorityBatch`, and the route (1249) calls
`setter.SetPriorityBatch(body, time.Now().UTC())`. The `priority_changed`
journal event is therefore written with no `provenance.actor`; sibling routes
pass `studioPrincipal(r.Context())` (discard 1214, sources/refresh 1324,
commands 1004).

**F11. `sources/refresh` skips the `expectedVersion` precondition when the
file did not move.** The route (`factory_http.go:1279–1330`) reads the item
(1294), checks state (1302) and source (1308), fetches the file
(`RefreshSources`, 1315), and on `len(refreshed) == 0` returns 200 with the
current item (1320–1323) without comparing `body.ExpectedVersion` to
`item.Version`. The same stale request returns 409 conflict when the file did
move (the store's `update` compares versions, `factory_store.go:2502–2505`).

**F12. An over-limit factory body is 400 `invalid_input`, not 413
`too_large`.** `factoryDecode` (`factory_http.go:1695–1700`) reads with
`io.LimitReader(r.Body, factoryRequestLimit+1)` and returns `errFactoryInput`
for `len(raw) > factoryRequestLimit`; `factoryWriteError` (1715) defaults to
400 `invalid_input`. The sibling decoders map this to 413 `too_large`
(`working_draft_http.go:149/173`, `backlog_http.go:128/147`). The same
`if err != nil ||` also reports a body read failure as "body exceeds 2 MiB".

**F13. `settings-version` and `defaults` accept any absolute `projectRoot`.**
`factory_http.go:1576–1615` check only `filepath.IsAbs(root)`;
`workingDraftScope` (`working_draft_http.go:190–198`) and `backlogScope`
require a registered project (`fleet.registeredProject`,
`projects.go:132`). `factorySettingsVersion` / `Defaults` answer for an
unknown root with the zero `ProjectSettings` and the full repository/model
catalogue.

### Studio (`app/lib/src/ui/...`)

**F14. The Checks tab shares one open-finding panel and one add-result across
every finding, and indexes the findings list without bounds.** `ChecksTab`
(`app/lib/src/ui/factory/checks_tab.dart`) holds `int? _open` (54),
`_adding`/`_note`/`_failure` as one set of tab fields (403–409, 430–436);
opening finding *i* uses `item.findings[index]` (160–161) with no bounds
check and no `didUpdateWidget`; a poll that shortens the list throws
`RangeError` while a panel is open. Adding finding 0 sets `_note` for the tab,
so opening finding 1 shows finding 0's note and draws its Add button disabled
(`note != null`, 385).

**F15. Every work item's Changes tab is permanently "unavailable — host
unreachable, Last seen now ago".** `WorkItemScreen._tabContent` case 3
(`work_item_screen.dart:789–801`) draws
`widget.changes ?? StateMessage.unavailable(host: widget.item.host,
lastSeen: 'now', action: onRetry)`. The shell's `WorkItemScreen` call
(`shell.dart:5647`) passes no `changes`; no other call site exists. The design
note (`docs/studio-flutter/f6-1-work-items.md`, "Not done") says the slot
"says the change is not being read when the host passes none". Instead the
tab claims the host is down and prints the age "now ago".

**F16. The Floor's item view (pinned panel, modal, phone sheet) omits the
plan-change card completely.** `FloorItemView._asks`
(`app/lib/src/ui/floor/floor_item_view.dart:484–541`) draws only
`workerAsk` and `ItemAsks`; no `planChange` reference exists under
`app/lib/src/ui/floor/`. `PlanChangeView` is not part of `asksOf`
(`work_item_model.dart:1711`) and only `WorkItemScreen` draws
`PlanChangeCard` (`work_item_screen.dart:527–539`). The Floor's list routes a
plan-change waiting item into the person's column with the label
`planChangeWaitingLabel = 'Plan change waiting for you'`
(`floor_list_model.dart:293/623`) and an Open action, which opens this view.

**F17. `StageStrip` breaks "Implement" mid-word at 390 px and in the 360 px
pinned panel.** `app/lib/src/ui/kit/stage_strip.dart:52–65` puts each label in
an `Expanded(child: Text(label, ...))` with no `maxLines`, no
`overflow: TextOverflow.ellipsis` and no `softWrap: false`; "Implement" wraps
as "Implemen / t". `floor_list.dart:602–612` already works around this below
`Layout.narrow`; the work item screen (`work_item_screen.dart:503`) and
`floor_item_view.dart:556` call the full strip at every width.

**F18. Work item states say "Last seen now ago" and the unauthorized state
does not name the host.** `work_item_screen.dart:875–877` passes
`lastSeen: 'now'` to `StateMessage.unavailable`, whose kit renders `'Last seen
$detail ago'` (`state_message.dart:211`); `work_item_screen.dart:873` uses
`const StateMessage.unauthorized()` with no `host` even though the item's
host is present and the kit constructor takes it (`state_message.dart:105`).
The stale fixture branch also passes `age: 'now'`.

**F19. Empty states offer a live "Nothing to do" button that does nothing.**
`agents_tab.dart:27`, `pulls_tab.dart:51`, `work_item_screen.dart:698`,
`checks_tab.dart:65` and `:345`, `backlog_tab.dart:198` construct
`StateAction('Nothing to do', onTap: () {})` for `StateMessage.empty`, which
renders an enabled `Btn` (`state_message.dart:172–180`).

**F20. `ApproveTogetherSheet._discard` has no in-flight state and can be
submitted twice.** `approve_together_sheet.dart:300–327` awaits the reason
sheet and then `await widget.onDiscard?.call(ids, reason)` without setting
`_running`; the button's guard is only `_running || _discardTargets.isEmpty`
(555–560) and `_running` is only ever set by `_run` (363–417).

**F21. A re-review of a head the round moved onto runs in the reviewer whose
checkout still stands on the replaced head.** `factoryRoundReviewOfAnOlderHead`
(`factory_controller.go:3288–3305`) is reached in the reviewer-parked join at
2458–2472: `case factoryRoundReviewOfAnOlderHead(i, *r): kind = "review"; role
= "reviewer"`. At 2901–2911 a `review` on a parked reviewer becomes `resume` of
that reviewer (`kind, role, round = "resume", "reviewer", 0`), and the review
effect then carries `ExpectedHead = r.HeadSHA` (`factoryNextBased`, 1263). A
forward head adoption moves the round head: `factoryAdoptForwardHead`
(`factory_adopt_head.go:171–177`, derived at `factory_controller.go:1801`) →
`factoryHeadAdopted` (148–157) → `factoryRoundAdoptsHead` (121–133). A reviewer
worker's checkout is cut at the round head only when it is spawned
(`factory_workers.go:228–235`, `SpawnOptions.Ref`): `fleet.resume`
(`fleet.go:3685–3780`) restores the runtime on the retained checkout without
moving it, and `resetReviewerCheckout` (`factory_workers.go:953–`) resets only
a dirty checkout back to `effect.ExpectedHead`. So the resumed reviewer's
checkout still stands on the replaced head, and `completeWorkerTurn` refuses
the finished review: `factory_workers.go:448–449` (`factory: reviewer checkout
head changed`), wrapped `ErrFactoryUncertain` by `Execute`'s defer (598–604),
so the effect completes uncertain and the item stops in a recovery decision.
The ready-item adopted-head path already avoids this: after the draft it
derives `kind, role = "spawn", "reviewer"` (2624, 2639) — a fresh reviewer cut
at the adopted head. Evidence: Factory polish 2 item `757d30071914…` —
`pr_head_adopted` 6e231b5a replacing eccbc9e3 at 03:17:25Z, resume `-19`
(reviewer `86540d4cf2…`) 03:26:16Z, review `-20` 03:26:47Z, recovery decision
`factory: reviewer checkout head changed` 03:32:43Z, re-raised 06:11:31Z after
the turn was collected; Multi-host factory 5 item `82e0d1360ec0…` hit the same
refusal at 03:48:58Z after `pr_head_adopted` 27eb00e0 at 03:34:21Z.

### Checked and found sound (so they are not re-audited)

- `factoryStackPlan` kind/branch selection, `restackHave` fetch of both bases,
  the off-base restack recovery settlement, the repair-stands-on-base and
  `moved` ownership checks under a retarget.
- `restack` completion's carried-review/acceptance logic and the
  `factoryRound*` helpers.
- The factory journal's replay and idempotency rules, `admitAction` probing
  for the kinds not named above, the factory store's conditional updates.
- `factory_workers.go` `stopFactoryRuntimeForRetry`'s guarded release,
  `factoryLiveRuntimeTarget` ownership checks.
- The Studio's ask-card double-submit guards, the item's ask wiring
  (`_cardKinds`, `ItemAsks`), and the Floor's `_FloorItemHost` rebuild path.
- Contract/Dart currency test coverage of the contract *types*; the response
  envelopes (`map[string]any`) are outside it and two fields (`digests`,
  `effectiveRouting`) have no Studio reader. Left as a non-goal below rather
  than a defect today.

## Requirements

- **R1.** Retrying a `readiness_revoked` decision leaves the item with a
  derivable next step: after the retry the factory re-reads the round's CI
  evidence and derives what the evidence now says (`set_ready` when passed and
  reviewed/carried, a reviewer or repair step when failed, or waits in
  `checking` with no decision) rather than a decisionless `needs_input`.
- **R2.** A stop clears the item's decision in the same apply, and while an
  item is `stopping` (or `stopped`/`closed`/`discarded`) every
  decision-answering command (`retry`, `answer`, `accept`, `drop_need`,
  `adopt_head`) is refused with a message naming the state.
- **R3.** Dropping a need from a started item (effects already present) leaves
  the item in a started state (never `queued`), so the scheduler derives its
  next step and the next tick can park or resume its worker.
- **R4.** A `conflicting` forge word triggers a restack for every stack kind
  only when the base the plan would make differs from the base the item
  stands on: a moved need head / merged need (journal evidence), or a readable
  `TargetHead` differing from `i.BaseSHA` for a target stack. An unchanged
  base with a conflicting PR produces no restack (the existing
  conflict-persists path decides).
- **R5.** A restack whose new base could not be made (`outcome.BaseSHA == ""`,
  `StackConflict`) does not freeze the stack: the effect clears the plan so
  the derivation re-plans from the current needs, names the conflicting needs
  on the `need_conflict` decision, and `drop_need` accepts that decision for
  any named need. After the answer the item restacks onto the remaining plan,
  or re-raises the decision if the needs still conflict.
- **R6.** `publishIntegrationBase` pushes with a lease on the recorded base
  or a plain push when the branch is new; otherwise (the remote is some other
  commit) it refuses with an error naming the branch and leaves the remote
  unchanged.
- **R7.** `Observe`'s `RuntimeKnown`, `TurnIdle`, `ActiveWorkKnown` and
  `WorkIdle` are the conjunction over every live (matched, unparked) worker:
  each must have a readable runtime, a known idle turn and known idle active
  work. A single worker's values on the existing paths are unchanged.
- **R8.** A tagged agent whose spawn never got a session does not count as a
  worker the spawn made: `factorySpawnDidNotRun` returns true when the only
  matching tagged workers have an empty `SessionID`, so recovery settles the
  effect as a definite failure and the retry is admitted.
- **R9.** `stop_worker` marks every journal worker row whose runtime it stopped
  as parked, in addition to whatever the attestation/reconcile path parks, so
  `factoryHoldsLane` is false afterwards and no unparked stopped row drives a
  refused `park` effect.
- **R10.** `POST /api/factory/priority` journals its `priority_changed` events
  under the Studio actor (`studioPrincipal(r.Context())`), the same as the
  sibling Studio routes.
- **R11.** `POST /api/factory/items/{id}/sources/refresh` compares
  `body.ExpectedVersion` with `item.Version` before touching the repository
  and refuses a stale version with 409 `conflict` (`stale: true`), whether or
  not the recorded file moved.
- **R12.** A factory request body over `factoryRequestLimit` answers 413
  `too_large` on every factory route, and a genuine read failure is no longer
  reported as "body exceeds 2 MiB".
- **R13.** `GET /api/factory/settings-version` and `GET /api/factory/defaults`
  refuse an absolute `projectRoot` that is not a registered project (404
  `not_found`, as the sibling project-scoped routes do).
- **R14.** `ChecksTab` keeps each finding's open panel and add result to that
  finding (keyed by the finding, not a list index), bounds-safe against a
  findings list that changes or shrinks, and lets one finding be added to the
  backlog while another finding's panel is open.
- **R15.** The work item's Changes tab, when the host supplies no `changes`
  widget, says the change is not being read — never that the host is
  unreachable, and never "now ago".
- **R16.** The work item's unavailable state gives a real last-seen age (or
  none when unknown); its unauthorized state names the item's host.
- **R17.** No empty state offers a no-op "Nothing to do" button: the kit's
  `StateMessage.empty` accepts a missing action, and the factory/project empty
  states omit the action or offer a real one. `ApproveTogetherSheet`'s discard
  sets an in-flight state, shows a pending word and disables its buttons until
  the bridge answers.
- **R18.** `FloorItemView` draws `PlanChangeCard` (Authorize / Reject /
  Withdraw / Repropose / Retry as available) when the item has a waiting plan
  change, wired from the shell the way `WorkItemScreen` wires it.
- **R19.** `StageStrip` labels never break mid-word: they truncate with an
  ellipsis on one line at every width.
- **R20.** A review the factory derives for a round head that is not the head
  its existing reviewer worker's checkout stands on — a forward head adoption
  (`pr_head_adopted` / `adopt_head`), or a restack that carried no review —
  is run by a fresh reviewer spawned at the round's head, never by a `review`
  or `resume` of the reviewer that read the replaced head.

## Decisions

- **D1 (R1).** The three ready-block set_draft derivations that raise
  `readiness_revoked` journal a marker event naming the effect (kind
  `ready_evidence_changed`); the derivation treats a completed draft carrying
  that marker like the adopted-head draft and re-derives from the round's CI
  evidence. `CompleteFactoryEffect` still raises the decision when it
  completes.
- **D2 (R2).** Clearing happens in `case "stop"` itself, not in each recovery
  path; the state guard in `factoryApplyCommandFrom` covers journals written
  before this change.
- **D3 (R3).** A started item takes the state its last completed effect
  implies (`factoryStateAfterRecovery`, never `queued`: a `park` maps to
  `checking` for a started item); an item with no effects stays `queued`.
- **D4 (R4).** The conflicting branch reuses `factoryRestackNeeded` for all
  kinds and adds the readable-target check for the target kind; the forge's
  word alone is not news about a base it already matched.
- **D5 (R5).** A base-less restack clears `i.Stack` so the normal derivation
  re-plans; the new derivation branch for a base-less restack calls
  `factoryStackPlan` with the journal view and raises the existing
  `need_conflict` decision (naming `NeedID`) when the plan still conflicts.
- **D6 (R7).** The conjunction excludes parked workers (as the existing
  comment says) and takes the value of the all-parked shortcut when no live
  worker exists; a live worker whose runtime or active work cannot be read
  contributes false (unknown is never idle).
- **D7 (R17).** `StateMessage.empty`'s action becomes optional (design-system
  §7 updated, kit + gallery tested); where a screen has a real action it keeps
  one.
- **D8 (R18).** `FloorItemView` gets the four plan-change callbacks plus the
  existing `onRetryWork` retry; the shell's `_FloorItemHostState._inspector`
  wires the same store calls as `WorkItemScreen`'s wiring at
  `shell.dart:5679–5720`.
- **D9 (R20).** The derivation compares the round's head (`r.HeadSHA`) with the
  head the reviewer worker's checkout was cut at, recorded as the `ExpectedHead`
  of the effect named by that worker's `SpawnEffectID`; when they differ a
  `review` derived for role reviewer becomes `kind, role = "spawn", "reviewer"`
  (a fresh checkout at the round's head), mirroring the adopted-head draft
  path. The existing reviewer row stays as it is (parked). Missing spawn-effect
  evidence keeps today's behaviour.

## Non-goals

- The response-envelope contract (`map[string]any`) typing and the unread
  `digests`/`effectiveRouting` fields (F-checked above): latent, not a defect
  today.
- The Solids: `Suspend` of a lane, provider pool/budget paths, the OCR
  pipeline, and the cross-daemon/host routes — not audited here beyond what
  the five auditors traced.
- Retrying the two already-approved factory-polish 1/2 items (they are parked
  on their own decisions in the journal; that is a person's answer, not this
  plan's).
- Extending the `factory_actions.go` admitted-action vocabulary beyond the
  state guards R2 needs.

## Acceptance

Each plan names its tests. Together the requirements hold when:

- a `readiness_revoked` retry derives a step (or waits in `checking`) instead
  of a decisionless `needs_input`;
- a `stop` item has no decision and refuses `retry`/`answer`/`accept`/
  `drop_need`/`adopt_head`;
- dropping a need from a started item leaves it scheduled/started, not
  `queued`;
- a conflicting PR on an unmoved base produces no restack on any kind; a
  restack whose base fails re-plans and names its needs; `drop_need` answers
  it; the integration branch lease refuses a foreign move;
- `Observe` returns the conjunction of its live workers; a session-less
  tagged spawn settles as not-run; `stop_worker` parks every stopped row;
- priority carries the Studio actor; a stale sources refresh is 409 even when
  nothing moved; an oversized factory body is 413 `too_large`; an unregistered
  project root is 404 on settings-version/defaults;
- `ChecksTab` survives a changed list and keeps per-finding state; the Changes
  tab never claims the host is down; states show a real age and name the host;
  no no-op "Nothing to do" button is rendered; the approve-together discard is
  pending while in flight;
- the Floor's item view draws the plan-change card; the stage strip truncates
  "Implement" instead of wrapping;
- `go test ./web/bridge/...`, `go vet ./web/bridge/...`, `gofmt -l web/bridge`
  pass and `cd app && flutter test` passes.
