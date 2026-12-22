import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'box.dart';
import 'hairline.dart';
import 'press.dart';

/// One column of a [KitTable]: its heading, how much of the width it takes and
/// whether its cells align to the end.
@immutable
class KitColumn {
  const KitColumn(this.label, {this.flex = 1, this.end = false});

  final String label;
  final int flex;
  final bool end;
}

/// One row of a [KitTable]: its cells, in the columns' order, and what tapping
/// it opens.
@immutable
class KitRow {
  const KitRow(this.cells, {this.onTap});

  final List<Widget> cells;
  final VoidCallback? onTap;
}

/// A small table of facts (design-system.md §5, D11): a muted heading row and
/// rows of cells, `Space.s8` apart, hairlines between them. A row with
/// [KitRow.onTap] is pressable — hover fills it and a pointer shows it can be
/// clicked; a row without one is a plain fact.
class KitTable extends StatelessWidget {
  const KitTable({super.key, required this.columns, required this.rows});

  final List<KitColumn> columns;
  final List<KitRow> rows;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Box.flush(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s12,
              vertical: Space.s6,
            ),
            child: _cells(
              [
                for (final column in columns)
                  Text(column.label, style: e.small.tint(e.muted)),
              ],
            ),
          ),
          for (final row in rows) ...[
            const Hairline(),
            _Row(row),
          ],
        ],
      ),
    );
  }

  Widget _cells(List<Widget> cells) {
    assert(cells.length == columns.length, 'A row has one cell per column.');
    return Row(
      crossAxisAlignment: CrossAxisAlignment.center,
      children: [
        for (final (index, cell) in cells.indexed) ...[
          if (index > 0) const SizedBox(width: Space.s8),
          Expanded(
            flex: columns[index].flex,
            child: columns[index].end
                ? Align(alignment: Alignment.centerRight, child: cell)
                : Align(alignment: Alignment.centerLeft, child: cell),
          ),
        ],
      ],
    );
  }
}

class _Row extends StatelessWidget {
  const _Row(this.row);

  final KitRow row;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Press(
      onTap: row.onTap,
      ringInside: true,
      builder: (context, state) => Container(
        color: state.hovered ? e.hover : null,
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s12,
          vertical: Space.s8,
        ),
        child: _rowCells(context),
      ),
    );
  }

  Widget _rowCells(BuildContext context) {
    final table = context.findAncestorWidgetOfExactType<KitTable>()!;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.center,
      children: [
        for (final (index, cell) in row.cells.indexed) ...[
          if (index > 0) const SizedBox(width: Space.s8),
          Expanded(
            flex: table.columns[index].flex,
            child: table.columns[index].end
                ? Align(alignment: Alignment.centerRight, child: cell)
                : Align(alignment: Alignment.centerLeft, child: cell),
          ),
        ],
      ],
    );
  }
}
