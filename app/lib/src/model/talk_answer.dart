import 'inbox_model.dart';
import 'threads_model.dart';

/// What a row that needs the person can do in the list (marshal-page P10 to
/// P12).
sealed class TalkAnswer {
  const TalkAnswer();
}

/// One question: its choices, and an answer in the person's own words.
class TalkQuestion extends TalkAnswer {
  const TalkQuestion(this.ask);
  final Ask ask;
}

/// The last message failed.
class TalkFailed extends TalkAnswer {
  const TalkFailed(this.unsent);
  final ThreadUnsent unsent;
}

/// Plans wait on their card, in the thread.
class TalkPlansWait extends TalkAnswer {
  const TalkPlansWait();
}

/// Something that has to be read in the thread first: a command to allow,
/// several questions at once, or one question that takes several choices.
class TalkOpenOnly extends TalkAnswer {
  const TalkOpenOnly();
}

/// What [entry] can do in the list, or null when it needs nobody.
TalkAnswer? talkAnswerOf(TalkEntry entry, List<Ask> asks) {
  final thread = entry.thread;
  if (thread.state == ThreadState.threadClosed) return null;
  switch (thread.state) {
    case ThreadState.threadFailed:
      final unsent = thread.unsent;
      return unsent == null ? null : TalkFailed(unsent);
    case ThreadState.threadPlansReady:
      return const TalkPlansWait();
    case ThreadState.threadAsking:
      final session = thread.sessionID ?? '';
      if (session.isEmpty || entry.host.isEmpty) {
        // With no session, no ask names the thread.
        return null;
      }
      final mine = [
        for (final ask in asks)
          if (ask.thread?.host == entry.host && ask.thread?.id == session) ask,
      ];
      if (mine.isEmpty) return null;
      if (mine.length == 1 &&
          mine.first.kind == AskKind.question &&
          mine.first.questions.length == 1 &&
          // A question that takes several choices is answered by toggling
          // them, which the row's one-tap buttons cannot do (P11): it opens
          // the thread, where the ask is answered whole.
          !mine.first.questions.first.multi) {
        return TalkQuestion(mine.first);
      }
      return const TalkOpenOnly();
    case ThreadState.threadWorking:
    case ThreadState.threadIdle:
    case ThreadState.threadClosed:
    case ThreadState.unknown:
      return null;
  }
}
