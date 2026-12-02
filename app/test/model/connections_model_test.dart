import 'package:flutter_test/flutter_test.dart';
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
}
