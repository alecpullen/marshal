#!/usr/bin/env python3
"""The remote-operator fixture's scripted ACP agent.

The bridge spawns its agents as `<marshal> acp ...` and speaks ACP v1 over
the child's stdin and stdout, one JSON object per line. This program is a
stand-in child for the remote-operator group: it answers the handshake, opens
a session, and — on a prompt — parks one `session/request_permission` and
waits for the answer before writing its one durable result.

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
"""

from __future__ import annotations

import json
import os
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


def _write(frame: dict) -> None:
    sys.stdout.write(json.dumps(frame) + "\n")
    sys.stdout.flush()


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


def main() -> int:
    _start_preview()
    result_path = os.environ.get("E2E_AGENT_RESULT", "")
    parked_path = os.environ.get("E2E_AGENT_PARKED", "")

    # sessionId -> the prompt frame id still owed a result.
    prompts: dict = {}
    # the permission request id -> (the session whose prompt waits on it, the
    # tool call that park reports). The id travels with the park because a
    # later park of the same session must not inherit it.
    parked: dict = {}
    # request ids already used, so a retried prompt does not reuse one.
    issued = 0
    # sessions this child has minted, one per session/new.
    minted = 0
    # the session this child opened, so a stack read names it back.
    session = _SESSION

    for line in sys.stdin:
        line = line.strip()
        if not line:
            continue
        try:
            frame = json.loads(line)
        except json.JSONDecodeError:
            continue

        if "method" not in frame:
            # A response to a request this child made: the decision.
            decision = parked.pop(frame.get("id"), None)
            if decision is None:
                continue
            session_id, tool_call = decision
            prompt_id = prompts.pop(session_id, None)
            approved = "result" in frame and (frame.get("result") or {}).get("approved")
            if approved and result_path:
                # The one durable result: one line per approved request, naming
                # the park it settles.
                _append(result_path, tool_call)
            if prompt_id is not None:
                _result(prompt_id, {"stopReason": "end_turn" if approved else "cancelled"})
            continue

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
            continue

        if method in ("session/new", "session/load", "session/resume", "session/delete"):
            params = frame.get("params") or {}
            if method == "session/new":
                # A real child mints a fresh session for every session/new. One
                # fixed id would make two agents of the same project child share
                # a session, and a second send would be a turn already in flight
                # on the first one (the bridge answers that with 409).
                minted += 1
                session = f"{_SESSION}-{minted}"
            else:
                session = params.get("sessionId") or session
            _result(frame_id, {"sessionId": session})
            continue

        if method == "session/stack":
            # The Studio reads this to open a transcript: an answer that is not
            # a snapshot is a session the Studio cannot show, so the fixture's
            # child answers the one field it is asked for — naming back the
            # session the client asked about, not whichever it minted last.
            params = frame.get("params") or {}
            _result(
                frame_id,
                {
                    "sessionId": params.get("sessionId") or session,
                    "roots": [],
                    "nodes": [],
                },
            )
            continue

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
            issued += 1
            request_id = f"req-{issued}"
            tool_call = f"{PARKED_TOOL_CALL_PREFIX}-{issued}"
            parked[request_id] = (session_id, tool_call)
            prompts[session_id] = frame_id
            if parked_path:
                _append(parked_path, tool_call)
            # The bridge answers this out of band on the same stdin loop; the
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
            continue

        if method == "session/cancel":
            params = frame.get("params") or {}
            prompt_id = prompts.pop(params.get("sessionId") or _SESSION, None)
            if prompt_id is not None:
                _result(prompt_id, {"stopReason": "cancelled"})
            continue

        # Every other request is acknowledged, so a client probing something
        # the fixture does not model cannot wedge the turn.
        if frame_id is not None:
            _result(frame_id, {})
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
