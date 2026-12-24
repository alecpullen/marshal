import 'package:flutter/widgets.dart';

import '../tokens.dart';

/// Marshal's stepped M at the head of the navigation.
class BrandMark extends StatelessWidget {
  const BrandMark({super.key});

  @override
  Widget build(BuildContext context) => SizedBox.square(
    dimension: Space.s20,
    child: CustomPaint(painter: _MarkPainter(Ember.of(context).fg)),
  );
}

class _MarkPainter extends CustomPainter {
  const _MarkPainter(this.color);

  final Color color;

  // Vector coordinates from app/brand/marshal.svg. Fit the three cutouts
  // to whole pixels at the sidebar's 20 logical pixels.
  static final _mark = Path()
    ..fillType = PathFillType.evenOdd
    ..moveTo(0, 4)
    ..lineTo(4.5, 4)
    ..lineTo(12, 12)
    ..lineTo(10, 18)
    ..lineTo(6, 14)
    ..lineTo(6, 17.5)
    ..lineTo(8, 21)
    ..lineTo(0, 21)
    ..lineTo(1.7, 17.5)
    ..lineTo(2.2, 7)
    ..close()
    ..moveTo(24, 4)
    ..lineTo(19.5, 4)
    ..lineTo(14.5, 9.4)
    ..lineTo(11, 20)
    ..lineTo(18, 14)
    ..lineTo(18, 17.5)
    ..lineTo(16, 21)
    ..lineTo(24, 21)
    ..lineTo(22.3, 17.5)
    ..lineTo(21.8, 7)
    ..close()
    ..addRect(const Rect.fromLTRB(18, 7.2, 20.4, 8.4))
    ..addRect(const Rect.fromLTRB(16.8, 9.6, 20.4, 10.8))
    ..addRect(const Rect.fromLTRB(15.6, 12, 20.4, 13.2));

  @override
  void paint(Canvas canvas, Size size) {
    canvas.save();
    canvas.scale(size.width / 24, size.height / 24);
    canvas.drawPath(_mark, Paint()..color = color);
    canvas.restore();
  }

  @override
  bool shouldRepaint(_MarkPainter oldDelegate) => color != oldDelegate.color;
}

/// An icon the kit paints itself, at the size and in the colour of the
/// Cupertino icon it stands in for.
typedef IconDraw = Widget Function(double size, Color color);

/// The stepped M as an icon: the mark of the Marshal page, on its button,
/// its tab and Factory watch.
///
/// It is the [BrandMark]'s two interlocking halves drawn for an icon's size:
/// the stepped cutouts are under a pixel at 15, and the solid silhouette is
/// far heavier than the line icons beside it, so each half is a stroke, at
/// their weight.
class MarshalIcon extends StatelessWidget {
  const MarshalIcon({super.key, required this.size, required this.color});

  /// For a component's `draw`.
  static Widget draw(double size, Color color) =>
      MarshalIcon(size: size, color: color);

  final double size;
  final Color color;

  @override
  Widget build(BuildContext context) => SizedBox.square(
    dimension: size,
    child: CustomPaint(
      painter: _IconPainter(color, MediaQuery.devicePixelRatioOf(context)),
    ),
  );
}

class _IconPainter extends CustomPainter {
  const _IconPainter(this.color, this.ratio);

  final Color color;
  final double ratio;

  // In a 24 x 24 box: the left half's leg and short diagonal, then the right
  // half's leg and the long diagonal that sweeps under it.
  static const _halves = [
    [
      (1.8, 3.8),
      (5.4, 3.8),
      (12.6, 11.4),
      (11.5, 15.0),
      (4.6, 8.4),
      (4.6, 20.2),
      (1.8, 20.2),
    ],
    [
      (22.2, 3.8),
      (18.6, 3.8),
      (14.5, 8.1),
      (10.7, 19.6),
      (19.4, 11.0),
      (19.4, 20.2),
      (22.2, 20.2),
    ],
  ];

  @override
  void paint(Canvas canvas, Size size) {
    final scale = size.width / 24;
    // Upright and level edges fall on whole device pixels, so they stay crisp.
    double snap(double v) => (v * scale * ratio).round() / ratio;
    final path = Path();
    for (final half in _halves) {
      path.addPolygon([
        for (final (x, y) in half) Offset(snap(x), snap(y)),
      ], true);
    }
    canvas.drawPath(path, Paint()..color = color);
  }

  @override
  bool shouldRepaint(_IconPainter old) =>
      color != old.color || ratio != old.ratio;
}
