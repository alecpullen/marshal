import 'dart:async';

import '../../model/agent_options_model.dart';
import '../../model/child_thread_model.dart';
import '../../model/composer_model.dart';
import '../../model/drafts_model.dart';
import '../../model/hooks_model.dart';
import '../../model/inbox_model.dart' as inbox;
import '../../model/marshal_model.dart' show SourceHandoffModel;
import '../../model/nav_model.dart';
import '../../model/new_work_model.dart';
import '../../model/place.dart';
import '../../model/plan_handoff_model.dart';
import '../../model/pulls_model.dart';
import '../../model/selection.dart' show ProjectMemory, SharedPlace;
import '../../model/share_model.dart';
import '../../model/stack_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../inbox/answerable_ask.dart' show AnswerAsk;
import '../kit/kit.dart';
import '../new_work/project_composer.dart';
import '../pulls/fix_control.dart' show pullCardActions;
import '../pulls/merge_control.dart' show confirmMerge;
import '../pulls/send_back_control.dart' show sendBackToAgent;
import '../scope/services.dart' show Preferences;
import '../scope/studio_scope.dart';
import '../shell/placeholder.dart' show plannedPlace;
import '../shell/shell.dart'
    show
        ChildThreadBuilder,
        DraftsBuilder,
        HandoffBuilder,
        InspectorBuilder,
        PlaceNavigation,
        PlanHandoffBuilder,
        ThreadInspector,
        draftsScopeMoved,
        reviewForPlan;
import '../thread/link_scope.dart';
import '../thread/child_panel.dart';
import '../thread/plan_handoff_sheet.dart';
import '../thread/share_sheet.dart';
import '../thread/thread_composer.dart';
import '../thread/thread_screen.dart';

/// One project's conversation (agent-first Studio, task 2): the composer, and
/// the model behind it.
///
/// It owns the model it was built with, so leaving the conversation lets the
/// lists it read alone rather than leaving a reader running — the same
/// ownership [`_ProjectPlace`] takes.
class _ComposerPlace extends StatefulWidget {
  const _ComposerPlace({
    super.key,
    required this.host,
    required this.project,
    required this.build,
    this.draftsFor,
    this.now,
    this.onStarted,
    this.onWorkItem,
    this.onOpenDraft,
    this.onOpenProject,
    this.onSetUpModel,
  });

  final String host;
  final String project;
  final NewWorkModel Function(String host, String project) build;

  /// Builds the project's working drafts, so the composer's menu can offer
  /// them and the review it opens can autosave into them. Null leaves the menu
  /// out rather than listing drafts this build cannot read.
  final DraftsBuilder? draftsFor;

  /// The clock a draft's saved time is read against, as the Studio's store
  /// names it.
  final DateTime? now;

  /// What Send started, on the host and project the model names *now* — the
  /// Host and Project chips may have moved them since the place opened. A
  /// planning thread arrives here too: it is an agent that plans.
  final void Function(String host, String project, String agentId)? onStarted;

  /// What Send started as a work item: the handoff review, whose closing
  /// answer may keep a draft this composer's menu should then list.
  final Future<void> Function(String host, String project, String prompt)?
  onWorkItem;

  /// Opens a draft the menu listed, and completes when its review has closed,
  /// so the menu can reread the drafts that review wrote.
  final Future<void> Function(String host, String project, WorkingDraft draft)?
  onOpenDraft;
  final void Function(String host, String project)? onOpenProject;

  /// Opens the place that finishes what the host still needs — Connections,
  /// for a model — on the host the composer would start on. Null leaves the
  /// link off.
  final void Function(String host)? onSetUpModel;

  @override
  State<_ComposerPlace> createState() => _ComposerPlaceState();
}

class _ComposerPlaceState extends State<_ComposerPlace> {
  /// The composer's model: built once for this place, and disposed with it.
  late final NewWorkModel _model = widget.build(widget.host, widget.project);

  /// What was typed for an agent not started, kept on this device so New
  /// brings it back (marshal-threads T6).
  static const _draftKey = 'agent-draft';
  Preferences? _preferences;
  String _savedDraft = '';

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    if (_preferences != null) return;
    final preferences = StudioScope.maybeOf(context)?.preferences;
    _preferences = preferences;
    _savedDraft = preferences?.readPreference?.call(_draftKey) ?? '';
    if (_model.prompt.isEmpty && _savedDraft.isNotEmpty) {
      _model.prefill(_savedDraft);
    }
  }

  void _saveDraft() {
    if (_model.prompt == _savedDraft) return;
    _savedDraft = _model.prompt;
    _preferences?.writePreference?.call(_draftKey, _savedDraft);
  }

  /// The project's working drafts, built once and reloaded when either chip
  /// moves: a draft never moves between projects, and a draft listed by one
  /// host is not on another.
  DraftsModel? _drafts;
  String? _draftsRoot;
  String? _draftsHost;

  @override
  void initState() {
    super.initState();
    _model.addListener(_projectChanged);
    _model.addListener(_saveDraft);
    _buildDrafts();
  }

  @override
  void dispose() {
    _model.removeListener(_projectChanged);
    _model.removeListener(_saveDraft);
    _drafts?.removeListener(_draftsChanged);
    _drafts?.dispose();
    _model.dispose();
    super.dispose();
  }

  /// The project the composer would start in now, as its chip names it.
  String get _project => _model.choices['Project'] ?? widget.project;

  /// Follows the Project and Host chips: the drafts of the project the composer
  /// moved to are what its menu lists, and the host that lists them is the one
  /// they are read from. A host change moves the drafts too — the same root on
  /// another daemon holds other drafts.
  void _projectChanged() {
    if (widget.draftsFor == null) return;
    if (!draftsScopeMoved(
      builtRoot: _draftsRoot,
      builtHost: _draftsHost,
      project: _project,
      host: _model.host,
    )) {
      return;
    }
    setState(_buildDrafts);
  }

  /// Builds the drafts of the project the composer names now, and reads them,
  /// so the menu offers what the bridge holds rather than what this build
  /// remembered.
  void _buildDrafts() {
    final build = widget.draftsFor;
    if (build == null) return;
    final root = _project;
    final previous = _drafts;
    previous?.removeListener(_draftsChanged);
    previous?.dispose();
    final drafts = build(_model.host, root);
    _drafts = drafts;
    _draftsRoot = root;
    _draftsHost = _model.host;
    // The list is what the bridge answers, so the place has to hear it arrive:
    // `load()` notifying its own listeners cannot rebuild a widget that never
    // subscribed, which would leave the menu showing the empty list the first
    // build captured until some unrelated rebuild re-read it.
    drafts.addListener(_draftsChanged);
    unawaited(drafts.load());
  }

  /// Draws what the drafts now hold: the list a read returned, or the failure
  /// that explains why it is empty.
  void _draftsChanged() {
    if (!mounted) return;
    setState(() {});
  }

  /// Opens one draft the menu listed: its full state is read by id, so the
  /// sheet shows the version the bridge holds rather than the summary the menu
  /// was built from.
  Future<void> _openDraft(DraftVersion version) async {
    final drafts = _drafts;
    if (drafts == null) return;
    final root = _draftsRoot ?? widget.project;
    // The host the list was read from, not the one a chip names by now: the
    // draft lives on the bridge that listed it, and the sheet built for it must
    // autosave there.
    final host = _draftsHost ?? widget.host;
    final WorkingDraft draft;
    try {
      draft = await drafts.read(version.id);
    } catch (_) {
      // A draft that cannot be read is not opened: the menu said the bridge
      // had it, and a sheet built from nothing would offer a second copy.
      return;
    }
    if (!mounted) return;
    final open = widget.onOpenDraft;
    if (open == null) return;
    await open(host, root, draft);
    if (!mounted) return;
    await _reloadDrafts();
  }

  /// A work item started from the composer, then closed with "Keep as a
  /// draft": the draft is written by the review's own store, so this menu has
  /// to reread the bridge to offer it without leaving the composer.
  Future<void> _openWorkItem(String prompt) async {
    final open = widget.onWorkItem;
    if (open == null) return;
    await open(_model.host, _project, prompt);
    if (!mounted) return;
    await _reloadDrafts();
  }

  /// Reads the project's drafts again, so what a review wrote appears in the
  /// menu it was opened from — and what it converted stops being offered.
  Future<void> _reloadDrafts() async {
    final drafts = _drafts;
    if (drafts == null) return;
    await drafts.load();
  }

  @override
  Widget build(BuildContext context) => ProjectComposer(
    model: _model,
    project: widget.project,
    host: widget.host,
    now: widget.now,
    drafts: _drafts?.drafts ?? const [],
    onOpenDraft: _drafts == null
        ? null
        : (draft) => unawaited(_openDraft(draft)),
    onStarted: (agentId) {
      _preferences?.writePreference?.call(_draftKey, '');
      widget.onStarted?.call(_model.host, _project, agentId);
    },
    onWorkItem: (prompt) => unawaited(_openWorkItem(prompt)),
    // The host the chips name now, which is the one Start would run on.
    onSetUpModel: widget.onSetUpModel == null
        ? null
        : () => widget.onSetUpModel!(_model.host),
  );
}

/// The conversation entry with no project to open (agent-first Studio, task
/// 2): every project a host lists, so a person chooses one, and Add a project
/// when no host lists any.
///
/// It is what the last project selected being gone leaves, and what New from a
/// global screen opens when several projects could be meant.
/// The host-qualified choices for one project root (remote-studio F06).
///
/// It is what a link written for the one-bridge Studio — `/project/<root>`, a
/// bookmark from before hosts had names — opens when two daemons list that
/// root: the two choices, named, before any surface that writes. Nothing here
/// is guessed from the fleet's order, because the wrong daemon's settings are
/// not an answer.
class HostChoice extends StatelessWidget {
  const HostChoice({
    super.key,
    required this.root,
    required this.hosts,
    required this.subtitle,
    required this.onOpen,
  });

  final String root;
  final List<String> hosts;
  final String subtitle;
  final void Function(String host) onOpen;

  @override
  Widget build(BuildContext context) {
    return PageBody(
      title: projectName(root),
      subtitle: subtitle,
      children: [
        const Label('Hosts'),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            for (final host in hosts)
              Btn(
                '${projectName(root)} on $host',
                icon: Glyphs.square_stack,
                onTap: () => onOpen(host),
              ),
          ],
        ),
      ],
    );
  }
}

class _ConversationEntry extends StatelessWidget {
  const _ConversationEntry({
    required this.candidates,
    required this.onOpen,
    this.onAddProject,
    this.onRetry,
    this.continueTo,
    this.onContinue,
  });

  /// Each project to choose from, with the host that serves it: a name is not
  /// an identity, so a project live on two hosts is two rows.
  final List<({String host, String root})> candidates;

  final void Function(String host, String root) onOpen;
  final VoidCallback? onAddProject;
  final VoidCallback? onRetry;

  /// The place the daemon remembers the person was in, when this device has
  /// never opened that project (remote Studio plan 3, task 2). Null draws no
  /// Continue row at all, so a fresh daemon and an old one look the same.
  final SharedPlace? continueTo;

  /// Opens [continueTo]. Null leaves the row out.
  final VoidCallback? onContinue;

  /// What the Continue row is called: the work by its own title, and the host
  /// that holds it — a destination is a place on one daemon.
  String get _continueLabel {
    final place = continueTo!;
    final title = place.title.trim();
    final name = title.isNotEmpty
        ? title
        : place.project.isEmpty
        ? place.id
        : projectName(place.project);
    final host = place.host.trim();
    return host.isEmpty ? 'Continue: $name' : 'Continue: $name on $host';
  }

  @override
  Widget build(BuildContext context) {
    final retry = StateAction('Read the fleet again', onTap: onRetry ?? () {});
    final resume = continueTo;
    final open = onContinue;
    final continueRow = resume == null || open == null
        ? const <Widget>[]
        : <Widget>[
            const Label('Continue'),
            const SizedBox(height: Space.s8),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                Btn.primary(
                  _continueLabel,
                  icon: Glyphs.arrow_right,
                  onTap: open,
                ),
              ],
            ),
            const SizedBox(height: Space.s16),
          ];
    if (candidates.isEmpty) {
      final add = onAddProject;
      return PageBody(
        title: 'Start a new agent',
        children: [
          ...continueRow,
          add == null
              ? StateMessage.empty(
                  message:
                      'No project yet: a project appears here once a daemon '
                      'reports one.',
                  action: retry,
                )
              : StateMessage.empty(
                  message:
                      'No project yet: add a blank project, a clone, or a folder '
                      'already on a host to start work in it.',
                  action: StateAction('Add a project', onTap: add),
                ),
        ],
      );
    }
    return PageBody(
      title: 'Start a new agent',
      subtitle: 'Choose the project this agent works in.',
      children: [
        ...continueRow,
        const Label('Projects'),
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            for (final candidate in candidates)
              Btn(
                '${projectName(candidate.root)} on ${candidate.host}',
                icon: Glyphs.folder,
                onTap: () => onOpen(candidate.host, candidate.root),
              ),
          ],
        ),
      ],
    );
  }
}

/// One thread place: the store and the view state a thread's screen owns,
/// started when the place opens and stopped when it closes.
class ThreadPlace extends StatefulWidget {
  const ThreadPlace({
    super.key,
    required this.thread,
    required this.buildStore,
    required this.view,
    this.subagent,
    this.sideChild,
    this.onSideChild,
    this.childStoreFor,
    this.childThreadFor,
    this.composerFor,
    this.agentOptionsFor,
    this.shareFor,
    this.hooksFor,
    this.inspectorFor,
    this.sourceHandoffFor,
    this.onOpen,
    this.onNewWork,
    this.onNewWorkFromKeys,
    this.emptyMessage,
    this.asks = const [],
    this.onAnswer,
    this.now,
    this.pulls,
    this.density = Density.reading,
    this.handoffFor,
    this.planHandoffFor,
    this.deleteSessionFor,
    this.onSessionDeleted,
    this.onNotice,
    this.held = false,
    this.holdBy = '',
    this.onHold,
  });

  final model.ThreadRef thread;
  final StackStore Function(model.ThreadRef thread) buildStore;

  /// The view state this thread's screen draws: the shell's, so the position,
  /// selection and draft outlive the place a Back returned from (supervision
  /// D3).
  final ThreadViewState view;

  /// The child open beside this parent, as the shell remembers it. Null leaves
  /// the parent's conversation the whole window.
  final int? sideChild;

  /// Remembers the child open beside this parent, or forgets it when it closes.
  final void Function(int? subagent)? onSideChild;

  /// Deletes this conversation on its host (agent control, decision 5). Null
  /// leaves the screen without the action.
  final Future<void> Function(String host, String sessionID)? deleteSessionFor;

  /// Called once the conversation is deleted, so the fleet stops listing it.
  final void Function(String host, String sessionID)? onSessionDeleted;

  /// What the shell says after leaving: `Conversation deleted`.
  final void Function(String notice)? onNotice;

  /// Whether the bridge is holding this thread now, and who holds it (agent
  /// control, decision 6). The store's own hold delta is the only source.
  final bool held;
  final String holdBy;

  /// Sets the person's hold on the thread (agent control, decision 6). The
  /// screen chooses Hold or Resume and passes the value, so the label and what
  /// is sent cannot disagree. Null on a host with no route to hold it.
  final Future<void> Function(bool on)? onHold;

  /// The subagent this place shows instead of the parent's conversation, or
  /// null for the parent's own thread (agent control, decision 1).
  final int? subagent;

  /// Builds the child's own store, by the child's id. Null leaves a child
  /// place reading the parent's transcript.
  final StackStore Function(model.ThreadRef thread, int subagentId)?
  childStoreFor;

  /// Builds the child's model: its label, its state and its two controls.
  /// Null leaves a child place drawn as its parent's thread.
  final ChildThreadBuilder? childThreadFor;

  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;

  /// Builds the session's external agent options, model and effort, when the
  /// thread runs on one. Null leaves the thread without option chips.
  final AgentOptionsModel Function(model.ThreadRef thread)? agentOptionsFor;

  /// Builds the handoff this thread is the source of (agent-first Studio,
  /// tasks 7-8), once, when the place opens. Null leaves the band off.
  final SourceHandoffModel? Function(String host, model.ThreadRef thread)?
  sourceHandoffFor;

  /// Opens a place: the handoff's task, or one assignment's thread. Null leaves
  /// those links out rather than drawing one that goes nowhere.
  final void Function(Place place)? onOpen;

  /// What this thread opens as, from Settings' General section: the density a
  /// transcript starts at. The thread's own switch still overrides it, for
  /// this thread alone.
  final Density density;

  /// Builds this thread's Share model, once, when the place opens. Null
  /// leaves the header's Share disabled.
  final ShareModel Function(String host, String agentId)? shareFor;

  /// Builds this thread's hook management model, once, when the place opens,
  /// on the host that owns the agent. Null leaves the Hooks pane out.
  final HooksModel Function(String host, String agentId)? hooksFor;

  /// Builds this thread's inspector, once, when the place opens: the panel
  /// beside the transcript (F9 decision 4). Null leaves the thread without
  /// one, as every thread was before F9.
  final InspectorBuilder? inspectorFor;

  /// Opens the Studio's one new-work dialog for this thread's host and
  /// project: the thread's empty transcript and outline ask for it. Null
  /// leaves those actions without a dialog.
  final VoidCallback? onNewWork;

  /// What an empty transcript says for a thread a person does not start, as
  /// [ThreadScreen.emptyMessage].
  final String? emptyMessage;

  /// What this thread's own `⌘N` asks for: the same dialog, behind the
  /// shell's guard against a composer that holds the keyboard (F9 decision 6).
  /// Null falls back to [onNewWork].
  final VoidCallback? onNewWorkFromKeys;
  final List<inbox.Ask> asks;
  final AnswerAsk? onAnswer;
  final DateTime? now;

  /// The pull requests this thread shipped: the review head or the failing
  /// card at the top of its conversation (F5 decision 13).
  final PullsModel? pulls;

  /// Builds the handoff review for a plan (F6 decision 8). Null leaves a
  /// planning thread's handoff without the review it ends in.
  final HandoffBuilder? handoffFor;

  /// Builds a planning thread's plan handoff (external agents plan 5, task 7).
  /// Null leaves the header's control faint, saying the host has no factory.
  final PlanHandoffBuilder? planHandoffFor;

  @override
  State<ThreadPlace> createState() => ThreadPlaceState();
}

class ThreadPlaceState extends State<ThreadPlace> {
  /// The parent's transcript: the thread's own store, and the tree a child's
  /// state is read from (agent control, decision 2).
  late final StackStore _parentStore = widget.buildStore(widget.thread);

  /// The transcript this place draws: the parent's, or the named child's.
  late final StackStore _store = switch (widget.subagent) {
    null => _parentStore,
    final id => widget.childStoreFor?.call(widget.thread, id) ?? _parentStore,
  };

  /// The child's model, built once: it holds the label, the state and the two
  /// controls its screen offers.
  late final ChildThreadModel? _child = switch (widget.subagent) {
    null => null,
    final id => widget.childThreadFor?.call(
      widget.thread,
      id,
      _parentStore,
      _store,
    ),
  };

  /// The view state this thread's screen draws: the shell's, so Back to the
  /// parent's place returns to the position, selection and draft the person
  /// left there (supervision D3). It is never disposed here for the same
  /// reason: the shell releases it.
  late final ThreadViewState _view = widget.view;

  /// The child open beside this parent (supervision D3): one at a time, so a
  /// second selection releases the first child's own store and model before
  /// the next is built.
  _SideChild? _side;

  /// The inspector this thread's tabs read, built once so a rebuild does not
  /// rebuild five models (F9 decision 4).
  late final ThreadInspector? _inspector = widget.inspectorFor?.call(
    widget.thread.host,
    widget.thread,
    widget.subagent ?? 0,
  );
  ComposerModel? _composer;
  ShareModel? _share;
  HooksModel? _hooks;

  /// The external agent's model and effort for this session, when it runs on
  /// one: read once when the place opens and again when a turn ends.
  AgentOptionsModel? _options;

  /// The handoff this thread is the source of (agent-first Studio, tasks 7-8),
  /// read once when the place opens. Its own read is what draws the band, and it
  /// keeps each composer's draft because the band is the transcript's, not a
  /// second screen's.
  SourceHandoffModel? _handoff;

  /// The plan this thread hands to the factory (external agents plan 5, task
  /// 7), built the first time its control is pressed and kept for as long as
  /// the place is. Closing either sheet loses nothing: the plan, the
  /// specification and the selection are the model's.
  PlanHandoffModel? _planHandoff;

  @override
  void initState() {
    super.initState();
    _store.start();
    // The holder owns its five models, so it starts their first read: nothing
    // else would, and Changes would draw loading forever.
    _inspector?.start();
    _composer = widget.composerFor?.call(widget.thread, _view);
    // The composer's "@" menu searches the same files this thread's inspector
    // draws, so a mention is a path the person can see and the agent can open.
    _composer?.setFiles(_inspector?.files);
    // Every conversation's model and effort, Marshal's own included: read once
    // when the conversation opens, so the chips name the model it answers on
    // from the first answer. A session that offers none — a factory work item's
    // or an older daemon's — keeps the label it always had.
    _options = widget.agentOptionsFor?.call(widget.thread);
    unawaited(_options?.refresh());
    _share = widget.shareFor?.call(widget.thread.host, widget.thread.id);
    // A child is not the agent's own parent view, so no parent Hooks actions
    // are built for it. A live worker session (which carries an emptyMessage
    // for its waiting transcript) is its own conversation and keeps them.
    if (widget.subagent == null) {
      _hooks = widget.hooksFor?.call(widget.thread.host, widget.thread.id);
    }
    // The handoff this thread is the source of: read once here, and its answer
    // is what the transcript's band draws. A thread nothing was handed off from
    // reads an empty view, which draws no band at all.
    _handoff = widget.sourceHandoffFor?.call(widget.thread.host, widget.thread);
    _handoff?.addListener(_handoffChanged);
    unawaited(_handoff?.start());
    // A thread opened while its agent is mid-turn offers Steer and Stop from
    // the first frame, from the fleet's own report of the agent.
    _composer?.setRunning(_turnRunning);
    // The composer's chip names the session's own access, which only a read
    // reports: the first frame draws the composer's default until it lands.
    final composer = _composer;
    if (composer != null) unawaited(composer.refreshAccess());
    // A child the person had open beside this parent, restored by the shell
    // when Back returns from the child's own page (supervision D3): one
    // selected child, lazily obtained, and never the routed page's own.
    final side = widget.sideChild;
    if (side != null && widget.subagent == null) _side = _buildSide(side);
  }

  @override
  void didUpdateWidget(ThreadPlace oldWidget) {
    super.didUpdateWidget(oldWidget);
    final targetChanged =
        oldWidget.thread.host != widget.thread.host ||
        oldWidget.thread.id != widget.thread.id ||
        oldWidget.subagent != widget.subagent ||
        oldWidget.hooksFor != widget.hooksFor;
    if (targetChanged) {
      _hooks?.dispose();
      _hooks = null;
      if (widget.subagent == null) {
        _hooks = widget.hooksFor?.call(widget.thread.host, widget.thread.id);
      }
    }
    // The fleet's report of the agent is the session's own state: a turn that
    // ended (ready, idle or failed) confirms a requested stop, and one that is
    // running, or parked on a person, keeps Steer and Stop.
    if (oldWidget.thread.status != widget.thread.status) {
      _composer?.setRunning(_turnRunning);
      // A turn's end is one of the moments the agent's offered options are read
      // again: a model can change which effort levels exist.
      if (!_turnRunning) unawaited(_options?.refresh());
      // The chip is read again at a turn boundary: the mode a session commits
      // is announced as it happens, but the Studio's one place to re-read it
      // without a subscription is here, so a chip can be stale until the turn
      // ends (best-effort, per the plan's non-goal on switching mode).
      final composer = _composer;
      if (composer != null) unawaited(composer.refreshAccess());
    }
  }

  /// Whether the thread's agent is mid-turn, as the fleet reports it. A
  /// pending request means the turn is parked on a person, not finished.
  bool get _turnRunning =>
      widget.thread.status == model.ThreadStatus.running ||
      widget.thread.status == model.ThreadStatus.needsYou;

  /// The handoff's own read answered: its band is drawn from the view state the
  /// transcript already reads, so switching density or scrolling keeps it.
  void _handoffChanged() {
    final handoff = _handoff;
    if (!mounted || handoff == null) return;
    setState(() => _view.handoff = handoff.handoff);
  }

  /// Deletes this conversation, then leaves for its project (agent control,
  /// decision 5).
  ///
  /// The delete is the bridge's, so a failure is thrown back to the screen that
  /// asked, which shows the bridge's own words. A success is not undone by the
  /// fleet: the thread is dropped from it before the next index read, and the
  /// shell says so where the person lands.
  Future<void> _deleteConversation() async {
    final delete = widget.deleteSessionFor;
    if (delete == null) return;
    await delete(widget.thread.host, widget.thread.id);
    widget.onSessionDeleted?.call(widget.thread.host, widget.thread.id);
    widget.onOpen?.call(
      Place(
        PlaceKind.project,
        host: widget.thread.host,
        id: widget.thread.project,
      ),
    );
    widget.onNotice?.call('Agent deleted');
  }

  @override
  void dispose() {
    // The inspector's tab models and its state outlive no thread: they are
    // released before the store the screen was reading.
    _inspector?.dispose?.call();
    // The child beside the parent listens to the parent's store, so it is
    // released before the stores it reads (supervision D3). Its own store
    // stops following and is disposed; the parent's is borrowed, never
    // disposed here.
    _releaseSide();
    // The child's model listens to the parent's store, so it is released
    // before the stores it reads.
    _child?.dispose();
    _store
      ..stop()
      ..dispose();
    if (!identical(_parentStore, _store)) {
      _parentStore
        ..stop()
        ..dispose();
    }
    // The view state is the shell's, which releases it: the parent's place
    // must find it when Back returns (supervision D3).
    _composer?.dispose();
    _options?.dispose();
    _share?.dispose();
    _hooks?.dispose();
    _planHandoff?.dispose();
    _handoff?.removeListener(_handoffChanged);
    _handoff?.dispose();
    super.dispose();
  }

  /// Builds the one child open beside this parent: its borrowed store, its
  /// model and its own view state. Null when the host builds no child model,
  /// which is a place that offers no child to open in the first place.
  ///
  /// The child's view is its own: it starts at the parent's density, and its
  /// cursor, folds and following belong to this child alone (supervision D3).
  _SideChild? _buildSide(int id) {
    final buildModel = widget.childThreadFor;
    if (buildModel == null) return null;
    final thread = widget.thread;
    final owned = widget.childStoreFor?.call(thread, id);
    final store = owned ?? _parentStore;
    final view = ThreadViewState()..density = _view.density;
    final model = buildModel(thread, id, _parentStore, store);
    // A child's own store follows the child's own stream; the parent's is
    // already started, and starting it again opens nothing.
    owned?.start();
    return _SideChild(
      key: '${thread.host}/${thread.id}/$id',
      id: id,
      store: store,
      model: model,
      view: view,
      ownsStore: owned != null,
    );
  }

  /// Releases the child beside the parent: its model stops listening to the
  /// parent's tree, and its own store stops following and is disposed. A
  /// switch, a close and navigation all come here, and a late answer for the
  /// child before it can never draw on this screen: the disposed store drops
  /// it and the model's listener is gone (supervision D3).
  void _releaseSide() {
    _side?.release();
    _side = null;
  }

  /// Closes the child beside the parent: the person asked for the parent's
  /// conversation alone, or pressed Escape. The shell forgets the selection,
  /// so a later Back does not reopen it.
  void _closeSide() {
    if (_side == null) return;
    setState(_releaseSide);
    widget.onSideChild?.call(null);
  }

  /// Opens one child beside the parent (supervision D3): a roster row and a
  /// row that started a child both come here. One child at a time — an A→B
  /// switch releases A's own store and model first — and the shell remembers
  /// the selection, so Back from the child's own page restores it.
  ///
  /// Below the medium width there is no column for a child: it is one sheet,
  /// and the parent's conversation stays the one screen.
  Future<void> _openSubagent(int id) async {
    if (widget.subagent != null) return;
    if (MediaQuery.sizeOf(context).width < Layout.medium) {
      await _openSubagentSheet(id);
      return;
    }
    setState(() {
      _releaseSide();
      _side = _buildSide(id);
    });
    if (_side != null) widget.onSideChild?.call(id);
  }

  /// The child as one sheet, below the medium width (supervision D3): the
  /// sheet is the only place a child is drawn, so two are never open, and
  /// everything the child owns is released when the sheet closes.
  Future<void> _openSubagentSheet(int id) async {
    final side = _buildSide(id);
    if (side == null) return;
    try {
      await Sheet.show<void>(
        context,
        Sheet(
          title: 'Subagent',
          child: SizedBox(
            width: Layout.inspector,
            height: Layout.inspector,
            child: Builder(
              builder: (sheetContext) => LinkScope.carry(
                context,
                sheetContext,
                child: _sidePanel(
                  side,
                  onExpand: () => _expandSide(side, sheetContext),
                ),
              ),
            ),
          ),
        ),
      );
    } finally {
      side.release();
    }
  }

  /// Expands the child to its own routed page with the parent's breadcrumb
  /// (supervision D3): `Place.withSubagent` is that page, and a sheet the
  /// child was read in is closed first so the child it expanded is not left
  /// covered by itself.
  void _expandSide(_SideChild side, [BuildContext? sheetContext]) {
    if (sheetContext != null && Navigator.of(sheetContext).canPop()) {
      Navigator.of(sheetContext).maybePop();
    }
    widget.onOpen?.call(
      Place.withSubagent(
        host: widget.thread.host,
        id: widget.thread.id,
        subagent: side.id,
      ),
    );
  }

  /// The child panel beside the parent: its own plan, its own messages and
  /// its two controls, `Expand` opening the routed page and `Close` giving
  /// the parent's conversation the whole window back (supervision D3).
  Widget _sidePanel(
    _SideChild side, {
    VoidCallback? onExpand,
    VoidCallback? onClose,
  }) => ChildPanel(
    key: ValueKey('child-panel/${side.key}'),
    child: side.model,
    thread: widget.thread,
    view: side.view,
    now: widget.now,
    onExpand: onExpand,
    onClose: onClose,
  );

  /// The plan handoff this thread collects, built on its first press: a thread
  /// that is not planning never builds one, so no diff is read for it.
  PlanHandoffModel? get _plan {
    if (!widget.thread.planning) return null;
    return _planHandoff ??= widget.planHandoffFor?.call(
      widget.thread.host,
      widget.thread,
      () => finalAnswerOf(_store),
    );
  }

  /// Hands the plan this thread wrote to the factory: the sheet collects it,
  /// freezes it, and opens the review of what was frozen. The item the handoff
  /// created is opened, and this thread stays as it is — it can be handed off
  /// again.
  Future<void> _handToFactory(BuildContext context) async {
    final plan = _plan;
    final handoff = widget.handoffFor;
    if (plan == null || handoff == null) return;
    final item = await showPlanHandoffSheet(
      context,
      plan,
      host: widget.thread.host,
      review: (snapshot) =>
          reviewForPlan(handoff, widget.thread, plan, snapshot),
    );
    if (item == null || !context.mounted) return;
    widget.onOpen?.call(
      Place(PlaceKind.thread, host: widget.thread.host, id: item),
    );
  }

  @override
  Widget build(BuildContext context) {
    final composer = _composer;
    return ThreadScreen(
      thread: widget.thread,
      store: _store,
      view: _view,
      hooks: _hooks,
      asks: widget.asks,
      onAnswer: widget.onAnswer,
      onOpenWorkItem: widget.onOpen == null
          ? null
          : (host, id) =>
                widget.onOpen!(Place(PlaceKind.thread, host: host, id: id)),
      now: widget.now,
      // The child this screen shows, when the place names one (agent control,
      // decision 1): its breadcrumb, its state and its controls read the
      // parent's tree, and Back returns to the place that started it.
      child: _child,
      parentTitle: widget.thread.title,
      onBack: _child == null
          ? null
          : () => widget.onOpen?.call(
              Place(
                PlaceKind.thread,
                host: widget.thread.host,
                id: widget.thread.id,
              ),
            ),
      onOpenSubagent: widget.childThreadFor == null
          ? null
          : (subagentId) => unawaited(_openSubagent(subagentId)),
      // The child open beside the parent (supervision D3): its own plan,
      // messages and controls in the column beside the conversation, with
      // Expand opening its own routed page. Below the medium width the host
      // gives it the sheet instead, so no column is drawn there.
      side: _side == null
          ? null
          : _sidePanel(
              _side!,
              onExpand: widget.onOpen == null
                  ? null
                  : () => _expandSide(_side!),
              onClose: _closeSide,
            ),
      onCloseSubagent: _side == null ? null : _closeSide,
      // The hold the bridge reports, and the person's own toggle (agent
      // control, decision 6).
      held: widget.held,
      holdBy: widget.holdBy,
      onHold: widget.onHold,
      // Deleting is the shell's: it deletes on the host, drops the thread from
      // the fleet, and leaves for the project (agent control, decision 5).
      onDelete: widget.deleteSessionFor == null ? null : _deleteConversation,
      pull: _pull,
      pullActions: _pullActions(context),
      onMerge: _mergeFor(context),
      onSendBack: _pull == null || widget.pulls == null
          ? null
          : () => _sendBack(context),
      onNewWork: widget.onNewWork,
      onNewWorkFromKeys: widget.onNewWorkFromKeys,
      emptyMessage: widget.emptyMessage,
      // The panel beside the transcript, when a host built one (F9
      // decision 4). Null leaves the screen as it was before F9.
      inspector: _inspector?.state,
      inspectorBody: _inspector?.body,
      // Share mints this thread's status link on the host's client. Null
      // leaves the header's Share disabled (F7 decision 7).
      onShare: _share == null
          ? null
          : () => unawaited(showShareSheet(context, _share!)),
      // Stop ends the turn through the composer's own route. Hold is not
      // passed: no bridge route holds an agent, so the header would offer an
      // item that cannot work (f9-parity.md decision 2).
      onStop: _composer == null ? null : () => unawaited(_composer!.stop()),
      // The plan's handoff (external agents plan 5, task 7). Null on a host
      // with no factory, which the header's control says rather than hiding;
      // the screen computes the other reasons from the thread and its
      // transcript.
      onHandToFactory: widget.planHandoffFor == null
          ? null
          : () => unawaited(_handToFactory(context)),
      // The handoff's own links: the coordinated task it opened, one
      // assignment's thread, and the scoped retry a failed row offers. Null
      // leaves each out rather than drawing one that goes nowhere.
      onOpenHandoff: widget.onOpen,
      onOpenAssignment: widget.onOpen,
      onRetryAssignment: _handoff == null
          ? null
          : (id) => _handoff!.retryAssignment(id),
      composer: composer == null
          ? null
          : ThreadComposer(
              model: composer,
              view: _view,
              connection: _store,
              agentOptions: _options,
              agentTitle: (widget.thread.agent ?? '').trim().isEmpty
                  ? null
                  : widget.thread.agent,
              // A draft a drain kept or queued names its host, and the receipt
              // opens that host's own update (durable restart, plan 6 task 3).
              // Null on a build with nowhere to send the link.
              onOpenHost: widget.onOpen,
            ),
    );
  }

  /// The pull request this thread shipped, when it shipped one: the newest, so
  /// a reopened pull request is the one at the head.
  PullView? get _pull => widget.pulls?.forThread(widget.thread).firstOrNull;

  /// The failing card's actions: the one click, the caret and the rest.
  PrActions? _pullActions(BuildContext context) {
    final pull = _pull;
    final pulls = widget.pulls;
    if (pull == null || pulls == null) return null;
    return pullCardActions(context, pull: pull, model: pulls);
  }

  /// Merges the pull request, after the confirmation that names it.
  ///
  /// A factory item's merge is not offered: it needs the reviewed identity a
  /// pull record does not carry (F6). The review head draws it disabled.
  VoidCallback? _mergeFor(BuildContext context) {
    final pull = _pull;
    final pulls = widget.pulls;
    if (pull == null || pulls == null || pull.fromFactoryItem) return null;
    return () => unawaited(confirmMerge(context, pull: pull, model: pulls));
  }

  /// Sends the pull request back to this thread's own agent (decision 13).
  Future<void> _sendBack(BuildContext context) {
    final pull = _pull;
    final pulls = widget.pulls;
    if (pull == null || pulls == null) return Future.value();
    return sendBackToAgent(context, pull: pull, model: pulls);
  }
}

/// One child open beside its parent (supervision D3): the child's own store,
/// its model and the view state a person chose there, keyed by host, parent and
/// child so a switch releases the last one before the next is built.
///
/// The store is borrowed from the host that builds it; when the host builds
/// none, it is the parent's own, which is never disposed here. [release]
/// stops and disposes only a store this child owns, and drops the model's
/// listener on the parent's tree, so a late answer for the child before it can
/// never draw on the screen it was released from.
class _SideChild {
  _SideChild({
    required this.key,
    required this.id,
    required this.store,
    required this.model,
    required this.view,
    required this.ownsStore,
  });

  /// The host, parent and child this child is, as one key.
  final String key;

  /// The child's own numeric id, as the roster and the starting row name it.
  final int id;

  /// The child's transcript: its own store, or the parent's when the host
  /// builds none.
  final StackStore store;

  /// The child's model: its label, its state and its two controls.
  final ChildThreadModel model;

  /// The child's own view: its density, folds, cursor and following.
  final ThreadViewState view;

  /// Whether [store] is this child's own, so it is stopped and disposed on
  /// release. The parent's store is borrowed, and never disposed here.
  final bool ownsStore;

  /// Releases what this child owns and nothing it borrows.
  void release() {
    model.dispose();
    if (ownsStore) {
      store
        ..stop()
        ..dispose();
    }
    view.dispose();
  }
}

/// A project's conversation (agent-first Studio, task 2): the composer for
/// the project a selection, New or a link names, or the entry that resolves
/// one.
///
/// A conversation that names a root and no host, when two daemons list it,
/// offers the two host-qualified choices first (remote-studio F06): the
/// composer writes, and where it writes is not a guess.
///
/// The services come from [StudioScope.of]; what the shell keeps between
/// visits and its shared callbacks are passed in by the shell.
class ConversationPlace extends StatelessWidget {
  const ConversationPlace({
    super.key,
    required this.place,
    required this.nav,
    required this.navigation,
    required this.memory,
    required this.continueAt,
    required this.hostsOf,
    required this.hostOfProject,
    required this.openContinue,
    required this.openNewProject,
    required this.reread,
    required this.rememberForOperator,
    required this.openNewWorkItem,
  });

  final Place place;
  final NavModel nav;
  final PlaceNavigation navigation;

  /// What this window remembers between visits: the project selected last.
  final ProjectMemory memory;

  /// The place the daemon remembers the person was in, when this device has
  /// never opened that project (remote Studio plan 3, task 2).
  final SharedPlace? continueAt;

  /// Every host that lists the project at a root (remote-studio F06).
  final List<String> Function(String root) hostsOf;

  /// The host whose fleet lists a root (remote Studio plan 3).
  final String Function(String root) hostOfProject;

  /// Opens the place the daemon remembers the person was in.
  final void Function(SharedPlace place) openContinue;

  /// Opens the sheet that makes a project.
  final Future<void> Function(BuildContext context) openNewProject;

  /// Reads the fleet again.
  final Future<void> Function() reread;

  /// Records the place on the daemon as well as this device.
  final void Function({
    required String host,
    required String project,
    required String thread,
    String kind,
    String title,
  })
  rememberForOperator;

  /// Opens the handoff review with a prompt as the plan's starting text.
  final Future<void> Function(
    PlaceNavigation navigation,
    String host,
    String project,
    String prompt, {
    WorkingDraft? draft,
  })
  openNewWorkItem;

  /// One project's composer, and the place each answer opens.
  Widget _composer(
    String host,
    String root,
    NewWorkModel Function(String host, String project) build,
  ) => ComposerPlaceHost(
    host: host,
    project: root,
    buildNewWork: build,
    navigation: navigation,
    memory: memory,
    rememberForOperator: rememberForOperator,
    openNewWorkItem: openNewWorkItem,
  );

  @override
  Widget build(BuildContext context) {
    final services = StudioScope.of(context);
    final build = services.compose.newWorkFor;
    if (build == null) return plannedPlace(place, nav);
    final root = place.id;
    if (root != null) {
      final named = place.host;
      if (named == null) {
        final hosts = hostsOf(root);
        if (hosts.length > 1) {
          return HostChoice(
            root: root,
            hosts: hosts,
            subtitle: 'Choose the host this agent runs on.',
            onOpen: (host) =>
                navigation.go(Place.conversation(host: host, id: root)),
          );
        }
      }
      return _composer(named ?? hostOfProject(root), root, build);
    }
    // The entry with no project named: the one selected last when the fleet
    // still serves it, a selector when several could be meant, and Connect
    // repository when none is.
    final candidates = [
      for (final host in services.fleet.store.hosts)
        for (final project in services.fleet.store.projects(host: host.name))
          (host: host.name, root: project.root),
    ];
    final last = memory.lastProject;
    if (last != null) {
      for (final candidate in candidates) {
        if (candidate.host == last.host && candidate.root == last.project) {
          return _composer(candidate.host, candidate.root, build);
        }
      }
    }
    // A device that has never opened this project is offered the place the
    // daemon remembers the person was in (remote Studio plan 3, task 2), above
    // the projects it would otherwise have to choose between. It is offered
    // even when one project could be opened directly: resuming the thread the
    // person was reading is not the same as starting a new one in its project.
    final resume = continueAt;
    if (resume != null && last == null) {
      return _ConversationEntry(
        candidates: candidates,
        continueTo: resume,
        onContinue: () => openContinue(resume),
        onOpen: (host, root) =>
            navigation.go(Place.conversation(host: host, id: root)),
        onAddProject: services.compose.newProjectFor == null
            ? null
            : () => unawaited(openNewProject(context)),
        onRetry: reread,
      );
    }
    if (candidates.length == 1) {
      return _composer(candidates.single.host, candidates.single.root, build);
    }
    return _ConversationEntry(
      candidates: candidates,
      onOpen: (host, root) =>
          navigation.go(Place.conversation(host: host, id: root)),
      onAddProject: services.compose.newProjectFor == null
          ? null
          : () => unawaited(openNewProject(context)),
      onRetry: reread,
    );
  }
}

/// One project's composer, and the place each answer opens.
///
/// A started agent is remembered as the project's thread, so selecting that
/// project again resumes it; a "Work item" opens the handoff review, which is
/// what the new-work dialog did. A planning thread is an agent that plans
/// (external agents plan 5), so it opens the way a spawned agent's does.
///
/// The services come from [StudioScope.of]; what the shell keeps between
/// visits and its shared callbacks are passed in by the shell.
class ComposerPlaceHost extends StatelessWidget {
  const ComposerPlaceHost({
    super.key,
    required this.host,
    required this.project,
    required this.buildNewWork,
    required this.navigation,
    required this.memory,
    required this.rememberForOperator,
    required this.openNewWorkItem,
  });

  final String host;
  final String project;
  final NewWorkModel Function(String host, String project) buildNewWork;
  final PlaceNavigation navigation;

  /// What this window remembers between visits.
  final ProjectMemory memory;

  /// Records the place on the daemon as well as this device.
  final void Function({
    required String host,
    required String project,
    required String thread,
    String kind,
    String title,
  })
  rememberForOperator;

  /// Opens the handoff review with a prompt as the plan's starting text.
  final Future<void> Function(
    PlaceNavigation navigation,
    String host,
    String project,
    String prompt, {
    WorkingDraft? draft,
  })
  openNewWorkItem;

  @override
  Widget build(BuildContext context) {
    final services = StudioScope.of(context);
    final store = services.fleet.store;
    return ListenableBuilder(
      listenable: store,
      builder: (context, _) {
        if (store.awaitsRead(host)) {
          return const Padding(
            padding: EdgeInsets.all(Layout.pageSide),
            child: StateMessage.loading(),
          );
        }
        return _ComposerPlace(
          key: ValueKey('conversation/$host/$project'),
          host: host,
          project: project,
          build: buildNewWork,
          draftsFor: services.factory.draftsFor,
          now: store.now,
          onStarted: (host, root, agentId) {
            memory
              ..rememberProject(host, root)
              ..rememberThread(host, root, agentId);
            // The daemon keeps the same place, so a device that has never opened
            // this project is offered the thread the person just started (plan 3,
            // task 2). A thread the fleet does not list yet cannot be remembered
            // by navigation, so it is recorded here, where it is known.
            rememberForOperator(host: host, project: root, thread: agentId);
            navigation.go(Place(PlaceKind.thread, host: host, id: agentId));
          },
          onWorkItem: (host, root, prompt) =>
              openNewWorkItem(navigation, host, root, prompt),
          onSetUpModel: (host) => navigation.go(
            Place(PlaceKind.settings, section: 'connections', host: host),
          ),
          onOpenDraft: (host, root, draft) => openNewWorkItem(
            navigation,
            host,
            root,
            draft.content.plan,
            draft: draft,
          ),
          onOpenProject: (host, root) =>
              navigation.go(Place.conversation(host: host, id: root)),
        );
      },
    );
  }
}
