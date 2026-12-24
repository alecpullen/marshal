/// What a turn saved: read from the transcript's calls of
/// `thread_save_document`, whatever agent made them.
library;

import 'dart:convert';

import '../client/contract.g.dart';

typedef SavedDocument = ({String document, int version});

/// The documents [nodes] saved, in the order they were first saved, each with
/// the first version written there.
List<SavedDocument> savedDocuments(Iterable<WireNode> nodes) {
  final first = <String, int>{};
  for (final node in nodes) {
    final tool = node.tool;
    if (tool == null || !tool.name.endsWith('thread_save_document')) continue;
    for (final call in tool.calls ?? const <WireCall>[]) {
      if (call.failed ?? false) continue;
      final saved = _saved(call.output ?? '');
      if (saved == null) continue;
      first.putIfAbsent(saved.document, () => saved.version);
    }
  }
  return [
    for (final MapEntry(:key, :value) in first.entries)
      (document: key, version: value),
  ];
}

SavedDocument? _saved(String output) {
  final from = output.indexOf('{');
  final to = output.lastIndexOf('}');
  if (from < 0 || to < from) return null;
  try {
    var json = jsonDecode(output.substring(from, to + 1));
    if (json case {'document': final Map<String, dynamic> inner}) json = inner;
    if (json case {'id': final String id, 'version': final int version}) {
      return (document: id, version: version);
    }
  } on FormatException {
    // An output cut short names nothing to open.
  }
  return null;
}
