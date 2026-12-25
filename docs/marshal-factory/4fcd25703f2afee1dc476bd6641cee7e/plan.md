# Merging a work item works on every forge — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md)
**Base commit:** `12a0b3c0f`. Line numbers are from that commit; find each anchor by name.

## Goal

Every surface that names a reviewed pull request for a merge uses the forge's own
identity, and falls back to the node id only when there is no forge id.

## Non-goals

No `web/bridge/contract` change and no Dart regeneration: `forgeId` is already on
`FactoryPR` and `FactoryCompletionPR` in both. No change to `factoryMergeSteps` or to
what a merge is checked against. No new kit component, so no golden changes.

## Assumptions

- `factory_identity.go` has `factoryForgeID(pr FactoryPR) string` and
  `factoryCompletionPRID(pr FactoryCompletionPR) string`. Each answers the trimmed
  `ForgeID`, else the trimmed `NodeID`.
- `factoryMergeSteps` (`factory_completion_batch.go`, ~140) already keys by
  `factoryCompletionPRID`, so a command with only a `forgeId` is accepted. This was
  confirmed on a live Forgejo pull request.
- A Gitea-like forge leaves `NodeID` empty and fills `ForgeID`.
- In Dart, `FactoryPR.forgeID` is `String?` and `FactoryPR.nodeID` is `String`.
- `web/` is standard library only.

## Contracts

In `app/lib/src/model/merge_target.dart`, `MergeTarget` gains a required field beside
`nodeID`:

```dart
  /// The forge's own id for the pull request, which is what the bridge keys a
  /// reviewed merge by. It is empty only for a record that carries a node id alone.
  final String forgeID;
```

In `web/bridge/mcp_factory_tools.go`, `factoryToolMergePRArg` gains, after `NodeID`:

```go
	// ForgeID is the forge's own id for the pull request. NodeID is read in its
	// place for a client that names only that.
	ForgeID string `json:"forgeId"`
```

## Task 1: The bridge names a pull request by its forge id

**Goal:** the offered actions, a thread's merge card and `factory_merge` work without a node id.

**Files:** `web/bridge/factory_actions.go`, `marshal_decisions.go`, `mcp_factory_tools.go`,
`factory_actions_test.go`, `marshal_decisions_test.go`, `factory_merge_tools_test.go`

**Steps:**

1. `factoryMergeProbePRs` (`factory_actions.go`, ~343): test `factoryForgeID(pr) == ""` in
   place of the `NodeID` check, and set `ForgeID: pr.ForgeID` on the pull request it
   appends. In the doc comment, change "names no number, node, head or base" to
   "names no number, identity, head or base".
2. `marshalMergeCommand` (`marshal_decisions.go`, ~205): make the same change to its check.
   It already sends `ForgeID`.
3. `factoryToolMergePRArg` and `factoryToolMerge` (`mcp_factory_tools.go`, ~6067 and ~6085):
   add the field. Build the `FactoryCompletionPR` first, with `ForgeID`, and refuse it when
   `factoryCompletionPRID` is empty. The refusal reads "every reviewed pull request names its
   number, identity, head and base". In the receipt's `parts`, replace `pr.NodeID` with
   `factoryCompletionPRID(pr)`.
4. The tool's schema (~7045): add `forgeId`, described as "The pull request's id on its forge,
   as the item's link recorded it". Describe `nodeId` as GitHub's node id, needed only when
   `forgeId` is not given. Remove `nodeId` from `required`, and say in the item's
   description that one of the two is needed.

**Tests:**

- `TestFactoryActionsOfferAMergeWithoutANodeID`: a ready item whose link has a `ForgeID` and
  no `NodeID` offers `merge_pr` and `merge_and_complete`.
- `TestFactoryActionsOfferNoMergeWithoutAnIdentity`: with neither id, it offers neither.
- `TestMarshalMergeCommandNamesAForgeID`: `marshalMergeCommand` returns a command with the
  forge id for a pull request with no node id.
- `TestFactoryMergeToolTakesAForgeID`: a call with only `forgeId` is authorized and its
  batch step carries that id.
- `TestFactoryMergeToolStillTakesANodeID`: a call with only `nodeId` works as before.
- `TestFactoryMergeToolRefusesNoIdentity`: with neither, the answer is `invalid_input` and
  names the field.

**Verify:** `go test ./web/bridge/ -run 'TestFactoryActions|TestMarshalMerge|TestMarshalDecision|TestFactoryMerge|TestCompletionBatch'`

**Commit:** `Factory: a merge names the forge's own pull request id`, with the trailer `Plan-step: 1`

## Task 2: The Studio's button merges on every forge

**Goal:** "Merge and complete" is enabled for a Forgejo or Gitea pull request and sends its id.

**Files:** `app/lib/src/model/merge_target.dart`, `app/lib/src/model/factory_store.dart`,
`app/test/model/support.dart`, `app/test/model/merge_target_test.dart` (new),
`app/test/ui/factory/item_asks_test.dart`

**Steps:**

1. Add `forgeID` to `MergeTarget`. In `mergeTargetOf`, skip a pull request only when both the
   trimmed `forgeID` and the trimmed `nodeID` are empty, and carry both on the target.
2. Update the doc comments of `MergeTarget`, `mergeTargetOf` and
   `FactoryStore.mergeAndComplete`: the identity is the forge's id, and the node id is what
   GitHub also gives.
3. In `mergeAndComplete`, add `if (target.forgeID.isNotEmpty) 'forgeId': target.forgeID`
   beside `'nodeId'`. Keep sending `nodeId`, which is a required field on the wire and may be
   empty.
4. Give the `factoryPR` test helper an optional `String? forgeID` that writes `forgeId` when
   it is not null. Leave its default as it is, so existing tests do not change.

**Tests:**

- In `merge_target_test.dart`: a pull request with only a forge id gives a target; one with
  only a node id gives a target; one with neither gives null; a draft or closed one gives null.
- In `item_asks_test.dart`, beside the existing merge test: for a pull request with
  `nodeID: ''` and `forgeID: '847'`, `mergeAndComplete` sends `forgeId` `847`.
- In the same file: with that pull request, the "Merge and complete" button is enabled and a
  tap calls `onMergeAndComplete` once.
- The existing test that a disabled merge says why still passes unchanged.

**Verify:**
`cd app && flutter test test/model/merge_target_test.dart test/ui/factory/item_asks_test.dart`

**Commit:** `Studio: Merge and complete works on Forgejo and Gitea`, with the trailer `Plan-step: 2`

## Final verification

```bash
gofmt -l web/bridge
go vet ./web/...
go test ./web/...
cd app && flutter analyze && flutter test test/model test/ui/factory test/design_rules_test.dart
```

## Integration note

`docs/` and code only; no migration. Items already in the journal carry a forge id, or have
it filled from the node id on read, so they need nothing.
