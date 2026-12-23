import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/factory_job.dart';

import '../support/reading_fixtures.dart';

void main() {
  test('names the job from the item, with the round’s findings', () {
    final job = factoryJobOf(reviewedItem(), 'local', 'sess-review')!;
    expect(job.title, 'Review R6, round 1');
    expect(job.plan, isNotEmpty);
    expect(job.findings!.single.file, 'lib/a.dart:3');
    expect(job.findings!.single.detail, 'One sentence.');
  });

  test('a session the item does not hold has no job', () {
    expect(factoryJobOf(reviewedItem(), 'local', 'sess-other'), isNull);
  });

  test('the heading is made from the severities', () {
    const nit = JobFinding(severity: 'nit', title: 'n');
    const blocking = JobFinding(severity: 'blocking', title: 'b');
    const should = JobFinding(severity: 'should-fix', title: 's');
    expect(findingsHeading(const [nit, nit]), 'Nothing must be fixed · 2 nits');
    expect(findingsHeading(const [blocking, nit]), '1 blocking · 1 nit');
    expect(
      findingsHeading(const [blocking, should, should, nit]),
      '1 blocking · 2 should be fixed · 1 nit',
    );
    expect(findingsHeading(const [should]), '1 should be fixed');
    expect(findingsHeading(const []), 'Nothing must be fixed');
  });
}
