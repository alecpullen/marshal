import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/factory_settings_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/factory_section.dart';

/// A transport that answers canned routes and records what was asked. A route
/// may be given more answers than one, so a reload sees what changed.
class _Scripted implements Transport {
  _Scripted(this._replies);

  final Map<String, List<Response>> _replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final queue = _replies['${request.method} ${request.path}'];
    if (queue == null || queue.isEmpty) {
      return Response(
        status: 404,
        body: jsonEncode({'error': 'no canned route'}),
      );
    }
    return queue.length == 1 ? queue.first : queue.removeAt(0);
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// The host-settings answer for [lanes], under the version [etag] names.
///
/// [ceiling] is the most lanes the host's slots can run, which the bridge
/// reports beside the slot limit; it defaults to the slot limit, as a host that
/// runs one lane per slot reports.
String _settings({
  required int lanes,
  required String etag,
  int slotLimit = 8,
  int? ceiling,
  String? reason,
  List<Map<String, Object?>>? pools,
  Map<String, Object?>? budgets,
  int? reserveSlotsForPriority,
  int? providerSpillPercent,
  int? providerLimitPercent,
  String? diskFloor,
  int? checkoutGrace,
  Map<String, String>? workerEnv,
  bool? waitForFullSpeed,
}) {
  final laneCeiling = ceiling ?? slotLimit;
  return jsonEncode({
    'settings': {
      'lanes': lanes,
      'providerPools': ?pools,
      'providerBudgets': ?budgets,
      'reserveSlotsForPriority': ?reserveSlotsForPriority,
      'providerSpillPercent': ?providerSpillPercent,
      'providerLimitPercent': ?providerLimitPercent,
      'diskFloor': ?diskFloor,
      'checkoutGrace': ?checkoutGrace,
      'workerEnv': ?workerEnv,
      'waitForFullSpeed': ?waitForFullSpeed,
    },
    'slotLimit': slotLimit,
    'effective': lanes.clamp(1, laneCeiling),
    'laneCeiling': laneCeiling,
    'effectiveReason': ?reason,
    'etag': etag,
  });
}

/// Settings' Factory section (queue plan 5, task 5): lanes as a stepper from
/// one to the host's agent slots, saved against the ETag it was read with, and
/// a write refused as stale that reads again and says so.
void main() {
  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1000, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  testWidgets('lanes cannot exceed the slot limit', (tester) async {
    final model = FactorySettingsModel.fixture(lanes: 8, slotLimit: 8);
    addTearDown(model.dispose);
    await pump(tester, FactorySection(model: model));

    // The limit is written beside the count, and nothing offers more.
    expect(find.text('of 8 agent slots'), findsOneWidget);
    final more = tester.widget<IconBtn>(
      find.widgetWithIcon(IconBtn, Glyphs.plus),
    );
    expect(
      more.onTap,
      isNull,
      reason: 'eight lanes is all eight agent slots can run',
    );

    // A count past the limit is kept at it rather than offered.
    model.choose(12);
    await tester.pump();
    expect(model.chosen, 8);

    // One lane is the fewest, so the other end stops there too.
    model.choose(0);
    await tester.pump();
    expect(model.chosen, 1);
    final fewer = tester.widget<IconBtn>(
      find.widgetWithIcon(IconBtn, Glyphs.minus),
    );
    expect(fewer.onTap, isNull, reason: 'no host runs fewer than one lane');
  });

  testWidgets('a stored lane count above the slot limit is not an unsaved '
      'edit', (tester) async {
    final transport = _Scripted({
      'GET /api/factory/host-settings': [
        Response(
          status: 200,
          body: _settings(lanes: 12, etag: 'v1', slotLimit: 8),
        ),
      ],
    });
    final model = FactorySettingsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, FactorySection(model: model));

    // The stored count is honoured as the limit (spec §2.2), and the section
    // is not dirty for showing it: nothing was changed here.
    expect(model.lanes, 12);
    expect(model.chosen, 8);
    expect(model.hasUnsavedEdits, isFalse);
    final save = tester.widget<Btn>(find.widgetWithText(Btn, 'Save the lanes'));
    expect(
      save.onTap,
      isNull,
      reason: 'showing the limit over a larger stored count is not an edit',
    );

    // Saving anyway writes nothing: the stored count is preserved rather than
    // replaced by the limit.
    await model.save();
    expect(
      transport.requests.where((request) => request.method == 'PUT'),
      isEmpty,
      reason: 'no one changed the count, so no count is written',
    );
    expect(model.lanes, 12);
  });

  testWidgets('a stale lanes save reloads', (tester) async {
    final transport = _Scripted({
      'GET /api/factory/host-settings': [
        Response(status: 200, body: _settings(lanes: 4, etag: 'v1')),
        // What the host holds now, read after the refusal.
        Response(status: 200, body: _settings(lanes: 6, etag: 'v2')),
      ],
      'PUT /api/factory/host-settings': [
        Response(status: 412, body: 'the settings changed'),
      ],
    });
    final model = FactorySettingsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, FactorySection(model: model));
    expect(find.text('4'), findsOneWidget);

    await tester.tap(find.widgetWithIcon(IconBtn, Glyphs.plus));
    await tester.pump();
    expect(model.chosen, 5);

    await tester.tap(find.text('Save the lanes'));
    await tester.pumpAndSettle();

    final write = transport.requests.singleWhere(
      (request) => request.method == 'PUT',
    );
    expect(
      write.headers['If-Match'],
      'v1',
      reason: 'a save names the version it was read with',
    );
    // The refusal read the settings again: the count shown is the host's, and
    // the section says why.
    expect(model.chosen, 6);
    expect(find.text('6'), findsOneWidget);
    expect(find.text('5'), findsNothing);
    expect(find.textContaining('saved somewhere else first'), findsOneWidget);
  });

  testWidgets('a host that runs fewer lanes than its slots says why', (
    tester,
  ) async {
    const why =
        'This host runs 8 lanes because it has 16 agent slots and one work '
        'item can hold 2 workers at once, so its slots run 8 lanes. The 16 '
        'lanes you stored are kept and run again when the host has more slots.';
    final transport = _Scripted({
      'GET /api/factory/host-settings': [
        Response(
          status: 200,
          body: _settings(
            lanes: 16,
            etag: 'v1',
            slotLimit: 16,
            ceiling: 8,
            reason: why,
          ),
        ),
      ],
    });
    final model = FactorySettingsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    // The model reads the ceiling and the bridge's own words for it.
    expect(model.lanes, 16);
    expect(model.slotLimit, 16);
    expect(model.ceiling, 8);
    expect(model.effectiveReason, why);
    expect(model.chosen, 8, reason: 'the stored 16 runs as the ceiling');

    await pump(tester, FactorySection(model: model));

    // The count is the ceiling, the range names both numbers, and the bridge's
    // sentence explains the gap. Nothing offers a ninth lane.
    expect(find.text('8'), findsOneWidget);
    expect(find.text('of 8 lanes on 16 agent slots'), findsOneWidget);
    expect(find.text(why), findsOneWidget);
    final more = tester.widget<IconBtn>(
      find.widgetWithIcon(IconBtn, Glyphs.plus),
    );
    expect(
      more.onTap,
      isNull,
      reason: 'sixteen slots run eight items of two workers',
    );
    model.choose(12);
    await tester.pump();
    expect(model.chosen, 8);
  });

  testWidgets('shows the configured provider pools and caps', (tester) async {
    final model = FactorySettingsModel(
      BridgeClient(
        _Scripted({
          'GET /api/factory/host-settings': [
            Response(
              status: 200,
              body: _settings(
                lanes: 12,
                etag: 'v1',
                pools: [
                  {
                    'name': 'pilot',
                    'routes': [
                      {
                        'model': 'openscale/deepseek/deepseek-v4.1-flash',
                        'thinking': 'high',
                      },
                      {'model': 'ollama-cloud/deepseek-v4.1-flash:1214'},
                    ],
                  },
                ],
                budgets: {
                  'openscale': {
                    'turns': 8,
                    'requests': 8,
                    'capacityErrorCodes': ['plan_slots_busy'],
                  },
                  'ollama-cloud': {'turns': 4},
                },
              ),
            ),
          ],
        }),
      ),
    );
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, FactorySection(model: model));

    expect(model.hasPools, isTrue);
    expect(
      find.text(
        'Implementer pools. A turn takes the first route whose '
        'provider has room: the primary first, then the overflow.',
      ),
      findsOneWidget,
    );
    // Each pool's name and ordered routes, with the effort it starts at.
    expect(find.text('pilot'), findsOneWidget);
    expect(
      find.text('openscale/deepseek/deepseek-v4.1-flash · high'),
      findsOneWidget,
    );
    expect(find.text('ollama-cloud/deepseek-v4.1-flash:1214'), findsOneWidget);
    // Each capped profile: its turns and requests, and its capacity code.
    expect(
      find.text(
        'openscale: 8 turns and 8 requests in flight · plan_slots_busy',
      ),
      findsOneWidget,
    );
    expect(find.text('ollama-cloud: 4 turns'), findsOneWidget);
  });

  testWidgets('saving the lanes keeps the host pools and caps', (tester) async {
    final transport = _Scripted({
      'GET /api/factory/host-settings': [
        Response(
          status: 200,
          body: _settings(
            lanes: 4,
            etag: 'v1',
            pools: [
              {
                'name': 'pilot',
                'routes': [
                  {'model': 'openscale/deepseek/deepseek-v4.1-flash'},
                ],
              },
            ],
            budgets: {
              'openscale': {'turns': 8, 'requests': 8},
            },
          ),
        ),
      ],
      'PUT /api/factory/host-settings': [
        Response(
          status: 200,
          body: _settings(
            lanes: 5,
            etag: 'v2',
            pools: [
              {
                'name': 'pilot',
                'routes': [
                  {'model': 'openscale/deepseek/deepseek-v4.1-flash'},
                ],
              },
            ],
            budgets: {
              'openscale': {'turns': 8, 'requests': 8},
            },
          ),
        ),
      ],
    });
    final model = FactorySettingsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    model.choose(5);
    await model.save();

    // The save wrote the lanes over the version it read, with the host's
    // pools and caps sent back as they were: the section edits the lanes.
    final written = transport.requests.where((r) => r.method == 'PUT').toList();
    expect(written, hasLength(1));
    expect(written.first.headers['If-Match'], 'v1');
    final body = written.first.body as FactoryHostSettings;
    expect(body.lanes, 5);
    expect(body.providerPools, hasLength(1));
    expect(body.providerPools!.single.name, 'pilot');
    expect(
      body.providerPools!.single.routes.single.model,
      'openscale/deepseek/deepseek-v4.1-flash',
    );
    expect(body.providerBudgets?['openscale']?.turns, 8);
    expect(body.providerBudgets?['openscale']?.requests, 8);
    expect(body.providerBudgets?.keys, ['openscale']);
    expect(model.providerPools, hasLength(1));
    expect(model.providerBudgets.keys, ['openscale']);
  });

  testWidgets('saving the lanes keeps every other host setting', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/factory/host-settings': [
        Response(
          status: 200,
          body: _settings(
            lanes: 4,
            etag: 'v1',
            providerSpillPercent: 35,
            providerLimitPercent: 80,
            diskFloor: '10%',
            checkoutGrace: 3600,
            workerEnv: {'HTTP_PROXY': 'http://proxy.local'},
            waitForFullSpeed: true,
          ),
        ),
      ],
      'PUT /api/factory/host-settings': [
        Response(
          status: 200,
          body: _settings(
            lanes: 5,
            etag: 'v2',
            providerSpillPercent: 35,
            providerLimitPercent: 80,
            diskFloor: '10%',
            checkoutGrace: 3600,
            workerEnv: {'HTTP_PROXY': 'http://proxy.local'},
            waitForFullSpeed: true,
          ),
        ),
      ],
    });
    final model = FactorySettingsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    model.choose(5);
    await model.save();

    // The section edits the lanes alone: every other host setting is sent back
    // as it was read, so saving the lanes never clears one.
    final written = transport.requests.where((r) => r.method == 'PUT').toList();
    expect(written, hasLength(1));
    final body = written.first.body as FactoryHostSettings;
    expect(body.lanes, 5);
    expect(body.providerSpillPercent, 35);
    expect(body.providerLimitPercent, 80);
    expect(body.diskFloor, '10%');
    expect(body.checkoutGrace, 3600);
    expect(body.workerEnv, {'HTTP_PROXY': 'http://proxy.local'});
    expect(body.waitForFullSpeed, true);
  });

  testWidgets('saving the lanes keeps the slots reserved for priority', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/factory/host-settings': [
        Response(
          status: 200,
          body: _settings(lanes: 4, etag: 'v1', reserveSlotsForPriority: 2),
        ),
      ],
      'PUT /api/factory/host-settings': [
        Response(
          status: 200,
          body: _settings(lanes: 5, etag: 'v2', reserveSlotsForPriority: 2),
        ),
      ],
    });
    final model = FactorySettingsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    model.choose(5);
    await model.save();

    // The section edits the lanes alone: the reserve the host keeps free for
    // higher-priority work is sent back as it was read, so saving the lanes
    // never clears it.
    final written = transport.requests.where((r) => r.method == 'PUT').toList();
    expect(written, hasLength(1));
    final body = written.first.body as FactoryHostSettings;
    expect(body.lanes, 5);
    expect(body.reserveSlotsForPriority, 2);
  });

  testWidgets('a host with no reserve keeps none on the wire', (tester) async {
    final transport = _Scripted({
      'GET /api/factory/host-settings': [
        Response(status: 200, body: _settings(lanes: 4, etag: 'v1')),
      ],
      'PUT /api/factory/host-settings': [
        Response(status: 200, body: _settings(lanes: 5, etag: 'v2')),
      ],
    });
    final model = FactorySettingsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    model.choose(5);
    await model.save();

    final written = transport.requests.where((r) => r.method == 'PUT').toList();
    expect(written, hasLength(1));
    final body = written.first.body as FactoryHostSettings;
    expect(body.lanes, 5);
    expect(body.reserveSlotsForPriority, isNull);
  });

  testWidgets('a bridge that omits pool support shows the lanes alone', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/factory/host-settings': [
        Response(status: 200, body: _settings(lanes: 3, etag: 'v1')),
      ],
    });
    final model = FactorySettingsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, FactorySection(model: model));

    expect(model.hasPools, isFalse);
    expect(find.text('3'), findsOneWidget);
    expect(find.textContaining('Implementer pools'), findsNothing);
    expect(find.text('Provider caps'), findsNothing);
  });

  testWidgets('each host\'s lanes can be edited, and a host added', (
    tester,
  ) async {
    final model = FactorySettingsModel.fixture(
      lanes: 2,
      hostLanes: const {'strix': 1},
    );
    addTearDown(model.dispose);
    await pump(tester, FactorySection(model: model));

    expect(find.text('Lanes per host'), findsOneWidget);
    expect(find.text('strix'), findsOneWidget);
    // The fixture's stored counts are not unsaved edits.
    expect(model.hasUnsavedHostEdits, isFalse);
    expect(model.hasUnsavedEdits, isFalse);

    // One lane more on strix is an edit until it is saved.
    await tester.ensureVisible(find.byTooltip('One lane more on strix'));
    await tester.tap(find.byTooltip('One lane more on strix'));
    await tester.pump();
    expect(model.hostLaneChosen('strix'), 2);
    expect(model.hasUnsavedHostEdits, isTrue);

    // A host the home stores no lanes for can be given them here.
    final hostField = find.widgetWithText(Field, 'Host');
    await tester.ensureVisible(hostField);
    await tester.enterText(hostField, 'mac');
    await tester.pump();
    await tester.ensureVisible(find.text("Add the host's lanes"));
    await tester.tap(find.text("Add the host's lanes"));
    await tester.pump();
    expect(model.hostLaneChosen('mac'), 1);
    expect(find.text('mac'), findsOneWidget);

    // Saving writes both hosts' counts and leaves nothing unsaved.
    await tester.ensureVisible(find.text('Save the lanes'));
    await tester.tap(find.text('Save the lanes'));
    await tester.pump();
    expect(model.hasUnsavedHostEdits, isFalse);
    expect(model.hostLanes['strix'], 2);
    expect(model.hostLanes['mac'], 1);
  });

  testWidgets('a home storing no per-host lanes can add one', (tester) async {
    final model = FactorySettingsModel.fixture(lanes: 3);
    addTearDown(model.dispose);
    await pump(tester, FactorySection(model: model));

    // The block is drawn, and says the home stores no per-host lanes yet.
    expect(find.text('Lanes per host'), findsOneWidget);
    expect(
      find.textContaining('No host has its own lanes yet'),
      findsOneWidget,
    );

    final hostField = find.widgetWithText(Field, 'Host');
    await tester.ensureVisible(hostField);
    await tester.enterText(hostField, 'strix');
    await tester.pump();
    await tester.ensureVisible(find.text("Add the host's lanes"));
    await tester.tap(find.text("Add the host's lanes"));
    await tester.pump();
    expect(model.hostLaneChosen('strix'), 1);
    expect(model.hasUnsavedHostEdits, isTrue);
  });
}
