import 'package:flutter/widgets.dart';

import '../tokens.dart';
import 'hairline.dart';
import 'state_message.dart';

/// Draws [shape] with [count] of what it repeats, for [StateMessage.loading].
/// It takes the width it is given and its own height; in a space that is too
/// short it is cut off at the bottom and never overflows.
class LoadingPlaceholder extends StatelessWidget {
  const LoadingPlaceholder({
    super.key,
    required this.shape,
    required this.count,
  });

  final LoadingShape shape;
  final int count;

  /// Bar widths as fractions of the space, so neighbouring bars differ.
  static const _widths = [0.9, 0.65, 0.8, 0.55, 0.95, 0.7];

  /// How many bars each file of a diff repeats, in turn.
  static const _fileLines = [5, 3, 5];

  static double _width(int i) => _widths[i % _widths.length];

  /// A row's second line, always shorter than the title above it.
  static double _subWidth(int i) => _width(i) * 0.6;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return SingleChildScrollView(
      physics: const NeverScrollableScrollPhysics(),
      primary: false,
      child: ExcludeSemantics(
        child: switch (shape) {
          LoadingShape.lines => _lines(e),
          LoadingShape.rows => _rows(e),
          LoadingShape.changes => _changes(e),
          LoadingShape.fields => _fields(e),
          LoadingShape.conversation => _conversation(e),
          LoadingShape.task => _task(e),
        },
      ),
    );
  }

  /// A bar in `border`, [width] of what it spans.
  Widget _bar(Ember e, {double height = Space.s8, double fraction = 1}) =>
      FractionallySizedBox(
        alignment: Alignment.centerLeft,
        widthFactor: fraction,
        child: Container(
          height: height,
          decoration: BoxDecoration(
            color: e.border,
            borderRadius: BorderRadius.circular(Radii.bar),
          ),
        ),
      );

  /// A dot in `border`.
  Widget _dot(Ember e) => Container(
    width: Space.s8,
    height: Space.s8,
    decoration: BoxDecoration(
      color: e.border,
      borderRadius: BorderRadius.circular(Radii.full),
    ),
  );

  /// An outline in `border`: a pill, a field, a button or a switch.
  Widget _outline(
    Ember e, {
    required double width,
    required double height,
    required double radius,
  }) => Container(
    width: width,
    height: height,
    decoration: BoxDecoration(
      border: Border.all(color: e.border, width: Sizes.border),
      borderRadius: BorderRadius.circular(radius),
    ),
  );

  Widget _lines(Ember e) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      for (var i = 0; i < count; i++) ...[
        if (i > 0) const SizedBox(height: Space.s12),
        _bar(
          e,
          fraction: i == count - 1 && count > 1 ? 0.4 : (i.isEven ? 1 : 0.8),
        ),
      ],
    ],
  );

  Widget _rows(Ember e) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      for (var i = 0; i < count; i++) ...[
        if (i > 0) const SizedBox(width: double.infinity, child: Hairline()),
        Padding(
          padding: const EdgeInsets.symmetric(vertical: Space.s12),
          child: Row(
            children: [
              _dot(e),
              const SizedBox(width: Space.s12),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    _bar(e, fraction: _width(i)),
                    const SizedBox(height: Space.s6),
                    _bar(e, height: Space.s6, fraction: _subWidth(i)),
                  ],
                ),
              ),
              const SizedBox(width: Space.s12),
              _outline(
                e,
                width: Space.s32,
                height: Sizes.track + Space.s4,
                radius: Radii.full,
              ),
            ],
          ),
        ),
      ],
    ],
  );

  Widget _changes(Ember e) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    children: [
      for (var i = 0; i < count; i++) ...[
        if (i > 0) const SizedBox(height: Space.s12),
        _fileCard(e, i, _fileLines[i % _fileLines.length]),
      ],
    ],
  );

  Widget _fileCard(Ember e, int index, int lines) => Container(
    clipBehavior: Clip.antiAlias,
    decoration: BoxDecoration(
      border: Border.all(color: e.border, width: Sizes.border),
      borderRadius: BorderRadius.circular(Radii.panel),
    ),
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(height: Space.s24, color: e.surface),
        Padding(
          padding: const EdgeInsets.all(Space.s12),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              for (var i = 0; i < lines; i++) ...[
                if (i > 0) const SizedBox(height: Space.s6),
                Row(
                  children: [
                    SizedBox(
                      width: Space.s16,
                      child: _bar(e, height: Space.s6),
                    ),
                    const SizedBox(width: Space.s8),
                    Expanded(
                      child: Column(
                        crossAxisAlignment: CrossAxisAlignment.start,
                        children: [_bar(e, fraction: _width(index + i))],
                      ),
                    ),
                  ],
                ),
              ],
            ],
          ),
        ),
      ],
    ),
  );

  Widget _fields(Ember e) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      for (var i = 0; i < count; i++) ...[
        if (i > 0) const SizedBox(height: Space.s16),
        Row(
          children: [
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  _bar(e, fraction: _width(i)),
                  const SizedBox(height: Space.s6),
                  _bar(e, height: Space.s6, fraction: _width(i + 1)),
                ],
              ),
            ),
            const SizedBox(width: Space.s12),
            if (i.isEven)
              _outline(
                e,
                width: Space.s32,
                height: Sizes.control,
                radius: Radii.control,
              )
            else
              _outline(
                e,
                width: Space.s32,
                height: Sizes.track + Space.s4,
                radius: Radii.full,
              ),
          ],
        ),
      ],
    ],
  );

  Widget _conversation(Ember e) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      for (var group = 0; group < 2; group++) ...[
        if (group > 0) const SizedBox(height: Space.s24),
        _bar(e, fraction: group.isEven ? 0.35 : 0.45),
        const SizedBox(height: Space.s12),
        for (var i = 0; i < count; i++) ...[
          if (i > 0) const SizedBox(height: Space.s8),
          _bar(
            e,
            fraction: i == count - 1 && count > 1 ? 0.5 : _width(group + i),
          ),
        ],
      ],
    ],
  );

  Widget _task(Ember e) => Column(
    crossAxisAlignment: CrossAxisAlignment.start,
    children: [
      _bar(e, fraction: 0.4),
      const SizedBox(height: Space.s12),
      _taskCard(e),
      if (count > 0) ...[
        const SizedBox(height: Space.s24),
        _bar(e, fraction: 0.5),
        const SizedBox(height: Space.s12),
        for (var i = 0; i < count; i++) ...[
          if (i > 0) const SizedBox(height: Space.s12),
          Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [_bar(e, fraction: _width(i))],
                ),
              ),
              const SizedBox(width: Space.s12),
              SizedBox(
                width: Space.s24,
                child: _bar(e, height: Space.s6),
              ),
            ],
          ),
        ],
      ],
    ],
  );

  Widget _taskCard(Ember e) => Container(
    width: double.infinity,
    decoration: BoxDecoration(
      color: e.surface,
      border: Border.all(color: e.border, width: Sizes.border),
      borderRadius: BorderRadius.circular(Radii.panel),
    ),
    padding: const EdgeInsets.all(Space.s16),
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        _bar(e, fraction: 0.6),
        const SizedBox(height: Space.s6),
        _bar(e, height: Space.s6, fraction: 0.4),
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            for (var i = 0; i < 4; i++)
              _outline(
                e,
                width: Sizes.touch,
                height: Sizes.control,
                radius: Radii.control,
              ),
          ],
        ),
      ],
    ),
  );
}
