import 'dart:convert';

import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/backlog_picker_model.dart';
import 'package:marshal_app/src/model/backlog_picks.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/backlog_picker.dart';

final backlogNow = DateTime.utc(2026, 12, 25, 12);

String _daysAgo(int days) =>
    backlogNow.subtract(Duration(days: days)).toIso8601String();

BacklogEntry writtenEntry(
  String id,
  String title, {
  String notes = '',
  int days = 2,
  String? priority,
  String? client,
  String state = 'open',
  int version = 1,
}) => BacklogEntry(
  id: id,
  projectRoot: '/home/u/marshal',
  title: title,
  notes: notes,
  priority: priority,
  rank: id,
  state: state,
  source: BacklogSource(
    kind: client == null ? 'person' : 'client',
    clientID: client,
  ),
  version: version,
  createdAt: _daysAgo(days),
  updatedAt: _daysAgo(days),
);

BacklogNote reviewNote(
  String id,
  String title, {
  String path = 'internal/app/tui/reconnect/model.go',
  int line = 118,
  String severity = 'nit',
  String body = 'The timer is stopped on the success path only.',
  String area = 'internal/app/tui',
  List<String> also = const [],
  String state = 'open',
}) => BacklogNote(
  area: area,
  path: path,
  line: line,
  severity: severity,
  also: also.isEmpty ? null : also,
  entry: BacklogEntry(
    id: id,
    projectRoot: '/home/u/marshal',
    title: title,
    notes:
        '$body\n\n- Where: $path:$line\n- Severity: $severity\n'
        '- Item: Reconnect keeps the draft (wo-1)\n- Round: 2, head abc',
    links: const [
      BacklogLink(kind: 'finding', ref: 'wo-1/2/0'),
      BacklogLink(
        kind: 'item',
        ref: 'wo-1',
        title: 'Reconnect keeps the draft',
      ),
    ],
    rank: id,
    state: state,
    source: const BacklogSource(kind: 'factory'),
    version: 1,
    createdAt: _daysAgo(12),
    updatedAt: _daysAgo(12),
  ),
);

/// Invented areas, with counts as large as a real backlog's.
const fixtureAreas = [
  BacklogNoteArea(area: 'internal/app/tui', open: 412, shouldFix: 3, files: 96),
  BacklogNoteArea(area: 'web/bridge', open: 388, shouldFix: 6, files: 121),
  BacklogNoteArea(area: 'app/lib/src/ui', open: 351, shouldFix: 1, files: 104),
  BacklogNoteArea(area: 'internal/acp', open: 204, shouldFix: 2, files: 57),
  BacklogNoteArea(area: 'internal/agent', open: 177, shouldFix: 0, files: 49),
  BacklogNoteArea(
    area: 'app/lib/src/model',
    open: 143,
    shouldFix: 0,
    files: 38,
  ),
  BacklogNoteArea(area: 'internal/db', open: 41, shouldFix: 5, files: 12),
  BacklogNoteArea(area: 'internal/repo', open: 30, shouldFix: 0, files: 9),
];

final fixtureWritten = [
  writtenEntry(
    'w-1',
    'Let a thread be forked from a message',
    notes: 'Start a second thread from any message, keeping what came before.',
  ),
  writtenEntry(
    'w-2',
    'Show which host a schedule runs on',
    priority: 'high',
    days: 5,
  ),
  writtenEntry(
    'w-3',
    'Retry a clone that times out',
    client: 'claude-code',
    days: 9,
  ),
];

const _needs = 'internal/app/tui/fleet/needs.go';

/// Six notes about one file and eighteen about another, then enough to pass
/// the limit of one thread.
final fixtureNotes = [
  reviewNote(
    'n-1',
    'The retry timer outlives a failed dial',
    body:
        'The timer is stopped on the success path only. When the dial fails '
        'the retry keeps the old timer running, so two reconnects can race.',
  ),
  reviewNote('n-2', 'Draft is copied twice on reconnect', line: 74),
  reviewNote(
    'n-3',
    'Comment names a method that was renamed',
    line: 40,
    also: const ['n-3b'],
  ),
  reviewNote('n-4', 'Error is wrapped without its host', line: 131),
  reviewNote('n-5', 'Status line is rebuilt every tick', line: 160),
  reviewNote('n-6', 'Unused field left after the move', line: 22),
  reviewNote(
    'f-1',
    'Sort is not stable for equal ages',
    path: _needs,
    line: 57,
    severity: 'should-fix',
  ),
  for (var i = 2; i <= 24; i++)
    reviewNote(
      'f-$i',
      'A small thing in the queue list, number $i',
      path: _needs,
      line: 60 + i,
    ),
];

/// A backlog that answers the picker's routes from memory.
class FakeBacklog implements Transport {
  FakeBacklog({
    List<BacklogEntry>? written,
    List<BacklogNote>? notes,
    this.areas = fixtureAreas,
  }) : written = [...written ?? fixtureWritten],
       notes = [...notes ?? fixtureNotes];

  final List<BacklogEntry> written;
  final List<BacklogNote> notes;
  final List<BacklogNoteArea> areas;

  /// Ids the close route skips, and the state each then reports.
  final skip = <String, String>{};

  /// The status every read answers instead, when set.
  int? failStatus;

  /// The status the notes route alone answers instead, when set.
  int? notesStatus;

  /// Whether nothing answers at all.
  bool unreachable = false;

  final requests = <Request>[];
  final closes = <BacklogNotesClose>[];

  /// The status a PUT of one id answers instead, when set.
  final putFailures = <String, int>{};

  /// The status a read of one id answers instead, when set.
  final readFailures = <String, int>{};

  /// What the close route dropped, kept so a reopen can read it back.
  final _closed = <String, BacklogEntry>{};

  Response _json(Object body) => Response(status: 200, body: jsonEncode(body));

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    if (unreachable) throw const BridgeUnreachable();
    final path = request.path;
    if (failStatus case final status?) {
      return Response(status: status, body: '{"error":"the store is closed"}');
    }
    const root = '/api/factory/backlog';
    if (path == '$root/notes/close') {
      final close = BacklogNotesClose.fromJson(
        jsonDecode(jsonEncode(request.body)) as Map<String, dynamic>,
      );
      closes.add(close);
      final closed = [
        for (final id in close.iDs)
          if (!skip.containsKey(id)) id,
      ];
      for (final id in closed) {
        final note = notes.where((n) => n.entry.id == id).firstOrNull;
        final base = note?.entry ?? writtenEntry(id, id);
        _closed[id] = BacklogEntry.fromJson({
          ...base.toJson(),
          'state': 'dropped',
          'version': base.version + 1,
        });
      }
      notes.removeWhere((note) => closed.contains(note.entry.id));
      return _json(
        BacklogNotesClosed(
          closed: closed,
          skipped: [
            for (final id in close.iDs)
              if (skip.containsKey(id)) id,
          ],
        ).toJson(),
      );
    }
    if (path == '$root/notes') {
      if (notesStatus case final status?) {
        return Response(status: status, body: '{"error":"not found"}');
      }
      return _json(_page(request.query).toJson());
    }
    if (path == root) {
      return _json({
        'entries': [for (final e in written) e.toJson()],
      });
    }
    if (path.startsWith('$root/')) {
      final id = path.substring(root.length + 1);
      if (request.method == 'PUT') {
        if (putFailures[id] case final status?) {
          return Response(
            status: status,
            body: '{"error":"it changed since it was read"}',
          );
        }
        final raw = request.body;
        final body = raw is Map<String, dynamic>
            ? raw
            : jsonDecode(jsonEncode(raw)) as Map<String, dynamic>;
        final state = body['state'] as String? ?? 'dropped';
        final at = written.indexWhere((e) => e.id == id);
        if (at >= 0) {
          final old = written[at];
          final entry = writtenEntry(
            old.id,
            old.title,
            state: state,
            version: old.version + 1,
          );
          written[at] = entry;
          return _json({'entry': entry.toJson()});
        }
        if (_closed[id] case final old?) {
          final entry = BacklogEntry.fromJson({
            ...old.toJson(),
            'state': state,
            'version': old.version + 1,
          });
          _closed[id] = entry;
          return _json({'entry': entry.toJson()});
        }
      }
      if (readFailures[id] case final status?) {
        return Response(status: status, body: '{"error":"not_found"}');
      }
      final at = written.indexWhere((e) => e.id == id);
      if (at >= 0) return _json({'entry': written[at].toJson()});
      if (_closed[id] case final entry?) {
        return _json({'entry': entry.toJson()});
      }
      if (skip[id] case final state?) {
        return _json({'entry': writtenEntry(id, id, state: state).toJson()});
      }
    }
    return const Response(status: 404, body: '{"error":"not_found"}');
  }

  BacklogNotes _page(Map<String, String> query) {
    final text = query['q']?.toLowerCase();
    final matched = [
      for (final note in notes)
        if ((query['area'] == null || note.area == query['area']) &&
            (query['path'] == null || note.path == query['path']) &&
            (query['severity'] == null || note.severity == query['severity']) &&
            (text == null ||
                '${note.entry.title} ${note.entry.notes} ${note.path}'
                    .toLowerCase()
                    .contains(text)))
          note,
    ];
    final after = query['after'];
    final start = after == null
        ? 0
        : matched.indexWhere((n) => n.entry.id == after) + 1;
    final limit = int.parse(query['limit'] ?? '50');
    final page = matched.skip(start).take(limit).toList();
    return BacklogNotes(
      areas: areas,
      notes: page,
      total: matched.length,
      next: start + page.length < matched.length ? page.last.entry.id : null,
      files: query['group'] != 'file'
          ? null
          : [
              for (final path in {for (final note in page) note.path})
                BacklogNoteFile(
                  path: path,
                  rows: matched.where((n) => n.path == path).length,
                ),
            ],
    );
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// The picker drawn without its route, as a screen's fixture: each data
/// state, and the views of a loaded one.
Widget backlogPickerScreen({
  StateKind? state,
  BacklogView view = BacklogView.all,
  String query = '',
  bool nothingWritten = false,
  int chosen = 0,
  String? expanded,
}) {
  final unread =
      state == StateKind.loading ||
      state == StateKind.error ||
      state == StateKind.unavailable ||
      state == StateKind.unauthorized;
  final empty = state == StateKind.empty;
  final picks = [
    for (final note in fixtureNotes.take(chosen)) BacklogPick.note(note),
  ];
  final model = BacklogPickerModel.fixture(
    now: backlogNow,
    written: unread
        ? null
        : empty || nothingWritten
        ? const []
        : query.isEmpty
        ? fixtureWritten
        : [fixtureWritten.last],
    areas: unread
        ? null
        : empty
        ? const []
        : fixtureAreas,
    notes: view == BacklogView.area || query.isNotEmpty
        ? fixtureNotes.take(12).toList()
        : const [],
    files: const {'internal/app/tui/reconnect/model.go': 6, _needs: 18},
    total: query.isEmpty ? null : 14,
    view: view,
    area: view == BacklogView.area ? 'internal/app/tui' : '',
    query: query,
    chosen: picks,
    expanded: expanded,
    loading: state == StateKind.loading,
    failure: switch (state) {
      StateKind.error => BacklogReadFailure.error,
      StateKind.unavailable => BacklogReadFailure.unreachable,
      StateKind.unauthorized => BacklogReadFailure.unauthorized,
      _ => null,
    },
    staleSince: state == StateKind.stale
        ? backlogNow.subtract(const Duration(minutes: 4))
        : null,
  );
  return Builder(
    builder: (context) => Align(
      alignment: Alignment.bottomCenter,
      child: backlogSheet(
        context,
        model,
        host: 'studio-box',
        onOpenItem: (_) {},
      ),
    ),
  );
}
