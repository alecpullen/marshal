# Factory forges 4: live forge conformance

Factory: `key: factory-forges-4`, `needs: [factory-forges-2, factory-forges-3]`, `notAlongside: [ci-speed-1, ci-speed-2]`.

Plan 1's behaviour suite runs against real servers:
- current Gitea and Forgejo releases, in containers, in a CI job;
- a named live instance, by hand, before a rollout such as NearArc's.

- **Design:** [design.md](../design.md), F8.
- **Authored against:** `main` at `144ce73e5`.
- **Executed as:** one commit per task, `factory-forges-4: task N — <title>`.

Re-read every anchor below on `main` before starting: line numbers move. Plans
1–3 have merged before this one.

## Findings

1. **The suite** is in `web/bridge/factoryforgetest` (plan 1). It takes a
   factory forge, a way to drive the server behind it, and a repository. The
   recorded fakes run it in the default tests.
2. **The CI workflow** is `.github/workflows/go-checks.yml`. The ci-speed
   plans (draft PR #357) also change it, hence `notAlongside`.
3. **Official images.** Gitea and Forgejo both publish container images that
   start with an install-free configuration through environment variables.
   Both can create an admin user and a token from their command line inside
   the container.
4. **Driving the server.** The suite needs to push branches, set commit
   statuses and, for Actions logs, run a workflow. Statuses can be posted
   directly through the API (`POST …/statuses/{sha}`), so most behaviours
   need no runner. Job logs need a real Actions run, so they need a runner.

## Decisions

1. **The live driver.**
   - Behind a build tag, `forgelive`, a driver for the suite that works over
     a real instance.
   - It creates a scratch repository, pushes branches with git, posts
     commit statuses through the API, and deletes the repository afterwards.
   - It reads its URL, token, product and owner from environment variables,
     never from the developer's config.
2. **The CI job.** A job named "Forge conformance":
   - starts the current Gitea and Forgejo images as services;
   - creates an admin and a token in each;
   - runs the suite under `forgelive` against both.

   It runs on pushes to `main`, and on pull requests that change the forge
   code or the suite, or with the ci-speed selection if it exists. It is not
   one of the factory's required checks.
3. **Actions logs live.**
   - Running a workflow inside the CI job needs a runner registered with the
     service, which is heavy. The CI job therefore covers logs only where it
     can register `act_runner` (Gitea) or `forgejo-runner` (Forgejo) as a
     service.
   - If that cannot be made reliable in the job, the log behaviour runs only
     in the by-hand mode (Decision 4), and the job says so.
4. **By hand, against a named instance.** `scripts/forge-conformance.sh URL
   PRODUCT OWNER` runs the suite with a token from an environment variable
   the script names, in a scratch repository it creates and removes. It
   prints:
   - the probe's result;
   - each behaviour's outcome;
   - any operation the instance lacks.

   This is the check to run against NearArc's Forgejo before the rollout, and
   against the home Gitea before Marshal moves.

## Non-goals

- Making forge conformance a required check for factory pull requests.
- Pinning old releases. The job tracks current images, and a pinned matrix
  can follow if a regression shows.

## Contracts

- The `forgelive` build tag and its environment variables.
- `scripts/forge-conformance.sh`.
- The "Forge conformance" CI job.

## Tasks

1. **The live driver.** Implement Decision 1, and run it by hand against a
   local Gitea container.
2. **The CI job.** Implement Decision 2, and show a green run on the PR.
3. **Actions logs live.** Implement Decision 3 as far as it is reliable, and
   record which way it went.
4. **The script.** Implement Decision 4, with `shellcheck`. Run it against
   the home Gitea (`git.home.alecpullen.dev`, Gitea 1.26.4) with a scratch
   repository, and paste its report, with the token never shown, into the PR
   description.
5. **Documentation.** Write `docs/factory-forges/conformance.md` covering how
   to run the suite and how to read its report. Mark F8's live parts done in
   `docs/factory-forges/design.md`.

## Verification

The CI job's green run, task 4's report, `shellcheck`, and
`CGO_ENABLED=1 go test ./web/...` without the tag, which must not need a
server.

*Amended in execution:* the two live verification runs — the CI job's green
run on the pull request and task 4's report from the home Gitea — are the
pre-rollout gate the operator accepted, rather than runs this session can
make: a session is given no token for the named instance and does not push.
Both are written down with what passes in
`docs/factory-forges/conformance.md` ("The pre-rollout gate"). The ci-speed
selection exists in this tree (`scripts/ci/changes.sh`, the `changes` job);
the job keeps its own path scope instead of joining it, because the selector's
`go`/`app`/`all` answers would boot both container legs on every Go change
while a change to these docs or the by-hand script would select nothing.
