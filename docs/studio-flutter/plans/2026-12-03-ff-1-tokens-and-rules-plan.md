# FF-1 — Ember v2 tokens, elevation surfaces & design-rule guardrails

- **Goal:** Extend `Ember` with the three elevation surfaces (`bg`, `surface`, `card`), the `active` running token, derived border/grid tokens (`activeBorder`, `okBorder`, `canvasDot`), and the six `Layout` constants needed by the Factory Floor, with `design-system.md`, `contrast_test.dart`, and `design_rules_test.dart` updated in lockstep so every subsequent subagent is mechanically constrained.
- **Non-goals:**
  - Do NOT build any Factory Floor kit widgets or screens (those belong to FF-2 and FF-4).
  - Do NOT change any route, model, or `Shell` layout (FF-3 and FF-5).
  - Do NOT relax or skip any rule in `design_rules_test.dart`, `contrast_test.dart`, or `boundary_test.dart`.
- **Assumptions:** Executed on a machine with Flutter 3.50 installed (`cd app && flutter test` works). Gallery goldens are pinned to Linux (`app/test/gallery_test.dart`); mark Linux golden regeneration under **Needs Linux** if executed on macOS.
- **Base commit:** `1a99dc76`
- **Spec:** [`../factory-floor.md`](../factory-floor.md) §2

## Contracts

Every later plan (FF-2, FF-4, FF-5) depends on these exact symbols in `app/lib/src/ui/tokens.dart`:

```dart
// New palette fields on Ember:
final Color surface;
final Color card;
final Color active;

// New derived getters on Ember:
Color get activeBorder => active.withValues(alpha: 0.45);
Color get okBorder => ok.withValues(alpha: 0.45);
Color get canvasDot => fg.withValues(alpha: isDark ? 0.07 : 0.10);

// New Layout constants on Layout (app/lib/src/ui/tokens.dart):
static const double rail = 52;
static const double telemetryBar = 48;
static const double dagNodeWidth = 200;
static const double dagNodeHeight = 84;
static const double rackHeight = 96;
static const double inspectorFloor = 360;
```

And in `app/lib/src/ui/kit/vocabulary.dart`:

```dart
// Status.running uses e.active (still paired with Dot pulse and word 'Running').
Color color(Ember e) => switch (this) {
  Status.needsYou => e.warn,
  Status.running => e.active,
  Status.ready => e.ok,
  Status.failed => e.err,
  Status.idle => e.faint,
};
```

---

## Task 1: Update `docs/studio-flutter/design-system.md` (§2, §4, §6)

- **Goal:** Document Ember v2's elevation surfaces, `active` colour, derived tokens, and Factory Floor layout scale in the normative design system doc before touching code (§10).
- **Files:**
  - `docs/studio-flutter/design-system.md`
- **Steps:**
  1. In `docs/studio-flutter/design-system.md` §1 Principle 2 ("Borders group, fill marks state"), update the second sentence so it explicitly permits `surface` and `card` elevation fills **only** through the kit's `Surface` component (`SurfaceLevel.surface` for structural chrome and bays; `SurfaceLevel.card` for selectable cards and DAG nodes), while continuing to forbid ad-hoc tinted headers or arbitrary fills in screens.
  2. In §2 Colour table, replace the hex values with the exact Ember v2 table from `docs/studio-flutter/factory-floor.md` §2.1, adding rows for `surface`, `card`, and `active`.
  3. In §2 Derived table, add rows for `activeBorder` (`active` at 45%), `okBorder` (`ok` at 45%), and `canvasDot` (`fg` at 7% dark, 10% light).
  4. In §2 Rules, update the contrast rule to state: `fg`, `muted`, `accent`, `active`, `ok`, `warn`, `err`, `termBlue`, `termMagenta`, and `termCyan` meet `>= 4.5:1` on `bg`, `surface`, and `card` in both themes; `faint` meets `>= 3:1` on all three surfaces. Update the running rule to: "Running is `active` with the pulse and the word `Running`."
  5. In §4 Layout table, add rows for `Rail` (`52`), `Telemetry bar` (`48`), `DAG node` (`200 × 84`), `Worker rack` (`96`), and `Floor inspector` (`360`).
  6. In §6 Status table, update the `Running` row's colour column from `fg, pulsing` to `active, pulsing`.
- **Verify:**
  - `git diff --stat docs/studio-flutter/design-system.md` shows only the doc update; verify every hex value in §2 matches `docs/studio-flutter/factory-floor.md` §2.1 character-for-character.
- **Commit:** `ff-1: task 1 — amend design-system.md with Ember v2 elevation and active tokens`

---

## Task 2: Update `Ember` and `Layout` in `app/lib/src/ui/tokens.dart`

- **Goal:** Implement the exact Ember v2 palette, derived getters, and `Layout` constants declared in Contracts.
- **Files:**
  - `app/lib/src/ui/tokens.dart`
- **Steps:**
  1. In `app/lib/src/ui/tokens.dart`, add `required this.surface`, `required this.card`, and `required this.active` to `Ember._` and declare `final Color surface;`, `final Color card;`, `final Color active;`.
  2. Replace `Ember.dark` and `Ember.light` with these exact values:

```dart
  static const dark = Ember._(
    brightness: Brightness.dark,
    bg: Color(0xFF0C0D10),
    surface: Color(0xFF12141A),
    card: Color(0xFF181B23),
    border: Color(0xFF262B36),
    fg: Color(0xFFECE9E4),
    muted: Color(0xFF9EA4B0),
    faint: Color(0xFF757C8C),
    accent: Color(0xFFF0865E),
    onAccent: Color(0xFF1B0F0A),
    active: Color(0xFF4CC3F7),
    ok: Color(0xFF63C794),
    warn: Color(0xFFE8B64F),
    err: Color(0xFFEB6B7A),
    termBlue: Color(0xFF7AA6DA),
    termMagenta: Color(0xFFC49ADB),
    termCyan: Color(0xFF6FBFC4),
  );

  static const light = Ember._(
    brightness: Brightness.light,
    bg: Color(0xFFF7F4EE),
    surface: Color(0xFFEFEBE3),
    card: Color(0xFFFFFFFF),
    border: Color(0xFFDDD6CA),
    fg: Color(0xFF1E1B18),
    muted: Color(0xFF5C544C),
    faint: Color(0xFF756C63),
    accent: Color(0xFFAD3D17),
    onAccent: Color(0xFFFFFFFF),
    active: Color(0xFF036399),
    ok: Color(0xFF1E6B45),
    warn: Color(0xFF805200),
    err: Color(0xFFAD2840),
    termBlue: Color(0xFF2A5A8A),
    termMagenta: Color(0xFF764496),
    termCyan: Color(0xFF1C666B),
  );
```

  3. Under `// §2 — derived`, add the three new getters verbatim:

```dart
  /// Border of a running DAG node or active conduit.
  Color get activeBorder => active.withValues(alpha: 0.45);

  /// Border of a verified DAG node or ready-to-ship banner.
  Color get okBorder => ok.withValues(alpha: 0.45);

  /// Subtle dot-grid mark inside DagCanvas only.
  Color get canvasDot => fg.withValues(alpha: isDark ? 0.07 : 0.10);
```

  4. In `Ember.material`, keep `scaffoldBackgroundColor: bg` and `canvasColor: bg`, and update `colorScheme.surface` to `surface`.
  5. In `abstract final class Layout`, add:

```dart
  /// Slim vertical icon rail on desktop.
  static const double rail = 52;

  /// Top Factory Floor telemetry bar height.
  static const double telemetryBar = 48;

  /// Fixed width and height of one DAG node card.
  static const double dagNodeWidth = 200;
  static const double dagNodeHeight = 84;

  /// Bottom live worker rack strip height.
  static const double rackHeight = 96;

  /// Docked Factory Floor station inspector drawer width.
  static const double inspectorFloor = 360;
```

- **Verify:**
  - `cd app && flutter test test/tokens_test.dart` passes (update `tokens_test.dart` only if it asserts old hex values; do not weaken any assertion).
- **Commit:** `ff-1: task 2 — add Ember v2 elevation, active token, and Factory Floor layout constants`

---

## Task 3: Update `Status.running` and `CheckState.running` colour mapping

- **Goal:** Point running status marks (`Status.running` and `CheckState.running`) at `e.active` so every existing `Dot`, `Segments`, `CheckStrip`, and `GateList` reflects live work consistently.
- **Files:**
  - `app/lib/src/ui/kit/vocabulary.dart`
  - `app/test/status_test.dart` (update expectation if it asserted `e.fg` for `Status.running`)
- **Steps:**
  1. In `app/lib/src/ui/kit/vocabulary.dart`, change `Status.running => e.fg` to `Status.running => e.active` and update its doc comment to match `design-system.md` §6.
  2. In `CheckState.color`, change `CheckState.running => e.fg` to `CheckState.running => e.active`.
  3. Inspect `app/test/status_test.dart` and `app/test/kit/dot_test.dart` / `app/test/kit/check_strip_test.dart`; update any test asserting `Status.running.color(e) == e.fg` to assert `e.active`.
- **Verify:**
  - `cd app && flutter test test/status_test.dart test/kit/dot_test.dart test/kit/check_strip_test.dart` passes.
- **Commit:** `ff-1: task 3 — map Status.running and CheckState.running to Ember.active`

---

## Task 4: Lock Ember v2 in `contrast_test.dart` and `design_rules_test.dart`

- **Goal:** Enforce Ember v2 contrast across all three surfaces (`bg`, `surface`, `card`) and whitelist only the six new `Layout` constants in `design_rules_test.dart`.
- **Files:**
  - `app/test/contrast_test.dart`
  - `app/test/design_rules_test.dart`
- **Steps:**
  1. In `app/test/contrast_test.dart`:
     - Update `const table` with all 16 tokens from Task 2 (`bg`, `surface`, `card`, `border`, `fg`, `muted`, `faint`, `accent`, `onAccent`, `active`, `ok`, `warn`, `err`, `termBlue`, `termMagenta`, `termCyan`) and add `'surface'`, `'card'`, `'active'` to `_palette(Ember e)`.
     - In `derived tokens are their base at the stated alpha`, add checks for `_alpha(e.activeBorder, e.active, 0.45)`, `_alpha(e.okBorder, e.ok, 0.45)`, and `_alpha(e.canvasDot, e.fg, dark ? 0.07 : 0.10)`.
     - Expand `contrast on bg meets §2 in both themes` to loop over all three surfaces `['bg', 'surface', 'card']`, asserting every foreground token in `['fg', 'muted', 'accent', 'active', 'ok', 'warn', 'err', 'termBlue', 'termMagenta', 'termCyan']` is `>= 4.5` on every surface and `faint` is `>= 3.0` on every surface.
  2. In `app/test/design_rules_test.dart`:
     - In `const onScale` (around line 75), add `48, 52, 84, 96, 200, 360` with the comment `// Factory Floor layout constants (Layout.telemetryBar, rail, dagNodeHeight, rackHeight, dagNodeWidth, inspectorFloor)`.
     - Do NOT relax any other regex or rule.
- **Verify:**
  - `cd app && flutter test test/contrast_test.dart test/design_rules_test.dart test/boundary_test.dart test/tokens_test.dart` — all pass with 0 failures.
- **Commit:** `ff-1: task 4 — enforce Ember v2 3-surface contrast and Factory Floor layout scale`

---

## Final verification (FF-1)

Run:
```bash
cd app && flutter test test/contrast_test.dart test/design_rules_test.dart test/boundary_test.dart test/tokens_test.dart test/status_test.dart test/kit/
```

**Needs Linux:** Regenerating `app/test/goldens/gallery_*.png` (`flutter test --update-goldens test/gallery_test.dart`) because Ember's palette values changed. On macOS, `gallery_test.dart` verifies widget presence and skips pixel diffing.
