// The supervisor's conversation cards (supervisor design D2-D5; plan
// 08-conversation-cards, task 1): typed descriptors a screen draws beside
// the shared transcript and in the Work view.
//
// Every card is resolved from evidence the app already holds: an explicit
// typed reference attached to this conversation, a recorded handoff, a
// verified submission link, or a completed `factory_submit_plans` call's own
// structured answer. That answer is a lookup hint and never an authority:
// each plan's project, submission, item and version is validated against
// fresh authorized store data on the owning host, and the answer's own `link`
// is never followed — a card's destinations are [Place]s built from the
// validated identities. Malformed, truncated, ambiguous, cross-scope and
// stale data never becomes a card: the screen keeps standalone Work rows and
// plain transcript text instead. A call's answer is a historical receipt and
// stays apart from the current state the store reads now.
//
// Nothing here dispatches: a descriptor is data a screen draws, and no
// rendering path sends an action.

import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart' show FactoryItem, FactoryPR, FactoryWorker;
import 'marshal_reference.dart' show MarshalReference, MarshalReferenceKind;
import 'marshal_supervisor.dart'
    show
        MarshalDaemonIdentity,
        MarshalIdentityOf,
        MarshalScope,
        MarshalScopeEntry;
import 'marshal_work.dart' show MarshalSubmissionLink;
import 'place.dart' show Place, PlaceKind, floorLocalHost;
import 'thread_view_state.dart' show HandoffView;

/// What one conversation card is about.
enum MarshalCardKind {
  /// A Factory submission's progress: how many of its members are approved.
  submission,

  /// A single Factory item's own state.
  work,

  /// A pull request and its checks.
  pull,

  /// What blocks the work, or what the person is asked to answer.
  blocker,

  /// The worker that owns the item, and its read-only transcript.
  worker,
}

/// Where a card's evidence came from.
enum MarshalCardEvidence {
  /// An explicit typed reference attached to this conversation (design D3).
  reference,

  /// A recorded handoff, shown once at the handoff boundary.
  handoff,

  /// A verified submission link: typed identity resolved on its owner.
  submissionLink,

  /// A completed `factory_submit_plans` call's own structured answer, as
  /// web/bridge/mcp_factory_tools.go answers it.
  submitResult,
}

/// What makes two cards one: the task, the transcript node and the tool
/// call they are attached to, plus what separates two cards at one node or
/// in one call (a typed reference's identity, a handoff assignment, or the
/// plan item a call stored).
///
/// A historical receipt and current state never share a key: a receipt is
/// keyed by the node and call it came from, and current state by its own
/// identity.
@immutable
class MarshalCardKey {
  const MarshalCardKey({
    required this.taskId,
    this.nodeId = '',
    this.callId = '',
    this.subject = '',
  });

  /// The durable task the card is shown in.
  final String taskId;

  /// The transcript node the card is attached to, or empty for a card the
  /// Work view shows with no transcript row.
  final String nodeId;

  /// The tool call the card came from, or empty when none did.
  final String callId;

  /// What separates two cards at one node or in one call. Empty for a card
  /// that is the whole node or the whole call.
  final String subject;

  String get key => '$taskId\u0000$nodeId\u0000$callId\u0000$subject';

  @override
  bool operator ==(Object other) => other is MarshalCardKey && other.key == key;

  @override
  int get hashCode => key.hashCode;

  @override
  String toString() =>
      'MarshalCardKey($taskId, $nodeId${callId.isEmpty ? '' : ', $callId'}'
      '${subject.isEmpty ? '' : ', $subject'})';
}

/// One conversation card, as a screen draws it: compact submission
/// progress, a pull request and its checks, or a blocker, with when it was
/// observed, the source it opens and the review it links to.
@immutable
class MarshalCard {
  const MarshalCard({
    required this.key,
    required this.kind,
    required this.evidence,
    required this.title,
    this.state = '',
    this.approved = 0,
    this.total = 0,
    this.detail = '',
    this.host = '',
    this.instance = '',
    this.projectId = '',
    this.itemId = '',
    this.submissionId = '',
    this.pullId = '',
    this.checkName = '',
    this.workerId = '',
    this.workerSession = '',
    this.workerRole = '',
    this.at,
    this.source,
    this.review,
    this.current = true,
  });

  final MarshalCardKey key;
  final MarshalCardKind kind;
  final MarshalCardEvidence evidence;

  /// What the card is called: an item's stored title, the submission's title
  /// or the handoff's task name.
  final String title;

  /// The stored state of the item (draft, approved, closed, …).
  final String state;

  /// How many members of the submission are approved, out of [total].
  final int approved;
  final int total;

  /// What the card adds in one line: a refusal, a failure, the ask waiting
  /// on the person or a check's name.
  final String detail;

  /// The host alias the evidence was read under: display only.
  final String host;

  /// The proven daemon instance that owns the work.
  final String instance;

  final String projectId;
  final String itemId;
  final String submissionId;

  /// The pull request the item's own record names, when it names one.
  final String pullId;

  /// The check the evidence is about, when it names one.
  final String checkName;

  /// The worker the evidence names, when it names one.
  final String workerId;
  final String workerSession;
  final String workerRole;

  /// When the evidence was observed, when it carried a time.
  final DateTime? at;

  /// The verified Studio link that opens the card's source, or null.
  final Place? source;

  /// The verified Studio link that opens the card's review, or null.
  final Place? review;

  /// Whether this is current state read fresh from the store, or the
  /// historical receipt of one completed call. A receipt never replaces
  /// current state: the two are different keys and both stay visible.
  final bool current;

  @override
  String toString() =>
      'MarshalCard(${kind.name}, ${evidence.name}${current ? '' : ', receipt'}'
      ', $title)';
}

/// Every card the evidence resolved: in the order the evidence was given,
/// deduplicated by [MarshalCardKey].
@immutable
class MarshalCards {
  const MarshalCards(this.cards);

  static const empty = MarshalCards(<MarshalCard>[]);

  /// The typed card descriptors.
  final List<MarshalCard> cards;

  bool get isEmpty => cards.isEmpty;
  bool get isNotEmpty => cards.isNotEmpty;

  MarshalCard? cardOf(MarshalCardKey key) {
    for (final card in cards) {
      if (card.key == key) return card;
    }
    return null;
  }

  /// The cards attached to one transcript node, in order: what the
  /// transcript draws above that row. A card no evidence attached to a node
  /// never appears here, and no card is ever moved to a parent message.
  List<MarshalCard> cardsAt(String nodeId) {
    final id = nodeId.trim();
    if (id.isEmpty) return const <MarshalCard>[];
    return List.unmodifiable([
      for (final card in cards)
        if (card.key.nodeId == id) card,
    ]);
  }

  /// The cards one tool call resolved, in the call's own order.
  List<MarshalCard> cardsOfCall(String nodeId, String callId) {
    final id = nodeId.trim();
    final call = callId.trim();
    if (id.isEmpty || call.isEmpty) return const <MarshalCard>[];
    return List.unmodifiable([
      for (final card in cards)
        if (card.key.nodeId == id && card.key.callId == call) card,
    ]);
  }

  /// The current state read fresh from the store.
  List<MarshalCard> get current => List.unmodifiable([
    for (final card in cards)
      if (card.current) card,
  ]);

  /// The historical receipts of completed calls, kept apart from current
  /// state.
  List<MarshalCard> get receipts => List.unmodifiable([
    for (final card in cards)
      if (!card.current) card,
  ]);

  @override
  String toString() => 'MarshalCards(${cards.length})';
}

/// One `factory_submit_plans` call's answer, as
/// `factoryToolSubmitResult` in web/bridge/mcp_factory_tools.go answers
/// it: the project, the submission and the plans in the call's order.
///
/// It is a lookup hint and never an authority: [MarshalSubmittedPlan.link]
/// is never followed, and every plan is validated against fresh authorized
/// store data before a card is built from it.
@immutable
class MarshalSubmitResult {
  const MarshalSubmitResult({
    required this.projectId,
    required this.submissionId,
    required this.plans,
  });

  final String projectId;
  final String submissionId;
  final List<MarshalSubmittedPlan> plans;

  /// Reads the answer's JSON, or null when it is not the complete shape: a
  /// malformed, truncated or ambiguous answer is refused rather than
  /// repaired. Text that merely pretends to be a tool's answer is not a map
  /// and never reads as one.
  static MarshalSubmitResult? fromJson(Object? json) {
    if (json is! Map) return null;
    final projectId = json['projectId'];
    final submissionId = json['submissionId'];
    final rawPlans = json['plans'];
    if (projectId is! String || projectId.trim().isEmpty) return null;
    if (submissionId is! String || submissionId.trim().isEmpty) return null;
    if (rawPlans is! List || rawPlans.isEmpty) return null;
    final plans = <MarshalSubmittedPlan>[];
    for (final raw in rawPlans) {
      final plan = MarshalSubmittedPlan.fromJson(raw);
      if (plan == null) return null;
      plans.add(plan);
    }
    return MarshalSubmitResult(
      projectId: projectId.trim(),
      submissionId: submissionId.trim(),
      plans: List.unmodifiable(plans),
    );
  }

  Map<String, dynamic> toJson() => <String, dynamic>{
    'projectId': projectId,
    'submissionId': submissionId,
    'plans': [for (final plan in plans) plan.toJson()],
  };
}

/// One plan of a submit answer: the key the call named it by, the item it
/// became, the version the answer stored and whether it is a draft or
/// approved — with the refusal the approval stopped at, and the digests the
/// answer carries beside the plan.
@immutable
class MarshalSubmittedPlan {
  const MarshalSubmittedPlan({
    required this.key,
    required this.itemId,
    required this.version,
    required this.state,
    this.refused = '',
    this.link = '',
    this.planBytes = 0,
    this.planSha256 = '',
    this.specBytes = 0,
    this.specSha256 = '',
  });

  final String key;
  final String itemId;
  final int version;

  /// `draft` or `approved`.
  final String state;

  /// Why the approval stopped at this plan; empty when it did not.
  final String refused;

  /// What the answer itself named as the plan's link. It is never followed:
  /// a card's destinations are built from validated identities.
  final String link;

  final int planBytes;
  final String planSha256;
  final int specBytes;
  final String specSha256;

  bool get approved => state == 'approved';

  static MarshalSubmittedPlan? fromJson(Object? json) {
    if (json is! Map) return null;
    final key = json['key'];
    final itemId = json['itemId'];
    final version = json['version'];
    final state = json['state'];
    if (key is! String || key.trim().isEmpty) return null;
    if (itemId is! String || itemId.trim().isEmpty) return null;
    if (version is! num || version != version.toInt()) return null;
    if (version < 1) return null;
    if (state is! String) return null;
    final named = state.trim().toLowerCase();
    if (named != 'draft' && named != 'approved') return null;
    final refused = json['refused'];
    final link = json['link'];
    if (refused != null && refused is! String) return null;
    if (link != null && link is! String) return null;
    final planBytes = _digestSize(json['planBytes']);
    final specBytes = _digestSize(json['specBytes']);
    final planSha256 = _digestText(json['planSha256']);
    final specSha256 = _digestText(json['specSha256']);
    if (planBytes == null || specBytes == null) return null;
    if (planSha256 == null || specSha256 == null) return null;
    return MarshalSubmittedPlan(
      key: key.trim(),
      itemId: itemId.trim(),
      version: version.toInt(),
      state: named,
      refused: refused == null ? '' : (refused as String).trim(),
      link: link == null ? '' : (link as String).trim(),
      planBytes: planBytes,
      planSha256: planSha256,
      specBytes: specBytes,
      specSha256: specSha256,
    );
  }

  Map<String, dynamic> toJson() => <String, dynamic>{
    'key': key,
    'itemId': itemId,
    'version': version,
    'state': state,
    if (refused.isNotEmpty) 'refused': refused,
    if (link.isNotEmpty) 'link': link,
    'planBytes': planBytes,
    'planSha256': planSha256,
    'specBytes': specBytes,
    'specSha256': specSha256,
  };

  static int? _digestSize(Object? value) {
    if (value == null) return 0;
    if (value is! num || value != value.toInt() || value < 0) return null;
    return value.toInt();
  }

  static String? _digestText(Object? value) {
    if (value == null) return '';
    if (value is! String) return null;
    return value;
  }
}

/// One explicit typed reference this conversation attached, beside the
/// transcript node it was attached at (design D3).
@immutable
class MarshalCardReference {
  const MarshalCardReference({required this.nodeId, required this.reference});

  /// The transcript node the reference is shown beside: the message it was
  /// attached to. Empty attaches nothing.
  final String nodeId;

  final MarshalReference reference;
}

/// One recorded handoff, shown at the transcript node it was recorded at
/// (the handoff boundary).
@immutable
class MarshalCardHandoff {
  const MarshalCardHandoff({required this.nodeId, required this.handoff});

  /// The transcript node the handoff boundary is at.
  final String nodeId;

  final HandoffView handoff;
}

/// One completed `factory_submit_plans` call, as the transcript holds it:
/// the node it appeared in, its call identity and its structured answer.
@immutable
class MarshalCardSubmit {
  const MarshalCardSubmit({
    required this.nodeId,
    required this.callId,
    required this.result,
    this.at,
  });

  /// Reads one transcript node's call, or null when the node's payload is
  /// not this answer's complete shape: text that pretends to be a tool's
  /// answer is no result and keeps its plain transcript text.
  static MarshalCardSubmit? fromJson({
    required String nodeId,
    required String callId,
    Object? json,
    DateTime? at,
  }) {
    final result = MarshalSubmitResult.fromJson(json);
    if (result == null) return null;
    return MarshalCardSubmit(
      nodeId: nodeId,
      callId: callId,
      result: result,
      at: at,
    );
  }

  /// Reads one completed `factory_submit_plans` tool call as the transcript
  /// holds it: the tool's own name, the call's identity and its answer text.
  ///
  /// The answer text is the JSON `writeFactoryToolResult` in
  /// web/bridge/mcp_factory_tools.go writes into the tool's text block. A
  /// call of another tool, a call that failed, and text that is not this
  /// complete JSON are all null: what the model said about it never becomes
  /// a result, and the row keeps its plain transcript text.
  static MarshalCardSubmit? fromCallOutput({
    required String nodeId,
    required String callId,
    required String? toolName,
    required String? output,
    bool failed = false,
    DateTime? at,
  }) {
    if (toolName?.trim() != 'factory_submit_plans') return null;
    if (failed) return null;
    final raw = (output ?? '').trim();
    if (raw.isEmpty) return null;
    final Object? decoded;
    try {
      decoded = jsonDecode(raw);
    } catch (_) {
      return null;
    }
    return fromJson(nodeId: nodeId, callId: callId, json: decoded, at: at);
  }

  /// The transcript node the call appeared in.
  final String nodeId;

  /// The call's own identity, as `WireCall.callID` names it.
  final String callId;

  final MarshalSubmitResult result;

  /// When the call answered.
  final DateTime? at;
}

/// One item as the authorized store holds it now, qualified by the proven
/// daemon, the project and the item's host-local id.
class _Record {
  _Record({
    required this.item,
    required this.instance,
    required this.host,
    required this.projectId,
    required this.projectKey,
  });

  final FactoryItem item;
  final String instance;

  /// The host alias the item was read under: display only.
  final String host;

  /// The project's canonical id, or empty when the scope named none.
  final String projectId;

  /// What joins the record: the project's id, or its root when it has none.
  final String projectKey;

  String get key => '$itemKey\u0000${item.id}';

  String get itemKey => '$instance\u0000$projectKey';
}

/// The fresh authorized records the evidence validates against.
class _FreshStore {
  final _byKey = <String, _Record>{};
  final _bySubmission = <String, List<_Record>>{};

  void add(_Record record) {
    _byKey.putIfAbsent(record.key, () => record);
    final submission = record.item.submission;
    if (submission == null) return;
    _bySubmission
        .putIfAbsent(
          '${record.itemKey}\u0000${submission.id}',
          () => <_Record>[],
        )
        .add(record);
  }

  _Record? item(String instance, String projectKey, String id) =>
      _byKey['$instance\u0000$projectKey\u0000$id'];

  /// Every record on one owner, narrowed to [projectId] when it names one.
  Iterable<_Record> recordsOn(String instance, String projectId) sync* {
    for (final record in _byKey.values) {
      if (record.instance != instance) continue;
      if (projectId.isNotEmpty && record.projectId != projectId) continue;
      yield record;
    }
  }

  /// The members of one submission on one owner and project, in position
  /// order and then by id.
  List<_Record> members(String instance, String projectKey, String id) {
    final list = [...?_bySubmission['$instance\u0000$projectKey\u0000$id']]
      ..sort((a, b) {
        final byPosition = (a.item.submission?.position ?? 0).compareTo(
          b.item.submission?.position ?? 0,
        );
        if (byPosition != 0) return byPosition;
        return a.item.id.compareTo(b.item.id);
      });
    return list;
  }
}

/// Resolves a host alias to the daemon instance the app proved, and a
/// project root on that daemon to its scope entry (as in `marshal_work`).
class _OwnerIndex {
  _OwnerIndex(this.scope, this.identityOf) {
    for (final entry in scope.entries) {
      _instances[entry.host] = entry.instance;
      _instances[entry.instance] = entry.instance;
    }
    final servingHost = scope.servingHost;
    if (servingHost.isNotEmpty && scope.servingInstance.isNotEmpty) {
      _instances.putIfAbsent(servingHost, () => scope.servingInstance);
    }
  }

  final MarshalScope scope;
  final MarshalIdentityOf? identityOf;
  final _instances = <String, String>{};
  final _resolved = <String, Future<String>>{};

  Future<String> instanceOf(String hostAlias) async {
    var alias = hostAlias.trim();
    if (alias.isEmpty) alias = scope.servingHost.trim();
    final known = _instances[alias];
    if (known != null) return known;
    final read = identityOf;
    if (read == null) return '';
    return _resolved.putIfAbsent(alias, () async {
      final MarshalDaemonIdentity identity;
      try {
        identity = await read(alias);
      } catch (_) {
        return '';
      }
      if (!identity.proven) return '';
      _instances[alias] = identity.instance;
      return identity.instance;
    });
  }

  MarshalScopeEntry? entryFor(String instance, String projectRoot) {
    for (final entry in scope.entries) {
      if (entry.instance == instance && entry.projectRoot == projectRoot) {
        return entry;
      }
    }
    return null;
  }

  /// Every scope entry that names [projectId] on [instance].
  List<MarshalScopeEntry> entriesOf(String instance, String projectId) => [
    for (final entry in scope.entries)
      if (entry.instance == instance && entry.projectId == projectId) entry,
  ];
}

/// Resolves the conversation cards from the evidence the app already holds.
///
/// [fresh] are the authorized item records the store holds now; every
/// evidence is validated against them and the scope's entries. [identityOf]
/// proves which daemon an alias reaches; an alias it cannot prove is skipped
/// rather than widened to every daemon. [observedAt] is what a card without
/// its own time is dated by. Nothing here dispatches: the result is data for
/// a screen to draw.
Future<MarshalCards> buildMarshalCards({
  required String taskId,
  required MarshalScope scope,
  Iterable<FactoryItem> fresh = const [],
  MarshalIdentityOf? identityOf,
  Iterable<MarshalCardReference> references = const [],
  Iterable<MarshalCardHandoff> handoffs = const [],
  Iterable<MarshalCardSubmit> submits = const [],
  Iterable<MarshalSubmissionLink> links = const [],
  DateTime? observedAt,
}) async {
  final owners = _OwnerIndex(scope, identityOf);
  final store = _FreshStore();
  for (final item in fresh) {
    final instance = await owners.instanceOf(item.hostID);
    if (instance.isEmpty) continue;
    final entry = owners.entryFor(instance, item.projectRoot);
    if (entry == null && !scope.hostLocal) continue;
    final projectId = entry?.projectId ?? '';
    store.add(
      _Record(
        item: item,
        instance: instance,
        host: entry?.host ?? item.hostID,
        projectId: projectId,
        projectKey: projectId.isEmpty ? item.projectRoot : projectId,
      ),
    );
  }

  final cards = <MarshalCard>[];
  final taken = <String>{};
  void add(MarshalCard card) {
    if (taken.add(card.key.key)) cards.add(card);
  }

  /// The verified Studio link that opens one record's own Floor item.
  Place? sourceOf(_Record record) {
    if (record.item.id.trim().isEmpty) return null;
    final alias = record.host.trim().isEmpty
        ? floorLocalHost
        : record.host.trim();
    return Place.floorWithItem(alias, record.item.id);
  }

  /// The verified Studio link that opens a review: Pull requests when any of
  /// [members] carries one, else null.
  Place? reviewOf(Iterable<_Record> members) {
    for (final member in members) {
      if (member.item.pRs.isNotEmpty) return const Place(PlaceKind.pulls);
    }
    return null;
  }

  /// When one record last changed, when its time is readable.
  DateTime? timeOf(_Record record) {
    final raw = record.item.updatedAt.trim();
    if (raw.isEmpty) return null;
    return DateTime.tryParse(raw);
  }

  /// The card one validated record becomes. [approved] and [total] are the
  /// submission's progress as the evidence counts it: the fresh members for
  /// current state, or the plans of the call for its receipt.
  MarshalCard cardOfRecord({
    required MarshalCardKey key,
    required MarshalCardEvidence evidence,
    required _Record record,
    required bool current,
    required int approved,
    required int total,
    String? pullId,
    DateTime? at,
  }) {
    final item = record.item;
    final submission = item.submission;
    final pull = item.pRs.isEmpty ? null : item.pRs.first;
    final worker = item.workers.isEmpty ? null : item.workers.first;
    final kind = submission != null
        ? MarshalCardKind.submission
        : pull != null
        ? MarshalCardKind.pull
        : worker != null
        ? MarshalCardKind.worker
        : MarshalCardKind.work;
    final title = submission != null && submission.title.trim().isNotEmpty
        ? submission.title.trim()
        : item.title;
    final source = sourceOf(record);
    return MarshalCard(
      key: key,
      kind: kind,
      evidence: evidence,
      title: title,
      state: item.state,
      approved: approved,
      total: total,
      host: record.host,
      instance: record.instance,
      projectId: record.projectId,
      itemId: item.id,
      submissionId: submission?.id ?? '',
      pullId: pullId ?? (pull == null ? '' : _pullIdOf(pull)),
      workerId: worker?.agentID ?? '',
      workerSession: worker?.sessionID ?? '',
      workerRole: worker?.role ?? '',
      at: at ?? timeOf(record),
      source: source,
      review: reviewOf([record]),
      current: current,
    );
  }

  /// The progress of one submission as the fresh store counts it.
  (int, int) progressOf(_Record record, String submissionId) {
    final members = store.members(
      record.instance,
      record.projectKey,
      submissionId,
    );
    var approved = 0;
    for (final member in members) {
      if (member.item.state != 'draft') approved++;
    }
    return (approved, members.length);
  }

  // Explicit typed references attached to this conversation: shown once
  // beside the message they were attached to, never moved to another row.
  for (final attached in references) {
    final nodeId = attached.nodeId.trim();
    final reference = attached.reference;
    if (nodeId.isEmpty || !reference.isValid) continue;
    final alias = reference.host.trim().isEmpty
        ? scope.servingHost
        : reference.host.trim();
    final instance = await owners.instanceOf(alias);
    if (instance.isEmpty) continue;
    final projectId = reference.projectId.trim();
    if (projectId.isNotEmpty && !scope.covers(instance, projectId)) continue;
    final key = MarshalCardKey(
      taskId: taskId,
      nodeId: nodeId,
      subject: reference.key,
    );
    switch (reference.kind) {
      case MarshalReferenceKind.host:
      case MarshalReferenceKind.project:
        // Context, never work.
        break;
      case MarshalReferenceKind.item:
        final record = _resolveItem(
          store,
          owners,
          instance,
          projectId,
          reference.resourceId,
        );
        if (record == null) continue;
        final submissionId = record.item.submission?.id ?? '';
        final (approved, total) = submissionId.isEmpty
            ? (0, 0)
            : progressOf(record, submissionId);
        add(
          cardOfRecord(
            key: key,
            evidence: MarshalCardEvidence.reference,
            record: record,
            current: true,
            approved: approved,
            total: total,
            at: observedAt,
          ),
        );
      case MarshalReferenceKind.submission:
        final members = _resolveSubmission(
          store,
          owners,
          instance,
          projectId,
          reference.resourceId,
        );
        if (members == null) continue;
        final first = members.first;
        var approved = 0;
        for (final member in members) {
          if (member.item.state != 'draft') approved++;
        }
        add(
          MarshalCard(
            key: key,
            kind: MarshalCardKind.submission,
            evidence: MarshalCardEvidence.reference,
            title: first.item.submission?.title ?? reference.resourceId,
            state: '',
            approved: approved,
            total: members.length,
            host: first.host,
            instance: first.instance,
            projectId: first.projectId,
            itemId: first.item.id,
            submissionId: reference.resourceId,
            at: observedAt,
            source: sourceOf(first),
            review: reviewOf(members),
            current: true,
          ),
        );
      case MarshalReferenceKind.pullRequest:
        final record = _resolvePull(
          store,
          owners,
          instance,
          projectId,
          reference.resourceId,
        );
        if (record == null) continue;
        final pull = _pullOf(record, reference.resourceId)!;
        add(
          cardOfRecord(
            key: key,
            evidence: MarshalCardEvidence.reference,
            record: record,
            current: true,
            approved: 0,
            total: 0,
            pullId: _pullIdOf(pull),
            at: observedAt,
          ),
        );
      case MarshalReferenceKind.check:
        // A check's source is its own pull request, and the item that
        // carries it is validated against the fresh store.
        final record = _resolveCheck(
          store,
          owners,
          instance,
          projectId,
          reference.resourceId,
        );
        if (record == null) continue;
        final checkName = reference.resourceId.trim();
        add(
          MarshalCard(
            key: key,
            kind: MarshalCardKind.pull,
            evidence: MarshalCardEvidence.reference,
            title: record.item.title,
            state: record.item.state,
            detail: checkName,
            host: record.host,
            instance: record.instance,
            projectId: record.projectId,
            itemId: record.item.id,
            submissionId: record.item.submission?.id ?? '',
            pullId: record.item.pRs.isEmpty
                ? ''
                : _pullIdOf(record.item.pRs.first),
            checkName: checkName,
            at: observedAt,
            source: sourceOf(record),
            review: const Place(PlaceKind.pulls),
            current: true,
          ),
        );
      case MarshalReferenceKind.workerSession:
        _Record? record;
        FactoryWorker? worker;
        for (final candidate in store.recordsOn(instance, projectId)) {
          for (final entry in candidate.item.workers) {
            if (entry.sessionID != reference.resourceId) continue;
            record = candidate;
            worker = entry;
            break;
          }
          if (record != null) break;
        }
        if (record == null || worker == null) continue;
        add(
          MarshalCard(
            key: key,
            kind: MarshalCardKind.worker,
            evidence: MarshalCardEvidence.reference,
            title: record.item.title,
            state: record.item.state,
            detail: worker.role,
            host: record.host,
            instance: record.instance,
            projectId: record.projectId,
            itemId: record.item.id,
            submissionId: record.item.submission?.id ?? '',
            workerId: worker.agentID,
            workerSession: worker.sessionID,
            workerRole: worker.role,
            at: observedAt,
            source: sourceOf(record),
            review: sourceOf(record),
            current: true,
          ),
        );
    }
  }

  // A recorded handoff: its blocked and failed rows, shown once at the
  // handoff boundary the node names.
  for (final attached in handoffs) {
    final nodeId = attached.nodeId.trim();
    if (nodeId.isEmpty) continue;
    final handoff = attached.handoff;
    for (final row in handoff.rows) {
      if (!row.blocked && !row.retryable) continue;
      add(
        MarshalCard(
          key: MarshalCardKey(taskId: taskId, nodeId: nodeId, subject: row.id),
          kind: MarshalCardKind.blocker,
          evidence: MarshalCardEvidence.handoff,
          title: handoff.name,
          state: row.stateWords,
          detail: row.blocked
              ? (row.askLine.isEmpty ? row.stateWords : row.askLine)
              : row.stateWords,
          host: row.host,
          projectId: '',
          itemId: row.id,
          at: row.updatedAt ?? handoff.resultAt ?? handoff.observedAt,
          source: row.thread ?? handoff.task,
          review: row.blocked
              ? const Place(PlaceKind.inbox)
              : const Place(PlaceKind.floor),
          current: true,
        ),
      );
    }
  }

  // A completed factory_submit_plans call: its structured answer is only a
  // lookup hint. Every plan's project, submission, item and version is
  // validated against fresh authorized store data and the owning host, its
  // refusal is kept on the plan it stopped at, and its own link is never
  // followed.
  for (final submit in submits) {
    final nodeId = submit.nodeId.trim();
    final callId = submit.callId.trim();
    if (nodeId.isEmpty || callId.isEmpty) continue;
    final result = submit.result;
    final matches = <MarshalScopeEntry>[];
    for (final entry in scope.entries) {
      if (entry.projectId == result.projectId) matches.add(entry);
    }
    // A project no entry names is denied; one that two entries name is
    // ambiguous. Neither becomes a card.
    if (matches.length != 1) continue;
    final entry = matches.single;
    final entryKey = entry.projectId;
    // Two plans with one label in one call are ambiguous: neither one is
    // known to be the plan the answer meant, so both are refused.
    final labelCounts = <String, int>{};
    for (final plan in result.plans) {
      labelCounts[plan.key] = (labelCounts[plan.key] ?? 0) + 1;
    }
    for (final plan in result.plans) {
      if ((labelCounts[plan.key] ?? 0) != 1) continue;
      final record = store.item(entry.instance, entryKey, plan.itemId);
      if (record == null) continue;
      // A record on another project, or one that belongs to another
      // submission, is an unrelated result.
      if (record.projectKey != entryKey) continue;
      final submission = record.item.submission;
      if (submission == null || submission.id != result.submissionId) {
        continue;
      }
      // A changed revision: the answer stored a version the item no longer
      // holds.
      if (record.item.version != plan.version) continue;
      final key = MarshalCardKey(
        taskId: taskId,
        nodeId: nodeId,
        callId: callId,
        subject: plan.itemId,
      );
      final refused = plan.refused.trim();
      if (refused.isNotEmpty) {
        add(
          MarshalCard(
            key: key,
            kind: MarshalCardKind.blocker,
            evidence: MarshalCardEvidence.submitResult,
            title: submission.title.trim().isEmpty
                ? record.item.title
                : submission.title.trim(),
            state: plan.state,
            approved: 0,
            total: result.plans.length,
            detail: refused,
            host: record.host,
            instance: record.instance,
            projectId: record.projectId,
            itemId: record.item.id,
            submissionId: submission.id,
            at: submit.at ?? timeOf(record),
            source: sourceOf(record),
            review: reviewOf([record]),
            current: false,
          ),
        );
        continue;
      }
      var approved = 0;
      for (final other in result.plans) {
        if (other.approved) approved++;
      }
      add(
        cardOfRecord(
          key: key,
          evidence: MarshalCardEvidence.submitResult,
          record: record,
          current: false,
          approved: approved,
          total: result.plans.length,
          at: submit.at ?? timeOf(record),
        ),
      );
    }
  }

  // A verified submission link: typed identity, resolved on its owner and
  // project to members the fresh store holds now. An incomplete membership
  // is ambiguous and never becomes a card.
  for (final link in links) {
    if (!scope.covers(link.instance, link.projectId)) continue;
    final members = store.members(link.instance, link.projectId, link.id);
    if (!_completeSubmission(members)) continue;
    final first = members.first;
    var approved = 0;
    for (final member in members) {
      if (member.item.state != 'draft') approved++;
    }
    add(
      MarshalCard(
        key: MarshalCardKey(
          taskId: taskId,
          subject: '${link.instance}\u0000${link.projectId}\u0000${link.id}',
        ),
        kind: MarshalCardKind.submission,
        evidence: MarshalCardEvidence.submissionLink,
        title: first.item.submission?.title ?? link.id,
        state: '',
        approved: approved,
        total: members.length,
        host: first.host,
        instance: first.instance,
        projectId: first.projectId,
        itemId: first.item.id,
        submissionId: link.id,
        at: observedAt,
        source: sourceOf(first),
        review: reviewOf(members),
        current: true,
      ),
    );
  }

  return MarshalCards(List.unmodifiable(cards));
}

/// The one fresh record a typed item reference names on its owner and
/// project, or null when none or more than one does.
_Record? _resolveItem(
  _FreshStore store,
  _OwnerIndex owners,
  String instance,
  String projectId,
  String itemId,
) {
  final id = itemId.trim();
  if (id.isEmpty) return null;
  if (projectId.isNotEmpty) {
    final entry = owners.entriesOf(instance, projectId);
    if (entry.length != 1) return null;
    return store.item(instance, projectId, id);
  }
  // No project named: the record is resolved only when exactly one scope
  // project on that daemon holds the id.
  final found = <_Record>[];
  for (final entry in owners.scope.entries) {
    if (entry.instance != instance) continue;
    final record = store.item(instance, entry.projectId, id);
    if (record != null) found.add(record);
  }
  return found.length == 1 ? found.single : null;
}

/// The members a typed submission reference names on its owner and project,
/// or null when the membership is missing, incomplete or ambiguous.
List<_Record>? _resolveSubmission(
  _FreshStore store,
  _OwnerIndex owners,
  String instance,
  String projectId,
  String submissionId,
) {
  final id = submissionId.trim();
  if (id.isEmpty) return null;
  if (projectId.isNotEmpty) {
    final entry = owners.entriesOf(instance, projectId);
    if (entry.length != 1) return null;
    final members = store.members(instance, projectId, id);
    return _completeSubmission(members) ? members : null;
  }
  // No project named: the membership is resolved only when exactly one
  // scope project on that daemon holds it. Two projects that both hold the
  // id are ambiguous and never merged into one submission.
  final found = <String, List<_Record>>{};
  for (final entry in owners.scope.entries) {
    if (entry.instance != instance) continue;
    final key = entry.projectId;
    if (found.containsKey(key)) continue;
    final members = store.members(instance, key, id);
    if (members.isEmpty) continue;
    if (!_completeSubmission(members)) return null;
    found[key] = members;
  }
  return found.length == 1 ? found.values.single : null;
}

/// Whether a submission's membership covers positions 1..size with no
/// duplicate and no gap: an incomplete membership is ambiguous.
bool _completeSubmission(List<_Record> members) {
  if (members.isEmpty) return false;
  final positions = <int>{};
  int? size;
  for (final member in members) {
    final ref = member.item.submission;
    if (ref == null) return false;
    if (ref.size < 1) return false;
    if (size != null && ref.size != size) return false;
    size = ref.size;
    if (ref.position < 1 || ref.position > ref.size) return false;
    if (!positions.add(ref.position)) return false;
  }
  if (size == null || positions.length != size) return false;
  for (var i = 1; i <= size; i++) {
    if (!positions.contains(i)) return false;
  }
  return true;
}

/// The one fresh record carrying a pull request a typed reference names,
/// or null when none or more than one does.
_Record? _resolvePull(
  _FreshStore store,
  _OwnerIndex owners,
  String instance,
  String projectId,
  String pullId,
) {
  final id = pullId.trim();
  if (id.isEmpty) return null;
  final found = <_Record>[];
  for (final record in store.recordsOn(instance, projectId)) {
    final pull = _pullOf(record, id);
    if (pull == null) continue;
    found.add(record);
  }
  return found.length == 1 ? found.single : null;
}

/// The one fresh record on one owner and project that carries the pull
/// request a check belongs to, or null when none or more than one does.
///
/// A check is named by its own name, which is not an item id: the only
/// record it can be validated against is the one pull request the scope
/// holds. Two pull requests on one project make it ambiguous, so it never
/// becomes a card.
_Record? _resolveCheck(
  _FreshStore store,
  _OwnerIndex owners,
  String instance,
  String projectId,
  String checkName,
) {
  if (checkName.trim().isEmpty) return null;
  final found = <_Record>[];
  for (final record in store.recordsOn(instance, projectId)) {
    if (record.item.pRs.isEmpty) continue;
    found.add(record);
  }
  return found.length == 1 ? found.single : null;
}

/// The pull request [id] names on one record, by its URL, node id, forge
/// id or `#number`, or null when none matches.
FactoryPR? _pullOf(_Record record, String id) {
  for (final pull in record.item.pRs) {
    if (pull.url.trim() == id) return pull;
    if (pull.nodeID.trim() == id) return pull;
    if ((pull.forgeID ?? '').trim() == id) return pull;
    if ('#${pull.number}' == id) return pull;
  }
  return null;
}

/// What a card calls its pull request: the record's own URL, or its number
/// when it carried no URL.
String _pullIdOf(FactoryPR pull) {
  final url = pull.url.trim();
  return url.isEmpty ? '#${pull.number}' : url;
}
