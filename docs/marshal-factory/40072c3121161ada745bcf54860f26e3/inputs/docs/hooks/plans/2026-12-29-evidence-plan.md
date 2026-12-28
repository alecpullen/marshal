# Record verification evidence independently of hooks

Key: evidence
Needs: none

**Goal:** Give each turn a deterministic record that survives progress-window eviction, including when all hooks are off. Base: main at 7deb48668b4c18d0255c7199e4d7c23ce2f33b33 (spec snapshot 59eee7ddc). [Spec](../feature-spec.md) §§2, 10.

**Non-goals:** No change to completion decisions, command execution, hook packages, persistence or UI. No coverage inference.

## Assumptions

`internal/agent/progress.go` classifies via `categorize`, `mutationOf`, `looksLikeVerificationCommand` and searches recent calls in `unverifiedMutation`. That window cannot establish long-lived check identity. `internal/agent/execute.go` has the effective call and a partial result even on handler error. `internal/tools/registry/types.go` distinguishes FilesChanged, Error and optional CommandExitCode. Do not read back a redacted audit summary as a command.

## Contracts

New `internal/agent/evidence.go` (package agent); use the same types in the runtime and recovery plans. Only the view and opaque comparison keys may leave the recorder.

```go
// Observation describes one settled invocation. Nil pointers mean unknown.
type Observation struct {
 Step int; Tool, Dir, Workspace string; Args json.RawMessage; Env map[string]string
 Paths []string; Started, Completed, Success, ContextKnown, HookWrite bool
 Exit *int; Duration *time.Duration
}
// Check retains the observed outcome, even after a later pass.
type Check struct { Step int; Tool, Command, Dir, Outcome string; Duration *time.Duration; Exit *int; Outstanding bool }
// Change records a mutation, including those with unknown paths.
type Change struct { Step int; Paths []string; Hook bool }
// Evidence is an immutable redacted view. Nil freshness means uncertain.
type Evidence struct { Changes []Change; Checks []Check; Status string; AfterLastEdit *bool }
// turnEvidence owns one ordered ledger under a mutex. Zero value starts empty.
type turnEvidence struct { mu sync.Mutex; view Evidence; keys []string; uncertain bool }
// observe appends one fact, or ignores an irrelevant invocation.
func (e *turnEvidence) observe(o Observation)
// snapshot returns a deep copy, never aliasing mutable slices or pointers.
func (e *turnEvidence) snapshot() Evidence
// checkIdentity returns an opaque comparison key, empty if ambiguous.
func checkIdentity(o Observation) string
```

## Task 1: Classify facts and compare like checks

**Goal:** Derive check identity and results without disclosing raw arguments.

**Files:** New `internal/agent/evidence.go` and new `internal/agent/evidence_test.go`.

**Steps:** Write the cases first. Reuse progress classifiers and exclude dry runs, folded diagnostics and unrelated shell calls. Compare exact shell command bytes or canonical JSON for structured test.run (stable object order, preserve arrays and numeric precision), tool, resolved absolute directory, host/workspace identity and sorted explicit environment overrides. Digest an unambiguous length-delimited tuple before display redaction. Never log keys. Unknown context, invalid arguments or unresolved directories yield no match, including two unknowns. Use safe command labels and existing redaction for display. Preserve unknown exit/duration. Treat nonzero exit as failure even if the handler returned nil error. Incomplete, denied, cancelled or never-started checks cannot satisfy verification or clear failures. Do not turn missing exit alone into success.

**Tests:** Add `TestCheckIdentityContexts` for reordered structured keys, changed command bytes, directory, environment and unknowns; `TestEvidenceOutcomes` for a partial failing result, cancelled launch, dry run, diagnostic, explicit test success and secret-bearing arguments. Assert no sensitive inputs in the view.

**Verify:** `go test -count=1 ./internal/agent -run 'Test(CheckIdentityContexts|EvidenceOutcomes)'` passes both tests.

## Task 2: Fold changes, freshness and outstanding failures

**Goal:** Give the runtime one ordered view per actual user turn.

**Files:** `internal/agent/evidence.go`, `internal/agent/evidence_test.go`, `internal/agent/runner.go`, `internal/agent/execute.go`, new `internal/agent/evidence_runner_test.go`.

**Steps:** Add a per-runner `evidence *turnEvidence` field. Initialize on a new user goal, never in a compaction/retry loop or by copying a sibling's mutable state. Record the effective normalized call and raw identity inputs around `tool.Handler` in `executeToolCall`, before either result branch discards partial evidence. Record cancelled checks as incomplete. Cache hits and refusals are not executions. Give observations a monotonic sequence under the ledger lock; retain original step for display. A check begun before a concurrent write cannot certify it. Record successful known file/shell mutations, plus actual observed writes including hook writes; do not arm on a read or a failed edit with no changes. Treat inseparable check+mutation as stale. Track last change independently of failed keys. A later success clears only preceding failures with the same known key. Retain superseded rows. Compute §2 priority failed, unverified, passed, not_applicable; keep incomplete rows separate. Do not replace existing nudge logic yet.

**Tests:** Add `TestEvidenceHistory` for two distinct failures, unrelated vet, broader tests, one matching pass, pre-edit failure and history beyond tracker capacity. Add `TestEvidenceTurnIsolation` using the scripted provider pattern in `internal/agent/runner_verification_test.go`: read-only, failed edit, edit/pass/edit, cancelled check, disabled hooks, overlapping sessions and new turn reset. Add `TestEvidenceSnapshotIsolation` mutating a returned view during appends; no races or changes to stored facts.

**Verify:** `go test -race -count=1 ./internal/agent -run 'TestEvidence|TestCheckIdentity'` passes, including overlapping observations.

## Final verification

Run `gofmt -l internal/agent`, `go vet ./internal/agent`, `CGO_ENABLED=1 go build ./cmd/marshal` and `go test -count=1 ./internal/agent`. Expect no formatting output and successful gates. Commit each task after its check. Runtime consumes this recorder; do not import the sibling engine plan. Release owns the combined full suite.
