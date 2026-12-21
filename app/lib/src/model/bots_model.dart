import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'nav_model.dart' show projectName;
import 'section_model.dart';

// A bot's own types reach their screens through the model, so `ui/` reads
// `model/` and never `client/` (test/boundary_test.dart).
export '../client/contract.g.dart'
    show
        CIHistory,
        CIFixerSettings,
        Finding,
        Repo,
        ReviewBotSettings,
        ReviewDraft;

/// Which bot a row is about (F7 decision 4).
enum BotKind { review, fixer }

/// One bot of one project: its settings, and what it has done lately — held
/// reviews for the review bot, recent runs for the CI fixer.
@immutable
class Bot {
  /// A project's review bot. [settings] is null for one never set up.
  const Bot.review({
    required this.project,
    ReviewBotSettings? settings,
    this.drafts = const [],
  }) : kind = BotKind.review,
       review = settings ?? _noReview,
       fixer = _noFixer,
       autoFix = false,
       minutes = '',
       spend = '',
       history = const [];

  /// A project's CI fixer, and whether the project fixes its own Marshal pull
  /// requests without being asked. [settings] is null for one never set up.
  Bot.fixer({
    required this.project,
    CIFixerSettings? settings,
    this.autoFix = false,
    this.history = const [],
  }) : kind = BotKind.fixer,
       review = _noReview,
       fixer = settings ?? _noFixer,
       minutes = _limit(settings?.maxMinutes),
       spend = _limit(settings?.maxUSD),
       drafts = const [];

  const Bot._({
    required this.kind,
    required this.project,
    required this.review,
    required this.fixer,
    required this.autoFix,
    required this.minutes,
    required this.spend,
    required this.drafts,
    required this.history,
  });

  static const _noReview = ReviewBotSettings(
    enabled: false,
    repoID: '',
    skipDrafts: true,
    autoPost: false,
  );

  static const _noFixer = CIFixerSettings(
    enabled: false,
    repoID: '',
    branches: [],
    push: false,
  );

  final BotKind kind;

  /// The root of the project whose settings hold it.
  final String project;

  /// The review bot's settings. Read only when [kind] is the review bot.
  final ReviewBotSettings review;

  /// The CI fixer's settings. Read only when [kind] is the CI fixer.
  final CIFixerSettings fixer;

  /// Whether the project fixes a failing check on its own Marshal pull
  /// requests without being asked. The CI fixer's detail sets it.
  final bool autoFix;

  /// The CI fixer's limits as they are typed. They stay text until a save, so
  /// one that is not a number is refused rather than read as no limit.
  final String minutes;
  final String spend;

  /// Held reviews, newest first. The review bot's only.
  final List<ReviewDraft> drafts;

  /// Recent runs, newest first. The CI fixer's only.
  final List<CIHistory> history;

  String get name => kind == BotKind.review ? 'The review bot' : 'The CI fixer';

  bool get enabled => kind == BotKind.review ? review.enabled : fixer.enabled;

  /// The registered repository it acts on, or empty.
  String get repoID => kind == BotKind.review ? review.repoID : fixer.repoID;

  /// One line, in the row: what it is doing.
  String get summary {
    if (kind == BotKind.review) {
      return switch (drafts.length) {
        0 =>
          enabled
              ? 'Watching for pull requests'
              : 'Off: no pull request is reviewed',
        1 => '1 review waits for you',
        final waiting => '$waiting reviews wait for you',
      };
    }
    return switch (history.length) {
      0 => enabled ? 'Watching for a failed check' : 'Off',
      1 => '1 run lately',
      final runs => '$runs runs lately',
    };
  }

  /// This bot with some of its settings changed.
  ///
  /// The lists are written even when they are empty: a key left out of a
  /// write keeps what the bridge holds, so emptying one has to say so.
  Bot change({
    bool? enabled,
    String? repoID,
    List<String>? labels,
    List<String>? authors,
    bool? skipDrafts,
    bool? autoPost,
    List<String>? holdSeverities,
    List<String>? branches,
    bool? push,
    List<String>? pushBranches,
    bool? autoFix,
    String? minutes,
    String? spend,
  }) => Bot._(
    kind: kind,
    project: project,
    review: ReviewBotSettings(
      enabled: enabled ?? review.enabled,
      repoID: repoID ?? review.repoID,
      labels: labels ?? review.labels ?? const [],
      skipDrafts: skipDrafts ?? review.skipDrafts,
      authors: authors ?? review.authors ?? const [],
      routing: review.routing,
      autoPost: autoPost ?? review.autoPost,
      holdSeverities: holdSeverities ?? review.holdSeverities ?? const [],
    ),
    fixer: CIFixerSettings(
      enabled: enabled ?? fixer.enabled,
      repoID: repoID ?? fixer.repoID,
      branches: branches ?? fixer.branches,
      maxMinutes: fixer.maxMinutes,
      maxUSD: fixer.maxUSD,
      push: push ?? fixer.push,
      pushBranches: pushBranches ?? fixer.pushBranches ?? const [],
    ),
    autoFix: autoFix ?? this.autoFix,
    minutes: minutes ?? this.minutes,
    spend: spend ?? this.spend,
    drafts: drafts,
    history: history,
  );

  /// This bot with other held reviews.
  Bot withDrafts(List<ReviewDraft> next) => _withWork(next, history);

  /// This bot with the work [held] has done: an edit's settings, and the
  /// reviews and runs of the row it edits.
  Bot withWorkOf(Bot held) => _withWork(held.drafts, held.history);

  Bot _withWork(List<ReviewDraft> drafts, List<CIHistory> history) => Bot._(
    kind: kind,
    project: project,
    review: review,
    fixer: fixer,
    autoFix: autoFix,
    minutes: minutes,
    spend: spend,
    drafts: drafts,
    history: history,
  );

  static String _limit(num? value) =>
      value == null || value == 0 ? '' : _plain(value);

  /// A number without a fraction it does not have: "5" rather than "5.0".
  static String _plain(num value) =>
      value == value.roundToDouble() ? '${value.round()}' : '$value';

  @override
  String toString() => 'Bot(${kind.name}, $project)';
}

/// Why an edit cannot be sent to the bridge, in the words the detail shows.
class BotProblem implements Exception {
  const BotProblem(this.message);

  final String message;

  @override
  String toString() => message;
}

/// The Bots tab of Automations (F7 decision 4): the review bot and the CI
/// fixer of every project on the host, with their settings and recent work.
///
/// A bot's settings are one key of its project's settings document. A save
/// writes that document with only the bot's key changed, over the version it
/// was read as: a document that moved since is refused as stale, so no other
/// setting is lost to it (F7 decision 3).
class BotsModel extends SectionModel<Bot> {
  BotsModel(
    BridgeClient bridge, {
    required List<String> projects,
    required this.now,
    this.onWrote,
  }) : _bridge = bridge,
       _projects = List.unmodifiable(projects),
       _fixture = null;

  /// A section with rows and no bridge, for the gallery and the screens the
  /// enforcement tests pump.
  BotsModel.fixture(
    List<Bot> rows, {
    required this.now,
    this._repositories = const [],
    this.onWrote,
  }) : _bridge = null,
       _projects = List.unmodifiable({for (final bot in rows) bot.project}),
       _fixture = rows;

  final BridgeClient? _bridge;
  final List<Bot>? _fixture;

  /// What an age is measured against.
  final DateTime now;

  /// How a write tells the host's signals to be read again (spec D4): called
  /// once after a draft is posted, sent to its author or discarded, and never
  /// for a write the bridge refused.
  final void Function()? onWrote;

  List<String> _projects;
  List<Repo> _repositories = const [];
  Map<String, ProjectDocument> _documents = const {};

  /// The roots of the projects whose bots these are, in the fleet's order.
  List<String> get projects => _projects;

  /// The host's projects are now [roots]: a list that changed is read again.
  /// A read already in flight picks the change up itself.
  Future<void> setProjects(List<String> roots) async {
    if (listEquals(roots, _projects)) return;
    _projects = List.unmodifiable(roots);
    if (loading) return;
    await load();
  }

  /// The repositories a bot can act on: the registered ones that name their
  /// forge, which the bridge requires of an enabled bot.
  List<Repo> get repositories => _repositories;

  /// The repository a bot of [project] most likely means — the one its issues
  /// come from — or empty when that is not one a bot can act on.
  String suggestedRepo(String project) {
    final id = _documents[project]?.intakeRepoID ?? '';
    return _repositories.any((repo) => repo.id == id) ? id : '';
  }

  /// The project's name, or its root where two projects share the name.
  String projectLabel(String root) {
    final name = projectName(root);
    final shared = _projects.where((other) => projectName(other) == name);
    return shared.length > 1 ? root : name;
  }

  /// Another project whose bot of this kind is on for the same repository, or
  /// null. The bridge runs only one of them: the first by root.
  String? rivalOf(Bot bot) {
    if (!bot.enabled || bot.repoID.isEmpty) return null;
    for (final other in items) {
      if (other.kind == bot.kind &&
          other.project != bot.project &&
          other.enabled &&
          other.repoID == bot.repoID) {
        return other.project;
      }
    }
    return null;
  }

  /// [bot] with the reviews and runs its row holds now: an open edit carries
  /// the ones it was opened with.
  Bot current(Bot bot) {
    for (final held in items) {
      if (keyOf(held) == keyOf(bot)) return bot.withWorkOf(held);
    }
    return bot;
  }

  @override
  Future<List<Bot>> fetch() async {
    final fixed = _fixture;
    if (fixed != null) return fixed;
    while (true) {
      final projects = _projects;
      try {
        final rows = await _read(projects);
        if (identical(projects, _projects)) return rows;
      } catch (_) {
        // A project that left the host while it was being read is not a
        // failure: the list that no longer names it is read instead.
        if (identical(projects, _projects)) rethrow;
      }
    }
  }

  /// Every project's two bots, the projects read together.
  Future<List<Bot>> _read(List<String> projects) async {
    if (projects.isEmpty) return const [];
    final bridge = _requireBridge();
    final documents = <String, ProjectDocument>{};
    Future<List<Bot>> bots(String project) async {
      final document = await bridge.projectDocument(project);
      final drafts = await bridge.reviewDrafts(
        project: project,
        status: 'draft',
      );
      final history = await bridge.ciHistory(project: project);
      documents[project] = document;
      return _botsOf(project, document, drafts, history);
    }

    final repos = await bridge.repos();
    final rows = await Future.wait(projects.map(bots));
    _repositories = [
      for (final repo in repos)
        if ((repo.forge ?? '').isNotEmpty) repo,
    ];
    _documents = documents;
    return [for (final pair in rows) ...pair];
  }

  static List<Bot> _botsOf(
    String project,
    ProjectDocument document,
    List<ReviewDraft> drafts,
    List<CIHistory> history,
  ) {
    final automations = document.automations;
    return [
      Bot.review(
        project: project,
        settings: automations?.reviewBot,
        drafts: drafts,
      ),
      Bot.fixer(
        project: project,
        settings: automations?.ciFixer,
        autoFix: automations?.autoFix ?? false,
        history: history,
      ),
    ];
  }

  @override
  Object keyOf(Bot bot) => (bot.project, bot.kind);

  @override
  bool isNew(Bot bot) => false;

  @override
  Future<Bot> persist(Bot bot) async {
    final bridge = _requireBridge();
    final held = _documents[bot.project];
    if (held == null) {
      throw const BotProblem('This project is no longer on the host.');
    }
    if (bot.enabled && bot.repoID.isEmpty) {
      throw const BotProblem('Choose a repository before turning it on.');
    }
    final ProjectDocument next;
    if (bot.kind == BotKind.review) {
      next = held.withAutomation('reviewBot', bot.review.toJson());
    } else {
      if (bot.enabled && bot.fixer.branches.isEmpty) {
        throw const BotProblem('Name at least one branch to watch.');
      }
      if (bot.fixer.push && (bot.fixer.pushBranches ?? const []).isEmpty) {
        throw const BotProblem(
          'Name the branches a fix may be pushed straight to.',
        );
      }
      next = held
          .withAutomation('ciFixer', {
            ...bot.fixer.toJson(),
            'maxMinutes': _minutesOf(bot.minutes),
            'maxUsd': _spendOf(bot.spend),
          })
          .withAutoFix(bot.autoFix);
    }
    final stored = await bridge.putProjectDocument(bot.project, next);
    _documents = {..._documents, bot.project: stored};
    final work = current(bot);
    return _botsOf(
      bot.project,
      stored,
      work.drafts,
      work.history,
    ).firstWhere((saved) => saved.kind == bot.kind);
  }

  /// A typed time limit, where none is the bridge's zero.
  static int _minutesOf(String typed) {
    final text = typed.trim();
    if (text.isEmpty) return 0;
    final value = int.tryParse(text);
    if (value == null || value < 0) {
      throw const BotProblem('The time limit is a whole number of minutes.');
    }
    return value;
  }

  /// A typed spend limit, where none is the bridge's zero.
  static double _spendOf(String typed) {
    final text = typed.trim();
    if (text.isEmpty) return 0;
    final value = double.tryParse(text);
    if (value == null || !value.isFinite || value < 0) {
      throw const BotProblem('The spend limit is a number of dollars.');
    }
    return value;
  }

  /// POST /api/automations/review/drafts/{id}/post: posts the review, and the
  /// row becomes what the bridge answered.
  Future<ReviewDraft> postDraft(ReviewDraft draft) async {
    final posted = await _requireBridge().postReviewDraft(draft.id);
    _replaceDraft(posted);
    onWrote?.call();
    return posted;
  }

  /// POST /api/automations/review/drafts/{id}/send-to-author: hands every
  /// finding to the agent that owns the pull request.
  Future<void> sendDraftToAuthor(ReviewDraft draft) async {
    await _requireBridge().sendDraftToAuthor(
      draft.id,
      findingIds: [for (final finding in draft.findings) finding.id],
    );
    onWrote?.call();
  }

  /// POST /api/automations/review/drafts/{id}/discard: drops the draft, and
  /// its row with it.
  Future<void> discardDraft(ReviewDraft draft) async {
    await _requireBridge().discardReviewDraft(draft.id);
    _dropDraft(draft);
    onWrote?.call();
  }

  /// PUT /api/automations/review/drafts/{id}: stores an edit of the findings
  /// and the summary.
  Future<ReviewDraft> editDraft(
    ReviewDraft draft, {
    required List<Finding> findings,
    required String summary,
  }) async {
    final edited = await _requireBridge().editReviewDraft(
      draft.id,
      findings: findings,
      summary: summary,
    );
    _replaceDraft(edited);
    onWrote?.call();
    return edited;
  }

  /// POST /api/automations/review/run: reviews a pull request now.
  Future<void> runReviewBot(String repoID, int number) =>
      _requireBridge().runReviewBot(repoID: repoID, number: number);

  /// How long ago a wire time was, short (§8): "4m", "1h 12m", "2d".
  String ageLabel(String? at) {
    final then = DateTime.tryParse(at ?? '')?.toUtc();
    if (then == null) return 'just now';
    final span = now.difference(then);
    if (span.inMinutes < 1) return 'now';
    if (span.inMinutes < 60) return '${span.inMinutes}m';
    if (span.inHours < 24) {
      final rest = span.inMinutes - span.inHours * 60;
      return rest == 0 ? '${span.inHours}h' : '${span.inHours}h ${rest}m';
    }
    return '${span.inDays}d';
  }

  /// The held reviews of every project, in the bridge's order.
  List<ReviewDraft> get drafts =>
      items.expand((bot) => bot.drafts).toList(growable: false);

  /// Every review bot's held reviews, each list changed by [change].
  void _changeDrafts(List<ReviewDraft> Function(List<ReviewDraft>) change) =>
      replaceItems([
        for (final bot in items)
          bot.kind == BotKind.review ? bot.withDrafts(change(bot.drafts)) : bot,
      ]);

  void _replaceDraft(ReviewDraft draft) => _changeDrafts(
    (drafts) => [for (final held in drafts) held.id == draft.id ? draft : held],
  );

  void _dropDraft(ReviewDraft draft) => _changeDrafts(
    (drafts) => [
      for (final held in drafts)
        if (held.id != draft.id) held,
    ],
  );

  BridgeClient _requireBridge() {
    final bridge = _bridge;
    if (bridge == null) {
      throw StateError('a fixture section has no bridge');
    }
    return bridge;
  }
}
