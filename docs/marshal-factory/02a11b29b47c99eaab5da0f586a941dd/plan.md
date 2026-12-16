# Factory OCR 1 — Pinned CLI adapter

Factory: `key: ocr-1`, `needs: []`, `notAlongside: []`.

**Goal:** Run an isolated OCR range review against an explicitly supplied checkout and decode bounded evidence (D2–D3).

**Architecture:** New internal/ocr package owns process and JSON details. No daemon wiring or user configuration in this change.

**Tech Stack:** Go, Git, subprocess fixtures and the upstream CLI.

**Spec:** [Factory OCR design](../design.md), also supplied as the Factory spec. Read it and AGENTS.md before editing.

## Global Constraints

Work through these tasks in order on the supplied candidate. Use the incoming interfaces from dependencies. Recheck anchors against this checkout. Keep OCR off by default. No live credentials, model requests, real daemon or installed OCR in ordinary tests. Keep web/ standard library only and existing journal bytes stable. When changing wire types append optional fields and regenerate with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. Keep the approved plan immutable.

## Review Focus

- An older executable can produce plausible comments without verifiable coverage.
- Candidate rules or inherited configuration could change the review or launch tools.
- Timeouts, excess output or debug logs could leave children or leak credentials.

## Task 1: Pin the JSON contract

**Files:** Create internal/ocr/{result.go,result_test.go,testdata/} and docs/factory-ocr/compatibility.md.

- [ ] Add failing coverage. TestDecodeRange uses minimal redacted fixtures for complete with zero and multiple findings, failed with output, skipped, budget partial, missing manifest, unknown version, swapped head, wrong merge base and mismatched model. Check unknown severity and invalid path handling.
- [ ] Run `scripts/test.sh quick ./internal/ocr -run TestDecodeRange` and verify the new assertions fail for the missing behaviour.
- [ ] Check upstream source linked in D3 and record a known revision, supported flags, exact JSON fields and fixture origin. Start from the linked commit if no release provides v1. Implement DecodeRange(raw []byte, expected Request, exitCode int) (Result, error). Use typed input, execution, coverage and comment fields. Enforce D3 bounds, distinguish exclusions from failures and produce deterministic IDs by run and ordinal. Reject unsafe relative locations, malformed counts and inconsistent statuses. If no verified contract can be obtained report needs_input with the missing artifact.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-1: Pin the JSON contract`.

## Task 2: Build the isolated invocation

**Files:** Create internal/ocr/{invocation.go,invocation_test.go}.

- [ ] Add failing coverage. TestInvocation uses a temporary Git repo, a fake secret and hostile project rule, environment and referenced file fixtures. Check absolute paths, permissions, explicit flags, bounded multibyte background and cleanup after setup failure.
- [ ] Run `scripts/test.sh quick ./internal/ocr -run TestInvocation` and verify the new assertions fail for the missing behaviour.
- [ ] Define Request with trusted root, base/head, background and resolved Profile. Implement prepare(req Request) (*invocation, error) returning argv, minimal env and cleanup. Apply D2–D3, validate binary and rule hashes, restrict rule inputs to self-contained JSON, ensure the approved file is effective and use a private empty rule override when no file is supplied. Document proof from the pinned version for rule isolation. Reject unsupported cases before launch.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-1: Build the isolated invocation`.

## Task 3: Bound process lifetime and output

**Files:** Create internal/ocr/{runner.go,runner_test.go} and platform process helpers as required.

- [ ] Add failing coverage. TestRun uses the test binary as an injected helper. Assert argument fidelity, stderr redaction, timeout with descendant, both output caps, nonzero exit with JSON, private directory cleanup and cancellation. Use short injected deadlines.
- [ ] Run `scripts/test.sh quick ./internal/ocr -run TestRun` and verify the new assertions fail for the missing behaviour.
- [ ] Implement Runner.Run(ctx context.Context, req Request) (Result, error). Verify clean checkout and exact commits before and after. Launch without a shell. Drain both streams concurrently, terminate the group on overflow or cancellation and wait for cleanup. Sanitize and bound decoded strings including secret echoes. Return typed failure codes only. On unsupported platforms fail closed. Document an opt-in test with a local fixture provider and disposable repository.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-1: Bound process lifetime and output`.

## Acceptance

Run `scripts/test.sh quick ./internal/ocr`. Include the exact upstream revision used, a fixture provenance note and the optional local compatibility procedure. A stub passing alone does not certify an upstream build. Report commands, results, limitations and changed paths in the implementation report.
