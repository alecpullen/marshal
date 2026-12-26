# Quick decisions: a cheap model takes the first look at pictures

**Goal.** A project can have a decision model take the picture review's first look, or only record what it would have said.

**Spec.** [docs/factory-quick-decisions/feature-spec.md](../feature-spec.md) (Q1 to Q10).

**Base commit.** `173367e09` on `main`, with the work item "The factory looks at the pictures Argos took" merged or stacked below.
Names marked *(need)* are created by that item. Read them in its code before starting: where its names differ, follow its code.

**Non-goals.** No change to the second look, to what counts as confirmed, to how an item is sent back, or to its limits. No new
effect kind, journal event or route. No general chat through this client.

**Assumptions.**
- `POST <base>/v1/systemone` answers at `https://ollama.com` and at a local Ollama. For OpenCode Go the address is
  `https://opencode.ai/inference/go/systemone/v1/systemone`, whichever of its two base addresses the provider was set up with.
- A yes/no question is `{"type":"noul","instructions":…,"criteria":{"true":…,"false":…}}` and its answer is
  `{"type":"noul","noul":0.99}`, the probability of yes. `images` is a list of base64 pictures beside `state`.
- `ResolveAPIKey`, `withStaticHeaders`, `defaultHTTPClient`, `parseRetryAfter` and `pollsOpencodeGo` are in `internal/llm/provider`,
  which is why the client lives there.
- `marshal look` *(need)* loads only the user's configuration and is run by the bridge with JSON on standard input. `web/` is
  standard library only, so the bridge never calls the model itself.
- `factoryPictureRecord.Looks` *(need)* remembers answers by a hash, so a restart does not ask again.
- `OrderModel._save` writes a host-settings change over what is stored, and `ModelsConfig.discovered` lists each provider's models.

## Contracts

### `internal/llm/provider/decide.go` (new)

```go
// DecideQuestion is one yes/no question about a state. True and False describe
// the two answers, and may both be empty.
type DecideQuestion struct {
	Ask   string `json:"ask"`
	True  string `json:"true,omitempty"`
	False string `json:"false,omitempty"`
}

// DecideRequest asks a decision model yes/no questions about a text and,
// optionally, pictures (PNG, JPEG or WebP bytes).
type DecideRequest struct {
	Model     string // the provider's own model name
	State     string
	Images    [][]byte
	Questions map[string]DecideQuestion
}

// The limits of the hosted decision models.
const (
	decideMaxQuestions  = 64
	decideMaxImages     = 4
	decideMaxImageBytes = 4 << 20
	decideMaxAllBytes   = 8 << 20
	decideMaxPixels     = 16_000_000
	decideTimeout       = 60 * time.Second
)

var (
	// ErrDecideUnsupported is a provider that has no decision models.
	ErrDecideUnsupported = errors.New("this provider has no decision models")
	// ErrDecideTooLarge is a request past the limits. It is never sent.
	ErrDecideTooLarge = errors.New("too large for a decision model")
)

// Decide sends one request and answers the probability of yes for each
// question, by name. It makes one attempt. An answer that lacks a question, or
// holds a value outside 0 to 1, is an error.
func Decide(ctx context.Context, name string, pc config.ProviderConfig, r DecideRequest) (map[string]float64, error)

// decideEndpoint is the address pc's decision models answer at.
func decideEndpoint(pc config.ProviderConfig) (string, error)
```

### `internal/picturelook/first.go` (new; the package is *(need)*)

```go
// FirstRequest asks a decision model for a first look at one picture.
type FirstRequest struct {
	Models []string `json:"models"` // provider/model, in the order to try them
	After  string   `json:"after"`  // path of the picture
}

// FirstAnswer is the probability of yes for each of the four questions, and
// the model that answered.
type FirstAnswer struct {
	Model  string             `json:"model"`
	Scores map[string]float64 `json:"scores"` // fault, cutoff, overlap, contrast
}

// First asks the models in order and answers with the first that does. The
// error of the last one is returned when none does.
func First(ctx context.Context, cfg config.Config, r FirstRequest) (FirstAnswer, error)
```

`marshal decide` reads one `FirstRequest` as JSON on standard input and prints one `FirstAnswer`.

### `web/bridge/contract/factory.go` and `projectsettings.go`

```go
// FactoryHostSettings gains, last:

	// QuickDecisions names the model that answers small yes/no questions for
	// the factory. Nil means none is chosen.
	QuickDecisions *FactoryQuickDecisions `json:"quickDecisions,omitempty"`

// FactoryQuickDecisions is a decision model and the one to try when it does
// not answer, each "<provider>/<model>" (quick decisions spec Q1).
type FactoryQuickDecisions struct {
	Model    string `json:"model"`
	Fallback string `json:"fallback,omitempty"`
}

// PictureReview (need) gains, last:

	// FirstLook is how quick decisions take part: "" is off, "record" keeps
	// their answers, "decide" lets them take the first look (spec Q2).
	FirstLook string `json:"firstLook,omitempty"`
```

### `web/bridge/factory_picture_first.go` (new)

```go
const (
	factoryFirstLookRecord  = "record"
	factoryFirstLookDecide  = "decide"
	factoryFirstLookFlagged = 0.35 // spec Q4
)

// factoryFirstLook is one kept answer.
type factoryFirstLook struct {
	Model  string             `json:"model"`
	Scores map[string]float64 `json:"scores"`
}

// flagged reports whether any answer reaches the cut-off.
func (l factoryFirstLook) flagged() bool

// words names the answers at or past the cut-off, highest first, such as
// "cut off: 96%, overlapping: 41%". It is empty when none is.
func (l factoryFirstLook) words() string

// report is what the second look is asked to confirm: the sentence for each
// answer at or past the cut-off, highest first, joined with a space.
func (l factoryFirstLook) report() string

// factoryPictureRun (need) gains, last:
//   Agreed   int `json:"agreed,omitempty"`   // pictures both models judged alike
//   Compared int `json:"compared,omitempty"` // pictures both models judged
// factoryPictureRecord (need) gains, last:
//   First map[string]factoryFirstLook `json:"first,omitempty"` // by firstLookKey
// factoryPictureFault (need) gains, last:
//   Sure string `json:"sure,omitempty"` // factoryFirstLook.words()
// factoryPictureReviews (need) gains the seams:
//   quick func() *FactoryQuickDecisions
//   first func(ctx context.Context, models []string, after string) (factoryFirstLook, error)

// firstLookKey is the hash of the question version, the models in order and
// the picture's SHA-256.
func firstLookKey(models []string, sha string) string
```

## Task 1 — The client

**Goal.** Marshal can ask a decision model on Ollama or OpenCode Go.

**Files.** `internal/llm/provider/decide.go`, `internal/llm/provider/decide_test.go`.

**Steps.**
1. In `decideEndpoint`, for type `ollama` answer the base address, without a trailing slash, plus `/v1/systemone`. For a provider
   `pollsOpencodeGo` accepts, answer the base address's scheme and host plus `/inference/go/systemone/v1/systemone`. Anything else is
   `ErrDecideUnsupported`.
2. In `Decide`, check the limits first and return `ErrDecideTooLarge` without a request. Read a picture's size with
   `image.DecodeConfig`; register the PNG, JPEG and `golang.org/x/image/webp` decoders only if the module is already in `go.mod`, and
   otherwise leave a WebP picture's pixels unchecked.
3. Send the key as a bearer token when there is one, and the provider's static headers through `withStaticHeaders`. Bound the call
   by `decideTimeout` and the answer by 1 MiB. Omit `criteria` when both descriptions are empty.
4. Report a status that is not 200 as the `ProviderError` the chat client reports, with its status and retry time. Never put the key
   in an error.

**Tests.** With `httptest`: `TestDecideAsksAndReads` (body and key), `TestDecideEndpoint` (local Ollama, Ollama's cloud, both OpenCode Go
addresses, plain OpenCode Zen refused, Anthropic refused), `TestDecideLimits` (no request is made), `TestDecideRefusesAMissingAnswer`,
`TestDecideRefusesAValueOutOfRange`, `TestDecideErrorHasNoKey`.

**Verify.** `go test ./internal/llm/provider -run TestDecide` passes.

**Commit.** `factory-quick-decisions: task 1 — the client` with `Plan-step: 1`.

## Task 2 — `marshal decide`

**Goal.** One command takes a first look at one picture.

**Files.** `internal/picturelook/first.go`, `internal/picturelook/first_test.go`, `cmd/marshal/decide.go`, `cmd/marshal/decide_test.go`,
`cmd/marshal/main.go`, `AGENTS.md`.

**Steps.**
1. In `First`, resolve each model as `Look` *(need)* does, with the same privacy refusal. Skip to the next model on any error but a
   cancelled context.
2. Send the state `A screenshot of one screen of an app.` and these questions, word for word. They are the ones that were tried.

   ```
   fault     Does this screenshot of a web app have a clear visual defect a careful person would send back?
     true    Text spills out of its container or is cut off by an edge, elements overlap, a control is cut off by the screen edge, text is unreadable against its background, or an image is broken.
     false   Nothing is clearly broken. Text shortened with an ellipsis on purpose, empty space, placeholder text, error states and a component shown on its own are fine.
   cutoff    Is any text or control cut off by an edge or spilling out of its box?
     true    Letters or part of a control are missing at an edge, or text runs outside its box.
     false   Everything is whole. An ellipsis is fine.
   overlap   Do two elements overlap so that one covers or collides with the other's text?
   contrast  Is any text almost the same colour as its background, so it is hard to read?
   ```
3. Dispatch `decide` in `run()` beside `look`, through a `decideRunner` variable. It loads the user's configuration only. Name the
   command in `AGENTS.md`.

**Tests.** `TestFirstAsksTheFourQuestions`, `TestFirstTriesTheFallback`, `TestFirstRefusesRemoteWhenBlocked`, `TestFirstReturnsTheLastError`.
In `cmd/marshal`: `TestDecideCommand` and `TestDecideIgnoresProjectConfig`.

**Verify.** `go test ./internal/picturelook ./cmd/marshal -run 'TestFirst|TestDecide|TestLook|TestRun'` and
`go vet ./internal/picturelook ./cmd/marshal` pass.

**Commit.** `factory-quick-decisions: task 2 — marshal decide` with `Plan-step: 2`.

## Task 3 — The settings

**Goal.** The host names the model and a project names the mode.

**Files.** `web/bridge/contract/factory.go`, `web/bridge/contract/projectsettings.go`, `web/bridge/contract/factory_tags_test.go`,
`web/bridge/contract/fixture_test.go`, `web/bridge/factory_store.go`, `web/bridge/projects.go`, their tests,
`app/lib/src/client/contract.g.dart` (generated).

**Steps.**
1. Add the types and fields. Extend the `FactoryHostSettings` row in `factory_tags_test.go`, add one for `FactoryQuickDecisions`, and
   register it in `fixture_test.go`. Regenerate with
   `go test ./web/bridge/contract/dartgen -run TestDartContractIsCurrent -update`.
2. In `factoryValidateHostSettings`, beside the `BacklogCheck` check and in the same words, require `Model` to be
   `<provider>/<model>` with no surrounding space, and the same of `Fallback` when it is set. Refuse a fallback equal to the model.
3. In `validateProjectSettings`, accept `FirstLook` only as `""`, `record` or `decide`. A project may choose a mode before the host
   names a model: the review then runs as if it were off.

**Tests.** `TestQuickDecisionsHostSettings` (a full value is stored, no model, a bad reference, the same fallback, and settings without
the member keep their bytes), `TestPictureReviewFirstLookSetting`.

**Verify.** `go test ./web/bridge/contract/... ./web/bridge -run 'TestDartContract|TestContract|TestFactoryTags|TestQuickDecisions|TestPictureReview|TestProjectSettings|TestFactoryHostSettings'`
passes.

**Commit.** `factory-quick-decisions: task 3 — the settings` with `Plan-step: 3`.

## Task 4 — The first look

**Goal.** The picture review uses the mode, keeps the answers and says how sure it was.

**Files.** `web/bridge/factory_picture_first.go`, `web/bridge/factory_picture_first_test.go`, `web/bridge/factory_picture_review.go`
*(need)*.

**Steps.**
1. The default `first` seam runs `<marshalBin> decide` the way the default `look` runs `look`, with a 2 minute limit. The default
   `quick` reads the stored host settings. With no model there, every mode is off.
2. Read the mode and the models once, when a run starts. Do the work where a picture gets its first look, inside the same semaphore:
   - *Off*: unchanged.
   - *Record only*: take the chat model's first look as before. Then ask the decision model, and count the picture in `Compared`, and in
     `Agreed` when `flagged()` equals the chat model's first answer. An error is not counted and changes nothing.
   - *On*: ask the decision model. Not flagged is the end for that picture, and counts as looked at. Flagged goes to the second look
     with `report()` as the report. On an error, take the chat model's first look as if the mode were off.
3. `report()` uses one sentence for each answer: fault `Something on this screen looks clearly broken.`, cutoff
   `Text or a control is cut off by an edge or runs out of its box.`, overlap `Two elements overlap, so one covers the other's text.`,
   contrast `Some text is almost the same colour as its background.` Leave out the fault sentence when another is there. For a fault
   confirmed this way, `Problem` is the second look's `why` when the answer carries one, else the report. If the need's `look` answer
   does not carry `why`, add it to `Answer` as `Why string json:"why,omitempty"`, filled only by a confirmed second look.
4. Keep each answer in `First` as it arrives, saved where `Looks` is saved, and look there before asking. After three errors in a row in
   one run, stop asking the decision model for the rest of that run, so a model that is down costs seconds.
5. In the check's text, add `Sure` in brackets after the problem, as in `… is cut off at the right edge (cut off: 96%).` In *Record only*,
   add the line `Quick decisions agreed on 46 of 48 pictures. Nothing was decided by them.` When the decision model was given up on, add
   `Quick decisions did not answer, so the other model looked instead.` Keep the 3 KiB limit and the stable bytes.

**Tests.** With fake seams: `TestFirstLookOffChangesNothing` (the record and check have the bytes they had),
`TestFirstLookRecordChangesNoResult`, `TestFirstLookRecordCountsAgreement`, `TestFirstLookOnSkipsCleanPictures` (60 clean pictures, no chat
request), `TestFirstLookOnConfirmsWhatItFlags`, `TestFirstLookOnDropsWhatTheSecondLookRejects`, `TestFirstLookFallsBackPerPicture`,
`TestFirstLookGivesUpAfterThreeErrors`, `TestFirstLookWithNoModelIsOff`, `TestFirstLookIsNotAskedTwice` (across a restart),
`TestFirstLookWords` (0.35 is flagged, 0.349 is not, and the order).

**Verify.** `go test ./web/bridge -run 'TestFirstLook|TestPictureReview|TestPicture'` passes, and passes with `-race`.

**Commit.** `factory-quick-decisions: task 4 — the first look` with `Plan-step: 4`.

## Task 5 — The Studio

**Goal.** A person chooses the model on Inference and the mode in the project's picture review.

**Files.** `app/lib/src/model/order_model.dart`, `app/lib/src/ui/settings/inference_section.dart`, `app/lib/src/model/project_model.dart`,
`app/lib/src/ui/project/picture_review_sheet.dart` *(need)*, `app/test/model/order_model_test.dart`,
`app/test/ui/settings/inference_section_test.dart`, `app/test/model/project_model_test.dart`,
`app/test/ui/project/picture_review_sheet_test.dart` *(need)*, `app/test/support/screens.dart`.

**Steps.**
1. `OrderModel` gains `FactoryQuickDecisions? get quickDecisions`, `List<String> get decisionModels` and
   `Future<void> setQuickDecisions(String model, String fallback)`. `decisionModels` is every `provider/model` of
   `ModelsConfig.discovered` whose name, in lower case, starts with `clef` or `jev` or contains `decision`, plus the stored ones,
   sorted. An empty model writes `'quickDecisions': null` through `_save`, which removes it; an empty fallback is left out. Choosing the
   fallback as the model clears the fallback.
2. On the *Order* tab, after *When a provider is busy*, add the label `Quick decisions` and a flush `Box` of two `_Rule`s with the menu
   the other rules use:
   - `Model`: "Answers small yes/no questions for the factory, such as whether a picture has a fault". `None` comes first in its menu.
   - `If it does not answer`: "Tried next. With none, the project's own model looks instead". It shows only when a model is set.

   With no `decisionModels`, one line replaces them: "None of your providers lists a decision model yet." Show the section when the
   pools are empty too.
3. The picture review sheet gains a `Segmented` *First look by quick decisions* with `Off`, `Record only` and `On`, shown when the review
   is on. Beneath, in the same order: "The model above looks at every picture." / "Quick decisions answer too, and only the check's words
   change." / "Quick decisions look first. The model above checks what they flag." When the host has no model, `Record only` and `On`
   stay choosable, with "Choose a quick decisions model in Settings › Inference first." below.
4. Carry `firstLook` on the draft with the other picture review fields, and write it only when it is not off.
5. Register `ScreenCase`s: the *Order* tab with a model and a fallback, with none chosen, and with none to choose from; and the sheet on
   `Record only`.

**Tests.** `order_model_test.dart`: the models offered, setting one, clearing it, and other settings kept.
`inference_section_test.dart`: `a quick decisions model can be chosen and cleared`, `the fallback waits for a model`,
`no decision model says so`. `picture_review_sheet_test.dart`: `the first look mode is saved`, `a missing model is said`,
`it fits a 390 px phone` with the new row.

**Verify.** From `app/`: `flutter analyze` is clean, and `flutter test test/model/order_model_test.dart test/model/project_model_test.dart
test/ui/settings/inference_section_test.dart test/ui/project test/design_rules_test.dart test/tooltips_test.dart test/states_test.dart
test/overflow_test.dart test/contrast_test.dart test/words_test.dart test/boundary_test.dart` passes.

**Commit.** `factory-quick-decisions: task 5 — the Studio` with `Plan-step: 5`.

## Final verification

From the root: `gofmt -l cmd internal web` prints nothing, `go vet ./...` is clean, and `go test ./web/... ./cmd/...
./internal/picturelook/... ./internal/llm/provider/...` passes. From `app/`: `dart format --output=none --set-exit-if-changed lib test`,
`flutter analyze` and `flutter test` pass.

**Integration note.** `contract.g.dart` is generated: if `main` changed it meanwhile, take `main`'s and regenerate. Until a host names a
model and a project leaves *Off*, no request, record or check changes. A `marshal` older than the daemon answers `decide` with "unknown
argument", which is an error like any other: the chat model looks.
