# Running the daemon and the Studio from a working tree

Marshal has one long-running service, and on a development machine you want it
running *this checkout's* build instead of a release. The Studio is that
daemon's web listener, not a second service. This is how to set that up, the
day-to-day loop, and how to rebuild the setup from nothing.

| Service | Unit | Address |
|---|---|---|
| `marshal-daemon` | `~/.config/systemd/user/marshal-daemon.service` (Linux) or `~/Library/LaunchAgents/dev.marshal.daemon.plist` (macOS) | unix socket, and `[daemon] web_listen` for the Studio |

`webbridge` has one shape, and `--profile` is retired. The Studio is served from
`share/marshal/studio` on the listener `[daemon] web_listen` names, read on each
request — so a Studio rebuild needs neither a relink nor a restart (one-daemon
D12). The TUI and the browser share that one daemon, its socket and its
listener.

Nothing on that listener authenticates a browser: Marshal holds no browser
credential of its own, and the operator's proxy is the login (one-daemon D13). A
listener on a loopback address is reachable by every account on the machine,
which is why `marshal daemon status` says so beside the address.

One helper owns it: `scripts/dev-daemon.sh`. On a running daemon it builds
into a scratch directory, stages the pair and asks the daemon for a drain, so
the work already in progress finishes first. It does not watch the tree,
because an automatic update would land mid-turn. Run it between turns, or let
the drain wait for them.

Running Marshal's own checks on the home Gitea instead of GitHub is a separate
procedure: [`factory-forges/home-gitea.md`](factory-forges/home-gitea.md).

## What an update does

`marshal daemon install` resolves the absolute paths of `marshal` and the
`webbridge` beside it **once**, and the service manager re-executes whatever
sits at those paths. A rebuild in place therefore published itself the moment
it landed, and the restart that followed walked over any work in progress.
`scripts/dev-daemon.sh` no longer publishes that way. Its normal run:

1. **probes the daemon that is actually running** (`marshal daemon status
   --json`): is it answering, is a service installed, and does it serve a
   durable restart (`durableRestartDrain`)?
2. **builds into a scratch directory** outside every watched path, and signs
   the copies on a Mac;
3. **stages the pair** with `marshal daemon stage --from DIR`, which copies
   `marshal` and `webbridge` into the instance's private state, verifies both
   with `--version`, and names the pair ID in its receipt;
4. **requests one drain** for exactly that pair: `marshal daemon restart
   --drain --target PAIR_ID`.

The request is the daemon's. It records it durably and activates that pair when
the work depending on the old build has finished. Closing the shell, losing
SSH, or ctrl+c does not withdraw it, and the helper never sends the withdrawal:
`marshal daemon restart --cancel-drain ID` is a separate, explicit action.

**A restart runs the unit's arguments.** The activation and the re-execution of
a running build both start the new process with the arguments the instance's
installed unit (or launchd plist) holds, not the ones the retiring process was
started with. A flag changed there — a raised `--max-concurrent`, say — applies
at the next deploy, and `systemctl --user restart` (or `launchctl kickstart`) is
not needed for it: one of those ends every agent, which is exactly what the
drain exists to avoid. An unreadable, unmanaged or invalid unit keeps the
running arguments and logs one warning naming why. `marshal daemon status` says
which flags the next restart will change, and `--json` carries the same as
`pendingArgs`. Only the argument list is taken: the process keeps the
environment the unit gives it, as before.

The version string comes from `buildinfo`: `dev+<12 hex of the commit>`, with
`+dirty` for a modified tree. The helper stamps that value itself, with git run
in the checkout it is building, so a deploy from a worktree names the worktree's
commit rather than the main checkout's (see "Deploying from a worktree" below).
Two `+dirty` builds of one commit share it, so the pair ID (derived from the two
executable digests) is what identifies a staged build, and the daemon's start
time, which `--status` prints, is what proves an activation happened.

### Deploying from a worktree

Running `scripts/dev-daemon.sh` from a worktree is a supported path: it is how a
deploy is made without disturbing the sessions working in the main checkout. Two
things have to follow the worktree rather than the directory the daemon was
installed from.

**The version names the worktree's commit.** `go build`'s own version-control
stamping looks for the repository that *encloses* the tree, so a build from
`.marshal/worktrees/deploy-main` would otherwise report the main checkout's
commit and modified state. The helper computes the version itself — with `git`
run in the checkout being built — and passes it through the same `-ldflags -X
main.version=…` a release stamps (`.goreleaser.yaml`), for both `marshal` and
`webbridge`, in the scratch build and the in-place one. So a staged pair from a
worktree reports `dev+<the worktree's commit>`, and `+dirty` only when the
worktree — not the checkout around it — has modified files. With no `git`, or
outside a repository, nothing is stamped and the build reports whatever Go
found, as before.

**The Studio is published where the daemon serves it.** `--studio` still builds
into the checkout's own `share/marshal/studio`, but that is not where a daemon
installed from the main checkout reads: its unit holds `--studio-dir
~/projects/marshal/share/marshal/studio`. The helper therefore asks the running
daemon which directory it serves, and when that is a different path it:

1. copies the new build to a sibling of the served directory, so a request
   during the copy reads the old files rather than half of the new ones;
2. moves the served directory aside to `<served>.previous-<date>` — the copy it
   replaces, when there is one to keep, since a first publish into a directory
   that does not exist yet has nothing to move aside;
3. moves the new build into place.

The answer comes from `status --json`, never from the unit file on disk:
`daemon.studioDir` first, and when that field is absent — `omitempty` drops it
for a unit whose directory does not exist yet — the unit's own `--studio-dir` as
the status mirrors it in `serviceArgs`, in either the `--studio-dir DIR` or the
`--studio-dir=DIR` spelling.

It prints where the Studio now is and where the build was made, and where the
copy it replaced is kept when there was one to keep. Putting the old Studio back
is two moves: the served directory aside, then the kept one into its place. A
daemon that does not answer, or one that names no Studio directory, keeps the
old behaviour — the build stays in the checkout — and the helper says where that
is. `--studio --no-build --no-restart` publishes the same way, and still touches
no binary, unit or service.

Asking takes an executable `./marshal` in this checkout, so a worktree that has
not been built yet — a fresh one, before its first deploy — publishes nothing
and reports that no daemon named a Studio directory, even while one is running.
Build it once without `--studio`, or run from a worktree an earlier deploy has
already put binaries in.

### When the helper refuses

It refuses before touching any watched artifact, including when `--install`,
`--studio` or `--dev-image` was passed.

| What the probe found | What the helper does |
| --- | --- |
| answering, `durableRestartDrain` present | the staged update above |
| answering, no `durableRestartDrain` | stops: that build cannot drain, and a plain restart would end its work. Names the first-adoption procedure |
| a unit installed, nothing answering | stops: an installed-but-down service is not an uninstalled one, and replacing the binaries it would re-exec is the unattended restart the drain exists to avoid |
| a unit installed for another instance, nothing at the default path | stops: this script drives the default instance only, so a named instance's host reads as uninstalled — but bootstrapping would build over the executables that unit runs. Names the unit it found and that instance's own commands |
| no unit, nothing answering | builds in place and installs, as the first run always has |

`--install` on a daemon that is answering is refused for the same reason:
`marshal daemon install` rewrites the unit that names the binaries the live
process is executing, and restarts the service. The first update of such a host
is the explicit adoption in
[`docs/daemon/durable-restart-first-adoption.md`](daemon/durable-restart-first-adoption.md):
stage a candidate outside every watched path, then `marshal daemon install
--adopt-generation` in a window you chose.

`--no-restart` stops after staging: it prints the pair ID and the exact
`marshal daemon restart --drain --target PAIR_ID` to request later, and the
daemon keeps the generation it is running.

A Studio-only refresh (`--studio --no-build --no-restart`) is the exception: it
writes `share/marshal/studio`, which the daemon reads on each request, and
changes no binary, no unit and no service, so it is available even while the
daemon is silent.

## Checking an update path without touching this machine

`scripts/dev-daemon-drain_test.sh` drives the helper against fake tools in a
throwaway checkout: fake `go`, `git`, `marshal`, `systemctl`/`launchctl`,
`uname`, `flutter` and `podman`/`docker`, with `HOME`, `XDG_CONFIG_HOME`,
`XDG_DATA_HOME` and `TMPDIR` inside the fixture. Nothing it runs reaches this
machine's daemon, unit, binaries, Studio or images.

```bash
sh scripts/dev-daemon-drain_test.sh                    # every case
sh scripts/dev-daemon-drain_test.sh legacy-adoption    # the first-adoption journey alone

# The launcher's own behaviour and both unit renderers, against a real
# subprocess. The pattern is an RE2 alternation: escaped alternatives
# (DrainLauncher\|Generation) select nothing and go test still exits 0, so the
# checks workflow runs this pattern as its own step and fails if it selects
# nothing.
scripts/test.sh full ./internal/daemon -run 'DrainLauncher|Generation|Unit|Plist'
```

`legacy-adoption` is the
[first-adoption procedure](daemon/durable-restart-first-adoption.md) against a
unit a release before managed generations installed: a busy legacy daemon the
helper refuses without touching the binaries or the unit, a passive
`selfRestart` it does not turn into a drain, the operator's
`daemon install --adopt-generation` (which carries the unit's own arguments,
such as a hand-added `--max-concurrent 8`, and names the Studio beside the
installed webbridge as `--studio-dir`), and the busy update that drains normally
afterwards. Naming a case runs only it, plus any supporting case it names; a
bare run is every case. The macOS layout — the plist, `LauncherPath` and the
launcher's byte-for-byte copy — is asserted from the production renderers in
`internal/daemon/generation_launcher_test.go`, because the shell fixture is
Linux.

## One-time setup

```bash
cd ~/projects/marshal

# The daemon needs webbridge beside marshal; `install` resolves both paths.
CGO_ENABLED=1 go build -o . ./cmd/marshal ./cmd/webbridge
./marshal daemon install
./marshal daemon status

# The Studio's files, the agent image and the unit too.
./scripts/dev-daemon.sh --install --studio --dev-image
```

`-o .` is load-bearing: `go build ./cmd/marshal ./cmd/webbridge` without it
only type-checks the two mains and writes nothing. `CGO_ENABLED=1` is required
because tree-sitter (`internal/repo/symbols.go`) links a C library.

The Studio's route to a browser is `[daemon] web_listen`: set it in
`~/.config/marshal/config.toml` before `daemon install`,

```toml
[daemon]
web_listen = "127.0.0.1:7700"
```

because `install` writes it into the unit as `--web-listen`.

`./scripts/dev-daemon.sh` also auto-installs on its first run, so the explicit
`daemon install` is optional; it is shown here because it is what the daemon
script wraps.

## The loop

```bash
./scripts/dev-daemon.sh                       # build, stage, request a drain, print status
./scripts/dev-daemon.sh --studio              # also rebuild the Studio's files
./scripts/dev-daemon.sh --studio --dev-image  # ... and the agent image
```

A Go change needs `--dev-image` for agents the daemon spawns, because the
agent's `marshal` comes from the **container image**, not from the bridge's
`--marshal-bin` (that only reaches host-process agents; an agent with a
workspace containerises when a rootless runtime is present). The image is built
from the marshal this run staged, and the helper reports it separately: a
container that is already running keeps the image it was started with. A change
under `app/` needs `--studio`, which runs `flutter build web --wasm` into
`share/marshal/studio`: the daemon reads that directory on each request, so a
Studio-only change needs `--studio --no-build --no-restart` — no relink, no
stage, no restart, and no turn ended.

The drain is recorded, not waited on: the helper exits once the daemon has
accepted it. Watch it with `marshal daemon status`, which names the phase, the
running and staged builds, the blockers still holding activation and the one
thing to do next.

### Artifacts

| Artifact | Produced by | Refreshed when |
|---|---|---|
| the staged pair (`marshal` + `webbridge`) | `dev-daemon.sh` (`marshal daemon stage --from DIR`) | Go code changes; the drain activates it when the work finishes |
| `./marshal`, `./webbridge` | `dev-daemon.sh` on a host with no daemon installed | the first install; afterwards they are only the `--no-build` staging source |
| `share/marshal/studio/` | built by `dev-daemon.sh --studio` | read on each request, so no restart |
| the served Studio directory (the unit's `--studio-dir`) | `dev-daemon.sh --studio`, from that build, when the running daemon serves a different path | with the build; the copy it replaced is kept beside it as `<served>.previous-<date>` |
| `ghcr.io/marshal/agent:latest` | `dev-daemon.sh --dev-image` (from the staged marshal), `--agent-image` for the release-shaped build | Go code changes, for daemon-spawned agents |

`share/marshal/studio/` is build output and gitignored, so a build never shows
up as a change to commit. A daemon that finds no files there — one installed
without `--studio`, or a release whose share directory was not installed —
serves a page naming every directory it looked in instead.

### Common invocations

```bash
./scripts/dev-daemon.sh --no-build       # stage the binaries already on disk, then request a drain
./scripts/dev-daemon.sh --no-restart     # build and stage only; no drain requested
./scripts/dev-daemon.sh --install        # first install, on a host with no unit
./scripts/dev-daemon.sh --status         # query only
./scripts/dev-daemon.sh --studio         # also rebuild share/marshal/studio, and publish it where the daemon serves it
./scripts/dev-daemon.sh --studio --no-build --no-restart   # Studio only: no relink, no stage, no restart
./scripts/dev-daemon.sh --dev-image      # fast: agent image from the staged marshal
./scripts/dev-daemon.sh --agent-image    # slow: compile marshal inside the image (release-shaped)
```

`--status` is a query: it never builds, stages, restarts, or rewrites anything.
It also prints the agent image's state and the origins another machine can
reach the web listener on.

Editing the Studio has no hot-reload mode. F8's cutover removed the Svelte
studio together with the Vite dev server and the dev proxy that let its page
reach the bridge on `:7700`. The Flutter client is same-origin only
(`WebTransport` with no base, `app/lib/src/client/`), so a page served from
another port would send every `/api` request to that port instead of to the
bridge. The loop is: edit, run
`./scripts/dev-daemon.sh --studio --no-build --no-restart`, reload the tab.

## Signing a development build (macOS)

Every rebuild writes new binaries, and macOS grants keychain (and TCC) access to
a **program**, not to a path: an unsigned rebuild is a different program each
time, so the "always allow" taken on the last build does not cover this one and
the dialog comes back. On this daemon that shows up as a prompt on every rebuild
that reads a stored secret.

`scripts/dev-sign.sh` makes one stable identity for this machine so a rebuild is
the same program as the last one. It is opt-in and macOS-only: nothing runs
`setup` for you, `dev-daemon.sh` only *uses* the identity, and on anything but
macOS each subcommand says so and exits 0 having made nothing.

```bash
./scripts/dev-sign.sh setup        # once per machine
./scripts/dev-sign.sh sign ./marshal dev.marshal.marshal   # by hand, if you want
./scripts/dev-sign.sh remove       # the whole undo
```

What `setup` makes:

| Thing | Where |
|---|---|
| a keychain of its own, with a random password | `~/Library/Keychains/marshal-dev.keychain-db` |
| that password, `0600` in a `0700` directory | `$data_dir/dev-sign/password` |
| a self-signed code-signing certificate, `Marshal development`, ten years, imported for `/usr/bin/codesign` with its key's partition list set | in that keychain |

It does **not** add the keychain to the search list and does not touch the login
keychain, so nothing else on the machine sees it; `sign` names it with
`--keychain` instead. Run `setup` again and it changes nothing.

`$data_dir` is `MARSHAL_DATA_DIR`, else `$XDG_DATA_HOME/marshal`, else
`~/.local/share/marshal` — the directory `$data_dir/daemon/fleet.json` sits in,
below.

`dev-daemon.sh` signs `./marshal` as `dev.marshal.marshal` and `./webbridge` as
`dev.marshal.webbridge` after a build, and only when the keychain and its
identity are there. On a running daemon it signs the scratch copies before
staging them, so the pair's digests are over the signed bytes. A signing failure
is a warning: the build is kept and the keychain will ask. `--no-build` signs
nothing, because there is nothing new.

Two things this identity is not:

- **It is this machine's alone.** It is self-signed, no certificate authority
  vouches for it, and it is not installed into the system trust store — so it
  verifies only against itself, on this machine.
- **It says nothing about who built a program.** It is not a release signature
  and must not be read as one: releases are not signed with it, and a program
  carrying it was built from a working tree by whoever has this keychain.

The keychain and the password file are the whole footprint, so `remove` is the
whole undo. If the password file is lost before that, the keychain cannot be
unlocked — deleting it is the way out, which `remove` does too (it needs no
password).

## The agent image

A daemon runs an agent in a container when the agent has a workspace, mounting
its state from the daemon's state directory; on Linux that needs rootless
Podman or Docker. Without an agent image the Studio serves, but every spawn
fails, so the image is part of a usable setup.

`dev-daemon.sh --dev-image` builds `build/Dockerfile.dev`, which copies the
marshal this run built — the staged pair's, on a running daemon — into an image
that adds only `git` and `ca-certificates`. That is seconds instead of a module
compile. Two constraints:

- **The base image must match the host's libc.** marshal links tree-sitter
  through cgo, so the copied binary is dynamically linked against the machine
  that built it and will not start on an older glibc (`GLIBC_2.43 not found`).
  The script derives the base from `/etc/os-release` (fedora, debian, ubuntu);
  override with `--build-arg BASE_IMAGE=<image>` if the guess is wrong.
- **It is dev-only.** Do not publish it. Releases use `build/Dockerfile`,
  which compiles marshal on the release base — that is `--agent-image`, and it
  is slow.

Both tag `ghcr.io/marshal/agent:latest`, which is what a source build resolves
for `defaultAgentImageFor`, so the studio's default project settings pick the
image up with no config edit. The dev image carries a `marshal.dev.bin-mtime`
label so `--status` can report when it predates `./marshal`.

## The daemon's state

The web listener the daemon serves the Studio on carries no credential of its
own: the proxy in front of it authenticates the browser (D13). The secrets it
keeps for its agents — a git credential, an injected token — are stored
locally, each entry encrypted with AES-256-GCM, under the state directory.

| Path | Contents |
|---|---|
| `$data_dir/daemon/fleet.json` | the fleet |
| `$data_dir/daemon/webbridge.log` | `append:` stdout/stderr |
| `$data_dir/daemon/secrets.key` | the key the stored secrets are sealed with |
| `$data_dir/daemon/state` | `--state-dir` |

The key sits beside the state directory, not inside it, so a backup of
`state/` carries the ciphertext without the key that opens it: backing the
secrets up means copying `secrets.key` as well. `marshal daemon install` makes
the key when there is none — mode `0600` — and keeps the one that is there,
because a new key would orphan every stored secret; a key that group or other
can read fails the install and names the `chmod 600` to run. `marshal daemon
uninstall` keeps it, as it keeps the data.

`$data_dir` is `MARSHAL_DATA_DIR`, else `$XDG_DATA_HOME/marshal`, else
`~/.local/share/marshal`.

The state dir is a host directory, `$data_dir/daemon/state`: agent containers
bind subpaths of it (`work/<agent>`, `sockets/<agent>`, the shared home, the
egress sidecar), and the user's config home is bound read-only beside it, so the
bridge and its containers resolve the same files. On Linux a container needs
those binds, so a rootless Podman or Docker is required and a rootful one is
refused. `--status` prints the directory.

## Factory worker temp space

A factory worker runs as a host process of the daemon, so it would otherwise
build in the same system temp dir the daemon uses, and a `go build` or `go test`
killed mid-run — a worker stopped, a turn cancelled or stalled, a daemon restart
— leaves its `go-build*` directory there for good. Left alone those fill `/tmp`
until a verification step fails with `no space left on device`.

So each factory worker gets a temp root of its own, `<state>/tmp/<agent>` under
the state dir above, created mode `0700` when the worker spawns. `TMPDIR` and
`GOTMPDIR` in the child's environment point at it; every other agent and
project child keeps the environment it always had, and a containerized agent
keeps its own `/tmp`. The root sits outside the checkout, so a restack never
sees it.

The root is removed when the worker's runtime ends for good: on park, on stop and
on item close or discard. A re-executed daemon that reattaches to a worker that
kept its turn keeps the root.

At daemon start, and hourly after, the bridge sweeps worker temp space: a
`<state>/tmp/<id>` whose agent is unknown or has no live runtime, and a
`go-build*` directory directly under the system temp dir that is older than six
hours and referenced by no process's working directory or open files. Whether a
process holds a directory is read from `/proc`, so on a platform without it that
part is skipped. What was removed, and how many bytes, is logged.

The same sweep, at start-up and hourly, stops a program an ended worker left
running in its checkout. A program is stopped only when all of these hold: its
working folder is in a worker's checkout under `<state>/work/<agent>` (or was
before the checkout was deleted); that worker's record is gone, or it is a
parked factory worker with no runtime; it runs as the daemon's user in the
daemon's own systemd service group; following its parents never reaches the
daemon; and it has run for at least ten minutes. Each program is asked to end
with SIGTERM, then made to with SIGKILL after two seconds; every mark is read
again before each signal so a reused process number is never signalled. Anything
that cannot be read is left alone, and nothing is stopped when the daemon does
not run as a systemd service or on a system without `/proc`. How many programs
were stopped, with their names and workers, is logged; no command line or
environment is.

A worker turn that ends incomplete, or a run error, whose text names disk
exhaustion (`no space left on device`, `ENOSPC`, `disk exhaustion`, `disk full`)
runs that sweep first, reclaims what the failed attempt left under the worker's
own root, and is re-dispatched within the same stall retry budget a stalled
stream uses, journalled as `stall_retry` with the cause `disk full: <text>`.
Past the budget the item is a `worker_failed` decision whose reason names the
full filesystem and how much space is free on it.

## Factory shared build cache

Every worker builds in its own checkout, and Go keys a compiled package by the
directory it is built in, so each checkout stores its own copy of every package
although the source is the same. On one host measured on `main` with two
checkouts of the same commit, compiling the tests of `web`, `internal/agent`,
`internal/tools` and `internal/app`, a second checkout added 539 MB and took
22 s; with `GOFLAGS=-trimpath` it added 2 MB and took under 1 s.

So a host may set `workerEnv` in its factory host settings: a map of
environment variable names to plain-text values, which every host process of
its factory workers starts with. `{"GOFLAGS": "-trimpath"}` gives them the
shared cache. It is off until the operator sets it, because `-trimpath` can
break a project's own tests, and the factory does not choose it for a project
it does not know. Names the factory owns — `TMPDIR`, `GOTMPDIR`, `HOME`,
`PATH`, and any name starting with `MARSHAL_` or `WEBBRIDGE_` — are refused, so
the worker's own `TMPDIR` and `GOTMPDIR` always win. Values are stored in the
settings file as plain text: put no secret there.

A change applies to workers started after it; a running worker keeps its
environment.

## Reaching a host from the TUI fleet screen

The studio is not something the fleet screen reaches: the profile shape that
pointed the screen at one is retired, and what it dials besides the local
daemon is a **host** — a machine whose daemon it reaches over an SSH tunnel.
The SSH prerequisites are under "Reaching another machine" below.

```bash
marshal fleet add box you@box     # writes [hosts.box] ssh = "you@box"
marshal fleet --host box          # the fleet screen, on box's daemon
marshal daemon status             # host box (you@box): live
```

`fleet add` writes the table into `~/.config/marshal/fleet.toml` — the file
must be `0600` and owned by you, and holds no token — and waits for the local
daemon's tunnel helper to report the host. That helper runs because
`marshal daemon install` writes `--tunnels` into the unit, so a daemon
installed before hosts existed needs `marshal daemon install` again.
`marshal daemon status` then prints one line per host: `host box (you@box):
live`, or `down` with the ssh error that stopped it.

The studio itself is a browser surface at `http://127.0.0.1:7700` (the next
section reaches it from another machine). A browser now lists the SSH hosts the
daemon holds: the page it was served from is that daemon's own host, and each
host the daemon keeps a tunnel to is a second row reached through it. The page
reads `GET /api/hosts` for those, and `/api/hosts/<name>/…` is forwarded down
that host's tunnel socket, so a host's fleet screen opens in the studio without
a second login or a second forward.

## Reaching the Studio from another machine

The daemon binds whatever `[daemon] web_listen` names — `127.0.0.1:7700` in the
examples here — so on a headless box the Studio is not reachable from the LAN
or a tailnet until something forwards to it. Forward; do not rebind.

```bash
tailscale serve --bg --https=8443 7700     # https://<host>.<tailnet>.ts.net:8443/
# ~/.config/marshal/config.toml: [daemon] web_url = "https://<host>.<tailnet>.ts.net:8443"
marshal daemon install                     # writes web_url into the unit as --public-url
tailscale serve status                     # shows the 8443 entry beside whatever owns 443
```

The `web_url` line is not optional: a forward publishes its own origin, so the
forwarded request arrives addressed to that tailnet name, and the listener's
guard refuses it until it is told that name (next paragraphs). `marshal daemon
install` writes the value into the unit as `--public-url`; `WEBBRIDGE_PUBLIC_URL`
does the same for a bridge started by hand, and an empty value omits it.

Port 443 may already belong to another service on the same host (this box
serves `:8200` at the root), so pick a free `--https=` port. Tailscale issues
and renews the certificate, so there is no certificate to manage, and the entry
is tailnet-only — no LAN exposure, no public DNS record. Remove just it with
`tailscale serve --https=8443 off`; `tailscale serve reset` clears every entry
on the host, including ones you did not create.

The proxy is now the only gate (D13). Marshal holds no browser credential and
checks no browser's identity: tailnet membership is the login, and a request
that arrives at `:7700` is answered. What the listener does check for itself is
what a browser sends on another site's behalf — the `Host` it is addressed to
(only `localhost`, `127.0.0.1`, `::1` and the published origin's host), a
state-changing request whose `Sec-Fetch-Site` or `Origin` is another site's,
and an `/api/` body that is not JSON (`web/bridge/webguard.go`). So the
published origin has to be named, or the forwarded browser is refused before
any route sees it: `403 this daemon does not answer to host <name>; set
[daemon] web_url to the address the proxy publishes`.

That value reaches the daemon's unit one way, because `webbridge` reads no
config and takes it only from a flag: `marshal daemon install` writes
`[daemon] web_url` into the unit as `--public-url`, so a changed `web_url`
needs another `marshal daemon install`. There is no `EnvironmentFile` in the
unit to carry one.

`tailscale serve` is tailnet-only, so it is not the LAN answer: the LAN needs
its own TLS front — any reverse proxy with a certificate pointed at the
daemon's loopback `web_listen` address — with that same gate behind it. The
listener refuses a routable bind in any case, so there is no plain-HTTP
shortcut to prefer over the tailnet.

Which origin is actually live is not something you should have to guess:
`scripts/dev-daemon.sh --status` prints a `remote:` line for every
`tailscale serve` entry that proxies to the daemon's loopback port. Use it —
on a box where 443 already belongs to another service, the bare tailnet
hostname is that other service (`401 Unauthorized` here), not the Studio.

Two things do not travel through the forward:

- **Preview URLs** are gated to localhost hostnames (`isLocalhostName` in
  `web/bridge/preview.go`), so previews opened from the tailnet hostname are
  refused. Browse those from the box itself.
- **The TUI's fleet screen** does not use the forward at all: `marshal fleet`
  dials a daemon's socket, not a URL, and a remote daemon is a host reached
  over SSH (`marshal fleet --host NAME`, next section). What the forward gives
  you is the studio's own page and `/api` at the forwarded origin.

## Pointing an MCP client at the daemon

For Claude Code and Antigravity, one command inside the project does the whole
setup — creates the client and its grant on this project, saves the credential,
registers the server and installs the marshal-factory skill. It lists what it
will change and asks once; `--print` changes nothing:

```bash
marshal mcp setup claude-code
marshal mcp setup antigravity
```

For any other MCP client, or by hand: an MCP client talks to the daemon as one
more client with its own grant, not as the owner: create one in
**Settings › Access** in the Studio, then save the credential it shows once to
a file only you can read, because it is not displayed again.

```bash
install -m 0600 /dev/null ~/.config/marshal/mcp-client.cred
# paste the credential into the file (Settings › Access shows it once)
```

The client speaks stdio, so its command is `marshal` with `mcp` and that file,
and nothing listens anywhere:

```jsonc
// e.g. an MCP client's server entry
{ "command": "/home/you/.local/bin/marshal",
  "args": ["mcp", "--credential-file", "/home/you/.config/marshal/mcp-client.cred"] }
```

`marshal mcp` relays the client's JSON-RPC to `/mcp` over the daemon's socket.
That keeps per-client grants and needs no web listener, so it works on a box
whose daemon listens only on its socket. The `/mcp` route carries its own
client credential either way, which is why the web listener's guard leaves it
alone (D13).

## Reaching another machine

`marshal fleet --host NAME` shows another machine's daemon in the fleet screen,
reached over SSH (one-daemon D6–D9). On the laptop:

```bash
marshal fleet add box you@box        # writes [hosts.box] into fleet.toml
marshal daemon install               # writes --tunnels into the unit
marshal daemon status                # lists the tunnel: box, its socket, its state
```

The remote needs `marshal daemon install` too, and an sshd that allows
stream-local forwarding (`AllowStreamLocalForwarding`, A1).

The daemon's ssh runs with `BatchMode`, so it needs a key it can use without a
prompt (A2). On Linux, the systemd user manager must see the agent: run
`systemctl --user import-environment SSH_AUTH_SOCK` once per login, run the
agent as a user unit, or set `IdentityAgent` in `~/.ssh/config`. On macOS,
launchd gives the daemon the login's agent.

## Restart cost

- A staged update does not end anything by itself. The daemon records the drain
  and activates the staged pair when the work depending on the old build has
  finished; a running turn, a watch or an open approval holds it as a named
  blocker. The TUI is told `marshal/restarting` when activation starts, and its
  session screen reconnects for up to a minute keeping the draft. Project
  children are stopped with the daemon (so a stale child cannot outlive it) and
  respawn from the activated pair on the next attach. Pinned projects stay
  pinned. `marshal daemon restart --cancel-drain ID` withdraws a request before
  activation commits.
- The helper's scratch build directory is removed when it exits, and the drain
  it leaves is not held for that: the daemon verifies and launches the private
  copies `daemon stage` made, and a source directory that has gone is not a
  different build. Rebuilding the checkout's own binaries under a drain you
  staged with `--no-build` is one, and holds that drain at `target_changed`.
- Nobody has to stay connected. The daemon evaluates a recorded drain on its
  restart sweep (every 30 seconds) and activates it once every owner has sealed
  its gate, so an idle host activates within about half a minute of the request.
  `daemon status` names what is holding a drain that has not activated, including
  the quiet case of no blocker at all.
- Staging removes no generation. The generation the daemon runs, the one it
  replaced and the catalog's selection stay until a new generation reports
  readiness, which is also when older ones are pruned. A `systemctl restart`
  while a drain waits runs the generation that was running, and the drain keeps
  waiting; a restart that lands on the requested pair settles the drain as
  active.
- A Studio rebuild is not a restart: the daemon reads
  `share/marshal/studio` on each request, so `--studio --no-build
  --no-restart` puts a new Studio in front of the same daemon and ends nothing.
- The legacy path — a host with no daemon installed — still installs and starts
  the service, which is the first run's one transition.

Neither the service restarts itself when the tree changes. The idle-gated design
in `docs/daemon/p6-daemon-lifecycle.md` covers that, but the detection half is
not in the tree yet; until it is, an automatic trigger would kill turns
mid-flight.

## Recreating this setup from a bare checkout

1. **Prerequisites.** Go 1.26+ and a C toolchain (cgo). Flutter 3.50+ for the
   Studio's web build (`flutter build web` from `app/`; there is no Node step
   any more). `--studio` looks for `flutter` on PATH, then for fvm — a
   version-managed machine usually has no Flutter on PATH, and `fvm flutter`
   runs the pinned SDK — and `FLUTTER` overrides both for anything else
   (`asdf exec flutter`, an absolute path). rootless podman or docker (Docker
   Desktop on macOS) for containerized agents. systemd (Linux) or
   launchd (macOS) for the daemon; `dev-daemon.sh`'s `--install` is Linux-only
   (it writes a systemd user unit — elsewhere run `webbridge` yourself).
2. **Build and install the daemon.**

   ```bash
   CGO_ENABLED=1 go build -o . ./cmd/marshal ./cmd/webbridge
   ./marshal daemon install
   ./scripts/dev-daemon.sh --status
   ```

   On Linux `install` enables lingering so the daemon survives logout; check
   with `loginctl show-user "$USER" -p Linger`.
3. **Build the Studio and the agent image, and install the unit.**

   ```toml
   # ~/.config/marshal/config.toml, before the line below
   [daemon]
   web_listen = "127.0.0.1:7700"
   ```

   ```bash
   ./scripts/dev-daemon.sh --install --studio
   ```

   The run builds the Studio into `share/marshal/studio` with `flutter build
   web`, generates compressed sidecars for large `.js`, `.wasm`, `.ttf` and
   `.otf` files, builds both binaries, writes the unit, enables and starts it.
   Gzip copies are always written; Brotli copies (`.br`) are written too when
   the `brotli` package is installed, and are what a browser that accepts
   Brotli downloads. Without the program the script prints one line saying so
   and leaves the Studio served with gzip only. For a manual Flutter build, run
   `sh scripts/compress-studio.sh share/marshal/studio` from the repository
   root to generate the same sidecars.
   `--install` implies a start; no separate `start` is needed.
   `--dev-image` adds the agent image in the same run. This is the one path
   that still publishes in place, and it is only for a host with no unit: once
   a daemon is installed, `--install` is refused and the normal run stages the
   pair and requests a drain instead (see "What an update does" above).
4. **Confirm it serves**, and add a host if you have another machine to reach
   (optional: with no other machine, `fleet.toml` is never needed):

   ```bash
   ./scripts/dev-daemon.sh --status
   curl -fsS http://127.0.0.1:7700/api/projects   # no credential: the listener has none

   ./marshal fleet add box you@box  # optional: writes [hosts.box]
   ./marshal daemon status          # host box (you@box): live
   ```

5. **Verify a rebuild reaches it.** Run the loop once on an idle daemon: the
   drain is accepted and activation follows, so `daemon status` reports the
   new pair and a new start time. With work in progress, the same status names
   the blockers holding activation instead.

## Retiring the old studio daemon

Before plan 3 there was a second unit, `marshal-studio.service`, running its own
`webbridge` on `127.0.0.1:7700`. One daemon now serves both the TUI and the
browser, so that unit has nothing left to do — but it is still running until
you retire it, and two bridges holding the same fleet registry is not a state to
develop in.

1. Finish or discard the agents that unit's fleet still holds. Retiring the
   unit ends them, and its fleet is not the daemon's.
2. Disable and stop it:

   ```bash
   systemctl --user disable --now marshal-studio.service
   ```

3. Remove the unit file (`~/.config/systemd/user/marshal-studio.service`, and
   `~/.config/systemd/user/default.target.wants/marshal-studio.service` if it is
   there), then `systemctl --user daemon-reload`.
4. Remove `<data>/studio/` — its `fleet.json`, log and `--state-dir`, which
   nothing reads once the unit is gone. The same directory may still hold
   `token` and `webbridge.env` from older releases; neither is read any more
   either.

`<data>` is `$MARSHAL_DATA_DIR`, else `$XDG_DATA_HOME/marshal`, else
`~/.local/share/marshal`. On macOS there is no unit: stop the second
`webbridge` process and remove the same directory.

## Troubleshooting

| Symptom | Cause and fix |
|---|---|
| `dev-daemon.sh` exits non-zero after "did not answer" | It tails `$data_dir/daemon/webbridge.log`; also `systemctl --user status marshal-daemon`. Usually a missing `webbridge` beside `marshal`. |
| `dev-daemon.sh` says the daemon "is not answering" and stops | The unit is installed but nothing answers on the socket. Start it (`marshal daemon start`) and run the loop again; the loop will not replace the binaries a live service would re-exec, and it will not restart it unattended. |
| `dev-daemon.sh` says the daemon "does not serve durable restarts" | That build has no `durableRestartDrain`, so nothing can be staged and activated under it. It is the explicit first-adoption case: see `docs/daemon/durable-restart-first-adoption.md` (stage a candidate, then `marshal daemon install --adopt-generation`). |
| `--install` is refused although the checkout moved | A unit already exists, so rewriting it would restart a live daemon. Stop the daemon first, or use the first-adoption procedure. `--install` is only the first install, on a host with no unit. |
| The loop printed a pair ID but the daemon still runs the old build | That is `--no-restart`, or a drain still waiting on a blocker. `marshal daemon status` names the phase and the blockers; `marshal daemon restart --drain --target PAIR_ID` is the request, and `--cancel-drain ID` withdraws it before activation commits. |
| Studio answers `401` | Not Marshal: the listener holds no secret, so a `401` comes from the proxy in front of it. Sign in there again (D13). |
| Studio serves but spawns fail | No `ghcr.io/marshal/agent:latest`; run `--dev-image`. `--status` says when it is missing or stale. Or the runtime is rootful: agents need rootless podman or docker on Linux, and a rootful one answers 501. |
| Agent exits with `GLIBC_2.x not found` | The dev image's base is older than the host's libc; rebuild with `--build-arg BASE_IMAGE=<host-matching image>`. |
| `--install` refuses to write a unit | `MARSHAL_CONFIG_DIR`/`MARSHAL_DATA_DIR`/`XDG_*` point outside `$HOME`. The unit bakes those paths, so it would outlive a temp dir. Unset them, or pass `--force` deliberately. |
| Version line unchanged after a rebuild | Two `+dirty` builds of one commit share a version; compare the pair ID in the staging receipt and the start time in `daemon status`. |
| `--dev-image` says the build context is wrong | The script copies only the marshal it built into a temp context on purpose: the repo root would hand `app/build` and `.marshal/worktrees` to the runtime. |
| `dev-daemon.sh` says it has no Flutter toolchain | `--studio` needs `flutter build web` from `app/`, and Flutter 3.50+; the Node toolchain left with F8. It looks for `flutter` on PATH, then for `fvm` (`fvm flutter`, which is how a version-managed machine has Flutter without it being on PATH). Install one of them, set `FLUTTER` to the command that runs Flutter, or drop `--studio` to rebuild the binaries only. |
| The Studio's routes answer `503` | The daemon found no `share/marshal/studio`. The page it serves names every directory it looked in; build them with `dev-daemon.sh --studio`, or reinstall Marshal. No restart is needed once they are there. |
