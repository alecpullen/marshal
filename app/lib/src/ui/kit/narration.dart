import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:flutter/rendering.dart';
import 'package:flutter/widgets.dart';
import 'package:markdown/markdown.dart' as md;

import '../tokens.dart';
import 'hairline.dart';
import 'icon_btn.dart';
import 'output_block.dart';
import 'vocabulary.dart';

/// What the agent said, in prose (design-system.md §5).
///
/// The text is Markdown. The `markdown` package parses it into nodes and
/// nothing else: every node is drawn here with a kit text role, so no
/// third-party widget sets a size, a weight or a colour. Only the constructs
/// the agent actually writes are drawn — paragraphs, headings, lists,
/// quotes, rules and code — and anything else is shown as its plain text.
///
/// A link is drawn as its words alone unless [linkFor] answers what following
/// it does: then its words are `accent` and underlined, as a `PropertyList`
/// value that opens something is.
class Narration extends StatefulWidget {
  const Narration({
    super.key,
    required this.text,
    this.linkFor,
    this.document = false,
  });

  /// Drawn as a part of a document, whose headings are sized by their level
  /// rather than as the strong line of a reply.
  final bool document;

  /// The narration, as Markdown.
  final String text;

  /// What following a link to an address does, or null for one that opens
  /// nothing here: its words are then drawn as words, never as a dead link.
  final VoidCallback? Function(String href)? linkFor;

  @override
  State<Narration> createState() => _NarrationState();
}

class _NarrationState extends State<Narration> {
  /// The text last parsed and what it parsed into: a transcript is drawn
  /// again far more often than a message changes.
  String? _parsed;
  List<md.Node> _blocks = const [];

  /// The taps the drawn links listen with, released when they are drawn again.
  final _taps = <TapGestureRecognizer>[];

  void _releaseTaps() {
    for (final tap in _taps) {
      tap.dispose();
    }
    _taps.clear();
  }

  @override
  void dispose() {
    _releaseTaps();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    _releaseTaps();
    final text = widget.text;
    final e = Ember.of(context);
    if (_parsed != text) {
      _parsed = text;
      _blocks = md.Document(
        extensionSet: md.ExtensionSet.gitHubWeb,
        encodeHtml: false,
      ).parse(text);
    }
    final blocks = _blocks;
    if (blocks.isEmpty) {
      return Padding(
        padding: const EdgeInsets.only(bottom: Space.s12),
        child: Text(text, style: e.reading),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final block in blocks)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s12),
            child: _block(context, block),
          ),
      ],
    );
  }

  Widget _block(BuildContext context, md.Node node) {
    final e = Ember.of(context);
    if (node is md.Text) return Text(node.text, style: e.reading);
    if (node is! md.Element) return const SizedBox.shrink();
    switch (node.tag) {
      case 'p':
        return Text.rich(TextSpan(children: _inline(context, node.children)));
      case 'h1':
      case 'h2':
      case 'h3':
      case 'h4':
      case 'h5':
      case 'h6':
        if (!widget.document) {
          return Text.rich(
            TextSpan(children: _inline(context, node.children)),
            style: e.bodyStrong,
          );
        }
        final heading = switch (node.tag) {
          'h1' => e.heading,
          'h2' => e.title,
          _ => e.strong,
        };
        return Text.rich(
          TextSpan(children: _inline(context, node.children, heading)),
        );
      case 'pre':
        final code = node.children?.whereType<md.Element>().firstOrNull;
        return OutputBlock(text: (code ?? node).textContent);
      case 'blockquote':
        return DecoratedBox(
          decoration: BoxDecoration(
            border: Border(
              left: BorderSide(color: e.border, width: Sizes.border),
            ),
          ),
          child: Padding(
            padding: const EdgeInsets.only(left: Space.s12),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                for (final child in node.children ?? const [])
                  _block(context, child),
              ],
            ),
          ),
        );
      case 'ul':
      case 'ol':
        final items =
            node.children?.whereType<md.Element>().toList() ?? const [];
        // A list that opens part way, as one item of a document does.
        final first = int.tryParse(node.attributes['start'] ?? '') ?? 1;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            for (final (index, item) in items.indexed)
              Padding(
                padding: const EdgeInsets.only(bottom: Space.s2),
                child: Row(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    SizedBox(
                      width: Space.s20,
                      child: Text(
                        node.tag == 'ol' ? '${first + index}.' : '•',
                        style: e.body.tint(e.muted),
                      ),
                    ),
                    Expanded(
                      child: Text.rich(
                        TextSpan(children: _inline(context, item.children)),
                      ),
                    ),
                  ],
                ),
              ),
          ],
        );
      case 'table':
        return _table(context, node);
      case 'hr':
        return const Hairline();
      default:
        return Text(node.textContent, style: e.reading);
    }
  }

  Widget _table(BuildContext context, md.Element node) {
    final e = Ember.of(context);
    final rows = <List<InlineSpan>>[];
    for (final part
        in node.children?.whereType<md.Element>() ?? const <md.Element>[]) {
      for (final row
          in part.children?.whereType<md.Element>() ?? const <md.Element>[]) {
        rows.add([
          for (final cell
              in row.children?.whereType<md.Element>() ?? const <md.Element>[])
            TextSpan(
              children: _inline(
                context,
                cell.children,
                part.tag == 'thead' ? e.bodyStrong : null,
              ),
            ),
        ]);
      }
    }
    final columns = rows.fold(0, (most, row) => math.max(most, row.length));
    if (columns == 0) return const SizedBox.shrink();
    return _ProseTable(rows: rows, columns: columns);
  }

  /// A run of prose as it is drawn. In a document a line break inside a
  /// paragraph is a space, as Markdown reads it; elsewhere it is kept, because a
  /// reply's writer broke the line on purpose.
  String _prose(String text) =>
      widget.document ? text.replaceAll(RegExp(r'[ \t]*\n[ \t]*'), ' ') : text;

  /// The spans of one inline run, each role taken from the tokens.
  List<InlineSpan> _inline(
    BuildContext context,
    List<md.Node>? nodes, [
    TextStyle? base,
  ]) {
    final e = Ember.of(context);
    final plain = base ?? e.reading;
    final spans = <InlineSpan>[];
    for (final node in nodes ?? const <md.Node>[]) {
      if (node is md.Text) {
        spans.add(TextSpan(text: _prose(node.text), style: plain));
        continue;
      }
      if (node is! md.Element) continue;
      switch (node.tag) {
        case 'code':
          spans.add(TextSpan(text: node.textContent, style: e.mono));
        case 'strong':
          spans.add(
            TextSpan(text: _prose(node.textContent), style: e.bodyStrong),
          );
        case 'a':
          // The link's words are what a reader sees; the address is not drawn.
          // It is followed only where the caller says what it opens.
          final open = widget.linkFor?.call(node.attributes['href'] ?? '');
          final words = _prose(node.textContent);
          if (open == null) {
            spans.add(TextSpan(text: words, style: e.reading));
          } else {
            final tap = TapGestureRecognizer()..onTap = open;
            _taps.add(tap);
            spans.add(
              TextSpan(
                text: words,
                style: e.reading
                    .tint(e.accent)
                    .copyWith(
                      decoration: TextDecoration.underline,
                      decorationColor: e.accent,
                    ),
                recognizer: tap,
                mouseCursor: SystemMouseCursors.click,
              ),
            );
          }
        case 'br':
          spans.add(const TextSpan(text: '\n'));
        default:
          spans.addAll(_inline(context, node.children, base));
      }
    }
    return spans;
  }
}

/// A table in prose (design-system.md §5): each column is at least as wide as
/// its longest word and the rest of the width is shared by what the cells
/// hold. When the words alone are wider than the space, the table pans inside
/// its own frame, as a `DagCanvas` does: the page never scrolls sideways.
class _ProseTable extends StatefulWidget {
  const _ProseTable({required this.rows, required this.columns});

  final List<List<InlineSpan>> rows;
  final int columns;

  @override
  State<_ProseTable> createState() => _ProseTableState();
}

class _ProseTableState extends State<_ProseTable> {
  double _offset = 0;

  /// The least and the most each column would take, its gap included.
  (List<double>, List<double>) _measure(BuildContext context) {
    final least = List.filled(widget.columns, Space.s8);
    final most = List.filled(widget.columns, Space.s8);
    final painter = TextPainter(
      textDirection: Directionality.of(context),
      textScaler: MediaQuery.textScalerOf(context),
    );
    final base = DefaultTextStyle.of(context).style;
    for (final row in widget.rows) {
      for (final (i, span) in row.indexed) {
        painter
          ..text = TextSpan(style: base, children: [span])
          ..layout();
        least[i] = math.max(
          least[i],
          painter.minIntrinsicWidth.ceilToDouble() + Space.s8 + 1,
        );
        most[i] = math.max(
          most[i],
          painter.maxIntrinsicWidth.ceilToDouble() + Space.s8 + 1,
        );
      }
    }
    painter.dispose();
    return (least, most);
  }

  static List<double> _share(
    List<double> least,
    List<double> most,
    double space,
  ) {
    double sum(List<double> of) => of.fold(0, (a, b) => a + b);
    final narrow = sum(least);
    final wide = sum(most);
    if (space >= wide) {
      return [for (final w in most) w * space / wide];
    }
    if (space <= narrow) return least;
    final spare = (space - narrow) / (wide - narrow);
    return [
      for (var i = 0; i < least.length; i++)
        least[i] + (most[i] - least[i]) * spare,
    ];
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final (least, most) = _measure(context);
    final rule = BorderSide(color: e.border, width: Sizes.border);
    return LayoutBuilder(
      builder: (context, box) {
        final widths = _share(least, most, box.maxWidth);
        final width = widths.fold<double>(0, (a, b) => a + b);
        final over = math.max<double>(0, width - box.maxWidth);
        final offset = math.min(_offset, over);
        final table = Table(
          columnWidths: {
            for (final (i, w) in widths.indexed) i: FixedColumnWidth(w),
          },
          border: TableBorder(top: rule, bottom: rule, horizontalInside: rule),
          children: [
            for (final row in widget.rows)
              TableRow(
                children: [
                  for (var i = 0; i < widget.columns; i++)
                    Padding(
                      padding: const EdgeInsets.fromLTRB(
                        0,
                        Space.s4,
                        Space.s8,
                        Space.s4,
                      ),
                      child: i < row.length
                          ? Text.rich(row[i])
                          : const SizedBox.shrink(),
                    ),
                ],
              ),
          ],
        );
        // Half a pixel of rounding is not a table that needs to pan.
        if (over < 1) return table;
        void pan(double by) =>
            setState(() => _offset = (offset + by).clamp(0, over).toDouble());
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Listener(
              onPointerSignal: (event) {
                if (event is PointerScrollEvent && event.scrollDelta.dx != 0) {
                  GestureBinding.instance.pointerSignalResolver.register(
                    event,
                    (_) => pan(event.scrollDelta.dx),
                  );
                }
              },
              child: GestureDetector(
                // A mouse drag selects the words; a finger or a trackpad pans.
                supportedDevices: const {
                  PointerDeviceKind.touch,
                  PointerDeviceKind.trackpad,
                  PointerDeviceKind.stylus,
                },
                onHorizontalDragUpdate: (drag) => pan(-drag.delta.dx),
                child: ClipRect(
                  child: _Panned(offset: offset, child: table),
                ),
              ),
            ),
            Row(
              mainAxisAlignment: MainAxisAlignment.end,
              children: [
                IconBtn(
                  Glyphs.chevron_left,
                  tooltip: 'Show the columns before',
                  onTap: offset > 0 ? () => pan(-box.maxWidth / 2) : null,
                ),
                IconBtn(
                  Glyphs.chevron_right,
                  tooltip: 'Show more columns',
                  onTap: offset < over ? () => pan(box.maxWidth / 2) : null,
                ),
              ],
            ),
          ],
        );
      },
    );
  }
}

/// Its child at its own width, drawn [offset] to the left of a box as wide as
/// the space there is.
class _Panned extends SingleChildRenderObjectWidget {
  const _Panned({required this.offset, required super.child});

  final double offset;

  @override
  RenderObject createRenderObject(BuildContext context) =>
      _RenderPanned(offset);

  @override
  void updateRenderObject(BuildContext context, _RenderPanned renderObject) =>
      renderObject.offset = offset;
}

class _RenderPanned extends RenderShiftedBox {
  _RenderPanned(this._offset) : super(null);

  double _offset;

  set offset(double value) {
    if (value == _offset) return;
    _offset = value;
    markNeedsLayout();
  }

  @override
  void performLayout() {
    final child = this.child!;
    child.layout(const BoxConstraints(), parentUsesSize: true);
    size = constraints.constrain(Size(constraints.maxWidth, child.size.height));
    (child.parentData! as BoxParentData).offset = Offset(-_offset, 0);
  }
}
