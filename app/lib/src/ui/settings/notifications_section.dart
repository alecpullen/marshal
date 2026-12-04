import '../../model/fleet_store.dart' show describeFailure;
import '../../model/notifications_model.dart';
import '../automations/confirm_action.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';

/// Settings' Notifications section (F7 decision 7): the destinations Marshal
/// posts to, what each hears about, the secret its deliveries are signed with
/// — and a test that proves a destination can be reached.
///
/// A test says where every target got to: [notifyTestStateWord] words a
/// receiver that took it "accepted by the receiver" and one that did not
/// "failed", and nothing is ever called delivered, because a 2xx is not a
/// person reading it.
///
/// Every claim a save makes is conditional on the revision the screen read: a
/// list someone else changed is a conflict the detail reloads from, never a
/// silent overwrite.
class NotificationsSection extends StatefulWidget {
  const NotificationsSection({super.key, required this.model, this.state});

  final NotificationsModel model;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  @override
  State<NotificationsSection> createState() => _NotificationsSectionState();
}

class _NotificationsSectionState extends State<NotificationsSection> {
  /// Why the last Send a test could not be sent, in the bridge's own words.
  String? _failure;

  /// A test is in flight.
  bool _sending = false;

  NotificationsModel get model => widget.model;

  Future<void> _sendTest({String? webhookId}) async {
    setState(() {
      _sending = true;
      _failure = null;
    });
    try {
      await model.sendTest(webhookId: webhookId);
    } catch (failure) {
      if (!mounted) return;
      setState(() => _failure = describeFailure(failure));
    } finally {
      if (mounted) setState(() => _sending = false);
    }
  }

  Future<void> _refreshTest() async {
    try {
      await model.refreshTest();
    } catch (failure) {
      if (!mounted) return;
      setState(() => _failure = describeFailure(failure));
    }
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: model,
      builder: (context, _) {
        final hasDestinations = model.items.isNotEmpty;
        return SectionPage<NotifyRow>(
          title: 'Notifications',
          subtitle: 'Where Marshal reaches you when something needs you',
          model: model,
          state: widget.state,
          createLabel: 'Add a destination',
          blank: NotificationsModel.blank,
          detailTitle: (row) => row.isNew ? 'New destination' : row.url,
          emptyMessage: 'No destination is configured, so nothing is sent out.',
          actions: [
            Btn(
              _sending ? 'Sending' : 'Send a test',
              onTap: hasDestinations && !_sending ? () => _sendTest() : null,
            ),
          ],
          header: [
            if (model.test != null)
              _TestReport(model: model, onAgain: _refreshTest),
            if (_failure case final failure?) _Refusal(failure),
          ],
          footer: const [
            Rows([
              RowItem.planned(
                name: 'Signal',
                description:
                    'A Signal bridge is planned: the bridge posts to webhooks '
                    'only, so this row is where it will appear.',
              ),
              RowItem.planned(
                name: 'Element',
                description:
                    'An Element (Matrix) room is planned, on the same terms as '
                    'Signal.',
              ),
            ]),
          ],
          row: (row, onTap) => RowItem(
            name: row.isNew ? 'New destination' : row.url,
            description: row.eventsLabel,
            value: switch (row.test) {
              final test? => notifyTestStateWord(test.state),
              null => row.secretLabel,
            },
            onTap: onTap,
          ),
          detail: (context, row) => _DestinationDetail(
            model: model,
            row: row,
            sending: _sending,
            onSendTest: row.isNew ? null : () => _sendTest(webhookId: row.id),
          ),
        );
      },
    );
  }
}

/// One destination's detail: where it posts, what it hears, the secret its
/// deliveries are signed with, a test of it, and removal.
class _DestinationDetail extends StatefulWidget {
  const _DestinationDetail({
    required this.model,
    required this.row,
    required this.sending,
    required this.onSendTest,
  });

  final NotificationsModel model;
  final NotifyRow row;

  /// A test is in flight, so a second one is not offered.
  final bool sending;

  /// Sends a test to this destination; null while it is new, because the
  /// bridge has no destination to reach yet.
  final VoidCallback? onSendTest;

  @override
  State<_DestinationDetail> createState() => _DestinationDetailState();
}

class _DestinationDetailState extends State<_DestinationDetail> {
  final _url = TextEditingController();

  /// Removing a destination asks first, in place (§9).
  bool _confirming = false;

  /// Why the removal failed, in the bridge's own words.
  String? _removeFailure;

  NotifyRow get row => widget.row;

  @override
  void initState() {
    super.initState();
    _url.text = row.url;
  }

  @override
  void dispose() {
    _url.dispose();
    super.dispose();
  }

  @override
  void didUpdateWidget(_DestinationDetail old) {
    super.didUpdateWidget(old);
    // Opening another destination starts with its URL, not the last one's.
    if (old.row.id != row.id && _url.text != row.url) {
      _url.text = row.url;
    }
  }

  Future<void> _remove() async {
    final navigator = Navigator.of(context);
    setState(() {
      _confirming = false;
      _removeFailure = null;
    });
    try {
      await widget.model.remove(row);
    } catch (failure) {
      if (!mounted) return;
      setState(() => _removeFailure = describeFailure(failure));
      return;
    }
    if (!mounted) return;
    widget.model.cancel();
    navigator.maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final test = row.test;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field(
          label: 'URL',
          hint: 'https://hooks.example.com/marshal',
          controller: _url,
          onChanged: (text) => model.change(row.copyWith(url: text)),
        ),
        const SizedBox(height: Space.s20),
        Label('Events'),
        const SizedBox(height: Space.s8),
        Rows([
          for (final choice in notifyEventChoices)
            RowItem(
              name: choice.label,
              description: _eventNote(choice.event),
              value: row.events.contains(choice.wire) ? 'On' : 'Off',
              selected: row.events.contains(choice.wire),
              onTap: () => model.change(row.withEventToggled(choice.wire)),
            ),
        ]),
        const SizedBox(height: Space.s8),
        Text(
          row.events.isEmpty
              ? 'No event is selected, so this destination hears nothing. '
                    'A test still reaches it.'
              : 'Only the events that are on are posted here.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s20),
        Label('Signing secret'),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            Menu(
              choices: [
                MenuChoice(
                  'No signing secret',
                  'Deliveries are sent unsigned.',
                  onSelect: () => model.change(row.copyWith(clearSecret: true)),
                ),
                for (final ref in model.secretRefs)
                  MenuChoice(
                    ref,
                    'Deliveries are signed with the value this reference '
                    'names.',
                    onSelect: () => model.change(
                      row.copyWith(
                        secretRef: ref,
                        secret: model.secretStateFor(ref),
                      ),
                    ),
                  ),
              ],
              anchor: (context, toggle) =>
                  Btn(row.secretRef ?? 'No signing secret', onTap: toggle),
            ),
            Pill(row.secretLabel),
          ],
        ),
        const SizedBox(height: Space.s8),
        Text(_secretNote(model, row), style: e.small.tint(e.muted)),
        if (!row.isNew) ...[
          const SizedBox(height: Space.s20),
          Label('Test'),
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Btn(
                widget.sending ? 'Sending' : 'Send a test here',
                onTap: widget.sending ? null : widget.onSendTest,
              ),
              if (test != null) Pill(notifyTestStateWord(test.state)),
            ],
          ),
          if (test != null) ...[
            const SizedBox(height: Space.s8),
            Text(_testNote(test), style: e.small.tint(e.muted)),
          ],
          const SizedBox(height: Space.s20),
          if (_confirming)
            ConfirmAction(
              question: 'Remove this destination?',
              loss:
                  'Marshal stops posting here at once. The signing secret '
                  'stays in the bridge.',
              confirmLabel: 'Remove it',
              onConfirm: () => _remove(),
              onCancel: () => setState(() => _confirming = false),
            )
          else
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Remove destination…',
                onTap: () => setState(() => _confirming = true),
              ),
            ),
          if (_removeFailure case final failure?) ...[
            const SizedBox(height: Space.s8),
            Text(failure, style: e.small.tint(e.err)),
          ],
        ],
      ],
    );
  }

  /// What one event filter means, in one line.
  static String _eventNote(NotifyEvent event) => switch (event) {
    NotifyEvent.notifyEventNeedsYou => 'An agent is waiting for an answer',
    NotifyEvent.notifyEventRunFinished => 'A plan run finished',
    NotifyEvent.notifyEventBudget => 'A budget cap was reached',
    NotifyEvent.notifyEventAutomation => 'An automation ran',
    NotifyEvent.notifyEventWatchFired => 'A watch tripped',
    NotifyEvent.notifyEventNetworkBlock => 'An agent tried a blocked host',
    NotifyEvent.unknown => 'An event this build does not know',
  };

  /// Whether a signing secret is configured, which is all the bridge may say:
  /// the value itself has no route out.
  static String _secretNote(NotificationsModel model, NotifyRow row) {
    if (!model.secretRefsKnown && row.secretRef != null) {
      return 'The secrets backend did not answer, so whether a value is set '
          'at this reference is unknown.';
    }
    return switch (row.secret) {
      NotifySecretState.unsigned =>
        'Without a secret the body is sent unsigned.',
      NotifySecretState.configured =>
        'A value is configured at this reference. The bridge never shows it.',
      NotifySecretState.missing =>
        'No value is stored at this reference, so nothing is sent here until '
            'one is.',
      NotifySecretState.unknown =>
        'Whether a value is set at this reference is unknown.',
    };
  }

  /// Where one target's test got to, in the bridge's own bounded words.
  static String _testNote(NotifyTestTarget test) {
    final detail = test.detail?.trim() ?? '';
    return switch (test.state) {
      NotifyTestState.notifyTestAccepted =>
        'The receiver answered the test. It has taken the delivery; what '
            'happens to it there is the receiver\'s.',
      NotifyTestState.notifyTestFailed =>
        detail.isEmpty
            ? 'The test did not reach the receiver.'
            : 'The test did not reach the receiver: $detail.',
      NotifyTestState.notifyTestQueued || NotifyTestState.unknown =>
        'The test is queued and has not been answered yet. Check again.',
    };
  }
}

/// The last test, target by target: queued, accepted by the receiver, or
/// failed — and for a failure, the bridge's bounded words for why.
class _TestReport extends StatelessWidget {
  const _TestReport({required this.model, required this.onAgain});

  final NotificationsModel model;

  /// Reads the run again, for targets that had not answered yet.
  final VoidCallback onAgain;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final run = model.test!;
    final targets = run.targets ?? const <NotifyTestTarget>[];
    final pending = targets.any(
      (target) =>
          target.state == NotifyTestState.notifyTestQueued ||
          target.state == NotifyTestState.unknown,
    );
    final accepted = targets
        .where((target) => target.state == NotifyTestState.notifyTestAccepted)
        .length;
    final failed = targets.length - accepted;
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s20),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Label('Last test'),
          const SizedBox(height: Space.s8),
          Rows([
            for (final target in targets)
              RowItem(
                name: _nameOf(target),
                description: _detailOf(target),
                value: notifyTestStateWord(target.state),
              ),
          ]),
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s12,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              Text(
                targets.isEmpty
                    ? 'The bridge queued nothing: there is no destination to '
                          'reach.'
                    : '$accepted accepted, $failed not accepted, of '
                          '${run.sent} queued.',
                style: e.small.tint(e.muted),
              ),
              if (pending) Btn('Check again', onTap: onAgain),
            ],
          ),
        ],
      ),
    );
  }

  /// A target by the address the list holds, or by its id when the
  /// destination has since been removed.
  String _nameOf(NotifyTestTarget target) {
    for (final row in model.items) {
      if (row.id == target.webhookID) return row.url;
    }
    return target.webhookID;
  }

  static String _detailOf(NotifyTestTarget target) {
    final detail = target.detail?.trim() ?? '';
    if (detail.isNotEmpty) return detail;
    return switch (target.state) {
      NotifyTestState.notifyTestAccepted => 'The receiver answered the test.',
      NotifyTestState.notifyTestFailed => 'The receiver did not answer.',
      NotifyTestState.notifyTestQueued ||
      NotifyTestState.unknown => 'No answer yet.',
    };
  }
}

/// A refusal drawn where the action was: what failed, in plain words §7.
class _Refusal extends StatelessWidget {
  const _Refusal(this.message);

  final String message;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s20),
      child: Box(
        tone: BoxTone.failing,
        child: Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Padding(
              padding: const EdgeInsets.only(top: Space.s2),
              child: Icon(
                Glyphs.exclamationmark_circle,
                size: Sizes.iconRow,
                color: e.err,
              ),
            ),
            const SizedBox(width: Space.s8),
            Expanded(child: Text(message, style: e.body)),
          ],
        ),
      ),
    );
  }
}
