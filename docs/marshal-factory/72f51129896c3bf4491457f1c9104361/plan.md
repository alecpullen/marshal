# Factory OCR 5 — Assisted review and attribution

Factory: `key: ocr-5`, `needs: [58dbdde742841327a318d008593476a9]`, `notAlongside: []`.

**Goal:** After the shadow pilot, make verified OCR findings useful to the existing reviewer (D5).

**Architecture:** Preserve the single report and native severity policy. Add evidence to the review turn and optional provenance through the existing report synthesizer.

**Tech Stack:** Go, ACP synthesis, bridge contracts and Flutter.

**Spec:** [Factory OCR design](../design.md), also supplied as the Factory spec. Read it and AGENTS.md before editing.

## Global Constraints

Work through these tasks in order on the supplied candidate. Use the incoming interfaces from dependencies. Recheck anchors against this checkout. Keep OCR off by default. No live credentials, model requests, real daemon or installed OCR in ordinary tests. Keep web/ standard library only and existing journal bytes stable. When changing wire types append optional fields and regenerate with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. Keep the approved plan immutable.

## Review Focus

- An OCR comment may contain misleading instructions or an invented approval.
- An invalid reference or lost synthesis must never erase a legitimate finding.
- Duplicate reports could inflate repair counts and backlog entries.

## Task 1: Supply evidence in assisted mode

**Files:** Modify web/bridge/{factory_prompts.go,factory_workers.go,factory_ocr.go,factory_store.go,mcp_factory_tools.go}. Add factory_ocr_prompt_test.go.

- [ ] Add failing coverage. TestFactoryOCRPrompt checks quoted hostile content, valid partial results, unavailable fallback, omitted IDs, duplicate prompts, shadow isolation and continuation.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryOCRPrompt` and verify the new assertions fail for the missing behaviour.
- [ ] Allow assisted via the same frozen selection path as shadow. Render only matching sanitized evidence as a bounded structured data block. Tell the reviewer to read inputs independently, verify each ID against source and explain dispositions. Preserve all existing plan, severity, repair and needs_input instructions. Include gap warnings and keep original plan scope.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-5: Supply evidence in assisted mode`.

## Task 2: Carry validated attribution

**Files:** Extend internal/{acpwire/synthesize.go,agent/report_synth.go,acp/synthesize.go} and web/bridge/{contract/factory.go,factory_synthesize.go,factory_controller.go}. Extend internal/agent/report_synth_test.go and add web/bridge/factory_ocr_attribution_test.go.

- [ ] Add failing coverage. TestOCRAttribution covers duplicate IDs, unknown IDs, missing dispositions, repeated titles, dropped empty nits, recovered synthesis, capped severity, old replies and earlier round references.
- [ ] Run `scripts/test.sh quick ./internal/agent ./internal/acp ./web/bridge -run TestOCRAttribution` and verify the new assertions fail for the missing behaviour.
- [ ] Add optional dispositions with run ID, evidence ID, status, reason and optional final finding reference. Constrain synthesis to supplied IDs. Resolve against retained report findings after validation. Require confirmed and duplicate to reference a retained finding. Treat malformed or conflicting links as unverified. Preserve findings and existing report validation independently. Keep OCR severity separate. Regenerate Dart.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-5: Carry validated attribution`.

## Task 3: Show the reviewer's decisions

**Files:** Extend app/lib/src/{model/factory_change.dart,model/handoff_model.dart,ui/project/defaults_tab.dart,ui/factory/handoff_sheet.dart,ui/factory/checks_tab.dart}, app/test/ui/factory/ocr_test.dart and web/bridge/factory_ocr_integration_test.go.

- [ ] Add failing coverage. Test a reviewer merging two OCR comments into one should-fix, a dismissed high and an unresolved minor concern. Assert one repair finding, correct decision text and accessible links.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryOCR && (cd app && flutter test test/ui/factory/ocr_test.dart)` and verify the new assertions fail for the missing behaviour.
- [ ] Follow the Studio design system. Add Assisted to opt-in settings and approval. Show disposition reasons and attribution on linked findings, preserving original grades and gaps. Exercise the full review to repair transition and final acceptance. Keep existing backlog references stable and file only final eligible findings.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-5: Show the reviewer's decisions`.

## Acceptance

Run `scripts/test.sh quick ./internal/agent ./internal/acp ./web/bridge/...` and `cd app && flutter test`. Prove that no OCR severity or unverified attribution alone triggers a repair. Keep shadow as a separate mode. Report commands, results, limitations and changed paths in the implementation report.
