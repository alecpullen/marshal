import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/connections_model.dart';

void main() {
  group('credentialIDFor', () {
    test('a plain repository id gets -token', () {
      expect(credentialIDFor('acme-widgets'), 'acme-widgets-token');
    });

    test('a repository named by its path becomes one the bridge accepts', () {
      final id = credentialIDFor('/home/me/projects/app');
      expect(id, 'home-me-projects-app-token');
      expect(credentialIDProblem(id), isNull);
    });

    test('a long id is cut to 64 and still accepted', () {
      final id = credentialIDFor('/${'a' * 50}/${'b' * 50}');
      expect(id.length, lessThanOrEqualTo(64));
      expect(id, endsWith('-token'));
      expect(credentialIDProblem(id), isNull);
    });

    test('an id with nothing usable still gives a valid one', () {
      expect(credentialIDFor('///'), 'repository-token');
    });
  });

  test('credentialIDProblem names what the bridge refuses', () {
    expect(credentialIDProblem('a/b'), isNotNull);
    expect(credentialIDProblem('-leading'), isNotNull);
    expect(credentialIDProblem('x' * 65), isNotNull);
    expect(credentialIDProblem('ok.id_1-2'), isNull);
  });

  group('a repository\'s factory capability report', () {
    ConnectionsModel modelWith(ForgeCapabilityReport report) =>
        ConnectionsModel.fixture(
          repos: const [
            Repo(
              id: 'acme-widgets',
              url: 'https://git.example.com/acme/widgets.git',
              ownerID: 'o',
              forge: 'forgejo',
              apiBase: 'https://git.example.com/api/v1',
              credRef: 'tok',
            ),
          ],
          credentials: const [Credential(id: 'tok', kind: 'pat', set: true)],
          capabilities: {'acme-widgets': report},
        );

    test('says what the forge offers, and why a required one is missing', () {
      final model = modelWith(
        const ForgeCapabilityReport(
          forge: 'forgejo',
          product: 'Forgejo',
          version: '9.0.1',
          operations: [
            ForgeOperation(name: 'observe CI', supported: true, required: true),
            ForgeOperation(name: 'CI logs', supported: false, required: false),
            ForgeOperation(
              name: 'merge with head guard',
              supported: false,
              required: true,
              reason: 'merge is disabled',
            ),
          ],
        ),
      );
      addTearDown(model.dispose);
      final row = model.items.single;
      expect(row.description, contains('Forgejo 9.0.1'));
      expect(row.value, contains('1 of 3 operations'));
      expect(row.value, contains('missing merge with head guard'));
      expect(
        row.facts,
        contains(('API base', 'https://git.example.com/api/v1')),
      );
      expect(row.facts, contains(('Can', 'observe CI')));
      expect(
        row.facts,
        contains(('Cannot', 'merge with head guard — merge is disabled')),
      );
      // An optional operation's absence changes nothing, so it is not a fact.
      expect(row.facts, isNot(contains(('Cannot', 'CI logs — '))));
    });

    test('a forge that could not be asked is a reason, not a failure', () {
      final model = modelWith(
        const ForgeCapabilityReport(
          forge: 'gitea',
          error: 'gitea credential unavailable',
        ),
      );
      addTearDown(model.dispose);
      final row = model.items.single;
      expect(row.value, contains('The forge could not be asked'));
      expect(row.facts, contains(('Factory', 'gitea credential unavailable')));
    });

    test('the summary names every required operation the forge lacks', () {
      const report = ForgeCapabilityReport(
        forge: 'gitea',
        operations: [
          ForgeOperation(name: 'read', supported: true, required: true),
          ForgeOperation(name: 'draft', supported: true, required: true),
          ForgeOperation(name: 'merge', supported: false, required: true),
        ],
      );
      expect(report.summary, '2 of 3 operations · missing merge');
      expect(report.presentCount, 2);
    });
  });
}
