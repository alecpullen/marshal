# Factory shared build cache — implementation plan

**Goal:** a host can give its factory workers `GOFLAGS=-trimpath`, and this repository's tests pass with it.
**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key:** `factory-shared-build-cache`
**Needs:** none.
**Authored against:** `main` at `51f06942b`.

## Non-goals

- Clearing or limiting the cache, containerized workers, and per-project environment.
- A Studio control. The setting is served by the existing host settings route.

## Assumptions (verified at the base)

- `web/bridge/worker_tmp.go`: `workerTmpEnv(dir string) []string` returns the daemon's environment with `TMPDIR`
  and `GOTMPDIR` appended. The last value of a repeated name wins.
- `web/bridge/fleet.go`: `NewFleet`'s `f.newRuntime` sets `child.Env = workerTmpEnv(dir)` for a host agent with a
  `FactoryItemID`. This is the only call.
- `web/bridge/provider_slots.go` reads the settings from a fleet with `f.factory.store.HostSettings()`.
  `f.factory` is nil until `SetFactoryController` runs.
- `FactoryHostSettings` is in `web/bridge/contract/factory.go`. Its tags are pinned in
  `web/bridge/contract/factory_tags_test.go`. `web/bridge/factory_store.go` checks a settings document before it
  stores it, beside the `ReserveSlotsForPriority` check.
- `web/bridge/worker_tmp_test.go` has `TestFactoryWorkerChildGetsTempRoot`, `TestOrdinaryAgentChildKeepsEnv` and
  `workerTempEnvValue`.
- `runtime.Caller(0)` is used to find a source file in `internal/acp/service/imports_test.go`,
  `internal/acpclient/fleet_test.go`, `internal/acpclient/imports_test.go`,
  `internal/acpclient/methods_test.go`, `internal/acpclient/rpc/imports_test.go` (twice) and
  `internal/app/layering_test.go`, and nowhere else.

## Contracts

```go
// contract/factory.go — FactoryHostSettings gains, last:
//   WorkerEnv is the environment this host adds to its factory workers' host
//   processes. The values are stored as plain text: put no secret here.
WorkerEnv map[string]string `json:"workerEnv,omitempty"`

// web/bridge/worker_env.go
// factoryValidateWorkerEnv refuses a name that is not a plain variable name,
// a name the factory owns, and a value with a line break or a NUL.
func factoryValidateWorkerEnv(env map[string]string) error

// factoryWorkerEnv is the environment a factory worker's host process starts
// with: the daemon's, then the host's workerEnv in name order, then the
// worker's own temp root, which always wins.
func (f *Fleet) factoryWorkerEnv(dir string) []string
```

## Task 1: this repository's tests pass with `-trimpath`

**Goal:** the tests find their source files without `runtime.Caller`.

**Files:** the six test files listed in Assumptions.

**Steps:**

1. In each, replace the `runtime.Caller(0)` lookup and its failure check with `os.Getwd()`, and use that directory
   where the code used `filepath.Dir(thisFile)`. `go test` runs a package's tests in the package's own directory.
2. Remove imports that are no longer used. Change nothing the tests assert.

**Verify:** `go test ./internal/acp/service ./internal/acpclient/... ./internal/app -count=1` passes, and so does
the same command with `GOFLAGS=-trimpath` before it.

## Task 2: the setting

**Goal:** `workerEnv` is stored, checked and served.

**Files:** `web/bridge/contract/factory.go`, `web/bridge/contract/factory_tags_test.go`,
`web/bridge/worker_env.go` (new), `web/bridge/worker_env_test.go` (new), `web/bridge/factory_store.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps:**

1. Add the field and its pinned tag. Regenerate the Dart contract with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. Write `factoryValidateWorkerEnv`. A name matches `^[A-Za-z_][A-Za-z0-9_]*$`. The refused names are the ones in
   the spec's D3. The errors are `host settings worker env name %q is not a variable name`,
   `host settings worker env %q is set by the factory` and
   `host settings worker env %q has a line break in its value`. Check names in sorted order, so the same document
   always gives the same error.
3. Call it in `factory_store.go` after the `ReserveSlotsForPriority` check.

**Tests:**

- `TestWorkerEnvIsValidated`: accepts `GOFLAGS`; refuses each owned name, both owned prefixes, `A-B`, an empty name
  and a value with a line break.
- `TestWorkerEnvRoundTrips`: a stored document answers the same map, and one without it keeps its old bytes.

**Verify:** `go test ./web/bridge ./web/bridge/contract/... -run 'WorkerEnv|ContractJSONTags|DartContract' -count=1`
passes.

## Task 3: workers get it

**Goal:** a factory worker's host process starts with the host's variables.

**Files:** `web/bridge/worker_env.go`, `web/bridge/worker_env_test.go`, `web/bridge/fleet.go`, `docs/dev-loop.md`.

**Steps:**

1. Write `factoryWorkerEnv`. Start from `workerTmpEnv(dir)`, and insert the host's variables **before** the two temp
   variables, because the last value wins and a worker must keep its own temp root. With no controller, no store or
   unreadable settings, answer `workerTmpEnv(dir)` unchanged.
2. In `newRuntime`, replace the `workerTmpEnv(dir)` call with `f.factoryWorkerEnv(dir)`.
3. In `docs/dev-loop.md`, beside the paragraph on `GOTMPDIR`, describe `workerEnv`, the `-trimpath` example, the
   measurement in the spec, and that it applies to workers started after the change.

**Tests:**

- `TestFactoryWorkerChildGetsHostEnv`: with `GOFLAGS` set, the child has it and its own `TMPDIR`.
- `TestFactoryWorkerEnvWithoutSettings`: with no controller, the result equals `workerTmpEnv(dir)`.
- `TestOrdinaryAgentChildIgnoresWorkerEnv`: an agent with no factory item still has a nil environment.

**Verify:** `go test ./web/bridge -run 'WorkerEnv|WorkerChild|OrdinaryAgent' -count=1` passes.

## Final verification

```bash
gofmt -l internal web | (! grep .)
go vet ./...
go test ./web/bridge/... ./internal/acp/service ./internal/acpclient/... ./internal/app -count=1
```
