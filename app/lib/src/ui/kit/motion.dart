import 'package:flutter/widgets.dart';

import '../tokens.dart';

/// Fades [child] in when [on] changes (design-system.md §9): a status, a
/// number, or what a pane shows.
///
/// The first thing shown never fades, and neither does a change to or from
/// null, so nothing moves while a screen loads. It only fades in: what was
/// there is gone at once, so there are never two of anything, and nothing
/// waits to be pressed or read. It holds no controller until the first change.
class FadeOnChange extends StatefulWidget {
  const FadeOnChange({
    super.key,
    required this.on,
    required this.child,
    this.duration = Motion.fast,
  });

  /// What the child stands for. Compared with `==`.
  final Object? on;
  final Duration duration;
  final Widget child;

  @override
  State<FadeOnChange> createState() => _FadeOnChangeState();
}

class _FadeOnChangeState extends State<FadeOnChange>
    with SingleTickerProviderStateMixin {
  AnimationController? _shown;
  CurvedAnimation? _curve;

  @override
  void didUpdateWidget(FadeOnChange old) {
    super.didUpdateWidget(old);
    if (old.on == widget.on) return;
    final duration = Motion.of(context, widget.duration);
    if (old.on == null || widget.on == null || duration == Duration.zero) {
      _shown?.value = 1;
      return;
    }
    final shown = _shown ??= AnimationController(vsync: this);
    _curve ??= CurvedAnimation(parent: shown, curve: Motion.curve);
    shown
      ..duration = duration
      ..forward(from: 0);
  }

  @override
  void dispose() {
    _curve?.dispose();
    _shown?.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => FadeTransition(
    opacity: _curve ?? kAlwaysCompleteAnimation,
    alwaysIncludeSemantics: true,
    child: widget.child,
  );
}

/// Fades [child] in as it is first drawn: a popover or a menu opening. It
/// takes presses and the keyboard from the first frame.
class Appear extends StatefulWidget {
  const Appear({super.key, required this.child});

  final Widget child;

  @override
  State<Appear> createState() => _AppearState();
}

class _AppearState extends State<Appear> with SingleTickerProviderStateMixin {
  late final _shown = AnimationController(vsync: this, duration: Motion.fast);
  late final _curve = CurvedAnimation(parent: _shown, curve: Motion.curve);
  bool _started = false;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (_started) return;
    _started = true;
    if (Motion.of(context, Motion.fast) == Duration.zero) {
      _shown.value = 1;
    } else {
      _shown.forward();
    }
  }

  @override
  void dispose() {
    _curve.dispose();
    _shown.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => FadeTransition(
    opacity: _curve,
    alwaysIncludeSemantics: true,
    child: widget.child,
  );
}

/// A row that has just come to the end of a conversation: it fades in and
/// rises by [rise] over `Motion.base`. It takes its full size from the first
/// frame, so nothing around it moves.
class Arrive extends StatefulWidget {
  const Arrive({
    super.key,
    required this.child,
    this.rise = Space.s8,
    this.onDone,
  });
  final Widget child;
  final double rise;

  /// Told once it is at rest; at once under Reduce Motion.
  final VoidCallback? onDone;

  @override
  State<Arrive> createState() => _ArriveState();
}

class _ArriveState extends State<Arrive> with SingleTickerProviderStateMixin {
  late final AnimationController _shown = AnimationController(vsync: this);
  late final CurvedAnimation _curve = CurvedAnimation(
    parent: _shown,
    curve: Motion.curve,
  );
  bool _started = false;
  bool _done = false;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (_started) return;
    _started = true;
    final duration = Motion.of(context, Motion.base);
    if (duration == Duration.zero) {
      _shown.value = 1;
      _finish();
    } else {
      _shown
        ..duration = duration
        ..addStatusListener((status) {
          if (status == AnimationStatus.completed) _finish();
        })
        ..forward();
    }
  }

  void _finish() {
    if (_done) return;
    _done = true;
    final onDone = widget.onDone;
    if (onDone == null) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) onDone();
    });
  }

  @override
  void dispose() {
    _curve.dispose();
    _shown.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => FadeTransition(
    opacity: _curve,
    alwaysIncludeSemantics: true,
    child: AnimatedBuilder(
      animation: _curve,
      builder: (context, child) => Transform.translate(
        offset: Offset(0, widget.rise * (1 - _curve.value)),
        child: child,
      ),
      child: widget.child,
    ),
  );
}

/// What a disclosure holds: it opens and closes by size and opacity at
/// [Motion.base] (design-system.md §9).
///
/// Closed and at rest it builds nothing. Drawn already open it does not
/// animate, and it holds no controller until it is first toggled. While it
/// closes, what it holds takes no press and no focus.
class Disclose extends StatefulWidget {
  const Disclose({super.key, required this.open, required this.child});

  final bool open;
  final Widget child;

  @override
  State<Disclose> createState() => _DiscloseState();
}

class _DiscloseState extends State<Disclose>
    with SingleTickerProviderStateMixin {
  AnimationController? _shown;
  CurvedAnimation? _curve;

  @override
  void didUpdateWidget(Disclose old) {
    super.didUpdateWidget(old);
    if (old.open == widget.open) return;
    final duration = Motion.of(context, Motion.base);
    if (duration == Duration.zero) {
      _shown?.value = widget.open ? 1 : 0;
      return;
    }
    final shown = _shown ??=
        AnimationController(vsync: this, value: old.open ? 1 : 0)
          // Closed, what it held leaves the tree.
          ..addStatusListener((status) {
            if (status == AnimationStatus.dismissed) setState(() {});
          });
    _curve ??= CurvedAnimation(parent: shown, curve: Motion.curve);
    shown.duration = duration;
    widget.open ? shown.forward() : shown.reverse();
  }

  @override
  void dispose() {
    _curve?.dispose();
    _shown?.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final closing = !widget.open && (_shown?.isAnimating ?? false);
    if (!widget.open && !closing) return const SizedBox.shrink();
    final curve = _curve ?? kAlwaysCompleteAnimation;
    return IgnorePointer(
      ignoring: closing,
      child: ExcludeFocus(
        excluding: closing,
        child: SizeTransition(
          sizeFactor: curve,
          alignment: Alignment.topCenter,
          child: FadeTransition(
            opacity: curve,
            alwaysIncludeSemantics: true,
            child: SizedBox(width: double.infinity, child: widget.child),
          ),
        ),
      ),
    );
  }
}
