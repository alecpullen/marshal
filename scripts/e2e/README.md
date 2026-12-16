# Marshal web-bridge end-to-end suite

Drives the live bridge over HTTP the way the SPA does, across every route
group, and reports defects with the request that produced them. Standard
library only, so it runs anywhere the bridge does.

```bash
python3 scripts/e2e/run_e2e.py \
    --base unix:/run/user/1000/marshal/daemon/web.sock \
    --project /tmp/w5proj --project2 /tmp/w5proj2 \
    --repo w5forge --workspace w5prev --provider ollama-cloud-2
```

`--base` names the daemon's web listener: `unix:/path/web.sock` dials that
socket, and `http://127.0.0.1:PORT` (the `[daemon] web_listen` a loopback
address gives) is plain HTTP. The listener asks for no credential, so the
suite sends none; the routes that belong to the daemon's own socket — project
attach, pin, restart, hosts report, enrollment — answer 404 there, and one
group H check pins that.

Every flag also reads an `E2E_*` environment variable (`E2E_BASE`,
`E2E_PROJECT`, …). `--groups` selects a subset, e.g. `ABH`; `--json
report.json` writes a machine-readable report; `-v` prints each check as it
runs. The exit code is non-zero when any check fails.

## Groups

| Group | Covers |
|---|---|
| A sessions | config, projects, session create/list/load/delete, prompt, cancel, steer, mode, stack, nodes, roster, last-request, step-diffs |
| B agents | spawn, list, diff, files, file, commit-draft, gate, verify, patch, merge, discard, exit |
| C terminal | terminal open/input/resize/release/close, events, preview port policy and origin |
| D ops | recipes, schedules, notifications, status links, library, models, budgets, usage, watches, prompts, and the opt-in factory acceptance criteria pilot |
| E workspaces | templates, drafts, patches, publish, builds, diff, pool, CA rotation, test shell |
| F secrets | secrets, credentials, network view, egress decisions |
| G forge | repos, issues, review drafts, CI history, webhook secrets |
| H errors | socket-only routes, malformed and oversize bodies, unknown routes, traversal, SSE, MCP, clients, pending |
| I studio shell | the Studio directory the daemon names, the shell it serves from it, its bootstrap and cache policy, client-route fallback, and that the engine is not fetched from a CDN |
| J remote operator | the two-daemon deployment Plan 7 needs: a home daemon and an execution host's daemon over a real SSH forward, the published origin behind an authenticating proxy, previews on their own proxied origin, two independent contexts, a parked approval that settles once, and a worker restart that keeps its identity |

## Group J — the remote-operator deployment

Group J does not use `--base`. It boots its own deployment, because the
acceptance journey is about *which* daemon answers:

```bash
CGO_ENABLED=1 go build ./cmd/marshal ./cmd/webbridge
cd app && flutter build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output ../share/marshal/studio && cd ..
python3 scripts/e2e/run_e2e.py --groups J --remote-operator -v
```

`--remote-operator` makes `remote_operator_fixture.py` build a fresh tree
under the system temp directory and, in it:

1. **two real daemons** — the `webbridge` binary twice, each with its own
   `HOME`, config, data, state, cache and project directories, its own unix
   socket and its own preview listener. One is the home daemon (the Web
   listener, the Studio, the fleet) and one is the execution host;
2. **a real SSH path** — a disposable `sshd` on a free loopback port with a
   throwaway host and client key, reached through the fixture's own `ssh`
   wrapper and `~/.ssh/config`, which is the pattern
   `internal/tunnels/sshd_linux_test.go` already uses. The home daemon starts
   the production tunnel helper (`--tunnels` → `marshal daemon tunnels`), so
   the forward, readiness probe and host report are the shipped ones. The
   *remote* `marshal daemon status --json` is a fixture script naming the
   worker daemon's socket and preview address — the same substitution the Go
   fixture records — because the worker was started with an explicit socket;
3. **two authenticated proxied origins** — stdlib reverse proxies in front of
   the Studio listener and the preview listener. Each requires a cookie or
   header credential and answers 401 (with `WWW-Authenticate`) without it, and
   each appends every request to its own marker file;
4. **two independent contexts** — A and B, each a sign-in on the published
   origin with its own credential and no shared client state;
5. **two per-host marker files** — each host's project carries `marker.txt`
   with its own name, and each host's staged Studio index carries a host
   comment. Before any check runs, `verify_origins()` refuses the deployment
   unless the published origin answers with the home daemon's instance ID, the
   worker's API through the tunnel answers with the worker's, each project
   marker is its own, the preview origin is a different listener, and each
   proxy's marker file grew. A check therefore cannot pass against the wrong
   daemon.

Every process is started in its own process group, and `stop()` ends the
group — the tunnel helper, its `ssh` masters and any agent child with it,
then sshd, then the tree — in a `finally` block, so failed assertions tear
down too. `--keep-fixture` leaves the tree and prints its path for triage;
nothing reads or writes the developer's `~/.config/marshal`, `fleet.toml`,
trust store or running daemon, and no port outside the fixture's own loopback
listeners is used.

### What the group can prove over HTTP, and what it cannot

The suite is standard-library HTTP, so group J asserts API answers, served
documents and assets, and files the fixture's processes write. It proves that
the published origin is the home daemon's Studio and that the worker's API
answers through the real tunnel; that both hosts report their own checkout;
that socket-only routes stay off the forward; that a parked approval settles
exactly once and a duplicate decision does not execute the turn again; that a
fresh context finds the same durable work; that the daemon reports the
published preview origin, refuses an undeclared preview port, and that the
preview origin requires a credential; and that a restarted worker keeps its
identity through the tunnel.

It cannot prove anything a browser or device rendered. A Flutter tap, the
Needs-you card, a 390- vs 1440-pixel layout, a bookmark surviving cleared
storage, a lock-screen notification and a real phone's sign-in through a real
proxy all need a browser engine or hardware this suite does not drive. The
`docs/remote-studio/acceptance/` report records those as unobserved, with
what would prove each one.

### Skipping, and why CI must not skip

A missing `ssh`/`sshd`/`ssh-keygen`, a root account (the fixture's sshd is
unprivileged), or a missing Studio build raises `FixtureUnavailable` with the
reason, and every group J check skips naming it — a default run without
`--remote-operator` skips them all, so a green `AB…I` run does not mean J
passed. The CI job passes `--require-fixtures`, which turns an unavailable or
broken fixture into exit code 2, so the job provisions what it needs
(`openssh-server`, the two binaries, the Studio build) or fails loudly.


## Writing a check

A check is a function that exercises one behaviour and records a verdict.
Raise `Skip` when a precondition the environment lacks makes the check
meaningless; raise `Failure` (or use the `expect*` helpers) to record a
defect. The harness keeps going after a failure and prints every defect
with the request that produced it.

```python
def register(s: Suite) -> None:
    s.area("Z example")

    def my_check(c: Ctx) -> None:
        r = c.client.get("/api/thing")
        body = s.expect_ok(r, request="GET /api/thing")
        s.expect_keys(body, ["id"], request="GET /api/thing")

    s.check("thing round trip", my_check)
```

State passes between checks through `c.set(key, value)` / `c.get(key)`.

## Factory acceptance criteria pilot (opt-in)

Group D carries one opt-in, read-only smoke check for the Factory acceptance
criteria pilot (`factory_criteria_pilot.py`). It is off unless
`E2E_FACTORY_CRITERIA_PILOT=1` is set, so an ordinary run skips it and the
suite does not depend on a pilot fixture. It sends no mutation, needs no live
credentials and calls no model. It reads `GET /api/factory/items` and checks
that every reported criterion evidence record names its criterion, candidate head
and tree, approval revision, profile digest and case, carries a recorded
verifier identity and keeps only safe artifact references; that an item with a
current failed required criterion is never `ready`; and, where Plan 2's
`GET /api/factory/items/{id}/usage` answers, that its requests and timing
totals are readable beside the recorded evidence. With no criteria evidence in
the environment it skips, telling you to start the pilot in observe mode and
retry. The isolated Go pilot in `web/bridge/factory_criteria_restart_pilot_test.go`
(`TestFactoryCriteriaRestartPilot`) is the offline half: it proves a queued
dependent stays blocked across a restart and becomes eligible after its
predecessor's readiness, including the incorrect-fixture negative control. See
`docs/factory-verification/acceptance-pilot.md`.

## Notes

- Mutations write to the bridge's own state directory and its isolated
  config, never the operator's real config. Point `--state-dir` at a
  throwaway location if you are unsure.
- Checks that spawn agents consume concurrency slots. The suite discards
  what it creates, but a crashed run can leave agents behind; discard them
  before re-running if the pool fills.
- A group that needs a precondition the environment lacks skips its
  checks rather than failing, so a green run on a partial environment is
  not the same as a green run on a full one. Read the skip list.
- The daemon under test needs its Studio files. Without them group I does not
  skip, it fails: `/api/daemon` reports a listener but no `studioDir`, and `/`
  answers the page naming the directories it looked in rather than the Studio's
  index. Only a daemon too old to report `webListen` skips there.
  `scripts/dev-daemon.sh --studio` builds and serves the files in a checkout.
