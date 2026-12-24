import 'package:flutter/foundation.dart';

/// What opens the first line of a prompt the daemon sent a thread's agent
/// (`contract.ThreadUpdatePrefix`): `[marshal-thread-update <id>]`.
///
/// Only the daemon writes it at the very start of a turn, and what follows is
/// for the agent: it names items and decisions by id. A client draws the turn
/// from [ThreadWake] and never shows the text.
const threadUpdatePrefix = '[marshal-thread-update ';

/// One question a wake-up told the agent about, without its ids.
@immutable
class WakeQuestion {
  const WakeQuestion({required this.title, this.words = ''});

  /// The work item's title.
  final String title;

  /// The question, or why the item stopped where it asks none.
  final String words;
}

/// A turn the daemon started because work items asked something
/// (marshal-threads T31).
@immutable
class ThreadWake {
  const ThreadWake(this.asked);

  final List<WakeQuestion> asked;

  /// The one line the turn is drawn as.
  String get words => switch (asked.length) {
    1 => '1 work item asked something',
    0 => 'Work items asked something',
    final count => '$count work items asked something',
  };

  /// Everything the turn shows once opened: what a search of it finds.
  String get text => [
    words,
    for (final each in asked) ...[
      each.title,
      if (each.words.isNotEmpty) each.words,
    ],
  ].join('\n');

  /// The wake-up [prompt] is, or null when it is anything else. Only the exact
  /// prefix at the very start counts.
  static ThreadWake? of(String prompt) {
    if (!prompt.startsWith(threadUpdatePrefix)) return null;
    final asked = <WakeQuestion>[];
    String? title;
    var question = '';
    var reason = '';
    void close() {
      final held = title;
      if (held != null) {
        asked.add(
          WakeQuestion(
            title: held,
            words: question.isNotEmpty ? question : reason,
          ),
        );
      }
      title = null;
      question = '';
      reason = '';
    }

    // The daemon fences what the factory said; its own instructions follow.
    var fenced = false;
    for (final line in prompt.split('\n')) {
      if (line.startsWith('```')) {
        if (fenced) break;
        fenced = true;
        continue;
      }
      if (!fenced) continue;
      if (line.startsWith('- ')) {
        close();
        final ids = line.lastIndexOf(' (item ');
        title = line.substring(2, ids < 2 ? line.length : ids).trim();
      } else if (line.startsWith('  question: ')) {
        question = line.substring('  question: '.length).trim();
      } else if (line.startsWith('  reason: ')) {
        reason = line.substring('  reason: '.length).trim();
      }
    }
    close();
    return ThreadWake(List.unmodifiable(asked));
  }
}
