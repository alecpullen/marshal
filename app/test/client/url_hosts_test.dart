import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/preference_store.dart';
import 'package:marshal_app/src/client/url_hosts.dart';

/// The hosts a person added by their address (native apps D1): kept in this
/// device's own preferences, never in the daemon's `fleet.toml`, and read back
/// as the address they were added at.
void main() {
  late _MemoryPreferences store;

  setUp(() => store = _MemoryPreferences());

  test('a host is kept with its name and read back with its address', () {
    final urls = UrlHosts(store)
      ..add(
        UrlHost(name: 'strix', url: Uri.parse('https://box.tailnet.ts.net')),
      );

    final held = urls.read().single;
    expect(held.name, 'strix');
    expect(held.url, Uri.parse('https://box.tailnet.ts.net'));
    expect(
      UrlHosts(store).read().single.name,
      'strix',
      reason: 'a reopen reads what an earlier run wrote',
    );
  });

  test('hosts are kept in the order they were added', () {
    final urls = UrlHosts(store)
      ..add(UrlHost(name: 'one', url: Uri.parse('https://one.example')))
      ..add(UrlHost(name: 'two', url: Uri.parse('https://two.example')));

    expect([for (final host in urls.read()) host.name], ['one', 'two']);
  });

  test('a name added again replaces its address', () {
    // A name has to mean one host for the switcher to reach it.
    final urls = UrlHosts(store)
      ..add(UrlHost(name: 'box', url: Uri.parse('https://old.example')))
      ..add(UrlHost(name: 'box', url: Uri.parse('https://new.example')));

    final held = urls.read();
    expect(held, hasLength(1));
    expect(held.single.url, Uri.parse('https://new.example'));
  });

  test('removing a host forgets it here, and only here', () {
    final urls = UrlHosts(store)
      ..add(UrlHost(name: 'box', url: Uri.parse('https://box.example')))
      ..add(UrlHost(name: 'tower', url: Uri.parse('https://tower.example')));

    urls.remove('box');

    expect([for (final host in urls.read()) host.name], ['tower']);
    expect(
      store.written.keys,
      everyElement('hosts.url'),
      reason: 'nothing outside this device\'s own store is touched',
    );
  });

  test('a value this build did not write reads as no hosts', () {
    // A malformed or foreign value is no host this app can reach; it is not a
    // reason to fail the screen that lists them.
    for (final text in [
      'not json',
      '{"name": "box"}',
      '[{"name": "", "url": "https://box.example"}]',
      '[{"name": "box", "url": "not a url"}]',
      '[{"name": "box"}]',
    ]) {
      store.write(UrlHosts.key, text);
      expect(UrlHosts(store).read(), isEmpty, reason: text);
    }
  });

  test('a store this build does not have keeps nothing', () {
    final urls = UrlHosts(null);
    urls.add(UrlHost(name: 'box', url: Uri.parse('https://box.example')));

    expect(urls.supported, isFalse);
    expect(urls.read(), isEmpty);
  });

  test(
    'an address is completed to https and kept without its trailing slash',
    () {
      expect(
        urlHostAddress('box.tailnet.ts.net'),
        Uri.parse('https://box.tailnet.ts.net'),
      );
      expect(
        urlHostAddress('https://box.tailnet.ts.net/'),
        Uri.parse('https://box.tailnet.ts.net'),
        reason: 'a route is appended to the base, so the base names no path',
      );
      expect(
        urlHostAddress('  https://box.tailnet.ts.net/marshal  '),
        Uri.parse('https://box.tailnet.ts.net/marshal'),
        reason: 'a proxy may mount the daemon under a path',
      );
    },
  );

  test('what is not an address is refused', () {
    for (final text in [
      '',
      '   ',
      'http://box.tailnet.ts.net',
      'https://',
      'https://box.tailnet.ts.net/?a=b',
      'https://box.tailnet.ts.net/#top',
    ]) {
      expect(urlHostAddress(text), isNull, reason: text);
    }
  });

  test('an answer says what responded, or why nothing did', () {
    const answered = UrlHostAnswer.answered(version: '0.9.1', profile: 'work');
    expect(answered.ok, isTrue);
    expect(answered.version, '0.9.1');
    expect(answered.profile, 'work');
    expect(answered.failure, isNull);

    const failed = UrlHostAnswer.failed('nothing answered at box.');
    expect(failed.ok, isFalse);
    expect(failed.failure, 'nothing answered at box.');
  });
}

/// This device's store, in memory, holding exactly the string a key was
/// written with.
class _MemoryPreferences implements PreferenceStore {
  final Map<String, String> written = {};

  @override
  String? read(String key) => written[key];

  @override
  void write(String key, String value) => written[key] = value;
}
