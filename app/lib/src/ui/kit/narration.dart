import 'dart:math' as math;

import 'package:flutter/gestures.dart';
import 'package:flutter/widgets.dart';
import 'package:markdown/markdown.dart' as md;

import '../tokens.dart';
import 'hairline.dart';
import 'output_block.dart';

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
    final blocks = md.Document(
      extensionSet: md.ExtensionSet.gitHubWeb,
      encodeHtml: false,
    ).parse(text);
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

  /// A table whose columns share the width there is, so a cell wraps and the
  /// table never overflows what holds it.
  Widget _table(BuildContext context, md.Element node) {
    final e = Ember.of(context);
    final rows = [
      for (final part
          in node.children?.whereType<md.Element>() ?? const <md.Element>[])
        for (final row
            in part.children?.whereType<md.Element>() ?? const <md.Element>[])
          (
            head: part.tag == 'thead',
            cells:
                row.children?.whereType<md.Element>().toList() ??
                const <md.Element>[],
          ),
    ];
    final columns = rows.fold(
      0,
      (most, row) => math.max(most, row.cells.length),
    );
    if (columns == 0) return const SizedBox.shrink();
    final rule = BorderSide(color: e.border, width: Sizes.border);
    return Table(
      border: TableBorder(top: rule, bottom: rule, horizontalInside: rule),
      children: [
        for (final row in rows)
          TableRow(
            children: [
              for (var i = 0; i < columns; i++)
                Padding(
                  padding: const EdgeInsets.fromLTRB(
                    0,
                    Space.s4,
                    Space.s8,
                    Space.s4,
                  ),
                  child: Text.rich(
                    TextSpan(
                      children: i < row.cells.length
                          ? _inline(
                              context,
                              row.cells[i].children,
                              row.head ? e.bodyStrong : null,
                            )
                          : const [],
                    ),
                  ),
                ),
            ],
          ),
      ],
    );
  }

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
        spans.add(TextSpan(text: node.text, style: plain));
        continue;
      }
      if (node is! md.Element) continue;
      switch (node.tag) {
        case 'code':
          spans.add(TextSpan(text: node.textContent, style: e.mono));
        case 'strong':
          spans.add(TextSpan(text: node.textContent, style: e.bodyStrong));
        case 'a':
          // The link's words are what a reader sees; the address is not drawn.
          // It is followed only where the caller says what it opens.
          final open = widget.linkFor?.call(node.attributes['href'] ?? '');
          if (open == null) {
            spans.add(TextSpan(text: node.textContent, style: e.reading));
          } else {
            final tap = TapGestureRecognizer()..onTap = open;
            _taps.add(tap);
            spans.add(
              TextSpan(
                text: node.textContent,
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
