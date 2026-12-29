import 'dart:async';

import '../../model/remove_project_model.dart';
import '../kit/kit.dart';

/// The confirmation that removes [name] from this Studio: what that does,
/// what blocks it, and how it ended (docs/remove-project/feature-spec.md).
///
/// The sheet follows the model, so a refusal, a 409 that names open work and
/// the removal itself are drawn as they arrive. Pressing an open item calls
/// [onOpenItem] and closes the sheet; a successful removal closes the sheet
/// and calls [onRemoved] once.
Future<void> showRemoveProjectSheet(
  BuildContext context,
  RemoveProjectModel model, {
  required String name,
  required void Function(String itemId) onOpenItem,
  required VoidCallback onRemoved,
}) async {
  unawaited(model.load());
  var popped = false;
  await Sheet.showLive<void>(
    context,
    listenable: model,
    build: (sheetContext) {
      if (model.state == RemoveProjectState.removed && !popped) {
        popped = true;
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (sheetContext.mounted) Navigator.of(sheetContext).maybePop();
        });
      }
      return _sheetFor(sheetContext, model, name: name, onOpenItem: onOpenItem);
    },
  );
  if (model.state == RemoveProjectState.removed) onRemoved();
  // A sheet dismissed while the removal is still on its way: the daemon may
  // yet remove the project, so wait for the model to settle first. Otherwise
  // the sheet closes, the caller disposes the model, and the notice and the
  // move to Work are lost even though the project went.
  if (model.state == RemoveProjectState.removing) {
    final settled = Completer<void>();
    void watch() {
      if (model.state != RemoveProjectState.removing && !settled.isCompleted) {
        settled.complete();
      }
    }

    model.addListener(watch);
    try {
      await settled.future;
    } finally {
      model.removeListener(watch);
    }
    if (model.state == RemoveProjectState.removed) onRemoved();
  }
}

/// The removal confirmation's sheet as it stands for [model], without opening
/// a route: [showRemoveProjectSheet] draws this inside `Sheet.showLive`, and
/// the screen registry pumps it in place.
class RemoveProjectSheet extends StatelessWidget {
  const RemoveProjectSheet({
    super.key,
    required this.model,
    required this.name,
    this.onOpenItem,
  });

  final RemoveProjectModel model;
  final String name;

  /// Opens the work item an open-work row names. Null does nothing.
  final void Function(String itemId)? onOpenItem;

  @override
  Widget build(BuildContext context) =>
      _sheetFor(context, model, name: name, onOpenItem: onOpenItem ?? (_) {});
}

Sheet _sheetFor(
  BuildContext context,
  RemoveProjectModel model, {
  required String name,
  required void Function(String itemId) onOpenItem,
}) {
  final blocked = model.state == RemoveProjectState.blocked;
  return Sheet(
    title: blocked
        ? '$name still has open work'
        : 'Remove $name from the Studio?',
    actions: _actions(context, model),
    child: _body(context, model, name: name, onOpenItem: onOpenItem),
  );
}

List<Widget> _actions(BuildContext context, RemoveProjectModel model) {
  void close() => Navigator.of(context).maybePop();
  return switch (model.state) {
    RemoveProjectState.removing => const [Btn('Removing…')],
    RemoveProjectState.blocked => [Btn('Close', onTap: close)],
    RemoveProjectState.failed => [
      Btn('Try again', onTap: () => unawaited(model.remove())),
      Btn('Cancel', onTap: close),
    ],
    RemoveProjectState.ready => [
      Btn('Remove from Studio', onTap: () => unawaited(model.remove())),
      Btn('Cancel', onTap: close),
    ],
    RemoveProjectState.loading ||
    RemoveProjectState.unread ||
    RemoveProjectState.removed => const [],
  };
}

Widget _body(
  BuildContext context,
  RemoveProjectModel model, {
  required String name,
  required void Function(String itemId) onOpenItem,
}) {
  final e = Ember.of(context);
  final removal = model.removal;
  switch (model.state) {
    case RemoveProjectState.loading:
      return const StateMessage.loading(lines: 4);
    case RemoveProjectState.unread:
      return StateMessage.error(
        message: model.failure ?? 'The project could not be read.',
        retry: StateAction('Try again', onTap: () => unawaited(model.load())),
      );
    case RemoveProjectState.blocked:
      final items = removal?.openItems ?? const <ProjectRemovalItem>[];
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            'Finish or close these first. Closing one keeps its branch and '
            'pull request.',
            style: e.body,
          ),
          const SizedBox(height: Space.s16),
          Rows([
            for (final item in items)
              RowItem(
                name: item.title,
                description: '',
                value: _stateWords(item.state),
                onTap: () {
                  Navigator.of(context).maybePop();
                  onOpenItem(item.id);
                },
              ),
          ]),
        ],
      );
    case RemoveProjectState.removed:
      return StateMessage.empty(message: 'Removed $name from the Studio.');
    case RemoveProjectState.ready:
    case RemoveProjectState.removing:
    case RemoveProjectState.failed:
      final facts = <Fact>[
        if (removal != null && removal.agents.isNotEmpty)
          Fact('Stops', _stopsWords(removal.agents)),
        if (removal != null && _hiddenWords(removal).isNotEmpty)
          Fact('Hidden', _hiddenWords(removal)),
        if (removal != null && removal.accessEnds)
          const Fact(
            'Ends',
            'Access outside apps have to it. You give that again yourself',
          ),
        const Fact(
          'Stays',
          'The folder, its branches and its open pull requests',
        ),
      ];
      final repos = removal?.repos ?? const <ProjectRemovalRepo>[];
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            'Everyone who uses this Studio stops seeing it. Adding it again '
            'brings back its work, threads and settings.',
            style: e.body,
          ),
          const SizedBox(height: Space.s16),
          FactList(facts: facts),
          if (repos.isNotEmpty) ...[
            const SizedBox(height: Space.s16),
            const Hairline(),
            const SizedBox(height: Space.s8),
            TickRow(
              label: 'Also disconnect its repository',
              description: _disconnectNote(repos),
              value: model.disconnect,
              // A request already sent carries the old choice, so the box is
              // not live while the removal is on its way.
              onChanged: model.state == RemoveProjectState.removing
                  ? null
                  : (value) => model.disconnect = value,
            ),
          ],
          if (model.state == RemoveProjectState.failed) ...[
            const SizedBox(height: Space.s16),
            Text(
              'Not removed. ${model.failure ?? ''}'.trim(),
              style: e.body.tint(e.err),
            ),
          ],
        ],
      );
  }
}

/// What removing the project stops: its agents by name for one or two, or
/// their number when there are more.
String _stopsWords(List<String> agents) {
  if (agents.length > 2) return '${agents.length} idle agents';
  if (agents.length == 1) return '1 idle agent, “${agents.single}”';
  return '2 idle agents, “${agents[0]}” and “${agents[1]}”';
}

/// What it hides: the finished work items and threads, each left out when
/// there is none.
String _hiddenWords(ProjectRemoval removal) {
  final parts = <String>[];
  if (removal.finishedItems > 0) {
    parts.add(
      '${removal.finishedItems} finished work '
      '${removal.finishedItems == 1 ? 'item' : 'items'}',
    );
  }
  if (removal.threads > 0) {
    parts.add(
      '${removal.threads} ${removal.threads == 1 ? 'thread' : 'threads'}',
    );
  }
  return parts.join(', ');
}

/// What the tick box says deleting the token does, and what it does not.
String _disconnectNote(List<ProjectRemovalRepo> repos) {
  final String what;
  if (repos.length == 1) {
    final label = _repoLabel(repos.single.url);
    what = label.isEmpty
        ? 'the token saved for its repository'
        : 'the token saved for $label';
  } else {
    what = 'the tokens saved for its repositories';
  }
  return 'Deletes $what. Nothing changes at the forge, and adding the project '
      'back asks for a token again.';
}

/// An owner/name slug for a repository address, or its host's path when it
/// has fewer segments. Handles both URLs and scp-style `git@host:owner/name`.
String _repoLabel(String url) {
  final parsed = Uri.tryParse(url);
  var path = parsed?.path ?? '';
  if (path.isEmpty) {
    // `git@github.com:owner/name.git`: no scheme, so the URI has no path.
    final colon = url.indexOf(':');
    path = colon >= 0 ? url.substring(colon + 1) : url;
  }
  path = path.replaceAll(RegExp(r'/+$'), '');
  final parts = path.split('/').where((part) => part.isNotEmpty).toList();
  if (parts.isEmpty) return '';
  var last = parts.last;
  if (last.endsWith('.git')) last = last.substring(0, last.length - 4);
  if (parts.length >= 2) return '${parts[parts.length - 2]}/$last';
  return last;
}

/// Where an open work item stands, in the Studio's words.
String _stateWords(String state) => switch (state.trim()) {
  'draft' => 'Draft',
  'queued' => 'Queued',
  'implementing' || 'implement' => 'Building',
  'reviewing' || 'review' => 'Reviewing',
  'ready' => 'Ready to merge',
  'checking' => 'Checks',
  'repairing' => 'Repairing',
  'recovering' => 'Recovering',
  'stopped' => 'Stopped',
  'needs_input' => 'Needs you',
  final other when other.isNotEmpty =>
    other[0].toUpperCase() + other.substring(1).replaceAll('_', ' '),
  _ => 'Open',
};
