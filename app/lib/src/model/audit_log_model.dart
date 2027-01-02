import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'age.dart';
import 'fleet_store.dart' show describeFailure;
import 'merge_order.dart' show shortItemID;
import 'section_model.dart';

/// What a record names, so a row can say "Factory reliability 2" and a tap can
/// open it. `none` is a change that names no thing of its own: a prune, a
/// restart.
enum AuditSubject { none, item, project, session, agent, host }

/// What the Studio already holds about the things a record names, so a row is
/// worded with the title a person reads rather than an id.
///
/// A record is written by the daemon and outlives the screen that reads it, so
/// the row names what the Studio has loaded and falls back to a short id for
/// everything else. Nothing here reads the network: a model with no titles
/// names every id by its short form.
abstract interface class AuditTitles {
  String? item(String id);
  String? session(String id);
  String? project(String id);
}

/// The Studio holds no titles: every id is named by its short form.
class ShortIds implements AuditTitles {
  const ShortIds();

  @override
  String? item(String id) => null;
  @override
  String? session(String id) => null;
  @override
  String? project(String id) => null;
}

/// One entry of the wording table [auditWording]: what a record of that route
/// says, and what it names.
///
/// The wording lives here, in one table, so a route the daemon adds gets one
/// entry rather than a new string in the screen (plan task 1).
@immutable
class AuditWording {
  const AuditWording(
    this.verb, {
    this.subject = AuditSubject.none,
    this.byKind = const {},
  });

  /// The words before the thing it named: "approved", "added host".
  final String verb;

  /// What the record's ids name, so the sentence can end in its title.
  final AuditSubject subject;

  /// The verb a record of this route takes from its kind instead of [verb]: a
  /// factory command says what it did, which the route alone does not.
  final Map<String, String> byKind;
}

/// What one route's record says, keyed by the route template the daemon records
/// — method and path, with its ids left in braces (`POST /api/hosts`).
///
/// A route with no entry still reads, in plain words and with its template in
/// the record's detail; it is a gap in the wording, never a blank row.
const auditWording = <String, AuditWording>{
  // The factory: one route, and the command's kind is what it did. The kinds
  // are the recorded vocabulary (`factoryActionKinds`), never a word the
  // daemon does not write: a merge is `merge_pr` or `merge_and_complete`.
  'POST /api/factory/items/{id}/commands': AuditWording(
    'changed',
    subject: AuditSubject.item,
    byKind: {
      'approve': 'approved',
      'answer': 'answered an ask on',
      'accept': 'accepted',
      'merge_pr': 'merged',
      'merge_and_complete': 'merged and completed',
      'complete': 'completed',
      'reopen': 'reopened',
      'discard': 'discarded',
      'stop': 'paused work on',
      'resume': 'resumed work on',
      'close': 'closed',
      'retry': 'retried',
      'reconcile': 'reconciled',
      'drop_need': 'dropped a need from',
      'adopt_head': 'adopted a new head for',
      'soft_start': 'started on the current head of',
      'delivery_choice': 'chose a delivery for',
      'recover': 'recovered',
      'stop_worker': 'stopped a worker on',
      'set_route': 'changed the route of',
    },
  ),
  'POST /api/factory/discard': AuditWording('discarded work on'),
  'POST /api/factory/items': AuditWording(
    'added work item',
    subject: AuditSubject.item,
  ),
  'POST /api/factory/items/{id}/sources/refresh': AuditWording(
    'refreshed the sources of',
    subject: AuditSubject.item,
  ),
  'POST /api/factory/backlog': AuditWording('filed a finding'),
  'DELETE /api/factory/backlog/{id}': AuditWording('removed a finding'),
  'POST /api/factory/backlog/{id}/start': AuditWording(
    'started work from a finding',
  ),
  'POST /api/factory/working-drafts': AuditWording('saved a working draft'),
  'PUT /api/factory/working-drafts/{id}': AuditWording(
    'edited a working draft',
  ),
  'POST /api/factory/working-drafts/{id}/convert': AuditWording(
    'started work from',
    subject: AuditSubject.item,
  ),
  // Hosts and the daemon.
  'POST /api/hosts': AuditWording('added host', subject: AuditSubject.host),
  'DELETE /api/hosts/{name}': AuditWording(
    'removed host',
    subject: AuditSubject.host,
  ),
  'POST /api/daemon/restart': AuditWording('asked the daemon to restart'),
  'POST /api/daemon/update/start': AuditWording('started a daemon update'),
  'POST /api/daemon/update/withdraw': AuditWording('withdrew a daemon update'),
  'POST /api/daemon/drain/start': AuditWording('started a drain'),
  'POST /api/daemon/drain/withdraw': AuditWording('withdrew a drain'),
  'POST /api/daemon/drain/supersede': AuditWording('superseded a drain'),
  'POST /api/daemon/drain/yield': AuditWording('yielded a drain'),
  'POST /api/prune': AuditWording('pruned the disk'),
  // The MCP endpoint. A record here names the tool it called in `tool`, which
  // the row reads as the thing the sentence ends with (D3): "the MCP client
  // neararc called marshal_work_item".
  'POST /mcp': AuditWording('called'),
  // Projects, sessions and agents.
  'POST /api/projects': AuditWording(
    'added project',
    subject: AuditSubject.project,
  ),
  'DELETE /api/projects': AuditWording(
    'removed project',
    subject: AuditSubject.project,
  ),
  'POST /api/sessions': AuditWording('started an agent'),
  'POST /api/sessions/{id}/prompt': AuditWording(
    'sent a prompt to',
    subject: AuditSubject.session,
  ),
  'POST /api/sessions/{id}/cancel': AuditWording(
    'cancelled',
    subject: AuditSubject.session,
  ),
  'POST /api/sessions/{id}/steer': AuditWording(
    'steered',
    subject: AuditSubject.session,
  ),
  'POST /api/sessions/{id}/mode': AuditWording(
    'changed the mode of',
    subject: AuditSubject.session,
  ),
  'DELETE /api/sessions/{id}': AuditWording(
    'deleted',
    subject: AuditSubject.session,
  ),
  'POST /api/agents': AuditWording('started an agent'),
  'POST /api/agents/{id}/merge': AuditWording(
    'merged',
    subject: AuditSubject.agent,
  ),
  'POST /api/agents/{id}/discard': AuditWording(
    'discarded',
    subject: AuditSubject.agent,
  ),
  'POST /api/agents/{id}/pause': AuditWording(
    'paused',
    subject: AuditSubject.agent,
  ),
  'POST /api/agents/{id}/resume': AuditWording(
    'resumed',
    subject: AuditSubject.agent,
  ),
  'POST /api/agents/{id}/hold': AuditWording(
    'held',
    subject: AuditSubject.agent,
  ),
  'POST /api/agents/{id}/exit': AuditWording(
    'exited',
    subject: AuditSubject.agent,
  ),
  // What a person answers, and what a client is allowed to do.
  'POST /api/permissions/{toolCallId}': AuditWording(
    'answered a permission request',
  ),
  'POST /api/questions/{questionId}': AuditWording('answered a question'),
  'POST /api/pending/{id}/approve': AuditWording('approved intake'),
  'POST /api/pending/{id}/deny': AuditWording('denied intake'),
  'POST /api/clients': AuditWording('added an MCP client'),
  'DELETE /api/clients/{id}': AuditWording('removed an MCP client'),
  'PUT /api/clients/{clientId}/factory-grants/{projectId}': AuditWording(
    'changed what an MCP client may do on',
    subject: AuditSubject.project,
  ),
  // What a person configures.
  'POST /api/credentials': AuditWording('stored a credential'),
  'DELETE /api/credentials/{id}': AuditWording('removed a credential'),
  'PUT /api/secrets/{ref...}': AuditWording('wrote a secret'),
  'DELETE /api/secrets/{ref...}': AuditWording('removed a secret'),
  'POST /api/repos': AuditWording('added a repository'),
  'DELETE /api/repos/{id}': AuditWording('removed a repository'),
  'POST /api/network/decisions': AuditWording('answered a network request'),
  'PUT /api/notifications': AuditWording('changed where Marshal reaches you'),
  'POST /api/notifications/test': AuditWording(
    'tested where Marshal reaches you',
  ),
  'POST /api/schedules': AuditWording('added a schedule'),
  'PUT /api/schedules/{id}': AuditWording('changed a schedule'),
  'DELETE /api/schedules/{id}': AuditWording('removed a schedule'),
  'POST /api/schedules/{id}/run': AuditWording('ran a schedule'),
  'PUT /api/recipes/{name}': AuditWording('changed a recipe'),
  'DELETE /api/recipes/{name}': AuditWording('removed a recipe'),
  'POST /api/recipes/{name}/copy': AuditWording('copied a recipe'),
  'POST /api/recipes/{name}/run': AuditWording('ran a recipe'),
  'POST /api/watches': AuditWording('started a watch'),
  'DELETE /api/watches/{owner}/{id}': AuditWording('stopped a watch'),
  'POST /api/reroutes/{id}/undo': AuditWording('undid a reroute'),
  'POST /api/status-links': AuditWording('made a status link'),
  'DELETE /api/status-links/{id}': AuditWording('revoked a status link'),
};

/// The three surfaces a record may arrive on (contract `AuditSurface`'s
/// values), and the word each is named by where a row shows it.
///
/// The generated contract carries them as the strings on the wire, not as
/// constants, so they are named once here.
const auditSurfaceSocket = 'socket';
const auditSurfaceWeb = 'web';
const auditSurfaceMcp = 'mcp';

/// The word a surface is named by where a row shows it.
String auditSurfaceWord(String surface) => switch (surface) {
  auditSurfaceSocket => 'Socket',
  auditSurfaceWeb => 'Web',
  auditSurfaceMcp => 'MCP',
  _ => surface.isEmpty ? 'Unknown' : surface,
};

/// Where a change came from, as a sentence's start: "From the Studio".
String auditOriginWords(String surface) => switch (surface) {
  auditSurfaceWeb => 'From the Studio',
  auditSurfaceSocket => 'From this computer',
  auditSurfaceMcp => 'From a connected program',
  _ => 'From somewhere unknown',
};

/// The surfaces a filter offers, in the order the design lists them.
const auditSurfaces = <(String, String)>[
  (auditSurfaceSocket, 'Socket'),
  (auditSurfaceWeb, 'Web'),
  (auditSurfaceMcp, 'MCP'),
];

/// The actor kinds the contract writes (contract `ActorKind`'s values).
const auditActorOwner = 'owner';
const auditActorPerson = 'person';
const auditActorUnidentified = 'unidentified';
const auditActorClient = 'client';
const auditActorAgent = 'agent';

/// Who a record was attributed to, in words (who-did-what D3): the person the
/// proxy named, the owner, an MCP client by its id, an agent's own session.
String auditActorWords(Actor actor) {
  final name = actor.name?.trim() ?? '';
  return switch (actor.kind) {
    auditActorOwner => 'the owner',
    auditActorPerson => name.isEmpty ? 'someone unidentified' : name,
    auditActorClient => name.isEmpty ? 'an MCP client' : 'the MCP client $name',
    auditActorAgent => 'an agent',
    auditActorUnidentified => 'someone unidentified',
    _ => name.isEmpty ? 'somebody' : name,
  };
}

/// The value the route's `actor` filter matches a record by: a person's name or
/// an MCP client's own id where the record names one, else the kind itself
/// ("owner", "unidentified").
///
/// It is not [auditActorWords]: the route matches an actor by its kind or its
/// name, and "the owner" is neither. A client is named by its id for the same
/// reason a person is by their name: every MCP client shares the kind
/// `client`, so filtering by the kind would select all of them at once while
/// a menu entry promises only one.
String auditActorValue(Actor actor) {
  final name = actor.name?.trim() ?? '';
  if (name.isNotEmpty &&
      (actor.kind == auditActorPerson || actor.kind == auditActorClient)) {
    return name;
  }
  final kind = actor.kind.trim();
  if (kind.isNotEmpty) return kind;
  return name;
}

/// One person the filter offers, as the words a row shows them by and the value
/// the route matches them by. Both are needed: a menu says "the owner" and the
/// filter sends "owner".
@immutable
class AuditPerson implements Comparable<AuditPerson> {
  const AuditPerson(this.label, this.value);

  /// What a person is called where a row and a menu name them.
  final String label;

  /// What the route's `actor` filter matches them by.
  final String value;

  @override
  int compareTo(AuditPerson other) => label.compareTo(other.label);
}

/// One record of the audit log, worded for a person: who did it, what they did,
/// what the record's own route was, and what became of it.
@immutable
class AuditRow {
  const AuditRow({
    required this.id,
    required this.who,
    required this.person,
    required this.what,
    required this.detail,
    required this.at,
    required this.age,
    required this.surface,
    required this.refused,
    this.reason = '',
    this.subject = AuditSubject.none,
    this.subjectId = '',
    this.project = '',
    this.changes = const [],
  });

  /// A row's identity in the list: the record's moment and route, which no two
  /// records of one host share.
  final String id;

  /// Who it was attributed to: "alice", "the owner", "the MCP client neararc".
  final String who;

  /// The value the route's `actor` filter matches by: a person's name, or the
  /// actor kind where the kind is what names them ("owner"). It is not [who] —
  /// the words "the owner" match no record.
  final String person;

  /// What they did, in plain language: "approved Factory reliability 2".
  final String what;

  /// The route template the record carries, kept so a row can name itself
  /// exactly as well as read at a glance.
  final String detail;

  /// When it happened.
  final DateTime at;

  /// How long ago, already relative: a row draws it, it does not compute it.
  final String age;

  /// Where the request arrived: the contract's surface value, `socket`, `web`
  /// or `mcp`.
  final String surface;

  /// Whether the request was refused.
  final bool refused;

  /// Why it was refused, in the bridge's own words; empty when it was answered.
  final String reason;

  /// What the record names, so a tap can open it.
  final AuditSubject subject;

  /// The id of what it names; empty for a record that names nothing.
  final String subjectId;

  /// The project the record names or concerns; empty when it names none.
  final String project;

  /// The fields a settings write changed (D8): each with its name and, only
  /// when the field is on the allowlist, its new value. Empty on a record of
  /// anything but a settings write, and on one written before changes were
  /// recorded.
  final List<AuditFieldChange> changes;
}

/// One field a settings write changed, as the sheet and the row read it (D8).
@immutable
class AuditFieldChange {
  const AuditFieldChange(this.field, {this.value});

  /// The setting's name, as the settings document names it.
  final String field;

  /// The field's new value, or null when the field is not on the allowlist.
  final String? value;

  /// One line: "lanes → 16" where a value was recorded, and the field's name
  /// alone where it was not.
  String get line => value == null ? field : '$field → $value';
}

/// A record's changes as one short line for its row: each field's line, cut
/// with an ellipsis so the row keeps one line.
String auditChangesShort(List<AuditFieldChange> changes) {
  final line = [for (final change in changes) change.line].join(' · ');
  return line.length <= 60 ? line : '${line.substring(0, 59)}…';
}

/// Settings' Audit section (who-did-what D5): what changed on this host, newest
/// first, filtered by person, surface, project and item, a page at a time.
///
/// It never writes: the log is append-only, and the only removal is the
/// daemon's retention sweep.
class AuditLogModel extends SectionModel<AuditRow> {
  AuditLogModel(this._client, {AuditTitles? titles, DateTime Function()? now})
    : _titles = titles ?? const ShortIds(),
      _now = now ?? DateTime.now;

  /// A model already holding its records, for a test or the gallery.
  ///
  /// [person], [surface], [project] and [item] are the filters the records
  /// were read under, so a fixture can show a list already narrowed the way
  /// the section narrows one.
  AuditLogModel.fixture({
    List<AuditRecord> records = const [],
    String nextCursor = '',
    bool noLog = false,
    AuditTitles? titles,
    DateTime Function()? now,
    String person = '',
    String surface = '',
    String project = '',
    String item = '',
  }) : _client = null,
       _titles = titles ?? const ShortIds(),
       _now = now ?? DateTime.now {
    _person = person;
    _surface = surface;
    _project = project;
    _item = item;
    _records = records;
    _cursor = nextCursor;
    _noLog = noLog;
    replaceItems(_rows());
  }

  final BridgeClient? _client;
  final AuditTitles _titles;
  final DateTime Function() _now;

  /// What the bridge has answered so far, in order: the pages already walked.
  List<AuditRecord> _records = const [];
  String _cursor = '';
  bool _noLog = false;
  bool _loadingMore = false;
  String? _moreError;

  /// The query the filters describe: a filter change starts another, and the
  /// answer to an earlier one is dropped (D4).
  int _query = 0;

  /// Whether a filter changed while a read was in flight, so the new query is
  /// read as soon as the held answer lands.
  bool _reloadQueued = false;

  String _person = '';
  String _surface = '';
  String _project = '';
  String _item = '';

  /// The person the list is filtered to, or empty for everyone.
  String get person => _person;

  /// The surface the list is filtered to, or empty for every surface.
  String get surface => _surface;

  /// The project the list is filtered to, or empty for every project.
  String get project => _project;

  /// The item the list is filtered to, or empty for every item.
  String get item => _item;

  /// Whether this host serves no audit log at all: an older daemon.
  bool get noLog => _noLog;

  /// Whether another page waits behind the one shown.
  bool get hasMore => _cursor.isNotEmpty;

  /// Whether the next page is being read.
  bool get loadingMore => _loadingMore;

  /// Why the last next-page read failed, in the bridge's own words; null when
  /// none did.
  String? get moreError => _moreError;

  /// Every person the rows name, sorted by the words a row shows them by, with
  /// the value the route's filter matches them by. The choices come from the
  /// records themselves, because no account list exists to take them from.
  List<AuditPerson> get people {
    final seen = <String, AuditPerson>{};
    for (final row in items) {
      if (row.person.isEmpty) continue;
      seen[row.person] = AuditPerson(row.who, row.person);
    }
    return seen.values.toList()..sort();
  }

  /// Every project the rows name, sorted, with the project's title where the
  /// Studio holds it.
  List<(String, String)> get projects {
    final seen = <String, String>{};
    for (final row in items) {
      if (row.project.isEmpty) continue;
      seen[row.project] =
          _titles.project(row.project) ?? _auditProjectName(row.project);
    }
    final keys = seen.keys.toList()..sort();
    return [for (final key in keys) (key, seen[key]!)];
  }

  /// Every item the rows name, sorted, with the item's title where the Studio
  /// holds it.
  List<(String, String)> get itemsNamed {
    final seen = <String, String>{};
    for (final row in items) {
      if (row.subject != AuditSubject.item || row.subjectId.isEmpty) continue;
      seen[row.subjectId] =
          _titles.item(row.subjectId) ?? shortItemID(row.subjectId);
    }
    final keys = seen.keys.toList()..sort();
    return [for (final key in keys) (key, seen[key]!)];
  }

  /// Whether any filter is set.
  bool get filtered =>
      _person.isNotEmpty ||
      _surface.isNotEmpty ||
      _project.isNotEmpty ||
      _item.isNotEmpty;

  /// Reads the log under the filters in force, and reads again when a filter
  /// changed while a read was in flight: the held answer belongs to the
  /// earlier query, which is dropped (D4).
  @override
  Future<void> load() async {
    if (loading) {
      _reloadQueued = true;
      return;
    }
    await super.load();
    while (_reloadQueued) {
      _reloadQueued = false;
      await super.load();
    }
  }

  /// Reads the first page, from the newest record, under the filters in force.
  @override
  Future<List<AuditRow>> fetch() async {
    final query = _query;
    _cursor = '';
    _moreError = null;
    _noLog = false;
    final client = _client;
    if (client == null) return _rows();
    final read = await client.auditLog(
      actor: _person,
      surface: _surface,
      project: _project,
      item: _item,
    );
    // A filter changed while this read was in flight: its answer is the
    // earlier query's, and is dropped so those rows never show under the new
    // filter.
    if (query != _query) return const [];
    if (read.routeMissing) {
      // An older daemon: this host keeps no audit log yet, which is a fact to
      // say rather than a read that failed.
      _noLog = true;
      _records = const [];
      return const [];
    }
    final page = read.page;
    _records = page?.records ?? const [];
    _cursor = page?.nextCursor ?? '';
    return _rows();
  }

  /// Reads the page after the one shown and appends it.
  ///
  /// The walk continues where it stopped, under the same filters: the bridge
  /// answers the cursor it gave, so a record written while a person scrolls
  /// does not shift the page under them.
  Future<void> loadMore() async {
    final client = _client;
    if (client == null || _cursor.isEmpty || _loadingMore) return;
    final query = _query;
    _loadingMore = true;
    _moreError = null;
    notifyListeners();
    try {
      final read = await client.auditLog(
        cursor: _cursor,
        actor: _person,
        surface: _surface,
        project: _project,
        item: _item,
      );
      // A filter changed while this page was in flight: the page belongs to
      // the earlier query and is dropped.
      if (query != _query) return;
      final page = read.page;
      _records = [..._records, ...?page?.records];
      _cursor = page?.nextCursor ?? '';
      replaceItems(_rows());
    } on BridgeFailure catch (failure) {
      if (query == _query) _moreError = describeFailure(failure);
    } catch (error) {
      if (query == _query) _moreError = describeFailure(error);
    } finally {
      _loadingMore = false;
      notifyListeners();
    }
  }

  /// Filters the list to one person, and reads it again from the newest record.
  Future<void> filterPerson(String person) => _filter(person: person);

  /// Filters the list to one surface, and reads it again from the newest record.
  Future<void> filterSurface(String surface) => _filter(surface: surface);

  /// Filters the list to one project, and reads it again from the newest record.
  Future<void> filterProject(String project) => _filter(project: project);

  /// Filters the list to one item, and reads it again from the newest record.
  Future<void> filterItem(String item) => _filter(item: item);

  /// Clears every filter, and reads the whole log again from the newest record.
  Future<void> clearFilters() => _filter(clear: true);

  /// Reads again from the start under [person], [surface], [project] and
  /// [item]: a filter change is a different query, so the rows and the cursor
  /// the last one ended on belong to nobody, and the list never shows them
  /// while the new query is read (D4).
  Future<void> _filter({
    String? person,
    String? surface,
    String? project,
    String? item,
    bool clear = false,
  }) async {
    if (clear) {
      _person = _surface = _project = _item = '';
    }
    _person = person ?? _person;
    _surface = surface ?? _surface;
    _project = project ?? _project;
    _item = item ?? _item;
    _query++;
    _records = const [];
    _cursor = '';
    _moreError = null;
    replaceItems(const []);
    await load();
  }

  /// Reads the log again, keeping the filters in force.
  Future<void> refresh() => load();

  @override
  Object keyOf(AuditRow item) => item.id;

  @override
  bool isNew(AuditRow item) => false;

  /// The log is never written: there is no route that changes or deletes a
  /// record (who-did-what D5), so nothing here can persist one.
  @override
  Future<AuditRow> persist(AuditRow item) async => item;

  /// The rows the held records read as.
  List<AuditRow> _rows() => [for (final record in _records) _row(record)];

  /// One record, worded.
  AuditRow _row(AuditRecord record) =>
      auditRowOf(record, titles: _titles, now: _now);
}

/// One audit record, worded for a person, with the titles the Studio already
/// holds.
///
/// It is the wording [AuditLogModel] uses, shared with the supervisor's
/// Activity projection so a record reads the same in both places.
AuditRow auditRowOf(
  AuditRecord record, {
  AuditTitles titles = const ShortIds(),
  DateTime Function()? now,
}) {
  final clock = now ?? DateTime.now;
  final at = DateTime.tryParse(record.ts)?.toLocal() ?? clock();
  final route = record.route ?? '';
  final wording = auditWording[route];
  final word = _auditVerb(record, wording);
  final (subject, subjectId) = _auditSubject(record, wording);
  // An MCP call names the tool it called rather than an id: its route is the
  // endpoint, and the tool is the thing the record is about (D3).
  final tool = record.tool?.trim() ?? '';
  final name = tool.isNotEmpty
      ? tool
      : _auditNameOf(titles, subject, subjectId);
  final reason = record.reason?.trim() ?? '';
  // The daemon's summary wins (D1): it words a record this Studio's table
  // cannot, and the table stays for records written before summaries
  // existed.
  final summary = record.summary?.trim() ?? '';
  final worded = name.isEmpty ? word : '$word $name';
  // A refusal is not only a status a route answered with: a JSON-RPC tool
  // call refused on /mcp is an HTTP 200 that carries an error, and the
  // recorder writes its reason for it (contract AuditRecord). A record with
  // a reason was refused, whatever status the transport answered with.
  final refused = record.status >= 400 || reason.isNotEmpty;
  return AuditRow(
    id: '${record.ts}|$route',
    who: auditActorWords(record.actor),
    person: auditActorValue(record.actor),
    what: summary.isNotEmpty ? summary : worded,
    detail: route.isEmpty
        ? [
            record.method ?? '',
            record.route ?? '',
          ].where((s) => s.isNotEmpty).join(' ')
        : route,
    at: at,
    age: relativeAge(at, clock()),
    surface: record.surface,
    refused: refused,
    reason: reason,
    subject: subject,
    subjectId: subjectId,
    project: record.project ?? '',
    changes: [
      for (final change in record.changes ?? const <AuditChange>[])
        AuditFieldChange(change.field, value: change.value),
    ],
  );
}

/// What a record of this route did, from the wording table and the command's
/// kind; a route the table does not name still reads.
String _auditVerb(AuditRecord record, AuditWording? wording) {
  if (wording == null) {
    // A change the table does not name reads as one, rather than as a blank
    // row: the route template in the detail says exactly what it was.
    return _auditFallbackVerb(record.method ?? '');
  }
  final kind = record.kind?.trim() ?? '';
  return wording.byKind[kind] ?? wording.verb;
}

/// What a change reads as when the table has no entry for its route: the
/// method's own plain word.
String _auditFallbackVerb(String method) => switch (method) {
  'POST' => 'changed something',
  'PUT' => 'changed something',
  'PATCH' => 'changed something',
  'DELETE' => 'removed something',
  _ => 'changed something',
};

/// What a record names, and its id.
(AuditSubject, String) _auditSubject(
  AuditRecord record,
  AuditWording? wording,
) {
  final ids = record.iDs ?? const <String, String>{};
  final kind = wording?.subject ?? AuditSubject.none;
  return switch (kind) {
    AuditSubject.none => (AuditSubject.none, ''),
    AuditSubject.item => (
      AuditSubject.item,
      _auditFirst([record.item, ids['id']]),
    ),
    AuditSubject.project => (
      AuditSubject.project,
      _auditFirst([record.project, ids['project'], ids['projectId']]),
    ),
    AuditSubject.session => (AuditSubject.session, _auditFirst([ids['id']])),
    AuditSubject.agent => (AuditSubject.agent, _auditFirst([ids['id']])),
    AuditSubject.host => (
      AuditSubject.host,
      _auditFirst([ids['name'], ids['id']]),
    ),
  };
}

/// The first non-empty value, or empty.
String _auditFirst(List<String?> values) {
  for (final value in values) {
    final trimmed = value?.trim() ?? '';
    if (trimmed.isNotEmpty) return trimmed;
  }
  return '';
}

/// What a thing is called: the title the Studio holds, or a short id.
String _auditNameOf(AuditTitles titles, AuditSubject subject, String id) {
  if (id.isEmpty) return '';
  return switch (subject) {
    AuditSubject.none => '',
    AuditSubject.item => titles.item(id) ?? shortItemID(id),
    AuditSubject.project => titles.project(id) ?? _auditProjectName(id),
    AuditSubject.session => titles.session(id) ?? shortItemID(id),
    AuditSubject.agent => shortItemID(id),
    // A host is named by the name it was enrolled under, which is its id.
    AuditSubject.host => id,
  };
}

/// What a project is called when the Studio holds no title for it: its last
/// path segment, which is its name in every list that shows one.
String _auditProjectName(String root) {
  final trimmed = root.endsWith('/')
      ? root.substring(0, root.length - 1)
      : root;
  final slash = trimmed.lastIndexOf('/');
  return slash < 0 ? trimmed : trimmed.substring(slash + 1);
}
