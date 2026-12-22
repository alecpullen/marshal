import 'dart:async';

import '../../model/child_thread_model.dart';
import '../../model/composer_model.dart';
import '../../model/factory_store.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/inbox_model.dart';
import '../../model/marshal_activity.dart' show MarshalAuditSource;
import '../../model/marshal_blocker.dart' show buildMarshalBlocker;
import '../../model/marshal_cards.dart';
import '../../model/marshal_model.dart';
import '../../model/marshal_proposal.dart';
import '../../model/marshal_reference.dart';
import '../../model/marshal_supervisor.dart';
import '../../model/marshal_work.dart'
    show
        MarshalReadiness,
        MarshalSubmissionLink,
        MarshalWork,
        MarshalWorkItem,
        MarshalWorkWorker;
import '../../model/nav_model.dart';
import '../../model/place.dart';
import '../../model/parked_transcript_store.dart'
    show MarshalWorkerAvailability, MarshalWorkerRef;
import '../../model/place_host.dart' show placeHost;
import '../../model/pulls_model.dart';
import '../../model/queue_model.dart';
import '../../model/session_access_model.dart';
import '../../model/session_overview.dart';
import '../../model/stack_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../kit/kit.dart';
import '../marshal/blocker_detail.dart';
import '../marshal/conversation_card.dart';
import '../marshal/marshal_place.dart';
import '../marshal/reference_picker.dart';
import '../marshal/supervisor_overview.dart' show SupervisorCurrentTask;
import '../marshal/supervisor_panel.dart' show SupervisorPanelMemory;
import '../marshal/worker_detail.dart';
import '../scope/studio_scope.dart';
import '../shell/placeholder.dart';
import '../shell/shell.dart' show ChildThreadBuilder, PlaceNavigation;
import '../thread/child_panel.dart';
import '../thread/thread_composer.dart';
import '../thread/transcript.dart' show Transcript;

/// Marshal's destination (agent-first Studio, task 5): the host-local
/// conversation, its recent tasks and New, and the read-only attention
/// result.
///
/// The host is the link's own when it names one — a task lives on one daemon,
/// so the same id elsewhere is a different task — and the sidebar's switcher
/// scope otherwise. Neither is invented: a fleet that lists no host leaves
/// the place planned rather than reading a daemon nobody named.
///
/// The services come from [StudioScope.of]; the text *Ask Marshal* put in a
/// draft's composer, its typed reference, the audit records and the shell's
/// frozen factories are passed in by the shell.
class MarshalPlaceHost extends StatefulWidget {
  const MarshalPlaceHost({
    super.key,
    required this.place,
    required this.nav,
    required this.navigation,
    required this.about,
    required this.references,
    required this.audit,
    required this.panelMemory,
    required this.openMarshalAbout,
    required this.openApproveTogether,
    required this.queueFor,
    required this.canonicalProjectId,
    required this.canonicalProjectIdForRepo,
    required this.soleHostOf,
  });

  final Place place;
  final NavModel nav;
  final PlaceNavigation navigation;

  /// The text *Ask Marshal* put in a draft's composer, by draft or task id
  /// (factory-manager design D10).
  final Map<String, String> about;

  /// The typed reference *Ask Marshal* or *Discuss with Marshal* attaches
  /// with that draft or task (supervisor design D3).
  final Map<String, MarshalReference> references;

  /// Each host's accessible who-did-what audit records the last read
  /// answered: the supervisor's Activity view.
  final List<MarshalAuditSource> audit;

  /// The supervisor panel's tab and Activity row focus for each
  /// conversation, kept by the shell so returning after a place change
  /// reopens the tab (supervisor design D1).
  final SupervisorPanelMemory Function(Place place, String host) panelMemory;

  /// Opens Marshal about one reference.
  final void Function({
    required String host,
    required String text,
    required MarshalReference reference,
  })
  openMarshalAbout;

  /// Confirms one reviewed proposal, confined to the exact set the review
  /// approved (plan 06-proposals task 2).
  final Future<void> Function(
    String host,
    String? submissionID, {
    MarshalReviewedSet? reviewed,
    Future<List<String>> Function()? recheck,
  })
  openApproveTogether;

  /// [host]'s queue, or null when this build wires none.
  final QueueModel? Function(String host) queueFor;

  /// The canonical project id of [root] on [host], from the fleet's own
  /// project status, or empty when no project names one.
  final String Function(String host, String root) canonicalProjectId;

  /// The canonical project id of the project whose registered repo is
  /// [repoID] on [host], or empty when no project names that repo.
  final String Function(String host, String repoID) canonicalProjectIdForRepo;

  /// The one host that lists the project at [root], or null when none or
  /// several do.
  final String? Function(String root) soleHostOf;

  @override
  State<MarshalPlaceHost> createState() => _MarshalPlaceHostState();
}

class _MarshalPlaceHostState extends State<MarshalPlaceHost> {
  /// The host the sidebar's switcher has in scope, as the supervisor's
  /// selected hosts read it when the scope is derived.
  String? _sidebarHost;

  /// The supervisor factory for the scope, kept while its stores and selected
  /// host are the same so a rebuild does not recreate the supervisor.
  MarshalSupervisor Function(MarshalModel model)? _supervisorFactory;
  Object? _supervisorFactoryKey;

  @override
  Widget build(BuildContext context) {
    final services = StudioScope.of(context);
    final build = services.marshal.marshalFor;
    if (build == null) return plannedPlace(widget.place, widget.nav);
    final host =
        widget.place.host ??
        placeHost(services.fleet.store.hosts, widget.navigation.host);
    if (host == null) return plannedPlace(widget.place, widget.nav);
    return _MarshalRegion(
      key: ValueKey('marshal/$host'),
      host: host,
      taskId: widget.place.id,
      draft: widget.place.draft,
      about: widget.about[widget.place.draft ?? widget.place.id],
      reference: widget.references[widget.place.draft ?? widget.place.id],
      build: build,
      canApprove: services.marshal.canApproveMarshal,
      supervisorFor: _supervisorFor(context, widget.navigation),
      panelMemory: widget.panelMemory(widget.place, host),
      threadStore: services.fleet.threadStore,
      composerFor: services.compose.composerFor,
      childStoreFor: services.fleet.subagentStore,
      childThreadFor: services.fleet.childThreadFor,
      navigation: widget.navigation,
      now: services.fleet.store.now,
      more: () => _marshalMoreReferences(context),
      inbox: services.attention.inbox,
      factory: services.factory.factory,
      pulls: services.attention.pulls,
      audit: widget.audit,
      identityOf: (host) => _marshalIdentityOf(context, host),
      onDiscuss: (item) {
        final itemHost = item.host.trim().isEmpty ? host : item.host.trim();
        widget.openMarshalAbout(
          host: itemHost,
          text: MarshalModel.askAboutText(title: item.title),
          reference: MarshalReference(
            kind: MarshalReferenceKind.item,
            host: itemHost,
            projectId: item.projectId,
            resourceId: item.id,
            name: item.title,
          ),
        );
      },
      // The review's approval is the one action that leaves Marshal for the
      // Floor's sheet, confined to the exact set the review approved: it
      // never widens to the host's other drafts (plan 06-proposals task 2).
      onApproveProposal: (proposal, set) => unawaited(
        widget.openApproveTogether(
          proposal.host.trim().isEmpty ? host : proposal.host.trim(),
          proposal.submissionId,
          reviewed: set,
        ),
      ),
    );
  }

  /// The scoped supervisor for one host's conversation (supervisor design
  /// D1-D2), built from the stores that already read each host: the project
  /// store, the fleet's asks, the pull requests and each host's queue. Null
  /// when this build wires no project or pull store, so the panel falls back
  /// to what the conversation alone read rather than a snapshot that could
  /// only be empty.
  MarshalSupervisor Function(MarshalModel model)? _supervisorFor(
    BuildContext context,
    PlaceNavigation navigation,
  ) {
    _sidebarHost = navigation.host;
    final services = StudioScope.of(context);
    final factory = services.factory.factory;
    final pulls = services.attention.pulls;
    if (factory == null || pulls == null) return null;
    final key = (factory, pulls, services.attention.inbox, navigation.host);
    if (_supervisorFactoryKey == key && _supervisorFactory != null) {
      return _supervisorFactory;
    }
    _supervisorFactoryKey = key;
    return _supervisorFactory = (model) => MarshalSupervisor(
      model: model,
      factory: factory,
      fleet: services.fleet.store,
      inbox: services.attention.inbox,
      pulls: pulls,
      queues: const [],
      queuesFor: () => _supervisorQueues(context),
      identityOf: (host) => _marshalIdentityOf(context, host),
      bindings: () => _marshalBindings(context),
      selectedHosts: () {
        final host = _sidebarHost;
        return host == null
            ? [for (final host in services.fleet.store.hosts) host.name]
            : [host];
      },
      now: () => services.fleet.store.now,
    );
  }

  /// Each host's queue as the supervisor reads its lanes: the Floor's own
  /// queue model, read through its own route. Empty when this build wires no
  /// queue.
  List<SupervisorQueue> _supervisorQueues(BuildContext context) {
    final services = StudioScope.of(context);
    if (services.factory.queueFor == null) return const [];
    final queues = <SupervisorQueue>[];
    for (final host in services.fleet.store.hosts) {
      final queue = widget.queueFor(host.name);
      if (queue == null) continue;
      queues.add(SupervisorQueue(host: host.name, queue: queue));
    }
    return queues;
  }

  /// The operator's readable project bindings, each by its owner and the
  /// project's canonical id: what a scope resolves against, so a project the
  /// daemon did not mint an id for is left out rather than guessed.
  List<MarshalBinding> _marshalBindings(BuildContext context) {
    final store = StudioScope.of(context).fleet.store;
    final bindings = <MarshalBinding>[];
    for (final host in store.hosts) {
      for (final project in store.projects(host: host.name)) {
        final id = SessionAccessModel.factoryId(project);
        if (id == null || id.trim().isEmpty) continue;
        bindings.add(
          MarshalBinding(
            host: host.name,
            projectId: id.trim(),
            projectRoot: project.root,
            readable: project.available,
            reason: project.error,
          ),
        );
      }
    }
    return bindings;
  }

  /// Which daemon one host alias reaches, as the supervisor proves it: an
  /// alias is transport, and one that cannot be proven stays unproven rather
  /// than widening to every host.
  Future<MarshalDaemonIdentity> _marshalIdentityOf(
    BuildContext context,
    String host,
  ) async {
    try {
      final info = await StudioScope.of(context).attention.inbox
          .client(host)
          .daemon();
      final instance = (info.instanceID ?? '').trim();
      if (instance.isEmpty) {
        return MarshalDaemonIdentity.unproven('$host did not name its daemon');
      }
      return MarshalDaemonIdentity(instance);
    } catch (error) {
      return MarshalDaemonIdentity.unproven(describeFailure(error));
    }
  }

  /// The further references the picker offers from the authorized reads
  /// this screen already holds: the host's pending intake submissions,
  /// resolved through the project whose registered repo they name, and the
  /// pull requests' checks on the host that holds each pull request
  /// (supervisor design D3). The picker still offers only references the
  /// conversation's scope already allows; nothing here fetches, grants or
  /// widens a scope.
  List<MarshalReference> _marshalMoreReferences(BuildContext context) {
    final services = StudioScope.of(context);
    final references = <MarshalReference>[];
    for (final host in services.fleet.store.hosts) {
      for (final item in services.fleet.store.inbox(host: host.name)) {
        final submission = item.submission;
        if (submission == null) continue;
        final id = submission.id.trim();
        if (id.isEmpty) continue;
        final projectId = widget.canonicalProjectIdForRepo(
          host.name,
          submission.repoID,
        );
        if (projectId.isEmpty) continue;
        references.add(
          MarshalReference(
            kind: MarshalReferenceKind.submission,
            host: host.name,
            projectId: projectId,
            resourceId: id,
            name: submission.title,
          ),
        );
      }
    }
    // A check is named by its pull request's record id and the check's own
    // name: two pull requests in one project can carry the same check name,
    // so the record id keeps their typed identities apart.
    for (final pull in services.attention.pulls?.views ?? const <PullView>[]) {
      final host = pull.thread?.host ?? widget.soleHostOf(pull.projectRoot);
      if (host == null) continue;
      final projectId = widget.canonicalProjectId(host, pull.projectRoot);
      if (projectId.isEmpty) continue;
      for (final check in pull.checks) {
        final name = check.name.trim();
        if (name.isEmpty) continue;
        // A check name is arbitrary forge text, not a daemon-minted id, so it
        // is made safe before it becomes part of the identifier: a hidden
        // link or a credential is omitted, exactly as it is in the label.
        final shown = safeMarshalReferenceName(name);
        if (shown.isEmpty) continue;
        references.add(
          MarshalReference(
            kind: MarshalReferenceKind.check,
            host: host,
            projectId: projectId,
            resourceId: '${pull.id}/$shown',
            name: '#${pull.number} $name',
          ),
        );
      }
    }
    return references;
  }
}

/// Marshal's destination, mounted for one host (agent-first Studio, task 5).
///
/// It owns the host's [MarshalModel] and the session the open task's
/// transcript and composer read: the same [StackStore] and [ComposerModel] a
/// thread place builds, so Marshal talks to its conversation with the thread's
/// transcript and the thread's composer rather than a second pair of them.
class _MarshalRegion extends StatefulWidget {
  const _MarshalRegion({
    super.key,
    required this.host,
    required this.taskId,
    required this.draft,
    required this.build,
    required this.navigation,
    this.supervisorFor,
    this.threadStore,
    this.composerFor,
    this.childStoreFor,
    this.childThreadFor,
    this.about,
    this.reference,
    this.canApprove,
    this.now,
    this.more,
    this.inbox,
    this.factory,
    this.pulls,
    this.audit = const [],
    this.identityOf,
    this.onDiscuss,
    this.onApproveProposal,
    this.panelMemory,
  });

  final String host;

  /// The task the link names, or null for the host's last one.
  final String? taskId;

  /// The draft New opened and the link named, or null.
  final String? draft;

  /// The text the composer starts with, when the place was opened with one:
  /// the Floor's *Ask Marshal* asks about an item, and puts the item in the
  /// box (factory-manager design D10). Null is an ordinary open.
  final String? about;

  /// The typed reference *Ask Marshal* or *Discuss with Marshal* attaches
  /// with that text (supervisor design D3). It is checked against the open
  /// task's scope, or the draft's picked targets: a compatible conversation
  /// receives it, and an incompatible scope opens a new draft on this daemon
  /// and leaves the previous draft intact.
  final MarshalReference? reference;

  final MarshalModel Function(String host) build;

  /// Whether this session may approve work in one project's factory: the
  /// project's Marshal access `approveAndQueue` (design D4). Null leaves the
  /// bridge the authority.
  final Future<bool> Function(String host, String projectRoot)? canApprove;

  /// Builds the scoped supervisor over the host's model (supervisor design
  /// D1-D2). Null leaves the panel on what the conversation alone read.
  final MarshalSupervisor Function(MarshalModel model)? supervisorFor;

  /// Further already-authorized references the screen read from other
  /// sources: the host's pending intake submissions and the pull requests'
  /// checks (supervisor design D3). Null offers only the model's own.
  final List<MarshalReference> Function()? more;

  /// The fleet's asks, which own an exact answer in the Overview.
  final InboxModel? inbox;

  /// The work items, for their priority and PR evidence in the Work view.
  final FactoryStore? factory;

  /// The pull requests, for their observations in the Activity view.
  final PullsModel? pulls;

  /// Each host's accessible who-did-what audit records the last read
  /// answered, for the Activity view.
  final List<MarshalAuditSource> audit;

  /// Reads which daemon one host alias reaches.
  final MarshalIdentityOf? identityOf;

  /// Opens Marshal about one work item (*Discuss with Marshal*).
  final void Function(MarshalWorkItem item)? onDiscuss;

  /// Confirms one reviewed proposal: opens the approval for exactly the set
  /// the review approved, never for a wider one (plan 06-proposals task 2).
  final void Function(MarshalProposal proposal, MarshalReviewedSet set)?
  onApproveProposal;

  /// The panel's tab and Activity row focus kept by the shell, so returning
  /// after a place change reopens the tab and returns focus to the row it
  /// opened from (supervisor design D1).
  final SupervisorPanelMemory? panelMemory;

  final PlaceNavigation navigation;

  /// Builds the store a task's transcript reads, as a thread place does. Null
  /// leaves the conversation area saying the bridge is not wired.
  final StackStore Function(model.ThreadRef thread)? threadStore;

  /// Builds the composer that drives the task's coordinator session.
  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;

  /// Builds one investigative child's own store, by its id. Null leaves the
  /// child reading the parent's transcript.
  final StackStore Function(model.ThreadRef thread, int subagentId)?
  childStoreFor;

  /// Builds one investigative child's model, with its label, actual state and
  /// its own labelled controls. Null leaves the child unselectable rather than
  /// drawing a panel that cannot steer it.
  final ChildThreadBuilder? childThreadFor;

  final DateTime? now;

  @override
  State<_MarshalRegion> createState() => _MarshalRegionState();
}

class _MarshalRegionState extends State<_MarshalRegion> {
  /// The host's tasks, drafts and attention result: one per mounted host, so
  /// switching places inside it keeps each view's draft.
  late final MarshalModel _model = widget.build(widget.host);

  /// The scoped supervisor over [_model], disposed with this region: its
  /// listeners follow the stores the Studio already reads, and are removed
  /// when the destination goes (supervisor design D1-D2). It is adopted again
  /// only when the shell's supervisor factory changes — same stores and host
  /// keep it, because its closures read the current lists at each derive.
  MarshalSupervisor? _supervisor;

  /// The open task's session, rebuilt when the task changes.
  StackStore? _store;
  ComposerModel? _composer;
  ThreadViewState? _view;
  String? _sessionId;

  /// The open task's thread reference, rebuilt with the session: what an
  /// investigative child builds its own store and model from.
  model.ThreadRef? _thread;

  /// The one investigative child selected from the current-task slot
  /// (supervisor design D3): its id, its own model and view and the store it
  /// owns. Null leaves the coordinator's conversation alone.
  int? _childId;
  ChildThreadModel? _childModel;
  StackStore? _childOwnedStore;
  ThreadViewState? _childView;

  /// Selects one investigative child from the current-task slot. Only the
  /// roster's drillable children reach here, and one at a time: a second
  /// selection releases the first child's own store, model and view first.
  void _openChild(int id) {
    final parent = _store;
    final thread = _thread;
    final build = widget.childThreadFor;
    if (parent == null || thread == null || build == null) return;
    if (_childId == id) return;
    _releaseChild();
    final owned = widget.childStoreFor?.call(thread, id);
    final store = owned ?? parent;
    owned?.start();
    final view = ThreadViewState()
      ..density = _view?.density ?? Density.comfortable;
    setState(() {
      _childId = id;
      _childOwnedStore = owned;
      _childView = view;
      _childModel = build(thread, id, parent, store);
    });
  }

  /// Closes the investigative child beside the coordinator's conversation.
  void _closeChild() {
    if (_childId == null) return;
    setState(_releaseChild);
  }

  /// Releases the child's own store, model and view. The parent's store is
  /// borrowed, never disposed here.
  void _releaseChild() {
    _childModel?.dispose();
    _childOwnedStore
      ?..stop()
      ..dispose();
    _childView?.dispose();
    _childId = null;
    _childModel = null;
    _childOwnedStore = null;
    _childView = null;
  }

  /// The delivered [ChildPanel] for the selected investigative child, or null
  /// when none is selected: its own plan, transcript and labelled controls,
  /// with Expand opening its routed page and Close returning to Marshal.
  Widget? _childPanel() {
    final child = _childModel;
    final thread = _thread;
    final id = _childId;
    final view = _childView;
    if (child == null || thread == null || id == null || view == null) {
      return null;
    }
    return ChildPanel(
      key: ValueKey('marshal-child/${thread.host}/${thread.id}/$id'),
      child: child,
      thread: thread,
      view: view,
      now: widget.now,
      onExpand: () => widget.navigation.go(
        Place.withSubagent(host: thread.host, id: thread.id, subagent: id),
      ),
      onClose: _closeChild,
    );
  }

  /// The conversation cards resolved for the open task's transcript
  /// (plan 08-conversation-cards task 2): each keyed to the transcript
  /// node its evidence belongs to. They are resolved again whenever the
  /// transcript or the fresh factory read moves, and a slower resolution
  /// never replaces a newer one.
  MarshalCards _cards = MarshalCards.empty;
  int _cardsSeq = 0;

  /// The transcript node each attached reference was shown beside: the node a
  /// card's *Discuss* attached it at. A reference attached with no message
  /// (Ask Marshal, the picker) is shown once at the handoff boundary.
  final _referenceNodes = <String, String>{};

  /// Resolves the conversation cards from what the app already holds: the
  /// completed `factory_submit_plans` calls the transcript carries, as
  /// lookup hints validated against the fresh authorized factory read on its
  /// owning host and the supervisor's scope. Nothing here dispatches: the
  /// result is descriptors a screen draws.
  void _resolveCards() {
    final store = _store;
    final snapshot = _supervisor?.snapshot;
    final task = _model.task;
    final seq = ++_cardsSeq;
    if (store == null || snapshot == null || task == null) {
      if (_cards.isNotEmpty) setState(() => _cards = MarshalCards.empty);
      return;
    }
    final submits = <MarshalCardSubmit>[];
    for (final node in store.nodes) {
      final tool = node.tool;
      if (tool == null) continue;
      for (final call in tool.calls ?? const <WireCall>[]) {
        final submit = MarshalCardSubmit.fromCallOutput(
          nodeId: node.id,
          callId: call.callID ?? '',
          toolName: tool.name,
          output: call.output,
          failed: call.failed ?? false,
          // The call's own answer time, not the item's last change: a receipt
          // is dated when the call answered.
          at: call.at == null
              ? null
              : DateTime.fromMillisecondsSinceEpoch(call.at!, isUtc: true),
        );
        if (submit != null) submits.add(submit);
      }
    }
    // Explicit typed references attached to this conversation, shown once at
    // the message they were attached at — or at the handoff boundary when
    // they were attached with no message.
    final references = <MarshalCardReference>[];
    for (final reference in _model.references) {
      references.add(
        MarshalCardReference(
          nodeId:
              _referenceNodes[reference.key] ??
              Transcript.handoffBoundaryNodeId,
          reference: reference,
        ),
      );
    }
    // The current handoff, shown once at the handoff boundary.
    final handoff = _model.handoff;
    final handoffs = <MarshalCardHandoff>[
      if (handoff != null)
        MarshalCardHandoff(
          nodeId: Transcript.handoffBoundaryNodeId,
          handoff: handoff,
        ),
    ];
    // Verified submission links: a typed submission reference resolved to the
    // proven daemon from the snapshot's own scope entries.
    final links = _linkedSubmissions(snapshot.scope);
    final factory = widget.factory;
    final fresh = factory?.items() ?? const [];
    unawaited(
      buildMarshalCards(
        taskId: task.id,
        scope: snapshot.scope,
        fresh: fresh,
        identityOf: widget.identityOf,
        references: references,
        handoffs: handoffs,
        submits: submits,
        links: links,
        observedAt: widget.now,
      ).then(
        (cards) {
          if (!mounted || seq != _cardsSeq) return;
          setState(() => _cards = cards);
        },
        onError: (Object _) {
          if (!mounted || seq != _cardsSeq) return;
          setState(() => _cards = MarshalCards.empty);
        },
      ),
    );
  }

  /// The accessory drawn above one transcript row: the cards resolved for
  /// that original transcript evidence, or null when it has none.
  Widget? _accessoryFor(String nodeId) {
    final cards = _cards.cardsAt(nodeId);
    if (cards.isEmpty) return null;
    return ConversationCards(
      cards: cards,
      now: widget.now,
      onOpen: widget.navigation.go,
      onDiscuss: _discussCard,
    );
  }

  /// The submissions this conversation attached explicitly: a typed identity
  /// resolved to the proven daemon from the snapshot's scope entries.
  Iterable<MarshalSubmissionLink> _linkedSubmissions(MarshalScope scope) sync* {
    for (final reference in _model.references) {
      if (reference.kind != MarshalReferenceKind.submission) continue;
      final projectId = reference.projectId.trim();
      final id = reference.resourceId.trim();
      if (projectId.isEmpty || id.isEmpty) continue;
      final host = reference.host.trim();
      for (final entry in scope.entries) {
        if (entry.projectId != projectId) continue;
        if (host.isNotEmpty && entry.host != host) continue;
        yield MarshalSubmissionLink(
          instance: entry.instance,
          projectId: projectId,
          id: id,
        );
        break;
      }
    }
  }

  /// Adds one card as a removable reference to the coordinator's draft, and
  /// sends nothing: the same route the panel's *Discuss with Marshal* uses.
  void _discussCard(MarshalCard card) {
    final reference = _referenceOfCard(card);
    if (reference == null || !reference.isValid) return;
    if (_model.attachReference(reference)) {
      if (card.key.nodeId.isNotEmpty) {
        _referenceNodes[reference.key] = card.key.nodeId;
      }
      setState(() {});
      // The reference is shown once at the message it was attached at: the
      // mesh is resolved again from the evidence now attached.
      _resolveCards();
    }
  }

  /// The typed reference one card names, built from the identities the card
  /// validated against the store: never from the call's own link.
  MarshalReference? _referenceOfCard(MarshalCard card) {
    final host = card.host.trim().isEmpty ? widget.host : card.host.trim();
    final projectId = card.projectId.trim();
    if (projectId.isEmpty) return null;
    switch (card.kind) {
      case MarshalCardKind.submission:
        if (card.submissionId.trim().isEmpty) return null;
        return MarshalReference(
          kind: MarshalReferenceKind.submission,
          host: host,
          projectId: projectId,
          resourceId: card.submissionId,
          name: card.title,
        );
      case MarshalCardKind.pull:
        if (card.pullId.trim().isEmpty) return null;
        return MarshalReference(
          kind: MarshalReferenceKind.pullRequest,
          host: host,
          projectId: projectId,
          resourceId: card.pullId,
          name: card.title,
        );
      case MarshalCardKind.worker:
        if (card.workerSession.trim().isEmpty) return null;
        return MarshalReference(
          kind: MarshalReferenceKind.workerSession,
          host: host,
          projectId: projectId,
          resourceId: card.workerSession,
          name: card.title,
        );
      case MarshalCardKind.blocker:
      case MarshalCardKind.work:
        if (card.itemId.trim().isEmpty) return null;
        return MarshalReference(
          kind: MarshalReferenceKind.item,
          host: host,
          projectId: projectId,
          resourceId: card.itemId,
          name: card.title,
        );
    }
  }

  /// A session replaced during a build, released once the frame is done: a
  /// store is never disposed while a row it built may still be listening.
  void Function()? _releaseAfterFrame;

  @override
  void initState() {
    super.initState();
    _follow();
    _adoptSupervisor();
    _applyAbout();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _resolveCards();
    });
  }

  void _adoptSupervisor() {
    _supervisor = widget.supervisorFor?.call(_model);
    _supervisor?.addListener(_supervisorMoved);
    _supervisor?.start();
  }

  /// The supervisor's snapshot moved: the cards are resolved again from the
  /// fresh authorized read and the scope it now holds.
  void _supervisorMoved() {
    if (mounted) _resolveCards();
  }

  @override
  void didUpdateWidget(_MarshalRegion old) {
    super.didUpdateWidget(old);
    if (old.supervisorFor != widget.supervisorFor) {
      _supervisor?.removeListener(_supervisorMoved);
      _supervisor?.dispose();
      _adoptSupervisor();
      _resolveCards();
    }
    if (old.taskId != widget.taskId || old.draft != widget.draft) _follow();
    if (old.about != widget.about ||
        old.reference != widget.reference ||
        old.taskId != widget.taskId ||
        old.draft != widget.draft) {
      _applyAbout();
    }
    if (old.factory != widget.factory) _resolveCards();
  }

  /// Puts the text and the typed reference the place was opened with in the
  /// composer it names, with the cursor after it, and sends nothing
  /// (factory-manager design D10, supervisor design D3): a person's question
  /// is the first turn Marshal sees, not this.
  void _applyAbout() {
    final about = widget.about;
    final reference = widget.reference;
    if ((about == null || about.isEmpty) && reference == null) return;
    if (widget.draft != null) {
      _applyAboutNow();
      return;
    }
    final id = widget.taskId;
    if (id == null || _model.task?.id == id) {
      _applyAboutNow();
      return;
    }
    // A task's recorded scope decides whether the reference is compatible,
    // so it is checked once the task itself has loaded.
    unawaited(_whenTask(id));
  }

  Future<void> _whenTask(String id) async {
    if (_model.task?.id != id) await _model.open(taskId: id);
    if (!mounted || widget.taskId != id) return;
    _applyAboutNow();
  }

  void _applyAboutNow() {
    final about = widget.about;
    final reference = widget.reference;
    if ((about == null || about.isEmpty) && reference == null) return;
    // A reference without a canonical project id is malformed: the attach is
    // refused, and the text still opens the conversation without a chip.
    if (reference != null &&
        reference.isValid &&
        !_model.allowsReference(reference)) {
      _newDraftFor(reference, about);
      return;
    }
    if (about != null && about.isNotEmpty) {
      _model.prefillComposer(
        text: about,
        taskId: widget.taskId,
        draft: widget.draft,
      );
    }
    if (reference != null && reference.isValid) {
      _model.attachReference(reference);
    }
  }

  /// A reference the open task's recorded scope does not allow: a new draft
  /// is offered on this daemon, carrying the reference's target, and the
  /// previous conversation's text and chips stay exactly as they were.
  ///
  /// The target is named by its canonical project id, and its display name
  /// comes from the catalogue when the fleet already listed it — never the
  /// reference's own name, which is an item's or pull request's title.
  void _newDraftFor(MarshalReference reference, String? about) {
    final host = reference.host.trim().isEmpty
        ? widget.host
        : reference.host.trim();
    final draft = _model.newDraft();
    if (reference.kind != MarshalReferenceKind.host &&
        reference.projectId.isNotEmpty) {
      _model.retainTargets([
        MarshalTarget(
          host: host == widget.host ? '' : host,
          projectId: reference.projectId,
          projectName: _projectNameFor(host, reference.projectId),
        ),
      ]);
    }
    _model.open(draft: draft);
    if (about != null && about.isNotEmpty) {
      _model.prefillComposer(text: about, draft: draft);
    }
    _model.attachReference(reference);
    widget.navigation.go(Place.marshalDraft(draft, host: host));
  }

  /// What the fleet's catalogue calls [projectId] on [host], or empty when
  /// it names none: the target then shows its canonical id rather than an
  /// unrelated title.
  String _projectNameFor(String host, String projectId) {
    for (final target in _model.availableTargets) {
      final owner = target.host.trim().isEmpty
          ? widget.host
          : target.host.trim();
      if (owner != host || target.projectId != projectId) continue;
      return target.projectName;
    }
    return '';
  }

  @override
  void dispose() {
    _supervisor?.removeListener(_supervisorMoved);
    _supervisor?.dispose();
    _releaseChild();
    _releaseSession();
    _model.dispose();
    super.dispose();
  }

  /// Follows the place: opens the task or draft it names, or the task this
  /// host last held when it names none.
  void _follow() {
    final draft = widget.draft;
    if (draft != null) {
      if (_model.draftId != draft) unawaited(_model.open(draft: draft));
      return;
    }
    if (widget.taskId != null && _model.task?.id == widget.taskId) return;
    unawaited(_model.open(taskId: widget.taskId));
  }

  /// The session the open task's transcript and composer read.
  ///
  /// It is the thread's: a [StackStore] over the coordinator session, and a
  /// [ComposerModel] on the same session. Rebuilding one is what a task switch
  /// costs, and the previous one is released after the frame rather than
  /// during it.
  void _session() {
    final task = _model.task;
    final id = task?.sessionId;
    if (id == _sessionId) return;
    _releaseAfterFrame?.call();
    _releaseAfterFrame = null;
    // Another task never inherits the child selected in the one it replaced.
    _releaseChild();
    final previousStore = _store;
    final previousComposer = _composer;
    _store = null;
    _composer = null;
    _view = null;
    _sessionId = id;
    _thread = null;
    final current = task;
    if (current != null) {
      _view = _model.viewFor(MarshalModel.viewKeyForTask(current.id));
      final thread = model.ThreadRef(
        host: widget.host,
        id: current.sessionId,
        project: '',
        title: current.name,
        kind: model.ThreadKind.agent,
        status: model.ThreadStatus.idle,
        headline: '',
        lastActive: current.updatedAt,
      );
      _thread = thread;
      final buildStore = widget.threadStore;
      final store = buildStore?.call(thread);
      if (store != null) {
        _store = store;
        // The coordinator's last message is the Work view's preview, so a
        // message that arrives redraws the destination (plan 06-proposals
        // task 1 step 10).
        store.addListener(_transcriptChanged);
        // A build must not start a stream. Starting one here is a side effect
        // during the frame, and a stream that answers before the frame ends
        // notifies listeners of the widgets this build is replacing. The new
        // store begins on the next frame, once that build is done.
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted && identical(_store, store)) store.start();
        });
      }
      final composerFor = widget.composerFor;
      final view = _view;
      if (composerFor != null && view != null) {
        _composer = composerFor(thread, view);
      }
    }
    if (previousStore == null && previousComposer == null) return;
    _releaseAfterFrame = () {
      previousStore
        ?..removeListener(_transcriptChanged)
        ..stop()
        ..dispose();
      previousComposer?.dispose();
      _releaseAfterFrame = null;
    };
    WidgetsBinding.instance.addPostFrameCallback((_) {
      final release = _releaseAfterFrame;
      _releaseAfterFrame = null;
      release?.call();
    });
  }

  void _transcriptChanged() {
    if (!mounted) return;
    setState(() {});
    _resolveCards();
  }

  /// The coordinator's own last message for the open task, when it wrote one:
  /// discussion material for the Work view, never an actionable proposal
  /// (supervisor design D3; plan 06-proposals task 1 step 10).
  MarshalProposalPreview? _proposalPreview() {
    final store = _store;
    if (store == null) return null;
    var text = '';
    for (final node in store.nodes) {
      final message = node.message;
      if (message == null) continue;
      if (message.role.trim().toLowerCase() != 'assistant') continue;
      final content = message.content.trim();
      if (content.isNotEmpty) text = content;
    }
    if (text.isEmpty) return null;
    return MarshalProposalPreview(
      host: widget.host,
      text: text,
      note:
          'The coordinator wrote this in its conversation and has not '
          'submitted it as drafts, so this is discussion material only: '
          'nothing here can be approved.',
    );
  }

  void _releaseSession() {
    _store
      ?..removeListener(_transcriptChanged)
      ..stop()
      ..dispose();
    _store = null;
    _composer?.dispose();
    _composer = null;
    _view = null;
    _sessionId = null;
  }

  /// The destination's data state, in §7's vocabulary. A read this build could
  /// not refresh is stale rather than failed: the last answer is still what the
  /// screen shows, marked with its age.
  ///
  /// A task or draft keeps its conversation area when an auxiliary read —
  /// the attention result, the assignments or the permissions — fails: the
  /// failure is said in the panel or header, and the transcript and draft
  /// stay readable and usable.
  StateKind? get _stateKind {
    final kind = switch (_model.status) {
      MarshalStatus.loading => StateKind.loading,
      MarshalStatus.empty => StateKind.empty,
      MarshalStatus.unauthorized => StateKind.unauthorized,
      MarshalStatus.unavailable => StateKind.unavailable,
      MarshalStatus.error => StateKind.error,
      MarshalStatus.ready => null,
    };
    if (_model.task != null || _model.draftId != null) {
      if (kind == StateKind.error ||
          kind == StateKind.unavailable ||
          kind == StateKind.unauthorized) {
        return null;
      }
    }
    return kind;
  }

  @override
  Widget build(BuildContext context) {
    _session();
    final store = _store;
    final view = _view;
    final composer = _composer;
    final overview = store == null
        ? null
        : SessionOverview.fromStack(
            store,
            thread: _thread,
            historical: _model.task?.state == MarshalTaskState.stopped,
          );
    final pending =
        _model.read?.entries
            .where((entry) => entry.kind == MarshalEntryKind.ask)
            .length ??
        0;
    final connection = switch (store?.status) {
      null => null,
      StackStatus.ready => null,
      StackStatus.loading => 'Connecting to the session…',
      StackStatus.error =>
        store?.failure ?? 'The connection to the session was lost.',
      StackStatus.unsupported => null,
      StackStatus.gone => null,
    };
    return AnimatedBuilder(
      animation: _model,
      builder: (context, _) => MarshalPlace(
        model: _model,
        host: widget.host,
        state: _stateKind,
        now: widget.now,
        more: widget.more,
        preview: _proposalPreview(),
        overview: overview,
        pending: pending,
        connection: connection,
        session: store == null ? null : (store.sessionId, store.subagentId),
        // The thread's transcript, when the shell may build one; the screen
        // says which state it is in when it may not.
        transcript: store == null || view == null
            ? null
            : Transcript(
                store: store,
                view: view,
                now: widget.now,
                // The cards resolved for the transcript's own evidence:
                // drawn above the row they were attached to, never moved
                // to a parent message or inferred from time proximity.
                accessory: _accessoryFor,
              ),
        composer: composer == null || view == null
            ? null
            : ThreadComposer(
                model: composer,
                view: view,
                // The receipt names the host the task's composer posts to, and
                // opens that host's update (durable restart, plan 6 task 3).
                onOpenHost: widget.navigation.go,
                // The reference slot: visible removable chips and the exact
                // bounded block a send carries, cleared only after it is
                // acknowledged.
                referenceSlot: MarshalReferenceBar(
                  model: _model,
                  more: widget.more,
                ),
                referenceBlock: () => _model.referencePreview,
                onReferenceSent: _model.clearReferences,
              ),
        onOpen: widget.navigation.go,
        onRetry: () {
          unawaited(_model.refresh());
          unawaited(_supervisor?.refresh());
        },
        // The task's own Stop, distinct from the composer's turn Stop: it stops
        // at the scope the task names and shows pending until the daemon answers.
        onStop: _model.canStop ? () => unawaited(_model.stopTask()) : null,
        stopping: _model.stopping,
        supervisor: _supervisor,
        inbox: widget.inbox,
        // The reserved current-task slot: the open task's own plan and
        // investigative agents from its already-authorized transcript, never
        // an invented task. Selecting a drillable child opens the delivered
        // child panel beside the coordinator's conversation (supervisor D3).
        current: store == null
            ? null
            : SupervisorCurrentTask(
                store: store,
                task: _model.task,
                onOpenChild: widget.childThreadFor == null ? null : _openChild,
              ),
        factory: widget.factory,
        pulls: widget.pulls,
        audit: widget.audit,
        identityOf: widget.identityOf,
        onDiscuss: widget.onDiscuss,
        onApproveProposal: widget.onApproveProposal,
        canApprove: widget.canApprove,
        blockerDetail: _blockerDetail,
        workerDetail: _workerDetail,
        panelMemory: widget.panelMemory,
        child: _childPanel(),
      ),
    );
  }

  /// One blocked item's detail, presented through the panel's Work route
  /// (plan 08-conversation-cards task 2): the same [BlockerDetail] the
  /// blocker route draws, keyed to the item and the work it reads.
  Widget _blockerDetail(
    BuildContext context,
    MarshalWork work,
    MarshalWorkItem item,
  ) => BlockerDetail(
    blocker: buildMarshalBlocker(
      work: work,
      item: item,
      pulls: widget.pulls?.views ?? const [],
      factory: widget.factory,
      host: widget.host,
      now: widget.now,
    ),
    onDiscuss: widget.onDiscuss == null ? null : () => widget.onDiscuss!(item),
  );

  /// One item's worker detail, presented through the same route: the
  /// read-only [WorkerDetail] keyed to the worker the item names. Opening
  /// it never sends worker input, and it reads the stored transcript where
  /// no live store is wired.
  Widget _workerDetail(
    BuildContext context,
    MarshalWork work,
    MarshalWorkItem item,
  ) {
    final worker = item.worker;
    if (worker == null) return const SizedBox.shrink();
    final alias = item.host.trim().isEmpty ? widget.host : item.host.trim();
    return WorkerDetail(
      worker: MarshalWorkerRef(
        host: alias,
        agentId: worker.agentId,
        sessionId: worker.sessionId,
        role: worker.role,
        itemId: item.id,
        itemTitle: item.title,
        projectRoot: item.projectRoot,
        availability: _workerAvailability(item, worker),
        stale: worker.stale,
      ),
      factory: widget.factory,
      now: widget.now,
      onOpenConversation: (worker) => widget.navigation.go(
        Place(PlaceKind.thread, host: worker.host, id: worker.conversationId),
      ),
      onDiscuss: widget.onDiscuss == null
          ? null
          : (worker) => widget.onDiscuss!(item),
    );
  }

  /// Where a worker's transcript can be read now, from the item's own
  /// evidence rather than treating "not parked" as running: durable completion
  /// says it finished, a failed stop state says it failed, and a parked or
  /// stale worker is never live.
  MarshalWorkerAvailability _workerAvailability(
    MarshalWorkItem item,
    MarshalWorkWorker worker,
  ) {
    final stop = (item.completion?.stopState ?? '').trim().toLowerCase();
    if (stop == 'failed') return MarshalWorkerAvailability.failed;
    if (item.completed ||
        item.readiness == MarshalReadiness.completed ||
        item.state == 'closed') {
      return MarshalWorkerAvailability.finished;
    }
    if (worker.parked) return MarshalWorkerAvailability.parked;
    if (!worker.stale && item.readiness == MarshalReadiness.workerStarted) {
      return MarshalWorkerAvailability.live;
    }
    return MarshalWorkerAvailability.unknown;
  }
}
