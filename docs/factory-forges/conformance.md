# Live forge conformance

How the one behaviour suite every factory forge must pass is held against real
Gitea and Forgejo servers, in CI and by hand. This is plan 4 of
[the factory forges design](design.md); F8 is the decision, and
`web/bridge/factoryforgetest` is the suite.

## Three settings, one suite

A factory forge is not trusted because of its name: the factory asks what a
repository's forge can do, and refuses what a lifecycle needs and the forge
lacks (design F1). What remains is behaviour, and there is exactly one statement
of it, in `web/bridge/factoryforgetest`. It is run in three places:

| Setting | What is behind the forge | How it runs |
| --- | --- | --- |
| Ordinary tests | A recorded fake per forge | `go test ./web/...` — no server, no container, no network |
| CI job | Real Gitea and Forgejo containers | The **Forge conformance** job in `.github/workflows/go-checks.yml` |
| By hand | A named instance | `scripts/forge-conformance.sh URL PRODUCT OWNER` |

The suite speaks no forge's wire format. It takes a forge, a way to drive the
server behind it (the `Server` interface), and the repository, so the behaviours
are written once. The live driver is the same `Server` implemented over a real
instance, behind the `forgelive` build tag.

## Running it by hand

```sh
export MARSHAL_FORGE_LIVE_TOKEN=...          # a token that can create and delete a repository
scripts/forge-conformance.sh https://git.home.example gitea alice
```

```
scripts/forge-conformance.sh [--workflow] [--token-env NAME] [--insecure] URL PRODUCT OWNER

  URL      the instance's web address, e.g. https://git.home.example
  PRODUCT  gitea or forgejo
  OWNER    the user or organisation the scratch repository is made in
```

- The token is read from `MARSHAL_FORGE_LIVE_TOKEN`, or from the variable
  `--token-env` names. It is never printed, never passed on a command line, and
  never written to a file by the script or the suite; in CI the job hands it to
  the suite through the runner's own environment file, masked first. The suite
  resolves it from the environment through the same credential store a run does,
  so it exists in the process only.
- The run makes its own scratch repository
  (`<owner>/marshal-forge-conformance-<hex>`), pushes to it, posts commit
  statuses to it, and **removes it at the end — pass or fail**. Nothing else on
  the instance is touched.
- `--insecure` accepts the instance's own certificate chain (a self-signed
  host). It never weakens the token check: the token still has to work.
- `--workflow` also checks that a failed commit status carries the log of the
  Actions job behind it. It pays off only where the probe reports the `CI logs`
  operation (the instance's API description carries the job-log read) and a
  runner is registered with the instance; where the description lacks it — as
  Forgejo 13's does — the check reports itself not covered with that reason
  rather than failing, and the run still exits 0. It is off by default and the
  report says so when it is off.
- The run needs `go` and `git` on PATH; confirming a conflict uses
  `git merge-tree --write-tree`, so git must be 2.38 or newer.

Exit status: `0` every behaviour this instance can be given held, `1` at least
one failed, `2` the run could not be made (bad arguments, no token, no
`go`/`git`, or a suite that never started).

This is the check to run against NearArc's Forgejo before that rollout, and
against the home Gitea before Marshal's own development moves. Take the
`PRODUCT` from what the instance reports, not from what it is called: the probe
line in the report names the product and version it read.

### What the home instance answers

`git.home.alecpullen.dev` is the instance this plan names, and these are the
answers a run against it should see. All three are read-only and need no token,
so they can be checked before a token exists:

| Question | Its answer |
| --- | --- |
| `GET /api/v1/version` | `28.4.0` |
| `GET /api/forgejo/v1/version` | `404` — so it is Gitea: declare it `gitea` |
| its published API description has `…/actions/jobs/{job_id}/logs` | yes |

The version is worth reading twice: the design was authored against Gitea
1.26.4 and records that, but the instance tracks current release and reports
`28.4.0`. This is why the probe line is the authority and a declared version is
not — the same reason a customized Forgejo is met by probing it (F7) rather than
by an allowlist. Because the job-log read is present, F2's best evidence is
available there, so `--workflow` is worth asking for on this instance once a
runner is registered; until there is one the run reports the log behaviour as
not covered.

## Reading the report

```
forge conformance: https://git.home.example (gitea), owner alice
scratch repository: made and removed by the run
  live instance: https://git.home.example, declared gitea
  scratch repository: alice/marshal-forge-conformance-4cf72be0 (removed when the run ends)
  probe: product "gitea", version "1.26.4", read from description
  operations the instance has: observe CI, CI logs, find, read, draft, description, retarget, delete branch, merge, merge with head guard
  operations the instance lacks: none
  behaviours a live server cannot be given: never calls truncated evidence complete (...); ...
  Actions job logs: not covered, no runner was promised (MARSHAL_FORGE_LIVE_WORKFLOW is not 1)

behaviour outcomes:
  PASS finds a pull request by head and base
  PASS sets a draft and clears it again
  ...
  SKIP never calls truncated evidence complete
       why: a live instance serves every report it holds, so it cannot claim more than it serves
  ...

behaviours: 11 passed, 0 failed, 4 unarranged

forge conformance: every behaviour this instance can be given held.
```

- **The probe lines** are what the instance said about itself: the product it
  reports, its version, how the answer was reached (`description` — its published
  API description — or `endpoints`, when it serves none and the read-only
  endpoints answered), which factory operations it has, and which it **lacks**.
  That last line is the one that matters for a customized instance: an operation
  the factory needs and the instance does not have is a refusal a person should
  hear before a rollout, not during one. The version sample above (`1.26.4`) is
  what the first container run reported; a current Gitea container and the home
  instance answer `28.4.0` (see above), and the probe line of any run is the
  authority for what actually ran.
- **`PASS`** is a behaviour the forge showed on this instance. **`FAIL`** is a
  behaviour it did not; the run prints the reason under `failures:` and exits 1.
- **`SKIP`** is a state a real server cannot be given, with the reason indented
  under it. It is not a pass and not a failure: see below.
- **`behaviours:`** counts the outcome lines above, so the summary cannot say
  anything the table does not. It counts rows rather than named behaviours: a
  behaviour with states of its own (`reports mergeability`) has its own row and
  one row per state it was given, so eleven passing rows there are nine passing
  behaviours.

## What a live server cannot be given

A recorded fake can hold any state. A real server cannot be made to hold four,
so the live driver declares them (`Unarranged` in the suite) and the suite skips
those behaviours with the reason, rather than failing a forge that was never
given the state to show:

- **truncated evidence** — a live instance serves every report it holds, so it
  cannot claim more than it serves;
- **a pagination cycle** — a live instance does not point a page list back at one
  it already served;
- **an ambiguous merge** — a live instance answers a merge, so its answer cannot
  be lost on the way;
- **an uncomputed mergeability** — a live instance computes mergeability before
  the read that follows a push, so the window where it has not is not
  arrangeable.

Everything else the suite asks for is arranged for real: branches are pushed
with git, pull requests are opened, drafts are set and read back, commit
statuses are posted, a conflict is arranged on both sides and confirmed by a
trial merge, and a merge is attempted at a head that moved.

## In CI

The **Forge conformance** job runs the suite against a current Gitea and a
current Forgejo, one matrix leg each:

- The images are `gitea/gitea:latest` and `codeberg.org/forgejo/forgejo:13`.
  Gitea publishes a moving `latest`; Forgejo does not, so its current major is
  named and that one line moves when Forgejo cuts a new one. The probe line in
  the job's log says which version actually ran.
- Each instance starts install-free (installed, registration off, Actions on),
  and an admin and a token are made from inside the container. The token is
  masked with `::add-mask::` and written to the job's environment through the
  runner's own environment file; the job writes no file of its own.
- The job runs on every push to `main`, and on a pull request that changes the
  bridge's forge code, this suite, this workflow, these docs
  (`docs/factory-forges/`) or the by-hand script — or one carrying the
  `forge-conformance` label. It does not join the repository's ci-speed
  selection (`scripts/ci/changes.sh`, the `changes` job): that selector's
  answers (`go`, `app`, `all`) are per whole-suite and per app, so `go` would
  boot both container legs on every Go pull request and a change to these docs
  or the script would select nothing; the scope step is the narrower selector.
  It does not run from the release workflow's `workflow_call`, so a container
  flake cannot turn a release red. It is **not a required check**: a forge
  change is not blocked on a container, but the job is where an instance-shaped
  change shows up first.
- A pull request that changes none of those stands the job down, which is a
  green job that ran nothing: read its log rather than its colour.

### Actions job logs

A job log needs a real Actions run, and a run needs a runner registered with the
instance. The job registers one best-effort (`gitea/act_runner` for Gitea,
`forgejo-runner` for Forgejo) and, when a runner appears within 150 seconds, the
log check runs; when it does not, the step fails without failing the job and
`TestLiveForgeJobLogs` reports itself uncovered. A runner alone is not enough:
the instance's API has to offer the job-log read too. Where its published
description carries none — Forgejo 13's does not — the driver skips the log
behaviour with that reason (the instance-shaped limitation F2's fallback is for),
the leg stays green, and the step summary records it as not covered. This is
decision 3's fallback: the log behaviour is covered where a runner is reliable
and the instance offers the read, and the run says which way it went instead of
quietly leaving it out.

The two runners are not interchangeable, and the matrix carries a field for
each difference rather than hiding it in a conditional:

| | Gitea (`act_runner`) | Forgejo (`forgejo-runner` 13) |
| --- | --- | --- |
| registration token | `POST /api/v1/admin/actions/runners/registration-token` | `GET /api/v1/admin/runners/registration-token` — the path moved off `actions`, and a POST answers 405 |
| registering | from `GITEA_RUNNER_*` variables alone, then daemonises | reads no registration from the environment: `register --no-interactive …` then `daemon` |
| "is it up?" | `GET /api/v1/admin/actions/runners` lists it with an `id` | no such admin list exists (404); the runner's own log line plus a live container is the answer |

Forgejo's runner image is tagged by major (`13`, `13.3.0`) like its server image,
never `latest` — a `latest` reference there fails the pull before anything runs.

The label has to be given where the runner keeps it. `forgejo-runner register
--labels ubuntu-latest:docker://node:20-bookworm` writes it into `/data/.runner`,
which the daemon then declares — so the label survives the `register`/`daemon`
split, and a runner started without it queues the suite's `runs-on:
ubuntu-latest` job forever rather than failing.

What the suite always covers, runner or not: a failed commit status carries the
status's own evidence — its description and its link — which is the degradation
F2 asks for on an instance whose Actions API is absent.

Both ways have now been run. With no runner, the log check reports itself
uncovered and names the runner route. With a registered `act_runner` against a
Gitea container, it reports **covered**: the failed check `conformance / build
(push)` carried 3754 bytes of the job's own log, including the line the workflow
prints. A runner needs three things to get there, which is what the job sets up:

- the registration token from
  `POST /api/v1/admin/actions/runners/registration-token`;
- the label the workflow's `runs-on` asks for — `GITEA_RUNNER_LABELS` is honoured
  only when the runner writes its own config, so a pre-written config file wins
  over it;
- a Docker API to start job containers. A runner pointed at a socket that is not
  Docker's own (`/var/run/docker.sock`) must set `container.docker_host: "-"`,
  or it tries to bind its socket into every job container and the job fails at
  container creation — with a log that arrives correctly and holds no step
  output at all.

## The pre-rollout gate

Two of this plan's verification runs cannot happen where the code is written:
they need a token that a session is not given, and a push that publishes the
job. Both are therefore gated here, as steps a person runs before a rollout —
Marshal's move to the home Gitea, or NearArc's Forgejo going live. Neither is a
required check, and neither blocks a pull request.

| Run | How | Passes when |
| --- | --- | --- |
| the named instance, by hand | `MARSHAL_FORGE_LIVE_TOKEN=… scripts/forge-conformance.sh <url> <product> <owner>` | exit `0`, `11 passed, 0 failed`, and the probe line naming the product and version that instance actually reported |
| the job, in CI | the first push that carries it: `Forge conformance (gitea)` and `(forgejo)` | both legs green, and the step summary saying whether the Actions job-log check was covered — read it, not the job's colour |

For the home Gitea the probe line to expect is `product "gitea", version
"28.4.0"` (see above), with `--workflow` worth asking for once a runner is
registered: its API description carries the job-log read, so F2's best evidence
is available there rather than the status-description fallback.

The by-hand report is pasted into the rollout's record with the token never
shown. A run that fails is a finding, not a formality: the suite already changed
the forge once (see the delete below), and a `failed` behaviour or a `SKIP` with
no reason is the same kind of evidence.

## Findings from the first live runs

Live runs are for finding things. These came out of the first ones (Gitea
1.26.4 and Forgejo 13.0.5, in containers):

- **Forgejo answers the delete of a branch it no longer holds with a 500**, where
  Gitea answers 404. The suite requires a branch that is already gone to read as
  gone, so `DeleteFactoryBranch` now settles a refused delete by reading the
  branch back: absent is done, and a branch still there is the instance's error.
  Covered by `TestGiteaBranchDeleteSettlesARefusedDeleteByReadingTheBranch`.
- **Forgejo 13's API description carries no Actions job-log read**, so the forge
  reports `CI logs` as an operation that instance lacks and a failed status
  carries the status's description and link. That is exactly what the capability
  probe exists to say, and what a repair reads on such an instance.

## The environment contract

A live run names its instance entirely in the environment; nothing is read from
a developer's config, the daemon or the credential store.

| Variable | Needed | What it is |
| --- | --- | --- |
| `MARSHAL_FORGE_LIVE_URL` | yes | The instance's web address, e.g. `https://git.home.example` or `http://127.0.0.1:3300` |
| `MARSHAL_FORGE_LIVE_TOKEN` | yes | A token that can create and delete a repository in the owner and push to it. The script reads it from here unless `--token-env` names another |
| `MARSHAL_FORGE_LIVE_PRODUCT` | yes | `gitea` or `forgejo` — the kind the suite holds the instance to |
| `MARSHAL_FORGE_LIVE_OWNER` | no | The user or organisation the scratch repository is made in; empty means the token's own user |
| `MARSHAL_FORGE_LIVE_INSECURE` | no | `1` accepts the instance's own certificate chain |
| `MARSHAL_FORGE_LIVE_WORKFLOW` | no | `1` runs the Actions job-log check; needs a registered runner |

Running the suite directly, which is what the script does:

```sh
MARSHAL_FORGE_LIVE_URL=https://git.home.example \
MARSHAL_FORGE_LIVE_PRODUCT=gitea \
MARSHAL_FORGE_LIVE_OWNER=alice \
MARSHAL_FORGE_LIVE_TOKEN=... \
  go test -tags forgelive ./web/bridge -run TestLiveForgeConformance -v -count=1
```

`CGO_ENABLED=1 go test ./web/...` without the tag needs no server: the live side
is behind the build tag, and the ordinary suite runs the recorded fakes.
