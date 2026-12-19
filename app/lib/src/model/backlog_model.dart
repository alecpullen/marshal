import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'drafts_model.dart' show DraftVersion;
import 'factory_priority.dart';
import 'fleet_store.dart' show describeFailure;

/// An edit a stale version refused: the text the person typed, kept so it can
/// be saved again over the version that won rather than retyped.
///
/// A reload is what a 409 is answered with — the entry on screen was not the
/// entry the edit was decided against — and the typed fields survive it here,
/// because the person's words are theirs and the bridge's answer is only the
/// list they belong in.
@immutable
class BacklogEdit {
  const BacklogEdit({
    required this.entryID,
    this.title,
    this.notes,
    this.tags,
    this.links,
  });

  /// The entry the edit was for.
  final String entryID;

  /// The title typed, or null when it was not changed.
  final String? title;

  /// The notes typed, or null when they were not changed.
  final String? notes;

  /// The tags chosen, or null when they were not changed.
  final List<String>? tags;

  /// The links attached, or null when they were not changed.
  final List<BacklogLink>? links;
}

/// One project's backlog (queue spec §8): the ranked work that is not a plan
/// yet, and the actions a person takes on it.
///
/// Every write names the version the entry was read at, so an edit decided
/// against an entry that has moved is refused (409) rather than overwriting
/// work the person has not seen. That answer is a reload: the list is read
/// again and the typed text is kept in [kept] for the person to save over what
/// arrived. Any other refusal is [failure], in the bridge's words.
///
/// The bridge's order is kept: an entry's rank is a fractional index that sorts
/// bytewise, and the list route answers it already ordered, so a second sort
/// here could only disagree with it.
class BacklogModel extends ChangeNotifier {
  BacklogModel(
    this._bridge, {
    required this.projectRoot,
    DateTime Function()? now,
  }) : _now = now ?? DateTime.now;

  final BridgeClient _bridge;

  /// The project whose backlog this is. An entry never moves between projects.
  final String projectRoot;

  final DateTime Function() _now;

  List<BacklogEntry> _entries = const [];
  BacklogEdit? _kept;
  String? _failure;
  bool _loaded = false;
  bool _loading = false;
  bool _disposed = false;
  int _requests = 0;

  /// The project's entries, in the rank order the bridge answers them.
  List<BacklogEntry> get entries => _entries;

  /// Whether the list has been read at least once.
  bool get loaded => _loaded;

  /// Whether a read is in flight.
  bool get loading => _loading;

  /// Why the last read or write failed, in the bridge's words, or null.
  String? get failure => _failure;

  /// The edit a stale version refused, with the text the person typed, or null
  /// when nothing was refused.
  BacklogEdit? get kept => _kept;

  /// One entry, or null when the list does not hold it.
  BacklogEntry? entryOf(String id) {
    for (final entry in _entries) {
      if (entry.id == id) return entry;
    }
    return null;
  }

  /// Forgets a kept edit once the person has saved it again or dismissed it.
  void clearKept() {
    if (_kept == null) return;
    _kept = null;
    notifyListeners();
  }

  /// Reads the project's entries.
  ///
  /// A read that fails keeps the entries it has and says why: a bridge being
  /// away is not a claim that the backlog is empty.
  Future<void> load() async {
    if (_disposed) return;
    _loading = true;
    notifyListeners();
    try {
      final entries = await _bridge.backlog(projectRoot);
      if (_disposed) return;
      _entries = List.unmodifiable(entries);
      _loaded = true;
      _failure = null;
    } catch (error) {
      if (_disposed) return;
      _failure = describeFailure(error);
    } finally {
      _loading = false;
    }
    notifyListeners();
  }

  /// Adds an entry at the bottom of the backlog (spec §6.2) and answers it, or
  /// null when the bridge refused it.
  ///
  /// The source is the bridge's to record — the person's, for this route — so
  /// nothing of it is sent.
  Future<BacklogEntry?> add({
    required String title,
    String? notes,
    List<String>? tags,
    List<BacklogLink>? links,
  }) async {
    try {
      final entry = await _bridge.createBacklogEntry(
        BacklogEntryCreate(
          requestID: _requestID('add'),
          projectRoot: projectRoot,
          title: title,
          notes: notes,
          tags: tags,
          links: links,
        ),
      );
      _apply(entry);
      _failure = null;
      notifyListeners();
      return entry;
    } catch (error) {
      _fail(error);
      return null;
    }
  }

  /// Adds an entry from one of a work item's review findings (spec §6.4): the
  /// finding's title, its body and path as the notes, and the two links that
  /// say which finding on which item it came from.
  ///
  /// The link types are the bridge's, so building them lives here rather than
  /// in `ui/`, which reads `model/` and never `client/`.
  Future<BacklogEntry?> addFinding({
    required String itemID,
    required String itemTitle,
    required int round,
    required int index,
    required String title,
    required String notes,
  }) => add(
    title: title,
    notes: notes,
    links: [
      BacklogLink(
        kind: 'finding',
        ref: _findingRef(itemID, round, index),
        title: title,
      ),
      BacklogLink(kind: 'item', ref: itemID, title: itemTitle),
    ],
  );

  /// What a finding's link names: the item, the round the finding came from
  /// and its index in that round's review (spec §6.1).
  ///
  /// A finding whose round this build cannot read names the item and its
  /// index only, rather than a round it cannot claim.
  static String _findingRef(String itemID, int round, int index) =>
      round > 0 ? '$itemID/$round/$index' : '$itemID/$index';

  /// Edits an entry's title, notes, tags or links, over the version it was read
  /// at.
  ///
  /// A stale edit is refused (409): the list is read again and the typed text
  /// is kept in [kept], because the entry that won may be what the person
  /// wanted to change and their words are not lost to it.
  Future<BacklogEntry?> edit(
    String id, {
    String? title,
    String? notes,
    List<String>? tags,
    List<BacklogLink>? links,
  }) async {
    final entry = entryOf(id);
    if (entry == null) {
      _failure = _noEntryWords;
      notifyListeners();
      return null;
    }
    final edit = BacklogEdit(
      entryID: id,
      title: title,
      notes: notes,
      tags: tags,
      links: links,
    );
    final answered = await _write(
      id,
      BacklogEntryUpdate(
        requestID: _requestID('edit'),
        expectedVersion: entry.version,
        title: title,
        notes: notes,
        tags: tags,
        links: links,
      ),
      keeping: edit,
    );
    return answered;
  }

  /// Moves an entry beside [before] or [after], or — naming neither — to the
  /// bottom of the list (spec §6.2). A stale move reloads and keeps nothing:
  /// no text was typed, so the list is simply read again.
  Future<void> move(String id, {String? before, String? after}) async {
    final entry = entryOf(id);
    if (entry == null) {
      _failure = _noEntryWords;
      notifyListeners();
      return;
    }
    final answered = await _write(
      id,
      BacklogEntryUpdate(
        requestID: _requestID('move'),
        expectedVersion: entry.version,
        before: before,
        after: after,
      ),
    );
    // A move rewrites the entry's rank, and the order is the list's: read it
    // again so the rows are the bridge's order rather than this model's guess.
    if (answered != null) await load();
  }

  /// Sets an entry's own priority tier (queue page D4) over the version it
  /// was read at. The bridge stores the tier; the entry keeps its rank, so the
  /// list is not re-sorted here.
  Future<BacklogEntry?> setPriority(String id, FactoryPriority priority) async {
    final entry = entryOf(id);
    if (entry == null) {
      _failure = _noEntryWords;
      notifyListeners();
      return null;
    }
    return _write(
      id,
      BacklogEntryUpdate(
        requestID: _requestID('priority'),
        expectedVersion: entry.version,
        priority: priority.wire,
      ),
    );
  }

  /// Drops an entry: it leaves the open list and is kept, not deleted.
  Future<void> drop(String id) => _setState(id, 'dropped', 'drop');

  /// Reopens a dropped entry.
  Future<void> reopen(String id) => _setState(id, 'open', 'reopen');

  /// Deletes an entry, recording a tombstone. A stale delete reloads too: the
  /// entry that won is not the one the person deleted.
  Future<void> delete(String id) async {
    final entry = entryOf(id);
    if (entry == null) {
      _failure = _noEntryWords;
      notifyListeners();
      return;
    }
    _failure = null;
    try {
      await _bridge.deleteBacklogEntry(id, _requestID('delete'), entry.version);
      if (_disposed) return;
      _entries = List.unmodifiable([
        for (final each in _entries)
          if (each.id != id) each,
      ]);
      notifyListeners();
    } on BridgeFailure catch (failure) {
      if (failure.status == 409) {
        await load();
        return;
      }
      _fail(failure);
    } catch (error) {
      _fail(error);
    }
  }

  /// Starts an open entry, which creates the working draft it becomes, and
  /// answers both so the caller can open the draft's review (spec §6.3).
  ///
  /// The draft is the bridge's: nothing here builds one, because the draft the
  /// review opens has to be the one the entry records it started.
  Future<({BacklogEntry entry, WorkingDraft draft})?> start(String id) async {
    final entry = entryOf(id);
    if (entry == null) {
      _failure = _noEntryWords;
      notifyListeners();
      return null;
    }
    _failure = null;
    try {
      final started = await _bridge.startBacklogEntry(
        id,
        _requestID('start'),
        entry.version,
      );
      if (_disposed) return started;
      _apply(started.entry);
      notifyListeners();
      return started;
    } on BridgeFailure catch (failure) {
      if (failure.status == 409) {
        await load();
        return null;
      }
      _fail(failure);
      return null;
    } catch (error) {
      _fail(error);
      return null;
    }
  }

  /// Reads the working draft a start created (spec §6.3), so an entry that is
  /// already started can open the draft's review: the entry records the
  /// draft's id, not its text.
  ///
  /// Null when the bridge refused the read, with [failure] saying why. A draft
  /// that is gone is not an entry that moved: the entry is unchanged, and only
  /// the review could not be opened.
  Future<DraftVersion?> draftOf(String id) async {
    try {
      final draft = await _bridge.workingDraft(id);
      if (_disposed) return null;
      _failure = null;
      notifyListeners();
      return DraftVersion.of(draft);
    } catch (error) {
      _fail(error);
      return null;
    }
  }

  /// Sends one conditional update and keeps what it answered.
  ///
  /// A stale version reloads the list, and — when [keeping] names typed text —
  /// keeps it as [kept], so the edit can be saved over the version that won.
  Future<BacklogEntry?> _write(
    String id,
    BacklogEntryUpdate update, {
    BacklogEdit? keeping,
  }) async {
    _failure = null;
    try {
      final entry = await _bridge.updateBacklogEntry(id, update);
      if (_disposed) return entry;
      _apply(entry);
      _kept = null;
      notifyListeners();
      return entry;
    } on BridgeFailure catch (failure) {
      if (failure.status == 409) {
        _kept = keeping;
        await load();
        return null;
      }
      _fail(failure);
      return null;
    } catch (error) {
      _fail(error);
      return null;
    }
  }

  Future<void> _setState(String id, String state, String action) async {
    final entry = entryOf(id);
    if (entry == null) {
      _failure = _noEntryWords;
      notifyListeners();
      return;
    }
    await _write(
      id,
      BacklogEntryUpdate(
        requestID: _requestID(action),
        expectedVersion: entry.version,
        state: state,
      ),
    );
  }

  /// Puts [entry] where it belongs: in place of the copy it supersedes, or at
  /// the bottom of the list when the list has not seen it.
  void _apply(BacklogEntry entry) {
    final at = _entries.indexWhere((each) => each.id == entry.id);
    final next = at < 0
        ? [..._entries, entry]
        : [
            for (var i = 0; i < _entries.length; i++)
              i == at ? entry : _entries[i],
          ];
    _entries = List.unmodifiable(next);
    _loaded = true;
  }

  void _fail(Object error) {
    if (_disposed) return;
    _failure = describeFailure(error);
    notifyListeners();
  }

  String _requestID(String action) =>
      'app-backlog-$action-${projectRoot.hashCode}-'
      '${_now().microsecondsSinceEpoch}-${_requests++}';

  /// What an action on an entry the list no longer holds says. It is this
  /// model's own words: the bridge was not asked anything.
  static const _noEntryWords = 'That entry is no longer in this backlog.';

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }
}
