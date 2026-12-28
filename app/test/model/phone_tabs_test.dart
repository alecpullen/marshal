import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/phone_tabs.dart';
import 'package:marshal_app/src/model/place.dart';

/// Each phone tab keeps its own stack (Studio redesign D15).
void main() {
  const itemA = Place.now(host: 'local', id: 'a');
  const itemB = Place.now(host: 'local', id: 'b');

  test('a tab left is returned to where it was', () {
    final tabs = PhoneTabs()
      ..visit(const Place.now())
      ..visit(itemA)
      ..visit(const Place.floor());

    expect(tabs.current, PhoneTab.work);
    expect(tabs.destination(PhoneTab.now), itemA);
  });

  test('tapping the current tab goes to its root', () {
    final tabs = PhoneTabs()
      ..visit(const Place.now())
      ..visit(itemA);

    expect(tabs.destination(PhoneTab.now), const Place.now());
  });

  test('Back returns through the tab, and a second selection replaces', () {
    final tabs = PhoneTabs()
      ..visit(const Place.now())
      ..visit(itemA)
      ..visit(itemB);
    expect(tabs.back, const Place.now());

    tabs.visit(const Place(PlaceKind.thread, host: 'local', id: 'w'));
    expect(tabs.current, PhoneTab.now);
    expect(tabs.back, itemB);
  });

  test('a pushed place opened cold has its tab root behind it', () {
    final tabs = PhoneTabs()..visit(const Place(PlaceKind.settings));
    expect(tabs.current, PhoneTab.more);
    expect(tabs.back, const Place(PlaceKind.more));

    final item = PhoneTabs()
      ..visit(
        const Place(PlaceKind.thread, host: 'local', id: 'w'),
        workItem: true,
      );
    expect(item.current, PhoneTab.work);
    expect(item.back, const Place.floor());
  });

  test('the triage deck is not a tab root, and Back returns to Now', () {
    const deck = Place.now(show: 'triage');
    expect(PhoneTabs.isRoot(deck), isFalse);
    final tabs = PhoneTabs()
      ..visit(const Place.now())
      ..visit(deck);
    expect(tabs.current, PhoneTab.now);
    expect(tabs.back, const Place.now());
  });

  test('visiting the root again closes what was pushed', () {
    final tabs = PhoneTabs()
      ..visit(const Place.now())
      ..visit(itemA)
      ..visit(const Place.now());
    expect(tabs.back, isNull);
    expect(tabs.pages, isNot(contains((PhoneTab.now, PlaceKind.thread))));
  });

  test('Marshal is a tab of its own, and pull requests are under More', () {
    final tabs = PhoneTabs()..visit(const Place.threads());
    expect(tabs.current, PhoneTab.marshal);
    expect(PhoneTabs.root(PhoneTab.marshal), const Place.threads());
    expect(PhoneTabs.isRoot(const Place.marshal()), isTrue);
    expect(PhoneTabs.isRoot(const Place.threads()), isTrue);
    expect(PhoneTabs.isRoot(const Place.talk()), isFalse);
    tabs.visit(const Place(PlaceKind.pulls));
    expect(tabs.current, PhoneTab.more);
  });

  test('pressing Marshal from another tab opens the bare place, so the rule '
      'decides', () {
    const thread = Place.talk(host: 'local', id: 't-1');
    final tabs = PhoneTabs()
      ..visit(const Place.threads())
      ..visit(thread)
      ..visit(const Place.now());
    expect(tabs.current, PhoneTab.now);

    expect(tabs.destination(PhoneTab.marshal), const Place.marshal());
  });

  test('pressing Marshal again opens the list, and Back from a thread too', () {
    const thread = Place.talk(host: 'local', id: 't-1');
    final tabs = PhoneTabs()
      ..visit(const Place.threads())
      ..visit(thread);
    expect(tabs.current, PhoneTab.marshal);
    expect(tabs.back, const Place.threads());

    expect(tabs.destination(PhoneTab.marshal), const Place.threads());
  });

  test('the bare place never enters a stack', () {
    final tabs = PhoneTabs()..visit(const Place.marshal());
    expect(tabs.current, PhoneTab.marshal);
    expect(tabs.back, isNull);
    expect(tabs.destination(PhoneTab.marshal), const Place.threads());

    final pushed = PhoneTabs()
      ..visit(const Place.talk(host: 'local', id: 't-1'))
      ..visit(const Place.marshal());
    expect(pushed.back, isNull);
    expect(pushed.destination(PhoneTab.marshal), const Place.threads());
  });
}
