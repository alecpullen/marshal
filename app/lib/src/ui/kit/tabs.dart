import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'press.dart';
import 'tip.dart';

/// One tab: its name and, optionally, a count beside it.
///
/// A tab that is not yet built is [enabled] `false`: it is drawn muted, its
/// tap does nothing, and its [tip] says why, so a view that is coming is not
/// offered as a view that works.
@immutable
class TabItem {
  const TabItem(this.label, {this.count, this.enabled = true, this.tip});

  final String label;
  final int? count;
  final bool enabled;

  /// What the tab is, on hover or when it is held: what a current or another
  /// view holds, or why an unavailable one is not to be had.
  final String? tip;
}

/// Underlined text tabs (design-system.md §5): views of one object, never
/// navigation between objects. The current tab is underlined in `accent`.
///
/// Tabs that do not fit wrap onto another line rather than scroll sideways
/// (§4: nothing scrolls sideways). [oneLine] is for tabs that share their line
/// with a control: they are closer, and where that is not enough they are
/// drawn smaller, whole, rather than wrapped or cut.
///
/// With a tab focused, the left and right arrows go to the one beside it.
class Tabs extends StatelessWidget {
  const Tabs({
    super.key,
    required this.tabs,
    required this.index,
    required this.onChanged,
    this.spread = false,
    this.oneLine = false,
  });

  /// Keeps the tabs on one line.
  final bool oneLine;

  /// Spaces the tabs across the whole width, closer at least than usual, so a
  /// phone's five stay on one row.
  final bool spread;

  final List<TabItem> tabs;
  final int index;
  final ValueChanged<int> onChanged;

  /// The underline's thickness.
  static const double underline = Space.s2;

  /// Goes [step] tabs on from the current one, past any that is not built.
  /// False when there is none that way.
  bool _step(int step) {
    for (var i = index + step; i >= 0 && i < tabs.length; i += step) {
      if (!tabs[i].enabled) continue;
      onChanged(i);
      return true;
    }
    return false;
  }

  KeyEventResult _onKey(FocusNode node, KeyEvent event) {
    if (event is KeyUpEvent) return KeyEventResult.ignored;
    final step = switch (event.logicalKey) {
      LogicalKeyboardKey.arrowLeft => -1,
      LogicalKeyboardKey.arrowRight => 1,
      _ => 0,
    };
    if (step == 0) return KeyEventResult.ignored;
    final focused = FocusManager.instance.primaryFocus;
    if (_step(step)) {
      // The tabs are focus stops side by side, so the next stop is the tab.
      if (step > 0) {
        focused?.nextFocus();
      } else {
        focused?.previousFocus();
      }
    }
    return KeyEventResult.handled;
  }

  @override
  Widget build(BuildContext context) {
    return Focus(
      canRequestFocus: false,
      skipTraversal: true,
      onKeyEvent: _onKey,
      child: _line(context),
    );
  }

  Widget _line(BuildContext context) {
    final children = _children(context);
    if (!oneLine) {
      return Wrap(
        spacing: spread ? Space.s8 : Space.s16,
        alignment: spread ? WrapAlignment.spaceBetween : WrapAlignment.start,
        children: children,
      );
    }
    Widget row(double width) => FittedBox(
      fit: BoxFit.scaleDown,
      alignment: Alignment.centerLeft,
      child: ConstrainedBox(
        constraints: BoxConstraints(minWidth: width),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          mainAxisAlignment: spread
              ? MainAxisAlignment.spaceBetween
              : MainAxisAlignment.start,
          spacing: spread ? Space.s8 : Space.s12,
          children: children,
        ),
      ),
    );
    if (!spread) return row(0);
    return LayoutBuilder(
      builder: (context, constraints) => row(constraints.maxWidth),
    );
  }

  /// How wide [labels] are drawn on one line, for a caller that chooses
  /// between them and something shorter.
  static double widthOf(BuildContext context, List<String> labels) {
    final style = Ember.of(context).bodyStrong;
    final scaler = MediaQuery.textScalerOf(context);
    var width = Space.s12 * (labels.length - 1);
    for (final label in labels) {
      final painter = TextPainter(
        text: TextSpan(text: label, style: style),
        textDirection: Directionality.of(context),
        textScaler: scaler,
      )..layout();
      width += painter.width;
      painter.dispose();
    }
    return width;
  }

  List<Widget> _children(BuildContext context) {
    final e = Ember.of(context);
    return [
      for (var i = 0; i < tabs.length; i++)
        if (!tabs[i].enabled)
          Tip(
            message: tabs[i].tip ?? '${tabs[i].label} is not built yet',
            onTapOwned: false,
            child: Container(
              padding: const EdgeInsets.only(top: Space.s8, bottom: Space.s6),
              child: Row(
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(tabs[i].label, style: e.body.tint(e.faint)),
                  if (tabs[i].count != null) ...[
                    const SizedBox(width: Space.s6),
                    Text('${tabs[i].count}', style: e.monoSmall.tint(e.faint)),
                  ],
                ],
              ),
            ),
          )
        else
          _tipped(
            tabs[i],
            Press(
              onTap: () => onChanged(i),
              selected: i == index,
              radius: Radii.bar,
              builder: (context, state) {
                final current = i == index;
                final count = tabs[i].count;
                return AnimatedContainer(
                  duration: Motion.of(context, Motion.fast),
                  curve: Motion.curve,
                  padding: const EdgeInsets.only(
                    top: Space.s8,
                    bottom: Space.s6,
                  ),
                  decoration: BoxDecoration(
                    border: Border(
                      bottom: BorderSide(
                        color: current ? e.accent : e.none,
                        width: underline,
                      ),
                    ),
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      // A label wider than the whole line wraps within it.
                      Flexible(
                        child: Text(
                          tabs[i].label,
                          style: current
                              ? e.bodyStrong
                              : e.body.tint(state.hovered ? e.fg : e.muted),
                        ),
                      ),
                      if (count != null) ...[
                        const SizedBox(width: Space.s6),
                        Text('$count', style: e.monoSmall.tint(e.muted)),
                      ],
                    ],
                  ),
                );
              },
            ),
          ),
    ];
  }

  static Widget _tipped(TabItem tab, Widget child) {
    final tip = tab.tip;
    return tip == null ? child : Tip(message: tip, child: child);
  }
}
