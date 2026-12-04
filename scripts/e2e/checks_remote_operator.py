"""Group J — the remote operator's deployment (remote Studio acceptance, 7.1–7.2).

Every check in this group runs against the fixture
`scripts/e2e/remote_operator_fixture.py` builds: two real daemons, a real sshd
and ssh forward, two authenticated proxied origins, and a scripted agent that
parks an approval. The group is selected with `--groups J --remote-operator`;
without the flag every check skips, naming the flag, so a default run is never
mistaken for these checks having passed.

What this group proves over HTTP, and what it cannot: the suite is
standard-library HTTP, so a check asserts API answers, served documents and
assets, and files the fixture's processes write. It can prove that the
published origin is the home daemon's and that the worker's API answers
through the tunnel, that a preview link names the published preview origin
and opens the worker's preview, that a parked approval settles once, and that
a second context sees the same durable work. It cannot prove a browser
rendered anything: a Flutter tap, a 390-pixel layout, a bookmark surviving
cleared storage or a lock-screen notification all need a real browser or
device, and `scripts/e2e/README.md` says so beside the group's table row.
"""

from __future__ import annotations

import json
import os
import threading

from harness import Ctx, Skip, Suite, wait_until

# The tool call the scripted agent parks. It is the id the bridge's permission
# broker resolves on, so the check names it instead of guessing.
PARKED_TOOL_CALL = "e2e-scripted-call"

# How long a parked approval may take to appear, or a settled one to clear.
_WAIT = 30.0


def _fixture(c: Ctx):
    fixture = c.get("fixture")
    if fixture is None:
        raise Skip("group J needs the two-daemon fixture: run with --remote-operator")
    return fixture


def _lines(path: str) -> list[str]:
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as fh:
            return [line for line in fh.read().splitlines() if line.strip()]
    except OSError:
        return []


def _read(path: str) -> str:
    try:
        with open(path, "r", encoding="utf-8", errors="replace") as fh:
            return fh.read()
    except OSError:
        return ""


def _json_body(resp) -> dict:
    return resp.body if isinstance(resp.body, dict) else {}


def register(s: Suite) -> None:
    s.area("J remote operator")

    def origins_are_distinct(c: Ctx) -> None:
        """The published origin is the home daemon, the tunnel's is the worker.

        This is the group's precondition made a check: the fixture already
        refuses to hand out a deployment until these hold, but a check states
        the fact it depends on, so a future fixture change that crossed the
        wires fails here by name rather than letting later checks pass against
        the wrong daemon.
        """
        fixture = _fixture(c)
        a = fixture.contexts["A"]
        home = s.expect_ok(a.get("/api/daemon"), request="GET /api/daemon (published origin)")
        worker = s.expect_ok(
            a.get("/api/hosts/worker/api/daemon"),
            request="GET /api/hosts/worker/api/daemon",
        )
        s.expect(
            home.get("instanceId") == fixture.summary["hosts"]["home"]["instanceId"],
            f"the published origin answered {home.get('instanceId')!r}, want the home daemon "
            f"{fixture.summary['hosts']['home']['instanceId']!r}",
            request="GET /api/daemon",
            response=home,
        )
        s.expect(
            worker.get("instanceId") == fixture.summary["hosts"]["worker"]["instanceId"],
            f"the worker through its tunnel answered {worker.get('instanceId')!r}, want "
            f"{fixture.summary['hosts']['worker']['instanceId']!r}",
            request="GET /api/hosts/worker/api/daemon",
            response=worker,
        )
        s.expect(
            home.get("instanceId") != worker.get("instanceId"),
            "both origins answered one daemon: the two hosts are indistinguishable",
            response={"home": home.get("instanceId"), "worker": worker.get("instanceId")},
        )

    def proxy_requires_its_credential(c: Ctx) -> None:
        """An unauthenticated request is refused, and the refusal is recorded."""
        fixture = _fixture(c)
        from e2e_client import Client

        marker = os.path.join(fixture.markers, "studio.requests")
        before = len(_lines(marker))
        anonymous = Client(fixture.studio_proxy.origin)
        r = anonymous.get("/api/daemon")
        s.expect_status(r, 401, request="GET /api/daemon with no credential")
        s.expect(
            "www-authenticate" in {k.lower() for k in r.headers},
            "the 401 carries no WWW-Authenticate header, so a browser cannot know how to sign in",
            request="GET /api/daemon with no credential",
            response=r,
        )
        after = _lines(marker)
        s.expect(
            len(after) > before,
            "the proxy did not record the refused request in its marker file",
            response=after[-3:],
        )

    def studio_is_served_by_the_home_daemon(c: Ctx) -> None:
        """`/` through the published origin is the home daemon's Studio."""
        fixture = _fixture(c)
        a = fixture.contexts["A"]
        r = a.get("/")
        s.expect_status(r, 200, request="GET / (published origin)")
        s.expect(
            "Marshal Studio" in r.raw,
            "the published origin did not serve the Studio's index",
            request="GET /",
            response=r.raw[:200],
        )
        s.expect(
            "<!-- marshal-e2e-host: home -->" in r.raw,
            "the served index is not the home host's Studio: its marker is missing, so the "
            "published origin is answering from another daemon or another build",
            request="GET /",
            response=r.raw[:200],
        )
        s.expect(
            "<!-- marshal-e2e-host: worker -->" not in r.raw,
            "the published origin served the worker host's Studio",
            request="GET /",
        )

    def two_contexts_share_one_origin(c: Ctx) -> None:
        """A and B are independent sign-ins on the same published origin."""
        fixture = _fixture(c)
        a, b = fixture.contexts["A"], fixture.contexts["B"]
        s.expect(
            a.token != b.token,
            "the two contexts hold the same proxy credential; they are not independent sign-ins",
        )
        first = s.expect_ok(a.get("/api/daemon"), request="GET /api/daemon as A")
        second = s.expect_ok(b.get("/api/daemon"), request="GET /api/daemon as B")
        s.expect(
            first.get("instanceId") == second.get("instanceId"),
            "the two contexts reached different daemons on one origin",
            response={"A": first.get("instanceId"), "B": second.get("instanceId")},
        )
        # B is a fresh context: it has never called this daemon, and still
        # finds the work the daemon owns rather than anything local to A.
        agents = s.expect_ok(b.get("/api/agents"), request="GET /api/agents as B")
        s.expect(isinstance(agents, list), "GET /api/agents did not answer a list", response=agents)

    def tunnel_reports_the_worker(c: Ctx) -> None:
        """The worker is live because a real SSH forward carries it."""
        fixture = _fixture(c)
        a = fixture.contexts["A"]
        body = s.expect_ok(a.get("/api/hosts"), request="GET /api/hosts")
        hosts = body if isinstance(body, list) else (body or {}).get("hosts") or []
        match = [h for h in hosts if h.get("name") == "worker"]
        s.expect(
            bool(match),
            f"the home daemon reports no worker host: {hosts}",
            request="GET /api/hosts",
            response=body,
        )
        host = match[0]
        s.expect(
            host.get("state") == "live",
            f"the worker is {host.get('state')!r}, not live: {host.get('lastError') or host.get('problem')}",
            request="GET /api/hosts",
            response=host,
        )
        s.expect(
            host.get("instanceId") == fixture.summary["hosts"]["worker"]["instanceId"],
            f"the tunnel reported instance {host.get('instanceId')!r}, want the worker daemon's "
            f"{fixture.summary['hosts']['worker']['instanceId']!r}",
            request="GET /api/hosts",
            response=host,
        )
        s.expect(
            int(host.get("previewPort") or 0) > 0,
            f"the worker's preview listener is not forwarded: previewPort is {host.get('previewPort')!r}",
            request="GET /api/hosts",
            response=host,
        )

    def ownership_is_per_host(c: Ctx) -> None:
        """Each host's project marker is its own, read back after the request."""
        fixture = _fixture(c)
        a = fixture.contexts["A"]

        def marker(project_body, want: str, request: str, host: str) -> None:
            roots = [p.get("root") for p in project_body] if isinstance(project_body, list) else []
            s.expect(
                bool(roots),
                f"the {host} host listed no projects",
                request=request,
                response=project_body,
            )
            found = ""
            for root in roots:
                path = os.path.join(str(root), "marker.txt")
                if os.path.isfile(path):
                    found = _read(path).strip()
                    break
            s.expect(
                found == want,
                f"the {host} host's checkout marker is {found!r}, not {want!r}: a check could "
                "pass against the wrong host's files",
                request=request,
                response=roots,
            )
            s.expect(
                want in roots[0] or os.path.basename(os.path.dirname(str(roots[0]))) == "projects",
                f"the {host} host reported an unexpected project root {roots[0]!r}",
                response=roots,
            )

        home = s.expect_ok(a.get("/api/projects"), request="GET /api/projects")
        worker = s.expect_ok(
            a.get("/api/hosts/worker/api/projects"),
            request="GET /api/hosts/worker/api/projects",
        )
        marker(home, "home", "GET /api/projects", "home")
        marker(worker, "worker", "GET /api/hosts/worker/api/projects", "worker")
        s.expect(
            home[0].get("root") != worker[0].get("root"),
            "both hosts report one project root: the two checkouts are indistinguishable",
            response={"home": home[0].get("root"), "worker": worker[0].get("root")},
        )

    def socket_only_routes_stay_off_the_forward(c: Ctx) -> None:
        """A forwarded caller cannot reach a route only the socket serves.

        The tunnel report, project attach, pin and restart belong to the
        daemon's own socket, whose caller the kernel already proved is the
        owner. A browser reaching a host through the forward is not that
        caller, so those routes answer 404 rather than being proxied.
        """
        fixture = _fixture(c)
        a = fixture.contexts["A"]
        for path in ("/api/hosts/worker/api/daemon/hosts", "/api/hosts/worker/api/daemon/attach"):
            r = a.get(path)
            s.expect_status(r, 404, request=f"GET {path} through the forward")

    def session_parks_and_settles_once(c: Ctx) -> None:
        """One prompt, one parked approval, one durable result.

        The agent is the fixture's scripted child: on a prompt it sends exactly
        one `session/request_permission` and waits. The check waits for the
        park (the child writes the parked id), approves it through the same
        forward a browser uses, and then asserts the durable result — one line
        in the child's result file, one settled turn — and that a second
        resolution changes nothing.
        """
        fixture = _fixture(c)
        a = fixture.contexts["A"]
        marks = fixture.markers_of("worker")
        project = fixture.summary["hosts"]["worker"]["project"]
        for path in marks.values():
            if os.path.exists(path):
                os.unlink(path)

        created = a.post("/api/hosts/worker/api/sessions", {"cwd": project})
        body = s.expect_ok(created, request="POST /api/hosts/worker/api/sessions")
        agent_id = (body or {}).get("sessionId")
        s.expect(bool(agent_id), "creating a session answered no sessionId", response=body)
        c.set("worker_agent", agent_id)

        stack = s.expect_ok(
            a.get(f"/api/hosts/worker/api/sessions/{agent_id}/stack"),
            request=f"GET /api/hosts/worker/api/sessions/{agent_id}/stack",
        )
        session_id = (stack or {}).get("sessionId")
        s.expect(bool(session_id), "the stack answered no sessionId", response=stack)
        c.set("worker_session", session_id)

        # The prompt blocks in the bridge until the child answers, so it is
        # sent from a thread: the check observes the park while it is parked.
        outcome: dict = {}

        def prompt():
            outcome["response"] = a.post(
                f"/api/hosts/worker/api/sessions/{agent_id}/prompt",
                {"text": "park once for the fixture"},
                timeout=_WAIT + 30,
            )

        thread = threading.Thread(target=prompt, daemon=True)
        thread.start()

        s.expect(
            wait_until(lambda: bool(_lines(marks["parked"])), timeout=_WAIT, what="the agent to park"),
            "the scripted agent never parked an approval: no parked marker appeared",
            response=_read(marks["parked"]),
        )
        # The daemon's own view of the park, not just the child's file.
        waiting = wait_until(
            lambda: _agent_pending(a, agent_id, PARKED_TOOL_CALL),
            timeout=_WAIT,
            what="the daemon to report the parked approval",
        )
        s.expect(
            waiting,
            "the daemon never reported the agent as parked on the approval, so the Studio's "
            "Needs-you card could not show it",
            response=a.get("/api/hosts/worker/api/agents").body,
        )

        resolved = a.post(
            f"/api/hosts/worker/api/permissions/{PARKED_TOOL_CALL}", {"approved": True}
        )
        s.expect_ok(resolved, request=f"POST /api/hosts/worker/api/permissions/{PARKED_TOOL_CALL}")
        thread.join(timeout=_WAIT)
        s.expect(not thread.is_alive(), "the prompt request never returned")
        # The prompt route admits the turn and answers 202: the turn itself
        # runs in the daemon, which is why the assertions below read the
        # child's durable result rather than the HTTP answer.
        s.expect_status(
            outcome.get("response"),
            (200, 202),
            request="POST /api/hosts/worker/api/sessions/{id}/prompt",
        )

        s.expect(
            wait_until(lambda: len(_lines(marks["result"])) >= 1, timeout=_WAIT, what="the result"),
            "the approved turn wrote no durable result",
            response=_read(marks["result"]),
        )
        s.expect(
            len(_lines(marks["result"])) == 1,
            f"the approved turn wrote {len(_lines(marks['result']))} results, want exactly one",
            response=_read(marks["result"]),
        )

        # The same decision again must not execute the turn again.
        again = a.post(
            f"/api/hosts/worker/api/permissions/{PARKED_TOOL_CALL}", {"approved": True}
        )
        s.expect(
            again.status in (404, 409, 410),
            f"resolving the same approval twice answered HTTP {again.status}, so a retried "
            "decision could execute the turn again",
            request=f"POST /api/hosts/worker/api/permissions/{PARKED_TOOL_CALL}",
            response=again,
        )
        s.expect(
            len(_lines(marks["result"])) == 1,
            "the duplicate resolution executed the turn: the result file grew",
            response=_read(marks["result"]),
        )

    def a_second_context_sees_the_same_work(c: Ctx) -> None:
        """B, with no local state, finds the work the daemon owns."""
        fixture = _fixture(c)
        agent_id = c.get("worker_agent")
        if not agent_id:
            raise Skip("no worker session was created")
        b = fixture.contexts["B"]
        agents = s.expect_ok(
            b.get("/api/hosts/worker/api/agents"),
            request="GET /api/hosts/worker/api/agents as a fresh context",
        )
        match = [a for a in agents if a.get("id") == agent_id] if isinstance(agents, list) else []
        s.expect(
            bool(match),
            f"the agent {agent_id} is missing from what a fresh context finds on the worker",
            request="GET /api/hosts/worker/api/agents",
            response=agents,
        )
        s.expect(
            not match[0].get("pending"),
            "the settled agent still reports a pending request to a fresh context",
            response=match[0],
        )

    def preview_capability_names_the_published_origin(c: Ctx) -> None:
        """The daemon reports the preview origin a phone could actually open.

        F09 is that a forwarded preview may point at localhost on a phone. The
        daemon's provisioning report is where it states what a preview link
        will name, so the check reads it rather than trusting the flag alone.
        """
        fixture = _fixture(c)
        a = fixture.contexts["A"]
        body = s.expect_ok(a.get("/api/daemon"), request="GET /api/daemon")
        checks = body.get("checks") if isinstance(body.get("checks"), list) else []
        preview = next(
            (
                c
                for c in checks
                if str((c or {}).get("id", "")).lower() == "preview"
                or "preview" in str((c or {}).get("label", "")).lower()
            ),
            None,
        )
        s.expect(
            preview is not None,
            f"the daemon's report carries no preview check: {[c.get('id') for c in checks]}",
            request="GET /api/daemon",
            response=body,
        )
        s.expect(
            preview.get("status") == "ok",
            f"the daemon reports previews as {preview.get('status')!r}: {preview.get('detail')}",
            request="GET /api/daemon",
            response=preview,
        )
        s.expect(
            fixture.summary["previewUrl"] in json.dumps(preview),
            f"the preview check does not name the published origin "
            f"{fixture.summary['previewUrl']!r}: {json.dumps(preview)[:300]}",
            request="GET /api/daemon",
            response=preview,
        )
        c.set("preview_report", preview)

    def an_undeclared_preview_port_is_refused(c: Ctx) -> None:
        """A port the agent's workspace declares is not silently previewed.

        The agent's ports come from its workspace document. The fixture's
        scripted agent runs without a workspace (a workspace agent runs in a
        container, which this environment has no runtime for), so no port is
        declared — and the daemon must say that, rather than mint a link to a
        port nothing granted.
        """
        fixture = _fixture(c)
        a = fixture.contexts["A"]
        agent_id = c.get("worker_agent")
        if not agent_id:
            raise Skip("no worker session was created")
        marks = fixture.markers_of("worker")
        s.expect(
            wait_until(lambda: bool(_lines(marks["previewPort"])), timeout=_WAIT, what="the agent's preview port"),
            "the scripted agent never published a preview port",
        )
        port = int(_lines(marks["previewPort"])[0])
        r = a.post(f"/api/hosts/worker/api/agents/{agent_id}/preview/{port}", {})
        s.expect_status(
            r,
            403,
            request=f"POST /api/hosts/worker/api/agents/{agent_id}/preview/{port}",
        )
        s.expect(
            "not declared" in r.error(),
            f"the refusal does not name the missing declaration: {r.error()}",
            request=f"POST /api/hosts/worker/api/agents/{agent_id}/preview/{port}",
            response=r,
        )
        s.expect(
            "url" not in _json_body(r),
            "a refused preview still answered a link",
            response=r,
        )
        c.set("preview_refused", True)

    def preview_link_for_a_workspace_agent_is_unproven(c: Ctx) -> None:
        """The end-to-end preview link needs a workspace this environment lacks.

        The next step of the journey is issuing a preview for an agent whose
        workspace declares the port, then following the link on the publish
        origin. It is skipped with the reason rather than passing vacuously:
        the fixture would have to run a workspace agent, and a workspace agent
        runs in a container this environment has no runtime for.
        """
        if not c.get("preview_refused"):
            raise Skip("the undeclared-port refusal did not run")
        raise Skip(
            "issuing a worker preview link needs an agent whose workspace declares the "
            "port; the fixture's scripted agent has no workspace because a workspace "
            "agent runs in a container, and this environment has no rootless container "
            "runtime (see scripts/e2e/README.md)"
        )

    def preview_origin_requires_a_credential(c: Ctx) -> None:
        """Previews are published by the same authenticated proxy."""
        fixture = _fixture(c)
        from e2e_client import Client

        r = Client(fixture.preview_proxy.origin).get("/")
        s.expect_status(r, 401, request="GET / (preview origin, no credential)")

    def worker_restart_keeps_its_identity(c: Ctx) -> None:
        """A restarted worker comes back on the same identity and tunnel."""
        fixture = _fixture(c)
        restarted = getattr(fixture, "restart_worker", None)
        if restarted is None:
            raise Skip("the fixture cannot restart the worker in this run")
        worker_id = fixture.summary["hosts"]["worker"]["instanceId"]
        restarted()
        a = fixture.contexts["A"]

        def again():
            body = a.get("/api/hosts")
            hosts = body.body if isinstance(body.body, list) else (body.body or {}).get("hosts") or []
            for host in hosts:
                if host.get("name") == "worker" and host.get("state") == "live":
                    return host
            return None

        host = _wait_for_worker_live(a)
        s.expect(host, "the worker never came back live over its tunnel after a restart")
        s.expect(
            host.get("instanceId") == worker_id,
            f"the restarted worker reports instance {host.get('instanceId')!r}, want its own "
            f"{worker_id!r}: the tunnel followed a different daemon",
            response=host,
        )

    for name, fn in [
        ("the published origin and the tunnel reach distinct daemons", origins_are_distinct),
        ("the proxy refuses a request with no credential", proxy_requires_its_credential),
        ("the published origin serves the home daemon's Studio", studio_is_served_by_the_home_daemon),
        ("two independent contexts share one published origin", two_contexts_share_one_origin),
        ("the tunnel reports the worker live with its preview forwarded", tunnel_reports_the_worker),
        ("each host's checkout marker is its own", ownership_is_per_host),
        ("a forwarded caller cannot reach a socket-only route", socket_only_routes_stay_off_the_forward),
        ("a prompt parks an approval and settles exactly once", session_parks_and_settles_once),
        ("a fresh context sees the same durable work", a_second_context_sees_the_same_work),
        ("the daemon reports the published preview origin", preview_capability_names_the_published_origin),
        ("an undeclared preview port is refused, not minted", an_undeclared_preview_port_is_refused),
        ("the preview origin requires a credential", preview_origin_requires_a_credential),
        ("a workspace agent's preview link is not proved here", preview_link_for_a_workspace_agent_is_unproven),
        ("a restarted worker keeps its identity through the tunnel", worker_restart_keeps_its_identity),
    ]:
        s.check(name, fn)


def _wait_for_worker_live(context, timeout: float = _WAIT):
    """The worker's live report, polling until it appears (or None).

    ``harness.wait_until`` answers whether the condition held, not what it
    produced; the check needs the host record itself so it can compare the
    identity, so this polls for the value.
    """
    import time

    deadline = time.monotonic() + timeout
    while time.monotonic() < deadline:
        resp = context.get("/api/hosts")
        if resp.ok:
            body = resp.body
            hosts = body if isinstance(body, list) else (body or {}).get("hosts") or []
            for host in hosts:
                if host.get("name") == "worker" and host.get("state") == "live":
                    return host
        time.sleep(0.1)
    return None


def _agent_pending(context, agent_id: str, tool_call_id: str) -> bool:
    """Whether the daemon reports agent_id parked on tool_call_id."""
    resp = context.get("/api/hosts/worker/api/agents")
    if not resp.ok or not isinstance(resp.body, list):
        return False
    for agent in resp.body:
        if agent.get("id") != agent_id:
            continue
        pending = agent.get("pending") or {}
        if pending.get("id") == tool_call_id:
            return True
    return False
