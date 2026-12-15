# Factory forges 3: the Forgejo factory forge

Factory: `key: factory-forges-3`, `needs: [factory-forges-2]`, `notAlongside: []`.

`forgejo` becomes a forge kind of its own. It shares the Gitea family's code
where the APIs agree. A probe of the instance decides which optional
operations exist, so a customized Forgejo is met by what its API actually
offers.

- **Design:** [design.md](../design.md), F6 and F7.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task, `factory-forges-3: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move.
Plans 1 and 2 have merged before this one.

## Findings

1. **Forge kinds.** `Repo.Forge` is `github` or `gitea`
   (`web/bridge/workspace.go`, `web/bridge/contract/connections.go`).
   `ForgeFor` (`web/bridge/forge.go:179`), `discovery_forge.go` and
   `preview_environment_forge.go` each switch on it. The `gitea` comment says
   it also serves Forgejo.
2. **Telling Forgejo apart.** Forgejo answers `GET /api/forgejo/v1/version`,
   and Gitea answers 404 there, as the user's Gitea 1.26.4 does. Both answer
   `GET /api/v1/version`, and both publish `swagger.v1.json`.
3. **Divergence.** Forgejo forked from Gitea and has diverged since, most of
   all in Actions: which run and job listings exist, and whether job logs are
   served over the API. Pull requests, statuses and merges keep the shared
   shape.
4. **The target instance.** NearArc's Forgejo is customized, and its version
   and changes are unknown here. Nothing in this plan may assume them.

## Decisions

1. **The kind.**
   - `forgejo` is accepted wherever `gitea` is: registration, `ForgeFor`,
     discovery and preview environments.
   - Both share one Gitea-family implementation, parameterised by the probe
     in Decision 2.
   - The `gitea` comment no longer claims Forgejo.
2. **The probe (F7).**
   - At registration, on edit, and at each factory preflight (cached for ten
     minutes per repository), read the version endpoints and the API
     description.
   - Record the product (Gitea or Forgejo), its version, and which optional
     operations its description offers:
     - Actions runs by head;
     - a run's jobs;
     - job logs;
     - base retarget;
     - branch delete;
     - merge with `head_commit_id`.
   - **The capability report** from plan 1 is the probe's result.
   - **Deciding by description, not version:** a version number is shown, but
     what the description offers decides.
   - **An instance that serves no description** is probed by trying the
     read-only endpoints. An endpoint that answers is present, and a 404
     means absent.
3. **A mismatch.** A repository declared `gitea` whose server is Forgejo, or
   the reverse, keeps working for every operation the probe finds. The
   preflight's report then carries a notice telling the person which kind to
   declare.
4. **Forgejo Actions.**
   - Where runs, jobs and logs are present, failed statuses carry job logs
     as on Gitea.
   - Where only some are present, use what is there. For example, a job's
     page link without its log.
   - Where none are, behave as Gitea without Actions: the description and
     link, and the log said to be unavailable.
   - Endpoints whose shape differs from Gitea's get their own small readers
     in the Forgejo part. The shared code never guesses at a field.
5. **Required operations still decide.** A probed instance that lacks a
   required operation, such as a merge with head guard, is refused at
   preflight, naming it, exactly as plan 1 refuses any forge.

## Non-goals

- Supporting a Forgejo customization by name. The probe meets what the API
  offers.
- Forgejo federation features.

## Contracts

- `forgejo` as a `Repo.Forge` value, in the wire contract and the Dart
  contract.
- The probe's recorded result on the repository: product, version and
  operations, read-only on the wire.
- A recorded Forgejo fake under `web/bridge/testdata/forgejo/`, built from a
  current Forgejo release's published API description.

## Tasks

1. **The kind.** Implement Decision 1 everywhere `Repo.Forge` is switched on.
   - Tests: `TestForgejoIsAcceptedWhereverGiteaIs`, and the existing Gitea
     tests unchanged.
2. **The probe.** Implement Decision 2, with its cache.
   - Tests: `TestProbeReadsCapabilitiesFromTheDescription`,
     `TestProbeWithoutADescriptionTriesReadOnlyEndpoints`,
     `TestProbeTellsForgejoFromGitea`.
3. **The mismatch notice.** Implement Decision 3.
   - Test: `TestGiteaDeclaredForgejoServerWorksAndSaysSo`.
4. **Forgejo Actions.** Implement Decision 4, against the Forgejo fake, with
   the partial cases.
   - Tests: `TestForgejoFailedStatusCarriesItsJobLog`,
     `TestForgejoWithoutJobLogsLinksTheJob`,
     `TestForgejoWithoutActionsSaysTheLogIsUnavailable`.
5. **The behaviour suite.** Run plan 1's suite against the Forgejo fake in
   three configurations: full Actions, partial, and none.
6. **Documentation.** Describe the probe and its notice in
   `docs/factory-forges/design.md`, marking F6 and F7 done. Add a short "what
   a forge must offer" list to `docs/studio-fleet-factory/README.md`, for
   whoever connects an instance such as NearArc's.

## Verification

`CGO_ENABLED=1 go test ./web/...`, `go vet ./web/...`, `gofmt -l web`,
`TestWebIsStdlibOnly`, the Dart contract currency test, and
`cd app && flutter test`.
