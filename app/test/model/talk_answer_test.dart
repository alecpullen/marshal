import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/attention.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/talk_answer.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/threads_model.dart';

Thread _thread(
  ThreadState state, {
  String id = 't-1',
  String? session = 's-1',
  String line = 'Waiting for you',
  ThreadUnsent? unsent,
}) => Thread(
  id: id,
  title: 'Export to CSV',
  projectIDs: const [],
  state: state,
  line: line,
  sessionID: session,
  unsent: unsent,
  revision: 1,
  createdAt: '2026-11-17T04:00:00Z',
  activeAt: '2026-11-17T04:00:00Z',
);

TalkEntry _entry(Thread thread, {String host = 'local'}) =>
    (host: host, thread: thread);

Ask _ask({
  String host = 'local',
  String id = 'q-1',
  String session = 's-1',
  AskKind kind = AskKind.question,
  List<AskQuestion>? questions,
}) => Ask(
  host: host,
  id: id,
  sessionId: session,
  kind: kind,
  thread: ThreadRef(
    host: host,
    id: session,
    project: '',
    title: 'Export to CSV',
    kind: ThreadKind.session,
    status: ThreadStatus.needsYou,
    headline: 'Which columns?',
    lastActive: DateTime.utc(2026, 11, 17),
    talkId: 't-1',
  ),
  title: 'Which columns?',
  body: '',
  actions: const [],
  since: DateTime.utc(2026, 11, 17),
  source: AskSource.fleet,
  project: '',
  scope: AskScope.everyone,
  questions:
      questions ??
      const [
        AskQuestion(
          text: 'Which columns?',
          options: [AskOption('Name and date'), AskOption('All columns')],
        ),
      ],
);

const _questions = [
  AskQuestion(
    text: 'Which columns?',
    options: [AskOption('Name and date'), AskOption('All columns')],
  ),
];

void main() {
  test('a failed thread with an unsent message opens to Send again', () {
    const unsent = ThreadUnsent(text: 'Export it to CSV.', attachments: 1);
    final answer = talkAnswerOf(
      _entry(
        _thread(
          ThreadState.threadFailed,
          unsent: unsent,
          line: 'The model did not answer',
        ),
      ),
      const [],
    );
    expect(answer, isA<TalkFailed>());
    expect((answer as TalkFailed).unsent, same(unsent));
  });

  test('a failed thread with no unsent message needs nobody', () {
    expect(
      talkAnswerOf(_entry(_thread(ThreadState.threadFailed)), const []),
      isNull,
    );
  });

  test('a thread whose plans are ready waits on its card', () {
    expect(
      talkAnswerOf(_entry(_thread(ThreadState.threadPlansReady)), const []),
      isA<TalkPlansWait>(),
    );
  });

  test('a thread asking one single question answers with its choices', () {
    final ask = _ask();
    final answer = talkAnswerOf(_entry(_thread(ThreadState.threadAsking)), [
      ask,
    ]);
    expect(answer, isA<TalkQuestion>());
    expect((answer as TalkQuestion).ask, same(ask));
  });

  test('a question that takes several choices opens in the thread', () {
    final answer = talkAnswerOf(_entry(_thread(ThreadState.threadAsking)), [
      _ask(
        questions: const [
          AskQuestion(
            text: 'Which columns?',
            multi: true,
            options: [AskOption('Name'), AskOption('Date'), AskOption('Total')],
          ),
        ],
      ),
    ]);
    expect(answer, isA<TalkOpenOnly>());
  });

  test('a thread asking several questions at once opens in the thread', () {
    final answer = talkAnswerOf(_entry(_thread(ThreadState.threadAsking)), [
      _ask(
        questions: const [
          ..._questions,
          AskQuestion(
            text: 'Should it include a totals row?',
            options: [AskOption('Yes'), AskOption('No')],
          ),
        ],
      ),
    ]);
    expect(answer, isA<TalkOpenOnly>());
  });

  test('a thread asking for a command to allow opens in the thread', () {
    final answer = talkAnswerOf(_entry(_thread(ThreadState.threadAsking)), [
      _ask(kind: AskKind.approval),
    ]);
    expect(answer, isA<TalkOpenOnly>());
  });

  test('a thread with two asks at once opens in the thread', () {
    final answer = talkAnswerOf(_entry(_thread(ThreadState.threadAsking)), [
      _ask(),
      _ask(id: 'q-2'),
    ]);
    expect(answer, isA<TalkOpenOnly>());
  });

  test('a thread asking with no ask yet needs nobody', () {
    expect(
      talkAnswerOf(_entry(_thread(ThreadState.threadAsking)), const []),
      isNull,
    );
  });

  test('an ask of another host or session is not this thread\'s', () {
    expect(
      talkAnswerOf(_entry(_thread(ThreadState.threadAsking)), [
        _ask(host: 'other'),
      ]),
      isNull,
    );
    expect(
      talkAnswerOf(_entry(_thread(ThreadState.threadAsking)), [
        _ask(session: 's-2'),
      ]),
      isNull,
    );
  });

  test('a closed thread needs nobody, even when it asks or failed', () {
    expect(
      talkAnswerOf(_entry(_thread(ThreadState.threadAsking)), [_ask()]),
      isA<TalkQuestion>(),
    );
    expect(
      talkAnswerOf(_entry(_thread(ThreadState.threadClosed)), [_ask()]),
      isNull,
    );
    expect(
      talkAnswerOf(
        _entry(
          _thread(
            ThreadState.threadClosed,
            unsent: const ThreadUnsent(text: 'Export it.', attachments: 0),
          ),
        ),
        const [],
      ),
      isNull,
    );
    expect(
      talkAnswerOf(_entry(_thread(ThreadState.threadClosed)), const []),
      isNull,
    );
  });

  test('a working, idle, done or unknown thread needs nobody', () {
    for (final state in const [
      ThreadState.threadWorking,
      ThreadState.threadIdle,
      ThreadState.unknown,
    ]) {
      expect(talkAnswerOf(_entry(_thread(state)), [_ask()]), isNull);
    }
  });
}
