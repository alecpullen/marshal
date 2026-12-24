# The factory looks at the screens it builds: implementation plan

**Goal.** A factory implementer renders and looks at its own screens, and a control that does nothing
fails a test.

**Spec.** `docs/factory-screens-looked-at/feature-spec.md` (L1 to L5).

**Base commit.** `b17ef1fc4` on `main`.

**Non-goals.** No change to a review's severities, to the picture format or to CI jobs.

**Assumptions.**

- A route without vision has no `image.view` tool (`internal/app/app.go`), so L2 can be worded as "if
  you have no image.view tool".
- `app/test/support/studio_app.dart` starts the real `Studio` over fake services.

## Contracts

In `web/bridge/factory_prompts.go`, fixed text, written beside
`factoryImplementerFactoryStepsPrompt` in the implementer's branch of the prompt and in no other:

```go
// factoryImplementerVisualPrompt makes looking at a visible change part of
// building it (screens looked at, L1, L2): a fault its builder can see costs
// minutes, and the same fault found by a reviewer costs a round. It is fixed
// text, so the prompt prefix stays cache-stable.
const factoryImplementerVisualPrompt = "If you change anything a person looks at in the Studio, look at it before you finish. " +
	"Read .marshal/skills/marshal-building-screens.md first. " +
	"Run scripts/ui-shots.sh --review with the names of the screens you touched, and open every picture it prints with image.view. " +
	"Fix anything clipped, overlapping, wrapped badly, empty, mislabelled or unlike the plan, then render and look again. " +
	"A new screen, or a new state of one, is registered in app/test/support/screens.dart first. " +
	"Say in your report which screens, states and widths you viewed. If you have no image.view tool, render them anyway and say that nobody has looked at them.\n"
```

`scripts/ui-shots.sh --review NAME…` is the same script with `UI_SHOTS_CASES=all`,
`UI_SHOTS_WIDTHS=390,1440` and both brightnesses. It refuses to run with no name.
`UI_SHOTS_BRIGHTNESS` also takes `both`, and then every file name ends in `--light` or `--dark`; with
one brightness the names stay as they are.

In `app/test/support/controls.dart`:

```dart
/// One enabled control of the pumped tree: its words or tooltip, and where it is.
typedef PressableControl = ({String name, Offset at});

/// Every enabled control on screen that a pointer reaches, top to bottom. A
/// text field is not one, and neither is anything under a modal barrier.
List<PressableControl> pressableControls(WidgetTester tester);

/// What a press may change, read before and after it.
class PressWitness {
  /// Reads the semantics tree, the address, the focus, the clipboard writes
  /// and how many requests the fake bridge has had.
  static PressWitness read(WidgetTester tester, StudioFixture studio);

  /// Whether anything differs from [before].
  bool movedSince(PressWitness before);
}
```

Name the fixture type as `studio_app.dart` does if it already has one; add one there if not.

## Task 1 — One command for a review's pictures

**Goal.** L3.

**Files.** `scripts/ui-shots.sh`, `app/test/ui_shots_test.dart`,
`.marshal/skills/marshal-reviewing-work.md`, `web/bridge/factory_prompts.go`,
`web/bridge/factory_prompts_test.go`.

**Steps.**

1. Add `both` to the brightness setting in `ui_shots_test.dart`, and `--review` to the script. Describe
   both in the comment at the top of each file.
2. In `factoryReviewerVisualPrompt`, replace the three variables with
   `scripts/ui-shots.sh --review`. Keep the rest of the text.
3. Use `--review` in the reviewing skill too.

**Tests.** `TestReviewerVisualPromptNamesTheReviewCommand`. Run the script once for one small screen and
check that it wrote a picture for each state, width and brightness.

**Verify.** `go test ./web/bridge/ -run Prompt` and `scripts/ui-shots.sh --review handoff`

**Commit.** `Screens looked at: Task 1 — one command for a review's pictures`

## Task 2 — The implementer looks

**Goal.** L1, L2 and L5.

**Files.** `web/bridge/factory_prompts.go`, `web/bridge/factory_prompts_test.go`,
`.marshal/skills/marshal-building-screens.md` (new), `AGENTS.md`.

**Steps.**

1. Add `factoryImplementerVisualPrompt` and write it directly after
   `factoryImplementerFactoryStepsPrompt`, on every implementer turn, repairs included.
2. Write the skill as `.marshal/skills/marshal-skill-authoring.md` says, under 120 lines:
   - read `docs/studio-flutter/design-system.md`, then the nearest existing screen;
   - the order: model and its tests, the screen from the kit, its fixtures for every state, the
     pictures, then the tests of what it does;
   - the faults to look for: text cut off or wrapped to two lines at 390, a control wired to nothing,
     a name the rest of the Studio has stopped using, an id shown to a person, a missing empty, stale or
     error state, two primary buttons, a count that disagrees with its list;
   - what to run: the review command, `flutter analyze`, the tests of the screens touched, and the
     gallery's goldens on Linux only when the kit changed.
3. Name the skill in `AGENTS.md`, in "The Studio's UI".

**Tests.**

- `TestImplementerIsToldToLook`: a first round, a repair and a conflict round.
- `TestDescribeAndReviewAreNotToldToBuildScreens`

**Verify.** `go test ./web/bridge/ -run Prompt`

**Commit.** `Screens looked at: Task 2 — the implementer looks`

## Task 3 — A control does something

**Goal.** L4.

**Files.** `app/test/support/controls.dart` (new), `app/test/support/controls_test.dart` (new),
`app/test/controls_do_something_test.dart` (new), `app/test/support/studio_app.dart`, and the screens in
which it finds a dead control.

**Steps.**

1. Write `pressableControls` and `PressWitness`. Find controls the way `untipped` in
   `app/test/tooltips_test.dart` does.
2. In the test, for each place the shell can open (Now, Work, a work item, Marshal, a thread, Agents, an
   agent, Pull requests, Library, Automations, Settings, More) at 390 and 1440: start the real Studio,
   list the controls, and for each one start again from the same place, press it, let it settle and
   compare. Starting again is what keeps one press from hiding the next control.
3. A control already chosen, such as the open tab, is expected to change nothing. Recognise it by its
   semantics (`selected` or `toggled`), never by its name.
4. Fix each dead control the test finds by wiring it. If it has nothing to do, remove it. If a fix
   would be a new feature, disable the control with its reason in a tooltip and name it in the report.
   Keep no list of exceptions.
5. The whole file must finish within three minutes on CI. If it does not, split it by place into files
   the shards can share out.

**Tests.**

- `finds a button, an icon and a row`
- `leaves out a disabled button and a text field`
- `a press that opens a menu counts`, `a press that sends a request counts`
- `a control wired to nothing is named`
- `every control on <place> at <width> does something`, one for each

**Verify.** The new files, then the app's whole suite.

**Commit.** `Screens looked at: Task 3 — a control does something`

## Final verification

- `go vet ./...`, `go test ./web/bridge/`
- `cd app && flutter analyze`, then the app's whole suite
- `git diff --check`

**Integration note.** The external-agent reviewer item rewrites who gets
`factoryReviewerVisualPrompt`. Whichever is second keeps both changes: the external agent's text names
its own file reader and `--review`. An external implementer needs the same swap in the new text.
