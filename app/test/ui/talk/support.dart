import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/marshal/talk_page.dart';

import '../../support/kit.dart';
import '../../support/talk_screens.dart';
import '../../support/talk_script.dart';

/// Pumps a thread's page against [script], in a window [width] wide, and
/// lets a card that just appeared take presses.
Future<List<Place>> pumpThread(
  WidgetTester tester,
  TalkScript script, {
  double width = 1440,
  double height = 900,
  bool documents = false,
  Map<String, String>? preferences,
  FleetStore? store,
  TalkDesk? desk,
}) async {
  final kept = preferences ?? <String, String>{};
  final opened = <Place>[];
  final held =
      desk ??
      TalkFixtureDesk(
        store: store ?? TalkFixtureStore(),
        clientFor: script.client,
        threads: script.threads,
        readPreference: (key) => kept[key],
        writePreference: (key, value) => kept[key] = value,
      );
  await pumpKit(
    tester,
    SizedBox(
      width: width - 32,
      height: height - 32,
      child: TalkPage(
        desk: held,
        host: 'local',
        id: 't-1',
        documents: documents,
        now: talkNow,
        onOpen: opened.add,
      ),
    ),
    width: width,
    height: height,
  );
  await settle(tester);
  return opened;
}

/// Lets reads answer and a new card start taking presses.
Future<void> settle(WidgetTester tester) async {
  for (var i = 0; i < 4; i++) {
    await tester.pump(const Duration(milliseconds: 10));
  }
  await tester.pump(PlansCard.settle);
  await tester.pump(const Duration(milliseconds: 10));
}
