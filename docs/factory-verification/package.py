"""Build factory_submit_plans arguments for Factory verification."""
import argparse
import json
from pathlib import Path

parser = argparse.ArgumentParser(description=__doc__)
parser.add_argument("project_id")
parser.add_argument("--defaults", type=Path)
parser.add_argument("--draft", action="store_true")
args = parser.parse_args()
defaults = json.loads(args.defaults.read_text(encoding="utf-8")) if args.defaults else {}
if not args.project_id.strip() or not isinstance(defaults, dict):
    parser.error("supply a project ID and a JSON object for defaults")

root = Path(__file__).resolve().parent
spec = "\n\n".join(
    (root / name).read_text(encoding="utf-8").strip()
    for name in ("spec.md", "references.md")
)
needs = {
    1: [],
    2: [],
    3: ["key:verification-1"],
    4: ["key:verification-3"],
}
plans = []
for number in range(1, 5):
    plan = (root / f"2026-12-16-verification-{number}-plan.md").read_text(encoding="utf-8")
    plans.append({
        "key": f"verification-{number}",
        "title": plan.splitlines()[0].removeprefix("# "),
        "plan": plan,
        "spec": spec,
        "needs": needs[number],
        "notAlongside": [],
    })
print(json.dumps({
    "projectId": args.project_id,
    "requestId": "factory-verification-v1",
    "title": "Factory verification, usage and acceptance",
    "defaults": defaults,
    "plans": plans,
    "expectedPlans": len(plans),
    "dryRun": not args.draft,
}, ensure_ascii=False, indent=2))
