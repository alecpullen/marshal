#!/usr/bin/env python3
"""Marshal web listener end-to-end suite.

Drives the live bridge over HTTP the way the Studio does, across every
route group, and reports defects with the request that produced them.

    python3 scripts/e2e/run_e2e.py \
        --base unix:/run/user/1000/marshal/daemon/web.sock \
        --project /tmp/w5proj --project2 /tmp/w5proj2 \
        --repo w5forge --workspace w5prev

Groups are selected with --groups (default: all but the remote-operator
deployment). A group that needs a precondition the environment lacks skips
its checks rather than failing.

Group J is the exception: it needs its own deployment, not a --base. Run it
with `--groups J --remote-operator`, which boots two daemons, a disposable
sshd and two authenticated proxied origins (remote_operator_fixture.py), runs
the journey's HTTP checks, and tears the deployment down again. With
--require-fixtures a missing fixture is a failure instead of a skip, which is
how the CI job cannot pass silently.
"""

from __future__ import annotations

import argparse
import json
import os
import sys
import time

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))

from e2e_client import Client  # noqa: E402
from harness import Ctx, Env, Suite  # noqa: E402
from remote_operator_fixture import (  # noqa: E402
    FixtureBroken,
    FixtureUnavailable,
    RemoteOperatorFixture,
)

import checks_agents  # noqa: E402
import checks_errors  # noqa: E402
import checks_forge  # noqa: E402
import checks_ops  # noqa: E402
import checks_remote_operator  # noqa: E402
import checks_secrets  # noqa: E402
import checks_sessions  # noqa: E402
import checks_spa  # noqa: E402
import checks_terminal  # noqa: E402
import checks_workspaces  # noqa: E402

GROUPS = {
    "A": ("sessions", checks_sessions),
    "B": ("agents", checks_agents),
    "C": ("terminal", checks_terminal),
    "D": ("ops", checks_ops),
    "E": ("workspaces", checks_workspaces),
    "F": ("secrets", checks_secrets),
    "G": ("forge", checks_forge),
    "H": ("errors", checks_errors),
    "I": ("studio shell", checks_spa),
    "J": ("remote operator", checks_remote_operator),
}

# Every group but J runs against --base. J boots its own deployment.
DEFAULT_GROUPS = "ABCDEFGHI"


def parse_args(argv: list[str]) -> argparse.Namespace:
    p = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    p.add_argument(
        "--base",
        default=os.environ.get("E2E_BASE", "http://127.0.0.1:7700"),
        help="the daemon's web listener: unix:/path/web.sock or http://127.0.0.1:PORT",
    )
    p.add_argument("--project", default=os.environ.get("E2E_PROJECT", "/tmp/w5proj"))
    p.add_argument("--project2", default=os.environ.get("E2E_PROJECT2", "/tmp/w5proj2"))
    p.add_argument("--repo", default=os.environ.get("E2E_REPO", "w5forge"))
    p.add_argument("--workspace", default=os.environ.get("E2E_WORKSPACE", "w5prev"))
    p.add_argument("--agent-image", default=os.environ.get("E2E_AGENT_IMAGE", ""))
    p.add_argument("--forge-url", default=os.environ.get("E2E_FORGE_URL", ""))
    p.add_argument("--provider", default=os.environ.get("E2E_PROVIDER", ""))
    p.add_argument("--model", default=os.environ.get("E2E_MODEL", ""))
    p.add_argument(
        "--groups",
        default=DEFAULT_GROUPS,
        help=f"which groups to run, e.g. ABH (default: {DEFAULT_GROUPS}; J is opt-in)",
    )
    p.add_argument("--json", dest="json_out", default="", help="write a JSON report here")
    p.add_argument("-v", "--verbose", action="store_true", help="print each check as it runs")
    p.add_argument("--timeout", type=float, default=30.0, help="per-request timeout")
    # The remote-operator deployment (group J).
    p.add_argument(
        "--remote-operator",
        action="store_true",
        help="boot the two-daemon remote-operator fixture for group J",
    )
    p.add_argument(
        "--remote-root",
        default=os.environ.get("E2E_REMOTE_ROOT", ""),
        help="where the fixture's private tree goes (default: a fresh temporary directory)",
    )
    p.add_argument(
        "--webbridge-bin",
        default=os.environ.get("E2E_WEBBRIDGE_BIN", ""),
        help="the webbridge binary (default: ./webbridge, else built with go)",
    )
    p.add_argument(
        "--marshal-bin",
        default=os.environ.get("E2E_MARSHAL_BIN", ""),
        help="the marshal binary (default: ./marshal, else built with go)",
    )
    p.add_argument(
        "--studio-dir",
        default=os.environ.get("E2E_STUDIO_DIR", ""),
        help="the Studio build to serve (default: share/marshal/studio)",
    )
    p.add_argument(
        "--build-studio",
        action="store_true",
        help="build the Studio with flutter when no build is present "
        "(--no-web-resources-cdn, the repository's offline setting)",
    )
    p.add_argument(
        "--require-fixtures",
        action="store_true",
        help="a missing or broken remote-operator fixture is a failure, not a skip, "
        "and so is a required check that skips mid-journey for want of the state "
        "the run declared it would have (CI)",
    )
    p.add_argument(
        "--keep-fixture",
        action="store_true",
        help="leave the fixture's tree on disk after teardown, and print its path",
    )
    return p.parse_args(argv)


def select_groups(args: argparse.Namespace) -> list[str]:
    selected = [g for g in args.groups.upper() if g in GROUPS]
    unknown = [g for g in args.groups.upper() if g not in GROUPS]
    if unknown:
        print(f"warning: ignoring unknown groups {unknown}", file=sys.stderr)
    return selected


def start_fixture(args: argparse.Namespace, selected: list[str]):
    """The group J deployment, or the reason there is none."""
    if "J" not in selected:
        return None, ""
    if not args.remote_operator:
        return None, (
            "group J boots its own two-daemon deployment: run it with "
            "--groups J --remote-operator"
        )
    try:
        fixture = RemoteOperatorFixture(
            root=args.remote_root,
            webbridge_bin=args.webbridge_bin,
            marshal_bin=args.marshal_bin,
            studio_dir=args.studio_dir,
            build_studio=args.build_studio,
            keep=args.keep_fixture,
        ).start()
    except FixtureUnavailable as exc:
        return None, str(exc)
    except FixtureBroken as exc:
        fixture_message = f"the remote-operator fixture started but does not route: {exc}"
        return None, fixture_message
    return fixture, ""


def main(argv: list[str]) -> int:
    args = parse_args(argv)
    selected = select_groups(args)
    if not selected:
        print("error: no known groups selected", file=sys.stderr)
        return 2

    fixture, fixture_reason = start_fixture(args, selected)
    if fixture is None and "J" in selected and args.require_fixtures:
        print(f"error: the remote-operator fixture is required and is not available: {fixture_reason}",
              file=sys.stderr)
        return 2

    env = Env(
        base=args.base,
        project=args.project,
        project2=args.project2,
        repo_id=args.repo,
        workspace=args.workspace,
        agent_image=args.agent_image,
        forge_url=args.forge_url,
        provider=args.provider,
        model=args.model,
    )
    # A run that only selects J has no --base to probe: the fixture's published
    # origin is the deployment. Every other run still needs a reachable bridge.
    needs_base = any(g != "J" for g in selected) or fixture is None
    if needs_base:
        probe = Client(args.base, timeout=args.timeout).get("/api/config")
        if not probe.ok:
            print(
                f"error: bridge at {args.base} is not answering /api/config "
                f"({probe.status}: {probe.error()})",
                file=sys.stderr,
            )
            if fixture is not None:
                fixture.stop()
            return 2

    client = fixture.contexts["A"].client if fixture is not None else Client(args.base, timeout=args.timeout)
    if fixture is not None:
        env.base = fixture.studio_proxy.origin
    ctx = Ctx(client=client, env=env)
    if fixture is not None:
        ctx.set("fixture", fixture)
    suite = Suite(
        ctx, verbose=args.verbose, require_fixtures=args.require_fixtures
    )

    print(f"Marshal E2E — {env.base} — groups {''.join(selected)}")
    print(f"  project={env.project} project2={env.project2} repo={env.repo_id} ws={env.workspace}")
    if fixture is not None:
        print(
            "  fixture: home "
            f"{fixture.summary['hosts']['home']['instanceId']} (published {fixture.summary['studioOrigin']}), "
            f"worker {fixture.summary['hosts']['worker']['instanceId']} over ssh, "
            f"preview {fixture.summary['previewOrigin']}"
        )
    elif "J" in selected:
        print(f"  group J skipped for the whole run: {fixture_reason}")
    print("-" * 72)

    started = time.monotonic()
    try:
        for g in selected:
            label, module = GROUPS[g]
            print(f"[{g}] {label}")
            module.register(suite)
    finally:
        # Teardown runs after failed assertions too: the fixture's processes,
        # sshd and temporary tree never outlive the run.
        if fixture is not None:
            fixture.stop()
            print("fixture: torn down")
    elapsed = time.monotonic() - started

    print()
    print(suite.report())
    print(f"elapsed: {elapsed:.1f}s")
    if args.json_out:
        report = json.loads(suite.json_report())
        report["invocation"] = {
            "groups": "".join(selected),
            "remoteOperator": args.remote_operator,
            "base": env.base,
        }
        if fixture is not None:
            report["fixture"] = fixture.summary
        elif "J" in selected:
            report["fixture"] = {"unavailable": fixture_reason}
        with open(args.json_out, "w", encoding="utf-8") as fh:
            fh.write(json.dumps(report, indent=2))
        print(f"json report: {args.json_out}")
    return 1 if suite.defects else 0


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
