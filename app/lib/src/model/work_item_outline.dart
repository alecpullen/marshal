import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'factory_store.dart';
import 'floor_model.dart' show FloorOrderSummary;
import 'inference_model.dart' show modelName, providerOfModel;
import 'item_overview_store.dart' show FactoryItemOverview, overviewTime;
import 'model_choices.dart' show RouteSpec;
import 'plan_progress.dart' show planOf, planTaskNumbers;
import 'provider_words.dart' show providerDisplayName;
import 'work_item_model.dart'
    show ChecksProgress, newestPoolRouteOf, roundAllowanceOf, roundLineOf;

/// Who does one side of a work item: the model and provider its newest turn
/// ran on, else the approved choice (spec O2).
@immutable
class WorkItemMaker {
  const WorkItemMaker(this.value, {this.detail = ''});

  /// The model, the external agent, `<name> pool`, or "The project's default".
  final String value;

  /// "Openscale · low effort", or empty when neither is known.
  final String detail;
}

/// Who builds and who reviews [item] (spec O2).
({WorkItemMaker builder, WorkItemMaker reviewer}) workItemMakersOf(
  FactoryItem item,
) {
  final config = item.approvals.isEmpty
      ? item.draft.config
      : item.approvals.last.config;
  WorkItemMaker side(String kind, Object? routing, String? pool) {
    final spec = RouteSpec.of(routing);
    if (spec.agent.isNotEmpty) return WorkItemMaker(spec.label);
    if (spec.model.isNotEmpty) {
      return WorkItemMaker(
        modelName(spec.model),
        detail: _providerAndEffort(spec.model, spec.thinking.trim()),
      );
    }
    final found = newestPoolRouteOf(
      item,
      kind,
      revision: item.approvals.isEmpty ? null : item.approvals.last.revision,
    );
    if (found != null) {
      final route = found.route;
      return WorkItemMaker(
        modelName(route.model),
        detail: _providerAndEffort(
          route.model,
          route.thinking?.trim() ?? '',
          defaultEffort: true,
        ),
      );
    }
    final named = (pool ?? '').trim();
    if (named.isNotEmpty) return WorkItemMaker('$named pool');
    return const WorkItemMaker("The project's default");
  }

  return (
    builder: side(
      'implement',
      config.implementerRouting,
      config.implementerPool,
    ),
    reviewer: side('review', config.reviewerRouting, config.reviewerPool),
  );
}

String _providerAndEffort(
  String reference,
  String thinking, {
  bool defaultEffort = false,
}) {
  final provider = providerOfModel(reference);
  final effort = thinking.isNotEmpty
      ? '$thinking effort'
      : (defaultEffort ? 'default effort' : '');
  return [
    if (provider.isNotEmpty) providerDisplayName(provider),
    if (effort.isNotEmpty) effort,
  ].join(' \u00B7 ');
}

/// One labelled fact of an outline.
@immutable
class OutlineFact {
  const OutlineFact(
    this.label,
    this.value, {
    this.note = '',
    this.failed = false,
    this.passed = false,
  });

  final String label;
  final String value;
  final String note;

  /// Whether the checks this fact counts have a failure, or have evidence and
  /// none has failed (the tone the item page gives them).
  final bool failed;
  final bool passed;
}

/// What a work item's outline says, in the order it is drawn (spec O1).
@immutable
class WorkItemOutline {
  const WorkItemOutline({
    required this.title,
    required this.now,
    required this.goal,
    required this.facts,
  });

  final String title;

  /// The row's status words and sentence with its age: "Implementing · 12m".
  final String now;

  /// What the item is for, or empty.
  final String goal;
  final List<OutlineFact> facts;
}

/// Builds [order]'s outline. [now] is the row's own words, [overview] the
/// item's overview when one has been read, and [host] is given only when the
/// list shows more than one.
WorkItemOutline workItemOutlineOf(
  FloorOrderSummary order, {
  required String now,
  FactoryItemOverview? overview,
  int holdsUp = 0,
  String host = '',
}) {
  final item = order.item;
  final title = item.title.trim().isEmpty ? item.id : item.title.trim();
  final plan = planOf(item);
  final makers = workItemMakersOf(item);
  final facts = <OutlineFact>[
    OutlineFact('Builder', makers.builder.value, note: makers.builder.detail),
    OutlineFact(
      'Reviewer',
      makers.reviewer.value,
      note: makers.reviewer.detail,
    ),
  ];

  final steps = overview?.steps ?? const <FactoryOverviewStep>[];
  if (steps.isNotEmpty) {
    final done = steps.where((step) => step.state == 'done').length;
    final doing = steps.where((step) => step.state == 'doing').firstOrNull;
    facts.add(
      OutlineFact(
        'Plan',
        done == 0
            ? _stepsWords(steps.length)
            : '$done of ${steps.length} steps done',
        note: doing == null ? '' : 'Now: ${doing.title}',
      ),
    );
  } else {
    final count = planTaskNumbers(plan).length;
    if (count > 0) {
      facts.add(OutlineFact('Plan', _stepsWords(count)));
    }
  }

  final roundLine = roundLineOf(item);
  if (roundLine != null && roundLine.isNotEmpty) {
    facts.add(
      OutlineFact('Rounds', roundLine, note: _lastFinishedRoundNote(overview)),
    );
  } else if (item.rounds.isNotEmpty) {
    final allowed = roundAllowanceOf(item);
    final count = item.rounds.length;
    facts.add(
      OutlineFact(
        'Rounds',
        allowed > 0 ? 'Round $count of $allowed' : 'Round $count',
        note: _lastFinishedRoundNote(overview),
      ),
    );
  }

  final progress = ChecksProgress.of(item);
  if (item.pRs.isNotEmpty) {
    final pr = item.pRs.last;
    final label =
        '#${pr.number}${pr.draft ? ' draft' : ''}'
        '${pr.state == 'merged' ? ' merged' : ''}';
    facts.add(
      OutlineFact(
        'Pull request',
        progress.hasEvidence ? '$label \u00B7 ${progress.words}' : label,
        failed: progress.hasEvidence && progress.hasFailure,
        passed: progress.hasEvidence && !progress.hasFailure,
      ),
    );
  }

  final priority = order.priority;
  if (priority.isNotable) {
    final donor = (priority.inheritedFromTitle ?? priority.inheritedFrom ?? '')
        .trim();
    facts.add(
      OutlineFact(
        'Priority',
        priority.effective.label,
        note: priority.inherited && donor.isNotEmpty
            ? 'inherited from $donor'
            : '',
      ),
    );
  }

  if (holdsUp > 0) {
    facts.add(
      OutlineFact(
        'Holds up',
        holdsUp == 1 ? '1 queued item' : '$holdsUp queued items',
      ),
    );
  }

  final hostName = host.trim();
  if (hostName.isNotEmpty) facts.add(OutlineFact('Runs on', hostName));

  return WorkItemOutline(
    title: title,
    now: now,
    goal: _goalOf(overview, plan),
    facts: facts,
  );
}

String _stepsWords(int count) => count == 1 ? '1 step' : '$count steps';

String _goalOf(FactoryItemOverview? overview, String plan) {
  final fromOverview = _goalLine(overview?.goal ?? '');
  if (fromOverview.isNotEmpty) return fromOverview;
  for (final raw in plan.split('\n')) {
    final trimmed = raw.trim();
    if (trimmed.isEmpty || trimmed.startsWith('#')) continue;
    return _goalLine(trimmed);
  }
  return '';
}

String _goalLine(String raw) {
  var line = _plainMarkdown(raw);
  line = line.replaceFirst(
    RegExp(r'^\s*Goal\s*:\s*', caseSensitive: false),
    '',
  );
  return line.trim();
}

/// One line of prose with its Markdown marks taken out, for an outline fact.
String _plainMarkdown(String raw) {
  var line = raw.trim();
  line = line.replaceAllMapped(
    RegExp(r'\*\*([^*]+)\*\*'),
    (match) => match.group(1)!,
  );
  line = line.replaceAllMapped(
    RegExp(r'__([^_]+)__'),
    (match) => match.group(1)!,
  );
  line = line.replaceAllMapped(
    RegExp(r'\*([^*]+)\*'),
    (match) => match.group(1)!,
  );
  line = line.replaceAllMapped(
    RegExp(r'(^|[^\w])_([^_]+)_(?=[^\w]|$)'),
    (match) => '${match.group(1)}${match.group(2)}',
  );
  line = line.replaceAll('`', '');
  return line.trim();
}

String _lastFinishedRoundNote(FactoryItemOverview? overview) {
  if (overview == null) return '';
  for (final round in overview.rounds) {
    if (overviewTime(round.endedAt) == null) continue;
    final line = (round.line ?? '').trim();
    if (line.isEmpty) continue;
    return 'Round ${round.number}: ${_firstSentence(line)}';
  }
  return '';
}

String _firstSentence(String text) {
  final trimmed = text.trim();
  if (trimmed.isEmpty) return '';
  final match = RegExp(r'^(.*?[.!?])(?:\s|$)').firstMatch(trimmed);
  return match?.group(1) ?? trimmed;
}

/// Reads overviews for outlines and keeps the last few (spec O7, O8).
class OutlineReader extends ChangeNotifier {
  OutlineReader({required this.factory, DateTime Function()? now})
    : _now = now ?? DateTime.now;

  final FactoryStore factory;
  final DateTime Function() _now;

  /// How long an answer stays fresh, and how many answers are kept.
  static const freshFor = Duration(seconds: 30);
  static const keep = 50;

  final _held = <String, _HeldOutline>{};
  final _reading = <String, Future<void>>{};
  final _unsupported = <String>{};
  bool _disposed = false;

  /// The overview held for the item, or null.
  FactoryItemOverview? of(String host, String id) =>
      _held[_key(host, id)]?.overview;

  /// Asks for the item's overview unless a fresh one is held, one is on its
  /// way, or [host] does not serve them. Never throws; a failure is dropped.
  Future<void> want(String host, String id) {
    if (_disposed || _unsupported.contains(host)) return Future.value();
    final key = _key(host, id);
    final active = _reading[key];
    if (active != null) return active;
    final held = _held[key];
    if (held != null) {
      final version = factory.byId(host, id)?.version;
      if (version != null &&
          held.version == version &&
          _now().difference(held.at) < freshFor) {
        return Future.value();
      }
    }
    final done = Completer<void>();
    _reading[key] = done.future;
    unawaited(
      _read(host, id, key).whenComplete(() {
        _reading.remove(key);
        if (!done.isCompleted) done.complete();
      }),
    );
    return done.future;
  }

  Future<void> _read(String host, String id, String key) async {
    try {
      // The version the answer is read at, captured before the request so an
      // item that moved while it was in flight asks again at the next want.
      final version = factory.byId(host, id)?.version;
      final overview = await factory.readOverview(host, id);
      if (_disposed) return;
      if (overview == null) {
        _unsupported.add(host);
        return;
      }
      _held.remove(key);
      _held[key] = _HeldOutline(overview, version, _now());
      while (_held.length > keep) {
        _held.remove(_held.keys.first);
      }
      notifyListeners();
    } catch (_) {
      // A failed read is dropped; the next want asks again.
    }
  }

  static String _key(String host, String id) => '$host\u0000$id';

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}

class _HeldOutline {
  const _HeldOutline(this.overview, this.version, this.at);

  final FactoryItemOverview overview;
  final int? version;
  final DateTime at;
}
