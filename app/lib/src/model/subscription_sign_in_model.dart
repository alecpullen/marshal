import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'fleet_store.dart' show describeFailure;

export '../client/contract.g.dart' show ProviderSignIn;

/// One provider's sign-in on one host, as its sheet draws it.
class SubscriptionSignInModel extends ChangeNotifier {
  SubscriptionSignInModel(
    this._client, {
    required this.name,
    DateTime Function()? now,
    this.pollEvery = const Duration(seconds: 2),
  }) : _now = now ?? DateTime.now;

  /// A model holding a fixed answer, for a screen fixture or a test: the
  /// gallery and widget tests that only draw one state never reach a host.
  SubscriptionSignInModel.fixture({
    ProviderSignIn? signIn,
    String? failure,
    this.name = '',
    DateTime Function()? now,
  }) : _client = null,
       pollEvery = const Duration(seconds: 2),
       _now = now ?? DateTime.now,
       // ignore: prefer_initializing_formals
       _signIn = signIn,
       // ignore: prefer_initializing_formals
       _failure = failure;

  final BridgeClient? _client;

  /// The provider this sign-in belongs to.
  final String name;

  /// How often a waiting sign-in asks the host where it stands.
  final Duration pollEvery;

  final DateTime Function() _now;

  ProviderSignIn? _signIn;
  String? _failure;
  Timer? _timer;
  var _polling = false;
  var _starting = false;
  var _cancelRequested = false;
  var _disposed = false;

  /// Where the sign-in stands, or null before anything was asked.
  ProviderSignIn? get signIn => _signIn;

  /// How long until the code runs out; null when nothing is waiting and never
  /// below zero.
  Duration? get left {
    final current = _signIn;
    if (current == null || current.state != 'waiting') return null;
    final expiresAt = current.expiresAt;
    if (expiresAt == null || expiresAt.isEmpty) return null;
    final at = DateTime.tryParse(expiresAt);
    if (at == null) return null;
    final remaining = at.difference(_now());
    return remaining.isNegative ? Duration.zero : remaining;
  }

  /// A request to the host that failed, in words.
  String? get failure => _failure;

  /// Starts a sign-in, or asks for a new code when the last one ran out.
  Future<void> start() async {
    final client = _client;
    if (client == null) return;
    _starting = true;
    _cancelRequested = false;
    try {
      final answer = await client.startProviderSignIn(name);
      _starting = false;
      if (_disposed || _cancelRequested) {
        // The sheet closed or the person cancelled while the host was
        // waiting for a code: end that sign-in on the host instead of
        // leaving it running where nobody can see the code.
        if (answer.state == 'waiting') {
          try {
            final ended = await client.endProviderSignIn(name);
            if (!_disposed) {
              _cancelRequested = false;
              _signIn = ended;
              _failure = null;
              notifyListeners();
            }
          } catch (error) {
            if (!_disposed) {
              _cancelRequested = false;
              _failure = describeFailure(error);
              notifyListeners();
            }
          }
        } else if (!_disposed) {
          _cancelRequested = false;
          _signIn = answer;
          _failure = null;
          _syncPoll();
          notifyListeners();
        }
        return;
      }
      _signIn = answer;
      _failure = null;
      _syncPoll();
      notifyListeners();
    } catch (error) {
      _starting = false;
      if (_disposed) return;
      _cancelRequested = false;
      _failure = describeFailure(error);
      notifyListeners();
    }
  }

  /// Ends a waiting sign-in on the host. Safe to call in any state, and it
  /// leaves a signed-in provider alone.
  Future<void> cancel() async {
    final client = _client;
    if (client == null) {
      _stopPoll();
      return;
    }
    if (_starting && _signIn?.state != 'waiting') {
      // A start is still in flight; end what it leaves waiting when it
      // answers.
      _cancelRequested = true;
      _stopPoll();
      return;
    }
    final current = _signIn;
    if (current == null || current.state != 'waiting') {
      _stopPoll();
      return;
    }
    _stopPoll();
    try {
      final answer = await client.endProviderSignIn(name);
      if (_disposed) return;
      _signIn = answer;
      _failure = null;
      notifyListeners();
    } catch (error) {
      if (_disposed) return;
      _failure = describeFailure(error);
      notifyListeners();
    }
  }

  /// Reads the current state once, for a caller that opens the sheet on a
  /// sign-in already in flight.
  Future<void> refresh() async {
    final client = _client;
    if (client == null) return;
    try {
      final answer = await client.providerSignIn(name);
      if (_disposed) return;
      _signIn = answer;
      _failure = null;
      _syncPoll();
      notifyListeners();
    } catch (error) {
      if (_disposed) return;
      _failure = describeFailure(error);
      notifyListeners();
    }
  }

  @override
  void addListener(VoidCallback listener) {
    super.addListener(listener);
    _syncPoll();
  }

  @override
  void removeListener(VoidCallback listener) {
    super.removeListener(listener);
    if (!hasListeners) _stopPoll();
  }

  @override
  void dispose() {
    _disposed = true;
    if (_starting) _cancelRequested = true;
    _stopPoll();
    final client = _client;
    if (!_starting && client != null && _signIn?.state == 'waiting') {
      // Closing the sheet ends a waiting sign-in on the host; one that was
      // already approved is left signed in. A start still in flight ends
      // its own sign-in when it answers.
      unawaited(client.endProviderSignIn(name).catchError((_) => _signIn!));
    }
    super.dispose();
  }

  /// Starts or stops the poll: only while waiting and only while somebody is
  /// listening.
  void _syncPoll() {
    if (_disposed || !hasListeners || _signIn?.state != 'waiting') {
      _stopPoll();
      return;
    }
    _timer ??= Timer.periodic(pollEvery, (_) => unawaited(_poll()));
  }

  void _stopPoll() {
    _timer?.cancel();
    _timer = null;
  }

  Future<void> _poll() async {
    final client = _client;
    if (_polling || _disposed || client == null) return;
    _polling = true;
    try {
      final answer = await client.providerSignIn(name);
      if (_disposed) return;
      _signIn = answer;
      _failure = null;
      _syncPoll();
      notifyListeners();
    } catch (error) {
      if (_disposed) return;
      // A lost read keeps the code on screen and tries again on the next tick.
      _failure = describeFailure(error);
      notifyListeners();
    } finally {
      _polling = false;
    }
  }
}
