import 'dart:io';
import 'dart:ui' as ui;

import 'package:flutter/gestures.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/gallery/gallery.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import 'support/source.dart';

/// design-system.md §11: a kit component missing from the gallery, or a
/// gallery golden that differs in light or dark, fails here.
///
/// Every gallery section is pictured on its own, light and dark, in
/// `goldens/gallery/<slug>_<light|dark>.png`, so a change to one component
/// touches only the sections that draw it. The open menu and the open sheet
/// keep whole-window pictures. A renamed or removed section's old files are
/// not deleted by the tests; delete them by hand.
///
/// **The goldens are pinned to Linux.** They are drawn with the bundled
/// Geist fonts, and the test engine rasterizes a font through the host's
/// text stack — CoreText on macOS, FreeType on Linux — so the same build
/// does not give the same pixels on both (f0-foundations.md, open
/// question). They are generated and compared on Linux, which is the host
/// CI's `app` job runs on (F1, task 1). Elsewhere they are skipped and say
/// why. Regenerate with `flutter test --update-goldens
/// test/gallery_test.dart` on Linux.
void main() {
  final goldenHost = Platform.isLinux;
  const goldenSkip =
      'gallery goldens are pinned to Linux: macOS rasterizes Geist '
      'differently (see the comment at the top of this file)';

  test('every public kit widget is named in the gallery source', () {
    // The cheap half of the check, read from source so a component added to
    // the kit without a specimen fails even before anything is pumped.
    final gallery = File('lib/src/ui/gallery/gallery.dart').readAsStringSync();
    final missing = [
      for (final name in kitWidgets())
        if (!RegExp('\\b$name\\b').hasMatch(gallery) &&
            !_rootPieces.contains(name))
          name,
    ];
    expect(missing, isEmpty, reason: 'not in the gallery: $missing');
  });

  testWidgets('every public kit widget is drawn in the gallery', (
    tester,
  ) async {
    await _pumpGallery(tester, Brightness.light);
    final drawn = {
      for (final widget in tester.allWidgets) widget.runtimeType.toString(),
    };
    final missing = [
      for (final name in kitWidgets())
        if (!drawn.contains(name)) name,
    ];
    expect(missing, isEmpty, reason: 'not drawn by the gallery: $missing');
  });

  testWidgets('every gallery picture belongs to a section', (tester) async {
    await _pumpGallery(tester, Brightness.light);
    // The section names come from the gallery itself, so a renamed or removed
    // section leaves its old files behind as strays.
    final slugs = [
      for (final section in tester.widgetList<GallerySection>(
        find.byType(GallerySection),
      ))
        gallerySlug(section.name),
    ];
    final expected = {
      for (final slug in slugs) ...{'${slug}_light.png', '${slug}_dark.png'},
    };
    final dir = Directory('test/goldens/gallery');
    final found = dir.existsSync()
        ? {
            for (final entity in dir.listSync())
              if (entity is File) entity.uri.pathSegments.last,
          }
        : <String>{};
    expect(
      found.difference(expected),
      isEmpty,
      reason:
          'a picture belongs to no section: '
          '${(found.difference(expected).toList()..sort()).join(', ')}',
    );
    expect(
      expected.difference(found),
      isEmpty,
      reason:
          'a section has no picture: '
          '${(expected.difference(found).toList()..sort()).join(', ')}',
    );
  });

  for (final (name, brightness) in [
    ('light', Brightness.light),
    ('dark', Brightness.dark),
  ]) {
    testWidgets('each gallery section matches its $name picture', (
      tester,
    ) async {
      await _pumpGallery(tester, brightness, fullHeight: true, hoverGrip: true);
      final sections = tester
          .widgetList<GallerySection>(find.byType(GallerySection))
          .toList();
      final failed = <String>[];
      for (final section in sections) {
        final slug = gallerySlug(section.name);
        final matched = await _compareSection(
          tester,
          section,
          'goldens/gallery/${slug}_$name.png',
        );
        if (!matched) failed.add(section.name);
      }
      expect(
        failed,
        isEmpty,
        reason: 'sections that differ in $name: ${failed.join(', ')}',
      );
    }, skip: !goldenHost ? true : null);

    testWidgets('an open menu and sheet match their $name golden', (
      tester,
    ) async {
      await _pumpGallery(tester, brightness);
      // The Menu specimen's button: the NavPanel specimen above it shows the
      // same words on its host switcher pill.
      final menuButton = find.widgetWithText(Btn, 'All hosts');
      await tester.scrollUntilVisible(
        menuButton,
        400,
        scrollable: find.byType(Scrollable).first,
      );
      await tester.tap(menuButton);
      await tester.pump();
      await tester.pump();
      await expectLater(
        find.byKey(_shot),
        matchesGoldenFile('goldens/gallery_menu_$name.png'),
      );

      await tester.tapAt(const Offset(1000, 790));
      await tester.pump();
      await tester.scrollUntilVisible(
        find.text('Open the sheet'),
        -400,
        scrollable: find.byType(Scrollable).first,
      );
      await tester.tap(find.text('Open the sheet'));
      await tester.pump();
      await expectLater(
        find.byKey(_shot),
        matchesGoldenFile('goldens/gallery_sheet_$name.png'),
      );
    }, skip: !goldenHost ? true : null);
  }

  if (!goldenHost) {
    test('gallery goldens', () {}, skip: goldenSkip);
  }
}

const _shot = ValueKey('gallery');

/// Compares one section's picture with [golden] and says whether it matched.
/// A mismatch is caught here so every differing section is named at once
/// (matchesGoldenFile reports its failure through the test binding, so it
/// cannot be caught per section inside one test).
Future<bool> _compareSection(
  WidgetTester tester,
  GallerySection section,
  String golden,
) async {
  final matched = await tester.runAsync<bool>(() async {
    final element = find
        .byKey(GallerySection.pictureKey(section.name))
        .evaluate()
        .single;
    final image = await captureImage(element);
    try {
      final bytes = await image.toByteData(format: ui.ImageByteFormat.png);
      if (bytes == null) return false;
      final data = bytes.buffer.asUint8List();
      if (autoUpdateGoldenFiles) {
        await goldenFileComparator.update(Uri.parse(golden), data);
        return true;
      }
      try {
        return await goldenFileComparator.compare(data, Uri.parse(golden));
      } on FlutterError {
        return false;
      } on TestFailure {
        return false;
      }
    } finally {
      image.dispose();
    }
  });
  return matched ?? false;
}

/// Supporting pieces the gallery shows by being built on them rather than
/// naming them: it is pumped under `EmberApp`, and `Press` is inside every
/// control.
const _rootPieces = {'EmberApp', 'Press'};

/// Every public widget class the kit declares, read from its source.
List<String> kitWidgets() {
  final declaration = RegExp(
    r'class\s+([A-Z]\w*)\s+extends\s+(?:StatelessWidget|StatefulWidget)\b',
  );
  return [
    for (final file in dartFilesUnder('lib/src/ui/kit'))
      for (final m in declaration.allMatches(file.code)) m.group(1)!,
  ]..sort();
}

/// Pumps the gallery at 1024 wide, with motion reduced so the running dot
/// holds still; with [fullHeight] the window is as tall as the gallery.
Future<void> _pumpGallery(
  WidgetTester tester,
  Brightness brightness, {
  bool fullHeight = false,
  bool hoverGrip = false,
}) async {
  tester.view.devicePixelRatio = 1;
  tester.view.physicalSize = const Size(1024, 800);
  tester.platformDispatcher.accessibilityFeaturesTestValue =
      const FakeAccessibilityFeatures(disableAnimations: true);
  addTearDown(tester.view.reset);
  addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);

  await tester.pumpWidget(
    RepaintBoundary(
      key: _shot,
      child: EmberApp(brightness: brightness, home: const Gallery()),
    ),
  );
  if (fullHeight) {
    final page = tester.state<ScrollableState>(find.byType(Scrollable).first);
    tester.view.physicalSize = Size(
      1024,
      page.position.maxScrollExtent + page.position.viewportDimension,
    );
    await tester.pump();
  }
  if (hoverGrip) {
    final row = find.byKey(const ValueKey('gallery-grip-row'));
    final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await mouse.addPointer(location: Offset.zero);
    addTearDown(mouse.removePointer);
    await mouse.moveTo(tester.getCenter(row));
    await tester.pump();
  }
}
