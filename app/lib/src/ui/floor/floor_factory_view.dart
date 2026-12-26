import '../../model/floor_timeline_model.dart';
import '../kit/kit.dart';
import 'floor_graph.dart';
import 'floor_timeline.dart';

/// The factory as a whole (work-one-list N7): the timeline, then what waits
/// for what. Each part has its own states.
class FloorFactoryView extends StatelessWidget {
  const FloorFactoryView({
    super.key,
    required this.timeline,
    required this.graph,
    required this.range,
    this.onRange,
  });

  final Widget timeline;
  final FloorGraph graph;
  final FloorRange range;
  final ValueChanged<FloorRange>? onRange;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return SingleChildScrollView(
      padding: const EdgeInsets.all(Space.s16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              Expanded(child: Text('Timeline', style: e.title)),
              Wrap(
                spacing: Space.s8,
                runSpacing: Space.s8,
                children: [
                  for (final value in FloorRange.values)
                    _segment(context, value),
                ],
              ),
            ],
          ),
          const SizedBox(height: Space.s12),
          timeline,
          const SizedBox(height: Space.s24),
          Text('What waits for what', style: e.title),
          const SizedBox(height: Space.s12),
          graph,
        ],
      ),
    );
  }

  Widget _segment(BuildContext context, FloorRange value) {
    final chosen = value == range;
    final label = floorRangeWords(value);
    final onTap = onRange == null ? null : () => onRange!(value);
    final button = chosen
        ? Btn.primary(label, onTap: onTap)
        : Btn(label, onTap: onTap);
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    return narrow
        ? SizedBox(height: Sizes.touch, child: button)
        : Align(alignment: Alignment.centerLeft, child: button);
  }
}
