import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'backlog_picks.dart';
import 'fleet_store.dart' show describeFailure;
import 'request_id.dart';

export '../client/contract.g.dart'
    show BacklogEntry, BacklogLink, BacklogNote, BacklogNoteArea;

/// How many areas the picker lists before the rest become one row.
const backlogTopAreas = 6;

/// How many notes one read asks for.
const backlogPageSize = 50;

/// The reason a note dropped from the picker is closed with. It begins as
/// the bridge's filing pass reads it (B5), so the same nit is not filed again.
const backlogDropReason =
    'Not worth doing: dropped from the backlog in the Studio.';

/// The most ids one close request names.
const _closeLimit = 500;

/// What part of the backlog the picker shows.
enum BacklogView { all, smallerAreas, area }

/// Why a read has nothing to show.
enum BacklogReadFailure { error, unreachable, unauthorized, unsupported }

class _NoTransport implements Transport {
  const _NoTransport();

  @override
  Future<Response> send(Request request) => Completer<Response>().future;

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// The notes one request matches, as far as they are loaded.
class _NotePages {
  List<BacklogNote> notes = const [];
  final files = <String, int>{};
  int total = 0;
  String? next;
  bool loaded = false;
}

/// The backlog picker of a new thread (backlog-care, "The picker"): what
/// people and agents wrote, the review notes by area and file, a search, the
/// should-fix filter, and what is chosen.
class BacklogPickerModel extends ChangeNotifier {
  BacklogPickerModel(
    this._bridge, {
    required this.projectRoot,
    List<BacklogPick> picked = const [],
    this.onDropped,
    DateTime Function()? now,
    this.debounce = const Duration(milliseconds: 250),
  }) : _now = now ?? DateTime.now,
       added = picked.length {
    for (final pick in picked) {
      _chosen[pick.id] = pick;
    }
  }

  /// A picker that holds what it is given and reads nothing, for a test or a
  /// screen's fixture.
  factory BacklogPickerModel.fixture({
    List<BacklogEntry>? written,
    List<BacklogNoteArea>? areas,
    List<BacklogNote> notes = const [],
    Map<String, int> files = const {},
    int? total,
    BacklogView view = BacklogView.all,
    String area = '',
    String query = '',
    List<BacklogPick> chosen = const [],
    String? expanded,
    BacklogReadFailure? failure,
    String failureWords = '',
    DateTime? staleSince,
    bool loading = false,
    required DateTime now,
  }) {
    final model = BacklogPickerModel(
      BridgeClient(const _NoTransport()),
      projectRoot: '',
      now: () => now,
    );
    model
      .._written = written
      .._areas = areas
      .._view = view
      .._area = area
      .._query = query
      .._expanded = expanded
      .._loading = loading
      .._failureWords = failureWords
      .._writtenFailure = failure ?? (staleSince == null ? null : .error)
      .._notesFailure = failure
      .._readAt = staleSince;
    model._chosen.addAll({for (final pick in chosen) pick.id: pick});
    model._pages
      ..notes = notes
      ..total = total ?? notes.length
      ..loaded = true
      ..files.addAll(files);
    return model;
  }

  final BridgeClient _bridge;
  final String projectRoot;

  /// Told the entries a drop closed.
  final void Function(Set<String> ids)? onDropped;
  final DateTime Function() _now;
  final Duration debounce;

  /// How many entries the thread already held when the picker opened.
  final int added;

  List<BacklogEntry>? _written;
  List<BacklogNoteArea>? _areas;
  BacklogReadFailure? _writtenFailure;
  BacklogReadFailure? _notesFailure;
  String _failureWords = '';
  DateTime? _readAt;
  bool _loading = false;

  BacklogView _view = BacklogView.all;
  String _area = '';
  String _query = '';
  bool _shouldFixOnly = false;
  _NotePages _pages = _NotePages();
  bool _loadingNotes = false;
  String? _notesError;
  int _generation = 0;
  Timer? _typing;

  final _chosen = <String, BacklogPick>{};
  String? _expanded;
  bool _limitHit = false;
  String? _outcome;
  bool _busy = false;
  bool _disposed = false;

  /// The picks the last drop dropped, for Undo.
  List<BacklogPick> _lastDropped = const [];

  /// The note ids the last drop closed, companions included. A companion the
  /// close route skipped was never dropped by this drop, so Undo leaves it
  /// alone.
  Set<String> _lastClosed = const {};

  /// The request a drop was last sent under, so a retry of the same notes is
  /// a replay.
  String _closeKey = '';
  String _closeRequest = '';

  DateTime get now => _now();
  bool get loading => _loading;

  /// Whether nothing was ever read.
  bool get unread => _written == null && _areas == null;

  /// Why there is nothing at all to show, or null.
  BacklogReadFailure? get failure =>
      unread && !_loading ? _writtenFailure ?? _notesFailure : null;

  /// The bridge's words for the last failed read.
  String get failureWords => _failureWords;

  /// Why the review notes alone cannot be shown, or null.
  BacklogReadFailure? get notesFailure => _areas == null ? _notesFailure : null;

  /// Why what was written alone cannot be shown, or null.
  BacklogReadFailure? get writtenFailure =>
      _written == null ? _writtenFailure : null;

  /// When what is shown was read, once a later read failed; null while it is
  /// current.
  DateTime? get staleSince =>
      !unread && (_writtenFailure != null || _notesFailure != null)
      ? _readAt
      : null;

  BacklogView get view => _view;
  String get area => _area;
  String get query => _query;
  bool get shouldFixOnly => _shouldFixOnly;

  /// Whether the list is the matches of a search or the filter.
  bool get filtering => _query.trim().isNotEmpty || _shouldFixOnly;

  /// What was written and is open, matching the search.
  List<BacklogEntry> get written {
    final words = _query.trim().toLowerCase();
    return [
      for (final entry in _written ?? const <BacklogEntry>[])
        if (entry.state == 'open' && (words.isEmpty || _mentions(entry, words)))
          entry,
    ];
  }

  static bool _mentions(BacklogEntry entry, String words) =>
      entry.title.toLowerCase().contains(words) ||
      (entry.notes ?? '').toLowerCase().contains(words) ||
      (entry.links ?? const <BacklogLink>[]).any(
        (link) => link.ref.toLowerCase().contains(words),
      );

  /// Every area with an open note, most notes first.
  List<BacklogNoteArea> get areas => _areas ?? const [];

  /// The areas listed by name, and the ones that share one row. A single
  /// left-over area is listed rather than called "1 smaller area".
  List<BacklogNoteArea> get topAreas => areas.length <= backlogTopAreas + 1
      ? areas
      : areas.sublist(0, backlogTopAreas);
  List<BacklogNoteArea> get smallerAreas => areas.sublist(topAreas.length);

  int get noteCount => areas.fold(0, (sum, a) => sum + a.open);
  int get fileCount => areas.fold(0, (sum, a) => sum + (a.files ?? 0));
  int get shouldFixCount => areas.fold(0, (sum, a) => sum + a.shouldFix);

  BacklogNoteArea? get openArea =>
      areas.where((a) => a.area == _area).firstOrNull;

  List<BacklogNote> get notes => _pages.notes;
  int get matches => _pages.total;
  bool get notesLoaded => _pages.loaded;
  bool get more => _pages.next != null;
  bool get loadingNotes => _loadingNotes;
  String? get notesError => _notesError;

  /// How many rows [path] has, loaded or not.
  int fileRows(String path) =>
      _pages.files[path] ??
      _pages.notes.where((n) => (n.path ?? '') == path).length;

  String? get expanded => _expanded;
  bool get busy => _busy;

  /// What the last drop did, in words.
  String? get outcome => _outcome;

  /// Whether the last drop can still be undone: it dropped something, and
  /// nothing was chosen or dropped since.
  bool get canUndoDrop => _lastDropped.isNotEmpty && !_busy;

  List<BacklogPick> get chosen => List.unmodifiable(_chosen.values);
  bool isChosen(String id) => _chosen.containsKey(id);
  bool get full => _chosen.length >= backlogPickLimit;

  /// The sentence that says the limit is reached, or null below it.
  String? get limitWords => !full
      ? null
      : _limitHit
      ? 'One thread takes at most $backlogPickLimit, so not all of those were '
            'chosen. Remove one to choose another.'
      : '$backlogPickLimit chosen, which is the most one thread takes. Remove '
            'one to choose another.';

  Future<void> load() async {
    if (_loading) return;
    _loading = true;
    notifyListeners();
    await Future.wait([_readWritten(), _readAreas()]);
    _loading = false;
    if (_writtenFailure == null && _notesFailure == null) _readAt = now;
    notifyListeners();
    if (filtering || _view == BacklogView.area) await _restart();
  }

  Future<void> _readWritten() async {
    try {
      final written = await _bridge.writtenBacklog(projectRoot);
      _written = written;
      _writtenFailure = null;
    } catch (error) {
      _writtenFailure = _classify(error);
    }
  }

  Future<void> _readAreas() async {
    try {
      final answer = await _bridge.backlogNotes(projectRoot, limit: 1);
      _areas = answer.areas;
      _notesFailure = null;
    } catch (error) {
      // A daemon from before review notes reads "notes" as an entry's id.
      _notesFailure = error is BridgeFailure && error.status == 404
          ? BacklogReadFailure.unsupported
          : _classify(error);
    }
  }

  BacklogReadFailure _classify(Object error) {
    _failureWords = describeFailure(error);
    if (error is BridgeUnreachable) return BacklogReadFailure.unreachable;
    if (error is BridgeFailure &&
        (error.status == 401 || error.status == 403)) {
      return BacklogReadFailure.unauthorized;
    }
    return BacklogReadFailure.error;
  }

  void showArea(String area) {
    _view = BacklogView.area;
    _area = area;
    _expanded = null;
    unawaited(_restart());
  }

  void showSmallerAreas() {
    _view = BacklogView.smallerAreas;
    _expanded = null;
    notifyListeners();
  }

  void showAll() {
    _view = BacklogView.all;
    _area = '';
    _expanded = null;
    unawaited(_restart());
  }

  /// Searches titles, notes and files, a moment after the typing stops.
  void search(String words) {
    if (words == _query) return;
    _query = words;
    _view = BacklogView.all;
    _expanded = null;
    _typing?.cancel();
    // What was found for other words is not an answer to these.
    _generation++;
    _pages = _NotePages();
    _loadingNotes = filtering;
    notifyListeners();
    if (debounce == Duration.zero) {
      unawaited(_restart());
    } else {
      _typing = Timer(debounce, () => unawaited(_restart()));
    }
  }

  void toggleShouldFix() {
    _shouldFixOnly = !_shouldFixOnly;
    _view = BacklogView.all;
    _expanded = null;
    unawaited(_restart());
  }

  Future<BacklogNotes> _read({String? after, String? path, int? limit}) =>
      _bridge.backlogNotes(
        projectRoot,
        area: _view == BacklogView.area ? _area : null,
        path: path,
        severity: _shouldFixOnly ? 'should-fix' : null,
        text: _query.trim().isEmpty ? null : _query.trim(),
        after: after,
        limit: limit ?? backlogPageSize,
        byFile: _view == BacklogView.area,
      );

  /// Reads the first page of whatever the list now asks for.
  Future<void> _restart() async {
    final generation = ++_generation;
    _pages = _NotePages();
    _notesError = null;
    final wanted = filtering || _view == BacklogView.area;
    _loadingNotes = wanted;
    notifyListeners();
    if (!wanted) return;
    await _page(generation);
  }

  /// Reads the next page, or the first again after it failed.
  Future<void> loadMore() async {
    if (_loadingNotes || (_pages.loaded && _pages.next == null)) return;
    _loadingNotes = true;
    _notesError = null;
    notifyListeners();
    await _page(_generation);
  }

  Future<void> _page(int generation) async {
    try {
      final answer = await _read(after: _pages.next);
      if (generation != _generation || _disposed) return;
      _pages
        ..notes = [..._pages.notes, ...answer.notes]
        ..total = answer.total
        ..next = (answer.next ?? '').isEmpty ? null : answer.next
        ..loaded = true;
      for (final file in answer.files ?? const <BacklogNoteFile>[]) {
        _pages.files[file.path ?? ''] = file.rows;
      }
    } catch (error) {
      if (generation != _generation || _disposed) return;
      _notesError = describeFailure(error);
    }
    _loadingNotes = false;
    notifyListeners();
  }

  void toggleExpanded(String id) {
    _expanded = _expanded == id ? null : id;
    notifyListeners();
  }

  /// Chooses [pick], or takes it back. A choice past the limit is refused and
  /// [limitWords] says why.
  void toggle(BacklogPick pick) {
    if (_chosen.remove(pick.id) == null) {
      if (full) {
        _limitHit = true;
      } else {
        _chosen[pick.id] = pick;
      }
    } else {
      _limitHit = false;
    }
    _outcome = null;
    _lastDropped = const [];
    _lastClosed = const {};
    notifyListeners();
  }

  /// How many of [path]'s rows are chosen.
  int fileChosenCount(String path) =>
      _chosen.values.where((p) => p.note && p.path == path).length;

  /// Whether a press of [path]'s button takes its rows back: all of them are
  /// chosen, or some are and no more can be.
  bool fileChosen(String path) {
    final mine = fileChosenCount(path);
    return mine > 0 && (mine >= fileRows(path) || full);
  }

  /// How many of [path]'s rows a press of its button would add.
  int fileRoom(String path) {
    final left = fileRows(path) - fileChosenCount(path);
    final room = backlogPickLimit - _chosen.length;
    return left < room ? left : room;
  }

  /// Chooses a file's rows, up to the limit, reading the ones not loaded yet.
  Future<void> chooseFile(String path) async {
    var rows = [
      for (final note in _pages.notes)
        if ((note.path ?? '') == path) note,
    ];
    if (rows.length < fileRows(path) && rows.length < backlogPickLimit) {
      try {
        final answer = await _read(
          path: path.isEmpty ? null : path,
          limit: path.isEmpty ? 200 : backlogPickLimit,
        );
        if (_disposed) return;
        rows = [
          for (final note in answer.notes)
            if ((note.path ?? '') == path) note,
        ];
      } catch (error) {
        _outcome = 'Those could not be chosen. ${describeFailure(error)}';
        _lastDropped = const [];
        _lastClosed = const {};
        notifyListeners();
        return;
      }
    }
    var left = false;
    for (final note in rows) {
      if (_chosen.containsKey(note.entry.id)) continue;
      if (full) {
        left = true;
        break;
      }
      _chosen[note.entry.id] = BacklogPick.note(note);
    }
    _limitHit = left || (full && fileRows(path) > rows.length);
    _outcome = null;
    _lastDropped = const [];
    _lastClosed = const {};
    notifyListeners();
  }

  void clearFile(String path) {
    _chosen.removeWhere((_, pick) => pick.note && pick.path == path);
    _limitHit = false;
    notifyListeners();
  }

  /// Drops [picks] and says which were not dropped and why. Review notes go
  /// through the close route, with what says the same; what was written is
  /// dropped one by one.
  Future<void> drop(List<BacklogPick> picks) async {
    if (_busy || picks.isEmpty) return;
    _busy = true;
    _outcome = null;
    _lastDropped = const [];
    _lastClosed = const {};
    notifyListeners();
    final dropped = <String>{};
    final refused = <String>[];
    final closed = <String>{};
    var failed = '';
    try {
      for (final pick in picks.where((p) => !p.note)) {
        final entry = _written?.where((e) => e.id == pick.id).firstOrNull;
        try {
          final version =
              entry?.version ?? (await _bridge.backlogEntry(pick.id)).version;
          await _bridge.updateBacklogEntry(
            pick.id,
            BacklogEntryUpdate(
              requestID: mintRequestId('backlog-drop'),
              expectedVersion: version,
              state: 'dropped',
              note: 'Dropped from the backlog in the Studio.',
            ),
          );
          dropped.add(pick.id);
        } on BridgeFailure catch (error) {
          refused.add(await _why(pick, error));
        }
      }
      final notes = picks.where((p) => p.note).toList();
      final ids = [
        for (final pick in notes) ...[pick.id, ...pick.also],
      ];
      final key = ids.join(',');
      if (key != _closeKey) {
        _closeKey = key;
        _closeRequest = mintRequestId('backlog-close');
      }
      for (var i = 0; i < ids.length; i += _closeLimit) {
        final answer = await _bridge.closeBacklogNotes(
          BacklogNotesClose(
            requestID: _closeRequest,
            projectRoot: projectRoot,
            iDs: ids.sublist(i, (i + _closeLimit).clamp(0, ids.length)),
            reason: backlogDropReason,
          ),
        );
        closed.addAll(answer.closed);
      }
      for (final pick in notes) {
        if (closed.contains(pick.id)) {
          dropped.add(pick.id);
        } else {
          refused.add(await _why(pick, null));
        }
      }
      _closeKey = '';
    } catch (error) {
      failed = describeFailure(error);
    }
    if (_disposed) return;
    for (final id in dropped) {
      _chosen.remove(id);
    }
    if (dropped.isNotEmpty) onDropped?.call(dropped);
    _limitHit = false;
    _expanded = null;
    _outcome = [
      if (dropped.isNotEmpty) 'Dropped ${dropped.length}.',
      if (refused.isNotEmpty) 'Not dropped: ${refused.join('; ')}.',
      if (failed.isNotEmpty) 'The drop did not finish. $failed',
    ].join(' ');
    _lastDropped = [
      for (final pick in picks)
        if (dropped.contains(pick.id)) pick,
    ];
    _lastClosed = {...closed};
    _busy = false;
    notifyListeners();
    await load();
  }

  /// Reopens what the last drop dropped, one entry at a time over its stored
  /// version, then reads the backlog again. [outcome] says how many came back
  /// and which did not and why. Does nothing while [busy] or when there is
  /// nothing to undo.
  Future<void> undoDrop() async {
    if (_busy || _lastDropped.isEmpty) return;
    final picks = _lastDropped;
    _busy = true;
    _outcome = null;
    notifyListeners();
    var reopened = 0;
    final refused = <String>[];
    var failed = '';
    try {
      final closed = _lastClosed;
      for (final pick in picks) {
        // A companion the drop's close route skipped was never dropped by this
        // drop, so it is neither reopened nor named.
        final ids = [pick.id, ...pick.also.where(closed.contains)];
        final titles = <String, String>{pick.id: pick.title};
        final reasons = <String, String>{};
        for (final id in ids) {
          try {
            final entry = await _bridge.backlogEntry(id);
            titles[id] = entry.title;
            if (entry.state == 'open') continue;
            final why = _reopenRefusal(entry);
            if (why != null) {
              reasons[id] = why;
              continue;
            }
            await _bridge.updateBacklogEntry(
              id,
              BacklogEntryUpdate(
                requestID: mintRequestId('backlog-reopen'),
                expectedVersion: entry.version,
                state: 'open',
              ),
            );
          } on BridgeFailure catch (error) {
            reasons[id] = switch (error.status) {
              404 => 'it no longer exists',
              409 => 'it changed since it was read',
              _ => describeFailure(error),
            };
          }
        }
        if (!reasons.containsKey(pick.id)) reopened++;
        for (final MapEntry(:key, :value) in reasons.entries) {
          final title = titles[key] ?? (key == pick.id ? pick.title : key);
          refused.add('“$title”, because $value');
        }
      }
    } catch (error) {
      failed = describeFailure(error);
    }
    if (_disposed) return;
    _lastDropped = const [];
    _lastClosed = const {};
    _outcome = [
      'Reopened $reopened.',
      if (refused.isNotEmpty) 'Not reopened: ${refused.join('; ')}.',
      if (failed.isNotEmpty) 'The undo did not finish. $failed',
    ].join(' ');
    _busy = false;
    notifyListeners();
    await load();
  }

  /// Why an entry that is no longer dropped cannot be reopened, in the words a
  /// failed drop uses: work has started on it, it is already done, or it was
  /// deleted. Null while it is dropped and can be reopened.
  String? _reopenRefusal(BacklogEntry entry) => switch (entry.state) {
    'started' => 'work has started on it',
    'done' => 'it is already done',
    'deleted' => 'it was deleted',
    _ => null,
  };

  /// Why [pick] was left alone, from the entry as stored now.
  Future<String> _why(BacklogPick pick, BridgeFailure? failure) async {
    String reason;
    try {
      final entry = await _bridge.backlogEntry(pick.id);
      reason = switch (entry.state) {
        'dropped' => 'it was already dropped',
        'started' => 'work has started on it',
        'done' => 'it is already done',
        'deleted' => 'it was deleted',
        _ when failure?.status == 409 => 'it changed since it was read',
        _ when failure != null => describeFailure(failure),
        _ => 'it changed while it was being dropped',
      };
    } on BridgeFailure catch (error) {
      reason = error.status == 404
          ? 'it no longer exists'
          : describeFailure(failure ?? error);
    } catch (error) {
      reason = describeFailure(failure ?? error);
    }
    return '“${pick.title}”, because $reason';
  }

  @override
  void notifyListeners() {
    if (!_disposed) super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _typing?.cancel();
    super.dispose();
  }
}
