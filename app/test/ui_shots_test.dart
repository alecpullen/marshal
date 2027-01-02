import 'dart:convert';
import 'dart:io';
import 'dart:ui' as ui;

import 'package:flutter/rendering.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import 'support/screens.dart';

/// Renders the registered screens to PNGs so a human — or an agent, which
/// cannot see the app run — can look at the actual pixels of a change.
///
/// This is an inspection tool, not a regression test: it writes files and
/// never compares them, so an intentional UI change cannot fail it. Byte
/// comparison stays in `gallery_test.dart`, where the goldens belong.
///
/// Off unless asked for, so the ordinary suite writes nothing:
///
/// ```bash
/// scripts/ui-shots.sh "work item" "handoff"   # the wrapper sets these
/// UI_SHOTS_DIR=/tmp/shots UI_SHOTS_FILTER=inbox flutter test test/ui_shots_test.dart
/// ```
///
/// - `UI_SHOTS_DIR` (required) — where the PNGs go.
/// - `UI_SHOTS_FILTER` — comma-separated substrings matched against the
///   registry's screen names, case-insensitive. Empty captures every screen.
/// - `UI_SHOTS_CASES` — `ready` (default), `all`, or a comma-separated list of
///   case names (`ready,empty,error,stale,unavailable`).
/// - `UI_SHOTS_WIDTHS` — comma-separated logical widths, default `1440`.
/// - `UI_SHOTS_HEIGHT` — logical height, default `900`. This is the viewport:
///   a screen taller than it is shot as the user sees it, scrollbar included.
/// - `UI_SHOTS_PIXEL_RATIO` — PNG scale, default 1. A scale of 2 captures
///   twice as many pixels in each dimension at the same logical viewport.
/// - `UI_SHOTS_BRIGHTNESS` — `light` (default), `dark`, or `both`. With
///   `both` every file name ends in `--light` or `--dark`; with one
///   brightness the names stay as they are.
void main() {
  final dir = Platform.environment['UI_SHOTS_DIR']?.trim() ?? '';
  if (dir.isEmpty) {
    test(
      'ui shots',
      () {},
      skip: 'set UI_SHOTS_DIR to capture screens (scripts/ui-shots.sh does it)',
    );
    return;
  }

  final filter = [
    for (final word in _csv(Platform.environment['UI_SHOTS_FILTER']))
      word.toLowerCase(),
  ];
  final caseWords = [
    for (final word in _csv(Platform.environment['UI_SHOTS_CASES']))
      word.toLowerCase(),
  ];
  final widths = [
    for (final w in _csv(Platform.environment['UI_SHOTS_WIDTHS']))
      int.tryParse(w) ?? 1440,
  ];
  if (widths.isEmpty) widths.add(1440);
  final scale = double.tryParse(
    Platform.environment['UI_SHOTS_PIXEL_RATIO'] ?? '',
  );
  final pixelRatio = scale != null && scale.isFinite && scale > 0 ? scale : 1.0;
  final height =
      int.tryParse(Platform.environment['UI_SHOTS_HEIGHT'] ?? '') ?? 900;
  final brightnessWord = (Platform.environment['UI_SHOTS_BRIGHTNESS'] ?? '')
      .toLowerCase();
  final brightnesses = brightnessWord == 'both'
      ? const [Brightness.light, Brightness.dark]
      : <Brightness>[
          brightnessWord == 'dark' ? Brightness.dark : Brightness.light,
        ];
  final nameBrightness = brightnesses.length > 1;

  final shots = <(String, String, int, Brightness, Widget Function())>[
    for (final screen in [...screens, ...views])
      if (filter.isEmpty || filter.any(screen.name.toLowerCase().contains))
        for (final entry in screen.cases.entries)
          if (_wantsCase(entry.key, caseWords))
            for (final width in widths)
              for (final brightness in brightnesses)
                (screen.name, entry.key, width, brightness, entry.value),
  ];

  if (shots.isEmpty) {
    test(
      'ui shots',
      () {},
      skip: 'UI_SHOTS_FILTER "$filter" matched no registered screen',
    );
    return;
  }

  // One entry per rendered picture, written as manifest.json so the wrapper
  // can pair a working tree's shots with a base tree's (scripts/ui-shots.sh
  // --compare). The screen name is the registry's, not the file's slug.
  final manifest = <Map<String, Object>>[];

  for (final (name, caseName, width, brightness, build) in shots) {
    final suffix = nameBrightness
        ? (brightness == Brightness.dark ? '--dark' : '--light')
        : '';
    final fileName = '${_slug(name)}--$caseName--${width}px$suffix.png';
    final file = File('$dir/$fileName');
    final label = nameBrightness
        ? ' at ${width}px ${brightness == Brightness.dark ? 'dark' : 'light'}'
        : ' at ${width}px';
    testWidgets('$name · $caseName$label', (tester) async {
      tester.view.devicePixelRatio = 1;
      tester.view.physicalSize = Size(width.toDouble(), height.toDouble());
      tester.platformDispatcher.accessibilityFeaturesTestValue =
          const FakeAccessibilityFeatures(disableAnimations: true);
      addTearDown(tester.view.reset);
      addTearDown(
        tester.platformDispatcher.clearAccessibilityFeaturesTestValue,
      );

      final shot = GlobalKey();
      await tester.pumpWidget(
        RepaintBoundary(
          key: shot,
          child: EmberApp(brightness: brightness, home: build()),
        ),
      );
      // An animation that disableAnimations does not stop (a spinner) would
      // leave the frame mid-flight; one more frame lands it.
      await tester.pump(const Duration(milliseconds: 100));
      // A screen that measures what it drew settles over the next frames.
      await tester.pump();
      await tester.pump();

      await tester.runAsync(() async {
        final boundary =
            shot.currentContext!.findRenderObject()! as RenderRepaintBoundary;
        final image = await boundary.toImage(pixelRatio: pixelRatio);
        final bytes = await image.toByteData(format: ui.ImageByteFormat.png);
        image.dispose();
        await file.parent.create(recursive: true);
        await file.writeAsBytes(bytes!.buffer.asUint8List());
      });
      manifest.add({
        'screen': name,
        'case': caseName,
        'width': width,
        'theme': brightness == Brightness.dark ? 'dark' : 'light',
        'file': fileName,
      });
    });
  }

  tearDownAll(() {
    // Printed so a caller — the wrapper, or an agent reading the output —
    // has the paths without guessing the names.
    final manifestJson = const JsonEncoder.withIndent('  ').convert(manifest);
    File('$dir/manifest.json').writeAsStringSync('$manifestJson\n');
    stdout.writeln('ui shots in $dir');
  });
}

bool _wantsCase(String name, List<String> words) {
  if (words.isEmpty) return name == 'ready';
  if (words.contains('all')) return true;
  return words.contains(name.toLowerCase());
}

List<String> _csv(String? value) => [
  for (final part in (value ?? '').split(','))
    if (part.trim().isNotEmpty) part.trim(),
];

/// Screen names carry spaces and middots (`work item · a failure`), which do
/// not belong in a filename.
String _slug(String name) => name
    .toLowerCase()
    .replaceAll(RegExp(r'[^a-z0-9]+'), '-')
    .replaceAll(RegExp(r'^-+|-+$'), '');
