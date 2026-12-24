import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/thread_paper.dart';

/// One plan a test rewrites.
class _Host implements Transport {
  final versions = <String>['First.\n\nSecond.'];
  int? status;

  @override
  Future<Response> send(Request request) async {
    if (status case final status?) {
      return Response(status: status, body: '{"error":"not_found"}');
    }
    final document = ThreadDocument(
      id: 'd',
      kind: ThreadDocumentKind.threadPlan,
      title: 'Accounts',
      order: 1,
      version: versions.length,
      bytes: 1,
      sha256: '${versions.length}',
      savedAt: '2026-11-17T04:00:00Z',
    );
    if (request.path.endsWith('/documents')) {
      return Response(
        status: 200,
        body: jsonEncode(ThreadDocuments(documents: [document]).toJson()),
      );
    }
    final version = int.parse(request.query['version'] ?? '${versions.length}');
    return Response(
      status: 200,
      body: jsonEncode(
        ThreadDocumentText(
          document: document,
          text: versions[version - 1],
        ).toJson(),
      ),
    );
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

class _Changes extends ChangeNotifier {
  int version = 0;
  void bump() {
    version++;
    notifyListeners();
  }
}

Future<void> _answered() async {
  for (var i = 0; i < 10; i++) {
    await Future<void>.delayed(Duration.zero);
  }
}

void main() {
  late _Host host;
  late _Changes changes;
  late Map<String, String> kept;

  setUp(() {
    host = _Host();
    changes = _Changes();
    kept = {};
  });

  Future<ThreadPaper> paper({String thread = 't-1'}) async {
    final paper = ThreadPaper(
      host: 'local',
      threadId: thread,
      clientFor: () => BridgeClient(host),
      changes: changes,
      version: () => changes.version,
      read: (key) => kept[key],
      write: (key, value) => kept[key] = value,
    );
    await _answered();
    return paper;
  }

  Future<void> save(String text) async {
    host.versions.add(text);
    changes.bump();
    await _answered();
  }

  test('a save is followed while the document is on screen', () async {
    final p = await paper();
    p.show();
    await save('First.\n\nSecond, rewritten.');

    expect(p.page!.blocks.map((b) => b.text), ['First.', 'Second, rewritten.']);
    expect(p.page!.blocks.map((b) => b.changed), [false, true]);
  });

  test('what changed is measured from the last look', () async {
    final first = await paper();
    first
      ..show()
      ..hide();
    await save('First, again.\n\nSecond.');

    final later = await paper();
    later.show();
    await _answered();

    expect(later.page!.blocks.map((b) => b.changed), [true, false]);
  });

  test('a comment stays until its words change', () async {
    final p = await paper();
    p.comment('d', p.page!.blocks.last, 'Why?');
    p.markSent(p.quoted.ids);

    await save('First, again.\n\nSecond.');
    expect(p.comments, hasLength(1));

    await save('First, again.\n\nSecond, rewritten.');
    expect(p.comments, isEmpty);
  });

  test('a comment not yet sent outlives a rewrite', () async {
    final p = await paper();
    p.comment('d', p.page!.blocks.last, 'Why?');

    await save('Something else.');

    expect(p.unsent, hasLength(1));
  });

  test('a message quotes the block and names the plan', () async {
    final p = await paper();
    p.comment('d', p.page!.blocks.first, 'Why?');

    expect(p.quoted.text, 'On plan 1 (Accounts):\n> First.\nWhy?');
  });

  test('comments are kept per thread', () async {
    final p = await paper();
    p.comment('d', p.page!.blocks.first, 'Why?');

    expect((await paper(thread: 't-2')).comments, isEmpty);
    expect((await paper()).comments, hasLength(1));
  });

  test('a daemon with no documents route has none, and says nothing', () async {
    host.status = 404;
    final p = await paper();

    expect(p.documents, isEmpty);
    expect(p.failure, isNull);
  });

  test('a failed read keeps what was read before', () async {
    final p = await paper();
    host.status = 503;
    changes.bump();
    await _answered();

    expect(p.documents, hasLength(1));
    expect(p.failure, 'The documents could not be read.');
  });
}
