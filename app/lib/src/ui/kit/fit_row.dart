import 'dart:math' as math;

import 'package:flutter/rendering.dart';
import 'package:flutter/widgets.dart';

/// A row that draws only what fits: its children in order, stopping at the
/// first that would not fit, so it never overflows and never draws half of
/// one.
///
/// With a [lead] the first child is always drawn, narrowed to the room there
/// is. With a [more] the last child is drawn only when some other is not, and
/// its room is kept for it. [onFit] says how many of the others are drawn.
class FitRow extends MultiChildRenderObjectWidget {
  FitRow({
    super.key,
    required List<Widget> items,
    Widget? lead,
    Widget? more,
    this.gap = 0,
    this.alignEnd = false,
    this.maxShown,
    this.onFit,
  }) : hasLead = lead != null,
       hasMore = more != null,
       super(children: [?lead, ...items, ?more]);

  final bool hasLead;
  final bool hasMore;
  final double gap;
  final bool alignEnd;

  /// The most items to draw, however much room there is.
  final int? maxShown;

  final ValueChanged<int>? onFit;

  @override
  MultiChildRenderObjectElement createElement() => _FitRowElement(this);

  @override
  RenderObject createRenderObject(BuildContext context) => _RenderFitRow(this);

  @override
  void updateRenderObject(BuildContext context, RenderObject renderObject) =>
      (renderObject as _RenderFitRow).config = this;
}

/// Counts the children left undrawn as offstage, so nothing that walks the
/// screen (a finder, an inspector) meets what a person cannot see.
class _FitRowElement extends MultiChildRenderObjectElement {
  _FitRowElement(FitRow super.widget);

  @override
  void debugVisitOnstageChildren(ElementVisitor visitor) {
    for (final child in children) {
      final box = child.renderObject;
      final data = box?.parentData;
      if (data is! _FitParentData || !data.hidden) visitor(child);
    }
  }
}

class _FitParentData extends ContainerBoxParentData<RenderBox> {
  bool hidden = false;
}

class _RenderFitRow extends RenderBox
    with
        ContainerRenderObjectMixin<RenderBox, _FitParentData>,
        RenderBoxContainerDefaultsMixin<RenderBox, _FitParentData> {
  _RenderFitRow(this._config);

  FitRow _config;
  set config(FitRow value) {
    _config = value;
    markNeedsLayout();
    markNeedsSemanticsUpdate();
  }

  @override
  void setupParentData(RenderBox child) {
    if (child.parentData is! _FitParentData) {
      child.parentData = _FitParentData();
    }
  }

  static _FitParentData _data(RenderBox child) =>
      child.parentData! as _FitParentData;

  @override
  void performLayout() {
    final all = getChildrenAsList();
    final maxW = constraints.maxWidth;
    final lead = _config.hasLead ? all.first : null;
    final more = _config.hasMore ? all.last : null;
    final items = all.sublist(
      lead == null ? 0 : 1,
      all.length - (more == null ? 0 : 1),
    );
    final loose = BoxConstraints(maxHeight: constraints.maxHeight);
    final gap = _config.gap;

    var leadWidth = 0.0;
    if (lead != null) {
      lead.layout(loose.copyWith(maxWidth: maxW), parentUsesSize: true);
      leadWidth = lead.size.width;
    }
    for (final item in items) {
      item.layout(loose, parentUsesSize: true);
    }
    more?.layout(loose, parentUsesSize: true);

    int fitting(double reserved) {
      var used = leadWidth;
      var count = 0;
      for (final item in items) {
        if (_config.maxShown != null && count >= _config.maxShown!) break;
        final next = used + (used > 0 ? gap : 0) + item.size.width;
        if (next + reserved > maxW) break;
        used = next;
        count++;
      }
      return count;
    }

    var shown = fitting(0);
    var showMore = false;
    if (more != null && shown < items.length) {
      shown = fitting(more.size.width + gap);
      showMore = more.size.width <= maxW;
    }

    final drawn = <RenderBox>[?lead, ...items.take(shown), if (showMore) more!];
    for (final child in all) {
      _data(child).hidden = !drawn.contains(child);
    }
    var width = 0.0;
    var height = 0.0;
    for (final child in drawn) {
      width += child.size.width;
      height = math.max(height, child.size.height);
    }
    width += gap * math.max(0, drawn.length - 1);
    size = constraints.constrain(Size(maxW.isFinite ? maxW : width, height));
    var x = _config.alignEnd ? size.width - width : 0.0;
    for (final child in drawn) {
      _data(child).offset = Offset(x, (size.height - child.size.height) / 2);
      x += child.size.width + gap;
    }

    final report = _config.onFit;
    if (report != null) report(shown);
  }

  @override
  void paint(PaintingContext context, Offset offset) {
    for (final child in getChildrenAsList()) {
      final data = _data(child);
      if (!data.hidden) context.paintChild(child, offset + data.offset);
    }
  }

  @override
  bool hitTestChildren(BoxHitTestResult result, {required Offset position}) {
    for (final child in getChildrenAsList().reversed) {
      final data = _data(child);
      if (data.hidden) continue;
      final hit = result.addWithPaintOffset(
        offset: data.offset,
        position: position,
        hitTest: (result, transformed) =>
            child.hitTest(result, position: transformed),
      );
      if (hit) return true;
    }
    return false;
  }

  @override
  void visitChildrenForSemantics(RenderObjectVisitor visitor) {
    for (final child in getChildrenAsList()) {
      if (!_data(child).hidden) visitor(child);
    }
  }
}
