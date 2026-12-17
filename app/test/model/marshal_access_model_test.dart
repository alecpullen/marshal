import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/marshal_access_model.dart';

/// The project's default access, read and written through the bridge's own
/// versioned route: one field at a time, the whole layer each write, and a
/// conflict kept rather than swallowed.
void main() {
  /// A model over closures, recording every write it is asked to make.
  ({MarshalAccessModel model, List<PutMarshalAccessDefaultRequest> writes})
  fixture({
    MarshalFactoryAccess? stored,
    bool editable = true,
    String projectId = 'p-1',
    Object? Function(PutMarshalAccessDefaultRequest write)? refuse,
  }) {
    final writes = <PutMarshalAccessDefaultRequest>[];
    final model = MarshalAccessModel(
      projectId: projectId,
      read: () async =>
          marshalAccessFixture(stored: stored, editable: editable),
      write: (write) async {
        writes.add(write);
        final failure = refuse?.call(write);
        if (failure != null) throw failure;
        return marshalAccessFixture(
          stored: write.access,
          editable: editable,
          version: 'v2',
        );
      },
    );
    return (model: model, writes: writes);
  }

  test('allow writes one field on the whole layer', () async {
    final f = fixture(stored: const MarshalFactoryAccess(read: true));
    await f.model.load();
    await f.model.set('createDraft', AccessChoice.allow);

    final write = f.writes.single;
    expect(write.projectID, 'p-1');
    expect(write.version, 'v1', reason: 'a write names the version it read');
    expect(write.access.createDraft, isTrue);
    expect(
      write.access.read,
      isTrue,
      reason: 'the layer is sent whole, so another field cannot be cleared',
    );
  });

  test('deny writes an explicit false', () async {
    final f = fixture(stored: const MarshalFactoryAccess(createDraft: true));
    await f.model.load();
    await f.model.set('createDraft', AccessChoice.deny);

    expect(f.writes.single.access.createDraft, isFalse);
    expect(f.model.choiceOf('createDraft'), AccessChoice.deny);
  });

  test('inherit writes a null, not the value it had', () async {
    final f = fixture(stored: const MarshalFactoryAccess(createDraft: true));
    await f.model.load();
    await f.model.set('createDraft', AccessChoice.inherit);

    // A null is the inherit: keeping the stored true would make "Inherit"
    // impossible to choose.
    expect(f.writes.single.access.createDraft, isNull);
    expect(f.model.choiceOf('createDraft'), AccessChoice.inherit);
  });

  test('the authority menu writes its value, and inherit clears it', () async {
    final f = fixture(
      stored: const MarshalFactoryAccess(approvalAuthority: 'user_directed'),
    );
    await f.model.load();
    expect(f.model.authority, 'user_directed');
    expect(f.model.effectiveWords(marshalAuthorityField), 'When you direct it');

    await f.model.setAuthority('standing');
    expect(f.writes.last.access.approvalAuthority, 'standing');

    await f.model.setAuthority(null);
    expect(f.writes.last.access.approvalAuthority, isNull);
  });

  test('a stale write keeps the choice and re-reads the winner', () async {
    final f = fixture(
      stored: const MarshalFactoryAccess(read: true),
      refuse: (write) => BridgeFailure(409, 'the layer moved'),
    );
    await f.model.load();
    await f.model.set('createDraft', AccessChoice.allow);

    expect(f.model.stale, isTrue);
    expect(f.model.pending?.createDraft, isTrue);
    expect(f.model.pendingField, 'createDraft');
    expect(f.model.pendingWords, 'Create drafts: Allowed');
    expect(f.model.failure, isNull, reason: 'a conflict is not a failure');
  });

  test(
    'a field this build draws no control for travels back with the write',
    () async {
      final f = fixture(
        stored: const MarshalFactoryAccess(
          merge: true,
          mergeAuthority: 'standing',
          mergeStanding: MergeStandingGrant(grantedBy: 'studio'),
          operate: true,
          operateAuthority: 'user_directed',
        ),
      );
      await f.model.load();
      await f.model.set('createDraft', AccessChoice.allow);
      await f.model.setAuthority('standing');

      for (final write in f.writes) {
        expect(write.access.merge, isTrue, reason: 'merge must survive');
        expect(write.access.mergeAuthority, 'standing');
        expect(
          write.access.mergeStanding?.grantedBy,
          'studio',
          reason: 'a standing merge grant must survive',
        );
        expect(write.access.operate, isTrue);
        expect(write.access.operateAuthority, 'user_directed');
      }
    },
  );

  test('applying a kept choice rebases its one field on the winner', () async {
    var refused = false;
    final writes = <PutMarshalAccessDefaultRequest>[];
    final model = MarshalAccessModel(
      projectId: 'p-1',
      // After the conflict the winner has changed another field: `read` is
      // now false. Applying the person's choice must keep that.
      read: () async => marshalAccessFixture(
        stored: refused
            ? const MarshalFactoryAccess(read: false)
            : const MarshalFactoryAccess(read: true),
        version: refused ? 'v2' : 'v1',
      ),
      write: (write) async {
        writes.add(write);
        if (!refused) {
          refused = true;
          throw BridgeFailure(409, 'the layer moved');
        }
        return marshalAccessFixture(version: 'v3');
      },
    );
    await model.load();
    await model.set('editDraft', AccessChoice.allow);
    expect(model.stale, isTrue);

    await model.applyPending();
    final write = writes.last;
    expect(write.version, 'v2', reason: 'the version that won');
    expect(write.access.editDraft, isTrue);
    expect(
      write.access.read,
      isFalse,
      reason: 'the winner\'s change to another field survives',
    );
    expect(model.stale, isFalse);
  });

  test('applying a kept choice writes against the version that won', () async {
    var refused = false;
    final writes = <PutMarshalAccessDefaultRequest>[];
    final model = MarshalAccessModel(
      projectId: 'p-1',
      read: () async => marshalAccessFixture(version: refused ? 'v2' : 'v1'),
      write: (write) async {
        writes.add(write);
        if (!refused) {
          refused = true;
          throw BridgeFailure(409, 'the layer moved');
        }
        return marshalAccessFixture(version: 'v3');
      },
    );
    await model.load();
    await model.set('editDraft', AccessChoice.allow);
    expect(model.stale, isTrue);

    await model.applyPending();
    expect(writes, hasLength(2));
    expect(writes.last.version, 'v2', reason: 'the version that won');
    expect(writes.last.access.editDraft, isTrue);
    expect(model.stale, isFalse);
  });

  test(
    'a view the bridge does not let this surface edit writes nothing',
    () async {
      final f = fixture(editable: false);
      await f.model.load();
      expect(f.model.editable, isFalse);

      await f.model.set('createDraft', AccessChoice.allow);
      expect(f.writes, isEmpty);
      expect(f.model.failure, isNotNull);
    },
  );

  test('a project with no id reads nothing and says so', () async {
    var read = false;
    final model = MarshalAccessModel(
      projectId: '',
      read: () async {
        read = true;
        return marshalAccessFixture();
      },
      write: (_) async => marshalAccessFixture(),
    );
    await model.load();

    expect(model.hasProjectId, isFalse);
    expect(read, isFalse, reason: 'the route is keyed by the id alone');
    expect(model.loaded, isFalse);
  });
}
