# Integrate Overview, Work and Activity

## Global Constraints

Connect the three management tabs without covering the conversation. Keep auxiliary failures local. This item owns the supervisor wiring shared by later actions.

Factory predecessors — 03, 04. Base `main` at `b3b1d41ab` plus merged prerequisites.
Use the [supervisor design](../design.md) in `docs/marshal-supervisor/`.
Keep existing host-qualified identities, capability checks, freshness and route semantics.
Use Ember components. Keep wire types behind the model boundary. Tests use fake clients
and clocks. Never dispatch against a real daemon during verification.
Run commands from repository root. Commit each task after its checks pass.

## Task 1: Wire the overview and attention decisions

Depends on: none

**Files**

- `app/lib/src/ui/shell/shell.dart`
- `app/lib/src/ui/marshal/marshal_place.dart`
- `app/lib/src/ui/marshal/supervisor_panel.dart`
- `app/lib/src/ui/marshal/supervisor_overview.dart`
- `app/test/ui/marshal_overview_test.dart`
- `app/test/ui/shell/coordinator_test.dart`
- `app/test/model/inbox_model_test.dart`

**Regression cases**

Test one question, one blocked item, one approval group, 5/8 capacity, duplicate read, a refusal, a successful answer decrementing only after acknowledgement, unknown host and cached-only data. Retain unsent text and parent scroll through all transitions.

**Steps**

1. Create supervisor_overview.dart and marshal_overview_test.dart.
2. Inject the scoped model at _marshal and dispose its listeners with _MarshalRegion.
3. Show Needs you, Factory, Marshal’s work and Hosts, with a reserved current-task slot above.
4. Before a task exists use authorized entry data without calling coordinatorAttention on an invented ID.
5. Render a compact strip with actionable attention count and worker capacity.
6. Use InboxModel.answer only for an exact supported ask using its current options and person-only rules.
7. Otherwise open its source.
8. Refresh from receipts.
9. Keep source limitations and recovery controls per section.

**Verify**

```sh
cd app && flutter test test/ui/marshal_overview_test.dart test/ui/shell/coordinator_test.dart test/model/inbox_model_test.dart
```

The named tests must pass with the regression cases above.

## Task 2: Add work drill-in and activity

Depends on: 1

**Files**

- `app/lib/src/ui/marshal/supervisor_panel.dart`
- `app/lib/src/ui/marshal/work_panel.dart`
- `app/lib/src/ui/marshal/activity_panel.dart`
- `app/test/ui/marshal_work_panel_test.dart`
- `app/test/ui/shell/coordinator_test.dart`

**Regression cases**

Test plan 05 → prerequisite 03 → unlocks 05, missing graph member, 20 rows, remote assignment retry, tab history, stale detail and a revoked host. Verify bounded heldItems and no duplicate activity after reopening.

**Steps**

1. Create work_panel.dart, activity_panel.dart and marshal_work_panel_test.dart.
2. Render owned, observed and other scoped work separately.
3. Expand submissions, filter All/Ready/Waiting without changing the underlying selection.
4. Show stage, priority, worker, host, completion and PR evidence.
5. Provide needs and unlocks navigation, readable graph or ordered mobile list, Discuss and existing Floor links.
6. Connect the event list with scoped filters, source age, failure state and return focus.
7. Only hold selected item detail via FactoryStore.open and its matching release.

**Verify**

```sh
cd app && flutter test test/ui/marshal_work_panel_test.dart test/ui/shell/coordinator_test.dart
```

The named tests must pass with the regression cases above.

**Integration**

Format edited Dart files. Run `cd app && flutter analyze && flutter test` and resolve
regressions in this scope. For UI changes also render the affected registered screens
using `scripts/ui-shots.sh` from the repository root and inspect the PNGs. Record
commands, outcomes and any verification limitations in the work item.
