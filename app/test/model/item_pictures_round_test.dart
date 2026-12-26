import 'dart:async';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show
        FactoryPictures,
        FactoryScreensFault,
        FactoryScreensLook,
        FactorySecondLook,
        FactoryShot;
import 'package:marshal_app/src/model/item_pictures_model.dart';

/// The model's behaviour across rounds (pictures P5).
void main() {
  final png = Uint8List.fromList([1, 2, 3]);

  FactoryPictures picturesFor(String sha, {int round = 1}) => FactoryPictures(
    approved: const [],
    shots: [
      FactoryShot(
        screen: 'work item',
        case_: 'ready',
        width: 390,
        theme: 'light',
        after: sha,
      ),
    ],
    round: round,
  );

  test('a later round drops the bytes of the round it replaced', () async {
    var round = 1;
    final model = ItemPicturesModel.fromReads(
      read: () async => picturesFor('old$round', round: round),
      readPicture: (sha) async => png,
    );
    await model.read();
    await model.ensure('old1');
    expect(model.bytesOf('old1'), isNotNull);

    round = 2;
    await model.read();
    await model.ensure('old2');
    expect(model.bytesOf('old2'), isNotNull);
    // The picture the item no longer names is not held on to.
    expect(model.bytesOf('old1'), isNull);
    expect(model.isLoading('old1'), isFalse);
  });

  test('a round that moves during an in-flight read is read again', () async {
    var calls = 0;
    final gate = Completer<FactoryPictures>();
    final model = ItemPicturesModel.fromReads(
      read: () {
        calls++;
        if (calls == 1) return gate.future;
        return Future.value(picturesFor('new', round: 2));
      },
      readPicture: (sha) async => png,
    );
    final first = model.read();
    // The round moved while the first read was awaiting: the second call is
    // not dropped, it runs when the first lands.
    await model.read();
    gate.complete(picturesFor('old', round: 1));
    await first;
    await Future<void>.delayed(Duration.zero);
    expect(calls, 2);
    expect(model.round, 2);
    expect(model.shots.single.after, 'new');
  });

  test('a failed read leaves the pictures', () async {
    final model = ItemPicturesModel.fromReads(
      read: () async => picturesFor('a1'),
      readPicture: (_) async => png,
      readSecondLook: () async => throw StateError('no second look'),
    );
    await model.read();
    expect(model.kind, ItemPicturesKind.ready);
    expect(model.shots.single.after, 'a1');
    expect(model.screens, isNull);
    await model.ensure('a1');
    expect(model.bytesOf('a1'), isNotNull);
  });

  test('a second look is read with the pictures', () async {
    final model = ItemPicturesModel.fromReads(
      read: () async => picturesFor('a1'),
      readPicture: (_) async => png,
      readSecondLook: () async => FactorySecondLook(
        mode: 'on',
        nits: const [],
        screens: FactoryScreensLook(
          mode: 'on',
          round: 1,
          changed: 28,
          looked: 28,
          faults: const [
            FactoryScreensFault(
              shot: FactoryShot(
                screen: 'work item',
                case_: 'ready',
                width: 390,
                theme: 'light',
                after: 'a1',
              ),
              problem: 'Cut off at the edge.',
              sure: 'cut off: 96%',
            ),
          ],
        ),
      ),
    );
    await model.read();
    expect(model.screensLine, 'Looked at 28 changed pictures: 1 to check');
    expect(model.faultOf(model.shots.single)?.problem, 'Cut off at the edge.');
  });

  test('a stale look goes when the round moves and its read fails', () async {
    var round = 1;
    var failLook = false;
    final model = ItemPicturesModel.fromReads(
      read: () async => picturesFor('a$round', round: round),
      readPicture: (_) async => png,
      readSecondLook: () async {
        if (failLook) throw StateError('no second look');
        return FactorySecondLook(
          mode: 'on',
          nits: const [],
          screens: FactoryScreensLook(
            mode: 'on',
            round: round,
            changed: 28,
            looked: 28,
            faults: const [
              FactoryScreensFault(
                shot: FactoryShot(
                  screen: 'work item',
                  case_: 'ready',
                  width: 390,
                  theme: 'light',
                  after: 'a1',
                ),
                problem: 'Cut off.',
              ),
            ],
          ),
        );
      },
    );
    await model.read();
    expect(model.screensLine, 'Looked at 28 changed pictures: 1 to check');

    round = 2;
    failLook = true;
    await model.read();
    expect(model.round, 2);
    expect(model.screens, isNull);
    expect(model.screensLine, isNull);
    expect(model.faultOf(model.shots.single), isNull);
  });

  test('a look from a newer review round stays over older pictures', () async {
    var failLook = false;
    final model = ItemPicturesModel.fromReads(
      read: () async => picturesFor('a1', round: 1),
      readPicture: (_) async => png,
      readSecondLook: () async {
        if (failLook) throw StateError('no second look');
        // The reviewed round made no pictures, so the pictures record is
        // still round 1 while the look is round 2's.
        return const FactorySecondLook(
          mode: 'on',
          nits: [],
          screens: FactoryScreensLook(
            mode: 'on',
            round: 2,
            changed: 0,
            looked: 0,
            faults: [],
          ),
        );
      },
    );
    await model.read();
    expect(model.screensLine, 'No pictures to check');

    failLook = true;
    await model.read();
    expect(model.round, 1);
    expect(model.screens?.round, 2);
  });

  test('each line says what was looked at', () {
    ItemScreensLookView look(int changed, int looked, int faults) =>
        ItemScreensLookView(
          round: 1,
          changed: changed,
          looked: looked,
          faults: [
            for (var i = 0; i < faults; i++)
              const ItemScreensFaultView(
                screen: 'work item',
                caseName: 'ready',
                width: 390,
                theme: 'light',
                problem: 'Cut off.',
              ),
          ],
        );
    expect(
      ItemPicturesModel.seeded(screens: look(0, 0, 0)).screensLine,
      'No pictures to check',
    );
    expect(
      ItemPicturesModel.seeded(screens: look(28, 28, 0)).screensLine,
      'Looked at 28 changed pictures: nothing to check',
    );
    expect(
      ItemPicturesModel.seeded(screens: look(28, 28, 1)).screensLine,
      'Looked at 28 changed pictures: 1 to check',
    );
    expect(
      ItemPicturesModel.seeded(screens: look(28, 12, 1)).screensLine,
      'Looked at 12 of 28 changed pictures: 1 to check',
    );
  });
}
