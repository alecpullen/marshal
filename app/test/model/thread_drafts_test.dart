import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/thread_drafts.dart';

void main() {
  test('keeps each thread\'s text apart', () {
    final drafts = ThreadDrafts();
    drafts
      ..keep('local', 't-1', 'half a thought')
      ..keep('local', 't-2', 'another')
      ..keep('other', 't-1', 'on the other host');

    expect(drafts.of('local', 't-1'), 'half a thought');
    expect(drafts.of('local', 't-2'), 'another');
    expect(drafts.of('other', 't-1'), 'on the other host');
    expect(drafts.of('other', 't-2'), '');
  });

  test('empty text forgets the thread', () {
    final kept = <String, String>{};
    final drafts = ThreadDrafts(
      read: (key) => kept[key],
      write: (key, value) => kept[key] = value,
    );
    drafts
      ..keep('local', 't-1', 'half a thought')
      ..keep('local', 't-2', 'another')
      ..keep('local', 't-1', '');

    expect(drafts.of('local', 't-1'), '');
    expect(drafts.of('local', 't-2'), 'another');
  });

  test('a second reader sees the first one\'s text', () {
    final kept = <String, String>{};
    final first = ThreadDrafts(
      read: (key) => kept[key],
      write: (key, value) => kept[key] = value,
    );
    final second = ThreadDrafts(
      read: (key) => kept[key],
      write: (key, value) => kept[key] = value,
    );
    first.keep('local', 't-1', 'half a thought');
    second.keep('local', 't-2', 'another');

    expect(first.of('local', 't-1'), 'half a thought');
    expect(first.of('local', 't-2'), 'another');
    expect(second.of('local', 't-1'), 'half a thought');
    expect(second.of('local', 't-2'), 'another');
  });

  test('the fifty-first thread drops the one typed in longest ago', () {
    final drafts = ThreadDrafts();
    for (var i = 0; i <= ThreadDrafts.most; i++) {
      drafts.keep('local', 't-$i', 'text $i');
    }

    expect(drafts.of('local', 't-0'), '');
    expect(drafts.of('local', 't-1'), 'text 1');
    expect(
      drafts.of('local', 't-${ThreadDrafts.most}'),
      'text ${ThreadDrafts.most}',
    );
  });

  test('a value it cannot read counts as nothing', () {
    for (final bad in ['not json', '{}', '[1]']) {
      final drafts = ThreadDrafts(read: (_) => bad);
      expect(drafts.of('local', 't-1'), '', reason: bad);
    }
  });

  test('without a store it keeps text for the visit', () {
    final drafts = ThreadDrafts();
    drafts.keep('local', 't-1', 'half a thought');

    expect(drafts.of('local', 't-1'), 'half a thought');
    expect(ThreadDrafts().of('local', 't-1'), '');
  });
}
