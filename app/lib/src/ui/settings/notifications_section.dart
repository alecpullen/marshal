import '../../model/fleet_store.dart' show describeFailure;
import '../../model/notifications_model.dart';
import '../automations/confirm_action.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';

/// Which field of a destination the bridge's refusal names.
enum _RefusalField { url, events }

/// The field [refusal] names, when it names one.
///
/// The bridge validates a destination's URL before its events and says which
/// in prose (`web/bridge/notify.go`, `NotifyConfig.Validate`): "url must be an
/// http or https URL", and `unknown event %q`. Those are the mistakes this
/// form makes in those two fields, so each is drawn beside its field. The same
/// validator also refuses a signing secret that names the bridge's own CA
/// material (`secretRef %q: the bridge's own CA material is not a webhook
/// secret`); that names the secret menu rather than a field this classifier
/// places, so it keeps the shared block. Everything else — a conflict, a
/// transport failure, a generated id the bridge refuses — keeps the shared
/// block above the edit, which is what words a stale save.
///
/// This reads the bridge's words, because the wire carries no field name: a
/// rewording in `NotifyConfig.Validate` moves a refusal back to the shared
/// block, still shown and still in the bridge's words, and nothing here can
/// detect that. Keep the classifier in step with those words.
_RefusalField? _refusalFieldOf(String refusal) {
  if (refusal.contains('url must be')) return _RefusalField.url;
  if (refusal.contains('unknown event')) return _RefusalField.events;
  return null;
}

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
          claimsRefusal: (refusal) => _refusalFieldOf(refusal) != null,
          emptyMessage: 'No destination is configured, so nothing is sent out.',
          actions: [
            Btn(
              _sending ? 'Sending' : 'Send a test',
              onTap: hasDestinations && !_sending ? () => _sendTest() : null,
            ),
          ],
          header: [
            _ThisDevice(model: model),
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

/// This device: the capability check, the one enable/disable action, and the
/// subscriptions this daemon holds (docs/remote-studio/plans/05-notifications.md,
/// task 2).
///
/// It is not a destination row: what a person can do here depends on the
/// browser they are reading it in, and on whether the daemon can deliver Web
/// Push at all. Every state the check can reach is worded, and only the states
/// that can act offer a button.
class _ThisDevice extends StatefulWidget {
  const _ThisDevice({required this.model});

  final NotificationsModel model;

  @override
  State<_ThisDevice> createState() => _ThisDeviceState();
}

class _ThisDeviceState extends State<_ThisDevice> {
  /// What the person called this device when they enabled it.
  final _name = TextEditingController(text: 'This device');

  /// Rotating the key asks first: every device has to be enabled again.
  bool _confirmingRotate = false;

  NotificationsModel get model => widget.model;

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  Future<void> _enable() async {
    await model.enableThisDevice(_name.text.trim());
  }

  Future<void> _disable() async {
    final device = model.thisDevice;
    if (device == null) return;
    await model.disableDevice(device.id);
  }

  Future<void> _test() async {
    final device = model.thisDevice;
    if (device == null) return;
    await model.testDevice(device.id);
  }

  Future<void> _rotate() async {
    setState(() => _confirmingRotate = false);
    await model.rotateApplicationKey();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final state = model.deviceState;
    final device = model.thisDevice;
    final canEnable =
        state == DeviceNotificationsState.ready ||
        state == DeviceNotificationsState.permissionDenied ||
        (state == DeviceNotificationsState.enabled &&
            model.thisDeviceNeedsRenewal);
    // The distributor test: a phone's no-distributor state names one that can
    // be installed and offers nothing that cannot work (native apps 4, task 2).
    final phone = model.pushPlatform == PushPlatform.phone;
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s20),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Label('This device'),
          const SizedBox(height: Space.s8),
          Text(_stateNote(model, state), style: e.small.tint(e.muted)),
          if (canEnable) ...[
            const SizedBox(height: Space.s12),
            Field(
              label: 'Name for this device',
              hint: 'phone, office laptop',
              controller: _name,
              onChanged: (_) => setState(() {}),
            ),
          ],
          const SizedBox(height: Space.s12),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              if (canEnable)
                Btn.primary(
                  model.pushBusy
                      ? 'Enabling'
                      : state == DeviceNotificationsState.permissionDenied
                      ? 'Try again'
                      : model.thisDeviceNeedsRenewal
                      ? 'Enable notifications again'
                      : 'Enable notifications on this device',
                  onTap: model.pushBusy ? null : _enable,
                ),
              if (state == DeviceNotificationsState.enabled &&
                  !model.thisDeviceNeedsRenewal) ...[
                Btn(
                  model.pushBusy ? 'Sending' : 'Send a test to this device',
                  onTap: model.pushBusy ? null : _test,
                ),
                Btn(
                  'Turn off on this device',
                  onTap: model.pushBusy ? null : _disable,
                ),
              ],
              if (model.pushDevices.isNotEmpty)
                Btn(
                  'Rotate the application key…',
                  onTap: model.pushBusy
                      ? null
                      : () => setState(() => _confirmingRotate = true),
                ),
            ],
          ),
          if (model.pushFailure case final failure?) ...[
            const SizedBox(height: Space.s8),
            Text(failure, style: e.small.tint(e.err)),
          ],
          if (_confirmingRotate) ...[
            const SizedBox(height: Space.s12),
            ConfirmAction(
              question: 'Replace the application key?',
              loss:
                  'Every device has to enable notifications again afterwards. '
                  'Nothing is delivered to a device that has not.',
              confirmLabel: 'Replace it',
              onConfirm: () => _rotate(),
              onCancel: () => setState(() => _confirmingRotate = false),
            ),
          ],
          if (model.pushDevices.isNotEmpty) ...[
            const SizedBox(height: Space.s12),
            Rows([
              for (final held in model.pushDevices)
                RowItem(
                  name: held.name,
                  description: _deviceNote(model, held),
                  value: held.needsRenewal ?? false
                      ? 'Enable again'
                      : 'Subscribed',
                ),
            ]),
          ],
          if (device != null) ...[
            const SizedBox(height: Space.s8),
            Text(
              phone
                  ? 'This phone is subscribed as ${device.name}. Its endpoint '
                        'and keys are kept by the daemon and never shown.'
                  : 'This browser is subscribed as ${device.name}. Its '
                        'endpoint and keys are kept by the daemon and never '
                        'shown.',
              style: e.small.tint(e.muted),
            ),
          ],
        ],
      ),
    );
  }

  /// What one of the check's states means, and what can be done about it.
  static String _stateNote(
    NotificationsModel model,
    DeviceNotificationsState state,
  ) {
    final phone = model.pushPlatform == PushPlatform.phone;
    return switch (state) {
      DeviceNotificationsState.unavailable =>
        'This window cannot show notifications: open the Studio in a browser, '
            'from the daemon\'s own address.',
      DeviceNotificationsState.daemonUnavailable =>
        model.pushUnavailableReason ??
            'This daemon cannot deliver notifications to a device.',
      DeviceNotificationsState.insecureContext =>
        'The Studio is not served over HTTPS, so this browser cannot register '
            'the worker notifications need.',
      DeviceNotificationsState.unsupported =>
        'This browser has no Web Push support, so it cannot receive '
            'notifications.',
      DeviceNotificationsState.needsInstall =>
        'On iPhone and iPad, notifications work only when Marshal is added to '
            'the Home Screen: open it in Safari, choose Share, then Add to Home '
            'Screen, and open it from there.',
      DeviceNotificationsState.needsDistributor =>
        'No UnifiedPush distributor is installed on this phone, so notifications '
            'cannot be turned on. Install one, such as ntfy, and come back '
            'here.',
      DeviceNotificationsState.permissionDenied =>
        phone
            ? 'Notifications are off for this app. Allow them in the system '
                  'settings, then try again.'
            : 'The browser refused notifications for this site. Allow them in its '
                  'site settings, then try again.',
      DeviceNotificationsState.ready =>
        phone
            ? 'Notifications are off on this device. Enabling asks for '
                  'notification permission and registers this phone with the '
                  'daemon.'
            : 'Notifications are off on this device. Enabling asks the browser '
                  'for permission and registers this browser with the daemon.',
      DeviceNotificationsState.enabled =>
        model.thisDeviceNeedsRenewal
            ? 'The application key changed, so this device has to enable '
                  'notifications again before anything is delivered to it.'
            : 'Notifications are on for this device.',
    };
  }

  /// One held device's row note: what it hears, and whether it must be enabled
  /// again.
  static String _deviceNote(NotificationsModel model, PushDevice device) {
    final events = device.events.isEmpty
        ? 'no event'
        : '${device.events.length} event${device.events.length == 1 ? '' : 's'}';
    if (device.needsRenewal ?? false) {
      return '$events · the application key changed, so enable it again';
    }
    return events;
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
    final refusal = model.saveError;
    final refusalField = refusal == null ? null : _refusalFieldOf(refusal);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field(
          label: 'URL',
          hint: 'https://hooks.example.com/marshal',
          controller: _url,
          onChanged: (text) => model.change(row.copyWith(url: text)),
        ),
        if (refusal != null && refusalField == _RefusalField.url) ...[
          const SizedBox(height: Space.s8),
          // Beside the field the bridge names, not in the block above the
          // whole edit: this is where the address is typed.
          _Refusal(refusal, padded: false),
        ],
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
        if (refusal != null && refusalField == _RefusalField.events) ...[
          const SizedBox(height: Space.s8),
          _Refusal(refusal, padded: false),
        ],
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
              loss: 'Marshal stops posting to ${row.url}.',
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
    return target.webhookID ?? target.deviceID ?? 'a target';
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
  const _Refusal(this.message, {this.padded = true});

  final String message;

  /// Whether it carries the gap that separates it from what follows. A
  /// refusal in the page header does; one drawn beside a field is already
  /// spaced by the field above it.
  final bool padded;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final box = Box(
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
    );
    if (!padded) return box;
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s20),
      child: box,
    );
  }
}
