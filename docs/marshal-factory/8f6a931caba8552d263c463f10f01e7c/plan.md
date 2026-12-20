# Path-scoped conflict leases — implementation plan

**Factory key** `factory-queue-parallelism-4-path-leases`
**Needs** `factory-queue-parallelism-2-not-alongside-wait`.
**Spec** [04-path-scoped-leases-spec.md](04-path-scoped-leases-spec.md).
**Authored against** `origin/main` at `29ded43f3`.
**Executed as** one commit per task, `factory-qp-4: task N — <title>`.

**Goal** Replace coarse item-level `notAlongside` blocking with path-scoped
leases when both items declare (or have observed) touched paths, keeping full
backward compatibility for items without `touches`.

## Task 1 — Add `Touches` config field and stdlib overlap matcher

**Files**
- `web/bridge/contract/factory.go`
- `web/bridge/factory_leases.go` (new)
- `web/bridge/factory_leases_test.go` (new)
- `app/lib/src/client/contract.g.dart` (regenerated)

- [ ] Add failing tests: `TestPathLeasesOverlapExact`, `TestPathLeasesOverlapGlob`,
  `TestPathLeasesDisjointAllowed`, `TestPathLeasesNormalizeAndRejectTraversal`.
- [ ] Add `Touches []string \`json:"touches,omitempty"\`` to `FactoryConfig` and
  regenerate the Dart contract.
- [ ] Implement `factoryPathsOverlap(a, b []string) bool` using stdlib `path`
  only (exact paths, `dir/**` prefix, and `path.Match` segments). Reject `..`
  or absolute paths on intake.
- **Verify** `scripts/test.sh quick ./web/bridge ./web/bridge/contract/dartgen -run 'TestPathLeases|TestDartContractIsCurrent|TestWebIsStdlibOnly'`

## Task 2 — Use path leases in `factoryQueueContext`

**Files**
- `web/bridge/factory_queue_context.go`
- `web/bridge/factory_leases_test.go`

- [ ] Add failing tests:
  - `TestNotAlongsideDisjointTouchesRunConcurrently`
  - `TestNotAlongsideOverlappingTouchesSerialize`
  - `TestNotAlongsideMissingTouchesFallsBackToItemLevel`
- [ ] In `notAlongsideLaneHeld` / `notAlongsideLaneHolders`, when both items
  have non-empty path sets (declared `Touches` or observed changed paths from
  the latest round), only treat the pair as conflicting when
  `factoryPathsOverlap` returns true.
- [ ] Surface the conflicting path(s) in the queue wait reason.
- **Verify** `scripts/test.sh quick ./web/bridge -run 'TestPathLeases|TestNotAlongside|TestFactoryQueue|TestWebIsStdlibOnly'`
