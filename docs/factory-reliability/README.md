# Factory reliability: findings from December 14, 2026

## What happened

On strix the factory stopped twice in one morning, and each stop needed a person to read the bridge's state by hand.

1. With one lane, four reviewers held their lanes while each waited on a subagent model-cost consent. The Studio showed one consent, an answer could reach the wrong agent, and the drain for a deploy reported those reviewers as "running, 0 waiting", so the deploy sat for hours. The consent and user-direction IDs are fixed in #431 and #432. The bridge keying permission answers by session is a separate change.
2. After lanes were raised to the host's slot limit (16), the first scheduling pass spawned and resumed workers until every agent slot was taken, then blocked inside a resume waiting for a slot that no idle worker would release. The health block kept showing the last good pass time, which was zero, and nothing said a pass was stuck. The daemon's own restart then waited on the same stuck step, and only `restart --now` cleared it.
3. Pressing Merge on a reviewed item sent `runChoice: continue` because a step was briefly prepared. The merged item then asked "what does the continued run do next", which the Studio showed as an item back in implementing with an error.
4. The in-place re-exec left 43 defunct `marshal` children that the new image never reaps.
5. Deploying from a worktree built the Studio into the worktree rather than into the unit's `--studio-dir`, and stamped the binaries with the parent checkout's commit and `+dirty`.
6. A project root that does not exist yet under a symlinked trusted root (macOS `/tmp`, a symlinked home) is refused as outside the allow-list.
7. The item page never shows a worker's own approval request, so a person told "this item waits on you" has nothing to answer there.
8. The Floor failed on a phone over mobile data with `TypeError: Failed to fetch`. `GET /api/factory/items` answers every item's whole record, which on strix was 115 items and 31.5 MB. 62 of them were closed, and rounds and effects made up most of it.
9. Three workers ended their turns offering options with one recommended, then stopped for a person, who each time took the recommendation. One of those questions held a deploy drain for most of an hour.
10. A ready item stacked on another item's branch offered Merge and complete with Complete as the primary action. Pressing merge drew the bridge's refusal in red, naming the need only by its 32-character ID inside a branch name. Nothing linked to the need, and the need's own finish did not say which items were waiting on it. Separately, a failed merge showed the forge's refusal as it came ("405: 6 of 6 required status checks are expected"), which did not say that the branch was behind main.
11. A stopped item could not be ended. Plan 8's item was stopped because another pull request did the same work and merged, and discarding it was refused because only a draft can be discarded. A stopped item admits only a retry, which restarts the work, so it stayed on the Floor.

## Decisions

- A scheduling pass never blocks on an agent slot. A step that needs one and finds none stays prepared and is tried again on a later pass. The lanes a host runs are capped by how many workers its items can hold at once, and the host settings say so.
- Factory health reports a pass in progress and how long it has run, and the Studio says when that is longer than a pass should take.
- The daemon reaps every child it inherits across a re-exec.
- Merge from the Studio finishes a reviewed item unless the person chose to continue it.
- A deploy from a worktree publishes the Studio where the unit serves it and stamps the version from the worktree's own commit.
- Trusted-root checks resolve the nearest existing ancestor of a path that does not exist yet.
- A worker's approval request is answered where the item is shown.
- The Floor loads a summary of each item, without its history, and an item's full record loads when it is opened.
- A worker carries on with its own in-scope recommendation unless it says only the person can decide. The factory records what it chose, and a project can turn this off.
- A ready item whose merge waits on a need says so before anything is pressed, names and opens that need, and does not offer the merge the bridge would refuse. The need's finish lists the items waiting on it.
- A stopped item can be closed with a reason. Closing refuses while a live item depends on it, and the item records that it closed without landing.

## Plans

The plans are independent unless a plan says otherwise. They are written to be run by the factory, one work item each.

1. [A pass never waits for an agent slot](plans/2026-12-14-slot-wait-plan.md)
2. [Health shows a pass in progress](plans/2026-12-14-pass-in-progress-plan.md)
3. [Reap the children a re-exec inherits](plans/2026-12-14-reap-inherited-children-plan.md)
4. [Merge finishes a reviewed item](plans/2026-12-14-merge-finishes-plan.md)
5. [A worker's approval request on the item page](plans/2026-12-14-item-worker-ask-plan.md)
6. [Deploy from a worktree publishes the Studio and the right version](plans/2026-12-14-worktree-deploy-plan.md)
7. [Trusted roots for a path that does not exist yet, and the other Mac-only test failures](plans/2026-12-14-trusted-root-new-path-plan.md)
8. [The Floor loads a summary, not every item's history](plans/2026-12-14-slim-item-list-plan.md)
9. [A worker takes its own recommendation](plans/2026-12-14-recommended-answer-plan.md)
10. [A stacked item's finish names the merge that comes first](plans/2026-12-14-stacked-finish-plan.md)
11. [A stopped item can be closed](plans/2026-12-14-close-stopped-plan.md)
