import 'dart:async';

import '../../model/disk_model.dart';
import '../kit/kit.dart';

/// The disk the host's daemon uses, on Settings' Factory page: what is held,
/// against the budget, and the prune that frees what nothing refers to.
class DiskBlock extends StatelessWidget {
  const DiskBlock({super.key, required this.model});

  final DiskModel model;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: model,
    builder: (context, _) => Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Label('Disk'),
        const SizedBox(height: Space.s8),
        ..._content(context),
      ],
    ),
  );

  List<Widget> _content(BuildContext context) {
    final e = Ember.of(context);
    final disk = model.status;
    final again = StateAction(
      'Try again',
      onTap: () => unawaited(model.load()),
    );
    final error = model.error;
    if (disk == null) {
      if (!model.loaded) return const [StateMessage.loading(lines: 2)];
      return [
        error == null
            ? const StateMessage.empty(
                message: 'This host reports no disk use.',
              )
            : StateMessage.error(message: error, retry: again),
      ];
    }
    final measuring = disk.measuring == true;
    final pruned = model.pruned;
    return [
      if (error != null) ...[
        StateMessage.error(message: error, retry: again),
        const SizedBox(height: Space.s8),
      ],
      Box(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              measuring && disk.total == 0
                  ? 'Measuring the state directory\u2026'
                  : '${diskBytes(disk.total)} of ${disk.budgetMB} MB'
                        '${measuring ? ', measuring again' : ''}',
              style: e.bodyStrong,
            ),
            const SizedBox(height: Space.s12),
            PropertyList(
              spread: true,
              properties: [
                Property('Mirrors', diskBytes(disk.repos)),
                Property('Work directories', diskBytes(disk.work)),
                Property('Factory checkouts', diskBytes(disk.factoryLive)),
                Property(
                  'Awaiting retirement',
                  diskBytes(disk.factoryAwaiting),
                ),
                Property(
                  'Free',
                  disk.freeKnown
                      ? '${diskBytes(disk.free)} above a '
                            '${diskBytes(disk.floor)} floor'
                      : 'not measurable on this host',
                ),
                if (pruned != null)
                  Property(
                    'Last prune',
                    'freed ${diskBytes(pruned.reclaimed)}',
                    note: pruned.warning,
                  ),
              ],
            ),
            const SizedBox(height: Space.s12),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Prune\u2026',
                onTap: model.pruning ? null : () => unawaited(_prune(context)),
              ),
            ),
          ],
        ),
      ),
    ];
  }

  /// Confirms the prune, naming what goes and what stays, and then runs it.
  Future<void> _prune(BuildContext context) async {
    final confirmed = await Sheet.show<bool>(
      context,
      Sheet(
        title: 'Prune the disk',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            const Text('Prune removes only what nothing refers to:'),
            const SizedBox(height: Space.s8),
            const Text('\u00B7 mirror checkouts no project names any more'),
            const Text('\u00B7 work directories whose agent is gone'),
            const SizedBox(height: Space.s8),
            const Text(
              'What a project, an agent or a pool still uses is kept.',
            ),
            const SizedBox(height: Space.s16),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn.primary(
                'Prune',
                onTap: () => Navigator.maybePop(context, true),
              ),
            ),
          ],
        ),
      ),
    );
    if (confirmed == true) await model.prune();
  }
}
