#!/usr/bin/env python3
"""The remote-operator fixture's scripted ACP agent.

The bridge spawns its agents as `<marshal> acp ...` and speaks ACP v1 as one
JSON object per line. This program is a stand-in child for the
remote-operator group: it answers the handshake, opens a session, and — on a
prompt — parks one `session/request_permission` and waits for the answer
before writing its one durable result.

It serves both shapes the bridge starts a child in, because since fast restart
R1 it starts a host agent or project child on a control socket rather than on
pipes (`web/bridge/socket.go`):

    acp                          ACP over stdin and stdout.
    acp --listen unix://<sock>   ACP on a unix socket, one connection at a
                                 time, keeping its sessions across a hang-up —
                                 which is what lets the daemon reattach after a
                                 re-exec instead of restarting the agent.

A socket-served child also answers `agent/identity` with the token the daemon
handed it in `MARSHAL_AGENT_TOKEN` and its own process ID, the two halves of
the proof a reattach checks before driving a process it did not start
(`internal/acp/identity.go`). Serving only the pipe shape is not enough: the
socket the daemon dials would never be bound, and every spawn would sit out
the transport's 30-second dial timeout inside the request that asked for it.

Why this shape, rather than the repository's own `internal/acp/acptest`:
acptest is the test agent, but it is a Go helper served over an in-memory
pipe and constructed with a `testing.TB` (`internal/acp/acptest/acptest.go`).
Nothing outside `go test` can load it, and this suite is standard-library
Python. What is faithful here is the wire: the same methods and payloads the
real child uses (`session/new`, `session/prompt`, the outbound
`session/request_permission` of `internal/acp/permissions.go`), so the check
exercises the bridge's own permission broker rather than a mock of it.

The agent is event-controlled. It never sleeps: it parks until the bridge
answers its request, and the harness resumes it by POSTing the decision. Its
"durable result" is one line appended to the file named by
`E2E_AGENT_RESULT`, and only an approved request writes it, so a duplicate
resolution is visible as a second line.

Environment (set by the fixture, never the developer's):

    E2E_AGENT_RESULT        file to append the one result line to
    E2E_AGENT_PARKED        file to write the parked toolCallId to, each park
    E2E_AGENT_PREVIEW_PORT  file to write the preview server's port to
    E2E_AGENT_PREVIEW_BODY  the body that preview server answers
    MARSHAL_AGENT_TOKEN     the identity token to answer `agent/identity` with
"""

from __future__ import annotations

import json
import os
import socket
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

# The capabilities a client must see to admit this agent
# (internal/acpclient/rpc/dial.go refuses an agent without it).
MARSHAL_PROTOCOL_VERSION = 1

# The prefix of the tool call every park reports. Its id is also the key the
# bridge's permission broker resolves on (internal/acp/permissions.go), so each
# park gets one of its own: a park reusing a settled id is a request the broker
# has already resolved or expired, and a second answer to it is refused with
# 410 `pending request already resolved or expired`. The checks read the id back
# from E2E_AGENT_PARKED instead of naming it.
PARKED_TOOL_CALL_PREFIX = "e2e-scripted-call"

_SESSION = "e2e-scripted-session"


class _Discard:
    """Where frames go when no connection is open."""

    def write(self, _text: str) -> int:
        return 0

    def flush(self) -> None:
        return


_DISCARD = _Discard()
# The stream ACP frames are written to: the one live control connection under
# --listen, stdout over the pipe shape, nothing in between connections.
_out_stream = _DISCARD


def _set_out(stream) -> None:
    """Point this child's ACP output at one live connection."""
    global _out_stream
    _out_stream = _DISCARD if stream is None else stream


def _write(frame: dict) -> None:
    _out_stream.write(json.dumps(frame) + "\n")
    _out_stream.flush()


def _result(frame_id, result) -> None:
    _write({"jsonrpc": "2.0", "id": frame_id, "result": result})


def _notify(method: str, params: dict) -> None:
    _write({"jsonrpc": "2.0", "method": method, "params": params})


def _append(path: str, line: str) -> None:
    """Append exactly one line, unbuffered, so a duplicate is a second line."""
    fd = os.open(path, os.O_WRONLY | os.O_CREAT | os.O_APPEND, 0o644)
    try:
        os.write(fd, (line + "\n").encode())
    finally:
        os.close(fd)


class _Preview(BaseHTTPRequestHandler):
    """The agent's own web server, which a preview link reaches."""

    body = "scripted preview"

    def do_GET(self) -> None:  # noqa: N802 - BaseHTTPRequestHandler's name
        payload = self.body.encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/plain; charset=utf-8")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    def log_message(self, *args) -> None:  # noqa: D401 - silence the access log
        return


def _start_preview() -> None:
    """Start the preview server and publish its port, when the fixture asks."""
    path = os.environ.get("E2E_AGENT_PREVIEW_PORT")
    if not path:
        return
    _Preview.body = os.environ.get("E2E_AGENT_PREVIEW_BODY", "scripted preview")
    server = ThreadingHTTPServer(("127.0.0.1", 0), _Preview)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    _append(path, str(server.server_address[1]))


class _Sessions:
    """Everything the child remembers, which outlives any one connection.

    A session the daemon opened is still open on the next connection — that is
    the whole point of the socket shape (R1: "keeps sessions across a hangup"),
    and the reason these are attributes rather than the locals of one read loop.
    """

    def __init__(self, *, result_path: str, parked_path: str, token: str):
        self.result_path = result_path
        self.parked_path = parked_path
        self.token = token
        # sessionId -> the prompt frame id still owed a result.
        self.prompts: dict = {}
        # the permission request id -> (the session whose prompt waits on it,
        # the tool call that park reports). The id travels with the park because
        # a later park of the same session must not inherit it.
        self.parked: dict = {}
        # request ids already used, so a retried prompt does not reuse one.
        self.issued = 0
        # sessions this child has minted, one per session/new.
        self.minted = 0
        # the session this child opened, so a stack read names it back.
        self.session = _SESSION
        # whether the parked approval has been offered again since it was
        # parked: a hand-over closes the connection and the next one is told
        # the ask again, once.
        self.reoffered = False

    def reoffer(self) -> None:
        """Ask the connection that just attached for the approval this child is parked on.

        A listening agent keeps an outbound ask pending across a hang-up and asks
        the next connection again, under a new request id with the same tool call
        (fast restart, R2 decision 1). The bridge sends initialize on every
        connection it attaches, so that is when this child asks again.
        """
        if self.reoffered or not self.parked:
            return
        self.reoffered = True
        for old_id, (session_id, tool_call) in list(self.parked.items()):
            self.issued += 1
            request_id = f"req-{self.issued}"
            self.parked[request_id] = (session_id, tool_call)
            del self.parked[old_id]
            _write(
                {
                    "jsonrpc": "2.0",
                    "id": request_id,
                    "method": "session/request_permission",
                    "params": {
                        "sessionId": session_id,
                        "toolCallId": tool_call,
                        "toolName": "shell.run",
                        "command": "printf 'e2e fixture\\n'",
                        "risk": "low",
                        "reason": "the fixture's one parked approval",
                    },
                }
            )

    def serve(self, stream) -> None:
        """Answer frames until the connection closes."""
        for line in stream:
            line = line.strip()
            if not line:
                continue
            try:
                frame = json.loads(line)
            except json.JSONDecodeError:
                continue
            self.handle(frame)

    def handle(self, frame: dict) -> None:
        """Answer one frame."""
        if "method" not in frame:
            # A response to a request this child made: the decision.
            decision = self.parked.pop(frame.get("id"), None)
            if decision is None:
                return
            session_id, tool_call = decision
            prompt_id = self.prompts.pop(session_id, None)
            approved = "result" in frame and (frame.get("result") or {}).get("approved")
            if approved and self.result_path:
                # The one durable result: one line per approved request, naming
                # the park it settles.
                _append(self.result_path, tool_call)
            if prompt_id is not None:
                _result(prompt_id, {"stopReason": "end_turn" if approved else "cancelled"})
            return

        method = frame.get("method", "")
        frame_id = frame.get("id")

        if method == "initialize":
            _result(
                frame_id,
                {
                    "protocolVersion": MARSHAL_PROTOCOL_VERSION,
                    "agentInfo": {"name": "e2e-scripted-agent", "version": "0.0.0"},
                    "agentCapabilities": {
                        "marshal": {"protocolVersion": MARSHAL_PROTOCOL_VERSION}
                    },
                },
            )
            self.reoffer()
            return

        if method == "agent/identity":
            # The reattach handshake (web/bridge/socket.go, askAgentIdentity):
            # the token this process was started with, and the process ID the
            # daemon's record names. Answering it is what lets the daemon keep
            # this process across a re-exec instead of starting a second one.
            _result(frame_id, {"token": self.token, "pid": os.getpid()})
            return

        if method in ("session/new", "session/load", "session/resume", "session/delete"):
            params = frame.get("params") or {}
            if method == "session/new":
                # A real child mints a fresh session for every session/new. One
                # fixed id would make two agents of the same project child share
                # a session, and a second send would be a turn already in flight
                # on the first one (the bridge answers that with 409).
                self.minted += 1
                self.session = f"{_SESSION}-{self.minted}"
            else:
                self.session = params.get("sessionId") or self.session
            _result(frame_id, {"sessionId": self.session})
            return

        if method == "session/stack":
            # The Studio reads this to open a transcript: an answer that is not
            # a snapshot is a session the Studio cannot show, so the fixture's
            # child answers the one field it is asked for — naming back the
            # session the client asked about, not whichever it minted last.
            params = frame.get("params") or {}
            _result(
                frame_id,
                {
                    "sessionId": params.get("sessionId") or self.session,
                    "roots": [],
                    "nodes": [],
                },
            )
            return

        if method == "session/prompt":
            params = frame.get("params") or {}
            session_id = params.get("sessionId") or _SESSION
            _notify(
                "session/update",
                {
                    "sessionId": session_id,
                    "update": {
                        "sessionUpdate": "agent_message_chunk",
                        "content": {"type": "text", "text": "parking on the fixture's approval"},
                    },
                },
            )
            self.issued += 1
            request_id = f"req-{self.issued}"
            tool_call = f"{PARKED_TOOL_CALL_PREFIX}-{self.issued}"
            self.parked[request_id] = (session_id, tool_call)
            self.prompts[session_id] = frame_id
            self.reoffered = False
            if self.parked_path:
                _append(self.parked_path, tool_call)
            # The bridge answers this out of band on the same connection; the
            # prompt's own result is written when that answer arrives.
            _write(
                {
                    "jsonrpc": "2.0",
                    "id": request_id,
                    "method": "session/request_permission",
                    "params": {
                        "sessionId": session_id,
                        "toolCallId": tool_call,
                        "toolName": "shell.run",
                        "command": "printf 'e2e fixture\\n'",
                        "risk": "low",
                        "reason": "the fixture's one parked approval",
                    },
                }
            )
            return

        if method == "session/cancel":
            params = frame.get("params") or {}
            prompt_id = self.prompts.pop(params.get("sessionId") or _SESSION, None)
            if prompt_id is not None:
                _result(prompt_id, {"stopReason": "cancelled"})
            return

        # Every other request is acknowledged, so a client probing something
        # the fixture does not model cannot wedge the turn.
        if frame_id is not None:
            _result(frame_id, {})


def _parse_args(argv: list[str]) -> str:
    """Return the `--listen` address, "" for the pipe shape.

    `--viewers` and `--orphan-after` are accepted and ignored: this child serves
    no viewer socket, and the daemon that started it stops it. A value is only
    consumed when the next argument is not itself a flag, so an unknown flag
    cannot swallow the one that matters.
    """
    listen = ""
    i = 0
    while i < len(argv):
        name, sep, inline = argv[i].partition("=")
        if sep:
            value, step = inline, 1
        elif i + 1 < len(argv) and not argv[i + 1].startswith("--"):
            value, step = argv[i + 1], 2
        else:
            value, step = "", 1
        if name == "--listen":
            listen = value
        i += step
    return listen


def _unix_path(address: str) -> str:
    """The path in a `unix://` address, or "" when it names none."""
    if address.startswith("unix://"):
        return address[len("unix://") :]
    return address


def _serve_unix(path: str, sessions: _Sessions) -> int:
    """Serve ACP on `path`, one connection at a time.

    `internal/acp.ListenAndServe` serves the same way: one connection is one
    client, and a hang-up ends that connection but not the sessions it opened.
    That is what makes this child survive a daemon re-exec — the new daemon
    dials the socket again and asks for the session it left behind instead of
    the fixture starting a second agent.
    """
    try:
        os.unlink(path)
    except FileNotFoundError:
        pass
    listener = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    listener.bind(path)
    listener.listen(8)
    try:
        while True:
            conn, _ = listener.accept()
            try:
                stream = conn.makefile("rw", encoding="utf-8", newline="\n")
                _set_out(stream)
                try:
                    sessions.serve(stream)
                finally:
                    _set_out(None)
                    stream.close()
            except OSError:
                # A client that went between accept and read is one connection
                # that ended, never a reason to stop listening.
                continue
            finally:
                conn.close()
    finally:
        listener.close()
        try:
            os.unlink(path)
        except FileNotFoundError:
            pass


def main(argv: list[str] | None = None) -> int:
    argv = list(sys.argv if argv is None else argv)
    listen = _parse_args(argv[1:])
    # Read and remove the identity token before anything else starts, as
    # cmd/marshal does: nothing this child spawns may inherit the secret a
    # reattach is checked against.
    token = os.environ.pop("MARSHAL_AGENT_TOKEN", "")
    _start_preview()
    sessions = _Sessions(
        result_path=os.environ.get("E2E_AGENT_RESULT", ""),
        parked_path=os.environ.get("E2E_AGENT_PARKED", ""),
        token=token,
    )
    path = _unix_path(listen)
    if path:
        return _serve_unix(path, sessions)
    _set_out(sys.stdout)
    sessions.serve(sys.stdin)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
