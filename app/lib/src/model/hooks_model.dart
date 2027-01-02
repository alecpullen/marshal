import 'dart:async';

// The fixture constructor's named parameters assign private fields, which
// Dart cannot spell as initializing formals.
// ignore_for_file: prefer_initializing_formals

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeUnreachable, Unauthorized;
import 'fleet_store.dart' show describeFailure;

// The generated hook wire types reach the UI through this model, as the
// transcript's wire types reach it through stack_store.dart.
export '../client/contract.g.dart'
    show
        BlockedCompletion,
        HookActivity,
        HookCheck,
        HookDefinition,
        HookEvidence,
        HookInfo,
        HookResult,
        HookSelection,
        HookTotals,
        HooksReply,
        HooksRequest,
        HookTrustDecision;

/// Actions that change the host's hook configuration or consent state. While
/// the model holds a stale view, these are not sent until a list refreshes it.
const _hookWrites = {'save', 'toggle', 'review', 'test', 'retry'};

/// Whether a hook waits for the owner's review: a changed or new definition,
/// or an approval word that says so. Shared by the thread header's count and
/// the pane's "Needs review" group so the two never disagree.
bool isHookReview(HookInfo hook) {
  const states = {'needs_approval', 'changed'};
  final approval = (hook.approval ?? '').trim().toLowerCase();
  return states.contains(hook.state) || approval == 'changed';
}

/// One agent's hook management state (§8): the list, the inspected hook, the
/// result of a preview, test, activity read or retry, and whether the view is
/// stale or unavailable.
///
/// It is one model per (host, agent): nothing in it is shared between hosts,
/// so approvals for one agent never appear on another.
class HooksModel extends ChangeNotifier {
  HooksModel(BridgeClient client, this.agentId) : _client = client;

  /// A model holding fixture state for screen tests and the gallery: it
  /// sends nothing and notifies no one.
  HooksModel.fixture({
    String agentId = 'fixture',
    HooksReply? listing,
    HooksReply? detail,
    HooksReply? result,
    bool busy = false,
    bool stale = false,
    bool unavailable = false,
    String? error,
    String? errorCode,
    String? errorAction,
    String? errorKey,
  }) : _client = null,
       agentId = agentId,
       _listing = listing,
       _detail = detail,
       _result = result,
       _busy = busy,
       _stale = stale,
       _unavailable = unavailable,
       _error = error,
       _errorCode = errorCode,
       _errorAction = errorAction,
       _errorKey = errorKey;

  final BridgeClient? _client;

  /// The agent whose session serves these actions.
  final String agentId;

  HooksReply? _listing;
  HooksReply? _detail;
  HooksReply? _result;
  bool _busy = false;
  bool _stale = false;
  bool _unavailable = false;
  String? _error;
  String? _errorCode;
  String? _errorAction;
  String? _errorKey;
  bool _disposed = false;

  /// The structured code of the last failed action, or null.
  String? get errorCode => _errorCode;

  /// The action that produced the last failure, or null.
  String? get errorAction => _errorAction;

  /// For a failed preview or test, the `source:id` it concerned, or null.
  String? get errorKey => _errorKey;

  /// The last authoritative list.
  HooksReply? get listing => _listing;

  /// The last inspected hook.
  HooksReply? get detail => _detail;

  /// The last preview, test, activity or retry answer.
  HooksReply? get result => _result;

  /// True while one action is in flight.
  bool get busy => _busy;

  /// True when the held list may no longer be authoritative (configuration
  /// changed, or the connection was lost): writes wait for a refresh.
  bool get stale => _stale;

  /// True when the last action was refused as unavailable or denied.
  bool get unavailable => _unavailable;

  /// The last failure, in plain words.
  String? get error => _error;

  String? get revision =>
      _listing?.revision ?? _detail?.revision ?? _result?.revision;
  bool get enabled => _listing?.enabled ?? _result?.enabled ?? true;
  String get visibility =>
      _listing?.visibility ?? _result?.visibility ?? 'normal';
  int get maxContinuations =>
      _listing?.maxContinuations ?? _result?.maxContinuations ?? 1;
  List<HookInfo> get hooks => _listing?.items ?? const [];
  List<String> get diagnostics => _listing?.diagnostics ?? const [];

  /// How many listed hooks wait for the owner's review.
  int get reviewCount => hooks.where(isHookReview).length;

  HookInfo? get inspected => _detail?.items?.firstOrNull;

  List<HookActivity> get activity =>
      _result?.activity ?? _listing?.activity ?? const [];
  HookTotals? get totals => _result?.totals ?? _listing?.totals;
  BlockedCompletion? get blockedCompletion =>
      _result?.blockedCompletion ??
      _listing?.blockedCompletion ??
      _detail?.blockedCompletion;

  /// The blocked turn the pane should read when it opens, if the thread's
  /// transcript holds one. List replies never carry blocked completion; only
  /// an activity read naming the turn does.
  String? _blockedTurnID;
  String? get blockedTurnID => _blockedTurnID;

  void noteBlockedTurn(String? turnID) {
    final next = (turnID ?? '').trim().isEmpty ? null : turnID!.trim();
    if (next == _blockedTurnID) return;
    _blockedTurnID = next;
    // The transcript is authoritative: a block that is gone (or a different
    // turn's block) must not linger as a card and a Retry button.
    final held = blockedCompletion;
    if (held != null && (next == null || held.turnID.trim() != next)) {
      _clearBlocked();
    }
    _notify();
  }

  /// A request from a transcript widget for the Hooks pane to open (and,
  /// when [id] is set, show that hook). The screen listens and opens the pane,
  /// which consumes this with [clearOpenRequest].
  ({String? source, String? id})? _openRequest;
  int _openGeneration = 0;

  ({String? source, String? id})? get openRequest => _openRequest;

  /// Bumped on every [requestOpen], so a pane already on screen can tell a
  /// fresh request from the one it consumed.
  int get openGeneration => _openGeneration;

  void requestOpen({String? source, String? id}) {
    _openRequest = (source: source, id: id);
    _openGeneration++;
    _notify();
  }

  void clearOpenRequest() {
    _openRequest = null;
  }

  /// Sends one management action. A second call while one is in flight is
  /// dropped, and an answer after [dispose] changes nothing and notifies
  /// nobody.
  Future<void> send(HooksRequest request) async {
    await submit(request);
  }

  /// Sends one action and reports whether it was accepted: false means it was
  /// dropped because another action was in flight, the model was disposed, or
  /// no client is bound.
  Future<bool> submit(HooksRequest request) async {
    if (_busy || _disposed) return false;
    final client = _client;
    if (client == null) return false;
    if (_stale && _hookWrites.contains(request.action)) {
      _error = 'The hooks changed. Refresh before changing them.';
      _errorCode = 'changed';
      _errorAction = request.action;
      _errorKey = _requestKey(request);
      _unavailable = false;
      _notify();
      return true;
    }
    final prepared = _prepare(request);
    _busy = true;
    _error = null;
    _errorCode = null;
    _errorAction = null;
    _errorKey = null;
    _unavailable = false;
    _notify();
    HooksReply reply;
    try {
      reply = await client.hooks(agentId, prepared);
    } catch (error) {
      if (_disposed) return true;
      _error = describeFailure(error);
      _errorCode = error is Unauthorized ? 'unauthorized' : null;
      _errorAction = prepared.action;
      _errorKey = _requestKey(prepared);
      _unavailable = error is BridgeUnreachable;
      if (error is BridgeUnreachable) _stale = true;
      _busy = false;
      _notify();
      return true;
    }
    if (_disposed) return true;
    _apply(prepared, reply);
    if (reply.errorCode == null || reply.errorCode!.isEmpty) {
      if (prepared.action == 'save' ||
          prepared.action == 'toggle' ||
          prepared.action == 'review') {
        final item = _detail?.items?.firstOrNull;
        if (item != null) {
          try {
            final detail = await client.hooks(
              agentId,
              HooksRequest(action: 'inspect', source: item.source, id: item.id),
            );
            if (_disposed) return true;
            if (detail.errorCode == null || detail.errorCode!.isEmpty) {
              _detail = detail;
            }
          } catch (_) {
            // The write itself succeeded; the inspected copy stays as read.
          }
        }
      }
    }
    if (_disposed) return true;
    _busy = false;
    _notify();
    return true;
  }

  static String? _requestKey(HooksRequest request) {
    final action = request.action;
    if (action != 'preview' && action != 'test') return null;
    return '${request.source ?? ''}:${request.id ?? ''}';
  }

  void _apply(HooksRequest request, HooksReply reply) {
    final action = request.action;
    final code = reply.errorCode?.trim() ?? '';
    final isResultAction =
        action == 'preview' ||
        action == 'test' ||
        action == 'activity' ||
        action == 'retry';
    if (code.isNotEmpty) {
      _errorCode = code;
      _errorAction = action;
      _errorKey = _requestKey(request);
      // A per-hook refusal (a test on an inactive hook) is not the agent
      // refusing management itself.
      _unavailable =
          code == 'unavailable' || (code == 'denied' && action != 'test');
      final reason = reply.reason?.trim() ?? '';
      final diagnostics = reply.diagnostics ?? const <String>[];
      _error = reason.isNotEmpty
          ? reason
          : diagnostics.isNotEmpty
          ? diagnostics.join('\n')
          : 'The hook action failed ($code).';
      if (code == 'changed') _stale = true;
      if (isResultAction) {
        switch (action) {
          case 'retry':
            if ((code == 'invalid' || code == 'changed') &&
                reply.blockedCompletion == null) {
              // The turn no longer blocks: the old card must not persist.
              _clearBlocked();
            } else if (reply.blockedCompletion != null ||
                reply.result != null ||
                reply.activity != null ||
                reply.totals != null) {
              _result = _mergeResult(_result, reply, action, request);
            }
          case 'test':
          case 'preview':
            if (reply.result != null) {
              _result = _mergeResult(_result, reply, action, request);
            } else if (_result?.result != null) {
              // A refused preview or test evaluated nothing: the previous
              // sample result must not sit under this action's error.
              _result = _copy(_result!, clearResult: true);
            }
          case 'activity':
            if (reply.activity != null ||
                reply.totals != null ||
                reply.blockedCompletion != null) {
              _result = _mergeResult(_result, reply, action, request);
            }
        }
      }
      return;
    }
    _error = null;
    _errorCode = null;
    _errorAction = null;
    _errorKey = null;
    _unavailable = false;
    // Only a list replaces the authoritative view, so only a list lifts the
    // stale gate. A successful inspect or preview leaves writes inhibited
    // until the list itself is refreshed.
    if (action == 'list') _stale = false;
    switch (action) {
      case 'list':
      case 'save':
      case 'toggle':
      case 'review':
        _listing = reply;
      case 'inspect':
        _detail = reply;
        if (reply.items?.isNotEmpty == true) {
          final item = reply.items!.first;
          final items = _listing?.items;
          if (items != null) {
            _listing = HooksReply(
              revision: reply.revision ?? _listing?.revision,
              visibility: reply.visibility ?? _listing?.visibility,
              enabled: reply.enabled,
              maxContinuations: reply.maxContinuations,
              items: [
                for (final existing in items)
                  if (existing.source == item.source && existing.id == item.id)
                    item
                  else
                    existing,
              ],
              diagnostics: reply.diagnostics ?? _listing?.diagnostics,
              activity: _listing?.activity,
              totals: _listing?.totals,
              blockedCompletion: _listing?.blockedCompletion,
            );
          }
        }
      case 'retry':
        _result = _mergeResult(_result, reply, 'retry', request);
        // A retry that no longer reports a blocked completion cleared it: the
        // listing and detail copies must not keep the old card alive through
        // the getter's fallback.
        if (reply.blockedCompletion == null) {
          if (_listing != null) {
            _listing = _copy(_listing!, clearBlocked: true);
          }
          if (_detail != null) {
            _detail = _copy(_detail!, clearBlocked: true);
          }
        }
      case 'preview':
      case 'test':
      case 'activity':
        _result = _mergeResult(_result, reply, action, request);
      default:
        if (reply.items != null) _listing = reply;
        if (reply.result != null) {
          _result = _mergeResult(_result, reply, action, request);
        }
    }
  }

  void _clearBlocked() {
    if (_result != null) _result = _copy(_result!, clearBlocked: true);
    if (_listing != null) _listing = _copy(_listing!, clearBlocked: true);
    if (_detail != null) _detail = _copy(_detail!, clearBlocked: true);
  }

  /// Clears an `invalid` refusal from an activity read when the session no
  /// longer retains that turn: the automatic read means "no blocked
  /// completion", not a page-level error. Any other refusal (including a turn
  /// the session still has but is not blocked) stays for the pane to show and
  /// retry.
  void clearActivityInvalid() {
    if (_errorAction != 'activity' || _errorCode != 'invalid') return;
    final message = (_error ?? '').toLowerCase();
    if (!message.contains('not retained')) return;
    _error = null;
    _errorCode = null;
    _errorAction = null;
    _errorKey = null;
    _unavailable = false;
    _notify();
  }

  /// Keeps the disjoint fields of the Go replies apart: activity carries
  /// activity and totals, preview and test carry the sample result, and retry
  /// carries the blocked completion. A later reply of one kind must not erase
  /// another kind's held data.
  static HooksReply _mergeResult(
    HooksReply? previous,
    HooksReply reply,
    String action, [
    HooksRequest? request,
  ]) {
    final old = previous;
    var result = old?.result;
    var activity = old?.activity;
    var totals = old?.totals;
    var blocked = old?.blockedCompletion;
    switch (action) {
      case 'preview':
      case 'test':
        result = reply.result ?? result;
      case 'activity':
        final incoming = reply.activity ?? const <HookActivity>[];
        final scoped = (request?.turnID ?? '').trim().isNotEmpty;
        if (scoped && activity != null) {
          // A turn-scoped read is a subset of the retained activity: merging
          // it keeps a full read, its totals and the Activity tab intact.
          activity = _mergeActivity(activity, incoming);
        } else {
          activity = incoming;
          // A scoped read's totals count one turn, not the retained records,
          // so they only fill in when no full read has supplied totals.
          if (!scoped || totals == null) {
            totals = reply.totals ?? totals;
          }
        }
        blocked = reply.blockedCompletion ?? blocked;
      case 'retry':
        blocked = reply.blockedCompletion;
      default:
        result = reply.result ?? result;
        activity = reply.activity ?? activity;
        totals = reply.totals ?? totals;
        blocked = reply.blockedCompletion ?? blocked;
    }
    return HooksReply(
      revision: reply.revision ?? old?.revision,
      visibility: reply.visibility ?? old?.visibility,
      errorCode: reply.errorCode,
      reason: reply.reason,
      enabled: reply.enabled,
      maxContinuations: reply.maxContinuations,
      items: reply.items ?? old?.items,
      diagnostics: reply.diagnostics ?? old?.diagnostics,
      result: result,
      activity: activity,
      totals: totals,
      blockedCompletion: blocked,
    );
  }

  /// Joins two activity lists by `(turnId, source, id, event, step)`, keeping
  /// a later record for the same key in its original position. The source
  /// stays in the key: a global hook and a project hook may share an ID and
  /// fire on the same turn, event and step.
  static List<HookActivity> _mergeActivity(
    List<HookActivity> existing,
    List<HookActivity> incoming,
  ) {
    String keyOf(HookActivity a) =>
        '${a.turnID}|${a.source}|${a.id}|${a.event}|${a.step}';
    final map = <String, HookActivity>{
      for (final record in existing) keyOf(record): record,
    };
    for (final record in incoming) {
      map[keyOf(record)] = record;
    }
    return map.values.toList();
  }

  static HooksReply _copy(
    HooksReply reply, {
    bool clearBlocked = false,
    bool clearResult = false,
  }) => HooksReply(
    revision: reply.revision,
    visibility: reply.visibility,
    errorCode: reply.errorCode,
    reason: reply.reason,
    enabled: reply.enabled,
    maxContinuations: reply.maxContinuations,
    items: reply.items,
    diagnostics: reply.diagnostics,
    result: clearResult ? null : reply.result,
    activity: reply.activity,
    totals: reply.totals,
    blockedCompletion: clearBlocked ? null : reply.blockedCompletion,
  );

  /// Fills the current revision on writes and the blocked turn on retry.
  HooksRequest _prepare(HooksRequest request) {
    final rev = request.revision ?? revision;
    final action = request.action;
    final needsRev =
        action == 'save' ||
        action == 'toggle' ||
        action == 'review' ||
        action == 'retry';
    final turn = request.turnID ?? blockedCompletion?.turnID;
    if ((!needsRev || rev == null || request.revision != null) &&
        (action != 'retry' || request.turnID != null)) {
      return request;
    }
    return HooksRequest(
      action: action,
      source: request.source,
      id: request.id,
      scope: request.scope,
      revision: request.revision ?? (needsRev ? rev : null),
      turnID: request.turnID ?? (action == 'retry' ? turn : null),
      eventJSON: request.eventJSON,
      definition: request.definition,
      enabled: request.enabled,
      visibility: request.visibility,
      maxContinuations: request.maxContinuations,
      hookSelections: request.hookSelections,
    );
  }

  Future<void> list() => send(const HooksRequest(action: 'list'));

  Future<void> inspect(String source, String id) =>
      send(HooksRequest(action: 'inspect', source: source, id: id));

  Future<void> validate(String scope, HookDefinition definition) => send(
    HooksRequest(action: 'validate', scope: scope, definition: definition),
  );

  Future<void> save(String scope, HookDefinition definition) =>
      send(HooksRequest(action: 'save', scope: scope, definition: definition));

  Future<void> saveGlobal({
    bool? enabled,
    String? visibility,
    int? maxContinuations,
  }) => send(
    HooksRequest(
      action: 'save',
      scope: 'global',
      enabled: enabled,
      visibility: visibility,
      maxContinuations: maxContinuations,
    ),
  );

  Future<void> toggle({
    required String source,
    required String id,
    required bool enabled,
    String scope = 'personal',
  }) => send(
    HooksRequest(
      action: 'toggle',
      source: source,
      id: id,
      scope: scope,
      enabled: enabled,
    ),
  );

  Future<void> review(
    List<HookSelection> selections, {
    bool permanent = true,
  }) => send(
    HooksRequest(
      action: 'review',
      scope: permanent ? 'permanent' : 'session',
      hookSelections: selections,
    ),
  );

  Future<void> preview({
    required String source,
    required String id,
    required String eventJson,
  }) => send(
    HooksRequest(
      action: 'preview',
      source: source,
      id: id,
      eventJSON: eventJson,
    ),
  );

  Future<void> test({
    required String source,
    required String id,
    required String eventJson,
  }) => send(
    HooksRequest(action: 'test', source: source, id: id, eventJSON: eventJson),
  );

  Future<void> loadActivity({String? turnID, String? source, String? id}) =>
      send(
        HooksRequest(
          action: 'activity',
          turnID: turnID,
          source: source,
          id: id,
        ),
      );

  Future<void> retry({String? turnID}) =>
      send(HooksRequest(action: 'retry', turnID: turnID));

  void _notify() {
    if (!_disposed) notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}
