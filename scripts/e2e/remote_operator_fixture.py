"""The remote-operator fixture: two daemons, a real SSH path, two proxied origins.

Group J needs a deployment, not a single daemon: a home daemon that owns the
fleet and the published Studio, an execution host's daemon it reaches over a
real SSH forward, and two origins behind a proxy that authenticates the
operator. This module builds that out of the suite's own materials and the
standard library only, and tears every process down again — including after a
failed assertion.

What is real, and what is a fixture stand-in:

- both daemons are the real `webbridge` binary, each with a private HOME,
  config, data and state directory, its own unix socket and its own preview
  listener;
- the SSH path is a real disposable `sshd` on a free loopback port with a
  throwaway key pair, addressed through a private `~/.ssh/config` — the same
  shape `internal/tunnels/sshd_linux_test.go` uses. The home daemon runs the
  production tunnel helper (`marshal daemon tunnels`, started by `--tunnels`),
  so the forward, its readiness probe and its host report are the shipped
  ones;
- the remote `marshal` the tunnel asks for `daemon status --json` is a fixture
  script naming the worker daemon's own socket and preview address. That is
  the one substituted piece, exactly as in the Go fixture: the traffic the
  forward carries is the real worker daemon's;
- the operator's proxy is a stdlib reverse proxy that requires a credential
  and answers 401 without it, so the authentication boundary is exercised
  rather than assumed;
- the scripted agent is `remote_operator_agent.py`, whose docstring says why
  the repository's Go-only `acptest` cannot be loaded here and what wire it
  keeps instead.

Nothing here reads or writes the developer's `~/.config/marshal`, their
`fleet.toml`, their trust store or their running daemon: every path a process
could read is inside the fixture's own root, which is a fresh temporary
directory.
"""

from __future__ import annotations

import http.client
import http.server
import json
import os
import re
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time

from e2e_client import Client

# The repository this suite runs from. The fixture's binaries and Studio are
# found here, and its fixture scripts live beside this file.
REPO_ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
E2E_DIR = os.path.dirname(os.path.abspath(__file__))

# The published names. Neither resolves: they are Host headers the daemon is
# told to answer to (--public-url) and the proxy forwards, which is exactly
# what a proxy in front of a loopback listener does.
STUDIO_HOST = "studio.test"
PREVIEW_HOST = "preview.test"

# The operator's session cookie, and the header the suite may use instead.
SESSION_COOKIE = "marshal_operator"
PROXY_TOKEN_HEADER = "X-Marshal-Proxy-Token"

# Hop-by-hop headers, which a proxy must not relay.
_HOP_BY_HOP = {
    "connection",
    "keep-alive",
    "proxy-authenticate",
    "proxy-authorization",
    "te",
    "trailers",
    "transfer-encoding",
    "upgrade",
}

# How long a daemon or the tunnel helper may take to answer before the
# fixture gives up and reports the process's own log.
_START_TIMEOUT = 60.0


class FixtureUnavailable(Exception):
    """A precondition the environment lacks, named so the group can skip."""


class FixtureBroken(Exception):
    """A fixture that started but does not route to distinct daemons."""


def _free_port() -> int:
    """A port free on 127.0.0.1 at the time of the call."""
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


def _wait_until(fn, what: str, *, timeout: float = _START_TIMEOUT, interval: float = 0.05):
    """Poll fn until it answers truthy, or raise with what was being waited for."""
    deadline = time.monotonic() + timeout
    last = None
    while time.monotonic() < deadline:
        try:
            value = fn()
            if value:
                return value
        except Exception as exc:  # noqa: BLE001 - polling tolerates transient errors
            last = exc
        time.sleep(interval)
    raise FixtureBroken(f"timed out after {timeout:.0f}s waiting for {what}" + (f": {last}" if last else ""))


def _read(path: str) -> str:
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as fh:
            return fh.read()
    except OSError:
        return ""


def _mkdir(path: str, mode: int = 0o700) -> str:
    os.makedirs(path, mode=mode, exist_ok=True)
    return path


class Context:
    """One independent browser context on the published origin.

    A context is what a browser profile holds: a credential for the proxy's
    authentication, delivered as a cookie, and nothing shared with another
    context. Two contexts on the same published origin is the plan's two
    devices.
    """

    def __init__(self, name: str, origin: str, token: str):
        self.name = name
        self.origin = origin
        self.token = token
        self.client = Client(origin)

    def request(self, method: str, path: str, body=None, **kw):
        headers = dict(kw.pop("headers", {}) or {})
        headers.setdefault("Cookie", f"{SESSION_COOKIE}={self.token}")
        return self.client.request(method, path, body, headers=headers, **kw)

    def get(self, path: str, **kw):
        return self.request("GET", path, **kw)

    def post(self, path: str, body=None, **kw):
        return self.request("POST", path, body, **kw)


class _Proxy:
    """A stdlib reverse proxy that authenticates, then relays one origin.

    It is the operator's proxy reduced to what this suite can prove: a
    credential is required and a request without one is refused with 401; the
    caller's Host is replaced with the published name, so the daemon is judged
    by the origin it is told it has, not by the loopback port it listens on.
    Every request it sees is appended to a marker file, which is what lets the
    fixture prove a request reached the origin it was meant for.
    """

    def __init__(self, name: str, upstream_port: int, public_host: str, tokens: set[str], marker: str):
        self.name = name
        self.upstream_port = upstream_port
        self.public_host = public_host
        self.tokens = tokens
        self.marker = marker
        self._lock = threading.Lock()
        self._server = None
        self._thread = None

    @property
    def origin(self) -> str:
        port = self._server.server_address[1] if self._server else 0
        return f"http://127.0.0.1:{port}"

    def start(self) -> "_Proxy":
        proxy = self

        class Handler(http.server.BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def do_GET(self):  # noqa: N802 - BaseHTTPRequestHandler's name
                proxy._handle(self)

            def do_HEAD(self):  # noqa: N802
                proxy._handle(self)

            def do_POST(self):  # noqa: N802
                proxy._handle(self)

            def do_PUT(self):  # noqa: N802
                proxy._handle(self)

            def do_PATCH(self):  # noqa: N802
                proxy._handle(self)

            def do_DELETE(self):  # noqa: N802
                proxy._handle(self)

            def log_message(self, *args):
                return

        self._server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), Handler)
        self._server.daemon_threads = True
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)
        self._thread.start()
        return self

    def stop(self) -> None:
        if self._server is not None:
            self._server.shutdown()
            self._server.server_close()
            self._server = None

    def _mark(self, line: str) -> None:
        with self._lock:
            with open(self.marker, "a", encoding="utf-8") as fh:
                fh.write(line + "\n")

    def _authorized(self, handler) -> bool:
        token = (handler.headers.get(PROXY_TOKEN_HEADER) or "").strip()
        if token in self.tokens:
            return True
        cookie = handler.headers.get("Cookie") or ""
        for part in cookie.split(";"):
            name, _, value = part.strip().partition("=")
            if name == SESSION_COOKIE and value.strip() in self.tokens:
                return True
        return False

    def _handle(self, handler) -> None:
        path = handler.path or "/"
        if not self._authorized(handler):
            self._mark(f"{handler.command} {path} 401")
            body = b'{"error":"sign in through the proxy first"}\n'
            handler.send_response(401)
            handler.send_header("Content-Type", "application/json")
            handler.send_header("WWW-Authenticate", 'Bearer realm="marshal"')
            handler.send_header("Content-Length", str(len(body)))
            handler.end_headers()
            handler.wfile.write(body)
            return
        self._mark(f"{handler.command} {path} -> {self.upstream_port}")
        length = int(handler.headers.get("Content-Length") or 0)
        payload = handler.rfile.read(length) if length else None
        headers = {
            k: v
            for k, v in handler.headers.items()
            if k.lower() not in _HOP_BY_HOP and k.lower() != "host"
        }
        headers["Host"] = self.public_host
        conn = http.client.HTTPConnection("127.0.0.1", self.upstream_port, timeout=30)
        try:
            conn.request(handler.command, path, body=payload, headers=headers)
            upstream = conn.getresponse()
            handler.send_response_only(upstream.status)
            has_length = False
            for key, value in upstream.getheaders():
                if key.lower() in _HOP_BY_HOP:
                    continue
                if key.lower() == "content-length":
                    has_length = True
                handler.send_header(key, value)
            # A stream (an event stream, a preview) has no length; closing is
            # how its end reaches the caller.
            handler.send_header("Connection", "keep-alive" if has_length else "close")
            handler.end_headers()
            while True:
                chunk = upstream.read(64 << 10)
                if not chunk:
                    break
                handler.wfile.write(chunk)
                handler.wfile.flush()
            if not has_length:
                handler.close_connection = True
        except (OSError, http.client.HTTPException) as exc:
            handler.send_response(502)
            body = json.dumps({"error": f"{self.name} proxy: {exc}"}).encode()
            handler.send_header("Content-Type", "application/json")
            handler.send_header("Content-Length", str(len(body)))
            handler.end_headers()
            handler.wfile.write(body)
        finally:
            conn.close()


class _Host:
    """One daemon's private world."""

    def __init__(self, name: str, root: str):
        self.name = name
        self.root = root
        # The daemon refuses a socket directory other users can open, so the
        # host's own root is 0700 before anything is made inside it.
        os.makedirs(root, mode=0o700, exist_ok=True)
        os.chmod(root, 0o700)
        self.home = _mkdir(os.path.join(root, "home"))
        self.config = _mkdir(os.path.join(root, "config"))
        self.data = _mkdir(os.path.join(root, "data"))
        self.state = _mkdir(os.path.join(root, "state"))
        self.cache = _mkdir(os.path.join(root, "cache"))
        self.project = _mkdir(os.path.join(root, "projects", "demo"), 0o755)
        self.studio = os.path.join(root, "studio")
        self.socket = os.path.join(root, "daemon.sock")
        self.log = os.path.join(root, "daemon.log")
        self.markers = _mkdir(os.path.join(root, "markers"))
        self.instance_id = ""
        self.preview_addr = ""
        self.web_port = 0
        self.proc: subprocess.Popen | None = None


class RemoteOperatorFixture:
    """Two daemons, one real SSH forward, two authenticated proxied origins."""

    def __init__(
        self,
        *,
        root: str = "",
        webbridge_bin: str = "",
        marshal_bin: str = "",
        studio_dir: str = "",
        build_binaries: bool = True,
        build_studio: bool = False,
        keep: bool = False,
    ):
        self.root = root
        self._webbridge_bin = webbridge_bin
        self._marshal_bin = marshal_bin
        self._studio_dir = studio_dir
        self.build_binaries = build_binaries
        self.build_studio = build_studio
        self.keep = keep
        self.home: _Host | None = None
        self.worker: _Host | None = None
        self.contexts: dict[str, Context] = {}
        self.studio_proxy: _Proxy | None = None
        self.preview_proxy: _Proxy | None = None
        self.sshd_proc: subprocess.Popen | None = None
        self.bin = ""
        self.markers = ""
        self.tokens: dict[str, str] = {}
        self.summary: dict = {}

    # -- start -------------------------------------------------------------

    def start(self) -> "RemoteOperatorFixture":
        if not self.root:
            self.root = tempfile.mkdtemp(prefix="marshal-remote-operator-")
        os.makedirs(self.root, mode=0o700, exist_ok=True)
        self.bin = _mkdir(os.path.join(self.root, "bin"))
        self.markers = _mkdir(os.path.join(self.root, "markers"))
        self._require_tools()
        webbridge = self._binary("webbridge", "./cmd/webbridge")
        self.webbridge = webbridge
        marshal = self._binary("marshal", "./cmd/marshal")
        studio = self._studio()
        self.worker = self._prepare_host("worker")
        self.home = self._prepare_host("home")
        self._stage_studio(self.worker, studio)
        self._stage_studio(self.home, studio)
        self._write_launchers(marshal)
        self._start_sshd()
        self._start_daemon(self.worker, webbridge)
        self._write_remote_marshal()
        self._write_fleet()
        self._start_daemon(self.home, webbridge, published=True)
        self._wait_for_worker()
        self._start_proxies()
        self.summary = self.verify_origins()
        return self

    def stop(self) -> None:
        """End every process and remove the fixture's tree.

        Each daemon leads its own process group, so ending the group takes the
        tunnel helper, its ssh masters and any agent child with it. The
        daemons are ended first and the proxies second: a proxy that outlived
        its daemon would answer 502 instead of the truth.
        """
        for proxy in (self.studio_proxy, self.preview_proxy):
            if proxy is not None:
                try:
                    proxy.stop()
                except OSError:
                    pass
        for host in (self.home, self.worker):
            if host is None or host.proc is None:
                continue
            proc = host.proc
            host.proc = None
            try:
                proc.terminate()
            except OSError:
                pass
            try:
                proc.wait(timeout=10)
            except subprocess.TimeoutExpired:
                try:
                    proc.kill()
                    proc.wait(timeout=5)
                except (OSError, subprocess.TimeoutExpired):
                    pass
            self._kill_group(proc)
        if self.sshd_proc is not None:
            proc = self.sshd_proc
            self.sshd_proc = None
            try:
                proc.terminate()
                proc.wait(timeout=5)
            except (OSError, subprocess.TimeoutExpired):
                try:
                    proc.kill()
                    proc.wait(timeout=5)
                except (OSError, subprocess.TimeoutExpired):
                    pass
        if not self.keep and self.root and self.root.startswith(tempfile.gettempdir()):
            shutil.rmtree(self.root, ignore_errors=True)

    @staticmethod
    def _kill_group(proc: subprocess.Popen) -> None:
        """Kill whatever is left of proc's own process group."""
        try:
            os.killpg(proc.pid, 9)
        except (OSError, AttributeError):
            return

    # -- materials ---------------------------------------------------------

    def _require_tools(self) -> None:
        if os.geteuid() == 0:
            raise FixtureUnavailable(
                "the real-SSH fixture runs an unprivileged sshd as the account "
                "under test; as root it needs a privilege-separation directory "
                "this fixture does not own (internal/tunnels/sshd_linux_test.go)"
            )
        for program in ("ssh", "sshd", "ssh-keygen", "sh"):
            if shutil.which(program) is None:
                raise FixtureUnavailable(
                    f"the real-SSH fixture needs {program} on PATH: install openssh-server "
                    "(plan 2.1's Go fixture needs the same three programs)"
                )
        if shutil.which("/bin/sh") is None and not os.path.exists("/bin/sh"):
            raise FixtureUnavailable("the real-SSH fixture runs a shell command on the remote side")

    def _binary(self, name: str, package: str) -> str:
        given = (self._webbridge_bin if name == "webbridge" else self._marshal_bin).strip()
        if given:
            if not os.access(given, os.X_OK):
                raise FixtureUnavailable(f"{name} binary {given} is not executable")
            return os.path.abspath(given)
        local = os.path.join(REPO_ROOT, name)
        if os.access(local, os.X_OK):
            return local
        if not self.build_binaries:
            raise FixtureUnavailable(
                f"no {name} binary at {local}: build it with `CGO_ENABLED=1 go build {package}` "
                "or pass --" + name + "-bin"
            )
        if shutil.which("go") is None:
            raise FixtureUnavailable(f"no {name} binary and no go toolchain to build one")
        out = os.path.join(self.bin, name)
        proc = subprocess.run(
            ["go", "build", "-o", out, package],
            cwd=REPO_ROOT,
            env={**os.environ, "CGO_ENABLED": "1"},
            capture_output=True,
            text=True,
        )
        if proc.returncode != 0:
            raise FixtureUnavailable(
                f"building {package} failed: {proc.stderr.strip()[-800:]}"
            )
        return out

    def _studio(self) -> str:
        if self._studio_dir.strip():
            given = os.path.abspath(self._studio_dir.strip())
            if not os.path.isfile(os.path.join(given, "index.html")):
                raise FixtureUnavailable(f"--studio-dir {given} has no index.html")
            return given
        env = os.environ.get("E2E_STUDIO_DIR", "").strip()
        if env:
            if not os.path.isfile(os.path.join(env, "index.html")):
                raise FixtureUnavailable(f"E2E_STUDIO_DIR {env} has no index.html")
            return os.path.abspath(env)
        share = os.path.join(REPO_ROOT, "share", "marshal", "studio")
        if os.path.isfile(os.path.join(share, "index.html")):
            return share
        if self.build_studio:
            return self._build_studio()
        raise FixtureUnavailable(
            "no Studio build at " + share + ": build it with `cd app && flutter build web "
            "--base-href / --no-web-resources-cdn --output ../share/marshal/studio`, pass "
            "--studio-dir, or run with --build-studio"
        )

    def _build_studio(self) -> str:
        flutter = shutil.which("flutter")
        if flutter is None:
            raise FixtureUnavailable("--build-studio needs flutter on PATH")
        out = os.path.join(self.root, "studio-build")
        proc = subprocess.run(
            [flutter, "build", "web", "--base-href", "/", "--no-web-resources-cdn", "--output", out],
            cwd=os.path.join(REPO_ROOT, "app"),
            capture_output=True,
            text=True,
        )
        if proc.returncode != 0:
            raise FixtureUnavailable(
                "building the Studio failed: " + proc.stderr.strip()[-800:]
            )
        return out

    def _prepare_host(self, name: str) -> _Host:
        host = _Host(name, os.path.join(self.root, name))
        # A git repository with a distinct marker: the two hosts use the same
        # project name and the same relative path, so a check that reads the
        # marker proves which host's checkout answered.
        _write(os.path.join(host.project, "README.md"), "# demo\n\none fixture project\n")
        _write(os.path.join(host.project, "marker.txt"), name + "\n")
        _mkdir(os.path.join(host.project, ".marshal"), 0o755)
        _write(os.path.join(host.project, ".marshal", "config.toml"), "[project]\nname = \"demo\"\n")
        subprocess.run(
            ["git", "init", "-q"],
            cwd=host.project,
            env={**os.environ, "GIT_AUTHOR_NAME": "e2e", "GIT_AUTHOR_EMAIL": "e2e@example.invalid",
                 "GIT_COMMITTER_NAME": "e2e", "GIT_COMMITTER_EMAIL": "e2e@example.invalid",
                 "HOME": host.home},
            capture_output=True,
        )
        os.makedirs(host.studio, exist_ok=True)
        return host

    def _stage_studio(self, host: _Host, build: str) -> None:
        """Give each host its own Studio: the same build, its own marker.

        The index carries the host's marker, and every other entry is a
        symlink into the one build, so the daemon serves a real Studio without
        copying it twice. A served index that names the host is how a check
        proves which daemon answered the page.
        """
        marker = f"<!-- marshal-e2e-host: {host.name} -->"
        for entry in sorted(os.listdir(build)):
            src = os.path.join(build, entry)
            dest = os.path.join(host.studio, entry)
            if entry == "index.html":
                html = _read(src)
                if "<head>" in html:
                    html = html.replace("<head>", "<head>\n" + marker, 1)
                else:
                    html = marker + "\n" + html
                _write(dest, html)
            elif not os.path.exists(dest):
                os.symlink(src, dest)

    def _write_launchers(self, marshal: str) -> None:
        """Write the fixture's `marshal`: the real binary for daemon work.

        The daemon runs `<marshal-bin> daemon tunnels` and spawns
        `<marshal-bin> acp` for its agents. The tunnel helper is the shipped
        one, so `daemon` goes to the real binary; `acp` is the scripted agent.
        """
        agent = os.path.join(E2E_DIR, "remote_operator_agent.py")
        path = os.path.join(self.bin, "marshal-fixture")
        _write(
            path,
            "#!/bin/sh\n"
            'if [ "$1" = "daemon" ]; then\n'
            f'  exec "{marshal}" "$@"\n'
            "fi\n"
            f'exec "{sys.executable or "python3"}" "{agent}" "$@"\n',
            0o700,
        )
        self.fixture_marshal = path

    def _write_remote_marshal(self) -> None:
        """The remote `marshal daemon status --json` the tunnel asks for.

        This is the fixture's one stand-in: the worker daemon was started with
        an explicit socket, which its own `daemon status` would not find by
        default-instance resolution. The document names the worker's real
        socket and preview address, so the forward that follows carries the
        real daemon's traffic (internal/tunnels/sshd_linux_test.go records the
        same substitution).
        """
        path = os.path.join(self.bin, "remote-marshal")
        document = json.dumps(
            {
                "schemaVersion": 1,
                "answering": True,
                "daemon": {"socket": self.worker.socket, "previewAddr": self.worker.preview_addr},
            }
        )
        _write(path, "#!/bin/sh\nprintf '%s\\n' '" + document + "'\n", 0o700)
        self.remote_marshal = path

    def _write_fleet(self) -> None:
        config_dir = _mkdir(os.path.join(self.home.config, "marshal"))
        fleet = os.path.join(config_dir, "fleet.toml")
        _write(
            fleet,
            f'[hosts.worker]\nssh = "worker"\nmarshal = "{self.remote_marshal}"\n',
            0o600,
        )
        self.fleet_file = fleet

    # -- sshd --------------------------------------------------------------

    def _start_sshd(self) -> None:
        """Boot a disposable sshd with its own host and client keys."""
        ssh_root = _mkdir(os.path.join(self.root, "ssh"))
        home = _mkdir(os.path.join(ssh_root, "home"))
        ssh_dir = _mkdir(os.path.join(home, ".ssh"))
        host_key = os.path.join(ssh_root, "hostkey")
        client_key = os.path.join(ssh_dir, "id_tunnel")
        for key in (host_key, client_key):
            proc = subprocess.run(
                ["ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key],
                capture_output=True,
                text=True,
            )
            if proc.returncode != 0:
                raise FixtureUnavailable("ssh-keygen failed: " + proc.stderr.strip()[-400:])
        self.ssh_port = _free_port()
        fields = _read(host_key + ".pub").split()
        if len(fields) < 2:
            raise FixtureUnavailable("ssh-keygen wrote no host public key")
        _write(
            os.path.join(ssh_dir, "known_hosts"),
            f"[127.0.0.1]:{self.ssh_port} {fields[0]} {fields[1]}\n",
            0o600,
        )
        authorized = os.path.join(ssh_root, "authorized_keys")
        _write(authorized, _read(client_key + ".pub"), 0o600)
        user = os.environ.get("USER") or _account_name()
        config = os.path.join(ssh_root, "sshd_config")
        _write(
            config,
            "\n".join(
                [
                    f"Port {self.ssh_port}",
                    "AddressFamily inet",
                    "ListenAddress 127.0.0.1",
                    f"HostKey {host_key}",
                    f"PidFile {os.path.join(ssh_root, 'sshd.pid')}",
                    f"AuthorizedKeysFile {authorized}",
                    "StrictModes no",
                    "UsePAM no",
                    "PasswordAuthentication no",
                    "KbdInteractiveAuthentication no",
                    "PubkeyAuthentication yes",
                    "PermitRootLogin no",
                    f"AllowUsers {user}",
                    "PrintMotd no",
                    "UseDNS no",
                    "LogLevel VERBOSE",
                ]
            )
            + "\n",
            0o600,
        )
        sshd = shutil.which("sshd")
        if sshd is None:
            raise FixtureUnavailable("sshd is not on PATH")
        self.sshd_log = os.path.join(ssh_root, "sshd.log")
        log = open(self.sshd_log, "w", encoding="utf-8")
        self._sshd_log = log
        self.sshd_proc = subprocess.Popen(
            [sshd, "-D", "-e", "-f", config],
            stdout=log,
            stderr=log,
            start_new_session=True,
        )
        _wait_until(
            lambda: _port_open("127.0.0.1", self.ssh_port),
            f"sshd on 127.0.0.1:{self.ssh_port}",
            timeout=20,
        )
        # The client configuration: an alias naming this sshd, verified host
        # key, and the one identity it accepts. ssh reads its user
        # configuration from the passwd home rather than $HOME, so the daemon
        # reaches it through the wrapper below — the Go fixture's own device.
        self.ssh_config = os.path.join(ssh_dir, "config")
        _write(
            self.ssh_config,
            "\n".join(
                [
                    "Host worker",
                    "  HostName 127.0.0.1",
                    f"  Port {self.ssh_port}",
                    f"  User {user}",
                    f"  IdentityFile {client_key}",
                    "  IdentitiesOnly yes",
                    "  StrictHostKeyChecking yes",
                    f"  UserKnownHostsFile {os.path.join(ssh_dir, 'known_hosts')}",
                    "  GlobalKnownHostsFile /dev/null",
                    "  LogLevel ERROR",
                    "",
                ]
            ),
            0o600,
        )
        real_ssh = shutil.which("ssh")
        wrapper = os.path.join(self.bin, "ssh")
        _write(
            wrapper,
            "#!/bin/sh\n"
            'for arg in "$@"; do\n'
            '  if [ "$arg" = "-F" ]; then exec ' + real_ssh + ' "$@"; fi\n'
            "done\n"
            "exec " + real_ssh + " -F " + self.ssh_config + ' "$@"\n',
            0o700,
        )

    # -- daemons -----------------------------------------------------------

    def _daemon_env(self, host: _Host) -> dict:
        """Every path a daemon could read, pointed inside its own root."""
        env = {
            "HOME": host.home,
            "XDG_CONFIG_HOME": host.config,
            "XDG_DATA_HOME": host.data,
            "XDG_STATE_HOME": host.state,
            "XDG_CACHE_HOME": host.cache,
            "MARSHAL_CONFIG_DIR": os.path.join(host.config, "marshal"),
            "MARSHAL_DATA_DIR": os.path.join(host.data, "marshal"),
            "PATH": self.bin + os.pathsep + os.environ.get("PATH", "/usr/bin:/bin"),
            "TMPDIR": os.environ.get("TMPDIR", "/tmp"),
            # The scripted agent's files, one set per host: two agents can
            # never write one marker and make a check pass for the other.
            "E2E_AGENT_RESULT": os.path.join(host.markers, "agent.result"),
            "E2E_AGENT_PARKED": os.path.join(host.markers, "agent.parked"),
            "E2E_AGENT_PREVIEW_PORT": os.path.join(host.markers, "agent.preview-port"),
            "E2E_AGENT_PREVIEW_BODY": f"{host.name} preview marker",
            # No developer credential, proxy, SSH agent or service reaches a
            # fixture process.
            "SSH_AUTH_SOCK": "",
            "SSH_AGENT_PID": "",
            "HTTP_PROXY": "",
            "HTTPS_PROXY": "",
            "NO_PROXY": "*",
            "GIT_CONFIG_GLOBAL": "/dev/null",
            "GIT_CONFIG_SYSTEM": "/dev/null",
        }
        return env

    def _start_daemon(self, host: _Host, webbridge: str, *, published: bool = False) -> None:
        cmd = [
            webbridge,
            "--socket", host.socket,
            "--project", host.project,
            "--projects-dir", os.path.dirname(host.project),
            "--state-dir", os.path.join(host.root, "bridge-state"),
            "--marshal-bin", self.fixture_marshal,
            "--studio-dir", host.studio,
            "--egress", "off",
            "--max-concurrent", "2",
        ]
        if published:
            host.web_port = _free_port()
            cmd += [
                "--web-listen", f"127.0.0.1:{host.web_port}",
                "--public-url", f"http://{STUDIO_HOST}",
                "--preview-url", f"http://{PREVIEW_HOST}",
                "--tunnels",
            ]
        log = open(host.log, "w", encoding="utf-8")
        setattr(host, "_log", log)
        host.proc = subprocess.Popen(
            cmd,
            env=self._daemon_env(host),
            cwd=host.project,
            stdout=log,
            stderr=log,
            start_new_session=True,
        )
        client = Client("unix:" + host.socket)
        info = _wait_until(
            lambda: _daemon_info(client),
            f"{host.name}'s daemon on {host.socket}",
            timeout=_START_TIMEOUT,
        )
        if not info.get("instanceId"):
            raise FixtureBroken(
                f"{host.name}'s daemon reports no instanceId; the fixture cannot prove "
                f"which daemon answered: {json.dumps(info)[:400]}"
            )
        host.instance_id = info["instanceId"]
        host.preview_addr = str(info.get("previewAddr") or "")
        if not host.preview_addr:
            raise FixtureBroken(
                f"{host.name}'s daemon serves no preview listener; GET /api/daemon answered "
                f"{json.dumps(info)[:400]}"
            )

    def _wait_for_worker(self) -> None:
        """Wait for the tunnel helper to report the worker live."""

        def live():
            body = _daemon_info(Client("unix:" + self.home.socket))
            del body  # only the call's success matters here
            report = _json_over_socket(self.home.socket, "/api/hosts")
            hosts = report if isinstance(report, list) else (report or {}).get("hosts") or []
            for host in hosts:
                if host.get("name") == "worker" and host.get("state") == "live":
                    return host
            return None

        try:
            self.worker_report = _wait_until(
                live, "the worker host to be reported live over its tunnel", timeout=_START_TIMEOUT
            )
        except FixtureBroken as exc:
            raise FixtureBroken(str(exc) + "\n" + self.logs_tail()) from None

    def _start_proxies(self) -> None:
        """Two origins: the published Studio and previews, each authenticated."""
        self.tokens = {
            "A": "e2e-operator-a",
            "B": "e2e-operator-b",
        }
        self.studio_proxy = _Proxy(
            "studio",
            upstream_port=self.home.web_port,
            public_host=STUDIO_HOST,
            tokens=set(self.tokens.values()),
            marker=os.path.join(self.markers, "studio.requests"),
        ).start()
        preview_port = _port_of(self.home.preview_addr)
        self.preview_proxy = _Proxy(
            "preview",
            upstream_port=preview_port,
            public_host=PREVIEW_HOST,
            tokens=set(self.tokens.values()),
            marker=os.path.join(self.markers, "preview.requests"),
        ).start()
        for name, token in self.tokens.items():
            self.contexts[name] = Context(name, self.studio_proxy.origin, token)

    # -- verification ------------------------------------------------------

    def verify_origins(self) -> dict:
        """Prove each origin reaches the daemon it is meant to, before any check.

        A check that ran against the wrong daemon would pass vacuously, so the
        fixture refuses to hand out a deployment until four independent facts
        line up: the published origin answers with the home daemon's instance,
        the worker's API through the tunnel answers with the worker's, each
        host's project marker is its own, and the proxy refuses an
        unauthenticated request while recording what it relays in its own
        marker file.
        """
        studio_marker = os.path.join(self.markers, "studio.requests")
        preview_marker = os.path.join(self.markers, "preview.requests")
        before = (_lines(studio_marker), _lines(preview_marker))

        anonymous = Client(self.studio_proxy.origin)
        refusal = anonymous.get("/api/daemon")
        if refusal.status != 401:
            raise FixtureBroken(
                "the proxy answered an unauthenticated request with HTTP "
                f"{refusal.status}; the authentication boundary is not in place"
            )

        a = self.contexts["A"]
        home = a.get("/api/daemon")
        if not home.ok or not isinstance(home.body, dict):
            raise FixtureBroken(f"the published origin did not answer /api/daemon: {home.status} {home.raw[:300]}")
        if home.body.get("instanceId") != self.home.instance_id:
            raise FixtureBroken(
                "the published origin answered with a different daemon: "
                f"{home.body.get('instanceId')!r} for this fixture's home {self.home.instance_id!r}"
            )

        worker = a.get("/api/hosts/worker/api/daemon")
        if not worker.ok or not isinstance(worker.body, dict):
            raise FixtureBroken(f"the worker through its tunnel did not answer: {worker.status} {worker.raw[:300]}")
        if worker.body.get("instanceId") != self.worker.instance_id:
            raise FixtureBroken(
                "the worker through its tunnel answered with a different daemon: "
                f"{worker.body.get('instanceId')!r} for this fixture's worker {self.worker.instance_id!r}"
            )

        home_marker = _project_marker(a.get("/api/projects"))
        worker_marker = _project_marker(a.get("/api/hosts/worker/api/projects"))
        if home_marker != "home":
            raise FixtureBroken(
                f"the published origin's project marker is {home_marker!r}, not 'home'; the two "
                "hosts' checkouts are not distinguishable"
            )
        if worker_marker != "worker":
            raise FixtureBroken(
                f"the worker's project marker is {worker_marker!r}, not 'worker'; a check could "
                "pass against the wrong checkout"
            )

        # The preview origin must be a different listener from the Studio's:
        # the preview listener serves no /api.
        preview_api = Client(self.preview_proxy.origin).get("/api/daemon")
        if preview_api.status == 200:
            raise FixtureBroken(
                "the preview origin answers /api/daemon: both proxied origins reach the Studio "
                "listener, so a preview check could pass without a preview"
            )

        after = (_lines(studio_marker), _lines(preview_marker))
        if len(after[0]) <= len(before[0]):
            raise FixtureBroken("the Studio proxy recorded no request; its marker file did not grow")
        if len(after[1]) <= len(before[1]):
            raise FixtureBroken("the preview proxy recorded no request; its marker file did not grow")

        return {
            "root": self.root,
            "studioOrigin": self.studio_proxy.origin,
            "previewOrigin": self.preview_proxy.origin,
            "studioHost": STUDIO_HOST,
            "previewHost": PREVIEW_HOST,
            "previewUrl": f"http://{PREVIEW_HOST}",
            "hosts": {
                "home": {
                    "instanceId": self.home.instance_id,
                    "project": self.home.project,
                    "marker": home_marker,
                    "previewAddr": self.home.preview_addr,
                },
                "worker": {
                    "instanceId": self.worker.instance_id,
                    "project": self.worker.project,
                    "marker": worker_marker,
                    "previewAddr": self.worker.preview_addr,
                    "tunnelPreviewPort": self.worker_report.get("previewPort"),
                },
            },
            "markers": {
                "studio": studio_marker,
                "preview": preview_marker,
                "agentResult": os.path.join(self.worker.markers, "agent.result"),
                "agentParked": os.path.join(self.worker.markers, "agent.parked"),
                "agentPreviewPort": os.path.join(self.worker.markers, "agent.preview-port"),
            },
        }

    # -- lifecycle ---------------------------------------------------------

    def restart_worker(self) -> None:
        """Stop the worker daemon and start it again on its own socket and state.

        The state directory is the same, so the daemon keeps the identity it
        minted, and the tunnel's own reconnect loop is what has to bring the
        forward back. A restarted worker that reported a new instance would be
        the tunnel following a different daemon, which is exactly what the
        lifecycle check refuses.
        """
        host = self.worker
        if host is None or host.proc is None:
            raise FixtureBroken("the worker daemon is not running")
        proc = host.proc
        host.proc = None
        try:
            proc.terminate()
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=5)
        self._kill_group(proc)
        # A webbridge that did not unlink its own socket would refuse to bind
        # the same path again; removing it is the fixture's business.
        try:
            os.unlink(host.socket)
        except OSError:
            pass
        self._start_daemon(host, self.webbridge)

    # -- helpers -----------------------------------------------------------

    def markers_of(self, host: str) -> dict:
        root = (self.home if host == "home" else self.worker).markers
        return {
            "result": os.path.join(root, "agent.result"),
            "parked": os.path.join(root, "agent.parked"),
            "previewPort": os.path.join(root, "agent.preview-port"),
        }

    def logs_tail(self, lines: int = 20) -> str:
        out = []
        for host in (self.home, self.worker):
            if host is None:
                continue
            tail = "\n".join(_read(host.log).splitlines()[-lines:])
            out.append(f"--- {host.name} daemon log ---\n{tail}")
        if self.sshd_proc is not None:
            tail = "\n".join(_read(getattr(self, "sshd_log", "")).splitlines()[-lines:])
            out.append(f"--- sshd log ---\n{tail}")
        return "\n".join(out)


# -- module helpers --------------------------------------------------------


def _write(path: str, content: str, mode: int = 0o644) -> None:
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as fh:
        fh.write(content)
    os.chmod(path, mode)


def _lines(path: str) -> list[str]:
    return [line for line in _read(path).splitlines() if line.strip()]


def _daemon_info(client: Client):
    resp = client.get("/api/daemon")
    if not resp.ok or not isinstance(resp.body, dict):
        return None
    return resp.body


def _json_over_socket(socket_path: str, path: str):
    resp = Client("unix:" + socket_path).get(path)
    return resp.body if resp.ok else None


def _port_of(addr: str) -> int:
    match = re.search(r":(\d+)$", addr.strip())
    if not match:
        raise FixtureBroken(f"a daemon reported a preview address without a port: {addr!r}")
    return int(match.group(1))


def _port_open(host: str, port: int) -> bool:
    try:
        with socket.create_connection((host, port), timeout=0.2):
            return True
    except OSError:
        return False


def _account_name() -> str:
    try:
        import pwd

        return pwd.getpwuid(os.getuid()).pw_name
    except (ImportError, KeyError):
        return "root"


def _project_marker(resp) -> str:
    """The marker file of the project a /api/projects answer names.

    The marker is a file on disk, read back after the request: a request that
    reached the wrong daemon names that daemon's root, and its marker says so.
    """
    if not resp.ok or not isinstance(resp.body, list):
        return ""
    for project in resp.body:
        root = str((project or {}).get("root") or "")
        marker = os.path.join(root, "marker.txt")
        if os.path.isfile(marker):
            return _read(marker).strip()
    return ""
