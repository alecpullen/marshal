import 'package:flutter/widgets.dart';

/// The phone's pages: the one on screen, over the others the tabs' stacks hold,
/// each kept mounted so its scroll position and typed text are there when the
/// person comes back to it (Studio redesign D15).
class PhoneStage extends StatefulWidget {
  const PhoneStage({
    super.key,
    required this.current,
    required this.live,
    required this.child,
  });

  /// The page on screen.
  final Object current;

  /// Every page the tabs still hold. A page no longer here is dropped.
  final Set<Object> live;

  /// The current page's content.
  final Widget child;

  @override
  State<PhoneStage> createState() => _PhoneStageState();
}

class _PhoneStageState extends State<PhoneStage> {
  final _pages = <Object, Widget>{};

  @override
  Widget build(BuildContext context) {
    _pages[widget.current] = widget.child;
    _pages.removeWhere(
      (page, _) => page != widget.current && !widget.live.contains(page),
    );
    return Stack(
      fit: StackFit.expand,
      children: [
        for (final entry in _pages.entries)
          KeyedSubtree(
            key: ValueKey<Object>(entry.key),
            child: Offstage(
              offstage: entry.key != widget.current,
              child: TickerMode(
                enabled: entry.key == widget.current,
                child: ExcludeFocus(
                  excluding: entry.key != widget.current,
                  child: entry.value,
                ),
              ),
            ),
          ),
      ],
    );
  }
}
