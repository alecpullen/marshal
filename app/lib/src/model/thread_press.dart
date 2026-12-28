// The sources stay private and are named for what they answer, so they cannot
// be initializing formals: Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'crew_choices.dart';
import 'threads_model.dart';

export '../client/contract.g.dart'
    show
        FactoryPlanCheckName,
        ThreadReady,
        ThreadReadyPlan,
        ThreadReadyPress,
        ThreadReadyState;

/// The presses on one thread's card (marshal-threads T26 to T29). A press
/// starts real work, so:
///
/// - it carries the fingerprint of the card it was handed, which is the card
///   on screen, and no other;
/// - one request at a time: [busy] is set before anything is awaited;
/// - nothing is ever sent again by itself. Whatever goes wrong, the thread is
///   read again and the person presses, or does not.
class ThreadPress extends ChangeNotifier {
  ThreadPress({
    required this.host,
    required this.threadId,
    required BridgeClient Function() clientFor,
    required ThreadsModel threads,
  }) : _clientFor = clientFor,
       _threads = threads;

  final String host;
  final String threadId;
  final BridgeClient Function() _clientFor;
  final ThreadsModel _threads;

  bool _busy = false;
  bool _lost = false;
  bool _disposed = false;
  ThreadReadyPress? _pressing;
  String? _note;

  /// How many requests this card has sent. A button drawn before one was
  /// sent is not pressed after it.
  int get sends => _sends;
  int _sends = 0;

  /// Whether a request is out. Nothing can be pressed while it is.
  bool get busy => _busy;

  /// What is being pressed, while it is.
  ThreadReadyPress? get pressing => _pressing;

  /// What the last press came to, when it did not simply work.
  String? get note => _note;

  /// Puts the last note away: the talk has gone on.
  void clearNote() {
    if (_note == null) return;
    _note = null;
    notifyListeners();
  }

  /// Whether the card could not be read again after a press, so where it
  /// stands is not known and nothing can be pressed.
  bool get lost => _lost;

  /// Presses [card] as it is drawn.
  Future<void> press(ThreadReady card, ThreadReadyPress press) async {
    if (_busy || _lost) return;
    _busy = true;
    _sends++;
    _pressing = press;
    _note = null;
    notifyListeners();
    await _send(
      () => _clientFor().pressThreadReady(
        threadId,
        card.id,
        ThreadPressRequest(press: press, fingerprint: card.fingerprint),
      ),
    );
  }

  /// Whether the card is about to change because the person changed who does
  /// a plan, asked once: such a card is not news to them.
  bool takeOwnChange() {
    final own = _ownChange;
    _ownChange = false;
    return own;
  }

  bool _ownChange = false;

  /// What can build or review a plan on this thread's host.
  Future<CrewChoices> crewChoices() => loadCrewChoices(_clientFor());

  /// Sets who builds and reviews the plan [key] of [card]. A refusal is thrown
  /// in words, for the picker to say.
  Future<void> chooseCrew(
    ThreadReady card,
    String key,
    FactoryCrewCommand crew,
  ) async {
    if (_busy || _lost) return;
    _busy = true;
    _sends++;
    _note = null;
    _ownChange = true;
    notifyListeners();
    try {
      _threads.adopt(
        host,
        await _clientFor().chooseThreadCrew(
          threadId,
          card.id,
          ThreadCrewRequest(
            key: key,
            fingerprint: card.fingerprint,
            crew: crew,
          ),
        ),
      );
    } catch (error) {
      _ownChange = false;
      await _reread();
      if (error is BridgeFailure && error.message == 'invalid_crew') {
        throw BridgeFailure(error.status, error.reason ?? error.message);
      }
      throw BridgeFailure(
        error is BridgeFailure ? error.status : 0,
        _words(error),
      );
    } finally {
      _done();
    }
  }

  /// *Keep talking*: puts the card away.
  Future<void> keepTalking(ThreadReady card) async {
    if (_busy || _lost) return;
    _busy = true;
    _sends++;
    _note = null;
    notifyListeners();
    await _send(() => _clientFor().closeThreadReady(threadId, card.id));
  }

  /// Reads the card again, after it could not be.
  Future<void> check() async {
    if (_busy) return;
    _busy = true;
    notifyListeners();
    await _reread();
    _done();
  }

  Future<void> _send(Future<Thread> Function() request) async {
    try {
      _threads.adopt(host, await request());
    } catch (error) {
      _note = _words(error);
      await _reread();
    }
    _done();
  }

  Future<void> _reread() async {
    try {
      _threads.adopt(host, await _clientFor().thread(threadId));
      _lost = false;
    } catch (_) {
      _lost = true;
    }
  }

  void _done() {
    _busy = false;
    _pressing = null;
    notifyListeners();
  }

  static String _words(Object error) {
    if (error is! BridgeFailure || error.status >= 500) {
      return 'The answer was lost. This is where it stands now.';
    }
    return switch (error.message) {
      'changed' =>
        'Nothing was submitted: something changed since this was shown.',
      'pressed' => 'This was already pressed. This is where it stands.',
      'closed' => 'This card was put away.',
      'not_found' => 'This card is gone.',
      _ => talkFailureWords(error),
    };
  }

  @override
  void notifyListeners() {
    if (!_disposed) super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}
