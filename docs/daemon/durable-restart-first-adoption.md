# First managed daemon update on Strix

This is the operator procedure for moving an already-installed host onto the
managed generation launcher, and for recovering an activation that did not
reach readiness. It is the first-adoption action of
[release acceptance](plans/2026-12-10-drain-7-acceptance-plan.md); the design is
[Restarting a busy daemon](durable-restart-drain.md).

A running legacy daemon cannot install an admission gate into its existing
children, so its first update is not the ordinary staged drain: it is one
operator-controlled transition from the installed unit to the stable launcher.
Everything after that transition is the ordinary update in
[`docs/dev-loop.md`](../../dev-loop.md).

## What the disposable fixtures establish

Run these before scheduling any host change. They use fake tools, private
temporary directories and no network, and they never touch this machine's
daemon, unit or binaries.

| Command | What it establishes |
| --- | --- |
| `sh scripts/dev-daemon-drain_test.sh legacy-adoption` | A busy daemon that lacks `durableRestartDrain` is refused by `scripts/dev-daemon.sh` **before** it builds, stages, drains or restarts anything: the two binaries, the Studio and the unit file stay byte-identical. A legacy passive `selfRestart` that is already pending stays the daemon's own pending restart — the helper neither turns it into a drain nor sends a second restart. A staged candidate is then adopted explicitly, and the adopted unit runs the stable launcher with the installed service arguments carried (including a hand-added `--max-concurrent 8`) and the Studio named explicitly. A later busy update stages and drains normally, and the launcher serves the drained pair. |
| `sh scripts/dev-daemon-drain_test.sh adopt adopt-silent` | `scripts/dev-daemon.sh --adopt` is the operator choosing the same first adoption now: against a daemon that answers without `durableRestartDrain`, or an installed unit whose daemon is silent, it builds outside every watched path, stages the pair and runs `daemon install --adopt-generation`, so the unit starts the stable launcher. It is refused once the host is managed, and on a host with no installed unit. |
| `sh scripts/dev-daemon-drain_test.sh` | Every case of the update helper, including the ones above; a named run must not be the only green run. |
| the launcher and unit gate, below | The launcher's own behaviour against a real subprocess: one consumed launch attempt, a failed exec recorded rather than retried, repeated service-manager invocations that exec nothing, the offline status a failed activation leaves, and the explicit recovery that selects a verified pair. Both unit renderers are read back with their platform's own escaping. |
| `CGO_ENABLED=1 go build ./cmd/marshal ./cmd/webbridge` | The subcommands quoted below exist in the build you are about to install. |

The gate, copy-pasteable as it is written here:

```bash
scripts/test.sh full ./internal/daemon -run 'DrainLauncher|Generation|Unit|Plist'
```

Its pattern is an RE2 alternation, so the alternatives are separated by a plain
`|`. Escaping them — `DrainLauncher\|Generation` — matches nothing, and Go exits
0 having run no test at all, which is why the pattern is quoted as a single
argument rather than spelled inside a table cell. `Unit` is what picks up the
renderer tests in `internal/daemon/units_test.go`, and `Plist` the launchd one,
because neither test is named after the launcher. What a passing run looks like,
from this fixture:

```text
--- PASS: TestDrainLauncher (0.03s)
--- PASS: TestDrainLauncherFailureRecovery (0.01s)
--- PASS: TestDrainLauncherAdoptionLayouts (0.00s)
--- PASS: TestThePlistNamesEverything (0.00s)
--- PASS: TestTheSystemdUnitNamesEverything (0.00s)
--- PASS: TestTheUnitOfAManagedSpecStartsTheStableLauncher (0.00s)
--- PASS: TestTheUnitTurnsEgressOn (0.00s)
--- PASS: TestTheRenderedUnitReadsBack (0.00s)
--- PASS: TestInstanceFromUnitFile (0.00s)
--- PASS: TestTheManagerRefusesAUnitForAnotherInstance (0.00s)
--- PASS: TestStartingRefusesAnInstalledUnitThatNowCollides (0.00s)
ok  	marshal/internal/daemon	0.050s
```

A run that prints `no tests to run` passed nothing: check that line before
trusting the gate.

The shell fixture runs on Linux with fake `go`, `marshal`, `systemctl`,
`flutter`, `uname` and container-runtime binaries, and an isolated
`HOME`/`XDG_CONFIG_HOME`/`XDG_DATA_HOME`. It cannot execute a macOS signed
launcher or launchd. Those are covered by the Go test's assertions over the
production renderers — `LaunchdPlist`, `SystemdUnit`, `LauncherPath` — and over
the launcher being a byte-for-byte copy of the staged marshal, which is what
preserves a signature; nothing in this procedure was only checked by eye.

**The live Strix transition is operator-only.** This repository never performs
it, and no fixture proves that the host's own work has finished. The fixtures
prove the commands and the layouts; step 4 of the window is the person's call.

## Commands

All four commands take an optional `--instance NAME`; the default instance is
the one an unmodified host runs.

```bash
# 1. Stage the accepted pair. This copies marshal and webbridge into the
#    instance's private state, verifies both with a bounded --version, and
#    names the pair in its receipt. It starts nothing.
"$candidate_dir/marshal" daemon stage --from "$candidate_dir" [--json]

# 2. The one planned service transition. It migrates the unit that is already
#    installed: its instance, configuration, collision identity, service
#    arguments and the webbridge whose directory holds the Studio.
"$candidate_dir/marshal" daemon install --adopt-generation \
    [--webbridge PATH] [--no-linger] [--studio] [--studio-url URL]

# 3. Read the outcome, from any connection.
"$candidate_dir/marshal" daemon status [--json]

# 4. Ordinary updates afterwards.
"$candidate_dir/marshal" daemon restart --drain [--target PAIR_ID]
"$candidate_dir/marshal" daemon restart --cancel-drain ID

# 5. The way back from an activation that did not reach readiness.
"$candidate_dir/marshal" daemon recover --drain ID --target PAIR_ID
```

`daemon restart --drain` without `--target` drains whatever pair is staged;
with it, the daemon refuses unless the staged pair is that exact identity.
`--cancel-drain` withdraws one named operation. `--now` and `--drain` are
different requests and are refused together.

`scripts/dev-daemon.sh --adopt` runs steps 1 and 2 in one command when the
operator has decided the window is now: it builds into a scratch directory
outside every watched path, stages the pair, and runs
`daemon install --adopt-generation`. Without `--adopt` the helper leaves the
host untouched and names this procedure.

## Sample status fields

`daemon status --json` is the daemon's own document. These are the fields
first adoption and recovery turn on; the values below are the disposable
fixture's, which is why the instance is `fixture`. The field names are the
daemon's (`internal/daemon.Status`, `web/bridge/contract`), and the Go test
asserts the offline ones.

A managed host after a healthy update has staged a new pair, and the drain has
not activated it yet:

```json
{
  "schemaVersion": 1,
  "answering": true,
  "service": {"installed": true, "running": true, "pid": 4242},
  "daemon": {
    "version": "dev+pair-running",
    "capabilities": ["instanceIdentity", "durableRestartDrain"]
  },
  "drain": {
    "instanceId": "fixture",
    "revision": 1,
    "phase": "draining",
    "operationId": "drain-1",
    "running": {"id": "pair-adopted", "version": "dev+pair-running"},
    "staged": {"id": "pair-staged", "version": "dev+built-1"},
    "target": {"id": "pair-staged", "version": "dev+built-1"}
  }
}
```

The same document with the socket down — the state a failed activation leaves —
is the private record, and it is what `daemon recover` acts on:

```json
{
  "schemaVersion": 1,
  "answering": false,
  "service": {"installed": true, "running": false},
  "drain": {
    "instanceId": "fixture",
    "revision": 7,
    "operationId": "drain-6",
    "phase": "activating",
    "running": {"id": "pair-adopted", "version": "dev+pair-running"},
    "target": {"id": "pair-unready", "version": "dev+built-2"},
    "reason": "the candidate for pair pair-unready exited before it reported readiness; the launch attempt is consumed and the service log is .../daemon/webbridge.log",
    "action": "marshal daemon recover --drain drain-6 --target PAIR_ID"
  }
}
```

The human form of that state, as `daemon status` prints it from the instance's
private state — the path it takes while the socket is down, which is the state
a failed activation leaves and what `daemon recover` acts on. The lines below
were captured from the accepted binary against the document above; `<daemon
dir>` stands for the instance's own directory, which on a real host is an
absolute path. The service, linger and socket lines around them are unchanged
by any of this.

A drain recorded and not yet activated:

```text
launcher: <daemon dir>/launcher/marshal
generation: pair-staged (dev+built-1)
drain: draining drain-1
```

While the daemon answers, the same operation is printed from its own answer
instead, which also names the target and the builds: `drain: draining drain-1
(target pair-staged dev+built-1)`, then the running and staged pairs.

With a pair staged and no drain requested, a running daemon prints
`drain: staged <pair> (no request recorded)`. A `blocker <project>: installing
its drain gate` line under it is not a stuck drain: a project child registers
with the drain account when it starts, and its gate is asked for only when a
drain request is recorded. `marshal daemon restart --drain` installs it on every
live owner, an idle one included, and an idle owner seals at once and stops being
listed. Until then the line only means that no request has asked.

The failed activation:

```text
launcher: <daemon dir>/launcher/marshal
generation: pair-unready (dev+built-2)
drain: activating drain-6 (launch attempt consumed)
  failure: the candidate for pair pair-unready exited before it reported readiness; the launch attempt is consumed and the service log is <daemon dir>/webbridge.log
  recovery: marshal daemon recover --drain drain-6 --target PAIR_ID
```

The installed unit's entry point after adoption is the launcher, never the
webbridge:

```text
ExecStart="<daemon dir>/launcher/marshal" "daemon" "launch-generation" \
  "--daemon-dir" "<daemon dir>" "--state-dir" "<daemon dir>/state" \
  "--log" "<daemon dir>/webbridge.log" "--" \
  "<installed webbridge>" "--socket" ... "--marshal-bin" "<installed marshal>" ...
```

The arguments after `--` are the unit's own. On macOS the same arguments are
the plist's `ProgramArguments`, rendered by `LaunchdPlist`. Adoption reads them
back from the installed unit rather than re-deriving them from the user's
config, and combines them with what this release writes by one rule:

- A flag the install spec owns (`--socket`, `--state-dir`, `--workspace`,
  `--marshal-bin`, `--idle-session-timeout`, `--egress`, `--web-listen`,
  `--web-group`, `--public-url`, `--preview-addr`, `--preview-url`,
  `--projects-dir`, `--studio-dir`, `--secrets local` with
  `--secrets-key-file`, `--studio-drain-control`, `--oauth-refresh`,
  `--tunnels`) is read into the spec and rendered once, from the spec, in the
  order a plain install writes it.
- Every other argument (a flag an operator added by hand, such as
  `--max-concurrent 8`, or one a newer release wrote), with its value, is
  carried unchanged and in the order it was found. It renders after the spec's
  own flags and before the final `--oauth-refresh --tunnels`. A carried flag the
  spec also owns is not written a second time.
- A later `marshal daemon install` on a managed unit reads the unit back the
  same way, so a reinstall keeps the carried arguments and the Studio.

The webbridge a managed unit runs is the staged pair's own copy, under
`<daemon dir>/state/gen/<pair>/`, which has no `share/marshal/studio` beside it.
Adoption therefore searches for the Studio beside the *installed* webbridge, the
search webbridge makes at startup, prints it as `studio:`, and writes it into the
unit as `--studio-dir <dir>`. No `--studio-dir` is written when no Studio is
found, and one the installed unit already names is kept as it is.

## Before the maintenance window

1. On the target host, read `marshal daemon status --json` using its installed
   CLI (on Strix the checkout has supplied `~/projects/marshal/marshal`).
   Record the daemon instance, start time, running build, pending restart
   reasons, project children, fleet/Factory work and any unanswered requests.
   Consult Studio for their actual sessions. On the earlier Strix inspection
   every fleet agent was idle while two project sessions had active turns. Take
   a fresh reading on the day.
2. Check which binaries and data directory the current unit uses. On Linux
   compare the executable of the current service PID with the installed file. A
   replaced executable or an existing “new webbridge build” reason means the old
   daemon may activate independently — the passive restart the fixture keeps
   pending. A disappearing blocker or changed start time calls for a fresh
   inventory.
3. Build or unpack the accepted binaries in a private candidate directory
   outside every watched installation path, then stage that directory with
   `daemon stage --from "$candidate_dir"`. Verify both versions and hashes. An
   adoption refuses a candidate that is not staged and verified, and it never
   infers its resources from the build directory. Keep a verified prior pair and
   the service configuration available. Determine state-format compatibility and
   use the release's consistent backup/restore procedure if migrations require
   one.
4. Arrange a first-install window with the people and automated producers that
   can submit to this host. Let admitted turns, pending approvals, watches,
   terminals and effects reach their natural end or an established durable
   boundary. Keep replies and reads accessible. If a producer cannot be held, an
   owner is missing, or an effect is unresolved, defer the legacy cutover. Idle
   snapshots alone cannot close the legacy admission race.

## During the window

1. Recheck the service generation, project work, scheduled/Factory dispatch and
   pending requests. Keep other producers held through verification. If any new
   work has started, let it finish. A legacy service stop can terminate its
   entire control group.
2. From the verified candidate, run
   `"$candidate_dir/marshal" daemon install --adopt-generation`, using the same
   config and data locations. This is the one planned service transition. It
   installs the stable launcher (a byte-for-byte copy of the staged marshal) at
   `<daemon dir>/launcher/marshal`, rewrites the unit to start it, seeds the
   verified pair, and restarts the service. A state directory a bridge from
   before instance identity left without `instance-id` gets its first identity
   minted here, so the seeded record and the bridge that starts have one; a
   malformed identity is refused rather than overwritten. A unit left in
   systemd's failed state by an earlier restart loop is reset before the service
   is started, so the old failure cannot block the adopted launcher. On a macOS
   host the launcher keeps the signature it was built with; the copy is not
   re-signed.
3. Read `daemon status --json` and reopen Studio. Verify the expected instance, a
   fresh generation, the exact pair the launcher serves, `durableRestartDrain`
   in `daemon.capabilities`, the management socket, Studio assets and retained
   sessions. Confirm the next container image independently if that release
   changes it. A retained older child that lacks the handshake is reported as a
   blocker. Never replace it while it owns work.
4. Release held producers once service admission and retained work have
   reconciled. If activation fails before readiness, the daemon does not loop:
   the launcher consumes one attempt, records the failure and exits into
   operator recovery with the socket down. Read `daemon status` for the
   `drain: activating … (launch attempt consumed)` line and the
   `recovery:` command, inspect the service log, and select a compatible
   verified pair with `daemon recover --drain ID --target PAIR_ID`. Recovery
   refuses a record that is not a failed activation and a pair whose copies do
   not verify. Repeated unit restarts do not establish which build is safe.

## Subsequent updates

Stage a new pair with `marshal daemon stage --from "$candidate_dir"`. Request
`marshal daemon restart --drain` on the target or choose **Restart when work
finishes** under **Settings → Hosts** where Studio control is enabled. Keep the
operation ID. The operator can disconnect, answer blockers on another device,
or withdraw using `marshal daemon restart --cancel-drain ID` before activation
commits. Verify the matching target and the durable active outcome after
reconnecting. The unit is not rewritten again: the launcher is the stable entry
point, and it serves whichever pair the record activates.
