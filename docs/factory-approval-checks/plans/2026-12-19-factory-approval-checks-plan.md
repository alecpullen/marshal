# Factory approval checks — a draft that cannot be approved says so when it is written

**Factory key** `factory-approval-checks`
**Needs** None. **Not alongside** `factory-queue-priority-2` (`5a59e95a8238632ba38f5fa49324dca7`), `factory-unsettled-recovery` (`0aa9c01330e2a047f568c85780dda6c9`), `factory-stalled-worker` (`140afecead16291e18627b3491f8888b`), `studio-recovery-cause-copy` (`cc30b3e61ef18322c289dd1c0bc82c19`), `factory-round-note-optional` (`5868c6deb89345ec7b7be993a75015c9`), `multi-host-factory-5` (`82e0d1360ec030467d6f801475f29b58`), `multi-host-factory-6` (`2a7db2f907199786083832d59861b07b`), `multi-host-factory-7` (`c34ee7eef44f946378c51cd065625251`), `factory-queue-page-4` (`12d37f12c63218c272b9afed1413d2c9`) or `work-cards-shared-transcript` (`2c97abc1f6a248d3961fc03792e53ee9`).
**Spec** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Authored against** `main` at `4e6eb89b4`.
**Executed as** one commit per task, `factory-approval-checks: task N — <title>`.

**Goal** An approval of a draft needs its CI configuration settled — the draft
names the checks it expects, or acknowledges the repository requires none. Five
copies of the rule, in four wordings, refuse an unsettled draft after it was
written, and the authoring path that wrote it says nothing beforehand. This is
one predicate, one refusal text that names both fields, a submission that asks
to approve refusing before it writes, and a dry run that names the approval a
draft cannot take.

**Tech stack** Go (stdlib only in `web/`), the `web/bridge` factory, Flutter's
regenerated contract module, SQLite.

Read AGENTS.md and docs/ARCHITECTURE.md before editing. Re-read every anchor
named here on your execution base: line numbers drift between the base the plan
was authored against and the base it runs on, and `mcp_factory_tools.go` and
`factory_controller.go` move most of all.

## Global constraints

- `web/` is standard library only; the one contract addition is in
  `web/bridge/contract`, and `app/lib/src/client/contract.g.dart` is
  regenerated with it.
- Old journals stay byte-stable: no new stored field, no reordering of recorded
  history.
- The refusal and error texts already journalled are unchanged in wording; the
  one message this plan rewrites is an operator-facing refusal, not a journalled
  one.
- `factoryChecksSettled` is the only predicate and `factoryChecksRefusalText`
  the only wording: no surface spells the rule out for itself.
- Tests use `testenv.Run`, fixtures and injected clocks; no real daemon, forge or
  provider. Never enable `MARSHAL_CREDENTIALS_LIVE_TEST`.
- Do not touch the recovery pass (`factory_recovery.go`), the round-note
  requirement, or the reviewer-checkout-head path: the in-flight items named
  above own them. `factory_defaults.go` is not edited either: the new predicate
  lives in a file of its own.

## Review focus

- An approval still needs the same two facts, and every surface answers the
  unsettled draft with the same code, field and wording — which names
  `expectedChecks` and `noRequiredCIAcknowledged`.
- A `factory_submit_plans` call that asks to approve writes nothing when any
  plan's resolved configuration leaves the approval unsettled, and its refusal
  names the plan's key.
- A plain submission still writes its draft: the draft is a legal draft, and the
  dry run's `approvalRefusal` says the approval would be refused, with no
  `refusal` set.
- The store's import validation keeps its own wording and refuses the same
  configuration.

## Task 1 — One predicate and one refusal text for an unsettled approval

**Files**
- `web/bridge/factory_approval_checks.go` (new)
- `web/bridge/factory_actions.go`
- `web/bridge/factory_controller.go`
- `web/bridge/factory_http.go`
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/factory_store.go`
- `web/bridge/factory_approval_checks_test.go` (new)
- `web/bridge/factory_defaults_http_test.go`

- [ ] Add failing coverage first: a new test file that drives one unsettled
  draft — no expected checks, `noRequiredCIAcknowledged` false — through the
  three operator surfaces an approval takes: the HTTP route
  `POST /api/factory/items/{id}/commands` with `kind: "approve"`, the
  `factory_approve_and_queue` tool with `itemId`, and `factoryAdmittedActions`
  / `factoryActionAdmitted` on the same item. Assert all three refuse (or
  withhold) with `errors.Is(err, errFactoryConfig)`, the same field, and the
  same reason text, and that the text contains both `expectedChecks` and
  `noRequiredCIAcknowledged`. Add rows beside them: an explicitly empty
  `expectedChecks: []` with `noRequiredCIAcknowledged: false` is still refused;
  one expected check is approved; `noRequiredCIAcknowledged: true` is approved.
- [ ] Add `web/bridge/factory_approval_checks.go`:

  ```go
  // factoryChecksSettled reports whether an approval's CI configuration is
  // settled: the draft names the checks it expects, or acknowledges the
  // repository requires none. It is the one rule every surface asks before it
  // takes an approval (factory manager design D4).
  func factoryChecksSettled(c FactoryConfig) bool {
  	return len(c.ExpectedChecks) > 0 || c.NoRequiredCIAcknowledged
  }

  // factoryChecksRefusalText is the one wording an unsettled approval is
  // refused with. It names the two fields a caller or a person can state,
  // because stating one of them is the only way forward.
  const factoryChecksRefusalText = "the approval states no expected CI checks: " +
  	"set config.expectedChecks, or set config.noRequiredCIAcknowledged when the repository requires none"

  // factoryChecksRefusal is the refusal an unsettled approval gets on every
  // surface, in the one wording.
  func factoryChecksRefusal() error {
  	return fmt.Errorf("%w: %s", errFactoryConfig, factoryChecksRefusalText)
  }
  ```
- [ ] Replace each copy of the predicate with `factoryChecksSettled` and each of
  the three operator-facing wordings with `factoryChecksRefusal()`:
  - `factory_actions.go` (`factoryActionAdmitted`, `if kind == "approve"`) →
    `return factoryChecksSettled(i.Draft.Config)`.
  - `factory_controller.go` (`CommandAuthorized`, `if cmd.Kind == "approve"`) →
    `if !factoryChecksSettled(item.Draft.Config) { return FactoryItem{}, factoryChecksRefusal() }`.
  - `factory_http.go` (the approve branch of the commands route) → the same.
  - `mcp_factory_tools.go` (`factoryToolApproveAndQueue`, the per-draft
    check loop) → keep `factoryCodeUnsupported` and
    `entries.field(at)` as they are, and set `Message:
    factoryChecksRefusalText`.
- [ ] In `factory_store.go`'s approval import validation, keep its wording
  ("expected checks or explicit no-required-CI acknowledgement required") and
  ask `!factoryChecksSettled(a.Config)` in its place: a stored approval that
  carries neither is corruption, not a refusal a person can act on.
- [ ] Update the one test that asserts the old operator wording:
  `factory_defaults_http_test.go` (§4.8, the `approve-unacknowledged` row) now
  expects `factoryChecksRefusalText`, and the rejected approval still leaves
  the item a draft at version 1.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestFactoryChecks|TestFactoryApprove|TestFactoryAction|TestWebIsStdlibOnly'`

## Task 2 — A submission that asks to approve refuses before it writes

**Files**
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/mcp_factory_tools_test.go`

- [ ] Add failing coverage first in `mcp_factory_tools_test.go`: a
  `factory_submit_plans` call with `approve: {"authority": "user_directed"}` and
  one plan whose resolved configuration leaves the checks unsettled (no
  `expectedChecks` in `defaults`, in the plan's `config`, or in the project's
  factory defaults) is refused whole — `factoryCodeInvalidInput`, a message
  naming the plan's key and both fields, and no draft written (the item list is
  unchanged). Beside it: the same call with `expectedChecks` in the plan's
  `config` approves and queues; and a dry run with the same `approve` answers
  the refusal on that plan's item and writes nothing.
- [ ] In `factoryToolSubmitPlans`, after the approval authority check
  (`factoryToolSubmissionApproval`) and before `SubmitAuthorized`, when
  `authority != ""`, walk the resolved `plans` in order and for the first whose
  resolved configuration is unsettled — the one `SubmitAuthorized` stores, per
  `factorySubmissionPlan` — answer
  `writeFactoryToolFailure(w, id, factoryToolSubmitRefusal(plans[at].Key, factoryChecksRefusal()))`
  and return. Nothing is appended and nothing is approved.
- [ ] In `factoryToolDryRunSubmit`, when `authority != ""`, for a plan whose
  resolved configuration is unsettled set its `FactoryDryRunItem.Refusal` from
  `factoryRefusalViewOf(factoryChecksRefusal())`, do not add it to `resolved`,
  and continue with the rest of the list — the dry run answers the same refusal
  without writing anything.
- [ ] Keep the plain submission (no `approve`) exactly as it is: its drafts are
  still written, and its dry run still passes.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestFactoryToolSubmit|TestFactoryToolDryRun'`

## Task 3 — A dry run names the approval a draft cannot take

**Files**
- `web/bridge/contract/factory.go`
- `web/bridge/factory_dryrun.go`
- `app/lib/src/client/contract.g.dart` (regenerated)
- `web/bridge/mcp_factory_tools.go`
- `web/bridge/mcp_factory_tools_test.go`

- [ ] Add failing coverage first: `factory_submit_plans` with `dryRun` and no
  `approve`, for a plan whose resolved configuration leaves the checks
  unsettled, answers an item with `approvalRefusal` carrying
  `errFactoryConfig`'s code and `factoryChecksRefusalText`, and no `refusal`;
  and a plan whose resolution fills the checks — from the call's `defaults` or
  the project's factory defaults — answers neither.
- [ ] Add `ApprovalRefusal *FactoryRefusalView `json:"approvalRefusal,omitempty"``
  to `FactoryDryRunItem` in `web/bridge/contract/factory.go`, beside `Refusal`,
  and say in its doc comment that the draft is a legal draft and the approval
  is what would be refused.
- [ ] In `factoryDryRunItem` (`web/bridge/factory_dryrun.go`), when
  `!factoryChecksSettled(c.Config)`, set
  `ApprovalRefusal: factoryRefusalViewOf(factoryChecksRefusal())`. Never set
  `Refusal` for it.
- [ ] Regenerate the app's Dart module and commit it with the change:
  `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`,
  then `git status --short app/lib/src/client/contract.g.dart` shows the one
  added field, and `TestDartContractIsCurrent` passes without `-update`.
- [ ] Say what an approval needs in the `factory_submit_plans` tool description
  (`mcp_factory_tools.go`): add that a draft is approved only when it states
  `expectedChecks` or sets `noRequiredCIAcknowledged`, that a plan whose
  resolved configuration leaves both unstated answers `approvalRefusal` in a dry
  run, and that a call asking to approve is refused whole.
- [ ] Confirm `web/` stays standard library only and the contract's tag test
  (`web/bridge/contract/factory_tags_test.go`) covers no renamed field.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestFactoryToolDryRun|TestDartContractIsCurrent|TestWebIsStdlibOnly'`
