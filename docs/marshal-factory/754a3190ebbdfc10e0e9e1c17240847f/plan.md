# Factory OCR 3 — Shadow review lifecycle

Factory: `key: ocr-3`, `needs: [key:ocr-2]`, `notAlongside: []`.

**Goal:** Freeze opt-in OCR settings and record bounded shadow evidence on real Factory rounds without influencing review decisions (D1–D4).

**Architecture:** The controller owns durable state. The bridge invokes the reviewer ACP runtime through the existing registration. Keep the normal review effect and its report.

**Tech Stack:** Go bridge, ACP, generated Dart contract.

**Spec:** [Factory OCR design](../design.md), also supplied as the Factory spec. Read it and AGENTS.md before editing.

## Global Constraints

Work through these tasks in order on the supplied candidate. Use the incoming interfaces from dependencies. Recheck anchors against this checkout. Keep OCR off by default. No live credentials, model requests, real daemon or installed OCR in ordinary tests. Keep web/ standard library only and existing journal bytes stable. When changing wire types append optional fields and regenerate with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. Keep the approved plan immutable.

## Review Focus

- Changes to profile settings between dry run and approval must be visible.
- A stale completion could overwrite evidence after stop, approval change or restack.
- A shadow error must never substitute for an actual review or consume a repair.

## Task 1: Freeze the approved profile

**Files:** Extend web/bridge/{contract/factory.go,factory_types.go,factory_defaults.go,factory_store.go,mcp_factory_tools.go,factory_http.go}. Add factory_ocr_config_test.go.

- [ ] Add failing coverage. TestFactoryOCRConfig covers legacy replay, off, shadow, unsupported mode, unauthorized alias, stale digest, replacement, approval, defaults and MCP dry run. No dry run starts OCR.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryOCRConfig` and verify the new assertions fail for the missing behaviour.
- [ ] Add optional FactoryConfig.ocr with mode and profile. Resolve an allowed descriptor via host/ocr_profiles. Return safe profile choices via existing project settings read. Show digest, destination and model in resolved approval inputs and require unchanged selection at approval. Include in immutable approval config, revision copies and default merging. Never accept caller-supplied descriptor as authority. Regenerate Dart.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-3: Freeze the approved profile`.

## Task 2: Persist a bounded run

**Files:** Extend web/bridge/{contract/factory.go,factory_controller.go,factory_store.go,factory_recovery.go}. Add factory_ocr.go and factory_ocr_test.go.

- [ ] Add failing coverage. TestFactoryOCRRun covers matching reuse, stale events, restart between start and result, completed replay, oversized payload, invalid paths, carried review and zero legacy changes.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryOCRRun` and verify the new assertions fail for the missing behaviour.
- [ ] Append FactoryRound.ocrRun per D3, with running as a transient state. Implement guarded start and terminal mutations against the latest journal revision and pending review effect. Use existing store serialization, preserve other commands and refresh the controller snapshot before later writes. Do not hold locks over RPC. Recover ambiguous runs as unavailable. Bound and validate wire data independently. Regenerate Dart.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-3: Persist a bounded run`.

## Task 3: Drive the shadow pass

**Files:** Modify web/bridge/{factory_controller.go,factory_effects.go,factory_workers.go,factory_ocr.go}. Add factory_ocr_integration_test.go.

- [ ] Add failing coverage. TestFactoryOCRShadow uses fake ACP and scripted effects. Cover failed CI, resume, child continuation, needs_input answer, unsupported child, deadline, busy, cancellation, replaced checkout and successful empty review. Assert invocation count and D4 parity.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryOCRShadow` and verify the new assertions fail for the missing behaviour.
- [ ] Insert the pass after live worker checks and before BuildFactoryRepairPrompt. Use the approved base and head until plan 6. Verify session ownership, frozen digest and response identity. Bound background and deadline. Reuse evidence for the same approved range on continuation. Keep shadow out of all prompt and synthesis serialization including recovery. Parent cancellation and checkout drift follow existing stop and integrity paths.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-3: Drive the shadow pass`.

## Acceptance

Run `scripts/test.sh quick ./web/bridge/...` including replay and contract currency. Prove identical prompt, report, readiness, backlog and PR body for the same scripted review with OCR off and shadow. Report commands, results, limitations and changed paths in the implementation report.
