import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'place.dart';

/// Which of the two views a transcript draws (design-system.md §5).
///
/// The enum's names are the saved values. A choice saved by an older Studio
/// (`outline`, `comfortable`) names no value here, so it opens as [reading].
enum Density {
  /// Reading (the default): each turn is its prompt, one line for the work and
  /// the answer.
  reading,

  /// Everything: every recorded operation and timing.
  full,
}

extension DensityWords on Density {
  /// The label the header control and the settings show for this level.
  String get words => switch (this) {
    Density.reading => 'Reading',
    Density.full => 'Everything',
  };

  /// What choosing this level shows, in one line.
  String get about => switch (this) {
    Density.reading => 'The answer first, with the work folded',
    Density.full => 'Every recorded operation and timing',
  };
}

/// Where one handoff assignment stands (contract `CoordinatorAssignment.state`).
///
/// The reserved `stopped` value is named so a later scope's assignments still
/// read as words rather than as an unknown state; nothing in this build writes it.
enum HandoffAssignmentState {
  dispatching,
  pending,
  running,
  linked,
  failed,
  expired,
  stopped,
}

/// One assignment of a handoff, as the thread that handed the work off draws it:
/// the project it went to, where it stands, the thread it can be opened at, and —
/// when it is blocked on a person — the ask it is waiting on.
@immutable
class HandoffAssignmentRow {
  const HandoffAssignmentRow({
    required this.id,
    required this.project,
    required this.state,
    this.instruction = '',
    this.threadTitle = '',
    this.thread,
    this.failure,
    this.reason,
    this.updatedAt,
    this.host = '',
    this.recovery,
  });

  /// The assignment's identity: what a scoped retry names.
  final String id;

  /// The target project's name, as the daemon named it. Empty when the daemon
  /// knows no name for it, and the row then falls back to its id.
  final String project;

  final HandoffAssignmentState state;

  /// What this project was asked to do. It is the ask a blocked worker is
  /// waiting on, which is why it is kept rather than dropped after dispatch.
  final String instruction;

  /// What the thread is called, when the daemon reported one.
  final String threadTitle;

  /// Where opening this assignment's thread goes, or null when there is no
  /// thread to open (a pending submission has none yet).
  final Place? thread;

  /// The machine-readable failure, when the state is failed.
  final String? failure;

  /// The daemon's sentence for a failure, an expiry or a link it could not make.
  final String? reason;

  /// When the daemon last changed this assignment: what a row's age counts from.
  final DateTime? updatedAt;

  /// The host that owns the target project and runs this work, when it is not
  /// the daemon serving the read. Empty says this host.
  final String host;

  /// What the row says about how current its evidence is, or null when it is
  /// current or the surface that built the row does not carry it.
  final String? recovery;

  /// Whether this row's work runs on another daemon than the one serving the
  /// read, which is what makes its host worth naming on the row.
  bool get remote => host.trim().isNotEmpty;

  /// Whether this assignment is waiting on a person: a submission nobody has
  /// confirmed yet.
  bool get blocked => state == HandoffAssignmentState.pending;

  /// Whether a scoped retry may be offered. Only work that never started is
  /// retried here: a running or linked thread keeps its own Stop.
  bool get retryable =>
      state == HandoffAssignmentState.failed ||
      state == HandoffAssignmentState.expired;

  /// Where it stands, in words (§8: say what happened). The reason the daemon
  /// gave follows a failure, so the row never says only "failed".
  String get stateWords => switch (state) {
    HandoffAssignmentState.dispatching => 'Starting',
    HandoffAssignmentState.pending => 'Waiting for you',
    HandoffAssignmentState.running => 'Running',
    HandoffAssignmentState.linked => 'Linked',
    HandoffAssignmentState.failed =>
      'Failed${(reason ?? '').trim().isEmpty ? '' : ': ${reason!.trim()}'}',
    HandoffAssignmentState.expired => 'Expired',
    // A stopped assignment carries why it stopped: a cancelled worker, a
    // withdrawn submission, work that had already been delivered and one that
    // never started are different outcomes, and the row names each as the one
    // it is.
    HandoffAssignmentState.stopped =>
      'Stopped${(reason ?? '').trim().isEmpty ? '' : ': ${reason!.trim()}'}',
  };

  /// What a row is called: the project, or its id when the daemon named none.
  String get name => project.trim().isEmpty ? id : project.trim();

  /// The first line of the ask, for a row or a control that must stay short.
  String get askLine {
    for (final line in instruction.split('\n')) {
      final text = line.trim();
      if (text.isNotEmpty) return text;
    }
    return '';
  }

  @override
  String toString() => 'HandoffAssignmentRow($id, ${state.name})';
}

/// One thread's handoff, as its transcript draws it: the coordinated task the
/// thread handed work to, the assignments each target resolved to, and the result
/// the daemon reported back.
///
/// It belongs to the thread rather than to a connection: a reload that reads the
/// same handoff redraws it, switching views keeps it, and a view whose read
/// failed says how old what it shows is instead of pretending it is current.
@immutable
class HandoffView {
  const HandoffView({
    required this.taskId,
    this.taskTitle = '',
    this.task,
    this.rows = const [],
    this.result,
    this.resultAt,
    this.observedAt,
    this.stale = false,
  });

  /// The durable task the thread is linked to.
  final String taskId;

  /// What the task is called.
  final String taskTitle;

  /// Where opening the coordinated task goes — Marshal's destination on the
  /// host that served it. Null when this build cannot link one.
  final Place? task;

  /// Each target the task dispatched to, in the daemon's order.
  final List<HandoffAssignmentRow> rows;

  /// What the daemon last reported back into this thread. It is display text,
  /// never markup.
  final String? result;

  /// When that result was delivered.
  final DateTime? resultAt;

  /// When this handoff was last read.
  final DateTime? observedAt;

  /// Whether the last read failed, so what this shows may be behind.
  final bool stale;

  /// Whether any assignment is waiting on a person.
  bool get blocked => rows.any((row) => row.blocked);

  /// Whether any assignment failed or lapsed, so a row offers a retry.
  bool get retryable => rows.any((row) => row.retryable);

  /// What a task with no title is called (the same words every other surface
  /// uses for an untitled task).
  String get name =>
      taskTitle.trim().isEmpty ? 'Marshal task' : taskTitle.trim();

  @override
  String toString() =>
      'HandoffView($taskId, ${rows.length} rows${stale ? ', stale' : ''})';
}

/// How far the bridge has answered for the thread's last send (remote Studio
/// F12, plan 3 task 3).
///
/// The distinctions are the point: an operator acts differently on a send the
/// bridge admitted, one it answered with a receipt it already held, and one
/// whose outcome nobody can prove. It is declared here, in the model, so a
/// screen reads it without reaching into `client/`.
enum SendStanding {
  /// Posted, and the bridge has not answered for it yet.
  sending,

  /// The bridge admitted the send: it is dispatching it, or has.
  accepted,

  /// The bridge answered with a receipt it already held, so nothing was sent
  /// twice.
  replayed,

  /// The runtime answered and declined: nothing was applied, and the text is
  /// the operator's to send again.
  refused,

  /// The bridge cannot prove what became of the send.
  unknown,

  /// One request ID was already used for different text.
  conflict,
}

extension SendStandingWords on SendStanding {
  /// Whether anything more will be heard about this send without a retry or a
  /// lookup.
  bool get settled =>
      this != SendStanding.sending && this != SendStanding.unknown;

  /// How the state reads to the operator, in one line.
  String get words => switch (this) {
    SendStanding.sending => 'Sending…',
    SendStanding.accepted => 'Sent',
    SendStanding.replayed => 'Already sent',
    SendStanding.refused => 'Not sent',
    SendStanding.unknown => 'Delivery unknown',
    SendStanding.conflict => 'Already sent as different text',
  };
}

/// The send a thread's draft was last posted as, while the bridge has not
/// settled it (remote Studio F12, plan 3 task 3).
///
/// It names the request ID and the text, and how the bridge last answered. It
/// keeps no receipt payload: the bridge holds a fingerprint, not the text, and
/// so does this.
@immutable
class PendingSend {
  const PendingSend({
    required this.requestID,
    required this.text,
    required this.steer,
    String? clearLine,
    this.links = const [],
    this.attachments = const [],
    this.standing = SendStanding.sending,
  }) : clearLine = clearLine ?? text;

  /// The ID the draft was posted under. A retry reuses it, which is what makes
  /// the retry resolve the send already made rather than making a second one.
  final String requestID;

  /// The text that was posted, so a retry sends the payload the ID was
  /// admitted with.
  final String text;

  /// The line the field was showing when this send went out, which is not
  /// always [text]: a typed prompt command sends its body while the field
  /// holds the `/name args` line that asked for it. It is what a later answer
  /// may clear, and is [text] when the two are the same.
  final String clearLine;

  /// Whether this was a steer: one ID may name a prompt and a steer, and
  /// neither receipt answers for the other.
  final bool steer;

  /// The files the text mentioned, so a retry sends them too. Empty for a
  /// steer, which carries text alone.
  final List<PromptLink> links;

  /// The text files the send carried, so a retry sends them too. Empty for a
  /// steer.
  final List<PromptFile> attachments;

  /// How the bridge last answered.
  final SendStanding standing;

  /// This send's whole request: its text, the files it mentioned and the text
  /// files it attached. A retry posts this, so the payload the ID was first
  /// admitted with is the payload the retry resolves.
  PromptRequest get request =>
      PromptRequest(text: text, links: links, attachments: attachments);

  /// This send as a later answer left it.
  PendingSend withStanding(SendStanding standing) => PendingSend(
    requestID: requestID,
    text: text,
    steer: steer,
    clearLine: clearLine,
    links: links,
    attachments: attachments,
    standing: standing,
  );

  @override
  String toString() =>
      'PendingSend($requestID, ${steer ? 'steer' : 'prompt'}, '
      '${standing.name})';
}

/// Where one thread's draft stands beside the daemon's copy of it (remote
/// Studio plan 3 task 2).
///
/// The distinction that matters is between a draft this device alone holds and
/// a draft the daemon holds too: only the second one is on the operator's other
/// devices, so only the second may be reported as shared.
enum DraftSharing {
  /// Nothing is shared: this device alone holds the text.
  local,

  /// The text is queued for the debounce, or a save is in flight.
  saving,

  /// The daemon holds exactly the text on screen.
  shared,

  /// The last save did not reach the daemon. The text is still here, and
  /// nothing was sent again behind the operator's back.
  failed,

  /// Another device saved a different text. Both are shown and the person
  /// chooses; nothing is overwritten until they do.
  conflict,
}

/// One thread's draft as the daemon holds it: the words, and the revision a
/// later save or clear is conditional on.
@immutable
class SharedDraft {
  const SharedDraft({required this.text, required this.revision});

  final String text;
  final int revision;

  @override
  String toString() => 'SharedDraft(r$revision, ${text.length} chars)';
}

/// A save the daemon refused because another device wrote first. It carries the
/// stored copy, which is what a screen shows beside the local text so the
/// person can choose between them.
class SharedDraftConflict implements Exception {
  const SharedDraftConflict(this.stored);

  /// What the daemon holds now.
  final SharedDraft stored;

  @override
  String toString() => 'SharedDraftConflict($stored)';
}

/// The routes one thread's draft is kept through.
///
/// They are functions rather than a client, so `model/` holds no socket and a
/// test drives every outcome — shared, failed, conflicting — with a closure
/// (model/README.md). The screen builds one from its `BridgeClient`
/// (`bridge_client.dart`'s operator routes).
class SharedDraftRoutes {
  const SharedDraftRoutes({
    required this.read,
    required this.save,
    required this.clear,
    this.debounce = const Duration(milliseconds: 600),
  });

  /// The daemon's copy of this thread's draft, or null when it holds none.
  final Future<SharedDraft?> Function() read;

  /// Save [text] conditionally on [expectedRevision]. It throws
  /// [SharedDraftConflict] when the daemon has moved on, and any other error
  /// when the save did not reach it.
  final Future<SharedDraft> Function(
    String text, {
    required int expectedRevision,
  })
  save;

  /// Record a tombstone conditionally on [expectedRevision]: the draft was
  /// sent, or thrown away.
  final Future<SharedDraft> Function({required int expectedRevision}) clear;

  /// How long typing settles before a save is attempted.
  final Duration debounce;

  /// The routes one thread's draft is kept through, over [client]'s operator
  /// routes (remote Studio plan 3 task 2).
  ///
  /// [workKind] and [workID] are the draft's identity: the kind of work and the
  /// thread's own id. The daemon is not named here — the bridge answers for
  /// itself, which is what keeps a draft on the host that serves the thread
  /// rather than on whichever host the browser happened to list first.
  ///
  /// A daemon older than this store answers the read with 404, and the routes
  /// then report "not shared" once: the text stays on the device exactly as it
  /// did before, and no save is attempted against a route that does not exist.
  factory SharedDraftRoutes.forThread(
    BridgeClient client, {
    required String workKind,
    required String workID,
    Duration debounce = const Duration(milliseconds: 600),
  }) {
    String? requestPrefix;
    var sequence = 0;
    String nextRequestID() {
      sequence++;
      return '${requestPrefix ??= DateTime.now().microsecondsSinceEpoch.toRadixString(16)}'
          '-$sequence';
    }

    SharedDraft fromWire(OperatorDraft draft) =>
        SharedDraft(text: draft.text, revision: draft.revision);

    return SharedDraftRoutes(
      debounce: debounce,
      read: () async {
        final state = await client.operatorState('');
        for (final draft in state.drafts) {
          if (draft.workKind != workKind || draft.workID != workID) continue;
          if (draft.deleted == true) {
            return SharedDraft(text: '', revision: draft.revision);
          }
          return fromWire(draft);
        }
        return null;
      },
      save: (text, {required expectedRevision}) async {
        try {
          final answer = await client.saveOperatorDraft(
            OperatorDraftSaveRequest(
              daemon: '',
              workKind: workKind,
              workID: workID,
              requestID: nextRequestID(),
              expectedRevision: expectedRevision,
              text: text,
            ),
          );
          return fromWire(answer.draft);
        } on BridgeFailure catch (failure) {
          if (failure.status != 409) rethrow;
          // The daemon holds a different text now. Reading it back is what lets
          // the screen show both and ask which to keep, rather than one of them
          // being written over unseen.
          final state = await client.operatorState('');
          for (final draft in state.drafts) {
            if (draft.workKind == workKind && draft.workID == workID) {
              throw SharedDraftConflict(fromWire(draft));
            }
          }
          rethrow;
        }
      },
      clear: ({required expectedRevision}) async {
        try {
          final answer = await client.deleteOperatorDraft(
            OperatorDraftDeleteRequest(
              daemon: '',
              workKind: workKind,
              workID: workID,
              requestID: nextRequestID(),
              expectedRevision: expectedRevision,
            ),
          );
          return fromWire(answer.draft);
        } on BridgeFailure catch (failure) {
          if (failure.status != 409) rethrow;
          final state = await client.operatorState('');
          for (final draft in state.drafts) {
            if (draft.workKind == workKind && draft.workID == workID) {
              throw SharedDraftConflict(fromWire(draft));
            }
          }
          rethrow;
        }
      },
    );
  }
}

/// Where the transcript's top edge sits on its rows (design.md D4).
///
/// It names the source node that holds the top edge and how far that node's
/// top sits below the viewport's top: negative once the node's top has
/// scrolled past. It is the reading place a relayout keeps — an activity
/// group opening, the dock resizing or a patch rewrapping a row all change
/// the heights above the node without changing what the person was reading.
@immutable
class TranscriptAnchor {
  const TranscriptAnchor(this.nodeId, this.offset);

  /// The source node at the top edge.
  final String nodeId;

  /// How far that node's top sits below the viewport's top.
  final double offset;

  @override
  bool operator ==(Object other) =>
      other is TranscriptAnchor &&
      other.nodeId == nodeId &&
      other.offset == offset;

  @override
  int get hashCode => Object.hash(nodeId, offset);

  @override
  String toString() => 'TranscriptAnchor($nodeId, ${offset.round()}px)';
}

/// What a previous or next browse key lands on (design.md D4): the person's
/// own words, a failure, an approval, a report, or a change to the files.
enum TranscriptLandmark {
  /// What the person sent: a user message.
  instruction,

  /// A failure: a failed call, a failed completion or a diagnostic.
  error,

  /// A call that carried an approval.
  approval,

  /// What the agent reported back: a final answer or a completion's report.
  report,

  /// A call that changed a file.
  fileChange,
}

/// Where the keyboard focus was in a thread, so Back returns it to the
/// control the person left (D3: Back restores selection, drafts, focus and
/// scroll).
enum ThreadFocus {
  /// The thread's own keyboard scope: browsing rows and shortcuts.
  thread,

  /// The composer's field: the person can keep typing where they left off.
  composer,
}

enum TranscriptLayout {
  /// Bubbles: a chat.
  conversation,

  /// Flat: a log.
  flat,
}

/// Whose transcript one is, which decides how it opens and where the person's
/// choice of layout is kept.
enum TranscriptKind {
  /// A conversation with a person: a discussion, a Marshal thread, Factory
  /// watch. It opens as Bubbles.
  chat,

  /// A coding session, or a subagent's work. It opens as Flat.
  coding,

  /// A factory worker's, which is always Flat.
  worker,
}

/// How far a message sent from here has got.
enum OutgoingState { sending, sent, queued, failed }

/// One message the person sent that the transcript does not hold yet.
class Outgoing {
  Outgoing({required this.text, required this.steer, required this.at});

  /// The words as they were sent.
  final String text;

  /// Whether it joins a running turn.
  final bool steer;

  final DateTime at;

  /// The line the field held when it was sent, where that is not [text].
  String line = '';

  /// Sends it once more, where the composer that sent it still can.
  Future<void> Function()? again;

  /// The whole request it was sent as, for a composer that takes it over.
  PromptRequest? request;

  /// The recorded send it was posted as, as the daemon last answered for it.
  PendingSend? pending;

  /// The ID it was admitted under, where the daemon records sends.
  String? requestID;

  OutgoingState state = OutgoingState.sending;

  /// Why it was not sent, when it [failed].
  String? why;

  /// Whether the transcript may still receive it: false once it was refused.
  bool mayArrive = true;

  /// The person's messages the transcript held before this one was sent, so
  /// that an equal earlier message is never taken for it.
  Set<String>? seen;

  /// Whether the transcript had not been read when it was sent.
  bool unread = false;

  bool get failed => state == OutgoingState.failed;
}

/// What one thread's screen remembers between rebuilds and between visits:
/// the density, where the browse cursor is, whether the view follows the live
/// end, which nodes the user folded, where the transcript was scrolled to,
/// where focus was, and the composer's draft.
///
/// It is per thread and holds no transcript: the tree comes from
/// [StackStore], and this holds only what the user chose. Nothing here is
/// derived from a node, so a patch that replaces a node leaves every choice
/// standing — which is why a fold survives the row being rewritten.
class ThreadViewState extends ChangeNotifier {
  ThreadViewState();

  TranscriptLayout? _transcriptLayout;

  /// The override for this open transcript, independent of reading density.
  TranscriptLayout? get transcriptLayout => _transcriptLayout;

  set transcriptLayout(TranscriptLayout? value) {
    if (_transcriptLayout == value) return;
    _transcriptLayout = value;
    notifyListeners();
  }

  Density _density = Density.reading;
  final _open = <String, bool>{};
  final _held = <String>{};
  String? _cursor;
  bool _following = true;
  String _draft = '';
  PendingSend? _pendingSend;
  final _folded = <String>{};
  final _expandedGroups = <String>{};
  HandoffView? _handoff;
  ThreadFocus _focusTarget = ThreadFocus.thread;
  double? _scrollOffset;
  TranscriptAnchor? _anchor;
  int _unseen = 0;
  bool _findOpen = false;
  String _findQuery = '';
  int _findIndex = 0;
  int _findMatches = 0;
  int _findStep = 0;
  bool _findOnMatch = false;
  TranscriptAnchor? _findAnchor;

  /// How much of each row to draw.
  Density get density => _density;

  /// Switches between the two views.
  void cycleDensity() {
    _density = _density == Density.reading ? Density.full : Density.reading;
    notifyListeners();
  }

  /// What the person chose for the disclosure [key] names (a turn's work, a
  /// step, a prompt's card), or null when they chose nothing and the
  /// disclosure's own default holds.
  bool? openChoice(String key) => _open[key];

  /// Opens or closes the disclosure [key] names.
  void setOpen(String key, bool value) {
    if (_open[key] == value) return;
    _open[key] = value;
    notifyListeners();
  }

  /// Opens [key] without notifying, for a transcript already rebuilding
  /// around a move to what is inside it.
  void revealOpen(String key) => _open[key] = true;

  /// Forgets the person's choice for [key], so its next opening starts from
  /// its own default. It notifies nobody: the transcript asks while it is
  /// already rebuilding.
  void forgetOpen(String key) => _open.remove(key);

  /// Whether the finished turn [turnId] keeps the layout it had while it ran,
  /// so that nothing the person is reading moves.
  bool held(String turnId) => _held.contains(turnId);

  /// Holds [turnId]'s running layout until [releaseHeld]. It notifies nobody:
  /// the transcript that asks is rebuilding already.
  void hold(String turnId) => _held.add(turnId);

  /// Lets every held turn fold: the person has left the thread.
  void releaseHeld() => _held.clear();

  /// Sets the density directly, for the settings screen.
  set density(Density value) {
    if (_density == value) return;
    _density = value;
    notifyListeners();
  }

  /// The node the browse cursor is on, or null before the user moves it.
  String? get cursor => _cursor;

  set cursor(String? value) {
    if (_cursor == value) return;
    _cursor = value;
    notifyListeners();
  }

  /// Whether the transcript stays at the live end. Scrolling up clears it and
  /// scrolling back to the end sets it again (decision 6).
  bool get following => _following;

  set following(bool value) {
    if (_following == value) return;
    _following = value;
    notifyListeners();
  }

  /// Where the keyboard was in this thread when the person left it. Only the
  /// thread's own keyboard scope and its composer's field are named: the
  /// other controls are rebuilt with the screen and cannot be found again by
  /// identity.
  ThreadFocus get focusTarget => _focusTarget;

  /// Remembers where focus was without notifying listeners: nothing is drawn
  /// from it, and it only matters when the thread's place is built again.
  void rememberFocus(ThreadFocus target) {
    _focusTarget = target;
  }

  /// Where the transcript was scrolled to when the person left it, or null
  /// before they scrolled. It is restored only while [following] is false:
  /// a person at the live end comes back to the live end.
  double? get scrollOffset => _scrollOffset;

  /// Remembers where the transcript is scrolled to without notifying
  /// listeners: every scroll tick would otherwise rebuild around it.
  void rememberScroll(double offset) {
    _scrollOffset = offset;
  }

  /// The row a long transcript is laid out from, kept with the scroll offset
  /// that is measured from it; null when it is laid out from the top.
  String? listOrigin;

  /// Where the transcript's top edge sits on its rows, or null before the
  /// transcript has read it. It is the reading place a relayout keeps, so an
  /// activity group opening, the dock resizing, a child switching or a patch
  /// arriving never moves what the person was reading (design.md D4).
  TranscriptAnchor? get anchor => _anchor;

  /// Remembers the transcript's reading place without notifying listeners:
  /// the anchor is corrected for a relayout, never a rebuild's reason.
  void rememberAnchor(TranscriptAnchor? anchor) {
    if (anchor == _anchor) return;
    _anchor = anchor;
  }

  /// How many events the transcript appended while the person was reading
  /// older content, each counted once (design.md D4). Jump to live and
  /// returning to the live end clear it.
  int get unseen => _unseen;

  /// Records the unseen count the transcript counted, telling the jump
  /// control and every listener about a change.
  void rememberUnseen(int count) {
    if (_unseen == count) return;
    _unseen = count;
    notifyListeners();
  }

  /// Clears the unseen count: jump to live, and returning to the live end.
  void clearUnseen() => rememberUnseen(0);

  /// Whether the transcript's find is open.
  bool get findOpen => _findOpen;

  /// The words the transcript's find looks for: empty until the person types
  /// one, and empty again once the find is cancelled.
  String get findQuery => _findQuery;

  /// The match the person is on, as its place among the matches from zero.
  /// A query that found fewer clamps it in [rememberFindMatches].
  int get findIndex => _findIndex;

  /// How many matches the transcript's find found, as it last counted them.
  /// Zero when the query matched nothing, and zero while nothing was
  /// searched.
  int get findMatches => _findMatches;

  /// Where the person was reading before the find opened, so cancelling the
  /// find puts them back where they were (design.md D4).
  TranscriptAnchor? get findAnchor => _findAnchor;

  /// Opens the transcript's find, remembering the reading place it opened
  /// at. An open find does nothing.
  void openFind() {
    if (_findOpen) return;
    _findOpen = true;
    _findAnchor = _anchor;
    notifyListeners();
  }

  /// Cancels the transcript's find and forgets its query and its match, so
  /// the next find starts afresh. The reading place goes back to the one
  /// [findAnchor] kept.
  void closeFind() {
    if (!_findOpen) return;
    _findOpen = false;
    _findQuery = '';
    _findIndex = 0;
    _findMatches = 0;
    _findOnMatch = false;
    notifyListeners();
  }

  set findQuery(String value) {
    if (_findQuery == value) return;
    _findQuery = value;
    _findIndex = 0;
    _findMatches = 0;
    _findOnMatch = false;
    notifyListeners();
  }

  /// Records how many matches the query found, without notifying: the
  /// transcript counts them while it rebuilds around them. A match the
  /// person was on stays, clamped to the matches there are.
  void rememberFindMatches(int count) {
    _findMatches = count;
    if (_findIndex < count) return;
    _findIndex = count <= 0 ? 0 : count - 1;
  }

  /// Moves to the next match, wrapping round: from the last match back to
  /// the first. A query that found nothing moves nothing.
  ///
  /// The first move of a new query lands on the match the count already names
  /// — "1 of N" — rather than skipping it: typing a query counts its matches
  /// and reveals none (design.md D4: searching never steals the scroll), so
  /// the person's first move in is the one that reveals that match.
  void nextMatch() {
    if (_findMatches <= 0) return;
    if (_findOnMatch) {
      _findIndex = (_findIndex + 1) % _findMatches;
    } else {
      _findOnMatch = true;
    }
    _findStep++;
    notifyListeners();
  }

  /// Moves to the previous match, wrapping round: from the first match back
  /// to the last. A query that found nothing moves nothing.
  ///
  /// The first move of a new query lands on the last match — the one before
  /// the first — as a previous key from the first match does.
  void previousMatch() {
    if (_findMatches <= 0) return;
    if (_findOnMatch) {
      _findIndex = (_findIndex - 1 + _findMatches) % _findMatches;
    } else {
      _findOnMatch = true;
      _findIndex = _findMatches - 1;
    }
    _findStep++;
    notifyListeners();
  }

  /// How many times the person moved to a match: a new value is a move, so a
  /// query with one match is revealed again when the person asks again even
  /// though the match's place did not change.
  int get findStep => _findStep;

  /// The composer's text for this thread: kept across rebuilds, and across a
  /// reconnect, because it belongs to the thread rather than to a connection.
  String get draft => _draft;

  set draft(String value) {
    if (_draft == value) return;
    _draft = value;
    _draftRevision++;
    // Typing is what a debounced save follows; a draft this device set
    // programmatically (an adopted shared text, a clear after a send) is
    // handled by the callers that know what it means.
    _scheduleSave();
    _notifyComposer();
  }

  /// Moves with every change to [draft].
  int get draftRevision => _draftRevision;
  int _draftRevision = 0;

  /// The revision of a draft that is on its way, or null.
  int? _sendingRevision;

  /// What the field shows: nothing while the draft is on its way, so a send
  /// empties it at once. The draft itself is kept until the send is answered.
  String get fieldText => _sendingRevision == _draftRevision ? '' : _draft;

  /// Takes the draft out of the field while it is sent.
  void holdDraft() {
    _sendingRevision = _draftRevision;
    _notifyComposer();
  }

  /// Puts whatever the draft still holds back in the field.
  void releaseDraft() {
    if (_sendingRevision == null) return;
    _sendingRevision = null;
    _notifyComposer();
  }

  /// Moves with every change a transcript has to draw, and never with typing.
  int get readingRevision => _readingRevision;
  int _readingRevision = 0;

  @override
  void notifyListeners() {
    _readingRevision++;
    super.notifyListeners();
  }

  void _notifyComposer() => super.notifyListeners();

  /// The messages sent from here that the transcript does not hold yet, in
  /// the order they were sent.
  List<Outgoing> get outgoing => _outgoing;
  List<Outgoing> _outgoing = const [];

  void addOutgoing(Outgoing message) {
    _outgoing = [
      // Sent again: the earlier failure has been answered.
      for (final earlier in _outgoing)
        if (!(earlier.failed && earlier.text == message.text)) earlier,
      message,
    ];
    notifyListeners();
  }

  void removeOutgoing(Outgoing message) {
    _outgoing = [
      for (final other in _outgoing)
        if (!identical(other, message)) other,
    ];
    notifyListeners();
  }

  /// Tells the screens that an [Outgoing] changed.
  void outgoingChanged() => notifyListeners();

  /// How many transcripts are drawing [outgoing] now: a failure said under
  /// its message is not said again under the field.
  int outgoingDrawn = 0;

  /// Drops the messages the transcript now holds, while it is being drawn.
  void outgoingArrived(Set<Outgoing> arrived) {
    _outgoing = [
      for (final message in _outgoing)
        if (!arrived.contains(message)) message,
    ];
  }

  /// The send this thread's draft was last posted as, while the bridge has not
  /// settled it (remote Studio F12, plan 3 task 3).
  ///
  /// It is kept beside the draft — not with the connection — because it has to
  /// outlive one: a reconnect that finds a pending send asks the bridge what
  /// became of it instead of letting the operator send the text again. It
  /// holds the request ID and the text, never a receipt's payload.
  PendingSend? get pendingSend => _pendingSend;

  set pendingSend(PendingSend? value) {
    if (identical(_pendingSend, value)) return;
    _pendingSend = value;
    notifyListeners();
  }

  /// Whether the user folded [nodeId]'s children away. A node the agent marks
  /// foldable starts expanded; only an explicit choice is remembered.
  bool folded(String nodeId) => _folded.contains(nodeId);

  /// The handoff this thread is the source of, or null when it handed nothing
  /// off (agent-first Studio, task 7).
  ///
  /// It belongs to the thread, as the draft does: reading it again replaces it,
  /// and switching to another view and back keeps what the thread last knew.
  HandoffView? get handoff => _handoff;

  set handoff(HandoffView? value) {
    if (_handoff == value) return;
    _handoff = value;
    notifyListeners();
  }

  /// Folds or unfolds [nodeId], remembering the choice for the rest of the
  /// session.
  void toggleFold(String nodeId) {
    if (!_folded.remove(nodeId)) _folded.add(nodeId);
    notifyListeners();
  }

  /// Whether the activity group starting at [firstId] is expanded. Groups
  /// start collapsed, so activity defaults to collapsible groups.
  bool groupExpanded(String firstId) => _expandedGroups.contains(firstId);

  /// Expands or collapses the group starting at [firstId], remembering the
  /// choice across refreshes and mode changes.
  void toggleGroup(String firstId) {
    if (!_expandedGroups.remove(firstId)) _expandedGroups.add(firstId);
    notifyListeners();
  }

  /// Expands the group starting at [firstId] without collapsing it. An
  /// already expanded group changes nothing.
  ///
  /// A transcript search that lands on a node inside a collapsed group calls
  /// this; the thread has no search path of its own yet, so no UI calls it
  /// today and the group expands as the search lands.
  void expandGroup(String firstId) {
    if (!_expandedGroups.add(firstId)) return;
    notifyListeners();
  }

  /// Expands the group starting at [firstId] without notifying listeners,
  /// for a transcript already rebuilding around a cursor move or mode change.
  /// Answers whether the group was collapsed before.
  bool revealGroup(String firstId) => _expandedGroups.add(firstId);

  // ---------------------------------------------------------------------
  // The daemon's copy of this thread's draft (remote Studio plan 3 task 2).
  //
  // The text lives here either way; what changes is whether the daemon holds a
  // copy the operator's other devices can open. Saving is debounced, a failed
  // save keeps the local text and says so, and a save the daemon refused
  // because another device wrote first becomes a conflict the person settles —
  // never a silent overwrite in either direction.

  SharedDraftRoutes? _sharedRoutes;
  SharedDraft? _shared;
  SharedDraft? _conflict;
  DraftSharing _sharing = DraftSharing.local;
  Timer? _saveTimer;
  bool _draftDirty = false;
  bool _saving = false;
  bool _closed = false;

  /// Where the draft on screen stands beside the daemon's copy.
  DraftSharing get sharing => _sharing;

  /// The daemon's copy of this draft, as this device last read or wrote it.
  SharedDraft? get sharedDraft => _shared;

  /// The daemon's copy when another device wrote first: the text to show
  /// beside the local one, so the person chooses between two visible versions.
  SharedDraft? get draftConflict => _conflict;

  /// Whether this thread's draft is kept on the daemon at all.
  bool get draftIsShared => _sharedRoutes != null;

  /// Starts keeping this thread's draft on the daemon.
  ///
  /// [secretField] is a draft whose value must never be replayed anywhere — a
  /// password box, a token. It is refused here rather than stored, so wiring
  /// one of those to this model by mistake cannot start a copy of it on the
  /// daemon; the text stays local exactly as it was before.
  Future<void> shareDraft(
    SharedDraftRoutes routes, {
    bool secretField = false,
  }) async {
    if (secretField) {
      _sharedRoutes = null;
      _sharing = DraftSharing.local;
      notifyListeners();
      return;
    }
    _sharedRoutes = routes;
    await _readShared();
  }

  /// Reads the daemon's copy once, which is what opening a thread on a second
  /// device does.
  ///
  /// A daemon that holds no draft adopts whatever is on screen: an existing
  /// local value is imported only when there is nothing shared to import it
  /// against, so a stale local draft never replaces a newer shared one.
  Future<void> _readShared() async {
    final routes = _sharedRoutes;
    if (routes == null) return;
    final SharedDraft? stored;
    try {
      stored = await routes.read();
    } catch (_) {
      // A read that failed leaves the text exactly as it is: unreachable is not
      // the same as empty, and reporting the local text as shared would tell
      // the operator their other device has it. What is on screen is unsaved by
      // definition — the read never proved otherwise — so it stays dirty and a
      // later flush, once the daemon answers again, writes it.
      if (_closed) return;
      _draftDirty = _draft.isNotEmpty;
      _sharing = DraftSharing.failed;
      notifyListeners();
      return;
    }
    if (_closed) return;
    if (stored == null || stored.text.isEmpty) {
      // Nothing shared yet: what is on screen becomes the shared draft, which
      // is the import of an existing local value.
      if (_draft.isNotEmpty) {
        await _saveNow();
        return;
      }
      _shared = stored;
      _sharing = DraftSharing.local;
      notifyListeners();
      return;
    }
    _shared = stored;
    if (_draft.isEmpty) {
      _draft = stored.text;
      _draftDirty = false;
      _sharing = DraftSharing.shared;
      notifyListeners();
      return;
    }
    if (_draft == stored.text) {
      _sharing = DraftSharing.shared;
      notifyListeners();
      return;
    }
    // Both sides have text and they differ: the person chooses, and until they
    // do nothing is written over either copy.
    _conflict = stored;
    _sharing = DraftSharing.conflict;
    notifyListeners();
  }

  /// Saves what is on screen after typing settles.
  ///
  /// The delay is [SharedDraftRoutes.debounce], so a save follows a pause in
  /// typing rather than every keystroke.
  void _scheduleSave() {
    final routes = _sharedRoutes;
    if (routes == null) return;
    _draftDirty = true;
    _saveTimer?.cancel();
    _saveTimer = Timer(routes.debounce, () => unawaited(_saveNow()));
  }

  /// Saves now rather than when the debounce expires: what leaving a thread
  /// does, so a draft typed and immediately navigated away from is kept.
  Future<void> flushDraft() async {
    _saveTimer?.cancel();
    _saveTimer = null;
    if (!_draftDirty) return;
    await _saveNow();
  }

  Future<void> _saveNow() async {
    final routes = _sharedRoutes;
    if (routes == null || _saving) return;
    final text = _draft;
    _saving = true;
    _sharing = DraftSharing.saving;
    _draftDirty = false;
    notifyListeners();
    try {
      final saved = await routes.save(
        text,
        expectedRevision: _shared?.revision ?? 0,
      );
      if (_closed) return;
      _shared = saved;
      _conflict = null;
      // Text typed while the save was in flight is still this device's to
      // send: the draft is shared up to what the daemon holds.
      _sharing = _draft == saved.text
          ? DraftSharing.shared
          : DraftSharing.local;
      if (_draft != saved.text) _draftDirty = true;
    } on SharedDraftConflict catch (refused) {
      if (_closed) return;
      // Another device wrote first. Both texts stay visible and nothing is
      // overwritten until the person says which one wins.
      _conflict = refused.stored;
      _draftDirty = false;
      _sharing = DraftSharing.conflict;
    } catch (_) {
      if (_closed) return;
      // The save did not reach the daemon. The local text stays, and it is not
      // reported as shared: another device does not have it.
      _draftDirty = true;
      _sharing = DraftSharing.failed;
    } finally {
      _saving = false;
    }
    if (_closed) return;
    notifyListeners();
  }

  /// Settles a conflict by keeping this device's text, which is written over the
  /// daemon's copy at the revision it holds now.
  Future<void> keepLocalDraft() async {
    final stored = _conflict;
    if (stored == null) return;
    final routes = _sharedRoutes;
    if (routes == null) return;
    _shared = stored;
    _conflict = null;
    _draftDirty = true;
    await _saveNow();
  }

  /// Settles a conflict by taking the daemon's text: what another device typed
  /// becomes this one's draft.
  void useSharedDraft() {
    final stored = _conflict;
    if (stored == null) return;
    _shared = stored;
    _conflict = null;
    _draft = stored.text;
    _draftDirty = false;
    _sharing = DraftSharing.shared;
    notifyListeners();
  }

  /// Clears the daemon's copy after the draft was sent, naming the revision
  /// this device actually read.
  ///
  /// A clear the daemon refuses means another device typed since, and that text
  /// is newer than the send: it is adopted rather than dropped, so clearing a
  /// sent draft never deletes words someone else had not sent yet.
  Future<void> clearSharedDraft() async {
    final routes = _sharedRoutes;
    if (routes == null) return;
    _saveTimer?.cancel();
    _saveTimer = null;
    _draftDirty = false;
    final revision = _shared?.revision ?? 0;
    try {
      final cleared = await routes.clear(expectedRevision: revision);
      if (_closed) return;
      _shared = cleared;
      _conflict = null;
      _sharing = DraftSharing.local;
    } on SharedDraftConflict catch (refused) {
      if (_closed) return;
      _shared = refused.stored;
      _draft = refused.stored.text;
      _sharing = DraftSharing.shared;
    } catch (_) {
      if (_closed) return;
      _sharing = DraftSharing.failed;
    }
    if (_closed) return;
    notifyListeners();
  }

  @override
  void dispose() {
    _saveTimer?.cancel();
    _saveTimer = null;
    // Leaving a thread is a navigation, so what is still dirty is written now
    // rather than when the debounce would have expired: a draft typed and
    // immediately navigated away from is exactly the one that must not be
    // lost. The request is already in flight when the view is released, and
    // the closed flag only stops a late answer notifying a disposed listener.
    if (_draftDirty && _sharedRoutes != null) unawaited(_saveNow());
    _closed = true;
    super.dispose();
  }
}
