import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/row_signals.dart';

void main() {
  FactorySignalInfo slow({
    int elapsed = 21,
    int usual = 9,
    String role = 'reviewer',
    bool warn = false,
  }) => FactorySignalInfo(
    kind: 'slow_turn',
    text: 'slow',
    warn: warn,
    role: role,
    elapsedMinutes: elapsed,
    usualMinutes: usual,
  );
  FactorySignalInfo repeat(int reviews) => FactorySignalInfo(
    kind: 'finding_repeat',
    text: 'repeat',
    warn: true,
    reviews: reviews,
  );
  const lastRound = FactorySignalInfo(kind: 'round_budget', text: 'one left');

  test('no signal, no warning', () {
    expect(rowWarningOf(const []), isNull);
  });

  test('a long turn is worded from its facts, by who is running', () {
    expect(rowWarningOf([slow()]), (
      words: 'Reviewing for 21m',
      usual: 'usually 9m',
      time: '21m',
    ));
    expect(rowWarningOf([slow(role: 'implementer', elapsed: 125)]), (
      words: 'Implementing for 2h 5m',
      usual: 'usually 9m',
      time: '2h 5m',
    ));
    expect(rowWarningOf([slow(role: '', elapsed: 120, usual: 60)]), (
      words: 'Working for 2h',
      usual: 'usually 1h',
      time: '2h',
    ));
  });

  test('one warning: the most serious, then long turn, repeat, last round', () {
    expect(
      rowWarningOf([lastRound, repeat(2), slow()])!.words,
      'same finding in 2 reviews',
    );
    expect(
      rowWarningOf([repeat(2), slow(warn: true)])!.words,
      'Reviewing for 21m',
    );
    expect(rowWarningOf([lastRound, slow()])!.words, 'Reviewing for 21m');
    expect(
      rowWarningOf([repeat(2), repeat(4)])!.words,
      'same finding in 4 reviews',
    );
    expect(rowWarningOf([lastRound])!.words, 'last repair round');
  });

  test('a signal without its facts is said in its own words', () {
    for (final kind in ['slow_turn', 'finding_repeat', 'newer_kind']) {
      expect(rowWarningOf([FactorySignalInfo(kind: kind, text: 'as sent')]), (
        words: 'as sent',
        usual: null,
        time: null,
      ));
    }
  });

  test('the item page says every warning in a sentence', () {
    expect(signalSentences([slow(), repeat(3), lastRound]), [
      'Reviewing for 21m. This usually takes 9m.',
      'The same finding has come back in 3 reviews.',
      'This is the last repair round.',
    ]);
    expect(signalSentences([repeat(2), repeat(4)]), [
      '2 findings have come back, in as many as 4 reviews.',
    ]);
    expect(signalSentences(const []), isEmpty);
  });

  test('a warning without its facts is the daemon words made a sentence', () {
    expect(
      signalSentences(const [
        FactorySignalInfo(
          kind: 'slow_turn',
          text: 'reviewer turn running 21m (usual 9m)',
        ),
        FactorySignalInfo(kind: 'newer_kind', text: 'something new.'),
      ]),
      ['Reviewer turn running 21m (usual 9m).', 'Something new.'],
    );
  });
}
