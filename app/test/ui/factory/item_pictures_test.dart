import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show FactoryPictures, FactoryShot;
import 'package:marshal_app/src/model/item_pictures_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show WorkItemView;
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The work item's Pictures part (pictures P5).
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);
  final png = Uint8List.fromList(
    base64Decode(
      'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==',
    ),
  );

  Future<void> openChanges(
    WidgetTester tester,
    ItemPicturesModel model, {
    double width = 1200,
  }) async {
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of(
          'local',
          factoryItem(id: 'item-1', state: 'ready'),
        ),
        now: now,
        pulls: const [],
        pictures: model,
      ),
      width: width,
    );
    await tester.tap(find.text('Changes'));
    await tester.pump();
    await tester.pump();
  }

  ItemPicturesModel modelWith({
    List<ItemShotView> shots = const [],
    bool approved = true,
  }) => ItemPicturesModel.seeded(
    approved: approved
        ? const [
            ItemPictureView(
              name: 'mockup.png',
              about: 'The mockup',
              sha256: 'a1',
            ),
          ]
        : const [],
    shots: shots,
    bytes: {
      'a1': png,
      'b1': png,
      'b2': png,
      'b3': png,
      'b4': png,
      'e1': png,
      'e2': png,
    },
  );

  testWidgets('draws the approved picture, then before and after', (
    tester,
  ) async {
    final model = modelWith(
      shots: const [
        ItemShotView(
          screen: 'work item',
          caseName: 'ready',
          width: 390,
          theme: 'light',
          before: 'b1',
          after: 'b2',
        ),
        ItemShotView(
          screen: 'work item',
          caseName: 'ready',
          width: 1440,
          theme: 'light',
          before: 'b3',
          after: 'b4',
        ),
        ItemShotView(
          screen: 'work item',
          caseName: 'ready',
          width: 390,
          theme: 'dark',
          before: 'b3',
          after: 'b4',
        ),
      ],
    );
    await openChanges(tester, model);
    expect(find.text('Pictures'), findsOneWidget);
    final pairs = tester
        .widgetList<PicturePair>(find.byType(PicturePair))
        .toList();
    expect(pairs.length, 3);
    expect(pairs[0].semanticLabel, 'mockup.png, approved picture');
    expect(pairs[1].semanticLabel, 'work item, ready, 390, light');
    expect(pairs[1].before, isNotNull);
    expect(pairs[2].semanticLabel, 'work item, ready, 1440, light');
  });

  testWidgets('a new screen has no before', (tester) async {
    final model = modelWith(
      shots: const [
        ItemShotView(
          screen: 'new screen',
          caseName: 'ready',
          width: 390,
          theme: 'light',
          after: 'b2',
        ),
      ],
      approved: false,
    );
    await openChanges(tester, model);
    final pair = tester.widget<PicturePair>(find.byType(PicturePair));
    expect(pair.before, isNull);
    expect(find.byKey(const ValueKey('picture-before')), findsNothing);
  });

  testWidgets('an item without pictures draws nothing', (tester) async {
    final model = modelWith(approved: false);
    await openChanges(tester, model);
    expect(find.text('Pictures'), findsNothing);
    expect(find.byType(PicturePair), findsNothing);
  });

  testWidgets('a failed read offers another try', (tester) async {
    var calls = 0;
    final model = ItemPicturesModel.fromReads(
      read: () async {
        calls++;
        if (calls == 1) throw StateError('the bridge did not answer');
        return const FactoryPictures(
          approved: [],
          shots: [
            FactoryShot(
              screen: 'work item',
              case_: 'ready',
              width: 390,
              theme: 'light',
              after: 'b2',
            ),
          ],
        );
      },
      readPicture: (_) async => png,
    );
    await openChanges(tester, model);
    expect(find.text('Try again'), findsOneWidget);
    await tester.tap(find.text('Try again'));
    await tester.pump();
    await tester.pump();
    expect(calls, 2);
    expect(find.byType(PicturePair), findsOneWidget);
  });

  testWidgets('shows every state when asked', (tester) async {
    final model = modelWith(
      approved: false,
      shots: const [
        ItemShotView(
          screen: 'work item',
          caseName: 'ready',
          width: 390,
          theme: 'light',
          before: 'b1',
          after: 'b2',
        ),
        ItemShotView(
          screen: 'work item',
          caseName: 'empty',
          width: 390,
          theme: 'light',
          before: 'e1',
          after: 'e2',
        ),
      ],
    );
    await openChanges(tester, model);
    expect(find.byType(PicturePair), findsOneWidget);
    await tester.ensureVisible(find.text('Show every state'));
    await tester.pump();
    await tester.tap(find.text('Show every state'));
    await tester.pump();
    expect(find.byType(PicturePair), findsNWidgets(2));
  });

  testWidgets('opens a picture full size', (tester) async {
    final model = modelWith(
      approved: false,
      shots: const [
        ItemShotView(
          screen: 'work item',
          caseName: 'ready',
          width: 390,
          theme: 'light',
          before: 'b1',
          after: 'b2',
        ),
      ],
    );
    await openChanges(tester, model);
    await tester.tap(find.byType(Image).last);
    await tester.pump();
    expect(find.byType(Sheet), findsOneWidget);
  });

  testWidgets('a picture to check comes first', (tester) async {
    final model = ItemPicturesModel.seeded(
      approved: const [],
      shots: const [
        ItemShotView(
          screen: 'work item',
          caseName: 'ready',
          width: 1440,
          theme: 'light',
          before: 'b3',
          after: 'b4',
        ),
        ItemShotView(
          screen: 'work item',
          caseName: 'empty',
          width: 390,
          theme: 'light',
          before: 'e1',
          after: 'e2',
        ),
        ItemShotView(
          screen: 'work item',
          caseName: 'ready',
          width: 390,
          theme: 'light',
          before: 'b1',
          after: 'b2',
        ),
      ],
      bytes: {
        'b1': _onePixel,
        'b2': _onePixel,
        'b3': _onePixel,
        'b4': _onePixel,
        'e1': _onePixel,
        'e2': _onePixel,
      },
      screens: const ItemScreensLookView(
        round: 1,
        changed: 28,
        looked: 28,
        faults: [
          ItemScreensFaultView(
            screen: 'work item',
            caseName: 'empty',
            width: 390,
            theme: 'light',
            problem: 'Text or a control is cut off by an edge.',
            sure: 'cut off: 96%',
          ),
        ],
      ),
    );
    await openChanges(tester, model);
    final pairs = tester
        .widgetList<PicturePair>(find.byType(PicturePair))
        .toList();
    expect(pairs.length, 3);
    expect(pairs.first.semanticLabel, 'work item, empty, 390, light');
    expect(
      find.text('Text or a control is cut off by an edge. (cut off: 96%)'),
      findsOneWidget,
    );
    expect(
      find.text('Looked at 28 changed pictures: 1 to check'),
      findsOneWidget,
    );
  });

  testWidgets('no pictures to check still says so', (tester) async {
    final model = ItemPicturesModel.seeded(
      kind: ItemPicturesKind.none,
      screens: const ItemScreensLookView(round: 1, changed: 0, looked: 0),
    );
    await openChanges(tester, model);
    expect(find.text('No pictures to check'), findsOneWidget);
  });

  testWidgets('it fits a 390 px phone', (tester) async {
    final model = ItemPicturesModel.seeded(
      approved: const [],
      shots: const [
        ItemShotView(
          screen: 'work item',
          caseName: 'ready',
          width: 390,
          theme: 'light',
          before: 'b1',
          after: 'b2',
        ),
      ],
      bytes: {'b1': _onePixel, 'b2': _onePixel},
      screens: const ItemScreensLookView(
        round: 1,
        changed: 28,
        looked: 12,
        faults: [
          ItemScreensFaultView(
            screen: 'work item',
            caseName: 'ready',
            width: 390,
            theme: 'light',
            problem:
                'Text or a control is cut off by an edge or runs out of its '
                'box.',
            sure: 'cut off: 96%',
          ),
        ],
      ),
    );
    await openChanges(tester, model, width: 390);
    expect(tester.takeException(), isNull);
    expect(
      find.text('Looked at 12 of 28 changed pictures: 1 to check'),
      findsOneWidget,
    );
  });
}

final Uint8List _onePixel = Uint8List.fromList(
  base64Decode(
    'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==',
  ),
);
