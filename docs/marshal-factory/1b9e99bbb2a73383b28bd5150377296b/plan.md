# Factory verification 3 — Approve executable acceptance criteria

**Factory key** `verification-3`

**Needs** Plan 1. Keep the revision comparison and authorization behavior from #504.

**Goal** Let people define and approve structured criteria alongside ordinary Factory plans (D4).

**Architecture** Add a sparse typed criterion selection using the profile catalog. Reuse Factory dry run, approval snapshots and plan revisions.

**Tech stack** Go, Factory MCP/HTTP and Flutter.

**Spec** [Factory verification](spec.md) and [in-flight work](references.md), included as text in the Factory spec field. Read AGENTS.md and docs/ARCHITECTURE.md.

## Global constraints

Use the current execution base and the existing Factory lifecycle. Keep web/ standard-library-only. Append optional wire fields with omitempty, regenerate the Dart contract and keep old journals byte-stable. Use isolated fixtures and injected dependencies in ordinary tests. Commit each task separately.

## Review focus

- An invalid case ID or ignored sparse field would make an approval say more than it authorizes.
- A candidate or silent revision can lower required criteria after approval.

## Task 1: Validate and persist draft criteria

**Files** Extend web/bridge/{contract/factory.go,factory_store.go,factory_dryrun.go,factory_submission.go,mcp_factory_tools.go,factory_http.go} and add factory_acceptance_criteria_test.go.

- [ ] Add failing coverage. TestFactoryAcceptanceCriteriaDraft covers create, replace, batch dry run, missing case, unknown and duplicate IDs, unsupported profile, legacy omission and redaction.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryAcceptanceCriteriaDraft` and confirm the test reaches the missing behaviour.
- [ ] Append optional acceptanceCriteria to draft input and storage. Each entry carries id, assertion, verifier profile, case ID and mode. Validate 1–8 entries when present, bounded labels and stable case IDs. Use allowed host descriptors for resolved dry-run evidence. Reject unknown structured fields at existing boundaries. Keep prose-only plans working. Regenerate Dart.
- [ ] Repeat the focused test and commit the completed task.

## Task 2: Freeze criteria and surface changes at approval

**Files** Extend web/bridge/{factory_revision_controller.go,factory_revision_types.go,factory_store.go,factory_controller.go} and Flutter’s handoff and revision models and sheets. Add factory_acceptance_approval_test.go and focused Studio tests.

- [ ] Add failing coverage. TestFactoryAcceptanceCriteriaApproval covers changed catalog digest before approval, changed mode or case during a revision, a route-only amendment, two-item approval, replay and backward compatibility.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryAcceptanceCriteriaApproval` and confirm the test reaches the missing behaviour.
- [ ] Persist the resolved criteria and their digest with the approval. Preserve them on route-only changes. A criteria change must appear in the revision comparison and require the existing authorization. Display mode and selected case to the human. Allow draft selection from host-advertised profiles using the design system. Until Plan 4 indicates execution capability, accept observation-only selection in drafts and refuse approval of criteria that cannot run. Keep all pending requirements visible.
- [ ] Repeat the focused test and commit the completed task.

## Acceptance

Run `scripts/test.sh quick ./web/bridge/...` and `cd app && flutter test`. Show a complete dry-run payload and an authorized change from observe to required with a supported test capability stub. No criterion may appear passed before execution.
