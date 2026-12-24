import 'dart:typed_data';

import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'box.dart';
import 'sheet.dart';
import 'state_message.dart';
import 'tip.dart';

/// One side of a [PicturePair]: the caption over the picture, and the picture's
/// current state. A side with no bytes yet is loading, missing or failed.
@immutable
class PictureTile {
  const PictureTile({
    required this.caption,
    this.bytes,
    this.loading = false,
    this.missing = false,
    this.failure,
    this.onRetry,
  });

  /// The caption over the picture: "Before", "After", or the picture's name.
  final String caption;

  /// The picture's bytes, when they have arrived.
  final Uint8List? bytes;

  /// Whether the bytes are being read.
  final bool loading;

  /// Whether the bridge answered no picture for the digest.
  final bool missing;

  /// Why the picture could not be read, when it failed.
  final String? failure;

  /// Tries the picture again after its read failed.
  final VoidCallback? onRetry;
}

/// Two captioned pictures side by side, or one above the other on a narrow
/// window (design-system.md §10). A press opens one full size in a [Sheet].
///
/// Each side draws its loading, missing and failed state rather than an empty
/// frame; a side with no picture at all is left out by passing null, which is
/// how a new screen with no before is drawn. The pair carries a semantic label
/// naming what was rendered: the screen, the state, the width and the theme.
class PicturePair extends StatelessWidget {
  const PicturePair({
    super.key,
    required this.after,
    this.before,
    required this.semanticLabel,
  });

  final PictureTile? before;
  final PictureTile after;

  /// What the pair shows for assistive technology: "work item, ready, 390, dark".
  final String semanticLabel;

  @override
  Widget build(BuildContext context) {
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final before = this.before;
    final after = _PictureTileView(
      key: const ValueKey('picture-after'),
      tile: this.after,
    );
    if (before == null) {
      return Semantics(container: true, label: semanticLabel, child: after);
    }
    final beforeView = _PictureTileView(
      key: const ValueKey('picture-before'),
      tile: before,
    );
    final body = narrow
        ? Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              beforeView,
              const SizedBox(height: Space.s12),
              after,
            ],
          )
        : Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(child: beforeView),
              const SizedBox(width: Space.s12),
              Expanded(child: after),
            ],
          );
    return Semantics(container: true, label: semanticLabel, child: body);
  }
}

class _PictureTileView extends StatelessWidget {
  const _PictureTileView({super.key, required this.tile});

  final PictureTile tile;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final bytes = tile.bytes;
    Widget picture;
    if (bytes != null) {
      picture = Tip(
        message: 'Open the picture full size',
        child: Box(
          onTap: () => Sheet.show<void>(
            context,
            Sheet(
              title: tile.caption,
              child: Image.memory(
                bytes,
                fit: BoxFit.contain,
                semanticLabel: tile.caption,
              ),
            ),
          ),
          child: AspectRatio(
            aspectRatio: 16 / 9,
            child: Image.memory(
              bytes,
              fit: BoxFit.contain,
              semanticLabel: tile.caption,
            ),
          ),
        ),
      );
    } else if (tile.failure != null) {
      picture = StateMessage.error(
        message: tile.failure!,
        retry: StateAction('Try again', onTap: tile.onRetry ?? () {}),
      );
    } else if (tile.missing) {
      picture = const StateMessage.empty(message: 'This picture is missing.');
    } else {
      picture = const StateMessage.loading(lines: 2);
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(tile.caption, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s4),
        picture,
      ],
    );
  }
}
