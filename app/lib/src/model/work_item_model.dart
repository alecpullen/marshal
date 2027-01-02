import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../ui/kit/vocabulary.dart' show Status;
import '../client/contract.g.dart';
import 'factory_hold.dart';
import 'age.dart';
import 'attention.dart';
import 'factory_priority.dart';
import 'inbox_model.dart';
import 'local_time.dart';
import 'inference_model.dart'
    show inferenceProviderName, modelName, providerOfModel;
import 'merge_order.dart';
import 'merge_phase.dart';
import 'stack_merge.dart';
import 'merge_target.dart';
import 'model_choices.dart';
import 'model_group_model.dart' show poolWords;
import 'model_words.dart';
import 'plan_progress.dart' show PlanTaskStep, planTaskStepsOf;
import 'provider_words.dart';
import 'revision_model.dart' show PlanChangeView;
import 'thread_ref.dart';

// A stop's explain reaches its card through the model, so `ui/` reads
// `model/` and never `client/` (test/boundary_test.dart).
export '../client/contract.g.dart'
    show
        FactoryExplain,
        FactoryExplainAction,
        FactoryAwaitedCheck,
        FactoryOptionalCheck;
export 'local_time.dart' show exactTimeLabel;

/// The five stages a work item is drawn on (F6 decision 2), in order. Checks
/// is the wait on CI between the implementer's push and the reviewer: an item
/// is at it while its state is `checking`, and again after each repair round.
enum Stage { plan, implement, checks, review, ready }

/// What a list of work items is filtered to (F6 decision 2, F6 plan 1).
enum ItemFilter { current, needsYou, ready, history }

/// Whether [item] is finished as far as a list is concerned: it leaves the
/// current work for history.
///
/// `discarded` is one of them: it is a draft thrown away before it was ever
/// approved, so it is over as surely as a closed or stopped item (factory-
/// authoring 1 D1).
bool isHistoricalItem(FactoryItem item) =>
    item.state == 'closed' ||
    item.state == 'stopped' ||
    item.state == 'discarded';

/// The stage [item] is at.
///
/// The mapping from state is fixed: a draft, a queued or a preparing item is
/// still planning; implementing and repairing are implementing; checking is
/// waiting for checks; reviewing is reviewing; ready is ready. A state that interrupts a stage
/// keeps it — `needs_input` and `recovering` continue the stage the bridge
/// last recorded on the item — and a state this build does not know is shown
/// under Plan rather than hidden, because an item that vanished from every
/// stage would be work nobody can see.
///
/// The one exception is a delivery choice: its delivery pull request merged, so
/// the work is at the end of the strip and the item waits on the person's
/// choice, however the step it merged from is named (factory reliability,
/// finding 3).
Stage stageOf(FactoryItem item) => switch (item.state) {
  'draft' || 'queued' || 'preparing' => Stage.plan,
  'implementing' || 'repairing' => Stage.implement,
  'checking' => Stage.checks,
  'reviewing' => Stage.review,
  'ready' => Stage.ready,
  'needs_input' || 'recovering' =>
    waitsOnDeliveryChoice(item) ? Stage.ready : _interruptedStage(item),
  // An ending item keeps the stage it reached: the end itself is a word
  // beside the strip, not a fifth stage.
  'stopping' || 'stopped' || 'closed' || 'discarded' => _endStage(item),
  _ => Stage.plan,
};

/// Whether [item] waits on the person's choice about the run that continues
/// after its delivery pull request merged
/// (`web/bridge/factory_controller.go`: `factoryDecision(i, "delivery_decision",
/// …)`). The merge landed, so the item is implementing nothing.
bool waitsOnDeliveryChoice(FactoryItem item) =>
    item.decision?.kind == 'delivery_decision';

/// The stage a step the bridge recorded on the item names, or null when it
/// names none this build knows.
///
/// The bridge records the step the item was last at, and for an effect that is
/// the effect's own kind (`web/bridge/factory_controller.go` sets the stage
/// from the effect it dispatched): `set_ready` is the step that readied the
/// pull request, `park` and `spawn` are a worker's rounds, `restack`,
/// `resume` and `create_pr` are implementing. Reading only the four stage
/// names left every other kind falling through to the stage an ending item
/// falls back to, which drew finished work at the first stage.
///
/// A `park` or a `spawn` with a round behind it is a review's step: the
/// reviewer parks when its checks have run, and the implementer's own park
/// comes with no round yet. A recorded `review` needs no round behind it: the
/// bridge named the stage itself.
Stage? _stageOfStep(FactoryItem item, String step) => switch (step) {
  'plan' => Stage.plan,
  'implement' || 'resume' || 'restack' || 'create_pr' => Stage.implement,
  'checks' => Stage.checks,
  'review' => Stage.review,
  'spawn' || 'park' => item.rounds.isNotEmpty ? Stage.review : Stage.implement,
  'ready' || 'set_ready' => Stage.ready,
  _ => null,
};

/// The stage an interrupting state kept: the one the bridge recorded, or the
/// one an item with a round was necessarily at.
Stage _interruptedStage(FactoryItem item) {
  final step = _stageOfStep(item, item.stage);
  if (step != null) return step;
  // An interrupting state is past planning by definition: the item was
  // approved and a worker was running when it was interrupted.
  return Stage.implement;
}

/// Whether [item] is over as a list of work goes without a question left to
/// ask: a closed item and a discarded draft keep the stage they reached, and
/// neither is the person's to answer, however stale the decision or the queue
/// reason the journal still holds is.
///
/// A closed item whose delivery pull request merged is the case this exists
/// for: the merge clears the question it raised, and a journal written before
/// it did kept the decision, which put merged work back in Waiting for me.
bool _isClosedOrDiscarded(FactoryItem item) =>
    item.state == 'closed' || item.state == 'discarded';

/// The stage an ending item is drawn at: the one the bridge recorded, or the
/// first one when it recorded none.
///
/// Work that merged, or that the person declared complete, is at the end of
/// the strip whatever step the bridge last recorded: the merge landed, and the
/// step it merged from is not where the work is any more (factory reliability,
/// finding 3).
Stage _endStage(FactoryItem item) {
  final receipt = completionReceiptOf(item);
  if ((receipt?.merged ?? false) || item.completion?.status == 'complete') {
    return Stage.ready;
  }
  final step = _stageOfStep(item, item.stage);
  if (step != null) return step;
  // An ending item with a step this build cannot read is past planning when
  // its record shows it: a completion, a pull request or a round is work
  // that was approved and run. Plan is kept for an item that has none, so a
  // stopped draft is still shown where it stopped.
  if (item.completion != null ||
      item.pRs.isNotEmpty ||
      item.rounds.isNotEmpty) {
    return Stage.implement;
  }
  return Stage.plan;
}

/// The word shown beside the strip for an item that is ending, and null for an
/// item that is working: stopping, stopped and closed are words, never a fifth
/// stage (F6 decision 2).
///
/// An item whose next step is held ([held]) says so in the same place: it is
/// waiting, and nothing is running for it. [hold] is the hold itself, which says
/// what it waits for; without one the words are the daemon update's.
String? endStateWord(
  FactoryItem item, {
  bool held = false,
  FactoryHold? hold,
}) => switch (item.state) {
  'closed' => 'Closed',
  'discarded' => 'Discarded',
  _ when item.hold != null => heldWord,
  'stopping' => 'Stopping',
  'stopped' => 'Paused',
  _ => held ? heldWords(hold) : null,
};

/// What an item says while the daemon is being updated and its next step, which
/// the factory has recorded, has not started. The new daemon starts it, so the
/// item is waiting rather than running.
const heldForUpdateWords = 'Waiting for the daemon update';

/// The closed vocabulary of hold reasons a bridge sends (contract.FactoryHold).
const factoryHoldDaemonUpdate = 'daemon_update';
const factoryHoldProviderLimit = 'provider_limit';

/// What [hold] says in words: a daemon update's own sentence, or the provider
/// whose plan window has to reset before the next turn can start, and when
/// (subscription usage plan 4 decision 7).
///
/// A reason this build does not know reads as the daemon update's sentence
/// rather than as nothing: the item is waiting either way, and a hold is never
/// hidden from the person whose work it holds.
String heldWords(FactoryHold? hold) {
  if (hold == null || hold.reason != factoryHoldProviderLimit) {
    return heldForUpdateWords;
  }
  final provider = (hold.provider ?? '').trim();
  if (hold.share == true) {
    if (provider.isEmpty) {
      return 'Waiting for tomorrow\u2019s share of the next provider';
    }
    return 'Waiting for tomorrow\u2019s share of '
        '${inferenceProviderName(provider, null)}';
  }
  final at = DateTime.tryParse(hold.until);
  // A hold that names no time stamps the zero instant, which is year 1 rather
  // than the epoch: it is not a time to show.
  final when = at == null || at.year <= 1
      ? ''
      : ' at ${_clockTime(at.toLocal())}';
  if (provider.isEmpty) {
    return 'Waiting for a provider limit to reset$when';
  }
  return "Waiting for $provider's limit to reset$when";
}

/// The role whose route a share [hold] on [item] waits on.
///
/// The daemon's `hold.step` is the turn step the item waits for
/// (web/bridge/factory_provider_usage.go's `factoryNextWorkerTurn`): a review
/// runs as the reviewer, an implement or describe step as the implementer, and
/// a spawn or resume names no role of its own. The hold's provider is the
/// provider of the role's approved route (`factoryRouteProvider`), or, when
/// the role is pooled, a provider of the approval's frozen pool routes
/// (`poolProviderHeld`); never the follow-up reviewer's, which only a
/// dispatched review reads. A spawn or resume is therefore the role whose
/// route or pool alone names the hold's provider.
///
/// When the two roles name the same provider — the ordinary single-subscription
/// setup — the routes cannot separate them, and the prepared effect's own
/// `workerRole` is the daemon's answer: a prepared spawn or resume carries the
/// role it runs as. A prepared park hands off to the other worker's step, so
/// its parked role is read as the destination's, as the daemon's own comment
/// on `factoryNextWorkerTurn` says.
RouteRole shareHoldRole(FactoryItem item, FactoryHold hold) {
  final step = hold.step.trim().toLowerCase();
  if (step == 'review') return RouteRole.reviewer;
  if (step != 'spawn' && step != 'resume') return RouteRole.implementer;
  final provider = (hold.provider ?? '').trim();
  final byRoute = _shareHoldRouteRole(item, provider);
  if (byRoute != null) return byRoute;
  if (provider.isNotEmpty && item.approvals.isNotEmpty) {
    final byEffect = _shareHoldEffectRole(item, step);
    if (byEffect != null) return byEffect;
  }
  return RouteRole.implementer;
}

/// The role whose approved route or pool names [provider], or null when the
/// two roles cannot be told apart (the same provider on both, a provider named
/// by neither, or no approval at all).
RouteRole? _shareHoldRouteRole(FactoryItem item, String provider) {
  if (provider.isEmpty || item.approvals.isEmpty) return null;
  final approval = item.approvals.last;
  final reviewers = _shareRoleProviders(
    approval.config.reviewerRouting,
    approval.reviewerPoolRoutes,
  );
  final implementers = _shareRoleProviders(
    approval.config.implementerRouting,
    approval.implementerPoolRoutes,
  );
  final isReviewer = reviewers.contains(provider);
  final isImplementer = implementers.contains(provider);
  if (isReviewer && !isImplementer) return RouteRole.reviewer;
  if (isImplementer && !isReviewer) return RouteRole.implementer;
  return null;
}

/// The providers one role's approved work runs on: its pinned route and its
/// frozen pool routes, when the approval selected a pool.
Set<String> _shareRoleProviders(
  Object? routing,
  List<FactoryProviderPoolRoute>? pool,
) {
  final out = <String>{};
  final pinned = _shareRouteProvider(routing);
  if (pinned.isNotEmpty) out.add(pinned);
  for (final route in pool ?? const <FactoryProviderPoolRoute>[]) {
    final provider = _shareRouteProvider(route.model);
    if (provider.isNotEmpty) out.add(provider);
  }
  return out;
}

/// The role the prepared effect for [step] names, or null when the journal
/// does not carry one.
RouteRole? _shareHoldEffectRole(FactoryItem item, String step) {
  if (item.effects.isEmpty) return null;
  final last = item.effects.last;
  if (last.status != 'prepared') return null;
  final kind = last.kind.trim().toLowerCase();
  final role = last.workerRole.trim().toLowerCase();
  if (kind == step) {
    if (role == 'reviewer') return RouteRole.reviewer;
    if (role == 'implementer') return RouteRole.implementer;
    return null;
  }
  if (kind == 'park' && (last.resumeTo ?? '').trim().toLowerCase() == step) {
    // A park hands the item to the other worker's step (an implementer's park
    // after a publish resumes into the reviewer's spawn, and a reviewer's park
    // into the implementer's repair).
    if (role == 'implementer') return RouteRole.reviewer;
    if (role == 'reviewer') return RouteRole.implementer;
  }
  return null;
}

/// The provider an approved route names, as the daemon reads it from the
/// route's `"<provider>/<model>"`.
String _shareRouteProvider(Object? raw) {
  final model = RouteSpec.of(raw).model.trim();
  final slash = model.indexOf('/');
  if (slash <= 0 || slash == model.length - 1) return '';
  return model.substring(0, slash);
}

/// A time of day as a person reads it in their own zone: "14:00".
String _clockTime(DateTime at) {
  String two(int value) => value.toString().padLeft(2, '0');
  return '${two(at.hour)}:${two(at.minute)}';
}

/// Whether [item] only waits for its checks, which the factory keeps reading
/// itself: a wait is never a question for the person.
///
/// The bridge no longer raises a `ci_wait` decision (a slow wait is a journal
/// entry and the item stays in checking), and it resumes one a journal written
/// before that still holds as soon as the forge answers. Until it has, the
/// Studio does not ask anyone to press Keep waiting for a wait that is not
/// theirs.
bool waitsForChecksItself(FactoryItem item) =>
    item.decision?.kind == 'ci_wait' && item.state != 'stopping';

/// Whether the checks of the head the item last pushed have been pending longer
/// than the item's wait allowance, as the bridge's journal says it once
/// (`ci_wait`). The wait goes on by itself; this only says it is long.
bool checksWaitIsLong(FactoryItem item) {
  var found = -1;
  for (var i = 0; i < item.history.length; i++) {
    if (item.history[i].kind == 'ci_wait') found = i;
  }
  if (found < 0 || item.state != 'checking') return false;
  for (final event in item.history.skip(found + 1)) {
    if (event.kind == 'effect_completed' &&
        (event.message == 'publish' ||
            event.message == 'restack' ||
            event.message == 'update')) {
      return false;
    }
  }
  return true;
}

/// What the thread's dot says (F6 decision 3): needs you while a decision is
/// pending or the item is a draft or waiting on a person; ready when ready;
/// failed when it stopped with an error; idle when it is queued, stopped,
/// closed or discarded; running otherwise. A closed item and a discarded draft
/// are idle whatever its journal still holds: a question a merge already
/// answered is not one the person is asked any more.
///
/// An item the bridge reports as [held] by a daemon update has nothing running:
/// it is idle, never running, however its state reads. So is one the queue says
/// is [waiting] on the scheduler (`lane`, `need`, `not_alongside`, `disk`,
/// `slot` or `provider`, [waitsOnScheduler]): its next step is derived and has
/// not started, so no worker is running for it, even while its state still
/// reads reviewing. An item the queue says waits on `person` is needs you even
/// with no decision: its worker agent is parked on a request only a person
/// answers
/// ([waitsOnPerson]).
ThreadStatus statusOfItem(
  FactoryItem item, {
  bool held = false,
  String? waiting,
}) {
  final stopped = item.state == 'stopped';
  final paused = held || waitsOnScheduler(waiting);
  // Closed work and a discarded draft ask the person nothing more, whatever
  // question or queue reason the journal still holds: the merge answered it.
  if (_isClosedOrDiscarded(item)) return ThreadStatus.idle;
  // A held item is someone else's to move: it neither needs the person nor
  // runs, whatever it was doing (factory hold D8).
  if (item.hold != null) return ThreadStatus.idle;
  // A merge asked for or just landed changes nothing until the item closes,
  // whatever a status read before it says of a person or a worker.
  if (item.state == 'ready' &&
      item.decision == null &&
      (mergeBatchActive(item) || mergeLanded(item))) {
    return ThreadStatus.ready;
  }
  if (mergeFailed(item)) return ThreadStatus.needsYou;
  if (waitsForChecksItself(item)) {
    return paused ? ThreadStatus.idle : ThreadStatus.running;
  }
  if (item.decision != null ||
      waitsOnPerson(waiting) ||
      item.state == 'draft' ||
      item.state == 'needs_input') {
    return ThreadStatus.needsYou;
  }
  if (item.state == 'ready') return ThreadStatus.ready;
  if (stopped && (item.completion?.stopState == 'failed')) {
    return ThreadStatus.failed;
  }
  if (item.state == 'queued' ||
      item.state == 'closed' ||
      item.state == 'discarded' ||
      stopped ||
      paused) {
    return ThreadStatus.idle;
  }
  return ThreadStatus.running;
}

/// Whether the lists show [item] under *Ready to merge* with its merge to
/// press: nothing is left but the person's merge, which its row there offers. A
/// ready item that holds a decision, a worker's request or a plan change is
/// waiting on that instead, as is one whose merge failed, and one with a merge
/// running or landed has nothing to press (`merge_phase.dart`).
bool isListedReady(FactoryItem item, FactoryItemStatus? status) {
  if (item.state != 'ready' ||
      item.hold != null ||
      item.decision != null ||
      activeMergeOf(item) != null ||
      mergeLanded(item) ||
      mergeFailed(item)) {
    return false;
  }
  return switch ((status?.waitingOn ?? '').trim()) {
    // The bridge says `worker` or `none` of a ready item once its merge has
    // begun, which can arrive before the item says so.
    '' || 'worker' || 'none' => true,
    'person' =>
      (status?.asks?.isEmpty ?? true) && status?.pendingRevision == null,
    _ => false,
  };
}

/// Whether a queue reason ([QueueRow.waiting], the bridge's
/// `FactoryQueueEntry.waiting`) means the item's next step waits on the
/// scheduler rather than on a worker: a lane, a need, a not-alongside partner
/// holding a lane, the host's disk floor, the host's agent slots, or a model
/// provider the factory has paused after a usage limit (`provider`: it is not a
/// person's move, it lifts by itself, and no worker runs for the item
/// meanwhile). `ci` and `person` are not: checks run, and a decision is drawn
/// as one.
///
/// `slot` is the newest of them: the item's lane was free and every agent slot
/// behind it was taken, so the step waits for a worker to finish rather than for
/// a person to answer anything.
bool waitsOnScheduler(String? waiting) => switch ((waiting ?? '').trim()) {
  'lane' || 'need' || 'not_alongside' || 'disk' || 'provider' || 'slot' => true,
  _ => false,
};

/// Whether a queue reason says the item waits on a person. An item holding a
/// decision always does; one with none does when its worker agent is parked on
/// a request — the consent a subagent asks for, an approval, a question — that
/// the person answers in the inbox.
bool waitsOnPerson(String? waiting) => (waiting ?? '').trim() == 'person';

/// Whether [item] belongs in [filter]. An unknown filter falls back to the
/// current list rather than emptying it.
///
/// [status] is the bridge's derived status when the caller holds one: a
/// worker parked on a request for the person is a person wait with no decision
/// of the item's own, so it is only visible there. Give [matches] the same
/// status [statusOfItem] is given, or the two disagree about an item whose
/// worker is waiting (factory reliability finding 7).
bool matches(
  FactoryItem item,
  ItemFilter filter, {
  FactoryItemStatus? status,
}) => switch (filter) {
  ItemFilter.needsYou =>
    !_isClosedOrDiscarded(item) &&
        item.hold == null &&
        !waitsForChecksItself(item) &&
        (item.decision != null ||
            item.state == 'draft' ||
            item.state == 'needs_input' ||
            (status?.asks?.isNotEmpty ?? false)),
  ItemFilter.ready => item.state == 'ready',
  ItemFilter.history => isHistoricalItem(item),
  ItemFilter.current => !isHistoricalItem(item),
};

/// The items in [filter], needs-you first, then ready, then newest, with the
/// id breaking a tie (web/ui/src/lib/studio/model.ts's `filterFactoryItems`).
///
/// [statusOf] is how the caller reads an item's derived status; without one
/// an item whose worker is parked reads as [matches] reads it with no status.
List<FactoryItem> filterItems(
  List<FactoryItem> items,
  ItemFilter filter, {
  FactoryItemStatus? Function(FactoryItem item)? statusOf,
}) {
  final kept = [
    for (final item in items)
      if (matches(item, filter, status: statusOf?.call(item))) item,
  ];
  kept.sort((a, b) {
    final byRank = _rank(
      a,
      status: statusOf?.call(a),
    ).compareTo(_rank(b, status: statusOf?.call(b)));
    if (byRank != 0) return byRank;
    final byTime = lastActiveOfItem(b).compareTo(lastActiveOfItem(a));
    return byTime != 0 ? byTime : a.id.compareTo(b.id);
  });
  return List.unmodifiable(kept);
}

int _rank(FactoryItem item, {FactoryItemStatus? status}) {
  if (matches(item, ItemFilter.needsYou, status: status)) return 0;
  return item.state == 'ready' ? 1 : 2;
}

/// When the item last did anything. A time this build cannot read is the
/// oldest possible, so it sorts with the earlier work rather than claiming to
/// be current.
DateTime lastActiveOfItem(FactoryItem item) =>
    DateTime.tryParse(item.updatedAt) ??
    DateTime.fromMillisecondsSinceEpoch(0, isUtc: true);

/// The thread [item] is, on [host]: what the sidebar, the overview and the
/// inbox draw it as (F6 decision 13). [hold] says what keeps the item's next
/// step from starting, when something does.
ThreadRef threadOfItem(
  String host,
  FactoryItem item, {
  bool held = false,
  FactoryHold? hold,
}) => ThreadRef(
  host: host,
  id: item.id,
  project: item.projectRoot,
  title: item.title.trim().isEmpty ? item.id : item.title.trim(),
  kind: ThreadKind.workItem,
  status: statusOfItem(item, held: held),
  headline: _headline(item, held, hold),
  lastActive: lastActiveOfItem(item),
);

/// One line about what the item is doing: the decision it waits on, else the
/// stage it is at. Empty when the state says it all.
String _headline(FactoryItem item, bool held, [FactoryHold? hold]) {
  final owned = item.hold;
  if (owned != null && !_isClosedOrDiscarded(item)) {
    return 'Held by ${holderWords(owned)}: ${owned.reason.trim()}';
  }
  final decision = item.decision;
  if (decision != null && decision.question.trim().isNotEmpty) {
    return decision.question.trim();
  }
  final stop = stopHeadline(decision?.kind);
  if (stop != null) return stop;
  // A merged delivery waits on the person: the row says what it waits for, not
  // the step it merged from (factory reliability, finding 3).
  if (waitsOnDeliveryChoice(item)) return deliveryWaitingWords;
  if (conflictOfItem(item)?.state == ConflictState.repairing) {
    return conflictRepairingWords;
  }
  if (item.state == 'ready') {
    final active = activeMergeOf(item);
    if (active != null) return active.words;
    if (stoppedMergeOf(item) != null) return 'The merge did not go through';
    final receipt = completionReceiptOf(item);
    if (receipt != null) return receipt.title;
  }
  if (held) {
    final words = heldWords(hold);
    if (endStateWord(item, held: true, hold: hold) == words) {
      return words;
    }
  }
  return switch (item.state) {
    'draft' => 'Waiting for approval',
    'implementing' || 'repairing' => 'Implementing',
    'checking' =>
      checksWaitIsLong(item) ? checksWaitLongWords : stageWordsOfChecks,
    // The reviewer starts when the factory pushes, so its checks can still be
    // running: the item says both rather than one (design C3, decision 5).
    'reviewing' =>
      checksRunBesideReview(item) ? reviewingWithChecksWords : 'Reviewing',
    'ready' => 'Ready for review',
    'stopped' => 'Paused',
    'closed' => 'Closed',
    'discarded' => 'Discarded',
    _ => '',
  };
}

/// One entry of a work item's activity: who acted, what they did, and the
/// detail the bridge kept beside it.
class ActivityEntry {
  const ActivityEntry({
    required this.who,
    required this.text,
    required this.at,
    this.detail,
    this.auto = false,
  });

  /// The person or role, in words: "You", "The planner", "The implementer",
  /// "The reviewer".
  final String who;

  /// What happened, in the bridge's own words.
  final String text;

  /// Anything the entry carried beyond its message, or null.
  final String? detail;

  /// Whether the factory took this action itself, in place of a person: the row
  /// says "automatically" beside the time (spec R3).
  final bool auto;

  /// When it happened, or null when the timestamp is absent or unreadable:
  /// an unknown time is shown as unknown, never as a fabricated date.
  final DateTime? at;

  @override
  String toString() => 'ActivityEntry($who, $text, $at)';
}

/// The item's history as a timeline, oldest first (F6 decision 4).
///
/// Every entry is attributed to a role in words. An event that names an effect
/// is attributed to that effect's worker role; one that does not is read from
/// its kind, and anything else is the user's own action, which is what an
/// approval, an answer and a completion are.
List<ActivityEntry> activityOf(FactoryItem item) {
  final events = [...item.history]
    ..sort((a, b) {
      final bySequence = a.sequence.compareTo(b.sequence);
      return bySequence != 0 ? bySequence : a.at.compareTo(b.at);
    });
  return List.unmodifiable([
    for (final event in events)
      () {
        final message = event.message.trim();
        final sentence = activitySentence(item, event);
        final text = sentence ?? (message.isEmpty ? event.kind : message);
        final detail =
            _policyAnswerAlternatives(item, event) ??
            (sentence != null && message.isNotEmpty ? message : event.kind);
        return ActivityEntry(
          who: whoActed(item, event),
          text: localTimesIn(text),
          // The bridge's own words stay beside a sentence as its evidence;
          // with no sentence they are the entry, so the kind is the detail.
          // A policy answer is the exception: its evidence is the options it
          // passed over, which the card that offered them took with it.
          detail: localTimesIn(detail),
          auto: event.auto ?? false,
          at: DateTime.tryParse(event.at),
        );
      }(),
  ]);
}

/// The choices a policy answer passed over, in the worker's own order, or null
/// when there are none to name (factory reliability finding 9).
///
/// The question card is drawn from the held decision and answering clears it,
/// so the options a person might still steer the item toward would leave the
/// page with the card. They are still journalled on the report that asked, and
/// the answer names that report's effect, so the entry recording the factory's
/// choice names the rest beside it. A decision that offered nothing but the
/// one the factory took has nothing to say here and keeps the usual detail.
String? _policyAnswerAlternatives(FactoryItem item, FactoryEvent event) {
  if (event.kind != 'answer_by_policy') return null;
  final chosen = event.message.trim();
  for (final effect in item.effects) {
    if (effect.id != event.effectID) continue;
    final choices = effect.outcome?.report?.choices;
    if (choices == null || choices.isEmpty) return null;
    final passed = [
      for (final choice in choices)
        if (choice.label.trim().isNotEmpty && choice.label.trim() != chosen)
          choice.label.trim(),
    ];
    if (passed.isEmpty) return null;
    return 'Also offered: ${passed.join(' · ')}';
  }
  return null;
}

/// One history entry in a sentence (factory-legibility D7), or null when this
/// build has no words for its kind.
///
/// The bridge's message is kept as the entry's detail rather than dropped: a
/// sentence is what a person reads first, and the bridge's own words are what
/// they read when it is wrong.
String? activitySentence(FactoryItem item, FactoryEvent event) {
  final kind = event.kind;
  switch (kind) {
    case 'held' ||
        'hold_taken_over' ||
        'hold_released' ||
        'hold_overdue' ||
        'hold_in_force' ||
        'hold_pushed' ||
        'hold_head_adopted' ||
        'held_work_finished':
      // The bridge's own words name who and why; the commits a release lists
      // stay in the entry's detail.
      final line = event.message.trim().split('\n').first;
      return line.isEmpty ? null : _capitalise(line);
    case 'hold_extended':
      return 'The hold was extended';
    case 'publish_recovery_prepared':
      return 'The Factory prepared publication recovery';
    case 'publish_retry':
      return 'The Factory queued the publication again';
    case 'publish_failed':
      return publishFailedTitle;
    case 'effect_completed':
      for (final effect in item.effects) {
        if (effect.id == event.effectID) {
          return '${_capitalise(stepWords(effect.kind))} finished';
        }
      }
      return null;
    case 'pr_conflicting':
      final target = _targetBranchOf(item);
      return 'The pull request conflicts with '
          '${target.isEmpty ? 'its base' : target}; '
          'the implementer will merge it';
    case 'parked_waiting':
      return 'The worker was parked while the item waits';
    case 'reviewer_checkout_dirty':
      // A review's checks changed the checkout and the bridge reset it before
      // the reviewer was parked (reviewer verify D4). The bridge's message names
      // the paths, and stays the entry's detail.
      return 'The review’s checks changed the checkout; it was reset before the '
          'reviewer was parked';
    case 'operator_attestation':
      return 'You said the worker had stopped';
    // The factory recovered a step itself, without asking: a daemon restart
    // took the worker mid-turn, and the journal says so under its own kind so
    // the entry says who decided (design D1). The bridge's message names the
    // boot it happened in, and stays beside the sentence as its detail.
    case 'factory_attestation':
      return 'Recovered after a restart: the factory resumed the worker';
    case 'factory_restart_recovered':
      return 'Recovered after a restart';
    case 'answer_by_policy':
      // The factory took the worker's own in-scope recommendation instead of
      // waiting (factory reliability finding 9). The bridge's message is the
      // choice's label, so the entry names what was decided; the person can
      // still steer the item with a retry.
      final chosen = event.message.trim();
      return chosen.isEmpty
          ? 'The factory took its own recommendation'
          : 'The factory took its own recommendation: $chosen';
    case 'worker_permission':
      final asked = event.message.trim();
      return asked.isEmpty
          ? 'The worker asked for your permission'
          : 'The worker asked for your permission: $asked';
    case 'worker_permission_settled':
      return "The worker's permission request was answered";
    case 'provider_limited':
      return _providerLimitedSentence(
        event.message,
        DateTime.tryParse(event.at),
      );
    case 'provider_limit_settled':
      final settled = _providerLimitFacts.firstMatch(event.message);
      return settled == null
          ? 'A model provider had refused the turn with a limit; it is sent '
                'again'
          : '${providerDisplayName(settled.group(1)!)} had refused the '
                '${settled.group(2)} turn with a limit; it is sent again';
    case 'priority_changed':
      return _priorityChangedSentence(event.message);
  }
  // A decision's kind reads as the title its card gives it (D3). One the table
  // does not name has no words of its own and keeps the bridge's.
  final copy = stopCopyOf(kind, '');
  return copy.title == failedAskTitle ? null : copy.title;
}

/// The provider and step a provider-limit history message names
/// (`provider "ollama-cloud" limited the review turn, ...`).
final _providerLimitFacts = RegExp(
  r'provider "([^"]+)"[^"]*?(?:limited|refused) the (\w+) turn',
);

/// The tiers and reason a `priority_changed` message names: `"<old> -> <new>"`
/// and an optional `": <reason>"` (factory queue priority D5).
final _priorityChangedFacts = RegExp(r'^(\S+)\s*->\s*(\S+?)(?::\s*(.*))?$');

/// A priority change in a sentence: `"Priority set to high (was normal)"`,
/// with the person's reason when the bridge journalled one.
String _priorityChangedSentence(String message) {
  final match = _priorityChangedFacts.firstMatch(message.trim());
  if (match == null) return 'Priority changed';
  final from = match.group(1)!;
  final to = match.group(2)!;
  final reason = (match.group(3) ?? '').trim();
  final sentence = 'Priority set to $to (was $from)';
  return reason.isEmpty ? sentence : '$sentence: $reason';
}

/// The item's priority from the bridge's own fields: its status when the
/// bridge served one, else its own stored tier. The effective tier and donor
/// come from the bridge alone — nothing here walks `needs` a second time.
PriorityInfo _priorityOfItem(
  FactoryItem item,
  FactoryItemStatus? status,
  Map<String, FactoryItem> byID,
) {
  final donor = (status?.inheritedFrom ?? '').trim();
  String? donorTitle;
  if (donor.isNotEmpty) {
    final name = byID[donor]?.title.trim() ?? '';
    donorTitle = name.isEmpty ? donor : name;
  }
  return PriorityInfo.fromWire(
    priority: status?.priority ?? item.priority,
    effectivePriority: status?.effectivePriority,
    inheritedFrom: status?.inheritedFrom,
    inheritedFromTitle: donorTitle,
  );
}

/// A turn a model provider's limit ended, in a sentence: which provider, which
/// step, and until when the factory holds it. The bridge's own message stays
/// beside it as the entry's detail.
String _providerLimitedSentence(String message, DateTime? reference) {
  final facts = _providerLimitFacts.firstMatch(message);
  final until = RegExp(r'paused the provider until (\S+?) ')
      .firstMatch(message);
  final at = until == null ? null : DateTime.tryParse(until.group(1)!);
  final tail = at == null
      ? 'the factory sends the turn again when the limit lifts'
      : 'the factory sends the turn again at ${localClockLabel(at, reference ?? at)}';
  if (facts == null) return 'A model provider’s limit stopped the turn; $tail';
  return '${providerDisplayName(facts.group(1)!)}’s limit stopped the '
      '${facts.group(2)} turn; $tail';
}

/// The branch [item]'s pull request lands on, as its approved revision froze
/// it, or "" when the record names none.
String _targetBranchOf(FactoryItem item) {
  final approval = item.approvals.isEmpty ? null : item.approvals.last;
  return (approval?.config ?? item.draft.config).targetBranch.trim();
}

/// The host pool [item]'s implementer draws from, as its approved configuration
/// names it, else its draft's; "" when it pins a route or names none.
String _implementerPoolOf(FactoryItem item) {
  final approval = item.approvals.isEmpty ? null : item.approvals.last;
  return ((approval?.config ?? item.draft.config).implementerPool ?? '').trim();
}

/// Whether the item's implementer is pinned to one route: the configuration
/// the item runs on names a route, not a pool.
bool _implementerPinnedOf(FactoryItem item) {
  final approval = item.approvals.isEmpty ? null : item.approvals.last;
  final routing = (approval?.config ?? item.draft.config).implementerRouting;
  return !RouteSpec.of(routing).isEmpty;
}

/// One line of the Now block: a name, its words, and an optional value.
@immutable
class NowRow {
  const NowRow(this.name, this.description, {this.value});

  final String name;
  final String description;
  final String? value;
}

/// The Now block's label, and the latest-activity block's (factory-legibility
/// D6). The screen matches on these rather than spelling them again.
const nowLabel = 'Now';
const latestActivityLabel = 'Latest activity';
const showAllActivityLabel = 'Show all';

/// The heading the steps a worker could not do are listed under, and the row a
/// ready item counts them in (design D4). They are constants because the screen
/// and the model both name them, and the Studio's item panel is where a person
/// reads what is still theirs to do after the merge.
const leftForPersonLabel = 'Left for a person';
const readyToMergeRowName = 'Ready to merge';

/// How many steps are left for a person, in the words the Ready to merge row
/// carries them (design D4).
String leftForPersonCountWords(int count) =>
    count == 1 ? '1 step left for a person' : '$count steps left for a person';

/// The heading the item panel lists its rounds under, each naming what the
/// round was for (design D7).
const roundsLabel = 'Rounds';

/// One round's name in the item panel's round list: "Round 2".
String roundNumberWords(int number) => 'Round $number';

/// How many history entries the page shows above the fold, newest first
/// (D6): the rest are behind [showAllActivityLabel].
const latestActivityCount = 5;

/// What the item is doing now, in the order the Now block draws it
/// (factory-legibility D6). Rows with nothing to say are left out.
///
/// Every row is read from the item record and the bridge's status: the step
/// the last effect is, the step the item continues into, the pull request it
/// reached, the work the worker still holds, and the worker itself. [now] is
/// what the relative ages are measured against.
List<NowRow> nowOf(FactoryItem item, FactoryItemStatus? status, DateTime now) {
  final rows = <NowRow>[];

  if (item.effects.isNotEmpty) {
    final effect = item.effects.last;
    final at = DateTime.tryParse(effect.createdAt);
    rows.add(
      NowRow(
        'Step',
        _capitalise(stepWords(effect.kind)),
        value: [
          _effectStatusWords(effect.status),
          if (at != null) relativeAge(at, now),
        ].join(' · '),
      ),
    );
  }

  final next = status?.next ?? '';
  if (item.decision != null) {
    rows.add(const NowRow('Next', 'Nothing until you answer'));
  } else if (next.isNotEmpty) {
    final note = nextStepNote(next, status?.nextRound ?? 0);
    if (note != null) rows.add(NowRow('Next', note));
  } else {
    // The scheduler owes the item its next step and its checks have answered
    // (the bridge's WaitingReason): "Next" says what it is about to derive
    // rather than leaving the person to guess from "waiting on the worker".
    final reason = (status?.waitingReason ?? '').trim();
    if (reason.isNotEmpty) {
      rows.add(NowRow('Next', _capitalise(reason)));
    }
  }

  // The route the implementer turn runs on, when its approved pool admitted
  // it on one (factory provider pools design): the Studio says which model
  // the turn runs on rather than leaving it to be inferred. Absent for a turn
  // outside a pool, a pinned route, and an older effect that selected none.
  final route = status?.route;
  if (route != null && route.model.trim().isNotEmpty) {
    final thinking = (route.thinking ?? '').trim();
    rows.add(
      NowRow(
        'Route',
        thinking.isEmpty ? route.model : '${route.model} · $thinking',
      ),
    );
  }

  final continuing = status?.continuing ?? 0;
  if (continuing > 0) {
    // A hand-back is still under way: the item says how much of the plan is
    // left rather than reading as a round that finished.
    rows.add(
      NowRow(
        'Continuing',
        'continuing: $continuing item${continuing == 1 ? '' : 's'} left',
      ),
    );
  }

  if (item.pRs.isNotEmpty) {
    final pull = item.pRs.last;
    final target = _targetBranchOf(item);
    final checks = _lastRoundChecks(item);
    rows.add(
      NowRow(
        'Pull request',
        [
          '#${pull.number}',
          pull.draft ? 'draft' : 'ready',
          if (status?.mergeable == 'conflicting')
            'conflicts with ${target.isEmpty ? 'its base' : target}',
        ].join(' · '),
        value: checks.isEmpty
            ? null
            : '${_passedChecks(checks)} of ${checks.length} checks passed',
      ),
    );
  }

  final left = item.leftForPerson ?? const <String>[];
  if (item.state == 'ready' && left.isNotEmpty) {
    // The work is ready to merge, and the steps its workers could not do are
    // the person's (design D4): the row says how many before they merge, so
    // nothing is forgotten afterwards.
    rows.add(NowRow(readyToMergeRowName, leftForPersonCountWords(left.length)));
  }

  final unpushed = status?.unpushed ?? 0;
  if (status != null && status.unpushedKnown && unpushed > 0) {
    rows.add(
      NowRow(
        'Unpushed work',
        '$unpushed commit${unpushed == 1 ? '' : 's'} on the worker, '
            'not on the pull request',
      ),
    );
  }

  final worker = status?.worker;
  if (worker != null) {
    rows.add(
      NowRow(
        'Worker',
        roleWords(worker.role),
        value: _workerStateWords(worker.state),
      ),
    );
  }

  return rows;
}

/// An effect's status in the words a person reads (D6).
String _effectStatusWords(String status) => switch (status) {
  'prepared' => 'queued',
  'dispatched' => 'running',
  'completed' => 'done',
  'uncertain' => 'outcome unknown',
  _ => status,
};

/// A worker's state in the words the Now block uses (D6).
String _workerStateWords(String state) => switch (state) {
  // Live is the worker's runtime, not a turn: an idle reviewer is live too.
  'live' => 'runtime up',
  'parked' => 'parked',
  'stopped' => 'not running',
  _ => state,
};

/// The checks of the item's latest round, or none when it has run no round.
List<FactoryCheck> _lastRoundChecks(FactoryItem item) =>
    item.rounds.isEmpty ? const [] : (item.rounds.last.ci?.checks ?? const []);

/// How many of [checks] passed: the same classification the Checks tab draws.
int _passedChecks(List<FactoryCheck> checks) => checks
    .where((check) => checkStateOf(check) == WorkItemCheckState.passed)
    .length;

/// Who a history entry is attributed to, in words (F6 decision 4).
///
/// An entry that names who did it — the person the operator's proxy named, or
/// an MCP client — says so; one that does not is read from its effect or its
/// kind, as it always was (who-did-what D3).
String whoActed(FactoryItem item, FactoryEvent event) {
  // The factory answering a question is its own policy deciding, not the
  // worker that asked and not the person: it is named before the effect the
  // entry points at, which would otherwise read as the worker's own move
  // (factory reliability finding 9). A policy decision is by definition not a
  // person's answer, so it is named ahead of any actor the entry carries.
  if (event.kind == 'answer_by_policy') return 'The factory';
  // The factory refusing a child's model is the same policy deciding: a
  // `worker_model_refused` entry matches no role prefix, so without this it
  // would be shown with the person as the actor.
  if (event.kind == 'worker_model_refused' ||
      event.kind == 'publish_recovery_prepared' ||
      event.kind == 'publish_retry' ||
      event.kind == 'publish_failed') {
    return 'The factory';
  }
  // An entry the factory wrote on its own carries `auto`: an escalation grant,
  // fallback or restore has no effect and no role prefix, so without this it
  // would be shown as the person's own action (factory stop escalation).
  if (event.auto == true) return 'The factory';
  final named = actorWords(event.provenance?.actor);
  if (named != null) return named;
  for (final effect in item.effects) {
    if (effect.id == event.effectID && effect.workerRole.isNotEmpty) {
      return roleWords(effect.workerRole);
    }
  }
  final kind = event.kind;
  if (kind.startsWith('plan')) return 'The planner';
  if (kind.startsWith('review')) return 'The reviewer';
  if (kind.startsWith('implement') ||
      kind.startsWith('repair') ||
      kind.startsWith('check') ||
      kind.startsWith('continuation')) {
    return 'The implementer';
  }
  return 'You';
}

/// The actor an entry names, in words, or null when it names nobody worth
/// saying (who-did-what D3).
///
/// A person is named as the proxy wrote it. A client is named as the client it
/// is. The owner and an unidentified caller are not named: the owner is the
/// person reading, and "unidentified" is what an entry with no attribution
/// already reads as, so saying it would only add a word to every row.
String? actorWords(Actor? actor) {
  if (actor == null) return null;
  final name = (actor.name ?? '').trim();
  if (name.isEmpty) return null;
  switch (actor.kind) {
    case 'person':
      return name;
    case 'client':
      return 'The client $name';
    case 'agent':
      return 'The agent $name';
  }
  return null;
}

/// One worker role in the words the design system uses.
String roleWords(String role) => switch (role) {
  'planner' => 'The planner',
  'implementer' => 'The implementer',
  'reviewer' => 'The reviewer',
  _ => role.isEmpty ? 'A worker' : 'The ${role.toLowerCase()}',
};

/// Whether the bridge gave [item] a cause for stopping, which the lists and
/// the item's page draw as *Stopped*. A held item and one a person paused are
/// their own groups instead.
bool isStoppedByCause(FactoryItem item, FactoryItemStatus? status) =>
    item.state != 'stopped' &&
    item.hold == null &&
    (status?.cause ?? '').trim().isNotEmpty;

/// Whether the bridge offers to stop the item's worker and record it stopped:
/// it names `stop_worker` among the actions the item admits now, which it does
/// only while a runtime is live for one of the item's workers.
bool offersStopWorker(FactoryItemStatus? status) =>
    status?.actions?.contains('stop_worker') ?? false;

/// The worker an attestation names, or "": the worker the item's last effect
/// names while that effect is still dispatched or uncertain, and the item's
/// last worker otherwise, because the worker whose turn nobody can read is the
/// one a person says has stopped (factory-polish R4).
String workerIDOf(FactoryItem item) {
  final last = item.effects.isEmpty ? null : item.effects.last;
  if (last != null &&
      (last.status == 'dispatched' || last.status == 'uncertain') &&
      last.worker != null) {
    return last.worker!.agentID;
  }
  return item.workers.isEmpty ? '' : item.workers.last.agentID;
}

/// The models [client]'s host serves, for a retry's picker: the discovery
/// cache unioned with the refs its config names, read once when an item's
/// screen opens.
///
/// A list that cannot be read is empty rather than an error: the retry then
/// offers `Keep the current model` alone, because a picker of refs nobody read
/// would be worse than the one choice that changes nothing (factory decision
/// 7).
Future<List<ModelChoice>> retryModelChoices(BridgeClient client) async {
  try {
    return modelChoicesOf(await client.models());
  } catch (_) {
    return const [];
  }
}

/// The host's external agents by name, sorted, for a route picker. A list
/// that cannot be read is empty rather than an error.
Future<List<String>> retryAgentNames(BridgeClient client) async {
  try {
    final agents = (await client.externalAgents()).agents;
    return agents.keys.toList()..sort();
  } catch (_) {
    return const [];
  }
}

/// Sends a steering directive to a running worker session on [client].
Future<void> steerWorker(BridgeClient client, String sessionId, String text) =>
    client.steer(sessionId, SteerRequest(text: text));

/// A conflict between an item's delivery pull request and its base that the
/// factory found and has not finished answering, as the bridge's journal says
/// it (`factoryConflictStatus` in web/bridge/factory_ready_conflict.go).
///
/// The factory sends an implementer to merge the base in, so the usual state is
/// [ConflictState.repairing]: the item is being repaired and asks nothing. It is
/// [ConflictState.needsYou] only when the item holds a decision, which says why
/// the factory cannot repair it itself.
enum ConflictState { repairing, needsYou }

/// The conflict of one item: its state and the bridge's own sentence for it.
class ConflictView {
  const ConflictView(this.state, this.reason);

  final ConflictState state;
  final String reason;
}

/// The journal entries that record a conflict being found.
const _conflictEvents = {
  'pr_conflicting',
  'restack_conflict',
  'ready_conflicting',
  'completion_merge_conflict',
};

/// The conflict [item] is in, or null when it has none the factory is still
/// answering. A conflict is over once the repair published its head: checks and
/// review follow as they do after any round. A ready item has one only while the
/// forge's refusal of its merge has not started the repair yet.
ConflictView? conflictOfItem(FactoryItem item) {
  final history = item.history;
  var found = -1;
  for (var i = 0; i < history.length; i++) {
    if (_conflictEvents.contains(history[i].kind)) found = i;
  }
  if (found < 0) return null;
  switch (item.state) {
    case 'draft' || 'stopped' || 'stopping' || 'closed' || 'discarded':
      return null;
    case 'ready':
      var merge = -1;
      var drafted = -1;
      for (var i = 0; i < history.length; i++) {
        if (history[i].kind == 'completion_merge_conflict') merge = i;
        if (history[i].kind == 'ready_conflicting') drafted = i;
      }
      if (merge < 0 || merge < drafted) return null;
  }
  for (final event in history.skip(found + 1)) {
    if (event.kind == 'effect_completed' && event.message == 'publish') {
      return null;
    }
  }
  final decision = item.decision;
  if (decision != null) {
    return ConflictView(
      ConflictState.needsYou,
      localTimesIn(decision.reason.trim()),
    );
  }
  return ConflictView(ConflictState.repairing, history[found].message.trim());
}

/// What the Studio says while the factory resolves a conflict itself.
const conflictRepairingWords = 'Resolving a conflict with the base branch';

/// The title of the ask a conflict the factory cannot resolve builds.
const conflictAskTitle = 'A conflict needs you';

/// The primary action of the completion ask: what a ready item's row says it
/// offers, since the row only opens the item at that ask.
const completeLabel = 'Complete';

/// The title of the completion ask while its merge batch is running.
const mergeActiveAskTitle = 'Merging pull request';

/// The title of the completion ask once its merge failed.
const mergeFailedAskTitle = 'The merge did not go through';

/// A merge batch currently being driven by the bridge: the pull requests it is
/// merging, its strategy, and whether it will mark the item complete once
/// merged.
class ActiveMerge {
  const ActiveMerge({
    required this.numbers,
    required this.strategy,
    required this.completeAfter,
  });

  final List<int> numbers;
  final String strategy;
  final bool completeAfter;

  /// One-line description of the active merge for the completion ask and Floor.
  String get words {
    final target = numbers.isEmpty
        ? 'the pull request'
        : numbers.map((n) => '#$n').join(', ');
    final action = completeAfter
        ? 'Merging $target and completing'
        : 'Merging $target';
    final trimmed = strategy.trim();
    return trimmed.isEmpty ? '$action…' : '$action ($trimmed)…';
  }
}

/// The active merge batch [item] is running, or null when none is active.
ActiveMerge? activeMergeOf(FactoryItem item) {
  final batch = item.completion?.batch;
  if (batch == null || batch.state != 'active') return null;
  return ActiveMerge(
    numbers: List.unmodifiable([for (final step in batch.steps) step.number]),
    strategy: batch.steps.isEmpty ? '' : batch.steps.first.strategy,
    completeAfter: batch.completeAfter,
  );
}

/// A finished completion or merge batch on an item: what landed, so the screen
/// acknowledges the merge and completion once the ask card is gone.
class CompletionReceipt {
  const CompletionReceipt({
    required this.title,
    required this.detail,
    required this.merged,
    required this.complete,
  });

  final String title;
  final String detail;
  final bool merged;
  final bool complete;
}

/// The completion or merge outcome [item] reached, or null while open with no
/// completed merge batch.
CompletionReceipt? completionReceiptOf(FactoryItem item) {
  final completion = item.completion;
  if (completion == null) return null;
  final complete = completion.status == 'complete';
  final batch = completion.batch;
  final batchComplete = batch != null && batch.state == 'complete';
  if (!complete && !batchComplete) return null;

  final mergedNumbers = [
    if (batchComplete)
      for (final step in batch.steps)
        if (step.state == 'confirmed') step.number,
  ];
  final merged =
      batchComplete ||
      item.pRs.any((pr) => pr.state == 'merged') ||
      (completion.links ?? const []).any((link) => link.pr.state == 'merged');

  final String title;
  if (batchComplete && complete) {
    final prs = mergedNumbers.isEmpty
        ? 'pull request'
        : mergedNumbers.map((n) => '#$n').join(', ');
    title = 'Merged $prs and completed';
  } else if (batchComplete) {
    final prs = mergedNumbers.isEmpty
        ? 'pull request'
        : mergedNumbers.map((n) => '#$n').join(', ');
    title = 'Merged $prs';
  } else if (merged) {
    title = 'Merged and completed';
  } else {
    title = 'Completed';
  }

  final String detail;
  if (item.state == 'closed') {
    detail = merged
        ? 'The pull request merged and this work item is closed.'
        : 'This work item is complete and closed.';
  } else if (item.state == 'stopping') {
    detail = merged
        ? 'The pull request merged; finishing cleanup before closing.'
        : 'Marked complete; finishing cleanup before closing.';
  } else if (batchComplete) {
    detail = 'The merge succeeded; closing the work item.';
  } else {
    detail = 'Marked complete.';
  }

  return CompletionReceipt(
    title: title,
    detail: detail,
    merged: merged,
    complete: complete,
  );
}

/// A merge batch that stopped on a step that failed or whose outcome is not
/// known: the pull request, how it ended and the bridge's own reason.
class StoppedMerge {
  const StoppedMerge({
    required this.number,
    required this.state,
    required this.result,
  });

  final int number;
  final String state;
  final String result;

  /// The sentence the completion ask and the Floor card carry.
  String get words {
    final head = state == 'uncertain'
        ? 'The merge of #$number may not have finished'
        : 'The merge of #$number failed';
    return result.trim().isEmpty ? head : '$head: ${result.trim()}';
  }
}

/// The merge [item]'s completion stopped on, or null when no batch stopped.
///
/// A stopped batch is never silent: the person pressed a merge and nothing
/// landed, and the reason is the bridge's (`completion.batch.steps[].result`).
StoppedMerge? stoppedMergeOf(FactoryItem item) {
  final batch = item.completion?.batch;
  if (batch == null || batch.state != 'stopped') return null;
  for (final step in batch.steps) {
    if (step.state == 'failed' || step.state == 'uncertain') {
      return StoppedMerge(
        number: step.number,
        state: step.state,
        result: step.result ?? '',
      );
    }
  }
  return null;
}

/// The words the asks of an item are built with, so the screen matches on them
/// rather than spelling them again (F6 decision 5, factory decision 7).
const retryLabel = 'Retry';
const checkAgainLabel = 'Check again';
const continueLabel = 'Continue';
const workerStoppedLabel = 'The worker has stopped';

/// The answer an unknown outcome offers in place of [workerStoppedLabel] while
/// the bridge says a worker's runtime is still live: the attestation would be
/// refused for it, and the factory is what stops a worker it owns
/// (`web/bridge/factory_stop_worker.go`).
const stopWorkerLabel = 'Stop the worker and confirm';
const failedAskTitle = 'The work stopped';
const recoveryAskTitle = 'What happened is not known';
const publishFailedTitle = 'The Factory couldn’t publish the changes';
const deliveryAskTitle = 'A change waits for a delivery choice';
const keepWaitingLabel = 'Keep waiting';
const changeRetryLabel = 'Change rounds or profile';

/// What the second action on a stop at the merge cap says: the form adds
/// merges rather than rounds (design D3, D7).
const changeMergeRetryLabel = 'Change merges or profile';

/// What a stop at the merge cap is titled with (design D3, D7): the approval
/// has used every conflict merge it allows.
const mergeCapHeadline = 'The merge cap is used up';

/// What a question's recommended choice says after its label, so the
/// recommendation is in words and never colour alone (factory-question-choices
/// C6). The label the worker reads is the one without it.
const recommendedSuffix = ' (recommended)';

/// What a retry the Studio sends with no form says it is: the bridge records
/// it as the reason the work goes on (factory-legibility D4).
const retryNote = 'Retry from the Studio';

/// What a stop card says: its title and the one sentence that explains it.
@immutable
class StopCopy {
  const StopCopy(this.title, this.explanation);
  final String title;
  final String explanation;
}

/// A step kind's words inside a sentence (factory-legibility D3): "publishing
/// the work" reads after "The factory could not finish", and "the review"
/// after "The".
String stepWords(String kind) => switch (kind) {
  'publish' => 'publishing the work',
  'push' => 'pushing the work',
  'merge' => 'merging the work',
  'implement' => 'the implementation',
  'resume' => 'reopening the implementer',
  'spawn' => 'starting a worker',
  'seed' => 'preparing the checkout',
  'create_pr' => 'opening the pull request',
  'park' => 'parking the worker',
  'review' => 'the review',
  'describe' => 'the description',
  'set_ready' => 'marking the pull request ready',
  'set_draft' => 'returning the pull request to draft',
  'restack' => 'moving the work onto its new base',
  'update' => 'bringing the work up to date with its target branch',
  'stack' => 'making the base',
  _ => kind,
};

/// The words a recovery stop names an uncertain step with: the step's own
/// words when this build knows its kind, else "a step", never "the worker".
String _recoveryStepWords(String kind) {
  final trimmed = kind.trim();
  if (trimmed.isEmpty) return 'a step';
  final words = stepWords(trimmed);
  return words == trimmed ? 'a step' : words;
}

/// The bridge's cause for a stop whose repository it cannot read. It is told
/// with the project's access token, not with a pull request, because the item
/// has not started.
const repositoryUnreadableCause = 'repository_unreadable';

/// The words for a stop, from its decision kind and the bridge's cause
/// (factory-legibility D2, D3).
///
/// The cause refines the kind where one kind covers more than one situation: a
/// worker that failed may have been attested stopped, had its report rejected,
/// or failed a step. Everything the table does not name is a stop this build
/// cannot explain, and keeps [failedAskTitle].
StopCopy stopCopyOf(
  String kind,
  String cause, {
  String role = '',
  String step = '',
  String agent = '',
  ({int used, int allowed})? mergeCap,
}) {
  final who = role.trim().isEmpty
      ? 'the worker'
      : roleWords(role.trim()).toLowerCase();
  switch (cause) {
    case 'publish_failed':
      return const StopCopy(publishFailedTitle, '');
    case 'report_rejected':
      return StopCopy(
        "The worker's report couldn't be read",
        '${_capitalise(who)} finished its turn, but its final report was '
            'rejected. Its work is kept in the checkout.',
      );
    case 'worker_stopped':
      return const StopCopy(
        'Ready to start again',
        'You said the previous worker stopped. Retry starts a fresh worker on '
            'the same checkout.',
      );
    case 'step_failed':
      final words = stepWords(step);
      return StopCopy(
        '${_capitalise(words)} failed',
        'The factory could not finish $words.',
      );
    case 'forge_retrying':
      return const StopCopy(
        'The forge has been unreachable for a while',
        'The factory keeps trying and carries on by itself when the forge '
            'answers.',
      );
    case 'forge_unreachable':
      return const StopCopy(
        "The forge can't be reached",
        "The factory couldn't read the pull request or its checks.",
      );
    case repositoryUnreadableCause:
      return const StopCopy(
        "The repository can't be read",
        "The project's access token may not cover it, or the target branch "
            'may not exist. Check the token in Settings › Connections. The '
            'item starts by itself once the repository can be read.',
      );
    case 'checks_blocked':
      return const StopCopy(
        "The checks can't pass as they are",
        'A required check was cancelled, skipped or timed out, or needs '
            'approval on the forge.',
      );
    case 'review_checkout_changed':
      // The review ran on an older checkout: the Factory replaces it with a
      // review of the current head, so nothing asks a person to attest a stop
      // (factory stop recovery F2, R4).
      return const StopCopy(
        'The review was on an older checkout',
        'The Factory is replacing it with a review of the current head.',
      );
    case 'outcome_unconfirmed':
      return _unconfirmedCopy(step, agent);
  }
  switch (kind) {
    case 'ci_wait':
      return const StopCopy(
        'The checks are taking a long time',
        'Required checks are still pending.',
      );
    case 'conflict':
      return const StopCopy(
        'The pull request changed outside the factory',
        'Its branch, base or head moved without the factory.',
      );
    case 'exhausted':
      return const StopCopy(
        'The repair rounds are used up',
        'Every allowed round finished without a clean review.',
      );
    case 'merge_cap':
      // The merge cap is spent: the card says how many merges main has cost
      // and how many this approval allows (design D3, D7).
      final cap = mergeCap;
      return StopCopy(
        mergeCapHeadline,
        cap == null
            ? 'This approval has used every conflict merge it allows.'
            : 'Main has cost ${cap.used} of the ${cap.allowed} conflict '
                  '${cap.allowed == 1 ? 'merge' : 'merges'} this approval '
                  'allows.',
      );
    case 'no_progress':
      return const StopCopy(
        'The last repair changed nothing',
        'The repair left the code exactly as the review saw it.',
      );
    case 'repeated_failure':
      // The body is the bridge's own reason, which names the step, how many
      // times it failed and the error itself, so nothing is re-worded here.
      return const StopCopy('Failing repeatedly', '');
    case 'stalled':
      // The body is the bridge's own reason, which says what the factory saw
      // and for how long, so nothing is re-worded here.
      return const StopCopy('Nothing is moving this item', '');
    case 'recovery':
      // A legacy recovery decision without a failure code: only a worker's turn
      // can leave a worker running; a bridge step leaves its outcome uncertain
      // and is retried when the person asks.
      return _unconfirmedCopy(step, agent);
  }
  return const StopCopy(failedAskTitle, '');
}

/// What a recovery stop whose outcome the bridge could not confirm says: it
/// names the step the effect ran, explains the safe check-again action, and
/// keeps the warning not to attest that a worker stopped unless the person knows
/// it is not running (factory stop recovery R4).
StopCopy _unconfirmedCopy(String step, String agent) {
  final uncertain = step.trim();
  // `implement`, `describe` and `review` are worker turns (factory stop
  // recovery R4); only those can leave a worker running.
  if (uncertain == 'implement' ||
      uncertain == 'describe' ||
      uncertain == 'review') {
    final name = agent.trim().isEmpty ? 'the worker' : agent.trim();
    return StopCopy(
      "The factory can't confirm whether ${_recoveryStepWords(uncertain)} finished",
      "It can't tell whether $name is still running. Check again, and say it "
          "has stopped only if you know it isn't running.",
    );
  }
  final words = _recoveryStepWords(uncertain);
  return StopCopy(
    "The factory can't tell whether $words finished",
    'No worker is involved: check again to read it, and retrying runs the '
        'step again.',
  );
}

/// What a retry continues into, as a button's note, or null when the bridge
/// named no step (factory-legibility D3).
String? nextStepNote(String next, int nextRound) => switch (next) {
  'publish' => 'Pushes the kept work, then waits for checks',
  'implement' =>
    nextRound > 0
        ? 'Starts implementation round $nextRound'
        : 'Starts another implementation round',
  'resume' => "Picks up the implementer's transcript",
  'spawn' => 'Starts a new worker',
  'seed' => 'Prepares the checkout',
  'create_pr' => 'Opens the pull request',
  'park' => 'Waits for checks',
  'review' => 'Starts the review',
  'set_ready' => 'Marks the pull request ready',
  'set_draft' => 'Returns the pull request to draft',
  'restack' => 'Moves the work onto its new base',
  'update' => 'Brings the work up to date with its target branch',
  _ => null,
};

/// The one line a command that changed nothing leaves on its card, or null
/// when the item moved (factory-legibility D5).
///
/// A reconcile that re-raises the same decision writes a new id, so the ids are
/// not compared: what the person needs to know is whether the decision they
/// answered is still the decision the item holds. A refusal is a different
/// answer and keeps the existing conflict text.
String? commandOutcomeOf(FactoryItem before, FactoryItem after) {
  final was = before.decision;
  final now = after.decision;
  if (was == null || now == null) return null;
  if (was.kind != now.kind) return null;
  if (was.reason.trim() != now.reason.trim()) return null;
  return commandChangedNothing;
}

/// What a command that left the item's decision as it was says (D5).
const commandChangedNothing =
    'Sent. Nothing changed: the factory still holds this decision.';

/// Which limit a retry extends: the repair allowance (design D1) or the
/// conflict-merge cap (design D3).
enum RetryLimit { rounds, merges }

/// What an item's rounds were spent on, in the counts the Studio's round line
/// reads (design D1, D7): the repairs of the allowance, the conflict merges of
/// the current approval, the answered questions and the resumes.
@immutable
class RoundCounts {
  const RoundCounts({
    required this.repairs,
    required this.merges,
    required this.questions,
    required this.resumes,
    required this.allowance,
  });

  /// How many of the item's rounds spend the approval's allowance: the first
  /// implementation, a failed check, review findings and a hand-back, and a
  /// round journalled before causes existed (design D1).
  final int repairs;

  /// How many conflict merges the current approval has used (design D3).
  final int merges;

  /// How many answered questions the item's rounds hold (design D2).
  final int questions;

  /// How many resumes the item's rounds hold (design D2).
  final int resumes;

  /// How many repairs the approval allows: the grants' rounds when the item
  /// records any (the initial grant is the allowance), else the approved
  /// config's allowance, as the bridge's `factoryAllowance` counts it.
  final int allowance;

  /// The one line a row and the item panel read: "Repair 2 of 5 · 3 merges ·
  /// 1 question", each part shown only when non-zero. Empty when every part
  /// is zero.
  String get line => [
    if (repairs > 0) 'Repair $repairs of $allowance',
    if (merges > 0) '$merges ${merges == 1 ? 'merge' : 'merges'}',
    if (questions > 0)
      '$questions ${questions == 1 ? 'question' : 'questions'}',
    if (resumes > 0) '$resumes ${resumes == 1 ? 'resume' : 'resumes'}',
  ].join(' · ');

  @override
  String toString() =>
      'RoundCounts(repairs: $repairs of $allowance, merges: $merges, '
      'questions: $questions, resumes: $resumes)';
}

/// Whether [causes] spend the approval's round allowance (design D1): a round
/// with a `first`, `ci`, `review` or `continuation` cause does, and a round
/// whose only causes are a `conflict`, a `question` or a `resume` does not. A
/// round with no causes was journalled before causes existed, and counts as it
/// always did.
bool roundSpendsAllowance(List<String>? causes) {
  if (causes == null || causes.isEmpty) return true;
  for (final cause in causes) {
    if (cause == 'first' ||
        cause == 'ci' ||
        cause == 'review' ||
        cause == 'continuation') {
      return true;
    }
  }
  return false;
}

/// The repair rounds [item]'s approval allows, as the bridge's `factoryAllowance`
/// counts it: its grants' rounds when it records any, else the approved
/// config's allowance.
int roundAllowanceOf(FactoryItem item) {
  var granted = 0;
  for (final grant in item.grants) {
    granted += grant.additionalRounds;
  }
  if (granted > 0) return granted;
  final approval = item.approvals.isEmpty ? null : item.approvals.last;
  return (approval?.config ?? item.draft.config).maxRounds;
}

/// The counts of [item]'s rounds by what each was for (design D7), or null
/// when the item's rounds record no causes: an item from an older daemon,
/// which reads as it always did.
///
/// A summary carries the counts the bridge derived, because its rounds list
/// holds the latest round alone and cannot say what the allowance bore. A
/// whole item is counted here from every round's causes, as the bridge counts
/// them: repairs that spend the allowance, the current approval's conflict
/// merges (design D3), the answered questions and the resumes.
RoundCounts? roundCountsOf(FactoryItem item) {
  final allowance = roundAllowanceOf(item);
  final summary = item.roundCauses;
  if (summary != null) {
    final counts = RoundCounts(
      repairs: summary.repairs ?? 0,
      merges: summary.merges ?? 0,
      questions: summary.questions ?? 0,
      resumes: summary.resumes ?? 0,
      allowance: allowance,
    );
    return counts.line.isEmpty ? null : counts;
  }
  final approval = item.approvals.isEmpty ? null : item.approvals.last;
  final revision = approval?.revision;
  var repairs = 0;
  var merges = 0;
  var questions = 0;
  var resumes = 0;
  var caused = false;
  for (final round in item.rounds) {
    final causes = round.causes;
    if (causes != null && causes.isNotEmpty) caused = true;
    if (roundSpendsAllowance(causes)) repairs++;
    if (causes == null) continue;
    if (causes.contains('conflict') &&
        (revision == null || round.approvalRevision == revision)) {
      merges++;
    }
    if (causes.contains('question')) questions++;
    if (causes.contains('resume')) resumes++;
  }
  if (!caused) return null;
  final counts = RoundCounts(
    repairs: repairs,
    merges: merges,
    questions: questions,
    resumes: resumes,
    allowance: allowance,
  );
  return counts.line.isEmpty ? null : counts;
}

/// The one line a row and the item panel read for [item]'s rounds, or null
/// when the item's rounds record no causes — an item from an older daemon,
/// which reads as it always did.
String? roundLineOf(FactoryItem item) => roundCountsOf(item)?.line;

/// How many conflict merges main has cost [item]'s current approval, and how
/// many it allows (design D3): the used merges and the cap, the approval's
/// configured maximum plus every merge grant, six when it states none.
({int used, int allowed}) mergeCostOf(FactoryItem item) {
  final approval = item.approvals.isEmpty ? null : item.approvals.last;
  final config = approval?.config ?? item.draft.config;
  var allowed = config.maxMerges ?? 0;
  if (allowed <= 0) allowed = defaultMergeCap;
  for (final grant in item.grants) {
    allowed += grant.additionalMerges ?? 0;
  }
  final revision = approval?.revision;
  var used = 0;
  for (final round in item.rounds) {
    if (revision != null && round.approvalRevision != revision) continue;
    final causes = round.causes;
    if (causes != null && causes.contains('conflict')) used++;
  }
  return (used: used, allowed: allowed);
}

/// How many conflict merges an approval allows when its factory sets no cap of
/// its own (design D3), as the bridge's `factoryDefaultMaxMerges` states it.
const defaultMergeCap = 6;

/// One round as the item panel's round list names it (design D7): its number
/// and what it was for, in the words design D1's vocabulary gives.
@immutable
class WorkItemRound {
  const WorkItemRound({required this.number, required this.causes});

  final int number;

  /// The round's causes in words: "initial implementation", "repair after CI
  /// failure", "repair after review", "continuation", "merge with main",
  /// "answered question" or "resumed".
  /// Empty for a round journalled before causes existed.
  final List<String> causes;

  /// The causes as one line, " · " between them, or "No cause recorded" for
  /// a round journalled before causes existed.
  String get causesWords =>
      causes.isEmpty ? noRoundCauseWords : causes.join(' · ');
}

/// What a round's list says for a round journalled before causes existed.
const noRoundCauseWords = 'No cause recorded';

/// What design D1's vocabulary says for one cause of a round, or the cause
/// itself for a name this build does not know, so a cause from a newer bridge
/// is never hidden.
String roundCauseWords(String cause) => switch (cause) {
  'first' => 'initial implementation',
  'ci' => 'repair after CI failure',
  'review' => 'repair after review',
  'continuation' => 'continuation',
  'conflict' => 'merge with main',
  'question' => 'answered question',
  'resume' => 'resumed',
  _ => cause,
};

/// [words] with its first letter capitalised, for the start of a sentence.
String _capitalise(String words) =>
    words.isEmpty ? words : '${words[0].toUpperCase()}${words.substring(1)}';

/// The answer an ownership conflict offers beside its retry: the head the pull
/// request stands on now is the item's own work, rebased by hand
/// (web/bridge/factory_adopt_head.go).
const adoptHeadLabel = 'Adopt the pull request’s head';

/// The badge a blocker card and its Floor row show while a stopped item holds
/// queued work: "Blocking 1 queued item", "Blocking N queued items"
/// (blast radius design D2). Empty when the item blocks none.
String blockingQueuedWords(int count) {
  if (count <= 0) return '';
  return count == 1 ? 'Blocking 1 queued item' : 'Blocking $count queued items';
}

/// The deliberate soft-start override's action label and note (blast radius
/// design D3): a queued item starts on its blocking need's current published
/// pull request head without dropping the need edge, and its ready gate still
/// waits for the need.
const softStartLabel = 'Start on current head';
const softStartNote =
    'Starts on the blocking need’s current head; a later restack may still be needed.';
const softStartTip =
    'Start on the blocking need’s current head without dropping the need; a later restack may still be needed.';

/// The answers a delivery decision offers, in the order its card draws them
/// (web/bridge/factory_controller.go): the run ends here, having changed
/// nothing on the forge; the work goes on in a new pull request; or a new
/// item starts from this one's work and this one ends. The last two take the
/// person's brief for the round or the new item.
const finishHereLabel = 'Finish here';
const newPullRequestLabel = 'Keep going in a new pull request';
const handOverLabel = 'Hand over to a new item';

/// The wire value one of those labels is sent as, as `delivery.choice`
/// (`FactoryDeliveryChoice`), or null for a label that is none of them.
String? deliveryChoiceOf(String label) => switch (label) {
  finishHereLabel => 'finish',
  newPullRequestLabel => 'new_pr',
  handOverLabel => 'hand_over',
  _ => null,
};

/// The stop card's actions from the bridge's admitted kinds, or null when the
/// status carries none and the local choice applies.
///
/// The bridge decides which run controls an item admits (factory-manager
/// design D4), so the card offers exactly those, in the order it served them:
/// a button the card drew and the item no longer takes is a button the
/// controller refuses. Each kind keeps the label the Studio drew for it when it
/// chose the list itself, so what a person reads does not change with who
/// picked it, and an older bridge that serves no list keeps that local choice.
///
/// The kinds that are not run controls — approve, answer, accept and discard —
/// are not a stop card's: each keeps its own card and its own tool, so they are
/// dropped here rather than drawn as a button nothing would answer.
List<AskAction>? askActionsFromServed(
  FactoryDecision decision,
  List<String> actions,
  String? note,
) {
  if (actions.isEmpty) return null;
  final kinds = _cardKinds(decision);
  var served = actions.where(kinds.contains).toList();
  // While a worker's runtime is live the bridge serves `stop_worker` in place
  // of the attestation it refuses for that item. The two answer the same
  // decision, so the card draws one of them and never both
  // (web/bridge/factory_stop_worker.go).
  if (served.contains('stop_worker')) {
    served = served.where((kind) => kind != 'recover').toList();
  }
  if (served.isEmpty) return null;
  // The card's one primary is the first kind the bridge offers. An adoption is
  // never it: the bridge refuses one unless the decision, the pull request and
  // the head all still agree, which the person reads before deciding
  // (web/bridge/factory_adopt_head.go).
  final primary = served.firstWhere(
    (kind) => kind != 'adopt_head',
    orElse: () => '',
  );
  final card = <AskAction>[];
  for (final kind in served) {
    final first = kind == primary;
    switch (kind) {
      case 'retry':
        card.add(
          AskAction(
            // A check wait is kept waiting rather than retried: the item is
            // where it should be, only slower than expected (legibility D3).
            decision.kind == 'ci_wait' ? keepWaitingLabel : retryLabel,
            primary: first,
            note: note,
          ),
        );
        // The form is offered beside a retry wherever the Studio offered it —
        // every stop but the ones whose second action is something else.
        if (_retryOffersForm(decision.kind)) {
          card.add(const AskAction(changeRetryLabel));
        }
      case 'reconcile':
        // One command, one name: the bridge serves a reconciliation for any
        // item holding a decision and words it "Check again on", so the card
        // says that too rather than reading the kind for a second word.
        card.add(AskAction(checkAgainLabel, primary: first));
      case 'drop_need':
        card.add(AskAction(dropNeedLabel, primary: first));
      case 'stop':
        card.add(AskAction(stopLabel, primary: first));
      case 'resume':
        card.add(AskAction(resumeLabel, primary: first));
      case 'close':
        card.add(AskAction(closeLabel, primary: first));
      case 'adopt_head':
        card.add(AskAction(adoptHeadLabel, primary: first));
      case 'recover':
        card.add(AskAction(workerStoppedLabel, primary: first));
      case 'stop_worker':
        card.add(AskAction(stopWorkerLabel, primary: first));
      case 'delivery_choice':
        // One served kind, three answers: finish here, which changes nothing
        // on the forge and ends the run; keep going in a new pull request; or
        // hand over to a new item (web/bridge/factory_controller.go).
        card.add(AskAction(finishHereLabel, primary: first));
        card.add(const AskAction(newPullRequestLabel));
        card.add(const AskAction(handOverLabel));
    }
  }
  // A list of kinds this card cannot draw is no list at all: the local choice
  // is better than a card with nothing to press.
  return card.isEmpty ? null : List.unmodifiable(card);
}

/// The kinds one stop card draws: a recovery card its recovery answers, a
/// delivery card its delivery answers, and every other card the run controls
/// that settle a stop.
///
/// The bridge admits more than a card offers — a recovery decision admits a
/// retry and a stop, which that card has never drawn — so its served list says
/// which of the card's kinds are admitted now, not which of the bridge's kinds
/// the card should grow.
Set<String> _cardKinds(FactoryDecision decision) => switch (decision.kind) {
  'recovery' => const {'reconcile', 'recover', 'stop_worker'},
  'delivery_decision' => const {'delivery_choice'},
  // A stalled item is checked again to let the scheduler look for its next
  // step, and retried or paused like any other stop (factory-stalled-items R5).
  'stalled' => const {
    'retry',
    'stop',
    'resume',
    'close',
    'drop_need',
    'adopt_head',
    'reconcile',
  },
  _ => const {'retry', 'stop', 'resume', 'close', 'drop_need', 'adopt_head'},
};

/// Whether a retry's rounds and profile are worth a form: every stop but the
/// two whose card offers a different second action — a check wait and an
/// ownership conflict.
bool _retryOffersForm(String kind) => switch (kind) {
  'ci_wait' || 'conflict' => false,
  _ => true,
};

/// The completion ask's title when nothing stands between the person and
/// finishing: no need to merge first, no merge in flight and none failed.
const readyAskTitle = 'The work is ready to finish';

/// What the item waits on a person for, as the asks its thread pins at the
/// top (F6 decision 5): a draft awaiting approval, a decision, a recovery, a
/// completion assessment. At most one of each, and none for an item that is
/// simply working.
List<Ask> asksOf(
  String host,
  FactoryItem item, {
  List<FactoryItem> items = const [],
  bool held = false,
  FactoryItemStatus? status,
  DateTime? now,
  MergePhase? merge,
  FactoryItemStatus? Function(String itemID)? statusOf,
}) {
  final asks = <Ask>[];
  final thread = threadOfItem(host, item, held: held);
  final since = lastActiveOfItem(item);
  final created = DateTime.tryParse(item.createdAt) ?? since;

  // A plan change waiting for the person is their next move: it comes before
  // the item's other asks, because the change decides what the work is
  // (revision visibility D1).
  final pending = status?.pendingRevision;
  if (pending != null) {
    asks.add(
      _planChangeAsk(host, item, thread, pending, since, now ?? DateTime.now()),
    );
  }

  if (item.state == 'draft') {
    asks.add(
      Ask(
        host: host,
        id: '${item.id}:approval',
        kind: AskKind.approvalDraft,
        thread: thread,
        title: 'Approve the plan',
        body: planSummary(item.draft.plan),
        actions: const [AskAction('Review', primary: true)],
        since: created,
        source: AskSource.factory,
        project: item.projectRoot,
        scope: AskScope.projectWide,
      ),
    );
  }

  // A paused item has nothing to answer: the bridge clears the decision when
  // it stops, and admits Resume and Close on the stopped item alone
  // (factory pause and close D1, D3). The card offers exactly those two, in
  // the order the bridge served them, with Resume never Close as the primary:
  // a close cannot be undone.
  // A held item's cards show the decisions it holds, each refused in words to
  // whoever may not take it; the bridge's served list is what *anyone else* may
  // do, so the owner's list is read beside it.
  final owned = item.hold != null;
  final offered = <String>{
    ...?status?.actions,
    if (owned) ...?status?.ownerActions,
  };
  if (item.state == 'stopped') {
    final served = [
      for (final action in offered)
        if (action == 'resume' || action == 'close') action,
    ];
    if (served.isNotEmpty) {
      asks.add(
        Ask(
          host: host,
          id: '${item.id}:paused',
          kind: AskKind.recovery,
          thread: thread,
          title: pausedAskTitle,
          body: pausedAskBody,
          actions: [
            for (final kind in served)
              AskAction(
                kind == 'resume' ? resumeLabel : closeLabel,
                primary: kind == served.first,
              ),
          ],
          since: since,
          source: AskSource.factory,
          project: item.projectRoot,
          scope: AskScope.projectWide,
        ),
      );
    }
  }

  // The bridge answers a decision only when its kind is exactly a question
  // (`web/bridge/factory_controller.go`). Every other kind says what the work
  // waits for, and offers the one command that kind can take: a retry for a
  // failure, a reconciliation for an outcome nobody knows, and a delivery
  // choice for a run whose delivery pull request merged (factory decision 7).
  final decision = waitsForChecksItself(item) ? null : item.decision;
  if (decision != null && decision.kind == 'question') {
    asks.add(_questionAsk(host, item, thread, decision, since));
  } else if (decision != null && decision.kind == 'finding_dispute') {
    asks.add(_findingDisputeAsk(host, item, thread, decision, since));
  } else if (decision != null && decision.kind == 'checks_cannot_report') {
    asks.add(_checksCannotReportAsk(host, item, thread, decision, since));
  } else if (decision != null && isNeedDecision(decision.kind)) {
    // A need that failed, a base the needs no longer share, or a pull request
    // the forge cannot move: each is answered by dropping the need the item
    // can no longer wait for, or by stopping the item. The body is the
    // bridge's own sentence, which names the need and says what the two
    // choices are, so nothing is re-worded here.
    final reason = localTimesIn(decision.reason.trim());
    asks.add(
      Ask(
        host: host,
        id: '${item.id}:need',
        kind: AskKind.recovery,
        thread: thread,
        title: switch (decision.kind) {
          'need_failed' => needFailedAskTitle,
          'need_conflict' => needConflictAskTitle,
          _ => retargetAskTitle,
        },
        body: reason,
        actions: const [
          AskAction(dropNeedLabel, primary: true),
          AskAction(stopLabel),
        ],
        since: DateTime.tryParse(decision.createdAt) ?? since,
        source: AskSource.factory,
        project: item.projectRoot,
        scope: AskScope.projectWide,
      ),
    );
  } else if (decision != null && item.state != 'stopping') {
    final stopped = workerIDOf(item);
    final reason = localTimesIn(decision.reason.trim());
    // The bridge's cause refines the kind where one kind covers more than one
    // situation, and the last effect names the step a failure was in
    // (factory-legibility D2, D3). Without a status the kind alone is read, so
    // a bridge that serves no statuses keeps a card that still explains.
    final effect = item.effects.isEmpty ? null : item.effects.last;
    final relevantEffect = item.effects.reversed
        .where(
          (e) => e.kind != 'park' || (e.outcome?.error.isNotEmpty ?? false),
        )
        .firstOrNull;
    final publishHeld =
        status?.cause == 'publish_failed' ||
        (decision.kind == 'recovery' &&
            relevantEffect?.kind == 'publish' &&
            (relevantEffect?.status == 'uncertain' ||
                relevantEffect?.status == 'dispatched'));
    final copy = stopCopyOf(
      decision.kind,
      publishHeld ? 'publish_failed' : status?.cause ?? '',
      role: effect?.workerRole ?? '',
      step: effect?.kind ?? '',
      agent: stopped,
      mergeCap: decision.kind == 'merge_cap' ? mergeCostOf(item) : null,
    );
    final servedActions = [
      for (final action
          in owned ? const <String>[] : status?.actions ?? const <String>[])
        if (!publishHeld || (action != 'recover' && action != 'stop_worker'))
          action,
    ];
    final note = nextStepNote(status?.next ?? '', status?.nextRound ?? 0);
    asks.add(
      Ask(
        host: host,
        id: '${item.id}:recovery',
        kind: AskKind.recovery,
        thread: thread,
        // A conflict the person must resolve is said as a conflict whichever
        // step stopped on it: a ready item's pull request, or rounds used up
        // while the conflict is still there. Every other stop is worded from
        // the bridge's cause and the decision's kind (D3).
        title: switch (decision.kind) {
          'delivery_decision' => deliveryAskTitle,
          'restack_conflict' => conflictAskTitle,
          'exhausted'
              when conflictOfItem(item)?.state == ConflictState.needsYou =>
            conflictAskTitle,
          _ => copy.title,
        },
        // A delivery choice is the bridge's own sentence alone — what merged,
        // and that the run waits for the person — now that the Studio can
        // answer it; every other stop explains itself and then quotes the
        // bridge.
        body: decision.kind == 'delivery_decision'
            ? reason
            : [
                if (copy.explanation.isNotEmpty) copy.explanation,
                if (reason.isNotEmpty)
                  copy.explanation.isEmpty
                      ? reason
                      : 'The factory said: $reason',
              ].join('\n\n'),
        // A legacy bridge can offer worker actions for a publication hold.
        // The publication evidence only calls for rechecking Git.
        actions:
            askActionsFromServed(decision, servedActions, note) ??
            switch (decision.kind) {
              // The outcome is not known, so the person either reads it again
              // or attests the worker stopped and the next attempt may start.
              //
              // While a worker's runtime is still live the attestation is
              // refused, so the card offers the one the bridge admits instead:
              // the factory stops the runtime and then records it
              // (stop_worker). Either way the two are never offered together.
              'recovery' => [
                const AskAction(checkAgainLabel, primary: true),
                if (!publishHeld && stopped.isNotEmpty)
                  if (offersStopWorker(status))
                    const AskAction(stopWorkerLabel)
                  else
                    const AskAction(workerStoppedLabel),
              ],
              // The completion merged the delivery pull request, and the
              // person says what the continued run does next (web/bridge/
              // factory_controller.go): finish here, which changes nothing on
              // the forge and ends the run; keep going in a new pull request;
              // or hand over to a new item. The last two take an optional
              // brief.
              'delivery_decision' => const [
                AskAction(finishHereLabel, primary: true),
                AskAction(newPullRequestLabel),
                AskAction(handOverLabel),
              ],
              // Checks still running are waited on, not retried: the item is
              // where it should be, only slower than expected (D3).
              'ci_wait' => [
                AskAction(keepWaitingLabel, primary: true, note: note),
              ],
              // An ownership conflict — the pull request's head is not the
              // one the journal recorded, because it was rebased by hand — is
              // retried, or answered by adopting the head the forge reports as
              // the item's own work. The adoption is never the card's one
              // primary: the bridge refuses it unless the decision, the pull
              // request and the head all still agree, which the person reads
              // before deciding (web/bridge/factory_adopt_head.go).
              'conflict' => [
                AskAction(retryLabel, primary: true, note: note),
                if (item.pRs.isNotEmpty) const AskAction(adoptHeadLabel),
              ],
              // A stop at the merge cap grants merges, not rounds: the retry
              // opens the form that adds merges, and the second action opens
              // it without the retry (design D3, D7).
              'merge_cap' => [
                AskAction(retryLabel, primary: true, note: note),
                const AskAction(changeMergeRetryLabel),
              ],
              // Every other stop is one click: the retry sends no form, and
              // the second action opens the rounds and profile for the rare
              // case (D4).
              _ => [
                AskAction(retryLabel, primary: true, note: note),
                const AskAction(changeRetryLabel),
              ],
            },
        since: DateTime.tryParse(decision.createdAt) ?? since,
        source: AskSource.factory,
        project: item.projectRoot,
        scope: AskScope.projectWide,
      ),
    );
  }

  if (item.state == 'needs_input' &&
      decision == null &&
      !waitsForChecksItself(item)) {
    asks.add(
      Ask(
        host: host,
        id: '${item.id}:recovery',
        kind: AskKind.recovery,
        thread: thread,
        title: 'The work needs a recovery',
        body: recoveryDetail(item),
        actions: const [
          // Continuing reconciles, which is the only command this state can
          // take: it wakes the scheduler and records a decision when the
          // observation leaves one open. A "start fresh" context choice is
          // not offered, because no command carries one (factory decision 7).
          AskAction(continueLabel, primary: true),
        ],
        since: since,
        source: AskSource.factory,
        project: item.projectRoot,
        scope: AskScope.projectWide,
      ),
    );
  }

  final completion = item.completion;
  final open = (completion?.status ?? '') != 'complete';
  if (item.state == 'ready' && open) {
    // A merge asked for has nothing left to press, whether or not the item
    // says so yet.
    final merging = mergePhaseOf(item, known: merge);
    // What the merge waits for, in the bridge's own rule: a pull request based
    // on a need's branch merges into that branch, so that need's merge comes
    // first (factoryMergeOrderRefusal, web/bridge/factory_completion_batch.go).
    final order = mergeOrderOf(item, items: items);
    final waiting = order.first;
    // The other way round: what this item's own merge unblocks.
    final dependents = dependentsOf(item, items: items);
    // A ready stack of two or more items merges with one press (spec M1–M3):
    // the item built on others gets *Merge stack (N)* in place of the merge
    // that cannot be pressed, and the item at the bottom keeps its own merge
    // first with *Merge stack (N)* beside it.
    final stack = readyStackOf(
      item,
      items: items,
      ready: (each) => each.id == item.id
          ? isListedReady(item, status)
          : isListedReady(each, statusOf?.call(each.id)),
    );
    final progress = stackProgressOf(
      item,
      items: items,
      status: statusOf ?? (id) => id == item.id ? status : null,
    );
    final stackRunning = progress?.state == StackProgressState.running;
    final stackCount = stack.length;
    final bottomOfStack = stack.isNotEmpty && stack.first.id == item.id;
    final stackLabel = 'Merge stack ($stackCount)';
    final stackFinish =
        order.blocked &&
        stackCount >= 2 &&
        !bottomOfStack &&
        merging == null &&
        !stackRunning;
    asks.add(
      Ask(
        host: host,
        id: '${item.id}:completion',
        kind: AskKind.completion,
        thread: thread,
        title: stackFinish
            ? stackReadyTitle(order)
            : order.blocked
            ? 'The work is ready and merges after ${order.names}'
            : order.retargeting
            ? 'The pull request is moving onto ${order.targetBranch}'
            : merging == MergePhase.waiting
            ? mergeWaitingWords
            : merging != null
            ? mergeActiveAskTitle
            : stoppedMergeOf(item) == null
            ? readyAskTitle
            : mergeFailedAskTitle,
        body: stackFinish
            ? stackReadyBody(order)
            : [
                completionDetail(item),
                if (order.mergeNote != null) order.mergeNote!,
                if (dependents.isNotEmpty) dependentsNote(dependents),
              ].join('\n'),
        actions: merging != null || stackRunning
            ? const []
            : stackCount >= 2
            ? [
                // The item at the bottom keeps its own merge first and gets
                // *Merge stack* second; an item built on others gets *Merge
                // stack* as its one primary, in place of the merge that cannot
                // be pressed and the button that opens the need (M11, M12).
                if (bottomOfStack) ...[
                  const AskAction('Merge and complete', primary: true),
                  AskAction(stackLabel),
                  const AskAction(completeLabel),
                  const AskAction('Reopen', kind: AskActionKind.reply),
                ] else ...[
                  AskAction(stackLabel, primary: true),
                  const AskAction(completeLabel),
                  const AskAction('Reopen', kind: AskActionKind.reply),
                ],
              ]
            : [
                // The merge that comes first is one action away, and it is the
                // card's one primary: completing without merging would leave the
                // work unlanded, so completion no longer leads (factory reliability
                // 10). The action names the item it opens, so a list that draws it
                // (the Inbox) opens that item rather than the ask's own.
                if (waiting != null)
                  AskAction(
                    openNeedLabel(waiting),
                    primary: true,
                    kind: AskActionKind.open,
                    opens: waiting.id,
                    note: 'Opens the work item whose merge comes first',
                  ),
                AskAction(completeLabel, primary: waiting == null),
                AskAction('Merge and complete', note: order.mergeNote),
                AskAction('Reopen', kind: AskActionKind.reply),
              ],
        since: since,
        source: AskSource.factory,
        project: item.projectRoot,
        scope: AskScope.projectWide,
      ),
    );
  }
  return List.unmodifiable(asks);
}

/// Whether [ask] is the finish of an item built on others that are all ready:
/// its card is short and keeps its own buttons (IW3).
bool isStackFinish(Ask ask) {
  if (ask.kind != AskKind.completion || ask.actions.isEmpty) return false;
  final first = ask.actions.first;
  return first.primary && first.label.startsWith('Merge stack (');
}

/// The explain the decision ask [askID] is drawn from, or null when the ask
/// is not a stop's decision or the bridge served none (factory decision
/// cards R1).
///
/// The decision's own asks are the ones the item builds for it: the recovery
/// card every stop decision raises, and the need card a need decision raises.
/// A question, a disputed finding and a delivery choice keep their own
/// cards, which carry the choices the worker offered and the person answers;
/// a check wait is the legacy wait that is kept waiting by itself.
FactoryExplain? stopExplainOf(WorkItemView item, String askID) {
  final explain = item.explain;
  if (explain == null) return null;
  final kind = item.decisionKind;
  if (kind.isEmpty || kind == 'delivery_decision' || kind == 'ci_wait') {
    return null;
  }
  if (askID != '${item.id}:recovery' && askID != '${item.id}:need') {
    return null;
  }
  return explain;
}

/// What the stop's card says under its sentence (factory decision cards
/// R1, R3): the wait when the factory settles the stop itself, else the
/// tried list under its heading. Empty when the factory already tried
/// nothing the card can say.
String stopExplainBody(FactoryExplain explain) {
  final waiting = (explain.waiting ?? '').trim();
  if (waiting.isNotEmpty) return waiting;
  final tried = explain.tried ?? const <String>[];
  if (tried.isEmpty) return '';
  return 'Already tried:\n${tried.map((each) => '• $each').join('\n')}';
}

/// The commands the stop's card offers, from the explain (factory decision
/// cards R3): the recommended action first as the primary one, then the
/// alternatives, each with its consequence as the action's tooltip.
///
/// A stop the factory settles by itself has no primary action: its only
/// action is Stop, because nothing the person presses moves the wait on
/// (design R4).
List<AskAction> stopExplainActions(FactoryExplain explain) {
  if ((explain.waiting ?? '').trim().isNotEmpty) {
    return const [AskAction(stopLabel, actionKind: 'stop')];
  }
  final actions = <AskAction>[];
  final recommend = explain.recommend;
  if (recommend != null) {
    actions.add(
      AskAction(
        recommend.label,
        primary: true,
        note: stopExplainConsequence(recommend.consequence, recommend.label),
        actionKind: recommend.kind,
      ),
    );
  }
  for (final alternative
      in explain.alternatives ?? const <FactoryExplainAction>[]) {
    actions.add(
      AskAction(
        alternative.label,
        note: stopExplainConsequence(
          alternative.consequence,
          alternative.label,
        ),
        actionKind: alternative.kind,
      ),
    );
  }
  return actions;
}

/// What one action of a stop does, in one line: its consequence, or its own
/// label when the bridge served no words for it.
String stopExplainConsequence(String consequence, String label) {
  final words = consequence.trim();
  return words.isEmpty ? label : words;
}

/// The reason a retry of the stop is pre-filled with: the recommendation's
/// own brief when the factory recommends a retry, else empty (factory
/// decision cards R1).
String stopExplainRetryReason(FactoryExplain explain) {
  final recommend = explain.recommend;
  if (recommend == null || recommend.kind != 'retry') return '';
  return (recommend.reason ?? '').trim();
}

/// The plan change waiting for the person (revision visibility D1): who
/// proposed it and when, how the assessment ended, and the one action that
/// opens the item's Plan change card.
///
/// A host with no planner assesses nothing, and the body says "not assessed"
/// rather than leaving the person wondering whether a judgement is still on its
/// way: the proposal is already the person's to decide.
Ask _planChangeAsk(
  String host,
  FactoryItem item,
  ThreadRef thread,
  FactoryPendingPlanChange pending,
  DateTime since,
  DateTime now,
) {
  final created = DateTime.tryParse(pending.createdAt) ?? since;
  final who = (pending.createdBy ?? '').trim();
  final age = relativeAge(created, now);
  return Ask(
    host: host,
    id: '${item.id}:planChange',
    kind: AskKind.planChange,
    thread: thread,
    title: 'Plan change proposed',
    body: [
      'Proposed by ${who.isEmpty ? 'someone' : who}',
      if (age == 'now') 'just now' else '$age ago',
      planChangeAssessmentWords(pending.assessmentState),
    ].join(' · '),
    actions: const [
      AskAction('Review change', primary: true, kind: AskActionKind.open),
    ],
    since: created,
    source: AskSource.factory,
    project: item.projectRoot,
    scope: AskScope.projectWide,
  );
}

/// How a plan change's assessment ended, in words (revision visibility D1):
/// a host with no planner assesses nothing, which reads as "not assessed"
/// rather than as a judgement nobody made (revision visibility D3).
String planChangeAssessmentWords(String? state) => switch (state) {
  'assessed' => 'assessed',
  'failed' => 'assessment failed',
  _ => 'not assessed',
};

/// The ask a worker's question builds, with the choices it offered drawn as
/// the fleet's questions are drawn (factory-question-choices C6).
///
/// The worker's choices become one option action each, in its own order, and
/// the free reply follows them. The options are equals — none is drawn primary
/// — and a recommended one says so in words, never in colour alone, so the
/// choice and the reply are read the same way whichever is preferred. A
/// question journalled with no choices keeps exactly the one primary `Answer`
/// it had before choices existed, and every choice that carries a detail has
/// its own line under the reason, where the person compares them.
Ask _questionAsk(
  String host,
  FactoryItem item,
  ThreadRef thread,
  FactoryDecision decision,
  DateTime since,
) {
  final choices = decision.choices ?? const <FactoryChoice>[];
  final reason = localTimesIn(decision.reason.trim());
  return Ask(
    host: host,
    id: '${item.id}:decision',
    kind: AskKind.decision,
    thread: thread,
    title: decision.question.trim().isEmpty
        ? 'The worker needs a decision'
        : decision.question.trim(),
    body: [
      if (reason.isNotEmpty) reason,
      for (final choice in choices)
        if ((choice.detail ?? '').trim().isNotEmpty)
          '${choice.label}: ${choice.detail!.trim()}',
    ].join('\n'),
    actions: [
      for (final choice in choices)
        AskAction(
          choice.recommended == true
              ? '${choice.label}$recommendedSuffix'
              : choice.label,
        ),
      // A choice is answered by its own button, so the reply is the card's
      // primary only when there is nothing else to press.
      AskAction('Answer', primary: choices.isEmpty, kind: AskActionKind.reply),
    ],
    since: DateTime.tryParse(decision.createdAt) ?? since,
    source: AskSource.factory,
    project: item.projectRoot,
    scope: AskScope.projectWide,
  );
}

/// The ask a disputed finding builds (factory finding dialogue D3): the finding
/// title is the reason's clause before the bridge's colon, and the body is the
/// two sides both gave. The three choice labels are the card's actions, with
/// the reviewer's side primary and first.
Ask _findingDisputeAsk(
  String host,
  FactoryItem item,
  ThreadRef thread,
  FactoryDecision decision,
  DateTime since,
) {
  final reason = decision.reason.trim();
  final cut = reason.indexOf(':');
  final title = localTimesIn(
    (cut < 0 ? reason : reason.substring(0, cut)).trim(),
  );
  final body = cut < 0 ? '' : localTimesIn(reason.substring(cut + 1).trim());
  var labels = [
    for (final choice in decision.choices ?? const <FactoryChoice>[])
      choice.label.trim(),
  ];
  if (labels.isEmpty) {
    labels = const [
      'Side with the implementer',
      'Side with the reviewer',
      'Stop',
    ];
  }
  const reviewer = 'Side with the reviewer';
  final ordered = [
    if (labels.contains(reviewer)) reviewer,
    for (final label in labels)
      if (label != reviewer && label.isNotEmpty) label,
  ];
  return Ask(
    host: host,
    id: '${item.id}:decision',
    kind: AskKind.decision,
    thread: thread,
    title: title.isEmpty ? 'A finding is disputed' : title,
    body: body,
    actions: [
      for (final label in ordered) AskAction(label, primary: label == reviewer),
    ],
    since: DateTime.tryParse(decision.createdAt) ?? since,
    source: AskSource.factory,
    project: item.projectRoot,
    scope: AskScope.projectWide,
  );
}

/// The ask a checks_cannot_report decision builds: the plan requires checks its
/// forge can never report, so the person chooses to go on without them (the
/// recommended first choice) or stop. The body is the bridge's own reason and
/// the two actions are its own labels; nothing is typed.
Ask _checksCannotReportAsk(
  String host,
  FactoryItem item,
  ThreadRef thread,
  FactoryDecision decision,
  DateTime since,
) {
  var labels = [
    for (final choice in decision.choices ?? const <FactoryChoice>[])
      choice.label.trim(),
  ].where((label) => label.isNotEmpty).toList();
  if (labels.isEmpty) {
    labels = const ['Go on without these checks', 'Stop'];
  }
  return Ask(
    host: host,
    id: '${item.id}:decision',
    kind: AskKind.decision,
    thread: thread,
    title: 'These checks can never arrive',
    body: localTimesIn(decision.reason.trim()),
    actions: [
      for (var n = 0; n < labels.length; n++)
        AskAction(labels[n], primary: n == 0),
    ],
    since: DateTime.tryParse(decision.createdAt) ?? since,
    source: AskSource.factory,
    project: item.projectRoot,
    scope: AskScope.projectWide,
  );
}

/// The labels of a question's choices, in the worker's order, and empty for a
/// decision that is not a question (factory-question-choices C6).
///
/// The ask's option actions are drawn from the same list in the same order, so
/// the screen matches an option back to its choice by position rather than by
/// reading the " (recommended)" suffix off the label it drew.
List<String> questionChoicesOf(FactoryItem item) {
  if (item.decision?.kind != 'question') return const [];
  return List.unmodifiable([
    for (final choice in item.decision?.choices ?? const <FactoryChoice>[])
      choice.label,
  ]);
}

/// The plan in one line: how many tasks it holds, and its first line of prose.
///
/// A plan is summarised by its task count so the scale is visible before it is
/// read (web/ui/src/lib/pending.ts).
String planSummary(String plan) {
  final text = plan.trim();
  if (text.isEmpty) return 'No plan text';
  final tasks = RegExp(
    r'^#{2,3} Task \d+',
    multiLine: true,
  ).allMatches(text).length;
  final first = [
    for (final line in text.split('\n'))
      if (line.trim().isNotEmpty && !line.trim().startsWith('#')) line.trim(),
  ].firstOrNull;
  final count = tasks == 0 ? 'plan' : '$tasks ${tasks == 1 ? 'task' : 'tasks'}';
  return first == null ? count : '$count · $first';
}

/// Why the item needs a recovery: the last round's finding, in its own words.
String recoveryDetail(FactoryItem item) {
  final round = item.rounds.lastOrNull;
  final review = round?.review;
  final summary = review?.summary.trim() ?? '';
  if (summary.isNotEmpty) return summary;
  final reason = review?.reason.trim() ?? '';
  if (reason.isNotEmpty) return reason;
  final attempts = item.rounds.length;
  return attempts == 0
      ? 'The work stalled before its first round finished.'
      : '$attempts ${attempts == 1 ? 'round' : 'rounds'} so far.';
}

/// The completion assessment in one line: what was judged, and against what.
String completionDetail(FactoryItem item) {
  final active = activeMergeOf(item);
  if (active != null) return active.words;
  // A merge that did not go through comes first: it is what the person pressed,
  // and nothing else on the card says it did not land.
  final stopped = stoppedMergeOf(item);
  if (stopped != null) return stopped.words;
  final assessment = item.completion?.assessment;
  final summary = assessment?.summary?.trim() ?? '';
  if (summary.isNotEmpty) return summary;
  final prs = item.pRs.length;
  final checks = item.rounds.lastOrNull?.ci?.checks.length ?? 0;
  return [
    if (prs > 0) '$prs ${prs == 1 ? 'pull request' : 'pull requests'}',
    if (checks > 0) '$checks ${checks == 1 ? 'check' : 'checks'}',
  ].join(' · ');
}

/// What a work item can confirm about one worker's session (F6 decision 6).
///
/// A parked worker is not running; a worker whose effect this build cannot
/// read is unknown, never running. `prepared` and `uncertain` are not proof
/// that a worker is working.
enum WorkerState { working, finished, failed, parked, unknown }

/// The effect kinds that drive a worker's own turn: the newest of them decides
/// what the worker is doing.
const _workerStepKinds = {'implement', 'review', 'resume'};

/// The state [worker]'s own record supports, from the item's effects.
///
/// A parked worker is parked. Otherwise the worker's newest step decides:
/// the newest of its role's `implement`, `review`, `resume` or `spawn` effects
/// from its own spawn until another worker of the same role is spawned. A
/// resumed worker's spawn completed long ago, so reading only it would call a
/// working worker finished.
WorkerState workerStateOf(FactoryItem item, FactoryWorker worker) {
  if (worker.parked) return WorkerState.parked;
  final effects = item.effects;
  final spawn = effects.indexWhere((e) => e.id == worker.spawnEffectID);
  if (spawn < 0) return WorkerState.unknown;
  // Another worker of the same role begins at its own spawn effect: nothing
  // from there on is this worker's.
  final later = {
    for (final other in item.workers)
      if (other.spawnEffectID != worker.spawnEffectID &&
          other.role == worker.role)
        other.spawnEffectID,
  };
  var latest = effects[spawn];
  for (var i = spawn + 1; i < effects.length; i++) {
    final effect = effects[i];
    if (later.contains(effect.id)) break;
    if (effect.workerRole != worker.role) continue;
    // A later spawn of the same role is a fresh worker; its effects are not
    // this worker's.
    if (effect.kind == 'spawn') break;
    if (_workerStepKinds.contains(effect.kind)) latest = effect;
  }
  // The bridge journals prepared, dispatched, completed and uncertain;
  // 'done' is kept for older records and fixtures. A failure normally
  // arrives as the outcome's error, so the report check is defensive.
  return switch (latest.status) {
    'done' || 'completed' =>
      (latest.outcome?.error ?? '').isNotEmpty ||
              latest.outcome?.report?.outcome == 'failed'
          ? WorkerState.failed
          : WorkerState.finished,
    'dispatched' => WorkerState.working,
    _ => WorkerState.unknown,
  };
}

/// When [worker]'s newest step ran, from the item's effects, or null when
/// the record names none this build can read.
///
/// It is the same step [workerStateOf] reads, timed by its `createdAt`, so
/// the Agents table's Time column sits beside the state that describes it.
DateTime? workerTimeOf(FactoryItem item, FactoryWorker worker) {
  final effects = item.effects;
  final spawn = effects.indexWhere((e) => e.id == worker.spawnEffectID);
  if (spawn < 0) return null;
  final later = {
    for (final other in item.workers)
      if (other.spawnEffectID != worker.spawnEffectID &&
          other.role == worker.role)
        other.spawnEffectID,
  };
  var latest = effects[spawn];
  for (var i = spawn + 1; i < effects.length; i++) {
    final effect = effects[i];
    if (later.contains(effect.id)) break;
    if (effect.workerRole != worker.role) continue;
    if (effect.kind == 'spawn') break;
    if (_workerStepKinds.contains(effect.kind)) latest = effect;
  }
  return DateTime.tryParse(latest.createdAt);
}

/// What the action that opens the merge coming first says: the item's title
/// when it is known, cut to fit a button, else its short id.
String openNeedLabel(MergeOrderNeed need) {
  final title = need.title.trim();
  if (title.isEmpty) return 'Open ${need.shortID}';
  return title.length <= 28
      ? 'Open $title'
      : 'Open ${title.substring(0, 27).trimRight()}…';
}

/// When [worker] was started, from its spawn effect, or null when the item's
/// effects do not hold it.
DateTime? workerStartOf(FactoryItem item, FactoryWorker worker) {
  for (final effect in item.effects) {
    if (effect.id == worker.spawnEffectID) {
      return DateTime.tryParse(effect.createdAt);
    }
  }
  return null;
}

/// Who does one side of a work item's turns.
@immutable
class WorkItemTurn {
  const WorkItemTurn(
    this.label,
    this.value, {
    this.reason = '',
    this.role = RouteRole.implementer,
    this.follows = true,
    this.provider = '',
  });

  /// "Building" or "Reviewing".
  final String label;

  /// The model and its provider, or the external agent.
  final String value;

  /// Why the host chose it, when a pool did.
  final String reason;

  /// The role whose route this is.
  final RouteRole role;

  /// Whether it follows the default (G6).
  final bool follows;

  /// The provider as a person reads it, empty when none is named (a route
  /// with no provider or a pool whose provider the review will choose).
  final String provider;
}

String _turnEffort(String thinking) =>
    thinking.trim().isEmpty ? 'default effort' : '${thinking.trim()} effort';

String _turnValue(String reference, String thinking) {
  final provider = providerOfModel(reference);
  final name = modelDisplayName(modelName(reference));
  final effort = _turnEffort(thinking);
  if (provider.isEmpty) return '$name, $effort';
  return '$name on ${providerDisplayName(provider)}, $effort';
}

/// Who builds and who reviews [item]: the newest turn a pool admitted, with
/// the reason recorded for it, else the approved routing. A side with neither
/// is left out.
List<WorkItemTurn> workItemTurnsOf(
  FactoryItem item,
  FactoryConfig config, {
  List<FactoryProviderPool> pools = const [],
}) {
  final approval = item.approvals.isEmpty ? null : item.approvals.last;
  String poolWordsOf(String name) {
    for (final pool in pools) {
      if (pool.name != name) continue;
      final groups = pool.groups ?? const <FactoryPoolGroup>[];
      if (groups.length == 1) return groups.first.name;
      return poolWords(pool);
    }
    return name;
  }

  WorkItemTurn? side(
    String label,
    String kind,
    Object? routing,
    RouteRole role,
    String poolName,
    bool? followsField,
    List<FactoryProviderPoolRoute>? poolRoutes,
  ) {
    final spec = RouteSpec.of(routing);
    final chosen = spec.agent.isNotEmpty || spec.model.isNotEmpty;
    // An exact choice wins over a pool route an earlier approval recorded.
    final found = chosen ? null : newestPoolRouteOf(item, kind);
    final String value;
    var provider = '';
    var reason = '';
    if (spec.agent.isNotEmpty) {
      value = spec.label;
    } else if (spec.model.isNotEmpty) {
      value = _turnValue(spec.model, spec.thinking);
      final id = providerOfModel(spec.model);
      if (id.isNotEmpty) provider = providerDisplayName(id);
    } else if (found != null) {
      final said = found.reason.trim();
      reason = said.isEmpty
          ? ''
          : '${said[0].toUpperCase()}${said.substring(1)}';
      value = _turnValue(found.route.model, found.route.thinking ?? '');
      final id = providerOfModel(found.route.model);
      if (id.isNotEmpty) provider = providerDisplayName(id);
    } else if (poolName.isNotEmpty) {
      // A pool with no turn yet names its group (or its model) and no
      // provider: the provider is chosen when the turn starts.
      final first = poolRoutes?.firstOrNull;
      if (first == null) {
        value = poolWordsOf(poolName);
      } else {
        value =
            '${modelDisplayName(modelName(first.model))}, '
            '${_turnEffort(first.thinking ?? '')}';
      }
    } else {
      return null;
    }
    // The daemon writes `true` when a role follows the default and omits the
    // flag (Go's omitempty) when a person chose a pool or a model (G6), so an
    // absent flag means chosen whenever the config names something; an item
    // naming nothing at all follows the default.
    final follows = followsField ?? (!chosen && poolName.isEmpty);
    if (!follows) {
      reason = 'Chosen for this item. A new default does not change it.';
    } else if (found == null && kind == 'review' && poolName.isNotEmpty) {
      reason =
          'Project default. The provider is chosen when the review starts.';
    } else if (reason.isEmpty) {
      reason = 'Project default.';
    } else {
      reason = 'Project default. $reason';
    }
    return WorkItemTurn(
      label,
      value,
      reason: reason,
      role: role,
      follows: follows,
      provider: provider,
    );
  }

  return [
    ?side(
      'Building',
      'implement',
      config.implementerRouting,
      RouteRole.implementer,
      (config.implementerPool ?? '').trim(),
      config.implementerFollows,
      approval?.implementerPoolRoutes,
    ),
    ?side(
      'Reviewing',
      'review',
      config.reviewerRouting,
      RouteRole.reviewer,
      (config.reviewerPool ?? '').trim(),
      config.reviewerFollows,
      approval?.reviewerPoolRoutes,
    ),
  ];
}

/// The newest turn of [kind] that an approved pool admitted on a route, with
/// the reason the host recorded for it, or null for a side a pool did not
/// choose. An effect keeps the revision it was prepared under even when the
/// route was attached at dispatch, so its revision is not compared with the
/// approval in force.
({FactoryProviderPoolRoute route, String reason})? newestPoolRouteOf(
  FactoryItem item,
  String kind,
) {
  for (final effect in item.effects.reversed) {
    final route = effect.poolRoute;
    if (effect.kind != kind || route == null || route.model.isEmpty) {
      continue;
    }
    return (route: route, reason: effect.poolReason ?? '');
  }
  return null;
}

/// The model [role]'s turns run on: the agent the worker's own record names
/// when it has one, else the route the implementer's turn was admitted on,
/// else the approved routing for the role; empty when none names one (the
/// planner has no routing of its own).
String workerModelOf(
  String role,
  FactoryConfig config,
  FactoryItemStatus? status, {
  String workerAgent = '',
}) {
  final recorded = workerAgent.trim();
  if (recorded.isNotEmpty) return recorded;
  if (role == 'implementer') {
    final route = status?.route?.model.trim() ?? '';
    if (route.isNotEmpty) return route;
    final spec = RouteSpec.of(config.implementerRouting);
    if (spec.agent.isNotEmpty) return spec.label;
    return spec.model;
  }
  if (role == 'reviewer') {
    final spec = RouteSpec.of(config.reviewerRouting);
    if (spec.agent.isNotEmpty) return spec.label;
    return spec.model;
  }
  return '';
}

/// One worker as a work item's screen draws it.
class WorkItemWorker {
  const WorkItemWorker({
    required this.agentID,
    required this.sessionID,
    required this.role,
    required this.parked,
    required this.state,
    this.at,
    this.startedAt,
    this.model = '',
  });

  final String agentID;

  /// The session this worker's conversation is read from.
  final String sessionID;

  /// The bridge's word for the role: planner, implementer, reviewer.
  final String role;

  final bool parked;

  /// What the item's own record confirms about this worker.
  final WorkerState state;

  /// When the worker's newest step ran, from the item's effects, or null
  /// when the record names none: the Agents table draws "—" then.
  final DateTime? at;

  /// When the worker was started, from its spawn effect, or null when the
  /// record names none.
  final DateTime? startedAt;

  /// The model the worker's role runs on, from the turn's route or the
  /// approved routing; empty when the record names none.
  final String model;

  /// How long the worker has worked: from its start to now while it works,
  /// and to its newest step otherwise. Null when the record names no start.
  Duration? workedFor(DateTime now) {
    final start = startedAt;
    if (start == null) return null;
    final end = state == WorkerState.working ? now : (at ?? now);
    final span = end.difference(start);
    return span.isNegative ? Duration.zero : span;
  }

  /// The role in the design system's words.
  String get words => roleWords(role);

  /// The state in the design system's words.
  String get stateWords => switch (state) {
    WorkerState.working => 'Working',
    WorkerState.finished => 'Finished',
    WorkerState.failed => 'Failed',
    WorkerState.parked => 'Parked',
    WorkerState.unknown => 'Unknown',
  };
}

/// One request a work item's worker is parked on, as the bridge's derived
/// status reports it (factory reliability finding 7).
///
/// The inbox owns the answer call, and the screens that show it are where a
/// person answers it; this is the model layer's own read of the request, so a
/// screen names the worker, the kind, the words and the session without
/// reaching for the wire type, and the item page and the Floor project the
/// same fields.
class WorkItemWorkerAsk {
  const WorkItemWorkerAsk({
    required this.request,
    required this.role,
    required this.sessionID,
  });

  /// Reads one reported request, resolving the session an answer must name:
  /// the bridge's own when it reports one, else the worker's record on
  /// [item] ([workerSessionOf]).
  factory WorkItemWorkerAsk.of(FactoryItem item, FactoryWorkerAsk request) =>
      WorkItemWorkerAsk(
        request: request,
        role: request.role ?? '',
        sessionID: workerSessionOf(item, request),
      );

  /// The bridge's report itself, which the inbox projects into an answerable
  /// ask: its kind, words, question options and age are the bridge's own.
  final FactoryWorkerAsk request;

  /// The worker's role on the item (implementer, reviewer, …), in the bridge's
  /// words.
  final String role;

  /// The session an answer names: the request's own, else the worker record's.
  /// Empty when neither names one, which leaves the request unanswerable here
  /// rather than answerable by id alone.
  final String sessionID;

  /// The tool call or question id the answer is posted to. Unique only within
  /// [sessionID], which is why the session travels with it.
  String get id => request.requestID;

  /// The agent holding the request.
  String get agentID => request.agentID;

  /// Whether the worker asked a question rather than for an approval.
  bool get isQuestion => request.kind == PendingKind.pendingQuestion;

  /// What is being asked, in the agent's own words.
  String get text => request.text ?? '';

  /// When the bridge first saw the request parked, or null when it did not
  /// see it arrive (the contract's zero time).
  DateTime? get parkedSince {
    final at = DateTime.tryParse(request.since);
    return at == null || at.year <= 1 ? null : at;
  }
}

/// One CI check as a work item's screen draws it (F6 decision 6).
enum WorkItemCheckState { passed, failed, running, pending }

/// What an item at the Checks stage is called, wherever a stage is said in
/// words: the item is waiting on CI, not being reviewed.
const stageWordsOfChecks = 'Waiting for checks';

/// What a reviewing item is called when the forge is still running the checks
/// of the head being reviewed (design C3, decision 5): the reviewer starts when
/// the factory pushes, so the two run beside each other and the item says both.
const reviewingWithChecksWords = 'Reviewing · checks running';

/// What an item is called once its delivery pull request merged and the run
/// waits on the person's choice about what it does next (factory reliability,
/// finding 3). The merge landed, so the work is at the end of the strip and
/// the item is implementing nothing, whichever step it merged from.
const deliveryStageWords = 'Merged · Needs you';

/// The same wait as one line, where a list says what an item is doing: the
/// question a person has to answer, not the stage it passed through.
const deliveryWaitingWords = 'Waiting for your delivery choice';

/// Whether the item's reviewer is reading the head while the forge still runs
/// that head's checks (design C3, decision 5). The round's CI evidence is what
/// the factory recorded when it started the reviewer, so a round with no
/// evidence at all says nothing about checks rather than claiming they run.
bool checksRunBesideReview(FactoryItem item) {
  if (item.state != 'reviewing' || item.rounds.isEmpty) return false;
  final checks = item.rounds.last.ci?.checks;
  if (checks == null) return false;
  return checksRunBesideReviewOf(item.state, checks.map(checkStateOf));
}

/// [checksRunBesideReview] over states already classified, which is how the
/// work item's view reads them: it keeps the classified checks, not the wire.
bool checksRunBesideReviewOf(
  String state,
  Iterable<WorkItemCheckState> checks,
) =>
    state == 'reviewing' &&
    checks.any(
      (state) =>
          state == WorkItemCheckState.running ||
          state == WorkItemCheckState.pending,
    );

/// What a wait that outlasted its allowance says: still the factory's, and not
/// the person's.
const checksWaitLongWords = 'Checks are taking a while; still waiting';

/// One wire check in the model's vocabulary: only a finished conclusion can
/// pass or fail, and anything else is still on its way. The work item's check
/// list and every count of checks classify with this one function.
WorkItemCheckState checkStateOf(FactoryCheck check) =>
    switch (check.conclusion) {
      'success' || 'neutral' || 'skipped' => WorkItemCheckState.passed,
      '' =>
        check.status == 'in_progress' || check.status == 'queued'
            ? WorkItemCheckState.running
            : WorkItemCheckState.pending,
      _ => WorkItemCheckState.failed,
    };

/// The Checks fact of a work item: how many passed, and how many are still on
/// their way, in words. Green only when every check passed, red when one
/// failed, plain otherwise (work-one-list N10).
({String words, Status? tone}) checksFactOf(List<WorkItemCheck> checks) {
  final passed = checks
      .where((check) => check.state == WorkItemCheckState.passed)
      .length;
  final failed = checks.any(
    (check) => check.state == WorkItemCheckState.failed,
  );
  final running = checks
      .where(
        (check) =>
            check.state == WorkItemCheckState.running ||
            check.state == WorkItemCheckState.pending,
      )
      .length;
  final words = [
    '$passed of ${checks.length} passed',
    if (running > 0) '$running running',
  ].join(', ');
  return (
    words: words,
    tone: failed
        ? Status.failed
        : (checks.isNotEmpty && passed == checks.length ? Status.ready : null),
  );
}

/// How far the checks of an item's latest round have got, read from that
/// round's CI evidence.
class ChecksProgress {
  const ChecksProgress({
    required this.total,
    required this.passed,
    required this.failed,
  });

  /// No evidence: the round has none, or CI has reported no check yet.
  const ChecksProgress.none() : total = 0, passed = 0, failed = 0;

  /// Reads the latest round of [item]. An item with no round, a round with no
  /// CI evidence and a round whose CI lists no checks are all "no evidence".
  factory ChecksProgress.of(FactoryItem item) {
    final checks = item.rounds.lastOrNull?.ci?.checks;
    if (checks == null || checks.isEmpty) return const ChecksProgress.none();
    final states = [for (final check in checks) checkStateOf(check)];
    return ChecksProgress(
      total: states.length,
      passed: states.where((s) => s == WorkItemCheckState.passed).length,
      failed: states.where((s) => s == WorkItemCheckState.failed).length,
    );
  }

  final int total;
  final int passed;
  final int failed;

  bool get hasEvidence => total > 0;

  /// A finished check that did not pass. A card says so in error colour.
  bool get hasFailure => failed > 0;

  /// The progress in words: "2 of 5 checks passed", with the failures named
  /// when there are some, or "Waiting for checks to start" before CI has
  /// reported anything.
  String get words {
    if (!hasEvidence) return 'Waiting for checks to start';
    final noun = total == 1 ? 'check' : 'checks';
    final base = '$passed of $total $noun passed';
    return failed > 0 ? '$base · $failed failed' : base;
  }
}

class WorkItemCheck {
  const WorkItemCheck(this.name, this.state);

  final String name;
  final WorkItemCheckState state;
}

/// Where one acceptance criterion's evidence stands (design D4).
enum WorkItemCriterionState {
  passed,
  failed,
  unavailable,
  timedOut,
  interrupted,
}

/// One approved acceptance criterion's evidence, as the Checks tab draws it.
class WorkItemCriterion {
  const WorkItemCriterion({
    required this.id,
    required this.assertion,
    required this.mode,
    required this.state,
    required this.stale,
    required this.reason,
    required this.artifacts,
  });

  final String id;
  final String assertion;

  /// "required" or "observe": observe criteria provide evidence only and
  /// never block readiness.
  final String mode;
  final WorkItemCriterionState state;

  /// Whether the result is historical: a pass for another head, approval
  /// revision, profile digest or case, one without a recorded verifier
  /// identity, or one before an explicit retry, is stale and never counts as
  /// the current candidate's pass.
  final bool stale;

  /// What happened, in words: the exit reason and bounded diagnostic, empty
  /// when the criterion passed.
  final String reason;

  /// Safe artifact references only.
  final List<String> artifacts;

  String get modeWord => mode == 'required' ? 'Required' : 'Observe';

  String get stateWord => switch (state) {
    WorkItemCriterionState.passed => 'Passed',
    WorkItemCriterionState.failed => 'Failed',
    WorkItemCriterionState.unavailable => 'Unavailable',
    WorkItemCriterionState.timedOut => 'Timed out',
    WorkItemCriterionState.interrupted => 'Interrupted',
  };
}

WorkItemCriterionState criterionStateOf(String? verdict) => switch (verdict) {
  'passed' => WorkItemCriterionState.passed,
  'failed' => WorkItemCriterionState.failed,
  'timed_out' => WorkItemCriterionState.timedOut,
  'interrupted' => WorkItemCriterionState.interrupted,
  _ => WorkItemCriterionState.unavailable,
};

/// One review finding as a work item's screen draws it.
class WorkItemFinding {
  const WorkItemFinding(
    this.title,
    this.detail, {
    this.round = 0,
    this.attribution = const [],
  });

  final String title;

  /// Severity and the file it names, in one line.
  final String detail;

  /// The round the finding came from: the review's own round number, which a
  /// backlog entry made from it names beside the item (queue spec §6.1). Zero
  /// when this build cannot read the round the review came from.
  final int round;

  /// The reviewer's OCR adjudications linked to this retained finding (factory
  /// OCR D5): every confirmed or duplicate disposition that maps to it. It is
  /// attribution only, never a second finding, and it never changes the
  /// finding's own severity or the backlog reference.
  final List<WorkItemOcrDisposition> attribution;

  /// The OCR attribution in words, or "" when the finding was not linked.
  String get attributionWords => [
    for (final disposition in attribution)
      'OCR ${disposition.evidenceID}: ${disposition.words}',
  ].join('; ');
}

/// The state one Open Code Review shadow run ended in (factory OCR D3).
///
/// Only [complete] covered every eligible file. A skipped, failed,
/// unavailable, partial or still-running run is never drawn as a clean
/// result, however few comments it carries.
enum OcrRunState { running, complete, partial, skipped, failed, unavailable }

/// Where one Open Code Review finding points, as the Checks tab draws it.
///
/// The severity is the engine's own, the four levels it states plus an
/// explicit `unknown`, and it is never mapped onto Marshal's blocking,
/// should-fix and nit vocabulary (factory OCR D3, D5).
class WorkItemOcrFinding {
  const WorkItemOcrFinding({
    this.id = '',
    required this.severity,
    this.category = '',
    this.path = '',
    this.startLine = 0,
    this.endLine = 0,
    this.explanation = '',
  });

  /// The evidence id the reviewer cites for this finding, or "" when the
  /// record omitted one.
  final String id;

  /// The severity Open Code Review stated, `unknown` kept explicit.
  final String severity;

  /// The kind of problem it named, when it named one.
  final String category;

  /// The repository-relative path the finding names, or "" when it names none.
  final String path;
  final int startLine;

  /// The last line of the range, or [startLine] for a single line, or 0 when
  /// the finding names no line.
  final int endLine;

  /// What it said about the location, as untrusted prose drawn in the text
  /// roles: never parsed, never run.
  final String explanation;

  /// Whether the finding names a location a diff can be opened at: a
  /// repository-relative path and a line inside the file. A finding without
  /// one is a fact, not a link.
  bool get hasLocation =>
      _relativeOcrPath(path) &&
      startLine >= 1 &&
      (endLine == 0 || endLine >= startLine);

  /// The location in one line: `path:12`, `path:12-18` or the path alone.
  String get locationWords {
    if (path.trim().isEmpty) return '';
    if (startLine < 1) return path.trim();
    if (endLine > startLine) return '${path.trim()}:$startLine-$endLine';
    return '${path.trim()}:$startLine';
  }
}

/// Whether [path] is one a screen may draw as a location: repository-relative,
/// with no parent step and no Windows separator. The bridge validates its own
/// copy of every path; this keeps a hand-written or truncated record from
/// drawing a path off the host.
bool _relativeOcrPath(String path) {
  final trimmed = path.trim();
  if (trimmed.isEmpty || trimmed.startsWith('/') || trimmed.contains('\\')) {
    return false;
  }
  for (final part in trimmed.split('/')) {
    if (part == '..' || part == '.') return false;
  }
  return true;
}

/// One OCR evidence adjudication as the Checks tab draws it (factory OCR D5):
/// the run and evidence id, the status (confirmed, duplicate, dismissed or
/// unverified), the reviewer's reason, and for a confirmed or duplicate
/// evidence id the 1-based position of the retained review finding it maps to.
class WorkItemOcrDisposition {
  const WorkItemOcrDisposition({
    this.runID = '',
    required this.evidenceID,
    required this.status,
    this.reason = '',
    this.finding = 0,
  });

  final String runID;

  /// The evidence id the reviewer adjudicated.
  final String evidenceID;

  /// `confirmed`, `duplicate`, `dismissed` or `unverified`; anything else
  /// reads as unverified, which never claims the finding was confirmed.
  final String status;

  /// The reviewer's reason for the decision.
  final String reason;

  /// The 1-based position of the retained report finding it maps to, or 0 when
  /// it maps to none. A missing adjudication carries 0 and is visibly
  /// unverified.
  final int finding;

  /// Whether the adjudication names a retained finding.
  bool get linked => finding > 0;

  /// The decision in one word.
  String get decisionWords => switch (status.trim().toLowerCase()) {
    'confirmed' => 'Confirmed',
    'duplicate' => 'Duplicate',
    'dismissed' => 'Dismissed',
    _ => 'Unverified',
  };

  /// The decision with the reviewer's reason, or the decision alone.
  String get words {
    final why = reason.trim();
    return why.isEmpty ? decisionWords : '$decisionWords — $why';
  }
}

/// One bounded exclusion, with the reason it was left out, in words.
class WorkItemOcrExclusion {
  const WorkItemOcrExclusion({this.reason = '', this.classification = ''});

  final String reason;
  final String classification;

  /// The reason it was excluded, in one line.
  String get words {
    final kind = classification.trim();
    final why = reason.trim();
    if (kind.isEmpty && why.isEmpty) return 'Excluded';
    if (why.isEmpty) return kind;
    if (kind.isEmpty) return why;
    return '$kind: $why';
  }
}

/// One round's Open Code Review shadow evidence, projected for the Checks tab
/// (factory OCR D3, D4): coverage, exclusions, reasons, engine, model, tokens,
/// elapsed time and findings.
///
/// It is evidence beside the verdict and never the verdict: it reaches no
/// repair, no pull-request text and no backlog entry, and an OCR failure
/// cannot fail CI or consume a round.
class WorkItemOcr {
  const WorkItemOcr({
    required this.state,
    this.reason = '',
    this.engineVersion = '',
    this.provider = '',
    this.model = '',
    this.elapsedMs = 0,
    this.inputTokens,
    this.outputTokens,
    this.totalTokens,
    this.budgetExceeded = false,
    this.truncated = false,
    this.eligible = 0,
    this.reviewed = 0,
    this.reused = 0,
    this.failed = 0,
    this.waived = 0,
    this.excluded = 0,
    this.excludedPaths = const [],
    this.failures = const [],
    this.findings = const [],
    this.dispositions = const [],
    this.assisted = false,
    this.stale = false,
    this.carriedFrom = '',
    this.repairRange = '',
    this.comparison,
  });

  final OcrRunState state;

  /// The bridge's fixed reason code for the state, and its words beneath.
  final String reason;

  /// The Open Code Review engine version the run reported.
  final String engineVersion;

  final String provider;
  final String model;

  final int elapsedMs;
  final int? inputTokens;
  final int? outputTokens;
  final int? totalTokens;

  /// Whether the run reported reaching its soft token budget: the CLI's limit
  /// is soft, so the run can go past it.
  final bool budgetExceeded;

  /// Whether the bridged evidence was cut to its bound: a truncated run can
  /// never read complete.
  final bool truncated;

  /// The eligible files the run selected, the ones it reviewed itself, the
  /// ones it reused from a compatible earlier session, and those it failed,
  /// waived or left out.
  final int eligible;
  final int reviewed;
  final int reused;
  final int failed;
  final int waived;
  final int excluded;

  final List<String> excludedPaths;

  /// The exclusions that carried a reason, beside the paths it left out.
  final List<WorkItemOcrExclusion> failures;

  final List<WorkItemOcrFinding> findings;

  /// The reviewer's adjudication of the supplied evidence (factory OCR D5),
  /// only in assisted mode: one per supplied evidence id, including the ones
  /// left visibly unverified. Empty in shadow mode, where the reviewer is
  /// never given the evidence.
  final List<WorkItemOcrDisposition> dispositions;

  /// Whether the evidence was supplied as quoted evidence to the reviewer
  /// (assisted mode), rather than kept outside the verdict (shadow mode).
  final bool assisted;

  /// The reviewer's disposition of [finding], when it adjudicated the finding's
  /// evidence id.
  WorkItemOcrDisposition? dispositionOf(WorkItemOcrFinding finding) {
    final id = finding.id.trim();
    if (id.isEmpty) return null;
    for (final disposition in dispositions) {
      if (disposition.evidenceID == id) return disposition;
    }
    return null;
  }

  /// The disposition and its reason shown on [finding], or "" when the
  /// evidence was not adjudicated or the adjudication claims nothing.
  String attributionWords(WorkItemOcrFinding finding) =>
      dispositionOf(finding)?.words ?? '';

  /// Whether the evidence was keyed to a range other than the one on screen —
  /// another head, base or approval revision. Such evidence says nothing
  /// about what is displayed, and is never drawn as its result.
  final bool stale;

  /// The head the evidence belongs to when the review on this round was
  /// carried from it: a carried review keeps its original provenance.
  final String carriedFrom;

  /// The range OCR actually reviewed when it differs from the approved range
  /// (a repair round), in words, or "" when they are the same. It is drawn
  /// beside the comparison, separately from the verdict.
  final String repairRange;

  /// The bounded comparison with the previous compatible retained session
  /// (factory OCR D6), or null when none was recorded. It is advisory
  /// evidence beside the verdict and never changes the gate.
  final WorkItemOcrComparison? comparison;

  /// The state in one word.
  String get stateWord => switch (state) {
    OcrRunState.running => 'Running',
    OcrRunState.complete => 'Complete',
    OcrRunState.partial => 'Partial',
    OcrRunState.skipped => 'Skipped',
    OcrRunState.failed => 'Failed',
    OcrRunState.unavailable => 'Unavailable',
  };

  /// What the run covered, in words: "reviewed 3 of 4 eligible files". Empty
  /// until the run reported coverage.
  String get coverageWords {
    if (eligible <= 0 && reviewed <= 0 && reused <= 0) return '';
    final covered = reviewed + reused;
    final noun = eligible == 1 ? 'file' : 'files';
    return 'reviewed $covered of $eligible eligible $noun';
  }

  /// The destination the run sent the change to, in one line.
  String get destinationWords {
    if (provider.isEmpty) return model;
    if (model.isEmpty) return provider;
    return '$provider/$model';
  }

  /// The elapsed wall time in the design system's short words: "0s", "48s",
  /// "1m 12s". Empty when the run reported none.
  String get elapsedWords {
    if (elapsedMs <= 0) return '';
    final seconds = (elapsedMs / 1000).round();
    if (seconds < 60) return '${seconds}s';
    final minutes = seconds ~/ 60;
    final rest = seconds % 60;
    return rest == 0 ? '${minutes}m' : '${minutes}m ${rest}s';
  }

  /// Why the run is not complete, in plain words, or "" when it carried no
  /// reason code. The sentence names the counts for a budget stop, so the
  /// person sees how much of the change was read.
  String get reasonWords {
    final code = reason.trim();
    if (code.isEmpty) return '';
    switch (code.toLowerCase()) {
      case 'budget':
        return _ocrBudgetWords();
      case 'incomplete_coverage':
        // The bridge records this for any partial coverage without a wire
        // reason: a budget stop only when the run itself said it exceeded its
        // budget, otherwise a neutral wording (waived files, other failures).
        return budgetExceeded
            ? _ocrBudgetWords()
            : 'not every eligible file was reviewed';
      case 'waiting':
        return 'Waiting for another automated review';
      case 'deadline':
        return 'Took longer than its time limit';
      case 'not_ancestor':
        return "The branch's history changed";
      case 'base_unavailable':
        return 'Its starting point could not be read';
      case 'exit_failure':
      case 'invalid_output':
      case 'invalid_result':
      case 'payload_too_large':
        return 'The review tool failed';
      case 'cancelled':
        return 'the work was cancelled';
      case 'busy':
        return 'another run was already going on this host';
      case 'checkout_drift':
        return 'the checkout moved while it ran';
      case 'profile_changed':
        return 'the profile changed since it was approved';
      case 'profile_mismatch':
        return 'the run answered for a different profile';
      case 'profile_denied':
        return 'the host would not run that profile';
      case 'unsupported':
        return 'this host cannot run it';
      case 'unavailable':
        return 'the host could not run it';
      case 'interrupted':
        return 'the bridge stopped before it finished';
      case 'truncated':
        return 'the evidence was truncated';
      case 'missing_coverage':
        return 'the run reported no coverage';
      case 'invalid_coverage':
      case 'invalid_state':
        return 'the result could not be read';
      default:
        return code;
    }
  }

  /// The token-budget stop in words: how much of the change was read.
  String _ocrBudgetWords() {
    final read = reviewed + reused;
    final noun = eligible == 1 ? 'file' : 'files';
    return 'Read $read of $eligible $noun before its token budget ran out';
  }

  /// Whether the run may read as a clean result: only a complete, current,
  /// untruncated run with coverage of every eligible file and no comments
  /// may. A skipped, failed, unavailable, partial, running or stale run is
  /// never clean, however many comments it has.
  bool get clean =>
      state == OcrRunState.complete &&
      !stale &&
      !truncated &&
      failed == 0 &&
      waived == 0 &&
      eligible > 0 &&
      reviewed + reused >= eligible &&
      findings.isEmpty;

  /// What the section says first: the state, and enough words that a skipped,
  /// failed, unavailable or stale run is never mistaken for a clean one.
  String get summaryWords {
    if (stale) {
      final head = carriedFrom.trim();
      if (head.isNotEmpty) {
        final short = head.length <= 8 ? head : head.substring(0, 8);
        return 'Carried from $short: this evidence described that head, not '
            'the one on screen.';
      }
      return 'Stale: this evidence was keyed to another range than the one on '
          'screen.';
    }
    final comments = findings.length;
    final many = comments == 1 ? 'comment' : 'comments';
    final why = reasonWords;
    return switch (state) {
      OcrRunState.running =>
        why.isEmpty ? 'Still running: no evidence yet.' : '$why.',
      OcrRunState.complete =>
        comments > 0
            ? '$comments $many beside the verdict.'
            : eligible <= 0
            ? 'Completed, but no eligible file was reported to review.'
            : 'Reviewed every eligible file and commented on nothing.',
      OcrRunState.partial =>
        'Partial: $comments $many${why.isEmpty ? '' : ' — $why'}.',
      OcrRunState.skipped =>
        'Skipped: nothing was reviewed${why.isEmpty ? '' : ' — $why'}.',
      OcrRunState.failed =>
        'Failed: nothing was reviewed${why.isEmpty ? '' : ' — $why'}.',
      OcrRunState.unavailable =>
        'Unavailable: nothing was reviewed${why.isEmpty ? '' : ' — $why'}.',
    };
  }

  /// Whether [finding]'s location may be opened: only when the evidence
  /// covers the range on screen (so the line numbers are the ones the diff
  /// shows) and the finding names a real place.
  bool navigable(WorkItemOcrFinding finding) => !stale && finding.hasLocation;
}

/// [round]'s shadow OCR evidence, projected for the screen, or null when the
/// round recorded none — the legacy record, and every project with OCR off.
WorkItemOcr? ocrOfRound(FactoryRound? round, {String mode = ''}) {
  final run = round?.ocrRun;
  if (round == null || run == null) return null;
  final coverage = run.coverage;
  final usage = run.usage;
  final carriedFrom = (round.carriedReviewFrom ?? '').trim();
  final matches =
      run.baseSHA == round.baseSHA &&
      run.headSHA == round.headSHA &&
      run.approvalRevision == round.approvalRevision;
  final reviewedCoverage =
      run.state.trim().toLowerCase() == 'complete' &&
      (coverage?.failed ?? 0) == 0 &&
      (coverage?.waived ?? 0) == 0 &&
      (coverage?.selected ?? 0) > 0 &&
      (coverage?.completed ?? 0) + (coverage?.reused ?? 0) >=
          (coverage?.selected ?? 0);
  final carried =
      !matches && carriedFrom.isNotEmpty && run.headSHA == carriedFrom;
  final findings = <WorkItemOcrFinding>[
    for (final finding in run.findings ?? const <FactoryOCRFinding>[])
      WorkItemOcrFinding(
        id: (finding.id ?? '').trim(),
        severity: finding.severity.trim().isEmpty
            ? 'unknown'
            : finding.severity.trim(),
        category: (finding.category ?? '').trim(),
        path: (finding.path ?? '').trim(),
        startLine: finding.startLine ?? 0,
        endLine: finding.endLine ?? 0,
        explanation: (finding.explanation ?? '').trim(),
      ),
  ];
  // The reviewer's dispositions live on the round's review report, resolved by
  // the bridge against the retained findings. A finding reference outside the
  // retained review findings is unverified, never pointed at another round.
  final retained = round.review?.findings.length ?? 0;
  final dispositions = <WorkItemOcrDisposition>[
    for (final disposition
        in round.review?.ocrDispositions ?? const <FactoryOCRDisposition>[])
      WorkItemOcrDisposition(
        runID: (disposition.runID ?? '').trim(),
        evidenceID: disposition.evidenceID.trim(),
        status: switch (disposition.status.trim().toLowerCase()) {
          'confirmed' => 'confirmed',
          'duplicate' => 'duplicate',
          'dismissed' => 'dismissed',
          _ => 'unverified',
        },
        reason: (disposition.reason ?? '').trim(),
        finding:
            (disposition.finding ?? 0) >= 1 &&
                (disposition.finding ?? 0) <= retained
            ? disposition.finding!
            : 0,
      ),
  ];
  final failures = <WorkItemOcrExclusion>[
    for (final item in coverage?.failedItems ?? const <FactoryOCRFailedItem>[])
      WorkItemOcrExclusion(
        reason: (item.reason ?? '').trim(),
        classification: (item.classification ?? '').trim(),
      ),
  ];
  return WorkItemOcr(
    state: switch (run.state.trim().toLowerCase()) {
      'running' => OcrRunState.running,
      'complete' => OcrRunState.complete,
      'partial' => OcrRunState.partial,
      'skipped' => OcrRunState.skipped,
      'failed' => OcrRunState.failed,
      // A state this build cannot read is never clean.
      _ => OcrRunState.unavailable,
    },
    reason: (run.reasonCode ?? '').trim(),
    engineVersion: (run.engineVersion ?? '').trim(),
    provider: (run.provider ?? '').trim(),
    model: (run.model ?? '').trim(),
    elapsedMs: run.elapsedMS ?? 0,
    inputTokens: usage?.inputTokens,
    outputTokens: usage?.outputTokens,
    totalTokens: usage?.totalTokens,
    budgetExceeded: usage?.budgetExceeded ?? false,
    truncated: run.truncated ?? false,
    eligible: coverage?.selected ?? 0,
    reviewed: coverage?.completed ?? 0,
    reused: coverage?.reused ?? 0,
    failed: coverage?.failed ?? 0,
    waived: coverage?.waived ?? 0,
    excluded: coverage?.excluded ?? 0,
    excludedPaths: [
      for (final path in coverage?.excludedPaths ?? const <String>[])
        path.trim(),
    ],
    failures: failures,
    findings: findings,
    dispositions: dispositions,
    assisted: mode.trim().toLowerCase() == 'assisted',
    stale: !matches,
    carriedFrom: carried ? carriedFrom : '',
    repairRange: _ocrRepairRange(run),
    comparison: _ocrComparison(
      run.comparison,
      reviewed: reviewedCoverage,
      after: (run.sessionID ?? '').trim(),
    ),
  );
}

String _ocrRepairRange(FactoryOCRRun run) {
  final base = (run.ocrBaseSHA ?? '').trim();
  final head = (run.ocrHeadSHA ?? '').trim();
  if (base.isEmpty || head.isEmpty) return '';
  String short(String s) => s.length > 7 ? s.substring(0, 7) : s;
  return '${short(base)}..${short(head)}';
}

WorkItemOcrComparison? _ocrComparison(
  FactoryOCRComparison? c, {
  required bool reviewed,
  required String after,
}) {
  if (c == null) return null;
  final state = c.state.trim().toLowerCase();
  final beforeID = (c.beforeSessionID ?? '').trim();
  final afterID = (c.afterSessionID ?? '').trim();
  if (state != 'available' ||
      beforeID.isEmpty ||
      afterID.isEmpty ||
      after.isEmpty ||
      afterID != after) {
    return WorkItemOcrComparison.unavailable(
      reason: (c.reasonCode ?? '').trim(),
    );
  }
  List<WorkItemOcrComparisonFinding> bucket(
    List<FactoryOCRComparisonFinding>? items,
  ) => [
    for (final f in items ?? const <FactoryOCRComparisonFinding>[])
      WorkItemOcrComparisonFinding(
        path: (f.path ?? '').trim(),
        category: (f.category ?? '').trim(),
        severity: (f.severity ?? '').trim().isEmpty
            ? 'unknown'
            : f.severity!.trim(),
        startLine: f.startLine ?? 0,
        endLine: f.endLine ?? 0,
        explanation: (f.explanation ?? '').trim(),
      ),
  ];
  final resolved = bucket(c.resolved);
  return WorkItemOcrComparison(
    available: true,
    beforeSessionID: beforeID,
    afterSessionID: afterID,
    fresh: bucket(c.new_),
    persisting: bucket(c.persisting),
    // Actual reviewed coverage is required before displaying resolved.
    resolved: reviewed ? resolved : const [],
    notReviewed: [...bucket(c.notReviewed), if (!reviewed) ...resolved],
  );
}

/// One comparison finding as the Checks tab draws it (factory OCR D6). Its
/// location is exposed as a link only when it is a verified repository-
/// relative path and line; otherwise it is a fact alone.
class WorkItemOcrComparisonFinding {
  const WorkItemOcrComparisonFinding({
    this.path = '',
    this.category = '',
    required this.severity,
    this.startLine = 0,
    this.endLine = 0,
    this.explanation = '',
  });

  final String path;
  final String category;
  final String severity;
  final int startLine;
  final int endLine;
  final String explanation;

  bool get hasLocation =>
      _relativeOcrPath(path) &&
      startLine >= 1 &&
      (endLine == 0 || endLine >= startLine);

  String get locationWords {
    if (!hasLocation) return '';
    if (endLine > startLine) return '$path:$startLine-$endLine';
    return '$path:$startLine';
  }

  String get words => [
    if (hasLocation) locationWords,
    if (explanation.isNotEmpty) explanation,
  ].join(' — ');
}

/// The bounded comparison of this OCR session with the previous compatible
/// retained session, as the Checks tab draws it (factory OCR D6).
class WorkItemOcrComparison {
  const WorkItemOcrComparison({
    required this.available,
    this.reason = '',
    this.beforeSessionID = '',
    this.afterSessionID = '',
    this.fresh = const [],
    this.persisting = const [],
    this.resolved = const [],
    this.notReviewed = const [],
  });

  const WorkItemOcrComparison.unavailable({this.reason = ''})
    : available = false,
      beforeSessionID = '',
      afterSessionID = '',
      fresh = const [],
      persisting = const [],
      resolved = const [],
      notReviewed = const [];

  final bool available;
  final String reason;
  final String beforeSessionID;
  final String afterSessionID;
  final List<WorkItemOcrComparisonFinding> fresh;
  final List<WorkItemOcrComparisonFinding> persisting;
  final List<WorkItemOcrComparisonFinding> resolved;
  final List<WorkItemOcrComparisonFinding> notReviewed;

  String get words {
    if (!available) return unavailableWords;
    String count(int n, String noun) => '$n $noun';
    return [
      count(fresh.length, 'new'),
      count(persisting.length, 'persisting'),
      count(resolved.length, 'resolved'),
      count(notReviewed.length, 'not reviewed'),
    ].join(' · ');
  }

  String get unavailableWords {
    final why = reason.trim();
    if (why.isEmpty) {
      return 'Comparison with the previous review is unavailable.';
    }
    return 'Comparison with the previous review is unavailable ($why).';
  }
}

/// One finding of the review a stopped item's card lists (design C5): its
/// title, the file it names, its severity, and the severity the reviewer stated
/// when the bridge recorded a different one.
class ConvergenceFinding {
  const ConvergenceFinding({
    required this.title,
    required this.path,
    required this.severity,
    this.detail = '',
    this.concern,
  });

  final String title;

  /// The file the finding names, or "" when it names none.
  final String path;

  /// The severity the bridge recorded, as `_severityRank` classifies it:
  /// `blocking`, `should-fix` or `nit`. A severity this build cannot classify
  /// is `blocking`, because it ranks and blocks as one.
  final String severity;

  /// "reported as should-fix" when the bridge capped the severity the reviewer
  /// stated, else "". Empty for the ordinary finding, whose severity is the
  /// reviewer's own.
  final String detail;

  /// How sure quick decisions are that this nit must be fixed before the
  /// change merges, when the project's mode is "on" and the answer raised it;
  /// null otherwise (spec O4, O6). It never changes the finding's severity,
  /// its count or what a review says.
  final double? concern;
}

/// The key the latest review's findings make: the round it belongs to and each
/// finding's severity, title, path, line and body. It changes when the latest
/// review changes, so the second look is read again then and not on every poll.
String latestReviewKey(FactoryItem item) {
  final round = item.rounds.lastOrNull;
  final review = round?.review;
  if (round == null || review == null) return '';
  final b = StringBuffer('${round.number}\u0000${review.outcome}\u0000');
  for (final finding in review.findings) {
    b
      ..write(finding.severity)
      ..write('\u0000')
      ..write(finding.title)
      ..write('\u0000')
      ..write(finding.path ?? '')
      ..write('\u0000')
      ..write(finding.line ?? 0)
      ..write('\u0000')
      ..write(finding.body ?? '')
      ..write('\u0001');
  }
  return b.toString();
}

/// What quick decisions said about one item's latest review: read once with
/// the item's findings and again when the latest review changes (spec O5).
/// An error, or a daemon without the route, is no opinion and never touches
/// the page.
class ItemSecondLookModel extends ChangeNotifier {
  ItemSecondLookModel.withClient(BridgeClient client, {required this.itemId})
    : _client = client,
      _read = null;

  ItemSecondLookModel.fromReads({
    required Future<FactorySecondLook?> Function() read,
    this.itemId = '',
  }) : _client = null,
       // ignore: prefer_initializing_formals
       _read = read;

  ItemSecondLookModel.seeded({this.itemId = '', FactorySecondLook? value})
    : _client = null,
      _read = null,
      // ignore: prefer_initializing_formals
      _value = value;

  final String itemId;
  final BridgeClient? _client;
  final Future<FactorySecondLook?> Function()? _read;

  FactorySecondLook? _value;
  bool _disposed = false;
  bool _reading = false;
  bool _reread = false;

  /// The last answer read, or null when there is none or it failed.
  FactorySecondLook? get value => _value;

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  /// Reads the item's second look again, keeping what it had when the read
  /// fails. An error is never shown: no answer is no opinion (spec O7).
  Future<void> read() async {
    if (_disposed) return;
    if (_read == null && _client == null) return;
    if (_reading) {
      _reread = true;
      return;
    }
    _reading = true;
    try {
      final body = _read != null
          ? await _read()
          : await _client!.factorySecondLook(itemId);
      if (_disposed) return;
      _value = body;
    } catch (_) {
      // No answer is no opinion: the page stands as it is.
    } finally {
      _reading = false;
    }
    if (_disposed) return;
    notifyListeners();
    if (_reread) {
      _reread = false;
      await read();
    }
  }
}

/// What a stopped item's card shows when it stopped on known findings (design
/// C5): the open findings, the trend of the rounds, and whether the bridge
/// would take an acceptance now.
///
/// The bridge still decides: these three reasons are the rules it applies
/// (`factoryApplyAcceptance`), stated here so the card can explain a refusal
/// before it is sent. The model never accepts anything itself.
class ConvergenceView {
  const ConvergenceView({
    required this.findings,
    required this.trend,
    this.acceptBlocker,
    this.secondLookMode = '',
    this.raisedTitles = const [],
  });

  /// The latest round's review findings, blocking first, then should-fix, then
  /// nit: every finding the review recorded, including the nits a person is
  /// being asked to live with.
  final List<ConvergenceFinding> findings;

  /// The project's second-look mode now: "" is off, "record" keeps the
  /// answers, "on" uses them (spec O3).
  final String secondLookMode;

  /// In record only, the titles of the nits quick decisions would raise: what
  /// the item's page names under the findings (spec O5).
  final List<String> raisedTitles;

  /// The findings a repair has to answer in each complete review under the
  /// current approval, oldest first: the trend the rounds are not converging
  /// along (design C3).
  final List<int> trend;

  /// Why the bridge would refuse an acceptance now, in its own words, or null
  /// when it would take one.
  final String? acceptBlocker;

  /// Whether the bridge's rules leave an acceptance possible.
  bool get canAccept => acceptBlocker == null;
}

/// Whether [item] stopped on known findings an acceptance may answer: one of
/// the three decision kinds design C4 and C5 give a card (F6 decision 5).
bool isConvergenceStop(FactoryItem item) => switch (item.decision?.kind) {
  'exhausted' || 'not_converging' || 'no_progress' => true,
  _ => false,
};

/// The situation a stop on known findings is titled with, in the words design
/// C5 gives it, or null for a decision that is not one of these stops.
///
/// One spelling, used by the item's thread and by the card that answers it: an
/// inbox ask and the screen it opens must name the same stop the same way.
String? stopHeadline(String? kind) => switch (kind) {
  'not_converging' => notConvergingHeadline,
  'exhausted' => 'The rounds are used up',
  'merge_cap' => mergeCapHeadline,
  'no_progress' => 'Repairs stopped changing anything',
  _ => null,
};

/// The convergence view of [item], or null when it stopped on something else.
///
/// This is the model's explanation of the bridge's decision, never the decision
/// itself: the findings it would accept, the trend its rounds have taken, and
/// why the bridge would refuse one now (design C5).
ConvergenceView? convergenceOf(
  FactoryItem item, {
  FactorySecondLook? secondLook,
}) {
  if (!isConvergenceStop(item)) return null;
  final round = item.rounds.lastOrNull;
  final findings = round?.review?.findings ?? const <ReviewFinding>[];
  final matching = secondLook != null && secondLook.round == round?.number
      ? secondLook
      : null;
  final mode = matching?.mode ?? '';
  final answers = <int, FactoryNitSecondLook>{
    for (final nit in matching?.nits ?? const <FactoryNitSecondLook>[])
      nit.index: nit,
  };
  final concerns = <int, double>{};
  final raisedTitles = <String>[];
  if (mode == 'on') {
    for (final index in answers.keys) {
      final answer = answers[index]!;
      if (!answer.raised) continue;
      if (index < 0 || index >= findings.length) continue;
      if (findings[index].severity != 'nit') continue;
      concerns[index] = answer.serious;
    }
  } else if (mode == 'record') {
    for (final (index, finding) in findings.indexed) {
      if (finding.severity != 'nit') continue;
      final answer = answers[index];
      if (answer != null && answer.raised) raisedTitles.add(finding.title);
    }
  }
  return ConvergenceView(
    findings: _openFindings(item, concerns),
    trend: _reviewTrend(item),
    acceptBlocker: _acceptBlocker(item),
    secondLookMode: mode,
    raisedTitles: List.unmodifiable(raisedTitles),
  );
}

/// The latest round's review findings, blocking first, then should-fix, then
/// nit, with a capped finding's stated severity beside it. A nit quick
/// decisions raised comes before the other nits (spec O6), because the person
/// is deciding whether the known findings may ship.
///
/// The order is stable: findings of one severity keep the review's own order,
/// because a review's list is the reviewer's and a re-sort of equals would be
/// this build's opinion rather than the reviewer's.
List<ConvergenceFinding> _openFindings(
  FactoryItem item,
  Map<int, double> concerns,
) {
  final findings = item.rounds.lastOrNull?.review?.findings;
  if (findings == null || findings.isEmpty) return const [];
  final ranked =
      [
        for (final (index, finding) in findings.indexed)
          (index: index, finding: finding, concern: concerns[index]),
      ]..sort((a, b) {
        final bySeverity = _severityRank(a.finding.severity)
            .compareTo(_severityRank(b.finding.severity));
        if (bySeverity != 0) return bySeverity;
        final aRaised = a.concern != null;
        final bRaised = b.concern != null;
        if (aRaised != bRaised) return aRaised ? -1 : 1;
        return a.index.compareTo(b.index);
      });
  return List.unmodifiable([
    for (final entry in ranked)
      ConvergenceFinding(
        title: entry.finding.title,
        path: entry.finding.path ?? '',
        severity: _severityName(entry.finding.severity),
        detail: _reportedDetail(entry.finding),
        concern: entry.concern,
      ),
  ]);
}

/// Blocking, then should-fix, then nit. A severity this build cannot classify
/// ranks with blocking, as it does for the bridge's readiness rule: the finding
/// the factory cannot read must not be the one shown last.
int _severityRank(String severity) => switch (severity) {
  'blocking' => 0,
  'should-fix' => 1,
  'nit' => 2,
  _ => 0,
};

/// The severity as the card reads it, from the same classification the order
/// uses: a severity this build cannot classify is `blocking`.
String _severityName(String severity) => switch (_severityRank(severity)) {
  1 => 'should-fix',
  2 => 'nit',
  _ => 'blocking',
};

/// The severity the reviewer stated when the bridge recorded a different one,
/// in the words design C5 gives: "reported as should-fix". Empty otherwise.
String _reportedDetail(ReviewFinding finding) {
  final reported = finding.reportedSeverity ?? '';
  if (reported.isEmpty || reported == finding.severity) return '';
  return 'reported as $reported';
}

/// The findings a repair has to answer in each complete review under the
/// item's current approval, oldest first (design C3, C5): the trend.
List<int> _reviewTrend(FactoryItem item) {
  if (item.approvals.isEmpty) return const [];
  final revision = item.approvals.last.revision;
  return List.unmodifiable([
    for (final round in item.rounds)
      if (round.approvalRevision == revision &&
          round.review != null &&
          round.review!.outcome == 'complete')
        _blockingCount(round.review!),
  ]);
}

/// The findings of [review] a repair has to answer: every severity but a nit,
/// which is the same count the bridge's reason states (design C3).
int _blockingCount(FactoryReport review) =>
    review.findings.where((finding) => finding.severity != 'nit').length;

/// Why the bridge would refuse an acceptance of [item] now, in its own words,
/// or null when it would take one.
///
/// The three rules are the bridge's (`factoryApplyAcceptance`), in the order it
/// reads them: the latest round's review covers the head under the current
/// approval, it carries no blocking finding, and checks passed on that head.
String? _acceptBlocker(FactoryItem item) {
  final round = item.rounds.lastOrNull;
  if (round == null || !_reviewCovers(item, round)) {
    return latestRoundNotReviewed;
  }
  final review = round.review!;
  if (review.findings.any(_blocksAcceptance)) return blockingFindingOpen;
  if (!_checksPassed(item, round)) return checksNotPassed;
  return null;
}

/// Whether a review carries a finding no person may accept: a blocking one, or
/// any severity this build cannot classify, which fails safe as the bridge's
/// `factoryReviewBlocksAcceptance` does. A nit and a should-fix are accepted.
bool _blocksAcceptance(ReviewFinding finding) =>
    finding.severity != 'should-fix' && finding.severity != 'nit';

/// Whether [round]'s review reports on the head it stands on, under the item's
/// current approval: its own review of that head, or a review a restack carried
/// onto it (design C4; the bridge's `factoryRoundReviewCovers`).
bool _reviewCovers(FactoryItem item, FactoryRound round) {
  if (item.approvals.isEmpty ||
      round.approvalRevision != item.approvals.last.revision) {
    return false;
  }
  final review = round.review;
  if (review == null ||
      review.outcome != 'complete' ||
      !review.inputsAccessible) {
    return false;
  }
  if (review.baseSHA == round.baseSHA && review.headSHA == round.headSHA) {
    return true;
  }
  final carried = round.carriedReviewFrom ?? '';
  return carried.isNotEmpty && review.headSHA == carried;
}

/// Whether checks passed on [round]'s head under the current approval: the
/// bridge's `factoryRoundCIState` and `EvaluateFactoryCI` read as "passed".
bool _checksPassed(FactoryItem item, FactoryRound round) {
  final ci = round.ci;
  if (ci == null || item.approvals.isEmpty || ci.headSHA != round.headSHA) {
    return false;
  }
  if (!ci.complete || ci.headSHA.isEmpty) return false;
  final config = item.approvals.last.config;
  final required = {for (final key in config.expectedChecks) _checkKey(key)};
  if (required.isEmpty && !config.noRequiredCIAcknowledged) return false;
  final seen = <String>{};
  for (final check in ci.checks) {
    if (check.sha != ci.headSHA) return false;
    final key = _checkKey(check.key);
    seen.add(key);
    if (check.status != 'completed') return false;
    switch (check.conclusion) {
      case 'success':
        break;
      case 'skipped' || 'neutral':
        if (required.contains(key)) return false;
      default:
        return false;
    }
  }
  for (final key in required) {
    if (!seen.contains(key)) return false;
  }
  return true;
}

String _checkKey(FactoryCheckKey key) =>
    '${key.kind}\u0000${key.name}\u0000${key.appID}';

/// The exact words a card uses for an acceptance it cannot offer, so the screen
/// matches on them rather than spelling them again (design C5).
const blockingFindingOpen = 'A blocking finding is open';
const checksNotPassed = 'Checks have not passed';
const latestRoundNotReviewed = 'The latest round has not been reviewed';

/// The headline a not-converging stop is drawn with (design C3, C5): the rounds
/// have stopped falling, and another one buys the same repair again.
const notConvergingHeadline = 'Review rounds are not converging';

/// One of the approved revision's settings, in words.
class WorkItemSetting {
  const WorkItemSetting(this.name, this.description, this.value);

  final String name;
  final String description;
  final String value;
}

/// Where a need of a queued item stands (queue spec §4.1, F6 plan 1).
///
/// It is derived from the item the need names, never stored on the item that
/// depends on it: a need that reaches ready, or whose delivery pull request
/// merges, satisfies its dependents the moment it does.
enum NeedState {
  /// The need's own work is done: a dependent may start on it.
  ready,

  /// The need's delivery pull request merged, which is what closes an item
  /// that succeeded.
  merged,

  /// Neither done nor abandoned: a draft, a queued item, or one still working.
  waiting,

  /// It will never satisfy the dependent: it stopped, closed without a merge,
  /// or was deleted.
  failed,
}

/// One item a queued item builds on, as its Plan tab draws it.
class WorkItemNeed {
  const WorkItemNeed({
    required this.id,
    required this.title,
    required this.state,
    this.branch = '',
  });

  final String id;

  /// The need's title, or its id when it recorded none.
  final String title;

  final NeedState state;

  /// The branch the need's work is on, when its item is readable: what a
  /// dependent's pull request records as its base.
  final String branch;

  /// The state in the design system's words.
  String get stateWords => switch (state) {
    NeedState.ready => 'Ready',
    NeedState.merged => 'Merged',
    NeedState.waiting => 'Waiting',
    NeedState.failed => 'Failed',
  };

  /// Whether this need holds the dependent back.
  bool get blocks => state != NeedState.ready && state != NeedState.merged;

  @override
  String toString() => 'WorkItemNeed($id, $state)';
}

/// An item that needs another one, as the needed item's view names it: the
/// title to draw, and the host and id a row opens it by (floor-attention D5's
/// needs and needed by).
class WorkItemDependent {
  const WorkItemDependent({
    required this.host,
    required this.id,
    required this.title,
  });

  final String host;
  final String id;

  /// The dependent's title, or its id when it recorded none.
  final String title;

  @override
  String toString() => 'WorkItemDependent($id, $title)';
}

/// The base a stacked item started on (queue spec §4.2): the branch its
/// delivery pull request is based on, and the needs that base was made from.
///
/// [state] is the bridge's own word — `stacked`, `restacking` or `waiting` —
/// and the line under the Plan tab's "Builds on" block is read from it, so the
/// screen never re-derives what the controller is doing.
class WorkItemStack {
  const WorkItemStack({
    required this.baseBranch,
    required this.kind,
    required this.state,
    required this.needs,
  });

  final String baseBranch;

  /// need | integration | target.
  final String kind;

  /// stacked | restacking | waiting.
  final String state;

  final List<WorkItemNeed> needs;

  /// What the base stands on, in words: the needs' titles, or the branch
  /// itself when the base is the target branch.
  String get subject => needs.isEmpty ? baseBranch : _andList(needs);

  /// The one line under the "Builds on" block: what the item is stacked on,
  /// whether it is being restacked, or what it waits for.
  String get line => switch (state) {
    'restacking' => 'Restacking onto $subject',
    'waiting' => 'Waiting for $subject to be ready',
    _ => 'Based on $subject',
  };

  static String _andList(List<WorkItemNeed> needs) {
    final titles = [for (final need in needs) need.title];
    if (titles.length == 1) return titles.first;
    return '${titles.take(titles.length - 1).join(', ')} and ${titles.last}';
  }
}

/// The state of [need], read from the item it names.
///
/// A need this build cannot read — one that is not in the list it was given —
/// is [NeedState.waiting] rather than failed: a list that has not been read
/// yet, or an item another host owns, is not a need that failed. A merge is
/// checked before the state, because a merge is what closes an item that
/// succeeded (web/bridge/factory_queue.go's `factoryNeedStateOf`).
NeedState needStateOf(FactoryItem? need, {bool merged = false}) {
  if (need == null) return merged ? NeedState.merged : NeedState.waiting;
  if (merged || (need.pRs.isNotEmpty && need.pRs.last.state == 'merged')) {
    return NeedState.merged;
  }
  return switch (need.state) {
    'ready' => NeedState.ready,
    'stopped' || 'closed' || 'discarded' => NeedState.failed,
    _ => NeedState.waiting,
  };
}

/// The words the item's need asks are built with, so the screen matches on
/// them rather than spelling them again (factory-queue decision 4).
const dropNeedLabel = 'Drop this need';
const stopLabel = 'Pause';
const resumeLabel = 'Resume';
const closeLabel = 'Close';
const needFailedAskTitle = 'The work this builds on has stopped';
const pausedAskTitle = 'The work is paused';
const pausedAskBody =
    'Resume it to go on from where it stopped, or close it to end it for '
    'good.';
const needConflictAskTitle = 'The work this builds on has moved';
const retargetAskTitle = 'The pull request has to move to another base';

/// What a `need_failed`, `need_conflict` or `retarget_unavailable` decision is
/// resolved by: dropping a need, or stopping the item.
bool isNeedDecision(String kind) =>
    kind == 'need_failed' ||
    kind == 'need_conflict' ||
    kind == 'retarget_unavailable';

/// What ended an item as a discarded draft: when, by whom, and the note the
/// person left when they gave one.
///
/// The bridge journals a `discarded` event whose message is the reason, or its
/// own "draft discarded" when none was given (factory-authoring 1 D1), so the
/// two are told apart here rather than shown as the person's words.
@immutable
class FactoryDiscard {
  const FactoryDiscard({this.at, required this.who, required this.reason});

  final DateTime? at;

  /// Who discarded it, in the words the activity list uses.
  final String who;

  /// The person's note, or '' when they gave none.
  final String reason;
}

/// The discard that ended [item], or null when it never was one.
FactoryDiscard? _discardedOf(FactoryItem item) {
  for (final event in item.history.reversed) {
    if (event.kind != 'discarded') continue;
    final message = event.message.trim();
    return FactoryDiscard(
      at: DateTime.tryParse(event.at),
      who: whoActed(item, event),
      // The bridge's own fill-in is not the person's note.
      reason: message == 'draft discarded' ? '' : message,
    );
  }
  return null;
}

/// Where a draft's or an approval's plan or spec was read from
/// (factory-authoring 4 D2): the path in the repository, the commit the ref
/// resolved to when it was read, and the ref itself.
///
/// The text is stored beside it, so the line is information about bytes that
/// are already here — the Plan tab shows what was read and where it came from.
@immutable
class WorkItemSource {
  const WorkItemSource({
    required this.path,
    required this.commit,
    required this.ref,
  });

  final String path;
  final String commit;
  final String ref;

  /// The commit as a person reads it: the short form git prints.
  String get shortCommit =>
      commit.length <= 7 ? commit : commit.substring(0, 7);

  /// The one line both places show: "From {path} at {short commit} on {ref}".
  String get line => 'From $path at $shortCommit on $ref';
}

/// [source] as the screen reads it, or null when nothing was recorded.
WorkItemSource? _sourceOf(FactorySource? source) => source == null
    ? null
    : WorkItemSource(path: source.path, commit: source.commit, ref: source.ref);

/// One field a source refresh re-read, as the Plan tab words it
/// (factory-authoring 4 D2).
///
/// It names the field, the commit the draft recorded and the commit it reads
/// now, so the tab says what changed rather than only that something did.
@immutable
class WorkItemSourceRefresh {
  const WorkItemSourceRefresh({
    required this.field,
    required this.oldCommit,
    required this.newCommit,
  });

  /// The field the bridge names: `plan` or `spec`.
  final String field;
  final String oldCommit;
  final String newCommit;

  /// The commit as a person reads it: the short form git prints.
  String get shortCommit =>
      newCommit.length <= 7 ? newCommit : newCommit.substring(0, 7);

  /// The field in the words the tab heads its sections with.
  String get fieldWords => field == 'spec' ? 'Specification' : 'Plan';

  /// What the answer says about this field: "Specification updated to 1a2b3c4".
  String get line => '$fieldWords updated to $shortCommit';
}

/// What a refresh's whole answer says: one line per field that moved, or that
/// nothing had (factory-authoring 4 D2).
///
/// An empty list is not a failure: the bridge compared every recorded file and
/// found each one still holding what the draft stored, so nothing was written.
String refreshNoticeWords(List<WorkItemSourceRefresh> refreshed) =>
    refreshed.isEmpty
    ? 'Already current'
    : [for (final each in refreshed) each.line].join('. ');

/// A work item as its screen draws it: everything the thread needs, read from
/// the wire once here.
///
/// The screen takes this and never the bridge's own type: `ui/` reads `model/`
/// and never touches `client/` (F1's boundary), so the projection lives beside
/// the rules it applies.
class WorkItemView {
  const WorkItemView({
    required this.host,
    required this.id,
    required this.title,
    required this.state,
    required this.stage,
    required this.status,
    this.retryNeedsRounds = true,
    this.retryNeedsMerges = false,
    this.retryBrief = '',
    this.explain,
    required this.endWord,
    required this.lastActive,
    required this.version,
    required this.decisionID,
    required this.decisionKind,
    this.decisionReason = '',
    this.stoppedByCause = false,
    this.stopCause = '',
    this.mergePhase,
    this.listedReady = false,
    this.questionChoices = const [],
    this.criteria = const [],
    required this.workerID,
    required this.revision,
    this.routeChangeBlocked = false,
    required this.baseHash,
    this.branch = '',
    this.createdAt,
    required this.plan,
    required this.spec,
    required this.settings,
    required this.workers,
    required this.checks,
    required this.hasRound,
    this.roundLine,
    this.rounds = const [],
    this.roundCount = 0,
    required this.findings,
    required this.activity,
    required this.now,
    required this.asks,
    this.workerAsks = const [],
    this.awaitedCheck,
    this.optionalCheck,
    required this.proposals,
    this.planChange,
    this.convergence,
    this.merge,
    this.mergeOrder = const MergeOrder.none(baseRef: '', targetBranch: ''),
    this.stackProgress,
    this.runActive = false,
    this.activeMerge,
    this.completionReceipt,
    this.decisionNeedID = '',
    this.needs = const [],
    this.dependents = const [],
    this.stack,
    this.targetBranch = '',
    this.conflict,
    this.discarded,
    this.planFrom,
    this.turns = const [],
    this.specFrom,
    this.leftForPerson = const [],
    this.partOf = '',
    this.projectRoot = '',
    this.acceptanceCriteria = const [],
    this.priority = const PriorityInfo.normal(),
    this.implementerPool = '',
    this.implementerPinned = false,
    this.canSetPriority = false,
    this.blockedQueuedCount = 0,
    this.canSoftStart = false,
    this.ocr,
    this.planSteps = const [],
    this.itemHold,
    this.canHold = false,
    this.stepRunning = false,
    this.waitingOnHeld = '',
    this.shareHold,
  });

  /// Who has this item, or null when nobody does (factory hold D18).
  /// Who builds and who reviews, each with its provider and why.
  final List<WorkItemTurn> turns;

  final HoldView? itemHold;

  /// The provider's daily share hold on this item's next step, when it waits
  /// on one; null for every other hold and when nothing holds it.
  final FactoryHold? shareHold;

  /// The provider's name for a share wait, as a person reads it.
  String get shareProviderName {
    final name = inferenceProviderName(
      (shareHold?.provider ?? '').trim(),
      null,
    );
    return name.isEmpty ? 'the next provider' : name;
  }

  /// Whether the bridge offers *Hold…* on it now.
  final bool canHold;

  /// Whether a step is running, which a new hold waits for or stops (D2).
  final bool stepRunning;

  /// "Waiting for *title*, held by *name*", or empty (D9).
  final String waitingOnHeld;

  /// The approved plan's `## Task N` headings as the Overview checklist
  /// draws them: done where the implementer's commits name a task, stopped at
  /// the first undone step of a stopped item, pending for the rest.
  final List<PlanTaskStep> planSteps;

  /// The newest round's Open Code Review shadow evidence, or null when the
  /// round recorded none — the legacy record, and every project with OCR off.
  /// Shadow evidence is drawn beside the verdict and never as it (factory OCR
  /// D4): it reaches no repair, no pull request and no backlog entry.
  final WorkItemOcr? ocr;

  /// The project root the item belongs to: where its host-advertised
  /// verification profiles are read when a revision is proposed.
  final String projectRoot;

  /// The acceptance criteria the active approval froze (design D4). Empty for
  /// a prose-only plan or an item approved before criteria existed.
  final List<FactoryResolvedAcceptanceCriterion> acceptanceCriteria;

  /// The item's own priority and the effective tier the bridge derived for it
  /// (factory queue priority D2), never re-derived here.
  final PriorityInfo priority;

  /// The host pool the item's implementer draws from, or "" when it pins one
  /// route. Its order says where a priority's work goes.
  final String implementerPool;

  /// Whether a person pinned the implementer to one route. A pinned item's
  /// lists do not decide where it goes.
  final bool implementerPinned;

  /// The pool whose order the priority menu states: "" for a pinned item, which
  /// keeps the plain menu, and for an item on no pool.
  String get ordersPool => implementerPinned ? '' : implementerPool;

  /// Whether the item admits a `set_priority` command (D5): false for an item
  /// that is stopping, stopped, closed or discarded.
  final bool canSetPriority;

  /// How many distinct queued items transitively need this item, from the
  /// bridge's status (blast radius design D1, D2).
  final int blockedQueuedCount;

  /// Whether the bridge offers the deliberate soft start on this queued item's
  /// blocking need head (blast radius design D3).
  final bool canSoftStart;

  /// Whether a stopped item is holding queued work: `needs_input` or
  /// `recovering` with at least one queued dependent (blast radius design D2).
  bool get blocksQueued =>
      (state == 'needs_input' || state == 'recovering') &&
      blockedQueuedCount > 0;

  /// "Blocking N queued items" when [blocksQueued], else empty.
  String get blockingQueuedLabel =>
      blocksQueued ? blockingQueuedWords(blockedQueuedCount) : '';

  /// The conflict with the base the factory found and has not finished
  /// answering, or null: repairing when the factory is resolving it itself.
  final ConflictView? conflict;

  /// What ended this item as a discarded draft, or null when it never was one.
  /// The page a link opens reads it: "Discarded on {date} by {who}", with the
  /// person's note under it (factory-authoring 1 §D4).
  final FactoryDiscard? discarded;

  /// The steps the item's workers could not do and left for a person — a push,
  /// a token, a machine, a live service — in their own words (design D4). The
  /// page lists them under their own heading and a ready item counts them
  /// beside Ready to merge, so nothing is forgotten after the merge.
  final List<String> leftForPerson;

  /// The submission the item was handed over in, by its title, or empty.
  final String partOf;

  /// Where the plan and the spec were read from, when the request named a file
  /// instead of sending text (factory-authoring 4 D2). Null on every draft and
  /// approval composed from inline text, which shows no source line.
  final WorkItemSource? planFrom;
  final WorkItemSource? specFrom;

  /// Reads [item] as [host]'s screen draws it.
  ///
  /// [items] is the repository's own list — every item the host holds — so a
  /// need's state, and which items need this one, are read from the items
  /// themselves rather than guessed. A caller that passes none gets a need
  /// this build cannot read, which is shown as waiting, never as failed.
  ///
  /// [status] is what the bridge derived about the item (legibility D1): the
  /// cause of its stop, the step it continues into, and whether a retry must
  /// grant rounds. Without one the card is built from the item alone, which
  /// keeps today's form.
  ///
  /// [whole] says whether [item] is its whole record rather than a list's
  /// summary: a summary carries the latest round alone, its earlier rounds
  /// placeholders with no content, so the round list is built for a whole
  /// item alone. The line above it reads for both.
  factory WorkItemView.of(
    String host,
    FactoryItem item, {
    List<FactoryItem> items = const [],
    bool held = false,
    FactoryHold? hold,
    FactoryItemStatus? status,
    DateTime? now,
    bool whole = true,
    FactoryWorkerProgress? progress,
    Actor? caller,
    CallerState callerState = CallerState.loading,
    MergePhase? merge,
    FactorySecondLook? secondLook,
    FactoryItemStatus? Function(String itemID)? statusOf,
    List<FactoryProviderPool> pools = const [],
  }) {
    final byID = {for (final each in items) each.id: each};
    final stack = item.stack;
    final approval = item.approvals.isEmpty ? null : item.approvals.last;
    final config = approval?.config ?? item.draft.config;
    final round = item.rounds.isEmpty ? null : item.rounds.last;
    final review = round?.review;
    final mergePhase = mergePhaseOf(item, known: merge);
    return WorkItemView(
      host: host,
      id: item.id,
      projectRoot: item.projectRoot,
      acceptanceCriteria:
          approval?.acceptanceCriteria ??
          const <FactoryResolvedAcceptanceCriterion>[],
      retryNeedsRounds: status?.retryNeedsRounds ?? true,
      retryNeedsMerges: status?.retryNeedsMerges ?? false,
      retryBrief: status?.retryBrief ?? '',
      explain: status?.explain,
      discarded: _discardedOf(item),
      // An approved item reads its approval's record; a draft reads its own.
      // Both were copied from the request when the text was read.
      planFrom: _sourceOf(approval?.planFrom ?? item.draft.planFrom),
      specFrom: _sourceOf(approval?.specFrom ?? item.draft.specFrom),
      title: item.title.trim().isEmpty ? item.id : item.title.trim(),
      state: item.state,
      stage: stageOf(item),
      mergePhase: mergePhase,
      status: mergePhase != null
          ? ThreadStatus.ready
          : statusOfItem(item, held: held),
      endWord: endStateWord(item, held: held, hold: hold),
      lastActive: lastActiveOfItem(item),
      version: item.version,
      decisionID: item.decision?.id ?? '',
      decisionKind: item.decision?.kind ?? '',
      decisionReason: localTimesIn(item.decision?.reason ?? ''),
      stoppedByCause: isStoppedByCause(item, status),
      stopCause: (status?.cause ?? '').trim(),
      listedReady: mergePhase == null && isListedReady(item, status),
      criteria: _criteriaOf(item, approval, round),
      questionChoices: questionChoicesOf(item),
      workerID: workerIDOf(item),
      revision: approval?.revision ?? 0,
      routeChangeBlocked: (item.proposals ?? const <FactoryRevisionProposal>[])
          .any((p) => p.status == 'authorized' && p.routing == 'amend'),
      baseHash: approval?.planHash ?? '',
      branch: item.branch,
      createdAt: DateTime.tryParse(item.createdAt) ?? lastActiveOfItem(item),
      plan: approval?.plan ?? item.draft.plan,
      planSteps: planTaskStepsOf(
        approval?.plan ?? item.draft.plan,
        done: progress != null && progress.known ? progress.tasksDone : null,
        stopped:
            item.state == 'stopped' ||
            item.state == 'stopping' ||
            statusOfItem(item, held: held) == ThreadStatus.failed,
      ),
      spec: approval?.spec ?? item.draft.spec,
      settings: _settings(config, approval, roundLine: roundLineOf(item)),
      turns: workItemTurnsOf(item, config, pools: pools),
      workers: [
        for (final worker in item.workers)
          WorkItemWorker(
            agentID: worker.agentID,
            sessionID: worker.sessionID,
            role: worker.role,
            parked: worker.parked,
            state: workerStateOf(item, worker),
            at: workerTimeOf(item, worker),
            startedAt: workerStartOf(item, worker),
            model: workerModelOf(
              worker.role,
              config,
              status,
              workerAgent: worker.agent ?? '',
            ),
          ),
      ],
      checks: [
        for (final check in round?.ci?.checks ?? const <FactoryCheck>[])
          _check(check),
      ],
      hasRound: round != null,
      roundLine: roundLineOf(item),
      roundCount: item.rounds.length,
      rounds: [
        if (whole)
          for (final each in item.rounds)
            WorkItemRound(
              number: each.number,
              causes: [
                for (final cause in each.causes ?? const <String>[])
                  roundCauseWords(cause),
              ],
            ),
      ],
      // Open Code Review evidence for the round on screen: null on the legacy
      // record and on every project with OCR off, which draws exactly what it
      // drew before (factory OCR D4). The assisted opt-in mode supplies quoted
      // evidence to the reviewer, whose dispositions are shown beside it (D5).
      ocr: ocrOfRound(round, mode: config.ocr?.mode ?? ''),
      findings: [
        for (final (index, finding)
            in (review?.findings ?? const <ReviewFinding>[]).indexed)
          WorkItemFinding(
            finding.title,
            [
              finding.severity,
              if ((finding.path ?? '').isNotEmpty)
                '${finding.path}${(finding.line ?? 0) > 0 ? ':${finding.line}' : ''}',
            ].join(' · '),
            round: round?.number ?? 0,
            // Attribution only: a disposition linked to this retained finding
            // never changes its grade or the backlog reference, and the final
            // findings stay the reviewer's alone (factory OCR D5).
            attribution: [
              for (final disposition
                  in review?.ocrDispositions ?? const <FactoryOCRDisposition>[])
                if ((disposition.finding ?? 0) == index + 1)
                  WorkItemOcrDisposition(
                    runID: (disposition.runID ?? '').trim(),
                    evidenceID: disposition.evidenceID.trim(),
                    status: switch (disposition.status.trim().toLowerCase()) {
                      'confirmed' => 'confirmed',
                      'duplicate' => 'duplicate',
                      'dismissed' => 'dismissed',
                      _ => 'unverified',
                    },
                    reason: (disposition.reason ?? '').trim(),
                    finding: index + 1,
                  ),
            ],
          ),
      ],
      activity: activityOf(item),
      now: nowOf(item, status, now ?? DateTime.now()),
      leftForPerson: item.leftForPerson ?? const [],
      partOf: item.submission?.title.trim() ?? '',
      priority: _priorityOfItem(item, status, byID),
      implementerPool: _implementerPoolOf(item),
      implementerPinned: _implementerPinnedOf(item),
      canSetPriority: !const {
        'stopping',
        'stopped',
        'closed',
        'discarded',
      }.contains(item.state),
      blockedQueuedCount: status?.blockedQueuedCount ?? 0,
      canSoftStart: status?.actions?.contains('soft_start') ?? false,
      conflict: conflictOfItem(item),
      asks: asksOf(
        host,
        item,
        items: items,
        held: held,
        status: status,
        merge: merge,
        statusOf: statusOf,
      ),
      // The requests this item's workers are parked on, as the bridge's
      // derived status reports them. The page answers one where the item is
      // shown, so it is not also a row in [asks] (factory reliability
      // finding 7).
      workerAsks: [
        for (final request in status?.asks ?? const <FactoryWorkerAsk?>[])
          if (request != null) WorkItemWorkerAsk.of(item, request),
      ],
      awaitedCheck: status?.awaitedCheck,
      optionalCheck: status?.optionalCheck,
      convergence: convergenceOf(item, secondLook: secondLook),
      merge: mergeTargetOf(item),
      mergeOrder: mergeOrderOf(item, items: items),
      stackProgress: stackProgressOf(
        item,
        items: items,
        status: statusOf ?? (id) => id == item.id ? status : null,
      ),
      runActive: runActiveOfItem(item),
      activeMerge: activeMergeOf(item),
      completionReceipt: completionReceiptOf(item),
      decisionNeedID: item.decision?.needID ?? '',
      needs: [
        for (final id in item.needs ?? const <String>[]) _needOf(id, byID[id]),
      ],
      dependents: [
        for (final other in items)
          if (other.id != item.id &&
              (other.needs ?? const <String>[]).contains(item.id))
            WorkItemDependent(
              host: host,
              id: other.id,
              title: other.title.trim().isEmpty ? other.id : other.title.trim(),
            ),
      ],
      stack: stack == null
          ? null
          : WorkItemStack(
              baseBranch: stack.baseBranch,
              kind: stack.kind,
              state: stack.state,
              needs: [
                for (final need in stack.needs)
                  _needOf(
                    need.itemID,
                    byID[need.itemID],
                    merged: need.merged ?? false,
                  ),
              ],
            ),
      targetBranch: config.targetBranch,
      proposals: [
        for (final proposal
            in item.proposals ?? const <FactoryRevisionProposal>[])
          'Revision ${proposal.baseRevision + 1} · '
              '${proposal.status.replaceAll('_', ' ')}',
      ],
      planChange: PlanChangeView.of(item),
      itemHold: HoldView.of(
        item,
        status,
        caller: caller,
        callerState: callerState,
      ),
      canHold:
          item.hold == null && (status?.actions?.contains('hold') ?? false),
      stepRunning: item.effects.any((effect) => effect.status == 'dispatched'),
      waitingOnHeld: waitingOnHeldWords(status),
      shareHold: hold != null && (hold.share ?? false) ? hold : null,
    );
  }

  /// One acceptance criterion's evidence, bound to the approved criterion and
  /// the exact candidate: a pass for another head, approval revision, profile
  /// digest or case, or one without a recorded verifier identity, is stale
  /// history and never counts as the current candidate's pass.
  static List<WorkItemCriterion> _criteriaOf(
    FactoryItem item,
    FactoryApproval? approval,
    FactoryRound? round,
  ) {
    final evidence = item.verification ?? const <FactoryCriterionEvidence>[];
    if (evidence.isEmpty) return const [];
    final revision = approval?.revision ?? 0;
    final head = round?.headSHA ?? '';
    final tree = round?.treeSHA ?? '';
    final criteria = {
      for (final criterion
          in approval?.acceptanceCriteria ??
              const <FactoryResolvedAcceptanceCriterion>[])
        criterion.id: criterion,
    };
    var retryAfter = DateTime.utc(1970);
    for (final event in item.history) {
      if (event.kind != 'verification_retry') continue;
      final at = DateTime.tryParse(event.at)?.toUtc();
      if (at != null && at.isAfter(retryAfter)) retryAfter = at;
    }
    final out = <WorkItemCriterion>[];
    for (final ev in evidence) {
      final criterion = criteria[ev.id];
      final observed = DateTime.tryParse(ev.observedAt ?? '')?.toUtc();
      final exact =
          criterion != null &&
          ev.approvalRevision == revision &&
          ev.headSHA == head &&
          ev.treeSHA == tree &&
          ev.profileDigest == criterion.profileDigest &&
          ev.caseID == criterion.caseID &&
          (ev.environment ?? '').trim().isNotEmpty &&
          observed != null &&
          !observed.isBefore(retryAfter);
      final parts = <String>[];
      if ((ev.exitReason ?? '').isNotEmpty) parts.add(ev.exitReason!);
      if ((ev.diagnostic ?? '').isNotEmpty) parts.add(ev.diagnostic!);
      out.add(
        WorkItemCriterion(
          id: ev.id,
          assertion: (ev.assertion ?? '').isNotEmpty ? ev.assertion! : ev.id,
          mode: criterion?.mode ?? ev.mode ?? 'required',
          state: criterionStateOf(ev.verdict),
          stale: !exact,
          reason: parts.join(' · '),
          artifacts: _safeArtifacts(ev.artifacts ?? const []),
        ),
      );
    }
    return out;
  }

  /// Safe artifact references only: bounded relative references with no path
  /// escape, no whitespace and no scheme, so shown links never point outside.
  static List<String> _safeArtifacts(List<String> refs) {
    final out = <String>[];
    for (final raw in refs) {
      final ref = raw.trim();
      if (out.length >= 8 || ref.isEmpty || ref.length > 256) continue;
      if (ref.startsWith('/') ||
          ref.contains('..') ||
          ref.contains('://') ||
          ref.contains(r'\') ||
          RegExp(r'\s').hasMatch(ref)) {
        continue;
      }
      out.add(ref);
    }
    return out;
  }

  /// One need, its state read from the item it names: the item's own copy of
  /// the stack records only that it merged, which is why [merged] is folded in
  /// beside the state the item is in now.
  static WorkItemNeed _needOf(
    String id,
    FactoryItem? need, {
    bool merged = false,
  }) => WorkItemNeed(
    id: id,
    title: need == null || need.title.trim().isEmpty ? id : need.title.trim(),
    state: needStateOf(need, merged: merged),
    branch: need?.branch ?? '',
  );

  final String host;
  final String id;
  final String title;

  /// The bridge's state word, as it reported it.
  final String state;

  final Stage stage;
  final ThreadStatus status;

  /// Whether a retry must grant rounds, as the bridge's status says: the
  /// allowance is spent, so the rounds and profile form is the one path
  /// (factory-legibility D4). With no status this stays true, which is the
  /// form the card had before the status was served.
  final bool retryNeedsRounds;

  /// Whether a retry must grant merges, as the bridge's status says: the
  /// conflict-merge cap is spent, so the retry opens the form that adds
  /// merges (design D3, D7). With no status this is false.
  final bool retryNeedsMerges;

  /// The instruction the bridge suggests for a retry of the item's current
  /// decision: the findings that keep it from converging, or the failure that
  /// stopped it. Empty when there is none. The retry form pre-fills its note
  /// with it, in place of `Continue`.
  final String retryBrief;

  /// The stop told plainly, as the bridge's status served it (factory
  /// decision cards R1), or null when the item holds no decision or the
  /// bridge served none: what happened, its cause, what the factory already
  /// tried, the one command the person should most likely send, and the raw
  /// reason kept for the details disclosure.
  final FactoryExplain? explain;

  /// The word beside the strip for an ending item, or null.
  final String? endWord;

  final DateTime lastActive;

  /// The version a command must name as the one on screen.
  final int version;

  /// The decision the item is blocked on, or "" when it is blocked on none:
  /// what an answer names.
  final String decisionID;

  /// The decision's kind, or "" when there is no decision: which of the two
  /// commands the item waits for (factory decision 7).
  final String decisionKind;

  /// The decision's reason, or "": what the person reads for a stop whose
  /// cause is known, as `verification_failed` names expected behaviour,
  /// actual outcome and next actions (design D4).
  final String decisionReason;

  /// Whether the lists show this item under *Stopped*: the bridge gave it a
  /// cause, and nobody paused it.
  final bool stoppedByCause;

  /// The cause the bridge gave the stop, or "": what the card reads when a
  /// stop carries its own copy beside the served explanation.
  final String stopCause;

  /// Whether the stop is the repository the factory cannot read: the card
  /// keeps the token guidance even when the bridge serves an explanation.
  bool get repositoryUnreadableStop => stopCause == repositoryUnreadableCause;

  /// Whether the lists show this item under *Ready to merge*.
  final bool listedReady;

  /// How far the item's merge has got, or null when none holds it.
  final MergePhase? mergePhase;

  /// The approved acceptance criteria's evidence as the Checks tab draws it
  /// (design D4): stale and current results, each criterion's mode, the
  /// reason when it did not pass, and safe artifact references. It is kept
  /// distinct from the forge's CI verdicts and the review's findings.
  final List<WorkItemCriterion> criteria;

  /// The labels of the choices a question offered, in the worker's order, and
  /// empty for a question that offered none or for a decision of another kind
  /// (factory-question-choices C6).
  ///
  /// The ask's option actions are drawn from these in the same order, so an
  /// option is matched back to its choice by position rather than by reading
  /// the " (recommended)" suffix off its label.
  final List<String> questionChoices;

  /// The agent id an attestation names, or "" (workerIDOf): the worker the
  /// item's last effect names while that effect is still dispatched or
  /// uncertain, and the item's last worker otherwise.
  final String workerID;

  /// The approved revision a plan change is proposed against, and its hash:
  /// a proposal that names a base the item no longer holds is refused rather
  /// than rebased.
  final int revision;

  /// Whether an authorized amendment waits for its safe boundary, so a route
  /// change is refused until it activates or is superseded.
  final bool routeChangeBlocked;
  final String baseHash;

  /// The branch the item's work is on: what the property column names.
  final String branch;

  /// When the item was created, as its record says: what "Started" counts from.
  final DateTime? createdAt;

  final String plan;
  final String spec;

  final List<WorkItemSetting> settings;
  final List<WorkItemWorker> workers;
  final List<WorkItemCheck> checks;

  /// Whether the item has run a round yet: what its checks tab says.
  final bool hasRound;

  /// What the item's rounds were spent on, in the one line a row and the
  /// item panel read: "Repair 2 of 5 · 3 merges · 1 question" (design D7).
  /// Null when the item's rounds record no causes — an item from an older
  /// daemon — which reads as it always did.
  final String? roundLine;

  /// The item's rounds, oldest first, each naming what it was for (design D7):
  /// the item panel's round list. Empty for a summary, whose earlier rounds
  /// are placeholders with no content; only a whole item lists them.
  final List<WorkItemRound> rounds;

  /// How many rounds the item has run: a whole item's rounds, or the count a
  /// summary carries, which its placeholder rounds stand for (design D7).
  final int roundCount;

  final List<WorkItemFinding> findings;
  final List<ActivityEntry> activity;

  /// What the item is doing now, in the order the Now block draws it
  /// (factory-legibility D6): the step, the step it continues into, its pull
  /// request, the work the worker still holds, and the worker itself.
  final List<NowRow> now;

  /// What it waits on a person for, pinned above its activity.
  final List<Ask> asks;

  /// The requests this item's workers are parked on, as the bridge's derived
  /// status reports them, in its order. They are drawn where the item is
  /// shown, not as rows of [asks] (factory reliability finding 7).
  final List<WorkItemWorkerAsk> workerAsks;

  /// The check outside Marshal that waits for the person's decision, when the
  /// bridge's status names one (spec W5).
  final FactoryAwaitedCheck? awaitedCheck;

  /// The pending check this item's plan does not expect, when that is all the
  /// item waits for (spec N3).
  final FactoryOptionalCheck? optionalCheck;

  /// The reviewed pull request its merge names, or null when the item holds
  /// no open one. A merge with no identity is drawn disabled rather than
  /// offered and refused (F6 decision 5).
  final MergeTarget? merge;

  /// What the item's merge waits for, in the bridge's own order rule: the
  /// needs whose merges come first, or the retarget the bridge does by itself
  /// (factory reliability 10). It is [MergeOrder.none] for an item that lands
  /// on the target branch, which is the ordinary case.
  final MergeOrder mergeOrder;

  /// Where the stack merge the item is part of stands, read from every item
  /// it covers, or null when it is in none.
  final StackProgress? stackProgress;

  /// Whether the item's own run still has a worker in a turn, judged from the
  /// item the way the bridge judges it ([runActiveOfItem]). A merge asks what
  /// happens to that run, and offers stopping it first; with none in flight the
  /// merge finishes the item and asks nothing (factory reliability, finding 3).
  final bool runActive;

  /// The merge batch currently running on the bridge, or null when none is
  /// active.
  final ActiveMerge? activeMerge;

  /// The completed merge or completion outcome, or null while open with no
  /// finished merge batch.
  final CompletionReceipt? completionReceipt;

  /// The need a `need_failed` decision names, or "": what "Drop this need"
  /// takes, read from the decision's own field rather than its prose.
  final String decisionNeedID;

  /// What this item builds on, in the order the item lists them (queue spec
  /// §4.1), each need's state read from the item it names.
  final List<WorkItemNeed> needs;

  /// The items that need this one, each with the id it opens by: what a
  /// dependent waits for is this item's own work, and a row for it opens that
  /// dependent the same way a need's row opens the need (floor-attention D5).
  final List<WorkItemDependent> dependents;

  /// The titles of the items that need this one, in the order [dependents]
  /// names them.
  List<String> get neededBy => [for (final each in dependents) each.title];

  /// The base this item started on, when it needs other work (queue spec
  /// §4.2); null for an item that stands on the target branch alone.
  final WorkItemStack? stack;

  /// The branch the pull request lands on, as the approved revision froze it.
  final String targetBranch;

  /// Its proposed plan revisions, in words.
  final List<String> proposals;

  /// The plan change waiting for the person — the approved plan against the
  /// proposed one, how the assessment ended, and who proposed it and when —
  /// or null when the item carries none in play (plan change review plan,
  /// task 2).
  final PlanChangeView? planChange;

  /// What the card shows when it stopped on known findings (design C5): the
  /// review's open findings, the trend of the rounds, and whether the bridge
  /// would take an acceptance now. Null for an item that stopped on anything
  /// else.
  final ConvergenceView? convergence;

  /// The need this item's pull request waits for before it can merge: the
  /// need whose branch its base is, when that is not the target branch.
  ///
  /// A pull request based on a need's branch merges into that branch, so the
  /// need's own merge comes first. Null when the item lands on the target
  /// branch, which is the ordinary case and needs no replacement action.
  WorkItemNeed? mergeAfter() {
    final base = merge?.baseRef ?? '';
    if (base.isEmpty || base == targetBranch) return null;
    for (final need in needs) {
      if (need.branch.isNotEmpty && need.branch == base) return need;
    }
    // The stack knows which needs the base was made from: an integration base
    // is several needs' heads, and the first of them that has not merged is
    // what still has to land.
    final stack = this.stack;
    if (stack != null) {
      for (final need in stack.needs) {
        if (need.blocks) return need;
      }
    }
    // Nothing this build can read matches the base, so the item has no need
    // it can name: the merge is left as it was rather than replaced by a
    // guess.
    return null;
  }

  /// The stage alone, in the design system's words: no end word, which the
  /// status chip beside it already says.
  String get stageName {
    if (decisionKind == 'delivery_decision') return 'Merged';
    return switch (stage) {
      Stage.plan => 'Planning',
      Stage.implement => 'Implementing',
      Stage.checks => stageWordsOfChecks,
      Stage.review =>
        checksRunBesideReviewOf(state, checks.map((check) => check.state))
            ? reviewingWithChecksWords
            : 'Reviewing',
      Stage.ready => 'Ready for review',
    };
  }

  /// The stage in the design system's words, with the end word beside it.
  String get stageWords {
    // A merged delivery waits on the person, whatever step it merged from:
    // saying "Implementing" would read as the run going on by itself
    // (factory reliability, finding 3).
    if (decisionKind == 'delivery_decision') return deliveryStageWords;
    final words = switch (stage) {
      Stage.plan => 'Planning',
      Stage.implement => 'Implementing',
      Stage.checks => stageWordsOfChecks,
      // The reviewer runs while the checks of the head it reads may still be
      // running, so the strip says both (design C3, decision 5).
      Stage.review =>
        checksRunBesideReviewOf(state, checks.map((check) => check.state))
            ? reviewingWithChecksWords
            : 'Reviewing',
      Stage.ready => 'Ready for review',
    };
    final end = endWord;
    if (end != null) return '$words · $end';
    if (state == 'needs_input') return '$words · Needs you';
    // A conflict the factory is resolving is what the item is doing, not the
    // checks it waits for after it.
    if (conflict?.state == ConflictState.repairing) {
      return '$words · Resolving a conflict';
    }
    if (activeMerge != null) return '$words · Merging';
    if (completionReceipt != null) {
      return '$words · ${completionReceipt!.merged ? 'Merged' : 'Complete'}';
    }
    return words;
  }

  static List<WorkItemSetting> _settings(
    FactoryConfig config,
    FactoryApproval? approval, {
    String? roundLine,
  }) => [
    WorkItemSetting('Repository', 'What the work is on', config.repoID),
    WorkItemSetting(
      'Target branch',
      'What the pull request lands on',
      config.targetBranch,
    ),
    WorkItemSetting(
      'Where it runs',
      config.native ? 'On this host' : 'In a workspace',
      config.native
          ? 'Native'
          : (config.workspace.isEmpty ? 'Workspace' : config.workspace),
    ),
    WorkItemSetting(
      'Rounds',
      'How many repair rounds it may take',
      roundLine ?? '${config.maxRounds}',
    ),
    WorkItemSetting(
      'Expected checks',
      'What must pass before it is ready',
      config.expectedChecks.isEmpty
          ? 'None required'
          : config.expectedChecks.map((check) => check.name).join(', '),
    ),
    WorkItemSetting(
      'Pre-push check',
      'Runs in the checkout before a round is pushed; a failure goes straight '
          'back to the implementer',
      _prePushCheck(config.prePushCheck),
    ),
    if (approval != null)
      WorkItemSetting(
        'Approved revision',
        'The settings the workers were started with',
        '${approval.revision}',
      ),
  ];

  /// The project's own pre-push check as one read-only line: the command, and
  /// the bound it runs under when the project stated one. A project that names
  /// none pushes exactly as it always did (design C4).
  static String _prePushCheck(FactoryPrePushCheck? check) {
    if (check == null || check.command.isEmpty) return 'None';
    final command = check.command.join(' ');
    final bound = check.timeoutSeconds;
    return bound == null || bound <= 0
        ? command
        : '$command · ${bound}s timeout';
  }

  /// One wire check in the model's vocabulary: only a finished conclusion can
  /// pass or fail, and anything else is still on its way.
  static WorkItemCheck _check(FactoryCheck check) => WorkItemCheck(
    check.key.name.isEmpty ? check.id : check.key.name,
    checkStateOf(check),
  );
}
