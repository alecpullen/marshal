import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/host.dart' show HostKind, HostReach;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/fleet_store.dart'
    show HostTunnel, HostView;
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/hosts_section.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../support/screens.dart' show shellNavFor;

/// Settings › Hosts: the daemon's own answer about its hosts (plan 2, task 2),
/// and the daemon update its detail presents (plan 6, task 2).
///
/// The update's facts are the host's, so every case here is driven through the
/// real client: a bridge answers GET /api/daemon with the document that host
/// reports, and the section reads it where it is. A fixture that set the state
/// directly would prove the widgets agree with the test, not with the host.
/// The moment every fixture is measured against.
final now = DateTime.utc(2026, 11, 17, 4, 8);

/// One host in the fleet's list, as discovery found it.
HostView host(
  String name, {
  HostTunnel? tunnel,
  HostReach reach = HostReach.unreachable,
  DateTime? lastContact,
}) => HostView(
  name: name,
  kind: HostKind.server,
  reach: reach,
  lastContact: lastContact ?? now.subtract(const Duration(minutes: 4)),
  destination: 'me@$name',
  tunnel: tunnel,
);

void main() {
  Future<void> pump(
    WidgetTester tester,
    HostsModel model, {
    void Function(Place place)? onOpenWork,
  }) async {
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HostsSection(model: model, now: now, onOpenWork: onOpenWork),
      ),
    );
    await tester.pumpAndSettle();
  }

  /// Opens [name]'s detail, which reads that host's update.
  Future<void> open(WidgetTester tester, String name) async {
    await tester.tap(find.text(name).first);
    await tester.pumpAndSettle();
  }

  /// Presses [label], scrolling it into view first: a detail is taller than a
  /// test window and its body scrolls.
  Future<void> press(WidgetTester tester, String label) async {
    final button = find.widgetWithText(Btn, label).last;
    await tester.ensureVisible(button);
    await tester.pumpAndSettle();
    await tester.tap(button);
    await tester.pumpAndSettle();
  }

  testWidgets('a host names why it is not carrying traffic, and the remedy', (
    tester,
  ) async {
    final model = HostsModel.fixture(
      [host('box')],
      document: const contract.HostList(
        hosts: [
          contract.DaemonHost(
            name: 'box',
            ssh: 'me@box',
            state: contract.HostState.hostDown,
            socket: '/tmp/box.sock',
            since: 1763300000000,
            enrolledAt: 1763200000000,
            problem: contract.HostProblem(
              kind: contract.HostProblemKind.hostProblemAuthentication,
              detail: 'Permission denied (publickey).',
              remedy: 'Accept me@box’s host key for the service account.',
            ),
          ),
        ],
      ),
    );
    await pump(tester, model);

    await open(tester, 'box');

    expect(
      find.text('The host key or the login was refused'),
      findsOneWidget,
      reason: 'the kind is in the operator’s words, not ssh’s',
    );
    expect(
      find.textContaining('Accept me@box’s host key'),
      findsOneWidget,
      reason: 'the remedy is the daemon’s, and names what to do',
    );
    expect(
      find.textContaining('Permission denied (publickey).'),
      findsOneWidget,
      reason: 'the tunnel’s own words are kept whole',
    );
    expect(
      find.textContaining("In this daemon's fleet file since"),
      findsOneWidget,
      reason: 'enrollment is shown apart from the transport',
    );
  });

  testWidgets('a live host shows no problem, and its enrollment still', (
    tester,
  ) async {
    final model = HostsModel.fixture(
      [
        host(
          'box',
          reach: HostReach.live,
          lastContact: now,
          tunnel: HostTunnel(state: 'live', since: now),
        ),
      ],
      document: const contract.HostList(
        hosts: [
          contract.DaemonHost(
            name: 'box',
            ssh: 'me@box',
            state: contract.HostState.hostLive,
            socket: '/tmp/box.sock',
            since: 1763300000000,
            enrolledAt: 1763200000000,
          ),
        ],
      ),
    );
    await pump(tester, model);

    await open(tester, 'box');

    expect(find.text('The tunnel to the host failed'), findsNothing);
    expect(
      find.textContaining("In this daemon's fleet file since"),
      findsOneWidget,
    );
  });

  testWidgets('the section says previews are unavailable, and what to set', (
    tester,
  ) async {
    final model = HostsModel.fixture(
      [host('box')],
      document: const contract.HostList(
        hosts: [],
        preview: contract.PreviewCapability(
          available: false,
          local: true,
          reason: 'no public preview origin is configured',
          action: 'Set [daemon] preview_url to the origin your proxy serves.',
        ),
      ),
    );
    await pump(tester, model);

    expect(find.text('Previews'), findsOneWidget);
    expect(find.text('unavailable'), findsOneWidget);
    expect(
      find.textContaining('Set [daemon] preview_url'),
      findsOneWidget,
      reason: 'the setup step is named before any link is offered',
    );
  });

  testWidgets('the section names the origin an available preview opens on', (
    tester,
  ) async {
    final model = HostsModel.fixture(
      [host('box')],
      document: const contract.HostList(
        hosts: [],
        preview: contract.PreviewCapability(
          available: true,
          local: true,
          origin: 'https://p{token}.preview.example.com',
          templated: true,
        ),
      ),
    );
    await pump(tester, model);

    expect(
      find.textContaining('https://p{token}.preview.example.com'),
      findsOneWidget,
    );
    expect(find.text('per origin'), findsOneWidget);
  });

  testWidgets('a daemon that does not say draws no preview row', (
    tester,
  ) async {
    // An older daemon does not answer Preview: the section keeps the
    // behaviour it had rather than inventing a reach it cannot promise.
    await pump(tester, HostsModel.fixture([host('box')]));

    expect(find.text('Previews'), findsNothing);
  });

  // ——— The daemon update (plan 6, task 2) ———

  testWidgets(
    'a staged build is summarized on the row and offered on the host',
    (tester) async {
      final box = _Bridge(_document(drain: _staged('1.2.2', '1.2.3')));
      final model = _model({'box': box});
      await model.observeDrain('box');

      await pump(tester, model);
      expect(
        find.textContaining('1.2.3 staged'),
        findsOneWidget,
        reason: 'the row says a build is waiting to be activated',
      );

      await open(tester, 'box');
      expect(find.text('Daemon update'), findsOneWidget);
      expect(
        find.text('1.2.2'),
        findsOneWidget,
        reason: 'the build running now',
      );
      expect(
        find.text('1.2.3'),
        findsOneWidget,
        reason: 'the build staged for it',
      );
      expect(find.text('Restart when work finishes'), findsOneWidget);
      expect(find.text('Withdraw restart'), findsNothing);
    },
  );

  testWidgets(
    'two named project runs hold the restart, though the fleet is idle',
    (tester) async {
      // The motivating host: ten idle fleet agents and two active project runs.
      // The daemon's blocker list is what says so, and it names both.
      final box = _Bridge(
        _document(
          drain: _drain(
            phase: 'draining',
            blockers: [
              _blocker(
                owner: 'proj-a',
                name: 'api',
                waiting: 2,
                work: 'sess-a',
              ),
              _blocker(
                owner: 'proj-b',
                name: 'web',
                waiting: 1,
                work: 'sess-b',
              ),
            ],
          ),
        ),
      );
      final model = _model({'box': box});
      await model.observeDrain('box');

      await pump(tester, model);
      expect(find.textContaining('Draining'), findsOneWidget);

      await open(tester, 'box');
      expect(find.text('Waiting for work to finish'), findsOneWidget);
      expect(find.text('api'), findsOneWidget);
      expect(find.text('web'), findsOneWidget);
      expect(
        find.textContaining('0 running · 2 waiting'),
        findsOneWidget,
        reason:
            'zero running agents is written as zero, and the waiting is not',
      );
      expect(find.text('Withdraw restart'), findsOneWidget);
      expect(
        find.text('Restart when work finishes'),
        findsNothing,
        reason: 'a drain already holds the host',
      );
    },
  );

  testWidgets('installing gates read as preparing to drain', (tester) async {
    final box = _Bridge(
      _document(
        drain: _drain(
          phase: 'installing',
          blockers: [
            _blocker(owner: 'proj-a', name: 'api', installing: true, work: 'a'),
          ],
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    expect(find.textContaining('Preparing to drain'), findsOneWidget);

    await open(tester, 'box');
    expect(find.text('Preparing to drain'), findsOneWidget);
  });

  testWidgets('the sheet names the host and both builds', (tester) async {
    final box = _Bridge(_document(drain: _staged('1.2.2', '1.2.3')));
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');
    await press(tester, 'Restart when work finishes');

    expect(find.text('Restart box when work finishes?'), findsOneWidget);
    expect(
      find.textContaining('runs 1.2.2 now'),
      findsOneWidget,
      reason: 'the build running now is named',
    );
    expect(
      find.textContaining('would run 1.2.3'),
      findsOneWidget,
      reason: 'the build it would restart on is named',
    );
  });

  testWidgets(
    'a restart is asked of the host whose detail is open, and no other',
    (tester) async {
      final box = _Bridge(
        _document(
          instance: 'daemon-box',
          drain: _staged('1.2.2', '1.2.3', instance: 'daemon-box'),
        ),
      );
      final lab = _Bridge(
        _document(
          instance: 'daemon-lab',
          drain: _staged('2.0.0', '2.1.0', instance: 'daemon-lab'),
        ),
      );
      final model = _model({'box': box, 'lab': lab});
      await model.observeDrain('box');
      await model.observeDrain('lab');

      await pump(tester, model);
      await open(tester, 'box');
      // The detail's action opens the confirmation; the sheet's own primary asks
      // for the restart it names.
      await press(tester, 'Restart when work finishes');
      await press(tester, 'Restart when work finishes');

      expect(box.posts, contains('/api/daemon/update/start'));
      expect(
        lab.posts,
        isEmpty,
        reason: 'the pair the other host staged is not this host’s to restart',
      );
      expect(box.starts.single['targetId'], 'pair-1');
    },
  );

  testWidgets('withdrawing names the drain the shown host recorded', (
    tester,
  ) async {
    final box = _Bridge(
      _document(
        drain: _drain(phase: 'draining', operation: 'op-box'),
      ),
    );
    final lab = _Bridge(
      _document(
        instance: 'daemon-lab',
        drain: _drain(instance: 'daemon-lab', operation: 'op-lab'),
      ),
    );
    final model = _model({'box': box, 'lab': lab});
    await model.observeDrain('box');
    await model.observeDrain('lab');

    await pump(tester, model);
    await open(tester, 'box');
    await press(tester, 'Withdraw restart');

    expect(find.textContaining('op-box'), findsOneWidget);
    expect(
      find.textContaining('op-lab'),
      findsNothing,
      reason: 'the other host’s operation is not named here',
    );

    await press(tester, 'Withdraw restart');
    expect(box.posts, contains('/api/daemon/update/withdraw'));
    expect(lab.posts, isEmpty);
    expect(box.withdrawals.single['drainId'], 'op-box');
  });

  testWidgets('a blocker opens its work on the host that owns it', (
    tester,
  ) async {
    final box = _Bridge(
      _document(
        drain: _drain(
          phase: 'draining',
          blockers: [
            _blocker(owner: 'proj-a', name: 'api', waiting: 2, work: 'sess-a'),
          ],
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');
    Place? opened;

    await pump(tester, model, onOpenWork: (place) => opened = place);
    await open(tester, 'box');
    final blocker = find.text('api');
    await tester.ensureVisible(blocker);
    await tester.pumpAndSettle();
    await tester.tap(blocker);
    await tester.pumpAndSettle();

    expect(opened, isNotNull);
    expect(opened!.kind, PlaceKind.thread);
    expect(opened!.host, 'box', reason: 'the work is opened where it is');
    expect(opened!.id, 'sess-a');
  });

  testWidgets('the shell hands the section a way to open what a blocker names', (
    tester,
  ) async {
    // The composition root builds Settings' sections, not the screen that
    // opens places, so the shell offers its own way out through the builder it
    // invokes (main.dart, `settingsFor`). A section wired without one draws the
    // blocker as a fact — never a link that silently does nothing — which is
    // what the sibling test above covers.
    final box = _Bridge(
      _document(
        drain: _drain(
          phase: 'draining',
          blockers: [
            _blocker(owner: 'proj-a', name: 'api', waiting: 2, work: 'sess-a'),
          ],
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    final opened = <Place>[];
    void Function(Place place)? open;
    const place = Place(PlaceKind.settings, section: 'hosts');
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Shell(
          nav: shellNavFor(place),
          hosts: [host('box', reach: HostReach.live, lastContact: now)],
          place: place,
          now: now,
          onSelect: opened.add,
          onNavigation: (go) => open = go,
          settingsFor: (name, section, state) =>
              HostsSection(model: model, now: now, onOpenWork: open),
          content: (_) => const SizedBox.shrink(),
        ),
      ),
    );
    await tester.pumpAndSettle();

    expect(open, isNotNull, reason: 'the screen offers its way of leaving');
    await tester.tap(
      find
          .descendant(of: find.byType(HostsSection), matching: find.text('box'))
          .first,
    );
    await tester.pumpAndSettle();
    final blocker = find.text('api');
    await tester.ensureVisible(blocker);
    await tester.pumpAndSettle();
    await tester.tap(blocker);
    await tester.pumpAndSettle();

    expect(opened, [
      const Place(PlaceKind.thread, host: 'box', id: 'sess-a'),
    ], reason: 'the blocker’s work opens on the host that owns it');
  });

  testWidgets('an older daemon’s restart keeps its own waiting reason', (
    tester,
  ) async {
    final box = _Bridge(
      _document(
        instance: null,
        capabilities: const [],
        restart: {
          'reasons': ['the fleet is restarting after this turn'],
          'waitingFor': 'agent-7',
          'refused': '',
        },
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');

    expect(find.text('agent-7'), findsOneWidget);
    expect(
      find.text('the fleet is restarting after this turn'),
      findsOneWidget,
      reason: 'the legacy waiting reason is shown as the daemon wrote it',
    );
    expect(find.text('Restart when work finishes'), findsNothing);
  });

  testWidgets('a host without Studio control names the command to run on it', (
    tester,
  ) async {
    final box = _Bridge(
      _document(
        capabilities: const ['durableRestartDrain'],
        drain: _staged('1.2.2', '1.2.3'),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');

    expect(
      find.textContaining('marshal daemon restart --drain --target pair-1'),
      findsOneWidget,
      reason: 'the operator runs the command on the host itself',
    );
    expect(find.text('Restart when work finishes'), findsNothing);
  });

  testWidgets('a host that stopped answering keeps what it last reported', (
    tester,
  ) async {
    final box = _Bridge(_document(drain: _drain(phase: 'draining')));
    final model = _model({'box': box});
    await model.observeDrain('box');
    box.offline = const _Offline();

    await pump(tester, model);
    await open(tester, 'box');

    expect(
      tester
          .widgetList<StateMessage>(find.byType(StateMessage))
          .map((m) => m.kind),
      contains(StateKind.stale),
      reason: 'old facts are marked with their age, never drawn as current',
    );
    expect(
      find.text('Waiting for work to finish'),
      findsOneWidget,
      reason: 'the last confirmed phase is still shown',
    );
  });

  testWidgets('a failed activation shows the reason and the recovery', (
    tester,
  ) async {
    final box = _Bridge(
      _document(
        drain: _drain(
          phase: 'failed',
          operation: 'op-1',
          staged: null,
          reason: 'the candidate exited before it opened its socket',
          action: 'marshal daemon recover --drain op-1 --target pair-1',
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');

    expect(find.text('Failed'), findsOneWidget);
    expect(
      find.text('the candidate exited before it opened its socket'),
      findsOneWidget,
    );
    expect(
      find.textContaining('marshal daemon recover --drain op-1'),
      findsOneWidget,
    );
    expect(find.text('Withdraw restart'), findsNothing);
  });

  testWidgets(
    'an active update is the durable outcome, with nothing to press',
    (tester) async {
      final box = _Bridge(
        _document(
          drain: _drain(
            phase: 'active',
            operation: 'op-1',
            running: '1.2.3',
            staged: null,
          ),
        ),
      );
      final model = _model({'box': box});
      await model.observeDrain('box');

      await pump(tester, model);
      await open(tester, 'box');

      expect(find.text('Active'), findsOneWidget);
      expect(find.text('1.2.3'), findsOneWidget);
      expect(find.text('Restart when work finishes'), findsNothing);
      expect(find.text('Withdraw restart'), findsNothing);
    },
  );

  testWidgets('a pair staged after a finished update can be asked for', (
    tester,
  ) async {
    // The daemon reports the settled operation and the newly staged pair
    // independently: the outcome is the last one's, and the staged build is
    // the next request. Before, the operation id alone hid every restart.
    final box = _Bridge(
      _document(
        drain: _drain(
          phase: 'active',
          operation: 'op-1',
          revision: 9,
          running: '1.2.3',
          staged: '1.4.0',
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    expect(
      find.textContaining('Update active'),
      findsOneWidget,
      reason: 'the row still reports the outcome that happened',
    );

    await open(tester, 'box');
    expect(find.text('Active'), findsOneWidget);
    expect(find.text('1.4.0'), findsOneWidget, reason: 'the new staged build');
    expect(
      find.text('Restart when work finishes'),
      findsOneWidget,
      reason: 'the pair staged after the finished update is a new request',
    );
    expect(
      find.text('Withdraw restart'),
      findsNothing,
      reason: 'nothing is under way to withdraw',
    );

    await press(tester, 'Restart when work finishes');
    await press(tester, 'Restart when work finishes');
    expect(box.starts.single['targetId'], 'pair-1');
    expect(
      box.posts,
      contains('/api/daemon/update/start'),
      reason: 'the second update is startable',
    );
  });

  testWidgets('a refused request settles, whatever the read after it does', (
    tester,
  ) async {
    // The host moved on and then stopped answering: the refusal is still an
    // answer, so the panel must not keep saying it is asking, and must not
    // refuse the next action for ever.
    final box = _Bridge(
      _document(
        drain: _drain(phase: 'draining', operation: 'op-1'),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');
    box.answerStatus = 412;
    box.answer = {'error': 'the staged build changed'};
    box.offline = const _Offline();
    await press(tester, 'Withdraw restart');
    await press(tester, 'Withdraw restart');
    await tester.pumpAndSettle();

    expect(
      find.textContaining('the staged build changed'),
      findsOneWidget,
      reason: 'the host’s words for the refusal are what is shown',
    );
    expect(
      find.textContaining('Asking'),
      findsNothing,
      reason: 'the request was answered, so nothing is in flight',
    );
  });

  testWidgets(
    'a row says a phase was last reported, never that it is current',
    (tester) async {
      final box = _Bridge(_document(drain: _drain(phase: 'draining')));
      final model = _model({'box': box});
      await model.observeDrain('box');
      box.offline = const _Offline();
      await model.observeDrain('box');

      await pump(tester, model);

      expect(
        find.textContaining('Draining, as last reported'),
        findsOneWidget,
        reason: 'a host that stopped answering is not still draining',
      );
      expect(
        find.textContaining('Draining,'),
        findsOneWidget,
        reason: 'the phase is qualified as last reported, never stated plainly',
      );
    },
  );

  // ——— The states of §7 the update has of its own ———

  testWidgets('a host that has not answered yet reads as loading', (
    tester,
  ) async {
    final box = _Bridge(_document())..hold = Completer<void>();
    final model = _model({'box': box});

    await pump(tester, model);
    await tester.tap(find.text('box').first);
    await tester.pump();

    expect(
      tester
          .widgetList<StateMessage>(find.byType(StateMessage))
          .map((m) => m.kind),
      contains(StateKind.loading),
    );
    box.hold!.complete();
    await tester.pumpAndSettle();
  });

  testWidgets('a host with nothing staged says so, and offers a read', (
    tester,
  ) async {
    final box = _Bridge(_document());
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');

    expect(
      tester
          .widgetList<StateMessage>(find.byType(StateMessage))
          .map((m) => m.kind),
      contains(StateKind.empty),
    );
    expect(find.textContaining('No update is staged on box'), findsOneWidget);
    expect(find.text('Read the update again'), findsOneWidget);
  });

  testWidgets('a read that failed on a host that answers reads as an error', (
    tester,
  ) async {
    final box = _Bridge(_document())..offline = const _Offline();
    final model = _model({'box': box}, reach: HostReach.live);

    await pump(tester, model);
    await open(tester, 'box');

    expect(
      tester
          .widgetList<StateMessage>(find.byType(StateMessage))
          .map((m) => m.kind),
      contains(StateKind.error),
    );
    expect(find.textContaining('the host did not answer'), findsOneWidget);
  });

  testWidgets('a host that is not answering reads as unavailable', (
    tester,
  ) async {
    final box = _Bridge(_document())..offline = const _Offline();
    final model = _model({'box': box});

    await pump(tester, model);
    await open(tester, 'box');

    expect(
      tester
          .widgetList<StateMessage>(find.byType(StateMessage))
          .map((m) => m.kind),
      contains(StateKind.unavailable),
    );
    expect(find.text('Read the update again'), findsOneWidget);
  });

  testWidgets('a host that advertises no drain says what it does report', (
    tester,
  ) async {
    final box = _Bridge(_document(capabilities: const []));
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');

    expect(
      find.text('This host does not report a daemon update.'),
      findsOneWidget,
    );
    expect(find.text('Restart when work finishes'), findsNothing);
  });

  testWidgets('the update fits a narrow window', (tester) async {
    tester.view.physicalSize = const Size(390, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final box = _Bridge(
      _document(
        drain: _drain(
          phase: 'draining',
          blockers: [
            _blocker(
              owner: 'proj-a',
              name: 'a project run with a name long enough to be truncated',
              waiting: 2,
              work: 'sess-a',
            ),
          ],
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');

    expect(tester.takeException(), isNull);
    expect(find.text('Waiting for work to finish'), findsOneWidget);
    expect(find.text('Withdraw restart'), findsOneWidget);
  });
  // Fast restart R8: the Daemon update says the kind, marks the blockers a
  // hand-over leaves running, and shows the timing.
  testWidgets('a hand-over shows carried-over blockers', (tester) async {
    final box = _Bridge(
      _document(
        drain: _drain(
          kind: 'handover',
          blockers: [
            _blocker(
              owner: 'agent-worker-a',
              name: 'worker-a',
              running: 1,
              carriedOver: true,
            ),
          ],
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');
    expect(find.textContaining('Hand-over'), findsOneWidget);
    expect(find.textContaining('carried over'), findsOneWidget);
  });

  testWidgets('timing is shown after activation', (tester) async {
    final requested = DateTime.utc(2026, 11, 17, 4, 2).millisecondsSinceEpoch;
    final activated = DateTime.utc(2026, 11, 17, 4, 6).millisecondsSinceEpoch;
    final box = _Bridge(
      _document(
        drain: _drain(
          kind: 'full',
          phase: 'activating',
          requestedAt: requested,
          activatedAt: activated,
          longestBlocker: const {
            'kind': 'owner',
            'name': 'worker child',
            'seconds': 240,
          },
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');
    expect(find.text('Requested'), findsOneWidget);
    expect(find.text('Activated'), findsOneWidget);
    expect(find.text('Held longest'), findsOneWidget);
    expect(find.textContaining('worker child, for 4m'), findsOneWidget);
  });

  // Fast restart R4 decision 5: host detail lists the agents still on an older
  // build, each with what holds its roll back, and names the build they move
  // to.
  testWidgets('rolling list names each agent\'s wait', (tester) async {
    final box = _Bridge(
      _document(
        version: '1.9.0',
        drain: _drain(kind: 'handover', phase: 'active', staged: null),
        rolling: const [
          {
            'agentId': 'agent-7',
            'projectRoot': '/home/u/projects/alpha',
            'build': '1.8.2',
            'waiting': 'a viewer is typing',
          },
          {
            'agentId': 'agent-9',
            'projectRoot': '/home/u/projects/beta',
            'build': '1.8.2',
            'waiting': '',
          },
        ],
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await pump(tester, model);
    await open(tester, 'box');
    // The section label is the kit's, which is uppercase (design-system §5).
    expect(find.text('2 AGENTS MOVING TO 1.9.0'), findsOneWidget);
    expect(find.text('agent-7'), findsOneWidget);
    expect(find.textContaining('a viewer is typing'), findsOneWidget);
    expect(find.text('agent-9'), findsOneWidget);
    expect(find.textContaining('next quiet moment'), findsOneWidget);
  });
}

/// One host's bridge, as a test scripts it: the document GET /api/daemon
/// answers with, what its update routes say, and whether it answers at all.
class _Bridge implements Transport {
  _Bridge(this.document);

  Map<String, dynamic> document;

  /// Every request, in order.
  final requests = <Request>[];

  /// What the update routes answer.
  Map<String, dynamic> answer = const {'error': ''};

  /// The status the update routes answer with: 200 unless a test scripts a
  /// refusal (a 409 or 412 the host sends when it moved on).
  int answerStatus = 200;

  /// Thrown instead of the document by every read, when set: a host that
  /// stopped answering.
  Object? offline;

  /// Held reads wait for it before answering: a read still in flight.
  Completer<void>? hold;

  BridgeClient get client => BridgeClient(this);

  /// Every route this host was asked, as "METHOD /path".
  List<String> get routes => [
    for (final request in requests) '${request.method} ${request.path}',
  ];

  /// Every update route (a POST) this host received.
  List<String> get posts => [
    for (final request in requests)
      if (request.method == 'POST') request.path,
  ];

  Iterable<Map<String, dynamic>> _bodies(String path) => [
    for (final request in requests)
      if (request.method == 'POST' && request.path == path)
        request.body! as Map<String, dynamic>,
  ];

  Iterable<Map<String, dynamic>> get starts =>
      _bodies('/api/daemon/update/start');

  Iterable<Map<String, dynamic>> get withdrawals =>
      _bodies('/api/daemon/update/withdraw');

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    if (request.path == '/api/daemon') {
      final stop = offline;
      if (stop != null) throw stop;
      final body = jsonEncode(document);
      final wait = hold;
      if (wait != null) await wait.future;
      return Response(status: 200, body: body);
    }
    return Response(status: answerStatus, body: jsonEncode(answer));
  }

  @override
  Stream<String> lines(Request request) => throw UnimplementedError();
}

/// A lost answer: the request reached the host and nothing came back.
class _Offline implements Exception {
  const _Offline();

  @override
  String toString() => 'the host did not answer';
}

/// The ticks a pending operation's refresh schedules. The fixtures take them
/// and never fire them: a widget test fails on a timer it left running.
class _IdleTimer implements Timer {
  @override
  bool get isActive => false;

  @override
  int get tick => 0;

  @override
  void cancel() {}
}

/// GET /api/daemon's document for one host (contract.DaemonInfo): what it runs,
/// what it advertises, and the operation it reports.
Map<String, dynamic> _document({
  String? instance = 'daemon-box',
  String version = '1.2.2',
  List<String> capabilities = const [
    'durableRestartDrain',
    'studioDrainControl',
  ],
  Map<String, dynamic>? drain,
  Map<String, dynamic>? restart,
  List<Map<String, dynamic>>? rolling,
}) => {
  'version': version,
  'profile': 'local',
  'pid': 7,
  'startedAt': 1763300000000,
  'socket': '/tmp/box.sock',
  'instanceId': ?instance,
  if (capabilities.isNotEmpty) 'capabilities': capabilities,
  'projects': <String>[],
  'pinned': <String>[],
  'children': <Object?>[],
  'drain': ?drain,
  'restart': ?restart,
  'rolling': ?rolling,
};

/// One drain status, as a host reports it (contract.DrainStatus).
Map<String, dynamic> _drain({
  String instance = 'daemon-box',
  String? operation = 'op-1',
  int revision = 4,
  String phase = 'draining',
  String running = '1.2.2',
  String? staged = '1.2.3',
  List<Map<String, dynamic>> blockers = const [],
  String? reason,
  String? action,
  String? kind,
  String? fullReason,
  int? requestedAt,
  int? activatedAt,
  Map<String, dynamic>? longestBlocker,
}) => {
  'instanceId': instance,
  'operationId': ?operation,
  'revision': revision,
  'phase': phase,
  'running': {'id': 'pair-0', 'version': running},
  if (staged != null) 'target': {'id': 'pair-1', 'version': staged},
  if (staged != null) 'staged': {'id': 'pair-1', 'version': staged},
  'observedAt': 1763300040000,
  'reason': ?reason,
  'action': ?action,
  'kind': ?kind,
  'fullReason': ?fullReason,
  'requestedAt': ?requestedAt,
  'activatedAt': ?activatedAt,
  'longestBlocker': ?longestBlocker,
  if (blockers.isNotEmpty) 'blockers': blockers,
};

/// A verified build waiting to be activated, with no operation recorded for it
/// yet: a deployment published the pair and asked for nothing.
Map<String, dynamic> _staged(
  String running,
  String staged, {
  String? instance,
}) => _drain(
  instance: instance ?? 'daemon-box',
  operation: null,
  phase: '',
  running: running,
  staged: staged,
);

/// One owner holding activation (contract.DrainBlocker), optionally with the
/// work a screen can open.
Map<String, dynamic> _blocker({
  required String owner,
  required String name,
  int running = 0,
  int waiting = 0,
  bool installing = false,
  bool carriedOver = false,
  String? work,
  String instance = 'daemon-box',
}) => {
  'owner': owner,
  'name': name,
  'generation': 3,
  'running': running,
  'waiting': waiting,
  'installing': installing,
  if (carriedOver) 'carriedOver': true,
  if (work != null)
    'work': {
      'instanceId': instance,
      'projectId': 'proj-$owner',
      'kind': 'session',
      'id': work,
    },
};

/// Settings › Hosts over [bridges], one host's client per name.
HostsModel _model(
  Map<String, _Bridge> bridges, {
  HostReach reach = HostReach.unreachable,
}) => HostsModel.fixture(
  [for (final name in bridges.keys) host(name, reach: reach, lastContact: now)],
  drainClient: (name) => bridges[name]!.client,
  drainTimer: (_, _) => _IdleTimer(),
);
