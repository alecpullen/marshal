import '../../model/fleet_store.dart' show describeFailure;
import '../../model/work_item_model.dart' show FactoryOptionalCheck;
import '../kit/kit.dart';

/// A check the project doesn't require that is all an item waits for, with the
/// button that stops the project waiting for it (spec N3).
class OptionalCheckBlock extends StatefulWidget {
  const OptionalCheckBlock({
    super.key,
    required this.check,
    required this.now,
    this.onDoNotWait,
  });

  final FactoryOptionalCheck check;
  final DateTime now;

  /// Null when this person cannot change the project's settings here.
  final Future<void> Function()? onDoNotWait;

  @override
  State<OptionalCheckBlock> createState() => _OptionalCheckBlockState();
}

class _OptionalCheckBlockState extends State<OptionalCheckBlock> {
  bool _busy = false;
  bool _done = false;
  String? _error;

  String get _title {
    final name = widget.check.key.name.trim();
    return name.isEmpty
        ? "Waiting for a check this project doesn't require"
        : "Waiting for $name, which this project doesn't require";
  }

  String? get _carriesOn {
    final until = DateTime.tryParse(widget.check.until ?? '');
    if (until == null) return null;
    final remaining = until.difference(widget.now);
    if (remaining.inSeconds <= 0) return null;
    final minutes = (remaining.inSeconds / 60).ceil();
    return 'If it never reports, the factory carries on by itself in '
        '${minutes == 1 ? '1 minute' : '$minutes minutes'}.';
  }

  Future<void> _attempt() async {
    final write = widget.onDoNotWait;
    if (write == null || _busy) return;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await write();
      if (!mounted) return;
      setState(() {
        _busy = false;
        _done = true;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = describeFailure(error);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final muted = e.small.tint(e.muted);
    final carriesOn = _carriesOn;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(_title, style: e.bodyStrong),
        if (carriesOn != null) ...[
          const SizedBox(height: Space.s4),
          Text(carriesOn, style: muted),
        ],
        if (widget.onDoNotWait != null && !_done) ...[
          const SizedBox(height: Space.s12),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              "Don't wait for this check",
              onTap: _busy ? null : _attempt,
            ),
          ),
          if (_error != null) ...[
            const SizedBox(height: Space.s8),
            Text(_error!, style: e.small.tint(e.err)),
          ],
        ],
        if (_done) ...[
          const SizedBox(height: Space.s12),
          Text(
            'The factory carries on the next time it reads the checks.',
            style: muted,
          ),
        ],
        const SizedBox(height: Space.s8),
        Text(
          "This is for every item in this project. You can undo it in the "
          "project's defaults.",
          style: muted,
        ),
      ],
    );
  }
}
