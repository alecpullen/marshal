# Factory OCR 6 — Repair ranges and session comparison

Factory: `key: ocr-6`, `needs: [key:ocr-5]`, `notAlongside: []`.

**Goal:** Review repair deltas and expose verified comparison evidence (D6).

**Architecture:** The reviewer retains complete approved scope. A private agent-side history supports OCR comparison when both sessions belong to compatible inputs.

**Tech Stack:** Git ancestry, OCR session CLI, ACP and Flutter.

**Spec:** [Factory OCR design](../design.md), also supplied as the Factory spec. Read it and AGENTS.md before editing.

## Global Constraints

Work through these tasks in order on the supplied candidate. Use the incoming interfaces from dependencies. Recheck anchors against this checkout. Keep OCR off by default. No live credentials, model requests, real daemon or installed OCR in ordinary tests. Keep web/ standard library only and existing journal bytes stable. When changing wire types append optional fields and regenerate with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. Keep the approved plan immutable.

## Review Focus

- A rebased head can silently widen a merge-base diff.
- History could leak credentials or mix projects when reviewer worktrees change.
- A missing finding in an untouched file is not proof of repair.

## Task 1: Choose the repair range

**Files:** Modify web/bridge/{factory_workers.go,factory_ocr.go,contract/factory.go} and internal/acp/ocr.go. Add web/bridge/factory_ocr_range_test.go.

- [ ] Add failing coverage. TestFactoryOCRRange covers initial review, same-approval repair, previous incomplete review, missing object, identical heads, restack without ancestry, new approval and stacked base.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryOCRRange` and verify the new assertions fail for the missing behaviour.
- [ ] Use factoryPreviousReviewHead for the requested repair base. Verify ancestry in the worker. Record distinct approved and OCR ranges. Mark nonancestor unavailable or empty delta skipped. Validate returned manifest exactly. Keep FactoryReport.BaseSHA and all existing repair-cap logic unchanged. Regenerate Dart.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-6: Choose the repair range`.

## Task 2: Compare private session artifacts

**Files:** Create internal/ocr/{history,history_test}.go. Extend internal/ocr/runner.go, internal/acp/{ocr,ocr_test}.go and internal/acpwire/ocr.go.

- [ ] Add failing coverage. TestOCRHistory uses fake sessions for two projects, multiple worktrees, rename, missing file, incompatible profile, interrupted writes, symlink escape, oversized artifact and expiry.
- [ ] Run `scripts/test.sh quick ./internal/ocr ./internal/acp -run TestOCRHistory` and verify the new assertions fail for the missing behaviour.
- [ ] Verify upstream session path and repository identity rules. Retain only required sanitized session data in private agent state scoped by trusted project, item, approval and digest. Never retain temporary config. Use opaque IDs and validated session names. Limit to last two successful sessions per scope, 32 MiB each and seven days with sweeping on use. Restore into isolated storage for session compare --json. No relabelling repository IDs. Return unavailable on incompatible storage or failed validation. Document deletion and retention.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-6: Compare private session artifacts`.

## Task 3: Explain movement without changing the gate

**Files:** Modify web/bridge/{contract/factory.go,factory_ocr.go,factory_prompts.go}, app/lib/src/{model/factory_change.dart,ui/factory/checks_tab.dart}, web/bridge/factory_ocr_integration_test.go and app/test/ui/factory/ocr_test.dart.

- [ ] Add failing coverage. Exercise all four comparison buckets, partial runs, no session, invalid comparison IDs, unrelated changes and a persisting finding whose line moved. Verify earlier unresolved findings still reach Marshal.
- [ ] Run `scripts/test.sh quick ./web/bridge -run TestFactoryOCR && (cd app && flutter test test/ui/factory/ocr_test.dart)` and verify the new assertions fail for the missing behaviour.
- [ ] Persist bounded comparison categories with both run identities. Expose only verified links. Require actual reviewed coverage before displaying resolved, otherwise show unreviewed or unavailable. Include comparison as evidence only in assisted prompts. Follow the design system and display the repair range and comparison separately from the verdict. Regenerate Dart. Assert no change to convergence or acceptance rules.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-6: Explain movement without changing the gate`.

## Acceptance

Run `scripts/test.sh quick ./internal/ocr ./internal/acp ./web/bridge/...` and `cd app && flutter test`. Include an opt-in two-checkout compatibility check in docs/factory-ocr/compatibility.md. Keep unsupported comparisons explicit. Report commands, results, limitations and changed paths in the implementation report.
