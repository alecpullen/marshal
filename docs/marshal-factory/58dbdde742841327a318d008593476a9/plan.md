# Factory OCR 4 — Studio settings, evidence and pilot

Factory: `key: ocr-4`, `needs: [key:ocr-3]`, `notAlongside: []`.

**Goal:** Let an operator select a permitted shadow profile and inspect coverage independently from the verdict (D4, D7).

**Architecture:** Project settings and handoff show the approved destination. Checks reads the stored round projection. Keep profile secrets on the host.

**Tech Stack:** Flutter Studio, generated client and kit.

**Spec:** [Factory OCR design](../design.md), also supplied as the Factory spec. Read it and AGENTS.md before editing.

## Global Constraints

Work through these tasks in order on the supplied candidate. Use the incoming interfaces from dependencies. Recheck anchors against this checkout. Keep OCR off by default. No live credentials, model requests, real daemon or installed OCR in ordinary tests. Keep web/ standard library only and existing journal bytes stable. When changing wire types append optional fields and regenerate with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. Keep the approved plan immutable.

## Review Focus

- An unavailable saved profile must remain visible without silently switching endpoints.
- A skipped or stale run with zero comments must not look clean.
- A pilot can accidentally score duplicate findings as incremental detections.

## Task 1: Show the selected destination

**Files:** Modify app/lib/src/{client/bridge_client.dart,model/project_model.dart,model/handoff_model.dart,ui/project/defaults_tab.dart,ui/factory/handoff_sheet.dart} and app/test/{model/project_model_test.dart,model/handoff_wire_test.dart,ui/factory/handoff_sheet_test.dart}.

- [ ] Add failing coverage. Test off, shadow, absent capability, stale profile, change of host, reset to off, submitted config and disclosure before approval.
- [ ] Run `cd app && flutter test test/model/project_model_test.dart test/model/handoff_wire_test.dart test/ui/factory/handoff_sheet_test.dart` and verify the new assertions fail for the missing behaviour.
- [ ] Read docs/studio-flutter/design-system.md before UI changes. Use the kit and tokens throughout. Offer Off and Shadow, list allowed profiles, show destination origin and model, explain what leaves the machine. Preserve unknown settings on unrelated edits. Require a refreshed choice on digest mismatch. Keep old hosts usable with OCR off.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-4: Show the selected destination`.

## Task 2: Display coverage and findings

**Files:** Extend app/lib/src/model/{factory_store,factory_change}.dart and app/lib/src/ui/factory/checks_tab.dart. Add app/test/ui/factory/ocr_test.dart and fixtures under app/test/support/screens.dart.

- [ ] Add failing coverage. Exercise legacy, running, complete empty, partial, skipped, unavailable, stale, failed, excluded paths, carried evidence and long Unicode text at narrow and desktop widths. Confirm no shadow filing action.
- [ ] Run `cd app && flutter test test/ui/factory/ocr_test.dart` and verify the new assertions fail for the missing behaviour.
- [ ] Project safe values in model. Show a separate Open Code Review section with shadow label, reviewed versus eligible counts, exclusions, reasons, version, model, tokens, elapsed time and original severities. Only enable location navigation when the displayed diff matches and a valid location exists. Keep the ordinary verdict and backlog controls independent. Reuse existing state components.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-4: Display coverage and findings`.

## Task 3: Rehearse the pilot without live services

**Files:** Add app/test/model/ocr_pilot_test.dart, app/test/support/ocr_fixtures.dart and docs/factory-ocr/pilot.md.

- [ ] Add failing coverage. Feed the plan 3 wire shape through the real model for two heads with one duplicate, one additional finding and one budget stop. Assert the selected round and final findings stay distinct.
- [ ] Run `cd app && flutter test test/model/ocr_pilot_test.dart` and verify the new assertions fail for the missing behaviour.
- [ ] Build reusable sanitized fixtures. Document D7 with setup, rollback to off, fixed range capture, reviewer scoring sheet, costs, baseline comparison and the decision for proceeding. Include a case where OCR misses a plan omission and explain why review independence matters. Leave live results empty.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-4: Rehearse the pilot without live services`.

## Acceptance

Run `cd app && flutter test` including boundary, tooltip, states, overflow and design checks. Supply the pilot procedure with blank results, leaving actual model runs to the operator. Report commands, results, limitations and changed paths in the implementation report.
