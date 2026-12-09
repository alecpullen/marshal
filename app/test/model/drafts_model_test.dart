import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/drafts_model.dart';

/// One draft's content, as the editor holds it.
WorkingDraftContent _content(String title, {String plan = ''}) =>
    WorkingDraftContent(
      title: title,
      plan: plan,
      spec: '',
      repoID: 'repo-1',
      targetBranchOverride: '',
      workspaceOverride: '',
      implementerOverride: '',
      reviewerOverride: '',
      reviewerInstructions: '',
      maxRoundsOverride: '',
      ciPollOverride: '',
      ciWaitOverride: '',
      checksMode: 'inherit',
      expectedChecksText: '',
      native: true,
      nativeChosen: false,
      implementerAuto: true,
      noRequiredCIAcknowledged: false,
    );

/// The bridge's answer to one draft read, version and title included.
WorkingDraft _draft(
  String id, {
  int version = 1,
  String title = 'Mine',
  String state = 'editing',
  String updatedAt = '2026-11-17T04:00:00Z',
}) => WorkingDraft(
  id: id,
  projectRoot: '/home/u/marshal',
  version: version,
  state: state,
  content: _content(title),
  updatedAt: updatedAt,
);

/// A drafts model whose every route is recorded, so a test asserts exactly
/// what was written.
class _Routes {
  final creates = <WorkingDraftCreateRequest>[];
  final saves = <WorkingDraftSaveRequest>[];
  final reads = <String>[];
  final conversions = <WorkingDraftConvertRequest>[];

  /// The draft the bridge already holds: what a save is compared against and
  /// what a conflict read answers.
  WorkingDraft held = _draft('d-1', version: 3);

  /// What a save answers: null for the draft it wrote, or the failure the
  /// bridge would give.
  BridgeFailure? saveFailure;
  BridgeFailure? createFailure;

  /// What a conversion answers: the failure the bridge would give, and the
  /// state the draft is left in for the read-back to find.
  BridgeFailure? convertFailure;
  String convertState = 'converted';

  /// Whether a failed conversion leaves the stored draft where it was. True is
  /// a request the bridge never accepted, so the same version is retried.
  bool convertKeepsDraft = false;

  /// When set, a save waits for it before answering, so a test can look at the
  /// model while the write is in flight.
  Completer<void>? hold;

  DraftsModel model({Duration autosave = const Duration(seconds: 2)}) =>
      DraftsModel(
        projectRoot: '/home/u/marshal',
        autosave: autosave,
        create: (request) async {
          creates.add(request);
          if (createFailure != null) throw createFailure!;
          held = _draft('d-2', title: request.content.title);
          return held;
        },
        save: (id, request) async {
          saves.add(request);
          if (hold != null) await hold!.future;
          if (saveFailure != null) throw saveFailure!;
          held = _draft(
            id,
            version: held.version + 1,
            title: request.content.title,
          );
          return held;
        },
        read: (id) async {
          reads.add(id);
          return held;
        },
        list: (root) async => [held],
        remove: (id, request) async {},
        convert: (id, request) async {
          conversions.add(request);
          if (convertFailure != null && convertKeepsDraft) {
            throw convertFailure!;
          }
          if (convertFailure != null) {
            // A refusal returns the draft to editing carrying the reason; an
            // unknown outcome leaves it converting. The caller reads it back.
            held = WorkingDraft(
              id: id,
              projectRoot: held.projectRoot,
              version: held.version + 2,
              state: convertState,
              content: held.content,
              updatedAt: held.updatedAt,
              factoryItemID: convertState == 'converted' ? 'item-9' : '',
              error: convertState == 'editing' ? 'the factory refused it' : '',
            );
            throw convertFailure!;
          }
          held = WorkingDraft(
            id: id,
            projectRoot: held.projectRoot,
            version: held.version + 2,
            state: 'converted',
            content: held.content,
            updatedAt: held.updatedAt,
            factoryItemID: 'item-9',
          );
          return WorkingDraftConversion(draft: held, item: null);
        },
      );
}

void main() {
  test('autosaves after two seconds', () async {
    final routes = _Routes();
    // The default is the two seconds F6 decision 10 states.
    final model = DraftsModel(
      projectRoot: '/home/u/marshal',
      create: (request) async => _draft('d-1'),
      save: (id, request) async => _draft(id),
      read: (id) async => _draft(id),
      list: (root) async => const [],
      remove: (id, request) async {},
      convert: (id, request) async => WorkingDraftConversion(draft: _draft(id)),
    );
    addTearDown(model.dispose);
    expect(model.autosave, const Duration(seconds: 2));

    // A model with a window a test can wait out: two edits inside the window
    // are one save, and it happens only after the window has passed.
    final fast = routes.model(autosave: const Duration(milliseconds: 40));
    addTearDown(fast.dispose);
    fast.adopt(routes.held);
    fast.scheduleSave(_content('First'));
    fast.scheduleSave(_content('Second'));

    expect(routes.saves, isEmpty, reason: 'nothing is saved before the window');
    await Future<void>.delayed(const Duration(milliseconds: 90));
    expect(routes.saves, hasLength(1), reason: 'one save for two edits');
    expect(routes.saves.single.content.title, 'Second');
  });

  test('a stale save shows both', () async {
    final routes = _Routes()..saveFailure = BridgeFailure(409, 'conflict');
    // The version that won, which the conflict read answers with.
    routes.held = _draft('d-1', version: 5, title: 'Theirs');
    final model = routes.model(autosave: const Duration(milliseconds: 10));
    addTearDown(model.dispose);
    model.adopt(_draft('d-1', version: 3, title: 'Mine'));

    model.scheduleSave(_content('Mine'));
    await Future<void>.delayed(const Duration(milliseconds: 40));

    expect(model.conflict, DraftConflict.changedElsewhere);
    expect(model.mine?.title, 'Mine');
    expect(model.theirsVersion?.title, 'Theirs');
    expect(model.theirsVersion?.version, 5);
  });

  test('keep mine overwrites with the new version', () async {
    final routes = _Routes()..saveFailure = BridgeFailure(409, 'conflict');
    routes.held = _draft('d-1', version: 5, title: 'Theirs');
    final model = routes.model(autosave: const Duration(milliseconds: 10));
    addTearDown(model.dispose);
    model.adopt(_draft('d-1', version: 3, title: 'Mine'));
    model.scheduleSave(_content('Mine'));
    await Future<void>.delayed(const Duration(milliseconds: 40));
    expect(model.conflict, DraftConflict.changedElsewhere);

    // The deliberate overrule names the version that won, not the stale one.
    routes.saveFailure = null;
    await model.keepMine();

    expect(routes.saves.last.expectedVersion, 5);
    expect(routes.saves.last.content.title, 'Mine');
    expect(model.conflict, DraftConflict.none);
  });

  test('take theirs replaces the form', () async {
    final routes = _Routes()..saveFailure = BridgeFailure(409, 'conflict');
    routes.held = _draft('d-1', version: 5, title: 'Theirs');
    final model = routes.model(autosave: const Duration(milliseconds: 10));
    addTearDown(model.dispose);
    model.adopt(_draft('d-1', version: 3, title: 'Mine'));
    model.scheduleSave(_content('Mine'));
    await Future<void>.delayed(const Duration(milliseconds: 40));

    await model.takeTheirs();

    expect(model.conflict, DraftConflict.none);
    expect(model.draft?.version, 5);
    expect(model.draft?.content.title, 'Theirs');
  });

  test('deleted elsewhere offers save as new', () async {
    final routes = _Routes()..saveFailure = BridgeFailure(404, 'not found');
    final model = routes.model(autosave: const Duration(milliseconds: 10));
    addTearDown(model.dispose);
    model.adopt(_draft('d-1', version: 3));
    model.scheduleSave(_content('Kept'));

    await Future<void>.delayed(const Duration(milliseconds: 40));

    expect(model.conflict, DraftConflict.deletedElsewhere);

    routes.saveFailure = null;
    await model.saveAsNew();

    expect(routes.creates, hasLength(1));
    expect(routes.creates.single.content.title, 'Kept');
    expect(routes.creates.single.projectRoot, '/home/u/marshal');
    expect(model.conflict, DraftConflict.none);
    expect(model.draftID, 'd-2');
  });

  test('a draft deleted elsewhere is not edited over', () async {
    final routes = _Routes()..saveFailure = BridgeFailure(404, 'not found');
    final model = routes.model(autosave: const Duration(milliseconds: 10));
    addTearDown(model.dispose);
    model.adopt(_draft('d-1', version: 3));
    model.scheduleSave(_content('Kept'));
    await Future<void>.delayed(const Duration(milliseconds: 40));

    expect(model.editable, isFalse);
    model.scheduleSave(_content('Typed after the deletion'));
    await Future<void>.delayed(const Duration(milliseconds: 40));

    // No second write: a deleted draft takes no save.
    expect(routes.saves, hasLength(1));
  });

  group('persistence', () {
    test('a draft the bridge holds is saved', () async {
      final routes = _Routes();
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);

      expect(
        model.persistence,
        DraftPersistence.localEdits,
        reason: 'no draft is open and nothing has been sent',
      );
      model.adopt(_draft('d-1', version: 3));

      expect(model.persistence, DraftPersistence.saved);
      expect(model.persistenceLabel, 'Saved to the bridge');
      expect(model.persistenceConsequence, contains('another device'));
      expect(
        model.persistenceConsequence,
        contains('reload'),
        reason: 'nothing is claimed about surviving a reload',
      );
    });

    test('edits queued for autosave are only in this editor', () async {
      final routes = _Routes();
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));

      model.scheduleSave(_content('Typed'));

      expect(model.persistence, DraftPersistence.localEdits);
      expect(model.persistenceLabel, 'Only in this editor');
      expect(model.persistenceConsequence, contains('has not taken'));
      expect(routes.saves, isEmpty, reason: 'the window has not passed');
    });

    test('a write in flight reads as saving', () async {
      final routes = _Routes()..hold = Completer<void>();
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));
      model.scheduleSave(_content('Typed'));

      final write = model.saveNow();
      await Future<void>.delayed(Duration.zero);
      expect(model.persistence, DraftPersistence.saving);
      expect(model.persistenceLabel, 'Saving…');
      expect(model.persistenceConsequence, contains('now'));

      routes.hold!.complete();
      await write;
      expect(model.persistence, DraftPersistence.saved);
    });

    test('a failing save is not retried by the close', () async {
      final routes = _Routes()
        ..hold = Completer<void>()
        ..saveFailure = BridgeFailure(500, 'the bridge broke');
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));
      model.scheduleSave(_content('Typed'));

      final write = model.saveNow();
      await Future<void>.delayed(Duration.zero);
      // The sheet closes while that write is still unanswered, so the close
      // waits for it — and must then stop. Sending the same text again would
      // meet the same stale version and repeat the refusal, and the conflict
      // read it raises would run twice for one edit.
      final close = model.saveNow();
      await Future<void>.delayed(Duration.zero);
      routes.hold!.complete();
      await write;
      await close;

      expect(
        routes.saves,
        hasLength(1),
        reason: 'the refused text is written when something resolves it',
      );
      expect(model.persistence, DraftPersistence.failed);
    });

    test('edits typed during a write stay unsaved', () async {
      final routes = _Routes()..hold = Completer<void>();
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));
      model.scheduleSave(_content('First'));

      final write = model.saveNow();
      await Future<void>.delayed(Duration.zero);
      expect(model.persistence, DraftPersistence.saving);

      // The person keeps typing while the bridge is taking the first text.
      model.scheduleSave(_content('Second'));

      routes.hold!.complete();
      await write;

      // The bridge holds the first text and nothing else. The newer edit is
      // still only here, so calling the draft "saved" would claim another
      // device sees words the bridge never received.
      expect(routes.saves.single.content.title, 'First');
      expect(model.persistence, DraftPersistence.localEdits);
      expect(model.persistenceLabel, 'Only in this editor');
    });

    test(
      'a failed save reports itself, keeps the text and retries nothing',
      () async {
        var offline = true;
        final saves = <WorkingDraftSaveRequest>[];
        final model = DraftsModel(
          projectRoot: '/home/u/marshal',
          autosave: const Duration(milliseconds: 10),
          create: (request) async => _draft('d-1'),
          save: (id, request) async {
            saves.add(request);
            if (offline) throw Exception('offline');
            return _draft(id, version: 4, title: request.content.title);
          },
          read: (id) async => _draft(id),
          list: (root) async => const [],
          remove: (id, request) async {},
          convert: (id, request) async =>
              WorkingDraftConversion(draft: _draft(id)),
        );
        addTearDown(model.dispose);
        model.adopt(_draft('d-1', version: 3));
        model.scheduleSave(_content('Typed'));

        await Future<void>.delayed(const Duration(milliseconds: 40));
        expect(model.persistence, DraftPersistence.failed);
        expect(model.persistenceLabel, 'Not saved');
        expect(model.persistenceConsequence, contains('did not reach'));
        expect(model.failure, contains('offline'));
        expect(saves, hasLength(1));

        // No blind retry: the window passes again and nothing is re-posted.
        await Future<void>.delayed(const Duration(milliseconds: 40));
        expect(
          saves,
          hasLength(1),
          reason: 'nothing is sent again automatically',
        );

        // The text is intact: a deliberate save still has it to send, under a
        // request of its own.
        offline = false;
        await model.saveNow();
        expect(saves, hasLength(2));
        expect(saves.last.content.title, 'Typed');
        expect(saves.last.requestID, isNot(saves.first.requestID));
        expect(model.persistence, DraftPersistence.saved);
      },
    );

    test('two editors conflict twice in a row', () async {
      final routes = _Routes()..saveFailure = BridgeFailure(409, 'conflict');
      routes.held = _draft('d-1', version: 5, title: 'Theirs 5');
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3, title: 'Mine'));
      model.scheduleSave(_content('Mine'));

      await model.saveNow();
      expect(model.persistence, DraftPersistence.conflict);
      expect(model.persistenceLabel, 'Changed elsewhere');
      expect(model.theirsVersion?.version, 5);

      // The other editor saves again while this one decides: the overrule is
      // stale too, and is refused rather than written over.
      routes.held = _draft('d-1', version: 6, title: 'Theirs 6');
      await model.keepMine();
      expect(model.conflict, DraftConflict.changedElsewhere);
      expect(model.theirsVersion?.version, 6);
      expect(model.persistence, DraftPersistence.conflict);

      routes.saveFailure = null;
      await model.keepMine();
      expect(model.conflict, DraftConflict.none);
      expect(model.persistence, DraftPersistence.saved);
      expect(
        [for (final save in routes.saves) save.expectedVersion],
        [3, 5, 6],
      );
      expect(
        routes.saves.map((save) => save.requestID).toSet(),
        hasLength(3),
        reason: 'each write names itself',
      );
    });

    test('a draft deleted elsewhere reads as a conflict, not a save', () async {
      final routes = _Routes()..saveFailure = BridgeFailure(404, 'not found');
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));
      model.scheduleSave(_content('Kept'));

      await model.saveNow();

      expect(model.persistence, DraftPersistence.conflict);
      expect(model.persistenceLabel, 'Deleted elsewhere');
      expect(model.persistenceConsequence, contains('deleted elsewhere'));
      expect(model.editable, isFalse);
    });

    test('a converted draft is read only', () async {
      final routes = _Routes();
      final model = routes.model(autosave: const Duration(milliseconds: 10));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', state: 'converted'));

      expect(model.persistence, DraftPersistence.readOnly);
      expect(model.persistenceLabel, 'Converted, read only');
      expect(model.persistenceConsequence, contains('read only'));

      model.scheduleSave(_content('Typed after conversion'));
      await Future<void>.delayed(const Duration(milliseconds: 40));
      expect(routes.saves, isEmpty, reason: 'a converted draft takes no save');
      expect(model.persistence, DraftPersistence.readOnly);
    });
  });

  group('conversion', () {
    test('convert creates the draft when nothing has been saved', () async {
      final routes = _Routes();
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      // An untouched review: the autosave window has not passed, so nothing
      // has been written and no draft exists yet. Without a create here, an
      // approval would freeze nothing and say nothing.
      model.scheduleSave(_content('Reviewed but unsaved'));

      final item = await model.convert(settingsVersion: '"s"');

      expect(
        routes.creates,
        hasLength(1),
        reason: 'the review becomes a draft',
      );
      expect(routes.creates.single.content.title, 'Reviewed but unsaved');
      expect(routes.saves, isEmpty, reason: 'there was none to save over');
      expect(routes.conversions, hasLength(1));
      expect(
        routes.conversions.single.expectedVersion,
        1,
        reason: 'the version the create answered',
      );
      expect(item, 'item-9');
    });

    test('convert waits for a save already in flight', () async {
      final routes = _Routes()..hold = Completer<void>();
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));
      model.scheduleSave(_content('Typed'));
      // The autosave fired and is writing when the person approves: the
      // conversion must wait for that answer, not read the state before it.
      final write = model.saveNow();
      await Future<void>.delayed(Duration.zero);

      final converting = model.convert(settingsVersion: '"s"');
      await Future<void>.delayed(Duration.zero);
      routes.hold!.complete();
      await write;
      expect(await converting, 'item-9');

      expect(
        routes.saves,
        hasLength(1),
        reason: 'the queued edit was already being written',
      );
      expect(
        routes.conversions.single.expectedVersion,
        4,
        reason: 'the version that write produced',
      );
    });

    test('convert saves what is queued first', () async {
      final routes = _Routes();
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));
      model.scheduleSave(_content('Typed'));

      final item = await model.convert(settingsVersion: '"settings-1"');

      expect(routes.saves, hasLength(1), reason: 'the queued edit is written');
      expect(routes.conversions, hasLength(1));
      expect(
        routes.conversions.single.expectedVersion,
        4,
        reason: 'the version the save produced, not the stale one',
      );
      expect(
        routes.conversions.single.settingsVersion,
        '"settings-1"',
        reason: 'the version the review displayed is what is sent',
      );
      expect(item, 'item-9');
    });

    test('a converted draft names its item', () async {
      final routes = _Routes();
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));

      expect(await model.convert(settingsVersion: '"s"'), 'item-9');
      expect(model.conversion, DraftConversion.converted);
      expect(model.itemID, 'item-9');
      expect(model.conversionWords, isNull, reason: 'nothing to report');
      expect(model.editable, isFalse, reason: 'a converted draft is read only');
    });

    test('a converted draft is not converted again', () async {
      final routes = _Routes();
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));

      expect(await model.convert(settingsVersion: '"s"'), 'item-9');
      final sent = routes.conversions.length;

      // The draft is an item already: approving again sends nothing rather
      // than posting a second conversion of a finished draft.
      expect(await model.convert(settingsVersion: '"s"'), isNull);
      expect(routes.conversions, hasLength(sent));
      expect(model.conversion, DraftConversion.converted);
      expect(model.itemID, 'item-9', reason: 'the item it already made');
    });

    test(
      'a refused conversion keeps the draft editable and says why',
      () async {
        final routes = _Routes()
          ..convertFailure = BridgeFailure(409, 'conflict')
          ..convertState = 'editing';
        final model = routes.model(autosave: const Duration(seconds: 30));
        addTearDown(model.dispose);
        model.adopt(_draft('d-1', version: 3));

        expect(await model.convert(settingsVersion: '"s"'), isNull);

        // The answer is the draft's own state and the reason it carries: the
        // bridge put it back in editing, so the review can be corrected.
        expect(model.conversion, DraftConversion.refused);
        expect(model.conversionWords, 'the factory refused it');
        expect(model.itemID, isNull);
        expect(model.editable, isTrue);
        expect(model.persistence, DraftPersistence.saved);
      },
    );

    test('an unknown outcome is uncertain, not failed', () async {
      final routes = _Routes()
        ..convertFailure = BridgeFailure(409, 'uncertain')
        ..convertState = 'converting';
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));

      expect(await model.convert(settingsVersion: '"s"'), isNull);

      // Converting is neither a success nor a failure: the text is read only
      // and the words say the bridge has not decided.
      expect(model.conversion, DraftConversion.uncertain);
      expect(model.conversionWords, contains('has not said whether'));
      expect(model.itemID, isNull);
      expect(model.persistence, DraftPersistence.readOnly);
      expect(model.persistenceLabel, 'Converting, read only');
    });

    test(
      'an edit after an uncertain outcome is not dropped by check again',
      () async {
        final routes = _Routes()
          ..convertFailure = BridgeFailure(409, 'uncertain')
          ..convertState = 'converting';
        final model = routes.model(autosave: const Duration(seconds: 30));
        addTearDown(model.dispose);
        model.adopt(_draft('d-1', version: 3));

        expect(await model.convert(settingsVersion: '"s"'), isNull);
        expect(model.conversion, DraftConversion.uncertain);

        // While the outcome is unknown the draft is converting, and a
        // converting draft takes no write: text queued now is on screen only.
        model.scheduleSave(_content('Typed after the unknown outcome'));

        expect(await model.convert(settingsVersion: '"s"'), isNull);

        // Converting anyway would freeze the version from before that text and
        // lose it when the sheet closes, so nothing is sent and the words say
        // the text is not part of the item.
        expect(routes.conversions, hasLength(1), reason: 'no second request');
        expect(model.conversion, DraftConversion.uncertain);
        expect(model.conversionWords, contains('cannot be saved'));
      },
    );

    test('a retry of the same version sends the same request id', () async {
      final routes = _Routes()
        ..convertFailure = BridgeFailure(503, 'unavailable')
        ..convertKeepsDraft = true;
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));

      expect(await model.convert(settingsVersion: '"s"'), isNull);
      expect(await model.convert(settingsVersion: '"s"'), isNull);

      expect(routes.conversions, hasLength(2));
      expect(
        routes.conversions.last.requestID,
        routes.conversions.first.requestID,
        reason:
            'the same version replays its request instead of reserving '
            'a second',
      );
      expect(routes.conversions.last.expectedVersion, 3);
    });

    test('drafts saved in one second sort by instant, not by text', () async {
      // Go writes RFC3339 with whatever fractional precision the time carries,
      // so "…:00Z" and "…:00.5Z" compare the wrong way round as strings: the
      // later of the two would be listed first.
      final model = DraftsModel(
        projectRoot: '/home/u/marshal',
        create: (request) async => _draft('d-1'),
        save: (id, request) async => _draft(id),
        read: (id) async => _draft(id),
        list: (root) async => [
          _draft(
            'd-whole',
            title: 'Whole second',
            updatedAt: '2026-11-17T04:00:00Z',
          ),
          _draft(
            'd-fraction',
            title: 'Half a second later',
            updatedAt: '2026-11-17T04:00:00.5Z',
          ),
        ],
        remove: (id, request) async {},
        convert: (id, request) async =>
            WorkingDraftConversion(draft: _draft(id)),
      );
      addTearDown(model.dispose);

      await model.load();

      expect(model.drafts.map((draft) => draft.id), ['d-fraction', 'd-whole']);
    });

    test('the list leaves out converted drafts', () async {
      final model = DraftsModel(
        projectRoot: '/home/u/marshal',
        create: (request) async => _draft('d-1'),
        save: (id, request) async => _draft(id),
        read: (id) async => _draft(id),
        list: (root) async => [
          _draft('d-old', title: 'Older', updatedAt: '2026-11-17T01:00:00Z'),
          _draft('d-new', title: 'Newer', updatedAt: '2026-11-17T03:00:00Z'),
          _draft(
            'd-converting',
            title: 'Converting',
            state: 'converting',
            updatedAt: '2026-11-17T02:00:00Z',
          ),
          _draft(
            'd-converted',
            title: 'Done',
            state: 'converted',
            updatedAt: '2026-11-17T04:00:00Z',
          ),
        ],
        remove: (id, request) async {},
        convert: (id, request) async =>
            WorkingDraftConversion(draft: _draft(id)),
      );
      addTearDown(model.dispose);

      await model.load();

      // A converted draft is on the board as its item, so the menu of work to
      // reopen does not offer it again; the converting one is still unfinished.
      expect(model.drafts.map((draft) => draft.id), [
        'd-new',
        'd-converting',
        'd-old',
      ]);
      expect(model.drafts.every((draft) => draft.id.isNotEmpty), isTrue);
    });

    test('a conflict stops a conversion', () async {
      final routes = _Routes()..saveFailure = BridgeFailure(409, 'conflict');
      routes.held = _draft('d-1', version: 5, title: 'Theirs');
      final model = routes.model(autosave: const Duration(seconds: 30));
      addTearDown(model.dispose);
      model.adopt(_draft('d-1', version: 3));
      model.scheduleSave(_content('Mine'));

      expect(await model.convert(settingsVersion: '"s"'), isNull);

      // The text on screen is not the draft the bridge holds, so nothing is
      // frozen: the choice between the two versions comes first.
      expect(routes.conversions, isEmpty);
      expect(model.conflict, DraftConflict.changedElsewhere);
      expect(model.conversion, DraftConversion.none);
    });
  });
}
