# A hold without names can be let go — implementation plan

**Goal:** where names are off, a hold can be released and extended.
**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key:** `factory-hold-names-off`
**Needs:** none.
**Authored against:** `main` at `853bcd524`.

## Non-goals

- The Studio's screens: they show whatever actions the item's status lists, and already ask for confirmation.
- `factoryHoldOwnedBy`: it keeps answering false for an unidentified owner. The release's wording uses it too.

## Assumptions (verified at the base)

- `web/bridge/factory_hold.go`: `factoryHoldAdmits(i, cmd, p, now)` is the one gate for a held item's commands.
  `factoryHoldReleaseRecorded` already words an unidentified caller's release of an unidentified owner's hold as the
  owner's own.
- `web/bridge/factory_actions.go`: `factoryPrincipalActor(p)` answers the caller, with kind
  `contract.ActorUnidentified` when nothing names them. `factoryAdmitsActionBy` asks `factoryHoldAdmits`, so the
  status lists what the gate admits.
- `web/bridge/factory_hold_gates_test.go`: `TestHeldActionsGateEveryKind` covers every kind against a named owner.

## Contracts

```go
// web/bridge/factory_hold.go

// factoryHoldUnnamedPair reports whether neither the hold's owner nor the
// caller can be told apart from anyone else: the owner is unidentified or has
// no name, and the caller is unidentified. The daemon's own owner is named by
// its kind, so it is never unnamed.
func factoryHoldUnnamedPair(h contract.FactoryItemHold, a contract.Actor) bool
```

## Task 1: admit release and extend

**Goal:** the gate admits both kinds for an unnamed pair.

**Files:** `web/bridge/factory_hold.go`, `web/bridge/factory_hold_gates_test.go`,
`web/bridge/factory_hold_release_test.go`.

**Steps:**

1. Add the function.
2. In `factoryHoldAdmits`, after the owner's branch, answer nil for `release_hold` and `extend_hold` when it is true. A
   nil principal is refused before that, as it is today.
3. Follow both kinds through their apply functions. If either asks `factoryHoldOwnedBy` or compares the owner again,
   give it the same rule.

**Tests:**

- `TestUnnamedHoldAdmitsReleaseAndExtend`: with an unidentified owner and an unidentified caller, exactly those two and
  the kinds open to everyone are admitted, over all of `factoryActionKinds`.
- `TestUnnamedHoldRefusesNamedCallers`: an agent, an MCP client and a named person are refused both.
- `TestNamedHoldRefusesUnidentifiedCaller`: a hold that alice owns is refused to an unidentified caller.
- `TestUnnamedHoldIsReleasedEndToEnd`: hold and then release through the controller, both unidentified. The item goes
  on, the history does not say that someone else released it, and the status listed `release_hold` before it.

**Verify:** `go test ./web/bridge -run 'Hold|Held' -count=1` passes.

## Final verification

```bash
gofmt -l web | (! grep .)
go vet ./web/...
go test ./web/... -count=1
```
