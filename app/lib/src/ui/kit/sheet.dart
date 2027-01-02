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
    this.fullHeightNarrow = false,
    this.fullHeightWide = false,
  });

  final String title;
  final Widget child;
  final List<Widget> actions;
  final Widget? headerTrailing;
  final bool scrollable;
  final double maxWidth;

  /// Below `Layout.narrow`: fill the height under the safe area, with a drag
  /// handle at the top. A swipe down on the handle closes the sheet; the
  /// Close button always does too (§9).
  ///
  /// It is for the one sheet that is a whole screen's worth of content — an
  /// item opened from a list on a phone — where the sheet's own height would
  /// otherwise be a scroll box inside a scroll box. At and above
  /// `Layout.narrow` it changes nothing: the sheet is centred and sized as
  /// before.
  final bool fullHeightNarrow;

  /// At and above `Layout.narrow`: fill the height the window leaves, less its
  /// margins, whatever the content's own height. Below it, nothing changes.
  ///
  /// It is for a sheet that is a screen's worth of reading — the review of a
  /// draft — whose body holds an `Expanded` and so needs a bounded height. Its
  /// frame stays `maxWidth` wide and centred, with the page behind it visible
  /// and dimmed on the wide window.
  final bool fullHeightWide;

  /// Shows [sheet] over the current screen: centred on a wide window, along
  /// the bottom edge on a narrow one. It fades in, rising a little from the
  /// bottom edge on a phone, and closes at once (§9).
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
    final rise = MediaQuery.sizeOf(context).width < Layout.narrow
        ? const Offset(0, 0.04)
        : Offset.zero;
    return Navigator.of(context, rootNavigator: true).push<T>(
      _SheetRoute<T>(
        barrierDismissible: true,
        barrierLabel: 'Close',
        barrierColor: e.scrim,
        transitionDuration: Motion.of(context, Motion.base),
        transitionBuilder: (context, animation, _, child) {
          final curved = animation.drive(CurveTween(curve: Motion.curve));
          return FadeTransition(
            opacity: curved,
            alwaysIncludeSemantics: true,
            child: SlideTransition(
              position: curved.drive(Tween(begin: rise, end: Offset.zero)),
              child: child,
            ),
          );
        },
        pageBuilder: (context, _, _) {
          final media = MediaQuery.of(context);
          final narrow = media.size.width < Layout.narrow;
          // A phone's keyboard is not part of the safe area, so a narrow sheet is
          // lifted above it: the field being typed into, and the actions under it,
          // stay reachable while a person answers an ask (D10, §9).
          return SafeArea(
            child: Padding(
              padding: EdgeInsets.only(
                bottom: narrow ? media.viewInsets.bottom : 0,
              ),
              child: Align(
                alignment: narrow ? Alignment.bottomCenter : Alignment.center,
                child: Padding(
                  padding: EdgeInsets.all(narrow ? 0 : Space.s24),
                  child: content(context),
                ),
              ),
            ),
          );
        },
      ),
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
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final fullHeight = fullHeightNarrow && narrow;
    // A full-height sheet's Close button is always drawn, however far the
    // body scrolls: only a swipe on the handle closes it as well (§9).
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // The sheet's own height is what a swipe is measured against, and only
        // the frame that sized it knows it.
        if (fullHeight) _Handle(height: _FramedHeight.maybeOf(context)),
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

/// A sheet's route. It opens over [transitionDuration] and closes at once, so
/// what is under it takes the next press without a wait.
class _SheetRoute<T> extends RawDialogRoute<T> {
  _SheetRoute({
    required super.pageBuilder,
    super.barrierDismissible,
    super.barrierLabel,
    super.barrierColor,
    super.transitionDuration,
    super.transitionBuilder,
  });

  @override
  Duration get reverseTransitionDuration => Duration.zero;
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
///
/// A `fullHeightNarrow` sheet below `Layout.narrow` is held to the height
/// under the safe area, less a top gap, so it reads as a sheet pulled up over
/// the screen rather than a card that floats in the middle of it. A
/// `fullHeightWide` sheet at and above `Layout.narrow` is held to the height
/// the window leaves, less its margins.
class _Framed extends StatelessWidget {
  const _Framed(this.sheet);

  final Sheet sheet;

  /// The gap above a full-height sheet's top edge: enough that the sheet is
  /// seen to be over something, and that the swipe down has somewhere to go.
  static const double topGap = Space.s32;

  @override
  Widget build(BuildContext context) {
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final framed = ConstrainedBox(
      constraints: BoxConstraints(maxWidth: sheet.maxWidth),
      child: _Surface(narrow: narrow, child: sheet),
    );
    final full = narrow ? sheet.fullHeightNarrow : sheet.fullHeightWide;
    if (!full) return framed;
    return LayoutBuilder(
      builder: (context, box) {
        // The frame above is the screen less its safe area; a frame that has
        // no finite height (a sheet pumped outside a screen, as a test or the
        // gallery does) falls back to what it would have been.
        if (!box.maxHeight.isFinite) return framed;
        final height = narrow ? box.maxHeight - topGap : box.maxHeight;
        final sized = SizedBox(height: height, child: framed);
        if (!narrow) return sized;
        return _FramedHeight(height: height, child: sized);
      },
    );
  }
}

/// The height of the full-height sheet being drawn, for the handle that has to
/// measure a swipe against it. Null where there is no such sheet: the handle
/// is only drawn for one, so null means a sheet pumped outside its frame.
class _FramedHeight extends InheritedWidget {
  const _FramedHeight({required this.height, required super.child});

  final double height;

  static double? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<_FramedHeight>()?.height;

  @override
  bool updateShouldNotify(_FramedHeight old) => old.height != height;
}

/// The key of the drag handle a full-height sheet draws (§5, §9). A test finds
/// it, and a screen has no reason to.
const sheetHandleKey = ValueKey('sheet-handle');

/// The drag handle a full-height sheet draws above its title (§9).
///
/// A swipe down that starts here and passes a quarter of the sheet's height
/// closes it. It is the only drag that closes the sheet: a swipe anywhere else
/// scrolls the body, so a long ask cannot be lost by scrolling it. The Close
/// button is drawn whatever the swipe does, and so is the scrim behind it.
class _Handle extends StatefulWidget {
  const _Handle({this.height});

  /// The sheet's height, which a swipe is measured against.
  final double? height;

  @override
  State<_Handle> createState() => _HandleState();
}

class _HandleState extends State<_Handle> {
  /// How far down the swipe has travelled so far.
  double _dragged = 0;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return GestureDetector(
      key: sheetHandleKey,
      behavior: HitTestBehavior.opaque,
      onVerticalDragStart: (_) => _dragged = 0,
      onVerticalDragUpdate: (details) {
        final height = widget.height;
        _dragged += details.delta.dy;
        if (height == null || _dragged <= 0) return;
        if (_dragged > height / 4) {
          _dragged = 0;
          Navigator.of(context).maybePop();
        }
      },
      onVerticalDragEnd: (_) => _dragged = 0,
      onVerticalDragCancel: () => _dragged = 0,
      child: Padding(
        padding: const EdgeInsets.only(top: Space.s8, bottom: Space.s4),
        child: Center(
          child: SizedBox(
            width: Sizes.sheetHandleWidth,
            height: Sizes.sheetHandleHeight,
            child: DecoratedBox(
              decoration: BoxDecoration(
                color: e.faint,
                borderRadius: BorderRadius.circular(Radii.full),
              ),
            ),
          ),
        ),
      ),
    );
  }
}
