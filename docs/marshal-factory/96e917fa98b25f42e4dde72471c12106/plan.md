# A factory builder that stops changing files is told to act — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-builder-nudge`
**Needs:** nothing.
**Base commit:** `main` at `700cb4f93` (#876). Anchors were checked there.
**Skill:** `marshal-writing-plans`

## Goal

The no-change nudge reaches the session a factory implement step runs on, and is right about what counts as a change (N1–N5).

## Non-goals

Ending a turn, a sign in the Studio, and the numbers 20 and 3.

## Assumptions (verified at the base)

- `progressNudgeAllowed` (`internal/agent/progress_nudge.go`) wants `RoleImplementer`. A factory builder's runner has no role
  set, so `role()` is `RoleGeneral`.
- A factory dispatch carries `acpwire.UsageDriver`. `RunTaskWithImages` (`internal/agent/runner.go`) stores it in
  `r.stats.m.Driver`, under `r.statsMu`, before the tool loop calls `startProgressNudge`. An implement step, its repairs and
  its continuations have the phase `acpwire.UsagePhaseImplement`.
- `subagent.go` passes the same driver on to a subagent, so the phase alone does not tell a builder from its subagents.
  `State.SubagentDepth()` is 0 for the session's own runner. `State.HasRunningSubagent()` exists.
- `workspaceStatusDigest` hashes `git status --porcelain` and runs once when a turn starts, after a reported change, and on
  each 20th step.

## Contracts

`internal/agent/progress_nudge.go`

```go
// factoryBuilder reports whether this turn is a factory implement step's own:
// a general session at depth 0 whose dispatch names the implement phase. Its
// subagents carry the same dispatch and are not builders.
func (r *Runner) factoryBuilder() bool

// workspaceDigest identifies the content of dir's working tree: its commit,
// its difference from that commit, and each untracked file's path, size and
// modification time. It is "" when git cannot answer within five seconds. It
// writes nothing, the index included.
func workspaceDigest(dir string) string
```

`workspaceDigest` replaces `workspaceStatusDigest`.

## Task 1: builders are nudged, and only builders

**Goal:** N1, N2, N3 and N5.

**Files:** `internal/agent/progress_nudge.go`, `internal/agent/progress_nudge_test.go`

**Steps**

1. Write `factoryBuilder`, reading the driver under `r.statsMu`. A nil `stats` is not a builder.
2. `progressNudgeAllowed` admits `RoleImplementer` or `factoryBuilder()`. The state and mode checks stay as they are.
3. In `progressNudgeAfterStep`, take the change flag first, as now. When nothing changed and `r.State.HasRunningSubagent()`,
   return `""` without calling `step`.
4. Make the message: "You have taken 20 steps without changing a file. You have already read what you need. Make the next
   change in the plan now. If the plan is finished, stop checking and write your report. If something blocks you, say exactly
   what it is and finish the turn."

**Tests** (extend the table in `TestProgressNudgeImplementerOnly`; the new cases run with a context from
`acpwire.WithUsageDriver`)

- `a factory implement step`: one nudge, and `ProgressNudges` is 1.
- `a factory review step`, `a factory synthesis step`, `a general conversation with no dispatch`: none.
- `TestProgressNudgeSkipsABuildersSubagent`: the implement phase on a state whose `SubagentDepth()` is 1 gives none.
- `TestProgressNudgeWaitsForARunningSubagent`: with a registered running subagent 20 steps give none; after
  `FinishSubagent`, 20 more give one.

**Verify:** `go test ./internal/agent/ -run ProgressNudge` passes.

**Commit:** `factory-builder-nudge: task 1 — builders are nudged` with `Plan-step: 1`.

## Task 2: every edit counts

**Goal:** N4.

**Files:** `internal/agent/progress_nudge.go`, `internal/agent/progress_nudge_test.go`

**Steps**

1. Write `workspaceDigest` over one five-second context: `git rev-parse HEAD`, `git diff HEAD --no-ext-diff --no-textconv
   --binary`, and `git ls-files --others --exclude-standard -z`. Run each with `git --no-optional-locks -C dir`, so it never
   takes the index lock from a command of the builder's. Stream the diff into the hash rather than holding it in memory. For
   each untracked path add its name, size and modification time from `os.Lstat`; a file that has gone is skipped.
2. In a repository with no commit, `rev-parse` fails and the digest is `""`, which is never read as a change. That is today's
   behaviour for a directory git cannot read.

**Tests** (each over a temporary repository with one commit)

- `TestWorkspaceDigestSeesASecondEdit`: two different edits to one tracked file give two digests.
- `TestWorkspaceDigestSeesAnUntrackedEdit`: an untracked file that grows changes it.
- `TestWorkspaceDigestSeesACommit`: committing the edit changes it.
- `TestWorkspaceDigestIsStable`: two calls with no change give the same digest, and an ignored file does not change it.
- `TestWorkspaceDigestOutsideARepository`: `""`.

**Verify:** `go test ./internal/agent/ -run 'WorkspaceDigest|ProgressNudge'` passes.

**Commit:** `factory-builder-nudge: task 2 — every edit counts` with `Plan-step: 2`.

## Final verification

```bash
gofmt -l internal
go vet ./...
CGO_ENABLED=1 go build ./cmd/marshal
scripts/test.sh
```

## Integration note

A builder already in a turn is not affected until its `marshal` child is replaced. `ProgressNudges` is already stored with
each turn's metrics, so whether nudges help can be read from the workers' databases.
