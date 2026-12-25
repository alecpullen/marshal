# A worker's pictures are kept after every turn

**Goal.** The before and after pictures of a completed implementer turn are kept however the turn ended.

**Spec.** [docs/factory-shots-every-turn/feature-spec.md](../feature-spec.md) (S1 to S4).

**Base commit.** `173367e09` on `main`.

**Non-goals.** No change to `ui-shots.sh`, the manifest, the picture route or the Studio.

**Assumptions.**
- `factoryLocalHost` in `web/bridge/factory_host.go` has `ExecuteTurn`, `ContinueTurn` and `CollectTurn`. Only the last calls
  `afterImplementTurn`, which calls `collectShots`, which calls `factoryCollectShots` and `factoryWriteShots`.
- `factoryCollectShots` answers nil and no error when there is no manifest.

## Contracts

```go
// keepShots runs after an implementer's turn came back from any of the three
// turn methods, and passes the result through unchanged. It keeps the pictures
// of a turn that completed without an error, and of no other.
func (h *factoryLocalHost) keepShots(item FactoryItem, effect FactoryEffect, out FactoryOutcome, err error) (FactoryOutcome, error)
```

## Task 1 — Keep them

**Goal.** All three methods keep the pictures.

**Files.** `web/bridge/factory_host.go`, `web/bridge/factory_pictures_round_test.go`.

**Steps.**
1. Add `keepShots`. It calls `afterImplementTurn` when `err` is nil and the effect is an `implement`, then answers `out, err`.
2. `ExecuteTurn`, `ContinueTurn` and `CollectTurn` each return `h.keepShots(item, effect, …)` around their worker call. Move the comment of
   `CollectTurn` about pictures P3, P4 and P6 to `keepShots`.
3. In `collectShots`, when `factoryCollectShots` answers no shots, return nil without writing (spec S4).

**Tests.** In `factory_pictures_round_test.go`, with a checkout that holds a manifest: `TestKeepShotsAfterACompletedTurn`,
`TestKeepShotsPassesAnErrorThrough` (nothing is written and the error is the same value), `TestKeepShotsOnlyForAnImplementer`, and
`TestARoundWithNoPicturesKeepsTheLast`. `TestEveryTurnMethodKeepsShots` drives the three methods on a host whose worker is the package's
existing fake, or, where a method cannot be driven that way, says so in the test's comment and covers it through `keepShots`.

**Verify.** `go test ./web/bridge -run 'TestKeepShots|TestARoundWithNo|TestEveryTurnMethod|TestFactoryPicture|TestFactoryShot'` passes.

**Commit.** `factory-shots-every-turn: task 1 — keep them` with `Plan-step: 1`.

## Final verification

`gofmt -l web` prints nothing, `go vet ./web/...` is clean, and `go test ./web/...` passes.
