import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;

// A reopened draft is a wire draft: ui/ reads model/ and never client/, so the
// two types a screen names are exported from here rather than imported there.
export '../client/contract.g.dart' show WorkingDraft, WorkingDraftContent;

// The routes are functions passed in, so their fields stay private: Dart has
// no private named parameter.
// ignore_for_file: prefer_initializing_formals

/// Whether a draft this editor holds is still the one the bridge has (F6
/// decision 10).
enum DraftConflict {
  /// The draft on screen is the draft the bridge holds.
  none,

  /// Someone saved this draft elsewhere since it was opened. Both versions are
  /// shown and the person says which to keep; nothing is overwritten.
  changedElsewhere,

  /// The draft was deleted elsewhere. Nothing can be saved over it, so the
  /// choice is to keep the work as a new draft or to discard it.
  deletedElsewhere,
}

/// Where a draft's conversion stands, after the last attempt.
///
/// It is read from the draft's own state after a refused attempt, never parsed
/// out of an error code: `converting` means the bridge has not said whether an
/// item exists, `editing` with an error means it was refused, and `converted`
/// means it is done.
enum DraftConversion {
  /// Nothing has been attempted in this editor, or the draft has not moved.
  none,

  /// The bridge refused the conversion and the draft is editable again,
  /// carrying the reason.
  refused,

  /// The bridge has not established whether an item was created. Neither a
  /// failure nor a success: the draft cannot be edited until it is settled.
  uncertain,

  /// The draft became a work item, which [DraftsModel.itemID] names.
  converted,
}

/// Where the text on screen stands, persistence-wise: whether the bridge has
/// it, and therefore whether another device can see it (design-system.md §2,
/// §7: a state is words first, never colour alone).
///
/// Nothing here claims the text survives a reload: this editor keeps no copy
/// of its own, and the bridge is the only place a draft is stored.
enum DraftPersistence {
  /// Content is queued for the autosave and the bridge has not acknowledged
  /// it: another device still sees the last version the bridge saved, if any.
  localEdits,

  /// A write is in flight; the bridge has not answered yet.
  saving,

  /// The bridge holds the version on screen, so another device that opens the
  /// draft sees it.
  saved,

  /// The last write did not reach the bridge. The text is still here, and
  /// nothing was sent again automatically.
  failed,

  /// The bridge refused the write because the draft changed or was deleted
  /// elsewhere; [DraftsModel.conflict] names which.
  conflict,

  /// The draft is no longer `editing` (it is converting, converted or
  /// deleted), so its text cannot be saved from here.
  readOnly,
}

/// One draft version as a screen draws it (F6 decision 10): the version, the
/// title and the plan, without the wire type. `ui/` reads `model/` and never
/// `client/` (F1's boundary), so the projection lives here.
///
/// Every one of these is a draft the bridge holds: [DraftsModel.drafts] is read
/// from `GET …/working-drafts`, so there is no unsaved case for a caller to
/// handle.
@immutable
class DraftVersion {
  const DraftVersion({
    required this.id,
    required this.version,
    required this.title,
    required this.plan,
    required this.spec,
    required this.state,
    required this.updatedAt,
  });

  /// Reads one wire draft.
  factory DraftVersion.of(WorkingDraft draft) => DraftVersion(
    id: draft.id,
    version: draft.version,
    title: draft.content.title,
    plan: draft.content.plan,
    spec: draft.content.spec,
    state: draft.state,
    updatedAt: draft.updatedAt,
  );

  /// The draft's id: what the menu entry opens it by.
  final String id;

  /// The version the bridge last answered: the number this draft's next write
  /// must name.
  final int? version;
  final String title;
  final String plan;
  final String spec;
  final String state;

  /// When the bridge last wrote it, as the wire sends it.
  final String updatedAt;
}

/// One project's unfinished handoffs (F6 decision 10): the draft being edited,
/// the autosave that keeps it, and the conflict a save the bridge refused
/// raises.
///
/// A save names the version the editor last read, so a draft edited on two
/// devices is never overwritten silently: the bridge refuses the stale save
/// (409) and this model reads back the version that won. A draft deleted
/// elsewhere (404) is its own conflict, because the answer is a new draft
/// rather than a choice between two.
class DraftsModel extends ChangeNotifier {
  DraftsModel({
    required this.projectRoot,
    required Future<WorkingDraft> Function(WorkingDraftCreateRequest request)
    create,
    required Future<WorkingDraft> Function(
      String id,
      WorkingDraftSaveRequest request,
    )
    save,
    required Future<WorkingDraft> Function(String id) read,
    required Future<List<WorkingDraft>> Function(String projectRoot) list,
    required Future<void> Function(String id, WorkingDraftDeleteRequest request)
    remove,
    required Future<WorkingDraftConversion> Function(
      String id,
      WorkingDraftConvertRequest request,
    )
    convert,
    this.autosave = const Duration(seconds: 2),
  }) : _create = create,
       _save = save,
       _read = read,
       _list = list,
       _remove = remove,
       _convert = convert;

  /// The project whose drafts these are. A draft never moves between projects.
  final String projectRoot;

  /// How long after the last edit the autosave runs (F6 decision 10).
  final Duration autosave;

  final Future<WorkingDraft> Function(WorkingDraftCreateRequest request)
  _create;
  final Future<WorkingDraft> Function(
    String id,
    WorkingDraftSaveRequest request,
  )
  _save;
  final Future<WorkingDraft> Function(String id) _read;
  final Future<List<WorkingDraft>> Function(String projectRoot) _list;
  final Future<void> Function(String id, WorkingDraftDeleteRequest request)
  _remove;
  final Future<WorkingDraftConversion> Function(
    String id,
    WorkingDraftConvertRequest request,
  )
  _convert;

  WorkingDraft? _draft;
  DraftConflict _conflict = DraftConflict.none;
  WorkingDraft? _theirs;
  List<WorkingDraft> _drafts = const [];
  WorkingDraftContent? _pending;
  Timer? _timer;
  String? _failure;
  bool _saving = false;
  int _requests = 0;

  /// The write in flight, so a close or a conversion waits for the version the
  /// bridge is already taking instead of reading a state it has not answered.
  Future<void>? _inFlight;

  /// Bumped every time content is queued, and recorded when a write starts.
  /// A save that waited for a write asks whether anything was queued after it,
  /// which is not the same question as "is the text still unsaved": a write
  /// that *failed* leaves the text unsaved too, and sending it again would
  /// repeat a request the bridge has already refused.
  int _queuedGen = 0;
  int _writingGen = 0;

  /// Where the last conversion attempt stands, and the item it named.
  DraftConversion _conversion = DraftConversion.none;
  String? _itemID;

  /// The conversion request id minted for one draft version. A retry of the
  /// same version replays with it, so a lost answer finishes the one handoff
  /// instead of reserving a second.
  int? _conversionVersion;
  String? _conversionRequest;

  /// Whether the text on screen holds edits the bridge has not acknowledged.
  /// Distinct from `_pending`, which a save leaves in place as the content the
  /// next deliberate write would send.
  bool _unsaved = false;

  /// Whether the last write did not reach the bridge. A *list* read that fails
  /// sets `_failure` but not this: nothing was being written, so it is a
  /// different promise. A conflict read that fails does set it, because the
  /// refusal that raised the read already means the text on screen was not
  /// stored, and the version that won it could not be read.
  bool _writeFailed = false;

  /// The draft this editor holds, or null before one is created.
  WorkingDraft? get draft => _draft;

  /// The draft's id, when it has one.
  String? get draftID => _draft?.id;

  /// Whether the draft on screen is the bridge's.
  DraftConflict get conflict => _conflict;

  /// The version that won, when [conflict] is [DraftConflict.changedElsewhere]:
  /// what "take theirs" adopts and what "keep mine" saves over.
  WorkingDraft? get theirs => _theirs;

  /// The project's drafts that are still unfinished: one being edited, or one
  /// whose conversion the bridge has not finished. A converted draft is on the
  /// board as its item, so offering it again would offer work already done.
  /// Newest first, so the entry a person just saved is at the top.
  List<DraftVersion> get drafts {
    final open = [
      for (final draft in _drafts)
        if (draft.state == 'editing' || draft.state == 'converting') draft,
    ];
    open.sort((a, b) {
      // Read as instants, not as strings: Go writes RFC3339 with whatever
      // fractional precision the time carries, so "…:00Z" and "…:00.5Z"
      // compare the wrong way round lexicographically. Two drafts saved in the
      // same second would then come back in the wrong order.
      final left = DateTime.tryParse(b.updatedAt);
      final right = DateTime.tryParse(a.updatedAt);
      final byTime = left != null && right != null
          ? left.compareTo(right)
          : b.updatedAt.compareTo(a.updatedAt);
      return byTime != 0 ? byTime : a.id.compareTo(b.id);
    });
    return List.unmodifiable([
      for (final draft in open) DraftVersion.of(draft),
    ]);
  }

  /// The version this editor holds, or null before anything was saved.
  DraftVersion? get mine => _draft == null ? null : DraftVersion.of(_draft!);

  /// The version that won a stale save, or null.
  DraftVersion? get theirsVersion =>
      _theirs == null ? null : DraftVersion.of(_theirs!);

  /// Why the last save failed, in the bridge's words.
  String? get failure => _failure;

  /// Where the last conversion attempt stands.
  DraftConversion get conversion => _conversion;

  /// The item the draft became, once [conversion] is
  /// [DraftConversion.converted].
  String? get itemID => _itemID;

  /// What [conversion] means in words, or null when there is nothing to say.
  ///
  /// A refusal carries the bridge's reason, which the draft itself holds; an
  /// unknown outcome says only that it is unknown, because retrying or editing
  /// it on a guess is how a second item would be made.
  String? get conversionWords => switch (_conversion) {
    DraftConversion.none || DraftConversion.converted => null,
    DraftConversion.refused => _failure,
    DraftConversion.uncertain =>
      _unsaved
          ? 'The bridge has not said whether this became a work item, and the '
                'text typed since cannot be saved while it does: a converting '
                'draft takes no write, so that text is not part of the item.'
          : 'The bridge has not said whether this became a work item. Check '
                'again before changing it.',
  };

  /// Whether a save is in flight.
  bool get saving => _saving;

  /// Where the text on screen stands against the bridge.
  ///
  /// A conflict outranks everything, because no write may pass it; a draft the
  /// bridge no longer holds as `editing` is read only; and a write in flight is
  /// the newer fact than the failure a previous attempt left.
  DraftPersistence get persistence {
    if (_conflict != DraftConflict.none) return DraftPersistence.conflict;
    final draft = _draft;
    if (draft != null && draft.state != 'editing') {
      return DraftPersistence.readOnly;
    }
    if (_saving) return DraftPersistence.saving;
    if (_writeFailed) return DraftPersistence.failed;
    if (_unsaved) return DraftPersistence.localEdits;
    return draft == null ? DraftPersistence.localEdits : DraftPersistence.saved;
  }

  /// The short label a draft editor prints for [persistence]. Under a conflict
  /// it names which refusal stands, because the two answers differ.
  String get persistenceLabel => switch (persistence) {
    DraftPersistence.localEdits => 'Only in this editor',
    DraftPersistence.saving => 'Saving…',
    DraftPersistence.saved => 'Saved to the bridge',
    DraftPersistence.failed => 'Not saved',
    DraftPersistence.conflict =>
      _conflict == DraftConflict.deletedElsewhere
          ? 'Deleted elsewhere'
          : 'Changed elsewhere',
    DraftPersistence.readOnly => switch (_draft?.state) {
      'converting' => 'Converting, read only',
      'converted' => 'Converted, read only',
      'deleted' => 'Deleted, read only',
      _ => 'Read only',
    },
  };

  /// One sentence saying what [persistence] means in practice: whether another
  /// device can see the text, what has not reached the bridge, and that no
  /// reload is promised.
  String get persistenceConsequence => switch (persistence) {
    DraftPersistence.localEdits =>
      'The bridge has not taken the text on screen yet, so another device '
          'still sees the last version it saved, if any.',
    DraftPersistence.saving =>
      'The bridge is taking this version now, so another device sees it once '
          'the bridge answers.',
    DraftPersistence.saved =>
      'The bridge holds the text on screen, so another device that opens this '
          'draft sees it; nothing here promises to survive a reload.',
    DraftPersistence.failed =>
      'The last save did not reach the bridge, so this text exists only in '
          'this editor and nothing was sent again automatically.',
    DraftPersistence.conflict =>
      _conflict == DraftConflict.deletedElsewhere
          ? 'The draft was deleted elsewhere, so this work can be kept only as a '
                'new draft.'
          : 'Another device saved a newer version, so choose which one to keep '
                'before typing more.',
    DraftPersistence.readOnly => switch (_draft?.state) {
      'converting' =>
        'This draft is being converted into a work item, so its text is read '
            'only here.',
      'converted' =>
        'This draft became a work item, so its text is read only '
            'here.',
      'deleted' => 'This draft was deleted, so its text is read only here.',
      _ =>
        'This draft is no longer being edited, so its text is read only '
            'here.',
    },
  };

  /// Whether the draft on screen can be edited: a converted draft is read
  /// only, and a deleted one is not a draft at all.
  bool get editable =>
      _conflict != DraftConflict.deletedElsewhere &&
      (_draft == null || _draft!.state == 'editing');

  /// Whether the draft on screen can still be converted into a work item.
  ///
  /// A draft the bridge holds as `converted` has an item already, and a
  /// tombstone has nothing left to convert, so approving either sends nothing.
  /// A `converting` draft is convertible: that is the retry whose request id
  /// replays the reservation it already names, not a second conversion.
  bool get convertible =>
      _draft == null ||
      _draft!.state == 'editing' ||
      _draft!.state == 'converting';

  /// Reads the project's unfinished drafts.
  Future<void> load() async {
    try {
      _drafts = List.unmodifiable(await _list(projectRoot));
      _failure = null;
    } catch (error) {
      _failure = describeFailure(error);
    }
    notifyListeners();
  }

  /// Adopts [draft] as the one being edited, so a person reopens a draft
  /// rather than starting again.
  void adopt(WorkingDraft draft) {
    _draft = draft;
    _conflict = DraftConflict.none;
    _theirs = null;
    _unsaved = false;
    _writeFailed = false;
    _failure = null;
    _clearConversion();
    notifyListeners();
  }

  /// Queues a save [autosave] after the last edit (F6 decision 10): the timer
  /// restarts on every edit, so a person typing continuously is saved once.
  void scheduleSave(WorkingDraftContent content) {
    _pending = content;
    _unsaved = true;
    _queuedGen++;
    _timer?.cancel();
    if (!editable) return;
    _timer = Timer(autosave, () => unawaited(saveNow()));
  }

  /// Reads one draft's full state by id, which is what reopening a draft the
  /// menu listed does: the list carries the name and the time, and the sheet
  /// shows the version the bridge holds now.
  Future<WorkingDraft> read(String id) => _read(id);

  /// Saves the queued content now. Closing the sheet calls this, so a draft is
  /// never lost to a timer that had not fired.
  ///
  /// A write already in flight is awaited first: it is the version the bridge
  /// is taking, and a caller that read the state before it landed would act on
  /// a draft that does not exist yet.
  Future<void> saveNow() async {
    _timer?.cancel();
    final inFlight = _inFlight;
    if (inFlight != null) {
      final stored = _writingGen;
      await inFlight;
      // A write that failed is not retried here. The same content would go to
      // the bridge with the same stale version and be refused again, and the
      // conflict read it raises would run twice — once for the write that
      // failed and once for this. It is written when something resolves it:
      // the conflict bar's choice, or the next edit.
      if (_writeFailed) return;
      // The write that just landed took what was queued for it. Only text
      // queued after it still needs writing.
      if (_queuedGen == stored) return;
    }
    final content = _pending;
    // A draft the bridge no longer holds as `editing` — one it is converting,
    // or has converted — takes no write: saving it would move the version the
    // conversion was reserved against, which is how a retry stops replaying.
    if (content == null || _saving || !editable) return;
    await _saveContent(content);
  }

  /// Converts the draft this editor holds into one work item, and answers the
  /// item's id, or null when it did not convert.
  ///
  /// Anything queued is saved first: the bridge builds the item from the stored
  /// content, so converting unsaved text would create the version from before
  /// the last edit. A caller that has queued nothing and holds no draft has
  /// nothing to convert and answers null — [saveNow] writes what is queued, it
  /// does not invent content — which is why a review queues its own content
  /// before approving (see `HandoffModel._convertKeptDraft`). A conflict, or a
  /// save that did not reach the bridge, stops the conversion for the same
  /// reason: the draft on screen is not the draft the bridge holds, and
  /// freezing the wrong one is not something a person's approval can be read as
  /// approving.
  ///
  /// What happened is read from the draft's own state, never from an error
  /// code: `converting` is an outcome the bridge has not established,
  /// `editing` with an error is a refusal, and `converted` is done. Nothing is
  /// retried automatically.
  Future<String?> convert({String? settingsVersion}) async {
    // Whatever is queued is written before the conversion: a review that has
    // never been saved is saved (and so created) here, and a draft whose last
    // edit is still only on screen is not converted from before that edit.
    await saveNow();
    final draft = _draft;
    if (draft == null) return null;
    // A standing conflict, an edit that did not reach the bridge, or a draft
    // that is already an item: none of them is a handoff this approval can
    // freeze, so nothing is sent rather than a request the bridge would refuse.
    if (_conflict != DraftConflict.none || _writeFailed || !convertible) {
      return null;
    }
    // Text this draft takes no write for — typed while it was converting, or
    // over a converted one — is not on the bridge, so converting now would
    // freeze the version from before it and drop it when the sheet closes.
    // Nothing is sent, and the words say why: a form that cannot store an edit
    // must not silently discard it. The sheet's fields are locked whenever the
    // store refuses writes, so this is the store's own safeguard, not a path
    // a person reaches by approving.
    if (_unsaved) {
      _failure =
          'The text on screen has not reached the bridge, so it would not be '
          'part of the item. Nothing was sent.';
      notifyListeners();
      return null;
    }
    final request = WorkingDraftConvertRequest(
      requestID: _conversionRequestID(draft),
      expectedVersion: draft.version,
      settingsVersion: settingsVersion ?? '',
    );
    _conversion = DraftConversion.none;
    _itemID = null;
    _failure = null;
    _saving = true;
    notifyListeners();
    try {
      final answer = await _convert(draft.id, request);
      _draft = answer.draft;
      _itemID = _firstNonEmpty([answer.item?.id, answer.draft.factoryItemID]);
      _conversion = DraftConversion.converted;
      _unsaved = false;
      _writeFailed = false;
      return _itemID;
    } on BridgeFailure catch (failure) {
      await _readConversionOutcome(draft.id, failure.message);
      return null;
    } catch (error) {
      await _readConversionOutcome(draft.id, describeFailure(error));
      return null;
    } finally {
      _saving = false;
      notifyListeners();
    }
  }

  /// The conversion request id of one draft version. Minted once and reused, so
  /// a retry of the same version replays: a lost answer finishes the one
  /// handoff instead of reserving a second.
  ///
  /// A draft left `converting` is the same reviewed handoff already reserved —
  /// its version moved, but nothing new was reviewed — so it keeps the request
  /// that reserved it rather than naming a second one.
  String _conversionRequestID(WorkingDraft draft) {
    final replay =
        _conversionRequest != null &&
        (_conversionVersion == draft.version || draft.state == 'converting');
    if (replay) return _conversionRequest!;
    _conversionVersion = draft.version;
    _conversionRequest = _requestID();
    return _conversionRequest!;
  }

  /// Reads a draft back after a refused or lost conversion, which is where the
  /// outcome is stated: a refusal returns it to editing with a reason, an
  /// unestablished outcome leaves it converting, and a finished one is
  /// converted and names its item. A read that fails leaves the outcome
  /// unknown, which is what it is.
  Future<void> _readConversionOutcome(String id, String message) async {
    try {
      final draft = await _read(id);
      _draft = draft;
      switch (draft.state) {
        case 'converted':
          _conversion = DraftConversion.converted;
          _itemID = _nonEmpty(draft.factoryItemID);
          _failure = null;
        case 'converting':
          _conversion = DraftConversion.uncertain;
          _failure = message;
        case 'editing':
          _conversion = DraftConversion.refused;
          _failure = _nonEmpty(draft.error) ?? message;
        default:
          // A state this build does not describe — a tombstone, or a lifecycle
          // state added after it — says nothing about whether an item was made,
          // so it is not worded as a refusal carrying a reason it never gave.
          _conversion = DraftConversion.uncertain;
          _failure = message;
      }
    } catch (error) {
      _conversion = DraftConversion.uncertain;
      _failure = describeFailure(error);
    }
  }

  /// Clears what a conversion attempt left, so adopting or dropping a draft
  /// never carries the previous draft's outcome into the next one.
  void _clearConversion() {
    _conversion = DraftConversion.none;
    _itemID = null;
    _conversionVersion = null;
    _conversionRequest = null;
  }

  /// A value that says something, or null: the wire sends empty strings where
  /// nothing is known, and an empty item id names no item.
  static String? _nonEmpty(String? value) =>
      value == null || value.isEmpty ? null : value;

  /// The first value that says something, or null.
  static String? _firstNonEmpty(List<String?> values) {
    for (final value in values) {
      if (value != null && value.isNotEmpty) return value;
    }
    return null;
  }

  /// Keeps this editor's version, overwriting the one that won (F6 decision
  /// 10): the save names the winning version, so it is a deliberate overrule
  /// rather than a silent one.
  Future<void> keepMine() async {
    final content = _pending;
    final theirs = _theirs;
    if (content == null || theirs == null) return;
    await _saveContent(content, expectedVersion: theirs.version);
  }

  /// Takes the version that won: the form is replaced by it, and the local
  /// edits are dropped.
  Future<void> takeTheirs() async {
    final theirs = _theirs;
    if (theirs == null) return;
    _draft = theirs;
    _pending = theirs.content;
    _conflict = DraftConflict.none;
    _theirs = null;
    _unsaved = false;
    _writeFailed = false;
    _failure = null;
    _clearConversion();
    notifyListeners();
  }

  /// Keeps the local work as a new draft, after the one it was made from was
  /// deleted elsewhere.
  Future<void> saveAsNew() async {
    final content = _pending ?? _draft?.content;
    if (content == null) return;
    _conflict = DraftConflict.none;
    _theirs = null;
    _draft = null;
    _clearConversion();
    await _saveContent(content, create: true);
  }

  /// Drops the local work: the draft is left as the bridge has it.
  void discard() {
    _timer?.cancel();
    _pending = null;
    _conflict = DraftConflict.none;
    _theirs = null;
    _unsaved = false;
    _writeFailed = false;
    _clearConversion();
    notifyListeners();
  }

  /// Deletes the draft the editor holds, as a versioned write.
  Future<void> delete() async {
    final draft = _draft;
    if (draft == null) return;
    _timer?.cancel();
    final request = WorkingDraftDeleteRequest(
      requestID: _requestID(),
      expectedVersion: draft.version,
    );
    try {
      await _remove(draft.id, request);
      _draft = null;
      _pending = null;
      _conflict = DraftConflict.none;
      _theirs = null;
      _failure = null;
      _unsaved = false;
      _writeFailed = false;
      _clearConversion();
      await load();
    } catch (error) {
      // A refused delete leaves the bridge's draft — and its last saved text —
      // exactly as they were, so this is not an unsaved write: the text on
      // screen is still the bridge's.
      _failure = describeFailure(error);
      notifyListeners();
    }
  }

  /// Writes [content]: a create when there is no draft yet (or [create] is
  /// set), otherwise a versioned save. A refusal is read as the conflict it
  /// is, never as a generic failure.
  ///
  /// The write is recorded while it runs, so a caller that must act on the
  /// bridge's answer — closing the sheet, converting — waits for it rather
  /// than reading a draft that is still being created.
  Future<void> _saveContent(
    WorkingDraftContent content, {
    int? expectedVersion,
    bool create = false,
  }) async {
    // The generation this write stores, so a save that waited for it can tell
    // text queued afterwards from text it already tried to store.
    _writingGen = _queuedGen;
    final write = _writeContent(
      content,
      expectedVersion: expectedVersion,
      create: create,
    );
    _inFlight = write;
    try {
      await write;
    } finally {
      if (identical(_inFlight, write)) _inFlight = null;
    }
  }

  Future<void> _writeContent(
    WorkingDraftContent content, {
    int? expectedVersion,
    bool create = false,
  }) async {
    _saving = true;
    notifyListeners();
    try {
      final draft = _draft;
      if (create || draft == null) {
        _draft = await _create(
          WorkingDraftCreateRequest(
            projectRoot: projectRoot,
            requestID: _requestID(),
            content: content,
          ),
        );
      } else {
        _draft = await _save(
          draft.id,
          WorkingDraftSaveRequest(
            requestID: _requestID(),
            expectedVersion: expectedVersion ?? draft.version,
            content: content,
          ),
        );
      }
      _conflict = DraftConflict.none;
      _theirs = null;
      _failure = null;
      // Clear only what this write acknowledged. Edits made while the write was
      // in flight set `_pending` again, and those are still only here: saying
      // "saved" over them would claim another device sees text the bridge never
      // received.
      if (identical(_pending, content)) _unsaved = false;
      _writeFailed = false;
    } on BridgeFailure catch (failure) {
      switch (failure.status) {
        case 409:
          _writeFailed = false;
          await _readConflict();
        case 404:
          _conflict = DraftConflict.deletedElsewhere;
          _failure = null;
          _writeFailed = false;
        default:
          _failure = failure.message;
          _writeFailed = true;
      }
    } catch (error) {
      _failure = describeFailure(error);
      _writeFailed = true;
    }
    _saving = false;
    notifyListeners();
  }

  /// Reads the version that won a stale save, so both can be shown.
  Future<void> _readConflict() async {
    final draft = _draft;
    if (draft == null) return;
    try {
      _theirs = await _read(draft.id);
      _conflict = _theirs!.state == 'deleted'
          ? DraftConflict.deletedElsewhere
          : DraftConflict.changedElsewhere;
      _failure = null;
    } catch (error) {
      // A read that fails leaves the conflict unnamed rather than claiming
      // the draft is gone: the person can retry.
      _failure = describeFailure(error);
      _writeFailed = true;
    }
  }

  String _requestID() =>
      'app-draft-$projectRoot-${DateTime.now().microsecondsSinceEpoch}-'
      '${_requests++}';

  bool _disposed = false;

  @override
  void dispose() {
    _disposed = true;
    _timer?.cancel();
    super.dispose();
  }

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }
}
