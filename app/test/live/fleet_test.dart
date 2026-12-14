import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/event_stream.dart';

import 'live_bridge.dart';

/// The fleet, a thread and the needs-you queue, against the bridge
/// `TestStudioAgainstTheBridge` serves.
///
/// The fixture spawns one scripted agent on the seeded project. Every write is
/// asserted against what that agent received — read back through the
/// fixture's own `/test/agent-calls` route — and not against the status the
/// bridge answered with, because a status proves a route accepted the call and
/// nothing about what it carried.
void main() {
  final live = liveBridge();
  final skip = live == null
      ? 'the live bridge is not running: run '
            'MARSHAL_STUDIO_LIVE=1 go test ./web/bridge -run TestStudioAgainstTheBridge'
      : null;

  group('fleet and session', () {
    test('agents lists the seeded agent on the seeded project', () async {
      final agents = await live!.client.agents();
      final seeded = agents.where((a) => a.id == live.agent).toList();
      expect(
        seeded,
        hasLength(1),
        reason:
            'the seeded agent ${live.agent} is not in ${agents.map((a) => a.id).toList()}',
      );
      expect(seeded.single.project, live.project);
    }, skip: skip);

    test('sessionIndex names the seeded project', () async {
      final index = await live!.client.sessionIndex();
      expect(
        index.projects.map((p) => p.root),
        contains(live.project),
        reason: 'the sessions index answered another host\'s projects',
      );
    }, skip: skip);

    test('sessions lists the project\'s own session', () async {
      // GET /api/sessions?cwd= is answered by the project's child, so the id
      // the fixture opened is what proves the query key and the root reached
      // the agent rather than a route that decodes an empty envelope.
      final listed = await live!.client.sessions(live.project);
      expect(
        listed.map((s) => s.sessionID),
        contains(live.extra('clientSession')),
        reason: 'the project session the fixture opened is not in the list',
      );
    }, skip: skip);

    test('openSession opens the project session', () async {
      // The Studio opens a project session, which the bridge answers from the
      // child's log tail; the agent's own session needs a cwd this client does
      // not send. Both are the same route, and only one is this method's.
      await live!.client.openSession(live.extra('clientSession'));
    }, skip: skip);

    test('stack answers the scripted transcript', () async {
      final stack = await live!.client.stack(live.session);
      expect(
        stack.nodes.map((n) => n.id),
        containsAll(<String>['t1', 't2']),
        reason: 'the seeded turns are not in the stack the bridge answered',
      );
      final steps = stack.nodes.where((n) => n.kind == 'step').toList();
      expect(
        steps.map((n) => n.step?.headline),
        contains('Reading the config'),
      );
    }, skip: skip);

    test('sessionRoster answers the scripted role binding', () async {
      final roster = await live!.client.sessionRoster(live.session);
      expect(
        roster.roles.map((r) => r.role),
        contains('implementer'),
        reason: 'the roster decoded but answered no role',
      );
      expect(roster.roles.first.model, 'test/model');
    }, skip: skip);

    test('access answers the committed tuple', () async {
      final access = await live!.client.access(live.session);
      expect(
        access.mode,
        'ask',
        reason: 'the access read answered an empty tuple',
      );
    }, skip: skip);

    test('inbox groups the seeded agent', () async {
      final inbox = await live!.client.inbox();
      final groups = inbox.groups;
      final seen = <String>[
        ...groups.needsYou,
        ...groups.running,
        ...groups.ready,
        ...groups.earlier,
      ];
      expect(
        seen,
        contains(live.agent),
        reason: 'the seeded agent is in none of the inbox groups: $seen',
      );
    }, skip: skip);

    test('pending answers the submissions envelope, empty', () async {
      // No intake submission exists in the fixture. What this pins is that the
      // route answers the envelope the client decodes and not a bare list.
      final pending = await live!.client.pending();
      expect(pending, isEmpty);
    }, skip: skip);

    test('answerPermission resolves the permission the agent parked', () async {
      final bridge = live!;
      final id = bridge.extra('permission');
      expect(id, isNotEmpty, reason: 'the fixture parked no permission');
      await bridge.waitForParked(
        () =>
            bridge.client.answerPermission(id, const Decision(approved: true)),
      );
      // The decision travels back to the agent as the reply to the request it
      // issued, so this asserts what the agent received — a route that accepts
      // a decision proves nothing about it arriving.
      final answer = await bridge.waitForAnswer('agent-permission-1');
      expect(
        answer,
        contains('"approved":true'),
        reason: 'the agent was answered something other than the decision',
      );
    }, skip: skip);

    test('answerQuestion delivers the answers to the agent', () async {
      final bridge = live!;
      final id = bridge.extra('question');
      expect(id, isNotEmpty, reason: 'the fixture parked no question');
      await bridge.waitForParked(
        () => bridge.client.answerQuestion(
          id,
          const Answers(
            answers: [
              Answer(
                question: 'Which branch should this change land on?',
                answer: 'main',
              ),
            ],
          ),
        ),
      );
      final answer = await bridge.waitForAnswer('agent-question-1');
      expect(
        answer,
        contains('"main"'),
        reason: 'the agent was answered something other than the answer',
      );
    }, skip: skip);

    test('sessionEvents carries the session\'s first event', () async {
      final bridge = live!;
      final stream = bridge.client.sessionEvents(bridge.session);
      final events = <StreamEvent>[];
      final errors = <Object>[];
      stream.events.listen(events.add, onError: errors.add);
      stream.start();
      addTearDown(stream.stop);
      // The stream sends live events only (sse.go ServeSSEKey, not
      // ServeSSEKeyFromStart), so a turn that starts before the connection is
      // established is lost. Wait for the connection, then drive the turn.
      final connected = DateTime.now().add(const Duration(seconds: 5));
      while (stream.state.value != StreamState.live &&
          DateTime.now().isBefore(connected)) {
        await Future<void>.delayed(const Duration(milliseconds: 25));
      }
      expect(
        stream.state.value,
        StreamState.live,
        reason: 'the session stream never connected: ${stream.state.value}',
      );
      // The scripted agent emits one update when the turn starts, which is the
      // event this pins: the plan keeps only the events after the first out of
      // scope.
      await bridge.client.prompt(
        bridge.session,
        const PromptRequest(text: 'live: first event'),
      );
      final deadline = DateTime.now().add(const Duration(seconds: 5));
      while (events.isEmpty && DateTime.now().isBefore(deadline)) {
        await Future<void>.delayed(const Duration(milliseconds: 25));
      }
      expect(
        errors,
        isEmpty,
        reason: 'the session stream failed before its first event: $errors',
      );
      expect(
        events,
        isNotEmpty,
        reason: 'the first event of a session\'s stream never arrived',
      );
      expect(events.first.data, contains('live-marker'));
    }, skip: skip);

    test('prompt reaches the agent', () async {
      await live!.client.prompt(
        live.session,
        const PromptRequest(text: 'live: prompt'),
      );
      // Several features prompt the agent, so this names its own frame rather
      // than whichever arrived first.
      final params = await live.waitForCall(
        'session/prompt',
        containing: 'live: prompt',
      );
      expect(params, contains('live: prompt'));
    }, skip: skip);

    test('steer reaches the agent', () async {
      await live!.client.steer(
        live.session,
        const SteerRequest(text: 'live: steer'),
      );
      final params = await live.waitForCall(
        'session/steer',
        containing: 'live: steer',
      );
      expect(params, contains('live: steer'));
    }, skip: skip);

    test('setMode reaches the agent carrying the mode', () async {
      await live!.client.setMode(live.session, const ModeRequest(mode: 'ask'));
      final params = await live.waitForCall('session/set_mode');
      expect(params, contains('"mode":"ask"'));
    }, skip: skip);

    test('cancel names the session it stops', () async {
      // The seeded project session, whose id this test knows, so the frame the
      // agent receives is checked against the session the cancel named — the
      // form every other write here uses, and the one that keeps working when
      // a second test cancels something else.
      final session = live!.extra('clientSession');
      expect(session, isNotEmpty, reason: 'the fixture opened no session');
      await live.client.cancel(session);
      final params = await live.waitForCall(
        'session/cancel',
        containing: session,
      );
      expect(params, contains(session));
    }, skip: skip);

    test('spawn starts a thread under the name it was given', () async {
      final result = await live!.client.spawn(
        SpawnRequest(project: live.project, name: 'live-spawn'),
      );
      expect(result.agentID, isNotEmpty);
      final agents = await live.client.agents();
      final seeded = agents.where((a) => a.id == result.agentID).toList();
      expect(
        seeded,
        hasLength(1),
        reason: 'a spawn answered an id the fleet does not hold',
      );
      // The name is the body's only field a list can read back, so it is what
      // pins the request the client actually carried.
      expect(
        seeded.single.name,
        'live-spawn',
        reason: 'the spawn reached the bridge without the name it was given',
      );
      expect(seeded.single.project, live.project);
    }, skip: skip);
  });
}
