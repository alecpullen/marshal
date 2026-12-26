import '../../model/host_grants_model.dart';
import '../kit/kit.dart';

/// What the confirmation says revoking does (multi-host factory design H4,
/// H9): a running worker on this host is stopped with its grant, and nothing
/// already published is taken back.
const revokeHostGrantBody =
    'Revoking stops the factory work this home is running on this host, and '
    'its new work is refused here. What it already published stays.';

/// Asks whether to revoke one origin's factory work on this host, and answers
/// true only when the person confirmed it. A dismissed sheet is no.
Future<bool> confirmRevokeHostGrant(
  BuildContext context, {
  required String origin,
  required String projectID,
}) async {
  final revoke = await Sheet.show<bool>(
    context,
    Sheet(
      title: 'Revoke factory work from $origin?',
      actions: [
        Btn.primary(
          'Revoke the grant',
          onTap: () => Navigator.maybePop(context, true),
        ),
        Btn('Keep the grant', onTap: () => Navigator.maybePop(context, false)),
      ],
      child: Text(revokeHostGrantBody, style: Ember.of(context).body),
    ),
  );
  return revoke == true;
}

/// Settings › Factory's grants: the factory work this host's owner has
/// granted to other homes, per origin and project (multi-host factory design
/// H4, H9).
///
/// The owner sees, for each origin and project, whether factory work is
/// granted, and can grant it or revoke it. Revoking stops the origin's
/// running workers on this host, so it is confirmed first.
class HostGrantsBlock extends StatefulWidget {
  const HostGrantsBlock({super.key, required this.model, this.state});

  final HostGrantsModel model;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  @override
  State<HostGrantsBlock> createState() => _HostGrantsBlockState();
}

class _HostGrantsBlockState extends State<HostGrantsBlock> {
  final _origin = TextEditingController();
  final _project = TextEditingController();

  @override
  void dispose() {
    _origin.dispose();
    _project.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.model,
      builder: (context, _) => Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: _content(context),
      ),
    );
  }

  List<Widget> _content(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final retry = StateAction('Read the grants again', onTap: model.load);
    final loaded = model.loaded;
    final unavailable = model.unavailable;
    final switchState = widget.state;
    final Widget body;
    if (switchState == StateKind.loading && !loaded) {
      body = const StateMessage.loading(shape: LoadingShape.fields, lines: 3);
    } else if (switchState == StateKind.unauthorized) {
      body = const StateMessage.unauthorized();
    } else if (unavailable || switchState == StateKind.unavailable) {
      body = StateMessage.unavailable(
        host: 'This daemon',
        lastSeen: 'a minute',
        action: retry,
      );
    } else if (model.error != null && !loaded) {
      body = StateMessage.error(message: model.error!, retry: retry);
    } else if (!loaded) {
      body = const StateMessage.loading(shape: LoadingShape.fields, lines: 3);
    } else if (model.rows.isEmpty) {
      body = StateMessage.empty(
        message:
            'No home has been granted factory work on this host, so no '
            'other daemon runs workers here.',
        action: retry,
      );
    } else {
      body = Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          for (final row in model.rows) ...[
            _grantRow(context, row),
            const SizedBox(height: Space.s8),
          ],
        ],
      );
    }
    return [
      Text('Factory work from other homes', style: e.small.tint(e.muted)),
      const SizedBox(height: Space.s8),
      Text(
        'A home whose owner grants it runs its factory workers and their '
        'checkouts on this host, for the one project the grant names.',
        style: e.body.tint(e.muted),
      ),
      const SizedBox(height: Space.s12),
      if (switchState == StateKind.stale) ...[
        const StateMessage.stale(age: 'a minute'),
        const SizedBox(height: Space.s12),
      ],
      body,
      // What the last grant or revocation did, shown whether or not the host
      // has any grants yet: a refusal on a host with no rows must not vanish.
      if (model.failure != null) ...[
        const SizedBox(height: Space.s8),
        Text(model.failure!, style: e.small.tint(e.err)),
      ],
      if (loaded && !unavailable) ...[
        const SizedBox(height: Space.s20),
        _grantForm(context),
      ],
    ];
  }

  Widget _grantRow(BuildContext context, HostGrantRow row) {
    final e = Ember.of(context);
    final model = widget.model;
    final origin = row.origin.trim().isEmpty
        ? 'an unnamed home'
        : row.origin.trim();
    final project = row.projectID.trim().isEmpty
        ? 'no project named'
        : row.projectID.trim();
    return Box(
      child: Padding(
        padding: const EdgeInsets.all(Space.s12),
        child: Row(
          children: [
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(
                    origin,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.bodyStrong,
                  ),
                  const SizedBox(height: Space.s2),
                  Text(
                    project,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(e.muted),
                  ),
                  const SizedBox(height: Space.s4),
                  Text(
                    row.words,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: e.small.tint(row.granted ? e.ok : e.muted),
                  ),
                ],
              ),
            ),
            if (row.canRevoke) ...[
              const SizedBox(width: Space.s8),
              Btn('Revoke', onTap: model.busy ? null : () => _revoke(row)),
            ],
          ],
        ),
      ),
    );
  }

  Widget _grantForm(BuildContext context) {
    final model = widget.model;
    final ready =
        _origin.text.trim().isNotEmpty &&
        _project.text.trim().isNotEmpty &&
        !model.busy;
    return Box(
      child: Padding(
        padding: const EdgeInsets.all(Space.s12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            Text('Grant factory work to a home', style: Ember.of(context).body),
            const SizedBox(height: Space.s12),
            Field(
              label: 'Home',
              hint: 'the home daemon\'s instance identity',
              controller: _origin,
              enabled: !model.busy,
              onChanged: (_) => setState(() {}),
            ),
            const SizedBox(height: Space.s12),
            Field(
              label: 'Project',
              hint: 'a project this host holds',
              controller: _project,
              enabled: !model.busy,
              onChanged: (_) => setState(() {}),
            ),
            const SizedBox(height: Space.s16),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn.primary(
                model.busy ? 'Granting' : 'Grant factory work',
                onTap: ready ? _grant : null,
              ),
            ),
          ],
        ),
      ),
    );
  }

  Future<void> _grant() async {
    final done = await widget.model.grant(
      origin: _origin.text,
      projectID: _project.text,
    );
    if (done && mounted) {
      _origin.clear();
      _project.clear();
      setState(() {});
    }
  }

  Future<void> _revoke(HostGrantRow row) async {
    final confirmed = await confirmRevokeHostGrant(
      context,
      origin: row.origin.trim().isEmpty ? 'this home' : row.origin.trim(),
      projectID: row.projectID.trim(),
    );
    if (!confirmed || !mounted) return;
    await widget.model.revoke(row.id);
  }
}
