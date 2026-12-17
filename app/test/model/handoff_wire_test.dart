import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';
import 'package:marshal_app/src/model/model_choices.dart';

/// The two values a fixture cannot state for itself: the request id is made
/// once per review and the project root belongs to the machine that runs the
/// test. The file holds the placeholders, and so does the encoded draft.
const _requestPlaceholder = 'fixture-request';
const _rootPlaceholder = '{{root}}';

/// The root the review is opened on before its placeholder is substituted.
const _root = '/home/u/projects/alpha';

/// The host's choices: the repository the fixture names, and the one profile
/// the host implies rather than stores (factory-ready decision 3).
const _choices = HandoffChoices(
  repositories: [
    HandoffRepository(
      id: 'alpha',
      url: 'https://github.com/acme/alpha',
      branch: 'main',
      forge: 'github',
      credential: RepositoryCredential.ready,
    ),
  ],
  models: [
    ModelChoice(ref: 'local/single', provider: 'local', model: 'single'),
  ],
  defaultModel: 'local/single',
  reviewerModel: 'local/single',
  configuredProviders: {'local'},
);

void main() {
  // One request, checked on both sides: the Go half is
  // TestStudioFactoryCreate* in web/bridge, which posts this same file to
  // POST /api/factory/items and approves the item it makes. A change the
  // Studio makes to the wire must therefore be made here too, and a change
  // the bridge makes must still accept these bytes.
  test('the draft the Studio sends is the fixture the bridge reads', () {
    final model = HandoffModel(
      defaults: const ProjectDefaults(
        repoID: 'alpha',
        targetBranch: 'main',
        implementerRouting: {'profile': 'single'},
        reviewerRouting: {'profile': 'single'},
        maxRounds: 5,
      ),
      projectRoot: _root,
      title: 'Add the alpha endpoint',
      plan: '## Task 1\nAdd the endpoint.\n\n## Task 2\nCover it.\n',
      spec: 'The alpha service answers GET /health.',
      choices: _choices,
      create: (_) async =>
          throw UnimplementedError('the fixture is never posted'),
    );
    addTearDown(model.dispose);
    // No checks, and the acknowledgement that none is required: the shape a
    // project that states no checks is approved with.
    model.setNoRequiredCIAcknowledged(true);

    expect(model.canApprove, isTrue, reason: model.blockers.join('; '));

    final draft = jsonDecode(jsonEncode(model.draft.toJson()));
    final wire = draft as Map<String, dynamic>;
    wire['requestId'] = _requestPlaceholder;
    (wire['config'] as Map<String, dynamic>)['projectRoot'] = _rootPlaceholder;

    // Each pass now names its model directly. The shared fixture still states
    // the preset-era `{"profile": …}` route, which the bridge reads as
    // compatibility and M6 replaces; until then the routing is compared on its
    // own and normalised out of the byte-for-byte check, so every other field
    // still has to match the file the bridge tests.
    final config = wire['config'] as Map<String, dynamic>;
    expect(config['implementerRouting'], {'model': 'local/single'});
    expect(config['reviewerRouting'], {'model': 'local/single'});

    final fixture = jsonDecode(
      File('../web/bridge/testdata/studio_factory_create.json')
          .readAsStringSync(),
    ) as Map<String, dynamic>;
    final fixtureConfig = fixture['config'] as Map<String, dynamic>;
    fixtureConfig['implementerRouting'] = config['implementerRouting'];
    fixtureConfig['reviewerRouting'] = config['reviewerRouting'];
    expect(
      fixture,
      equals(wire),
      reason:
          'the Studio\'s draft and web/bridge/testdata/studio_factory_create'
          '.json have drifted apart; the bridge tests that file as the request '
          'the Studio posts',
    );
  });

  // The same review, kept as a working draft rather than posted: the Go half is
  // TestStudioWorkingDraftConvertsAsTheSheetCreates in web/bridge, which
  // converts this file and compares the item it makes with the one
  // studio_factory_create.json makes. Both files describe one handoff, so a
  // change to the draft or the request has to be made in both.
  test('the draft the review saves is the fixture the bridge reads', () {
    // This project states no target branch, no routing and no round allowance:
    // the branch is the repository's and the profiles are the host's default,
    // so both are stored — a blank there would inherit nothing — while the
    // rounds stay blank, because the project decides them at conversion.
    final model = HandoffModel(
      defaults: const ProjectDefaults(repoID: 'alpha'),
      projectRoot: _root,
      title: 'Add the alpha endpoint',
      plan: '## Task 1\nAdd the endpoint.\n\n## Task 2\nCover it.\n',
      spec: 'The alpha service answers GET /health.',
      choices: _choices,
      create: (_) async =>
          throw UnimplementedError('the fixture is never posted'),
    );
    addTearDown(model.dispose);
    model.setNoRequiredCIAcknowledged(true);

    // The review the fixture records: the branch the sheet had to choose, the
    // profiles the host's default supplied, and the round allowance left to
    // the project — which is why the draft stores it blank.
    expect(model.valueOf(HandoffField.branch), 'main');
    expect(model.valueOf(HandoffField.implementer), 'local/single');
    expect(model.draftContent.maxRoundsOverride, '');

    final saved = jsonDecode(jsonEncode(model.draftContent.toJson()));

    // The same normalisation as the request above: the passes' routes are the
    // Studio's own now, and the shared fixture keeps the preset-era shape until
    // M6 replaces it.
    expect(saved['implementerOverride'], 'local/single');
    expect(saved['reviewerOverride'], 'local/single');
    final fixture = jsonDecode(
      File('../web/bridge/testdata/studio_working_draft.json')
          .readAsStringSync(),
    ) as Map<String, dynamic>;
    fixture['implementerOverride'] = saved['implementerOverride'];
    fixture['reviewerOverride'] = saved['reviewerOverride'];
    expect(
      fixture,
      equals(saved),
      reason:
          'the draft the review saves and web/bridge/testdata/'
          'studio_working_draft.json have drifted apart; the bridge converts '
          'this file and compares the item it makes with the one the create '
          'fixture makes',
    );
  });

  test('a shadow setting submits its profile alias and no descriptor', () {
    final model = HandoffModel(
      defaults: const ProjectDefaults(
        repoID: 'alpha',
        targetBranch: 'main',
        implementerRouting: {'profile': 'single'},
        reviewerRouting: {'profile': 'single'},
        maxRounds: 5,
        ocrMode: 'shadow',
        ocrProfile: 'local',
        ocrProfiles: [
          OcrProfile(
            alias: 'local',
            digest: 'a1',
            origin: 'http://127.0.0.1:11434',
            model: 'qwen3-coder',
            version: '0.1.0',
            available: true,
          ),
        ],
      ),
      projectRoot: _root,
      title: 'Add the alpha endpoint',
      plan: '## Task 1\nAdd the endpoint.\n',
      spec: 'The alpha service answers GET /health.',
      choices: _choices,
      create: (_) async =>
          throw UnimplementedError('the fixture is never posted'),
    );
    addTearDown(model.dispose);
    model.setNoRequiredCIAcknowledged(true);

    final wire =
        jsonDecode(jsonEncode(model.draft.toJson())) as Map<String, dynamic>;
    final config = wire['config'] as Map<String, dynamic>;
    // A project names a profile; the host resolves the descriptor, so the
    // request carries the alias alone (factory OCR D2, D3).
    expect(config['ocr'], {'mode': 'shadow', 'profile': 'local'});
  });

  test('a project that keeps OCR off sends no ocr setting', () {
    final model = HandoffModel(
      defaults: const ProjectDefaults(
        repoID: 'alpha',
        targetBranch: 'main',
        implementerRouting: {'profile': 'single'},
        reviewerRouting: {'profile': 'single'},
        maxRounds: 5,
      ),
      projectRoot: _root,
      title: 'Add the alpha endpoint',
      plan: '## Task 1\nAdd the endpoint.\n',
      spec: 'The alpha service answers GET /health.',
      choices: _choices,
      create: (_) async =>
          throw UnimplementedError('the fixture is never posted'),
    );
    addTearDown(model.dispose);
    model.setNoRequiredCIAcknowledged(true);

    final config =
        (jsonDecode(jsonEncode(model.draft.toJson()))
                as Map<String, dynamic>)['config']
            as Map<String, dynamic>;
    // The field is omitted rather than sent as off, so a project that never
    // chose OCR keeps the bytes it always sent.
    expect(config.containsKey('ocr'), isFalse);
  });
}
