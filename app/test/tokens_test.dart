import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/tokens.dart';

/// design-system.md §2: light and dark follow the system unless the user
/// chooses one.
void main() {
  Future<Ember> resolveUnder(
    WidgetTester tester, {
    required Brightness platform,
    Brightness? chosen,
  }) async {
    late Ember seen;
    await tester.pumpWidget(
      MediaQuery(
        data: MediaQueryData(
          platformBrightness: platform,
          size: const Size(1440, 900),
        ),
        child: EmberTheme(
          brightness: chosen,
          child: Builder(
            builder: (context) {
              seen = Ember.of(context);
              return const SizedBox();
            },
          ),
        ),
      ),
    );
    return seen;
  }

  testWidgets('follows the system when nothing is chosen', (tester) async {
    expect(await resolveUnder(tester, platform: Brightness.dark), Ember.dark);
    expect(await resolveUnder(tester, platform: Brightness.light), Ember.light);
  });

  testWidgets('a choice wins over the system', (tester) async {
    expect(
      await resolveUnder(
        tester,
        platform: Brightness.dark,
        chosen: Brightness.light,
      ),
      Ember.light,
    );
    expect(
      await resolveUnder(
        tester,
        platform: Brightness.light,
        chosen: Brightness.dark,
      ),
      Ember.dark,
    );
  });

  test('every role is in one of the two bundled families', () {
    for (final style in Ember.light.roles.values) {
      expect([Ember.sans, Ember.monoFamily], contains(style.fontFamily));
    }
    // Numbers that change or line up are mono (§3).
    expect(Ember.light.mono.fontFamily, Ember.monoFamily);
    expect(Ember.light.monoSmall.fontFamily, Ember.monoFamily);
  });

  test('type roles follow v3', () {
    final e = Ember.light;
    const expected = {
      'largeTitle': (28.0, FontWeight.w600),
      'barTitle': (17.0, FontWeight.w600),
      'heading': (20.0, FontWeight.w600),
      'title': (16.0, FontWeight.w600),
      'reading': (15.0, FontWeight.w400),
      'body': (14.0, FontWeight.w400),
      'bodyStrong': (14.0, FontWeight.w500),
      'small': (13.0, FontWeight.w400),
      'caption': (12.0, FontWeight.w500),
      'label': (12.0, FontWeight.w600),
      'mono': (12.0, FontWeight.w400),
    };
    for (final MapEntry(key: name, value: (size, weight)) in expected.entries) {
      final style = e.roles[name]!;
      expect(style.fontSize, size, reason: name);
      expect(style.fontWeight, weight, reason: name);
    }
    expect(e.reading.height, 1.5);
    expect(e.label.letterSpacing, 0);
  });

  testWidgets('compact step below narrow', (tester) async {
    late Ember narrow;
    late Ember wide;
    await tester.pumpWidget(
      MediaQuery(
        data: const MediaQueryData(size: Size(390, 800)),
        child: EmberTheme(
          child: Builder(
            builder: (context) {
              narrow = Ember.of(context);
              return const SizedBox();
            },
          ),
        ),
      ),
    );
    await tester.pumpWidget(
      MediaQuery(
        data: const MediaQueryData(size: Size(1440, 900)),
        child: EmberTheme(
          child: Builder(
            builder: (context) {
              wide = Ember.of(context);
              return const SizedBox();
            },
          ),
        ),
      ),
    );
    expect(narrow.compact, isTrue);
    expect(narrow.body.fontSize, 15);
    expect(narrow.bodyStrong.fontSize, 15);
    expect(narrow.small.fontSize, 13);
    expect(wide.compact, isFalse);
    expect(wide.body.fontSize, 14);
  });

  testWidgets('motion collapses under reduce motion', (tester) async {
    late Duration reduced;
    late Duration normal;
    await tester.pumpWidget(
      MediaQuery(
        data: const MediaQueryData(disableAnimations: true),
        child: Builder(
          builder: (context) {
            reduced = Motion.of(context, Motion.base);
            return const SizedBox();
          },
        ),
      ),
    );
    await tester.pumpWidget(
      MediaQuery(
        data: const MediaQueryData(),
        child: Builder(
          builder: (context) {
            normal = Motion.of(context, Motion.emphasized);
            return const SizedBox();
          },
        ),
      ),
    );
    expect(reduced, Duration.zero);
    expect(normal, Motion.emphasized);
    expect(Motion.fast, const Duration(milliseconds: 120));
    expect(Motion.base, const Duration(milliseconds: 200));
    expect(Motion.emphasized, const Duration(milliseconds: 300));
  });
}
