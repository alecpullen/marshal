"""Build factory_submit_plans arguments for Factory verification."""
import argparse
import json
from pathlib import Path

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("project_id")
parser.add_argument("--defaults", type=Path)
parser.add_argument("--draft", action="store_true")
parser.add_argument("--round-causes-landed", action="store_true")
parser.add_argument("--ci-speed-3", metavar="ITEM_ID")
parser.add_argument("--existing-prepublish", metavar="ITEM_ID")
args = parser.parse_args()
defaults = json.loads(args.defaults.read_text(encoding="utf-8")) if args.defaults else {}
if not args.project_id.strip() or not isinstance(defaults, dict):
    parser.error("supply a project ID and a JSON object for defaults")
for item_id in (args.ci_speed_3, args.existing_prepublish):
    if item_id is not None and (not item_id.strip() or item_id.startswith("key:")):
        parser.error("supply the stored Factory item ID")

root = Path(__file__).resolve().parent
spec = "\n\n".join(
    (root / name).read_text(encoding="utf-8").strip()
    for name in ("spec.md", "references.md")
)
round_causes = "d35bd9ffe13c25361cabe939f8dce42a"
needs = {
    1: [] if args.round_causes_landed else [round_causes],
    2: [],
    3: [args.existing_prepublish or "key:verification-1"],
    4: ["key:verification-3"],
}
plans = []
for number in range(2 if args.existing_prepublish else 1, 5):
    plan = (root / f"2026-12-16-verification-{number}-plan.md").read_text(encoding="utf-8")
    plans.append({
        "key": f"verification-{number}",
        "title": plan.splitlines()[0].removeprefix("# "),
        "plan": plan,
        "spec": spec,
        "needs": needs[number],
        "notAlongside": [args.ci_speed_3] if number == 1 and args.ci_speed_3 else [],
    })
print(json.dumps({
    "projectId": args.project_id,
    "requestId": "factory-verification-followup-v1" if args.existing_prepublish else "factory-verification-v1",
    "title": "Factory verification, usage and acceptance",
    "defaults": defaults,
    "plans": plans,
    "expectedPlans": len(plans),
    "dryRun": not args.draft,
}, ensure_ascii=False, indent=2))
