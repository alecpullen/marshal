import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/inference_model.dart';

import '../support/inference.dart';

void main() {
  final now = DateTime(2026, 12, 14, 12);

  InferenceProvider of(InferenceModel model, String id) =>
      model.providers.firstWhere((p) => p.id == id);

  test('a provider nothing is routed to is not in use and never named', () {
    final model = inferenceFixture(now, plans: inferencePlans(now, week: .2));
    addTearDown(model.dispose);
    expect(of(model, 'opencode-go').inUse, isFalse);
    expect(of(model, 'opencode-go').unusedFact, '82% of the month');
    expect(model.warning, isNull);
  });

  test('the bar names a provider past 75% of a window', () {
    final model = inferenceFixture(now);
    addTearDown(model.dispose);
    expect(model.warning!.text, 'Ollama Cloud 82%');
    expect(model.warning!.fault, isFalse);
  });

  test('a provider at its limit is named first, with when it is back', () {
    final model = inferenceFixture(
      now,
      plans: inferencePlans(now, limited: true),
    );
    addTearDown(model.dispose);
    expect(model.warning!.text, 'Claude agent back at 14:00');
    expect(model.warning!.fault, isTrue);
  });

  test('a provider says its turns, lanes and resets', () {
    final model = inferenceFixture(now);
    addTearDown(model.dispose);
    expect(of(model, 'ollama-cloud').tag, '1 working');
    expect(
      of(model, 'ollama-cloud').notes(now).single,
      '5 hours resets at 15:00, the week on Thursday',
    );
    final unmetered = of(model, 'openscale.so');
    expect((unmetered.lanes, unmetered.working), (2, 2));
    expect(unmetered.notes(now), ['No usage limit']);
    expect(of(model, 'local').name, 'On this machine');
  });

  test('a paused provider is one line, with where its work goes', () {
    final model = inferenceFixture(now, paused: true);
    addTearDown(model.dispose);
    expect(model.pausedLines('local'), [
      'Ollama Cloud is paused until 14:00. Its work is going to Openscale.',
    ]);
  });

  test('a balance of nothing is not said', () {
    const provider = InferenceProvider(
      host: 'local',
      id: 'p',
      name: 'P',
      inUse: true,
      balances: [UsageBalance(label: 'purchased', remaining: 0)],
    );
    expect(provider.notes(now), isEmpty);
  });

  test('pools and slots say what is routed', () {
    expect(inferenceRouting().routed, {
      'ollama-cloud',
      'openscale.so',
      'local',
    });
    expect(const InferenceRouting().routed, isNull);
  });

  ProviderDay dayOf({
    bool on = true,
    String window = 'week',
    double share = .15,
    double room = .15,
    double today = .10,
    double later = .11,
    int daysLeft = 5,
    int? added,
    bool? ignored,
    bool used = false,
  }) => ProviderDay(
    window: window,
    on: on,
    share: share,
    room: room,
    today: today,
    later: later,
    daysLeft: daysLeft,
    added: added,
    ignored: ignored,
    used: used,
    until: '2026-12-15T14:00:00Z',
  );

  InferenceProvider providerWith(
    ProviderDay? day, {
    List<InferenceWindow> windows = const [],
  }) => InferenceProvider(
    host: 'local',
    id: 'claude',
    name: 'Claude',
    inUse: true,
    windows: windows,
    day: day,
  );

  group('shareWords', () {
    // Tuesday 15 December 2026: six days to next Monday.
    final tuesday = DateTime(2026, 12, 15, 12);

    test('off says nothing', () {
      expect(shareWords(providerWith(null), tuesday), '');
      expect(shareWords(providerWith(dayOf(on: false)), tuesday), '');
    });

    test('share on with room left', () {
      expect(
        shareWords(providerWith(dayOf(daysLeft: 6, later: .12)), tuesday),
        'Today\u2019s share is 15% of the week. What you do not use moves to '
        'later days.',
      );
    });

    test('share used', () {
      expect(
        shareWords(providerWith(dayOf(used: true, daysLeft: 6)), tuesday),
        'Today\u2019s share is used. New work goes to the next provider until '
        'midnight.',
      );
    });

    test('a share added, one and more than one', () {
      expect(
        shareWords(providerWith(dayOf(added: 1, daysLeft: 6)), tuesday),
        'One more day\u2019s share added. That leaves about 11% a day until '
        'the week resets.',
      );
      expect(
        shareWords(
          providerWith(dayOf(added: 2, later: .09, daysLeft: 6)),
          tuesday,
        ),
        '2 more days\u2019 shares added. That leaves about 9% a day until '
        'the week resets.',
      );
    });

    test('ignored', () {
      expect(
        shareWords(providerWith(dayOf(ignored: true, daysLeft: 6)), tuesday),
        'No daily share until the week resets',
      );
    });

    test('ignored in a month words the reset with its window', () {
      final december = DateTime(2026, 12, 28, 12);
      expect(
        shareWords(
          providerWith(dayOf(window: 'month', ignored: true, daysLeft: 29)),
          december,
        ),
        'No daily share until the month resets',
      );
    });

    test('names the day the window resets, from the reading own window', () {
      // Monday 21 December 11:00 is six days on: a weekly window that names
      // its reset is the Monday one, never one day late.
      final reset = DateTime(2026, 12, 21, 11);
      final windowed = providerWith(
        dayOf(ignored: true, added: 1, daysLeft: 6),
        windows: [InferenceWindow(label: 'week', used: .4, resets: reset)],
      );
      expect(
        shareWords(windowed, tuesday),
        'No daily share until the week resets on Monday',
      );
      expect(shareUntilWords(windowed, tuesday), 'Monday');
      final added = providerWith(
        dayOf(added: 1, daysLeft: 6),
        windows: [InferenceWindow(label: 'week', used: .4, resets: reset)],
      );
      expect(
        shareWords(added, tuesday),
        'One more day\u2019s share added. That leaves about 11% a day until '
        'Monday.',
      );
    });

    test('a month names the date of its reset', () {
      final december = DateTime(2026, 12, 28, 12);
      final reset = DateTime(2027, 1, 26, 12);
      final provider = providerWith(
        dayOf(window: 'month', ignored: true, daysLeft: 29),
        windows: [InferenceWindow(label: 'month', used: .5, resets: reset)],
      );
      expect(
        shareWords(provider, december),
        'No daily share until the month resets on 26 Jan',
      );
      expect(shareUntilWords(provider, december), '26 Jan');
    });

    test('a reading with no reset for the window stays dayless', () {
      final provider = providerWith(
        dayOf(ignored: true, daysLeft: 6),
        windows: [
          InferenceWindow(label: 'five-hour', used: .4, resets: tuesday),
        ],
      );
      expect(
        shareWords(provider, tuesday),
        'No daily share until the week resets',
      );
      expect(shareUntilWords(provider, tuesday), 'the week resets');
    });

    test('last day', () {
      expect(
        shareWords(providerWith(dayOf(daysLeft: 1, later: 0)), tuesday),
        'Last day before the reset, so all that is left can be used',
      );
    });

    test('sharing and shareUsed are read from the day', () {
      expect(providerWith(dayOf()).sharing, isTrue);
      expect(providerWith(dayOf()).shareUsed, isFalse);
      expect(providerWith(dayOf(on: false)).sharing, isFalse);
      expect(providerWith(dayOf(ignored: true)).sharing, isFalse);
      expect(providerWith(dayOf(daysLeft: 1)).sharing, isFalse);
      expect(providerWith(dayOf(used: true)).shareUsed, isTrue);
    });
  });

  test('warning order: limit, then share used, then nearly full', () {
    final limited = const InferenceProvider(
      host: 'local',
      id: 'a',
      name: 'A',
      inUse: true,
      pausedUntil: null,
      windows: [InferenceWindow(label: 'week', used: 1)],
    );
    final used = providerWith(dayOf(used: true));
    final nearly = const InferenceProvider(
      host: 'local',
      id: 'c',
      name: 'C',
      inUse: true,
      windows: [InferenceWindow(label: 'week', used: .82)],
    );
    expect(
      inferenceWarning([nearly, used, limited], now)!.text,
      'A at its limit',
    );
    expect(
      inferenceWarning([nearly, used], now)!.text,
      'Claude: today\u2019s share used',
    );
    expect(inferenceWarning([nearly, used], now)!.fault, isFalse);
    expect(inferenceWarning([nearly], now)!.text, 'C 82%');
  });

  test('shareDays draws the week and leaves a missing day out', () {
    final wednesday = DateTime(2026, 12, 16, 12);
    final day = ProviderDay(
      window: 'week',
      on: true,
      share: .15,
      room: .15,
      today: .10,
      later: .12,
      daysLeft: 4,
      past: const [
        ProviderDayUse(date: '2026-12-14', used: .20),
        // Tuesday was never read: 15 December is left out.
      ],
      used: false,
      until: '2026-12-17T00:00:00Z',
    );
    final days = shareDays(day, wednesday);
    expect(days.map((d) => d.label).toList(), [
      'Mon',
      'Today',
      'Thu',
      'Fri',
      'Sat',
    ]);
    expect(days.any((d) => d.label == 'Tue'), isFalse);
    final today = days.firstWhere((d) => d.today);
    expect(today.value, .10);
    expect(today.limit, .15);
    expect(days.skip(2).every((d) => d.later), isTrue);
    expect(shareDays(dayOf(window: 'month'), wednesday), isEmpty);
  });

  test('a week day\'s tips name its amount', () {
    final monday = DateTime(2026, 12, 14, 12);
    final days = shareDays(
      ProviderDay(
        window: 'week',
        on: true,
        share: .15,
        room: .15,
        today: .10,
        later: .12,
        daysLeft: 2,
        past: const [ProviderDayUse(date: '2026-12-13', used: .2)],
        used: false,
        until: '2026-12-15T00:00:00Z',
      ),
      monday,
    );
    expect(days.first.tip, contains('20%'));
    expect(days[1].tip, contains('10%'));
    expect(days.last.tip, contains('about 12%'));
  });
}
