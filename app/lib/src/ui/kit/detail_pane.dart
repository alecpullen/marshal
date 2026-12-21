import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'hairline.dart';
import 'icon_btn.dart';
import 'vocabulary.dart';

/// The frame the shell shows beside a list on desktop (design-system.md §5,
/// D8, D10).
///
/// It is `card`-filled with a one-pixel `border` on its leading edge only.
/// The [header] is padded `Space.s20`, with a close [IconBtn] at its top
/// right when [onClose] is set. Below it is a [Hairline], then the [body]
/// scrolling, padded `Space.s20`. Its scroll is kept under a
/// [PageStorageKey] of the header's key.
class DetailPane extends StatelessWidget {
  const DetailPane({
    super.key,
    required this.header,
    required this.body,
    this.onClose,
    this.width = Layout.inspector,
  });

  /// The status chip, title and meta line.
  final Widget header;

  /// The content, which scrolls.
  final Widget body;

  /// Closes the pane. Null hides the close button.
  final VoidCallback? onClose;

  final double width;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return SizedBox(
      width: width,
      child: DecoratedBox(
        decoration: BoxDecoration(
          color: e.card,
          border: Border(
            left: BorderSide(color: e.border, width: Sizes.border),
          ),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Padding(
              padding: const EdgeInsets.all(Space.s20),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Expanded(child: header),
                  if (onClose != null) ...[
                    const SizedBox(width: Space.s8),
                    IconBtn(Glyphs.xmark, tooltip: 'Close', onTap: onClose),
                  ],
                ],
              ),
            ),
            const Hairline(),
            Expanded(
              child: SingleChildScrollView(
                key: PageStorageKey<Key?>(header.key),
                padding: const EdgeInsets.all(Space.s20),
                child: body,
              ),
            ),
          ],
        ),
      ),
    );
  }
}
