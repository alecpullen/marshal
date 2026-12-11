import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'btn.dart';
import 'hairline.dart';
import 'icon_btn.dart';
import 'vocabulary.dart';

/// A dialog, or on the narrow layout a bottom sheet (design-system.md §5).
/// One per screen at most.
///
/// It has a title with a close button, its content, and a row of actions in
/// which at most one is primary and it comes first. Open it with
/// [Sheet.show]; Escape and a click outside close it too. It dims what is
/// behind it with the `scrim` token.
class Sheet extends StatelessWidget {
  const Sheet({
    super.key,
    required this.title,
    required this.child,
    this.actions = const [],
    this.headerTrailing,
    this.scrollable = true,
    this.maxWidth = Layout.reading,
  });

  final String title;
  final Widget child;
  final List<Widget> actions;
  final Widget? headerTrailing;
  final bool scrollable;
  final double maxWidth;

  /// Shows [sheet] over the current screen: centred on a wide window, along
  /// the bottom edge on a narrow one. Nothing animates (§9).
  ///
  /// The sheet is built once, from what the caller held when it opened. Use
  /// it for a question whose content is the caller's own: a field being
  /// typed, a confirmation that names what it asks about. A sheet that shows
  /// something a store changes — an item's state, a status, the actions its
  /// state offers — uses [showLive] instead (§9).
  static Future<T?> show<T>(BuildContext context, Sheet sheet) =>
      _present<T>(context, (_) => _Framed(sheet));

  /// Shows the sheet [build] makes, and makes it again whenever [listenable]
  /// changes.
  ///
  /// A sheet is a route of the navigator, outside the subtree of the screen
  /// that opened it, so it does not rebuild when that screen does: a sheet
  /// built from a copy of an item shows the item as it was when the person
  /// opened it, however long they look at it, and keeps offering the actions
  /// of a state the item has left. [build] reads the store now, by the id of
  /// what the sheet is about, and returns the whole [Sheet] — its title, its
  /// content and its actions — so all three follow. A thing that left the
  /// store is said in the sheet, with [StateMessage], rather than drawn from
  /// the copy that remains.
  ///
  /// State inside the content (a text field's controller, a menu) survives a
  /// rebuild, because the content keeps its place in the tree.
  static Future<T?> showLive<T>(
    BuildContext context, {
    required Listenable listenable,
    required Sheet Function(BuildContext context) build,
  }) => _present<T>(
    context,
    (context) => _LiveSheet(listenable: listenable, sheetFor: build),
  );

  static Future<T?> _present<T>(
    BuildContext context,
    Widget Function(BuildContext context) content,
  ) {
    final e = Ember.of(context);
    return showGeneralDialog<T>(
      context: context,
      barrierDismissible: true,
      barrierLabel: 'Close',
      barrierColor: e.scrim,
      transitionDuration: Duration.zero,
      pageBuilder: (context, _, _) {
        final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
        return SafeArea(
          child: Align(
            alignment: narrow ? Alignment.bottomCenter : Alignment.center,
            child: Padding(
              padding: EdgeInsets.all(narrow ? 0 : Space.s24),
              child: content(context),
            ),
          ),
        );
      },
    );
  }

  @override
  Widget build(BuildContext context) {
    assert(() {
      final primaries = [
        for (final (i, a) in actions.indexed)
          if (a is Btn && a.primary) i,
      ];
      return primaries.isEmpty || (primaries.length == 1 && primaries[0] == 0);
    }(), 'Sheet: at most one primary action, and it comes first');

    final e = Ember.of(context);
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.fromLTRB(
            Space.s16,
            Space.s12,
            Space.s8,
            Space.s12,
          ),
          child: Row(
            children: [
              Expanded(child: Text(title, style: e.title)),
              if (headerTrailing != null) ...[
                const SizedBox(width: Space.s8),
                headerTrailing!,
                const SizedBox(width: Space.s8),
              ],
              IconBtn(
                Glyphs.xmark,
                tooltip: 'Close',
                onTap: () => Navigator.of(context).maybePop(),
              ),
            ],
          ),
        ),
        const Hairline(),
        Flexible(
          child: scrollable
              ? SingleChildScrollView(
                  padding: const EdgeInsets.all(Space.s16),
                  child: child,
                )
              : child,
        ),
        if (actions.isNotEmpty) ...[
          const Hairline(),
          Padding(
            padding: const EdgeInsets.all(Space.s12),
            child: Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: actions,
            ),
          ),
        ],
      ],
    );
  }
}

/// The sheet's frame: the one background and a border. Along the bottom
/// edge only its top corners are round.
class _Surface extends StatelessWidget {
  const _Surface({required this.narrow, required this.child});

  final bool narrow;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final radius = narrow
        ? const BorderRadius.vertical(top: Radius.circular(Radii.panel))
        : BorderRadius.circular(Radii.panel);
    return DecoratedBox(
      decoration: BoxDecoration(
        color: e.bg,
        border: Border.all(color: e.border, width: Sizes.border),
        borderRadius: radius,
      ),
      child: ClipRRect(
        borderRadius: radius,
        child: DefaultTextStyle(style: e.body, child: child),
      ),
    );
  }
}

/// The sheet of [Sheet.showLive]: the sheet [build] makes now, framed the way
/// [Sheet.show] frames one, made again whenever [listenable] changes.
class _LiveSheet extends StatelessWidget {
  const _LiveSheet({required this.listenable, required this.sheetFor});

  final Listenable listenable;
  final Sheet Function(BuildContext context) sheetFor;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: listenable,
    builder: (context, _) => _Framed(sheetFor(context)),
  );
}

/// A sheet inside its route: held to its width, and in its frame.
class _Framed extends StatelessWidget {
  const _Framed(this.sheet);

  final Sheet sheet;

  @override
  Widget build(BuildContext context) {
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    return ConstrainedBox(
      constraints: BoxConstraints(maxWidth: sheet.maxWidth),
      child: _Surface(narrow: narrow, child: sheet),
    );
  }
}
