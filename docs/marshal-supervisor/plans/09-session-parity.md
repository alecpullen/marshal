# Integrate the coordinator’s own work plan and agents

## Global Constraints

Use the delivered session-supervision UI in Marshal. Require the implemented plan, child inspection and progress features of PR #578’s programme through plan 07 or their tested equivalents. The documentation PR alone does not satisfy this gate. Resolve delivered widget names against the merged API before editing. Do not recreate the prerequisite widgets locally.

Factory predecessors — 08. Base `main` at `b3b1d41ab` plus merged prerequisites.
Use the [supervisor design](../design.md) in `docs/marshal-supervisor/`.
Keep existing host-qualified identities, capability checks, freshness and route semantics.
Use Ember components. Keep wire types behind the model boundary. Tests use fake clients
and clocks. Never dispatch against a real daemon during verification.
Run commands from repository root. Commit each task after its checks pass.

## Task 1: Separate coordinator activity from managed production

Depends on: none

**Files**

- `app/lib/src/ui/marshal/supervisor_overview.dart`
- `app/lib/src/ui/marshal/marshal_place.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/ui/marshal_overview_test.dart`
- `app/test/ui/shell/coordinator_test.dart`

**Regression cases**

Test one of four coordinator tasks complete, two investigators and five unrelated workers, no plan, stale plan with live agents, explicit clear, completed plan, host switch and terminal task. Verify independent counts and that the panel still works on an old daemon.

**Steps**

1. Consume the merged shared SessionOverview and work-plan presentation from the coordinator’s existing StackStore.
2. Place the current execution plan and investigative children above Needs you only while active.
3. Collapse completed plans with a reopen link.
4. Keep Factory workers, submissions and observed assignments in their own sections.
5. Preserve the server stale signal, actual status, missing-band fallback and child drillability.
6. Do not count child investigators as Factory lanes.

**Verify**

```sh
cd app && flutter test test/ui/marshal_overview_test.dart test/ui/shell/coordinator_test.dart
```

The named tests must pass with the regression cases above.

## Task 2: Keep progress, recipient and stop scope explicit

Depends on: 1

**Files**

- `app/lib/src/ui/marshal/supervisor_panel.dart`
- `app/lib/src/ui/marshal/marshal_place.dart`
- `app/lib/src/ui/shell/shell.dart`
- `app/test/ui/marshal_controls_test.dart`
- `app/test/ui/shell/thread_stop_test.dart`
- `app/test/ui/thread/child_thread_test.dart`
- `app/test/ui/thread/composer_test.dart`

**Regression cases**

Test stop response, stop coordinated task, child stop and cancel against distinct fake recipients. Cover a released child mid-draft, retained coordinator input, a blocked approval, panel closed, phone keyboard and queue count changes. No command may fall through to another target.

**Steps**

1. Create marshal_controls_test.dart.
2. Mount the delivered shared progress and child components.
3. Combine progress with attention and capacity in one compact area above the composer.
4. Respect the existing follow, density and search controls.
5. Selecting an investigative child shows its own labelled controls only when permitted.
6. A Factory worker drill remains read-only.
7. Keep coordinator steering and receipt feedback bound to the coordinator.
8. Explain owned cancellation and unaffected observed links before stopTask and preserve pending state until acknowledged.

**Verify**

```sh
cd app && flutter test test/ui/marshal_controls_test.dart test/ui/shell/thread_stop_test.dart test/ui/thread/child_thread_test.dart test/ui/thread/composer_test.dart
```

The named tests must pass with the regression cases above.

**Integration**

Format edited Dart files. Run `cd app && flutter analyze && flutter test` and resolve
regressions in this scope. For UI changes also render the affected registered screens
using `scripts/ui-shots.sh` from the repository root and inspect the PNGs. Record
commands, outcomes and any verification limitations in the work item.
