import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' hide SuggestionSource;
import 'package:marshal_app/src/client/transport.dart';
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

  test("a new composer sends an earlier one's failed message again", () async {
    final sent = <PromptRequest>[];
    var refuse = true;
    ComposerModel build() => ComposerModel(
      prompt: (_) async {},
      promptRequest: (request) async {
        if (refuse) throw Exception('refused');
        sent.add(request);
      },
      steer: (_) async {},
      cancel: () async {},
      setMode: (_) async {},
      access: routes.access,
      files: () => ['lib/a.dart'],
      view: view,
    );
    final first = build();
    first.attach('notes.txt', Uint8List.fromList(utf8.encode('cold starts')));
    view.draft = '@lib/a.dart';
    first.draftChanged('@lib/a.dart');
    await first.chooseSuggestion(0);
    view.draft = 'fix it';
    await first.send('fix it');
    first.dispose();

    refuse = false;
    final second = build()..takeOver();
    final failed = view.outgoing.singleWhere((message) => message.failed);
    expect(failed.again, isNotNull);
    await failed.again!();

    expect(sent, hasLength(1));
    expect(sent.single.text, 'fix it');
    expect(sent.single.links!.single.path, 'lib/a.dart');
    expect(sent.single.attachments!.single.name, 'notes.txt');
    expect(failed.state, OutgoingState.sent);
    second.dispose();
  });

  test('a takeover survives the old composer disposing after it', () async {
    // On a remount the new page takes the shared view over before the old
    // page's dispose runs; the old dispose must not clear the new handler.
    final sent = <PromptRequest>[];
    var refuse = true;
    ComposerModel build() => ComposerModel(
      prompt: (_) async {},
      promptRequest: (request) async {
        if (refuse) throw Exception('refused');
        sent.add(request);
      },
      steer: (_) async {},
      cancel: () async {},
      setMode: (_) async {},
      access: routes.access,
      files: () => ['lib/a.dart'],
      view: view,
    );
    final first = build();
    view.draft = 'fix it';
    await first.send('fix it');

    refuse = false;
    final second = build()..takeOver();
    first.dispose();
    final failed = view.outgoing.singleWhere((message) => message.failed);
    expect(failed.again, isNotNull);
    await failed.again!();

    expect(sent, hasLength(1));
    expect(sent.single.text, 'fix it');
    expect(failed.state, OutgoingState.sent);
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

  group('commands', () {
    test('slash lists the commands', () async {
      final routes = _CommandRoutes(
        commands: const [
          CommandInfo(
            name: 'help',
            description: 'Show the commands this session has',
            kind: 'headless',
          ),
          CommandInfo(
            name: 'review',
            description: 'Review the working diff',
            kind: 'prompt',
            promptBody: 'Review the working diff against main.',
          ),
        ],
      );
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      model.draftChanged('/');
      await pumpEventQueue();
      expect(model.suggestions, isNotNull);
      expect(model.suggestions!.source, SuggestionSource.command);
      expect(
        [for (final item in model.suggestions!.items) item.title],
        ['/help', '/review'],
      );

      // Typing after the slash filters the list.
      model.draftChanged('/re');
      expect(
        [for (final item in model.suggestions!.items) item.title],
        ['/review'],
      );

      // A slash that is not at the start of the field is part of the
      // sentence, not the beginning of a command.
      model.draftChanged('see src/main.dart');
      expect(model.suggestions, isNull);
    });

    test('a prompt command fills the composer', () async {
      final routes = _CommandRoutes(
        commands: const [
          CommandInfo(
            name: 'review',
            description: 'Review the working diff',
            kind: 'prompt',
            promptBody: 'Review the working diff against main.',
          ),
        ],
      );
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      view.draft = '/';
      model.draftChanged('/');
      await pumpEventQueue();
      await model.chooseSuggestion(0);

      // A prompt command is the person's own turn: its body becomes the draft
      // and nothing is run, so they can read it before sending.
      expect(view.draft, 'Review the working diff against main.');
      expect(routes.ran, isEmpty);
      expect(model.suggestions, isNull);
    });

    test('a headless command shows its text', () async {
      final routes = _CommandRoutes(
        commands: const [
          CommandInfo(name: 'help', description: 'Show them', kind: 'headless'),
        ],
      );
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      view.draft = '/help';
      model.draftChanged('/help');
      await pumpEventQueue();
      await model.chooseSuggestion(0);

      expect(routes.ran, ['help']);
      expect(model.lastResult?.text, 'ran help');
      expect(model.lastResultCommand, 'help');
      // The line that asked for it is cleared, so the field is ready for what
      // comes next.
      expect(view.draft, isEmpty);
    });

    test('Enter on a command line runs it with its arguments', () async {
      final routes = _CommandRoutes(
        commands: const [
          CommandInfo(name: 'review', description: 'Review', kind: 'headless'),
        ],
      );
      final view = ThreadViewState()..draft = '/review main';
      final model = routes.model(view);
      addTearDown(model.dispose);

      await model.send('/review main');
      expect(routes.ran, ['review main']);
      expect(routes.argsSeen.single, ['main']);
      expect(routes.prompts, isEmpty, reason: 'a command is not a turn');
    });

    test('a command during a turn says to wait', () async {
      final routes = _CommandRoutes(
        commands: const [
          CommandInfo(name: 'help', description: 'Show them', kind: 'headless'),
        ],
        failWith: BridgeFailure(
          409,
          '{"error":"Wait for the turn to finish."}',
        ),
      );
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      await model.runCommand('help', const []);
      expect(model.failure, 'Wait for the turn to finish.');
      expect(model.lastResult, isNull);
    });

    test('a command list that fails says so in the menu', () async {
      final routes = _CommandRoutes(
        failList: Exception('the agent did not answer'),
      );
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      model.draftChanged('/');
      await pumpEventQueue();
      expect(model.suggestions, isNotNull);
      expect(model.suggestions!.items, isEmpty);
      expect(model.suggestions!.error, contains('the agent did not answer'));
    });

    test('a typed prompt command is sent as a turn, not run', () async {
      final routes = _CommandRoutes(
        commands: const [
          CommandInfo(
            name: 'review',
            description: 'Review',
            kind: 'prompt',
            promptBody: 'Review the working diff against main.',
          ),
        ],
      );
      final view = ThreadViewState()..draft = '/review main';
      final model = routes.model(view);
      addTearDown(model.dispose);

      await model.send('/review main');

      // session/command refuses a prompt command, so the body is the turn's
      // text and what followed the name is appended as the terminal appends
      // it; the line that asked is what clears.
      expect(routes.ran, isEmpty);
      expect(routes.prompts, ['Review the working diff against main.\n\nmain']);
      expect(view.draft, isEmpty);
    });

    test(
      'a filtered command keeps the arguments typed after the name',
      () async {
        final routes = _CommandRoutes(
          commands: const [
            CommandInfo(
              name: 'help',
              description: 'Show them',
              kind: 'headless',
            ),
          ],
        );
        final view = ThreadViewState()..draft = '/h models';
        final model = routes.model(view);
        addTearDown(model.dispose);

        model.draftChanged('/h models');
        await pumpEventQueue();
        expect(model.suggestions!.items.single.value, 'help');
        await model.chooseSuggestion(0);

        // "h" narrowed to /help, and "models" is still help's argument.
        expect(routes.ran, ['help models']);
      },
    );

    test('a command list still being read says it is loading', () async {
      final gate = Completer<CommandList>();
      final view = ThreadViewState();
      final model = ComposerModel(
        prompt: (_) async {},
        steer: (_) async {},
        cancel: () async {},
        setMode: (_) async {},
        access: () async => const AccessState(
          mode: 'act',
          auto: false,
          system: false,
          revision: 1,
        ),
        commands: () => gate.future,
        runCommand: (name, args) async => CommandResult(text: 'ran $name'),
        view: view,
      );
      addTearDown(model.dispose);

      model.draftChanged('/');
      expect(model.suggestions!.loading, isTrue);
      expect(model.suggestions!.items, isEmpty);

      gate.complete(const CommandList(commands: []));
      await pumpEventQueue();
      expect(model.suggestions!.loading, isFalse);
    });

    test('a command clears only the line that ran it', () async {
      final gate = Completer<CommandResult>();
      final view = ThreadViewState()..draft = '/help';
      final model = ComposerModel(
        prompt: (_) async {},
        steer: (_) async {},
        cancel: () async {},
        setMode: (_) async {},
        access: () async => const AccessState(
          mode: 'act',
          auto: false,
          system: false,
          revision: 1,
        ),
        commands: () async => const CommandList(
          commands: [
            CommandInfo(
              name: 'help',
              description: 'Show them',
              kind: 'headless',
            ),
          ],
        ),
        runCommand: (name, args) => gate.future,
        view: view,
      );
      addTearDown(model.dispose);
      model.attach('notes.txt', Uint8List.fromList(utf8.encode('kept')));

      final running = model.send('/help');
      // A further sentence typed while the command is running.
      view.draft = '/help and then some';
      gate.complete(const CommandResult(text: 'the commands'));
      await running;

      expect(
        view.draft,
        '/help and then some',
        reason: 'the command erased words typed after it started',
      );
      expect(
        model.attachments,
        hasLength(1),
        reason: 'a headless command transmits no attachments',
      );
    });
  });

  group('mentions', () {
    test('@ lists the thread’s files', () async {
      final routes = _MentionRoutes(
        files: const ['lib/main.dart', 'lib/src/theme.dart', 'docs/notes.md'],
      );
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      // Best match first: a base name that starts with what was typed beats a
      // base name that merely contains it.
      model.draftChanged('look at @th');
      expect(model.suggestions?.source, SuggestionSource.file);
      expect(
        [for (final item in model.suggestions!.items) item.title],
        ['lib/src/theme.dart'],
      );

      model.draftChanged('look at @.dart');
      expect(
        [for (final item in model.suggestions!.items) item.title],
        ['lib/main.dart', 'lib/src/theme.dart'],
      );
    });

    test('a chosen file is sent as a link', () async {
      final routes = _MentionRoutes(files: const ['lib/src/theme.dart']);
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      view.draft = 'tidy @';
      model.draftChanged('tidy @');
      await model.chooseSuggestion(0);

      expect(model.mentions, ['lib/src/theme.dart']);
      // The "@query" that asked for the file is gone from the text: the chip
      // is the reference, so the sentence keeps its shape.
      expect(view.draft, 'tidy');

      await model.send('tidy');
      expect(
        [for (final link in routes.sent.single.links ?? const []) link.path],
        ['lib/src/theme.dart'],
      );
    });

    test('a removed chip is not sent', () async {
      final routes = _MentionRoutes(files: const ['lib/src/theme.dart']);
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      model.draftChanged('tidy @');
      await model.chooseSuggestion(0);
      model.removeMention('lib/src/theme.dart');
      expect(model.mentions, isEmpty);

      await model.send('tidy');
      expect(routes.sent.single.links ?? const [], isEmpty);
    });

    test('a thread without files types @', () async {
      final routes = _MentionRoutes(none: true);
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      expect(model.offersMentions, isFalse);
      model.draftChanged('@');
      expect(model.suggestions, isNull);
    });

    test('a name holding two dots is not offered', () async {
      // The bridge refuses a link whose path holds "..", as the session does,
      // so the menu does not list one: a chip the send would be turned away
      // for is a chip that wasted the person's click.
      final routes = _MentionRoutes(
        files: const ['docs/notes.md', 'docs/file..txt', 'a/../b'],
      );
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      model.draftChanged('look at @');
      expect(model.suggestions?.source, SuggestionSource.file);
      expect(
        [for (final item in model.suggestions!.items) item.title],
        ['docs/notes.md'],
      );
    });

    test('a chip added while a prompt is in flight is kept', () async {
      final gate = Completer<void>();
      final sent = <PromptRequest>[];
      final view = ThreadViewState()..draft = 'send this';
      final model = ComposerModel(
        prompt: (_) async {},
        steer: (_) async {},
        cancel: () async {},
        setMode: (_) async {},
        access: () async => const AccessState(
          mode: 'act',
          auto: false,
          system: false,
          revision: 1,
        ),
        promptRequest: (request) {
          sent.add(request);
          return gate.future;
        },
        view: view,
      );
      addTearDown(model.dispose);

      model.attach('first.txt', Uint8List.fromList(utf8.encode('sent')));
      final sending = model.send('send this');
      // A second file attached while the first request is still out: it was
      // not in the payload, so it is not the send's to consume.
      model.attach('second.txt', Uint8List.fromList(utf8.encode('kept')));
      gate.complete();
      await sending;

      expect(sent.single.attachments!.map((file) => file.name), ['first.txt']);
      expect(model.attachments.map((file) => file.name), ['second.txt']);
    });
  });

  group('attachments', () {
    test('a text file attaches', () async {
      final routes = _MentionRoutes();
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      final attached = model.attach(
        'notes.txt',
        Uint8List.fromList(utf8.encode('cold starts only')),
      );
      expect(attached, isTrue);
      expect(model.attachments.single.name, 'notes.txt');
      expect(model.attachments.single.text, 'cold starts only');
      expect(model.failure, isNull);
    });

    test('a binary file is refused', () async {
      final routes = _MentionRoutes();
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      // A NUL byte, or bytes that are not UTF-8 at all: either is a file the
      // turn cannot carry, and the words say what can be.
      expect(model.attach('blob.bin', Uint8List.fromList([1, 0, 2])), isFalse);
      expect(model.attachments, isEmpty);
      expect(model.failure, ComposerModel.notTextWords);

      expect(
        model.attach('latin1.txt', Uint8List.fromList([0xff, 0xfe])),
        isFalse,
      );
      expect(model.failure, ComposerModel.notTextWords);
    });

    test('the limits are enforced', () async {
      final routes = _MentionRoutes();
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      final one = Uint8List(ComposerModel.attachmentLimit + 1)
        ..fillRange(0, ComposerModel.attachmentLimit + 1, 0x61);
      expect(model.attach('big.txt', one), isFalse);
      expect(model.failure, contains('256 KiB'));

      final chunk = Uint8List(ComposerModel.attachmentLimit)
        ..fillRange(0, ComposerModel.attachmentLimit, 0x61);
      for (var i = 0; i < 4; i++) {
        expect(model.attach('part$i.txt', chunk), isTrue);
      }
      // Four files of 256 KiB are exactly 1 MiB; a fifth crosses the total.
      expect(model.attach('fifth.txt', chunk), isFalse);
      expect(model.failure, contains('1 MiB'));
      expect(model.attachments, hasLength(4));
    });

    test('attachments are sent', () async {
      final routes = _MentionRoutes();
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      model.attach(
        'notes.txt',
        Uint8List.fromList(utf8.encode('cold starts only')),
      );
      // The draft is the text being sent: a send only takes what it
      // acknowledged, so a newer sentence leaves the chips where they are.
      view.draft = 'summarise this';
      await model.send('summarise this');

      final sent = routes.sent.single;
      expect(sent.text, 'summarise this');
      expect(sent.attachments!.single.name, 'notes.txt');
      expect(sent.attachments!.single.text, 'cold starts only');
      // A send takes what it carried, so the next one starts with none.
      expect(model.attachments, isEmpty);
    });

    test('chips alone carry a sentence the bridge accepts', () async {
      final routes = _MentionRoutes();
      final view = ThreadViewState();
      final model = routes.model(view);
      addTearDown(model.dispose);

      model.attach('notes.txt', Uint8List.fromList(utf8.encode('cold starts')));

      await model.send('');

      final sent = routes.sent.single;
      expect(sent.text, isNotEmpty);
      expect(sent.text, ComposerModel.chipWords(attachments: 1, mentions: 0));
      expect(sent.attachments!.single.name, 'notes.txt');
      expect(model.attachments, isEmpty);
    });

    test('a size is counted in bytes, and never rounded down to a limit', () {
      // 'é' is two UTF-8 bytes but one UTF-16 code unit, so the chip must not
      // size it as one byte.
      const file = PromptFile(name: 'accented.txt', text: 'é');
      expect(ComposerModel.attachmentBytes(file), 2);
      expect(
        ComposerModel.sizeWords(ComposerModel.attachmentBytes(file)),
        '2 B',
      );

      // A byte past a limit reads as the next unit, never as the limit itself.
      expect(ComposerModel.sizeWords(ComposerModel.attachmentLimit), '256 KiB');
      expect(
        ComposerModel.sizeWords(ComposerModel.attachmentLimit + 1),
        '257 KiB',
      );
      expect(ComposerModel.sizeWords(ComposerModel.attachmentsLimit), '1 MiB');
      expect(
        ComposerModel.sizeWords(ComposerModel.attachmentsLimit + 1),
        '2 MiB',
      );
    });

    test('a steer leaves the attachments for the next send', () async {
      final sent = <PromptRequest>[];
      final steers = <String>[];
      final view = ThreadViewState()..draft = 'also check the cache';
      final model = ComposerModel(
        prompt: (_) async {},
        steer: (text) async => steers.add(text),
        cancel: () async {},
        setMode: (_) async {},
        access: () async => const AccessState(
          mode: 'act',
          auto: false,
          system: false,
          revision: 1,
        ),
        promptRequest: (request) async => sent.add(request),
        view: view,
        running: true,
      );
      addTearDown(model.dispose);
      model.attach('notes.txt', Uint8List.fromList(utf8.encode('cold starts')));

      await model.send('also check the cache');

      // A steer carries text alone, so it transmits no chips and consumes
      // none: they wait for a prompt that will.
      expect(steers, ['also check the cache']);
      expect(sent, isEmpty);
      expect(model.attachments, hasLength(1));
    });

    test('a steer with only an attachment sends nothing', () async {
      final sent = <PromptRequest>[];
      final steers = <String>[];
      final view = ThreadViewState()..draft = '';
      final model = ComposerModel(
        prompt: (_) async {},
        steer: (text) async => steers.add(text),
        cancel: () async {},
        setMode: (_) async {},
        access: () async => const AccessState(
          mode: 'act',
          auto: false,
          system: false,
          revision: 1,
        ),
        promptRequest: (request) async => sent.add(request),
        view: view,
        running: true,
      );
      addTearDown(model.dispose);
      model.attach('notes.txt', Uint8List.fromList(utf8.encode('cold starts')));

      // Chips do not travel with a steer, so a steer with no words has
      // nothing to send: no sentence about a file it would not carry.
      await model.send('');

      expect(steers, isEmpty);
      expect(sent, isEmpty);
      expect(model.attachments, hasLength(1));
    });
  });
}

/// A composer whose file list and prompt request a test supplies.
class _MentionRoutes {
  _MentionRoutes({this.files = const [], this.none = false});

  final List<String> files;

  /// True for a composer built with no file route at all: a thread that offers
  /// no mentions.
  final bool none;

  final List<PromptRequest> sent = [];
  final List<String> prompts = [];

  ComposerModel model(ThreadViewState view) => ComposerModel(
    prompt: (text) async => prompts.add(text),
    steer: (_) async {},
    cancel: () async {},
    setMode: (_) async {},
    access: () async =>
        const AccessState(mode: 'act', auto: false, system: false, revision: 1),
    promptRequest: (request) async => sent.add(request),
    files: none ? null : () => files,
    view: view,
  );
}

/// The command routes a composer posts, recorded so a test can see what ran.
class _CommandRoutes {
  _CommandRoutes({this.commands = const [], this.failList, this.failWith});

  final List<CommandInfo> commands;

  /// What the command list throws instead of answering.
  final Object? failList;

  /// What a command run throws instead of answering.
  final Object? failWith;

  final ran = <String>[];
  final argsSeen = <List<String>>[];
  final prompts = <String>[];

  Future<CommandList> list() async {
    final failure = failList;
    if (failure != null) throw failure;
    return CommandList(commands: commands);
  }

  Future<CommandResult> run(String name, List<String> args) async {
    ran.add([name, ...args].join(' '));
    argsSeen.add(args);
    final failure = failWith;
    if (failure != null) throw failure;
    return CommandResult(text: 'ran $name');
  }

  ComposerModel model(ThreadViewState view) => ComposerModel(
    prompt: (text) async => prompts.add(text),
    steer: (_) async {},
    cancel: () async {},
    setMode: (_) async {},
    access: () async =>
        const AccessState(mode: 'act', auto: false, system: false, revision: 1),
    commands: list,
    runCommand: run,
    view: view,
  );
}
