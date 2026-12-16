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

from harness import Ctx, Failure, Skip, Suite, wait_until

# The scripted agent gives every park a tool-call id of its own: the id is the
# key the bridge's permission broker resolves on, so one reused id would make a
# later park a request that is already settled (410). The agent writes the id it
# parked to its parked marker, and a check reads it back from there.

# How long a parked approval may take to appear, or a settled one to clear.
_WAIT = 30.0

# The checks whose skip is a fact about what this environment cannot prove at
# all, rather than about state the run declared it would have. Every other
# check here is required: with `--require-fixtures` a skip in it means the
# fixture was there but the state the journey needed was not, which is a defect
# (the plan's "CI must count an unavailable required fixture as a failure").
_OPTIONAL_CHECKS = frozenset({
    "a workspace agent's preview link is not proved here",
})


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


def _parked_id(marks: dict) -> str:
    """The tool-call id of the most recent park the scripted agent wrote."""
    lines = _lines(marks["parked"])
    return lines[-1] if lines else ""


def _json_body(resp) -> dict:
    return resp.body if isinstance(resp.body, dict) else {}


def _daemon_doc(context, host: str) -> dict:
    """GET /api/daemon as one host reports it, through the forward or directly."""
    path = "/api/daemon" if host == "local" else f"/api/hosts/{host}/api/daemon"
    resp = context.get(path)
    return _json_body(resp)


def _drain_status(context, host: str) -> dict:
    """The drain one host's daemon reports, or {} when it reports none."""
    return (_daemon_doc(context, host).get("drain") or {})


def _wait_for_drain_phase(context, host: str, phase: str, timeout: float = _WAIT) -> dict:
    """The daemon document whose drain has settled at `phase`, polled until it does.

    A restarted generation binds and serves its management reads before it
    commits the activation to the record (cmd/webbridge/main.go: "the management
    reads above are bound while it is gated, so an operator can see the
    instance"), and `marshal daemon restart` prints "restarted" as soon as a
    newer process answers the socket — the same moment, not the commit. A single
    read can therefore land in the window and legitimately see `activating`; the
    window is a few milliseconds on an idle machine and wide enough to lose on a
    loaded one.

    The phase is the daemon's own word, so a check waits for it the way it waits
    for the tunnel (`_wait_for_worker_live`) rather than assuming the order. The
    deadline is what keeps "never settles" the failure it always was; the caller
    asserts on the returned document either way.
    """
    import time

    deadline = time.monotonic() + timeout
    doc = _daemon_doc(context, host)
    while time.monotonic() < deadline:
        if (doc.get("drain") or {}).get("phase") == phase:
            return doc
        time.sleep(0.1)
        doc = _daemon_doc(context, host)
    return doc


def _drain_setup(fixture) -> dict:
    """The drain support the fixture staged for the worker, or a failure.

    A group-J run against a deployment that cannot drain is not a skip: the
    fixture was asked for a drain-capable destination, and a run that quietly
    proved nothing is worse than one that says so.
    """
    drain_of = (fixture.summary or {}).get("drain") or {}
    worker = drain_of.get("worker") or {}
    if not worker.get("staged"):
        raise Failure(
            "the fixture staged no drainable pair for the worker: the destination "
            "advertises no drain to rehearse (remote_operator_fixture.py's stage_drain)"
        )
    return worker


def _no_unverified_success(body) -> bool:
    """Whether an answer claims no restart the daemon has not confirmed.

    A drain's documents describe an operation, never its success: `active` is
    the daemon's own word for a generation that serves, and nothing else in an
    answer may read as "restarted". A device that lost this answer learns what
    happened by reading the status, never by assuming the request worked.
    """
    if not isinstance(body, dict):
        return True
    words = json.dumps(body).lower()
    drain = body.get("drain") or {}
    if drain.get("phase") == "active":
        # The daemon says the requested build serves; that is confirmation.
        return True
    for claim in ("restarted", "has restarted", "is now running", "queued"):
        if claim in words:
            return False
    return True


def _receipt(fixture, name: str, payload) -> None:
    """Write one device's observation where a failed run can be read back."""
    try:
        fixture.write_receipt(name, payload)
    except (AttributeError, OSError):
        return


def _park_a_turn(s, fixture) -> tuple[str, str, str]:
    """Park one turn on an approval on the worker, and return its ids.

    The scripted agent parks exactly one `session/request_permission` per
    prompt and writes its durable result only when that ask is answered, so the
    turn is running until the drain journey answers it. The third id is the
    tool call that park reports, which is what an answer has to name.
    """
    a = fixture.contexts["A"]
    marks = fixture.markers_of("worker")
    for path in marks.values():
        if os.path.exists(path):
            os.unlink(path)
    project = fixture.summary["hosts"]["worker"]["project"]
    created = s.expect_ok(
        a.post("/api/hosts/worker/api/sessions", {"cwd": project}),
        request="POST /api/hosts/worker/api/sessions",
    )
    agent_id = (created or {}).get("sessionId") or ""
    s.expect(bool(agent_id), "creating a session answered no sessionId", response=created)
    stack = s.expect_ok(
        a.get(f"/api/hosts/worker/api/sessions/{agent_id}/stack"),
        request=f"GET /api/hosts/worker/api/sessions/{agent_id}/stack",
    )
    session_id = (stack or {}).get("sessionId") or ""
    s.expect(bool(session_id), "the stack answered no sessionId", response=stack)

    outcome: dict = {}

    def prompt():
        outcome["response"] = a.post(
            f"/api/hosts/worker/api/sessions/{agent_id}/prompt",
            {"text": "a turn the drain has to wait for"},
            timeout=_WAIT + 60,
        )

    thread = threading.Thread(target=prompt, daemon=True)
    thread.start()
    s.expect(
        wait_until(lambda: bool(_lines(marks["parked"])), timeout=_WAIT, what="the turn to park"),
        "the scripted agent never parked the turn the drain must wait for",
        response=_read(marks["parked"]),
    )
    tool_call = _parked_id(marks)
    s.expect(
        bool(tool_call),
        "the agent's parked marker named no tool call, so the ask cannot be answered",
        response=_read(marks["parked"]),
    )
    s.expect(
        wait_until(
            lambda: bool(_agent_pending(a, agent_id, tool_call)),
            timeout=_WAIT,
            what="the daemon to report the parked turn",
        ),
        "the daemon never reported the parked turn, so no owner could hold the drain",
        response=a.get("/api/hosts/worker/api/agents").body,
    )
    return agent_id, session_id, tool_call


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
        # Every park names a tool call of its own (the broker's pending key),
        # and the child wrote the one this prompt reports.
        tool_call = _parked_id(marks)
        s.expect(
            bool(tool_call),
            "the agent's parked marker named no tool call, so no decision could name it",
            response=_read(marks["parked"]),
        )
        c.set("worker_parked_tool_call", tool_call)
        # The daemon's own view of the park, not just the child's file.
        waiting = wait_until(
            lambda: _agent_pending(a, agent_id, tool_call),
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
            f"/api/hosts/worker/api/permissions/{tool_call}", {"approved": True}
        )
        s.expect_ok(resolved, request=f"POST /api/hosts/worker/api/permissions/{tool_call}")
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
            f"/api/hosts/worker/api/permissions/{tool_call}", {"approved": True}
        )
        s.expect(
            again.status in (404, 409, 410),
            f"resolving the same approval twice answered HTTP {again.status}, so a retried "
            "decision could execute the turn again",
            request=f"POST /api/hosts/worker/api/permissions/{tool_call}",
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
        s.expect(
            bool(agent_id),
            "the parked-approval check recorded no worker session, so there is no durable "
            "work for a fresh context to find: its own assertion did not get that far",
        )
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
        s.expect(
            bool(agent_id),
            "the parked-approval check recorded no worker session, so there is no agent "
            "whose undeclared preview port could be refused",
        )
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

    # The two-device operator journey (release acceptance plan 7, task 2): one
    # drain, read and acted on by independent Studio clients on the published
    # origin, against the enrolled host the real tunnel carries.
    #
    # The daemon's own documents are the only facts these checks report, and
    # each device's observation is written into the fixture's private tree, so
    # what each client saw can be read back after a failure.

    def the_destination_offers_a_drain_of_its_staged_pair(c: Ctx) -> None:
        """The forwarded host advertises the actions, and names what it staged."""
        fixture = _fixture(c)
        drain_of = _drain_setup(fixture)
        a = fixture.contexts["A"]
        body = s.expect_ok(
            a.get("/api/hosts/worker/api/daemon"),
            request="GET /api/hosts/worker/api/daemon",
        )
        caps = body.get("capabilities") or []
        s.expect(
            "durableRestartDrain" in caps,
            f"the forwarded host does not serve durable restarts: capabilities {caps}. "
            "A destination without a coordinator, a readable drain store and the managed "
            "launcher has no drain to offer.",
            request="GET /api/hosts/worker/api/daemon",
            response=body,
        )
        s.expect(
            "studioDrainControl" in caps,
            f"the destination did not advertise studioDrainControl: capabilities {caps}. "
            "The Studio's actions are a host-level opt-in, and this one is on.",
            request="GET /api/hosts/worker/api/daemon",
            response=body,
        )
        drain = body.get("drain") or {}
        staged = drain.get("staged") or {}
        s.expect(
            staged.get("id") == drain_of["staged"]["id"],
            f"the host reports staged pair {staged.get('id')!r}, want the one the fixture "
            f"staged {drain_of['staged']['id']!r}",
            request="GET /api/hosts/worker/api/daemon",
            response=drain,
        )
        s.expect(
            drain.get("instanceId") == fixture.summary["hosts"]["worker"]["instanceId"],
            "the drain is recorded for another daemon instance than the one the tunnel "
            f"carries: {drain.get('instanceId')!r}",
            request="GET /api/hosts/worker/api/daemon",
            response=drain,
        )
        c.set("drain_pair", staged.get("id"))
        c.set("drain_instance", drain.get("instanceId"))

    def one_drain_is_one_operation_on_both_devices(c: Ctx) -> None:
        """A starts it, B (which never asked) reads the same operation."""
        fixture = _fixture(c)
        a, b = fixture.contexts["A"], fixture.contexts["B"]
        pair = c.get("drain_pair")
        instance = c.get("drain_instance")
        s.expect(
            bool(pair),
            "the forwarded host's staged pair was not recorded by the earlier check, so "
            "there is nothing to drain",
        )

        # Real work, parked on an ask, before the drain is requested: a drain
        # over an idle fleet proves nothing about waiting for what is running.
        agent_id, session_id, tool_call = _park_a_turn(s, fixture)
        c.set("drain_agent", agent_id)
        c.set("drain_session", session_id)
        c.set("drain_tool_call", tool_call)
        # Every park gets its own tool-call id: the broker keys a pending
        # request by it, so a park that reused the id an earlier check settled
        # could never be answered, and this drain would wait on an ask nobody
        # could resolve.
        s.expect(
            tool_call != c.get("worker_parked_tool_call"),
            f"the drain's park reused tool-call id {tool_call!r}, which the earlier park "
            "already settled: the broker would refuse to answer it",
            response=_read(fixture.markers_of("worker")["parked"]),
        )

        # A session that exists before the drain. Creating one is itself a
        # submission, and a drain defers a new session the way it defers a send,
        # so the check that follows needs a session whose send it can offer to a
        # drain that is already holding admission.
        refused = s.expect_ok(
            a.post("/api/hosts/worker/api/sessions", {"cwd": fixture.summary["hosts"]["worker"]["project"]}),
            request="POST /api/hosts/worker/api/sessions (before the drain)",
        )
        refused_agent = (refused or {}).get("sessionId") or ""
        s.expect(
            bool(refused_agent),
            "creating the session the drain will refuse answered no sessionId",
            response=refused,
        )
        c.set("refused_agent", refused_agent)

        before = _drain_status(a, "worker")
        revision = int(before.get("revision") or 0)
        # A start naming a revision this instance is not at is refused with the
        # daemon's own status, and never reads as success. It is probed before
        # the operation exists: once a drain is live, a start naming the same
        # pair is the identical retry the daemon answers with the operation it
        # already holds — which is exactly how a device whose answer was lost
        # learns what became of its request.
        stale = a.post(
            "/api/hosts/worker/api/daemon/update/start",
            {"instanceId": instance, "targetId": pair},
            headers={"If-Match": str(revision + 1)},
        )
        s.expect(
            stale.status == 409,
            f"a start naming revision {revision + 1} = HTTP {stale.status}, want 409: a "
            "request the daemon cannot compare is refused, not guessed at",
            request="POST /api/hosts/worker/api/daemon/update/start (stale)",
            response=stale,
        )
        s.expect(
            _no_unverified_success(_json_body(stale)),
            f"the stale start claimed a restart: {stale.body}",
            response=stale,
        )
        s.expect(
            _drain_status(a, "worker").get("operationId") in (None, ""),
            "a refused start recorded an operation: a request the daemon could not compare "
            "must leave nothing behind",
            request="GET /api/hosts/worker/api/daemon",
            response=_drain_status(a, "worker"),
        )

        started = a.post(
            "/api/hosts/worker/api/daemon/update/start",
            {"instanceId": instance, "targetId": pair},
            headers={"If-Match": str(revision)},
        )
        body = s.expect_ok(
            started, request="POST /api/hosts/worker/api/daemon/update/start"
        )
        drain = body.get("drain") or {}
        operation = drain.get("operationId") or ""
        s.expect(bool(operation), "the start was accepted and named no operation", response=body)
        s.expect(
            (drain.get("target") or {}).get("id") == pair,
            f"the accepted drain targets {(drain.get('target') or {}).get('id')!r}, not {pair!r}",
            response=drain,
        )
        s.expect(
            drain.get("phase") in ("installing", "draining"),
            f"the recorded drain is already {drain.get('phase')!r}: a request is not an activation",
            response=drain,
        )
        # The answer a device received is the daemon's own document: nothing in
        # it claims a restart that has not happened.
        s.expect(
            _no_unverified_success(body),
            f"the start's answer claims a restart the daemon has not confirmed: {body}",
            request="POST /api/hosts/worker/api/daemon/update/start",
            response=body,
        )
        _receipt(fixture, "device-a-start", body)
        c.set("drain_operation", operation)
        # B has asked nothing: it reads the daemon's truth, not A's message.
        # That is what a second device does when the first one is closed.
        seen = _drain_status(b, "worker")
        s.expect(
            seen.get("operationId") == operation,
            f"the second device reads operation {seen.get('operationId')!r}, not the one "
            f"the first started {operation!r}",
            request="GET /api/hosts/worker/api/daemon",
            response=seen,
        )
        s.expect(
            int(seen.get("revision") or -1) == int(drain.get("revision") or 0),
            f"the second device reads revision {seen.get('revision')!r}, not the one the "
            f"start committed {drain.get('revision')!r}",
            response=seen,
        )
        _receipt(fixture, "device-b-read", seen)

        # A retry that carries the revision it observed is the identical
        # request and answers the same operation — which is how a device whose
        # answer was lost learns what became of it instead of starting a second
        # drain.
        retry = a.post(
            "/api/hosts/worker/api/daemon/update/start",
            {"instanceId": instance, "targetId": pair},
            headers={"If-Match": str(drain.get("revision") or 0)},
        )
        retried = s.expect_ok(
            retry, request="POST /api/hosts/worker/api/daemon/update/start (retry)"
        )
        s.expect(
            (retried.get("drain") or {}).get("operationId") == operation,
            f"the identical retry recorded {(retried.get('drain') or {}).get('operationId')!r}, "
            f"not the operation already in flight {operation!r}",
            response=retried,
        )
        s.expect(
            _no_unverified_success(retried),
            f"the retry's answer claims a restart the daemon has not confirmed: {retried}",
            request="POST /api/hosts/worker/api/daemon/update/start (retry)",
            response=retried,
        )

    def the_blocker_names_the_parked_work(c: Ctx) -> None:
        """The work holding the drain is the session whose ask is open."""
        fixture = _fixture(c)
        a = fixture.contexts["A"]
        session = c.get("drain_session")
        s.expect(
            bool(session),
            "the drain journey recorded no parked session, so there is no blocker to name",
        )
        drain = _drain_status(a, "worker")
        blockers = drain.get("blockers") or []
        s.expect(
            bool(blockers),
            "the drain reports no blockers while a turn is parked on an approval: it would "
            "activate over work that is still running",
            request="GET /api/hosts/worker/api/daemon",
            response=drain,
        )
        named = [x for x in blockers if session in str(x.get("detail") or "")]
        s.expect(
            bool(named),
            f"no blocker names the sitting turn: {json.dumps(blockers)[:400]}",
            response=blockers,
        )
        blocker = named[0]
        # A turn parked on an approval is counted as waiting on a person rather
        # than as running, so the drain can say whose answer it waits for. It
        # must still be counted: zero of both would read as nothing to wait for.
        counted = int(blocker.get("running") or 0) + int(blocker.get("waiting") or 0)
        s.expect(
            counted >= 1,
            f"the blocker reports {blocker.get('running')!r} running and "
            f"{blocker.get('waiting')!r} waiting operations for a parked turn: zero would "
            "read as nothing to wait for",
            response=blocker,
        )
        s.expect(
            int(blocker.get("needsPerson") or 0) >= 1,
            f"the blocker reports {blocker.get('needsPerson')!r} operations needing a person "
            "for a turn parked on an approval: the drain would not say whose answer it "
            "waits for",
            response=blocker,
        )
        # Following it to its work: the session it names answers on that host.
        r = a.get(f"/api/hosts/worker/api/sessions/{session}/stack")
        s.expect_status(
            r, 200, request=f"GET /api/hosts/worker/api/sessions/{session}/stack"
        )

    def a_refused_prompt_is_retryable_and_not_queued(c: Ctx) -> None:
        """A send a drain refuses is typed retryable, and records nothing.

        This is the wire half of the composer's distinction: a draft a drain
        turned away before its first side effect is the operator's, on that
        device. Only a daemon's own durable record may be called queued.
        """
        fixture = _fixture(c)
        a = fixture.contexts["A"]
        agent_id = c.get("refused_agent")
        s.expect(
            bool(agent_id),
            "the drain journey recorded no session to offer a refused send, so the "
            "composer's retryable-refusal path is unproved",
        )
        # A send names its request ID — the Studio's durable send path, whose
        # admission is decided before dispatch. A prompt with no ID is the older
        # path that starts a turn without asking the gate at all, so it could
        # never show a refusal.
        r = a.post(
            f"/api/hosts/worker/api/sessions/{agent_id}/prompt",
            {"text": "this send a drain must refuse", "requestId": "refused-send-1"},
            timeout=_WAIT,
        )
        s.expect_status(r, 503, request=f"POST /api/hosts/worker/api/sessions/{agent_id}/prompt")
        body = _json_body(r)
        s.expect(
            body.get("code") == "daemon_draining",
            f"the refusal answered code {body.get('code')!r}, not daemon_draining: a client "
            "cannot tell a retryable deferral from a failure",
            request=f"POST /api/hosts/worker/api/sessions/{agent_id}/prompt",
            response=body,
        )
        s.expect(
            not body.get("queuedId") and not body.get("receipt"),
            f"a refused send answered a durable record: {json.dumps(body)[:300]}",
            response=body,
        )
        s.expect(
            r.header("Retry-After") != "",
            "the refusal carries no Retry-After: the same request succeeds once the drain "
            "settles",
            request=f"POST /api/hosts/worker/api/sessions/{agent_id}/prompt",
            response=r,
        )

    def a_hand_over_carries_the_parked_ask_to_the_new_generation(c: Ctx) -> None:
        """A compatible pair hands over: the restart serves the new generation, and
        the parked ask moves with its agent to it and is answered there.

        The staged pair is this build and the worker's agents are socket-served, so
        the drain is a hand-over (fast restart, R3): it waits for the bridge's own
        work and not for the parked turn, which the next process carries.
        """
        fixture = _fixture(c)
        a, b = fixture.contexts["A"], fixture.contexts["B"]
        restarted = fixture.request_restart
        before = s.expect_ok(
            a.get("/api/hosts/worker/api/daemon"), request="GET /api/hosts/worker/api/daemon"
        )
        instance = fixture.summary["hosts"]["worker"]["instanceId"]
        pair = c.get("drain_pair")
        tool_call = c.get("drain_tool_call")
        if not tool_call:
            raise Failure(
                "the drain's park recorded no tool call to answer, so the ask holding the "
                "drain cannot be settled and activation is unproved"
            )

        # The drain says which kind it is, and the parked turn is listed as work
        # the restart leaves running rather than waits for.
        drain = _drain_status(a, "worker")
        s.expect(
            drain.get("kind") == "handover",
            f"the drain reports kind {drain.get('kind')!r}, want 'handover': the staged pair "
            "can drive the agents already running",
            request="GET /api/hosts/worker/api/daemon",
            response=drain,
        )
        s.expect(
            any(x.get("carriedOver") for x in (drain.get("blockers") or [])),
            "no blocker is marked carried over for the parked turn: "
            + json.dumps((drain.get("blockers") or [])[:400]),
            request="GET /api/hosts/worker/api/daemon",
            response=drain,
        )

        # The deployment's own non-forced restart request. A hand-over does not
        # wait for the parked turn: the request serves the new generation.
        handle = restarted("worker")
        s.expect(
            handle.wait_for(lambda text: "restarted" in text, timeout=_WAIT + 30),
            "the restart request did not serve the new generation: " + handle.output()[-800:],
        )
        s.expect(
            "waiting for" not in handle.output(),
            f"a hand-over reported a drain holding it: {handle.output()[-500:]}",
        )
        _receipt(fixture, "restart-output", {"worker": handle.output()})

        # The activation replaced the process that served the tunnel, and the
        # forward reconnects to the new generation. Both devices read it only
        # once that has happened: this is the journey's "reconnect after
        # activation", and reading before it would read a closed socket.
        s.expect(
            _wait_for_worker_live(a) is not None,
            "the worker never came back live over its tunnel after the restart",
            request="GET /api/hosts",
        )

        # The parked ask outlived the re-exec: the agent re-offered it to the new
        # generation, which reports the same tool call parked again. Answering it
        # there lets the turn finish, once.
        s.expect(
            wait_until(
                lambda: _agent_parked_on(a, tool_call),
                timeout=_WAIT,
                what="the parked ask to be offered again on the new generation",
            ),
            "the parked ask was not offered again after the hand-over: "
            + json.dumps(a.get("/api/hosts/worker/api/agents").body)[:400],
            request="GET /api/hosts/worker/api/agents",
            response=a.get("/api/hosts/worker/api/agents").body,
        )
        resolved = a.post(
            f"/api/hosts/worker/api/permissions/{tool_call}", {"approved": True}
        )
        s.expect_ok(resolved, request=f"POST /api/hosts/worker/api/permissions/{tool_call}")
        marks = fixture.markers_of("worker")
        s.expect(
            wait_until(
                lambda: _lines(marks["result"]) == [tool_call],
                timeout=_WAIT,
                what="the carried turn to record its one result",
            ),
            f"the carried turn recorded {_lines(marks['result'])!r}, want one line {tool_call!r}",
            response=_read(marks["result"]),
        )

        # Both devices read the new generation from the daemon itself. The
        # phase settles a moment after the new process answers — it serves its
        # management reads while the activation is committed — so the read
        # waits for the record instead of assuming that order.
        for name, context in (("a", a), ("b", b)):
            after = _wait_for_drain_phase(context, "worker", "active")
            drain = after.get("drain") or {}
            s.expect(
                drain.get("phase") == "active",
                f"device {name.upper()} reads drain phase {drain.get('phase')!r} after the "
                "restart, not 'active'",
                request="GET /api/hosts/worker/api/daemon",
                response=drain,
            )
            s.expect(
                (drain.get("running") or {}).get("id") == pair,
                f"device {name.upper()} reads running pair "
                f"{(drain.get('running') or {}).get('id')!r}, not the one requested {pair!r}",
                response=drain,
            )
            s.expect(
                after.get("instanceId") == instance,
                f"device {name.upper()} reached instance {after.get('instanceId')!r} after the "
                f"restart, want the one durable instance {instance!r}",
                response=after,
            )
            s.expect(
                int(after.get("startedAt") or 0) > int(before.get("startedAt") or 0),
                f"device {name.upper()} reads startedAt {after.get('startedAt')!r}, not later "
                f"than the generation it replaced {before.get('startedAt')!r}",
                response=after,
            )
            _receipt(fixture, f"device-{name}-active", after)
        c.set("drain_active", True)

    def a_withdrawn_drain_reopens_admission(c: Ctx) -> None:
        """Withdrawal settles the operation and a new prompt is admitted again."""
        fixture = _fixture(c)
        a, b = fixture.contexts["A"], fixture.contexts["B"]
        pair = c.get("drain_pair")
        instance = c.get("drain_instance")
        before = _drain_status(a, "worker")
        started = a.post(
            "/api/hosts/worker/api/daemon/update/start",
            {"instanceId": instance, "targetId": pair},
            headers={"If-Match": str(before.get("revision") or 0)},
        )
        body = s.expect_ok(
            started, request="POST /api/hosts/worker/api/daemon/update/start (second)"
        )
        operation = (body.get("drain") or {}).get("operationId") or ""
        s.expect(bool(operation), "the second start recorded no operation", response=body)
        s.expect(
            operation != c.get("drain_operation"),
            "a request after the previous operation settled reused its identity, so a caller "
            "cannot tell a retry from a new deployment",
            response=body,
        )
        withdrawn = b.post(
            "/api/hosts/worker/api/daemon/update/withdraw",
            {"instanceId": instance, "drainId": operation},
        )
        settled = s.expect_ok(
            withdrawn, request="POST /api/hosts/worker/api/daemon/update/withdraw"
        )
        s.expect(
            (settled.get("drain") or {}).get("phase") in ("withdrawing", "withdrawn"),
            f"the withdrawal answered phase {(settled.get('drain') or {}).get('phase')!r}",
            request="POST /api/hosts/worker/api/daemon/update/withdraw",
            response=settled,
        )
        s.expect(
            wait_until(
                lambda: _drain_status(a, "worker").get("phase") == "withdrawn",
                timeout=_WAIT,
                interval=0.2,
                what="the withdrawal to settle",
            ),
            "the withdrawal never settled: an owner did not thaw or was never asked",
            request="GET /api/hosts/worker/api/daemon",
            response=_drain_status(a, "worker"),
        )
        # Admission is open again on the old build: the same send is accepted.
        project = fixture.summary["hosts"]["worker"]["project"]
        created = s.expect_ok(
            a.post("/api/hosts/worker/api/sessions", {"cwd": project}),
            request="POST /api/hosts/worker/api/sessions",
        )
        agent_id = (created or {}).get("sessionId")
        s.expect(bool(agent_id), "creating a session answered no sessionId", response=created)
        accepted = a.post(
            f"/api/hosts/worker/api/sessions/{agent_id}/prompt",
            {"text": "admitted again after the withdrawal"},
            timeout=_WAIT,
        )
        s.expect(
            accepted.status in (200, 202),
            f"a send after the withdrawal = HTTP {accepted.status} ({accepted.error()}): the "
            "withdrawal did not reopen admission",
            request=f"POST /api/hosts/worker/api/sessions/{agent_id}/prompt",
            response=accepted,
        )
        _receipt(fixture, "withdrawal", {"withdraw": settled, "prompt": accepted.status})

    def a_destination_with_its_opt_in_off_refuses_both_actions(c: Ctx) -> None:
        """The destination's own setting decides, not the caller's headers."""
        fixture = _fixture(c)
        restart = fixture.restart_worker
        restart(studio_drain_control=False)
        try:
            a = fixture.contexts["A"]
            body = s.expect_ok(
                a.get("/api/hosts/worker/api/daemon"),
                request="GET /api/hosts/worker/api/daemon (opt-in off)",
            )
            caps = body.get("capabilities") or []
            s.expect(
                "durableRestartDrain" in caps,
                f"the host stopped serving durable restarts: capabilities {caps}",
                response=body,
            )
            s.expect(
                "studioDrainControl" not in caps,
                "a destination that has not opted in still advertises studioDrainControl",
                response=caps,
            )
            drain = body.get("drain") or {}
            s.expect(
                (drain.get("staged") or {}).get("id") == c.get("drain_pair"),
                "a destination that has not opted in stopped reporting its staged pair: the "
                "read-only projection is not the actions",
                response=drain,
            )
            for path, payload, what in (
                (
                    "/api/hosts/worker/api/daemon/update/start",
                    {"instanceId": c.get("drain_instance"), "targetId": c.get("drain_pair")},
                    "start",
                ),
                (
                    "/api/hosts/worker/api/daemon/update/withdraw",
                    {"instanceId": c.get("drain_instance"), "drainId": "anything"},
                    "withdraw",
                ),
            ):
                r = a.post(path, payload, headers={"If-Match": "0"})
                s.expect_status(r, 404, request=f"POST {path} (opt-in off)")
                s.expect(
                    "studio_drain_control" in r.error(),
                    f"the {what} refusal does not name the setting that offers it: {r.error()}",
                    request=f"POST {path} (opt-in off)",
                    response=r,
                )
        finally:
            restart(studio_drain_control=True)

    def worker_restart_keeps_its_identity(c: Ctx) -> None:
        """A restarted worker comes back on the same identity and tunnel."""
        fixture = _fixture(c)
        restarted = fixture.restart_worker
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
        # The two-device operator journey (release acceptance plan 7, task 2).
        ("the forwarded host offers a drain of its staged pair", the_destination_offers_a_drain_of_its_staged_pair),
        ("one drain is one operation on both devices", one_drain_is_one_operation_on_both_devices),
        ("the drain's blocker names the parked work", the_blocker_names_the_parked_work),
        ("a send a drain refuses is retryable, never queued", a_refused_prompt_is_retryable_and_not_queued),
        ("a hand-over serves the new generation and carries the parked ask", a_hand_over_carries_the_parked_ask_to_the_new_generation),
        ("a withdrawn drain reopens admission", a_withdrawn_drain_reopens_admission),
        ("a destination with its Studio opt-in off refuses both actions", a_destination_with_its_opt_in_off_refuses_both_actions),
        ("a restarted worker keeps its identity through the tunnel", worker_restart_keeps_its_identity),
    ]:
        s.check(name, fn, required=name not in _OPTIONAL_CHECKS)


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


def _agent_parked_on(context, tool_call_id: str) -> bool:
    """Whether any agent the daemon reports is parked on tool_call_id.

    A hand-over carries the agent into the new generation under its own record,
    and the ask it re-offered names the same tool call; the agent is found by
    that rather than by an id the operator journey does not hold across the
    re-exec.
    """
    resp = context.get("/api/hosts/worker/api/agents")
    if not resp.ok or not isinstance(resp.body, list):
        return False
    for agent in resp.body:
        pending = agent.get("pending") or {}
        if pending.get("id") == tool_call_id:
            return True
    return False
