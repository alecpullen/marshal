import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/local_time.dart';

void main() {
  // A test host in UTC cannot tell a local time from a UTC one, so the tests
  // pass the conversion themselves: eleven hours east of UTC.
  DateTime plusEleven(DateTime at) => at.toUtc().add(const Duration(hours: 11));

  test('an exact time is in the reader\'s zone and names none', () {
    final at = DateTime.utc(2026, 12, 27, 13, 30);
    expect(exactTimeLabel(at, zone: plusEleven), '2026-12-28 00:30');
  });

  test('a stamp inside a sentence is said as a local exact time', () {
    final withZ = localTimesIn(
      'Held until 2026-12-27T13:30:00Z and no longer.',
      zone: plusEleven,
    );
    expect(withZ, 'Held until 2026-12-28 00:30 and no longer.');
    final withOffset = localTimesIn(
      'Held until 2026-12-28T00:30:00+11:00 and no longer.',
      zone: plusEleven,
    );
    expect(withOffset, 'Held until 2026-12-28 00:30 and no longer.');
  });

  test('a date alone and a broken stamp are left as they are', () {
    expect(
      localTimesIn('Born 2026-12-27.', zone: plusEleven),
      'Born 2026-12-27.',
    );
    expect(
      localTimesIn('At 2026-12-27T13:30:00 it stayed.', zone: plusEleven),
      'At 2026-12-27T13:30:00 it stayed.',
    );
  });
}
