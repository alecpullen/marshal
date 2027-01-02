# Subscription usage 2: the bridge relays it

Factory: `key: subscription-usage-2`, `needs: [subscription-usage-1]`, `notAlongside: []`.

The bridge collects each provider's newest usage reading from its agents and
answers it at `GET /api/models/usage`, polling only while someone needs it.
The factory reads the same holdings in plan 4.

- **Design:** [design.md](../design.md), U4.
- **Authored against:** `main` at `91c3eb2d4`, plus plan 1.
- **Executed as:** one commit per task,
  `subscription-usage-2: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **Models routes.** `web/bridge/models.go` registers the models routes
   (around line 95): `GET /api/models`, the provider, routing and override
   writes, and `POST /api/models/probe`, which calls `config/probe_provider`
   on the control agent through `Fleet.controlCall`
   (`web/bridge/control.go:200`).
2. **Project children.** Each project runs its own `marshal acp --viewers`
   child (AGENTS.md). `Fleet.libraryCall` (`web/bridge/library.go:95`) is an
   example of a call made to a project's child rather than the control agent.
   A Codex response reading lives in the child whose session saw it (plan 1,
   Decision 3).
3. **Hosts.** `/api/hosts/<name>/…` forwards to each host's tunnel, so a host
   answers its own models routes.
4. **The boundary.** `web/` is standard library only and reaches the agent
   only over ACP. Wire types live in `web/bridge/contract`, and the Dart
   module is generated from them.

## Decisions

1. **A usage holder in the bridge** keeps the newest reading per provider
   name, with its age and the last error. Newest is by observed time.
2. **Where readings come from:** the control agent's `config/provider_usage`
   (which polls), and the same call to each running project child (which
   answer from their response readings and do not poll: pass a flag, or have
   the holder ask children only for response readings; choose the smaller
   change in plan 1's method and note it).
3. **When it asks:**
   - on `GET /api/models/usage`, when the holdings are older than a minute;
   - every minute while the factory has a worker turn running on a provider
     that has a reading or a polled reader (plan 4 uses this);
   - never more than once a minute per host, whoever asks.

   An idle daemon with no client asks nothing.
4. **`GET /api/models/usage`** answers the holdings: per provider, the
   reading (windows, balances, plan, observed time, source), its age in
   seconds, and the last error if the newest attempt failed. A provider with
   no reading is absent.
5. **The holder has a read method for the factory:** the newest reading for
   a provider, and whether it is fresh (under ten minutes old).

## Non-goals

- Any Studio change (plan 3).
- Any factory change (plan 4).
- Persisting readings across a bridge restart. The first ask after a restart
  refills them.

## Contracts

- `web/bridge/contract` gains the usage types, mirroring plan 1's answer: a
  provider usage list, each entry with its reading, age and error.
- `GET /api/models/usage` answers that list.
- `app/lib/src/client/contract.g.dart` is regenerated, and the client gains
  `providerUsage()`.

## Tasks

### Task 1: Contract and route

1. Add the contract types and a fixture both languages round-trip
   (`test/contract/`).
2. Add the holder (Decisions 1, 4 and 5) and `GET /api/models/usage`.
3. Regenerate the Dart contract; add `providerUsage()` to
   `app/lib/src/client/bridge_client.dart`.
4. Tests:
   - the route answers the control agent's readings;
   - a second request inside a minute makes no agent call;
   - an agent without the method answers an empty list, not an error;
   - a failing call keeps the last good reading and reports the error;
   - the client's path test.

**Verify.** `go test ./web/bridge/... -run 'TestModels|TestContract|TestDartContract' -count=1` and `cd app && flutter test test/client`

### Task 2: Merge across project children

1. The holder also asks each running project child (Decision 2) and keeps
   the newest per provider.
2. Tests: a Codex reading from a child and an Ollama reading from the control
   agent both appear; of two readings for one provider, the newer wins; a
   stopped child is not called.

**Verify.** `go test ./web/bridge/... -run TestModelsUsage -count=1`

### Task 3: Ask while the factory needs it

1. Expose the holder's refresh and read methods (Decisions 3 and 5) for the
   factory, without changing the factory yet.
2. Tests: a refresh inside a minute of the last does nothing; a reading
   older than ten minutes is reported as not fresh.

**Verify.** `go test ./web/bridge/... -count=1`

## Verification

1. `go vet ./web/... && go test ./web/bridge/... -count=1`
2. `TestWebIsStdlibOnly` passes.
3. `cd app && flutter analyze && flutter test test/client`
4. Revert each alone and watch a named test fail: the once-a-minute rule; the
   newest-wins merge; keeping the last good reading on error.
