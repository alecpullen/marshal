// The write route stays private, so it cannot be an initializing formal: Dart
// has no private named parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import 'thread_view_state.dart';

/// The most backlog entries one thread takes (backlog-care, "The picker").
const backlogPickLimit = 25;

/// One backlog entry or review note as the picker chooses it and a new
/// thread's first message carries it.
@immutable
class BacklogPick {
  const BacklogPick({
    required this.id,
    required this.title,
    this.body = '',
    this.path = '',
    this.line = 0,
    this.severity = '',
    this.also = const [],
    this.note = false,
  });

  /// What a person or an agent wrote.
  factory BacklogPick.written(BacklogEntry entry) => BacklogPick(
    id: entry.id,
    title: entry.title,
    body: (entry.notes ?? '').trim(),
  );

  /// A review note, with the notes collapsed into it.
  factory BacklogPick.note(BacklogNote note) => BacklogPick(
    id: note.entry.id,
    title: note.entry.title,
    body: findingBody(note.entry.notes ?? ''),
    path: note.path ?? '',
    line: note.line ?? 0,
    severity: note.severity ?? '',
    also: List.unmodifiable(note.also ?? const <String>[]),
    note: true,
  );

  factory BacklogPick.fromJson(Map<String, dynamic> json) => BacklogPick(
    id: json['id'] as String,
    title: json['title'] as String,
    body: json['body'] as String? ?? '',
    path: json['path'] as String? ?? '',
    line: json['line'] as int? ?? 0,
    severity: json['severity'] as String? ?? '',
    also: List.unmodifiable(
      (json['also'] as List<dynamic>? ?? const []).cast<String>(),
    ),
    note: json['note'] as bool? ?? false,
  );

  final String id;
  final String title;

  /// What the entry says, without the facts the factory wrote under a note.
  final String body;
  final String path;
  final int line;
  final String severity;

  /// The other notes that say the same, which go wherever this one goes.
  final List<String> also;

  /// Whether the factory filed it from a review.
  final bool note;

  /// The path with its line, or empty when the note names no file.
  String get where => path.isEmpty
      ? ''
      : line > 0
      ? '$path:$line'
      : path;

  /// How many times it was filed.
  int get filed => 1 + also.length;

  Map<String, dynamic> toJson() => {
    'id': id,
    'title': title,
    'body': body,
    'path': path,
    'line': line,
    'severity': severity,
    'also': also,
    'note': note,
  };
}

/// A review note's words without the facts `backlogReviewNotes` writes under
/// them: where it is, its severity, its item and its round.
String findingBody(String notes) {
  final lines = notes.split('\n');
  var end = lines.length;
  var from = -1;
  for (var i = lines.length - 1; i >= 0; i--) {
    if (lines[i].startsWith('- Severity: ')) {
      from = i;
      break;
    }
  }
  if (from >= 0) {
    end = from;
    if (end > 0 && lines[end - 1].startsWith('- Where: ')) end--;
  }
  return lines.take(end).join('\n').trim();
}

/// "note" or "entry": what [picks] are called, together.
String backlogNoun(Iterable<BacklogPick> picks) {
  final one = picks.length == 1;
  if (picks.isNotEmpty && picks.every((pick) => pick.note)) {
    return one ? 'note' : 'notes';
  }
  return one ? 'entry' : 'entries';
}

/// What the message box says for [picks]; empty for none. For one written
/// entry it is the title, so the message sent is the title and its notes.
String backlogWording(List<BacklogPick> picks) {
  if (picks.isEmpty) return '';
  if (picks.length == 1) {
    final pick = picks.single;
    return pick.note ? 'Fix this review note: ${pick.title}' : pick.title;
  }
  if (picks.every((pick) => pick.note)) {
    return 'Fix these ${picks.length} review notes.';
  }
  return 'Work on these ${picks.length} backlog entries.';
}

/// What the message carries under what the box says; empty for none.
String backlogBlock(List<BacklogPick> picks) {
  String facts(BacklogPick pick) => [
    if (pick.where.isNotEmpty) pick.where,
    if (pick.severity.isNotEmpty) severityWords(pick.severity),
    if (pick.filed > 1) 'filed ${pick.filed} times',
  ].join(' · ');
  String text(BacklogPick pick) => [
    if (pick.note && facts(pick).isNotEmpty) facts(pick),
    if (pick.body.isNotEmpty) pick.body,
  ].join('\n\n');
  if (picks.length == 1) return text(picks.single);
  return [
    for (final (index, pick) in picks.indexed)
      [
        '${index + 1}. ${pick.title}',
        text(pick),
      ].where((part) => part.isNotEmpty).join('\n\n'),
  ].join('\n\n');
}

/// A review's severity as a person reads it.
String severityWords(String severity) => switch (severity) {
  'should-fix' => 'Should-fix',
  'blocking' => 'Blocking',
  'nit' => 'Nit',
  _ => severity,
};

/// The entries chosen for the thread not started, for each project, kept with
/// the box on this device until the thread is sent.
class BacklogPicks extends ChangeNotifier {
  BacklogPicks({
    String? Function(String key)? read,
    void Function(String key, String value)? write,
  }) : _write = write {
    try {
      final saved = jsonDecode(read?.call(_key) ?? '{}');
      if (saved is! Map<String, dynamic>) return;
      _wording = saved['wording'] as String? ?? '';
      for (final MapEntry(:key, :value)
          in (saved['picks'] as Map<String, dynamic>? ?? const {}).entries) {
        _picks[key] = [
          for (final pick in value as List<dynamic>)
            BacklogPick.fromJson(pick as Map<String, dynamic>),
        ];
      }
    } catch (_) {
      // A choice this build cannot read is no choice.
      _picks.clear();
    }
  }

  static const _key = 'talk-backlog-picks';

  final void Function(String key, String value)? _write;
  final _picks = <String, List<BacklogPick>>{};

  /// The wording last put in the box, so it can be changed where it is.
  String _wording = '';

  List<BacklogPick> of(String project) => _picks[project] ?? const [];

  void set(String project, List<BacklogPick> picks) {
    if (picks.isEmpty) {
      _picks.remove(project);
    } else {
      _picks[project] = List.unmodifiable(picks);
    }
    _save();
    notifyListeners();
  }

  void remove(String project, String id) => set(project, [
    for (final pick in of(project))
      if (pick.id != id) pick,
  ]);

  /// Takes [ids] out of every project's choice: they were dropped.
  void removeAll(Set<String> ids) {
    for (final project in [..._picks.keys]) {
      set(project, [
        for (final pick in of(project))
          if (!ids.contains(pick.id)) pick,
      ]);
    }
  }

  /// Forgets a choice the thread was sent with.
  void sent(String project) {
    _wording = '';
    set(project, const []);
  }

  /// Keeps the box's words in step with [project]'s choice. What the person
  /// typed is never changed: only the wording this put there is, and only
  /// while it is still there as it was written.
  void word(ThreadViewState draft, String project) {
    final wanted = backlogWording(of(project));
    final before = _wording;
    if (wanted == before) return;
    final text = draft.draft;
    if (before.isNotEmpty && text.contains(before)) {
      draft.draft = wanted.isEmpty
          ? text
                .replaceFirst(before, '')
                .replaceAll(RegExp(r'\n{3,}'), '\n\n')
                .trim()
          : text.replaceFirst(before, wanted);
    } else if (wanted.isNotEmpty && (before.isEmpty || text.trim().isEmpty)) {
      final held = text.trimRight();
      draft.draft = held.isEmpty ? wanted : '$held\n\n$wanted';
    }
    _wording = wanted;
    _save();
  }

  void _save() => _write?.call(
    _key,
    jsonEncode({
      'wording': _wording,
      'picks': {
        for (final MapEntry(:key, :value) in _picks.entries)
          key: [for (final pick in value) pick.toJson()],
      },
    }),
  );
}
