import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/marshal_return.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/threads_model.dart';

/// The Marshal page opens on what the person was doing (marshal-page P1 to P4).
void main() {
  final base = DateTime.utc(2026, 11, 17, 12);

  Thread thread(
    String id, {
    ThreadState state = ThreadState.threadIdle,
    DateTime? activeAt,
  }) => Thread(
    id: id,
    title: 'Thread $id',
    projectIDs: const [],
    sessionID: 's-$id',
    state: state,
    line: '',
    revision: 1,
    createdAt: '2026-11-17T11:00:00Z',
    activeAt: (activeAt ?? base.subtract(const Duration(hours: 2)))
        .toIso8601String(),
  );

  late DateTime now;
  late _FakeThreads threads;
  late Map<String, String> stored;
  late MarshalReturn returning;

  setUp(() {
    now = base;
    threads = _FakeThreads();
    stored = {};
    returning = MarshalReturn(
      threads: threads,
      now: () => now,
      read: (key) => stored[key],
      write: (key, value) => stored[key] = value,
    );
  });

  test('no last page opens a new thread', () {
    expect(returning.destination(), const Place.talk());
  });

  test('a new thread last opens a new thread', () {
    returning.seen(const Place.talk());
    expect(returning.destination(), const Place.talk());
  });

  test('Factory watch opens when left less than 30 minutes ago, else a new '
      'thread', () {
    returning.seen(const Place.marshal(host: 'local'));
    expect(returning.destination(), const Place.marshal(host: 'local'));

    now = base.add(const Duration(minutes: 31));
    expect(returning.destination(), const Place.talk());
  });

  test(
    'a thread that was read and is closed or missing opens a new thread',
    () {
      returning.seen(const Place.talk(host: 'local', id: 't-1'));
      threads.list = [
        (host: 'local', thread: thread('t-1', state: ThreadState.threadClosed)),
      ];
      expect(returning.destination(), const Place.talk());

      threads.list = const [];
      expect(returning.destination(), const Place.talk());
    },
  );

  test('a thread seen less than 30 minutes ago opens, also while the threads '
      'are being read', () {
    returning.seen(const Place.talk(host: 'local', id: 't-1'));
    threads.loadingNow = true;
    expect(returning.destination(), const Place.talk(host: 'local', id: 't-1'));

    threads.loadingNow = false;
    threads.list = [(host: 'local', thread: thread('t-1'))];
    expect(returning.destination(), const Place.talk(host: 'local', id: 't-1'));
  });

  test('a thread seen longer ago waits for the threads, then opens only if it '
      'was active or works', () {
    returning.seen(const Place.talk(host: 'local', id: 't-1'));
    now = base.add(const Duration(minutes: 31));
    threads.loadingNow = true;
    expect(returning.destination(), isNull);

    threads.loadingNow = false;
    threads.list = [(host: 'local', thread: thread('t-1'))];
    expect(returning.destination(), const Place.talk());

    threads.list = [
      (
        host: 'local',
        thread: thread('t-1', activeAt: base.add(const Duration(minutes: 5))),
      ),
    ];
    expect(returning.destination(), const Place.talk(host: 'local', id: 't-1'));

    threads.list = [
      (
        host: 'local',
        thread: thread(
          't-1',
          state: ThreadState.threadWorking,
          activeAt: base.subtract(const Duration(hours: 2)),
        ),
      ),
    ];
    expect(returning.destination(), const Place.talk(host: 'local', id: 't-1'));
  });

  test('a thread whose host failed to answer opens a new thread, unless the '
      'person left it less than 30 minutes ago', () {
    returning.seen(const Place.talk(host: 'local', id: 't-1'));
    threads.failed = const {
      'local': 'The threads on this host could not be read.',
    };
    expect(returning.destination(), const Place.talk(host: 'local', id: 't-1'));

    now = base.add(const Duration(minutes: 31));
    expect(returning.destination(), const Place.talk());
  });

  test('a fresh thread opens while another host answered first and its own is '
      'still being read', () {
    returning.seen(const Place.talk(host: 'local', id: 't-1'));
    threads.list = [(host: 'other', thread: thread('t-2'))];
    threads.pendingHosts = {'local'};
    expect(returning.destination(), const Place.talk(host: 'local', id: 't-1'));

    now = base.add(const Duration(minutes: 31));
    expect(returning.destination(), isNull);

    threads.pendingHosts = {};
    threads.list = [
      (host: 'other', thread: thread('t-2')),
      (host: 'local', thread: thread('t-1')),
    ];
    expect(returning.destination(), const Place.talk());
  });

  test('a broken stored value counts as none', () {
    stored[marshalLastKey] = 'not json';
    expect(returning.destination(), const Place.talk());

    stored[marshalLastKey] = '{"at": "whenever"}';
    final again = MarshalReturn(
      threads: threads,
      now: () => now,
      read: (key) => stored[key],
      write: (key, value) => stored[key] = value,
    );
    expect(again.destination(), const Place.talk());
  });

  test('a stored Factory watch and a stored new thread are read back', () {
    stored[marshalLastKey] =
        '{"host":"local","new":false,"at":"${base.toIso8601String()}"}';
    var again = MarshalReturn(
      threads: threads,
      now: () => now,
      read: (key) => stored[key],
      write: (key, value) => stored[key] = value,
    );
    expect(again.destination(), const Place.marshal(host: 'local'));

    stored[marshalLastKey] = '{"new":true,"at":"${base.toIso8601String()}"}';
    again = MarshalReturn(
      threads: threads,
      now: () => now,
      read: (key) => stored[key],
      write: (key, value) => stored[key] = value,
    );
    now = base.add(const Duration(minutes: 10));
    expect(again.destination(), const Place.talk());
  });

  test('a stored thread is read back', () {
    stored[marshalLastKey] =
        '{"host":"local","thread":"t-1","new":false,'
        '"at":"${base.toIso8601String()}"}';
    final again = MarshalReturn(
      threads: threads,
      now: () => now,
      read: (key) => stored[key],
      write: (key, value) => stored[key] = value,
    );
    expect(again.destination(), const Place.talk(host: 'local', id: 't-1'));
  });

  test('exactly 30 minutes later is no longer fresh', () {
    returning.seen(const Place.marshal(host: 'local'));
    now = base.add(marshalReturnAfter);
    expect(returning.destination(), const Place.talk());
  });

  test('a thread documents page remembers its thread', () {
    returning.seen(const Place.talk(host: 'local', id: 't-1', documents: true));
    expect(stored[marshalLastKey], contains('"thread":"t-1"'));
    expect(stored[marshalLastKey], contains('"host":"local"'));
  });

  test('seen ignores the list and other places', () {
    returning.seen(const Place.threads());
    returning.seen(const Place.floor());
    returning.seen(const Place.marshal(id: 'task-1'));
    returning.seen(const Place.marshal(host: 'local', id: 'task-1'));
    returning.seen(const Place.marshalDraft('d-1', host: 'local'));
    expect(stored, isEmpty);
  });

  test('seen keeps a thread and Factory watch as JSON', () {
    returning.seen(const Place.talk(host: 'local', id: 't-1'));
    expect(stored[marshalLastKey], contains('"thread":"t-1"'));
    expect(stored[marshalLastKey], contains('"host":"local"'));

    returning.seen(const Place.marshal(host: 'local'));
    expect(stored[marshalLastKey], isNot(contains('"thread"')));
    expect(stored[marshalLastKey], contains('"host":"local"'));
  });
}

class _FakeThreads extends ThreadsModel {
  _FakeThreads()
    : super(
        changes: ChangeNotifier(),
        hosts: () => const [],
        version: (_) => 0,
        clientFor: (_) => throw UnimplementedError('no client in this test'),
      );

  List<TalkEntry> _list = const [];
  final Set<String> readHosts = {};
  List<TalkEntry> get list => _list;
  set list(List<TalkEntry> value) {
    _list = value;
    for (final each in value) {
      readHosts.add(each.host);
    }
  }

  bool loadingNow = false;
  Map<String, String> failed = const {};
  Set<String> pendingHosts = const {};

  @override
  List<TalkEntry> get entries => _list;

  @override
  bool get loading => loadingNow;

  @override
  Map<String, String> get failures => failed;

  @override
  bool read(String host) => readHosts.contains(host);

  @override
  bool answered(String host) => read(host) || failed.containsKey(host);

  @override
  bool pending(String host) =>
      pendingHosts.contains(host) || (loadingNow && !answered(host));

  @override
  TalkEntry? entry(String? host, String id) {
    for (final each in _list) {
      if (each.thread.id == id && (host == null || each.host == host)) {
        return each;
      }
    }
    return null;
  }
}
