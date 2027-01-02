# Factory verification 1 — Pre-publish check profiles

**Factory key** `verification-1`

**Needs** None. Start from a base that contains the merged CI speed implementations listed in references.md.

**Goal** Extend the shipped pre-push checks with approved profiles and a safe agent-side runner (D1–D2).

**Architecture** Use a driver-only ACP operation and one controller boundary before publication. Keep same-round repair and existing CI gates.

**Tech stack** Go, ACP, Git, existing sandbox.

**Spec** [Factory verification](spec.md) and [in-flight work](references.md), included as text in the Factory spec field. Read AGENTS.md and docs/ARCHITECTURE.md.

## Global constraints

Use the current execution base and the existing Factory lifecycle. Keep web/ standard-library-only. Append optional wire fields with omitempty, regenerate the Dart contract and keep old journals byte-stable. Use isolated fixtures and injected dependencies in ordinary tests. Commit each task separately.

## Review focus

- An untrusted checkout can replace a selected executable or request a different target.
- Passing output from a mutable or wrong checkout becomes misleading evidence.
- Three failures or a lost response could become free work forever or push the wrong head.

## Task 1: Resolve profiles and freeze the selected check

**Files** Add internal/verification/profile.go and internal/app/config/verification_test.go. Extend config layering, web/bridge/{contract/factory.go,factory_defaults.go,factory_store.go,mcp_factory_tools.go} and approval revision helpers.

- [ ] Add failing coverage. TestVerificationProfile covers project overrides, unknown aliases, executable digests, profile changes between dry run and approval, old items and legacy journals.
- [ ] Run `scripts/test.sh quick ./internal/app/config ./web/bridge -run TestVerificationProfile` and confirm the test reaches the missing behaviour.
- [ ] Add a user-global catalog. Expose safe descriptors and capability through host/verification_profiles on the driver connection. Resolve optional FactoryConfig.prePublishProfile by name and freeze descriptor server-side, including settings digest. Use the approval and revision paths the current branch provides. Regenerate the Dart contract and add a redacted host config example.
- [ ] Repeat the focused test and commit the completed task.

## Task 2: Run the check from an immutable candidate

**Files** Add internal/verification/{runner,runner_test}.go, internal/acpwire/verification.go, internal/acp/verification.go and update internal/acp/host.go. Extend the existing scripts/ci/prepush.sh and scripts/ci/prepush_test.sh only where needed for typed results.

- [ ] Add failing coverage. TestVerificationRunner covers viewer and mismatched session refusal, missing sandbox capability, exact committed candidate and base, cancellation, log limits, dirty original worktree, local fixture, and test versus setup failure.
- [ ] Run `scripts/test.sh quick ./internal/verification ./internal/acp -run TestVerificationRunner` and confirm the test reaches the missing behaviour.
- [ ] Define session/verification_run with item/effect identity, approval, profile digest and base/head/tree, plus optional case ID for Plan 4. Derive checkout and project identity from the owned session. Run via an injected isolated executor, with real capability checks and cleanup. Use a pinned profile command around scripts/test.sh for the Marshal example. Return bounded typed evidence and reject candidate-supplied override inputs.
- [ ] Repeat the focused test and commit the completed task.

## Task 3: Wire the same-round pre-publish retry

**Files** Extend web/bridge/{factory_prepush.go,factory_controller.go,factory_effects.go,factory_recovery.go,factory_prompts.go,factory_timeline.go,contract/factory.go} and add factory_prepublish_test.go.

- [ ] Add failing coverage. TestFactoryPrePublish covers pass, confirmed failure, same-round retry, maximum repeat, unavailable, timeout, pause, stale evidence, first publish, update rollback, prior pushed head, restart and another eligible item progressing during a slow check.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryPrePublish` and confirm the test reaches the missing behaviour.
- [ ] Use factoryRunPrePushForPush and its existing publish and update call sites. Add a profile-specific executor and typed evidence to the existing pre-push record while keeping legacy command configs intact. Journal check intent and outcome before the push can proceed, using the existing effect recovery model. Carry compact failure evidence via the existing same-round retry and repeat cap. Hold the push until the check passes. Bind the next push to the checked candidate, and never substitute the local candidate for the remote lease. Expose stage timing using the existing timeline.
- [ ] Repeat the focused test and commit the completed task.

## Acceptance

Run `scripts/test.sh quick ./internal/verification ./internal/acp ./web/bridge/...`. Prove an initial candidate can fail, be repaired without spending a new round, pass and publish exactly once, with normal CI and review. Document the existing hooks extended by this change and how unsupported workspaces surface a decision. Add a compatibility test proving legacy configured commands keep their existing behavior.
