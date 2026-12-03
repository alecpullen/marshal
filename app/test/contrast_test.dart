import 'dart:math' as math;

import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/tokens.dart';

/// design-system.md §2, held in code: the palette is the one the document
/// states, and each pair meets its ratio in both themes. A token that drifts
/// from the document, or a new value that reads badly, fails here before it
/// reaches a screen.
void main() {
  const themes = {'dark': Ember.dark, 'light': Ember.light};

  group('the palette is the one in design-system.md §2', () {
    // Token | Dark | Light, copied from the document's table. Changing a
    // value means changing the document and this table together.
    const table = {
      'bg': (0xFF0C0D10, 0xFFF7F4EE),
      'surface': (0xFF12141A, 0xFFEFEBE3),
      'card': (0xFF181B23, 0xFFFFFFFF),
      'border': (0xFF262B36, 0xFFDDD6CA),
      'fg': (0xFFECE9E4, 0xFF1E1B18),
      'muted': (0xFF9EA4B0, 0xFF5C544C),
      'faint': (0xFF757C8C, 0xFF756C63),
      'accent': (0xFFF0865E, 0xFFAD3D17),
      'onAccent': (0xFF1B0F0A, 0xFFFFFFFF),
      'active': (0xFF4CC3F7, 0xFF036399),
      'ok': (0xFF63C794, 0xFF1E6B45),
      'warn': (0xFFE8B64F, 0xFF805200),
      'err': (0xFFEB6B7A, 0xFFAD2840),
      'termBlue': (0xFF7AA6DA, 0xFF2A5A8A),
      'termMagenta': (0xFFC49ADB, 0xFF764496),
      'termCyan': (0xFF6FBFC4, 0xFF1C666B),
    };

    for (final MapEntry(key: name, value: (dark, light)) in table.entries) {
      test(name, () {
        expect(_palette(Ember.dark)[name]!.toARGB32(), dark, reason: 'dark');
        expect(_palette(Ember.light)[name]!.toARGB32(), light, reason: 'light');
      });
    }

    test('derived tokens are their base at the stated alpha', () {
      for (final e in themes.values) {
        final dark = e.isDark;
        _alpha(e.selected, e.accent, dark ? 0.18 : 0.11);
        _alpha(e.hover, e.fg, 0.05);
        _alpha(e.codeBg, e.fg, dark ? 0.05 : 0.035);
        _alpha(e.diffRemoved, e.err, 0.12);
        _alpha(e.diffAdded, e.ok, 0.12);
        _alpha(e.attention, e.warn, 0.55);
        _alpha(e.failing, e.err, 0.55);
        _alpha(e.activeBorder, e.active, 0.45);
        _alpha(e.okBorder, e.ok, 0.45);
        _alpha(e.canvasDot, e.fg, dark ? 0.07 : 0.10);
        _alpha(e.scrim, const Color(0xFF000000), dark ? 0.45 : 0.30);
      }
    });
  });

  group('contrast on bg, surface, and card meets §2 in both themes', () {
    for (final MapEntry(key: theme, value: e) in themes.entries) {
      final palette = _palette(e);
      for (final surfaceName in ['bg', 'surface', 'card']) {
        final surface = palette[surfaceName]!;
        // §2: these meet 4.5:1 on bg, surface, and card.
        for (final name in [
          'fg',
          'muted',
          'accent',
          'active',
          'ok',
          'warn',
          'err',
          'termBlue',
          'termMagenta',
          'termCyan',
        ]) {
          test('$theme $name on $surfaceName is at least 4.5:1', () {
            final ratio = contrast(palette[name]!, surface);
            expect(
              ratio,
              greaterThanOrEqualTo(4.5),
              reason: '$name is ${ratio.toStringAsFixed(2)}:1 on $surfaceName',
            );
          });
        }
        // §2: faint meets 3:1 and so never carries information alone.
        test('$theme faint on $surfaceName is at least 3:1', () {
          final ratio = contrast(e.faint, surface);
          expect(
            ratio,
            greaterThanOrEqualTo(3.0),
            reason: 'faint is ${ratio.toStringAsFixed(2)}:1 on $surfaceName',
          );
        });
      }
      // onAccent is "text and icons on accent": a primary button's label.
      test('$theme onAccent on accent is at least 4.5:1', () {
        final ratio = contrast(e.onAccent, e.accent);
        expect(
          ratio,
          greaterThanOrEqualTo(4.5),
          reason: 'onAccent is ${ratio.toStringAsFixed(2)}:1 on accent',
        );
      });
    }
  });

  test('the contrast formula is WCAG 2', () {
    // Black on white is the scale's top; a colour on itself its bottom.
    expect(
      contrast(const Color(0xFF000000), const Color(0xFFFFFFFF)),
      closeTo(21, 0.01),
    );
    expect(contrast(Ember.dark.bg, Ember.dark.bg), closeTo(1, 0.0001));
  });
}

Map<String, Color> _palette(Ember e) => {
  'bg': e.bg,
  'surface': e.surface,
  'card': e.card,
  'border': e.border,
  'fg': e.fg,
  'muted': e.muted,
  'faint': e.faint,
  'accent': e.accent,
  'onAccent': e.onAccent,
  'active': e.active,
  'ok': e.ok,
  'warn': e.warn,
  'err': e.err,
  'termBlue': e.termBlue,
  'termMagenta': e.termMagenta,
  'termCyan': e.termCyan,
};

void _alpha(Color derived, Color base, double alpha) {
  expect(derived.r, base.r);
  expect(derived.g, base.g);
  expect(derived.b, base.b);
  expect(derived.a, closeTo(alpha, 0.001));
}

/// The WCAG 2 contrast ratio of two opaque colours.
double contrast(Color a, Color b) {
  final la = _luminance(a);
  final lb = _luminance(b);
  return (math.max(la, lb) + 0.05) / (math.min(la, lb) + 0.05);
}

double _luminance(Color c) {
  double channel(double v) =>
      v <= 0.04045 ? v / 12.92 : math.pow((v + 0.055) / 1.055, 2.4).toDouble();
  return 0.2126 * channel(c.r) + 0.7152 * channel(c.g) + 0.0722 * channel(c.b);
}
