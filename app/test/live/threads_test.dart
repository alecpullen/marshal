import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/threads_model.dart';

import 'live_bridge.dart';

/// Threads with Marshal against the bridge `TestStudioAgainstTheBridge`
/// serves: the routes the Studio calls, the daemon's own delivery pass, and a
/// scripted agent that asks a question when a message says "ask me".
///
/// The tests are one thread's life, so they run in order and share it.
void main() {
  final live = liveBridge();
  final skip = live == null
      ? 'the live bridge is not running: run '
            'MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge'
      : null;

  var id = '';

  Future<Thread?> listed() async {
    final list = await live!.client.threads();
    return list.threads.where((t) => t.id == id).firstOrNull;
  }

  /// Reads the thread until [done] holds, as delivery and the agent's turn
  /// both happen after the route has answered.
  Future<Thread> until(bool Function(Thread) done) async {
    final deadline = DateTime.now().add(const Duration(seconds: 10));
    while (true) {
      final thread = await listed();
      if (thread != null && done(thread)) return thread;
      if (DateTime.now().isAfter(deadline)) {
        fail('the thread never got there: ${thread?.toJson()}');
      }
      await Future<void>.delayed(const Duration(milliseconds: 50));
    }
  }

  group('threads', () {
    test('a first message starts a thread that the list shows', () async {
      final created = await live!.client.createThread(
        ThreadCreateRequest(
          projectID: live.extra('projectID'),
          message: const PromptRequest(
            requestID: 'live-thread-1',
            text: 'I want to export the report to CSV',
          ),
        ),
      );
      id = created.id;

      expect(await listed(), isNotNull);
      await live.waitForCall(
        'session/prompt',
        containing: 'export the report to CSV',
      );
      final idle = await until(
        (t) =>
            (t.sessionID ?? '').isNotEmpty && t.state == ThreadState.threadIdle,
      );
      expect(idle.state, ThreadState.threadIdle);
    }, skip: skip);

    test('a second message reaches the same agent, which asks', () async {
      await live!.client.sendThreadMessage(
        id,
        const PromptRequest(
          requestID: 'live-thread-2',
          text: 'Totals only, and ask me about the columns',
        ),
      );

      await live.waitForCall('session/prompt', containing: 'ask me about');
      final asking = await until((t) => t.pending != null);
      expect(asking.state, ThreadState.threadAsking);
      expect(asking.line, 'Which columns should it have?');
      expect(asking.pending!.kind, PendingKind.pendingQuestion);
      expect(asking.pending!.sessionID, asking.sessionID);
    }, skip: skip);

    test('Now lists the same question, and answering it there reaches the '
        'agent', () async {
      // The Studio's own stores over the real event stream, as main.dart
      // builds them.
      final hosts = HostRegistry(
        discovery: () async => [
          HostSpec(name: 'local', kind: HostKind.local, client: live!.client),
        ],
      );
      final store = FleetStore(hosts);
      final threads = ThreadsModel.forFleet(store, (_) => live!.client);
      final inbox = InboxModel(
        store,
        client: (_) => live!.client,
        threads: threads,
      );
      addTearDown(() {
        inbox.dispose();
        threads.dispose();
        store.dispose();
        hosts.dispose();
      });
      await hosts.discover();
      final pending = (await listed())!.pending!;
      bool isIt(Ask ask) => ask.id == pending.id;
      await _eventually(() => inbox.asks.any(isIt), 'Now to list the question');
      final ask = inbox.asks.firstWhere(isIt);
      expect(ask.sessionId, pending.sessionID);

      await inbox.answer(
        ask,
        ask.actions.firstWhere((action) => action.label == 'Only the totals'),
      );

      expect(
        await live!.waitForAnswer('thread-question-live'),
        contains('Only the totals'),
      );
      await until(
        (t) => t.pending == null && t.state == ThreadState.threadIdle,
      );
      // The stream, not a read this test asked for, takes the card away.
      await _eventually(() => !inbox.asks.any(isIt), 'the card to leave Now');
    }, skip: skip);

    test('a new name stays', () async {
      await live!.client.renameThread(id, 'CSV export');

      expect((await listed())!.title, 'CSV export');
    }, skip: skip);

    test('a closed thread takes no more messages', () async {
      final closed = await live!.client.closeThread(id);

      expect(closed.state, ThreadState.threadClosed);
      await expectLater(
        live.client.sendThreadMessage(
          id,
          const PromptRequest(requestID: 'live-thread-3', text: 'One more'),
        ),
        throwsA(
          isA<BridgeFailure>().having((e) => e.message, 'message', 'closed'),
        ),
      );
    }, skip: skip);

    test('a deleted thread is gone from the list', () async {
      await live!.client.deleteThread(id);

      expect(await listed(), isNull);
    }, skip: skip);

    test('a start on an agent that cannot run threads says why', () async {
      await expectLater(
        live!.client.createThread(
          ThreadCreateRequest(
            projectID: live.extra('projectID'),
            runner: 'nobody',
            message: const PromptRequest(
              requestID: 'live-thread-5',
              text: 'Hello',
            ),
          ),
        ),
        throwsA(
          isA<BridgeFailure>().having(
            talkFailureWords,
            'words',
            'nobody is not configured.',
          ),
        ),
      );
    }, skip: skip);

    test('a start on an unknown project is refused', () async {
      await expectLater(
        live!.client.createThread(
          const ThreadCreateRequest(
            projectID: 'no-such-project',
            message: PromptRequest(requestID: 'live-thread-4', text: 'Hello'),
          ),
        ),
        throwsA(
          isA<BridgeFailure>()
              .having((e) => e.status, 'status', 400)
              .having((e) => e.message, 'message', 'unknown_project'),
        ),
      );
    }, skip: skip);
  });

  group('thread cards', () {
    String seeded(String name) => live!.extra(name);

    /// Rewrites a plan the way the thread's agent does, with its own tool.
    Future<void> rewrite(String thread, String text) async {
      final response = await live!.transport.send(
        Request(
          method: 'POST',
          path: '/mcp',
          headers: {'Authorization': 'Bearer ${seeded('${thread}Token')}'},
          body: {
            'jsonrpc': '2.0',
            'id': 1,
            'method': 'tools/call',
            'params': {
              'name': 'thread_save_document',
              'arguments': {
                'document': seeded('${thread}Plan'),
                'kind': 'plan',
                'title': 'Accounts',
                'order': 1,
                'expected': 2,
                'text': text,
              },
            },
          },
        ),
      );
      expect(response.ok, isTrue, reason: response.body);
      expect(response.body, isNot(contains('"isError":true')));
    }

    Matcher refusal(String code) => throwsA(
      isA<BridgeFailure>()
          .having((e) => e.status, 'status', 409)
          .having((e) => e.message, 'message', code),
    );

    test('its documents are listed and read, an earlier version too', () async {
      final id = seeded('startThread');

      final list = await live!.client.threadDocuments(id);
      expect(list.documents.map((d) => d.title), [
        'Spec',
        'Accounts',
        'Sign-in',
      ]);
      final plan = seeded('startPlan');
      final newest = await live.client.threadDocument(id, plan);
      expect(newest.document.version, 2);
      expect(newest.text, contains('under its own name'));
      final earlier = await live.client.threadDocument(id, plan, version: 1);
      expect(earlier.text, contains('Store the accounts.'));
    }, skip: skip);

    test(
      'start submits and approves, and a second press adds nothing',
      () async {
        final id = seeded('startThread');
        final thread = await live!.client.thread(id);
        expect(thread.state, ThreadState.threadPlansReady);
        final card = thread.ready!;
        final press = ThreadPressRequest(
          press: ThreadReadyPress.threadPressStart,
          fingerprint: card.fingerprint,
        );

        final first = await live.client.pressThreadReady(id, card.id, press);
        expect(first.ready!.state, ThreadReadyState.threadReadyDone);
        expect(first.ready!.plans.map((p) => p.started), [true, true]);

        // The thread follows what it made, and each item has its lines.
        final ids = [for (final plan in first.ready!.plans) plan.itemID];
        final after = await live.client.thread(id);
        expect(after.items!.map((i) => i.id), unorderedEquals(ids));
        expect(after.done ?? false, isFalse);
        final progress = await live.client.threadProgress(id);
        expect(progress.stories.map((s) => s.itemID), unorderedEquals(ids));
        expect(progress.stories.expand((s) => s.lines), isNotEmpty);

        final again = await live.client.pressThreadReady(id, card.id, press);
        expect(
          again.ready!.plans.map((p) => p.itemID),
          first.ready!.plans.map((p) => p.itemID),
        );
        // The other press, once one was made.
        await expectLater(
          live.client.pressThreadReady(
            id,
            card.id,
            ThreadPressRequest(
              press: ThreadReadyPress.threadPressDrafts,
              fingerprint: card.fingerprint,
            ),
          ),
          refusal('pressed'),
        );
      },
      skip: skip,
    );

    test('a press after a document changed submits nothing', () async {
      final id = seeded('draftsThread');
      final card = (await live!.client.thread(id)).ready!;
      await rewrite('drafts', '## Steps\n\nSomething else entirely.');

      await expectLater(
        live.client.pressThreadReady(
          id,
          card.id,
          ThreadPressRequest(
            press: ThreadReadyPress.threadPressDrafts,
            fingerprint: card.fingerprint,
          ),
        ),
        refusal('changed'),
      );

      final now = (await live.client.thread(id)).ready!;
      expect(now.state, ThreadReadyState.threadReadyChanged);
      expect(now.changed, contains(seeded('draftsPlan')));
      expect(now.plans.map((p) => p.itemID ?? ''), ['', '']);
    }, skip: skip);

    test('drafts submits without approving', () async {
      // A card over the documents as they now are.
      final id = seeded('talkThread');
      final card = (await live!.client.thread(id)).ready!;

      final done = await live.client.pressThreadReady(
        id,
        card.id,
        ThreadPressRequest(
          press: ThreadReadyPress.threadPressDrafts,
          fingerprint: card.fingerprint,
        ),
      );

      expect(done.ready!.state, ThreadReadyState.threadReadyDone);
      expect(done.ready!.plans.map((p) => p.itemID), everyElement(isNotEmpty));
      expect(done.ready!.plans.map((p) => p.started ?? false), [false, false]);
    }, skip: skip);

    test('keep talking puts the card away and nothing is submitted', () async {
      final id = seeded('draftsThread');
      final card = (await live!.client.thread(id)).ready!;

      final after = await live.client.closeThreadReady(id, card.id);

      expect(after.ready, isNull);
      await expectLater(
        live.client.pressThreadReady(
          id,
          card.id,
          ThreadPressRequest(
            press: ThreadReadyPress.threadPressDrafts,
            fingerprint: card.fingerprint,
          ),
        ),
        refusal('closed'),
      );
    }, skip: skip);
  });
}

Future<void> _eventually(bool Function() done, String what) async {
  final deadline = DateTime.now().add(const Duration(seconds: 10));
  while (!done()) {
    if (DateTime.now().isAfter(deadline)) fail('gave up waiting for $what');
    await Future<void>.delayed(const Duration(milliseconds: 50));
  }
}
