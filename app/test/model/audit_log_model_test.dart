import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/audit_log_model.dart';

import '../support/fake_bridge.dart';
import '../support/sockets.dart';

/// One record as GET /api/audit answers it, built from the fields a test cares
/// about and the defaults a record of that shape carries.
Map<String, dynamic> record({
  String ts = '2026-12-14T03:00:00Z',
  String actorKind = 'person',
  String? actorName = 'alice',
  String surface = 'web',
  String method = 'POST',
  String route = 'POST /api/factory/items/{id}/commands',
  Map<String, String> ids = const {'id': 'w-1'},
  String? project,
  String? item = 'w-1',
  String? kind = 'approve',
  int status = 200,
  String? reason,
  String? summary,
}) => {
  'ts': ts,
  'actor': {'kind': actorKind, 'name': ?actorName},
  'surface': surface,
  'method': method,
  'route': route,
  'ids': ids,
  'project': ?project,
  'item': ?item,
  'kind': ?kind,
  'status': status,
  'reason': ?reason,
  'summary': ?summary,
};

/// What a test says the Studio holds, so an id is named by its title.
class _Titles implements AuditTitles {
  const _Titles({
    this.items = const {},
    this.sessions = const {},
    this.projects = const {},
  });

  final Map<String, String> items;
  final Map<String, String> sessions;
  final Map<String, String> projects;

  @override
  String? item(String id) => items[id];
  @override
  String? session(String id) => sessions[id];
  @override
  String? project(String id) => projects[id];
}

void main() {
  // flutter_test's binding answers every HttpClient with 400; the fake bridge
  // is on this machine, so the real client is wanted back.
  HttpOverrides.global = null;

  late FakeBridge bridge;
  late BridgeClient client;

  setUp(() async {
    final box = await socketBridge();
    bridge = box.bridge;
    client = BridgeClient(box.transport);
  });

  /// Answers GET /api/audit with one page and the cursor after it.
  void page(List<Map<String, dynamic>> records, {String next = ''}) =>
      bridge.reply(
        'GET',
        '/api/audit',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({
            'records': records,
            if (next.isNotEmpty) 'nextCursor': next,
          }),
        ),
      );

  AuditLogModel modelOf({AuditTitles? titles}) => AuditLogModel(
    client,
    titles: titles,
    now: () => DateTime.utc(2026, 12, 14, 4),
  );

  test('the first page loads', () async {
    page([
      record(ts: '2026-12-14T03:00:00Z'),
      record(ts: '2026-12-14T02:00:00Z', actorName: 'bob'),
    ], next: '2026-12.jsonl:7');
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();

    expect(model.error, isNull);
    expect(model.items, hasLength(2));
    expect(model.items.first.who, 'alice');
    expect(model.hasMore, isTrue);
  });

  test('the next page appends to the first', () async {
    bridge.replyOnce(
      'GET',
      '/api/audit',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'records': [record(ts: '2026-12-14T03:00:00Z')],
          'nextCursor': '2026-12.jsonl:7',
        }),
      ),
    );
    page([record(ts: '2026-12-13T03:00:00Z', actorName: 'bob')]);
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();
    await model.loadMore();

    expect(model.items.map((row) => row.who), ['alice', 'bob']);
    expect(model.hasMore, isFalse, reason: 'the second page was the last');
    // The second read carried the cursor the first answered with, and nothing
    // else changed.
    final reads = [
      for (final request in bridge.requests)
        if (request.uri.startsWith('/api/audit')) request.uri,
    ];
    expect(reads, hasLength(2));
    expect(reads.last, contains('cursor=2026-12.jsonl%3A7'));
  });

  test('a filter change reloads from the start', () async {
    page([record()], next: '2026-12.jsonl:3');
    final model = modelOf();
    addTearDown(model.dispose);
    await model.load();
    expect(model.hasMore, isTrue);

    page([record(actorName: 'bob')]);
    await model.filterPerson('alice');

    // The list is what the filter read, not the unfiltered page plus it, and
    // the walk starts again: no cursor, because the old one belongs to another
    // query.
    expect(model.items.map((row) => row.who), ['bob']);
    expect(model.hasMore, isFalse);
    expect(model.person, 'alice');
    final last = bridge.requests.last.uri;
    expect(last, contains('actor=alice'));
    expect(last, isNot(contains('cursor=')));
  });

  test('a filtered item never shows the rows from before it', () async {
    page([record(item: 'w-1')]);
    final model = modelOf();
    addTearDown(model.dispose);
    await model.load();
    expect(model.items, hasLength(1));

    // The item's reload is held in flight: the list it showed before the
    // filter changed must not stand while the new query is read.
    bridge.reply(
      'GET',
      '/api/audit',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode({
          'records': [record(item: 'w-2')],
        }),
        delay: const Duration(milliseconds: 50),
      ),
    );
    final reload = model.filterItem('w-2');
    expect(model.items, isEmpty);
    expect(model.loading, isTrue);

    await reload;

    expect(model.items.single.subjectId, 'w-2');
    expect(bridge.requests.last.uri, contains('item=w-2'));
  });

  test(
    'a filter change while a load is pending reads the new filter',
    () async {
      page([record(item: 'w-1')]);
      final model = modelOf();
      addTearDown(model.dispose);
      await model.load();
      expect(model.items, hasLength(1));

      // A reload of the unfiltered list is in flight when the person filters
      // by item: the held answer belongs to the other query, and the new one
      // is read after it.
      bridge.replyOnce(
        'GET',
        '/api/audit',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({
            'records': [record(item: 'w-1')],
          }),
          delay: const Duration(milliseconds: 50),
        ),
      );
      bridge.replyOnce(
        'GET',
        '/api/audit',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode({
            'records': [record(item: 'w-2')],
          }),
        ),
      );
      final pending = model.refresh();
      final filtered = model.filterItem('w-2');
      expect(model.items, isEmpty, reason: 'the earlier rows are gone at once');

      await pending;
      await filtered;

      expect(model.items.map((row) => row.subjectId), ['w-2']);
      expect(bridge.requests.last.uri, contains('item=w-2'));
    },
  );

  test('a host with no audit log reads as no log, not an error', () async {
    // An older daemon does not serve the route at all.
    bridge.reply(
      'GET',
      '/api/audit',
      const FakeReply(404, body: '{"error":"no such route"}'),
    );
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();

    expect(model.error, isNull, reason: 'a missing route is not a failed read');
    expect(model.noLog, isTrue);
    expect(model.items, isEmpty);
  });

  test('a record is worded from its route and kind', () async {
    page([
      record(),
      record(
        ts: '2026-12-14T02:00:00Z',
        actorKind: 'owner',
        actorName: null,
        surface: 'socket',
        route: 'POST /api/hosts',
        ids: const {'name': 'neararc'},
        item: null,
        kind: null,
      ),
    ]);
    final model = modelOf(
      titles: const _Titles(items: {'w-1': 'Factory reliability 2'}),
    );
    addTearDown(model.dispose);

    await model.load();

    expect(model.items.first.what, 'approved Factory reliability 2');
    expect(model.items.first.who, 'alice');
    expect(model.items.last.what, 'added host neararc');
    expect(model.items.last.who, 'the owner');
    // The route template stays in the record's detail, so a row can be read at
    // a glance and still name itself exactly.
    expect(model.items.first.detail, 'POST /api/factory/items/{id}/commands');
    expect(model.items.last.detail, 'POST /api/hosts');
  });

  test('a soft_start record is worded by its kind', () async {
    page([record(kind: 'soft_start')]);
    final model = modelOf(
      titles: const _Titles(items: {'w-1': 'Factory reliability 2'}),
    );
    addTearDown(model.dispose);

    await model.load();

    expect(
      model.items.single.what,
      'started on the current head of Factory reliability 2',
    );
  });

  test('a record with a summary is worded by it', () async {
    page([
      record(summary: "changed the factory's host settings"),
      record(ts: '2026-12-14T02:00:00Z'),
    ]);
    final model = modelOf(
      titles: const _Titles(items: {'w-1': 'Factory reliability 2'}),
    );
    addTearDown(model.dispose);

    await model.load();

    // The daemon's summary wins over the Studio's table and the item's name:
    // it words a record the table cannot (D1).
    expect(model.items.first.what, "changed the factory's host settings");
    // A record written before summaries existed still reads from the table.
    expect(model.items.last.what, 'approved Factory reliability 2');
  });

  test('a route the table does not name still reads', () async {
    page([
      record(
        route: 'POST /api/something/new',
        ids: const {},
        item: null,
        kind: null,
      ),
    ]);
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();

    expect(model.items.single.what, isNotEmpty);
    expect(model.items.single.detail, 'POST /api/something/new');
  });

  test(
    'an id is named by its short id when the Studio does not hold it',
    () async {
      page([record(item: '0123456789abcdef')]);
      final model = modelOf();
      addTearDown(model.dispose);

      await model.load();

      expect(model.items.single.what, 'approved 01234567');
    },
  );

  test(
    'a session and a project are named by the titles the Studio holds',
    () async {
      page([
        record(
          route: 'POST /api/sessions/{id}/prompt',
          ids: const {'id': 's-1'},
          item: null,
          kind: null,
        ),
        record(
          ts: '2026-12-14T02:00:00Z',
          route: 'POST /api/projects',
          ids: const {},
          project: '/home/alice/widgets',
          item: null,
          kind: null,
        ),
      ]);
      final model = modelOf(
        titles: const _Titles(
          projects: {'/home/alice/widgets': 'Widgets'},
          sessions: {'s-1': 'Widgets checkout fix'},
        ),
      );
      addTearDown(model.dispose);

      await model.load();

      // A session is named by the title the Studio holds for it.
      expect(model.items.first.what, 'sent a prompt to Widgets checkout fix');
      expect(model.items.first.subject, AuditSubject.session);
      // A project is named by its title, and by its last path segment when no
      // title is held.
      expect(model.items.last.what, 'added project Widgets');
      expect(model.items.last.subject, AuditSubject.project);
      expect(model.projects, [('/home/alice/widgets', 'Widgets')]);
    },
  );

  test('an agent that is no session is named by its short id', () async {
    page([
      record(
        route: 'POST /api/agents/{id}/merge',
        ids: const {'id': 'agent-1'},
        item: null,
        kind: null,
      ),
    ]);
    final model = modelOf(
      titles: const _Titles(sessions: {'agent-1': 'Widgets checkout fix'}),
    );
    addTearDown(model.dispose);

    await model.load();

    // An agent is not one of the things the Studio holds a title for, so it is
    // named by its short id rather than borrowing a session's title.
    expect(model.items.single.what, 'merged agent-1');
    expect(model.items.single.subject, AuditSubject.agent);
  });

  test('a project with no title is named by its last path segment', () async {
    page([
      record(
        route: 'POST /api/projects',
        ids: const {},
        project: '/srv/projects/neararc/',
        item: null,
        kind: null,
      ),
    ]);
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();

    expect(model.items.single.what, 'added project neararc');
  });

  test('a refused request says why', () async {
    page([
      record(status: 409, reason: 'the item is not a draft'),
      record(ts: '2026-12-14T02:00:00Z'),
    ]);
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();

    expect(model.items.first.refused, isTrue);
    expect(model.items.first.reason, 'the item is not a draft');
    expect(model.items.last.refused, isFalse);
  });

  test('a refused MCP call shows its reason, though the transport answered 200', () async {
    // A JSON-RPC tool refusal is an HTTP 200 carrying an error, and the daemon
    // records its reason (contract AuditRecord). The refusal is read from the
    // record's own facts, not from a status threshold.
    page([
      record(
        surface: 'mcp',
        route: 'POST /mcp',
        ids: const {},
        item: null,
        kind: null,
        status: 200,
        reason: 'the item is not a draft',
      ),
      record(
        ts: '2026-12-14T02:00:00Z',
        surface: 'mcp',
        route: 'POST /mcp',
        ids: const {},
        item: null,
        kind: null,
      ),
    ]);
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();

    expect(model.items.first.refused, isTrue);
    expect(model.items.first.reason, 'the item is not a draft');
    expect(model.items.last.refused, isFalse);
    expect(model.items.last.reason, isEmpty);
  });

  test('two MCP clients are two people, each filtered by its own id', () async {
    page([
      record(
        actorKind: 'client',
        actorName: 'neararc-cli',
        surface: 'mcp',
        route: 'POST /mcp',
        ids: const {},
        item: null,
        kind: null,
      ),
      record(
        ts: '2026-12-14T02:00:00Z',
        actorKind: 'client',
        actorName: 'other-cli',
        surface: 'mcp',
        route: 'POST /mcp',
        ids: const {},
        item: null,
        kind: null,
      ),
    ]);
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();

    // Every client shares the kind `client`; the filter value is the client's
    // own id, so one menu choice selects one client's records and its label
    // names the client it will select.
    expect(model.people.map((person) => person.label), [
      'the MCP client neararc-cli',
      'the MCP client other-cli',
    ]);
    expect(model.people.map((person) => person.value), [
      'neararc-cli',
      'other-cli',
    ]);
  });

  test('the person list comes from the records', () async {
    page([
      record(),
      record(ts: '2026-12-14T02:00:00Z', actorName: 'bob'),
      record(ts: '2026-12-14T01:00:00Z', actorKind: 'owner', actorName: null),
      record(ts: '2026-12-14T00:00:00Z', actorName: 'alice'),
    ]);
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();

    // Sorted by the words a row shows, and each carrying the value the route's
    // `actor` filter matches by: the owner is filtered as "owner", never as
    // "the owner", which names no record.
    expect(model.people.map((person) => person.label), [
      'alice',
      'bob',
      'the owner',
    ]);
    expect(model.people.map((person) => person.value), [
      'alice',
      'bob',
      'owner',
    ]);
  });

  test('auditRowOf words one record the same as the model', () async {
    final raw = record(
      route: 'POST /api/factory/items/{id}/commands',
      kind: 'approve',
      item: 'w-1',
      project: '/home/u/alpha',
    );
    final clock = DateTime.utc(2026, 12, 14, 4);
    final row = auditRowOf(AuditRecord.fromJson(raw), now: () => clock);
    page([raw]);
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();

    final shown = model.items.single;
    expect(row.what, shown.what);
    expect(row.who, shown.who);
    expect(row.detail, shown.detail);
    expect(row.age, shown.age);
    expect(row.refused, shown.refused);
    expect(row.subject, shown.subject);
    expect(row.subjectId, shown.subjectId);
    expect(row.at, shown.at);
  });

  test('an origin says in words where a change came from', () {
    expect(auditOriginWords('web'), 'From the Studio');
    expect(auditOriginWords('socket'), 'From this computer');
    expect(auditOriginWords('mcp'), 'From a connected program');
    expect(auditOriginWords(''), 'From somewhere unknown');
    expect(auditOriginWords('elsewhere'), 'From somewhere unknown');
  });

  test('a redacted field value shows only its field name', () async {
    final raw = record(
      route: 'PUT /api/settings',
      method: 'PUT',
      kind: null,
      item: null,
      ids: const {},
    );
    raw['changes'] = [
      {'field': 'apiKey'},
      {'field': 'lanes', 'value': '16'},
    ];
    page([raw]);
    final model = modelOf();
    addTearDown(model.dispose);

    await model.load();

    final row = model.items.single;
    expect(row.changes, hasLength(2));
    expect(row.changes.first.field, 'apiKey');
    expect(row.changes.first.value, isNull);
    expect(row.changes.first.line, 'apiKey');
    expect(row.changes.last.line, 'lanes → 16');
  });
}
