# Running Marshal on a server

A server is a Linux machine that runs Marshal's daemon as its user's service,
reached over SSH from a laptop and, when you want a page, by a browser through
the proxy you put in front of it.

## What a server is

A server runs the same daemon a laptop runs: there is no server build and no
server mode (one-daemon D5). Install Marshal with `install.sh` or Homebrew,
then install the daemon.

```bash
curl -fsSL https://raw.githubusercontent.com/alecpullen/marshal/main/scripts/install.sh | sh
# or: brew install alecpullen/tap/marshal
marshal daemon install
```

`install.sh` runs `marshal daemon install` itself; after Homebrew, run it once
by hand. It writes the systemd user unit, starts it, and turns on linger for
your user, so the daemon outlives a logout; `--no-linger` leaves linger alone.

## One server, several daemons

Three shapes put more than one daemon on one machine, and they do not carry
the same authority. Choose the weakest one that solves the problem.

### One daemon, many projects

This is the default and needs no new flags. One daemon owns every checkout it
serves: `marshal daemon install` once, and add projects with the Studio, with
`marshal daemon pin <dir>`, or by attaching a session. Projects share the
daemon's config, provider credentials, trust store, snapshots and session
history. That is usually what one operator wants: one place to configure a
model, one trust decision per repository, one place sessions are listed.

### A separate OS account per independent daemon

Two daemons that must not reach each other's files, credentials or sessions
belong in two OS accounts. Run `marshal daemon install` as each account (or
put an explicit `User=`/`session` around the service). The operating system
supplies the boundary: file modes, the account's own keychain or secret
store, its own home, its own sockets, and its own service manager domain.
Nothing in Marshal is asked to enforce it. This is the only shape that is a
permission boundary.

Each account's daemon keeps the unnamed service label and paths described
above, so today's installer and documentation apply unchanged. An operator
who needs both a per-account install and a second daemon in one of those
accounts combines this shape with the next one; the account boundary still
comes from the OS account.

### Named instances in one account

A **named instance** is a second, independent daemon under the same account.
It is *operational* separation: its own service, config, data, socket, host
registry, projects directory, secrets key and ports, so two daemons do not
fight over any of them. It is **not** a permission boundary: both daemons run
with the same user's authority, so one can read the other's files and
credentials, and either can reach anything that user can. Use this shape to
run two configurations side by side — a staging daemon beside production, a
different provider setup, a different projects root — not to isolate
untrusted work. Use separate OS accounts for that.

```bash
marshal daemon install --instance staging
marshal daemon status  --instance staging
marshal daemon restart --instance staging
marshal daemon uninstall --instance staging
```

With no `--instance`, every command behaves exactly as it did before named
instances existed: the same `marshal-daemon.service`, `dev.marshal.daemon`
label, `~/.config/marshal`, `~/.local/share/marshal/daemon`, socket, registry,
identity and `~/projects`. A named instance changes each of those in one
predictable way:

| What | Default | `--instance staging` |
|---|---|---|
| systemd unit | `marshal-daemon.service` | `marshal-daemon-staging.service` |
| launchd label | `dev.marshal.daemon` | `dev.marshal.daemon.staging` |
| config | `<config>/config.toml` | `<config>/instances/staging/config.toml` |
| fleet.toml | `<config>/fleet.toml` | `<config>/instances/staging/fleet.toml` |
| data | `<data>/marshal` | `<data>/marshal/instances/staging` |
| daemon directory | `<data>/marshal/daemon` | `<data>/…/instances/staging/daemon` |
| control socket | `<daemon>/marshal.sock` | `<daemon>/marshal.sock` under the instance directory |
| instance identity | `<daemon>/state/instance-id` | its own `<daemon>/state/instance-id`, minted on first boot |
| host registry | `<daemon>/fleet.json` | the instance's own |
| tunnels | `<daemon>/hosts/` | the instance's own |
| secrets key and store | `<daemon>/secrets.key` | the instance's own key and store |
| default projects dir | `~/projects` | `~/projects/staging` |
| web listener | the config's `daemon.web_listen` | the instance's config; `"unix"` puts `web.sock` in its daemon directory |

`<config>` and `<data>` are the account's configured directories. A named
instance's unit carries `MARSHAL_CONFIG_DIR` and `MARSHAL_DATA_DIR` for its
own, so the daemon and everything it spawns — the refresh helper, the tunnel
helper, project children — read the same namespaced config, trust store, model
cache and secrets store.

The instance's stable identity is minted in its own state directory the first
time its daemon answers. It is never copied from a sibling, so the default and
staging instances are different owners even though one operator runs both.

A named instance starts with no config. Copy the default's only when you mean
to, with an explicit import; nothing is copied automatically, and an import
never overwrites an instance that already has a config:

```bash
marshal daemon install --instance staging --import-config
marshal daemon install --instance staging --studio --studio-url https://staging.example.com
```

That second command is also the reminder that the published endpoints are
per instance: give each daemon its own `daemon.web_listen` and
`daemon.web_url`, and its own `daemon.preview_listen`/`daemon.preview_url`.
Two instances cannot share a socket, a port, a projects directory or a service
label: `install` and `start` refuse the collision before writing or starting,
naming the instance that already has it.

Client commands take the same selector. `marshal attach --instance staging`
attaches to staging's daemon; `marshal fleet --instance staging` shows its
fleet; `marshal studio --instance staging --print` prints the address staging
publishes. Plain `marshal` still starts on the default instance.

### Reaching a named instance from a laptop

A host alias reaches one daemon on one SSH destination. When two aliases share
a destination, each has to say which daemon it reaches:

```bash
marshal fleet add box         you@box                       # that machine's default daemon
marshal fleet add box-staging you@box --instance staging    # the staging instance there
```

The `instance` field is written into `fleet.toml`. Selecting a destination
without naming a daemon is refused when two aliases reach it, rather than
guessing.

A host alias may name a remote instance, and the tunnel carries it. The local
daemon's status probe runs `marshal daemon status --instance NAME` on the far
machine, so the socket it forwards is that instance's own and not the
destination's default. `marshal fleet --host box-staging` and
`marshal attach --host box-staging` therefore open the staging daemon, the two
aliases above bind two separate local sockets, and `marshal daemon status`
reports the instance beside the host. An alias that names no instance — or
names `default` — reaches that destination's default daemon exactly as before.

```bash
marshal fleet --host box-staging
marshal attach --host box-staging
ssh you@box 'marshal daemon status --instance staging'   # the same daemon, without a tunnel
```

## Workspace agents

An agent with a workspace runs in a container (D4), which needs a rootless
runtime: rootless Podman or rootless Docker, on the daemon user's `PATH`. A
rootful runtime is refused rather than used, and the refusal names the fix:
`docker runs as root, and a daemon on the host needs a rootless runtime on
Linux (rootless Docker or Podman)`. Every other agent is a host process and
needs no runtime at all: a plain local agent runs on its project's child, and
the control agent is the fleet's own child — a host process working from
`<state>/control`, holding the sessions that are not tied to a running project
agent.

`marshal daemon status` names what the daemon serves: its `studio:` line is
the directory the Studio is served from, and its `web:` line is where the web
listener bound (`web: off` when it serves none).

## Reaching it from a laptop

A host is an SSH destination (D6–D9). On the laptop:

```bash
marshal fleet add box you@box.example.com
marshal fleet --host box
```

`fleet add` writes the host's table to `~/.config/marshal/fleet.toml` — mode
`0600`, comments kept — and waits for the laptop's daemon to report it. Add
`--marshal PATH` for a remote binary that is not on `PATH`, and `--no-notify`
to leave that host's desktop notifications off. The laptop's daemon keeps one
`ssh -N` per host and reports it in `marshal daemon status`, as `host box
(you@box.example.com): live`, or `down` with ssh's last line beside it.

The SSH has to work without a prompt (A1–A3):

- OpenSSH 6.7 or later at both ends, with `AllowStreamLocalForwarding yes` on
  the server (the default): the tunnel forwards a unix socket.
- A key the service can use unattended — one with no passphrase, or one an
  agent it can reach holds — and the server's key already in `known_hosts`.
  ssh runs with `BatchMode`, so a prompt is a failure whose message
  `marshal daemon status` reports as the host's last error.
- `marshal` on the remote's non-interactive `PATH`, or its path in the host's
  table: `marshal = "/home/you/.local/bin/marshal"`, or `--marshal` above.

Then `marshal fleet --host box` opens that daemon's fleet.

## A browser

`marshal daemon install --studio` sets `web_listen = "unix"` for you, when it is
not already set, and prints the proxy line for the listener it ends with.
`marshal daemon install --studio-url https://marshal.example.com` sets `web_url`
once your proxy has an address, and running it again changes it; it refuses an
address with no listener, so pass `--studio` in the same run or set `web_listen`
first. A plain `marshal daemon install` says nothing about the Studio and leaves
both keys alone, so hand-edited values stay in charge.

The daemon serves the Studio and its API, and authenticates no browser: the
proxy you put in front of it does (D10, D13). In
`~/.config/marshal/config.toml`:

```toml
[daemon]
web_listen = "unix"          # web.sock beside the daemon's socket, mode 0600
web_url = "https://marshal.example.com"
preview_listen = "127.0.0.1:7790"
preview_url = "https://preview.example.com"
```

A project added from the Studio — blank, cloned, or a folder already on the
host — goes in `projects_dir` (default `~/projects`) under the name the Studio
gives it; set it, and reinstall, to put them elsewhere. A clone runs as the
daemon's user, with that user's git config, SSH keys and credential helpers
([new-project](studio-flutter/new-project.md)).

`web_listen` is `unix`, an absolute socket path, or a loopback address; any
other address is refused at start. `web_group` makes a socket `0660` in that
group for a proxy that runs as another user, and needs an absolute path, since
the daemon's directory is private. `web_url` is the address the proxy
publishes, and it is the daemon's public URL too: `marshal studio` opens it,
and the unit passes it as `--public-url`.

Tailscale Serve, which authenticates the tailnet for you:

```bash
# web_listen = "127.0.0.1:7700"; web_url = "https://box.<tailnet>.ts.net"
tailscale serve --bg 7700
```

To name the tailnet user who made each change, point `tailscale serve` at a
unix web listener instead of the loopback port. `tailscale serve` adds
`Tailscale-User-Login` and `Tailscale-User-Name` to each request it proxies,
and a unix web listener trusts a header the operator names
([who-did-what](who-did-what/audit-wording.md) D9). In
`~/.config/marshal/config.toml`:

```toml
[daemon]
web_listen = "unix"          # web.sock beside the daemon's socket, mode 0600
web_url = "https://box.<tailnet>.ts.net:8443"
web_identity_header = "Tailscale-User-Login"
web_identity_name_header = "Tailscale-User-Name"
```

Then reinstall the unit and publish the socket:

```bash
marshal daemon install      # writes the identity flags into the unit
tailscale serve --bg --https=8443 \
  unix:/home/you/.local/share/marshal/daemon/web.sock
tailscale serve status       # shows the 8443 entry beside whatever owns 443
```

`web_listen = "unix"` puts `web.sock` beside the daemon's socket; an absolute
socket path works too. Tailscale 1.102.5 proxies to a unix socket on Linux and
macOS: on Linux `tailscaled` runs as root, which the socket's `0600` mode
admits; on macOS it runs as the app's user, which owns the socket. Other local
accounts cannot open it, so the header arrives only from the proxy. `web_url`
must still be the address `tailscale serve` publishes: it forwards with
`Host: localhost`, while the browser's `Origin` on a state-changing request is
the tailnet address, which the listener answers only when `web_url` names it. A
request from a tagged device carries no `Tailscale-User-*` header and stays
unidentified. If port 443 is free, drop `--https=8443` and the port from
`web_url`; remove the entry with `tailscale serve --https=8443 off`.

## Sharing a factory with a team

A small team can work one factory, and the bridge knows who did what. Turn names
on first: the identity headers above ("To name the tailnet user who made each
change") are what let the Studio tell its owner from anyone else. Without them
every browser on the web is the same unnamed caller: a hold still stops the
factory and every agent, but the Studio cannot tell whose hold it is, so it asks
everyone to confirm before acting.

Give each person a token of their own, from `marshal client add` or the Studio's
Settings › Clients. An MCP client is known by its token's name, and its record
may name the person using it (`person` on the client): a hold that client makes
shows that person as the hold's `for`, so a teammate reading the Factory floor
can see whose hold it is. A teammate who needs to work on the item's branch
outside the factory holds it first, works there, and releases it when finished.
Marshal's own session may hold and release its own holds, and never takes another
person's over.

What a hold does and does not prevent. While it stands the factory starts
nothing on the item: no worker, publish, update from main, draft or ready
change, reminder, or automatic retry. Everyone else's commands that change the
item are refused until the owner releases it or someone takes it over. It does
not stop a person from pushing to the repository: anyone who can push still can,
and the factory notices the push and never overwrites the branch. It is not a
permission system: a hold is attribution and a lock against accidents, and
whoever may take a hold over may act on the item. And it does not hold a whole
project: *Pause the factory* does that.

Caddy, with whatever auth module you pick:

```
marshal.example.com {
	reverse_proxy unix//home/you/.local/share/marshal/daemon/web.sock
}
```

Let `/hooks/`, `/status/` and `/mcp` through without the proxy's login: each
of them carries its own credential.

Set `web_url` to exactly the address the proxy publishes. The web listener
answers only that host and the loopback names, and refuses a state-changing
request another site's page made. A misconfigured proxy is recognisable: a
wrong `Host` is refused with `this daemon does not answer to host <host>; set
[daemon] web_url to the address the proxy publishes (docs/one-daemon/design.md
D13)`, a cross-site write with `cross-site request refused`, and an `/api/`
body that is not JSON with `the API takes application/json`.

Turn response buffering off for `/api/`: the event streams must flush as they
are written. nginx spells it `proxy_buffering off;`, and Caddy
`flush_interval -1` in the `reverse_proxy` block.

Keep the proxy's idle timeout above 30 s. The streams send a heartbeat every
25 s, and a shorter timeout severs a session's stream while it sits quiet.

A proxy that answers an expired session with a redirect to its login page is
read by the Studio as signed out — `signed out: reload to sign in again` — and
a reload signs in again.

### Previews behind a proxy

Previews are published on a second hostname (D11): set `preview_listen` to a
fixed loopback port and publish it, and set `preview_url` to the origin
preview links name.

With wildcard DNS and a wildcard certificate — Caddy on a DNS challenge, or
Cloudflare — make `preview_url` a template,
`"https://p{token}.preview.example.com"`, and each preview gets an origin of
its own:

```
# wildcard DNS, and one wildcard certificate from a DNS challenge
*.preview.example.com {
	tls { dns cloudflare {env.CLOUDFLARE_API_TOKEN} }
	reverse_proxy 127.0.0.1:7790
}
```

With one hostname, as Tailscale Serve gives, set a plain `preview_url` on a
second port instead. Previews then share that origin, which is still not the
Studio's.

Previews carry their own token, so let the preview hostnames past the proxy's
login, as `/hooks/` is.

A forwarded host's previews come through this daemon, which relays them over
the host's tunnel, so the host publishes nothing. Both daemons need this
version.

## Verifying a server

`marshal daemon check` answers the one question provisioning is actually about:
can a browser on another device use this host? Run it as the account that runs
the daemon:

```bash
marshal daemon check            # one block per check, with the next step
marshal daemon check --json     # the same report as one document
marshal daemon status --json --checks   # the status document, plus the checks
```

It reports **eight separate checks**, because they are set up in eight different
places and fixing one is not evidence about another:

| Check | What it reads | Where it is set |
|---|---|---|
| Service identity and boot policy | the installed unit or agent, and Linux's linger bit | `marshal daemon install`, the service manager |
| Web listener and socket ownership | the bound listener, and the socket's mode and owner | `[daemon] web_listen`, `web_group` |
| Public Studio origin | the address the proxy publishes, and whether the listener answers that `Host` | `[daemon] web_url`, the proxy |
| Proxy login | the operator's sign-in page in front of the daemon | the proxy |
| API stream heartbeat | `GET /api/events` answered as a stream | the daemon, the proxy's buffering and timeouts |
| Independent preview origin | a preview listener, and an origin not the Studio's | `[daemon] preview_listen`, `preview_url` |
| Remote SSH readiness | each host's tunnel, and plan 2's remedy when it is down | `fleet.toml`, this machine's `ssh` |
| Provider readiness | each provider's endpoint, key or stored token, and the credential store | the user config, the daemon's account's keyring |

Each check is one of five states: `ok`, `warn` (works, but something is missing
that the operator will want), `fail` (this host cannot serve what it claims),
`unknown` (this host cannot tell) and `unverified` (only something outside this
host can prove it).

**Checks a browser has to prove.** Two are marked `(proved by a browser on
another device)`: the proxy login and the stream heartbeat. A host-side answer
for those is evidence, never proof — a request that leaves and re-enters through
the proxy, from a device that is not this host, is what proves them. Open the
published address in a private window on the device you mean to use, and sign in
when the proxy asks. The setup checks are also shown in the Studio's connection
check (`flutter run -t lib/gallery_main.dart --dart-define=connection-check=true`),
which reads the sanitized report from `GET /api/daemon`.

The report never carries a credential. A check about a key says whether one is
present, a check about a subscription says whether a token is stored, and a
check about a store says whether it could be opened — never what any of them
holds. Nothing in it is a URL with a token in it, and nothing is written to the
daemon's log.

A `fail` makes the command exit non-zero, after printing the report: a scripted
check can branch on it, and a person still reads why.

## Two recipes

### A private network (Tailscale, WireGuard, a LAN)

The network authenticates the device, so the daemon's listener can be a loopback
port and no second login is needed. Loopback is the only address the listener
accepts, because it carries the daemon's full authority (D3).

```bash
# on the server, as the daemon's account
marshal daemon install --studio --studio-url https://box.<tailnet>.ts.net
tailscale serve --bg 7700        # 7700 is web_listen's port; see below
```

In `~/.config/marshal/config.toml`:

```toml
[daemon]
web_listen = "127.0.0.1:7700"
web_url = "https://box.<tailnet>.ts.net"
preview_listen = "127.0.0.1:7790"
preview_url = "https://box.<tailnet>.ts.net:7791"
```

Socket ownership: a loopback port is reachable by every account on the machine,
which is why the daemon only binds one. The unix-socket form (`web_listen =
"unix"`, the default `--studio` writes) is private to the account and its mode
must stay `0600`; `web_group` is the only supported way to share it, and it
needs a socket path of its own. `marshal daemon check` fails the listener check
on a socket group and other can open, or one another account owns.

Origin matching: the daemon answers only the host `web_url` names, plus the
loopback names. A wrong name is refused with `this daemon does not answer to
host …`, which the origin check reports as a failure before a browser is
involved.

### An authenticated reverse proxy (Caddy, nginx, an SSO gateway)

The proxy authenticates the browser, so the daemon trusts whoever reaches it
(D13). Everything the private-network recipe sets still applies, plus the
proxy's login.

```
# /etc/caddy/Caddyfile — Caddy, with whatever auth module you pick
marshal.example.com {
	reverse_proxy unix//home/you/.local/share/marshal/daemon/web.sock {
		# The API's event streams must flush as they are written.
		flush_interval -1
	}
}

# previews: a second hostname, on its own origin (D11)
*.preview.example.com {
	tls { dns cloudflare {env.CLOUDFLARE_API_TOKEN} }
	reverse_proxy 127.0.0.1:7790
}
```

- **Socket ownership.** Prefer the unix socket: it is `0600` in a private
  directory, so only the daemon's account and the proxy (if it runs as that
  account) can open it. A proxy running as another user needs `web_group` and an
  absolute `web_listen` path — never `"unix"`, whose socket is in the private
  daemon directory.
- **Proxy login.** Caddy's auth module, your SSO gateway's forward-auth, or
  Tailscale's own login. The operator's proxy authenticates the browser; the
  daemon has no login of its own. Let `/hooks/`, `/status/` and `/mcp` through:
  each carries its own credential. A proxy that answers an expired session with
  a redirect to its login page is read by the Studio as signed out — `signed
  out: reload to sign in again` — and a reload signs in again.
- **Origin matching.** Set `web_url` to exactly the address the proxy publishes.
  The listener refuses another `Host`, and a state-changing request another
  site's page made.
- **API streaming.** Turn response buffering off for `/api/`, and keep the
  proxy's idle timeout above 30 s: the streams send a heartbeat every 25 s.
  nginx spells it `proxy_buffering off;`; Caddy `flush_interval -1`.
- **Previews.** Publish the preview listener on a second hostname, with
  `preview_url` set to it — a plain origin, or a template
  (`https://p{token}.preview.example.com`) for an origin per preview. Previews
  carry their own token, so let those hostnames past the login.

Both recipes end with the same verification:

```bash
marshal daemon check                       # on the server, as the daemon's account
marshal studio --print                     # the published address, from the server
```

then open that address **in a private window on another device**. The proxy must
ask you to sign in, the Studio must appear after it, and a session's stream must
stay live while it sits quiet. That last step is the only thing that proves the
two browser checks.

## Adding a remote from Add Host

The Studio's plus beside *Projects* adds a project to a host, and Add Host adds
a host to this machine's fleet. Neither installs anything: a host is an SSH
destination with a daemon already running, and **a missing remote daemon is a
provisioning issue**. Marshal never installs software over SSH — the account and
the privilege are the operator's to choose. What the browser can do is start a
task on a host that is already provisioned, and tell you what is wrong when it is
not.

The bootstrap is therefore a copyable block an operator runs on the new machine.
The account that runs it is **the account the daemon will run as**: not root, and
not a different login that happens to have Marshal on its `PATH`.

```bash
# 1. On the new remote, as the account the daemon will run as.
#    install.sh runs `marshal daemon install` itself; after Homebrew, run it once.
curl -fsSL https://raw.githubusercontent.com/alecpullen/marshal/main/scripts/install.sh | sh
marshal daemon install --studio --studio-url https://box.example.com

# 2. Prove the daemon answers, as that account.
marshal daemon status --json | head -c 200
marshal daemon check

# 3. Optional: a binary that is not on the remote's non-interactive PATH.
#    (`command -v marshal` as the same account answers where it is.)
marshal fleet add box you@box.example.com --marshal /home/you/.local/bin/marshal
```

**Verify the host key before the tunnel ever runs.** The tunnel uses `BatchMode`,
so a key an operator approved in another session does not help it, and a prompt is
a failure. From the machine that will hold the tunnel, as the daemon's account:

```bash
ssh-keyscan -t ed25519 box.example.com >> ~/.ssh/known_hosts   # inspect the key first
ssh -o BatchMode=yes you@box.example.com true                  # must exit 0, no prompt
```

Then, on the local machine, add the host and retry:

```bash
marshal fleet add box you@box.example.com
marshal fleet --host box          # opens that daemon's fleet
marshal daemon check              # the SSH check reports each host, and why one is down
```

The retry check is the same command: the tunnel keeps one `ssh -N` per host and
reports it in `marshal daemon status`; the SSH check reads that report and, when
a host is down, repeats plan 2's own remedy — accept the host key for the service
account, install Marshal where that account can run it, start the daemon, or fix
what its status document says.

**Opening the central URL from a fresh device.** Install nothing but a browser.
Open the published Studio address, sign in at the proxy, and pick the project
whose host owns the checkout. A desktop that also runs a **local native Studio**
is the one case worth knowing: it discovers its own local daemon and lists it as
a separate host. That local daemon owns its own projects and history, and its
`marshal` cannot see the central one's unless it is enrolled as a host
(`marshal fleet add`). The two are not merged — the same project path on two
machines is two projects, and the Studio shows which host owns each.

## Starting without a login

`marshal daemon install` makes the daemon a **user service**, which is the right
default: it runs as you, with your config, keyring and home.

- **Linux.** The unit is `~/.config/systemd/user/marshal-daemon.service`, started
  at login and kept running across a logout by the user's linger bit — which
  install turns on unless `--no-linger`. `marshal daemon check` reads that bit
  from the service context and reports it: linger off is a `fail`
  (`the daemon stops when the last session logs out, and does not start at boot`),
  a bit that could not be read, or no logind at all, is `unknown`. With linger on
  it is `unverified`, because **a boot claim needs a cold boot** — reboot and run
  `marshal daemon check` before signing in.
- **macOS.** The installed agent is
  `~/Library/LaunchAgents/dev.marshal.daemon.plist`, in the GUI login's domain
  (`gui/<uid>`). It loads when that account signs in at the console — **not**
  when the machine boots. `marshal daemon check` says exactly that rather than
  reporting a boot policy, because there is none to report.

An operator who needs the daemon before anyone logs in installs a **boot
service** on purpose. It stays an operator action: Marshal's installer never
installs one, and nothing here asks for privilege on the operator's behalf.

```bash
# Linux, privileged, run by the operator. /etc/systemd/system/marshal-daemon.service
# runs as the configured unprivileged account, with an explicit home/environment.
sudo tee /etc/systemd/system/marshal-daemon.service >/dev/null <<'UNIT'
[Unit]
Description=Marshal daemon (boot service)
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
# The account that already runs the daemon: never root.
User=you
Environment=HOME=/home/you
Environment=PATH=/home/you/.local/bin:/usr/local/bin:/usr/bin:/bin
ExecStart=/home/you/.local/bin/webbridge \
  --socket /home/you/.local/share/marshal/daemon/marshal.sock \
  --state-dir /home/you/.local/share/marshal/daemon/state \
  --workspace /home/you/.local/share/marshal/daemon/fleet.json
Restart=on-failure
RestartSec=5

[Install]
WantedBy=multi-user.target
UNIT
sudo systemctl daemon-reload
sudo systemctl enable --now marshal-daemon.service
```

On macOS the equivalent is a `LaunchDaemon` in `/Library/LaunchDaemons/` with
`UserName` set to the same account and an explicit `EnvironmentVariables`
dictionary for `HOME` and `PATH`; it runs before login, which is the point.

**Rollback is scoped to what was added.** The user service is untouched, so
removing the boot service returns the machine to exactly what `marshal daemon
install` made:

```bash
# Linux
sudo systemctl disable --now marshal-daemon.service
sudo rm /etc/systemd/system/marshal-daemon.service
sudo systemctl daemon-reload
# macOS
sudo launchctl bootout system/dev.marshal.daemon-boot
sudo rm /Library/LaunchDaemons/dev.marshal.daemon-boot.plist
```

**Cold-boot proof is required before this is called working.** Enabling a unit is
not evidence that it started the daemon. The test is: enable the boot service,
reboot, and — **without logging in** — reach the daemon from another machine
(`ssh you@box 'marshal daemon status'`, `marshal fleet --host box`, or the
published Studio address). Until that has been run on your host, the claim is
**unproven**, and `marshal daemon check` reports the boot policy as
`unverified` for the same reason. No cold boot was run for this document on
Linux or macOS, so both boot-service claims here are **unproven**; what would
prove them is exactly the test above, once per platform.

## Providers on a server

The daemon runs agents as its own account, so a provider must be usable **from
that account's context**, not from an interactive terminal that happens to be
logged in. `marshal daemon check` reports each configured provider separately,
and the credential store they depend on.

**Local (Ollama, a loopback OpenAI-compatible server).** Nothing but the
endpoint: the check asks it and reports the address when it does not answer.
There is no key to be missing.

**An API key.** The key has to resolve for the daemon's account — a literal
`api_key`, an `api_key_env` variable in the daemon's unit environment, or a
secret stored in the daemon's own store. Settings › Models writes to that store,
which is what makes a key entered in the Studio reach the daemon. A key that is
present but whose endpoint is unreachable is a warning, not a failure: the key is
not what went wrong.

**A Codex subscription, and the keyring.** Subscription tokens are kept in the
store chosen by `[credentials] sign_ins` in the user config: `"auto"` (the
default), `"keychain"` (never a file) or `"file"` (always the private file).
On Linux, auto uses the OS credential store (`marshal:provider:<name>`) when it
can save the token and read it back within five seconds, and otherwise keeps
it in a private file under `<data dir>/sign-ins/` (`0600` in a `0700`
directory). The file is not encrypted; anything running as the daemon's
account can read it. A keyring that prompts or hangs counts as unable, and a
file or directory other users can read is refused, not repaired. On macOS and
Windows auto only uses the keychain.

- A subscription whose token is stored reports whether it is in a private file
  or the keyring: `signed in, kept in a private file` or `signed in, kept in
  the keyring`.
- Only where no place would take a sign-in — `sign_ins = "keychain"`, or a
  platform with no file fallback — does the check report `no credential
  store`, and it ends by naming the setting: `Set sign_ins = "file" under
  [credentials] to keep it in a private file.`
- A store that opens but holds no token reports `no stored token`, which is the
  ordinary "not signed in yet" state.

**Signing in, with a code on any device.** The usual subscription sign-in uses
a short code: the Studio's **Add provider › ChatGPT subscription** (or **Sign
in again** on the Connections row) and the TUI's connect panel both show a page
and a code, and a person opens the page on any device and approves it there.
The daemon runs the sign-in, so the browser need not be on its machine or have
a route to its loopback listener. In the TUI press `c` on the sign-in step to
switch to a code; a session with no display (`DISPLAY` and `WAYLAND_DISPLAY`
both unset on Linux) starts with one by itself. The code lasts fifteen minutes.

**Or over an SSH forward, with the browser loopback.** The browser flow
redirects to a loopback listener on the server (ports 1455, then 1457, at
`/auth/callback`). It runs in the TUI's connect panel — Settings › Models,
"Sign in" — on the host, as the daemon's account, and the panel shows the
authorization URL it opened. From your own machine, forward those ports and open
that URL in the browser you already have; the callback lands on the server's
listener and the token is written to the server's store, for the daemon's
account:

```bash
# from your laptop; the daemon's account on the server is `you`
ssh -N -L 1455:127.0.0.1:1455 -L 1457:127.0.0.1:1457 you@box.example.com
# in another terminal, on the server, as that account:
ssh -t you@box.example.com 'marshal'    # Settings › Models › Sign in, then open the URL it shows
```

Keep the forwarding session open until the TUI reports the sign-in finished.

**Token material stays off every report.** No token, key, password or
authorization code appears in `marshal daemon check`, in `status`, in
`GET /api/daemon`, or in the daemon's log. The one exception is a protocol's own
one-time authorization parameter on its designated endpoint — the OAuth
callback's `code`, on the loopback listener, for the length of that exchange. A
check reports presence, never value.

## MCP clients

On the server, inside the project, one command connects Claude Code or
Antigravity: it creates a client and grants it the project, saves the
credential, registers the server and installs the marshal-factory skill. It
lists the changes and asks first; `--print` changes nothing:

```bash
marshal mcp setup claude-code
marshal mcp setup antigravity
```

For another MCP client, or by hand, it runs `marshal mcp --credential-file
PATH`, which relays the client's stdin and stdout JSON-RPC to `/mcp` over the
daemon's socket. The file is the `0600` credential Settings › Access shows
once. From another machine, make `ssh box marshal mcp --credential-file PATH`
the client's command.

## The agent image

Unchanged: workspace agents run the image in
[`docs/AGENT-IMAGE.md`](AGENT-IMAGE.md), which covers building it and
declaring a per-project one.

## Moving from the containerized bridge

A machine that ran the retired containerized bridge moves over in four steps:

1. Finish or discard the agents that bridge still holds.
2. Stop the compose stack: `docker compose down`.
3. Install the daemon on the host, as above.
4. The old `marshal-state` volume is not read by the daemon on the host, and
   can be deleted once nothing in it is wanted.

## Outbound Web Push policy

A device subscription (`docs/remote-studio/plans/05-notifications.md`, task 2)
lets the daemon make an outbound HTTPS request to a URL a browser supplied, so
the destination is governed by a policy rather than trusted. The policy is
enforced when a subscription is registered and **again on every send**: a
record changed on disk, or a browser that later presents a different endpoint,
cannot make the daemon post somewhere the policy would refuse.

A destination must be:

- **https**, and nothing else. There is no plaintext variant of a push service.
- **the default port** (`https://…` or an explicit `:443`). Apple, Mozilla,
  Google and Microsoft all serve push on 443.
- **a public host name**: at least one dot, no address literal (an IPv4 or IPv6
  literal is refused, so a subscription cannot point the daemon at its own
  network), and not under `.local`, `.internal`, `.localhost`, `.invalid`,
  `.example` or `.test`.
- **free of a user name and a fragment**. A push resource carries neither.

The request itself is fixed: a single `POST`, a 10-second timeout, TLS
verification at the Go default (no `InsecureSkipVerify` in any configuration),
and **redirects are refused** — a `3xx` is a failed delivery, never a
forwarding address, so a push service cannot bounce a message to an origin the
subscription never named. Only the status code is kept: the push service's body
and reason phrase are never recorded or logged.

Outcomes are classified once the answer arrives:

| Answer | What the daemon does |
| --- | --- |
| `2xx` | delivered; nothing further |
| `404`, `410` | the subscription is gone: it is removed, and never retried |
| `429`, `5xx`, transport failure | retried with the notifier's backoff; the device is kept |
| any other `4xx` | a permanent refusal; the device is kept and the failure reported |

### What is stored, and where

- The **private application server key** (VAPID, RFC 8292) and each
  subscription's **endpoint, `p256dh` and auth secret** are credentials. They
  are written to the daemon's secret store — `--secrets local` keeps them
  AES-256-GCM sealed in `<state>/secrets/store.json`, mode `0600`, under a key
  file that must be `0600` and outside the state directory; `--secrets openbao`
  keeps them in OpenBao — and no route ever returns them.
- `<state>/push.json` holds only what the Studio shows: the opaque destination
  ID, the name the person gave the device, its event filters, when it
  subscribed, and whether the application key has rotated since. It is written
  atomically with mode `0600`. A backup of the state directory therefore carries
  device names, not credentials.
- The application server **public** key is not a secret: it is what a browser
  passes to `pushManager.subscribe`, and `GET /api/push` answers it so the
  Studio can subscribe. Rotating the key pair (`POST /api/push/key/rotate`)
  marks every device as needing to enable notifications again, because RFC 8292
  §4.2 restricts a subscription to the key it was created with; nothing is
  delivered to a device that has not re-subscribed.

## The factory journal

The factory keeps its items in `<state>/factory/v1/journal.jsonl`. Every record
holds one item version whole, so the file grows with the work. When a journal is
over 64 MiB and over four times the bytes of the newest record per item, the
daemon rewrites it at the next start, before it serves anything:

- the new file begins with one `base` record, then one `snapshot` per item at
  its current version, then an `index` of every request the daemon has seen;
  ordinary records follow as before (journal format 2);
- the rewrite is written to `journal.compact.tmp`, synced, and replayed in
  memory to check it gives the same items and request IDs; only then is the old
  file renamed to `journal.<UTC timestamp>.jsonl` and the new one moved into
  place;
- one previous journal is kept. An older one is removed at the next compaction.

Compaction runs under `owner.lock` at start, so it never happens while the
daemon is serving. A crash at any point leaves a complete journal under the name
the daemon opens: a leftover `journal.compact.tmp` is promoted if the journal's
name is missing, and removed if the journal is there.

`MARSHAL_FACTORY_COMPACT=never` turns compaction off; `=always` forces it at the
next start, whatever the size. `always` is how to compact a small journal on
purpose, and how to rehearse a compaction on a copy of a state directory before
deploying.

**Rolling back across format 2.** A daemon that predates compaction refuses a
format 2 journal as corrupt, so rolling back to an older build needs the kept
journal: stop the daemon, move `journal.jsonl` aside, move the newest
`journal.<timestamp>.jsonl` back to `journal.jsonl`, and start the older build.
The kept file is the complete journal as it stood before the rewrite. Rolling
forward again compacts it once more.

