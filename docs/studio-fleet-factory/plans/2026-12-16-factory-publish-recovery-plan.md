# Factory publish recovery implementation plan

> **For agentic workers.** Use superpowers:executing-plans or superpowers:subagent-driven-development to implement and verify each task.

**Goal** — The Factory automatically publishes finished work from a replacement implementer when it can prove ownership and preserve both the candidate and the recorded PR head.

**Architecture** — Check out the owned delivery branch before a post-seed implementer starts. Give the existing publish effect a journaled recovery path for older detached checkouts. Use the current forge head and the Factory's recorded Git evidence to distinguish automatic recovery from a decision that needs a person.

**Tech stack** — Go, Git, the Factory effect journal, and Flutter's Factory view models.

**Design references** — [Factory convergence](../factory-convergence-design.md) and [Factory recovery routing](../factory-recovery-routing-spec.md).

## Incident and acceptance criteria

Three replacement implementers started at raw commits and finished with detached HEADs. Their implementation effects completed. The next effect failed while reading the local branch, before it checked the remote or attempted a push.

| Delivery PR | Retained candidate | Remote-only history |
| --- | --- | --- |
| #500, Self-resolving stops 2 | `9728272cd`, one commit ahead | None |
| #516, Factory queue priority 3 | `7d3f60b3d`, four commits on the recorded base | `682fde66b`, the journaled restack head carrying the seeded plan and spec |
| #499, Audit 3 | `9f0db4280`, one commit ahead | None |

All three shapes must continue through the normal publish and checks flow without an inbox request, another implementation turn, or another repair round. A clean, verified reconciliation of the #516 shape must preserve the seed files and the four candidate commits. The first-seed path and reviewer checkouts keep their existing Git behavior.

## Constraints and review focus

- Keep Git and recovery policy in `web/bridge`. Reuse the checkout ownership checks, the effect journal, the daemon's admission gate, and the existing remote read-back.
- Establish that the checkout belongs to the effect's item, worker, role, session, and spawn. Confirm it is idle and clean, and pin the journaled candidate commit, tree, and the expected delivery head before writing refs.
- Preserve the original candidate and the recorded remote as ancestors of any automatic integration. A changed remote gets the existing ownership handling. An ambiguous or dirty checkout needs a precise refusal.
- Exercise a pre-existing local branch, a restart after creating a recovery commit, an already-completed push, concurrent remote movement, and a divergent seed with overlapping paths.

## Task 1 — Start replacement implementers on the owned branch

**Files** — `web/bridge/factory_workers.go`, `web/bridge/fleet.go`, `web/bridge/worktree.go`, and `web/bridge/factory_workers_test.go`.

- [x] Add `TestFactoryReplacementImplementerOwnsDeliveryBranch`. Use a real temporary Git clone and cover both a journaled round head and the first round after a restack with no candidate head. The latter should start from the recorded delivery head, including the seed. Assert the worker starts at the expected commit with its symbolic branch set to the item branch. Add a reviewer case with an exact detached commit and a first-seed case with the existing seed flow.
- [x] Make `SpawnFactoryWorker` derive the start SHA and branch together. For a post-seed implementer, use the round head if present, otherwise the last journaled publish or restack head on the owned delivery branch. Pass the owned branch through the internal Factory spawn options and attach it in checkout preparation before a runtime or session can begin. Validate any pre-existing branch against the expected starting SHA. Preserve raw commit checkouts for reviewers and pre-seed workers.
- [x] Run `scripts/test.sh full ./web/bridge -run 'FactoryReplacementImplementer|FactorySeedAndPublish|FactoryFreshResume' -count=1`.

## Task 2 — Recover a verified detached publish automatically

**Files** — `web/bridge/factory_git.go`, `web/bridge/factory_effects.go`, `web/bridge/factory_controller.go`, `web/bridge/factory_recovery.go`, and `web/bridge/factory_conflict_repair_push_test.go`.

- [x] Add `TestFactoryRecoversDetachedPublish` using a real bare Git remote. Cover a direct descendant, the #516 seed-only divergence, an existing local branch at the recorded head, a dirty checkout, a changed local branch, and a remote that changes during publish. Include a seed fixture with overlapping candidate edits and verify the conflict preserves both tips.
- [x] Inspect detached state before generic publish errors are classified. Reuse the last completed implementation outcome and the pending publish effect for the exact candidate. Recheck the owned remote branch against `factoryPublishExpected`. If that head is already an ancestor, attach to the owned branch at the candidate. For the seed-only divergence, require the remote-only commits to be Factory-recorded seed or restack output. Check that the candidate delta from the common base does not touch the seeded paths, then merge the two tips in an isolated checkout. Before publishing the integration as a fast-forward, verify both tips are ancestors and every seeded path matches the recorded remote tree. Use the existing Factory-owned conflict repair flow when it can establish the inputs to a repair.
- [x] Journal the candidate, expected remote and resolved target before the remote write. Run the retry through the Factory scheduler and daemon admission gate, including when replay finds a legacy uncertain publish. After restart, recheck refs and accept remote read-back of the recorded target as completion. Reuse the same prepared target and effect identity if the remote remains at the expected old head. A changed or unverifiable remote follows existing ownership or recovery handling. Publish recovery uses the existing scheduler retry budget and consumes zero worker rounds.
- [x] Add `TestFactoryReplaysDetachedPublish` with crash points after local attachment or integration, after dispatch, and after the remote update before journal completion. Assert one logical publish, the original candidate still reachable, read-back of the expected target, ordinary checks scheduling, and zero operator requests. Include a persisted legacy uncertain publish and verify recovery uses journal and Git evidence rather than parsing the old error text.
- [x] Run `scripts/test.sh full ./web/bridge -run 'Factory(RecoversDetachedPublish|ReplaysDetachedPublish|AdvanceRepublishes|.*ConflictRepair)' -count=1`.

## Task 3 — Report the step that actually needs a person

**Files** — `web/bridge/factory_status.go`, `web/bridge/occurrences.go`, `app/lib/src/model/work_item_model.dart`, and their existing tests.

- [x] Add assertions that automatic repair appears in item activity without creating a Needs You occurrence. For a held publication with a changed or unverifiable checkout, assert that the item and the notification say “The Factory couldn’t publish the changes” and carry the verified reason in the item's details. Reserve the worker-loss wording for cases where observation genuinely cannot account for the worker or its active work.
- [x] Project the typed publish failure through existing status and activity fields where possible. If a contract type changes, regenerate the Dart contract and add a compatibility case for records written by the old daemon.
- [x] Run `scripts/test.sh quick ./web/bridge ./web/bridge/contract/dartgen` and run the focused Factory work-item model tests from `app/`.

## Implementation record

- Recovery records a preparation on the existing publish effect before attaching the delivery branch. It creates an integration using Git’s merge tree and the two exact parent commits, leaving the candidate checkout untouched until the journal owns the target. Replay verifies the same target and completes from remote read-back or requeues the same effect through the normal scheduler.
- The remote update uses an explicit old-head lease after proving the recorded remote is an ancestor of the target. The lease protects the fast-forward from an intervening change even when Git would ordinarily accept an update from the intervening head. Tests cover an intervening move to another ancestor and deletion.
- The finished implementation and the recorded remote supply the two integration inputs. For a restacked seed the journal supplies its exact base, head and tree. Recovery checks the original seed’s paths and tree entries when they are available. A later clone can instead verify the approved seed files by their bytes. An overlap with the candidate, or an unverifiable seeded edit, holds publication. The existing base-conflict repair flow starts from a published candidate, so it cannot safely resolve an overlap inside this unpublished candidate.
- The recovered target goes through the usual pre-push check. Recovery carries the same rounds and effect ID forward to checks. Studio activity identifies automatic recovery, and a publication hold uses the precise checkout or remote reason in the item and names publication in its notification.
