import '../../model/worker_follow.dart';
import '../kit/kit.dart';

/// Keeps a [WorkerFollower] running while it is on screen, and draws again
/// when the route answers or the item moves.
class FollowedWorker extends StatefulWidget {
  const FollowedWorker({
    super.key,
    required this.create,
    required this.builder,
  });

  /// Builds the follower, once; this widget starts and disposes it.
  final WorkerFollower Function() create;

  final Widget Function(BuildContext context, WorkerFollower follower) builder;

  @override
  State<FollowedWorker> createState() => _FollowedWorkerState();
}

class _FollowedWorkerState extends State<FollowedWorker> {
  late final WorkerFollower _follower = widget.create();

  @override
  void initState() {
    super.initState();
    _follower.start();
  }

  @override
  void dispose() {
    _follower.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: Listenable.merge([_follower.store, ?_follower.factory]),
    builder: (context, _) => widget.builder(context, _follower),
  );
}
