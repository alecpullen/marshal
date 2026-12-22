import 'dart:math' as math;

import 'package:flutter/rendering.dart';
import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'dot.dart';
import 'hairline.dart';
import 'meter.dart';
import 'press.dart';
import 'surface.dart';
import 'tip.dart';
import 'vocabulary.dart';

/// The plan usage the bar's indicator draws (usage UI design §2.6).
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

/// A compact host status chip shown inside [TelemetryBar].
@immutable
class HostChip {
  const HostChip({
    required this.label,
    required this.status,
    required this.tooltip,
    this.onTap,
  });

  final String label;
  final Status status;
  final String tooltip;
  final VoidCallback? onTap;
}

/// 48px Factory Floor telemetry header bar (factory-floor.md §5).
class TelemetryBar extends StatelessWidget {
  const TelemetryBar({
    super.key,
    required this.title,
    this.subtitle,
    this.hosts = const [],
    this.spendLabel,
    this.spendFraction,
    this.spendTooltip,
    this.usage,
    this.filter,
    this.primaryAction,
    this.runningCount = 0,
  });

  final String title;
  final String? subtitle;
  final List<HostChip> hosts;
  final String? spendLabel;
  final double? spendFraction;
  final String? spendTooltip;

  /// The plan usage indicator beside the spend meter. Null draws none: a host
  /// with no reader has no indicator at all.
  final TelemetryUsage? usage;

  final Widget? filter;
  final Widget? primaryAction;
  final int runningCount;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return LayoutBuilder(
      builder: (context, constraints) {
        // Measured in the text's own units: at twice the size the bar needs
        // twice the width for the same layout, so 800 real pixels is a
        // 400-pixel bar and the spend and usage meters drop out.
        final wideEnough =
            constraints.maxWidth >=
            Layout.narrow * MediaQuery.textScalerOf(context).scale(1);
        final hasSpend =
            wideEnough && (spendLabel != null || spendFraction != null);
        final hasUsage = wideEnough && usage != null;
        return Surface.flush(
          level: SurfaceLevel.surface,
          bordered: false,
          radius: Radii.bar,
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              ConstrainedBox(
                constraints: const BoxConstraints(
                  minHeight: Layout.telemetryBar - Sizes.border,
                ),
                child: Padding(
                  padding: const EdgeInsets.symmetric(horizontal: Space.s16),
                  child: Row(
                    children: [
                      Expanded(
                        child: _SequentialHeader(
                          hasSubtitle: subtitle != null,
                          hasRunning: runningCount > 0,
                          hasHosts: wideEnough && hosts.isNotEmpty,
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
                            if (runningCount > 0)
                              _RunningPill(count: runningCount),
                            if (wideEnough && hosts.isNotEmpty)
                              LayoutBuilder(
                                builder: (context, hostBox) {
                                  final avail = hostBox.maxWidth;
                                  if (avail < Layout.telemetryBar) {
                                    return const SizedBox.shrink();
                                  }
                                  final maxChips =
                                      ((avail + Space.s6) ~/
                                              (Layout.telemetryBar + Space.s6))
                                          .clamp(0, hosts.length);
                                  if (maxChips == 0) {
                                    return const SizedBox.shrink();
                                  }
                                  return _HostChipsStrip(
                                    children: [
                                      for (var i = 0; i < maxChips; i++)
                                        _HostChipTile(hosts[i]),
                                    ],
                                  );
                                },
                              ),
                          ],
                        ),
                      ),
                      if (filter != null) ...[
                        const SizedBox(width: Space.s12),
                        filter!,
                      ],
                      if (hasSpend) ...[
                        const SizedBox(width: Space.s12),
                        _SpendIndicator(
                          label: spendLabel,
                          fraction: spendFraction,
                          tooltip: spendTooltip,
                        ),
                      ],
                      if (hasUsage) ...[
                        const SizedBox(width: Space.s12),
                        _UsageIndicator(usage!),
                      ],
                      if (primaryAction != null) ...[
                        const SizedBox(width: Space.s12),
                        primaryAction!,
                      ],
                    ],
                  ),
                ),
              ),
              const Hairline(),
            ],
          ),
        );
      },
    );
  }
}

class _HostChipTile extends StatelessWidget {
  const _HostChipTile(this.chip);

  final HostChip chip;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Tip(
      message: chip.tooltip,
      child: Surface(
        level: SurfaceLevel.card,
        tone: SurfaceTone.plain,
        radius: Radii.full,
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s8,
          vertical: Space.s4,
        ),
        onTap: chip.onTap,
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Dot(chip.status, tooltip: chip.tooltip),
            const SizedBox(width: Space.s4),
            Flexible(
              child: Text(
                chip.label,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: e.monoSmall,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class _SpendIndicator extends StatelessWidget {
  const _SpendIndicator({this.label, this.fraction, this.tooltip});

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

class _RunningPill extends StatelessWidget {
  const _RunningPill({required this.count});

  final int count;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final label = '$count running';
    final style = e.monoSmall.tint(e.active);
    return LayoutBuilder(
      builder: (context, box) {
        final painter = TextPainter(
          text: TextSpan(text: label, style: style),
          textDirection: Directionality.of(context),
          textScaler: MediaQuery.textScalerOf(context),
          maxLines: 1,
        )..layout();
        final needed =
            painter.width +
            Dot.size +
            Space.s4 +
            Space.s8 * 2 +
            Sizes.border * 2 +
            Space.s2;
        if (box.maxWidth < needed) {
          return const SizedBox.shrink();
        }
        return Surface(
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
        );
      },
    );
  }
}

class _HeaderParentData extends ContainerBoxParentData<RenderBox> {}

/// Lays out title, optional subtitle, optional running pill, and optional
/// host-chips strip sequentially so earlier labels take only their intrinsic
/// width and leave full room for host chips unless space is genuinely
/// constrained.
class _SequentialHeader extends MultiChildRenderObjectWidget {
  const _SequentialHeader({
    required this.hasSubtitle,
    required this.hasRunning,
    required this.hasHosts,
    required super.children,
  });

  final bool hasSubtitle;
  final bool hasRunning;
  final bool hasHosts;

  @override
  RenderObject createRenderObject(BuildContext context) =>
      _RenderSequentialHeader(
        hasSubtitle: hasSubtitle,
        hasRunning: hasRunning,
        hasHosts: hasHosts,
      );

  @override
  void updateRenderObject(
    BuildContext context,
    _RenderSequentialHeader renderObject,
  ) {
    renderObject
      ..hasSubtitle = hasSubtitle
      ..hasRunning = hasRunning
      ..hasHosts = hasHosts;
  }
}

class _RenderSequentialHeader extends RenderBox
    with
        ContainerRenderObjectMixin<RenderBox, _HeaderParentData>,
        RenderBoxContainerDefaultsMixin<RenderBox, _HeaderParentData> {
  _RenderSequentialHeader({
    required bool hasSubtitle,
    required bool hasRunning,
    required bool hasHosts,
  }) // Dart has no private named parameter.
    // ignore: prefer_initializing_formals
    : _hasSubtitle = hasSubtitle,
       // ignore: prefer_initializing_formals
       _hasRunning = hasRunning,
       // ignore: prefer_initializing_formals
       _hasHosts = hasHosts;

  bool _hasSubtitle;
  bool get hasSubtitle => _hasSubtitle;
  set hasSubtitle(bool value) {
    if (_hasSubtitle == value) return;
    _hasSubtitle = value;
    markNeedsLayout();
  }

  bool _hasRunning;
  bool get hasRunning => _hasRunning;
  set hasRunning(bool value) {
    if (_hasRunning == value) return;
    _hasRunning = value;
    markNeedsLayout();
  }

  bool _hasHosts;
  bool get hasHosts => _hasHosts;
  set hasHosts(bool value) {
    if (_hasHosts == value) return;
    _hasHosts = value;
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

    final hostsIndex = (_hasSubtitle ? 1 : 0) + (_hasRunning ? 1 : 0) + 1;
    var index = 0;
    var child = firstChild;
    while (child != null) {
      final isHosts = _hasHosts && index == hostsIndex;
      final gap = index == 0 ? 0.0 : (isHosts ? Space.s16 : Space.s8);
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

/// Lays out host chips at their full natural width whenever they fit, and
/// water-fills remaining space only when constrained.
class _HostChipsStrip extends MultiChildRenderObjectWidget {
  const _HostChipsStrip({required super.children});

  @override
  RenderObject createRenderObject(BuildContext context) =>
      _RenderHostChipsStrip();
}

class _RenderHostChipsStrip extends RenderBox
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
