import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/host.dart' show HostKind, HostReach;
import 'package:marshal_app/src/model/fleet_store.dart'
    show HostTunnel, HostView;
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/hosts_section.dart';

/// Settings › Hosts with the daemon's own answer about its hosts (plan 2,
/// task 2): the profile's enrollment is a fact of its own, a host that is not
/// carrying traffic says why and what to do about it, and the section names
/// the preview reach this device has — or what sets one up.
void main() {
  final now = DateTime.utc(2026, 11, 17, 4, 8);

  HostView host(String name, {HostTunnel? tunnel}) => HostView(
    name: name,
    kind: HostKind.server,
    reach: HostReach.unreachable,
    lastContact: now.subtract(const Duration(minutes: 4)),
    destination: 'me@$name',
    tunnel: tunnel,
  );

  Future<void> pump(WidgetTester tester, HostsModel model) async {
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HostsSection(model: model, now: now),
      ),
    );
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

    await tester.tap(find.text('box'));
    await tester.pumpAndSettle();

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

    await tester.tap(find.text('box'));
    await tester.pumpAndSettle();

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
}
