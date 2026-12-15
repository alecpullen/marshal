import '../../model/fleet_store.dart' show describeFailure;
import '../kit/kit.dart';

/// What asking an address answered (native apps D2): the daemon's version when
/// one answered, else why nothing did.
///
/// Only [failure] is drawn, under the fields it belongs to: an address that
/// answered opens the Studio at once, so [version] is carried for the caller
/// that keeps the host rather than shown here.
///
/// It is the screen's own little value rather than the client's
/// `UrlHostAnswer`, because `ui/` never imports `client/`
/// (`test/boundary_test.dart`): the screen shows words it was handed, and the
/// composition root does the read.
@immutable
class FirstRunAnswer {
  const FirstRunAnswer.answered({required this.version}) : failure = null;

  const FirstRunAnswer.failed(String this.failure) : version = '';

  /// The Marshal version that answered, or '' when nothing did.
  final String version;

  /// Why nothing answered, in plain words, or null when a daemon did.
  final String? failure;

  bool get ok => failure == null;
}

/// The one question a desktop asks on its first start (native apps D3): run
/// Marshal on this machine, or connect to a Marshal that runs elsewhere.
///
/// It is a screen, not a sheet, because the answer is what the whole app is:
/// the window has no fleet to show until it is given, and both ways in are
/// explained in the same place rather than in a dialog over an empty screen.
///
/// *Run Marshal here* hands over to the tray's own install and start — the
/// daemon is written as a service and begins running, so the app is today's app
/// from the next second on. *Connect to Marshal elsewhere* asks for the name and
/// the address the other daemon's proxy publishes, reads the address, and opens
/// the Studio on that host once it answers; nothing is kept before it does.
class FirstRunScreen extends StatefulWidget {
  const FirstRunScreen({
    super.key,
    required this.onRunHere,
    required this.onConnect,
    this.state,
    this.initialFailure,
  });

  /// Runs Marshal here: installs this machine's daemon and starts it, exactly
  /// as the menu's own Install does. A failure is shown under the action that
  /// asked, in the binary's own words.
  final Future<void> Function() onRunHere;

  /// Reads [address], keeps a host named [name] there, and opens the Studio on
  /// it. It answers what the address said, so a failure is shown under the
  /// fields it belongs to.
  final Future<FirstRunAnswer> Function(String name, String address) onConnect;

  /// The §7 state the screen is in, or null for its two ways in. The address
  /// read is the only read this screen makes, so the states are its states.
  final StateKind? state;

  /// A failure shown under the connect fields before anything is submitted: a
  /// URL that failed the check, which is the state a fixture pins.
  final String? initialFailure;

  @override
  State<FirstRunScreen> createState() => _FirstRunScreenState();
}

class _FirstRunScreenState extends State<FirstRunScreen> {
  final _name = TextEditingController();
  final _address = TextEditingController();

  String? _failure;
  String? _runFailure;
  bool _running = false;
  bool _connecting = false;

  bool get _busy => _running || _connecting;

  @override
  void initState() {
    super.initState();
    _failure = widget.initialFailure;
  }

  @override
  void dispose() {
    _name.dispose();
    _address.dispose();
    super.dispose();
  }

  void _changed(String _) {
    if (_failure == null) return;
    setState(() => _failure = null);
  }

  Future<void> _runHere() async {
    setState(() {
      _running = true;
      _runFailure = null;
    });
    try {
      await widget.onRunHere();
    } catch (error) {
      if (!mounted) return;
      setState(() => _runFailure = describeFailure(error));
    } finally {
      // In production the app switches to the Studio as the mode is kept, so
      // this screen is gone by now; a screen that is kept up — a fixture's —
      // must still get its button back rather than staying "Starting" for good.
      if (mounted) setState(() => _running = false);
    }
  }

  Future<void> _connect() async {
    setState(() {
      _connecting = true;
      _failure = null;
    });
    try {
      final answer = await widget.onConnect(_name.text, _address.text);
      if (!mounted) return;
      // An address that answered opens the Studio, which takes this screen
      // away; one that did not keeps the fields and says why.
      setState(() {
        _connecting = false;
        _failure = answer.failure;
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _connecting = false;
        _failure = describeFailure(error);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    return PageBody(
      title: 'Set up Marshal',
      subtitle:
          'Run Marshal on this machine, or connect to one that runs elsewhere',
      width: PageWidth.list,
      children: _content(),
    );
  }

  /// The §7 states, each the one thing on the page — the address read is this
  /// screen's only read, so its states are the screen's.
  List<Widget> _content() {
    switch (widget.state) {
      case StateKind.loading:
        return const [StateMessage.loading(lines: 3)];
      case StateKind.empty:
        return [
          StateMessage.empty(
            message: 'No Marshal is set up on this device yet',
            action: StateAction('Run Marshal here', onTap: _runHere),
          ),
        ];
      case StateKind.error:
        return [
          StateMessage.error(
            message: _failure ?? 'The address could not be read',
            retry: StateAction('Check the address again', onTap: _connect),
          ),
        ];
      case StateKind.unavailable:
        return [
          StateMessage.unavailable(
            host: _address.text.trim().isEmpty
                ? 'The address'
                : _address.text.trim(),
            lastSeen: null,
          ),
        ];
      case StateKind.unauthorized:
        return const [StateMessage.unauthorized()];
      case StateKind.planned:
        return const [
          StateMessage.planned(
            name: 'Set up Marshal',
            note: 'This build has nothing to set up yet',
          ),
        ];
      case StateKind.stale:
        // A stale answer keeps the ways in and marks only what is old.
        return [
          const StateMessage.stale(age: 'a minute'),
          const SizedBox(height: Space.s16),
          ..._options(),
        ];
      case null:
        return _options();
    }
  }

  /// The two ways in: this machine, and another one.
  List<Widget> _options() {
    final e = Ember.of(context);
    final runFailure = _runFailure;
    final failure = _failure;
    return [
      const Label('On this machine'),
      const SizedBox(height: Space.s8),
      Box(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'Marshal runs as a daemon on this machine and starts at login. '
              'This app installs it and keeps it running; the menu-bar item '
              'manages it from then on. Run from the AppImage, it first '
              'copies marshal and webbridge to ~/.local/bin, so the service '
              'it writes outlives the image.',
              style: e.body,
            ),
            if (runFailure != null) ...[
              const SizedBox(height: Space.s12),
              Text(runFailure, style: e.small.tint(e.err)),
            ],
            const SizedBox(height: Space.s16),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn.primary(
                _running ? 'Starting Marshal' : 'Run Marshal here',
                onTap: _busy ? null : _runHere,
              ),
            ),
          ],
        ),
      ),
      const SizedBox(height: Space.s20),
      const Label('Somewhere else'),
      const SizedBox(height: Space.s8),
      Box(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'Connect to a Marshal that runs on another machine, at the '
              'address its proxy publishes. This app then runs no daemon '
              'here.',
              style: e.body,
            ),
            const SizedBox(height: Space.s16),
            Field(
              label: 'Name',
              hint: 'box',
              controller: _name,
              enabled: !_busy,
              onChanged: _changed,
            ),
            const SizedBox(height: Space.s16),
            Field(
              label: 'Address',
              hint: 'https://box.tailnet.ts.net',
              controller: _address,
              enabled: !_busy,
              onChanged: _changed,
              onSubmitted: (_) => _connect(),
            ),
            if (failure != null) ...[
              const SizedBox(height: Space.s12),
              Text(failure, style: e.small.tint(e.err)),
            ],
            const SizedBox(height: Space.s16),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                _connecting ? 'Checking the address' : 'Connect',
                onTap: _busy ? null : _connect,
              ),
            ),
          ],
        ),
      ),
    ];
  }
}
