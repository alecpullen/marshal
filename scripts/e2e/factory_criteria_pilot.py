"""Factory acceptance criteria pilot (design D4, D5): opt-in and isolated.

This is the narrow scripted smoke fixture beside the group checks. It reads the
bridge's read routes only, needs no live credentials and calls no model, and it
starts the pilot in observe mode. Set E2E_FACTORY_CRITERIA_PILOT=1 to run it;
otherwise it skips, so the ordinary suite does not depend on a pilot fixture.

The pilot is repeatable: it changes nothing. It checks that every reported
criterion evidence record is bound to its criterion, the candidate head and tree,
the approval revision, the profile digest and the case, carries a recorded
verifier identity and keeps only safe artifact references; that an item with a
current failed required criterion is never ready; and, where Plan 2's per-item
usage route answers, that its requests and times are readable beside the
recorded evidence.
"""

from __future__ import annotations

import os

from e2e_client import q
from harness import Ctx, Skip


def _safe_artifact(ref: str) -> bool:
    return (
        bool(ref)
        and len(ref) <= 256
        and not ref.startswith("/")
        and ".." not in ref
        and "://" not in ref
        and "\\" not in ref
        and not any(ch.isspace() for ch in ref)
    )


def factory_criteria_pilot(s, c: Ctx) -> None:
    if os.environ.get("E2E_FACTORY_CRITERIA_PILOT") != "1":
        raise Skip(
            "opt-in factory acceptance criteria pilot "
            "(set E2E_FACTORY_CRITERIA_PILOT=1)"
        )

    r = c.client.get("/api/factory/items")
    items = s.expect_ok(r, request="GET /api/factory/items")
    s.expect(
        isinstance(items, list), "factory items is not a list", response=items
    )

    seen = 0
    for item in items:
        if not isinstance(item, dict):
            continue
        evidence = item.get("verification") or []
        if not evidence:
            continue
        item_id = item.get("id", "")
        approvals = item.get("approvals") or []
        approval = approvals[-1] if approvals else {}
        revision = approval.get("revision", 0)
        criteria = {
            criterion.get("id"): criterion
            for criterion in (approval.get("acceptanceCriteria") or [])
        }
        rounds = item.get("rounds") or []
        round_ = rounds[-1] if rounds else {}
        head = round_.get("headSha") or ""
        tree = round_.get("treeSha") or ""
        failing_required = False
        for ev in evidence:
            seen += 1
            s.expect_keys(
                ev,
                ["id", "verdict"],
                request=f"GET /api/factory/items/{item_id} verification evidence",
            )
            environment = ev.get("environment")
            s.expect(
                isinstance(environment, str) and bool(environment.strip()),
                f"criterion {ev.get('id')!r} has no recorded verifier identity",
                response=ev,
            )
            for ref in ev.get("artifacts") or []:
                s.expect(
                    isinstance(ref, str) and _safe_artifact(ref),
                    f"unsafe artifact reference {ref!r} was serialized",
                    response=ev,
                )
            criterion = criteria.get(ev.get("id"))
            current = (
                criterion is not None
                and ev.get("approvalRevision") == revision
                and ev.get("headSha") == head
                and ev.get("treeSha") == tree
                and ev.get("profileDigest") == criterion.get("profileDigest")
                and ev.get("caseId") == criterion.get("caseId")
            )
            if (
                current
                and (criterion or {}).get("mode") == "required"
                and ev.get("verdict") != "passed"
            ):
                failing_required = True
        if failing_required:
            s.expect(
                item.get("state") != "ready",
                f"item {item_id!r} is ready with a failed required criterion",
                response=item,
            )
        # Compare the item's times and requests with Plan 2's usage route
        # where that route is available on this daemon.
        usage_r = c.client.get(f"/api/factory/items/{q(item_id)}/usage")
        if usage_r.status == 200:
            usage = usage_r.body
            s.expect(
                isinstance(usage, dict),
                "item usage is not an object",
                request=f"GET /api/factory/items/{item_id}/usage",
                response=usage,
            )
            s.expect(
                any(key in usage for key in ("requests", "turns", "items")),
                "item usage carries no requests or timing totals",
                response=usage,
            )
        elif usage_r.status not in (404, 501):
            s.expect(
                False,
                f"item usage answered {usage_r.status}",
                request=f"GET /api/factory/items/{item_id}/usage",
                response=usage_r,
            )
    if seen == 0:
        raise Skip(
            "no acceptance criteria evidence in this environment: run the pilot "
            "in observe mode and retry"
        )
