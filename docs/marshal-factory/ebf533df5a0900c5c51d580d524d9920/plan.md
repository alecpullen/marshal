# Factory describe diff — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `factory-describe-diff`
**Needs** None.
**Authored against** `main` at `b2e138722`. Re-find each anchor on your base.
**Executed as** one commit per task, `factory-describe-diff: task N — <title>`.
**Skill:** `marshal-writing-plans`

## Goal

The describe step works for a branch that merged its target, and no oversized message can make an
agent hang up.

## Non-goals

The review range, and the description's wording rules.

## Assumptions (verified at the base)

- `factoryDescribeDiff(ctx, item, worker, effect)` is in `web/bridge/factory_workers.go`, at line
  1707. It uses `effect.ExpectedBase`, then `item.BaseSHA`, and runs
  `w.fleet.git.runCtx(ctx, a.Project, Credential{}, "diff", base+".."+head)`.
- `TestFactoryDescribeDiffMeasuresAgainstRoundBase` (`web/bridge/factory_describe_test.go:225`)
  pins that the round's base is used when it is newer than the item's. It must keep passing.
- `buildFactoryPromptWithCheckout` (`web/bridge/factory_prompts.go:1335`) prints the diff in a
  fence.
- `item.PRs[len-1].BaseSHA` is the pull request's base commit as last observed.
- `scanLines` (`internal/acp/server.go:411`) falls back to `1 << 20` when `MaxLineBytes` is unset.
  `viewers.go` and the embedding set their own.
- `Child.writeFrame` (`web/bridge/child.go:888`) marshals a frame and writes it.
- `ErrFactoryRefused` marks a step that was not sent. `ErrFactoryUncertain` marks one whose outcome
  is unknown.

## Task 1: the right base

**Files:** `web/bridge/factory_workers.go`, `web/bridge/factory_describe_test.go`.

**Steps:**
1. Add `func (w *factoryWorkers) factoryDescribeBase(ctx context.Context, dir, base, prBase, head string) string`:
   - return `base` when `prBase` is empty or equals `base`;
   - `mb := git merge-base <prBase> <head>`. On any error, return `base`: the pull request's base may
     not be in this checkout;
   - return `mb` when `git merge-base --is-ancestor <base> <mb>` succeeds, and otherwise `base`.
2. In `factoryDescribeDiff`, replace `base` with its result before the diff. Pass the last pull
   request's `BaseSHA`, or "" when there is none.

**Tests:** `TestDescribeDiffAfterMergingTargetInRound` (a repository where main gains a file, the
branch merges main, and the diff holds only the branch's own file),
`TestDescribeDiffUnknownPRBaseFallsBack`, and the existing round-base test unchanged.

## Task 2: bound the text

**Files:** `web/bridge/factory_workers.go`, `web/bridge/factory_describe_test.go`.

**Steps:**
1. Add `const factoryDescribeDiffLimit = 200 << 10`.
2. Run `git diff --stat=200 <base>..<head>` as well, and start the returned text with it.
3. Split the diff at lines that begin `diff --git `. Append whole files while the total stays within
   the limit. Skip a file that does not fit, and go on to smaller ones.
4. When any were left out, end with: "N files are not shown here because the change is large. Read
   them in the checkout with git diff <base>..<head> -- <path>:", and then their paths, at most 100.

**Tests:** `TestDescribeDiffSmallIsWhole`, `TestDescribeDiffLargeIsBounded`,
`TestDescribeDiffNamesLeftOutFiles`.

**Verify (tasks 1 and 2):** `go test ./web/bridge -run Describe -count=1`

## Task 3: one frame limit

**Files:** `internal/acp/server.go`, `internal/acp/viewers.go`, `internal/acp/server_test.go`.

**Steps:**
1. Add `const defaultMaxLineBytes = 64 << 20` in `server.go`, with a comment naming the bridge's
   `maxFrameBytes`. Use it as the fallback in `scanLines` and in `viewerMaxFrameBytes`. Update the
   field's comment.
2. When the scanner ends with `bufio.ErrTooLong`, log one error naming the limit before the
   connection closes. Today it closes without a word.

**Tests:** `TestScanLinesAcceptsFiveMiBFrame`, `TestScanLinesLogsTooLongFrame`. The existing
`TestScanLinesRespectsMaxLineBytes` stays as it is.

**Verify:** `go test ./internal/acp -run ScanLines -count=1`

## Task 4: refuse before sending

**Files:** `web/bridge/child.go`, the prompt dispatch in `web/bridge/factory_workers.go` that maps a
send error, and tests.

**Steps:**
1. In `writeFrame`, after marshalling, return
   `fmt.Errorf("%w: %d bytes, and the limit is %d", errFrameTooLarge, len(body), maxFrameBytes)` when
   the body is longer than `maxFrameBytes`. Write nothing. Declare
   `errFrameTooLarge = errors.New("bridge: the message is too large to send")`.
2. Where the factory maps a prompt's error to an outcome, treat `errFrameTooLarge` as
   `ErrFactoryRefused`: nothing was sent.

**Tests:** `TestWriteFrameRefusesOversize` (the child is still usable afterwards) and
`TestFactoryPromptTooLargeIsRefusedNotUncertain`.

**Verify:** `go test ./web/bridge -run 'Oversize|TooLarge' -count=1`

## Final verification

```bash
gofmt -l internal web | (! grep .)
go vet ./...
go test ./web/bridge/... ./internal/acp/... -count=1
```
