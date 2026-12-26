import 'dart:async';

import '../../model/connections_model.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/provider_usage_model.dart';
import '../automations/confirm_action.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';
import 'connection_forms.dart';
import 'subscription_sheet.dart';
import 'webhook_setup.dart';

/// Settings' Connections section (F7 decision 7): the repositories Marshal
/// pushes to, and the model providers it runs on — and, from here, how each
/// is connected.
///
/// Every row leads with what is wrong when something is: a repository with no
/// credential cannot push, and says so in its row, not after it is opened.
/// A repository and a provider are added from the foot of the list, and a
/// repository's credential, a provider's key and their removal are in the
/// row's detail. Keys and tokens go one way: nothing here reads them back.
class ConnectionsSection extends StatelessWidget {
  const ConnectionsSection({
    super.key,
    required this.model,
    this.state,
    this.onChanged,
  });

  final ConnectionsModel model;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  /// Called when the host holds a provider the setup sheet created, so the
  /// shell reads this host's Models and routing rows again: the same host's
  /// catalog, with the key row and the discovered models.
  final VoidCallback? onChanged;

  /// Whether this host can be written now: a model without a bridge is
  /// read-only, and a stale, unauthorized or unavailable host has no
  /// confirmed write. The rows stay visible; the add is disabled.
  bool get _canAddProvider =>
      providerSetupWritable(canWrite: model.canWrite, state: state);

  @override
  Widget build(BuildContext context) {
    // Listening here, not only in the page, so the note above the rows is
    // drawn again when a fix removes the last thing it counted.
    return AnimatedBuilder(
      animation: model,
      builder: (context, _) => _page(context),
    );
  }

  /// Opens the one setup sheet Models and routing opens too, on this host's
  /// model, and opens a taken name's detail so the person verifies it there.
  Future<void> _addProvider(BuildContext context) async {
    final result = await showProviderSheet(
      context,
      model,
      host: model.host,
      enabled: _canAddProvider,
      onChanged: onChanged,
    );
    final open = result.open;
    if (open == null || !context.mounted) return;
    for (final connection in model.items) {
      if (connection.isProvider && connection.id == open) {
        openSectionDetail<Connection>(
          context,
          model: model,
          item: connection,
          title: connection.name,
          readOnly: true,
          detail: (context, connection) =>
              _ProviderDetail(model: model, connection: connection),
        );
        return;
      }
    }
  }

  Widget _page(BuildContext context) {
    final attention = model.items
        .where((connection) => connection.needsAttention)
        .length;
    return SectionPage<Connection>(
      title: 'Connections',
      subtitle: 'The repositories Marshal pushes to, and the model providers it runs on',
      model: model,
      state: state,
      readOnly: true,
      actions: [
        Btn(
          'Add provider',
          onTap: _canAddProvider
              ? () => unawaited(_addProvider(context))
              : null,
          reason: _canAddProvider
              ? null
              : model.canWrite
              ? 'Connect to this host before adding a provider'
              : 'This host is read-only',
        ),
      ],
      emptyMessage:
          'Nothing is connected yet. Connect a repository to let Marshal push '
          'to it, and a provider to give it a model to run.',
      emptyAction: model.canWrite
          ? StateAction(
              'Connect a repository',
              onTap: () =>
                  unawaited(showConnectRepositorySheet(context, model)),
            )
          : null,
      group: (connection) =>
          connection.isProvider ? 'Model providers' : 'Repositories',
      header: [if (attention > 0) _AttentionNote(attention)],
      row: (connection, onTap) {
        final control = _rowControl(context, connection);
        final subscription = connection.isProvider && connection.signIn != null;
        return RowItem(
          name: connection.name,
          description: subscription ? connection.value : connection.description,
          value: subscription || control != null ? null : connection.value,
          control: control,
          onTap: onTap,
        );
      },
      footer: [
        Rows([
          if (model.canWrite)
            RowItem(
              name: 'Connect a repository',
              description: _repositoryHint,
              onTap: () =>
                  unawaited(showConnectRepositorySheet(context, model)),
            )
          else
            const RowItem.planned(
              name: 'Connect a repository',
              description: _repositoryHint,
            ),
        ]),
      ],
      detail: (context, connection) => connection.isProvider
          ? _ProviderDetail(model: model, connection: connection)
          : _ForgeDetail(model: model, connection: connection),
    );
  }

  static const _repositoryHint =
      'A repository Marshal can read issues from and push branches to';

  /// A subscription row's action: Sign out when it is signed in, Sign in again
  /// when it is not. Waiting and unknown states leave the row without one.
  Widget? _rowControl(BuildContext context, Connection connection) {
    if (!connection.isProvider) return null;
    final signIn = connection.signIn;
    if (signIn == null) return null;
    return switch (signIn.state) {
      'in' => Btn(
        'Sign out',
        onTap: () =>
            unawaited(confirmSubscriptionSignOut(context, model, connection)),
      ),
      'out' || 'failed' => Btn.primary(
        'Sign in again',
        onTap: () =>
            unawaited(openSubscriptionSignIn(context, model, connection)),
      ),
      _ => null,
    };
  }
}

/// Opens the subscription sign-in for [connection] on this model's host, and
/// reads the section again once it is signed in.
Future<void> openSubscriptionSignIn(
  BuildContext context,
  ConnectionsModel model,
  Connection connection,
) async {
  final signedIn = await showSubscriptionSheet(
    context,
    model,
    name: connection.id,
    host: model.host,
  );
  if (!signedIn) return;
  await model.load();
}

/// Asks before signing [connection] out on this host, with the words that say
/// what is lost and that the sign-out is this host's alone.
Future<void> confirmSubscriptionSignOut(
  BuildContext context,
  ConnectionsModel model,
  Connection connection,
) async {
  final host = model.host.isEmpty ? 'this host' : model.host;
  final confirmed = await Sheet.show<bool>(
    context,
    Sheet(
      title: 'Sign out of ${connection.name}?',
      child: Builder(
        builder: (sheetContext) => ConfirmAction(
          question: 'Sign out of ${connection.name}?',
          loss:
              'Work that uses it waits until someone signs in again. This '
              'signs out on $host only.',
          confirmLabel: 'Sign out',
          onConfirm: () => Navigator.of(sheetContext).pop(true),
          onCancel: () => Navigator.of(sheetContext).pop(false),
        ),
      ),
    ),
  );
  if (confirmed == true) {
    try {
      await model.signOutProvider(connection.id);
    } catch (error) {
      // The word that sign-out failed, shown in a sheet of its own: the row
      // stays as it says it is, signed in.
      if (!context.mounted) return;
      final retryContext = context;
      await Sheet.show<void>(
        context,
        Sheet(
          title: 'The sign-out did not finish',
          actions: [Btn('Close', onTap: () => Navigator.of(context).pop())],
          child: Builder(
            builder: (sheetContext) => StateMessage.error(
              message: describeFailure(error),
              retry: StateAction(
                'Try again',
                onTap: () {
                  Navigator.of(sheetContext).pop();
                  if (retryContext.mounted) {
                    unawaited(
                      confirmSubscriptionSignOut(
                        retryContext,
                        model,
                        connection,
                      ),
                    );
                  }
                },
              ),
            ),
          ),
        ),
      );
    }
  }
}

/// One model provider's plan usage, in its detail (usage UI design §2.6): a
/// `Meter` per window (`Meter.fault` when the window is limited or at 90% or
/// more), each window's reset time, a line per balance, the reading's age and
/// the sentence its last read failed with.
class _PlanUsage extends StatelessWidget {
  const _PlanUsage({required this.connection, required this.now});

  final Connection connection;
  final DateTime now;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final age = connection.usageAge;
    final sentence = connection.usageError;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final window in connection.windows) ...[
          _windowMeter(window),
          if (planWindowReset(window, now) case final reset?) ...[
            const SizedBox(height: Space.s2),
            Text('Resets $reset', style: e.small.tint(e.muted)),
          ],
          const SizedBox(height: Space.s8),
        ],
        for (final balance in connection.balances) ...[
          Text(_balanceWords(balance), style: e.monoSmall.tint(e.muted)),
          const SizedBox(height: Space.s4),
        ],
        if (age != null && age.isNotEmpty)
          Text('Read $age ago', style: e.small.tint(e.muted)),
        if (sentence != null && sentence.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Text('The last read failed: $sentence', style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  Widget _windowMeter(UsageWindow window) {
    final share = window.used.clamp(0.0, 1.0);
    final value = '${(share * 100).round()}%';
    final tip = '${window.label}: $value';
    if (window.limited == true || share >= 0.9) {
      return Meter.fault(
        label: window.label,
        value: value,
        fraction: share,
        tooltip: tip,
      );
    }
    return Meter(
      label: window.label,
      value: value,
      fraction: share,
      tooltip: tip,
    );
  }

  static String _balanceWords(UsageBalance balance) {
    final rounded = balance.remaining == balance.remaining.roundToDouble()
        ? balance.remaining.toStringAsFixed(0)
        : balance.remaining.toStringAsFixed(2);
    final code = (balance.currency ?? '').toUpperCase();
    final money = code.isEmpty || code == 'USD'
        ? '\$$rounded'
        : '$rounded $code';
    final name = balance.label.isEmpty
        ? 'Balance'
        : '${balance.label[0].toUpperCase()}${balance.label.substring(1)}';
    return '$name $money';
  }
}

/// The line above the rows when something needs the person: how many
/// connections, and that each row says what.
class _AttentionNote extends StatelessWidget {
  const _AttentionNote(this.count);

  final int count;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Box(
      tone: BoxTone.attention,
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Padding(
            padding: const EdgeInsets.only(top: Space.s2),
            child: Icon(
              Glyphs.exclamationmark_circle,
              size: Sizes.iconRow,
              color: e.warn,
            ),
          ),
          const SizedBox(width: Space.s8),
          Expanded(
            child: Text(
              count == 1
                  ? '1 connection needs you. Open it to fix it.'
                  : '$count connections need you. Open one to fix it.',
              style: e.body,
            ),
          ),
        ],
      ),
    );
  }
}

/// The connection as the model holds it now, so a detail that changed
/// something draws what changed. Null once the connection is gone.
Connection? _current(ConnectionsModel model, Connection shown) {
  for (final connection in model.items) {
    if (model.keyOf(connection) == model.keyOf(shown)) return connection;
  }
  return null;
}

/// A repository's detail: what it is, its credential — which can be changed
/// or added here — its webhook, and removing it.
class _ForgeDetail extends StatefulWidget {
  const _ForgeDetail({required this.model, required this.connection});

  final ConnectionsModel model;
  final Connection connection;

  @override
  State<_ForgeDetail> createState() => _ForgeDetailState();
}

class _ForgeDetailState extends State<_ForgeDetail> {
  var _addingCredential = false;
  var _confirmingRemoval = false;
  var _busy = false;
  String? _failure;

  @override
  void initState() {
    super.initState();
    // What the forge offers the factory is read when the repository is opened,
    // not before its row exists: the answer is the forge's own, and asking is
    // what decides how much of the factory this repository can run.
    _askIfNeeded();
  }

  void _askIfNeeded() {
    final id = widget.connection.id;
    if (widget.model.capabilitiesOf(id) != null) return;
    if (widget.model.capabilitiesLoading(id)) return;
    // Asking replaces the model's rows, which must not happen while this
    // detail is being built for the first time.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) unawaited(widget.model.loadCapabilities(id));
    });
  }

  Future<void> _run(Future<void> Function() action) async {
    setState(() {
      _busy = true;
      _failure = null;
    });
    try {
      await action();
    } catch (error) {
      if (mounted) setState(() => _failure = describeFailure(error));
    } finally {
      if (mounted) setState(() => _busy = false);
    }
  }

  Future<void> _remove(Connection connection) async {
    await _run(() => widget.model.removeRepository(connection.id));
    if (!mounted || _failure != null) return;
    Navigator.of(context).maybePop();
  }

  /// Whether the forge's report is missing or could not be read: the one case
  /// where asking again is the next step. A fixture with no bridge has
  /// nothing to ask, so it shows no button.
  bool _needsAsking(String id) {
    if (widget.model.capabilitiesLoading(id)) return true;
    final report = widget.model.capabilitiesOf(id);
    if (report == null) return widget.model.canWrite;
    return !report.asked;
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.model,
      builder: (context, _) {
        final connection = _current(widget.model, widget.connection);
        if (connection == null) return const SizedBox.shrink();
        final e = Ember.of(context);
        final failure = _failure;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final (term, meaning) in connection.facts)
              if (term.isEmpty)
                Padding(
                  padding: const EdgeInsets.only(bottom: Space.s4),
                  child: Text(meaning, style: e.body),
                )
              else
                _Fact(term, meaning),
            if (_needsAsking(connection.id)) ...[
              const SizedBox(height: Space.s8),
              Align(
                alignment: Alignment.centerLeft,
                child: Btn(
                  widget.model.capabilitiesLoading(connection.id)
                      ? 'Asking the forge'
                      : 'Ask the forge again',
                  onTap: widget.model.capabilitiesLoading(connection.id)
                      ? null
                      : () => unawaited(
                          widget.model.loadCapabilities(connection.id),
                        ),
                ),
              ),
            ],
            const SizedBox(height: Space.s12),
            _credentialChoice(connection),
            if (_addingCredential) ...[
              const SizedBox(height: Space.s16),
              CredentialForm(
                model: widget.model,
                repoID: connection.id,
                onDone: (_) => setState(() => _addingCredential = false),
                onCancel: () => setState(() => _addingCredential = false),
              ),
            ],
            if (failure != null) ...[
              const SizedBox(height: Space.s8),
              Text(failure, style: e.small.tint(e.err)),
            ],
            const SizedBox(height: Space.s16),
            Text('Webhook', style: e.small.tint(e.muted)),
            const SizedBox(height: Space.s8),
            WebhookSetup(model: widget.model, repoID: connection.id),
            const SizedBox(height: Space.s20),
            if (_confirmingRemoval)
              ConfirmAction(
                question: 'Remove ${connection.name}?',
                loss:
                    'Marshal stops reading its issues and can no longer push '
                    'to it. The credential stays, and so do any projects '
                    'already discovered.',
                confirmLabel: 'Remove the repository',
                onConfirm: () => unawaited(_remove(connection)),
                onCancel: () => setState(() => _confirmingRemoval = false),
              )
            else
              Align(
                alignment: Alignment.centerLeft,
                child: Btn(
                  'Remove repository',
                  onTap: _busy
                      ? null
                      : () => setState(() => _confirmingRemoval = true),
                ),
              ),
          ],
        );
      },
    );
  }

  /// The credential in use, and the choices for changing it: another stored
  /// credential, none, or a new one made here.
  Widget _credentialChoice(Connection connection) {
    final current = connection.credentialID;
    final choices = widget.model.credentialChoices;
    return Align(
      alignment: Alignment.centerLeft,
      child: Menu(
        choices: [
          for (final choice in choices)
            MenuChoice(
              choice.id,
              '${choice.kind}${choice.isSet ? '' : ' · its secret is missing'}',
              selected: choice.id == current,
              onSelect: () => unawaited(
                _run(
                  () => widget.model.useCredential(connection.id, choice.id),
                ),
              ),
            ),
          MenuChoice(
            'A new credential',
            'Paste a token, or name an environment variable or an SSH key',
            onSelect: () => setState(() => _addingCredential = true),
          ),
          if (current != null)
            MenuChoice(
              'No credential',
              'Marshal can no longer push to this repository',
              onSelect: () => unawaited(
                _run(() => widget.model.useCredential(connection.id, null)),
              ),
            ),
        ],
        anchor: (context, toggle) => Btn(
          _busy
              ? 'Saving'
              : current == null
              ? 'Choose a credential'
              : 'Change credential',
          onTap: _busy ? null : toggle,
        ),
      ),
    );
  }
}

/// A provider's detail: what it is, a key to set or replace, what it answers
/// when probed, and removing it.
class _ProviderDetail extends StatefulWidget {
  const _ProviderDetail({required this.model, required this.connection});

  final ConnectionsModel model;
  final Connection connection;

  @override
  State<_ProviderDetail> createState() => _ProviderDetailState();
}

class _ProviderDetailState extends State<_ProviderDetail> {
  var _probing = false;
  var _settingKey = false;
  var _confirmingRemoval = false;
  var _confirmingSignOut = false;
  String? _error;

  Future<void> _signOut(Connection connection) async {
    setState(() => _error = null);
    try {
      await widget.model.signOutProvider(connection.id);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
    }
  }

  Future<void> _probe() async {
    setState(() {
      _probing = true;
      _error = null;
    });
    try {
      await widget.model.probe(widget.connection);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
    } finally {
      if (mounted) setState(() => _probing = false);
    }
  }

  Future<void> _remove() async {
    setState(() => _error = null);
    try {
      await widget.model.removeProvider(widget.connection.id);
    } catch (error) {
      if (mounted) setState(() => _error = describeFailure(error));
      return;
    }
    if (mounted) Navigator.of(context).maybePop();
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.model,
      builder: (context, _) {
        final connection = _current(widget.model, widget.connection);
        if (connection == null) return const SizedBox.shrink();
        final e = Ember.of(context);
        final probe = widget.model.probeOf(connection.id);
        final error = _error;
        final subscription =
            connection.signIn != null ||
            connection.facts.any((fact) => fact.$1 == 'Kept in');
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final (term, meaning) in connection.facts)
              _Fact(term, meaning),
            if (connection.windows.isNotEmpty ||
                connection.balances.isNotEmpty ||
                (connection.usageError ?? '').isNotEmpty) ...[
              const SizedBox(height: Space.s12),
              _PlanUsage(connection: connection, now: widget.model.now),
            ],
            const SizedBox(height: Space.s4),
            if (probe != null)
              _ProbeAnswer(
                answer: probe,
                provider: connection.id,
                defaultModel: widget.model.defaultModel,
                onUseAsDefault: (model) =>
                    widget.model.useAsDefault(connection.id, model),
              ),
            if (error != null) ...[
              const SizedBox(height: Space.s8),
              Text(error, style: e.body.tint(e.err)),
            ],
            const SizedBox(height: Space.s12),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                Btn(
                  _probing ? 'Probing' : 'Probe',
                  onTap: _probing ? null : _probe,
                ),
                if (subscription) ...[
                  Btn(
                    'Sign out',
                    onTap: _confirmingSignOut
                        ? null
                        : () => setState(() => _confirmingSignOut = true),
                  ),
                  Btn(
                    'Sign in again',
                    onTap: () => unawaited(
                      openSubscriptionSignIn(context, widget.model, connection),
                    ),
                  ),
                ] else
                  Btn(
                    'Set key',
                    onTap: _settingKey
                        ? null
                        : () => setState(() => _settingKey = true),
                  ),
              ],
            ),
            if (_confirmingSignOut) ...[
              const SizedBox(height: Space.s12),
              ConfirmAction(
                question: 'Sign out of ${connection.name}?',
                loss:
                    'Work that uses it waits until someone signs in again. '
                    'This signs out on '
                    '${widget.model.host.isEmpty ? 'this host' : widget.model.host} '
                    'only.',
                confirmLabel: 'Sign out',
                onConfirm: () {
                  setState(() => _confirmingSignOut = false);
                  unawaited(_signOut(connection));
                },
                onCancel: () => setState(() => _confirmingSignOut = false),
              ),
            ],
            if (_settingKey) ...[
              const SizedBox(height: Space.s16),
              ProviderKeyForm(
                model: widget.model,
                name: connection.id,
                onDone: () => setState(() => _settingKey = false),
                onCancel: () => setState(() => _settingKey = false),
              ),
            ],
            const SizedBox(height: Space.s20),
            if (_confirmingRemoval)
              ConfirmAction(
                question: 'Remove ${connection.name}?',
                loss:
                    'Any model slot or override that names a model on it '
                    'stops working until it points at another provider. This '
                    'is your global config, so every project loses it.',
                confirmLabel: 'Remove the provider',
                onConfirm: () => unawaited(_remove()),
                onCancel: () => setState(() => _confirmingRemoval = false),
              )
            else
              Align(
                alignment: Alignment.centerLeft,
                child: Btn(
                  'Remove provider',
                  onTap: () => setState(() => _confirmingRemoval = true),
                ),
              ),
          ],
        );
      },
    );
  }
}

/// What a probe answered: the models it found, or what went wrong. Each model
/// can be made the default in one step — the slot write a start is decided by
/// — and the model already in the slot says so instead of offering the
/// action. Replacing another default asks first, naming what it replaces.
class _ProbeAnswer extends StatefulWidget {
  const _ProbeAnswer({
    required this.answer,
    required this.provider,
    required this.defaultModel,
    required this.onUseAsDefault,
  });

  final ProbeAnswer answer;

  /// The provider the models belong to: half of every slot reference.
  final String provider;

  /// The default slot's `<provider>/<model>`, or empty when it names none.
  final String defaultModel;

  final Future<void> Function(String model) onUseAsDefault;

  @override
  State<_ProbeAnswer> createState() => _ProbeAnswerState();
}

class _ProbeAnswerState extends State<_ProbeAnswer> {
  /// The model a confirmation is open for, or null.
  String? _replacing;

  Future<void> _use(String model) async {
    final current = widget.defaultModel;
    if (current.isNotEmpty && current != '${widget.provider}/$model') {
      setState(() => _replacing = model);
      return;
    }
    await widget.onUseAsDefault(model);
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final answer = widget.answer;
    if (answer.failed) {
      return Text(
        'The probe failed: ${answer.error}',
        style: e.body.tint(e.err),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          '${answer.count} ${answer.count == 1 ? 'model' : 'models'}',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s4),
        for (final (id, window) in answer.models)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s4),
            child: Row(
              children: [
                Expanded(child: CutText(id, style: e.mono)),
                if (window != null)
                  Padding(
                    padding: const EdgeInsets.only(right: Space.s8),
                    child: Text('$window tokens', style: e.small.tint(e.muted)),
                  ),
                if ('${widget.provider}/$id' == widget.defaultModel)
                  Text('Default', style: e.small.tint(e.muted))
                else
                  Btn('Use as default', onTap: () => unawaited(_use(id))),
              ],
            ),
          ),
        if (_replacing != null)
          Padding(
            padding: const EdgeInsets.only(top: Space.s8),
            child: ConfirmAction(
              question:
                  'Run ${widget.provider}/$_replacing instead of '
                  '${widget.defaultModel}?',
              loss:
                  'The default slot is what an agent runs when it names no '
                  'model. Everything that uses the default runs on '
                  '${widget.provider}/$_replacing afterwards.',
              confirmLabel: 'Use ${widget.provider}/$_replacing',
              onConfirm: () {
                final model = _replacing!;
                setState(() => _replacing = null);
                unawaited(widget.onUseAsDefault(model));
              },
              onCancel: () => setState(() => _replacing = null),
            ),
          ),
      ],
    );
  }
}

/// One named fact.
class _Fact extends StatelessWidget {
  const _Fact(this.term, this.meaning);

  final String term;
  final String meaning;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(term, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s2),
          Text(meaning, style: e.body),
        ],
      ),
    );
  }
}
