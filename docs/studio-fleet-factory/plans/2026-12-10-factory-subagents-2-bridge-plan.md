# Factory subagents 2: the bridge reports a worker's children

Each agent the bridge reports carries its session's children, so the Studio
can show them under their worker and keep them current. The
[design](../factory-subagents-design.md), D4, is the contract.

- **Authored against**: `main` at `ef270028`.
- **Executed as**: one commit per task, `factory-subagents-2: task N — <title>`.
- **Depends on**: the Floor pull request from branch
  `fix/floor-lanes-parked-workers`, which must be merged first. It adds the
  todo and route fields to `AgentStatus` and `FleetDelta`, and the path that
  carries agent-reported state to them. This plan adds a neighbour to those
  fields and follows the same path. Re-read both on `main` before starting.
  Plan 1 is not required.

## Findings

Read from `main`. The Floor PR was not yet merged when this was written.

1. **`AgentStatus` is built in `Fleet.Snapshot`** (`web/bridge/fleet.go:2549`)
   from the workspace record and the live state `f.live`. The live state is
   fed by the session classifier the fleet installs on each runtime
   (`installClassifier`, `attachClassifier`, `fleet.go:~2540`), and changes
   are emitted as `FleetDelta`s.
2. **The agent reports children on its session status.**
   - `acpwire.Status.Subagents` (`internal/acpwire/status.go:49`) is a list of
     `acpwire.Subagent` (`internal/acpwire/runs.go:11`): id, label, status,
     role, model, provider, fallback, headline (running children only), drill
     (nil when the child cannot be drilled into), and workspace evidence.
   - `SubagentRunning` (line 33) is the summary flag.
3. **The bridge already reads that list for the factory.**
   `factoryChildProjection` (`web/bridge/factory_workers.go:406`) decodes it.
   Plan 1, task 2 widens it with the workspace fields. The fleet does not read
   it for ordinary status.
4. **It is not yet known whether a child's change is pushed to the client.**
   Only `internal/acp/stack.go:165` puts a subagent id on an update. Task 1
   finds out.
5. **The Studio can already open a child's transcript** with
   `BridgeClient.stack(sessionId, subagentId:)`
   (`app/lib/src/client/bridge_client.dart:1207`) and the node reads in
   `inspect_model.dart`.

## Task 1: Find how a child's change reaches the bridge

**Goal:** a written answer, with tests, to one question: when a child starts,
changes headline or finishes, what does the agent send?

**Steps:**
1. **Trace the agent side.** Trace from `agent.run` dispatch and the child's
   completion (`internal/agent/subagent_async.go`) to what the ACP session
   sends: a `session/update` kind, a status push, or nothing until the next
   `session/status` read. `rg -n "Subagents|SubagentRunning" internal/acp internal/acp/service`.
2. **Choose the path.**
   - **Something is sent:** the bridge's classifier will consume it in
     task 3.
   - **Nothing is sent:** add one agent-side `session/update` kind carrying
     the session's current subagent list whenever it changes, emitted from
     the place the session's subagent view changes. Keep it in the existing
     update path and follow the naming of its neighbours. The bridge never
     polls for children.
3. **Record the answer** in the commit message and in a short comment beside
   the classifier case task 3 adds.

**Tests:** an agent-side test drives a session through dispatching, running,
headline change and completion of one child, with the test agent in
`internal/acp/acptest`. It asserts one update per change, carrying the list.

**Verify:** `go test ./internal/acp/... -run Subagent -count=1`.

## Task 2: The contract

**Goal:** `AgentStatus` and `FleetDelta` carry the children.

**Steps:**
1. **Add the type.** In `web/bridge/contract` (beside `AgentStatus`, in
   `agents.go`), add a `WorkerSubagent` type with:
   - id;
   - label;
   - status, exactly as the agent reports it;
   - model;
   - provider;
   - headline;
   - drillable: true when the agent's drill is non-nil;
   - mode;
   - integration, from the workspace evidence.

   All are `omitempty` except id and status.
2. **On the status.** Add `Subagents []WorkerSubagent` to `AgentStatus`,
   `omitempty`. Nil means the agent has not reported children. An empty list
   means it reported none.
3. **On the stream.** Add an optional `subagents` field to `FleetDelta` for a
   new delta kind `subagents`. The delta always carries the whole list: lists
   are short, and a whole list cannot drift.
4. **Fixtures and the Dart module.**
   - Add values to the shared fixtures (`test/contract/agents.json`,
     `stream.json`, and `testdata/contract` as the neighbouring fields do).
   - Add the type to `fixtureTypes`.
   - Regenerate the Dart module:
     `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.

**Verify:**
- `go test ./web/bridge/contract/... -count=1`;
- `cd app && flutter test test/client/contract_fixture_test.dart`.

## Task 3: The fleet keeps and emits children

**Goal:** the live state of each agent holds its session's latest children,
and every change is emitted.

**Steps:**
1. **Keep them.** Add the children to the live record the classifier
   updates, beside the fields the Floor PR added.
2. **Fill and emit.** In the classifier, on the update task 1 identified,
   replace the agent's list and emit one `subagents` delta.
   - Map the agent's JSON with a local decoding struct. `web/` must not
     import `internal/acpwire`. Reuse the decoding plan 1 added to
     `factoryChildProjection` if it is already on `main`, so that there is
     one reader.
3. **On reattach.** When the fleet reattaches a runtime, or a viewer
   reconnects, the first `session/status` read fills the list. Find where
   activity is first filled on reattach and do the same, so that a reloaded
   Studio shows children immediately.
4. **In the snapshot.** `Fleet.Snapshot` copies the list into
   `AgentStatus.Subagents`.

**Tests:**
- a scripted runtime's subagent update sets the list on the snapshot and
  emits exactly one delta;
- a second update with a changed headline replaces the list;
- a session that never reports children leaves the list nil;
- a reattached runtime whose `session/status` carries two children shows
  them without waiting for an update.

**Verify:**
- `go test ./web/bridge -run 'Subagent|Snapshot|FleetDelta' -count=1`;
- `go test ./web/bridge -run TestWebIsStdlibOnly -count=1`.

## Task 4: The Studio model follows them

**Goal:** the app's fleet store holds each agent's children and applies the
delta.

**Steps:**
1. **Hold and apply.** Where the fleet store applies the Floor PR's todo and
   route deltas (`app/lib/src/model/fleet_store.dart`), apply `subagents` the
   same way: replace the agent's list.
2. **Expose a summary.** Add a getter that summarises the list as counts:
   running, done, failed, and other, for any status the app does not know.
   An unknown status is never counted as done.

**Tests** (`app/test/model/fleet_store_test.dart`):
- a delta replaces the list;
- the counts are right;
- an unknown status is counted as other.

**Verify:**
- `cd app && flutter test test/model/fleet_store_test.dart`;
- `flutter analyze`.

## Final verification

- `gofmt -l web/bridge internal/acp` prints nothing.
- `go vet ./...` is clean.
- `go test ./internal/acp/... ./web/bridge/... -count=1` passes in full.
- `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -count=1`
  passes.
- `cd app && flutter analyze && flutter test` passes.
