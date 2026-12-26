# A second opinion on small review notes

**Goal.** Nits a decision model thinks are serious are pointed out to the person and to an implementer already repairing.

**Spec.** [docs/factory-nit-second-opinion/feature-spec.md](../feature-spec.md) (O1 to O7).

**Base commit.** `173367e09` on `main`, with the work items "Quick decisions: a cheap model takes the first look at pictures" and, below
it, the picture review merged or stacked. Names marked *(need)* are created there. Where its names differ, follow its code.

**Non-goals.** No journal event, severity change or new cause of a repair. Nothing reads these answers in the controller.

**Assumptions.**
- `marshal decide` *(need)* reads one JSON request and tries models in order; `internal/picturelook/first.go` *(need)* holds that order and
  the privacy check. `FactoryHostSettings.QuickDecisions` *(need)* names the models.
- `factoryLocalHost.ExecuteTurn`, `ContinueTurn` and `CollectTurn` (`web/bridge/factory_host.go`) return a finished review's
  `outcome.Report.Findings`.
- The item's shots are kept as one file per item beside the pictures (`factoryShotsPath`), which is evidence and never journalled.
- `buildFactoryPromptWithCheckout` takes what its caller read from outside the item as parameters, and `factoryRepairFindingsSection`
  writes the nits. `buildFactoryPrompt` is what tests and other callers use.
- `ConvergenceFinding` and `ConvergenceFindings` show an item's findings in the Studio.

## Contracts

### `internal/quickdecide/ask.go` and `nit.go` (new)

```go
// Ask sends one request to each model in order and answers with the first that
// replies, and which it was. It is the loop, route check and privacy refusal
// of picturelook.First (need), which now calls it.
func Ask(ctx context.Context, cfg config.Config, models []string, r provider.DecideRequest) (model string, answers map[string]float64, err error)

// NitRequest asks whether one finding must be fixed before its change merges.
type NitRequest struct {
	Models []string `json:"models"`
	Title  string   `json:"title"`
	Body   string   `json:"body"` // cut to 6,000 bytes at a character
}

// NitAnswer is the probability that it must.
type NitAnswer struct {
	Model   string  `json:"model"`
	Serious float64 `json:"serious"`
}

func Nit(ctx context.Context, cfg config.Config, r NitRequest) (NitAnswer, error)
```

`marshal decide nit` reads a `NitRequest` and prints a `NitAnswer`. `marshal decide` alone is unchanged.

### `web/bridge/contract`

```go
// ProjectSettings gains, last:

	// QuickChecks is where this project uses quick decisions beside its
	// reviews. Nil is off.
	QuickChecks *QuickChecks `json:"quickChecks,omitempty"`

// QuickChecks holds a mode for each use: "" is off, "record" keeps the
// answers, "on" uses them.
type QuickChecks struct {
	Nits string `json:"nits,omitempty"`
}

// FactorySecondLook is GET /api/factory/items/{id}/second-look: what quick
// decisions said about the item's latest review.
type FactorySecondLook struct {
	// Mode is the project's mode now.
	Mode string `json:"mode"`
	// Round is the review the answers are about, 0 when there are none.
	Round int                    `json:"round,omitempty"`
	Nits  []FactoryNitSecondLook `json:"nits"` // every nit asked about
}

// FactoryNitSecondLook is one answer. Index is the finding's place in the
// review's findings.
type FactoryNitSecondLook struct {
	Index   int     `json:"index"`
	Title   string  `json:"title"`
	Serious float64 `json:"serious"`
	Raised  bool    `json:"raised"`
}
```

### `web/bridge/factory_second_look.go` (new)

```go
const (
	factoryNitRaised     = 0.8 // spec O4
	factoryNitsPerReview = 24
	factoryNitsTimeout   = 20 * time.Second
)

// factorySecondLookRecord is <store dir>/second-looks/<item id>.json.
type factorySecondLookRecord struct {
	Round    int                    `json:"round"`
	EffectID string                 `json:"effectId"`
	Model    string                 `json:"model"`
	Nits     []FactoryNitSecondLook `json:"nits"`
}

// secondLookNits asks about the nits of a completed review and keeps the
// answers. It returns when all are answered or the time is out, keeps what it
// has, and only logs an error.
func (h *factoryLocalHost) secondLookNits(ctx context.Context, item FactoryItem, effect FactoryEffect, report *FactoryReport)

// factoryRaisedNits answers the raised nits of round's review, by index, when
// the project's mode is "on" and the record is about that review. Else nil.
func factoryRaisedNits(mode string, record factorySecondLookRecord, round FactoryRound) map[int]float64
```

`buildFactoryPromptWithCheckout` gains a last parameter `raisedNits map[int]float64`, and `factoryRepairFindingsSection` the same.
Every other caller passes nil.

## Task 1 — Ask

**Goal.** `marshal decide nit` works.

**Files.** `internal/quickdecide/ask.go`, `internal/quickdecide/nit.go`, `internal/quickdecide/nit_test.go`, `internal/picturelook/first.go`
*(need)*, `cmd/marshal/decide.go` *(need)*, `cmd/marshal/decide_test.go` *(need)*, `AGENTS.md`.

**Steps.**
1. Move the loop out of `First` into `Ask`, with no change in what `First` does.
2. `Nit` sends the state as the JSON object `{"title":…,"body":…}` in text, and this question, word for word:

   ```
   sendback  Must this code review finding be fixed before the change merges?
     true    It describes wrong behaviour, lost data, a broken contract, a missing required part, or a test that does not test what it claims.
     false   It is a small matter of style, naming, wording, a comment, or an optional improvement.
   ```
3. Dispatch the word `nit` in the command, and refuse any other argument. Name the package in `AGENTS.md`.

**Tests.** `TestNitAsksOneQuestion`, `TestNitCutsALongBody`, `TestNitTriesTheFallback`, `TestDecideNitCommand`, and the need's `TestFirst…` unchanged.

**Verify.** `go test ./internal/quickdecide ./internal/picturelook ./cmd/marshal -run 'TestNit|TestFirst|TestDecide'` passes.

**Commit.** `factory-nit-second-opinion: task 1 — ask` with `Plan-step: 1`.

## Task 2 — Keep the answers

**Goal.** A finished review's nits are asked about once and served.

**Files.** `web/bridge/contract/projectsettings.go`, `web/bridge/contract/factory.go`, `web/bridge/contract/fixture_test.go`,
`web/bridge/contract/factory_tags_test.go`, `web/bridge/projects.go`, `web/bridge/factory_second_look.go`,
`web/bridge/factory_second_look_test.go`, `web/bridge/factory_host.go`, `web/bridge/factory_http.go`, `web/bridge/factory_store.go`,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**
1. Add the types, register them in both contract tests, and regenerate with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`. `validateProjectSettings` accepts `Nits` only as `""`,
   `record` or `on`.
2. In the three turn methods, after a `review` came back with no error and a report whose outcome is `complete`, call `secondLookNits`. Do
   nothing with the mode off, no model or no nits. Ask about the first 24 nits, four at a time, through a seam that runs
   `marshal decide nit` as the need runs `decide`. Write the record once, by a temporary file and a rename.
3. Serve the route beside `GET /api/factory/items/{id}/pictures`, with the same refusals. Answer the record only when its `Round` and
   `EffectID` are the item's latest round with a review; otherwise `Round` 0 and an empty list.
4. Remove an item's record where the store removes its shots record.

**Tests.** `TestSecondLookOffAsksNothing`, `TestSecondLookAsksOnlyNits`, `TestSecondLookKeepsWhatItHasAtItsTime`,
`TestSecondLookErrorChangesNothing` (the outcome is the same value), `TestSecondLookRoute` (kept, stale and none),
`TestQuickChecksSetting`.

**Verify.** `go test ./web/bridge/contract/... ./web/bridge -run 'TestDartContract|TestContract|TestFactoryTags|TestSecondLook|TestQuickChecks|TestProjectSettings|TestAudit'`
passes.

**Commit.** `factory-nit-second-opinion: task 2 — keep the answers` with `Plan-step: 2`.

## Task 3 — Tell the implementer

**Goal.** An implementer who is repairing anyway hears which nits are worth fixing.

**Files.** `web/bridge/factory_prompts.go`, `web/bridge/factory_workers.go`, `web/bridge/factory_second_look_test.go`.

**Steps.**
1. Where `factory_workers.go` calls `buildFactoryPromptWithCheckout`, read the record for an `implement` effect and pass `factoryRaisedNits`
   for the round whose findings the repair answers (`factoryRoundCauses.FindingsRound`).
2. In `factoryRepairFindingsSection`, write raised nits, highest first, after the optional sentence and before the others, under
   `A second reader thinks these nits matter more. Fix each one that lies in code this repair changes, and say in your report if you leave one:`.
   Leave them out of the plain list. They get no id and no required answer.

**Tests.** `TestRaisedNitsInARepairPrompt`, `TestNoRaisedNitsKeepsThePromptBytes`, `TestRecordOnlyKeepsThePromptBytes`,
`TestRaisedNitsNeverOpenARepair` (a review with only nits, all raised, makes the item ready and derives no `implement`).

**Verify.** `go test ./web/bridge -run 'TestRaisedNits|TestNoRaised|TestRecordOnly|TestFactoryPrompt|TestBuildFactory|TestRepair'` passes.

**Commit.** `factory-nit-second-opinion: task 3 — tell the implementer` with `Plan-step: 3`.

## Task 4 — Show it

**Goal.** The person sees which nits may matter, and chooses the mode.

**Files.** `app/lib/src/client/bridge_client.dart`, `app/test/client/client_calls.dart`, `app/test/client/requests_test.dart` and its recorded
file, `app/lib/src/model/work_item_model.dart`, `app/lib/src/ui/factory/convergence_card.dart`, `app/lib/src/model/project_model.dart`,
`app/lib/src/ui/project/defaults_tab.dart`, their tests, `app/test/support/screens.dart`.

**Steps.**
1. Add `factorySecondLook(String id)` beside `factoryItemPictures`, answering null for a daemon without the route. Record its request with
   `UPDATE_STUDIO_REQUESTS=1`.
2. `WorkItemModel` reads it with the item's findings, again when the latest review changes, and never lets a failure touch the page.
   `ConvergenceFinding` gains `final double? concern`, set for a raised nit in the *On* mode only. Raised nits sort before other nits.
3. `ConvergenceFindings` writes "May be more serious: 89%" under a finding with a `concern`, in `e.small.tint(e.warn)`. Raised nits are never
   folded. In *Record only*, one muted line under the list says "Quick decisions would raise 2 of these nits: <titles>".
4. `DefaultsTab` gains a `Second look at nits` row after `Open Code Review`, with the choices `Off`, `Record only` and `On`, and beneath it "A quick
   decisions model points out small notes that may matter. It never sends work back." Carry it on the draft as `ocrMode` is, keeping
   members of `quickChecks` this build does not know.
5. Register `ScreenCase`s: the card with two raised nits among six, and the same in *Record only*.

**Tests.** `a raised nit is first and says how sure`, `a raised nit is never folded`, `record only names them in one line`,
`no answer shows nothing`, `the mode is saved and unknown members stay`, `it fits a 390 px phone`.

**Verify.** From `app/`: `flutter analyze` is clean, and `flutter test test/client/requests_test.dart test/model test/ui/factory test/ui/project
test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart test/overflow_test.dart test/contrast_test.dart
test/words_test.dart test/boundary_test.dart` passes.

**Commit.** `factory-nit-second-opinion: task 4 — show it` with `Plan-step: 4`.

## Final verification

From the root: `gofmt -l cmd internal web` prints nothing, `go vet ./...` is clean, and `go test ./web/... ./cmd/...
./internal/quickdecide/... ./internal/picturelook/...` passes. From `app/`: `dart format --output=none --set-exit-if-changed lib test`,
`flutter analyze` and `flutter test` pass.

**Integration note.** `contract.g.dart` is generated: if `main` changed it meanwhile, take `main`'s and regenerate.
