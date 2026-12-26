import 'dart:async';

import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'motion.dart';
import 'hairline.dart';
import 'press.dart';
import 'sheet.dart';
import 'vocabulary.dart';

/// One choice in a [Menu]: its name and one line saying what it does.
///
/// With no [onSelect] the choice is disabled: its name is muted, and
/// [explanation] says why, so it is never only grey (§7). [selected] marks
/// the value in use with a check, never by colour alone.
@immutable
class MenuChoice {
  const MenuChoice(
    this.name,
    this.explanation, {
    required this.onSelect,
    this.selected = false,
  }) : place = false;

  /// A choice that opens another page rather than picking a value: drawn in
  /// `accent`, under a line that parts it from the choices before it. It never
  /// carries the check.
  const MenuChoice.place(this.name, {required this.onSelect})
    : explanation = '',
      selected = false,
      place = true;

  final String name;
  final String explanation;
  final VoidCallback? onSelect;

  /// Whether this is the value in use now.
  final bool selected;

  /// Whether this choice opens another page ([MenuChoice.place]).
  final bool place;
}

/// A popover of choices (design-system.md §5). Each item is a name and one
/// line of explanation. It opens under its anchor and closes on a choice,
/// on Escape, or on a click outside it.
///
/// [anchor] draws the control that opens it — an `IconBtn` caret or a
/// `Btn` — given the callback that opens and closes the menu. [footer] is one
/// quiet line under the choices, for what a change will do rather than a
/// choice the menu offers.
class Menu extends StatefulWidget {
  const Menu({
    super.key,
    required this.choices,
    required this.anchor,
    this.icon = false,
    this.footer,
    this.wide = false,
    this.alignEnd = false,
    this.sheetTitle,
  });

  final List<MenuChoice> choices;
  final Widget Function(BuildContext context, VoidCallback toggle) anchor;
  final String? footer;

  /// Whether [anchor] draws an icon button, so a bar keeps the menu beside its
  /// title as it does an `IconBtn`.
  final bool icon;

  /// Whether the popover takes [Layout.menuWide], for explanations that read
  /// as one line.
  final bool wide;

  /// Whether the popover's right edge meets its anchor's, for an anchor at
  /// the end of a bar. Otherwise the left edges meet.
  final bool alignEnd;

  /// Below `Layout.narrow`, opens the choices in a `Sheet` under this title
  /// instead of a popover: for a pick whose explanations a person compares,
  /// such as who runs a piece of work. Null keeps the popover at every width.
  final String? sheetTitle;

  /// The popover's width, which its explanations wrap within.
  static const double width = Layout.sidebar;

  @override
  State<Menu> createState() => _MenuState();
}

class _MenuState extends State<Menu> {
  final _controller = MenuController();

  /// The gap a popover of [width] keeps to the left and right edges of a window
  /// [window] wide: `Space.s8`, or half of what is left when there is less.
  static double _edge(double window, double width) {
    final room = (window - width) / 2;
    if (room <= 0) return 0;
    return room < Space.s8 ? room : Space.s8;
  }

  /// The open popover's focus, so the keyboard reaches its choices and
  /// Escape reaches the popover rather than whatever opened it.
  final _panel = FocusScopeNode(debugLabel: 'Menu');

  void _toggle() {
    final title = widget.sheetTitle;
    if (title != null && MediaQuery.sizeOf(context).width < Layout.narrow) {
      unawaited(_sheet(title));
      return;
    }
    _controller.isOpen ? _controller.close() : _controller.open();
  }

  Future<void> _sheet(String title) => Sheet.show<void>(
    context,
    Sheet(
      title: title,
      child: Builder(
        builder: (context) => Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final (i, choice) in widget.choices.indexed) ...[
              if (i > 0) const Hairline(),
              _Item(
                choice,
                onSelect: choice.onSelect == null
                    ? null
                    : () {
                        Navigator.of(context).pop();
                        choice.onSelect!();
                      },
              ),
            ],
            if ((widget.footer ?? '').trim().isNotEmpty)
              Padding(
                padding: const EdgeInsets.all(Space.s8),
                child: Builder(
                  builder: (context) {
                    final e = Ember.of(context);
                    return Text(widget.footer!, style: e.small.tint(e.muted));
                  },
                ),
              ),
          ],
        ),
      ),
    ),
  );

  @override
  void dispose() {
    _panel.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return RawMenuAnchor(
      controller: _controller,
      consumeOutsideTaps: true,
      onOpen: () => WidgetsBinding.instance.addPostFrameCallback(
        (_) => _panel.requestFocus(),
      ),
      overlayBuilder: (context, info) {
        final e = Ember.of(context);
        final below = info.anchorRect.bottomLeft + const Offset(0, Space.s4);
        final width = widget.wide ? Layout.menuWide : Menu.width;
        final edge = _edge(info.overlaySize.width, width);
        final upper = (info.overlaySize.width - width - edge).clamp(
          0.0,
          double.infinity,
        );
        final left =
            (widget.alignEnd ? info.anchorRect.right - width : below.dx).clamp(
              edge,
              upper,
            );
        // A menu whose anchor sits in the lower half of the window grows
        // upward: a popover drawn below a composer at the foot of the screen
        // would fall past the bottom edge, where no choice can be reached.
        final above = below.dy > info.overlaySize.height / 2;
        final room = above
            ? info.anchorRect.top - Space.s4
            : info.overlaySize.height - below.dy;
        // A long list scrolls within the menu rather than running off the
        // screen: the choices take what room the anchor leaves it.
        final maxHeight = room.clamp(0.0, info.overlaySize.height);
        return Positioned(
          left: left,
          top: above ? null : below.dy,
          bottom: above
              ? (info.overlaySize.height - info.anchorRect.top + Space.s4)
                    .clamp(0.0, info.overlaySize.height)
              : null,
          width: width,
          child: ConstrainedBox(
            constraints: BoxConstraints(maxHeight: maxHeight),
            child: TapRegion(
              groupId: info.tapRegionGroupId,
              // The anchor's own region closes only submenus on an outside
              // tap; the popover closes itself.
              onTapOutside: (_) => _controller.close(),
              child: Shortcuts(
                shortcuts: const {
                  SingleActivator(LogicalKeyboardKey.escape): DismissIntent(),
                },
                child: Actions(
                  actions: {
                    DismissIntent: CallbackAction<DismissIntent>(
                      onInvoke: (_) {
                        _controller.close();
                        return null;
                      },
                    ),
                  },
                  child: FocusScope(
                    node: _panel,
                    child: Appear(
                      child: DecoratedBox(
                        decoration: BoxDecoration(
                          color: e.bg,
                          border: Border.all(
                            color: e.border,
                            width: Sizes.border,
                          ),
                          borderRadius: BorderRadius.circular(Radii.panel),
                        ),
                        child: Padding(
                          padding: const EdgeInsets.all(Space.s4),
                          child: Column(
                            mainAxisSize: MainAxisSize.min,
                            crossAxisAlignment: CrossAxisAlignment.stretch,
                            children: [
                              Flexible(
                                child: RawScrollbar(
                                  child: SingleChildScrollView(
                                    child: Column(
                                      mainAxisSize: MainAxisSize.min,
                                      crossAxisAlignment:
                                          CrossAxisAlignment.stretch,
                                      children: [
                                        for (final (i, choice)
                                            in widget.choices.indexed) ...[
                                          if (i > 0 && choice.place) ...[
                                            const SizedBox(height: Space.s4),
                                            const Hairline(),
                                            const SizedBox(height: Space.s4),
                                          ],
                                          _Item(
                                            choice,
                                            onSelect: choice.onSelect == null
                                                ? null
                                                : () {
                                                    _controller.close();
                                                    choice.onSelect!();
                                                  },
                                          ),
                                        ],
                                      ],
                                    ),
                                  ),
                                ),
                              ),
                              if ((widget.footer ?? '').trim().isNotEmpty)
                                Padding(
                                  padding: const EdgeInsets.fromLTRB(
                                    Space.s8,
                                    Space.s6,
                                    Space.s8,
                                    Space.s4,
                                  ),
                                  child: Text(
                                    widget.footer!,
                                    style: e.small.tint(e.muted),
                                  ),
                                ),
                            ],
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
        );
      },
      builder: (context, controller, child) => widget.anchor(context, _toggle),
    );
  }
}

class _Item extends StatelessWidget {
  const _Item(this.choice, {required this.onSelect});

  final MenuChoice choice;
  final VoidCallback? onSelect;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Press(
      onTap: onSelect,
      ringInside: true,
      builder: (context, state) => Container(
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s8,
          vertical: Space.s6,
        ),
        decoration: BoxDecoration(
          color: state.hovered ? e.hover : null,
          borderRadius: BorderRadius.circular(Radii.control),
        ),
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    choice.name,
                    style: onSelect == null
                        ? e.body.tint(e.muted)
                        : choice.place
                        ? e.body.tint(e.accent)
                        : e.body,
                  ),
                  if (choice.explanation.isNotEmpty)
                    Text(choice.explanation, style: e.small.tint(e.muted)),
                ],
              ),
            ),
            if (choice.selected) ...[
              const SizedBox(width: Space.s8),
              Icon(Glyphs.checkmark, size: Sizes.iconRow, color: e.accent),
            ],
          ],
        ),
      ),
    );
  }
}
