// The sources stay private and are named for what they answer, so they cannot
// be initializing formals: Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;
import 'thread_blocks.dart';
import 'thread_saves.dart';

export 'thread_blocks.dart' show plainWords;
export '../client/contract.g.dart' show ThreadDocument, ThreadDocumentKind;

/// A comment on one block of a document (marshal-threads T23). The daemon
/// keeps none, so it lives on this device until it is resolved or the words it
/// is on change.
@immutable
class ThreadComment {
  const ThreadComment({
    required this.id,
    required this.document,
    required this.quote,
    required this.nth,
    required this.text,
    required this.at,
    this.sent = false,
  });

  final String id;
  final String document;

  /// The block's words, and which of the blocks with those words it is on.
  final String quote;
  final int nth;
  final String text;
  final DateTime at;

  /// Whether a message has carried it to Marshal.
  final bool sent;

  ThreadComment copyWith({bool? sent}) => ThreadComment(
    id: id,
    document: document,
    quote: quote,
    nth: nth,
    text: text,
    at: at,
    sent: sent ?? this.sent,
  );

  Map<String, Object> toJson() => {
    'id': id,
    'document': document,
    'quote': quote,
    'nth': nth,
    'text': text,
    'at': at.toIso8601String(),
    'sent': sent,
  };

  static ThreadComment? fromJson(Object? value) {
    if (value case {
      'id': final String id,
      'document': final String document,
      'quote': final String quote,
      'nth': final int nth,
      'text': final String text,
      'at': final String at,
      'sent': final bool sent,
    }) {
      return ThreadComment(
        id: id,
        document: document,
        quote: quote,
        nth: nth,
        text: text,
        at: DateTime.tryParse(at) ?? DateTime(1970),
        sent: sent,
      );
    }
    return null;
  }
}

/// One block of the document on screen.
typedef PaperBlock = ({
  String text,
  int nth,
  bool changed,
  List<ThreadComment> comments,
});

/// The most of a quoted block a message carries.
const _quoteLimit = 300;

/// The documents of one thread (marshal-threads T21 to T24): which there are,
/// the words of the one being read, what changed since it was last looked at,
/// and the comments on them.
class ThreadPaper extends ChangeNotifier {
  ThreadPaper({
    required this.host,
    required this.threadId,
    required BridgeClient Function() clientFor,
    required Listenable changes,
    required int Function() version,
    String? Function(String key)? read,
    void Function(String key, String value)? write,
    DateTime Function()? now,
  }) : _clientFor = clientFor,
       _changes = changes,
       _version = version,
       _read = read,
       _write = write,
       _now = now ?? DateTime.now {
    _comments = _loadComments();
    _seen = _loadSeen();
    _closed = read?.call(_key('talk-docs-closed')) == 'true';
    changes.addListener(_follow);
    _follow();
  }

  final String host;
  final String threadId;
  final BridgeClient Function() _clientFor;
  final Listenable _changes;
  final int Function() _version;
  final String? Function(String key)? _read;
  final void Function(String key, String value)? _write;
  final DateTime Function() _now;

  List<ThreadDocument>? _documents;
  String? _failure;
  int? _asked;
  int _reads = 0;
  final _texts = <(String, int), String>{};
  final _textFailures = <(String, int), String>{};
  final _loading = <(String, int)>{};
  late List<ThreadComment> _comments;
  late Map<String, int> _seen;
  bool _closed = false;
  String? _selected;
  int? _since;
  int? _viewing;
  bool _asking = false;
  int _shown = 0;
  int _jumps = 0;
  bool _disposed = false;

  String _key(String prefix) => '$prefix/$host/$threadId';

  /// The spec first, then the plans in build order; null until the host has
  /// answered.
  List<ThreadDocument>? get documents => _documents;

  /// Why the list could not be read. What was read before is still shown.
  String? get failure => _failure;

  bool get hasDocuments => _documents?.isNotEmpty ?? false;

  /// Whether the person put the panel away.
  bool get closed => _closed;

  set closed(bool value) {
    if (_closed == value) return;
    _closed = value;
    _write?.call(_key('talk-docs-closed'), '$value');
    notifyListeners();
  }

  /// The plans, in build order.
  List<ThreadDocument> get plans => [
    for (final each in _documents ?? const <ThreadDocument>[])
      if (each.kind == ThreadDocumentKind.threadPlan) each,
  ];

  /// "Spec and 3 plans".
  String get summary => documentWords(
    specs: (_documents?.length ?? 0) - plans.length,
    plans: plans.length,
  );

  /// A plan's place in the build order, from 1, or null for the spec.
  int? planNumber(String document) {
    final at = plans.indexWhere((each) => each.id == document);
    return at < 0 ? null : at + 1;
  }

  /// What a document is called in a sentence.
  String nameOf(String document) {
    final each = _find(document);
    if (each == null) return 'a removed document';
    final number = planNumber(document);
    return number == null ? 'the spec' : 'plan $number (${each.title})';
  }

  /// "Updated the spec and plan 2", for what a turn saved, or null where
  /// none of it is a document on the list.
  String? savedWords(List<SavedDocument> saves) {
    var spec = false;
    final numbers = <int>[];
    var rewrote = false;
    for (final save in saves) {
      final each = _find(save.document);
      if (each == null) continue;
      if (planNumber(each.id) case final number?) {
        numbers.add(number);
      } else {
        spec = true;
      }
      if (save.version > 1) rewrote = true;
    }
    if (!spec && numbers.isEmpty) return null;
    numbers.sort();
    final many = numbers.length;
    final planWords = switch (many) {
      0 => '',
      1 => 'plan ${numbers.single}',
      _ when !rewrote => '$many plans',
      _ => 'plans ${numbers.take(many - 1).join(', ')} and ${numbers.last}',
    };
    return '${rewrote ? 'Updated' : 'Wrote'} '
        '${[if (spec) 'the spec', if (many > 0) planWords].join(' and ')}';
  }

  /// The save a line opens on: the first rewrite, else the first document.
  SavedDocument? savedFirst(List<SavedDocument> saves) {
    final listed = [
      for (final save in saves)
        if (_find(save.document) != null) save,
    ];
    for (final save in listed) {
      if (save.version > 1) return save;
    }
    return listed.firstOrNull;
  }

  ThreadDocument? _find(String? id) {
    for (final each in _documents ?? const <ThreadDocument>[]) {
      if (each.id == id) return each;
    }
    return null;
  }

  void _follow() {
    if (_disposed || _asked == _version()) return;
    unawaited(refresh());
  }

  /// Reads the list again.
  Future<void> refresh() async {
    _asked = _version();
    final read = ++_reads;
    try {
      final list = await _clientFor().threadDocuments(threadId);
      if (_disposed || read != _reads) return;
      _documents = List.unmodifiable(list.documents);
      _failure = null;
      // A text that failed is asked for again.
      _textFailures.clear();
      _moved();
    } catch (error) {
      if (_disposed || read != _reads) return;
      // A daemon from before documents has no such route: there are none.
      if (error is BridgeFailure && error.status == 404) {
        _documents = const [];
        _failure = null;
      } else {
        _failure = error is BridgeFailure && error.status >= 500
            ? 'The documents could not be read.'
            : describeFailure(error);
      }
    }
    notifyListeners();
  }

  /// Keeps the selection on a document that is still there, and reads what
  /// the one on screen needs.
  void _moved() {
    if (_find(_selected) == null) {
      _selected = null;
      if (_documents!.isNotEmpty) _choose(_documents!.first.id);
    } else {
      _want();
    }
    final ids = {for (final each in _documents!) each.id};
    if (_comments.any((c) => c.sent && !ids.contains(c.document))) {
      _comments.removeWhere((c) => c.sent && !ids.contains(c.document));
      _saveComments();
    }
  }

  /// The document being read.
  ThreadDocument? get selected => _find(_selected);

  /// The version on screen.
  int get version => _viewing ?? selected?.version ?? 0;

  /// Whether what is on screen is not the newest.
  bool get earlier => _viewing != null;

  /// Counts the times a place in a document was asked for, so the view goes
  /// to the first change once.
  int get jumps => _jumps;

  /// Reads [document], marking what changed since [since], or since it was
  /// last looked at.
  void select(String document, {int? since}) {
    if (_find(document) == null) return;
    _choose(document, since: since);
    if (since != null) {
      _jumps++;
      _asking = _shown == 0;
    }
    notifyListeners();
  }

  void _choose(String document, {int? since}) {
    _selected = document;
    _viewing = null;
    final doc = _find(document)!;
    _since = since ?? _seen[document] ?? doc.version;
    _want();
  }

  /// Reads an earlier version, or the newest again with null.
  void view(int? version) {
    final doc = selected;
    if (doc == null) return;
    _viewing = version == null || version >= doc.version || version < 1
        ? null
        : version;
    _want();
    notifyListeners();
  }

  /// The panel or page came on screen.
  void show() {
    _shown++;
    if (_shown > 1) return;
    final doc = selected;
    if (doc == null) return;
    // What was saved while it was away is what changed since the last look,
    // unless a line of the transcript asked for a place of its own.
    if (!_asking) _since = _seen[doc.id] ?? doc.version;
    _asking = false;
    _want();
    notifyListeners();
  }

  /// It left the screen.
  void hide() {
    if (_shown > 0) _shown--;
  }

  /// What is compared with what is on screen, or null for nothing.
  int? get _baseline {
    final doc = selected;
    if (doc == null) return null;
    if (_viewing case final older?) return older > 1 ? older - 1 : null;
    final since = _since;
    return since != null && since < doc.version ? since : null;
  }

  void _want() {
    final doc = selected;
    if (doc == null) return;
    _load(doc.id, version);
    if (_baseline case final old?) _load(doc.id, old);
    // Read is seen, once its words are here.
    _see();
  }

  void _see() {
    final doc = selected;
    if (_shown == 0 || doc == null || earlier) return;
    if (!_texts.containsKey((doc.id, doc.version))) return;
    if (_seen[doc.id] == doc.version) return;
    _seen[doc.id] = doc.version;
    _write?.call(_key('talk-seen'), jsonEncode(_seen));
  }

  void _load(String document, int version) {
    final key = (document, version);
    if (_texts.containsKey(key) ||
        _loading.contains(key) ||
        _textFailures.containsKey(key)) {
      return;
    }
    _loading.add(key);
    unawaited(() async {
      try {
        final read = await _clientFor().threadDocument(
          threadId,
          document,
          version: version,
        );
        if (_disposed) return;
        _texts[key] = read.text;
        if (_find(document)?.version == version) _prune(document, read.text);
        _see();
      } catch (error) {
        if (_disposed) return;
        _textFailures[key] = describeFailure(error);
      } finally {
        _loading.remove(key);
      }
      notifyListeners();
    }());
  }

  /// Why the words on screen could not be read.
  String? get textFailure {
    final doc = selected;
    return doc == null ? null : _textFailures[(doc.id, version)];
  }

  /// Asks again for what could not be read.
  void retry() {
    _textFailures.clear();
    _want();
    unawaited(refresh());
    notifyListeners();
  }

  /// The words on screen, cut into blocks, or null while they are read. While
  /// a newer version is on its way the one before it stays.
  ({List<PaperBlock> blocks, int removed})? get page {
    final doc = selected;
    if (doc == null) return null;
    var shown = version;
    var text = _texts[(doc.id, shown)];
    while (text == null && !earlier && shown > 1) {
      text = _texts[(doc.id, --shown)];
    }
    if (text == null) return null;
    final blocks = splitBlocks(text);
    final old = _baseline;
    final before = old == null ? null : _texts[(doc.id, old)];
    final diff = before == null
        ? (changed: const <int>{}, removed: 0)
        : diffBlocks(splitBlocks(before), blocks);
    final count = <String, int>{};
    return (
      blocks: [
        for (final (i, block) in blocks.indexed)
          () {
            final nth = count[block] = (count[block] ?? -1) + 1;
            return (
              text: block,
              nth: nth,
              changed: diff.changed.contains(i),
              comments: [
                for (final c in _comments)
                  if (c.document == doc.id && c.quote == block && c.nth == nth)
                    c,
              ],
            );
          }(),
      ],
      removed: diff.removed,
    );
  }

  List<ThreadComment> get comments => List.unmodifiable(_comments);

  /// The comments the next message carries.
  List<ThreadComment> get unsent => [
    for (final c in _comments)
      if (!c.sent) c,
  ];

  void comment(String document, PaperBlock block, String text) {
    final words = text.trim();
    if (words.isEmpty) return;
    _comments.add(
      ThreadComment(
        id: '${_now().microsecondsSinceEpoch}-${_comments.length}',
        document: document,
        quote: block.text,
        nth: block.nth,
        text: words,
        at: _now(),
      ),
    );
    _saveComments();
    notifyListeners();
  }

  /// Takes a comment away: resolved, or dropped before it was sent.
  void resolve(String id) {
    _comments.removeWhere((c) => c.id == id);
    _saveComments();
    notifyListeners();
  }

  /// The quoted lines a message starts with, and the comments they are.
  ({String text, Set<String> ids}) get quoted {
    final waiting = unsent;
    return (
      text: [
        for (final c in waiting)
          'On ${nameOf(c.document)}:\n${quoteOf(c.quote)}\n${c.text}',
      ].join('\n\n'),
      ids: {for (final c in waiting) c.id},
    );
  }

  static String quoteOf(String block) {
    var words = block;
    if (words.length > _quoteLimit) {
      words = '${words.substring(0, _quoteLimit).trimRight()}…';
    }
    return words.split('\n').map((line) => '> $line').join('\n');
  }

  /// A message carried these.
  void markSent(Set<String> ids) {
    _comments = [
      for (final c in _comments)
        ids.contains(c.id) ? c.copyWith(sent: true) : c,
    ];
    // One whose words changed while it waited has nowhere left to stay.
    for (final doc in _documents ?? const <ThreadDocument>[]) {
      final text = _texts[(doc.id, doc.version)];
      if (text != null) _prune(doc.id, text);
    }
    _saveComments();
    notifyListeners();
  }

  /// A comment stays until the words it is on change.
  void _prune(String document, String text) {
    final count = <String, int>{};
    for (final block in splitBlocks(text)) {
      count[block] = (count[block] ?? 0) + 1;
    }
    bool gone(ThreadComment c) =>
        c.sent && c.document == document && (count[c.quote] ?? 0) <= c.nth;
    if (!_comments.any(gone)) return;
    _comments.removeWhere(gone);
    _saveComments();
  }

  List<ThreadComment> _loadComments() {
    try {
      final held = jsonDecode(_read?.call(_key('talk-comments')) ?? '[]');
      return [
        for (final each in held as List<dynamic>) ?ThreadComment.fromJson(each),
      ];
    } on FormatException {
      return [];
    }
  }

  void _saveComments() => _write?.call(
    _key('talk-comments'),
    jsonEncode([for (final c in _comments) c.toJson()]),
  );

  Map<String, int> _loadSeen() {
    try {
      final held = jsonDecode(_read?.call(_key('talk-seen')) ?? '{}');
      return {
        for (final MapEntry(:key, :value)
            in (held as Map<String, dynamic>).entries)
          if (value is int) key: value,
      };
    } on FormatException {
      return {};
    }
  }

  @override
  void notifyListeners() {
    if (!_disposed) super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    _changes.removeListener(_follow);
    super.dispose();
  }
}

/// "Spec and 3 plans", "Spec", "2 plans".
String documentWords({required int specs, required int plans}) {
  final many = plans == 1 ? '1 plan' : '$plans plans';
  if (specs <= 0) return plans == 0 ? 'Documents' : many;
  return plans == 0 ? 'Spec' : 'Spec and $many';
}
