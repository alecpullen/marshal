import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/share_wait_block.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

FactoryHold _shareHold({bool share = true}) => FactoryHold(
  reason: 'provider_limit',
  step: 'implement',
  provider: 'claude',
  until: '2026-12-30T00:00:00Z',
  share: share,
);

WorkItemView _view(FactoryHold? hold) => WorkItemView.of(
  'local',
  factoryItem(id: 'item-1', title: 'Work item', state: 'queued'),
  held: hold != null,
  hold: hold,
);

void main() {
  testWidgets('the three buttons call what they are given', (tester) async {
    var more = 0;
    var change = 0;
    var ignore = 0;
    await pumpKit(
      tester,
      ShareWaitBlock(
        provider: 'Claude',
        window: 'week',
        until: 'the week resets',
        onMore: () => more++,
        onChangeModel: () => change++,
        onIgnore: () => ignore++,
      ),
    );
    expect(find.text('Waiting for tomorrow\u2019s share of Claude'), findsOne);
    expect(
      find.text(
        'It cannot move to another provider now. It starts by itself after '
        'midnight.',
      ),
      findsOne,
    );
    await tester.tap(find.text('Use more today'));
    await tester.tap(find.text('Change the model'));
    await tester.tap(find.text('Ignore until the week resets'));
    expect((more, change, ignore), (1, 1, 1));
  });

  testWidgets('a button is left out when it is given no action', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ShareWaitBlock(provider: 'Claude', window: 'week', onMore: () {}),
    );
    expect(find.text('Use more today'), findsOne);
    expect(find.text('Change the model'), findsNothing);
    expect(find.text('Ignore until the week resets'), findsNothing);
  });

  testWidgets('a failure is said under the block', (tester) async {
    await pumpKit(
      tester,
      ShareWaitBlock(
        provider: 'Claude',
        window: 'week',
        onMore: () {},
        failure: 'the host refused the choice',
      ),
    );
    expect(find.text('the host refused the choice'), findsOne);
  });

  testWidgets('the item screen draws the block while it waits on a share', (
    tester,
  ) async {
    await pumpKit(
      tester,
      WorkItemScreen(item: _view(_shareHold())),
      width: 1000,
      height: 1600,
    );
    expect(find.byType(ShareWaitBlock), findsOne);
    expect(
      find.text('Waiting for tomorrow\u2019s share of Claude'),
      findsWidgets,
    );
  });

  testWidgets('an item held by a full plan window draws no share block', (
    tester,
  ) async {
    await pumpKit(
      tester,
      WorkItemScreen(item: _view(_shareHold(share: false))),
      width: 1000,
      height: 1600,
    );
    expect(find.byType(ShareWaitBlock), findsNothing);
  });

  testWidgets('the item screen reports a refused choice in the block', (
    tester,
  ) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: _view(_shareHold()),
        shareWindow: 'week',
        shareUntil: 'the week resets',
        onShareMore: () async => 'the host refused the choice',
        onChangeShareModel: () {},
        onShareIgnore: () async => null,
      ),
      width: 1000,
      height: 1600,
    );
    await tester.tap(find.text('Use more today'));
    await tester.pump();
    expect(find.text('the host refused the choice'), findsOne);
  });

  testWidgets('a refusal goes when the hold moves to another provider', (
    tester,
  ) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: _view(_shareHold()),
        shareWindow: 'week',
        shareUntil: 'the week resets',
        onShareMore: () async => 'the host refused the choice',
      ),
      width: 1000,
      height: 1600,
    );
    await tester.tap(find.text('Use more today'));
    await tester.pump();
    expect(find.text('the host refused the choice'), findsOne);
    final next = FactoryHold(
      reason: 'provider_limit',
      step: 'implement',
      provider: 'ollama-cloud',
      until: '2026-12-30T00:00:00Z',
      share: true,
    );
    await pumpKit(
      tester,
      WorkItemScreen(
        item: _view(next),
        shareWindow: 'week',
        shareUntil: 'the week resets',
        onShareMore: () async => null,
      ),
      width: 1000,
      height: 1600,
    );
    expect(find.text('the host refused the choice'), findsNothing);
    expect(
      find.text('Waiting for tomorrow\u2019s share of Ollama Cloud'),
      findsWidgets,
    );
  });

  testWidgets('a refusal is cleared while the next choice is sent', (
    tester,
  ) async {
    Completer<String?>? pending;
    await pumpKit(
      tester,
      WorkItemScreen(
        item: _view(_shareHold()),
        shareWindow: 'week',
        shareUntil: 'the week resets',
        onShareMore: () async => 'the host refused the choice',
        onShareIgnore: () {
          final next = Completer<String?>();
          pending = next;
          return next.future;
        },
      ),
      width: 1000,
      height: 1600,
    );
    await tester.tap(find.text('Use more today'));
    await tester.pump();
    expect(find.text('the host refused the choice'), findsOne);
    await tester.tap(find.text('Ignore until the week resets'));
    await tester.pump();
    expect(find.text('the host refused the choice'), findsNothing);
    pending!.complete(null);
    await tester.pump();
  });

  testWidgets('the block goes when the hold does', (tester) async {
    await pumpKit(
      tester,
      WorkItemScreen(item: _view(_shareHold())),
      width: 1000,
      height: 1600,
    );
    expect(find.byType(ShareWaitBlock), findsOne);
    await pumpKit(
      tester,
      WorkItemScreen(item: _view(null)),
      width: 1000,
      height: 1600,
    );
    expect(find.byType(ShareWaitBlock), findsNothing);
  });
}
