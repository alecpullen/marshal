import 'dart:async';

import 'package:flutter/services.dart';

import '../../model/child_thread_model.dart';
import '../../model/fleet_store.dart' show FleetStore, describeFailure;
import '../../model/hooks_model.dart';
import '../../model/inbox_model.dart' as asks_model;
import '../../model/inspector_state.dart';
import '../../model/place.dart';
import '../../model/pulls_model.dart';
import '../../model/recall_model.dart';
import '../../model/selection.dart';
import '../../model/session_overview.dart';
import '../../model/stack_store.dart';
import '../../model/transcript_reading.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../../model/transcript_activity.dart';
import '../inspector/inspector.dart';
import '../inspector/session_overview.dart';
import '../inbox/answerable_ask.dart';
import '../kit/kit.dart';
import '../pulls/pull_facts.dart';
import '../recall/recall_panel.dart';
import '../scope/studio_scope.dart';
import 'child_panel.dart';
import 'hooks_pane.dart';
import 'reconnecting_line.dart';
import 'review_head.dart';
import 'session_progress.dart';
import 'thread_composer.dart';
import 'thread_header.dart';
import 'transcript.dart';

/// One browse key: what it does, and the words its tooltip uses.
@immutable
class ThreadKey {
  const ThreadKey(this.key, this.action, this.description);

  /// The key as the spec writes it: `Esc`, `j`, `Enter`, `⌘N`.
  final String key;

  /// What it does, in one word for the action it invokes.
  final String action;

  /// What a tooltip says about it. One map, so a tooltip and the behaviour
  /// cannot disagree.
  final String description;
}

/// Every key the thread screen answers (spec decision 7), in one place. The
/// screen reads it to bind its keys; anything that explains a key reads the
/// same entry.
const threadKeys = <ThreadKey>[
  ThreadKey('Esc', 'browse', 'Leave the cursor where it is'),
  ThreadKey('j', 'down', 'Next row'),
  ThreadKey('k', 'up', 'Previous row'),
  ThreadKey('J', 'downTen', 'Ten rows down'),
  ThreadKey('K', 'upTen', 'Ten rows up'),
  ThreadKey('g', 'first', 'First row'),
  ThreadKey('G', 'last', 'Last row'),
  ThreadKey('Enter', 'view', 'Switch between Reading and Everything'),
  ThreadKey('z', 'fold', 'Fold or unfold the cursor row'),
  ThreadKey('y', 'copy', 'Copy the cursor row'),
  ThreadKey('⌘C', 'copySelection', 'Copy the selection'),
  ThreadKey('⌘A', 'selectAll', 'Select every row'),
  ThreadKey('i', 'inspector', 'Show or close the inspector'),
  ThreadKey('⌘\\', 'inspectorWidth', 'The inspector: docked, expanded, closed'),
  ThreadKey('⌘N', 'newWork', 'Start a new agent'),
  ThreadKey('⌘F', 'find', 'Find in the transcript'),
  ThreadKey('n', 'nextMatch', 'Next match'),
  ThreadKey('N', 'previousMatch', 'Previous match'),
  ThreadKey('[', 'previousLandmark', 'Previous landmark'),
  ThreadKey(']', 'nextLandmark', 'Next landmark'),
];

/// What [key] says about itself, for a tooltip.
String threadKeyTip(String key) {
  for (final entry in threadKeys) {
    if (entry.key == key) return '${entry.description}  ·  ${entry.key}';
  }
  return key;
}

/// The thread's newest final answer — the last thing the agent said it had
/// done — or null while it has said nothing.
///
/// It is what a planning thread is handed off from: the plan begins as this
/// text, and an answer that arrives later is offered rather than taken
/// (external agents plan 5, task 5).
String? finalAnswerOf(StackStore store) {
  String? answer;
  void visit(String id) {
    final node = store.node(id);
    if (node == null) return;
    final text = node.message?.content ?? '';
    if (node.kind == 'final' && text.trim().isNotEmpty) answer = text;
    for (final child in node.children ?? const <String>[]) {
      visit(child);
    }
  }

  for (final root in store.roots) {
    visit(root);
  }
  return answer;
}

/// A thread (design-system.md §5, spec decisions 3–10): its header, its live
/// transcript, and the field that drives it.
///
/// It is an embeddable widget: it takes the thread's store and view state and
/// draws them, so F6 can put it beside an inspector and a test can pump it
/// with fixture data. It never fetches; the store does.
///
/// **Integration point for child context.** Only a parent's conversation is
/// shown today: the host always hands this screen the parent's [store]
/// (`StackStore(subagentId: 0)`), and [asks] are the parent's asks. When the
/// worker-subagent plan lands, the child's context belongs here: the
/// breadcrumb naming the child its conversation is, and the back action to
/// its parent, go above the transcript in `_thread`'s column, under the
/// [ThreadHeader]; that plan's shared child views and steering replace the
/// drill-in the shell has now. Until then this screen draws no child status,
/// no breadcrumb value and no back or steer control, because no adapter it
/// talks to offers one — reporting an unsupported operation as done is worse
/// than not offering it.
class ThreadScreen extends StatefulWidget {
  const ThreadScreen({
    super.key,
    required this.thread,
    required this.store,
    required this.view,
    this.hooks,
    this.branch,
    this.environment,
    this.composer,
    this.inspector,
    this.inspectorBody,
    this.state,
    this.onOpenNode,
    this.onShare,
    this.recall,
    this.onStop,
    this.onNewWork,
    this.onNewWorkFromKeys,
    this.emptyMessage,
    this.onCopyRow,
    this.selection,
    this.asks = const [],
    this.onAnswer,
    this.now,
    this.pull,
    this.pullActions,
    this.onMerge,
    this.onSendBack,
    this.onOpenHandoff,
    this.onOpenAssignment,
    this.onRetryAssignment,
    this.onHandToFactory,
    this.onDelete,
    this.onHold,
    this.held = false,
    this.holdBy = '',
    this.child,
    this.parentTitle,
    this.onBack,
    this.onOpenSubagent,
    this.onOpenWorkItem,
    this.side,
    this.onCloseSubagent,
  });

  /// The thread this screen is showing.
  final model.ThreadRef thread;

  /// The session's tree.
  final StackStore store;

  /// The user's choices for this thread.
  final ThreadViewState view;

  /// The agent's hook management model, when its host offers one. Null leaves
  /// the header without Hooks and the transcript without hook actions.
  final HooksModel? hooks;

  /// The branch the thread works on, when the fleet reports one.
  final String? branch;

  /// The environment it runs in, when the fleet reports one.
  final String? environment;

  /// The composer, in Task 6. Null draws the transcript alone.
  final Widget? composer;

  /// The inspector beside the transcript (F4). Null draws the transcript
  /// alone; the tab set comes from the thread's kind.
  final InspectorState? inspector;

  /// What each inspector tab draws. Null draws the frame's placeholder: a
  /// tab whose screen a later task brings says so (§7).
  final Widget Function(InspectorTab tab)? inspectorBody;

  /// The transcript's data state, when it is not ready (§7).
  final StateKind? state;

  /// Opens a node's detail.
  final void Function(String nodeId)? onOpenNode;

  /// Shares a read-only status link; null until F7.
  final VoidCallback? onShare;

  /// What the Recall panel asks the bridge for, bound to this session
  /// (ML-05). Null leaves the thread without the Recall action.
  final RecallSource? recall;

  /// Stops the thread.
  final VoidCallback? onStop;

  /// Opens the new-work dialog: what this thread's empty transcript and
  /// outline ask for. A New button always opens it, because a tap does not
  /// take the keyboard from a composer (`kit/Press`).
  final VoidCallback? onNewWork;

  /// What an empty transcript says when the thread is not one a person starts,
  /// a factory worker's: the words alone, with no action.
  final String? emptyMessage;

  /// What this thread's own `⌘N` asks for. The shell guards it against a
  /// composer that holds the keyboard (F9 decision 6), so it is a separate
  /// call from [onNewWork]. Null falls back to [onNewWork], which is what a
  /// caller that supplies only one of them meant.
  final VoidCallback? onNewWorkFromKeys;

  /// Copies the cursor row (`y`). The free selection copies with `⌘C`, which
  /// this screen owns so one instance serves both.
  final void Function(String nodeId)? onCopyRow;

  /// The text selection across the transcript. Null gives the screen its own,
  /// which it disposes with itself.
  final TranscriptSelection? selection;

  /// The asks waiting in this thread; each is pinned at its step.
  final List<asks_model.Ask> asks;

  /// Answers an ask where it is pinned.
  final AnswerAsk? onAnswer;

  /// What a waiting time is measured against.
  final DateTime? now;

  /// The pull request this thread shipped, when it shipped one: a ready one
  /// opens with the review head (F5 decision 13), a failing one with its card.
  final PullView? pull;

  /// The failing card's actions, built by the host that holds the model: one
  /// click dispatches a worker, so the card cannot build them itself.
  final PrActions? pullActions;

  /// Merges the pull request. The host confirms first, naming it and its base.
  final VoidCallback? onMerge;

  /// Steers this thread's own agent with what the person says. Null when the
  /// agent has ended, and the button then says so instead of doing nothing.
  final VoidCallback? onSendBack;

  /// Opens the coordinated task this thread handed work to (agent-first Studio,
  /// task 7). Null leaves the handoff's link out.
  final void Function(Place place)? onOpenHandoff;

  /// Opens one handoff assignment's thread. Null leaves the row without a link.
  final void Function(Place place)? onOpenAssignment;

  /// Retries one failed assignment, by its identity; the future finishing is
  /// what the retry control shows as pending. Null leaves the failure a fact
  /// rather than an action.
  final Future<void> Function(String assignmentId)? onRetryAssignment;

  /// Hands this planning thread's plan to the factory (external agents plan 5,
  /// task 7). Null on a host with no factory, which the header's control says
  /// rather than hiding.
  final VoidCallback? onHandToFactory;

  /// Deletes this conversation, with its history, after the confirmation
  /// (agent control, decision 5). Null on a screen whose host offers no way to
  /// delete one.
  final Future<void> Function()? onDelete;

  /// Sets the person's hold on this thread — `on: true` to hold it, `false` to
  /// resume it — after the header chose which (agent control, decision 6).
  ///
  /// It is awaited so a refusal is shown as the bridge's words under the
  /// header, in the same place a failed delete says why: an agent without
  /// session/hold answers "This agent cannot be held." rather than the person
  /// seeing nothing. Null hides the action.
  final Future<void> Function(bool on)? onHold;

  /// Whether the bridge is holding this thread now.
  final bool held;

  /// Who holds it: `person`, `terminal`, `person,terminal`, or empty when
  /// nobody does. The thread says so under its header.
  final String holdBy;

  /// The subagent this screen is showing instead of the parent's conversation
  /// (agent control, decision 1). Null is the parent's own thread.
  ///
  /// With one, the header names the same thread it always did, and the band
  /// under it carries the breadcrumb, the back action and the state. The
  /// parent's asks are drawn in the parent's conversation, never here.
  final ChildThreadModel? child;

  /// What the breadcrumb names the parent: the thread's own title.
  final String? parentTitle;

  /// Returns to the conversation that started the child — the parent's place,
  /// not the row itself (agent control, decision 1 as amended). Null leaves the
  /// band without a back control.
  final VoidCallback? onBack;

  /// Opens the subagent a row started. Null leaves the row without the
  /// affordance.
  /// Opens the work item a factory worker's card links to, by its host and
  /// id. Null leaves the card without the link.
  final void Function(String host, String itemID)? onOpenWorkItem;

  final void Function(int subagentId)? onOpenSubagent;

  /// The child open beside this conversation (D3): its own plan, messages and
  /// controls in the column the inspector otherwise has. Null leaves the
  /// conversation the whole window, as it was before a child was opened.
  ///
  /// It is the host's panel, built from one selected child's own store, so
  /// this screen never holds a second transcript or a child's transport.
  final Widget? side;

  /// Closes the child beside the conversation: Escape closes the nearest
  /// layer, and this is the layer it closes while one is open (D3). Null
  /// leaves Escape to the browse cursor alone.
  final VoidCallback? onCloseSubagent;

  @override
  State<ThreadScreen> createState() => _ThreadScreenState();
}

class _ThreadScreenState extends State<ThreadScreen> {
  final _focus = FocusNode(debugLabel: 'thread');
  late final TranscriptSelection _selection =
      widget.selection ?? TranscriptSelection(textOf: widget.store.plainText);

  /// The bridge's words for a delete that failed, shown under the header
  /// (agent control, decision 5), or null.
  String? _deleteFailure;

  /// The bridge's words for a hold that failed, shown in the same place
  /// (agent control, decision 6), or null.
  String? _holdFailure;

  /// Whether the inspector sheet is open below the medium breakpoint: the
  /// compact strip keeps its plan but leaves the running count to the panel.
  bool _sheetOpen = false;

  /// The inspector sheet's own route, while it is open (D3): a child opened
  /// from the roster closes this sheet's route itself rather than the topmost
  /// one, which is the child's own sheet by the time a pop would run.
  ModalRoute<void>? _inspectorRoute;

  /// Whether the Hooks pane stands in place of the transcript.
  bool _hooksOpen = false;

  HooksModel? _hooksListening;
  int _hooksReviewSeen = 0;
  StackStore? _storeListening;
  String _hookStackSignature = '';

  int get _hooksReviewCount => widget.hooks?.reviewCount ?? 0;

  void _hooksMoved() {
    if (!mounted) return;
    final hooks = widget.hooks;
    if (hooks != null) _flushHookRefresh(hooks);
    final request = hooks?.openRequest;
    final count = _hooksReviewCount;
    if (request == null && count == _hooksReviewSeen) return;
    _hooksReviewSeen = count;
    setState(() {
      // A transcript management link asks for the pane: open it on the list
      // or on the hook it names (the pane consumes the request itself).
      if (request != null) _hooksOpen = true;
    });
    if (request != null) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) _noteBlockedTurn();
      });
    }
  }

  /// Tells the hooks model which blocked turn the thread's transcript holds,
  /// so opening the pane reads its blocked completion (list replies never
  /// carry one). The newest blocked turn is the one the person can act on.
  void _noteBlockedTurn() {
    final hooks = widget.hooks;
    if (hooks == null) return;
    String? turn;
    for (final root in widget.store.roots.reversed) {
      final blocked = widget.store.node(root)?.blockedCompletion;
      final id = (blocked?.turnID ?? '').trim();
      if (blocked != null && id.isNotEmpty) {
        turn = id;
        break;
      }
    }
    hooks.noteBlockedTurn(turn);
  }

  /// A signature of the hook findings the transcript currently holds, so a
  /// new turn's evidence or block asks the host for a fresh list and review
  /// count without re-reading on every unrelated store update.
  String _storeHookSignature() {
    final parts = <String>[];
    for (final root in widget.store.roots) {
      final node = widget.store.node(root);
      if (node == null) continue;
      final blocked = node.blockedCompletion;
      parts.add(
        '${node.id}:${node.hookEvidence != null ? 1 : 0}:'
        '${(node.hookActivity ?? const <HookActivity>[]).length}:'
        '${blocked?.turnID ?? ''}:${blocked?.cause ?? ''}',
      );
    }
    return parts.join('|');
  }

  void _storeMoved() {
    if (!mounted) return;
    final hooks = widget.hooks;
    _noteBlockedTurn();
    if (hooks == null) return;
    _flushHookRefresh(hooks);
  }

  /// Issues the list read a changed transcript asks for. The signature is
  /// recorded only when the read is actually issued, so a change landing
  /// while another action is in flight is retried once the model is idle
  /// (`_hooksMoved` calls this again when busy clears).
  void _flushHookRefresh(HooksModel hooks) {
    final signature = _storeHookSignature();
    if (signature == _hookStackSignature) return;
    if (hooks.listing == null || hooks.busy) return;
    _hookStackSignature = signature;
    unawaited(hooks.list());
  }

  void _bindStore() {
    final store = widget.store;
    if (identical(store, _storeListening)) return;
    _storeListening?.removeListener(_storeMoved);
    _storeListening = store;
    _storeListening?.addListener(_storeMoved);
    _hookStackSignature = _storeHookSignature();
  }

  void _toggleHooks() {
    final opening = !_hooksOpen;
    if (opening) {
      _noteBlockedTurn();
      final hooks = widget.hooks;
      // Opening the pane refreshes the list, so changed definitions and
      // pending approvals are current when it appears.
      if (hooks != null && hooks.listing != null && !hooks.busy) {
        _hookStackSignature = _storeHookSignature();
        unawaited(hooks.list());
      }
    }
    setState(() => _hooksOpen = opening);
  }

  void _bindHooks() {
    final hooks = widget.hooks;
    if (identical(hooks, _hooksListening)) return;
    _hooksListening?.removeListener(_hooksMoved);
    _hooksListening = hooks;
    _hooksListening?.addListener(_hooksMoved);
  }

  @override
  void initState() {
    super.initState();
    _bindHooks();
    _bindStore();
    final hooks = widget.hooks;
    if (hooks != null && hooks.listing == null && !hooks.busy) {
      unawaited(hooks.list());
    }
    _normalizeInspector();
    // The place's screen owns the keyboard (F9 decision 6). The shell's
    // shortcut anchor autofocuses too, and a scope grants focus to the first
    // autofocus it registered, so ask for it once this screen is mounted —
    // unless something below is already being typed in, which keeps it. A
    // composer whose field the person was typing in restores itself after
    // this callback, so the field wins the keyboard back.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final focused = FocusManager.instance.primaryFocus?.context;
      if (focused != null &&
          focused.findAncestorWidgetOfExactType<EditableText>() != null) {
        return;
      }
      _focus.requestFocus();
    });
  }

  /// Keeps the inspector on a tab this thread kind has (D1): a work item
  /// opens on Changes, every other kind on Overview, while an explicit tab,
  /// pin, selection and width are kept.
  void _normalizeInspector() {
    widget.inspector?.normalizeFor(widget.thread.kind);
  }

  @override
  void didUpdateWidget(ThreadScreen oldWidget) {
    super.didUpdateWidget(oldWidget);
    _bindHooks();
    _bindStore();
    if (oldWidget.thread.id != widget.thread.id ||
        oldWidget.thread.host != widget.thread.host) {
      // A different thread shows its transcript, not the previous one's pane.
      _hooksOpen = false;
    }
    if (oldWidget.hooks != widget.hooks) {
      // A swapped model's review count is not the previous agent's.
      _hooksReviewSeen = 0;
      if (widget.hooks == null) _hooksOpen = false;
    }
    if (oldWidget.hooks != widget.hooks &&
        widget.hooks != null &&
        widget.hooks!.listing == null &&
        !widget.hooks!.busy) {
      unawaited(widget.hooks!.list());
    }
    if (!identical(oldWidget.inspector, widget.inspector) ||
        oldWidget.thread.kind != widget.thread.kind) {
      widget.inspector?.normalizeFor(widget.thread.kind, notify: false);
    }
  }

  /// The navigator this screen sits on, saved while the context is active so
  /// dispose can close the Recall sheet without an ancestor lookup.
  NavigatorState? _navigator;

  /// The fleet's liveness: the status line says the agent is reconnecting
  /// when this thread's host stops answering.
  FleetStore? _fleet;

  /// The liveness last read, so a fleet delta that does not move this
  /// thread's host does not rebuild the screen.
  bool? _hostConnectedLast;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _navigator = Navigator.maybeOf(context);
    final fleet = StudioScope.maybeOf(context)?.fleet.store;
    if (!identical(fleet, _fleet)) {
      _fleet?.removeListener(_hostsMoved);
      _fleet = fleet;
      _fleet?.addListener(_hostsMoved);
      _hostConnectedLast = _hostConnected;
    }
  }

  void _hostsMoved() {
    if (!mounted) return;
    final connected = _hostConnected;
    if (connected == _hostConnectedLast) return;
    _hostConnectedLast = connected;
    setState(() {});
  }

  /// Whether this thread's host answers now.
  ///
  /// A host the Studio has not listed yet, or is still finding (connecting),
  /// counts as answering: nothing has said it is away. A screen built without
  /// the Studio's scope (a bare widget in a test) reads the session store's
  /// opening state, so a saved conversation still opening says it is
  /// reconnecting.
  bool get _hostConnected {
    final fleet = _fleet;
    if (fleet == null) return !widget.store.connecting;
    return fleet.hostAnswers(widget.thread.host);
  }

  @override
  void dispose() {
    _hooksListening?.removeListener(_hooksMoved);
    _storeListening?.removeListener(_storeMoved);
    _fleet?.removeListener(_hostsMoved);
    // The Recall sheet closes with the thread: quoting only ever wrote the
    // unsent draft, so nothing is left behind to land anywhere else.
    if (_recallOpen) _navigator?.pop();
    _focus.dispose();
    if (widget.selection == null) _selection.dispose();
    super.dispose();
  }

  /// The active session's Recall action (ML-05): opens the Recall panel as a
  /// sheet for this session. The sheet keeps its own view state (query,
  /// results, inspection, selection) while the thread reconnects to the same
  /// session; quote writes only the unsent draft, through [ThreadViewState].
  bool _recallOpen = false;

  void _openRecall(RecallSource source) {
    _recallOpen = true;
    unawaited(
      showRecallSheet(
        context,
        source: source,
        draft: () => widget.view.draft,
        onQuote: (text) => widget.view.draft = text,
        openSessionID: widget.store.sessionId,
        now: widget.now,
      ).whenComplete(() => _recallOpen = false),
    );
  }

  Widget _recallAction(RecallSource source) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        0,
        Layout.pageSide,
        Space.s8,
      ),
      child: Row(
        children: [
          Expanded(
            child: Text(
              "Search this project's recent and archived history.",
              style: e.small.tint(e.muted),
            ),
          ),
          const SizedBox(width: Space.s12),
          Btn('Search history', onTap: () => _openRecall(source)),
        ],
      ),
    );
  }

  List<TranscriptRow> get _rows => flattenRows(widget.store, widget.view);

  /// The activity group holding [nodeId], or null when none does.
  ActivityGroup? _groupAt(String nodeId) {
    final groups = projectActivity(widget.store, _order);
    for (final group in groups) {
      if (group.ids.contains(nodeId)) return group;
    }
    return null;
  }

  /// The node ids the list draws, in order: what a selection is expressed in.
  List<String> get _order =>
      _selection.drawn ?? [for (final row in _rows) row.id];

  /// The cursor's position in the row list, or null when nothing is cursored.
  int? get _cursorIndex {
    final cursor = widget.view.cursor;
    if (cursor == null) return null;
    final index = _rows.indexWhere((row) => row.id == cursor);
    return index < 0 ? null : index;
  }

  void _moveCursor(int delta) {
    final rows = _rows;
    if (rows.isEmpty) return;
    final current = _cursorIndex;
    final next = current == null
        ? (delta > 0 ? 0 : rows.length - 1)
        : (current + delta).clamp(0, rows.length - 1);
    widget.view.cursor = rows[next].id;
  }

  KeyEventResult _onKey(FocusNode node, KeyEvent event) {
    if (event is KeyUpEvent) return KeyEventResult.ignored;
    final key = event.logicalKey;
    final shift = HardwareKeyboard.instance.isShiftPressed;
    final meta = HardwareKeyboard.instance.isMetaPressed;
    final control = HardwareKeyboard.instance.isControlPressed;

    if ((meta || control) && key == LogicalKeyboardKey.keyN) {
      // The key path, not the button path: the shell guards this one against
      // a composer that holds the keyboard.
      final newWork = widget.onNewWorkFromKeys ?? widget.onNewWork;
      // A screen built with no dialog to open — a worker transcript is one —
      // leaves `⌘N` to the shell, whose own guard still opens it. Swallowing
      // the key here would make it dead rather than handled elsewhere.
      if (newWork == null) return KeyEventResult.ignored;
      newWork();
      return KeyEventResult.handled;
    }
    if ((meta || control) && key == LogicalKeyboardKey.keyC) {
      final text = _selection.copy(widget.store, _order);
      if (text.isNotEmpty) {
        unawaited(Clipboard.setData(ClipboardData(text: text)));
      }
      return KeyEventResult.handled;
    }
    if ((meta || control) && key == LogicalKeyboardKey.keyA) {
      _selection.selectAll(_order);
      return KeyEventResult.handled;
    }
    if ((meta || control) && key == LogicalKeyboardKey.backslash) {
      widget.inspector?.cycleWidth();
      return KeyEventResult.handled;
    }
    if ((meta || control) && key == LogicalKeyboardKey.keyF) {
      // The find opens at the place the person is reading, and reads the
      // source nodes' text rather than the drawn rows, so folded content
      // is searched too (design.md D4).
      widget.view.openFind();
      return KeyEventResult.handled;
    }
    // A field that has the keyboard keeps its own keys: typing `n`, `[` or
    // `j` into the composer or the find is text, never a browse key. The
    // shell names the same field for its own keys; Escape stays the
    // screen's, so it closes the nearest layer a field belongs to.
    if (!meta && !control && key != LogicalKeyboardKey.escape && _editingText) {
      return KeyEventResult.ignored;
    }
    if (!meta && !control && key == LogicalKeyboardKey.keyN) {
      if (shift) {
        widget.view.previousMatch();
      } else {
        widget.view.nextMatch();
      }
      return KeyEventResult.handled;
    }
    if (!meta &&
        !control &&
        (key == LogicalKeyboardKey.bracketLeft ||
            key == LogicalKeyboardKey.bracketRight)) {
      _stepLandmark(key == LogicalKeyboardKey.bracketLeft ? -1 : 1);
      return KeyEventResult.handled;
    }
    if (!meta && !control && key == LogicalKeyboardKey.keyI) {
      final inspector = widget.inspector;
      if (inspector != null) {
        inspector.setWidth(
          inspector.width == InspectorWidth.collapsed
              ? InspectorWidth.docked
              : InspectorWidth.collapsed,
        );
        return KeyEventResult.handled;
      }
    }
    if (key == LogicalKeyboardKey.escape) {
      // Escape closes the nearest layer: the child open beside the parent
      // first (D3), then the transcript's find — which puts the reading
      // place back where it was — and then it leaves browse mode, where
      // the cursor stays and the next `j` or `k` starts again from there.
      if (widget.side != null && widget.onCloseSubagent != null) {
        widget.onCloseSubagent!();
        return KeyEventResult.handled;
      }
      if (widget.view.findOpen) {
        widget.view.closeFind();
        return KeyEventResult.handled;
      }
      widget.view.cursor = null;
      return KeyEventResult.handled;
    }
    if (!meta && !control && key == LogicalKeyboardKey.keyJ) {
      _moveCursor(shift ? 10 : 1);
      return KeyEventResult.handled;
    }
    if (!meta && !control && key == LogicalKeyboardKey.keyK) {
      _moveCursor(shift ? -10 : -1);
      return KeyEventResult.handled;
    }
    if (!meta && !control && key == LogicalKeyboardKey.keyG) {
      final rows = _rows;
      if (rows.isNotEmpty) {
        widget.view.cursor = shift ? rows.last.id : rows.first.id;
      }
      return KeyEventResult.handled;
    }
    if (!meta &&
        !control &&
        (key == LogicalKeyboardKey.enter ||
            key == LogicalKeyboardKey.numpadEnter)) {
      // A focused control takes Enter itself — a button, or a plan step the
      // keyboard opens — and leaves the screen's density key alone.
      if (_controlTakesEnter) return KeyEventResult.ignored;
      widget.view.cycleDensity();
      return KeyEventResult.handled;
    }
    if (!meta && !control && key == LogicalKeyboardKey.keyZ) {
      final cursor = widget.view.cursor;
      if (cursor != null) {
        final group = _groupAt(cursor);
        if (group != null &&
            group.kind != ActivityKind.diagnostics &&
            (group.isGrouped || group.count > 1)) {
          widget.view.toggleGroup(group.firstId);
        } else {
          widget.view.toggleFold(cursor);
        }
      }
      return KeyEventResult.handled;
    }
    if (!meta && !control && key == LogicalKeyboardKey.keyY) {
      final cursor = widget.view.cursor;
      if (cursor != null) widget.onCopyRow?.call(cursor);
      return KeyEventResult.handled;
    }
    return KeyEventResult.ignored;
  }

  @override
  Widget build(BuildContext context) {
    final state = widget.state;
    final inspector = widget.inspector;
    Widget content(BuildContext context) =>
        state == null ? _thread(context) : _stateOnly(context, state);
    return Focus(
      focusNode: _focus,
      autofocus: true,
      // The screen's own keyboard scope is the default focus target. A
      // composer's field records itself when it takes the keyboard, and an
      // ancestor that becomes focused with its descendant must not overwrite
      // that choice (D3: Back restores focus).
      onFocusChange: (hasFocus) {
        if (hasFocus && FocusManager.instance.primaryFocus == _focus) {
          widget.view.rememberFocus(ThreadFocus.thread);
        }
      },
      onKeyEvent: _onKey,
      child: inspector == null
          ? content(context)
          : AnimatedBuilder(
              animation: inspector,
              builder: (context, _) => content(context),
            ),
    );
  }

  Widget _thread(BuildContext context, {bool loading = false}) {
    final store = widget.store;
    // When the wide dock is collapsed the running count and a path to the
    // subagents list move into the header (D3): the panel that carries
    // them is not visible.
    final inspector = widget.inspector;
    final collapsed =
        inspector != null &&
        inspector.width == InspectorWidth.collapsed &&
        MediaQuery.sizeOf(context).width >= Layout.medium;
    final runningCount =
        collapsed && _inspectorTabs.contains(InspectorTab.overview)
        ? SessionOverview.fromStack(
            store,
            thread: widget.thread,
            historical: widget.thread.closed && store.opener == null,
          ).runningCount
        : null;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        AnimatedBuilder(
          animation: widget.view,
          builder: (context, _) => ThreadHeader(
            thread: widget.thread,
            branch: widget.branch,
            environment: widget.environment,
            runningCount: runningCount,
            onShowSubagents: runningCount == null ? null : _showSubagents,
            density: widget.view.density,
            onDensityChanged: (level) => widget.view.density = level,
            onShare: widget.onShare,
            onHooks: widget.hooks == null ? null : _toggleHooks,
            hooksReviewCount: _hooksReviewCount,
            onStop: widget.onStop,
            // A live child can be cancelled from the same menu (agent
            // control, decision 2): after the acknowledgement it is
            // stopping, and the item is gone because there is nothing left
            // to cancel.
            onCancelSubagent: widget.child == null || !widget.child!.canSteer
                ? null
                : () => unawaited(widget.child!.requestCancel()),
            // Only a planning thread hands a plan off, and the header draws
            // no control for any other (external agents plan 5, task 7).
            onHandToFactory: widget.onHandToFactory,
            handToFactoryWhy: _handToFactoryWhy,
            // Deleting is for an idle conversation (agent control, decision
            // 5): while a turn runs the item says what to do first.
            onHold: widget.onHold == null
                ? null
                : () => unawaited(_toggleHold()),
            // Resume is the person's own hold to release: a terminal's is
            // not this control's to resume (agent control, decision 6).
            held: _personHolds,
            onDelete: widget.onDelete == null
                ? null
                : () => unawaited(_deleteConversation()),
            deleteWhy: _turnRunning ? 'Stop the turn first' : null,
            // Below the medium breakpoint the inspector is a sheet, opened
            // here (decision 3).
            onInspect: _inspectorBelowBreakpoint ? _openInspector : null,
          ),
        ),
        if (widget.recall != null) _recallAction(widget.recall!),
        if (widget.held) _heldLine(),
        if (_holdFailure != null) _failureLine(_holdFailure!),
        if (_deleteFailure != null) _failureLine(_deleteFailure!),
        const Hairline(),
        if (widget.child != null) _childBand(widget.child!),
        Expanded(
          child: _hooksOpen && widget.hooks != null
              ? HooksPane(model: widget.hooks!)
              : _body(context, store, loading: loading),
        ),
      ],
    );
  }

  /// What stands in place of the conversation when its transcript cannot be
  /// read: null while the first read is still running or the transcript is
  /// ready.
  Widget? _refusal(StackStore store) {
    // A transcript that is already held stays: a failed open or a session
    // closed while idle is said in the line above the message box, not over
    // the messages (spec F3).
    if (store.roots.isNotEmpty &&
        (store.status == StackStatus.error ||
            store.status == StackStatus.gone)) {
      return null;
    }
    final Widget? message = switch (store.status) {
      StackStatus.loading || StackStatus.ready => null,
      StackStatus.unsupported => StateMessage.unavailable(
        host: widget.thread.host,
      ),
      StackStatus.error => StateMessage.error(
        // The bridge's own words when it refused for a reason it named — a
        // session's owner, say — and the screen's sentence when it did not
        // (P7 decision 7).
        message: store.failure ?? 'The transcript could not be read.',
        retry: StateAction('Try again', onTap: store.refresh),
      ),
      StackStatus.gone => StateMessage.error(
        message: 'This agent was closed while idle.',
        retry: StateAction('Reopen', onTap: store.reopen),
      ),
    };
    if (message == null) return null;
    return Padding(
      padding: const EdgeInsets.all(Layout.pageSide),
      child: Align(alignment: Alignment.topLeft, child: message),
    );
  }

  /// The band under the header of a child's own screen (agent control,
  /// decision 1): Back, the breadcrumb naming the parent and the child, and
  /// where the child stands. It is drawn from the child's model, which reads
  /// the parent's tree, so a completion that arrives changes the words here.
  Widget _childBand(ChildThreadModel child) {
    final e = Ember.of(context);
    final parent = widget.parentTitle ?? widget.thread.title;
    return AnimatedBuilder(
      animation: child,
      builder: (context, _) {
        final notice = child.notice;
        return Padding(
          padding: const EdgeInsets.fromLTRB(
            Layout.pageSide,
            Space.s8,
            Space.s12,
            Space.s8,
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  if (widget.onBack != null) ...[
                    IconBtn(
                      Glyphs.back,
                      tooltip: 'Back to the agent that started this subagent',
                      onTap: widget.onBack,
                    ),
                    const SizedBox(width: Space.s8),
                  ],
                  Expanded(
                    child: CutText(
                      '$parent  ›  ${child.label}',
                      style: e.small.tint(e.muted),
                      maxLines: 1,
                    ),
                  ),
                  const SizedBox(width: Space.s8),
                  Text(child.stateWords, style: e.small),
                ],
              ),
              if (notice != null)
                Padding(
                  padding: const EdgeInsets.only(top: Space.s4),
                  child: Text(notice, style: e.small.tint(e.muted)),
                ),
            ],
          ),
        );
      },
    );
  }

  /// Every tab this thread kind has. The set is the kind's, declared by
  /// `tabsForThread` (F4 decision 2, F6 decision 6), so this screen and the
  /// model cannot disagree about which tabs a kind has.
  List<InspectorTab> get _inspectorTabs => tabsForThread(widget.thread.kind);

  /// Why the plan cannot be handed off yet, in the header's own words, or null
  /// when it can be.
  ///
  /// The reasons are the thread's, in the order the plan states them: a turn
  /// is in flight, the agent is parked on a person, it has written no final
  /// answer, or the host has no factory. A thread that is not planning has
  /// none of them, because it has no control at all.
  String? get _handToFactoryWhy {
    if (!widget.thread.planning) return null;
    switch (widget.thread.status) {
      case model.ThreadStatus.running:
        return 'The agent is still writing';
      case model.ThreadStatus.needsYou:
        return 'Answer the agent first';
      case model.ThreadStatus.ready:
      case model.ThreadStatus.failed:
      case model.ThreadStatus.idle:
        break;
    }
    if (finalAnswerOf(widget.store) == null) {
      return 'The agent has not written a plan yet';
    }
    if (widget.onHandToFactory == null) return 'This host has no factory';
    return null;
  }

  /// Whether a text field has the keyboard, so that a key the screen would
  /// otherwise act on belongs to the field instead (the shell's own guard
  /// names the same field).
  ///
  /// A text field keeps its own keys. In this Flutter the field's focus node
  /// is attached by a Focus widget inside EditableText, so the field is an
  /// ancestor of the focused context rather than that context's own widget.
  bool get _editingText {
    final focused = FocusManager.instance.primaryFocus?.context;
    return focused != null &&
        focused.findAncestorWidgetOfExactType<EditableText>() != null;
  }

  /// Whether this thread is a stored or parked transcript: a closed session
  /// this screen cannot reopen.
  ///
  /// A session closed while idle is not historical: a store with an opener
  /// reopens it before it follows it (P7 decision 5), so its own stack is
  /// read live and its plan and children are not claims about old work. A
  /// thread with no opener has nothing to reopen, so its closed row is the
  /// stored evidence D5 keeps read-only — historical mode, never standing
  /// in for work running now.
  bool get _historical => widget.thread.closed && widget.store.opener == null;

  /// Whether the focused control takes Enter itself — a button or a plan
  /// step pressed with the keyboard — so the screen's density key leaves it
  /// alone.
  bool get _controlTakesEnter {
    final focused = FocusManager.instance.primaryFocus?.context;
    final control = focused
        ?.findAncestorWidgetOfExactType<FocusableActionDetector>();
    return control?.actions?.containsKey(ActivateIntent) ?? false;
  }

  /// Whether the inspector is a sheet below the medium breakpoint.
  bool get _inspectorBelowBreakpoint =>
      widget.inspector != null &&
      _inspectorTabs.isNotEmpty &&
      MediaQuery.sizeOf(context).width < Layout.medium;

  /// The transcript, or its outline beside an expanded inspector, with the
  /// inspector at the right (decision 3).
  Widget _body(BuildContext context, StackStore store, {bool loading = false}) {
    // A child opened beside the parent takes the right column (D3): the
    // conversation stays central and the child's own plan, messages and
    // controls are next to it. Below the medium width there is no column,
    // so the host gives the child the sheet it opens instead.
    final side = widget.side;
    if (side != null && MediaQuery.sizeOf(context).width >= Layout.medium) {
      return Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Expanded(child: _conversation(store, loading: loading)),
          const Hairline.vertical(),
          SizedBox(width: Layout.inspector, child: side),
        ],
      );
    }
    final inspector = widget.inspector;
    if (inspector == null || _inspectorTabs.isEmpty) {
      return _conversation(store, loading: loading);
    }
    if (MediaQuery.sizeOf(context).width < Layout.medium) {
      return _conversation(store, loading: loading);
    }
    final expanded = inspector.width == InspectorWidth.expanded;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // Expanded takes the window and narrows the conversation to step
        // headlines; docked keeps the conversation and gives the inspector
        // its column.
        if (expanded)
          SizedBox(
            width: Layout.inspector,
            child: _outline(
              context,
              store,
              loading: loading,
              refusal: _refusal(store),
            ),
          )
        else
          Expanded(child: _conversation(store, loading: loading)),
        const Hairline.vertical(),
        if (expanded)
          Expanded(child: _panel(context))
        else
          SizedBox(
            width: inspector.width == InspectorWidth.collapsed
                ? Sizes.row
                : Layout.inspector,
            child: _panel(context),
          ),
      ],
    );
  }

  /// The pull request this thread shipped, above its conversation (F5
  /// decision 13): the review head when it is ready, the failing card when it
  /// failed. It scrolls within its own band, so a long report never eats the
  /// conversation.
  ///
  /// [maxHeight] is what the body has to spare: [Layout.inspector] on a window,
  /// less than that on a phone held sideways, where the band, the composer and
  /// the transcript share 296 points and a head at its full cap would overflow
  /// the column (native apps 3, task 2).
  Widget _pullHeader({required double maxHeight}) {
    final pull = widget.pull;
    if (pull == null) return const SizedBox.shrink();
    final Widget head;
    switch (pull.group) {
      case PullGroup.ready:
        head = ReviewHead(
          pull: pull,
          now: widget.now ?? DateTime.now(),
          onReviewChanges: _reviewChanges,
          onMerge: widget.onMerge,
          onOpenOnForge: widget.pullActions?.openOnForge,
          onSendBack: widget.onSendBack,
        );
      case PullGroup.failing:
        head = PrCard(
          pull: pullFactsOf(pull, now: widget.now ?? DateTime.now()),
          actions: widget.pullActions ?? const PrActions(),
        );
      case PullGroup.beingFixed:
      case PullGroup.inProgress:
      case PullGroup.unavailable:
        // Nothing to review and nothing to fix: the card is the Pull requests
        // place's, and a thread that opens with one would say nothing new.
        return const SizedBox.shrink();
    }
    // Centred and capped at the reading column, as the transcript's rows and
    // the composer are: the head is as wide as the conversation under it. The
    // page's side padding stays outside that cap, and the band's height cap
    // stays outside both.
    return ConstrainedBox(
      constraints: BoxConstraints(
        maxHeight: maxHeight.clamp(0.0, Layout.inspector),
      ),
      child: SingleChildScrollView(
        padding: const EdgeInsets.fromLTRB(
          Layout.pageSide,
          Space.s12,
          Layout.pageSide,
          0,
        ),
        child: Align(
          alignment: Alignment.topCenter,
          heightFactor: 1,
          child: ConstrainedBox(
            constraints: const BoxConstraints(maxWidth: Layout.reading),
            child: head,
          ),
        ),
      ),
    );
  }

  /// Review changes expands the inspector on Changes (decision 13).
  void _reviewChanges() {
    final inspector = widget.inspector;
    if (inspector == null) return;
    inspector.chooseTab(InspectorTab.changes);
    if (inspector.width == InspectorWidth.collapsed) {
      inspector.setWidth(InspectorWidth.docked);
    }
    // Below the medium breakpoint the inspector is a sheet, which the column's
    // width does not open: the button opens it as the header's Inspect does.
    if (_inspectorBelowBreakpoint) unawaited(_openInspector());
  }

  /// The transcript and the composer: what the thread is for.
  ///
  /// The review head is capped by the height there is, not only by
  /// [Layout.inspector]: a phone held sideways gives the whole thread 296
  /// points, and a head at its full cap would leave the conversation none and
  /// overflow the column (native apps 3, task 2).
  Widget _conversation(
    StackStore store, {
    bool loading = false,
  }) => LayoutBuilder(
    builder: (context, constraints) {
      final connecting = loading || store.status == StackStatus.loading;
      // A refusal stands in for the transcript only: the bar above, the pull
      // request head and the message box below are the page's, not the
      // transcript's (L6).
      final refusal = _refusal(store);
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // A head takes two fifths of the body when there is not a window's
          // worth of height to give it, and `Layout.inspector` when there is:
          // a phone held sideways leaves the whole thread 296 points, where a
          // head at its full cap would leave the conversation none and overflow
          // the column (native apps 3, task 2). A window keeps the cap it had
          // before, so this is not a change to every screen shorter than 1000
          // points — the phone is the case that needed it.
          _pullHeader(
            maxHeight: constraints.maxHeight < Layout.narrow
                ? constraints.maxHeight * 2 / 5
                : Layout.inspector,
          ),
          Expanded(
            // While the first read is in flight the only placeholder is the
            // transcript's own area, and something waiting on the person is
            // still drawn. An empty transcript with something waiting on the
            // person is not empty: the transcript still draws, so its
            // pinned-ask path shows what the Inbox holds. Only a thread with
            // neither says so.
            child:
                refusal ??
                (connecting && !_hasVisibleAsks
                    ? Padding(
                        padding: const EdgeInsets.fromLTRB(
                          Layout.pageSide,
                          Space.s8,
                          Layout.pageSide,
                          Space.s16,
                        ),
                        child: Align(
                          alignment: Alignment.topCenter,
                          heightFactor: 1,
                          child: ConstrainedBox(
                            constraints: const BoxConstraints(
                              maxWidth: Layout.reading,
                            ),
                            child: StateMessage.loading(
                              lines: 4,
                              shape: widget.emptyMessage != null
                                  ? LoadingShape.task
                                  : LoadingShape.conversation,
                            ),
                          ),
                        ),
                      )
                    : _rowsOf(store).isEmpty && !_hasVisibleAsks
                    ? widget.emptyMessage != null
                          ? Padding(
                              padding: const EdgeInsets.all(Space.s16),
                              child: StateMessage.empty(
                                message: widget.emptyMessage!,
                              ),
                            )
                          : StateMessage.empty(
                              message: 'Nothing has happened in this transcript yet.',
                              action: StateAction(
                                'Start an agent',
                                onTap: widget.onNewWork ?? () {},
                              ),
                            )
                    : Transcript(
                        kind: widget.child == null && widget.thread.planning
                            ? TranscriptKind.chat
                            : TranscriptKind.coding,
                        store: store,
                        view: widget.view,
                        hooks: widget.hooks,
                        selection: _selection,
                        // A child's screen draws the child's transcript: the parent's
                        // asks belong to the parent's conversation (decision 1).
                        asks: widget.child == null ? widget.asks : const [],
                        running: _turnRunning,
                        progress: widget.child != null
                            ? null
                            : TranscriptProgress(
                                connected: _hostConnected,
                                external: (widget.thread.agent ?? '')
                                    .trim()
                                    .isNotEmpty,
                                agentName:
                                    (widget.thread.agent ?? '').trim().isEmpty
                                    ? 'Marshal'
                                    : widget.thread.agent!.trim(),
                              ),
                        home: (
                          host: widget.thread.host,
                          project: widget.thread.project,
                        ),
                        onOpenChanges: widget.onOpenWorkItem,
                        onAnswer: widget.onAnswer,
                        now: widget.now,
                        onOpenNode: _openNode,
                        onOpenHandoff: widget.onOpenHandoff,
                        onOpenAssignment: widget.onOpenAssignment,
                        onRetryAssignment: widget.onRetryAssignment,
                        onOpenSubagent: widget.onOpenSubagent,
                      )),
          ),
          // The compact step and activity strip stays above the composer,
          // whatever the inspector's width (design.md D4): the active step,
          // the running count and what waits on the person stay in reach.
          // A conversation with too little height for the four-row plan window
          // — a phone held sideways — keeps the strip to one line, so the
          // strip never pushes the conversation out of the window (D2).
          if (!connecting && refusal == null)
            _progressStrip(
              context,
              store,
              compact: constraints.maxHeight < Layout.inspector,
            ),
          // An agent stopped at its budget says why its next prompt would be
          // refused, above the field it would be typed in (agent control,
          // decision 4).
          if (_budgetAsk != null) _budgetBanner(_budgetAsk!),
          _reconnectingLine(store),
          _composer(),
        ],
      );
    },
  );

  /// Whether an ask is waiting as of the screen's clock. The transcript
  /// filters its asks by the same rule, so the empty message is shown only
  /// when there is truly nothing to draw.
  bool get _hasVisibleAsks {
    final now = widget.now ?? DateTime.now();
    return widget.asks.any((ask) => ask.since.isBefore(now));
  }

  /// Who holds this thread, in words (agent control, decision 6): the person,
  /// a terminal they are typing in, or both. The bridge's delta is the only
  /// source, so the words cannot claim a hold nobody asked for.
  Widget _heldLine() {
    final e = Ember.of(context);
    final by = widget.holdBy;
    final person = by.contains('person');
    final terminal = by.contains('terminal');
    final words = switch ((person, terminal)) {
      (true, true) => 'Held by you, and while you type in its terminal',
      (true, false) => 'Held by you',
      (false, true) => 'Held while you type in its terminal',
      (false, false) => 'Held',
    };
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s4,
        Layout.pageSide,
        Space.s8,
      ),
      child: Text(words, style: e.small.tint(e.warn)),
    );
  }

  /// Whether the person's own hold is the one on this thread (agent control,
  /// decision 6).
  ///
  /// The header's control sets only the person's want, so it reads `held`
  /// with `by`: a terminal's hold reports `terminal` and is not this
  /// control's to release, and a hold the person just released still names
  /// them in `by` while `held` is false.
  bool get _personHolds => widget.held && widget.holdBy.contains('person');

  /// Whether the thread's agent is mid-turn, which is what makes deleting it
  /// a bad idea (agent control, decision 5): a pending request is a turn
  /// parked on a person, not a finished one.
  bool get _turnRunning =>
      widget.thread.status == model.ThreadStatus.running ||
      widget.thread.status == model.ThreadStatus.needsYou;

  /// Holds this thread, or resumes it when the person holds it, and shows the
  /// bridge's refusal under the header (agent control, decision 6).
  Future<void> _toggleHold() async {
    final hold = widget.onHold;
    if (hold == null) return;
    // The label and the value are one predicate: a terminal's hold shows Hold,
    // and pressing it takes the person's hold too rather than releasing it.
    final on = !_personHolds;
    setState(() => _holdFailure = null);
    try {
      await hold(on);
    } catch (error) {
      if (!mounted) return;
      // The bridge's words, in the model's one reading of a failure: the agent
      // is where it was, and the person reads why.
      setState(() => _holdFailure = describeFailure(error));
    }
  }

  /// The bridge's words for a hold or a delete that failed, under the header:
  /// the agent and its conversation are where they were, and the person reads
  /// why.
  Widget _failureLine(String failure) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s4,
        Layout.pageSide,
        Space.s8,
      ),
      child: Text(failure, style: e.small.tint(e.err)),
    );
  }

  /// Confirms deleting this conversation, then deletes it (agent control,
  /// decision 5). The history is not recoverable, and an agent's branch and
  /// worktree are not touched: the confirmation says both.
  Future<void> _deleteConversation() async {
    final delete = widget.onDelete;
    if (delete == null) return;
    final e = Ember.of(context);
    final worktree = widget.branch != null && widget.branch!.isNotEmpty;
    final confirmed = await Sheet.show<bool>(
      context,
      Sheet(
        title: 'Delete this agent?',
        actions: [
          Btn.primary(
            'Delete agent',
            onTap: () => Navigator.maybePop(context, true),
          ),
          Btn('Keep it', onTap: () => Navigator.maybePop(context, false)),
        ],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(
              'The agent’s history is removed from this project and '
              'cannot be recovered.',
              style: e.body,
            ),
            if (worktree) ...[
              const SizedBox(height: Space.s12),
              Text(
                'Its branch and worktree are left as they are. Use Discard to '
                'remove them.',
                style: e.small.tint(e.muted),
              ),
            ],
          ],
        ),
      ),
    );
    if (confirmed != true || !mounted) return;
    setState(() => _deleteFailure = null);
    try {
      await delete();
    } catch (error) {
      if (!mounted) return;
      // The bridge's own words, in the model's one reading of a failure: the
      // conversation is still there, and the person reads why.
      setState(() => _deleteFailure = describeFailure(error));
    }
  }

  /// The ask this thread's agent raises by being paused at its budget, or null
  /// when it is not paused (agent control, decision 4).
  ///
  /// It is the same ask the Inbox shows — one projection, in both places — so
  /// the banner's words and the card's cannot disagree.
  asks_model.Ask? get _budgetAsk {
    for (final ask in widget.asks) {
      if (ask.kind == asks_model.AskKind.budgetPaused) return ask;
    }
    return null;
  }

  /// What the bridge says a paused agent spent, over its cap, and the action
  /// that lets it continue.
  Widget _budgetBanner(asks_model.Ask ask) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s8,
        Layout.pageSide,
        0,
      ),
      child: Align(
        alignment: Alignment.topCenter,
        heightFactor: 1,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: Layout.reading),
          child: LayoutBuilder(
            builder: (context, constraints) {
              final words = Row(
                children: [
                  Icon(
                    Glyphs.exclamationmark_triangle,
                    size: Sizes.iconRow,
                    color: e.warn,
                  ),
                  const SizedBox(width: Space.s8),
                  Expanded(child: Text(ask.body, style: e.small)),
                ],
              );
              final action = Btn(
                'Continue past the budget',
                onTap: () => unawaited(_continuePastBudget(ask)),
              );
              // A narrow column stacks the action under the words: the button
              // is as wide as its label, and at 390 with text scaled to 2 the
              // two side by side do not fit.
              if (constraints.maxWidth < 480) {
                return Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    words,
                    const SizedBox(height: Space.s8),
                    SizedBox(width: double.infinity, child: action),
                  ],
                );
              }
              return Row(
                children: [
                  Icon(
                    Glyphs.exclamationmark_triangle,
                    size: Sizes.iconRow,
                    color: e.warn,
                  ),
                  const SizedBox(width: Space.s8),
                  Expanded(child: Text(ask.body, style: e.small)),
                  const SizedBox(width: Space.s8),
                  action,
                ],
              );
            },
          ),
        ),
      ),
    );
  }

  /// Confirms letting a paused agent continue, then takes the ask's own action
  /// (decision 4): the spend and the cap are read back to the person, and the
  /// loss says how long the override lasts.
  Future<void> _continuePastBudget(asks_model.Ask ask) async {
    final e = Ember.of(context);
    final confirmed = await Sheet.show<bool>(
      context,
      Sheet(
        title: ask.title,
        actions: [
          Btn.primary(
            'Continue past the budget',
            onTap: () => Navigator.maybePop(context, true),
          ),
          Btn('Not now', onTap: () => Navigator.maybePop(context, false)),
        ],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Text(ask.body, style: e.body),
            const SizedBox(height: Space.s12),
            Text(
              'This agent may spend past its cap until the daemon restarts.',
              style: e.small.tint(e.muted),
            ),
          ],
        ),
      ),
    );
    if (confirmed != true || !mounted) return;
    final action = ask.actions.isEmpty ? null : ask.actions.first;
    if (action == null) return;
    widget.onAnswer?.call(ask, action);
  }

  /// The conversation narrowed to step headlines, what an expanded inspector
  /// leaves beside it (decision 3). Selecting one inspects it.
  Widget _outline(
    BuildContext context,
    StackStore store, {
    bool loading = false,
    Widget? refusal,
  }) {
    final connecting = loading || store.status == StackStatus.loading;
    final steps = <(String, String)>[];
    for (final root in store.roots) {
      for (final child in store.node(root)?.children ?? const <String>[]) {
        final step = store.node(child)?.step;
        if (step == null || stepTitle(step).isEmpty) continue;
        steps.add((child, stepTitle(step)));
      }
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Expanded(
          // A refusal stands in for the transcript in the expanded inspector
          // too, so Try again or Reopen stays in reach (L6).
          child:
              refusal ??
              (steps.isEmpty
                  ? connecting
                        ? const Padding(
                            padding: EdgeInsets.all(Space.s12),
                            child: StateMessage.loading(
                              shape: LoadingShape.rows,
                            ),
                          )
                        : StateMessage.empty(
                            message: 'No steps to outline yet.',
                            action: widget.emptyMessage != null
                                ? null
                                : StateAction(
                                    'Start an agent',
                                    onTap: widget.onNewWork ?? () {},
                                  ),
                          )
                  : ListView.builder(
                      padding: const EdgeInsets.all(Space.s12),
                      itemCount: steps.length,
                      itemBuilder: (context, i) {
                        final (id, headline) = steps[i];
                        return StepHeader(
                          headline: headline,
                          live: store.node(id)?.live ?? false,
                          onTap: () => _openNode(id),
                        );
                      },
                    )),
        ),
        // An expanded inspector leaves the conversation only step
        // headlines, so the strip above the composer is the one place the
        // session's progress stays in reach (design.md D4). A refusal has no
        // progress to show.
        if (refusal == null) _progressStrip(context, store),
        _reconnectingLine(store),
        _composer(),
      ],
    );
  }

  /// The line above the message box: while saved messages are shown and the
  /// session is not open yet, and when it could not be opened (spec F2, F3).
  /// It draws nothing in any other state.
  Widget _reconnectingLine(StackStore store) => Padding(
    padding: const EdgeInsets.symmetric(horizontal: Layout.pageSide),
    child: Align(
      alignment: Alignment.topCenter,
      heightFactor: 1,
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: Layout.reading),
        child: ReconnectingLine(
          store: store,
          lastActive: widget.thread.lastActive,
          now: widget.now ?? DateTime.now(),
        ),
      ),
    ),
  );

  /// The composer at the foot of the conversation, when the host gives one.
  ///
  /// It sits under the prose it drives: centred at the top of its space and
  /// capped at the reading column, as the transcript's rows are. The page's
  /// side padding stays outside that cap, so a wide window does not push the
  /// field wider than the conversation above it.
  Widget _composer() {
    // A child is steered, not replied to: its own composer is bound to the
    // child's steer route, and the parent's composer is not borrowed for it
    // (agent control, decision 3).
    final child = widget.child;
    final composer = child == null
        ? widget.composer
        : ChildComposer(child: child, label: childTarget(child));
    if (composer == null) return const SizedBox.shrink();
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s8,
        Layout.pageSide,
        Space.s16,
      ),
      child: Align(
        alignment: Alignment.topCenter,
        heightFactor: 1,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: Layout.reading),
          child: composer,
        ),
      ),
    );
  }

  /// The inspector column, as the host's bodies and this screens's tab set
  /// build it.
  Widget _panel(BuildContext context) {
    final inspector = widget.inspector!;
    return Inspector(
      state: inspector,
      tabs: _inspectorTabs,
      body: _inspectorBodyFor,
      selection: _selectionLabel,
      onTab: inspector.chooseTab,
      onCycleWidth: inspector.cycleWidth,
    );
  }

  /// What an inspector tab draws: the host's, or the placeholder that says
  /// which task brings it (§7).
  ///
  /// The Overview is the exception: it is projected from this screen's own
  /// stack and thread, so it never waits for a host's Inspect request.
  Widget _inspectorBodyFor(InspectorTab tab) {
    if (tab == InspectorTab.overview) {
      if (widget.store.status == StackStatus.loading) {
        return const StateMessage.loading(shape: LoadingShape.rows);
      }
      return _overviewPanel();
    }
    final build = widget.inspectorBody;
    if (build != null) return build(tab);
    return StateMessage.planned(
      name: Inspector.labelFor(tab),
      note: 'This tab is not available yet',
    );
  }

  /// The Overview built from this screen's current stack and thread.
  ///
  /// A child's Overview reads the child's own state: its labelled status is
  /// the child's, and the parent's status or attached state is never shown
  /// as the child's (D1, D3, D5).
  Widget _overviewPanel() {
    final child = widget.child;
    if (child == null) return _overviewPanelFor(null);
    return AnimatedBuilder(
      animation: child,
      builder: (context, _) => _overviewPanelFor(child),
    );
  }

  Widget _overviewPanelFor(ChildThreadModel? child) => SessionOverviewPanel(
    overview: SessionOverview.fromStack(
      widget.store,
      thread: widget.thread,
      historical: _historical,
    ),
    session: (widget.store.sessionId, widget.store.subagentId),
    status: child == null ? widget.thread.status : null,
    childState: child?.state,
    terminal: child != null
        ? null
        : widget.thread.kind == model.ThreadKind.session
        ? (widget.thread.headline.trim().isEmpty
              ? null
              : widget.thread.headline.trim())
        : null,
    onOpenTask: _jumpToTask,
    onOpenSubagent: widget.onOpenSubagent == null
        ? null
        : (id) {
            // Below the medium width the roster is read in the inspector's
            // sheet, and a child opens in one sheet of its own (D3): the
            // roster's sheet closes as the child's opens, by its own route,
            // so there is never more than one sheet on a phone.
            final sheet = _inspectorRoute;
            if (sheet != null && sheet.isActive) {
              Navigator.of(context).removeRoute(sheet);
            }
            widget.onOpenSubagent!(id);
          },
    now: widget.now,
  );

  /// The compact step and activity strip above the composer (design.md D4).
  ///
  /// It is independent of the inspector: a phone's sheet being shut, a desk's
  /// column being collapsed or docked and a thread with no inspector at all
  /// each draw the strip. What a surface already showing carries is left to
  /// it, so the plan and the running count are never drawn twice — and only
  /// when that surface is drawing it, so a docked column on Changes, Files,
  /// Terminal, Preview or Inspect, which draws no plan and no count, never
  /// takes either away from the strip:
  ///
  /// - the plan belongs to this strip unless a desk's docked or expanded
  ///   column on Overview is drawing it;
  /// - the running count belongs to this strip only where no other surface
  ///   shows it: the header carries it while a desk's dock is collapsed
  ///   (D3), and the Overview panel while a phone's sheet or a desk's
  ///   column is open on Overview.
  Widget _progressStrip(
    BuildContext context,
    StackStore store, {
    bool compact = false,
  }) {
    final overview = SessionOverview.fromStack(
      store,
      thread: widget.thread,
      historical: widget.thread.closed && store.opener == null,
    );
    final hasList = _inspectorTabs.contains(InspectorTab.overview);
    // The step ordinal and the running count open the Overview through the
    // inspector (D3): with none to open, they stay plain facts rather than
    // controls that do nothing.
    final canOpenOverview = widget.inspector != null && hasList;
    return Padding(
      padding: const EdgeInsets.fromLTRB(
        Layout.pageSide,
        Space.s8,
        Layout.pageSide,
        0,
      ),
      child: Align(
        alignment: Alignment.topCenter,
        heightFactor: 1,
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: Layout.reading),
          child: SessionProgress(
            overview: overview,
            pending: _pendingCount,
            connection: _connectionWords,
            waiting: _waitWords,
            showPlan: _stripShowsPlan,
            showCount: hasList && _stripOwnsCount,
            compact: compact,
            session: (store.sessionId, store.subagentId),
            onOpenPlan: canOpenOverview ? _openPlan : null,
            onOpenSubagents: canOpenOverview ? _showSubagents : null,
            onOpenTask: _jumpToTask,
          ),
        ),
      ),
    );
  }

  /// Whether the Overview panel is drawing the plan and the running count
  /// right now: an inspector with an Overview tab that is on that tab (D3),
  /// never one that is on another tab. The screen rebuilds on the
  /// inspector's own notifications, so this is never a stale tab.
  bool get _overviewShowing {
    final inspector = widget.inspector;
    if (inspector == null) return false;
    if (!_inspectorTabs.contains(InspectorTab.overview)) return false;
    return inspector.tab == InspectorTab.overview;
  }

  /// Whether the strip draws the plan: every thread draws it except a desk
  /// whose docked or expanded inspector column is drawing the same plan in
  /// Overview. A column showing any other tab draws no plan, and a collapsed
  /// dock draws no panel at all, so the strip keeps the plan there.
  bool get _stripShowsPlan {
    final inspector = widget.inspector;
    if (inspector == null || _inspectorTabs.isEmpty) return true;
    if (_inspectorBelowBreakpoint) return true;
    if (inspector.width == InspectorWidth.collapsed) return true;
    return !_overviewShowing;
  }

  /// Whether the strip is the one showing the running count. A phone's sheet
  /// carries it while it is open on Overview, a desk's panel carries it
  /// while its column is open on Overview, and the header carries it while a
  /// desk's dock is collapsed (D3) — so the strip owns it only where none
  /// of them does.
  bool get _stripOwnsCount {
    final inspector = widget.inspector;
    if (inspector == null || _inspectorTabs.isEmpty) return true;
    if (_inspectorBelowBreakpoint) return !(_sheetOpen && _overviewShowing);
    if (inspector.width == InspectorWidth.collapsed) {
      // The header carries the count while the dock is collapsed and the
      // kind has an Overview to show.
      return !_inspectorTabs.contains(InspectorTab.overview);
    }
    return !_overviewShowing;
  }

  /// How many requests wait on the person right now: the asks the
  /// transcript pins as of the screen's clock (design.md D4: approvals are
  /// action needed). A budget pause has its own banner above the field, so
  /// it is never counted here.
  int get _pendingCount {
    final now = widget.now ?? DateTime.now();
    return widget.asks
        .where(
          (ask) =>
              ask.kind != asks_model.AskKind.budgetPaused &&
              ask.since.isBefore(now),
        )
        .length;
  }

  /// The session's own reported wait in words (design.md D4: explicit
  /// waiting), or null when it reports none. A running child never makes
  /// the parent wait, so nothing here is read from the children — only the
  /// thread's own status, and only when the pending approvals do not
  /// already account for it.
  String? get _waitWords {
    if (widget.thread.status != model.ThreadStatus.needsYou) return null;
    if (_pendingCount > 0) return null;
    return 'Waiting for you';
  }

  /// The words a connection that is not live reports, or null while the
  /// transcript holds its snapshot (design.md D4: connectivity outranks the
  /// current work). A store that cannot be read says so in its own state's
  /// words rather than the strip's; a transcript that is held says it in the
  /// line above the message box, not here again (spec F3).
  String? get _connectionWords => switch (widget.store.status) {
    StackStatus.ready => null,
    StackStatus.loading => 'Connecting to the agent…',
    StackStatus.error =>
      widget.store.roots.isNotEmpty
          ? null
          : widget.store.failure ?? 'The connection to the agent was lost.',
    StackStatus.unsupported => null,
    StackStatus.gone => null,
  };

  /// Opens the plan the strip's step ordinal names: the inspector on
  /// Overview, at the docked width when the column is collapsed and the
  /// sheet below the breakpoint.
  void _openPlan() => _showOverview();

  /// Shows the inspector's Overview: the column at the docked width when it
  /// is collapsed, and the sheet below the breakpoint.
  void _showOverview() {
    final inspector = widget.inspector;
    if (inspector == null) return;
    if (!_inspectorTabs.contains(InspectorTab.overview)) return;
    inspector.chooseTab(InspectorTab.overview);
    if (inspector.width == InspectorWidth.collapsed) {
      inspector.setWidth(InspectorWidth.docked);
    }
    if (_inspectorBelowBreakpoint) unawaited(_openInspector());
  }

  /// Shows the subagents list: chooses Overview and opens the docked column
  /// when it is collapsed, or the sheet when the window is narrow (D3). It
  /// is the path the running count offers while the panel is not visible.
  void _showSubagents() => _showOverview();

  /// Moves the browse cursor to a plan step's first recorded beat, unfolding
  /// any ancestor the person folded away. It uses the transcript's existing
  /// cursor and folds, and never opens the node's detail or changes the tab.
  void _jumpToTask(String ref) {
    if (!revealNode(widget.store, widget.view, ref)) return;
    widget.view.cursor = ref;
  }

  /// Moves the browse cursor to the previous or next landmark: what the
  /// person sent, a failure, an approval, a report or a change to the files
  /// (design.md D4). From no cursor, next starts at the first landmark and
  /// previous at the last; from a row that is no landmark, next takes the
  /// first after it and previous the last before it. The landmark's folded
  /// ancestors unfold and its group opens, and the list is never left on a
  /// row that folded away.
  void _stepLandmark(int step) {
    final marks = landmarkNodesOfEveryKind(widget.store);
    if (marks.isEmpty) return;
    final rows = _order;
    final cursor = widget.view.cursor;
    final at = cursor == null ? -1 : rows.indexOf(cursor);
    final String target;
    if (cursor == null || at < 0) {
      target = step > 0 ? marks.first : marks.last;
    } else {
      final current = marks.indexOf(cursor);
      if (current >= 0) {
        final next = (current + step) % marks.length;
        target = marks[next < 0 ? marks.length + next : next];
      } else {
        // The cursor is on a row that is no landmark: the landmark taken
        // is the nearest one in the direction pressed.
        final before = marks.where((id) => rows.indexOf(id) < at).toList();
        final after = marks.where((id) => rows.indexOf(id) > at).toList();
        if (step > 0) {
          target = after.isEmpty ? marks.first : after.first;
        } else {
          target = before.isEmpty ? marks.last : before.last;
        }
      }
    }
    if (!revealNode(widget.store, widget.view, target)) return;
    widget.view.cursor = target;
  }

  /// The name of the node the inspector is following, or null while it
  /// follows the live end.
  String? get _selectionLabel {
    final id = widget.inspector?.selectedNode;
    if (id == null) return null;
    final node = widget.store.node(id);
    if (node == null) return id;
    final name =
        node.step?.headline ??
        node.tool?.display ??
        node.message?.content ??
        node.completion?.report ??
        '';
    final line = name.split('\n').first.trim();
    return line.isEmpty ? id : line;
  }

  /// Opens a node: the inspector follows it, and the host may open it too.
  void _openNode(String nodeId) {
    widget.inspector?.select(nodeId);
    widget.onOpenNode?.call(nodeId);
  }

  /// Opens the inspector over the conversation, below the medium breakpoint.
  Future<void> _openInspector() async {
    if (widget.inspector == null || _inspectorTabs.isEmpty || _sheetOpen) {
      return;
    }
    setState(() => _sheetOpen = true);
    try {
      await Sheet.show<void>(
        context,
        Sheet(
          title: 'Inspector',
          child: Builder(
            builder: (sheetContext) {
              // The sheet's own route, so a child the roster opens can close
              // this one by identity (D3): a pop would take the topmost
              // route, which by then is the child's own sheet.
              _inspectorRoute = ModalRoute.of(sheetContext);
              return SizedBox(
                width: Layout.inspector,
                height: Layout.inspector,
                child: _panel(context),
              );
            },
          ),
        ),
      );
    } finally {
      _inspectorRoute = null;
      if (mounted) setState(() => _sheetOpen = false);
    }
  }

  List<TranscriptRow> _rowsOf(StackStore store) =>
      flattenRows(store, widget.view);

  Widget _stateOnly(BuildContext context, StateKind state) => switch (state) {
    StateKind.loading => _thread(context, loading: true),
    StateKind.empty => StateMessage.empty(
      message: 'Nothing has happened in this transcript yet.',
      action: StateAction('Start an agent', onTap: () {}),
    ),
    StateKind.stale => const StateMessage.stale(
      age: '4m',
      detail: 'The transcript may be behind',
    ),
    StateKind.error => StateMessage.error(
      message: 'The transcript could not be read.',
      retry: StateAction('Try again', onTap: () {}),
    ),
    StateKind.unauthorized => const StateMessage.unauthorized(),
    StateKind.unavailable => StateMessage.unavailable(
      host: widget.thread.host,
      lastSeen: '4m',
      action: StateAction('Try again', onTap: () {}),
    ),
    StateKind.planned => StateMessage.planned(
      name: widget.thread.title,
      note: 'This agent cannot be opened yet',
    ),
  };
}
