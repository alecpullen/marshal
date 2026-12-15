import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';

/// The routes a composer posts, recorded so a test can see which one ran.
class _Routes {
  final prompts = <String>[];
  final steers = <String>[];
  final modes = <String>[];
  int cancels = 0;
  String accessMode = 'act';
  bool accessAuto = false;
  bool fail = false;
  bool failCancel = false;

  /// What [prompt] and [steer] throw instead of their plain refusal, when the
  /// test has a shape of its own to carry — a drain's typed answer.
  Object? failWith;

  Future<void> prompt(String text) async {
    if (failWith != null) throw failWith!;
    if (fail) throw Exception('refused');
    prompts.add(text);
  }

  Future<void> steer(String text) async {
    if (failWith != null) throw failWith!;
    if (fail) throw Exception('refused');
    steers.add(text);
  }

  Future<void> cancel() async {
    cancels++;
    if (failCancel) throw Exception('refused');
  }

  Future<void> setMode(String mode) async {
    if (fail) throw Exception('refused');
    modes.add(mode);
    accessMode = mode;
  }

  Future<AccessState> access() async => AccessState(
    mode: accessMode,
    auto: accessAuto,
    system: false,
    revision: 1,
  );

  ComposerModel model(ThreadViewState view, {bool running = false}) =>
      ComposerModel(
        prompt: prompt,
        steer: steer,
        cancel: cancel,
        setMode: setMode,
        access: access,
        view: view,
        running: running,
      );
}

void main() {
  late ThreadViewState view;
  late _Routes routes;

  setUp(() {
    view = ThreadViewState();
    routes = _Routes();
  });

  tearDown(() => view.dispose());

  test('prompts when the session is idle', () async {
    final model = routes.model(view);
    await model.send('fix the login bug');

    expect(routes.prompts, ['fix the login bug']);
    expect(routes.steers, isEmpty);
    expect(model.running, isTrue, reason: 'a prompt starts the turn');
    expect(view.draft, isEmpty, reason: 'the draft clears once accepted');
    model.dispose();
  });

  test('steers when the turn is running', () async {
    final model = routes.model(view, running: true);
    await model.send('use the existing store');

    expect(routes.steers, ['use the existing store']);
    expect(routes.prompts, isEmpty);
    model.dispose();
  });

  test('an empty draft sends nothing', () async {
    final model = routes.model(view);
    await model.send('   ');
    expect(routes.prompts, isEmpty);
    model.dispose();
  });

  test('a refused send keeps the draft and says why', () async {
    final model = routes.model(view);
    view.draft = 'fix it';
    routes.fail = true;

    await model.send('fix it');

    expect(view.draft, 'fix it');
    expect(model.failure, contains('refused'));
    expect(model.running, isFalse);
    model.dispose();
  });

  test('stop asks to cancel, and the session confirms the stop', () async {
    final model = routes.model(view, running: true);
    await model.stop();

    // Cancelling is a request: until the session reports the turn ended, the
    // turn is still running and the composer says what it waits for.
    expect(routes.cancels, 1);
    expect(model.cancellationRequested, isTrue);
    expect(model.running, isTrue);

    // The session's own report is the confirmation.
    model.setRunning(false);
    expect(model.cancellationRequested, isFalse);
    expect(model.running, isFalse);
    model.dispose();
  });

  test(
    'a refused cancel leaves the turn running with no request recorded',
    () async {
      final model = routes.model(view, running: true);
      routes.failCancel = true;

      await model.stop();

      expect(routes.cancels, 1);
      expect(model.failure, contains('refused'));
      expect(model.cancellationRequested, isFalse);
      expect(model.running, isTrue);
      model.dispose();
    },
  );

  test('a still-running report does not confirm the stop', () async {
    final model = routes.model(view, running: true);
    await model.stop();
    expect(model.cancellationRequested, isTrue);

    // The session says the turn is still running: that is not the stop the
    // composer asked for, so the request stands.
    model.setRunning(true);
    expect(model.cancellationRequested, isTrue);

    model.setRunning(false);
    expect(model.cancellationRequested, isFalse);
    expect(model.running, isFalse);
    model.dispose();
  });

  test('the mode chip posts the mode it chose', () async {
    final model = routes.model(view);
    await model.selectMode('act');

    expect(routes.modes, ['act']);
    expect(model.permissionMode, 'Act');
    expect(model.readOnly, isFalse);
    model.dispose();
  });

  test('a session in ask mode can still be prompted', () async {
    routes.accessMode = 'ask';
    final model = routes.model(view);
    await model.refreshAccess();

    // Mode never makes the composer read-only: ask mode can still be prompted,
    // and the bridge asks for approval where it needs one.
    expect(model.permissionMode, 'Ask');
    expect(model.readOnly, isFalse);
    await model.send('hello');
    expect(routes.prompts, ['hello']);
    model.dispose();
  });

  test('the chip names act with auto', () async {
    routes
      ..accessMode = 'act'
      ..accessAuto = true;
    final model = routes.model(view);
    await model.refreshAccess();

    expect(model.permissionMode, 'Act · Auto');
    model.dispose();
  });

  test('a draft belongs to the thread and outlives a composer', () {
    final first = routes.model(view);
    view.draft = 'half a thought';
    first.dispose();

    // A reconnect builds a new composer over the same thread's state.
    final second = routes.model(view);
    expect(view.draft, 'half a thought');
    second.dispose();
  });

  test('a send clears the shared draft at the revision it actually read', () async {
    // The daemon holds this thread's draft at revision 3, as a device that has
    // already synced it once would have read.
    var daemonText = 'what was typed';
    var daemonRevision = 3;
    final cleared = <int>[];
    await view.shareDraft(
      SharedDraftRoutes(
        debounce: Duration.zero,
        read: () async =>
            SharedDraft(text: daemonText, revision: daemonRevision),
        save: (text, {required expectedRevision}) async {
          daemonRevision++;
          daemonText = text;
          return SharedDraft(text: daemonText, revision: daemonRevision);
        },
        clear: ({required expectedRevision}) async {
          cleared.add(expectedRevision);
          daemonRevision++;
          daemonText = '';
          return SharedDraft(text: '', revision: daemonRevision);
        },
      ),
    );
    expect(view.sharedDraft!.revision, 3);

    final model = routes.model(view);
    await model.send('what was typed');
    // The clear runs with the send rather than before it; one turn of the
    // event loop is enough for the fake's future to settle.
    await Future<void>.delayed(Duration.zero);

    expect(cleared, [3], reason: 'only the revision this device read');
    expect(view.draft, isEmpty);
    model.dispose();
  });

  test('a send that answers after dispose notifies nobody', () async {
    // The thread can close while a prompt is still in flight. Its answer must
    // not reach a disposed ChangeNotifier — that asserts in a debug/test build.
    final gate = Completer<void>();
    final model = ComposerModel(
      prompt: (_) => gate.future,
      steer: (_) async {},
      cancel: () async {},
      setMode: (_) async {},
      access: () async =>
          AccessState(mode: 'act', auto: false, system: false, revision: 1),
      view: view,
    );
    final sending = model.send('fix the login bug');
    model.dispose();
    gate.complete();
    await sending;
  });
}
