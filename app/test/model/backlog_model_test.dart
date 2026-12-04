import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/model/backlog_model.dart';

import '../support/fake_bridge.dart';
import '../support/sockets.dart';

/// One backlog entry as the bridge answers it.
Map<String, Object?> backlogJson({
  required String id,
  int version = 1,
  String state = 'open',
  String title = 'Tidy the docs',
  String notes = 'The readme first.',
}) => {
  'id': id,
  'projectRoot': '/home/u/alpha',
  'title': title,
  'notes': notes,
  'tags': ['docs'],
  'rank': 'a0',
  'state': state,
  'source': {'kind': 'person'},
  'version': version,
  'createdAt': '2026-11-17T04:00:00Z',
  'updatedAt': '2026-11-17T04:00:00Z',
};

/// The working draft a start answers with.
Map<String, Object?> draftJson() => {
  'id': 'draft-1',
  'projectRoot': '/home/u/alpha',
  'version': 1,
  'state': 'editing',
  'content': {
    'title': 'Tidy the docs',
    'plan': 'The readme first.',
    'spec': '',
    'repoId': 'repo-1',
    'targetBranchOverride': '',
    'workspaceOverride': '',
    'implementerOverride': '',
    'reviewerOverride': '',
    'reviewerInstructions': '',
    'maxRoundsOverride': '',
    'ciPollOverride': '',
    'ciWaitOverride': '',
    'checksMode': '',
    'expectedChecksText': '',
    'native': true,
    'nativeChosen': true,
    'implementerAuto': true,
    'noRequiredCiAcknowledged': true,
    'backlogEntryId': 'entry-1',
  },
  'updatedAt': '2026-11-17T04:00:00Z',
};

FakeReply jsonReply(Object body, {int status = 200}) => FakeReply(
  status,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(body),
);

void main() {
  late FakeBridge fake;
  late BacklogModel backlog;

  setUp(() async {
    // flutter_test's binding answers every HttpClient with 400; the fake
    // bridge is on this machine, so the real client is wanted back.
    HttpOverrides.global = null;
    final box = await socketBridge();
    fake = box.bridge;
    backlog = BacklogModel(
      BridgeClient(box.transport),
      projectRoot: '/home/u/alpha',
      now: () => DateTime.utc(2026, 11, 17, 4),
    );
    addTearDown(backlog.dispose);
  });

  test('loads one project\u2019s entries in the bridge\u2019s order', () async {
    fake.reply(
      'GET',
      '/api/factory/backlog',
      jsonReply({
        'entries': [
          backlogJson(id: 'entry-1'),
          backlogJson(id: 'entry-2', version: 2, state: 'started'),
        ],
      }),
    );

    await backlog.load();

    expect(backlog.loaded, isTrue);
    expect(backlog.entries.map((entry) => entry.id), ['entry-1', 'entry-2']);
    expect(backlog.entryOf('entry-2')?.state, 'started');
    expect(backlog.failure, isNull);
    expect(
      fake.requests.single.uri,
      '/api/factory/backlog?project=%2Fhome%2Fu%2Falpha',
    );
  });

  test('a stale backlog edit reloads and keeps the text', () async {
    // The entry as the person read it…
    fake.replyOnce(
      'GET',
      '/api/factory/backlog',
      jsonReply({
        'entries': [backlogJson(id: 'entry-1', version: 3)],
      }),
    );
    // The bridge refuses the edit: the entry moved since it was read, and the
    // answer carries the entry that is stored now.
    final moved = backlogJson(
      id: 'entry-1',
      version: 9,
      title: 'Tidy the docs, as another device wrote it',
    );
    // …and the list as it is when the refusal is read again.
    fake.reply(
      'GET',
      '/api/factory/backlog',
      jsonReply({
        'entries': [moved],
      }),
    );
    fake.reply(
      'PUT',
      '/api/factory/backlog/entry-1',
      jsonReply({
        'error': 'expected version 3, have 9',
        'code': 'conflict',
        'entry': moved,
      }, status: 409),
    );
    await backlog.load();

    final answered = await backlog.edit(
      'entry-1',
      notes: 'The readme, and then the guide.',
    );

    expect(answered, isNull);
    // The edit was decided against version 3, which is what the person read.
    final put = fake.requests.firstWhere((r) => r.method == 'PUT');
    expect(jsonDecode(put.body), containsPair('expectedVersion', 3));
    expect(
      jsonDecode(put.body),
      containsPair('notes', 'The readme, and then the guide.'),
    );
    // The refusal is a reload, not a failure: the list is the bridge's again…
    expect(backlog.loaded, isTrue);
    expect(backlog.entryOf('entry-1')?.version, 9);
    expect(
      backlog.entryOf('entry-1')?.title,
      'Tidy the docs, as another device wrote it',
    );
    expect(fake.requests.where((r) => r.method == 'GET'), hasLength(2));
    // …and what the person typed survives it.
    expect(backlog.kept?.entryID, 'entry-1');
    expect(backlog.kept?.notes, 'The readme, and then the guide.');
    expect(backlog.failure, isNull);
  });

  test('an edit saved again clears the kept text', () async {
    fake.reply(
      'GET',
      '/api/factory/backlog',
      jsonReply({
        'entries': [backlogJson(id: 'entry-1')],
      }),
    );
    fake.replyOnce(
      'PUT',
      '/api/factory/backlog/entry-1',
      jsonReply({'error': 'conflict', 'code': 'conflict'}, status: 409),
    );
    fake.reply(
      'PUT',
      '/api/factory/backlog/entry-1',
      jsonReply({'entry': backlogJson(id: 'entry-1', version: 2)}),
    );
    await backlog.load();
    await backlog.edit('entry-1', title: 'Tidy the docs first');

    final saved = await backlog.edit('entry-1', title: 'Tidy the docs first');

    expect(saved?.version, 2);
    expect(backlog.kept, isNull);
    expect(backlog.entryOf('entry-1')?.version, 2);
  });

  test('start answers the working draft', () async {
    fake.reply(
      'GET',
      '/api/factory/backlog',
      jsonReply({
        'entries': [backlogJson(id: 'entry-1', version: 4)],
      }),
    );
    fake.reply(
      'POST',
      '/api/factory/backlog/entry-1/start',
      jsonReply({
        'entry': backlogJson(id: 'entry-1', version: 5, state: 'started'),
        'draft': draftJson(),
      }),
    );
    await backlog.load();

    final started = await backlog.start('entry-1');

    // The draft is the one the entry recorded, so the review opens what was
    // actually made rather than a second draft of the same text.
    expect(started?.draft.id, 'draft-1');
    expect(started?.draft.content.backlogEntryID, 'entry-1');
    expect(backlog.entryOf('entry-1')?.state, 'started');
    final post = fake.requests.firstWhere((r) => r.method == 'POST');
    expect(post.uri, '/api/factory/backlog/entry-1/start');
    expect(jsonDecode(post.body), containsPair('expectedVersion', 4));
  });

  test('add puts the entry at the bottom and drop keeps it', () async {
    fake.reply(
      'GET',
      '/api/factory/backlog',
      jsonReply({
        'entries': [backlogJson(id: 'entry-1')],
      }),
    );
    fake.reply(
      'POST',
      '/api/factory/backlog',
      jsonReply({'entry': backlogJson(id: 'entry-2')}, status: 201),
    );
    fake.reply(
      'PUT',
      '/api/factory/backlog/entry-2',
      jsonReply({
        'entry': backlogJson(id: 'entry-2', version: 2, state: 'dropped'),
      }),
    );
    await backlog.load();

    final added = await backlog.add(title: 'Tidy the docs');
    await backlog.drop('entry-2');

    expect(added?.id, 'entry-2');
    expect(backlog.entries.map((entry) => entry.id), ['entry-1', 'entry-2']);
    // A dropped entry is kept: the list still holds it, in its state.
    expect(backlog.entryOf('entry-2')?.state, 'dropped');
    expect(backlog.failure, isNull);
  });

  test(
    'a refusal that is not a conflict says so in the bridge\u2019s words',
    () async {
      fake.reply(
        'GET',
        '/api/factory/backlog',
        jsonReply({
          'entries': [backlogJson(id: 'entry-1')],
        }),
      );
      fake.reply(
        'PUT',
        '/api/factory/backlog/entry-1',
        jsonReply({
          'error': 'invalid backlog request: title required',
          'code': 'invalid_input',
        }, status: 400),
      );
      await backlog.load();

      final answered = await backlog.edit('entry-1', title: '   ');

      expect(answered, isNull);
      expect(backlog.failure, 'invalid backlog request: title required');
      // Nothing was reloaded: the list was not stale, the edit was refused.
      expect(fake.requests.where((r) => r.method == 'GET'), hasLength(1));
    },
  );
}
