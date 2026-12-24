import 'dart:math' as math;

import 'package:flutter/rendering.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'btn.dart';
import 'dot.dart';
import 'hairline.dart';
import 'icon_btn.dart';
import 'menu.dart';
import 'new_button.dart';
import 'meter.dart';
import 'press.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';
import 'page_bar.dart';

/// The plan usage the bar's indicator draws (the unified usage-tracking plan,
/// design-system.md §10).
///
/// It is the kit's own shape rather than the model's, so the kit never imports
/// `model/`: the caller maps the fullest window across the hosts in scope onto
/// it. `fraction` is that window's used share and `fault` is true when it is
/// limited or at 90% or more; tapping it calls [onTap].
@immutable
class TelemetryUsage {
  const TelemetryUsage({
    required this.fraction,
    required this.onTap,
    this.fault = false,
    this.anchor,
  });

  final double fraction;
  final bool fault;
  final VoidCallback onTap;

  /// Wraps the drawn indicator, so a popover anchors to the indicator itself
  /// and opens under it, rather than under the whole bar. Null draws it bare.
  final Widget Function(Widget indicator)? anchor;
}

/// A compact host status chip a page puts in the top bar's `extras`.
class HostChip extends StatelessWidget {
  const HostChip({
    super.key,
    required this.label,
    required this.status,
    required this.tooltip,
    this.onTap,
  });

  final String label;
  final Status status;
  final String tooltip;
  final VoidCallback? onTap;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Tip(
      message: tooltip,
      // Hidden when the room cannot hold the chip, as the running pill is: the
      // bar's extras give way rather than squeezing a chip past its dot.
      child: _ShrinkToWidth(
        child: Surface(
          level: SurfaceLevel.card,
          tone: SurfaceTone.plain,
          radius: Radii.full,
          padding: const EdgeInsets.symmetric(
            horizontal: Space.s8,
            vertical: Space.s4,
          ),
          onTap: onTap,
          child: Row(
            mainAxisSize: MainAxisSize.min,
            children: [
              Dot(status, tooltip: tooltip),
              const SizedBox(width: Space.s4),
              Flexible(
                child: Text(
                  label,
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: e.monoSmall,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }
}

/// The Studio's 48px top bar, above every page (design-system.md §4, §5): the
/// page's title, optional subtitle, flexible extras and fixed facts, and at most
/// one primary action first among its actions. The shell adds its own chrome —
/// leading, search and status — on the same bar.
///
/// Wide, it is one row; compact it is two, the first `Sizes.touch` tall with
/// the title and the shell's chrome, the second a `Wrap` of the page's subtitle,
/// extras, facts and actions.
class TopBar extends StatelessWidget {
  const TopBar({
    super.key,
    required this.title,
    this.subtitle,
    this.extras = const [],
    this.facts = const [],
    this.actions = const [],
    this.usage,
    this.leading,
    this.search,
    this.status,
    this.compact = false,
  });

  final String title;
  final String? subtitle;

  /// Flexible page facts: the running pill, host chips.
  final List<Widget> extras;

  /// Fixed page facts: the spend meter, the filter menu.
  final List<Widget> facts;

  /// At most one primary `Btn`, and it comes first.
  final List<Widget> actions;

  /// The plan usage indicator beside the spend meter (usage UI design §2.6).
  /// Null draws none: a host with no reader has no indicator at all.
  final TelemetryUsage? usage;

  /// The shell's chrome: the drawer toggle on the compact bar.
  final Widget? leading;

  /// The shell's chrome: the search field (wide) or its icon (compact).
  final Widget? search;

  /// The shell's chrome: the usage indicator (wide), Needs you (compact).
  final Widget? status;

  final bool compact;

  @override
  Widget build(BuildContext context) {
    assert(() {
      final primaries = [
        for (final (i, a) in actions.indexed)
          if (a is Btn && a.primary) i,
      ];
      return primaries.isEmpty || (primaries.length == 1 && primaries[0] == 0);
    }(), 'TopBar: at most one primary action, and it comes first');

    final e = Ember.of(context);
    return LayoutBuilder(
      builder: (context, constraints) {
        final textScaler = MediaQuery.textScalerOf(context);
        // Measured in the text's own units: at twice the size the bar needs
        // twice the width for the same layout, so the usage meter drops out
        // (usage UI design §2.6, as the telemetry bar did).
        final wideEnough =
            constraints.maxWidth >= Layout.narrow * textScaler.scale(1);
        final shownUsage = wideEnough ? usage : null;
        // At enlarged text a compact bar that narrow in text units gives its
        // page facts way so the screen's content keeps its room
        // (design-system.md §4, §11): the title and the shell's chrome stay
        // and the actions keep their row.
        final giveWay = !wideEnough && textScaler.scale(1) > 1;
        if (compact) return _compact(e, shownUsage, giveWay: giveWay);
        return Surface.flush(
          level: SurfaceLevel.surface,
          bordered: false,
          radius: Radii.bar,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              ConstrainedBox(
                constraints: const BoxConstraints(
                  minHeight: Layout.topBar - Sizes.border,
                ),
                child: Padding(
                  padding: const EdgeInsets.symmetric(horizontal: Space.s16),
                  child: _wide(e, shownUsage),
                ),
              ),
              const Hairline(),
            ],
          ),
        );
      },
    );
  }

  /// The wide row: the page's header takes the room the rest leaves, as an
  /// `Expanded` would. When the row cannot hold everything — the window is a
  /// little wider than `Layout.narrow` with the panel open, or the text is
  /// scaled up — the shell's search, then the actions, then the facts and
  /// then the usage indicator give way in that order, each laid out at its
  /// own width but drawn not at all, so the title stays and no row overflows.
  /// The header's own extras give way inside it first (`_SequentialHeader`).
  Widget _wide(Ember e, TelemetryUsage? usage) {
    final children = <Widget>[];
    if (leading != null) children.add(leading!);
    final header = children.length;
    children.add(
      _SequentialHeader(
        hasSubtitle: subtitle != null,
        hasExtras: extras.isNotEmpty,
        children: [
          Text(
            title,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.strong,
          ),
          if (subtitle != null)
            Text(
              subtitle!,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: e.monoSmall.tint(e.muted),
            ),
          if (extras.isNotEmpty) _ExtrasStrip(children: extras),
        ],
      ),
    );
    final searchIndex = search == null ? -1 : children.length;
    if (search != null) children.add(search!);
    if (status != null) children.add(status!);
    final factStart = children.length;
    children.addAll(facts);
    final usageIndex = usage == null ? -1 : children.length;
    if (usage != null) children.add(_UsageIndicator(usage));
    final actionStart = children.length;
    children.addAll(actions);
    return _WideRow(
      headerIndex: header,
      hideOrder: [
        if (searchIndex >= 0) searchIndex,
        for (var i = actionStart; i < children.length; i++) i,
        for (var i = factStart; i < factStart + facts.length; i++) i,
        if (usageIndex >= 0) usageIndex,
      ],
      children: children,
    );
  }

  /// Below `Layout.narrow`: the first row is the title and the shell's chrome,
  /// the second the page's subtitle, extras, facts and actions when any. At
  /// enlarged text that is too narrow in text units (`giveWay`) the second row
  /// keeps only the actions.
  Widget _compact(Ember e, TelemetryUsage? usage, {bool giveWay = false}) {
    // New always sits beside the title, at its far end.
    final beside = actions.whereType<NewButton>().toList();
    final rest = [
      for (final action in actions)
        if (!beside.contains(action)) action,
    ];
    // Icons alone sit there too, left of New: a row of their own holding one
    // `+` or `⋯` is a control wrapped for nothing. Without New they stay under
    // a title whose page has more to say on that row.
    final said =
        subtitle != null ||
        extras.isNotEmpty ||
        facts.isNotEmpty ||
        usage != null;
    final inline =
        (beside.isNotEmpty || !said) &&
        rest.every(
          (action) => action is IconBtn || (action is Menu && action.icon),
        );
    final left = inline ? const <Widget>[] : rest;
    final second = giveWay ? left.isNotEmpty : said || left.isNotEmpty;
    return Surface.flush(
      level: SurfaceLevel.surface,
      bordered: false,
      radius: Radii.bar,
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          SizedBox(
            height: Sizes.touch,
            child: Padding(
              padding: const EdgeInsets.symmetric(horizontal: Space.s8),
              child: Row(
                children: [
                  if (leading != null) ...[
                    leading!,
                    const SizedBox(width: Space.s6),
                  ],
                  Expanded(
                    child: Text(
                      title,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: e.bodyStrong,
                    ),
                  ),
                  if (search != null) ...[
                    const SizedBox(width: Space.s6),
                    search!,
                  ],
                  if (status != null) ...[
                    const SizedBox(width: Space.s6),
                    status!,
                  ],
                  if (inline) ...rest,
                  ...beside,
                ],
              ),
            ),
          ),
          if (second)
            Align(
              alignment: AlignmentDirectional.centerStart,
              child: Padding(
                padding: const EdgeInsets.fromLTRB(
                  Layout.pageSide,
                  0,
                  Layout.pageSide,
                  Space.s8,
                ),
                child: Wrap(
                  spacing: Space.s8,
                  runSpacing: Space.s8,
                  crossAxisAlignment: WrapCrossAlignment.center,
                  children: [
                    if (subtitle != null && !giveWay)
                      Text(
                        subtitle!,
                        maxLines: 2,
                        overflow: TextOverflow.ellipsis,
                        style: e.monoSmall.tint(e.muted),
                      ),
                    if (!giveWay) ...extras,
                    if (!giveWay) ...facts,
                    if (usage != null && !giveWay) _UsageIndicator(usage),
                    if (!inline) ...rest,
                  ],
                ),
              ),
            ),
          const Hairline(),
        ],
      ),
    );
  }
}

/// Takes what a page puts in the shell's bar. On a phone it answers the page's
/// own [TopBar]; on a wide window the shell draws the one bar, and what comes
/// back draws nothing where the page stands.
typedef TopBarBuilder = Widget Function({
  required String title,
  String? parentLabel,
  VoidCallback? onParent,
  PageViews? views,
  String? subtitle,
  List<Widget> extras,
  List<Widget> facts,
  List<Widget> actions,
  TelemetryUsage? usage,
});

/// Carries the shell's bar to every page (design-system.md §5): the shell
/// provides it, and a page calls [bar] instead of drawing a heading of its own.
class TopBarScope extends InheritedWidget {
  const TopBarScope({super.key, required this.bar, required super.child});

  final TopBarBuilder bar;

  static TopBarScope? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<TopBarScope>();

  static TopBarScope of(BuildContext context) {
    final scope = maybeOf(context);
    assert(scope != null, 'TopBarScope.of: no TopBarScope above this widget');
    return scope!;
  }

  @override
  bool updateShouldNotify(TopBarScope oldWidget) => true;
}

/// The spend fact a page puts in the bar's `facts`: a meter when the cap is
/// known, a label otherwise.
class SpendMeter extends StatelessWidget {
  const SpendMeter({super.key, this.label, this.fraction, this.tooltip});

  final String? label;
  final double? fraction;
  final String? tooltip;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final share = fraction;
    if (share == null) {
      final text = Text(label ?? '', style: e.monoSmall.tint(e.muted));
      return tooltip == null ? text : Tip(message: tooltip!, child: text);
    }
    return SizedBox(
      width: MediaQuery.textScalerOf(context)
          .scale(Space.s32 + Space.s32 + Space.s32 + Space.s32),
      child: Meter(
        label: '',
        value: label ?? '${(share.clamp(0.0, 1.0) * 100).round()}%',
        fraction: share,
        tooltip: tooltip,
      ),
    );
  }
}

/// The plan usage indicator: one `Meter` inside the bar, as the spend meter
/// is. Its label is `⚡`, its value the percentage, and a fault is drawn in
/// `err`. Tapping it opens the usage popover.
class _UsageIndicator extends StatelessWidget {
  const _UsageIndicator(this.usage);

  final TelemetryUsage usage;

  @override
  Widget build(BuildContext context) {
    final share = usage.fraction.clamp(0.0, 1.0);
    final value = '${(share * 100).round()}%';
    final tooltip =
        'Plan usage: $value${usage.fault ? ', near the limit' : ''}';
    final meter = usage.fault
        ? Meter.fault(
            label: '⚡',
            value: value,
            fraction: share,
            tooltip: tooltip,
          )
        : Meter(label: '⚡', value: value, fraction: share, tooltip: tooltip);
    final indicator = SizedBox(
      width: MediaQuery.textScalerOf(context).scale(Space.s32 * 4),
      child: Press(
        onTap: usage.onTap,
        semanticLabel: tooltip,
        builder: (context, state) => meter,
      ),
    );
    return usage.anchor?.call(indicator) ?? indicator;
  }
}

/// The running fact a page puts in the bar's `extras`: how many workers are
/// busy, hidden when the room is too tight to hold the words.
class RunningPill extends StatelessWidget {
  const RunningPill({super.key, required this.count});

  final int count;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final label = '$count running';
    final style = e.monoSmall.tint(e.active);
    return _ShrinkToWidth(
      child: Surface(
        level: SurfaceLevel.card,
        tone: SurfaceTone.active,
        radius: Radii.full,
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s8,
          vertical: Space.s4,
        ),
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Dot(Status.running, tooltip: label),
            const SizedBox(width: Space.s4),
            Text(label, maxLines: 1, style: style),
          ],
        ),
      ),
    );
  }
}

/// Draws its child at its own width, or not at all when the room is narrower
/// than the child's intrinsic width — so the row it sits in never overflows.
///
/// A render object rather than a `LayoutBuilder`, because the bar's extras are
/// laid out at their intrinsic widths.
class _ShrinkToWidth extends SingleChildRenderObjectWidget {
  const _ShrinkToWidth({required super.child});

  @override
  RenderObject createRenderObject(BuildContext context) =>
      _RenderShrinkToWidth();
}

class _RenderShrinkToWidth extends RenderProxyBox {
  /// Whether the room here was too narrow to hold the child: it is laid out
  /// at its own width but draws nothing, so the row never overflows.
  bool _hidden = false;

  @override
  double computeMinIntrinsicWidth(double height) =>
      child?.getMaxIntrinsicWidth(height) ?? 0;

  @override
  double computeMaxIntrinsicWidth(double height) =>
      child?.getMaxIntrinsicWidth(height) ?? 0;

  @override
  void performLayout() {
    final child = this.child;
    if (child == null) {
      size = constraints.constrain(Size.zero);
      return;
    }
    final needed = child.getMaxIntrinsicWidth(double.infinity);
    if (constraints.maxWidth < needed) {
      _hidden = true;
      child.layout(
        BoxConstraints(maxWidth: needed, maxHeight: constraints.maxHeight),
        parentUsesSize: true,
      );
      size = constraints.constrain(Size.zero);
      return;
    }
    _hidden = false;
    child.layout(constraints, parentUsesSize: true);
    size = child.size;
  }

  @override
  void paint(PaintingContext context, Offset offset) {
    if (_hidden) return;
    super.paint(context, offset);
  }

  @override
  void visitChildrenForSemantics(RenderObjectVisitor visitor) {
    if (_hidden) return;
    super.visitChildrenForSemantics(visitor);
  }
}

class _HeaderParentData extends ContainerBoxParentData<RenderBox> {}

/// Lays out title, optional subtitle and optional extras sequentially so
/// earlier labels take only their intrinsic width and leave full room for the
/// extras unless space is genuinely constrained.
class _SequentialHeader extends MultiChildRenderObjectWidget {
  const _SequentialHeader({
    required this.hasSubtitle,
    required this.hasExtras,
    required super.children,
  });

  final bool hasSubtitle;
  final bool hasExtras;

  @override
  RenderObject createRenderObject(BuildContext context) =>
      _RenderSequentialHeader(hasSubtitle: hasSubtitle, hasExtras: hasExtras);

  @override
  void updateRenderObject(
    BuildContext context,
    _RenderSequentialHeader renderObject,
  ) {
    renderObject
      ..hasSubtitle = hasSubtitle
      ..hasExtras = hasExtras;
  }
}

class _RenderSequentialHeader extends RenderBox
    with
        ContainerRenderObjectMixin<RenderBox, _HeaderParentData>,
        RenderBoxContainerDefaultsMixin<RenderBox, _HeaderParentData> {
  _RenderSequentialHeader({
    required bool hasSubtitle,
    required bool hasExtras,
  }) // Dart has no private named parameter.
    // ignore: prefer_initializing_formals
    : _hasSubtitle = hasSubtitle,
       // ignore: prefer_initializing_formals
       _hasExtras = hasExtras;

  bool _hasSubtitle;
  bool get hasSubtitle => _hasSubtitle;
  set hasSubtitle(bool value) {
    if (_hasSubtitle == value) return;
    _hasSubtitle = value;
    markNeedsLayout();
  }

  bool _hasExtras;
  bool get hasExtras => _hasExtras;
  set hasExtras(bool value) {
    if (_hasExtras == value) return;
    _hasExtras = value;
    markNeedsLayout();
  }

  @override
  void setupParentData(RenderBox child) {
    if (child.parentData is! _HeaderParentData) {
      child.parentData = _HeaderParentData();
    }
  }

  @override
  void performLayout() {
    final maxW = constraints.maxWidth;
    var x = 0.0;
    var maxH = 0.0;
    final positioned = <RenderBox>[];
    final xs = <double>[];

    final extrasIndex = (_hasSubtitle ? 1 : 0) + 1;
    var index = 0;
    var child = firstChild;
    while (child != null) {
      final isExtras = _hasExtras && index == extrasIndex;
      final gap = index == 0 ? 0.0 : (isExtras ? Space.s16 : Space.s8);
      final avail = math.max(0.0, maxW - x - gap);
      child.layout(BoxConstraints(maxWidth: avail), parentUsesSize: true);
      if (child.size.width > 0) {
        final startX = x + (index == 0 ? 0.0 : gap);
        positioned.add(child);
        xs.add(startX);
        x = startX + child.size.width;
        maxH = math.max(maxH, child.size.height);
      } else {
        positioned.add(child);
        xs.add(x);
      }
      child = childAfter(child);
      index++;
    }

    for (var i = 0; i < positioned.length; i++) {
      final c = positioned[i];
      final pd = c.parentData! as _HeaderParentData;
      pd.offset = Offset(xs[i], (maxH - c.size.height) / 2);
    }

    size = constraints.constrain(Size(x, maxH));
  }

  @override
  void paint(PaintingContext context, Offset offset) =>
      defaultPaint(context, offset);

  @override
  bool hitTestChildren(BoxHitTestResult result, {required Offset position}) =>
      defaultHitTestChildren(result, position: position);
}

/// Lays out the extras at their full natural width whenever they fit, and
/// water-fills remaining space only when constrained.
class _ExtrasStrip extends MultiChildRenderObjectWidget {
  const _ExtrasStrip({required super.children});

  @override
  RenderObject createRenderObject(BuildContext context) => _RenderExtrasStrip();
}

class _RenderExtrasStrip extends RenderBox
    with
        ContainerRenderObjectMixin<RenderBox, _HeaderParentData>,
        RenderBoxContainerDefaultsMixin<RenderBox, _HeaderParentData> {
  @override
  void setupParentData(RenderBox child) {
    if (child.parentData is! _HeaderParentData) {
      child.parentData = _HeaderParentData();
    }
  }

  @override
  void performLayout() {
    final maxW = constraints.maxWidth;
    final children = <RenderBox>[];
    var child = firstChild;
    while (child != null) {
      children.add(child);
      child = childAfter(child);
    }
    if (children.isEmpty) {
      size = constraints.constrain(Size.zero);
      return;
    }

    final intrinsic = [
      for (final c in children) c.getMaxIntrinsicWidth(double.infinity),
    ];
    final totalGaps = Space.s6 * math.max(0, children.length - 1);
    final free = math.max(0.0, maxW - totalGaps);
    final alloc = List<double>.filled(children.length, 0);

    final order = [for (var i = 0; i < children.length; i++) i]
      ..sort((a, b) => intrinsic[a].compareTo(intrinsic[b]));
    var remaining = free;
    var left = children.length;
    for (final i in order) {
      final fair = remaining / left;
      final w = math.min(intrinsic[i], fair);
      alloc[i] = w;
      remaining -= w;
      left--;
    }

    var x = 0.0;
    var maxH = 0.0;
    final xs = <double>[];
    for (var i = 0; i < children.length; i++) {
      if (i > 0) x += Space.s6;
      final c = children[i];
      c.layout(BoxConstraints(maxWidth: alloc[i]), parentUsesSize: true);
      xs.add(x);
      x += c.size.width;
      maxH = math.max(maxH, c.size.height);
    }

    for (var i = 0; i < children.length; i++) {
      final c = children[i];
      final pd = c.parentData! as _HeaderParentData;
      pd.offset = Offset(xs[i], (maxH - c.size.height) / 2);
    }

    size = constraints.constrain(Size(x, maxH));
  }

  @override
  void paint(PaintingContext context, Offset offset) =>
      defaultPaint(context, offset);

  @override
  bool hitTestChildren(BoxHitTestResult result, {required Offset position}) =>
      defaultHitTestChildren(result, position: position);
}

/// Lays out the wide bar's children in order, 12 apart: the header takes the
/// room the rest leaves, and the children listed in [hideOrder] give way in
/// turn when even that cannot hold the row.
class _WideRow extends MultiChildRenderObjectWidget {
  const _WideRow({
    required this.headerIndex,
    required this.hideOrder,
    required super.children,
  });

  final int headerIndex;
  final List<int> hideOrder;

  @override
  RenderObject createRenderObject(BuildContext context) =>
      _RenderWideRow(headerIndex: headerIndex, hideOrder: hideOrder);

  @override
  void updateRenderObject(BuildContext context, _RenderWideRow renderObject) {
    renderObject
      ..headerIndex = headerIndex
      ..hideOrder = hideOrder;
  }
}

class _RenderWideRow extends RenderBox
    with
        ContainerRenderObjectMixin<RenderBox, _HeaderParentData>,
        RenderBoxContainerDefaultsMixin<RenderBox, _HeaderParentData> {
  _RenderWideRow({
    required int headerIndex,
    required List<int> hideOrder,
  }) // Dart has no private named parameter.
    // ignore: prefer_initializing_formals
    : _headerIndex = headerIndex,
       // ignore: prefer_initializing_formals
       _hideOrder = hideOrder;

  int _headerIndex;
  int get headerIndex => _headerIndex;
  set headerIndex(int value) {
    if (_headerIndex == value) return;
    _headerIndex = value;
    markNeedsLayout();
  }

  List<int> _hideOrder;
  List<int> get hideOrder => _hideOrder;
  set hideOrder(List<int> value) {
    if (_hideOrder.length == value.length) {
      var same = true;
      for (var i = 0; i < value.length; i++) {
        if (_hideOrder[i] != value[i]) {
          same = false;
          break;
        }
      }
      if (same) return;
    }
    _hideOrder = value;
    markNeedsLayout();
  }

  /// The children hidden as the row gave way: laid out at their own width,
  /// drawn not at all, so the row never overflows.
  final _hidden = <RenderBox>{};

  @override
  void setupParentData(RenderBox child) {
    if (child.parentData is! _HeaderParentData) {
      child.parentData = _HeaderParentData();
    }
  }

  @override
  void performLayout() {
    final children = <RenderBox>[];
    var child = firstChild;
    while (child != null) {
      children.add(child);
      child = childAfter(child);
    }
    if (children.isEmpty) {
      size = constraints.constrain(Size.zero);
      return;
    }

    final maxW = constraints.maxWidth;
    final maxH = constraints.maxHeight;

    // Each child first at its own width, whatever the row is given: what the
    // row is too narrow to hold is then known before anything is decided.
    final preferred = List<double>.filled(children.length, 0);
    for (var i = 0; i < children.length; i++) {
      final c = children[i];
      c.layout(BoxConstraints(maxHeight: maxH), parentUsesSize: true);
      preferred[i] = c.size.width;
    }

    var used = Space.s12 * (children.length - 1);
    for (var i = 0; i < children.length; i++) {
      if (i != headerIndex) used += preferred[i];
    }
    _hidden.clear();
    var hiding = 0;
    while (used > maxW && hiding < hideOrder.length) {
      final i = hideOrder[hiding++];
      if (i == headerIndex) continue;
      _hidden.add(children[i]);
      used -= preferred[i];
    }

    final headerWidth = math.max(0.0, maxW - used);
    var x = 0.0;
    var placed = 0;
    final xs = List<double>.filled(children.length, 0);
    var maxHeight = 0.0;
    for (var i = 0; i < children.length; i++) {
      final c = children[i];
      if (_hidden.contains(c)) {
        // Laid out at its own width above, so nothing inside overflowed;
        // it keeps that size and is drawn none.
        xs[i] = x;
        continue;
      }
      if (placed > 0) x += Space.s12;
      xs[i] = x;
      if (i == headerIndex) {
        c.layout(
          BoxConstraints(
            minWidth: headerWidth,
            maxWidth: headerWidth,
            maxHeight: maxH,
          ),
          parentUsesSize: true,
        );
      } else {
        c.layout(
          BoxConstraints(maxWidth: preferred[i], maxHeight: maxH),
          parentUsesSize: true,
        );
      }
      x += c.size.width;
      maxHeight = math.max(maxHeight, c.size.height);
      placed++;
    }

    // Centred in the height the row ends up with, not the tallest child's: the
    // bar's minimum height is taller than a row of small controls, and measured
    // against the child they sat against the top edge.
    size = constraints.constrain(Size(x, maxHeight));
    for (var i = 0; i < children.length; i++) {
      final c = children[i];
      final pd = c.parentData! as _HeaderParentData;
      if (_hidden.contains(c)) {
        pd.offset = Offset.zero;
      } else {
        pd.offset = Offset(xs[i], (size.height - c.size.height) / 2);
      }
    }
  }

  @override
  void paint(PaintingContext context, Offset offset) {
    var child = firstChild;
    while (child != null) {
      if (!_hidden.contains(child)) {
        final pd = child.parentData! as _HeaderParentData;
        context.paintChild(child, offset + pd.offset);
      }
      child = childAfter(child);
    }
  }

  @override
  bool hitTestChildren(BoxHitTestResult result, {required Offset position}) {
    var child = lastChild;
    while (child != null) {
      if (!_hidden.contains(child)) {
        final pd = child.parentData! as _HeaderParentData;
        final isHit = result.addWithPaintOffset(
          offset: pd.offset,
          position: position,
          hitTest: (result, transformed) =>
              child!.hitTest(result, position: transformed),
        );
        if (isHit) return true;
      }
      child = childBefore(child);
    }
    return false;
  }

  @override
  void visitChildrenForSemantics(RenderObjectVisitor visitor) {
    var child = firstChild;
    while (child != null) {
      if (!_hidden.contains(child)) visitor(child);
      child = childAfter(child);
    }
  }
}
