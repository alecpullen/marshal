// The supervisor's read model for the coordinator screen (supervisor design D1,
// D2, D3): the scope a conversation may read, resolved from the operator's own
// readable projects, and one coherent operational snapshot drawn from the stores
// that already read each host.
//
// Nothing here polls and nothing here dispatches: the stores own every read, the
// clock and every command, and this only projects what they hold. A link is only
// ever built from a daemon identity the app proved, never from an alias, and an
// identity that cannot be proven stays explicit rather than widening to every
// host.

// A private named parameter cannot be an initializing formal: the supervisor's
// stores are private and their parameters are named.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/host.dart' show HostReach;
import 'factory_store.dart' show FactoryStore, isActiveItem;
import 'fleet_store.dart' show FleetStore, describeFailure;
import 'inbox_model.dart' show Ask, AskKind, InboxModel;
import 'marshal_model.dart';
import 'place.dart';
import 'pulls_model.dart' show PullGroup, PullsModel;
import 'queue_model.dart' show QueueModel, QueueRow;
import 'thread_ref.dart' show ThreadStatus;
import 'work_item_model.dart' show Stage, stageOf, statusOfItem;

/// What the app proved about which daemon one host alias reaches, or why it
/// could not prove it.
///
/// An alias is transport: two aliases that reach one daemon are one identity,
/// and the same project id on two daemons is two projects. The identity is the
/// daemon's own `DaemonInfo.instanceID` — never the alias, and never the SSH
/// destination or the URL the alias was configured with.
@immutable
class MarshalDaemonIdentity {
  /// A daemon whose identity was proven.
  const MarshalDaemonIdentity(this.instance) : reason = null;

  /// A daemon nothing proved, with why in the app's own words.
  const MarshalDaemonIdentity.unproven(this.reason) : instance = '';

  /// The daemon's own instance id, or empty when it was not proven.
  final String instance;

  /// Why the daemon could not be proven, or null when it was.
  final String? reason;

  bool get proven => instance.trim().isNotEmpty;

  @override
  bool operator ==(Object other) =>
      other is MarshalDaemonIdentity &&
      other.instance == instance &&
      other.reason == reason;

  @override
  int get hashCode => Object.hash(instance, reason);

  @override
  String toString() => proven
      ? 'MarshalDaemonIdentity($instance)'
      : 'MarshalDaemonIdentity.unproven(${reason ?? ''})';
}

/// Reads which daemon one host alias reaches.
///
/// It is injected rather than read here, so a test drives every answer with no
/// socket: `Host.daemonIdentity()` in the app and a scripted answer in a test.
typedef MarshalIdentityOf = Future<MarshalDaemonIdentity> Function(String host);

/// One project on one host as the operator may read it now, as the app last read
/// it from the bridge.
///
/// It is the current readable project bindings the scope is resolved against:
/// [readable] false is a denial or a revocation and stays one until a fresh read
/// says otherwise. A binding that names no project at all is ambiguous and is
/// left out rather than read as every project on that host.
@immutable
class MarshalBinding {
  const MarshalBinding({
    this.host = '',
    required this.projectId,
    this.projectRoot = '',
    this.readable = true,
    this.reason,
  });

  /// The alias the binding was read under, or empty for the daemon serving the
  /// read.
  final String host;

  /// The project's canonical id on that daemon, never a path.
  final String projectId;

  /// The project's root on that daemon, when the read named one. It is what
  /// matches a factory item or a pull request, which the bridge names by root
  /// rather than by the opaque project id; it is display and matching only and
  /// never part of the identity.
  final String projectRoot;

  /// Whether the operator may read it now.
  final bool readable;

  /// The bridge's own words for a refusal, when it gave any.
  final String? reason;
}

/// One host-qualified project a [MarshalScope] names.
///
/// A resolved entry is identified by the daemon's instance and the project's
/// canonical id: the same project id on two daemons is two entries, and two
/// aliases of one daemon are one. An unresolved entry names the alias it was
/// read under and says why the daemon could not be proven: it is a source the
/// screen shows as missing coverage, and it never stands for every host.
@immutable
class MarshalScopeEntry {
  const MarshalScopeEntry({
    required this.instance,
    required this.host,
    required this.projectId,
    this.projectRoot = '',
    this.reason,
  });

  /// The proven daemon instance id, or empty when it was not proven.
  final String instance;

  /// The alias the entry was named under: display once [instance] is proven,
  /// and half of the identity when it is not.
  final String host;

  /// The project's canonical id on that daemon, never a path.
  final String projectId;

  /// The project's root on that daemon, when a read named one: what matches
  /// the factory items and pull requests that carry a root.
  final String projectRoot;

  /// Why this source could not be read: null for a source in scope, and the
  /// app's own words for one that could not be proven or read.
  final String? reason;

  bool get resolved => instance.trim().isNotEmpty;

  /// What makes two entries one: the daemon's instance and the project's
  /// canonical id once it was proven, the alias and the project id before.
  String get key =>
      resolved ? 'i:$instance\u0000$projectId' : 'h:$host\u0000$projectId';

  @override
  bool operator ==(Object other) =>
      other is MarshalScopeEntry && other.key == key;

  @override
  int get hashCode => key.hashCode;

  @override
  String toString() => resolved
      ? 'MarshalScopeEntry($instance $projectId)'
      : 'MarshalScopeEntry.unresolved($host $projectId)';
}

/// What a [MarshalScope] is for: the entry, a draft, or one task.
enum MarshalScopeKind { entry, draft, task }

/// The effective scope a screen may read, as one value.
///
/// [entries] are the host-qualified projects the operator may read and that the
/// shown task's own recorded scope also names: for a task, the intersection of
/// the recorded scope with the operator's current readable projects; for a
/// host-local task or draft, the readable projects of the serving daemon; for
/// the entry, the operator's readable projects on the selected hosts.
/// [unresolved] are the sources that could not be proven: a host that no longer
/// answers, a refusal, or a project the operator may not read now. They are
/// kept explicit so the screen shows missing coverage rather than telling a
/// person nothing needs them.
@immutable
class MarshalScope {
  const MarshalScope({
    required this.servingHost,
    required this.servingInstance,
    required this.kind,
    this.taskId = '',
    this.hostLocal = false,
    required this.entries,
    required this.unresolved,
  });

  /// The alias the read is served by: what `MarshalModel.host` names, and what
  /// an empty owner means.
  final String servingHost;

  /// The serving daemon's proven instance id, or empty when it was not proven.
  final String servingInstance;

  final MarshalScopeKind kind;

  /// The open task's durable id, or empty for the entry and a draft.
  final String taskId;

  /// Whether the scope is the serving daemon's own rather than a scope its task
  /// recorded: an empty recorded scope, a host-local draft or the entry.
  final bool hostLocal;

  /// The resolved, readable entries, in the order they were named.
  final List<MarshalScopeEntry> entries;

  /// The sources that could not be proven, in the order they were named.
  final List<MarshalScopeEntry> unresolved;

  /// The daemons this scope reaches, in the order they were first named.
  List<String> get instances {
    final names = <String>[];
    for (final entry in entries) {
      if (!names.contains(entry.instance)) names.add(entry.instance);
    }
    return List.unmodifiable(names);
  }

  /// Whether the scope reaches more than one daemon: what makes a task a
  /// cross-host one.
  bool get spansHosts => instances.length > 1;

  /// Whether the scope may read one project on one daemon. It reads [entries]
  /// only: an unresolved source is never read.
  bool covers(String instance, String projectId) {
    for (final entry in entries) {
      if (entry.instance == instance && entry.projectId == projectId) {
        return true;
      }
    }
    return false;
  }

  /// Whether the scope reaches one daemon at all.
  bool coversInstance(String instance) {
    for (final entry in entries) {
      if (entry.instance == instance) return true;
    }
    return false;
  }

  /// Whether the scope may read any project on one daemon whose root is [root].
  ///
  /// A factory item and a pull request are named by their root rather than by
  /// the opaque project id, so this is what scopes them: a daemon named here
  /// with no root recorded matches nothing rather than everything.
  bool coversRoot(String instance, String root) {
    if (root.trim().isEmpty) return false;
    for (final entry in entries) {
      if (entry.instance == instance && entry.projectRoot == root) return true;
    }
    return false;
  }

  @override
  bool operator ==(Object other) =>
      other is MarshalScope &&
      other.servingInstance == servingInstance &&
      other.kind == kind &&
      other.taskId == taskId &&
      other.hostLocal == hostLocal &&
      _sameSet(other.entries, entries) &&
      _sameSet(other.unresolved, unresolved);

  @override
  int get hashCode => Object.hash(
    servingInstance,
    kind,
    taskId,
    hostLocal,
    Object.hashAllUnordered([for (final entry in entries) entry.key]),
    Object.hashAllUnordered([for (final entry in unresolved) entry.key]),
  );

  @override
  String toString() =>
      'MarshalScope(${kind.name}, ${entries.length} entries, '
      '${unresolved.length} unresolved)';
}

bool _sameSet(List<MarshalScopeEntry> a, List<MarshalScopeEntry> b) {
  final left = {for (final entry in a) entry.key};
  final right = {for (final entry in b) entry.key};
  return left.length == right.length && left.containsAll(right);
}

/// Resolves the effective scope for what the destination is showing.
///
/// [bindings] are the operator's current readable project bindings, as the app
/// last read them; [identityOf] reads which daemon one alias reaches;
/// [selectedHosts] are the hosts the operator selected for an entry, and empty
/// means the serving host alone.
///
/// A host-local task (an empty recorded scope) and a host-local draft (no chosen
/// target) cover only the serving daemon's own readable projects, and only when
/// the app proved which daemon that is: an unproven serving daemon leaves the
/// sources unresolved rather than widening them to every host. A task or draft
/// that names hosts intersects its recorded scope with the operator's readable
/// projects: a project the operator may not read now, or a host that no longer
/// answers, is never in scope.
Future<MarshalScope> resolveMarshalScope({
  required MarshalModel model,
  required List<MarshalBinding> bindings,
  required MarshalIdentityOf identityOf,
  List<String> selectedHosts = const [],
}) async {
  final servingHost = model.host.trim();
  final task = model.task;
  final draft = model.draftId;
  final kind = task != null
      ? MarshalScopeKind.task
      : (draft != null ? MarshalScopeKind.draft : MarshalScopeKind.entry);
  final recorded = task?.scope ?? const <MarshalTarget>[];
  final chosen = kind == MarshalScopeKind.draft
      ? model.chosenTargets
      : const <MarshalTarget>[];

  // An alias is transport, so it resolves once: an owner left empty is the
  // daemon serving the read, and it maps to that daemon's instance only when
  // the app proved which daemon it is.
  String aliasOf(String host) {
    final alias = host.trim();
    return alias.isEmpty ? servingHost : alias;
  }

  final identities = <String, Future<MarshalDaemonIdentity>>{};
  Future<MarshalDaemonIdentity> identityFor(String host) {
    final alias = aliasOf(host);
    return identities.putIfAbsent(alias, () => identityOf(alias));
  }

  final serving = await identityFor(servingHost);

  // The operator's readable project bindings, keyed by the daemon's instance:
  // two aliases of one daemon are one owner, and the same project id on two
  // daemons is two projects.
  final readable = <String>{};
  final refused = <String, String>{};
  final readableEntries = <String, List<MarshalScopeEntry>>{};
  final unprovenEntries = <String, List<MarshalScopeEntry>>{};

  for (final binding in bindings) {
    final projectId = binding.projectId.trim();
    // A binding that names no project is ambiguous: it names no project this
    // scope may read, and is never every project on the host.
    if (projectId.isEmpty) continue;
    final alias = aliasOf(binding.host);
    final identity = await identityFor(alias);
    if (identity.proven) {
      final key = '${identity.instance}\u0000$projectId';
      if (!binding.readable) {
        refused.putIfAbsent(
          key,
          () => binding.reason ?? 'Reading it was refused',
        );
        continue;
      }
      readable.add(key);
      final root = binding.projectRoot.trim();
      final list = readableEntries.putIfAbsent(
        identity.instance,
        () => <MarshalScopeEntry>[],
      );
      if (!list.any(
        (entry) => entry.key == 'i:${identity.instance}\u0000$projectId',
      )) {
        list.add(
          MarshalScopeEntry(
            instance: identity.instance,
            host: alias,
            projectId: projectId,
            projectRoot: root,
          ),
        );
      }
    } else if (binding.readable) {
      final words = identity.reason ?? 'Its daemon could not be identified';
      final list = unprovenEntries.putIfAbsent(
        alias,
        () => <MarshalScopeEntry>[],
      );
      if (!list.any((entry) => entry.key == 'h:$alias\u0000$projectId')) {
        list.add(
          MarshalScopeEntry(
            instance: '',
            host: alias,
            projectId: projectId,
            projectRoot: binding.projectRoot.trim(),
            reason: words,
          ),
        );
      }
    }
  }

  final entries = <MarshalScopeEntry>[];
  final unresolved = <MarshalScopeEntry>[];
  final seen = <String>{};

  void addEntry(MarshalScopeEntry entry) {
    if (!seen.add(entry.key)) return;
    if (entry.resolved) {
      entries.add(entry);
    } else {
      unresolved.add(entry);
    }
  }

  /// One named project of a task, a draft or a host: it is in scope only when
  /// the operator may read it now and the daemon that owns it was proven.
  Future<void> addTarget(MarshalTarget target) async {
    final projectId = target.projectId.trim();
    if (projectId.isEmpty) return;
    final alias = aliasOf(target.host);
    final identity = await identityFor(alias);
    if (!identity.proven) {
      addEntry(
        MarshalScopeEntry(
          instance: '',
          host: alias,
          projectId: projectId,
          reason: identity.reason ?? 'Its daemon could not be identified',
        ),
      );
      return;
    }
    final key = '${identity.instance}\u0000$projectId';
    if (readable.contains(key)) {
      addEntry(
        MarshalScopeEntry(
          instance: identity.instance,
          host: alias,
          projectId: projectId,
          projectRoot: _rootOf(
            readableEntries[identity.instance],
            identity.instance,
            projectId,
          ),
        ),
      );
      return;
    }
    addEntry(
      MarshalScopeEntry(
        instance: '',
        host: alias,
        projectId: projectId,
        reason: refused[key] ?? 'Not in the operator’s readable projects',
      ),
    );
  }

  /// One host's own readable projects: what a host-local scope, a host the
  /// entry selected, or a scope's recorded host covers.
  Future<void> addHost(String host) async {
    final alias = aliasOf(host);
    final identity = await identityFor(alias);
    if (identity.proven) {
      for (final entry
          in readableEntries[identity.instance] ??
              const <MarshalScopeEntry>[]) {
        addEntry(entry);
      }
      return;
    }
    for (final entry in unprovenEntries[alias] ?? const <MarshalScopeEntry>[]) {
      addEntry(entry);
    }
  }

  var hostLocal = false;
  switch (kind) {
    case MarshalScopeKind.entry:
      hostLocal = true;
      final hosts = selectedHosts.isEmpty ? [servingHost] : selectedHosts;
      for (final host in hosts) {
        await addHost(host);
      }
    case MarshalScopeKind.task:
      if (recorded.isEmpty) {
        // The host-local scope: the serving daemon's own readable projects,
        // and only when the app proved which daemon that is.
        hostLocal = true;
        await addHost(servingHost);
      } else {
        for (final target in recorded) {
          await addTarget(target);
        }
      }
    case MarshalScopeKind.draft:
      if (chosen.isEmpty) {
        hostLocal = true;
        await addHost(servingHost);
      } else {
        for (final target in chosen) {
          await addTarget(target);
        }
      }
  }

  return MarshalScope(
    servingHost: servingHost,
    servingInstance: serving.instance,
    kind: kind,
    taskId: task?.id ?? '',
    hostLocal: hostLocal,
    entries: List.unmodifiable(entries),
    unresolved: List.unmodifiable(unresolved),
  );
}

String _rootOf(
  List<MarshalScopeEntry>? entries,
  String instance,
  String projectId,
) {
  for (final entry in entries ?? const <MarshalScopeEntry>[]) {
    if (entry.instance == instance && entry.projectId == projectId) {
      return entry.projectRoot;
    }
  }
  return '';
}

/// One thing that needs the person, as the snapshot found it.
///
/// It is drawn once however many sources reported it: [key] is the exact
/// identity of the request, so one source that raised two requests is two rows
/// and the same project id on two daemons is two rows more.
@immutable
class SupervisorAttention {
  const SupervisorAttention({
    required this.key,
    required this.kind,
    required this.text,
    required this.age,
    required this.host,
    required this.instance,
    this.projectId = '',
    this.projectRoot = '',
    this.sourceKind = '',
    this.sourceId = '',
    this.place,
  });

  /// What makes two of them one request: the exact identity, never a title or
  /// the text alone.
  final String key;

  final MarshalEntryKind kind;

  /// Display text the daemon wrote, never markup.
  final String text;

  /// How long it has waited.
  final Duration age;

  /// The alias of the host that reported it: display only.
  final String host;

  /// The daemon's proven instance id, or empty when it was not proven.
  final String instance;

  /// The project the source names, when it names one.
  final String projectId;

  /// The project's root, when the source names one.
  final String projectRoot;

  /// What kind of source raised it: "agent", "intake", "pull", "review", as
  /// the daemon wrote it.
  final String sourceKind;

  /// The source's own id.
  final String sourceId;

  /// Where the daemon said it opens, or null when it named no destination
  /// this build can honour.
  final Place? place;

  @override
  String toString() => 'SupervisorAttention(${kind.name}, ${age.inMinutes}m)';
}

/// One project's contribution to the snapshot's coverage, with the daemon that
/// owns it.
@immutable
class SupervisorSource {
  const SupervisorSource({required this.instance, required this.source});

  /// The daemon's proven instance id.
  final String instance;

  /// The daemon's own answer about one project.
  final MarshalSource source;

  /// What makes two of these one source: the daemon and the project. The same
  /// project id on two daemons is two sources.
  String get key => '$instance\u0000${source.projectId}';

  bool get fresh => source.fresh;

  @override
  String toString() => 'SupervisorSource(${source.freshness.name})';
}

/// One assignment of the open task, in scope, with the daemon that runs it.
@immutable
class SupervisorAssignment {
  const SupervisorAssignment({
    required this.assignment,
    required this.instance,
  });

  final MarshalAssignment assignment;

  /// The daemon's proven instance id for the project it went to.
  final String instance;

  /// Whether it links a thread that was already running rather than one it
  /// started: an observed link is context, never work this conversation owns.
  bool get observed => assignment.state == MarshalAssignmentState.linked;

  @override
  String toString() =>
      'SupervisorAssignment(${assignment.id}, ${assignment.state.name})';
}

/// One daemon's lanes: how many an order holds now and how many it runs.
@immutable
class SupervisorLanes {
  const SupervisorLanes({
    required this.host,
    required this.instance,
    required this.occupied,
    required this.known,
    required this.read,
    this.rows = const [],
  });

  /// The alias of the host whose queue was read.
  final String host;

  /// The daemon's proven instance id: what makes one owner, so two aliases of
  /// one daemon count once.
  final String instance;

  /// How many of its lanes an order holds now.
  final int occupied;

  /// How many lanes the daemon runs.
  final int known;

  /// Whether the daemon's queue has been read at all: a queue nobody read has
  /// no lane count, which is not zero lanes.
  final bool read;

  /// The queue's own rows that are in the snapshot's scope.
  final List<QueueRow> rows;

  @override
  String toString() =>
      'SupervisorLanes($host, $occupied/$known${read ? '' : ' unread'})';
}

/// The lanes the snapshot covers, counted once per owner.
///
/// A lane belongs to the host that runs it, never to a project: when the scope
/// names some of its projects and not all of them, [hostWide] says so, because
/// the lanes are the whole host's and are not narrowed to the projects shown.
@immutable
class SupervisorCapacity {
  const SupervisorCapacity({
    required this.occupied,
    required this.known,
    required this.hostWide,
    required this.owners,
  });

  final int occupied;
  final int known;
  final bool hostWide;
  final List<SupervisorLanes> owners;

  @override
  String toString() => 'SupervisorCapacity($occupied/$known)';
}

/// Factory totals for the work in scope, by the Floor's own definitions.
///
/// [blocked] is a subset that need not be additive: an order waiting on the
/// scheduler can also be queued, so the four are never summed into a total.
@immutable
class SupervisorFactoryTotals {
  const SupervisorFactoryTotals({
    required this.running,
    required this.queued,
    required this.waiting,
    required this.blocked,
    required this.inReview,
  });

  /// Orders a worker is running for now (`ThreadStatus.running`), not one whose
  /// checks or wait the Floor counts as waiting on checks.
  final int running;

  /// Orders the daemon has queued (`state == 'queued'`), whether or not they
  /// also wait for the person.
  final int queued;

  /// Orders waiting on their own checks (`state == 'checking'`): they are
  /// counted apart from running, as the Floor's attention line counts them.
  final int waiting;

  /// Orders blocked on something other than a lane or the person, by the
  /// queue's own reason — what the Floor's queue view calls blocked. A blocked
  /// order can also be queued, so this is never added to the count above.
  final int blocked;

  /// Orders at the review stage, by the Floor's own stage map.
  final int inReview;

  @override
  String toString() =>
      'SupervisorFactoryTotals(running $running, queued $queued, '
      'blocked $blocked, in review $inReview)';
}

/// One host the snapshot covers: what the app can reach of it, and the scoped
/// projects it answered for.
@immutable
class SupervisorHost {
  const SupervisorHost({
    required this.host,
    required this.instance,
    required this.reach,
    required this.lastContact,
    required this.sources,
    required this.lanes,
  });

  /// The alias the fleet lists it under.
  final String host;

  /// The daemon's proven instance id, or empty when it could not be proven.
  final String instance;

  final HostReach reach;

  /// When it was last heard from, or null when it never has been.
  final DateTime? lastContact;

  /// The scoped read's sources that belong to this daemon.
  final List<SupervisorSource> sources;

  /// The daemon's lanes, when the scope covers the host's queue at all.
  final SupervisorLanes? lanes;

  @override
  String toString() => 'SupervisorHost($host, ${reach.name})';
}

/// One coherent operational snapshot for a scope, as the coordinator screen
/// draws it (design D2).
///
/// It is immutable and it is one answer: the attention, the assignments, the
/// coverage, the age and the capacity all describe the same scope at the same
/// moment. Only a complete, fresh read with nothing waiting can say all clear —
/// a partial one, a source that did not answer, a failed refresh or an
/// unresolved project loses the claim.
@immutable
class SupervisorSnapshot {
  const SupervisorSnapshot({
    required this.scope,
    required this.observedAt,
    required this.readAt,
    required this.age,
    required this.attention,
    required this.sources,
    required this.hosts,
    required this.assignments,
    required this.assignmentsAt,
    required this.assignmentsFailure,
    required this.totals,
    required this.capacity,
    required this.allClear,
    required this.partial,
    required this.limited,
    required this.cachedOnly,
    required this.readFailure,
  });

  final MarshalScope scope;

  /// When this snapshot was derived: the timestamp a screen shows.
  final DateTime observedAt;

  /// When the daemon's attention read was made, or null when none was.
  final DateTime? readAt;

  /// How old the answer is, as of [observedAt]: null when nothing has been
  /// read.
  final Duration? age;

  /// The attention in scope, one row per exact request.
  final List<SupervisorAttention> attention;

  /// The daemon's coverage of the scope's projects.
  final List<SupervisorSource> sources;

  /// The hosts the scope covers, with what the app can reach of each.
  final List<SupervisorHost> hosts;

  /// The open task's assignments in scope.
  final List<SupervisorAssignment> assignments;

  /// When the assignments were last observed, or null when never.
  final DateTime? assignmentsAt;

  /// Why the last assignments read failed, in the bridge's words, or null: the
  /// handoff may be behind, and the screen says so.
  final String? assignmentsFailure;

  /// The Factory totals for the work in scope.
  final SupervisorFactoryTotals totals;

  /// The lanes the snapshot covers.
  final SupervisorCapacity capacity;

  /// Whether the screen may say nothing needs the person.
  final bool allClear;

  /// Whether the read covered less than the task's whole scope
  /// (`MarshalRead.partial`, as the daemon answered).
  final bool partial;

  /// Whether the answer covers less than the scope: a partial read, a refresh
  /// this build could not make, or a cached answer (`MarshalModel.limited`).
  final bool limited;

  /// Whether the answer is one this build could not refresh
  /// (`MarshalModel.cachedOnly`): the age is what a person reads, and no
  /// all-clear is ever claimed from it.
  final bool cachedOnly;

  /// Why the last read could not be refreshed, in the bridge's words.
  final String? readFailure;

  /// The sources the scope could not prove, as the scope kept them.
  List<MarshalScopeEntry> get unresolved => scope.unresolved;

  /// The attention the scope could not place on a host it covers, by exact
  /// identity.
  List<SupervisorAttention> get unplaced => [
    for (final row in attention)
      if (!scope.coversInstance(row.instance)) row,
  ];

  @override
  String toString() =>
      'SupervisorSnapshot(${attention.length} attention, '
      '${totals.running} running${allClear ? ', all clear' : ''})';
}

/// One host's queue, as the snapshot reads its lanes and rows.
@immutable
class SupervisorQueue {
  const SupervisorQueue({required this.host, required this.queue});

  /// The alias of the host whose queue this is.
  final String host;

  final QueueModel queue;
}

/// The supervisor's listener: one coherent snapshot for the scope a
/// conversation is reading, drawn from the stores that already read each host.
///
/// It adds no poller of its own: it follows the stores' own notifications,
/// coalescing a burst into one derivation, and it discards a derivation that
/// lands after the scope moved. It holds no state the stores do not: what it
/// reads, it reads from them at the moment the snapshot is derived.
class MarshalSupervisor extends ChangeNotifier {
  MarshalSupervisor({
    required MarshalModel model,
    required FactoryStore factory,
    required FleetStore fleet,
    required InboxModel inbox,
    required PullsModel pulls,
    required List<SupervisorQueue> queues,
    List<SupervisorQueue> Function()? queuesFor,
    required MarshalIdentityOf identityOf,
    List<MarshalBinding> Function()? bindings,
    List<String> Function()? selectedHosts,
    DateTime Function()? now,
  }) : _model = model,
       _factory = factory,
       _fleet = fleet,
       _inbox = inbox,
       _pulls = pulls,
       _queues = List.unmodifiable(queues),
       _queuesFor = queuesFor,
       _identityOf = identityOf,
       _bindings = bindings ?? (() => const <MarshalBinding>[]),
       _selectedHosts = selectedHosts ?? (() => const <String>[]),
       _now = now ?? DateTime.now {
    _sources = <Listenable>[_model, _factory, _fleet, _inbox, _pulls];
  }

  final MarshalModel _model;
  final FactoryStore _factory;
  final FleetStore _fleet;
  final InboxModel _inbox;
  final PullsModel _pulls;
  final List<SupervisorQueue> _queues;
  final List<SupervisorQueue> Function()? _queuesFor;
  final MarshalIdentityOf _identityOf;
  final List<MarshalBinding> Function() _bindings;
  final List<String> Function() _selectedHosts;
  final DateTime Function() _now;

  late final List<Listenable> _sources;
  final _queueSources = <Listenable>{};

  /// The queues this derivation reads: a host added after the first
  /// derivation reaches its queue through this, and a queue nobody read
  /// stays out until its host is in scope.
  List<SupervisorQueue> get _currentQueues => _queuesFor?.call() ?? _queues;

  SupervisorSnapshot? _snapshot;
  String? _failure;
  bool _started = false;
  bool _scheduled = false;
  bool _disposed = false;
  int _deriving = 0;
  int _deriveSeq = 0;

  /// The newest snapshot, or null before the first scope resolves.
  SupervisorSnapshot? get snapshot => _snapshot;

  /// Whether a derivation is in flight.
  bool get loading => _deriving > 0;

  /// Why the last derivation failed, in the app's words, or null.
  String? get failure => _failure;

  /// Starts following the stores: the first derivation runs at once.
  void start() {
    if (_disposed || _started) return;
    _started = true;
    for (final source in _sources) {
      source.addListener(_changed);
    }
    _syncQueues();
    unawaited(_derive());
  }

  /// Stops following the stores without disposing: a later [start] derives
  /// again from what the stores hold then.
  void stop() {
    if (!_started) return;
    _started = false;
    for (final source in _sources) {
      source.removeListener(_changed);
    }
    for (final source in _queueSources) {
      source.removeListener(_changed);
    }
    _queueSources.clear();
  }

  /// Follows the queues the current hosts hold: a queue added by a later
  /// host is listened to, and one whose host left is released.
  void _syncQueues() {
    if (!_started) return;
    final next = {for (final entry in _currentQueues) entry.queue};
    for (final source in _queueSources.toList()) {
      if (next.contains(source)) continue;
      source.removeListener(_changed);
      _queueSources.remove(source);
    }
    for (final source in next) {
      if (_queueSources.add(source)) source.addListener(_changed);
    }
  }

  /// Derives again: what a screen's own refresh asks for. It never reads a
  /// host itself — it re-resolves the scope and re-reads what the stores
  /// already hold.
  Future<void> refresh() => _derive();

  /// A store changed: a burst of notifications coalesces into one derivation,
  /// so a snapshot that moves several things at once is derived once.
  void _changed() {
    if (_disposed || !_started || _scheduled) return;
    _scheduled = true;
    scheduleMicrotask(() {
      _scheduled = false;
      if (_disposed || !_started) return;
      unawaited(_derive());
    });
  }

  Future<void> _derive() async {
    if (_disposed) return;
    _syncQueues();
    final seq = ++_deriveSeq;
    _deriving++;
    notifyListeners();
    try {
      final scope = await resolveMarshalScope(
        model: _model,
        bindings: _bindings(),
        identityOf: _identityOf,
        selectedHosts: _selectedHosts(),
      );
      // The scope moved: a snapshot for the one a person left is no longer
      // this destination's answer, so it is set aside until the new one is
      // ready.
      final previous = _snapshot;
      if (previous != null && previous.scope != scope) {
        if (_disposed || seq != _deriveSeq) return;
        _snapshot = null;
        notifyListeners();
      }
      final next = await _project(scope);
      if (_disposed || seq != _deriveSeq) return;
      _snapshot = next;
      _failure = null;
    } catch (error) {
      if (_disposed || seq != _deriveSeq) return;
      _failure = describeFailure(error);
    } finally {
      _deriving--;
      if (!_disposed && seq == _deriveSeq) notifyListeners();
    }
  }

  /// Projects one snapshot for [scope]: one answer for one scope at this
  /// moment. Nothing here asks a host to read anything — every value comes
  /// from what the stores hold — and a derivation a newer one overtook is
  /// discarded by [_derive], which checks its own generation after waiting.
  Future<SupervisorSnapshot> _project(MarshalScope scope) async {
    final now = _now();
    final queues = _currentQueues;
    final identities = <String, Future<MarshalDaemonIdentity>>{};
    Future<MarshalDaemonIdentity> identityFor(String host) {
      final trimmed = host.trim();
      final alias = trimmed.isEmpty ? scope.servingHost : trimmed;
      return identities.putIfAbsent(alias, () => _identityOf(alias));
    }

    // The attention: the coordinator's own read, the fleet's Needs you and a
    // pull request whose checks are failing. One row per exact identity, so a
    // request reported twice is drawn once and two requests from one source
    // stay two.
    final attention = <SupervisorAttention>[];
    final attentionKeys = <String>{};
    void addAttention(SupervisorAttention row) {
      if (!attentionKeys.add(row.key)) return;
      attention.add(row);
    }

    // The scope's coverage: one source per daemon and project. Two aliases of
    // one daemon are one source, and the same project id on two daemons is two.
    final sources = <SupervisorSource>[];
    final sourceAt = <String, int>{};
    void addSource(SupervisorSource row) {
      final at = sourceAt[row.key];
      if (at == null) {
        sourceAt[row.key] = sources.length;
        sources.add(row);
        return;
      }
      sources[at] = _newerSource(sources[at], row);
    }

    final read = _model.read;
    if (read != null) {
      for (final entry in read.entries) {
        // The read is the serving daemon's: one of its entries is in scope
        // only when the scope may read its source project there.
        final instance = scope.servingInstance;
        if (instance.isEmpty) break;
        if (!scope.covers(instance, entry.source.projectId)) continue;
        addAttention(
          SupervisorAttention(
            key:
                'marshal|$instance|${entry.source.projectId}|'
                '${entry.source.kind}|${entry.source.id}|${entry.kind.name}|'
                '${entry.text}|${entry.age.inSeconds}',
            kind: entry.kind,
            text: entry.text,
            age: entry.age,
            host: scope.servingHost,
            instance: instance,
            projectId: entry.source.projectId,
            projectRoot: _scopeRootOf(scope, instance, entry.source.projectId),
            sourceKind: entry.source.kind,
            sourceId: entry.source.id,
            place: entry.place,
          ),
        );
      }
      for (final source in read.sources) {
        final identity = await identityFor(source.host);
        if (!identity.proven) continue;
        if (!scope.coversInstance(identity.instance)) continue;
        addSource(
          SupervisorSource(instance: identity.instance, source: source),
        );
      }
    }

    // The fleet's Needs you: an ask is in scope when its host answers for the
    // scope. An ask names its project by root, never by the opaque id, so a
    // scope that names some projects matches it on the root its entries
    // recorded and a host-local scope takes every ask on the daemon.
    for (final ask in _inbox.asks) {
      final identity = await identityFor(ask.host);
      if (!identity.proven) continue;
      if (!scope.coversInstance(identity.instance)) continue;
      if (!scope.hostLocal &&
          !scope.coversRoot(identity.instance, ask.project)) {
        continue;
      }
      addAttention(_attentionOfAsk(ask, identity.instance, now));
    }

    // A pull request whose checks are failing is the person's next move. A pull
    // record names its project by root and no host of its own, so it is in
    // scope only when a scope entry recorded that root: nothing here widens it
    // to every host.
    for (final pull in _pulls.views) {
      if (pull.group != PullGroup.failing) continue;
      final entry = _entryForRoot(scope, pull.projectRoot);
      if (entry == null) continue;
      addAttention(
        SupervisorAttention(
          key: 'pull|${entry.instance}|${pull.id}',
          kind: MarshalEntryKind.ask,
          text: pull.title,
          age: _ageOf(pull.updatedAt, now),
          host: entry.host,
          instance: entry.instance,
          projectId: entry.projectId,
          projectRoot: pull.projectRoot,
          sourceKind: 'pull',
          sourceId: pull.id,
          place: const Place(PlaceKind.pulls),
        ),
      );
    }

    // The open task's assignments, in scope: an assignment whose project the
    // scope may not read is another host's or another project's work.
    final assignments = <SupervisorAssignment>[];
    for (final assignment in _model.assignments) {
      final identity = await identityFor(assignment.host);
      if (!identity.proven) continue;
      if (!scope.covers(identity.instance, assignment.projectId)) continue;
      assignments.add(
        SupervisorAssignment(
          assignment: assignment,
          instance: identity.instance,
        ),
      );
    }

    // The lanes, counted once per daemon: two aliases of one daemon are one
    // owner, so the one read answers for both. A queue nobody read has no lane
    // count rather than zero lanes.
    final owners = <String, SupervisorLanes>{};
    for (final entry in queues) {
      final identity = await identityFor(entry.host);
      if (!identity.proven) continue;
      if (!scope.coversInstance(identity.instance)) continue;
      final queue = entry.queue;
      final rows = [
        for (final row in queue.rows)
          if (_rowInScope(scope, identity.instance, row)) row,
      ];
      final candidate = SupervisorLanes(
        host: entry.host,
        instance: identity.instance,
        occupied: queue.held,
        known: queue.lanes,
        read: queue.loaded,
        rows: List.unmodifiable(rows),
      );
      final existing = owners[identity.instance];
      if (existing == null || (!existing.read && candidate.read)) {
        owners[identity.instance] = candidate;
      }
    }
    var occupied = 0;
    var known = 0;
    for (final owner in owners.values) {
      occupied += owner.occupied;
      known += owner.known;
    }
    final capacity = SupervisorCapacity(
      occupied: occupied,
      known: known,
      hostWide: !scope.hostLocal,
      owners: List.unmodifiable(owners.values),
    );

    // The Factory totals, by the Floor's own definitions: an item is counted
    // once, from the host whose store holds it and only when the scope may
    // read its project.
    var running = 0;
    var queued = 0;
    var waiting = 0;
    var blocked = 0;
    var inReview = 0;
    for (final host in _factory.hosts) {
      final identity = await identityFor(host);
      if (!identity.proven) continue;
      if (!scope.coversInstance(identity.instance)) continue;
      final queue = _queueOf(host, queues);
      for (final item in _factory.items(host: host)) {
        if (!isActiveItem(item)) continue;
        if (!scope.hostLocal &&
            !scope.coversRoot(identity.instance, item.projectRoot)) {
          continue;
        }
        final held = _factory.heldItems.contains((host, item.id));
        final waitingOn = queue?.rowOf(item.id)?.waiting;
        final status = statusOfItem(item, held: held, waiting: waitingOn);
        final reason = (waitingOn ?? '').trim();
        if (reason.isNotEmpty && reason != 'lane' && reason != 'person') {
          blocked++;
        }
        final checking = item.state == 'checking';
        if (status == ThreadStatus.needsYou) {
          // The person's move: it is neither running nor waiting on checks.
        } else if (checking) {
          waiting++;
        }
        if (status == ThreadStatus.running && !checking) running++;
        if (item.state == 'queued') queued++;
        if (stageOf(item) == Stage.review) inReview++;
      }
    }

    // The hosts the scope reaches, with what the app can reach of each. An
    // alias whose daemon is not proven is not guessed at: it is missing
    // coverage, never a host the snapshot claims.
    final hosts = <SupervisorHost>[];
    for (final view in _fleet.hosts) {
      final identity = await identityFor(view.name);
      if (!identity.proven) continue;
      if (!scope.coversInstance(identity.instance)) continue;
      hosts.add(
        SupervisorHost(
          host: view.name,
          instance: identity.instance,
          reach: view.reach,
          lastContact: view.lastContact,
          sources: List.unmodifiable([
            for (final source in sources)
              if (source.instance == identity.instance) source,
          ]),
          lanes: owners[identity.instance],
        ),
      );
    }

    final readAt = _model.readAt;
    final partial = read?.partial ?? false;
    final limited = _model.limited;
    final cachedOnly = _model.cachedOnly;
    final readFailure = _model.failure;
    // Only a complete, fresh read with nothing waiting and no source the app
    // could not answer for can say all clear.
    final allClear =
        read != null &&
        read.allClear &&
        !partial &&
        !limited &&
        !cachedOnly &&
        readFailure == null &&
        scope.unresolved.isEmpty &&
        attention.isEmpty &&
        sources.every((source) => source.fresh);

    return SupervisorSnapshot(
      scope: scope,
      observedAt: now,
      readAt: readAt,
      age: readAt == null ? null : _ageOf(readAt, now),
      attention: List.unmodifiable(attention),
      sources: List.unmodifiable(sources),
      hosts: List.unmodifiable(hosts),
      assignments: List.unmodifiable(assignments),
      assignmentsAt: _model.assignmentsAt,
      assignmentsFailure: _model.assignmentsFailure,
      totals: SupervisorFactoryTotals(
        running: running,
        queued: queued,
        waiting: waiting,
        blocked: blocked,
        inReview: inReview,
      ),
      capacity: capacity,
      allClear: allClear,
      partial: partial,
      limited: limited,
      cachedOnly: cachedOnly,
      readFailure: readFailure,
    );
  }

  /// The host's own queue, when the app wired one for the alias it names.
  QueueModel? _queueOf(String host, List<SupervisorQueue> queues) {
    for (final entry in queues) {
      if (entry.host == host) return entry.queue;
    }
    return null;
  }

  @override
  void dispose() {
    _disposed = true;
    stop();
    super.dispose();
  }

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }
}

/// One ask of the fleet's Needs you, as the snapshot draws it.
SupervisorAttention _attentionOfAsk(Ask ask, String instance, DateTime now) =>
    SupervisorAttention(
      key: 'ask|$instance|${ask.key}|${ask.kind.name}',
      kind: switch (ask.kind) {
        AskKind.reviewDraft => MarshalEntryKind.review,
        AskKind.decision => MarshalEntryKind.decision,
        _ => MarshalEntryKind.ask,
      },
      text: ask.title,
      age: _ageOf(ask.since, now),
      host: ask.host,
      instance: instance,
      projectRoot: ask.project,
      sourceKind: 'ask',
      sourceId: ask.id,
      place: const Place(PlaceKind.inbox),
    );

/// Whether one queue row is in the snapshot's scope. A row whose item the store
/// has not read yet cannot be placed in a project-filtered scope, so it is left
/// out rather than counted on every project: a host-local scope keeps it.
bool _rowInScope(MarshalScope scope, String instance, QueueRow row) {
  if (scope.hostLocal) return true;
  final item = row.item;
  if (item == null) return false;
  return scope.coversRoot(instance, item.projectRoot);
}

/// The root a scope entry recorded for one project, or empty when it named
/// none.
String _scopeRootOf(MarshalScope scope, String instance, String projectId) {
  for (final entry in scope.entries) {
    if (entry.instance == instance && entry.projectId == projectId) {
      return entry.projectRoot;
    }
  }
  return '';
}

/// The first scope entry that recorded one project root. A pull request names
/// its project by root and no host of its own, so the entry is the only daemon
/// identity it can be placed on.
MarshalScopeEntry? _entryForRoot(MarshalScope scope, String root) {
  final trimmed = root.trim();
  if (trimmed.isEmpty) return null;
  for (final entry in scope.entries) {
    if (entry.projectRoot == trimmed) return entry;
  }
  return null;
}

/// How long ago [at] was, never negative: a clock that stepped back is no
/// negative age on screen.
Duration _ageOf(DateTime at, DateTime now) {
  final age = now.difference(at);
  return age.isNegative ? Duration.zero : age;
}

/// The newer answer about one source identity: a fresh read over one whose
/// evidence has aged, and otherwise the later observation.
SupervisorSource _newerSource(SupervisorSource a, SupervisorSource b) {
  final at = a.source.observedAt;
  final bt = b.source.observedAt;
  if (at != null && bt != null && at != bt) return at.isAfter(bt) ? a : b;
  if (a.fresh != b.fresh) return a.fresh ? a : b;
  return a;
}
