# A stopped item can be closed

**Goal**: a person who has given up on a stopped item can close it, with a reason, from the Studio or the MCP tools. The item ends in the closed state, leaves the summary list, and records that it closed without landing, so it is not mistaken for finished work.

**Base**: `107f436df`. **Design**: [Factory reliability](../README.md), finding 11.

**Scope and assumptions**: the bridge's item commands, the contract, the Studio's item page and the MCP run-control tool. Discard does not change: it stays for drafts that were never approved, and `factoryDiscardStateRefusal` in `web/bridge/factory_discard.go` keeps saying that approved work ends through stop or its pull request. This plan adds the step after a stop. Today a stopped item admits only `retry`, so the only way forward restarts the work. Closing does not delete a branch or a worktree; the existing cleanup that runs for a closed item does whatever it already does.

## Background

On December 14, plan 8's item (d45b0198) was stopped because a separate pull request, #451, did the same work and merged. Asked to discard it, the bridge answered "the item is stopped, and only a draft can be discarded". Nothing else could end it. It stayed on the Floor as stopped, beside a second stopped item, and the summary list from #451 keeps stopped items because it drops only closed and discarded ones.

## Task 1: the bridge closes a stopped item

**Files**: `web/bridge/factory_controller.go` (the command switch around the `discard` and `stop` cases), `web/bridge/factory_actions.go` (the kinds a status admits and the tool each one points at), `web/bridge/contract/factory.go`, the regenerated `app/lib/src/client/contract.g.dart`, and tests beside each.

- [ ] Write the failing tests first:
  - Closing a stopped item with a reason ends it as closed, with a journal event that carries the reason and the caller's attribution.
  - Closing an item in any other state is a conflict that names the state and says to stop it first.
  - Closing an item that a live item still needs, or names as not-alongside, is refused the way discard refuses it, naming the dependents. Reuse the discard's blocker rule and its wording rather than writing a second one.
  - A closed item whose pull request is still open says so: the close neither merges nor closes that pull request, and the item's record and the event both name it, so the person can close it on the forge.
  - A repeated request with the same request id answers the same item and writes nothing twice.
- [ ] Add a `close` command kind that admits only a stopped item, requires a non-empty reason, clears the item's rank as discard does, and sets the state to closed.
- [ ] Record how the item ended, so that a closed item that landed and one that was given up are told apart. If the contract has no field for this, add one (for example an outcome of `landed` or `abandoned`) and regenerate the contract. Do not infer it from the history in the Studio.
- [ ] List `close` among the kinds a stopped item's status admits, after `retry`.

## Task 2: the Studio and the tools offer it

**Files**: `app/lib/src/model/work_item_model.dart`, the item page's actions under `app/lib/src/ui/factory/`, `app/lib/src/model/factory_store.dart` (the command call), the MCP run-control tool's description, and the screen registry in `app/test/support/screens.dart`.

- [ ] Read `docs/studio-flutter/design-system.md` first and build from the kit.
- [ ] A stopped item's page offers Close beside Retry. Close asks for a reason in the same way the draft discard does, and says that the work will not land. Retry stays the primary action.
- [ ] When the close is refused because other items depend on this one, show the bridge's list of dependents, each opening its item.
- [ ] A closed item that was given up reads "Closed without landing" wherever a closed item is described, with the reason beneath it, and its open pull request, if any, is linked.
- [ ] The MCP tool that runs item commands accepts `close`, and its description says it is for a stopped item that will not be retried.
- [ ] Register fixtures for a stopped item with Close offered, a refused close with dependents, and an item closed without landing.

## Verify

- Run `go test ./web/bridge/...` and `go vet ./web/bridge/...`.
- Run the contract currency test, `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`.
- Run `flutter analyze` and `flutter test` in `app/`.
- Render the three new fixtures with `scripts/ui-shots.sh` and include the shots in the pull request.
- Commit each task separately.
