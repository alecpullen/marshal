# Open link — implementation plan

**Spec:** [feature-spec.md](../feature-spec.md), included as the submission's spec.
**Factory key** `studio-open-link`
**Needs** None.
**Base commit:** `main` at `bff4a4a6192a2803f63dc7d12581b0774e758435`. Re-find each anchor on your base.
**Skill:** `marshal-writing-plans`

## Goal

An address the Studio shows opens with one press, and *Open on forge* works (spec D1–D7).

## Non-goals

Links in prose, Android, the share sheet, any daemon or wire change, and any new package in `app/pubspec.yaml`.

## Assumptions (verified at the base)

- Read `docs/studio-flutter/design-system.md` before Task 2. Its §5 table lists the kit, and its §10 says how the
  kit grows: the document, the kit, the gallery and the goldens together.
- `app/test/boundary_test.dart` allows browser APIs only in `client/*_web.dart` and `dart:io` only in
  `client/*_io.dart` (and the tray's `cli.dart`), and `ui/` never imports `client/`.
- `app/lib/src/client/seen_watch.dart` with its `_stub`, `_web` and `_io` files is the pattern for a platform
  seam. `app/lib/src/client/platform.dart` answers `isPhone`, and no other file may ask `Platform.isAndroid`.
- `package:web` is already a dependency.
- `app/lib/main.dart` calls `runApp(AnimatedBuilder(…))` once, at the end of `main`.
- *Copy link* is drawn in `app/lib/src/ui/factory/awaited_check_block.dart`,
  `app/lib/src/ui/inspector/preview_tab.dart` and `app/lib/src/ui/inspector/ship_sheet.dart`, each a `Btn` with
  `Glyphs.doc_on_doc`. *Open on forge* uses `Glyphs.arrow_up_right`.
- `pullCardActions` in `app/lib/src/ui/pulls/fix_control.dart` builds every pull request card's actions and
  passes `openOnForge` through. No caller gives it one.
- `PullView` in `app/lib/src/model/pulls_model.dart` wraps `PullRecord`, whose `url` is the pull request's
  address. `PullsModel.verifiedCheckSource(String?)` answers a trimmed absolute http(s) address with a host, or
  null.
- `_pullHeader` in `app/lib/src/ui/thread/thread_screen.dart` builds a `ReviewHead` without `onOpenOnForge`, and
  has `widget.pullActions`.
- `LinkScope` in `app/lib/src/ui/thread/link_scope.dart` opens places inside the Studio. It is a different thing;
  leave it alone.

## Contracts

`app/lib/src/client/link_opener.dart`:

```dart
/// Opens [address] outside the Studio.
typedef OpenAddress = void Function(Uri address);

/// This build's way of opening an address outside the Studio, or null when it
/// has none (spec D7): a new tab in a browser, the default browser from the
/// desktop app, nothing on Android.
OpenAddress? addressOpener();
```

`app/lib/src/ui/kit/link_actions.dart`:

```dart
/// How the widgets beneath it open an address outside the Studio. The app
/// provides it above its navigator, so a sheet has it too. Without one, or with
/// a null [open], this build cannot open an address.
class LinkOpener extends InheritedWidget {
  const LinkOpener({super.key, required this.open, required super.child});

  final void Function(Uri address)? open;

  /// What opens [address], or null when this build cannot open one or [address]
  /// is not a full http or https address with a host (spec D5, D7).
  static VoidCallback? forAddress(BuildContext context, String? address);
}

/// An outside address and what a person does with it: the address in `mono` on
/// its own line, then *Open link* and *Copy link* (spec D1, D3).
class LinkActions extends StatelessWidget {
  const LinkActions({super.key, required this.address});

  final String address;
}
```

In `PullView`:

```dart
/// The pull request's page on its forge, or null when the record carries no
/// full http or https address.
String? get address;
```

## Task 1: a way to open an address

**Goal:** each build has its opener, behind one seam.

**Files:** new `app/lib/src/client/link_opener.dart`, `link_opener_stub.dart`, `link_opener_web.dart` and
`link_opener_io.dart` in the same folder; new `app/test/client/link_opener_io_test.dart` and
`app/test/client/link_opener_web_test.dart`.

**Steps:**
1. Write the seam as `seen_watch.dart` does it, with the same conditional imports. The stub answers null.
2. Web: call `web.window.open(address.toString(), '_blank', 'noopener,noreferrer')` directly in the callback,
   with nothing awaited before it (spec D6).
3. Native: null when `isPhone`. Otherwise start `open` on macOS and `xdg-open` elsewhere with
   `Process.start(command, [address.toString()], mode: ProcessStartMode.detached)`, never through a shell. Swallow
   a `ProcessException`, also from the future: *Copy link* is still there. Let the test pass the start function in.

**Tests:**
- `link_opener_io_test.dart`: `the desktop hands the address to the opener as one argument`, with an address
  holding `&` and a space escape; and `an opener that will not start does not throw`.
- `link_opener_web_test.dart`, marked `@TestOn('browser')` like `seen_watch_web_test.dart`:
  `a browser build has an opener`.

**Verify:** from `app`, `flutter test test/client/link_opener_io_test.dart test/boundary_test.dart`

**Commit:** `studio: a way to open an address outside it` with `Plan-step: 1`.

## Task 2: Open link beside Copy link

**Goal:** the three places that offer *Copy link* on an outside address offer *Open link* too.

**Files:** new `app/lib/src/ui/kit/link_actions.dart`, `app/lib/src/ui/kit/kit.dart`, `app/lib/main.dart`,
`app/lib/src/ui/factory/awaited_check_block.dart`, `app/lib/src/ui/inspector/preview_tab.dart`,
`app/lib/src/ui/inspector/ship_sheet.dart`, `app/lib/src/ui/gallery/gallery.dart`,
`docs/studio-flutter/design-system.md`, the gallery goldens, `app/test/support/screens.dart`, new
`app/test/kit/link_actions_test.dart`, and the three screens' own tests.

**Steps:**
1. Write `LinkOpener` and `LinkActions`. The address check is the same rule as
   `PullsModel.verifiedCheckSource`; a kit file does not import a model, so parse with `Uri.tryParse` and require
   an `http` or `https` scheme and a host.
2. `LinkActions` is a column: the address in `mono`, `Space.s8`, then a `Wrap` with `Space.s8` spacing and run
   spacing. *Open link* is a plain `Btn` with `Glyphs.arrow_up_right`, drawn only when `forAddress` answers.
   *Copy link* keeps its icon and what it does. Neither is a primary button.
3. Export it from `kit.dart`. In `main.dart`, wrap the widget given to `runApp` in
   `LinkOpener(open: addressOpener(), child: …)`, above both app roots, so sheets are beneath it.
4. Replace the address and *Copy link* in the three files with `LinkActions`. Remove imports nothing uses.
5. Add a gallery entry under a `LinkOpener` whose `open` does nothing, a row to the design system's §5 table, and
   regenerate the goldens on Linux with `flutter test --update-goldens test/gallery_test.dart`.
6. Wrap `_awaitedCheckScreen` in `screens.dart` in a `LinkOpener` whose `open` does nothing, so the registered
   screen `work item · a check waits for you` shows both buttons.

**Tests** in `app/test/kit/link_actions_test.dart`:
- `Open link opens the address`: the fake opener receives exactly that `Uri`, once.
- `Copy link copies the address`.
- `a build with no opener offers only Copy link`: once with no `LinkOpener`, and once with a null `open`.
- `an address that is not http is never opened`: `javascript:alert(1)`, `file:///etc/passwd`, `/jobs/2` and
  `https://` each draw no *Open link*.
- `both buttons and a long address fit a 390 px phone`.

In `app/test/ui/factory/awaited_check_block_test.dart`: `Open link opens the approval`. Keep every test there
passing. Do the same with one test each in `app/test/ui/inspector/preview_test.dart` and
`app/test/ui/inspector/ship_test.dart`.

**Verify:** from `app`, `flutter test test/kit/link_actions_test.dart test/ui/factory/awaited_check_block_test.dart
test/ui/inspector test/design_rules_test.dart test/tooltips_test.dart test/gallery_test.dart test/boundary_test.dart`

**Commit:** `studio: Open link beside Copy link` with `Plan-step: 2`.

## Task 3: Open on forge works

**Goal:** the button on pull request cards and review heads opens the pull request.

**Files:** `app/lib/src/model/pulls_model.dart`, `app/lib/src/ui/pulls/fix_control.dart`,
`app/lib/src/ui/thread/thread_screen.dart`, `docs/studio-flutter/f5-pull-requests-and-ci.md`,
`app/test/model/pulls_model_test.dart`, `app/test/ui/pulls/fix_dispatch_test.dart`,
`app/test/ui/pulls/review_head_test.dart`.

**Steps:**
1. Add `PullView.address`, answered by `PullsModel.verifiedCheckSource(record.url)`.
2. In `pullCardActions`, use `openOnForge ?? LinkOpener.forAddress(context, pull.address)`. The work item page, the
   Pull requests page and a thread all go through it. A work item page's *PR #N* then opens the forge too, which
   is what `_openPr` in `app/lib/src/ui/factory/work_item_screen.dart` already says it does when it can.
3. In `_pullHeader`, pass `onOpenOnForge: widget.pullActions?.openOnForge` to `ReviewHead`.
4. In `f5-pull-requests-and-ci.md`, change the line that says the button is drawn disabled: it opens the pull
   request, and is off only in a build that cannot open an address.

**Tests:**
- `pulls_model_test.dart`: `a pull request with no full address has none`.
- `fix_dispatch_test.dart`: `Open on forge opens the pull request`, under a `LinkOpener`; and `Open on forge is off
  without an opener`.
- `review_head_test.dart`: `the review head opens the pull request on its forge`.
- Where an existing work item test taps *PR #N* and expects the Changes tab, keep it: with no `LinkOpener` above
  it, that is still what happens.

**Verify:** from `app`, `flutter test test/model/pulls_model_test.dart test/ui/pulls test/ui/factory
test/boundary_test.dart`

**Commit:** `studio: Open on forge opens the pull request` with `Plan-step: 3`.

## Final verification

From `app`: `dart format --output=none --set-exit-if-changed lib test`, `flutter analyze`, and
`flutter test --exclude-tags browser`.

Then render and look at the changed screen: `scripts/ui-shots.sh --review "work item · a check waits for you"`.
The address, *Open link* and *Copy link* are all whole at 390 and at 1440, light and dark.

## Integration note

App only: no wire type, route or package. It reaches people with the next Studio build. The Work page's loading
shapes (PR #857) touch some of the same screens; neither depends on the other.
