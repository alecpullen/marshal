import 'dart:async';
import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show FactoryPictures, FactoryShot;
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
}
