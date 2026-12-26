import 'package:flutter/services.dart' show Clipboard, ClipboardData;
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'btn.dart';
import 'vocabulary.dart';

/// A short code to type on another device, with *Copy* beside it
/// (design-system.md §5).
///
/// The code is mono and is never cut: it wraps rather than ellipsizing. Below
/// a narrow width the Copy button wraps under it. A screen reader hears it
/// letter by letter, so a code such as `WXKT-4R9QZ` is not read as a word.
class CodeDisplay extends StatelessWidget {
  const CodeDisplay({super.key, required this.code});

  /// The code, shown whole.
  final String code;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final spoken = [for (final rune in code.runes) String.fromCharCode(rune)]
        .join(' ');
    return Wrap(
      crossAxisAlignment: WrapCrossAlignment.center,
      spacing: Space.s8,
      runSpacing: Space.s8,
      children: [
        Semantics(
          label: spoken,
          child: ExcludeSemantics(
            child: DecoratedBox(
              decoration: BoxDecoration(
                color: e.codeBg,
                borderRadius: BorderRadius.circular(Radii.control),
              ),
              child: Padding(
                padding: const EdgeInsets.symmetric(
                  horizontal: Space.s12,
                  vertical: Space.s8,
                ),
                child: Text(code, style: e.mono),
              ),
            ),
          ),
        ),
        Btn(
          'Copy',
          icon: Glyphs.doc_on_doc,
          onTap: () => Clipboard.setData(ClipboardData(text: code)),
        ),
      ],
    );
  }
}
