import 'package:flutter/foundation.dart';

import '../client/contract.g.dart'
    show AuditEvent, AuditRecord, UsagePoint, UsageReport, UsageTotals;
import '../client/host.dart';
import 'fleet_store.dart';
import 'inbox_model.dart';
import 'marshal_activity.dart' show MarshalAuditSource;
import 'nav_model.dart' show projectName;
import 'pulls_model.dart' show PullGroup, PullView;
import 'setup_model.dart';
import 'source_state.dart';
import 'thread_ref.dart';

// The activity feed is the bridge's audit log, drawn as it answered it. The
// contract type is re-exported the way schedules_model.dart re-exports
// Schedule, so a screen can name it without reaching into client/.
export '../client/contract.g.dart'
    show AuditEvent, UsagePoint, UsageReport, UsageTotals;

/// How many asks the Overview shows before it hands over to the Inbox.
const overviewAsks = 3;

/// How many audit events the Overview shows.
const overviewActivity = 20;

/// The usage window every host is asked over (remote-studio F06): one window
/// for the whole fleet, so a total adds up the same span on each host rather
/// than whatever each daemon defaults to.
const fleetUsageWindow = '7d';

/// One host's answer to a fleet-wide read, or why it gave none.
///
/// A figure is never just a number (F06): it keeps the host it came from, the
/// daemon identity behind that host's alias (plan 4.1's `instanceId` — two
/// aliases that reach one daemon are one source), and the time it was read, so
/// a stale source can be named and a partial total can say what it is missing.
@immutable
class HostReading<T> {
  const HostReading({
    required this.host,
    this.instanceId,
    required this.at,
    this.value,
    this.failure,
  });

  /// The host alias the read went to.
  final String host;

  /// The daemon that answered, when it reported an identity. Empty on a daemon
  /// older than the field, and on a host that did not answer at all.
  final String? instanceId;

  /// When the read was made — the figure's timestamp, whether it answered.
  final DateTime at;

  /// What the host answered, or null when it could not.
  final T? value;

  /// Why it gave no figure, in words; null when it answered.
  final String? failure;

  /// The host answered a figure.
  bool get answered => failure == null && value != null;

  /// The daemon this figure came from: its verified identity when it has one,
  /// and the alias otherwise — so two aliases of one daemon count once.
  String get source => (instanceId ?? '').isEmpty ? host : instanceId!;

  /// A figure's description for a log or a test: the host, and whether it
  /// answered. The failure's words belong to a screen, which reads [failure]
  /// as the store already worded it — this is a model, and §7's rule is that a
  /// message a person reads is never an exception's own text.
  @override
  String toString() =>
      'HostReading($host${answered ? '' : ', did not answer'})';
}

/// One host that did not answer a fleet-wide read, and why in its own words:
/// what a card names beneath itself so a figure drawn over the rest is not
/// read as the whole fleet's.
@immutable
class HostFailure {
  const HostFailure(this.host, this.failure);

  final String host;

  /// Why it gave no answer, as the store worded it.
  final String failure;

  /// The host alone: the words are worded for a screen, and a model's debug
  /// text is not where a person reads them.
  @override
  String toString() => 'HostFailure($host)';
}

/// The fleet's usage for one grouping (`project`, `day` or `role`), read from
/// every selected host over one window.
///
/// The series and totals are the answered sources added up, each counted once:
/// two aliases that reach one daemon contribute its figures once (F06). A host
/// that could not answer makes [partial] true and is named in [missing], so a
/// total is never presented as complete when it is not.
@immutable
class FleetUsage {
  const FleetUsage({
    required this.by,
    this.window = fleetUsageWindow,
    this.readings = const [],
  });

  /// What the report was grouped by: `project`, `day` or `role`.
  final String by;

  /// The window every host was asked over.
  final String window;

  /// Each selected host's answer, in the fleet's order.
  final List<HostReading<UsageReport>> readings;

  /// One reading per daemon: an alias that answered stands for its instance,
  /// and an alias of an instance that answered is not a second source.
  List<HostReading<UsageReport>> get sources {
    final by = <String, HostReading<UsageReport>>{};
    for (final reading in readings) {
      final held = by[reading.source];
      if (held == null || (!held.answered && reading.answered)) {
        by[reading.source] = reading;
      }
    }
    return by.values.toList();
  }

  /// A selected host could not answer, so a total over these figures is partial.
  bool get partial => sources.any((reading) => !reading.answered);

  /// The hosts that could not answer, in the fleet's order.
  List<String> get missing => [
    for (final reading in sources)
      if (!reading.answered) reading.host,
  ];

  /// The hosts that could not answer, each with its own words: what a card
  /// says beneath itself so the figures drawn over the rest are not read as
  /// every host's.
  List<HostFailure> get failures => [
    for (final reading in sources)
      if (!reading.answered)
        HostFailure(reading.host, reading.failure ?? 'it did not answer'),
  ];

  /// When the figures were read: the newest answer's time, which is the read
  /// this view was built from.
  DateTime? get readAt {
    DateTime? newest;
    for (final reading in sources) {
      if (!reading.answered) continue;
      if (newest == null || reading.at.isAfter(newest)) newest = reading.at;
    }
    return newest;
  }

  /// The series every answered source contributed, added up per key.
  ///
  /// A project key is `<host> · <project>` when several hosts answered: two
  /// daemons can list the same root, and a bare root would add their figures
  /// into one line (access decision 5). The day and role groupings are the
  /// fleet's own, so their keys stay unprefixed.
  List<UsagePoint> get series {
    final answered = [
      for (final reading in sources)
        if (reading.value != null) reading,
    ];
    final severalHosts =
        by == 'project' && {for (final r in answered) r.host}.length > 1;
    final costs = <String, ({double cost, int tokens})>{};
    for (final reading in answered) {
      final report = reading.value!;
      for (final point in report.series) {
        final key = severalHosts ? '${reading.host} · ${point.key}' : point.key;
        final held = costs[key];
        costs[key] = (
          cost: (held?.cost ?? 0) + point.costUSD,
          tokens: (held?.tokens ?? 0) + point.tokens,
        );
      }
    }
    return List.unmodifiable([
      for (final entry in costs.entries)
        UsagePoint(
          key: entry.key,
          costUSD: entry.value.cost,
          tokens: entry.value.tokens,
        ),
    ]);
  }

  /// The totals every answered source contributed, added up.
  UsageTotals? get totals {
    UsageTotals? total;
    for (final reading in sources) {
      final report = reading.value;
      if (report == null) continue;
      final held = total;
      total = UsageTotals(
        costUSD: (held?.costUSD ?? 0) + report.totals.costUSD,
        promptTokens: (held?.promptTokens ?? 0) + report.totals.promptTokens,
        completionTokens:
            (held?.completionTokens ?? 0) + report.totals.completionTokens,
        agentHours: (held?.agentHours ?? 0) + report.totals.agentHours,
        pRsShipped: (held?.pRsShipped ?? 0) + report.totals.pRsShipped,
      );
    }
    return total;
  }

  /// The fleet's figures as one report, or null when no host answered — the
  /// Overview draws a report, and one no host vouched for must not be invented.
  UsageReport? get report {
    final summed = totals;
    if (summed == null) return null;
    return UsageReport(range: window, totals: summed, series: series);
  }

  @override
  String toString() =>
      'FleetUsage($by, ${sources.length} sources'
      '${partial ? ', partial: ${missing.join(', ')}' : ''})';
}

/// One audit event with the host that reported it and when it was read.
@immutable
class SourcedAuditEvent {
  const SourcedAuditEvent({
    required this.host,
    required this.readAt,
    required this.event,
  });

  final String host;

  /// When the tail this event came from was read.
  final DateTime readAt;

  final AuditEvent event;

  @override
  String toString() => 'SourcedAuditEvent($host, ${event.event})';
}

/// The fleet's audit feed, read from every selected host.
///
/// Each event keeps its source and read time, and the merged feed is newest
/// first across sources. A host that could not answer is [missing], so the feed
/// says so instead of reading as the whole history.
@immutable
class FleetAudit {
  const FleetAudit({this.readings = const []});

  /// Each selected host's tail, in the fleet's order.
  final List<HostReading<List<AuditEvent>>> readings;

  /// One reading per daemon, as [FleetUsage.sources] keeps one.
  List<HostReading<List<AuditEvent>>> get sources {
    final by = <String, HostReading<List<AuditEvent>>>{};
    for (final reading in readings) {
      final held = by[reading.source];
      if (held == null || (!held.answered && reading.answered)) {
        by[reading.source] = reading;
      }
    }
    return by.values.toList();
  }

  bool get partial => sources.any((reading) => !reading.answered);

  List<String> get missing => [
    for (final reading in sources)
      if (!reading.answered) reading.host,
  ];

  /// The hosts that could not answer, each with its own words.
  List<HostFailure> get failures => [
    for (final reading in sources)
      if (!reading.answered)
        HostFailure(reading.host, reading.failure ?? 'it did not answer'),
  ];

  /// A bridge answers its audit tail oldest first, so each source's events are
  /// reversed and the sources merged newest first: the last thing that happened
  /// anywhere in the fleet leads.
  List<SourcedAuditEvent> get events {
    final merged = <SourcedAuditEvent>[
      for (final reading in sources)
        for (final event in reading.value ?? const <AuditEvent>[])
          SourcedAuditEvent(
            host: reading.host,
            readAt: reading.at,
            event: event,
          ),
    ];
    merged.sort((a, b) {
      final byTime = _timeOf(b.event.ts).compareTo(_timeOf(a.event.ts));
      return byTime != 0 ? byTime : b.event.ts.compareTo(a.event.ts);
    });
    return List.unmodifiable(merged);
  }

  static DateTime _timeOf(String ts) =>
      DateTime.tryParse(ts) ?? DateTime.fromMillisecondsSinceEpoch(0);

  @override
  String toString() =>
      'FleetAudit(${sources.length} sources'
      '${partial ? ', partial: ${missing.join(', ')}' : ''})';
}

/// Reads one fleet figure from every selected host, one request per host over
/// its own client: a browser reaches each through the daemon's forwarded
/// `/api/hosts/<name>/…`, and a desktop dials the host's own socket, so the
/// route is the host's own either way (one-daemon D10, remote-studio F06).
///
/// Every host is asked over the same [fleetUsageWindow], keeps the time it was
/// read, and a host that refuses or fails is recorded with its words rather
/// than dropped — a total over a missing source is a partial total, and it says
/// so.
Future<FleetUsage> readFleetUsage(
  HostRegistry hosts,
  Set<String> selected, {
  required String by,
  String window = fleetUsageWindow,
  DateTime Function()? now,
}) async {
  final clock = now ?? DateTime.now;
  final readings = await Future.wait([
    for (final host in hosts.hosts)
      if (selected.contains(host.name))
        _readUsage(host, by: by, window: window, at: clock()),
  ]);
  return FleetUsage(by: by, window: window, readings: readings);
}

Future<HostReading<UsageReport>> _readUsage(
  Host host, {
  required String by,
  required String window,
  required DateTime at,
}) async {
  final instanceId = await _instanceOf(host);
  try {
    return HostReading(
      host: host.name,
      instanceId: instanceId,
      at: at,
      value: await host.client.usage(
        range: window,
        by: by,
        offsetMinutes: by == 'day' ? at.timeZoneOffset.inMinutes : null,
      ),
    );
  } catch (error) {
    return HostReading(
      host: host.name,
      instanceId: instanceId,
      at: at,
      failure: describeFailure(error),
    );
  }
}

/// Reads every selected host's audit tail, each event with its source.
Future<FleetAudit> readFleetAudit(
  HostRegistry hosts,
  Set<String> selected, {
  int limit = 20,
  DateTime Function()? now,
}) async {
  final clock = now ?? DateTime.now;
  final readings = await Future.wait([
    for (final host in hosts.hosts)
      if (selected.contains(host.name))
        _readAudit(host, limit: limit, at: clock()),
  ]);
  return FleetAudit(readings: readings);
}

/// Reads every selected host's who-did-what audit log, one bounded page per
/// host, each record with the daemon the fleet proved for it (supervisor
/// design D2): what the supervisor's Activity view draws beside its own rows.
///
/// It is the same route and the same proven daemon as [readFleetAudit], which
/// reads the security events beside it. A host that cannot answer, and one that
/// keeps no audit log yet, is kept as a source that could not be read rather
/// than dropped, so the Activity view marks its history incomplete instead of
/// silently short.
Future<List<MarshalAuditSource>> readFleetAuditRecords(
  HostRegistry hosts,
  Set<String> selected, {
  int limit = 20,
}) async {
  return Future.wait([
    for (final host in hosts.hosts)
      if (selected.contains(host.name)) _readAuditRecords(host, limit: limit),
  ]);
}

Future<MarshalAuditSource> _readAuditRecords(
  Host host, {
  required int limit,
}) async {
  final instanceId = await _instanceOf(host);
  try {
    final read = await host.client.auditLog(limit: limit);
    if (read.routeMissing) {
      return MarshalAuditSource(
        host: host.name,
        instance: instanceId,
        partial: true,
        unavailable: '${host.name} keeps no audit log yet',
      );
    }
    final page = read.page;
    return MarshalAuditSource(
      host: host.name,
      instance: instanceId,
      records: page?.records ?? const <AuditRecord>[],
      partial: (page?.nextCursor ?? '').isNotEmpty,
    );
  } catch (error) {
    return MarshalAuditSource(
      host: host.name,
      instance: instanceId,
      unavailable: describeFailure(error),
    );
  }
}

Future<HostReading<List<AuditEvent>>> _readAudit(
  Host host, {
  required int limit,
  required DateTime at,
}) async {
  final instanceId = await _instanceOf(host);
  try {
    return HostReading(
      host: host.name,
      instanceId: instanceId,
      at: at,
      value: await host.client.audit(limit: limit),
    );
  } catch (error) {
    return HostReading(
      host: host.name,
      instanceId: instanceId,
      at: at,
      failure: describeFailure(error),
    );
  }
}

/// The daemon identity behind [host]'s alias (plan 4.1), or '' when it does not
/// report one — a daemon older than the field, or one that did not answer. A
/// failed identity read is not a failed figure: the figure's own read says
/// whether the host answered.
Future<String> _instanceOf(Host host) async {
  try {
    return await host.daemonIdentity();
  } catch (_) {
    return '';
  }
}

/// One project's work, as the Overview's table shows it: a count per status,
/// and nothing inferred (F2 decision 8).
@immutable
class ProjectSummary {
  const ProjectSummary({
    required this.id,
    required this.name,
    required this.needsYou,
    required this.running,
    required this.ready,
    required this.failed,
    required this.idle,
    this.host,
    this.ciReady = 0,
    this.ciFailing = 0,
    this.spendUSD = 0,
  });

  /// The project's root, as its threads name it.
  final String id;

  /// The host that owns it, when the row names one (remote-studio F06): two
  /// daemons can list the same root, and their spend is theirs.
  final String? host;

  /// Its directory's name.
  final String name;

  final int needsYou;
  final int running;
  final int ready;
  final int failed;
  final int idle;

  /// Ready pull requests from this project, and failing ones.
  final int ciReady;
  final int ciFailing;

  /// What this project's agents spent over the usage window, in dollars.
  final double spendUSD;

  /// Every thread it has.
  int get threads => needsYou + running + ready + failed + idle;

  @override
  String toString() => 'ProjectSummary($name, $threads threads)';
}

/// What one host is running now, and whether it answers.
///
/// The fleet contract carries no slot counts, so capacity is what a person
/// can actually see: how many threads a host runs, how many of them wait on
/// someone, and whether the host is reachable at all.
@immutable
class HostCapacity {
  const HostCapacity({
    required this.host,
    required this.reach,
    required this.lastContact,
    required this.threads,
    required this.needsYou,
  });

  final String host;
  final HostReach reach;
  final DateTime? lastContact;
  final int threads;
  final int needsYou;

  @override
  String toString() => 'HostCapacity($host, $threads threads, ${reach.name})';
}

/// The day's spend against the daily cap, over every host that reported one.
@immutable
class SpendSummary {
  const SpendSummary({
    required this.day,
    required this.spentUSD,
    required this.capUSD,
    required this.blocked,
    this.partial = false,
    this.missing = const [],
  });

  /// The day the spend is counted from.
  final String day;

  final double spentUSD;
  final double capUSD;

  /// Some host reported that the cap is blocking work.
  final bool blocked;

  /// A selected host did not answer, so this total is partial (F06): the hosts
  /// that did not are named in [missing], and the label says so rather than
  /// presenting a fleet total as complete.
  final bool partial;

  /// The hosts that could not answer, in the fleet's order.
  final List<String> missing;

  /// How much of the cap is spent, from 0 to 1.
  double get fraction => capUSD <= 0 ? 0 : (spentUSD / capUSD).clamp(0, 1);

  @override
  String toString() =>
      'SpendSummary($spentUSD of $capUSD${partial ? ', partial' : ''})';
}

/// The Overview, projected from the store and the inbox (F2 decision 8).
@immutable
class OverviewModel {
  const OverviewModel({
    required this.needsYou,
    required this.running,
    required this.needsYouTotal,
    required this.sources,
    required this.projects,
    required this.capacity,
    required this.spend,
    this.activity = const [],
    this.sourcedActivity = const [],
    this.spendDays = const [],
    this.spendByRole = const [],
    this.moreInProgress = 0,
    this.agentNames = const {},
    this.audit = const FleetAudit(),
    this.usageByProject,
    this.usageByDay,
    this.usageByRole,
    this.setups = const [],
  });

  /// The oldest asks, at most [overviewAsks] of them.
  final List<Ask> needsYou;

  /// Every thread with a turn in flight, most recently active first.
  final List<ThreadRef> running;

  /// Every ask, including the ones past [needsYou]'s cap, so a count and a
  /// label agree with what exists rather than with what is drawn.
  final int needsYouTotal;

  /// Each source's freshness, by host then source.
  final List<SourceState> sources;

  /// Every project, in name order.
  final List<ProjectSummary> projects;

  /// Every host, in discovery order.
  final List<HostCapacity> capacity;

  /// Today's spend, or null when no host reported one.
  final SpendSummary? spend;

  /// The newest audit events, most recent first, at most [overviewActivity].
  final List<AuditEvent> activity;

  /// The same feed with the host and read time behind every event: what a
  /// rail names a line's host from when more than one host is in scope.
  final List<SourcedAuditEvent> sourcedActivity;

  /// The day series, oldest first: what the spend spark draws.
  final List<UsagePoint> spendDays;

  /// The window's spend by role, largest first: what the split names.
  final List<UsagePoint> spendByRole;

  /// Pull requests in progress beyond the ready and failing ones on screen.
  final int moreInProgress;

  /// What each agent the store holds is called, by id: an audit event such
  /// as a spawn names only its agent, and the feed says which one by the name
  /// the sidebar gives it.
  final Map<String, String> agentNames;

  /// The audit feed, with the host and read time behind every event.
  final FleetAudit audit;

  /// The hosts the activity feed could not read, in the fleet's order.
  List<HostFailure> get auditFailures => audit.failures;

  /// The hosts the spend figures could not read, once each even when more
  /// than one grouping was asked: a card names the host, not each read.
  List<HostFailure> get spendFailures {
    final seen = <String>{};
    return List.unmodifiable([
      for (final read in [usageByProject, usageByDay, usageByRole])
        for (final failure in read?.failures ?? const <HostFailure>[])
          if (seen.add(failure.host)) failure,
    ]);
  }

  /// The usage reports the figures above were summed from, one per grouping,
  /// each carrying its sources and read times.
  final FleetUsage? usageByProject;
  final FleetUsage? usageByDay;
  final FleetUsage? usageByRole;

  /// The hosts whose first-run setup is not finished, in discovery order:
  /// what the "Getting set up" card lists. A host that was ever complete is
  /// not among them (the store remembers it), and a complete one is never.
  final List<HostSetup> setups;

  /// Every read this Overview was built from: audit and the three usage
  /// groupings.
  List<Object> get _reads => [
    audit,
    ?usageByProject,
    ?usageByDay,
    ?usageByRole,
  ];

  /// A selected host did not answer one of the reads, so at least one total
  /// here is partial (remote-studio F06): the hosts that did not are [missing].
  bool get partial => _reads.any(
    (read) => switch (read) {
      FleetAudit(:final partial) => partial,
      FleetUsage(:final partial) => partial,
      _ => false,
    },
  );

  /// The hosts that could not answer, in the fleet's order, once each.
  List<String> get missing {
    final names = <String>[];
    void add(Iterable<String> hosts) {
      for (final host in hosts) {
        if (!names.contains(host)) names.add(host);
      }
    }

    add(audit.missing);
    for (final read in [usageByProject, usageByDay, usageByRole]) {
      if (read != null) add(read.missing);
    }
    return List.unmodifiable(names);
  }

  /// When the figures were read: the oldest answer time, because a total is
  /// only as fresh as the stalest source it adds up.
  DateTime? get readAt {
    DateTime? oldest;
    for (final read in _reads) {
      final at = switch (read) {
        FleetAudit() => _auditOldest(read),
        FleetUsage(:final readAt) => readAt,
        _ => null,
      };
      if (at == null) continue;
      if (oldest == null || at.isBefore(oldest)) oldest = at;
    }
    return oldest;
  }

  static DateTime? _auditOldest(FleetAudit audit) {
    DateTime? oldest;
    for (final reading in audit.sources) {
      if (!reading.answered) continue;
      if (oldest == null || reading.at.isBefore(oldest)) oldest = reading.at;
    }
    return oldest;
  }
}

/// The Overview for what [store] holds and what [inbox] counts as waiting.
///
/// Every number here is a count of real items: nothing is estimated, and a
/// host that has not answered contributes what it last said, never a guess.
///
/// The audit feed and the usage reports are read over a *selected set of hosts*
/// (remote-studio F06): each figure arrives with its source and read time, two
/// aliases of one daemon contribute once, and a host that could not answer
/// makes the totals [OverviewModel.partial] rather than silently smaller.
OverviewModel buildOverview(
  FleetStore store,
  InboxModel inbox, {
  FleetAudit audit = const FleetAudit(),
  List<PullView> pulls = const [],
  FleetUsage? usageByProject,
  FleetUsage? usageByDay,
  FleetUsage? usageByRole,
}) {
  final running = <ThreadRef>[];
  final projects = <String, List<ThreadRef>>{};
  final hosts = <String, String>{};
  final capacity = <HostCapacity>[];
  final agentNames = <String, String>{};

  String keyOf(String host, String root) => '$host\u0000$root';

  for (final host in store.hosts) {
    final threads = [
      for (final agent in store.agents(host: host.name))
        threadFor(host.name, agent),
      // A session — a terminal's, or one the Studio opened — is a thread as
      // much as an agent is (P7), and the sidebar lists the open ones beside
      // the agents, so the Overview counts them too: a turn typed in a
      // terminal is a turn running on this host. A closed session is earlier
      // work, which the sidebar folds away, not something the host runs now.
      for (final hosted in store.sessions(host: host.name))
        if (hosted.row.open)
          threadOfSession(hosted.host, hosted.root, hosted.row),
    ];
    // Every project the host has registered gets a row, threads or not: the
    // sidebar lists it, and a table that drops it says the project is not
    // there. The row is the host's: two daemons can list the same root, and
    // their work and spend are theirs (F06).
    for (final project in store.projects(host: host.name)) {
      final key = keyOf(host.name, project.root);
      projects.putIfAbsent(key, () => []);
      hosts[key] = host.name;
    }
    for (final thread in threads) {
      final key = keyOf(host.name, thread.project);
      projects.putIfAbsent(key, () => []).add(thread);
      hosts.putIfAbsent(key, () => host.name);
      if (thread.kind != ThreadKind.session) {
        agentNames.putIfAbsent(thread.id, () => thread.title);
      }
    }
    running.addAll(
      threads.where((thread) => thread.status == ThreadStatus.running),
    );
    capacity.add(
      HostCapacity(
        host: host.name,
        reach: host.reach,
        lastContact: host.lastContact,
        threads: threads.length,
        needsYou: threads
            .where((thread) => thread.status == ThreadStatus.needsYou)
            .length,
      ),
    );
  }
  running.sort((a, b) {
    final byTime = b.lastActive.compareTo(a.lastActive);
    return byTime != 0 ? byTime : a.id.compareTo(b.id);
  });

  // The pulls and the usage ledger are read by the Studio, not here (F9
  // decision 7): this joins them on the host and the project root each one
  // names, so one root listed by two daemons keeps their figures apart.
  final spend = <String, double>{
    for (final reading in usageByProject?.sources ?? const [])
      if (reading.value case final report?)
        for (final point in report.series)
          keyOf(reading.host, point.key): point.costUSD,
  };
  final summaries = [
    for (final MapEntry(key: key, value: threads) in _byName(
      store,
      projects,
    ).entries)
      _summary(
        _split(key).$2,
        threads,
        host: hosts[key] ?? _split(key).$1,
        pulls: pulls,
        spendUSD: spend[key] ?? 0,
      ),
  ];

  final missing = {
    ...audit.missing,
    ...?usageByProject?.missing,
    ...?usageByDay?.missing,
    ...?usageByRole?.missing,
  }.toList();

  return OverviewModel(
    needsYou: List.unmodifiable(inbox.asks.take(overviewAsks)),
    needsYouTotal: inbox.asks.length,
    sources: sourceStates(store, factory: inbox.factory),
    running: List.unmodifiable(running),
    projects: List.unmodifiable(summaries),
    capacity: List.unmodifiable(capacity),
    // A spend total over a fleet one daemon did not answer for is partial, and
    // says which daemon is missing (F06).
    spend: _spend(store, missing: missing),
    // The feed is merged newest first across the sources that answered, and
    // each event keeps the host it came from.
    activity: List.unmodifiable([
      for (final sourced in audit.events.take(overviewActivity)) sourced.event,
    ]),
    sourcedActivity: List.unmodifiable(audit.events.take(overviewActivity)),
    // The day series reads oldest first, as a spark draws it; the roles are
    // ranked here, largest first, because the split names the biggest.
    spendDays: List.unmodifiable(usageByDay?.series ?? const <UsagePoint>[]),
    spendByRole: List.unmodifiable(
      [for (final role in usageByRole?.series ?? const <UsagePoint>[]) role]
        ..sort((a, b) => b.costUSD.compareTo(a.costUSD)),
    ),
    // Every pull request the two cards do not show: being fixed, in progress,
    // or with checks the bridge cannot read.
    moreInProgress: pulls
        .where(
          (pull) =>
              pull.group != PullGroup.ready && pull.group != PullGroup.failing,
        )
        .length,
    agentNames: Map.unmodifiable(agentNames),
    audit: audit,
    usageByProject: usageByProject,
    usageByDay: usageByDay,
    usageByRole: usageByRole,
    // What a host still needs for its first agent, read from the store: a
    // host that was ever complete is left out by the store's own memory, so
    // this list is the first run's, not every later one.
    setups: List.unmodifiable(store.setups),
  );
}

/// The project rows in name order, then by host, then by root, so the table
/// reads like the sidebar's tree. A key is a host and a root together.
Map<String, List<ThreadRef>> _byName(
  FleetStore store,
  Map<String, List<ThreadRef>> grouped,
) {
  final keys = grouped.keys.toList()
    ..sort((a, b) {
      final (hostA, rootA) = _split(a);
      final (hostB, rootB) = _split(b);
      final byName = projectName(rootA)
          .toLowerCase()
          .compareTo(projectName(rootB).toLowerCase());
      if (byName != 0) return byName;
      final byHost = hostA.compareTo(hostB);
      return byHost != 0 ? byHost : rootA.compareTo(rootB);
    });
  return {for (final key in keys) key: grouped[key]!};
}

/// A row key split back into the host and the root it names.
(String, String) _split(String key) {
  final at = key.indexOf('\u0000');
  if (at < 0) return ('', key);
  return (key.substring(0, at), key.substring(at + 1));
}

ProjectSummary _summary(
  String id,
  List<ThreadRef> threads, {
  String? host,
  List<PullView> pulls = const [],
  double spendUSD = 0,
}) {
  int count(ThreadStatus status) =>
      threads.where((thread) => thread.status == status).length;
  // A pull request is the project's when both the root and the daemon agree:
  // two hosts listing one root keep their own pull requests (F06). A pull the
  // bridge named no thread for carries no host of its own, so it is the root's
  // and not one daemon's: it counts for the row rather than vanishing.
  bool onThisHost(PullView pull) {
    if (host == null) return true;
    final pullHost = pull.thread?.host;
    return pullHost == null || pullHost == host;
  }

  int countPulls(PullGroup group) => pulls
      .where(
        (pull) =>
            onThisHost(pull) && pull.projectRoot == id && pull.group == group,
      )
      .length;
  return ProjectSummary(
    id: id,
    name: projectName(id),
    host: host,
    needsYou: count(ThreadStatus.needsYou),
    running: count(ThreadStatus.running),
    ready: count(ThreadStatus.ready),
    failed: count(ThreadStatus.failed),
    idle: count(ThreadStatus.idle),
    ciReady: countPulls(PullGroup.ready),
    ciFailing: countPulls(PullGroup.failing),
    spendUSD: spendUSD,
  );
}

/// Today's spend over every host that reported a loaded budget.
///
/// [missing] is what a fleet read could not answer for: a spend total over a
/// fleet with a silent host is partial, and says which host was silent (F06).
SpendSummary? _spend(FleetStore store, {List<String> missing = const []}) {
  var spent = 0.0;
  var cap = 0.0;
  var blocked = false;
  String? day;
  var reported = false;
  final silent = <String>[];
  for (final host in store.hosts) {
    final report = store.budgets(host.name);
    if (report == null || !report.loaded) {
      if (missing.contains(host.name)) silent.add(host.name);
      continue;
    }
    reported = true;
    spent += report.daily.spentUSD;
    cap += report.budgets.dailyUSD;
    blocked = blocked || report.daily.blocked;
    day ??= report.daily.day;
  }
  if (!reported) return null;
  return SpendSummary(
    day: day ?? '',
    spentUSD: spent,
    capUSD: cap,
    blocked: blocked,
    partial: silent.isNotEmpty,
    missing: List.unmodifiable(silent),
  );
}
