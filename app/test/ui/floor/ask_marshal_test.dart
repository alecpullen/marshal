import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart' show HostReach;
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/marshal_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/floor/floor_item_view.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// *Ask Marshal* (factory-manager design D10): the item modal opens Marshal's
/// conversation on the item's host with the item already in the composer, it is
/// offered only when the session may read the item's project, and it sends
/// nothing by itself.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  FactoryItem item() => factoryItem(
    id: 'wo-answer',
    title: 'Restack the capture branch',
    state: 'implementing',
    project: '/home/u/marshal',
    history: [factoryEvent(1, 'created', 'The work item was created')],
  );

  FloorOrderSummary orderOf(FactoryItem target) {
    final model = buildFloorModel(
      items: [(host: 'strix', item: target)],
      independentAgents: const [],
      hosts: [
        HostCapacity(
          host: 'strix',
          reach: HostReach.live,
          lastContact: now,
          threads: 1,
          needsYou: 0,
        ),
      ],
      needsYouCount: 0,
      readyPullCount: 0,
      now: now,
    );
    return model.allOrders.first;
  }

  Widget view(FactoryItem target, {VoidCallback? onAskMarshal}) =>
      FloorItemView(
        order: orderOf(target),
        status: FloorWaitGroup.you,
        now: now,
        pinned: false,
        itemView: WorkItemView.of('strix', target, items: [target], now: now),
        onOpenFullPage: () {},
        onAskMarshal: onAskMarshal,
      );

  testWidgets('ask marshal opens Marshal with the item in the composer', (
    tester,
  ) async {
    var opened = 0;
    await pumpKit(
      tester,
      view(item(), onAskMarshal: () => opened++),
      width: 1000,
      height: 2000,
    );

    expect(find.text(askMarshalLabel), findsOneWidget);
    await tester.tap(find.text(askMarshalLabel));
    await tester.pump();
    expect(opened, 1, reason: 'the action did not open Marshal');
  });

  testWidgets('ask marshal is hidden without read', (tester) async {
    // The session may not read the item's project, so the host passes no
    // action: the control a person would tap cannot answer, and is not drawn.
    await pumpKit(tester, view(item()), width: 1000, height: 2000);
    expect(find.text(askMarshalLabel), findsNothing);
  });

  test('ask marshal sends nothing', () {
    // The composer is filled and no route is called: opening Marshal about an
    // item is not a turn, so the person's question is the first one that
    // arrives.
    var sent = 0;
    final model = MarshalModel(
      host: 'strix',
      tasks: () async {
        sent++;
        return const CoordinatorTaskList(tasks: []);
      },
      attention: (_) async {
        sent++;
        throw StateError('opening Marshal about an item read an attention');
      },
      create: (_) async {
        sent++;
        throw StateError('opening Marshal about an item created a task');
      },
      now: () => now,
    );
    addTearDown(model.dispose);

    final text = MarshalModel.askAboutText(
      title: 'Restack the capture branch',
      link: '/floor?item=wo-answer',
    );
    model.prefillComposer(text: text, draft: 'd-1');

    expect(
      model.viewFor(MarshalModel.viewKeyForDraft('d-1')).draft,
      'About *Restack the capture branch* (/floor?item=wo-answer): ',
    );
    expect(sent, 0, reason: 'asking about an item sent something by itself');
  });
}
