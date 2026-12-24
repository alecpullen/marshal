/// A document cut into the pieces a person reads, comments on and sees
/// change: headings, paragraphs, list items, quotes, tables and code.
library;

final _fence = RegExp(r'^\s{0,3}(`{3,}|~{3,})');
final _heading = RegExp(r'^\s{0,3}#{1,6}\s');
final _item = RegExp(r'^\s{0,1}([-*+]|\d{1,9}[.)])\s');
final _rule = RegExp(r'^\s{0,3}([-*_])(\s*\1){2,}\s*$');
final _underline = RegExp(r'^\s{0,3}(=+|-+)\s*$');

final _marks = RegExp(
  r'^\s*(#{1,6}\s+|[-*+]\s+|\d{1,9}[.)]\s+|>\s?|```\w*\s*)',
  multiLine: true,
);

/// A block's words on one line, without the marks that draw it.
String plainWords(String block) => block
    .replaceAll(_marks, '')
    .replaceAll(RegExp(r'\*\*|__|`'), '')
    .replaceAll(RegExp(r'\s+'), ' ')
    .trim();

/// The blocks of [text], each the Markdown it was written as.
List<String> splitBlocks(String text) {
  final lines = text.replaceAll('\r\n', '\n').split('\n');
  final blocks = <String>[];
  var open = <String>[];
  var kind = '';

  void close() {
    while (open.isNotEmpty && open.last.trim().isEmpty) {
      open.removeLast();
    }
    if (open.isNotEmpty) blocks.add(open.join('\n'));
    open = <String>[];
    kind = '';
  }

  void start(String line, String as) {
    close();
    open.add(line);
    kind = as;
  }

  for (var i = 0; i < lines.length; i++) {
    final line = lines[i];
    final fence = _fence.firstMatch(line)?.group(1);
    if (fence != null && !(kind == 'item' && line.startsWith('  '))) {
      start(line, 'code');
      while (++i < lines.length) {
        open.add(lines[i]);
        final end = _fence.firstMatch(lines[i])?.group(1);
        if (end != null && end.startsWith(fence)) break;
      }
      close();
      continue;
    }
    if (line.trim().isEmpty) {
      // A list item goes on past a blank line when what follows is set in.
      final next = i + 1 < lines.length ? lines[i + 1] : '';
      if (kind == 'item' && next.startsWith('  ') && next.trim().isNotEmpty) {
        open.add(line);
      } else {
        close();
      }
      continue;
    }
    if (kind == 'text' && _underline.hasMatch(line)) {
      open.add(line);
      close();
    } else if (_heading.hasMatch(line) || _rule.hasMatch(line)) {
      start(line, 'line');
      close();
    } else if (_item.hasMatch(line)) {
      start(line, 'item');
    } else if (line.trimLeft().startsWith('>')) {
      kind == 'quote' ? open.add(line) : start(line, 'quote');
    } else if (line.trimLeft().startsWith('|')) {
      kind == 'table' ? open.add(line) : start(line, 'table');
    } else if (kind == 'item' || kind == 'text') {
      open.add(line);
    } else {
      start(line, 'text');
    }
  }
  close();
  return blocks;
}

/// What changed between two readings of a document: the newer one's blocks
/// that are new or rewritten, and how many places only lost words.
({Set<int> changed, int removed}) diffBlocks(
  List<String> before,
  List<String> after,
) {
  // The longest run of blocks both hold, in order.
  final held = List.generate(
    before.length + 1,
    (_) => List.filled(after.length + 1, 0),
  );
  for (var i = before.length - 1; i >= 0; i--) {
    for (var j = after.length - 1; j >= 0; j--) {
      held[i][j] = before[i] == after[j]
          ? held[i + 1][j + 1] + 1
          : (held[i + 1][j] >= held[i][j + 1]
                ? held[i + 1][j]
                : held[i][j + 1]);
    }
  }
  final changed = <int>{};
  var removed = 0;
  var i = 0;
  var j = 0;
  var lost = false;
  var gained = false;
  void settle() {
    if (lost && !gained) removed++;
    lost = false;
    gained = false;
  }

  while (i < before.length || j < after.length) {
    if (i < before.length && j < after.length && before[i] == after[j]) {
      settle();
      i++;
      j++;
    } else if (j < after.length &&
        (i == before.length || held[i][j + 1] >= held[i + 1][j])) {
      changed.add(j++);
      gained = true;
    } else {
      i++;
      lost = true;
    }
  }
  settle();
  return (changed: changed, removed: removed);
}
