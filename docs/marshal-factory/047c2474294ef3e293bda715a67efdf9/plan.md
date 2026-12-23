# Transcripts 1: steps keep their names

**Goal.** A harness notice no longer ends a step, and every step says in a few
words what its calls did.

**Spec.** `docs/studio-transcripts/feature-spec.md`, decisions T9 and T11 to T13.

**Base.** `main` at `545a7adb9`.

**Non-goals.** No change to how the Studio or the TUI draws anything. Part 2
draws the label. No change to a step's headline, to stored messages, or to which
other messages end a step.

**Assumption.** System messages are not replayed to the model
(`internal/agent/history.go` replays user and assistant messages only), so a new
content type on them changes no prompt.

## Contracts

```go
// internal/app/session/messages.go

// ContentTypeHarnessNotice marks a system message about the harness itself: a
// snapshot that could not be taken, a restart. It is drawn as any system notice
// is. It is not part of what the agent did, so it does not end the agent's step.
const ContentTypeHarnessNotice ContentType = "harness_notice"

// IsHarnessNotice reports whether m is a notice about the harness. It is true for
// ContentTypeHarnessNotice, and for a plain system message stored before that
// type existed whose text opens as such a notice does. Nil answers false.
func IsHarnessNotice(m *Message) bool
```

```go
// internal/acpwire/notes.go

ContentTypeHarnessNotice = "harness_notice"
```

```go
// internal/viewmodel/label.go (new)

// WorkLabel says what a step's finished calls did, in at most two parts: "Ran
// tests, read 4 files". It is worked out from the calls alone and is never a
// headline. It is empty when the step has no finished call.
func WorkLabel(children []*Node) string

// workKind is what one call counts as in a label.
type workKind int

const (
	workOther workKind = iota
	workRead
	workSearch
	workImage
	workEdit
	workChanges
	workTests
	workCommand
	workAgent
	workWeb
	workWait
)

// workKindOf classifies one finished call by its tool, and a shell call by its
// command.
func workKindOf(ev registry.AuditEvent) workKind

// shellCommand is a command line without what stands before the program: leading
// "cd DIR &&" parts and NAME=value assignments.
func shellCommand(line string) string

// testResult is what a test call's exit status proves: "passed", "failed", or ""
// when the status may belong to another program, or there is none.
func testResult(ev registry.AuditEvent) string
```

```go
// internal/acpwire/stack.go and web/bridge/contract/stack.go, in WireStep, last:

	// Label says what the step's calls did, worked out from the calls. It is not
	// the agent's words, and is empty while no call has finished.
	Label string `json:"label,omitempty"`
```

## Task 1: Notices about the harness have their own type

**Goal.** Snapshot warnings and restart notes are marked where they are written.

**Files.** `internal/app/session/messages.go`, `internal/acpwire/notes.go`,
`internal/agent/snapshot_warning.go`, `internal/acp/host.go`, and their tests.

**Steps.**

1. Add both constants.
2. Add `IsHarnessNotice`. A stored message counts when its role is `RoleSystem`,
   its content type is empty or `ContentTypePlain`, and its content starts with one
   of these, exactly:

   ```go
   "Pre-write snapshot unavailable in ", "Pre-write snapshot not recorded for ",
   "Turn-start snapshot unavailable in ", "Turn-start snapshot not recorded for ",
   "Snapshot maintenance unavailable in ", "Restarting on ",
   "A new marshal build could not start ("
   ```

3. In `SnapshotWarningState.report`, pass `session.ContentTypeHarnessNotice` to
   `AddMessage`, and correct the comment above it that names `ContentTypePlain`.
4. In `agentHost.projectNote`, set the note's `ContentType` to
   `acpwire.ContentTypeHarnessNotice`. Every caller of `project/note` is the daemon
   telling sessions about a restart. `session/note` does not change.
5. Tests: `TestIsHarnessNotice` in `internal/app/session` (the new type, each stored
   opening, a user message with the same text, a plain "rolled back" system message,
   nil). `TestSnapshotWarningIsAHarnessNotice` in `internal/agent` (the reported
   message has the new type). `TestProjectNoteIsAHarnessNotice` in `internal/acp`,
   beside the existing `project/note` test.

**Verify.** `go test ./internal/app/session/ ./internal/acpwire/ ./internal/agent/ ./internal/acp/`

## Task 2: A notice does not end a step

**Goal.** Calls after a notice stay in the step they belong to.

**Files.** `internal/viewmodel/beats.go`, `internal/viewmodel/beats_test.go`.

**Steps.**

1. In `mergeBeats`, hold a harness notice as a completion is held. The check goes
   before the `n.Kind != KindStep` branch, because that branch settles the beat:

   ```go
   if n.Kind == KindCompletion || isHarnessNoticeNode(n) {
   ```

   `isHarnessNoticeNode(n *Node) bool` is true for a `KindMessage` node whose item's
   message satisfies `session.IsHarnessNotice`, and false when the item is nil.
2. `splitHeld` does not change: a held node with no `Completion` already goes before
   the beat, so a notice is on screen while its step is still running.
3. Extend the doc comments of `mergeBeats` and `splitHeld` to say this.
4. Tests: `TestBeatContinuesPastAHarnessNotice` (narration and a call, a snapshot
   warning, then a call with no narration: one beat with both calls, headed by the
   narration, with the notice before it); `TestBeatContinuesPastAStoredWarning` (the
   same with `ContentTypePlain` and the stored text);
   `TestHarnessNoticeBetweenNarratedBeats` (two narrated steps stay two, in order,
   and the notice is drawn once). `TestBeatEndsAtInterveningMessage` stays as it is
   and passes.

**Verify.** `go test ./internal/viewmodel/`

## Task 3: Every step has a label

**Goal.** A step's calls are summed up in words that claim only what was recorded.

**Files.** `internal/viewmodel/label.go`, `internal/viewmodel/label_test.go`.

**Steps.**

1. `workKindOf`, by tool name:
   - `workRead`: `file.read`, `ext.read`, and names starting `lsp.`.
   - `workSearch`: `repo.search`, `codebase.search`, `codebase_search`,
     `ext.search`, and names starting `symbols` or `search.`.
   - `workImage`: `image.view`, `image.capture`, `browser.screenshot`.
   - `workEdit`: `file.write`, `file.edit`, `file.write_patch`, `ext.edit`,
     `ext.delete`, `ext.move`, and names starting `patch.`.
   - `workChanges`: `git.diff`, `git.log`, `git.status`, `git.blame`.
   - `workTests`: `test.run`. `workWait`: `agent.await`. `workAgent`: `agent.run`.
   - `workWeb`: names starting `web.` or `browser.`, and `ext.fetch`.
   - `shell.run`, `shell.sudo` and `ext.execute` go by their command, below.
   - Everything else is `workOther`.
2. A shell call reads its command with `ToolTarget`, then `shellCommand`.
   - `git` followed by `diff`, `log`, `show`, `status` or `blame` is `workChanges`.
   - `workTests` is a command that matches this, and anything else is
     `workCommand`:

   ```go
   var testCommand = regexp.MustCompile(`^(go|cargo|flutter|dart|npm|pnpm|yarn|make) (run )?test\b|^(python3? -m )?pytest\b|^(\./)?scripts/test\.sh\b`)
   ```

3. `testResult` answers "" when `CommandExitCode` is nil. It also answers "" when
   the command, after `shellCommand` and after removing redirections of the form
   `2>&1`, still contains any of `|`, `;`, `&`, a line break, a backquote or `$(`:
   the status may then be another program's. Otherwise 0 is "passed" and anything
   else is "failed".
4. `WorkLabel` counts the finished calls of the children (`Node.Tools`; a child with
   only `Active` counts nothing). A read, an image and an edit count distinct
   `ToolTarget` values, and the others count calls. `workOther` counts under "Used N
   tools".
5. Order the kinds: `workTests` first when present, then by count, largest first,
   then by first appearance. Take two and join them with ", ". The second part
   starts with a lower-case letter.
6. The words, with the singular where N is 1:

   | Kind | Words |
   |---|---|
   | read | Read N files |
   | search | Searched N times (one: Searched) |
   | image | Looked at N images |
   | edit | Edited N files |
   | changes | Read the changes |
   | tests | Tests passed, Tests failed, or Ran tests |
   | command | Ran N commands |
   | agent | Started N agents |
   | web | Read N pages |
   | wait | Waited |
   | other | Used N tools |

   Tests read "Tests failed" when any run's result is "failed", "Tests passed" when
   every run's is "passed", and "Ran tests" otherwise.
7. Tests: `TestWorkLabelWords` (each kind, one and several); `TestWorkLabelMixed`
   (tests lead whatever the counts, then the largest kind, and a third kind is left
   out); `TestWorkLabelCountsFilesOnce` (one file read three times is one);
   `TestWorkLabelEmpty` (no children, and a running call only);
   `TestShellCommandStripsPrefix` (`cd app && FOO=1 flutter analyze`);
   `TestTestResultNeedsItsOwnStatus` (`go test ./...` exiting 0 and 1,
   `cd app && go test ./...` exiting 0, `go test ./... 2>&1` exiting 0,
   `go test ./... | tail -5` exiting 0, `go test ./...; echo done`, no status).

**Verify.** `go test ./internal/viewmodel/ -run 'WorkLabel|ShellCommand|TestResult'`

## Task 4: The label is sent

**Goal.** Clients receive the label.

**Files.** `internal/acpwire/stack.go`, `web/bridge/contract/stack.go`,
`internal/viewmodel/wire.go`, `internal/viewmodel/wire_test.go`,
`app/lib/src/client/contract.g.dart`.

**Steps.**

1. Add `Label` to both `WireStep` types.
2. In `wireStep`, set `Label: strutil.ScrubText(WorkLabel(n.Children))`.
   `versionOfStep` already covers every child's version, so it does not change.
3. Regenerate the Dart types with the command under Verify. Do not edit them by hand.
4. Tests: `TestWireStepCarriesItsLabel` (a step with no narration has an empty
   `headline` and the label; a narrated step has both).

**Verify.**
`go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`, then
`go test ./internal/viewmodel/ ./internal/acpwire/ ./web/bridge/contract/...`

## Task 5: The documents say so

**Goal.** The step rules are written down where the next change will look.

**Files.** `docs/transcript-beats/design.md`.

**Steps.**

1. Under "Beats replace steps as the render unit", in the bullet that says what
   starts a beat, add that a harness notice neither starts nor ends one.
2. In the wire contract section, add the step field `label`: worked out from the
   calls, never a headline, and why "passed" needs the test's own exit status.

**Verify.** `git diff --check`

## Final verification

- `gofmt -l internal web` prints nothing, and `go vet ./...` is clean.
- `CGO_ENABLED=1 go build ./cmd/marshal`
- `scripts/test.sh`
- `cd app && flutter analyze`

**Integration.** The field is optional in both directions, so an older client or
agent is unaffected. Stored sessions gain both changes when they are next read.
