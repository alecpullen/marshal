# Factory verification handoff

The [specification](spec.md) covers a fast pre-publish check, per-item cost reporting and executable acceptance criteria. [In-flight work](references.md) records the design PRs, active Factory work and integration decisions.

| Plan | Delivery | Depends on |
| --- | --- | --- |
| [1. Pre-publish checks](2026-12-16-verification-1-plan.md) | Approved check runner and same-round feedback | Rounds that count 2 if still in flight |
| [2. Usage and cost](2026-12-16-verification-2-plan.md) | Stage-level usage and timing for each item | Independent |
| [3. Acceptance approval](2026-12-16-verification-3-plan.md) | Typed criteria, dry run and revision approval | Plan 1 |
| [4. Acceptance execution](2026-12-16-verification-4-plan.md) | Evaluate against the candidate and pilot in observe mode | Plan 3 |

Plan 1 supersedes CI speed plan 4 from PR #357. If that work has started, revise the existing item or reuse the landed feature. Avoid starting both plans. If revising a separately submitted item, package Plans 2–4 with its real item ID.

## Factory submission

Check the references and `factory_defaults` for the chosen project. Generate JSON arguments for `factory_submit_plans` locally. Provide missing project settings in an optional JSON file through `--defaults`.

```sh
python3 docs/factory-verification/package.py "$PROJECT_ID"
python3 docs/factory-verification/package.py "$PROJECT_ID" --draft
```

The default payload includes the outstanding round-causes dependency as recorded on 16 December. Use `--round-causes-landed` when the target base already contains it. Use `--ci-speed-3 ITEM_ID` if the parallel-review implementation is active and needs a contention edge. Use `--existing-prepublish ITEM_ID` when the existing pre-publish item takes Plan 1's place. The script embeds the full current plan, spec and references. Its first output is a dry-run request. The second can create drafts after the dry run confirms the expected target, edges and plan count. Approval takes place through the normal Factory workflow.
