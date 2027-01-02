/// The Ember tokens: every colour, text role, spacing, radius, size and
/// layout width the Studio's widgets may use.
///
/// This file is the code half of `docs/studio-flutter/design-system.md`
/// §2–§4, and the only file under `lib/src/ui/` that may contain a colour
/// value, construct a text style or name a font size, weight or family
/// (`test/design_rules_test.dart`). A value changes here and in that
/// document together, never in one alone (`test/contrast_test.dart` pins
/// them to each other).
library;

import 'package:flutter/widgets.dart';
import 'package:material_ui/material_ui.dart'
    show
        ColorScheme,
        Colors,
        NoSplash,
        TextSelectionThemeData,
        TextTheme,
        ThemeData;

/// One theme's tokens: the palette, the derived fills and the text roles.
///
/// There are exactly two: [Ember.dark] and [Ember.light]. A widget reads the
/// one in force with [Ember.of]; light and dark follow the system unless an
/// [EmberTheme] above it says otherwise.
@immutable
final class Ember {
  const Ember._({
    required this.brightness,
    required this.bg,
    required this.surface,
    required this.card,
    required this.border,
    required this.fg,
    required this.muted,
    required this.faint,
    required this.accent,
    required this.onAccent,
    required this.active,
    required this.ok,
    required this.warn,
    required this.err,
    required this.termBlue,
    required this.termMagenta,
    required this.termCyan,
    this.compact = false,
  });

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

  /// The tokens for [brightness]. Below [Layout.narrow] the [compact] step
  /// is applied.
  static Ember resolve(Brightness brightness, {bool compact = false}) {
    final base = brightness == Brightness.dark ? dark : light;
    return compact ? base._withCompact() : base;
  }

  /// The tokens in force at [context]: the nearest [EmberTheme]'s choice,
  /// or else the platform's brightness.
  static Ember of(BuildContext context) {
    final chosen = context
        .dependOnInheritedWidgetOfExactType<EmberTheme>()
        ?.brightness;
    final compact =
        (MediaQuery.maybeSizeOf(context)?.width ?? Layout.page) < Layout.narrow;
    return resolve(
      chosen ??
          MediaQuery.maybePlatformBrightnessOf(context) ??
          Brightness.light,
      compact: compact,
    );
  }

  final Brightness brightness;

  /// Whether the window is below [Layout.narrow], where the compact step
  /// applies to [body] and [bodyStrong].
  final bool compact;

  /// A copy of these tokens with [compact] set. Every field is carried so a
  /// new token cannot be left behind by the compact step.
  Ember _withCompact() => Ember._(
    brightness: brightness,
    bg: bg,
    surface: surface,
    card: card,
    border: border,
    fg: fg,
    muted: muted,
    faint: faint,
    accent: accent,
    onAccent: onAccent,
    active: active,
    ok: ok,
    warn: warn,
    err: err,
    termBlue: termBlue,
    termMagenta: termMagenta,
    termCyan: termCyan,
    compact: true,
  );

  bool get isDark => brightness == Brightness.dark;

  // §2 — the palette.

  /// Ground canvas (DAG floor, app root).
  final Color bg;

  /// Structural chrome: icon rail, telemetry bar, pipeline bays, inspector drawer, worker rack.
  final Color surface;

  /// Selectable objects: work-order cards, DAG nodes, rack slots.
  final Color card;

  /// Every border and hairline.
  final Color border;

  /// Primary text and neutral data marks.
  final Color fg;

  /// Secondary text.
  final Color muted;

  /// Decoration only: chevrons, placeholders, pending marks. It meets 3:1,
  /// so it never carries information by itself.
  final Color faint;

  /// Primary action, selection, the current tab, the focus ring.
  final Color accent;

  /// Text and icons on [accent].
  final Color onAccent;

  /// Running conduits, active worker pulse, live progress bar.
  final Color active;

  /// Passed, ready, done.
  final Color ok;

  /// Needs you.
  final Color warn;

  /// Failed, blocked, destructive.
  final Color err;

  // §2 — terminal colours. Only the terminal widget reads these three
  // (`test/design_rules_test.dart`): the ANSI hues Ember has no token for.
  // The other ANSI colours reuse tokens: black is [faint], red [err],
  // green [ok], yellow [warn], white [fg]; bright variants reuse the same
  // eight.

  /// ANSI blue, in the terminal only.
  final Color termBlue;

  /// ANSI magenta, in the terminal only.
  final Color termMagenta;

  /// ANSI cyan, in the terminal only.
  final Color termCyan;

  // §2 — derived, defined here and nowhere else.

  /// The selected row.
  Color get selected => accent.withValues(alpha: isDark ? 0.18 : 0.11);

  /// A hovered row or button.
  Color get hover => fg.withValues(alpha: 0.05);

  /// Code and log blocks.
  Color get codeBg => fg.withValues(alpha: isDark ? 0.05 : 0.035);

  /// A removed diff line.
  Color get diffRemoved => err.withValues(alpha: 0.12);

  /// An added diff line.
  Color get diffAdded => ok.withValues(alpha: 0.12);

  /// The border of something that needs you.
  Color get attention => warn.withValues(alpha: 0.55);

  /// The border of something that failed.
  Color get failing => err.withValues(alpha: 0.55);

  /// Border of a running DAG node or active conduit.
  Color get activeBorder => active.withValues(alpha: 0.45);

  /// Border of a verified DAG node or ready-to-ship banner.
  Color get okBorder => ok.withValues(alpha: 0.45);

  /// A round's finished phases in a `PhaseBar`: `ok` at three strengths.
  Color get phaseBuild => ok.withValues(alpha: 0.85);
  Color get phaseChecks => ok.withValues(alpha: 0.35);
  Color get phaseReview => ok.withValues(alpha: 0.6);

  /// Subtle dot-grid mark inside DagCanvas only.
  Color get canvasDot => fg.withValues(alpha: isDark ? 0.07 : 0.10);

  /// What a sheet draws over everything behind it: black at 45% in dark,
  /// 30% in light.
  Color get scrim =>
      const Color(0xFF000000).withValues(alpha: isDark ? 0.45 : 0.30);

  /// No colour at all: an unselected tab's underline. Not a token of §2; it
  /// is the absence of one.
  Color get none => const Color(0x00000000);

  // §2 — the syntax classes a read-only code viewer colours. The map is
  // fixed (f4-inspector.md decisions): a class it does not name is [fg], so
  // no token is invented for a token class the viewer has not been told
  // about.

  /// The classes a highlight.js-style tokeniser emits that this map names.
  static const codeClasses = [
    'keyword',
    'literal',
    'built_in',
    'symbol',
    'string',
    'attr',
    'regexp',
    'number',
    'meta',
    'section',
    'comment',
  ];

  /// The colour a token class takes.
  Color codeToken(String className) => switch (className) {
    'keyword' || 'literal' || 'built_in' || 'symbol' => accent,
    'string' || 'attr' || 'regexp' => ok,
    'number' || 'meta' || 'section' => warn,
    'comment' => muted,
    _ => fg,
  };

  // §3 — the text roles, each in [fg]. Recolour with [TintText.tint].

  /// A phone place's title. 28 / 600.
  TextStyle get largeTitle => _sans(28, FontWeight.w600);

  /// A phone place's title once it has collapsed into the bar. 17 / 600.
  TextStyle get barTitle => _sans(17, FontWeight.w600);

  /// One headline number on a card. 22 / 600.
  TextStyle get display => _sans(22, FontWeight.w600);

  /// The title of a page. 20 / 600.
  TextStyle get heading => _sans(20, FontWeight.w600);

  /// The title of a triage deck card. 20 / 600.
  TextStyle get cardTitle => _sans(20, FontWeight.w600);

  /// An item's title in the detail pane. 16 / 600.
  TextStyle get title => _sans(16, FontWeight.w600);

  /// The title of a card or an ask. 14 / 600.
  TextStyle get strong => _sans(14, FontWeight.w600);

  /// Conversation prose, an ask or a cause. 15 / 400, line height 1.5.
  TextStyle get reading => _sans(15, FontWeight.w400, height: 1.5);

  /// The default. 14 / 400 (15 in the compact step).
  TextStyle get body => _sans(compact ? 15 : 14, FontWeight.w400);

  /// A row's title, an emphasised value. 14 / 500 (15 in the compact step).
  TextStyle get bodyStrong => _sans(compact ? 15 : 14, FontWeight.w500);

  /// Secondary lines: state sentences, properties. 13 / 400.
  TextStyle get small => _sans(13, FontWeight.w400);

  /// Chips, timestamps. 12 / 500.
  TextStyle get caption => _sans(12, FontWeight.w500);

  /// Section labels only: 12 / 600, sentence case.
  TextStyle get label => _sans(12, FontWeight.w600);

  /// Code, commands, paths, diffs. 12 / 400, line height 1.45.
  TextStyle get mono => _mono(12, height: 1.45);

  /// Counts, durations, short hashes. 11 / 400.
  TextStyle get monoSmall => _mono(11);

  /// Every role by name, for the gallery and the tests.
  Map<String, TextStyle> get roles => {
    'largeTitle': largeTitle,
    'barTitle': barTitle,
    'display': display,
    'heading': heading,
    'cardTitle': cardTitle,
    'title': title,
    'strong': strong,
    'reading': reading,
    'body': body,
    'bodyStrong': bodyStrong,
    'small': small,
    'caption': caption,
    'label': label,
    'mono': mono,
    'monoSmall': monoSmall,
  };

  /// The interface family, bundled from `assets/fonts/` (pubspec.yaml).
  static const sans = 'Geist';

  /// Code, paths, identifiers, counts and durations.
  static const monoFamily = 'Geist Mono';

  /// The symbol fallback, bundled from `assets/fonts/` (pubspec.yaml):
  /// Noto Sans Symbols 2, under its OFL licence. Geist has no glyph for
  /// ⌘ ⌥ ⏎ ✓ ✗ ▸ ▾ ⋯ and the transcript needs them, so every role falls
  /// back to it rather than drawing tofu. It is never a role's first family.
  static const symbols = 'Noto Sans Symbols 2';

  /// The box-drawing fallback, bundled from `assets/fonts/` (pubspec.yaml):
  /// Noto Sans Mono, cut down to U+2500–U+259F at Geist Mono's 600/1000 cell
  /// width, under the OFL. Only the mono roles fall back to it, after
  /// [symbols], so a table, tree or block reads as it did.
  static const boxDrawing = 'Noto Sans Mono';

  TextStyle _sans(
    double size,
    FontWeight weight, {
    double? height,
    double letterSpacing = 0,
  }) => TextStyle(
    inherit: false,
    color: fg,
    fontFamily: sans,
    fontFamilyFallback: const [symbols],
    fontSize: size,
    fontWeight: weight,
    height: height,
    leadingDistribution: TextLeadingDistribution.even,
    letterSpacing: letterSpacing,
    textBaseline: TextBaseline.alphabetic,
    decoration: TextDecoration.none,
  );

  TextStyle _mono(double size, {double? height}) => TextStyle(
    inherit: false,
    color: fg,
    fontFamily: monoFamily,
    fontFamilyFallback: const [symbols, boxDrawing],
    fontSize: size,
    fontWeight: FontWeight.w400,
    height: height,
    leadingDistribution: TextLeadingDistribution.even,
    letterSpacing: 0,
    textBaseline: TextBaseline.alphabetic,
    decoration: TextDecoration.none,
  );

  /// The Material theme the kit's few Material widgets (the text input)
  /// draw with, made from these tokens so they look like the rest.
  ThemeData get material => ThemeData(
    brightness: brightness,
    fontFamily: sans,
    scaffoldBackgroundColor: bg,
    canvasColor: bg,
    splashFactory: NoSplash.splashFactory,
    splashColor: Colors.transparent,
    highlightColor: Colors.transparent,
    hoverColor: hover,
    focusColor: Colors.transparent,
    colorScheme: ColorScheme(
      brightness: brightness,
      primary: accent,
      onPrimary: onAccent,
      secondary: accent,
      onSecondary: onAccent,
      error: err,
      onError: bg,
      surface: surface,
      onSurface: fg,
      outline: border,
      outlineVariant: border,
    ),
    textSelectionTheme: TextSelectionThemeData(
      cursorColor: accent,
      selectionColor: selected,
      selectionHandleColor: accent,
    ),
    textTheme: TextTheme(
      bodyLarge: body,
      bodyMedium: body,
      bodySmall: small,
      titleMedium: body,
      labelLarge: body,
    ),
  );
}

/// Recolours a text role. The role keeps its size, weight and family; only
/// the colour changes, and only to a token.
extension TintText on TextStyle {
  TextStyle tint(Color color) => copyWith(color: color);
}

/// A sentence's inline spans: `**bold**` or `__bold__` is drawn in [base] at
/// weight 600. With [code], a run between backticks is drawn in it and nothing
/// inside the run is read as a marker; without it, backticks are drawn as they
/// are. The markers are not drawn. An unclosed marker is text.
List<InlineSpan> emphasis(String sentence, TextStyle base, {TextStyle? code}) {
  final strong = base.copyWith(fontWeight: FontWeight.w600);
  final marker = code == null
      ? RegExp(r'\*\*(.+?)\*\*|__(.+?)__')
      : RegExp(r'`([^`]+)`|\*\*(.+?)\*\*|__(.+?)__');
  final spans = <InlineSpan>[];
  var at = 0;
  for (final match in marker.allMatches(sentence)) {
    if (match.start > at) {
      spans.add(
        TextSpan(text: sentence.substring(at, match.start), style: base),
      );
    }
    if (code != null && match.group(1) != null) {
      spans.add(TextSpan(text: match.group(1), style: code));
    } else {
      final bold = code == null
          ? (match.group(1) ?? match.group(2))
          : (match.group(2) ?? match.group(3));
      spans.add(TextSpan(text: bold!, style: strong));
    }
    at = match.end;
  }
  if (at < sentence.length) {
    spans.add(TextSpan(text: sentence.substring(at), style: base));
  }
  return spans;
}

/// Chooses light or dark for everything below it. With no [brightness] it
/// follows the system, which is the default (§2).
class EmberTheme extends InheritedWidget {
  const EmberTheme({super.key, this.brightness, required super.child});

  /// The user's choice, or null to follow the system.
  final Brightness? brightness;

  @override
  bool updateShouldNotify(EmberTheme old) => old.brightness != brightness;
}

/// §4 — the spacing scale. Every padding, gap and margin is one of these.
abstract final class Space {
  static const double s2 = 2;
  static const double s4 = 4;
  static const double s6 = 6;
  static const double s8 = 8;
  static const double s12 = 12;
  static const double s16 = 16;
  static const double s20 = 20;
  static const double s24 = 24;
  static const double s32 = 32;
}

/// §4 — the radii: 12 panel, 8 control, 2 bar, full for chips and dots.
abstract final class Radii {
  static const double panel = 12;
  static const double control = 8;
  static const double bar = 2;

  /// A triage deck card: `Radii.panel` × 1.5.
  static const double sheet = 18;

  /// Fully round: a chip's ends, a dot.
  static const double full = 999;
}

/// §4 — sizes: the border, icons, controls and the touch target.
abstract final class Sizes {
  /// Every border and hairline.
  static const double border = 1;

  /// An icon inline with text.
  static const double iconInline = 11;

  /// An icon in a button or a row.
  static const double iconRow = 13;

  /// An icon in navigation.
  static const double iconNav = 15;

  /// An icon in the bottom tab bar: `Sizes.iconNav` × 1.5.
  static const double iconTab = 22;

  /// A button and an icon button.
  static const double control = 28;

  /// A navigation row and a text input.
  static const double row = 30;

  /// A pill button under a phone row's sentence.
  static const double pill = 36;

  /// The least a control measures on the narrow layout.
  static const double touch = 44;

  /// The primary answer on a triage deck card (T4).
  static const double primaryTouch = 52;

  /// Every other answer on a triage deck card (T4).
  static const double choiceTouch = 50;

  /// A `TimeTrack` row's thickness.
  static const double track = 12;

  /// The least a `TimeTrack` span is drawn wide, so one short step stays
  /// visible on a range of hours.
  static const double span = 4;

  /// The most of a composer the comments it will send take.
  static const double quotes = 120;

  /// One segment of a `StageMarker`.
  static const double stageSegment = 14;
  static const double stageSegmentHeight = 4;

  /// The label column of a `PropertyList`.
  static const double propertyLabel = 120;

  /// The most a row's set tag measures before it is cut.
  static const double rowSet = 96;

  /// The label column of a phone's work-item page.
  static const double phonePropertyLabel = 84;

  /// The label column of a work item's outline, wide enough for
  /// "Pull request".
  static const double outlineLabel = 84;

  /// One revealed action of a `SwipeRow`.
  static const double swipeAction = 76;

  /// A full-height sheet's drag handle: 40 wide and 5 thick (§5, §9).
  static const double sheetHandleWidth = 40;
  static const double sheetHandleHeight = 5;

  /// The least a narrow composer's pick gives its label — three letters and
  /// an ellipsis at `small` — before the row gives up and wraps its picks
  /// instead.
  static const double pickLabel = 32;

  /// The bar area of a `ShareWeek`: half of `Chart.height`.
  static const double shareWeek = Space.s32 * 2;
}

/// §4 — the layout widths.
abstract final class Layout {
  static const double sidebar = 252;

  /// The *Inference* panel under the bar's gauge button.
  static const double inference = 360;

  /// The width of a `Peek`'s bubble.
  static const double peek = 360;

  /// A menu whose explanations are meant to stay on one line.
  static const double menuWide = 304;

  /// The labelled sidebar's width (Studio redesign D5): 212, hosting the
  /// workspace name, the places and the hosts at its foot.
  static const double sidebarLabelled = 212;
  static const double inspector = 400;

  /// The list column beside an open page (studio-work-layout W1): Work's
  /// list and Conversations'.
  static const double workList = 304;

  /// The reading column's maximum.
  static const double reading = 760;

  /// The review sheet: the reading column and its two sides.
  static const double reviewSheet = reading + 2 * pageSide;

  /// The widest a transcript's chat bubble grows.
  static const double bubble = 600;

  /// A page's maximum.
  static const double page = 1180;

  /// A page that is a single list.
  static const double pageList = 860;

  /// Page padding: 24 at the sides, 20 at the top.
  static const double pageSide = 24;
  static const double pageTop = 20;

  /// Below this the sidebar becomes a drawer.
  static const double narrow = 760;

  /// Below this the inspector becomes a sheet.
  static const double medium = 1080;

  /// Slim vertical icon rail on desktop.
  static const double rail = 52;

  /// The Studio's top bar height: above every page.
  static const double topBar = 48;

  /// The bar's search field, centred in the window: its width, its width below
  /// [page], and the window below which it is an icon.
  static const double barSearch = 280;
  static const double barSearchNarrow = 256;
  static const double barSearchIcon = 900;

  /// The window below which the bar's *New* is its plus alone.
  static const double barNewLabel = 960;

  /// The bar's room for a provider warning and today's spend at once.
  static const double barWarningAndSpend = 1360;

  /// Fixed width and height of one DAG node card: the height carries its
  /// status word as well as its title (design-system.md §4, §10).
  static const double dagNodeWidth = 200;
  static const double dagNodeHeight = 96;

  /// The least a DAG column narrows to before the canvas pans sideways inside
  /// its own frame rather than squeezing: the node's width less one spacing
  /// step (design-system.md §4, §10).
  static const double dagNodeMinWidth = 176;

  /// Bottom live worker rack strip height.
  static const double rackHeight = 96;

  /// The widest a worker slot grows: a summary line is cut to it.
  static const double rackSlotMax = 240;

  /// The documents beside a talk: their width, and the least they narrow to.
  /// A page too narrow for that and a talk as wide opens them on their own.
  static const double documents = 440;
  static const double documentsMin = 360;

  /// Docked Factory Floor station inspector drawer width.
  static const double inspectorFloor = 360;

  /// The command palette's maximum width.
  static const double palette = 560;

  /// The width the design is checked at below `Layout.narrow`: a phone held in
  /// one hand (floor-attention D10, §11). It is the narrow window the gallery
  /// draws its narrow specimens in, and the width `overflow_test.dart` uses.
  static const double phone = 390;

  /// The work-item page's property column (D11): the facts, the dependencies
  /// and the latest activity sit beside the main column at this width.
  static const double propertyColumn = 250;
}

/// §9 — motion. Reduce Motion turns every one into [Duration.zero] (see
/// [Motion.of]).
abstract final class Motion {
  static const Duration fast = Duration(milliseconds: 120);
  static const Duration base = Duration(milliseconds: 200);
  static const Duration emphasized = Duration(milliseconds: 300);

  /// One sweep of the light through a `ThinkingWords`: 2.2 seconds.
  static const Duration thinking = Duration(milliseconds: 2200);
  static const Curve curve = Curves.easeOutCubic;

  /// The least speed (logical pixels a second) of a horizontal fling that
  /// advances the triage deck (T6).
  static const double flingVelocity = 300;

  /// [d], or [Duration.zero] when `MediaQuery.disableAnimationsOf(context)`.
  static Duration of(BuildContext context, Duration d) =>
      MediaQuery.maybeDisableAnimationsOf(context) ?? false ? Duration.zero : d;
}
