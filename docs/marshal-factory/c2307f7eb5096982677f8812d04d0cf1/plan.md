# Factory OCR 2 — Trusted profiles and reviewer ACP

Factory: `key: ocr-2`, `needs: [key:ocr-1]`, `notAlongside: []`.

**Goal:** Authorize a configured OCR runner for a trusted project and expose capability discovery and review over the private driver connection (D2).

**Architecture:** Use the agent's existing config, trust and session seams. The bridge can select an allowed alias but cannot provide commands or credentials.

**Tech Stack:** Go, TOML, ACP v1.

**Spec:** [Factory OCR design](../design.md), also supplied as the Factory spec. Read it and AGENTS.md before editing.

## Global Constraints

Work through these tasks in order on the supplied candidate. Use the incoming interfaces from dependencies. Recheck anchors against this checkout. Keep OCR off by default. No live credentials, model requests, real daemon or installed OCR in ordinary tests. Keep web/ standard library only and existing journal bytes stable. When changing wire types append optional fields and regenerate with `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. Keep the approved plan immutable.

## Review Focus

- A project-local table or clone path could grant execution on another project.
- A viewer or ordinary session must not invoke the runner by guessing a session ID.
- Multiple agent children could each think they own the only slot.

## Task 1: Resolve user-owned profiles

**Files:** Modify internal/app/config/{types,file_types,layers,merge,copy}.go as needed. Add internal/app/config/ocr_test.go and internal/ocr/{profile,profile_test}.go.

- [ ] Add failing coverage. TestOCRProfile covers project override attempts, missing permission, symlink aliases, saved config round trips, missing secrets, changed binary and rule digests and the unchanged empty default.
- [ ] Run `scripts/test.sh quick ./internal/app/config ./internal/ocr -run TestOCRProfile` and verify the new assertions fail for the missing behaviour.
- [ ] Add user-only [ocr.profiles.NAME] using D2 fields and allowed canonical project roots. Follow external_agents layer rejection and diagnostics. Resolve secrets from an explicitly named host environment variable only at invocation through an injected lookup. Hash canonical nonsecret values, including policy version. Bind grants to the original trusted project via driver-owned identity, never a checkout-supplied remote URL. If the identity is unavailable decline execution.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-2: Resolve user-owned profiles`.

## Task 2: Expose driver-only calls

**Files:** Add internal/acpwire/ocr.go, internal/acp/{ocr,ocr_test}.go. Wire internal/acp/host.go and runtime dependencies at the existing host composition seam.

- [ ] Add failing coverage. TestOCRDriver uses an in-process driver, viewer and fake runner. Assert no invocation on viewer, untrusted project, unknown session, non-Ask mode, wrong digest or unsupported workspace. Profile inspection never contacts a provider.
- [ ] Run `scripts/test.sh quick ./internal/acp -run TestOCRDriver` and verify the new assertions fail for the missing behaviour.
- [ ] Add host/ocr_profiles for safe descriptors (alias, digest, destination origin, model, version, availability) and session/ocr_review for sessionId, effectId, profile, digest, base, head and background. Require bridge ownership and bind project and worker at spawn through trusted control metadata if absent. Resolve checkout from the live reviewer session. Recheck grants at dispatch. Reject extra fields, path inputs and noncanonical SHAs. Do not add viewer methods. Mirror D3 result shape in acpwire and include sanitized sample requests and responses in setup.md.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-2: Expose driver-only calls`.

## Task 3: Enforce host capacity

**Files:** Add internal/ocr/{lease,lease_test}.go and extend internal/acp/ocr_test.go.

- [ ] Add failing coverage. TestOCRLease starts two processes on one private temporary state directory. The second gets busy. After cancellation and abrupt owner exit a fresh claim succeeds.
- [ ] Run `scripts/test.sh quick ./internal/ocr ./internal/acp -run TestOCRLease` and verify the new assertions fail for the missing behaviour.
- [ ] Use an OS-backed nonblocking per-user host lock across ACP children with automatic release and no PID guessing. Hold through process cleanup, propagate context cancellation, return busy without polling. Test no cross-user writable path and document supported OS restrictions.
- [ ] Repeat the focused command. Require all new cases to pass.
- [ ] Commit this task as `ocr-2: Enforce host capacity`.

## Acceptance

Run `scripts/test.sh quick ./internal/app/config ./internal/acp ./internal/ocr`. Include a redacted user configuration example and explicit disable and revocation steps in docs/factory-ocr/setup.md. Report commands, results, limitations and changed paths in the implementation report.
