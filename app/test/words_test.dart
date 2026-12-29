import 'package:flutter_test/flutter_test.dart';

import 'support/source.dart';

/// The words a person never reads (Marshal threads T2): a coding agent is an
/// "agent", a factory worker's record a "transcript", and recall searches
/// "history". This reads every string literal under `lib/`, so a new
/// sentence that says "conversation" or "session" fails here.
///
/// A literal listed in [_unseen] is one no person reads: a route, a key, a
/// stored value or a developer's message. Text on screen is reworded, never
/// added to the list.
void main() {
  final banned = RegExp(
    r'\b(conversations?|sessions?|chats?)\b',
    caseSensitive: false,
  );

  test('no text on screen says conversation, session or chat', () {
    final found = <String>[];
    final used = <String>{};
    for (final file in dartFilesUnder('lib')) {
      // The generated wire types name the bridge's own fields and routes.
      if (file.name.endsWith('.g.dart')) continue;
      for (final literal in file.strings) {
        if (!banned.hasMatch(literal.text)) continue;
        // A directive names a file, and a route is the bridge's.
        if (literal.text.endsWith('.dart')) continue;
        if (literal.text.contains('/api/sessions')) continue;
        if (_unseen[file.path]?.contains(literal.text) ?? false) {
          used.add('${file.path} ${literal.text}');
          continue;
        }
        // The search-history spec (S1) names a recall result's conversation
        // in these two phrases; no other screen may say it.
        if (_searchHistory[file.path]?.contains(literal.text) ?? false) {
          continue;
        }
        found.add(
          '${file.path}:${file.lineOf(literal.offset)}: ${literal.text}',
        );
      }
    }
    expect(found, isEmpty, reason: found.join('\n'));
    // An entry nothing matches any more would let its words back in.
    expect(used, {
      for (final entry in _unseen.entries)
        for (final text in entry.value) '${entry.key} $text',
    });
  });

  test('the scan reads a literal and skips a comment', () {
    final file = SourceFile(
      'lib/x.dart',
      "// 'a session'\nfinal a = 'one \${b ? 'in' : c} two';\n",
    );
    expect([for (final s in file.strings) s.text], ['in', 'one § two']);
  });
}

/// The two phrases the search-history spec (S1) requires on screen for a
/// recall result's conversation; everywhere else the word stays banned.
const _searchHistory = <String, Set<String>>{
  'lib/src/ui/recall/recall_meta.dart': {
    'This conversation',
    'Untitled conversation',
  },
};

const _unseen = <String, Set<String>>{
  'lib/src/model/composer_model.dart': {'session'},
  'lib/src/model/hooks_model.dart': {'session'},
  'lib/src/model/fleet_store.dart': {'sessions'},
  'lib/src/model/marshal_reference.dart': {'worker/session'},
  'lib/src/model/place.dart': {
    'conversation',
    'a project place names its project, unless it is the conversation ',
    'a project conversation has no section',
    ', conversation',
    'chats',
  },
  'lib/src/model/route_translation.dart': {
    '#sessions',
    r'^#chat/([^/?]+)(?:/review)?(?:\?(.*))?$',
    r'^#sessions/(.+)$',
  },
  'lib/src/model/selection.dart': {'session'},
  'lib/src/model/session_overview.dart': {'session overview index'},
  'lib/src/model/stack_store.dart': {'session/update'},
  'lib/src/ui/gallery/gallery.dart': {
    'marshal › Reliable session recovery',
    'Reliable session recovery',
  },
  'lib/src/ui/marshal/marshal_place.dart': {'marshal conversation'},
  'lib/src/ui/places/thread_place.dart': {'conversation/§/§'},
  'lib/src/ui/settings/hosts_section.dart': {'session'},
  'lib/src/ui/shell/shell.dart': {'session'},
  'lib/src/ui/shell/sidebar.dart': {'conversations'},
};
