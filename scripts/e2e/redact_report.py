#!/usr/bin/env python3
"""Redact an e2e report for a CI log or an acceptance note.

The remote-operator job records what it ran and what it saw on failure. That
record must not carry the things a report tends to pick up: the proxy
credential, a session cookie, an authorisation header, a notification or
webhook URL, and message text. This script is the one place that knows what
those look like, so the job never has to guess.

    python3 scripts/e2e/redact_report.py --json report.json --out redacted.json
    python3 scripts/e2e/redact_report.py --filter < log.txt > redacted.txt

Standard library only, like the rest of scripts/e2e.
"""

from __future__ import annotations

import argparse
import json
import re
import sys
from typing import Any

# A credential the fixture or a real proxy would carry.
_PATTERNS = [
    # Cookies, in a header, a JSON body or a query string.
    (re.compile(r"(marshal_operator=)[^;\s\"'&]+"), r"\1<redacted>"),
    (re.compile(r"((?:^|\s)Cookie:\s*)[^\n\"']+", re.IGNORECASE), r"\1<redacted>"),
    # A bearer token before the header that usually carries it, so the
    # header rule cannot consume the word "Bearer" and leave the token.
    (re.compile(r"\bBearer\s+[A-Za-z0-9._~+/=-]{8,}"), "Bearer <redacted>"),
    # The suite's own header, and an authorisation line to its end.
    (re.compile(r"(X-Marshal-Proxy-Token\s*[:=]\s*)[^\n\"',]+", re.IGNORECASE), r"\1<redacted>"),
    (re.compile(r"(Authorization\s*[:=]\s*)[^\n\"']+", re.IGNORECASE), r"\1<redacted>"),
    # A notification endpoint: an operator's webhook, a push service, a
    # provider's callback. The scheme and a marker stay, the address goes.
    (
        re.compile(r"https?://[^\s\"'<>]*(?:hook|notify|push|webhook|callback)[^\s\"'<>]*", re.IGNORECASE),
        "<redacted notification endpoint>",
    ),
    # Message content: prompt text, agent text, a request body's text field.
    (
        re.compile(r'"(?:text|prompt|message|content|reason)"\s*:\s*"(?:[^"\\]|\\.)*"'),
        lambda m: m.group(0).split(":", 1)[0] + ': "<redacted>"',
    ),
    # The fixture's own sign-in tokens, in case one escapes a header.
    (re.compile(r"\be2e-operator-[a-z]\b"), "<redacted>"),
]


def redact(text: str) -> str:
    """One string with every credential, endpoint and message body removed."""
    for pattern, replacement in _PATTERNS:
        text = pattern.sub(replacement, text)
    return text


def _redact_value(value: Any) -> Any:
    if isinstance(value, str):
        return redact(value)
    if isinstance(value, list):
        return [_redact_value(v) for v in value]
    if isinstance(value, dict):
        return {k: _redact_value(v) for k, v in value.items()}
    return value


def summarise(report: dict) -> dict:
    """The report a log may carry: counts, ids, and redacted failures."""
    fixture = report.get("fixture")
    if isinstance(fixture, dict):
        fixture = _redact_value(fixture)
    defects = []
    for defect in report.get("defects") or []:
        defects.append(
            {
                "area": defect.get("area", ""),
                "name": defect.get("name", ""),
                "detail": redact(str(defect.get("detail", "")))[:600],
                "request": redact(str(defect.get("request", "")))[:300],
                "response": redact(str(defect.get("response", "")))[:600],
            }
        )
    return {
        "passed": report.get("passed", 0),
        "failed": report.get("failed", 0),
        "skipped": report.get("skipped", 0),
        "invocation": _redact_value(report.get("invocation") or {}),
        "fixture": fixture,
        "checks": [
            {
                "area": c.get("area", ""),
                "name": redact(str(c.get("name", ""))),
                "ok": c.get("ok"),
                "skipped": c.get("skipped"),
                "detail": redact(str(c.get("detail", "")))[:400],
            }
            for c in report.get("checks") or []
        ],
        "defects": defects,
    }


def main(argv: list[str]) -> int:
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument("--json", dest="path", default="", help="an e2e JSON report to redact")
    p.add_argument("--out", default="", help="write the redacted report here (default: stdout)")
    p.add_argument(
        "--filter",
        action="store_true",
        help="redact stdin to stdout (for versions, logs and other short records)",
    )
    args = p.parse_args(argv)

    if args.filter:
        sys.stdout.write(redact(sys.stdin.read()))
        return 0
    if not args.path:
        p.error("one of --json or --filter is required")
    try:
        with open(args.path, "r", encoding="utf-8") as fh:
            report = json.load(fh)
    except (OSError, json.JSONDecodeError) as exc:
        print(f"redact: cannot read {args.path}: {exc}", file=sys.stderr)
        return 1
    out = json.dumps(summarise(report), indent=2)
    if args.out:
        with open(args.out, "w", encoding="utf-8") as fh:
            fh.write(out + "\n")
        print(f"redacted report: {args.out}")
    else:
        print(out)
    return 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
