import 'dart:convert';

/// The text typed and not sent in each thread, kept on this device.
///
/// It reads the store again before each change, so two windows of one browser
/// do not undo each other. Without a store it holds the text for this visit.
class ThreadDrafts {
  ThreadDrafts({this.read, this.write});

  /// The key the texts are kept under.
  static const key = 'talk-unsent';

  /// The most threads whose text is kept; the one typed in longest ago goes.
  static const most = 50;

  final String? Function(String key)? read;
  final void Function(String key, String value)? write;

  /// The list held in memory when there is no store, or it holds nothing.
  List<_Draft> _held = const [];

  /// The text kept for a thread, or '' when there is none or what the device
  /// holds cannot be read.
  String of(String host, String threadId) {
    for (final entry in _entries()) {
      if (entry.host == host && entry.thread == threadId) return entry.text;
    }
    return '';
  }

  /// Keeps [text] for a thread, as the one typed in last. Empty text forgets
  /// the thread.
  void keep(String host, String threadId, String text) {
    final entries = _entries();
    final current = entries
        .where((entry) => entry.host == host && entry.thread == threadId)
        .fold<String>('', (_, entry) => entry.text);
    if (current == text) return;
    entries.removeWhere(
      (entry) => entry.host == host && entry.thread == threadId,
    );
    if (text.isNotEmpty) {
      entries.add(_Draft(host: host, thread: threadId, text: text));
    }
    while (entries.length > most) {
      entries.removeAt(0);
    }
    _held = entries;
    write?.call(
      key,
      jsonEncode([
        for (final entry in entries)
          {'host': entry.host, 'thread': entry.thread, 'text': entry.text},
      ]),
    );
  }

  /// The stored list read again, or the list held in memory when the device
  /// holds none. An unreadable value counts as nothing.
  List<_Draft> _entries() {
    final reader = read;
    if (reader == null) return [..._held];
    final raw = reader(key);
    if (raw == null) return [..._held];
    final Object? decoded;
    try {
      decoded = jsonDecode(raw);
    } on FormatException {
      return [];
    }
    if (decoded is! List) return [];
    return [
      for (final entry in decoded)
        if (entry is Map<String, dynamic> &&
            entry['host'] is String &&
            entry['thread'] is String &&
            entry['text'] is String)
          _Draft(
            host: entry['host'] as String,
            thread: entry['thread'] as String,
            text: entry['text'] as String,
          ),
    ];
  }
}

/// One thread's unsent text as the list under [ThreadDrafts.key] holds it.
class _Draft {
  const _Draft({required this.host, required this.thread, required this.text});

  final String host;
  final String thread;
  final String text;
}
