import 'dart:async';

import '../../model/connections_model.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/subscription_sign_in_model.dart';
import '../kit/kit.dart';
import '../routing/router.dart';

/// Opens the sign-in sheet for the subscription provider [name] on [host].
/// It answers true once that provider is signed in.
Future<bool> showSubscriptionSheet(
  BuildContext context,
  ConnectionsModel model, {
  required String name,
  required String host,
}) async {
  final signIn = model.signInFor(name);
  unawaited(signIn.start());
  final signedIn = await Sheet.showLive<bool>(
    context,
    listenable: signIn,
    build: (context) => buildSubscriptionSignInSheet(
      context,
      model: model,
      signIn: signIn,
      name: name,
      host: host,
    ),
  );
  final done = signedIn == true || signIn.signIn?.state == 'in';
  signIn.dispose();
  return done;
}

/// The kit [Sheet] for one sign-in: its title, what it says now and its
/// actions. `showLive` calls it again whenever the model changes.
Sheet buildSubscriptionSignInSheet(
  BuildContext context, {
  required ConnectionsModel model,
  required SubscriptionSignInModel signIn,
  required String name,
  required String host,
  ProbeAnswer? fixedProbe,
  bool fixedProbing = false,
}) {
  final current = signIn.signIn;
  final state = current?.state ?? 'out';
  final failure = signIn.failure;
  final Widget body;
  final List<Widget> actions;
  void close() => Navigator.of(context).maybePop(false);
  Future<void> cancel() async {
    await signIn.cancel();
    close();
  }

  if (current == null) {
    if (failure != null) {
      body = _Notice(title: 'The sign-in could not start', message: failure);
      actions = [
        Btn.primary('Try again', onTap: () => unawaited(signIn.start())),
        Btn('Cancel', onTap: close),
      ];
    } else {
      body = const StateMessage.loading(lines: 4);
      actions = [Btn('Cancel', onTap: close)];
    }
  } else if (state == 'waiting') {
    body = _Waiting(signIn: signIn, host: host);
    actions = [Btn('Cancel', onTap: () => unawaited(cancel()))];
  } else if (state == 'in') {
    body = _SignedIn(
      model: model,
      signIn: signIn,
      name: name,
      host: host,
      fixedProbe: fixedProbe,
      fixedProbing: fixedProbing,
    );
    actions = [
      Btn.primary('Done', onTap: () => Navigator.of(context).maybePop(true)),
      Btn(
        'Choose where it is used',
        onTap: () {
          Navigator.of(context).maybePop(true);
          openLocation(context, '/settings/models');
        },
      ),
    ];
  } else if (state == 'failed') {
    body = _Failed(signIn: signIn);
    actions = [
      Btn.primary('Get a new code', onTap: () => unawaited(signIn.start())),
      Btn('Cancel', onTap: () => unawaited(cancel())),
    ];
  } else {
    body = const _Notice(
      title: 'The sign-in is not waiting',
      message: 'Get a new code to sign in to ChatGPT from this host.',
    );
    actions = [
      Btn.primary('Get a new code', onTap: () => unawaited(signIn.start())),
      Btn('Cancel', onTap: close),
    ];
  }
  return Sheet(title: 'Sign in to ChatGPT', actions: actions, child: body);
}

class _Waiting extends StatelessWidget {
  const _Waiting({required this.signIn, required this.host});

  final SubscriptionSignInModel signIn;
  final String host;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final current = signIn.signIn;
    if (current == null) return const SizedBox.shrink();
    final left = signIn.left;
    final failure = signIn.failure;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _Step(
          number: 1,
          title: 'Open this page on any device',
          child: LinkActions(
            address: current.url ?? '',
            openLabel: 'Open the page',
          ),
        ),
        const SizedBox(height: Space.s20),
        _Step(
          number: 2,
          title: 'Enter this code there',
          child: CodeDisplay(code: current.code ?? ''),
        ),
        const SizedBox(height: Space.s20),
        Box(
          child: Row(
            children: [
              const Dot(Status.running, tooltip: 'Waiting'),
              const SizedBox(width: Space.s8),
              Expanded(
                child: Text(
                  'Waiting for you to approve it',
                  style: e.bodyStrong,
                ),
              ),
              if (left != null) Text(_clock(left), style: e.mono.tint(e.muted)),
            ],
          ),
        ),
        if (_kept(host, current.kept) case final kept?) ...[
          const SizedBox(height: Space.s12),
          Text(kept, style: e.small.tint(e.muted)),
        ],
        if (failure != null) ...[
          const SizedBox(height: Space.s12),
          Text(failure, style: e.small.tint(e.err)),
        ],
      ],
    );
  }
}

class _SignedIn extends StatefulWidget {
  const _SignedIn({
    required this.model,
    required this.signIn,
    required this.name,
    required this.host,
    this.fixedProbe,
    this.fixedProbing = false,
  });

  final ConnectionsModel model;
  final SubscriptionSignInModel signIn;
  final String name;
  final String host;
  final ProbeAnswer? fixedProbe;
  final bool fixedProbing;

  @override
  State<_SignedIn> createState() => _SignedInState();
}

class _SignedInState extends State<_SignedIn> {
  ProbeAnswer? _probe;
  String? _probeError;
  var _probing = false;
  var _asked = false;

  @override
  void initState() {
    super.initState();
    _maybeProbe();
  }

  void _maybeProbe() {
    if (_asked || widget.fixedProbing || widget.fixedProbe != null) return;
    _asked = true;
    unawaited(_readModels());
  }

  Future<void> _readModels() async {
    setState(() => _probing = true);
    ProbeAnswer answer;
    try {
      answer = await widget.model.probeProviderNamed(widget.name);
    } catch (error) {
      answer = ProbeAnswer(models: const [], error: describeFailure(error));
    }
    if (!mounted) return;
    setState(() {
      _probing = false;
      if (answer.failed) {
        _probeError = answer.error;
      } else {
        _probe = answer;
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final plan = (widget.signIn.signIn?.plan ?? '').trim();
    final planName = plan.isEmpty
        ? ''
        : 'ChatGPT ${plan[0].toUpperCase()}${plan.substring(1)}';
    final answer = widget.fixedProbe ?? _probe;
    final probing = widget.fixedProbing || _probing;
    final probeError = widget.fixedProbe != null && widget.fixedProbe!.failed
        ? widget.fixedProbe!.error
        : _probeError;
    final String detail;
    if (probing) {
      detail = 'Reading its models';
    } else if (probeError != null) {
      detail = planName;
    } else if (answer != null) {
      final count = answer.count;
      final models = '$count ${count == 1 ? 'model' : 'models'}';
      detail = planName.isEmpty ? models : '$planName · $models';
    } else {
      detail = planName;
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          children: [
            Icon(Glyphs.checkmark_circle, size: Sizes.iconRow, color: e.ok),
            const SizedBox(width: Space.s8),
            Expanded(child: Text('Signed in', style: e.strong)),
          ],
        ),
        if (detail.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Padding(
            padding: const EdgeInsets.only(left: Space.s20),
            child: Text(detail, style: e.small.tint(e.muted)),
          ),
        ],
        if (probeError != null) ...[
          const SizedBox(height: Space.s8),
          Text(
            'The model probe failed: $probeError',
            style: e.small.tint(e.err),
          ),
        ],
        const SizedBox(height: Space.s16),
        Text(
          'Every project on ${widget.host} can use it. Its usage is shown on '
          'the Inference page.',
          style: e.small.tint(e.muted),
        ),
      ],
    );
  }
}

class _Failed extends StatelessWidget {
  const _Failed({required this.signIn});

  final SubscriptionSignInModel signIn;

  @override
  Widget build(BuildContext context) {
    final current = signIn.signIn;
    final reason = current?.reason ?? '';
    final message = (current?.message ?? '').trim();
    const setting =
        'Turn on device code sign-in under Security in ChatGPT’s settings '
        'first.';
    if (reason == 'expired') {
      return const _Notice(
        title: 'The code ran out',
        message:
            'Nobody approved it within 15 minutes. If ChatGPT refused the '
            'code, turn on device code sign-in under Security in ChatGPT’s '
            'settings first.',
      );
    }
    if (reason == 'refused') {
      return const _Notice(
        title: 'ChatGPT refused the sign-in',
        message: 'It ended the sign-in. $setting',
      );
    }
    if (reason == 'unavailable') {
      return const _Notice(
        title: 'ChatGPT did not offer a sign-in code',
        message: 'The account may not allow signing in with a code. $setting',
      );
    }
    if (reason == 'storage') {
      return _Notice(
        title: 'This host cannot keep the sign-in',
        message: message.isEmpty
            ? 'No place on this host takes a sign-in.'
            : message,
      );
    }
    if (reason == 'network') {
      return _Notice(
        title: 'This host could not reach ChatGPT',
        message: message.isEmpty
            ? 'Check the connection and get a new code.'
            : message,
      );
    }
    return _Notice(
      title: 'The sign-in did not finish',
      message: message.isEmpty ? 'Get a new code and try again.' : message,
    );
  }
}

class _Notice extends StatelessWidget {
  const _Notice({required this.title, required this.message});

  final String title;
  final String message;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Icon(
              Glyphs.exclamationmark_circle,
              size: Sizes.iconRow,
              color: e.warn,
            ),
            const SizedBox(width: Space.s8),
            Expanded(child: Text(title, style: e.bodyStrong)),
          ],
        ),
        const SizedBox(height: Space.s8),
        Padding(
          padding: const EdgeInsets.only(left: Space.s20),
          child: Text(message, style: e.small.tint(e.muted)),
        ),
      ],
    );
  }
}

class _Step extends StatelessWidget {
  const _Step({required this.number, required this.title, required this.child});

  final int number;
  final String title;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Pill('$number'),
        const SizedBox(width: Space.s8),
        Expanded(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              Text(title, style: e.bodyStrong),
              const SizedBox(height: Space.s8),
              child,
            ],
          ),
        ),
      ],
    );
  }
}

String? _kept(String host, String? kept) => switch (kept) {
  'file' =>
    'The sign-in will be kept on $host in a private file, because it has no '
        'keyring. The file is not encrypted.',
  'keychain' => 'The sign-in will be kept in the keychain on $host.',
  _ => null,
};

String _clock(Duration left) {
  final seconds = left.inSeconds < 0 ? 0 : left.inSeconds;
  final minutes = seconds ~/ 60;
  final rest = seconds % 60;
  return '$minutes:${rest.toString().padLeft(2, '0')}';
}
