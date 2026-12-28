import 'dart:async';

import '../../model/factory_store.dart' show RouteChangeReport;
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/model_choices.dart';
import '../kit/kit.dart';
import '../shared/model_picker_sheet.dart';

/// Shows the change-models sheet (factory-model-routes) and answers what the
/// change did, or null when it was closed without changing anything.
///
/// The result is drawn in the sheet that sent it — where the person acted, as
/// §7 asks — so a refused item's own words are read beside the control that
/// tried it rather than after the sheet has gone.
Future<RouteChangeReport?> showRouteChangeSheet(
  BuildContext context,
  RouteChangeSheet sheet,
) => Sheet.show<RouteChangeReport>(
  context,
  Sheet(title: sheet.title ?? RouteChangeSheet.defaultTitle, child: sheet),
);

/// What one bulk model change asks for and answers (factory-model-routes): a
/// new route for the roles the person names, applied to the work already in
/// flight, and one outcome per item.
///
/// It is the route picker the handoff review uses, for all three roles at once:
/// each role has a `Field` naming its model — typed as `provider/model` or
/// filled by the shared picker — and the primary action states how many work
/// items it reaches before it is pressed.
class RouteChangeSheet extends StatefulWidget {
  const RouteChangeSheet({
    super.key,
    required this.current,
    required this.itemCount,
    this.models = const [],
    this.onSubmit,
    this.state,
    this.report,
    this.initialRole = RouteRole.reviewer,
    this.title,
  });

  /// The sheet's title, named once so the screen, its fixtures and its test
  /// agree.
  static const String defaultTitle = 'Change models';

  /// The title for one item, worded for its own page.
  static const String itemTitle = 'Change this item\u2019s models';

  /// A title of its own, for one item's sheet; null is [title].
  final String? title;

  /// The route each role is on now, as the item the floor has selected holds
  /// it. A role whose typed model matches this is left out of the request, so
  /// only what moved is sent.
  final Map<RouteRole, RouteSpec> current;

  /// How many work items the change reaches: the floor's own in-flight items,
  /// counted from what it already holds rather than by a bridge round trip.
  final int itemCount;

  /// The models the host serves, for the pickers. Empty leaves the field the
  /// only way to name one, which is what an unreadable list is worth.
  final List<ModelChoice> models;

  /// Sends the change and answers what it did. Null draws no primary action, so
  /// a caller with nothing to send with offers no control.
  final Future<RouteChangeReport> Function(Map<RouteRole, RouteSpec> roles)?
  onSubmit;

  /// The data state a fixture pumps the sheet in (§7). Null is the sheet a
  /// person opened, which says what its own fields say.
  final StateKind? state;

  /// A result the sheet opens on, drawn instead of the fields as though the
  /// change had just answered. Null is the sheet a person opened, which has
  /// sent nothing yet.
  final RouteChangeReport? report;

  /// The role the sheet opens on: re-pointing the reviewer is what a change is
  /// usually for, so it is drawn first and its field is the one filled first.
  final RouteRole initialRole;

  @override
  State<RouteChangeSheet> createState() => _RouteChangeSheetState();
}

class _RouteChangeSheetState extends State<RouteChangeSheet> {
  late final Map<RouteRole, TextEditingController> _fields = {
    for (final role in RouteRole.values)
      role: TextEditingController(text: _currentModel(role)),
  };

  /// What one role is on now, as a `provider/model` the field can hold.
  String _currentModel(RouteRole role) => widget.current[role]?.model ?? '';

  /// Whether the change is in flight.
  bool _sending = false;

  /// Why the bridge refused the change, in its own words.
  String? _failure;

  /// What the change did, once it answered.
  late RouteChangeReport? _report = widget.report;

  /// The roles the person moved, in the bridge's own order: a role whose field
  /// names the model it already runs on has not changed and is left out.
  Map<RouteRole, RouteSpec> get _moved {
    final moved = <RouteRole, RouteSpec>{};
    for (final role in RouteRole.values) {
      final typed = _fields[role]!.text.trim();
      if (typed.isEmpty || typed == _currentModel(role)) continue;
      // A model alone is the route: the thinking level belongs to the model
      // the person left, so it is not carried to one they chose.
      moved[role] = RouteSpec(model: typed);
    }
    return moved;
  }

  /// Why a moved role cannot be sent yet: a route is a `provider/model`, and
  /// a bare name is not one the bridge can run.
  String? get _malformed {
    for (final MapEntry(key: role, value: route) in _moved.entries) {
      final (provider, model) = ModelChoice.split(route.model);
      if (provider.isEmpty || model.isEmpty) {
        return '${role.label} needs a model, as provider/model';
      }
    }
    return null;
  }

  /// The roles in the order the sheet draws them: the one it opened on first,
  /// then the rest in the bridge's order.
  List<RouteRole> get _roles => [
    widget.initialRole,
    for (final role in RouteRole.values)
      if (role != widget.initialRole) role,
  ];

  @override
  void dispose() {
    for (final field in _fields.values) {
      field.dispose();
    }
    super.dispose();
  }

  /// Fills [role]'s field from the shared model picker, which is the one the
  /// handoff review uses.
  Future<void> _pick(RouteRole role) async {
    final chosen = await showModelPickerSheet(
      context,
      title: '${role.label} model',
      current: _fields[role]!.text.trim(),
      choices: widget.models,
    );
    if (chosen == null || !mounted) return;
    setState(() => _fields[role]!.text = chosen);
  }

  /// Sends the routes that moved. A refusal is the bridge's own answer, so it
  /// is said here in its words and the action is offered again (§7).
  Future<void> _send() async {
    final send = widget.onSubmit;
    final moved = _moved;
    if (send == null || moved.isEmpty || _malformed != null || _sending) return;
    setState(() {
      _sending = true;
      _failure = null;
    });
    try {
      final report = await send(moved);
      if (!mounted) return;
      setState(() {
        _report = report;
        _sending = false;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _failure = describeFailure(error);
        _sending = false;
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final state = widget.state;
    if (state != null && state != StateKind.stale) return _stateMessage(state);
    final report = _report;
    final body = report != null ? _outcome(report) : _form(context);
    if (state != StateKind.stale) return body;
    // Stale keeps what was last read and marks it (§7): the note sits above
    // whichever body this sheet draws, fields or an answer.
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        const StateMessage.stale(
          age: '4m',
          detail: 'The routes in force may have moved since this was read',
        ),
        const SizedBox(height: Space.s16),
        body,
      ],
    );
  }

  /// The sheet a person fills in: what the change does, one field per role, a
  /// refusal the bridge gave, and the confirm.
  Widget _form(BuildContext context) {
    final e = Ember.of(context);
    final moved = _moved;
    final malformed = _malformed;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(
          'Re-points the models on the work items already in flight. A turn '
          'that is already running keeps the model it started with, and a '
          'question waiting for you still waits.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s16),
        for (final role in _roles) ...[
          _role(context, role),
          const SizedBox(height: Space.s16),
        ],
        if (_failure case final failure?) ...[
          StateMessage.error(
            message: failure,
            retry: StateAction('Try again', onTap: () => unawaited(_send())),
          ),
          const SizedBox(height: Space.s16),
        ],
        _actions(context, moved, malformed),
      ],
    );
  }

  /// One role: what it runs on now, the field that names its new model, and the
  /// control that fills the field from what the host serves.
  Widget _role(BuildContext context, RouteRole role) {
    final e = Ember.of(context);
    final current = widget.current[role];
    final inForce = current == null || current.isEmpty
        ? 'No route: it inherits one'
        : current.label;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text('Now: $inForce', style: e.monoSmall.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Field(
          label: '${role.label} model',
          controller: _fields[role],
          hint: 'provider/model',
          enabled: !_sending,
          onChanged: (_) => setState(() {}),
        ),
        const SizedBox(height: Space.s6),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Choose the ${role.label.toLowerCase()} model',
            onTap: _sending ? null : () => unawaited(_pick(role)),
          ),
        ),
      ],
    );
  }

  /// The confirm step and the way out: the primary names how many work items
  /// it reaches, and is drawn disabled — with its reason in a tip — until a
  /// role has moved and can be run (§9).
  Widget _actions(
    BuildContext context,
    Map<RouteRole, RouteSpec> moved,
    String? malformed,
  ) {
    final send = widget.onSubmit;
    final count = widget.itemCount;
    final label = count == 1
        ? (widget.title == null ? 'Change 1 work item' : 'Change this item')
        : count > 1
        ? 'Change $count work items'
        : 'Change the models';
    final why = send == null
        ? 'This host cannot take a route change'
        : malformed ??
              (moved.isEmpty
                  ? 'Name a model for at least one role first'
                  : null);
    final primary = Btn.primary(
      _sending ? 'Changing…' : label,
      onTap: why == null && !_sending ? () => unawaited(_send()) : null,
    );
    return Wrap(
      spacing: Space.s8,
      runSpacing: Space.s8,
      children: [
        if (why == null) primary else Tip(message: why, child: primary),
        Btn('Close', onTap: () => Navigator.of(context).maybePop(_report)),
      ],
    );
  }

  /// What the change did, drawn where the person sent it: the counts, then
  /// every refused item in the bridge's own words with the action offered
  /// again.
  Widget _outcome(RouteChangeReport report) => RouteChangeOutcome(
    report: report,
    onRetry: widget.onSubmit == null ? null : () => unawaited(_send()),
    onClose: () => Navigator.of(context).maybePop(report),
  );

  /// One §7 state, shown where the fields would be: a sheet whose host or
  /// routes could not be read has nothing to fill in.
  Widget _stateMessage(StateKind state) {
    final close = StateAction(
      'Close',
      onTap: () => Navigator.of(context).maybePop(),
    );
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 5),
      StateKind.empty => StateMessage.empty(
        message: 'Nothing is in flight, so there is no route to change.',
        action: close,
      ),
      StateKind.stale => const StateMessage.stale(age: '4m'),
      StateKind.error => StateMessage.error(
        message: _failure ?? 'The routes could not be read.',
        retry: close,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: 'the host',
        lastSeen: '4m',
        action: close,
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.planned => StateMessage.planned(
        name: widget.title ?? RouteChangeSheet.defaultTitle,
        note: 'Not built yet',
      ),
    };
  }
}

/// What a bulk model change did, in the words a person reads: how many work
/// items moved, how many were already there, how many were skipped, and every
/// refusal in the bridge's own words.
///
/// It is the only result surface (design-system.md §5: §7 states are shown with
/// `StateMessage`), so the sheet that sent the change and the floor that
/// reports it draw the same one.
class RouteChangeOutcome extends StatelessWidget {
  const RouteChangeOutcome({
    super.key,
    required this.report,
    this.onRetry,
    this.onClose,
  });

  final RouteChangeReport report;

  /// Sends the same change again, offered beside a refusal. Null draws no
  /// retry, for a result read after the sheet that sent it has gone.
  final VoidCallback? onRetry;

  /// Leaves the surface showing this, offered where a sheet is what drew it.
  final VoidCallback? onClose;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final retry = onRetry;
    final close = onClose;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(_counts, style: e.body),
        if (report.refusals.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          // The refusals are the only thing here that needs the person, so they
          // are the one thing drawn in the error colour, in the bridge's words.
          StateMessage.error(
            message: _refusedWords,
            retry: StateAction(
              'Change the models again',
              onTap: retry ?? close ?? () {},
            ),
          ),
        ],
        if (close != null) ...[
          const SizedBox(height: Space.s16),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn('Close', onTap: close),
          ),
        ],
      ],
    );
  }

  /// The counts, in the order they matter: what moved, what was already there,
  /// what was skipped, and what was refused.
  String get _counts {
    final parts = <String>[
      _count(report.changed, 'changed'),
      _count(report.unchanged, 'already on that model'),
      _count(report.skipped, 'skipped'),
      _count(report.refused, 'refused'),
    ];
    return parts.join(', ');
  }

  static String _count(int n, String words) =>
      n == 1 ? '1 work item $words' : '$n work items $words';

  /// Every refused item and its reason, as one sentence the error row can
  /// carry: the item it is about, then what the bridge said.
  String get _refusedWords => [
    for (final refusal in report.refusals)
      '${refusal.itemID}: ${refusal.reason}',
  ].join('; ');
}
