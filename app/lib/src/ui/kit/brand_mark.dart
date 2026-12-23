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
