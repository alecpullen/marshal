import 'dart:convert';
import 'dart:io';

import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/tokens.dart';

/// design-system.md §3: Geist and Geist Mono are bundled with the app and no
/// font is fetched at run time. A text role whose family or weight is not in
/// the bundle would be drawn by a fallback — on the web, one the engine
/// fetches — so every role is checked against what the build ships.
void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('every text role uses a family and weight the app bundles', () async {
    final manifest = await _manifest();
    final bundled = <String, Set<int>>{};
    for (final family in manifest.cast<Map<String, dynamic>>()) {
      final weights = bundled.putIfAbsent(family['family'] as String, () => {});
      for (final font in (family['fonts'] as List).cast<Map>()) {
        weights.add((font['weight'] as int?) ?? 400);
      }
    }

    for (final e in [Ember.dark, Ember.light]) {
      for (final MapEntry(key: role, value: style) in e.roles.entries) {
        final family = style.fontFamily;
        expect(
          bundled.keys,
          contains(family),
          reason: '$role uses $family, which is not bundled',
        );
        expect(
          bundled[family],
          contains(style.fontWeight!.value),
          reason:
              '$role uses $family at ${style.fontWeight!.value}, '
              'which is not bundled',
        );
      }
    }
  });

  test('the font licence ships beside the fonts', () {
    // The SIL Open Font License travels with every copy of the fonts.
    expect(File('assets/fonts/OFL.txt').existsSync(), isTrue);
    expect(
      File('assets/fonts/OFL.txt').readAsStringSync(),
      contains('SIL Open Font License'),
    );
    expect(
      File('assets/fonts/OFL-NotoSansMono.txt').readAsStringSync(),
      contains('SIL Open Font License'),
    );
  });

  test('only the mono roles fall back to box drawing, after symbols', () {
    for (final e in [Ember.dark, Ember.light]) {
      for (final role in ['mono', 'monoSmall']) {
        expect(
          e.roles[role]!.fontFamilyFallback,
          [Ember.symbols, Ember.boxDrawing],
          reason: '$role must fall back to symbols then box drawing',
        );
      }
      for (final MapEntry(key: role, value: style) in e.roles.entries) {
        if (role == 'mono' || role == 'monoSmall') continue;
        expect(
          style.fontFamilyFallback,
          isNot(contains(Ember.boxDrawing)),
          reason: '$role must not name the box-drawing fallback',
        );
      }
    }
  });

  test('every box-drawing character has a glyph', () async {
    final manifest = await _manifest();
    final assets = _fontAssets(manifest);
    final chains = <List<String>>{
      for (final e in [Ember.dark, Ember.light])
        for (final style in [e.mono, e.monoSmall])
          [style.fontFamily!, ...?style.fontFamilyFallback],
    };
    for (final chain in chains) {
      final covered = <int>{};
      final lacks = <String, List<String>>{};
      for (final family in chain) {
        final glyphs = _familyBoxGlyphs(assets[family] ?? const []);
        covered.addAll(glyphs);
        final lacking = [
          for (var cp = 0x2500; cp <= 0x259F; cp++)
            if (!glyphs.contains(cp)) cp,
        ];
        if (lacking.isNotEmpty) lacks[family] = _codepointNames(lacking);
      }
      final missing = [
        for (var cp = 0x2500; cp <= 0x259F; cp++)
          if (!covered.contains(cp)) cp,
      ];
      expect(
        missing,
        isEmpty,
        reason:
            'the mono chain $chain lacks ${_codepointNames(missing)}; '
            'per family: $lacks',
      );
    }

    // The bundled box-drawing fallback alone carries the whole range, so the
    // mono roles keep every character even when their first family does not.
    expect(
      assets[Ember.boxDrawing],
      isNotEmpty,
      reason: '${Ember.boxDrawing} is not bundled',
    );
    final fallbackGlyphs = _familyBoxGlyphs(assets[Ember.boxDrawing]!);
    final fallbackMissing = [
      for (var cp = 0x2500; cp <= 0x259F; cp++)
        if (!fallbackGlyphs.contains(cp)) cp,
    ];
    expect(
      fallbackMissing,
      isEmpty,
      reason:
          '${Ember.boxDrawing} lacks ${_codepointNames(fallbackMissing)}',
    );
  });

  test("a drawn table's edges line up", () {
    final style = Ember.light.mono;
    double width(String line) {
      final painter = TextPainter(
        text: TextSpan(text: line, style: style),
        textDirection: TextDirection.ltr,
      )..layout();
      return painter.width;
    }

    const lines = [
      '┌────────┬────────┐',
      '│  name  │ value  │',
      '├────────┼────────┤',
      '│  alpha │     12 │',
      '└────────┴────────┘',
    ];
    final first = width(lines.first);
    expect(first, greaterThan(0));
    for (final line in lines.skip(1)) {
      expect(
        width(line),
        closeTo(first, 0.01),
        reason: 'line "$line" is not as wide as the first',
      );
    }
    // Every box-drawing glyph occupies the same cell as an ASCII character,
    // so a table's edges meet its text columns and a tree stays one column.
    expect(width('──────────'), closeTo(width('..........'), 0.01));
    expect(width('││││││││││'), closeTo(width('xxxxxxxxxx'), 0.01));
  });
}

Future<List<dynamic>> _manifest() async =>
    jsonDecode(await rootBundle.loadString('FontManifest.json'))
        as List<dynamic>;

Map<String, List<String>> _fontAssets(List<dynamic> manifest) {
  final out = <String, List<String>>{};
  for (final family in manifest.cast<Map<String, dynamic>>()) {
    out[family['family'] as String] = [
      for (final font
          in (family['fonts'] as List).cast<Map<String, dynamic>>())
        font['asset'] as String,
    ];
  }
  return out;
}

Set<int> _familyBoxGlyphs(List<String> assets) {
  final out = <int>{};
  for (final asset in assets) {
    out.addAll(_boxGlyphs(File(asset).readAsBytesSync()));
  }
  return out;
}

List<String> _codepointNames(Iterable<int> cps) =>
    [for (final cp in cps) 'U+${cp.toRadixString(16).toUpperCase().padLeft(4, '0')}']
      ..sort();

/// The box-drawing characters (U+2500 to U+259F) a TrueType/OpenType font maps
/// to a real glyph in its Unicode cmap. A character mapped to glyph 0 or not
/// mapped at all is one the font lacks.
Set<int> _boxGlyphs(Uint8List bytes) {
  final data = ByteData.sublistView(bytes);
  final numTables = data.getUint16(4);
  var cmap = -1;
  for (var i = 0; i < numTables; i++) {
    final record = 12 + i * 16;
    final tag = String.fromCharCodes(bytes.sublist(record, record + 4));
    if (tag == 'cmap') {
      cmap = data.getUint32(record + 8);
      break;
    }
  }
  final glyphs = <int>{};
  if (cmap < 0) return glyphs;
  final numSubtables = data.getUint16(cmap + 2);
  for (var i = 0; i < numSubtables; i++) {
    final record = cmap + 4 + i * 8;
    final platform = data.getUint16(record);
    final encoding = data.getUint16(record + 2);
    final unicode =
        platform == 0 || (platform == 3 && (encoding == 1 || encoding == 10));
    if (!unicode) continue;
    final sub = cmap + data.getUint32(record + 4);
    final format = data.getUint16(sub);
    if (format == 4) {
      final segCount = data.getUint16(sub + 6) ~/ 2;
      final endCodes = sub + 14;
      final startCodes = endCodes + segCount * 2 + 2;
      final idDeltas = startCodes + segCount * 2;
      final idRangeOffsets = idDeltas + segCount * 2;
      for (var s = 0; s < segCount; s++) {
        final start = data.getUint16(startCodes + s * 2);
        final end = data.getUint16(endCodes + s * 2);
        final from = start > 0x2500 ? start : 0x2500;
        final to = end < 0x259F ? end : 0x259F;
        if (from > to) continue;
        final delta = data.getUint16(idDeltas + s * 2);
        final rangeOffset = data.getUint16(idRangeOffsets + s * 2);
        for (var cp = from; cp <= to; cp++) {
          int glyph;
          if (rangeOffset == 0) {
            glyph = (cp + delta) & 0xFFFF;
          } else {
            final at = idRangeOffsets + s * 2 + rangeOffset + 2 * (cp - start);
            if (at + 2 > bytes.length) continue;
            glyph = data.getUint16(at);
            if (glyph != 0) glyph = (glyph + delta) & 0xFFFF;
          }
          if (glyph != 0) glyphs.add(cp);
        }
      }
    } else if (format == 12) {
      final groups = data.getUint32(sub + 12);
      for (var g = 0; g < groups; g++) {
        final at = sub + 16 + g * 12;
        final start = data.getUint32(at);
        final end = data.getUint32(at + 4);
        final startGlyph = data.getUint32(at + 8);
        final from = start > 0x2500 ? start : 0x2500;
        final to = end < 0x259F ? end : 0x259F;
        if (from > to) continue;
        for (var cp = from; cp <= to; cp++) {
          if (startGlyph + (cp - start) != 0) glyphs.add(cp);
        }
      }
    }
  }
  return glyphs;
}
