# Carry hook management and retained turn details to Studio

Goal: expose the owning session's management service and project trust selections through typed browser contracts.
Spec: docs/hooks/feature-spec.md §§2, 6–10
Key: bridge
Needs: management
Checked against: 59eee7ddc

## Non-goals

Only `web/bridge/` and generated `app/lib/src/client/contract.g.dart`. No client code, UI, cmd changes, engine imports, policy decisions, execution, retry loops or viewer allowlist expansion. Keep web standard-library only.

## Assumptions and contracts

Management supplies `session/hooks` with `{sessionId,request}` and a direct HooksReply, plus optional project trust and turn extensions. Its `internal/acpwire/hooks.go` defines the JSON schema; copy the public shapes, never import them. Base anchors below describe existing dispatch. New tests take `t *testing.T` in sibling `_test.go` files.

- In new `contract/hooks.go` mirror management's HooksRequest, HooksReply, HookDefinition, HookSelection, HookInfo, HookResult, HookActivity, HookTotals, HookEvidence, HookCheck and BlockedCompletion exactly, including tags, optional pointers, source-qualified identity and sample JSON text. No ACP envelope in HTTP. Extend `contract/stack.go` WireNode with optional `HookEvidence *HookEvidence`, `HookActivity []HookActivity`, `BlockedCompletion *BlockedCompletion` as `hookEvidence`, `hookActivity`, `blockedCompletion`.
- `POST /api/agents/{id}/hooks`: `(*Server).agentHooks(w http.ResponseWriter, r *http.Request)` and `(*Registry).Hooks(ctx context.Context, id string, req contract.HooksRequest) (json.RawMessage,error)`. Request body HooksRequest, success 200 HooksReply including structured action errors. Actions `list`, `inspect`, `validate`, `save`, `toggle`, `review`, `preview`, `test`, `activity`, `retry`.
- `GET/POST /api/projects/trust`: add optional `Hooks []contract.HookInfo` (`hooks`) to trustStatus and trustReview and `HookSelections []contract.HookSelection` (`hookSelections`) to the decision body. Add `contract.HookTrustDecision{Project, Daemon, Fingerprint, Decision string; HookSelections []HookSelection}` with those existing lower-camel keys. Change `(*Fleet).projectTrustAccept(ctx context.Context, root, reviewed, decision string, selections []contract.HookSelection) (trustAcceptResult,error)`.

## Task 1: Preserve typed data

Goal: Keep the browser schema identical to ACP.
Files: `web/bridge/contract`, files above.
Steps: Add the contracts. WireNode already travels in snapshots and patch upserts. Keep turn additions independent of existing payload pointers, omitted on old nodes.
Tests: `TestHookWire` round-trips disabled false, zero versus unknown exit, event text, fingerprint decisions and structured errors. `TestHookTurnWire` round-trips all three extensions through snapshot and upsert and checks an old turn stays unchanged.
Verify: `go test ./web/bridge/contract -run Hook`.

## Task 2: Forward once

Goal: Address only the owning session.
Files: `web/bridge/{http,registry,audit_fragments,trustowner,trustinfo}.go`.
Steps: Register beside listAgents, add audit fragment “managed agent hooks” without body data. Follow sessionRecallQuote's bounded decode and writeErr pattern. For owner-sensitive save/toggle/review/test/retry apply the same socket versus provisioned network owner gate as project trust, including forwarded requests; reject unauthorized requests before forwarding. Do not allow a container viewer to reach a method absent from ContainerViewerMethods. Resolve via registryForSession (agent alias or session); like RecallQuote use Registry.call with `session/hooks`, feature `hooks`, extra map containing only `request` with typed body. Never take session, root or execution context from body. Preserve cancellation, unsupported and missing-session errors, and direct reply via writeRaw. No body in event history.

   In reviewTrustProject propagate hooks alongside Files, including refreshed stale reviews. Decode HookTrustDecision in settleProjectTrust and pass selections through projectTrustAccept into `project/trust_accept` only when present. Update existing test callers with nil. Preserve daemon, registration, decision, fingerprint, owner checks and 409 refresh. Do not infer consent or create a new trust endpoint.

Tests: `TestAgentHooksForward` uses http_test.go's doReq and scripted recall pattern for all actions, checking resolved ID instead of spoofed ID, one call and unchanged blocked reply. `TestAgentHooksErrors` checks malformed/oversized input, owner-off and restricted viewer refusals without dispatch, cancellation and method-not-found without replay. `TestTrustHookSelections` uses trustFleet in trustproject_test.go for omitted, selected and stale fingerprints and a foreign daemon rejection.
Verify: `go test ./web/bridge -run 'Hook|Trust|Audit|TestWebIsStdlibOnly'`.

## Task 3: Generate Studio types

Goal: Publish the generated Dart schema.
Files: `web/bridge/contract/dartgen` output `app/lib/src/client/contract.g.dart`.
Steps: Run `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update` then `(cd app && dart format lib/src/client/contract.g.dart)`. Do not hand-edit generated code.
Tests: TestDartContractIsCurrent must pass without update and generated request, reply, trust and turn fields must preserve optionality.
Verify: `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent`.

## Final verification

Run gofmt -w on touched Go files, `go vet ./web/bridge/...`, `go test ./web/bridge/...`, `go build ./cmd/webbridge` and `(cd app && dart format --output=none --set-exit-if-changed lib test && dart analyze lib/src/client/contract.g.dart)`. Use local fixtures only.
