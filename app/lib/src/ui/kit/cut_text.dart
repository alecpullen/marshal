import 'package:flutter/rendering.dart';
import 'package:flutter/scheduler.dart';
import 'package:flutter/widgets.dart';

import 'tip.dart';

/// Text that may be shortened with "…" (design-system.md §5, §9). While it is
/// cut it carries a [Tip] with all of it; while it fits it carries none. It is
/// the only way the app cuts text.
class CutText extends StatefulWidget {
  const CutText(
    this.text, {
    super.key,
    this.style,
    this.maxLines = 1,
    this.textAlign,
    this.strutStyle,
    this.softWrap,
    this.tip = true,
    this.tipMessage,
  }) : span = null;

  const CutText.rich(
    InlineSpan this.span, {
    super.key,
    this.style,
    this.maxLines = 1,
    this.textAlign,
    this.strutStyle,
    this.softWrap,
    this.tip = true,
    this.tipMessage,
  }) : text = null;

  final String? text;
  final InlineSpan? span;
  final TextStyle? style;
  final int maxLines;
  final TextAlign? textAlign;
  final StrutStyle? strutStyle;
  final bool? softWrap;

  /// False only where the whole text is one press away in the same place, or a
  /// [Peek] says it (spec T3). Say which in a comment beside it.
  final bool tip;

  /// The tooltip's words when they say more than the text itself does (an
  /// exact time behind an age, the route behind a title). Defaults to the plain
  /// text. When given the tooltip is shown whether or not the text is cut, so
  /// the extra meaning is never lost; otherwise it appears only while cut
  /// (design-system.md §9, spec T1).
  final String? tipMessage;

  @override
  State<CutText> createState() => _CutTextState();
}

class _CutTextState extends State<CutText> {
  bool _cut = false;

  void _reportCut(bool cut) {
    if (!mounted || cut == _cut) return;
    setState(() => _cut = cut);
  }

  @override
  Widget build(BuildContext context) {
    final span = widget.span;
    final child = _CutProbe(
      reported: _cut,
      onCutChanged: _reportCut,
      // The cut is what this widget is for, so the overflow is always the
      // ellipsis, whether or not it turns out to be cut.
      child: span != null
          ? Text.rich(
              span,
              style: widget.style,
              maxLines: widget.maxLines,
              textAlign: widget.textAlign,
              strutStyle: widget.strutStyle,
              softWrap: widget.softWrap,
              overflow: TextOverflow.ellipsis,
            )
          : Text(
              widget.text!,
              style: widget.style,
              maxLines: widget.maxLines,
              textAlign: widget.textAlign,
              strutStyle: widget.strutStyle,
              softWrap: widget.softWrap,
              overflow: TextOverflow.ellipsis,
            ),
    );
    final explicit = widget.tipMessage;
    if (!widget.tip || (explicit == null && !_cut)) return child;
    return Tip(
      message: explicit ?? widget.text ?? span!.toPlainText(),
      child: child,
    );
  }
}

class _CutProbe extends SingleChildRenderObjectWidget {
  const _CutProbe({
    required this.reported,
    required this.onCutChanged,
    super.child,
  });

  final bool reported;
  final ValueChanged<bool> onCutChanged;

  @override
  _RenderCutProbe createRenderObject(BuildContext context) =>
      _RenderCutProbe(reported, onCutChanged);

  @override
  void updateRenderObject(BuildContext context, _RenderCutProbe renderObject) {
    renderObject
      ..reported = reported
      ..onCutChanged = onCutChanged;
  }
}

/// Tells its owner, after layout, whether the paragraph it wraps exceeded its
/// lines. A proxy, so intrinsic sizes and baselines pass straight through.
class _RenderCutProbe extends RenderProxyBox {
  _RenderCutProbe(this._reported, this._onCutChanged);

  bool _reported;
  ValueChanged<bool> _onCutChanged;
  bool _pending = false;

  set reported(bool value) => _reported = value;
  set onCutChanged(ValueChanged<bool> value) => _onCutChanged = value;

  RenderParagraph? _paragraph(RenderObject? node) {
    if (node == null) return null;
    if (node is RenderParagraph) return node;
    RenderParagraph? found;
    node.visitChildren((child) {
      found ??= _paragraph(child);
    });
    return found;
  }

  @override
  void performLayout() {
    super.performLayout();
    final exceeded = _paragraph(child)?.didExceedMaxLines ?? false;
    if (exceeded != _reported && !_pending) {
      _pending = true;
      SchedulerBinding.instance.addPostFrameCallback((_) {
        _pending = false;
        if (attached) _onCutChanged(exceeded);
      });
    }
  }
}
