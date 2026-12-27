import 'dart:async';

import '../../model/child_thread_model.dart';
import '../../model/composer_model.dart';
import '../../model/factory_store.dart';
import '../../model/fleet_store.dart' show FleetStore, describeFailure;
import '../../model/inbox_model.dart';
import '../../model/marshal_asks.dart';
import '../../model/marshal_blocker.dart' show buildMarshalBlocker;
import '../../model/marshal_cards.dart';
import '../../model/marshal_model.dart';
import '../../model/marshal_projection.dart';
import '../../model/marshal_proposal.dart';
import '../../model/marshal_reference.dart';
import '../../model/marshal_supervisor.dart';
import '../../model/marshal_watch_model.dart';
import '../../model/marshal_work.dart'
    show
        MarshalReadiness,
        MarshalSubmission,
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
import '../../model/stack_store.dart';
import '../../model/thread_ref.dart' as model;
import '../../model/thread_view_state.dart';
import '../kit/kit.dart';
import '../marshal/blocker_detail.dart';
import '../marshal/conversation_card.dart';
import '../marshal/earlier_conversation.dart';
import '../marshal/marshal_permissions.dart';
import '../marshal/marshal_place.dart';
import '../marshal/proposal_review.dart';
import '../marshal/reference_picker.dart';
import '../marshal/worker_detail.dart';
import '../scope/studio_scope.dart';
import '../shell/placeholder.dart';
import '../shell/shell.dart' show ChildThreadBuilder, PlaceNavigation;
import '../thread/child_panel.dart';
import '../thread/thread_composer.dart';
import '../thread/transcript.dart' show Transcript;

/// Marshal's destination: the host's one conversation (marshal-always-on §4.5),
/// or an earlier one a link names, read only.
///
/// The host is the link's own when it names one and the sidebar's switcher
/// scope otherwise. Neither is invented: a fleet that lists no host leaves the
/// place planned rather than reading a daemon nobody named.
///
/// The services come from [StudioScope.of]; what *Ask Marshal* is bringing to
/// the conversation and the shell's approval sheet are passed in by the shell.
class MarshalPlaceHost extends StatefulWidget {
  const MarshalPlaceHost({
    super.key,
    required this.place,
    required this.nav,
    required this.navigation,
    required this.asks,
    required this.openApproveTogether,
    required this.queueFor,
    required this.canonicalProjectId,
    required this.canonicalProjectIdForRepo,
    required this.soleHostOf,
  });

  final Place place;
  final NavModel nav;
  final PlaceNavigation navigation;

  /// What *Ask Marshal* and *Discuss with Marshal* are bringing here.
  final MarshalAsks asks;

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
      asks: widget.asks,
      build: build,
      canApprove: services.marshal.canApproveMarshal,
      supervisorFor: _supervisorFor(context, widget.navigation),
      fleet: services.fleet.store,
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
      identityOf: (host) => _marshalIdentityOf(context, host),
      onDiscuss: (item) {
        final itemHost = item.host.trim().isEmpty ? host : item.host.trim();
        widget.asks.add(
          itemHost,
          MarshalAsk(
            text: MarshalModel.askAboutText(title: item.title),
            reference: MarshalReference(
              kind: MarshalReferenceKind.item,
              host: itemHost,
              projectId: item.projectId,
              resourceId: item.id,
              name: item.title,
            ),
          ),
        );
        if (itemHost != host) {
          widget.navigation.go(Place.marshal(host: itemHost));
        }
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

/// One host's Marshal, mounted (marshal-always-on §4.5).
///
/// It owns the host's [MarshalModel] and [MarshalWatchModel], and the session
/// the conversation's transcript and composer read: the same [StackStore] and
/// [ComposerModel] a thread place builds, so Marshal talks through the thread's
/// transcript and composer rather than a second pair of them.
class _MarshalRegion extends StatefulWidget {
  const _MarshalRegion({
    super.key,
    required this.host,
    required this.taskId,
    required this.asks,
    required this.build,
    required this.navigation,
    required this.fleet,
    this.supervisorFor,
    this.threadStore,
    this.composerFor,
    this.childStoreFor,
    this.childThreadFor,
    this.canApprove,
    this.now,
    this.more,
    this.inbox,
    this.factory,
    this.pulls,
    this.identityOf,
    this.onDiscuss,
    this.onApproveProposal,
  });

  final String host;

  /// The conversation the link names, or null for Marshal's own. A link to a
  /// draft names none either: there is one conversation, and it opens that.
  final String? taskId;

  /// What *Ask Marshal* is bringing to this host's conversation.
  final MarshalAsks asks;

  final MarshalModel Function(String host) build;

  /// Whether this session may approve work in one project's factory. Null
  /// leaves the bridge the authority.
  final Future<bool> Function(String host, String projectRoot)? canApprove;

  /// Builds the scoped supervisor over the host's model: the scope the
  /// conversation's cards and the details behind its links are resolved in.
  final MarshalSupervisor Function(MarshalModel model)? supervisorFor;

  /// Further already-authorized references the picker offers.
  final List<MarshalReference> Function()? more;

  final FleetStore fleet;
  final InboxModel? inbox;
  final FactoryStore? factory;
  final PullsModel? pulls;

  /// Reads which daemon one host alias reaches.
  final MarshalIdentityOf? identityOf;

  /// Brings one work item to the composer (*Discuss with Marshal*).
  final void Function(MarshalWorkItem item)? onDiscuss;

  /// Confirms one reviewed proposal: opens the approval for exactly the set the
  /// review approved, never for a wider one.
  final void Function(MarshalProposal proposal, MarshalReviewedSet set)?
  onApproveProposal;

  final PlaceNavigation navigation;

  /// Builds the store a conversation's transcript reads.
  final StackStore Function(model.ThreadRef thread)? threadStore;

  /// Builds the composer that drives the conversation's session.
  final ComposerModel Function(model.ThreadRef thread, ThreadViewState view)?
  composerFor;

  /// Builds one investigative child's own store, by its id.
  final StackStore Function(model.ThreadRef thread, int subagentId)?
  childStoreFor;

  /// Builds one investigative child's model. Null leaves the child
  /// unselectable rather than drawing a panel that cannot steer it.
  final ChildThreadBuilder? childThreadFor;

  final DateTime? now;

  @override
  State<_MarshalRegion> createState() => _MarshalRegionState();
}

class _MarshalRegionState extends State<_MarshalRegion> {
  late final MarshalModel _model = widget.build(widget.host);
  late final MarshalWatchModel _watch = _model.watchModel(
    fleet: widget.fleet,
    factory: widget.factory,
    inbox: widget.inbox,
  );

  /// The scoped supervisor and the work it projects, adopted again only when
  /// the shell's factory for it changes.
  MarshalSupervisor? _supervisor;
  MarshalProjection? _projection;

  /// The open conversation's session, rebuilt when the conversation changes.
  StackStore? _store;
  ComposerModel? _composer;
  ThreadViewState? _view;
  String? _sessionId;
  model.ThreadRef? _thread;

  /// Whether the session last reported a running turn.
  bool _running = false;

  /// The newest update already remembered as seen.
  DateTime? _seen;

  int? _childId;
  ChildThreadModel? _childModel;
  StackStore? _childOwnedStore;
  ThreadViewState? _childView;

  /// Whether the link names a conversation other than Marshal's own.
  bool get _isEarlier =>
      widget.taskId != null && widget.taskId != _watch.task?.id;

  /// Selects one investigative child from the row that started it, one at a
  /// time: a second selection releases the first child's own store, model and
  /// view first.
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
    final view = ThreadViewState()..density = _view?.density ?? Density.reading;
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
    final links = MarshalProjection.linkedSubmissions(_model, snapshot.scope);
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
    _watch.addListener(_watchMoved);
    widget.asks.addListener(_takeAsks);
    _adoptSupervisor();
    _follow();
    unawaited(_watch.refresh());
    unawaited(_model.readTasks());
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _resolveCards();
    });
  }

  @override
  void didUpdateWidget(_MarshalRegion old) {
    super.didUpdateWidget(old);
    if (old.supervisorFor != widget.supervisorFor) {
      _releaseSupervisor();
      _adoptSupervisor();
      _resolveCards();
    }
    if (old.asks != widget.asks) {
      old.asks.removeListener(_takeAsks);
      widget.asks.addListener(_takeAsks);
    }
    if (old.taskId != widget.taskId) _follow();
    if (old.factory != widget.factory) _resolveCards();
  }

  @override
  void dispose() {
    widget.asks.removeListener(_takeAsks);
    _watch.removeListener(_watchMoved);
    _releaseSupervisor();
    _releaseChild();
    _releaseSession();
    _watch.dispose();
    _model.dispose();
    super.dispose();
  }

  void _adoptSupervisor() {
    final supervisor = _supervisor = widget.supervisorFor?.call(_model);
    if (supervisor == null) return;
    supervisor.addListener(_supervisorMoved);
    _projection = MarshalProjection(
      model: _model,
      supervisor: supervisor,
      factory: widget.factory,
      identityOf: widget.identityOf,
    )..addListener(_projectionMoved);
    supervisor.start();
  }

  void _releaseSupervisor() {
    _projection
      ?..removeListener(_projectionMoved)
      ..dispose();
    _projection = null;
    _supervisor
      ?..removeListener(_supervisorMoved)
      ..dispose();
    _supervisor = null;
  }

  /// The supervisor's snapshot moved: the cards are resolved again from the
  /// fresh authorized read and the scope it now holds.
  void _supervisorMoved() {
    if (mounted) _resolveCards();
  }

  void _projectionMoved() {
    if (mounted) setState(() {});
  }

  /// The daemon named its conversation, or what it watches moved.
  void _watchMoved() {
    if (!mounted) return;
    _follow();
    _rememberSeen();
    setState(() {});
  }

  /// Remembers the newest update on this device, so the next visit's rule is
  /// drawn after it.
  void _rememberSeen() {
    if (_isEarlier) return;
    final newest = _watch.newestUpdateAt;
    if (newest == null || newest == _seen) return;
    _seen = newest;
    _watch.markSeen(newest);
  }

  /// Opens what the link names: Marshal's own conversation, or an earlier one.
  void _follow() {
    if (_isEarlier) {
      if (_undecided) return;
      if (_model.task?.id == widget.taskId || _opening == widget.taskId) return;
      _opening = widget.taskId;
      _readingEarlier = true;
      unawaited(
        _model.open(taskId: widget.taskId).whenComplete(() {
          if (mounted) setState(() => _readingEarlier = false);
        }),
      );
      return;
    }
    _opening = null;
    final task = _watch.task;
    if (task == null) return;
    _model.openPrimary(task);
    _takeAsks();
  }

  /// The earlier conversation whose read was asked for, so a watch that moves
  /// meanwhile does not ask again.
  String? _opening;
  bool _readingEarlier = false;

  /// Whether the home may still name the linked conversation as Marshal's own,
  /// so it is not called an earlier one yet.
  bool get _undecided =>
      _watch.task == null && _watch.state == MarshalPageState.loading;

  /// Puts what was asked about in the composer, with the cursor after it, and
  /// sends nothing: a person's own question is the turn Marshal sees.
  ///
  /// Words already in the composer are the person's and stay as they are; the
  /// reference joins them. When a reference cannot be attached — the item's
  /// project has no canonical id, or is outside this conversation's scope — the
  /// words still say what was asked about.
  void _takeAsks() {
    if (!mounted || _isEarlier) return;
    final task = _model.task;
    if (task == null || task.id != _watch.task?.id) return;
    final asks = widget.asks.take(widget.host);
    if (asks.isEmpty) return;
    final view = _model.viewFor(MarshalModel.viewKeyForTask(task.id));
    for (final ask in asks) {
      final attached =
          ask.reference.isValid && _model.attachReference(ask.reference);
      if (view.draft.trim().isEmpty) {
        view.draft = ask.text;
      } else if (!attached) {
        view.draft = '${view.draft.trimRight()}\n${ask.text}';
      }
    }
  }

  /// The session the open conversation's transcript and composer read.
  ///
  /// Rebuilding one is what changing conversation costs, and the previous one
  /// is released after the frame rather than during it.
  void _session() {
    // The conversation that is not on screen is not followed: while the home
    // is being read there is nothing to read yet.
    final task = !_isEarlier && _model.task?.id != _watch.task?.id
        ? null
        : _model.task;
    // A daemon opens Marshal's session after it names the conversation.
    final id = (task?.sessionId ?? '').isEmpty ? null : task!.sessionId;
    if (id == _sessionId) return;
    _releaseAfterFrame?.call();
    _releaseAfterFrame = null;
    // Another conversation never inherits the child selected in this one.
    _releaseChild();
    final previousStore = _store;
    final previousComposer = _composer;
    _store = null;
    _composer = null;
    _view = null;
    _sessionId = id;
    _thread = null;
    _running = false;
    if (id != null) {
      final view = _view = _model.viewFor(
        MarshalModel.viewKeyForTask(task!.id),
      );
      final thread = _thread = model.ThreadRef(
        host: widget.host,
        id: id,
        project: '',
        title: task.name,
        kind: model.ThreadKind.agent,
        status: model.ThreadStatus.idle,
        headline: '',
        lastActive: task.updatedAt,
      );
      final store = _store = widget.threadStore?.call(thread);
      if (store != null) {
        store.addListener(_transcriptChanged);
        // A build must not start a stream: one that answers before the frame
        // ends notifies listeners of the widgets this build is replacing.
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (!mounted || !identical(_store, store)) return;
          store.start();
          _transcriptChanged();
        });
      }
      if (!_isEarlier) _composer = widget.composerFor?.call(thread, view);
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
    final store = _store;
    if (store != null && !_isEarlier) {
      final running = store.nodes.any((node) => node.live ?? false);
      if (running != _running) {
        _running = running;
        // The composer steers while a turn runs, one Marshal started included.
        _composer?.setRunning(running);
      }
      _watch.conversation(
        running: running,
        empty: store.status == StackStatus.ready && store.roots.isEmpty,
      );
    }
    setState(() {});
    _resolveCards();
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

  @override
  Widget build(BuildContext context) {
    _session();
    final now = widget.now ?? DateTime.now();
    if (_isEarlier && !_undecided) {
      return EarlierConversation(
        model: _model,
        reading: _readingEarlier,
        now: now,
        store: _store,
        view: _view,
        onOpen: widget.navigation.go,
        host: widget.host,
        onBack: () => widget.navigation.go(Place.marshal(host: widget.host)),
      );
    }
    final composer = _composer;
    final view = _view;
    final own = _watch.task?.id;
    return ListenableBuilder(
      listenable: widget.inbox == null
          ? _model
          : Listenable.merge([_model, widget.inbox!]),
      builder: (context, _) {
        final session = _sessionId;
        final asks = _isEarlier || session == null
            ? const <Ask>[]
            : [
                for (final ask in widget.inbox?.asks ?? const <Ask>[])
                  if (ask.thread?.host == widget.host &&
                      ask.thread?.id == session)
                    ask,
              ];
        final onRunAgain =
            composer == null ||
                view == null ||
                _running ||
                _watch.task?.state == MarshalTaskState.stopped ||
                asks.isNotEmpty
            ? null
            : (String text) => unawaited(composer.send(text));
        return MarshalPlace(
          watch: _watch,
          host: widget.host,
          now: now,
          store: _store,
          view: view,
          composer: composer == null || view == null
              ? null
              : (consume) => ThreadComposer(
                  model: composer,
                  view: view,
                  hint: marshalComposerHint,
                  consume: consume,
                  onOpenHost: widget.navigation.go,
                  // Drawn once something is attached: until then the way to
                  // attach is in the page's menu, and the field stands alone.
                  referenceSlot: _model.references.isEmpty
                      ? null
                      : MarshalReferenceBar(model: _model, more: widget.more),
                  referenceBlock: () => _model.referencePreview,
                  onReferenceSent: _model.clearReferences,
                ),
          accessory: _accessoryFor,
          onOpenSubagent: widget.childThreadFor == null ? null : _openChild,
          earlier: [
            for (final task in _model.tasks)
              if (task.id != own) task,
          ],
          onOpen: widget.navigation.go,
          onAttach: composer == null
              ? null
              : () => unawaited(
                  attachMarshalReference(
                    context,
                    model: _model,
                    more: widget.more,
                  ),
                ),
          permissions: _model.canReadAccess && own != null
              ? (context) => MarshalPermissions(model: _model)
              : null,
          detailFor: _detailFor,
          asks: asks,
          onAnswer: widget.inbox?.answer,
          onRunAgain: onRunAgain,
          child: _childPanel(),
        );
      },
    );
  }

  /// The detail one item opens beside the conversation, or null when its own
  /// page is where it opens.
  Widget? _detailFor(BuildContext context, String itemId) {
    final projection = _projection;
    final work = projection?.work;
    final item = projection?.itemOn(widget.host, itemId);
    if (projection == null || work == null || item == null) return null;
    final submission = projection.proposalOf(item);
    if (submission != null) return _proposal(work, submission);
    if (item.blockers.isNotEmpty) return _blockerDetail(work, item);
    if (item.worker != null) return _workerDetail(item);
    return null;
  }

  /// One proposal's review. Its approval leaves Marshal for the Floor's sheet,
  /// confined to the exact set the review approved.
  Widget? _proposal(MarshalWork work, MarshalSubmission submission) {
    final approve = widget.onApproveProposal;
    final host = submission.host.trim().isEmpty
        ? widget.host
        : submission.host.trim();
    final proposal = resolveSubmissionProposal(
      work: work,
      submission: submission,
      store: widget.factory,
      host: widget.host,
      partial: work.partial || work.limited || work.cachedOnly,
      canApprove: _mayApprove[(host, submission.projectRoot)] ?? true,
      now: widget.now,
    );
    if (proposal == null) return null;
    _readApproval(host, submission.projectRoot);
    return ProposalReview(
      key: ValueKey('proposal/${submission.key}'),
      proposal: proposal,
      now: widget.now,
      onOpen: widget.navigation.go,
      onApprove: approve == null ? null : (set) => approve(proposal, set),
    );
  }

  /// Whether the person may approve work on one host's project, as its Marshal
  /// access last answered. A read that failed is not a denial: the bridge
  /// remains the authority.
  final _mayApprove = <(String, String), bool>{};
  final _askedApproval = <(String, String)>{};

  void _readApproval(String host, String root) {
    final read = widget.canApprove;
    if (read == null || !_askedApproval.add((host, root))) return;
    unawaited(
      read(host, root).then((allowed) {
        if (mounted) setState(() => _mayApprove[(host, root)] = allowed);
      }, onError: (Object _) {}),
    );
  }

  Widget _blockerDetail(MarshalWork work, MarshalWorkItem item) =>
      BlockerDetail(
        blocker: buildMarshalBlocker(
          work: work,
          item: item,
          pulls: widget.pulls?.views ?? const [],
          factory: widget.factory,
          host: widget.host,
          now: widget.now,
        ),
        onDiscuss: widget.onDiscuss == null
            ? null
            : () => widget.onDiscuss!(item),
      );

  /// One item's worker, read only: opening it sends the worker nothing.
  Widget _workerDetail(MarshalWorkItem item) {
    final services = StudioScope.of(context).fleet;
    final worker = item.worker!;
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
      liveStoreFor: services.threadStore == null
          ? null
          : (ref) => services.threadStore!(
              model.ThreadRef(
                host: ref.host,
                id: ref.conversationId,
                project: ref.projectRoot,
                title: ref.owner,
                kind: model.ThreadKind.agent,
                status: model.ThreadStatus.running,
                headline: '',
                lastActive: widget.now ?? DateTime.now(),
              ),
            ),
      parkedStoreFor: services.parkedTranscriptFor == null
          ? null
          : (ref) => services.parkedTranscriptFor!(ref.host, ref.agentId),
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
