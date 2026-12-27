import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'attention.dart';
import 'fleet_store.dart';
import 'merge_phase.dart';
import 'nav_model.dart' show projectName;
import 'thread_ref.dart';
import 'threads_model.dart';
import 'factory_store.dart';
import 'work_item_model.dart' show asksOf, isConvergenceStop, isListedReady;

/// What an ask is (F2 decision 7). The fleet contract carries an agent's
/// approval, an agent's question and an intake submission; F5 adds a pull
/// request's failed fix; F7 adds the review bot's held draft, which a person
/// posts, sends to the author's agent or discards, and the network request the
/// egress proxy held, which a person allows for one agent, adds to the
/// environment, or blocks; F6 adds the four things a work item waits on a
/// person for.
enum AskKind {
  approval,
  question,
  intake,
  pull,
  reviewDraft,

  /// A work item's draft is awaiting approval (F6 decision 5).
  approvalDraft,

  /// A worker asked a question that stops the item.
  decision,

  /// The work stalled or ran out of rounds, and a person decides how it goes
  /// on.
  recovery,

  /// The work reached its pull request, and a person says whether it is done.
  completion,

  /// The egress proxy held a network request, and a person allows it for one
  /// agent, adds the host to the environment, or blocks it (F7).
  network,

  /// An agent was paused at its own budget, and a person may let it continue
  /// (agent control, decision 4).
  budgetPaused,

  /// A plan change was proposed for the item, and a person authorizes, rejects
  /// or withdraws it (revision visibility D1).
  planChange,

  /// A thread's plans are ready, and are approved on their card in the thread
  /// (marshal-threads T15, T27). Nothing about it is answered from a list.
  plans,
}

/// The blocked request a [AskKind.network] ask answers: who was blocked, from
/// where, and on which host.
@immutable
class NetworkAsk {
  const NetworkAsk({
    required this.agentID,
    required this.host,
    required this.workspace,
  });

  final String agentID;
  final String host;

  /// The environment the agent runs in; empty when the proxy did not say.
  final String workspace;
}

/// Where an answer has got to. A posted answer stays sending until the
/// stream stops reporting the ask: a sent message is not shown as done work
/// (design-system.md §7).
enum AskState { waiting, sending, failed }

/// What choosing an action does, which is how its answer is built.
enum AskActionKind {
  /// Answers one question with the option's own wire value.
  option,

  /// Answers one question with what the person typed.
  reply,

  /// Posts the answer collected for every question of a multi-question ask.
  answer,

  /// Declines the whole request. The agent reads `declined` as the sentinel
  /// answer for each of its questions, so every question is declined.
  decline,

  /// Opens the place the ask names: a pull request, or the work item whose
  /// merge comes first. It posts nothing: the screen navigates, because a
  /// place is not something a model holds.
  open,

  /// Asks a worker again for the same failing check.
  retry,

  /// Closes the ask here. The bridge has no dismissal route, so the ask
  /// comes back when the bridge reports a new one.
  dismiss,

  /// Lets an agent paused at its budget continue (agent control, decision 4).
  /// It posts no answer to the agent: the bridge's override clears the pause,
  /// and the next prompt is admitted.
  overrideBudget,
}

/// One answer an ask offers. [primary] marks the one action its card draws
/// filled (§5: at most one primary in a group, and it comes first). A
/// question's options are equals, so none of them is marked; an answer that
/// commits, an approval's allow, an intake's start and a card's `Open` are.
@immutable
class AskAction {
  const AskAction(
    this.label, {
    this.primary = false,
    this.kind = AskActionKind.option,
    this.note,
    this.opens,
    this.actionKind,
  });

  final String label;
  final bool primary;
  final AskActionKind kind;

  /// The bridge's own action kind when this action came from a stop's explain
  /// (factory decision cards R1), e.g. `retry` or `set_route`. Null for every
  /// action the Studio worded itself.
  final String? actionKind;

  /// What pressing [label] does next, in one line, or null when it needs no
  /// note (factory-legibility D3): a Retry says what the item continues into.
  final String? note;

  /// The work item an `open` action leads to, when it is not the ask's own:
  /// a finish that waits on another merge names the merge that comes first and
  /// opens that item (factory reliability 10). Null leaves the action pointing
  /// at the ask's own source, which is what every other open action does.
  final String? opens;

  @override
  bool operator ==(Object other) =>
      other is AskAction &&
      other.label == label &&
      other.primary == primary &&
      other.kind == kind &&
      other.note == note &&
      other.opens == opens &&
      other.actionKind == actionKind;

  @override
  int get hashCode =>
      Object.hash(label, primary, kind, note, opens, actionKind);

  @override
  String toString() =>
      'AskAction("$label"${primary ? ', primary' : ''}'
      '${note == null ? '' : ', "$note"'}'
      '${opens == null ? '' : ', opens $opens'})';
}

/// One option a question offers, as the request carries it: the label a
/// person reads, the value the agent reads, and what choosing it means. Label
/// and value are the same when the payload names no value.
@immutable
class AskOption {
  const AskOption(this.label, {String? value, this.description})
    : value = value ?? label;

  final String label;
  final String value;

  /// What choosing it means, as the agent wrote it; null when it wrote none.
  final String? description;

  @override
  String toString() => 'AskOption("$label" = "$value")';
}

/// One question of a request, projected from its payload.
@immutable
class AskQuestion {
  const AskQuestion({
    required this.text,
    this.options = const [],
    this.multi = false,
  });

  /// What is asked.
  final String text;

  /// The answers offered, in the request's order. Empty for a free-text
  /// question.
  final List<AskOption> options;

  /// The answer names several options, joined with commas as the TUI records
  /// them.
  final bool multi;

  @override
  String toString() =>
      'AskQuestion("$text", ${options.length} options'
      '${multi ? ', multi' : ''})';
}

/// Something waiting on the user, projected from what the fleet reports.
@immutable
class Ask {
  const Ask({
    required this.host,
    required this.id,
    this.sessionId = '',
    required this.kind,
    required this.thread,
    required this.title,
    required this.body,
    required this.actions,
    required this.since,
    required this.source,
    this.project = '',
    required this.scope,
    this.step,
    this.questions = const [],
    this.pull,
    this.state = AskState.waiting,
    this.error,
    this.network,
  });

  /// The host whose fleet reported it.
  final String host;

  /// The id an answer is posted to: the tool call, the question, or the
  /// submission.
  final String id;

  /// The session that issued an approval or question; empty for every other
  /// kind, and for a request an older daemon reported without one.
  ///
  /// A tool call's id is unique only within its session, so the answer names
  /// both, and two agents parked on the same id are two asks.
  final String sessionId;

  /// What tells this ask from every other on the same feed: the host, the
  /// session and the id.
  String get key => '$host|$sessionId|$id';

  final AskKind kind;

  /// The thread it belongs to; null for an intake, which has no agent yet.
  final ThreadRef? thread;

  /// What is being asked: a command for an approval, the question itself, a
  /// submission's title.
  final String title;

  /// The context an answer needs, in one line. Empty when there is none.
  final String body;

  final List<AskAction> actions;

  /// The step that raised it, when the request names one: the transcript
  /// pins the card there (F3 decision 9).
  final String? step;

  /// The questions a question ask carries, in the request's order; empty for
  /// an approval or an intake.
  ///
  /// The agent requires exactly one answer per question, in this order, and
  /// treats anything else as declined (`internal/acp/questions.go`), so a
  /// card for a request with more than one must collect all of them.
  final List<AskQuestion> questions;

  /// When it was asked.
  final DateTime since;

  /// Where it came from: the feed that reported it.
  final AskSource source;

  /// The project it belongs to, as the source names it; empty when the source
  /// names none, which the source line omits rather than guessing.
  final String project;

  /// Who it belongs to, as the source can say.
  final AskScope scope;

  /// Whether this ask stops work until it is answered.
  ///
  /// It is the source's own kind saying so, not a filter's guess: a draft
  /// that cannot start, a worker's question, a decision, a recovery, a failed
  /// fix, a held review and a blocked request all stop something. An intake
  /// has not started yet and a completion waits only after the work finished,
  /// so neither blocks.
  bool get blocking => switch (kind) {
    AskKind.approval ||
    AskKind.question ||
    AskKind.approvalDraft ||
    AskKind.decision ||
    AskKind.recovery ||
    AskKind.pull ||
    AskKind.reviewDraft ||
    AskKind.network ||
    AskKind.planChange ||
    AskKind.plans => true,
    AskKind.intake || AskKind.completion || AskKind.budgetPaused => false,
  };

  /// Whether it is answered in its own thread rather than from a list: a work
  /// item's four asks carry the item's version and reviewed identity, so a
  /// list shows them and their source line opens the thread
  /// (`InboxModel.answer` posts nothing for them).
  bool get answeredInThread => switch (kind) {
    AskKind.approvalDraft ||
    AskKind.decision ||
    AskKind.recovery ||
    AskKind.completion ||
    AskKind.plans => true,
    AskKind.approval ||
    AskKind.question ||
    AskKind.intake ||
    AskKind.pull ||
    AskKind.reviewDraft ||
    AskKind.network ||
    AskKind.budgetPaused ||
    AskKind.planChange => false,
  };

  /// The card's source line.
  ///
  /// An ask that belongs to a thread leads with the thread's project and its
  /// title, so a person reads which thread asked before which feed reported
  /// it: `marshal › Reliable session recovery · Fleet · Everyone`. The card
  /// draws the line once and ellipsizes its end, so the thread stays readable
  /// when the line is long.
  ///
  /// An ask with no thread — an intake, a held review, a failed fix — keeps
  /// the source's own line, which names the project only when the source
  /// names one.
  String get provenance {
    final thread = this.thread;
    if (thread == null) return provenanceOf(source, project, scope);
    final where = thread.talkId != null || thread.watch
        ? 'Marshal'
        : projectName(thread.project);
    return '$where › ${thread.title} · '
        '${source.label} · ${scope.label}';
  }

  /// The pull request's failed fix, when this is one (F5 decision 6): which
  /// check, what became of it, what was tried, what it found and what the
  /// person can do. Null for every other kind of ask.
  final PullAsk? pull;

  final AskState state;

  /// Why the last answer failed, in the bridge's words.
  final String? error;

  /// The blocked request a [AskKind.network] ask answers; null for every
  /// other kind.
  final NetworkAsk? network;

  Ask withState(AskState state, {String? error}) => Ask(
    host: host,
    id: id,
    sessionId: sessionId,
    kind: kind,
    thread: thread,
    title: title,
    body: body,
    actions: actions,
    since: since,
    source: source,
    project: project,
    scope: scope,
    step: step,
    questions: questions,
    pull: pull,
    state: state,
    error: error,
    network: network,
  );

  @override
  String toString() => 'Ask($host/$id, ${kind.name}, ${state.name})';
}

/// The ask a notification's link names (plan 5 task 3).
///
/// The link carries the occurrence the home daemon recorded — the host-qualified
/// identity plans 3 and 4 use: the owning daemon instance, the request kind and
/// the request's own ID — and, from its place, the host and thread that hold it.
/// A link is only ever a pointer: opening one rechecks the ask, and answering is
/// still done on the host that owns it.
@immutable
class AskLink {
  const AskLink({required this.occurrence, this.host, this.thread});

  /// The occurrence's stable ID, as the link's `ask` query carries it:
  /// `<instance>:<kind>:<requestId>`.
  final String occurrence;

  /// The host the link names, when it names one.
  final String? host;

  /// The thread that holds the ask, when the link opens one.
  final String? thread;

  /// The request's own ID: the last part of the occurrence. It is what an
  /// [Ask] in this model carries as its id, so the linked ask can be found
  /// among the ones already reported.
  String get requestID {
    final at = occurrence.lastIndexOf(':');
    return at < 0 ? occurrence : occurrence.substring(at + 1);
  }

  /// The request kind: the part before the ID ("approval", "question",
  /// "intake", "pull", "factory").
  String get kind {
    final last = occurrence.lastIndexOf(':');
    if (last <= 0) return '';
    final before = occurrence.lastIndexOf(':', last - 1);
    return before < 0
        ? occurrence.substring(0, last)
        : occurrence.substring(before + 1, last);
  }

  /// Whether this link names [ask]: the same request, on the host it names
  /// when it names one.
  bool names(Ask ask) =>
      ask.id == requestID && (host == null || ask.host == host);

  /// Parses the place a notification opens: `/thread/<host>/<thread>?ask=…`, or
  /// `/inbox?ask=…` for an ask with no thread. A place that names no ask is not
  /// a link to one.
  static AskLink? parse(Uri uri) {
    final occurrence = uri.queryParameters['ask'];
    if (occurrence == null || occurrence.isEmpty) return null;
    final segments = uri.pathSegments;
    String? host;
    String? thread;
    if (segments.length >= 3 && segments.first == 'thread') {
      host = segments[1];
      thread = segments[2];
    }
    return AskLink(
      occurrence: occurrence,
      host: uri.queryParameters['host'] ?? host,
      thread: thread,
    );
  }

  @override
  bool operator ==(Object other) =>
      other is AskLink &&
      other.occurrence == occurrence &&
      other.host == host &&
      other.thread == thread;

  @override
  int get hashCode => Object.hash(occurrence, host, thread);

  @override
  String toString() => 'AskLink($occurrence on ${host ?? 'the local host'})';
}

/// What rechecking a notification's link found (plan 5 task 3).
enum AskReceiptState {
  /// The decision is still waiting on its host: the card is shown, marked.
  pending,

  /// It was answered — here or on another device — so there is nothing to
  /// answer, and answering again would be a second settlement.
  resolved,

  /// Its host is not answering, or the evidence from it is older than the
  /// freshness window. This is never read as an all-clear.
  stale,

  /// The daemon no longer holds the occurrence, so its outcome cannot be read
  /// here.
  unknown,
}

/// What a link's recheck answered: the ask's own words, the host that owns it,
/// and — when it is resolved — when it was answered.
@immutable
class AskReceipt {
  const AskReceipt({
    required this.state,
    required this.host,
    this.ask = '',
    this.at,
    this.reason = '',
  });

  final AskReceiptState state;

  /// The host the occurrence names.
  final String host;

  /// The pending decision in the ask's own words, as the ledger recorded it.
  final String ask;

  /// When it was answered, for [AskReceiptState.resolved].
  final DateTime? at;

  /// Why it cannot be shown, for [AskReceiptState.stale] and
  /// [AskReceiptState.unknown], in the daemon's own words.
  final String reason;

  /// Reads a recheck's answer.
  ///
  /// A resolved occurrence is a receipt. One whose source is not fresh is
  /// stale: the host's last evidence is all this daemon has, and saying
  /// "nothing needs you" from it would be a claim it cannot support.
  factory AskReceipt.fromOccurrence(NotifyOccurrence occurrence) {
    final resolvedAt = occurrence.resolvedAt;
    if (occurrence.resolved == true) {
      return AskReceipt(
        state: AskReceiptState.resolved,
        host: occurrence.host,
        ask: occurrence.ask,
        at: resolvedAt == null
            ? null
            : DateTime.fromMillisecondsSinceEpoch(resolvedAt, isUtc: true),
        reason: occurrence.sourceReason ?? '',
      );
    }
    switch (occurrence.source) {
      case CoordinatorSourceState.coordinatorSourceFresh:
      case CoordinatorSourceState.coordinatorSourceRemote:
        return AskReceipt(
          state: AskReceiptState.pending,
          host: occurrence.host,
          ask: occurrence.ask,
        );
      case CoordinatorSourceState.coordinatorSourceStale:
      case CoordinatorSourceState.coordinatorSourceUnavailable:
      case CoordinatorSourceState.coordinatorSourceUnauthorized:
      case CoordinatorSourceState.unknown:
        return AskReceipt(
          state: AskReceiptState.stale,
          host: occurrence.host,
          ask: occurrence.ask,
          reason: occurrence.sourceReason ?? '',
        );
    }
  }

  @override
  String toString() => 'AskReceipt(${state.name}, $host)';
}

/// The session a worker's request came from: the bridge's own word for it when
/// it reports one, else the worker's record on the item.
///
/// An answer names it because a request's id is unique only within its session
/// (most agents' first call is `ollama-0`), so an answer sent by id alone can
/// reach another agent's request (factory reliability finding 7).
String workerSessionOf(FactoryItem item, FactoryWorkerAsk worker) {
  final reported = worker.sessionID?.trim() ?? '';
  if (reported.isNotEmpty) return reported;
  return item.workers
      .where((w) => w.agentID == worker.agentID)
      .map((w) => w.sessionID)
      .firstWhere((id) => id.isNotEmpty, orElse: () => '');
}

/// The fleet's asks as cards a person can answer (F2 decision 7).
///
/// It projects the store's needs-you queue and each agent's pending request
/// into [Ask]s, oldest first, and posts an answer through the bridge. It
/// writes no fleet state: the store is still the only writer, and an ask
/// leaves when the stream stops reporting it.
class InboxModel extends ChangeNotifier {
  InboxModel(
    this._store, {
    required this.client,
    this.factory,
    this.threads,
    this.onAnswered,
    this.dismissForOperator,
    this.localHost = 'local',
  }) {
    _store.addListener(_rebuild);
    factory?.addListener(_rebuild);
    threads?.addListener(_rebuild);
    _rebuild();
  }

  final FleetStore _store;

  /// The name this daemon's own host goes by, which is what a link with no host
  /// names (the Studio's places call it `local`: /thread/local/a-1).
  final String localHost;

  /// The work items, when the app holds them: their asks join the queue, so a
  /// draft or a decision is never waiting with nothing showing it (F6
  /// decision 5). Null leaves the inbox to the fleet alone.
  final FactoryStore? factory;

  /// The talks with Marshal, whose requests no fleet list carries.
  final ThreadsModel? threads;

  /// Called with the ask's host after a network or draft answer posts
  /// successfully, so that host's signals are read again (spec D4). A failed
  /// post calls nothing: it changed nothing on the bridge.
  final void Function(String host)? onAnswered;

  /// The client that reaches a host, for the answer an ask posts.
  final BridgeClient Function(String host) client;
  final _overlays = <String, ({AskState state, String? error})>{};

  /// The review bot's held drafts, by host, as `showHeldDrafts` last reported
  /// them.
  final _drafts = <String, List<ReviewDraft>>{};

  /// The egress proxy's blocked requests, by host, as `showPendingBlocks` last
  /// reported them.
  final _blocks = <String, List<NetPending>>{};

  /// The pull request asks this app closed, by host, pull and the ask's own
  /// time. The bridge has no dismissal route of its own (F5 plan 1), so a
  /// dismissal is the Studio's: the ask stays gone until the bridge reports a
  /// new one, which carries a new time.
  ///
  /// Since plan 3 task 2 it is also the *operator's*, when the daemon keeps an
  /// operator record: a dismissal made on a phone is adopted here on the
  /// laptop, and a locally made one is posted there. The key names one
  /// occurrence — the host, the pull request and the time the ask was written
  /// at — so a later ask about the same pull request is a different key and
  /// stays visible.
  final _dismissals = <String>{};

  /// Records one occurrence's dismissal on the daemon, so it follows the
  /// operator to every device (plan 3 task 2). Null keeps dismissals on this
  /// device alone, which is what a daemon without an operator store does.
  final Future<void> Function(String occurrence, {required bool dismissed})?
  dismissForOperator;
  List<Ask> _asks = const [];

  /// Every ask, oldest first.
  List<Ask> get asks => _asks;

  /// The link a notification opened, while it is being shown (plan 5 task 3).
  AskLink? _link;

  /// What rechecking that link answered; null until the read comes back.
  AskReceipt? _receipt;

  /// The link a notification opened, or null.
  AskLink? get link => _link;

  /// What the link's recheck found, or null while it is being read.
  AskReceipt? get receipt => _receipt;

  /// The ask the link names, among the ones this model already holds: the card
  /// that is marked, when the link's ask is still waiting.
  Ask? get linkedAsk {
    final link = _link;
    if (link == null) return null;
    for (final ask in _asks) {
      if (link.names(ask)) return ask;
    }
    return null;
  }

  /// Opens the ask a notification names: rechecks it against its host and
  /// answers what it found (plan 5 task 3).
  ///
  /// The notification's age is never the answer. The host that owns the ask is
  /// asked whether it still waits — a resolved occurrence is a receipt, an
  /// unreachable host is labelled as such, and a record the daemon no longer
  /// holds is unknown. Nothing is answered here: the ask is still answered on
  /// the host that owns it, so two devices' answers reach one settlement.
  Future<AskReceipt> openLink(AskLink link) async {
    _link = link;
    _receipt = null;
    notifyListeners();
    final host = link.host ?? localHost;
    AskReceipt receipt;
    try {
      final occurrence = await client(host)
          .notificationOccurrence(link.occurrence);
      receipt = AskReceipt.fromOccurrence(occurrence);
    } on BridgeFailure catch (e) {
      receipt = AskReceipt(
        state: AskReceiptState.unknown,
        host: host,
        reason: e.status == 404
            ? 'This daemon no longer keeps this ask, so its outcome cannot be '
                  'read here.'
            : e.message,
      );
    } catch (e) {
      // A transport failure, a refused socket or an answer this Studio cannot
      // read is still an answer: the ask's outcome is unknown, not unhandled.
      receipt = AskReceipt(
        state: AskReceiptState.unknown,
        host: host,
        reason: describeFailure(e),
      );
    }
    // A later link replaced this one while the read was in flight.
    if (_link != link) return receipt;
    _receipt = receipt;
    notifyListeners();
    return receipt;
  }

  /// Closes the link's receipt, leaving the inbox as it was.
  void clearLink() {
    if (_link == null && _receipt == null) return;
    _link = null;
    _receipt = null;
    notifyListeners();
  }

  /// The blocked requests the Network section reports, per host: each is an
  /// ask of kind [AskKind.network] until it is answered (F7 decision 7).
  ///
  /// A blocked request is not fleet state the store's stream carries in the
  /// queue yet, so the section hands it over as the drafts are handed over.
  void showPendingBlocks(String host, List<NetPending> blocks) {
    final previous = _blocks[host] ?? const [];
    if (_sameRows(previous, blocks, _blockFields)) return;
    _blocks[host] = List.unmodifiable(blocks);
    _rebuild();
  }

  /// The review bot's held drafts, per host, as the Bots section reports
  /// them: each is an ask of kind [AskKind.reviewDraft] until it is posted,
  /// sent to the author's agent or discarded (F7 decision 4).
  ///
  /// A draft is not fleet state — it lives in the bridge's own store — so the
  /// caller hands it over rather than the store reporting it.
  void showHeldDrafts(String host, List<ReviewDraft> drafts) {
    final previous = _drafts[host] ?? const [];
    if (_sameRows(previous, drafts, _draftFields)) return;
    _drafts[host] = List.unmodifiable(drafts);
    _rebuild();
  }

  /// Posts [action] for [ask], with [reply] when the answer is free text and
  /// [answers] when a multi-question ask collected one per question.
  ///
  /// The ask shows as sending at once; a failure keeps it with the bridge's
  /// own words and a retry. Nothing is removed here: only the stream saying
  /// the ask is gone removes it.
  Future<void> answer(
    Ask ask,
    AskAction action, {
    String? reply,
    List<String>? answers,
  }) async {
    final key = _key(ask);
    if (ask.state == AskState.sending) return;
    switch (ask.kind) {
      case AskKind.approvalDraft:
      case AskKind.decision:
      case AskKind.recovery:
      case AskKind.completion:
        // A work item's ask is answered in its own thread, where the action
        // carries the item's version (F6 decision 5): the list only shows it,
        // and opening it is the screen's.
        return;
      case AskKind.plans:
        // The plans are approved on their card, and never from a list.
        return;
      case AskKind.planChange:
        // A plan change is answered in the item's own thread: the list opens
        // the item page, where the card is, and posts nothing.
        return;
      case AskKind.approval:
      case AskKind.question:
      case AskKind.intake:
      case AskKind.reviewDraft:
      case AskKind.network:
      case AskKind.pull:
      case AskKind.budgetPaused:
        break;
    }
    if (ask.kind == AskKind.budgetPaused) {
      // The budget ask's one action is the bridge's override: it posts no
      // answer to the agent, and its own read of the report is what clears
      // the card (agent control, decision 4).
      if (action.kind != AskActionKind.overrideBudget) return;
      _overlays[key] = (state: AskState.sending, error: null);
      _reflow();
      try {
        // The store's own override reads the report again, so the card clears
        // from the bridge's answer rather than from a guess here.
        await _store.overrideBudget(ask.host, budgetAgentOf(ask));
      } catch (error) {
        _overlays[key] = (
          state: AskState.failed,
          error: describeFailure(error),
        );
      }
      _reflow();
      _rebuild();
      return;
    }
    if (ask.kind == AskKind.pull) {
      switch (action.kind) {
        case AskActionKind.open:
          // Opening a pull request is the screen's, not this model's: a
          // place is not something a model holds.
          return;
        case AskActionKind.dismiss:
          final pull = ask.pull!;
          final occurrence = _pullKey(ask.host, pull);
          _dismissals.add(occurrence);
          _rebuild();
          // The dismissal follows the operator: it is recorded on the daemon
          // too, so the ask is already gone when another device opens. The
          // local dismissal stands either way — a failed write leaves this
          // screen as it was rather than bringing the card back — so the write
          // is awaited for its own sake, not to decide what the card shows.
          try {
            await _recordDismissal(ask.host, occurrence);
          } catch (_) {
            // Unreachable is not undone: the card stays closed here.
          }
          return;
        case AskActionKind.retry:
          break;
        case AskActionKind.option:
        case AskActionKind.reply:
        case AskActionKind.answer:
        case AskActionKind.decline:
        case AskActionKind.overrideBudget:
          return;
      }
    }
    // A question's body is built here, before the card is marked as sending:
    // an answer with nothing in it is not worth a round trip, and a partial
    // one is worse than none — the agent reads it as every question declined
    // (internal/acp/questions.go).
    final Answers? body = ask.kind == AskKind.question
        ? _answersToPost(ask, action, reply: reply, answers: answers)
        : null;
    if (ask.kind == AskKind.question && body == null) return;
    _overlays[key] = (state: AskState.sending, error: null);
    _reflow();
    try {
      await _post(ask, action, body);
    } on BridgeFailure catch (failure) {
      if (failure.status == 409 && ask.kind == AskKind.pull) {
        // A worker is already on this check: the bridge refuses a second
        // dispatch with 409, which is the same thing the card's own fix
        // control means by it. The ask did not fail — it still waits — so it
        // goes back to waiting and the fleet is read again, so what it shows
        // is what the bridge holds rather than the retry that was refused.
        _overlays.remove(key);
        await _store.refresh(ask.host);
        _reflow();
        return;
      }
      _overlays[key] = (
        state: AskState.failed,
        error: describeFailure(failure),
      );
      _reflow();
      return;
    } catch (error) {
      _overlays[key] = (state: AskState.failed, error: describeFailure(error));
      _reflow();
      return;
    }
    // Posted: it stays sending until the store says it is gone.
    //
    // A network or draft answer changed what its host reports, so that host's
    // signals are read again (spec D4). Every other kind's answer is a fleet
    // change the stream carries, so it asks for nothing here.
    if (ask.kind == AskKind.network || ask.kind == AskKind.reviewDraft) {
      onAnswered?.call(ask.host);
    }
  }

  /// The body a question's answer posts: exactly one [Answer] per question,
  /// in the request's order, as the agent requires.
  ///
  /// Null when there is nothing to send: a reply with no words, or a
  /// collected answer that does not cover every question. Posting a short
  /// list is what the agent reads as a decline, so it is never posted.
  Answers? _answersToPost(
    Ask ask,
    AskAction action, {
    String? reply,
    List<String>? answers,
  }) {
    switch (action.kind) {
      case AskActionKind.decline:
        return const Answers(declined: true);
      case AskActionKind.open:
      case AskActionKind.retry:
      case AskActionKind.dismiss:
      case AskActionKind.overrideBudget:
        // A pull request's ask offers these; a question's does not.
        return null;
      case AskActionKind.answer:
        final questions = ask.questions;
        if (answers == null || answers.length != questions.length) {
          return null;
        }
        final words = [
          for (final (index, answer) in answers.indexed)
            _wireValue(questions[index], answer),
        ];
        if (words.any((word) => word.isEmpty)) return null;
        return Answers(
          answers: [
            for (final (index, question) in questions.indexed)
              Answer(question: question.text, answer: words[index]),
          ],
        );
      case AskActionKind.option:
      case AskActionKind.reply:
        final value = action.kind == AskActionKind.reply
            ? (reply ?? '').trim()
            : _optionValue(ask, action.label) ?? action.label;
        if (value.isEmpty) return null;
        // A question carries its own text; a request this build could not
        // read falls back to the ask's title, so the answer still names it.
        final text = ask.questions.isEmpty
            ? ask.title
            : ask.questions.first.text;
        return Answers(
          answers: [Answer(question: text, answer: value)],
        );
    }
  }

  Future<void> _post(Ask ask, AskAction action, Answers? body) async {
    final client = this.client(ask.host);
    switch (ask.kind) {
      case AskKind.approval:
        await client.answerPermission(
          ask.id,
          Decision(approved: action.label != _deny),
          sessionId: ask.sessionId,
        );
      case AskKind.question:
        await client.answerQuestion(ask.id, body!, sessionId: ask.sessionId);
      case AskKind.intake:
        if (action.label == _decline) {
          await client.denyIntake(ask.id);
        } else {
          await client.approveIntake(ask.id);
        }
      case AskKind.reviewDraft:
        switch (action.label) {
          case _postLabel:
            await client.postReviewDraft(ask.id);
          case _sendLabel:
            await client.sendDraftToAuthor(ask.id);
          case _discardLabel:
            await client.discardReviewDraft(ask.id);
        }
      case AskKind.pull:
        // A pull request's ask was answered in [answer]: open and dismiss post
        // nothing, so only a retry reaches here.
        await client.fixPull(
          ask.id,
          PullFixRequest(check: ask.pull?.check ?? ''),
        );
      case AskKind.network:
        final request = ask.network!;
        final decision = switch (action.label) {
          _allowAgent => NetDecisionKind.netDecisionAllowAgent,
          _addToEnvironment => NetDecisionKind.netDecisionAddToWorkspace,
          _ => NetDecisionKind.netDecisionBlock,
        };
        await client.networkDecision(
          NetDecision(
            agentID: request.agentID,
            host: request.host,
            decision: decision,
          ),
        );
      case AskKind.approvalDraft:
      case AskKind.decision:
      case AskKind.recovery:
      case AskKind.completion:
      case AskKind.budgetPaused:
      case AskKind.planChange:
      case AskKind.plans:
        // Answered in the item's thread or on the plans card; nothing is
        // posted from the list.
        return;
    }
  }

  /// The wire value of the option labelled [label], when the request carries
  /// one: a `{label, value}` pair may name them differently, and it is the
  /// value the agent reads.
  static String? _optionValue(Ask ask, String label) {
    if (ask.questions.isEmpty) return null;
    return _labelValue(ask.questions.first, label);
  }

  /// One collected answer, as the agent reads it: a typed option label
  /// becomes that option's wire value, and free text is kept as typed.
  ///
  /// An answer naming an option's value, or a question that accepts several
  /// (whose answer arrives already joined with its values in order and any
  /// typed words last), is passed through whole: a comma in a label, a value
  /// or typed words cannot split it. A whole answer matching an option's
  /// value wins over matching another option's label.
  static String _wireValue(AskQuestion question, String answer) {
    final text = answer.trim();
    if (question.options.isEmpty) return text;
    if (question.options.any((option) => option.value == text)) return text;
    if (question.multi) return text;
    return _labelValue(question, text) ?? text;
  }

  /// The wire value of the option [question] offers under [label].
  static String? _labelValue(AskQuestion question, String label) {
    for (final option in question.options) {
      if (option.label == label) return option.value;
    }
    return null;
  }

  String _key(Ask ask) => ask.key;

  /// The ask a factory worker's request is, to answer where an agent's own
  /// request is answered: the inbox's ask for it when the fleet already
  /// reports the request, else the ask built from what the queue reported.
  ///
  /// A request's id is unique only within its session (most agents' first
  /// call is `ollama-0`), so an answer must name the worker's session or the
  /// bridge may answer another agent's request with the same id. The request
  /// names it when the bridge reports one; [sessionId] is the worker's own,
  /// from the item's worker record, for a bridge that does not. With no
  /// session there is no ask: the request is not answerable here, and null
  /// says so.
  ///
  /// The inbox's ask matches only when it is the same agent's, on the same
  /// session when the fleet reported one. Only the bridge's own words are
  /// used: nothing is derived here that it did not say.
  ///
  /// [sessionId] is [workerSessionOf]'s answer: the worker record's session,
  /// used only when the request named none. The card is built with the
  /// request's own session, never the caller's parameter, so a caller that
  /// passes the record's session beside a request that named another cannot
  /// answer the wrong one.
  Ask? workerAskFor(
    String host,
    FactoryWorkerAsk worker, {
    required String sessionId,
  }) {
    final reported = worker.sessionID?.trim() ?? '';
    final session = reported.isEmpty ? sessionId : reported;
    if (session.isEmpty) return null;
    for (final ask in _asks) {
      if (ask.host != host || ask.id != worker.requestID) continue;
      if (ask.kind != AskKind.approval && ask.kind != AskKind.question) {
        continue;
      }
      final thread = ask.thread;
      if (thread == null || thread.id != worker.agentID) continue;
      if (ask.sessionId.isNotEmpty && ask.sessionId != session) continue;
      return ask;
    }
    final approval = worker.kind != PendingKind.pendingQuestion;
    final text = (worker.text ?? '').trim();
    final parked = DateTime.tryParse(worker.since);
    final questions = approval
        ? const <AskQuestion>[]
        : _workerQuestions(worker, text);
    return _withOverlay(
      Ask(
        host: host,
        id: worker.requestID,
        sessionId: session,
        kind: approval ? AskKind.approval : AskKind.question,
        thread: null,
        title: text,
        body: '',
        actions: approval ? _approvalActions : _questionActions(questions),
        questions: questions,
        since: parked == null || parked.year <= 1 ? _store.now : parked,
        source: AskSource.fleet,
        scope: AskScope.everyone,
      ),
    );
  }

  /// What a worker's question asks, as the bridge reported it: the agent's
  /// own options when it named any, and one question in its words otherwise.
  ///
  /// A question with no options is still answerable — the person types the
  /// words the agent asked for — so it is never dropped.
  static List<AskQuestion> _workerQuestions(
    FactoryWorkerAsk worker,
    String text,
  ) {
    final asked = <AskQuestion>[
      for (final question
          in worker.questions ?? const <FactoryWorkerAskQuestion>[])
        if (question.text.trim().isNotEmpty)
          AskQuestion(
            text: question.text,
            multi: question.multi ?? false,
            options: [
              for (final option
                  in question.options ?? const <FactoryWorkerAskOption>[])
                AskOption(
                  option.label,
                  value: option.value,
                  description: option.description,
                ),
            ],
          ),
    ];
    return asked.isEmpty ? [AskQuestion(text: text)] : asked;
  }

  /// Records one occurrence's dismissal on the daemon that reported the ask.
  ///
  /// An injected recorder wins, which is what a test drives; otherwise the
  /// host's own client is used, so dismissing a pull request on one device is
  /// what makes it gone on the next. The request ID is minted here because a
  /// dismissal is one operation: a retry of the same card re-uses the key's
  /// revision rather than adding a second dismissal.
  Future<void> _recordDismissal(String host, String occurrence) async {
    final record = dismissForOperator;
    if (record != null) {
      await record(occurrence, dismissed: true);
      return;
    }
    await client(host).dismissOperatorAsk(
      OperatorDismissalSaveRequest(
        daemon: '',
        occurrence: occurrence,
        requestID: 'dismiss-${occurrence.hashCode}-${_dismissSeq++}',
        expectedRevision: 0,
        dismissed: true,
      ),
    );
  }

  int _dismissSeq = 0;

  /// Adopts the dismissals the daemon already holds for this operator, which is
  /// what a device that has never dismissed anything reads on open.
  ///
  /// A dismissal the operator made on another device therefore hides the same
  /// ask here, while a *later* ask about the same pull request carries a new
  /// occurrence and stays visible — the dismissal follows the person without
  /// silencing what came after it.
  void adoptDismissals(Iterable<String> occurrences) {
    var changed = false;
    for (final occurrence in occurrences) {
      if (occurrence.isEmpty) continue;
      if (_dismissals.add(occurrence)) changed = true;
    }
    if (changed) _rebuild();
  }

  /// Reads each host's operator state once and adopts the dismissals it holds.
  ///
  /// It is the open-time read a screen makes when the Studio starts, and it is
  /// best-effort: a host that cannot answer contributes nothing rather than
  /// emptying what this device already knows.
  Future<void> adoptSharedDismissals() async {
    for (final host in _store.hosts) {
      try {
        final state = await client(host.name).operatorState('');
        if (_disposed) return;
        adoptDismissals([
          for (final dismissal in state.dismissals)
            if (dismissal.dismissed != false) dismissal.occurrence,
        ]);
      } catch (_) {
        // Unreachable is not empty: this device keeps what it already knows.
      }
    }
  }

  void _reflow() {
    _asks = List.unmodifiable([for (final ask in _asks) _withOverlay(ask)]);
    notifyListeners();
  }

  Ask _withOverlay(Ask ask) {
    final overlay = _overlays[_key(ask)];
    return overlay == null
        ? ask
        : ask.withState(overlay.state, error: overlay.error);
  }

  /// Projects what the store holds into asks: the queue's entries, and any
  /// request an agent is parked on that the queue has not caught up with, so
  /// a person is never left with work waiting that nothing shows.
  void _rebuild() {
    if (_disposed) return;
    final asks = <Ask>[];
    final seen = <String>{};
    for (final host in _store.hosts) {
      final agents = {
        for (final agent in _store.agents(host: host.name)) agent.id: agent,
      };
      for (final item in _store.inbox(host: host.name)) {
        final ask = _askForItem(host.name, item, agents);
        if (ask == null) continue;
        if (seen.add(_key(ask))) asks.add(_withOverlay(ask));
      }
      for (final agent in agents.values) {
        final pending = agent.pending;
        if (pending == null) continue;
        final ask = _askForPending(host.name, agent, pending, null);
        if (seen.add(_key(ask))) asks.add(_withOverlay(ask));
      }
      // An agent the budget stopped waits on a person too (agent control,
      // decision 4): its next prompt would be refused, and the card is where
      // that refusal is read before it happens.
      for (final paused in _store.pausedAgents(host.name)) {
        final ask = _askForBudgetPaused(
          host.name,
          paused,
          agents[paused.agentID],
        );
        if (seen.add(_key(ask))) asks.add(_withOverlay(ask));
      }
      // A session the bridge is holding a request for waits on a person just
      // as a parked agent does (P7 decision 8). Its ask sits on the session's
      // own thread, and its age is the transcript's last activity.
      for (final hosted in _store.sessions(host: host.name)) {
        final pending = hosted.row.pending;
        if (pending == null) continue;
        final thread = threadOfSession(host.name, hosted.root, hosted.row);
        final ask = _askForPendingOn(
          host.name,
          thread,
          pending,
          thread.lastActive,
        );
        if (seen.add(_key(ask))) asks.add(_withOverlay(ask));
      }
      // A thread waiting on a person is an ask like any other (marshal-threads
      // T15), and the same one its transcript pins.
      for (final talk in threads?.entries ?? const <TalkEntry>[]) {
        if (talk.host != host.name) continue;
        final pending = talk.thread.pending;
        if (pending == null) {
          final ask = _askForPlans(host.name, talk.thread);
          if (ask != null && seen.add(_key(ask))) asks.add(_withOverlay(ask));
          continue;
        }
        final thread = talkRef(host.name, talk.thread);
        final ask = _askForPendingOn(
          host.name,
          thread,
          pending,
          thread.lastActive,
        );
        if (seen.add(_key(ask))) asks.add(_withOverlay(ask));
      }
      // Factory watch's own conversation is not a talk in the list, but a
      // request it is parked on is an ask like any other.
      final watch = threads?.watchAsk(host.name);
      if (watch != null) {
        final thread = watchRef(host.name, watch.sessionID, _store.now);
        final ask = _askForPendingOn(
          host.name,
          thread,
          watch.pending,
          thread.lastActive,
        );
        if (seen.add(_key(ask))) asks.add(_withOverlay(ask));
      }
      for (final draft in _drafts[host.name] ?? const <ReviewDraft>[]) {
        final ask = _askForDraft(host.name, draft);
        if (seen.add(_key(ask))) asks.add(_withOverlay(ask));
      }
      for (final block in _blocks[host.name] ?? const <NetPending>[]) {
        final ask = _askForBlock(host.name, block, agents);
        if (seen.add(_key(ask))) asks.add(_withOverlay(ask));
      }
      for (final item
          in factory?.items(host: host.name) ?? const <FactoryItem>[]) {
        final status = factory?.statusOf(host.name, item.id);
        for (final ask in _factoryAsks(
          host.name,
          item,
          // The store holds every item, so a need's title and the work an
          // item's own merge unblocks are read from them rather than guessed
          // (factory reliability 10).
          items: factory?.items(host: host.name) ?? const <FactoryItem>[],
          status: status,
        )) {
          if (seen.add(_key(ask))) asks.add(_withOverlay(ask));
        }
        // A worker's request is drawn where the item is shown, not in this
        // list, so it has no row here to put in [seen]. Its key is added all
        // the same, or an answer in flight would lose its sending or failed
        // overlay on the next notification: the card would look untouched and
        // a second press would post a second answer (factory reliability
        // finding 7).
        for (final worker in status?.asks ?? const <FactoryWorkerAsk?>[]) {
          if (worker == null) continue;
          final session = workerSessionOf(item, worker);
          if (session.isEmpty) continue;
          // The same shape [Ask.key] takes, so it matches the card's overlay.
          seen.add('${host.name}|$session|${worker.requestID}');
        }
      }
    }
    asks.sort((a, b) {
      final byTime = a.since.compareTo(b.since);
      return byTime != 0 ? byTime : a.key.compareTo(b.key);
    });
    _overlays.removeWhere((key, _) => !seen.contains(key));
    if (_sameRows(_asks, asks, _askFields) && _sameAskDetails(_asks, asks)) {
      return;
    }
    _asks = List.unmodifiable(asks);
    notifyListeners();
  }

  static bool _sameRows<T>(
    List<T> previous,
    List<T> next,
    Object Function(T) fields,
  ) {
    if (previous.length != next.length) return false;
    for (var i = 0; i < previous.length; i++) {
      if (fields(previous[i]) != fields(next[i])) return false;
    }
    return true;
  }

  // Compare the fields used to build the ask and post its answer.
  static Object _blockFields(NetPending block) =>
      (block.agentID, block.host, block.workspace, block.at);

  static Object _draftFields(ReviewDraft draft) => (
    draft.id,
    draft.repoID,
    draft.number,
    draft.title,
    draft.createdAt,
    draft.findings.length,
  );

  static Object _askFields(Ask ask) => (
    ask.host,
    ask.id,
    ask.sessionId,
    ask.kind,
    ask.thread,
    ask.title,
    ask.body,
    ask.since,
    ask.source,
    ask.project,
    ask.scope,
    ask.step,
    ask.state,
    ask.error,
    (ask.network?.agentID, ask.network?.host, ask.network?.workspace),
  );

  static bool _sameAskDetails(List<Ask> previous, List<Ask> next) {
    for (var i = 0; i < previous.length; i++) {
      final a = previous[i];
      final b = next[i];
      if (!listEquals(a.actions, b.actions) ||
          !mapEquals(a.pull?.toJson(), b.pull?.toJson()) ||
          !_sameQuestions(a.questions, b.questions)) {
        return false;
      }
    }
    return true;
  }

  static bool _sameQuestions(List<AskQuestion> a, List<AskQuestion> b) {
    if (!_sameRows(a, b, (question) => (question.text, question.multi))) {
      return false;
    }
    for (var i = 0; i < a.length; i++) {
      if (!_sameRows(
        a[i].options,
        b[i].options,
        (option) => (option.label, option.value, option.description),
      )) {
        return false;
      }
    }
    return true;
  }

  /// One work item's asks as the list shows them.
  ///
  /// A stop on known findings — `exhausted`, `not_converging` or
  /// `no_progress` — is answered where those findings are, so the list names
  /// the decision's headline and opens the item rather than offering the
  /// answer inline: accepting needs the open findings in view, and the list
  /// has none of them (design C5). Every other ask is the thread's own.
  static List<Ask> _factoryAsks(
    String host,
    FactoryItem item, {
    List<FactoryItem> items = const [],
    FactoryItemStatus? status,
  }) {
    // A held item's questions stay on its page, and nobody is asked for them in
    // a list (factory hold D8).
    if (item.hold != null) return const [];
    // A ready item's finish is on its row, and a merge in flight or landed
    // asks nothing.
    final ready =
        isListedReady(item, status) ||
        mergeBatchActive(item) ||
        mergeLanded(item);
    final asks = [
      for (final ask in asksOf(host, item, items: items, status: status))
        // A paused item waits for nobody, and a ready one is listed under
        // Ready to merge, where its finish is: neither is something that
        // needs the person, so no list or count of those holds it. The item's
        // own page builds its asks itself and still offers both.
        if (ask.id != '${item.id}:paused' &&
            !(ready && ask.id == '${item.id}:completion'))
          ask,
    ];
    if (!isConvergenceStop(item)) return asks;
    // The stop's own ask is the recovery `asksOf` builds for it, named after
    // the item; a need decision and a worker's question are different asks.
    final stop = '${item.id}:recovery';
    return [
      for (final ask in asks)
        if (ask.id == stop) _atTheStop(ask) else ask,
    ];
  }

  /// The one ask a stop leaves in the list: the headline the item's thread
  /// carries for it, and the open that leads to the card.
  ///
  /// It keeps the ask's kind, source and thread, so the card is drawn, sorted,
  /// filtered and traced back to its item as any other ask's is.
  static Ask _atTheStop(Ask ask) {
    final headline = ask.thread?.headline.trim() ?? '';
    return Ask(
      host: ask.host,
      id: ask.id,
      sessionId: ask.sessionId,
      kind: ask.kind,
      thread: ask.thread,
      title: headline.isEmpty ? ask.title : headline,
      body: ask.body,
      actions: const [
        AskAction(_openItem, primary: true, kind: AskActionKind.open),
      ],
      since: ask.since,
      source: ask.source,
      project: ask.project,
      scope: ask.scope,
      step: ask.step,
      state: ask.state,
    );
  }

  bool _disposed = false;
  final _choiceWaiters = <Completer<Ask?>>[];

  @override
  void dispose() {
    _disposed = true;
    for (final waiter in _choiceWaiters) {
      if (!waiter.isCompleted) waiter.complete(null);
    }
    _choiceWaiters.clear();
    _store.removeListener(_rebuild);
    factory?.removeListener(_rebuild);
    threads?.removeListener(_rebuild);
    super.dispose();
  }

  /// Posts the choice labelled [label] of the question [id] on [host], waiting
  /// up to [within] for the stream to list it. False, with nothing posted, when
  /// it is not listed in time, is not a single question, or has no such choice.
  Future<bool> answerChoice(
    String host,
    String id,
    String label, {
    Duration within = const Duration(seconds: 30),
  }) async {
    Ask? find() {
      for (final each in _asks) {
        if (each.host == host && each.id == id) return each;
      }
      return null;
    }

    var ask = find();
    if (ask == null && !_disposed) {
      final waiter = Completer<Ask?>();
      _choiceWaiters.add(waiter);
      void listener() {
        final match = find();
        if (match != null && !waiter.isCompleted) waiter.complete(match);
      }

      addListener(listener);
      final timer = Timer(within, () {
        if (!waiter.isCompleted) waiter.complete(null);
      });
      try {
        ask = await waiter.future;
      } finally {
        timer.cancel();
        removeListener(listener);
        _choiceWaiters.remove(waiter);
      }
    }
    if (ask == null || _disposed) return false;
    if (ask.kind != AskKind.question) return false;
    if (ask.questions.length != 1) return false;
    AskAction? choice;
    for (final action in ask.actions) {
      if (action.kind == AskActionKind.option && action.label == label) {
        choice = action;
        break;
      }
    }
    if (choice == null) return false;
    await answer(ask, choice);
    return true;
  }

  /// One queue entry as an ask, or null when it names something this build
  /// cannot answer — an agent that is not in the fleet, or an item kind it
  /// does not know.
  Ask? _askForItem(
    String host,
    InboxItem item,
    Map<String, AgentStatus> agents,
  ) {
    switch (item.kind) {
      case InboxItemKind.inboxItemAgent:
        final agent = agents[item.agentID];
        final pending = agent?.pending;
        if (agent == null || pending == null) return null;
        return _askForPending(host, agent, pending, _time(item.at));
      case InboxItemKind.inboxItemIntake:
        final submission = item.submission;
        if (submission == null) return null;
        return _askForIntake(host, submission, _time(item.at));
      case InboxItemKind.inboxItemPull:
        final pull = item.pull;
        if (pull == null) return null;
        if (_dismissals.contains(_pullKey(host, pull))) return null;
        return _askForPull(host, pull, _time(item.at));
      case InboxItemKind.unknown:
        return null;
    }
  }

  /// Where a pull request ask sits in [_dismissals]: the host, the record and
  /// the time the bridge wrote the ask at. A new ask about the same pull
  /// request carries a new time, so it shows again.
  static String _pullKey(String host, PullAsk pull) =>
      '$host|${pull.pull}|${pull.at ?? 0}';

  /// One pull request's failed fix as an ask (F5 decision 6): the pull
  /// request and the check, what the worker tried, what it found, and the
  /// three things a person can do with it.
  Ask _askForPull(String host, PullAsk pull, DateTime since) {
    final number = pull.pull.split('#').last;
    final what = _whatHappened(pull.outcome);
    return Ask(
      host: host,
      id: pull.pull,
      kind: AskKind.pull,
      thread: null,
      title: '#$number · $what',
      body: _pullBody(pull),
      actions: _pullActions,
      since: since,
      source: AskSource.fleet,
      scope: AskScope.everyone,
      pull: pull,
    );
  }

  /// What became of a fix, in the design system's words (§8: say what
  /// happened, not what the system is).
  static String _whatHappened(String outcome) => switch (outcome) {
    'not_reproduced' => 'the worker did not reproduce it',
    'gave_up' => 'the worker gave up',
    'forbidden_change' => 'the fix was refused as a forbidden change',
    'stopped' => 'the fix was stopped',
    'head_moved' => 'the head moved before the worker started',
    'investigated' => 'the worker investigated it',
    _ => 'the fix did not finish',
  };

  /// The context a pull request ask needs: the check, what was tried, what it
  /// found, and what the person can do next.
  static String _pullBody(PullAsk pull) => [
    if (pull.check.trim().isNotEmpty) pull.check.trim(),
    if ((pull.tried ?? '').trim().isNotEmpty) pull.tried!.trim(),
    if ((pull.finding ?? '').trim().isNotEmpty) pull.finding!.trim(),
    if ((pull.action ?? '').trim().isNotEmpty) pull.action!.trim(),
  ].join(' · ');

  static const _open = 'Open';
  static const _openItem = 'Open the work item';
  static const _retry = 'Try again';
  static const _dismissPull = 'Dismiss';

  /// A failed fix offers the three things worth doing with it: open the pull
  /// request, ask a worker again, or close the ask.
  static const _pullActions = [
    AskAction(_open, primary: true, kind: AskActionKind.open),
    AskAction(_retry, kind: AskActionKind.retry),
    AskAction(_dismissPull, kind: AskActionKind.dismiss),
  ];

  /// One agent's parked request as an ask.
  Ask _askForPending(
    String host,
    AgentStatus agent,
    PendingRequest pending,
    DateTime? since,
  ) => _askForPendingOn(
    host,
    threadFor(host, agent),
    pending,
    since ?? lastActiveOf(agent),
  );

  /// One parked request as an ask on [thread]: an agent's, or a hosted
  /// session's (P7 decision 8).
  Ask _askForPendingOn(
    String host,
    ThreadRef thread,
    PendingRequest pending,
    DateTime since,
  ) {
    final approval = pending.kind != PendingKind.pendingQuestion;
    final questions = approval ? const <AskQuestion>[] : _questionsOf(pending);
    return Ask(
      host: host,
      id: pending.id,
      sessionId: pending.sessionID ?? '',
      kind: approval ? AskKind.approval : AskKind.question,
      thread: thread,
      title: describePending(pending),
      body: approval ? _approvalBody(pending) : _questionBody(questions),
      actions: approval ? _approvalActions : _questionActions(questions),
      questions: questions,
      since: _parkedAt(pending, since),
      source: AskSource.fleet,
      project: thread.project,
      scope: AskScope.everyone,
      step: _stepOf(pending),
    );
  }

  /// A thread whose plans are ready, or null for any other thread.
  Ask? _askForPlans(String host, Thread talk) {
    final session = talk.sessionID ?? '';
    if (talk.state != ThreadState.threadPlansReady || session.isEmpty) {
      return null;
    }
    final thread = talkRef(host, talk);
    final card = talk.ready;
    return Ask(
      host: host,
      id: 'plans:${card?.id ?? talk.id}',
      sessionId: session,
      kind: AskKind.plans,
      thread: thread,
      title: talk.line,
      body: talk.title,
      actions: const [
        AskAction('Review', primary: true, kind: AskActionKind.open),
      ],
      since: DateTime.tryParse(card?.createdAt ?? '') ?? thread.lastActive,
      source: AskSource.fleet,
      project: '',
      scope: AskScope.everyone,
    );
  }

  /// One agent paused at its budget as an ask (agent control, decision 4).
  ///
  /// The words are the decision's own: what it spent, the cap it crossed, and
  /// the one action that lets it continue. It sits on the agent's thread, so
  /// opening the card's source is opening the conversation the next prompt
  /// would be refused in.
  Ask _askForBudgetPaused(
    String host,
    BudgetAgentSpend paused,
    AgentStatus? agent,
  ) {
    final thread = agent == null ? null : threadFor(host, agent);
    final name = (thread?.title ?? '').trim();
    final cap = _store.agentCap(host);
    return Ask(
      host: host,
      id: budgetAskID(paused.agentID),
      kind: AskKind.budgetPaused,
      thread: thread,
      title: '${name.isEmpty ? paused.agentID : name} stopped at its budget',
      body:
          'Spent \$${paused.spentUSD.toStringAsFixed(2)} of '
          '\$${cap.toStringAsFixed(2)} per agent.',
      actions: _budgetActions,
      since:
          thread?.lastActive ??
          DateTime.fromMillisecondsSinceEpoch(0, isUtc: true),
      source: AskSource.fleet,
      project: thread?.project ?? '',
      scope: AskScope.everyone,
    );
  }

  /// When a parked request started waiting: the moment the bridge saw it
  /// parked, or [fallback] when it did not record one.
  ///
  /// A thread's own last activity moves on every delta and every access
  /// report, so it cannot say how long a question has waited; the request's
  /// own park time is what a person has been looking at (F2 finding 6).
  static DateTime _parkedAt(PendingRequest pending, DateTime fallback) {
    final at = pending.at;
    if (at == null || at <= 0) return fallback;
    return DateTime.fromMillisecondsSinceEpoch(at, isUtc: true);
  }

  /// The questions a request carries, in its own order.
  ///
  /// The payload's shape is `{question, options, multi}`, where an option is
  /// a plain string or a `{label, value, description}` triple
  /// (`internal/app/session/pending.go`). A question this build cannot read
  /// is dropped rather than guessed at.
  static List<AskQuestion> _questionsOf(PendingRequest pending) {
    final params = pending.params;
    if (params is! Map) return const [];
    final questions = params['questions'];
    if (questions is! List) return const [];
    final projected = <AskQuestion>[];
    for (final question in questions) {
      if (question is! Map) continue;
      final text = question['question'];
      if (text is! String || text.trim().isEmpty) continue;
      final options = <AskOption>[];
      final raw = question['options'];
      if (raw is List) {
        for (final option in raw) {
          if (option is String && option.trim().isNotEmpty) {
            options.add(AskOption(option.trim()));
          } else if (option is Map) {
            final label = option['label'] ?? option['value'];
            if (label is! String || label.trim().isEmpty) continue;
            final value = option['value'];
            final description = option['description'];
            options.add(
              AskOption(
                label.trim(),
                value: value is String && value.trim().isNotEmpty
                    ? value.trim()
                    : null,
                description:
                    description is String && description.trim().isNotEmpty
                    ? description.trim()
                    : null,
              ),
            );
          }
        }
      }
      projected.add(
        AskQuestion(
          text: text.trim(),
          options: List.unmodifiable(options),
          multi: question['multi'] == true,
        ),
      );
    }
    return List.unmodifiable(projected);
  }

  /// One submission as an ask. A submission's title comes from the calling
  /// agent and is therefore text, never markup (web/bridge/intake.go).
  Ask _askForIntake(String host, PendingSubmission submission, DateTime since) {
    final ask = Ask(
      host: host,
      id: submission.id,
      kind: AskKind.intake,
      thread: null,
      title: submission.title,
      body: '${submission.repoID} · ${_submissionSummary(submission)}',
      actions: _intakeActions,
      since: since,
      source: AskSource.fleet,
      scope: AskScope.everyone,
    );
    return ask;
  }

  /// The step a pending request names, when it names one.
  static String? _stepOf(PendingRequest pending) {
    final params = pending.params;
    if (params is! Map) return null;
    final step = params['stepId'];
    if (step == null) return null;
    return '$step';
  }

  /// The context an approval needs: why the agent asks, when it said.
  static String _approvalBody(PendingRequest pending) {
    // A factory confirmation already says its sentence as the ask's title, so
    // it is not said twice in the body.
    if (confirmationWords(pending) != null) return '';
    final params = pending.params;
    if (params is! Map) return '';
    final reason = params['reason'];
    if (reason is String && reason.trim().isNotEmpty) return reason.trim();
    final tool = params['toolName'];
    if (tool is String && tool.trim().isNotEmpty) return tool.trim();
    return '';
  }

  /// The context a question needs: what its options mean, or how many more
  /// questions it asks when it asks more than one.
  ///
  /// One question's options are described in its body, one line each, because
  /// a bare label does not say what choosing it does (design-system.md §2:
  /// never leave the meaning to a faint label). An option the agent left
  /// undescribed adds nothing rather than a line that says nothing.
  static String _questionBody(List<AskQuestion> questions) {
    if (questions.length >= 2) {
      final more = questions.length - 1;
      return more == 1 ? '1 more question' : '$more more questions';
    }
    if (questions.isEmpty) return '';
    return [
      for (final option in questions.first.options)
        if (option.description != null)
          '${option.label} — ${option.description}',
    ].join('\n');
  }

  /// A plan is summarised by its task count, so the operator can judge the
  /// scale before opening it (web/ui/src/lib/pending.ts).
  static String _submissionSummary(PendingSubmission submission) {
    final plan = submission.plan;
    if (plan.isNotEmpty) {
      final tasks = RegExp(
        r'^#{2,3} Task \d+',
        multiLine: true,
      ).allMatches(plan).length;
      return 'plan · $tasks ${tasks == 1 ? 'task' : 'tasks'}';
    }
    return 'prompt';
  }

  static DateTime _time(String at) =>
      DateTime.tryParse(at) ??
      DateTime.fromMillisecondsSinceEpoch(0, isUtc: true);

  /// An approval offers the decision the bridge can carry: allow this one
  /// action, or deny it.
  ///
  /// Approving "always, with the derived pattern" is not offered: the
  /// permission route carries `approved`, `edited` and a typed capability
  /// choice and nothing else (web/bridge/contract/answers.go), so an action
  /// labelled for a standing grant would report a one-off approval. It is a
  /// wire change first.
  static const _approvalActions = [
    AskAction('Approve once', primary: true),
    AskAction('Deny'),
  ];

  /// A paused agent's one action (agent control, decision 4): the bridge's
  /// override, which lasts until it restarts.
  static const _budgetActions = [
    AskAction(
      'Continue past the budget',
      primary: true,
      kind: AskActionKind.overrideBudget,
    ),
  ];

  static const _deny = 'Deny';
  static const _reply = 'Reply';
  static const _decline = 'Decline';
  static const _postLabel = 'Post';
  static const _sendLabel = 'Send to the author’s agent';
  static const _discardLabel = 'Discard';

  /// A held review offers the three things a person does with it: post it,
  /// hand its findings to the agent that owns the pull request, or discard it
  /// (F7 decision 4). Editing it is the Bots section's, where its findings
  /// are.
  static const _draftActions = [
    AskAction(_postLabel, primary: true),
    AskAction(_sendLabel),
    AskAction(_discardLabel),
  ];

  /// One held review as an ask: its title, the pull request it belongs to,
  /// and how many findings it holds.
  Ask _askForDraft(String host, ReviewDraft draft) {
    final findings = draft.findings.length;
    return Ask(
      host: host,
      id: draft.id,
      kind: AskKind.reviewDraft,
      thread: null,
      title: draft.title ?? 'Pull request #${draft.number}',
      body:
          '${draft.repoID} #${draft.number} · $findings '
          '${findings == 1 ? 'finding' : 'findings'}',
      actions: _draftActions,
      since: _time(draft.createdAt),
      source: AskSource.review,
      scope: AskScope.everyone,
    );
  }

  static const _answer = 'Answer';

  static const _allowAgent = 'Allow for this agent';
  static const _addToEnvironment = 'Add to the environment';
  static const _block = 'Block';

  /// A blocked request offers the three answers the decision route carries:
  /// allow it for this agent, add the host to the agent's environment, or keep
  /// it blocked (F7 decision 7).
  static const _networkActions = [
    AskAction(_allowAgent, primary: true),
    AskAction(_addToEnvironment),
    AskAction(_block),
  ];

  /// One blocked request as an ask. Its thread is the agent's, when the fleet
  /// still lists it, so the same card shows in the thread it blocks.
  Ask _askForBlock(
    String host,
    NetPending block,
    Map<String, AgentStatus> agents,
  ) {
    final agent = agents[block.agentID];
    return Ask(
      host: host,
      id: '${block.agentID}|${block.host}',
      kind: AskKind.network,
      thread: agent == null ? null : threadFor(host, agent),
      title: '${block.host} was blocked',
      body: [
        if (block.workspace?.isNotEmpty ?? false) block.workspace,
        'agent ${block.agentID}',
      ].join(' · '),
      actions: _networkActions,
      since: DateTime.fromMillisecondsSinceEpoch(block.at, isUtc: true),
      source: AskSource.network,
      project: agent?.project ?? '',
      scope: AskScope.everyone,
      network: NetworkAsk(
        agentID: block.agentID,
        host: block.host,
        workspace: block.workspace ?? '',
      ),
    );
  }

  /// A question with one answer offers its own options, then a free reply:
  /// choosing an option is the answer.
  ///
  /// A request that asks more than one question cannot answer on a single
  /// tap — the agent wants one [Answer] per question, in order, and reads
  /// anything else as a decline — so it offers one action that posts the
  /// answer collected for each of them, and a decline that says so outright.
  static List<AskAction> _questionActions(List<AskQuestion> questions) {
    if (questions.length > 1) {
      return const [
        AskAction(_answer, primary: true, kind: AskActionKind.answer),
        AskAction(_decline, kind: AskActionKind.decline),
      ];
    }
    final options = questions.isEmpty
        ? const <AskOption>[]
        : questions.first.options;
    return [
      // Every option is an answer, so none of them is marked primary: the
      // card draws them as equals (§5, design-system.md's AskCard row).
      for (final option in options) AskAction(option.label),
      const AskAction(_reply, kind: AskActionKind.reply),
    ];
  }

  /// An intake offers to start the work or to refuse it.
  ///
  /// Editing the submission first is not offered: the approve route takes no
  /// body (web/bridge/http.go), so there is nothing to send an edit through.
  static const _intakeActions = [
    AskAction('Start', primary: true),
    AskAction(_decline),
  ];
}

/// The id of the ask an agent paused at its budget raises (agent control,
/// decision 4): one card per agent, keyed by the agent the override names.
String budgetAskID(String agentID) => 'budget:$agentID';

/// The agent a budget ask is about, as its id names it.
String budgetAgentOf(Ask ask) {
  final id = ask.id;
  return id.startsWith('budget:') ? id.substring('budget:'.length) : id;
}
