import 'dart:async';

import 'package:flutter/scheduler.dart';

import '../../model/age.dart';
import '../../model/backlog_model.dart';
import '../../model/drafts_model.dart' show DraftVersion;
import '../../model/expected_checks.dart';
import '../../model/marshal_access_model.dart';
import '../../model/place.dart' show automationsSections;
import '../../model/project_friction_model.dart';
import '../../model/project_model.dart';
import '../../model/project_recall_model.dart';
import '../../model/remove_project_model.dart';
import '../../model/section_model.dart' show SaveState;
import '../../model/thread_ref.dart' as threads;
import '../../model/work_item_model.dart' show WorkItemView;
import '../sections/unsaved_guard.dart';
import '../kit/kit.dart';
import 'backlog_tab.dart';
import 'board.dart';
import 'defaults_tab.dart';
import 'health_tab.dart';
import 'project_friction_view.dart';
import 'project_recall_view.dart';
import 'remove_project_sheet.dart';
import 'status.dart';

/// One project's page (F6 decision 12): its work, its backlog, its
/// automations, its defaults and its health.
///
/// Work is the factory's board of the project's items, then its agents and its
/// plan runs. The backlog is the ranked work that is not a plan yet, which a
/// person adds to, opens and starts. Defaults edits the project's settings and
/// saves them with the conditional write the bridge requires, asking before
/// leaving an unsaved edit. Health reports what the bridge can see and offers
/// discovery.
///
/// The line above the sections names what the section is for, and the page's
/// own header carries the project's name with its root, so two same-named
/// projects are told apart. A project that cannot be reached is called out
/// once, above the sections, whatever one is open.
///
/// The page takes the model and the views the shell holds and never fetches:
/// the factory store is the one reader of the item list (F6 decision 14), and
/// the model reads settings, health and runs behind its own interface (§5).
class ProjectPage extends StatefulWidget {
  const ProjectPage({
    super.key,
    required this.model,
    this.items = const [],
    this.agents = const [],
    this.sessions = const [],
    this.sessionsError,
    this.state,
    this.now,
    this.initialTab = 0,
    this.guard,
    this.onOpenItem,
    this.onOpenAgent,
    this.onOpenSession,
    this.onOpenRun,
    this.onOpenAutomations,
    this.onRetrySessions,
    this.onNewWork,
    this.backlog,
    this.onOpenDraft,
    this.observedChecks = const <ObservedCheck>[],
    this.access,
    this.hostLabel = 'local',
    this.recallFor,
    this.frictionFor,
    this.removeProjectFor,
    this.onRemoved,
    this.onOpenWork,
    this.removed = false,
  });

  final ProjectModel model;

  /// The project's work items, from the factory store, read as views.
  final List<WorkItemView> items;

  /// The project's agents, the factory's workers already left out (F6
  /// decision 13).
  final List<threads.ThreadRef> agents;

  /// The project's sessions, open first and then closed, each part newest
  /// first (P7 decision 8).
  final List<threads.ThreadRef> sessions;

  /// Why the session index could not list this project's sessions; null when
  /// it listed, or holds no group for it yet.
  final String? sessionsError;

  /// The page's data state, when it is not ready (§7).
  final StateKind? state;

  /// What a relative age is measured against.
  final DateTime? now;

  /// The tab to open: Work is 0, Backlog 1, Automations 2, Defaults 3,
  /// Health 4.
  final int initialTab;

  /// The shell's one guard. The page watches the model while it is mounted,
  /// so leaving with an unsaved edit asks first (design-system.md §9).
  final UnsavedGuard? guard;

  final void Function(WorkItemView item)? onOpenItem;
  final void Function(threads.ThreadRef agent)? onOpenAgent;
  final void Function(threads.ThreadRef session)? onOpenSession;
  final void Function(ProjectRun run)? onOpenRun;

  /// Opens the Automations place, at the tab [tab] names (its index into
  /// [automationsSections]) or at its first tab when it is null. Null leaves
  /// the summary without its link.
  final void Function(int? tab)? onOpenAutomations;

  /// Reads the project's sessions again, after the index failed to list them.
  final VoidCallback? onRetrySessions;

  /// Opens the Studio's new-work dialog for this project: the page's one
  /// primary action, "New" (design.md, "Starting work"). Null leaves the header
  /// without one rather than drawing a button that opens nothing.
  final VoidCallback? onNewWork;

  /// The project's backlog, from the shell. Null leaves the Backlog tab
  /// saying the bridge holds none rather than drawing a list that could only
  /// be empty.
  final BacklogModel? backlog;

  /// Opens the working draft a backlog entry was started as, the way the
  /// composer's Drafts menu opens one (plan 22). Null leaves the entry's
  /// sheet saying where the draft went.
  final void Function(DraftVersion draft)? onOpenDraft;

  /// The checks this project's recorded work has observed: the evidence the
  /// Defaults tab may offer beside the editor, never a requirement.
  final List<ObservedCheck> observedChecks;

  /// What Marshal's own session may do in this project's factory, for the
  /// Defaults tab's "What Marshal may do here" section. Null leaves the
  /// section out, so a host that wires no access never draws controls whose
  /// read could only fail.
  final MarshalAccessModel? access;

  /// The host this project's page is on. Shown beside the project on the
  /// project Recall view; defaults to "local".
  final String hostLabel;

  /// Builds the project Recall model for this page's host and project root.
  /// Null leaves "Search past work" out rather than opening a view
  /// that could not read.
  final ProjectRecallModel Function(String host, String root)? recallFor;

  /// Builds the project friction review model for this page's host and project
  /// root. Null leaves "Review harness friction" out rather than opening a view
  /// that could not read.
  final ProjectFrictionModel Function(String host, String root)? frictionFor;

  /// Builds one removal model for this project. Null leaves both ways to
  /// remove it off the page.
  final RemoveProjectModel Function()? removeProjectFor;

  /// Told the project's name once it has been removed from this Studio.
  final void Function(String name)? onRemoved;

  /// Opens Work, offered when this project was removed elsewhere while its
  /// page is open.
  final VoidCallback? onOpenWork;

  /// Whether this project is no longer listed in this Studio.
  final bool removed;

  @override
  State<ProjectPage> createState() => _ProjectPageState();
}

class _ProjectPageState extends State<ProjectPage> {
  static const _labels = [
    'Work',
    'Backlog',
    'Automations',
    'Defaults',
    'Health',
  ];

  /// What the line under the tab bar says about the section shown: one
  /// short line per label, in the design's own words (§8).
  static const _descriptions = [
    'The project\'s work items, its agents and its plan runs',
    'The ranked work that is not a plan yet',
    'The forge automations configured for this project',
    'What new agents of this project run as, and what a handoff inherits',
    'What the bridge can see about this project, and the discovery it offers',
  ];

  late int _tab = _clamped(widget.initialTab);

  /// The open sheet's project Recall model, bound to this page's host and
  /// project root. Built fresh for each opening and disposed when the sheet
  /// closes or the scope changes.
  ProjectRecallModel? _recall;

  /// The open sheet's navigator route, captured from the sheet's own subtree:
  /// the sheet is a route outside this page, so a scope change while it is up
  /// closes it rather than leaving it drawing the old scope on a disposed
  /// model.
  ModalRoute<dynamic>? _recallRoute;

  /// The open sheet's friction review model, bound to this page's host and
  /// project root and disposed when the sheet closes or the scope changes.
  ProjectFrictionModel? _friction;
  ModalRoute<dynamic>? _frictionRoute;

  String _scopeOf(ProjectPage page) => '${page.hostLabel}\n${page.model.root}';

  /// The tab that holds the project's settings, whose edit the header saves.
  static int get _defaultsTab => _labels.indexOf('Defaults');

  static int _clamped(int tab) =>
      tab < 0 ? 0 : (tab >= _labels.length ? _labels.length - 1 : tab);

  @override
  void initState() {
    super.initState();
    widget.model.addListener(_changed);
    widget.guard?.watch(widget.model);
    unawaited(widget.model.load());
    unawaited(widget.model.loadHealth());
    unawaited(widget.model.loadTrust());
    unawaited(widget.model.loadRuns());
    widget.access?.addListener(_changed);
    unawaited(widget.access?.load() ?? Future<void>.value());
    // The Backlog tab's count is the page's to draw, so the page hears the
    // backlog's read land: the tab that started it only rebuilds itself.
    widget.backlog?.addListener(_changed);
  }

  @override
  void didUpdateWidget(ProjectPage oldWidget) {
    super.didUpdateWidget(oldWidget);
    // The page can be rebuilt with another access model: the host may report
    // the project's id after the page was built, and the access model is keyed
    // by it (a model built with none can read nothing).
    if (oldWidget.access != widget.access) {
      oldWidget.access?.removeListener(_changed);
      widget.access?.addListener(_changed);
      unawaited(widget.access?.load() ?? Future<void>.value());
    }
    if (oldWidget.backlog != widget.backlog) {
      oldWidget.backlog?.removeListener(_changed);
      widget.backlog?.addListener(_changed);
    }
    // A project or host switch discards the old scope's search, results and
    // detail together with any reads still in flight, and closes the sheet an
    // old scope opened: it is a route of the navigator, so it would otherwise
    // keep drawing the previous project's snippets and text on a disposed
    // model.
    if (_scopeOf(oldWidget) != _scopeOf(widget)) {
      _closeRecall();
      _closeFriction();
    }
  }

  @override
  void dispose() {
    widget.guard?.unwatch(widget.model);
    widget.model.removeListener(_changed);
    widget.access?.removeListener(_changed);
    widget.backlog?.removeListener(_changed);
    _closeRecall();
    _closeFriction();
    super.dispose();
  }

  void _changed() {
    if (!mounted) return;
    // A model may notify from a build — the Backlog tab starts its read in
    // initState — so wait for the frame to end before marking the page dirty.
    if (SchedulerBinding.instance.schedulerPhase ==
        SchedulerPhase.persistentCallbacks) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted) setState(() {});
      });
      return;
    }
    setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final model = widget.model;
    final e = Ember.of(context);
    if (widget.removed) {
      return PageBody(
        title: model.name,
        subtitle: model.root,
        width: PageWidth.full,
        children: [
          StateMessage.empty(
            message: 'This project is no longer in this Studio.',
            action: widget.onOpenWork == null
                ? null
                : StateAction('Work', onTap: widget.onOpenWork!),
          ),
        ],
      );
    }
    return PageBody(
      title: model.name,
      subtitle: model.root,
      width: PageWidth.full,
      actions: _actions(),
      children: [
        if (widget.state == StateKind.unavailable) ...[
          // An unreachable project is called out once, above the sections,
          // whichever one is open (§7: unavailable replaces the content, so
          // there is no second copy beneath and nothing half-read).
          _stateMessage(StateKind.unavailable),
          const SizedBox(height: Space.s12),
        ],
        Tabs(
          tabs: [
            TabItem('Work', count: widget.items.length),
            TabItem('Backlog', count: _openBacklogCount),
            const TabItem('Automations'),
            const TabItem('Defaults'),
            const TabItem('Health'),
          ],
          index: _tab,
          onChanged: (index) => setState(() => _tab = index),
        ),
        const SizedBox(height: Space.s8),
        Text(_descriptions[_tab], style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s20),
        // A tab is a page of its own: a fresh subtree per tab keeps one tab's
        // open sheet and half-typed edit off the next. An unreachable project
        // shows the call-out above and nothing beneath it: the sections read
        // that project, so what they would draw is not what is there.
        KeyedSubtree(
          key: ValueKey(_tab),
          child: widget.state == StateKind.unavailable
              ? const SizedBox.shrink()
              : switch (_tab) {
                  0 => _work(context),
                  1 => _backlog(context),
                  2 => _automations(context),
                  3 => DefaultsTab(
                    model: model,
                    state: widget.state,
                    now: widget.now,
                    observedChecks: widget.observedChecks,
                    access: widget.access,
                    onRemove: widget.removeProjectFor == null
                        ? null
                        : () => unawaited(_openRemoveSheet()),
                  ),
                  _ => HealthTab(
                    model: model,
                    state: widget.state,
                    now: widget.now,
                  ),
                },
        ),
      ],
    );
  }

  /// The entries the Backlog tab's count names: what is not finished yet.
  /// Until the list has been read the count is unknown, not zero.
  int? get _openBacklogCount {
    final backlog = widget.backlog;
    if (backlog == null) return null;
    if (!backlog.loaded) return null;
    return backlog.entries
        .where((entry) => entry.state == 'open' || entry.state == 'started')
        .length;
  }

  /// The page's actions: New, which starts work in this project, and — while
  /// the Defaults tab holds an edit — Save.
  ///
  /// New is the page's one primary, and it comes first (§5). Save is plain:
  /// the page is for the project's work, and its settings document is edited
  /// on one tab of it.
  List<Widget> _actions() {
    final model = widget.model;
    final newWork = widget.onNewWork;
    final saving = model.saveState == SaveState.saving;
    // On a phone under the shell the bar's controls are icon buttons, so the
    // page's two lookups sit behind one, beside the title.
    final phone =
        TopBarScope.maybeOf(context) != null &&
        MediaQuery.sizeOf(context).width < Layout.narrow;
    final removeChoice = widget.removeProjectFor == null
        ? null
        : MenuChoice(
            'Remove from Studio…',
            'Takes it off every page, for everyone',
            onSelect: () => unawaited(_openRemoveSheet()),
          );
    final lookups = [
      if (widget.recallFor != null)
        MenuChoice(
          'Search past work',
          'What was done in this project before',
          onSelect: _openRecall,
        ),
      if (widget.frictionFor != null)
        MenuChoice(
          'Review harness friction',
          'Where the agents struggled here',
          onSelect: _openFriction,
        ),
      ?removeChoice,
    ];
    Widget ellipsis() => Menu(
      icon: true,
      wide: true,
      alignEnd: true,
      choices: phone ? lookups : [removeChoice!],
      anchor: (context, toggle) =>
          IconBtn(Glyphs.ellipsis, tooltip: 'Project actions', onTap: toggle),
    );
    return [
      // Under the shell the bar has the one New, which starts work in this
      // project too.
      if (newWork != null && TopBarScope.maybeOf(context) == null)
        Btn.primary('New', icon: Glyphs.plus, onTap: newWork),
      if (phone && lookups.isNotEmpty) ellipsis(),
      // On a wide window the two lookups are buttons of their own, so the
      // project actions' ••• carries what has no button there: removing the
      // project, on every tab (plan task 3, step 2).
      if (!phone && removeChoice != null) ellipsis(),
      if (!phone && widget.recallFor != null)
        Btn('Search past work', icon: Glyphs.search, onTap: _openRecall),
      if (!phone && widget.frictionFor != null)
        Btn('Review harness friction', onTap: _openFriction),
      if (_tab == _defaultsTab)
        Btn(
          saving ? 'Saving…' : 'Save',
          onTap: model.dirty && !saving ? () => unawaited(model.save()) : null,
          reason: model.dirty ? null : 'Nothing has changed',
        ),
    ];
  }

  /// Removes this project from the Studio after one confirmation. An unsaved
  /// edit on *Defaults* is asked about first, with the shell's guard, so the
  /// sheet never opens over an edit that was not settled.
  Future<void> _openRemoveSheet() async {
    final build = widget.removeProjectFor;
    if (build == null) return;
    final guard = widget.guard;
    if (guard != null && !await guard.confirm(context)) return;
    if (!mounted) return;
    final removal = build();
    await showRemoveProjectSheet(
      context,
      removal,
      name: widget.model.name,
      onOpenItem: (id) {
        for (final item in widget.items) {
          if (item.id != id) continue;
          widget.onOpenItem?.call(item);
          return;
        }
      },
      onRemoved: () => widget.onRemoved?.call(widget.model.name),
    );
    removal.dispose();
  }

  /// Opens the read-only project Recall view under this page's host and
  /// project. Each opening gets a fresh model, so the sheet starts with an
  /// empty field and the closed sheet keeps no phrase, results or fetched
  /// transcript text in memory; the model is disposed when the sheet closes.
  void _openRecall() {
    final build = widget.recallFor;
    if (build == null) return;
    _closeRecall();
    final recall = build(widget.hostLabel, widget.model.root);
    _recall = recall;
    unawaited(
      Sheet.show<void>(
        context,
        Sheet(
          title: 'Search past work',
          fullHeightNarrow: true,
          child: Builder(
            builder: (sheetContext) {
              // The sheet's own subtree knows its route; the page does not.
              if (identical(_recall, recall)) {
                _recallRoute = ModalRoute.of(sheetContext);
              }
              return ProjectRecallView(
                model: recall,
                hostLabel: widget.hostLabel,
                projectLabel: widget.model.name,
                now: widget.now,
              );
            },
          ),
        ),
      ).whenComplete(() {
        if (identical(_recall, recall)) {
          _recall = null;
          _recallRoute = null;
          recall.dispose();
        }
      }),
    );
  }

  /// Closes the open project Recall sheet, if any, and disposes its model so
  /// no stale snippets or transcript text stay on screen and pending reads
  /// are invalidated.
  void _closeRecall() {
    final recall = _recall;
    final route = _recallRoute;
    _recall = null;
    _recallRoute = null;
    recall?.dispose();
    _removeSheetRoute(route);
  }

  /// Opens the read-only harness friction review under this page's host and
  /// project. Each opening gets a fresh model, so the sheet starts with a
  /// fresh review and the closed sheet keeps no excerpt text in memory; the
  /// model is disposed when the sheet closes.
  void _openFriction() {
    final build = widget.frictionFor;
    if (build == null) return;
    _closeFriction();
    final friction = build(widget.hostLabel, widget.model.root);
    _friction = friction;
    unawaited(
      Sheet.show<void>(
        context,
        Sheet(
          title: 'Review harness friction',
          fullHeightNarrow: true,
          child: Builder(
            builder: (sheetContext) {
              if (identical(_friction, friction)) {
                _frictionRoute = ModalRoute.of(sheetContext);
              }
              return ProjectFrictionView(
                model: friction,
                hostLabel: widget.hostLabel,
                projectLabel: widget.model.name,
              );
            },
          ),
        ),
      ).whenComplete(() {
        if (identical(_friction, friction)) {
          _friction = null;
          _frictionRoute = null;
          friction.dispose();
        }
      }),
    );
  }

  /// Closes the open friction review sheet, if any, and disposes its model so
  /// no stale evidence or excerpt text stay on screen and pending reads are
  /// invalidated.
  void _closeFriction() {
    final friction = _friction;
    final route = _frictionRoute;
    _friction = null;
    _frictionRoute = null;
    friction?.dispose();
    _removeSheetRoute(route);
  }

  /// Removes a sheet route that lives outside this subtree. Removal is
  /// deferred to the end of the frame: a scope change arrives during
  /// didUpdateWidget (a build), and the navigator cannot be mutated mid-build.
  void _removeSheetRoute(ModalRoute<dynamic>? route) {
    if (route == null || !route.isActive) return;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final navigator = route.navigator;
      if (route.isActive && navigator != null) {
        navigator.removeRoute(route);
      }
    });
  }

  /// The backlog: the ranked work that is not a plan yet, or — when the shell
  /// wired none — the one line saying so.
  Widget _backlog(BuildContext context) {
    final state = widget.state;
    // Unavailable is the page's one call-out above the tabs; the tab draws
    // its content, never a second copy.
    if (state != null &&
        state != StateKind.stale &&
        state != StateKind.unavailable) {
      return _stateMessage(state);
    }
    final backlog = widget.backlog;
    if (backlog == null) {
      return StateMessage.unavailable(
        host: widget.model.name,
        lastSeen: relativeAge(widget.model.lastRead, _now),
      );
    }
    return BacklogTab(
      backlog: backlog,
      state: state,
      now: widget.now,
      readAt: widget.model.lastRead,
      onOpenDraft: widget.onOpenDraft,
      onOpenItem: widget.onOpenItem == null
          ? null
          : (id) {
              for (final item in widget.items) {
                if (item.id == id) {
                  widget.onOpenItem!(item);
                  return;
                }
              }
            },
    );
  }

  /// Work: the factory's board, then the project's agents and its plan runs.
  Widget _work(BuildContext context) {
    final state = widget.state;
    // Unavailable is the page's one call-out above the tabs; the tab draws
    // its content, never a second copy.
    if (state != null &&
        state != StateKind.stale &&
        state != StateKind.unavailable) {
      return _stateMessage(state);
    }
    final e = Ember.of(context);
    final model = widget.model;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (state == StateKind.stale) ...[
          StateMessage.stale(age: relativeAge(model.lastRead, _now)),
          const SizedBox(height: Space.s16),
        ],
        ProjectBoard(items: widget.items, onOpen: widget.onOpenItem),
        const SizedBox(height: Space.s20),
        Label('Agents', count: widget.agents.length),
        const SizedBox(height: Space.s8),
        if (widget.agents.isEmpty)
          Text(
            'No agent is running in this project.',
            style: e.small.tint(e.muted),
          )
        else
          Rows([
            for (final agent in widget.agents)
              RowItem(
                name: agent.title,
                description: agent.headline.trim().isEmpty
                    ? 'Agent ${agent.id}'
                    : agent.headline.trim(),
                value: threadStatusOf(agent.status).word,
                onTap: widget.onOpenAgent == null
                    ? null
                    : () => widget.onOpenAgent!(agent),
              ),
          ]),
        const SizedBox(height: Space.s20),
        Label('Other agents', count: widget.sessions.length),
        const SizedBox(height: Space.s8),
        _sessions(context),
        const SizedBox(height: Space.s20),
        Label('Plan runs', count: model.runs.length),
        const SizedBox(height: Space.s8),
        _runs(context),
      ],
    );
  }

  /// The project's plan runs: each one's agent, what it is doing and how far
  /// it has got.
  Widget _runs(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    if (model.runsError != null) {
      return StateMessage.error(
        message: model.runsError!,
        retry: StateAction(
          'Read the runs again',
          onTap: () => unawaited(model.loadRuns()),
        ),
      );
    }
    if (model.runsLoading && model.runs.isEmpty) {
      return const StateMessage.loading(lines: 2);
    }
    if (model.runs.isEmpty) {
      return Text(
        'No plan run has been started in this project.',
        style: e.small.tint(e.muted),
      );
    }
    return Rows([
      for (final run in model.runs)
        RowItem(
          name: run.name.isEmpty ? run.agentID : run.name,
          description: run.line,
          value: run.progress,
          mono: run.name.isEmpty,
          onTap: widget.onOpenRun == null ? null : () => widget.onOpenRun!(run),
        ),
    ]);
  }

  /// The project's sessions: open first, then closed, each part newest first
  /// (P7 decision 8). A root whose listing failed says so above the rows it
  /// still has, and a group with no rows is one sentence.
  Widget _sessions(BuildContext context) {
    final e = Ember.of(context);
    final error = widget.sessionsError;
    final sessions = widget.sessions;
    final retry = widget.onRetrySessions;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (error != null) ...[
          StateMessage.error(
            message: error,
            retry: StateAction('Try again', onTap: retry ?? () {}),
          ),
          if (sessions.isNotEmpty) const SizedBox(height: Space.s12),
        ] else if (sessions.isEmpty)
          Text(
            'Other agents started with marshal in this project appear here.',
            style: e.small.tint(e.muted),
          ),
        if (sessions.isNotEmpty)
          Rows([
            for (final session in sessions)
              RowItem(
                name: session.title,
                description: _sessionDescription(session),
                onTap: widget.onOpenSession == null
                    ? null
                    : () => widget.onOpenSession!(session),
              ),
          ]),
      ],
    );
  }

  /// What a session's row says: whether it is open or closed, how long ago it
  /// was last active, and — when the index said — how many messages it holds.
  String _sessionDescription(threads.ThreadRef session) => [
    session.closed ? 'Closed' : 'Open',
    relativeAge(session.lastActive, _now),
    ?_messageCount(session.messageCount),
  ].join(' · ');

  /// A session's transcript length in words, or null when the index carried
  /// no count: a row that does not know says nothing about messages.
  static String? _messageCount(int? count) => switch (count) {
    null => null,
    1 => '1 message',
    final n => '$n messages',
  };

  /// The automations as they are configured, read-only until F7's place is
  /// what the project links to.
  Widget _automations(BuildContext context) {
    final state = widget.state;
    // Unavailable is the page's one call-out above the tabs; the tab draws
    // its content, never a second copy.
    if (state != null &&
        state != StateKind.stale &&
        state != StateKind.unavailable) {
      return _stateMessage(state);
    }
    final e = Ember.of(context);
    final automations = widget.model.automations;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (state == StateKind.stale) ...[
          StateMessage.stale(age: relativeAge(widget.model.lastRead, _now)),
          const SizedBox(height: Space.s16),
        ],
        Label('Automations'),
        const SizedBox(height: Space.s8),
        if (automations == null)
          Text(
            'No forge automation is configured for this project.',
            style: e.small.tint(e.muted),
          )
        else
          Rows([
            RowItem(
              name: 'Review bot',
              description: automations.reviewBotRepo.isEmpty
                  ? 'Reviews this project\'s pull requests'
                  : 'Reviewing ${automations.reviewBotRepo}',
              value: _onOff(automations.reviewBotOn),
            ),
            RowItem(
              name: 'CI fixer',
              description: automations.ciFixerBranches.isEmpty
                  ? 'Fixes failing checks on watched branches'
                  : 'Watching ${automations.ciFixerBranches.join(', ')}',
              value: _onOff(automations.ciFixerOn),
            ),
            RowItem(
              name: 'Auto fix',
              description: 'Fixes a failing check without being asked',
              value: _onOff(automations.autoFix),
            ),
          ]),
        // What the project actually has, each row opening the editor that owns
        // it (F9 decision 1). A section with nothing is absent entirely, so the
        // tab never grows an empty heading.
        ..._schedules(context),
        ..._watches(context),
        ..._intake(context),
        const SizedBox(height: Space.s16),
        if (widget.onOpenAutomations != null)
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Open automations',
              icon: Glyphs.arrow_right,
              onTap: () => widget.onOpenAutomations!(null),
            ),
          ),
      ],
    );
  }

  /// The schedules this project owns, each opening its row on the Schedules
  /// tab of the Automations place.
  List<Widget> _schedules(BuildContext context) {
    final schedules = widget.model.automationSchedules;
    if (schedules.isEmpty) return const [];
    return [
      const SizedBox(height: Space.s16),
      Label('Schedules', count: schedules.length),
      const SizedBox(height: Space.s8),
      Rows([
        for (final schedule in schedules)
          RowItem(
            name: schedule.name.isEmpty ? schedule.id : schedule.name,
            description: schedule.cron.isEmpty ? 'No cron yet' : schedule.cron,
            value: _scheduleState(schedule),
            onTap: _openAutomationsAt('schedules'),
          ),
      ]),
    ];
  }

  /// The watches this project's agents started, each opening its row on the
  /// Watches tab of the Automations place.
  List<Widget> _watches(BuildContext context) {
    final watches = widget.model.automationWatches;
    if (watches.isEmpty) return const [];
    return [
      const SizedBox(height: Space.s16),
      Label('Watches', count: watches.length),
      const SizedBox(height: Space.s8),
      Rows([
        for (final watch in watches)
          RowItem(
            name: watch.name,
            description: _watchAbout(watch),
            value: _watchState(watch),
            onTap: _openAutomationsAt('watches'),
          ),
      ]),
    ];
  }

  /// The issue intake this project registered: the repository it watches and
  /// the labels an issue must carry. It is a fact, not a second editor —
  /// connecting a repository is what registers one (F9 decision 1).
  List<Widget> _intake(BuildContext context) {
    final model = widget.model;
    final repo = model.repoID;
    if (repo.isEmpty) return const [];
    final labels = model.intakeLabels;
    return [
      const SizedBox(height: Space.s16),
      const Label('Issue intake'),
      const SizedBox(height: Space.s8),
      Rows([
        RowItem(
          name: repo,
          mono: true,
          description: labels.isEmpty
              ? 'Every issue in this repository'
              : 'Issues labelled ${labels.join(', ')}',
        ),
      ]),
    ];
  }

  /// A row's tap: the Automations place at the tab named [section], or null
  /// when the page has no way there.
  VoidCallback? _openAutomationsAt(String section) {
    final open = widget.onOpenAutomations;
    if (open == null) return null;
    final index = automationsSections.indexOf(section);
    return () => open(index < 0 ? null : index);
  }

  /// Where a schedule stands: paused, never run, or what its last run
  /// answered — the words the Schedules section uses.
  static String _scheduleState(Schedule schedule) {
    if (!schedule.enabled) return 'Paused';
    final result = schedule.lastResult ?? '';
    return result.isEmpty ? 'Never run' : result;
  }

  /// What a watch watches: the agent that started it, its kind and its
  /// condition — the words the Watches section uses.
  static String _watchAbout(WatchInfo watch) {
    final who = watch.agentID == 'studio'
        ? 'The bridge'
        : 'Agent ${watch.agentID}';
    final what = watch.kind.isEmpty ? 'a watch' : watch.kind;
    final condition = watch.condition ?? '';
    return condition.isEmpty ? '$who · $what' : '$who · $what · $condition';
  }

  /// Where a watch stands, in the Watches section's one word.
  static String _watchState(WatchInfo watch) => switch (watch.state) {
    'watching' => 'Watching',
    'fired' => 'Tripped',
    'stopped' => 'Stopped',
    'error' => 'Failed',
    _ => watch.state.isEmpty ? 'Unknown' : watch.state,
  };

  DateTime get _now => widget.now ?? DateTime.now();

  static String _onOff(bool? value) => switch (value) {
    true => 'On',
    false => 'Off',
    null => 'Not set',
  };

  Widget _stateMessage(StateKind state) {
    final retry = StateAction(
      'Read the project again',
      onTap: () => unawaited(widget.model.load()),
    );
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 5),
      StateKind.empty => StateMessage.empty(
        message:
            'This project has no work yet: a work item or a plan run '
            'appears here as soon as one starts.',
        action: retry,
      ),
      StateKind.error => StateMessage.error(
        message: widget.model.error ?? 'The project could not be read.',
        retry: retry,
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.unavailable => StateMessage.unavailable(
        host: widget.model.name,
        lastSeen: relativeAge(widget.model.lastRead, _now),
        action: retry,
      ),
      StateKind.stale => StateMessage.stale(
        age: relativeAge(widget.model.lastRead, _now),
      ),
      StateKind.planned => StateMessage.planned(
        name: 'The project page',
        note: 'Not built yet',
      ),
    };
  }
}
