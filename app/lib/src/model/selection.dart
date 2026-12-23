// [ProjectMemory]'s fields stay private, so the functions it is built from
// cannot be initializing formals: Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'stack_store.dart';

/// One end of a selection: a row's node, and a character offset into that
/// node's plain text.
///
/// It is model-backed (findings/transcript-selection.md): the anchor names a
/// node, not a widget, so a selection survives rows scrolling out of the
/// build window and rows arriving while it is made.
@immutable
class TextAnchor {
  const TextAnchor(this.nodeId, this.offset);

  /// The node whose row the anchor is in.
  final String nodeId;

  /// The character offset into that node's plain text.
  final int offset;

  @override
  bool operator ==(Object other) =>
      other is TextAnchor && other.nodeId == nodeId && other.offset == offset;

  @override
  int get hashCode => Object.hash(nodeId, offset);

  @override
  String toString() => 'TextAnchor($nodeId, $offset)';
}

/// One transcript's selection: two anchors, in the order the user made them.
///
/// It holds no widgets and no text: the text comes from the store when the
/// selection is copied, and [textOf] answers for the word and line helpers.
/// That is what lets a selection cross rows the list has not built and stay
/// put while the agent appends.
class TranscriptSelection extends ChangeNotifier {
  TranscriptSelection({required this.textOf});

  /// The plain text of one node, the same projection selection copies from.
  final String Function(String nodeId) textOf;

  /// The rows the view draws, in order, and the text each one shows, set by
  /// the view when it draws less than the store holds: a copy is what is on
  /// screen, never what is folded away (studio-transcripts T18).
  List<String>? drawn;
  String Function(String nodeId)? shown;

  /// The text the row of [nodeId] shows.
  String textFor(String nodeId) => (shown ?? textOf)(nodeId);

  TextAnchor? _base;
  TextAnchor? _extent;

  /// Where the selection started.
  TextAnchor? get base => _base;

  /// Where it was last extended to.
  TextAnchor? get extent => _extent;

  /// Whether anything is selected.
  bool get isEmpty => _base == null && _extent == null;

  /// Starts a selection at [at].
  void begin(TextAnchor at) {
    _base = at;
    _extent = at;
    notifyListeners();
  }

  /// Moves the free end to [to], keeping where the selection started.
  void extend(TextAnchor to) {
    if (_base == null) {
      begin(to);
      return;
    }
    if (_extent == to) return;
    _extent = to;
    notifyListeners();
  }

  /// Drops the selection.
  void clear() {
    if (_base == null && _extent == null) return;
    _base = null;
    _extent = null;
    notifyListeners();
  }

  /// Selects the word [at] falls in, the way a double click does. A click on
  /// the space between words selects the word after it.
  void selectWord(TextAnchor at) {
    final text = textFor(at.nodeId);
    var offset = at.offset.clamp(0, text.length);
    // A click on whitespace takes the word after it, as a browser does, rather
    // than running back into the word before it.
    while (offset < text.length && _isSpace(text[offset])) {
      offset++;
    }
    var start = offset;
    var end = offset;
    while (start > 0 && !_isSpace(text[start - 1])) {
      start--;
    }
    while (end < text.length && !_isSpace(text[end])) {
      end++;
    }
    _base = TextAnchor(at.nodeId, start);
    _extent = TextAnchor(at.nodeId, end);
    notifyListeners();
  }

  /// Selects the line [at] falls in, the way a triple click does.
  void selectLine(TextAnchor at) {
    final text = textFor(at.nodeId);
    final offset = at.offset.clamp(0, text.length);
    var start = offset;
    var end = offset;
    while (start > 0 && text[start - 1] != '\n') {
      start--;
    }
    while (end < text.length && text[end] != '\n') {
      end++;
    }
    _base = TextAnchor(at.nodeId, start);
    _extent = TextAnchor(at.nodeId, end);
    notifyListeners();
  }

  /// Selects every row in [order], from the first character of the first to
  /// the last of the last.
  void selectAll(List<String> order) {
    if (order.isEmpty) {
      clear();
      return;
    }
    final last = order.last;
    _base = TextAnchor(order.first, 0);
    _extent = TextAnchor(last, textFor(last).length);
    notifyListeners();
  }

  /// The two anchors, the earlier in [order] first, or null when nothing is
  /// selected or an end is not in the list.
  (TextAnchor, TextAnchor)? range(List<String> order) {
    final base = _base;
    final extent = _extent;
    if (base == null || extent == null) return null;
    final a = order.indexOf(base.nodeId);
    final b = order.indexOf(extent.nodeId);
    if (a < 0 || b < 0) return null;
    return a <= b ? (base, extent) : (extent, base);
  }

  /// The selected text, in [order], one line per row: what copying puts on
  /// the clipboard.
  ///
  /// Every row between the two anchors contributes, whether or not the list
  /// built it, because the text comes from the store rather than the widgets.
  String copy(StackStore store, List<String> order) {
    final r = range(order);
    if (r == null) return '';
    final (a, b) = r;
    final from = order.indexOf(a.nodeId);
    final to = order.indexOf(b.nodeId);
    final out = <String>[];
    for (var i = from; i <= to; i++) {
      final text = shown?.call(order[i]) ?? store.plainText(order[i]);
      final start = i == from ? a.offset.clamp(0, text.length) : 0;
      final end = i == to ? b.offset.clamp(0, text.length) : text.length;
      if (end < start) continue;
      out.add(text.substring(start, end));
    }
    return out.join('\n');
  }

  /// The part of [nodeId]'s text the selection covers, or null when it covers
  /// none of it. A row between the anchors is covered whole.
  (int, int)? spanFor(String nodeId, List<String> order, String text) {
    final r = range(order);
    if (r == null) return null;
    final (a, b) = r;
    final index = order.indexOf(nodeId);
    final from = order.indexOf(a.nodeId);
    final to = order.indexOf(b.nodeId);
    if (index < from || index > to) return null;
    final start = index == from ? a.offset.clamp(0, text.length) : 0;
    final end = index == to ? b.offset.clamp(0, text.length) : text.length;
    if (end <= start) return null;
    return (start, end);
  }

  static bool _isSpace(String ch) => ch == ' ' || ch == '\n' || ch == '\t';
}

/// One place the operator was working, as the daemon keeps it (contract
/// `OperatorDestination`, remote Studio plan 3 task 2).
///
/// It names a place — the host, the kind of work and the id — and the project
/// and title a row can draw. It never carries the work itself: opening it
/// re-reads the thread, so a stale destination opens stale work rather than a
/// stale copy of it.
@immutable
class SharedPlace {
  const SharedPlace({
    required this.host,
    required this.kind,
    required this.id,
    this.project = '',
    this.title = '',
    this.at,
  });

  final String host;

  /// What kind of work: `session`, `planner` or `agent` (the contract's own
  /// names for what a composer draft belongs to).
  final String kind;

  /// The thread's id.
  final String id;

  /// The project it belongs to, as the daemon named it.
  final String project;

  /// What the thread is called, when the daemon reported a title.
  final String title;

  /// When the operator was last here, which orders a Continue offer.
  final DateTime? at;

  @override
  String toString() => 'SharedPlace($host/$kind/$id)';
}

/// The routes the daemon keeps the operator's recent places through.
///
/// They are functions rather than a client, so `model/` holds no socket and a
/// test keeps its daemon in a list (model/README.md).
class SharedPlaces {
  const SharedPlaces({required this.read, required this.remember});

  /// The places the daemon remembers for this operator, newest first.
  final Future<List<SharedPlace>> Function() read;

  /// Records [place] as where the operator just was.
  final Future<void> Function(SharedPlace place) remember;

  /// The routes over the hosts' operator state (remote Studio plan 3 task 2).
  ///
  /// A destination belongs to the daemon that served the thread, so
  /// [clientFor] is asked for that host's own client rather than one being
  /// shared: the same thread id on two daemons is different work. [home] names
  /// the daemon this Studio opens on, which is the one whose recent places a
  /// cold start offers.
  factory SharedPlaces.forHosts(
    BridgeClient Function(String host) clientFor, {
    required String Function() home,
  }) {
    var sequence = 0;
    String nextRequestID() =>
        'dest-${DateTime.now().microsecondsSinceEpoch.toRadixString(16)}-${sequence++}';

    return SharedPlaces(
      read: () async {
        final daemon = home();
        if (daemon.isEmpty) return const [];
        final state = await clientFor(daemon).operatorState(daemon);
        return [
          for (final place in state.destinations)
            SharedPlace(
              host: place.daemon,
              kind: place.kind,
              id: place.id,
              project: place.project,
              title: place.title,
              at: DateTime.tryParse(place.at),
            ),
        ];
      },
      remember: (place) async {
        final daemon = place.host.isEmpty ? home() : place.host;
        if (daemon.isEmpty) return;
        await clientFor(daemon).rememberOperatorDestination(
          OperatorDestinationSaveRequest(
            daemon: daemon,
            kind: place.kind,
            id: place.id,
            project: place.project,
            title: place.title,
          ),
          requestID: nextRequestID(),
        );
      },
    );
  }
}

/// What the Studio remembers about where a person was working: the project
/// they selected last, and the last thread they read in each project on each
/// host (agent-first Studio, task 2).
///
/// It is kept on the device that chose it through the Studio's own preference
/// store — the seam `GeneralPreferences` uses for appearance and density — and
/// [read]/[save] are handed in rather than a store, so `model/` reaches no
/// client and a test keeps its memory in a map.
///
/// A thread is remembered per host and project because a name is not an
/// identity: two hosts may serve a project with the same directory name, and
/// restoring the wrong one's thread would answer for work the person never
/// had open. Only a *usable* thread is remembered — one the fleet still lists
/// and that is not closed — so a stale entry opens a focused draft instead of
/// a conversation that no longer exists.
class ProjectMemory {
  ProjectMemory({
    String? Function(String key)? read,
    void Function(String key, String value)? save,
    SharedPlaces? shared,
  }) : _read = read,
       _save = save,
       _shared = shared;

  /// The daemon's own record of where the operator was working, when this
  /// Studio has one. Its presence is what makes a destination follow the person
  /// to a device that has never opened this project (remote Studio F04).
  final SharedPlaces? _shared;

  /// The preference key the project selected last is kept under: its host and
  /// its root, each percent-encoded so one cannot be read as the other.
  static const projectKey = 'project.last';

  /// The preference key the thread last read in [project] on [host] is kept
  /// under. Percent-encoded for the same reason as [projectKey].
  static String threadKey(String host, String project) =>
      'project.thread.${Uri.encodeComponent(host)}.'
      '${Uri.encodeComponent(project)}';

  final String? Function(String key)? _read;
  final void Function(String key, String value)? _save;

  /// The project selected last, or null when none was — or when what was kept
  /// cannot be read back.
  ({String host, String project})? get lastProject {
    final kept = _read?.call(projectKey);
    if (kept == null || kept.isEmpty) return null;
    final cut = kept.indexOf('/');
    if (cut <= 0 || cut == kept.length - 1) return null;
    try {
      final host = Uri.decodeComponent(kept.substring(0, cut));
      final project = Uri.decodeComponent(kept.substring(cut + 1));
      // A root is a canonical directory: nothing ends in a separator, and an
      // empty host names no machine. What cannot be a selection names none,
      // so the Studio opens as it would on a first visit.
      if (host.isEmpty || project.isEmpty || project.endsWith('/')) return null;
      return (host: host, project: project);
    } on ArgumentError {
      // A malformed escape names no project; the Studio opens as it would on
      // a first visit rather than failing.
      return null;
    }
  }

  /// Remembers [project] on [host] as the project selected last.
  void rememberProject(String host, String project) => _save?.call(
    projectKey,
    '${Uri.encodeComponent(host)}/${Uri.encodeComponent(project)}',
  );

  /// The thread [host]'s [project] last had open, or null when it has none.
  String? threadFor(String host, String project) {
    final id = _read?.call(threadKey(host, project));
    return id == null || id.isEmpty ? null : id;
  }

  /// Remembers [thread] as the thread read last in [project] on [host].
  void rememberThread(String host, String project, String thread) =>
      _save?.call(threadKey(host, project), thread);

  /// Drops the thread remembered for [project] on [host]: it closed, or no
  /// host lists it any more, so it is not what selecting the project resumes.
  void forgetThread(String host, String project) =>
      _save?.call(threadKey(host, project), '');

  // ---------------------------------------------------------------------
  // The daemon's record of where the operator was working (remote Studio plan 3
  // task 2).
  //
  // The device's own memory above is what a reload uses, and it is exactly
  // right on the machine that chose it. This is the copy that follows the
  // person: a phone that has never opened this Studio can still be told the
  // laptop was last in a particular thread. The two are not merged blindly —
  // a device's local last place is imported only when the daemon holds nothing,
  // because a stale local value must never replace a newer shared one.

  /// The place a fresh device offers as Continue: the daemon's most recent
  /// destination, or null when it remembers none.
  ///
  /// It survives the tab that wrote it. A destination is a place, so this is
  /// offered whether or not the window that recorded it is still open — an
  /// operator who closed the laptop's tab on a train can still resume the same
  /// thread from a phone.
  Future<SharedPlace?> continueTo() async {
    final shared = _shared;
    if (shared == null) return null;
    final List<SharedPlace> places;
    try {
      places = await shared.read();
    } catch (_) {
      // A daemon that cannot answer remembers nothing this device may claim.
      return null;
    }
    if (places.isEmpty) return null;
    // Newest first is the read's own order; a place with no time at all sorts
    // last so the newest timestamped one is still what Continue offers.
    final ordered = [...places];
    ordered.sort((a, b) {
      final at = a.at;
      final bt = b.at;
      if (at == null && bt == null) return 0;
      if (at == null) return 1;
      if (bt == null) return -1;
      return bt.compareTo(at);
    });
    return ordered.first;
  }

  /// Imports this device's last place into the daemon's record, but only when
  /// the daemon holds none: a stale local value never replaces a shared one.
  ///
  /// It answers whether anything was written, which is what a caller reports
  /// when it is told the shared record already existed.
  Future<bool> importLastPlace() async {
    final shared = _shared;
    if (shared == null) return false;
    final last = lastProject;
    if (last == null) return false;
    final thread = threadFor(last.host, last.project);
    try {
      final existing = await shared.read();
      if (existing.isNotEmpty) return false;
      await shared.remember(
        SharedPlace(
          host: last.host,
          kind: 'session',
          id: thread ?? '',
          project: last.project,
        ),
      );
      return true;
    } catch (_) {
      // Nothing is lost: the local memory above still opens the same place on
      // this device, and the next successful read imports it.
      return false;
    }
  }

  /// Records where the operator just was, for the daemon's own memory.
  ///
  /// A failure is not retried here: the device's local memory already answered
  /// the reload, and a destination is a convenience rather than work.
  Future<void> rememberDestination({
    required String host,
    required String project,
    required String thread,
    String kind = 'session',
    String title = '',
  }) async {
    final shared = _shared;
    if (shared == null) return;
    try {
      await shared.remember(
        SharedPlace(
          host: host,
          kind: kind,
          id: thread,
          project: project,
          title: title,
        ),
      );
    } catch (_) {
      // The local memory stands; nothing the operator can see changes.
    }
  }
}
