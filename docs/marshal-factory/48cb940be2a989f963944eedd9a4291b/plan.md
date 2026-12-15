# Factory forges 1: a forge-neutral factory

Factory: `key: factory-forges-1`, `needs: []`, `notAlongside: []`.

The factory decides what a repository can do from what its forge implements,
not from the forge's name. A pull request's identity is the forge's own id,
and one behaviour suite states what every factory forge must do. GitHub
behaves exactly as before.

- **Design:** [design.md](../design.md), F1 and F8.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task, `factory-forges-1: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.

## Findings

1. **The preflight.** `factoryAPI.preflight` (`web/bridge/factory_http.go`,
   around lines 707–785):
   - refuses `repo.Forge != "github"` with "GitHub repository required";
   - refuses a failed `forgeFor` with "GitHub credential unavailable";
   - refuses a forge that is not a `FactoryForge` with "GitHub factory
     lifecycle unsupported".
2. **The completion batch.** `factory_completion_batch.go:123` requires
   `pr.NodeID` and de-duplicates on it. `FactoryPRMergeRequest` carries
   `NodeID`. `FactoryPR` (`web/bridge/contract/factory.go:252`) has `NodeID`
   too, filled from GitHub's `node_id`.
3. **Expected checks.** Both validators (`factory_defaults.go:518`,
   `factory_store.go:690`) accept a `check_run` with a GitHub App id and a
   `commit_status` without one. That stays.
4. **The optional interfaces** in `web/bridge/factory_forge.go` each have a
   `…For` helper that returns a typed "unsupported" error.
5. **No shared forge test.** Each forge's tests are its own. There is no
   statement of what a factory forge must do that a second forge could be held
   to.

## Decisions

1. **A capability report.** A factory forge may implement an optional
   `FactoryForgeCapabilities` that returns, for a repository and credential,
   the operations it supports and, for any that it lacks, why.
   - The operations: observe CI, CI logs, find, read, draft, description,
     retarget, delete branch, merge, merge with head guard.
   - GitHub reports all of them.
   - A forge without the report is judged by the interfaces it implements.
2. **The preflight asks, not names.**
   - A repository is accepted when its forge supports the required set:
     observe CI, find, read, draft, and merge with head guard.
   - Refusals name the forge kind and the missing operation, for example
     "gitea: merge with head guard unsupported".
   - A credential that cannot be resolved is "<forge> credential
     unavailable".
3. **The forge's own id.**
   - `FactoryPR` gains `ForgeID`, the forge's stable id for the pull
     request. GitHub fills it with the node id and keeps `NodeID` for its own
     GraphQL calls.
   - The completion batch requires and de-duplicates on `ForgeID`.
   - A journal written before this change, which has only `NodeID`, reads it
     as `ForgeID`.
4. **The behaviour suite.** `web/bridge/factoryforgetest` is a test-only
   package (standard library only) with one suite that takes a factory forge,
   a way to drive the server behind it, and a repository. The behaviours:
   - a pull request found by head and base;
   - draft set and cleared, read back;
   - CI evidence complete, newest report per check, never complete when
     truncated;
   - failed checks carry a log or say why not;
   - mergeability "clean", "conflicting" or "unknown";
   - retarget;
   - merge refused on a moved head;
   - an ambiguous merge reported as uncertain;
   - pagination cycles refused;
   - unsupported operations refused, never simulated.

   GitHub's existing fake runs the suite in this plan.
5. **Wording.** Every user-facing factory string that says GitHub where it
   means the forge says the forge, by kind. Strings about GitHub itself stay.

## Non-goals

- Any new forge. Plans 2 and 3 add them.
- The Studio, which is plan 5, apart from regenerated contract types.

## Contracts

- `FactoryForgeCapabilities` and its operation names.
- `contract.FactoryPR.ForgeID` (string). Regenerate the Dart contract with
  `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent
  -update`.
- The `factoryforgetest` package's suite entry point.

## Tasks

1. **Capabilities.** Implement Decision 1, with GitHub's report.
   - Test: `TestGitHubReportsEveryFactoryCapability`.
2. **The preflight.** Implement Decision 2.
   - Tests: `TestPreflightAcceptsAForgeWithTheRequiredSet`,
     `TestPreflightRefusalNamesTheForgeAndTheMissingOperation`,
     `TestPreflightStillRefusesAForgeWithoutAFactoryLifecycle`.
3. **`ForgeID`.** Implement Decision 3, including the journal read.
   - Tests: `TestCompletionBatchDeduplicatesOnForgeID`,
     `TestOldJournalNodeIDReadsAsForgeID`.
4. **The behaviour suite.** Implement Decision 4, and run it over GitHub's
   fake. Any behaviour the GitHub forge fails is a finding: fix it in this
   task, or record it in the suite as a known gap with its reason.
5. **Wording.** Implement Decision 5.
6. **Documentation.** Update `docs/studio-fleet-factory/README.md` where it
   says the factory is GitHub-only, and mark F1 and F8 done in
   `docs/factory-forges/design.md`.

## Verification

`CGO_ENABLED=1 go test ./web/...`, `go vet ./web/...`, `gofmt -l web`,
`TestWebIsStdlibOnly`, the Dart contract currency test, and
`cd app && flutter test` for the regenerated contract.
