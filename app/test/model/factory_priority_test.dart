import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/factory_priority.dart';

void main() {
  group('FactoryPriority', () {
    test('names its wire word, label and explanation', () {
      expect(FactoryPriority.urgent.wire, 'urgent');
      expect(FactoryPriority.high.wire, 'high');
      expect(FactoryPriority.normal.wire, 'normal');
      expect(FactoryPriority.low.wire, 'low');

      expect(FactoryPriority.urgent.label, 'Urgent');
      expect(FactoryPriority.high.label, 'High');
      expect(FactoryPriority.normal.label, 'Normal');
      expect(FactoryPriority.low.label, 'Low');

      expect(FactoryPriority.urgent.explanation, isNotEmpty);
      expect(FactoryPriority.normal.explanation, isNotEmpty);
    });

    test('parses the canonical words and defaults the rest to normal', () {
      expect(FactoryPriority.parse('urgent'), FactoryPriority.urgent);
      expect(FactoryPriority.parse('high'), FactoryPriority.high);
      expect(FactoryPriority.parse('normal'), FactoryPriority.normal);
      expect(FactoryPriority.parse('low'), FactoryPriority.low);

      // `""` means normal, and an unknown or absent word is never a tier.
      expect(FactoryPriority.parse(''), FactoryPriority.normal);
      expect(FactoryPriority.parse(null), FactoryPriority.normal);
      expect(FactoryPriority.parse('critical'), FactoryPriority.normal);
      expect(FactoryPriority.parse('  high  '), FactoryPriority.high);
    });

    test('normal is quiet and the other tiers are notable', () {
      expect(FactoryPriority.normal.isNotable, isFalse);
      expect(FactoryPriority.urgent.isNotable, isTrue);
      expect(FactoryPriority.high.isNotable, isTrue);
      expect(FactoryPriority.low.isNotable, isTrue);
    });
  });

  group('PriorityInfo', () {
    test('the quiet default is normal and not inherited', () {
      const info = PriorityInfo.normal();
      expect(info.own, FactoryPriority.normal);
      expect(info.effective, FactoryPriority.normal);
      expect(info.inheritedFrom, isNull);
      expect(info.inheritedFromTitle, isNull);
      expect(info.inherited, isFalse);
      expect(info.isNotable, isFalse);
      expect(info.tooltip(), FactoryPriority.normal.explanation);
    });

    test('an item on its own tier is not inherited', () {
      const info = PriorityInfo(
        own: FactoryPriority.high,
        effective: FactoryPriority.high,
      );
      expect(info.inherited, isFalse);
      expect(info.isNotable, isTrue);
      expect(info.tooltip(), FactoryPriority.high.explanation);
    });

    test('a lower own tier raised by a donor is inherited', () {
      const info = PriorityInfo(
        own: FactoryPriority.normal,
        effective: FactoryPriority.urgent,
        inheritedFrom: 'item-9',
        inheritedFromTitle: 'Fix the sign-in redirect',
      );
      expect(info.inherited, isTrue);
      expect(info.isNotable, isTrue);
      expect(
        info.tooltip(),
        'Urgent — inherited from Fix the sign-in redirect. '
        'Own priority: Normal.',
      );
    });

    test('an inherited priority with no donor title names its id', () {
      const info = PriorityInfo(
        own: FactoryPriority.low,
        effective: FactoryPriority.high,
        inheritedFrom: 'item-9',
      );
      expect(info.inherited, isTrue);
      expect(
        info.tooltip(),
        'High — inherited from item-9. Own priority: Low.',
      );
    });

    test('a donor without raising the tier is not drawn as inherited', () {
      const info = PriorityInfo(
        own: FactoryPriority.urgent,
        effective: FactoryPriority.urgent,
        inheritedFrom: 'item-9',
      );
      expect(info.inherited, isFalse);
      expect(info.tooltip(), FactoryPriority.urgent.explanation);
    });

    test('fromWire reads the bridge fields and falls back to own', () {
      final inherited = PriorityInfo.fromWire(
        priority: 'normal',
        effectivePriority: 'urgent',
        inheritedFrom: 'item-9',
        inheritedFromTitle: 'Fix the sign-in redirect',
      );
      expect(inherited.own, FactoryPriority.normal);
      expect(inherited.effective, FactoryPriority.urgent);
      expect(inherited.inheritedFrom, 'item-9');
      expect(inherited.inheritedFromTitle, 'Fix the sign-in redirect');
      expect(inherited.inherited, isTrue);

      // An older bridge that serves no effective tier reads as the item's own.
      final own = PriorityInfo.fromWire(priority: 'high', inheritedFrom: '');
      expect(own.own, FactoryPriority.high);
      expect(own.effective, FactoryPriority.high);
      expect(own.inheritedFrom, isNull);
      expect(own.inherited, isFalse);

      final absent = PriorityInfo.fromWire();
      expect(absent.own, FactoryPriority.normal);
      expect(absent.effective, FactoryPriority.normal);
      expect(absent.isNotable, isFalse);
    });
  });
}
