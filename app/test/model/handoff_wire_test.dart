import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/handoff_choices.dart';
import 'package:marshal_app/src/model/handoff_model.dart';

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
  profiles: ['single'],
  defaultProfile: 'single',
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

    final file = File('../web/bridge/testdata/studio_factory_create.json');
    expect(file.existsSync(), isTrue, reason: '${file.path} is missing');
    expect(
      jsonDecode(file.readAsStringSync()),
      equals(wire),
      reason:
          'the Studio\'s draft and ${file.path} have drifted apart; the '
          'bridge tests this file as the request the Studio posts',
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
    expect(model.valueOf(HandoffField.implementer), 'single');
    expect(model.draftContent.maxRoundsOverride, '');

    final saved = jsonDecode(jsonEncode(model.draftContent.toJson()));

    final file = File('../web/bridge/testdata/studio_working_draft.json');
    expect(file.existsSync(), isTrue, reason: '${file.path} is missing');
    expect(
      jsonDecode(file.readAsStringSync()),
      equals(saved),
      reason:
          'the draft the review saves and ${file.path} have drifted apart; '
          'the bridge converts this file and compares the item it makes with '
          'the one the create fixture makes',
    );
  });
}
