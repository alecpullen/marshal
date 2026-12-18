import 'package:flutter/foundation.dart';

import 'place.dart';

/// What one Marshal reference names (supervisor design D3): a host, a project,
/// a work item, a submission, a pull request, a check or a worker/session.
///
/// A kind is part of the typed identity: the same id in another kind names
/// something else, and so does the same id on another host or project.
enum MarshalReferenceKind {
  host,
  project,
  item,
  submission,
  pullRequest,
  check,
  workerSession,
}

/// What a reference calls itself, in the product's nouns (design-system.md §8).
String marshalReferenceKindWords(MarshalReferenceKind kind) => switch (kind) {
  MarshalReferenceKind.host => 'host',
  MarshalReferenceKind.project => 'project',
  MarshalReferenceKind.item => 'item',
  MarshalReferenceKind.submission => 'submission',
  MarshalReferenceKind.pullRequest => 'pull request',
  MarshalReferenceKind.check => 'check',
  MarshalReferenceKind.workerSession => 'worker/session',
};

/// One typed, immutable reference attached to a Marshal conversation
/// (supervisor design D3): what kind of thing it is, the daemon instance that
/// owns it, its project, its canonical resource id, a display name and — when
/// one exists — the verified Studio link that opens its source.
///
/// It is context, never consent: attaching one sends nothing, grants nothing
/// and expands no task's scope. The typed [key] is what deduplicates two
/// references and what keeps the same id on two hosts or projects apart.
@immutable
class MarshalReference {
  const MarshalReference({
    required this.kind,
    this.host = '',
    this.projectId = '',
    required this.resourceId,
    this.name = '',
    this.source,
  });

  final MarshalReferenceKind kind;

  /// The owning daemon instance (its instance identity). Empty is the daemon
  /// serving the conversation.
  final String host;

  /// The canonical project id the resource belongs to. Empty only for a host
  /// reference; every other kind names its project.
  final String projectId;

  /// The canonical resource id: an item id, a submission id, a pull request's
  /// record id, a check name or a worker/session id.
  final String resourceId;

  /// Display text the daemon or the floor wrote, plain and never markup.
  final String name;

  /// The verified Studio link that opens the resource, when one exists. It is a
  /// [Place] built from a destination the daemon named — never a guessed URL,
  /// and never rendered into the plain-text reference block.
  final Place? source;

  /// What a chip, a row and the block call the kind.
  String get kindWords => marshalReferenceKindWords(kind);

  /// Whether the reference carries the stable identifiers it needs to be
  /// attached and sent. A malformed id is refused rather than made up.
  bool get isValid {
    if (!_validId(host, required: false)) return false;
    if (!_validId(projectId, required: kind != MarshalReferenceKind.host)) {
      return false;
    }
    if (kind == MarshalReferenceKind.host) {
      if (!_validId(resourceId, required: false)) return false;
      if (host.trim().isEmpty && resourceId.trim().isEmpty) return false;
      return projectId.isEmpty;
    }
    return _validId(resourceId, required: true);
  }

  /// The typed identity: the kind, the owning instance, the project and the
  /// canonical resource id, each escaped so no two tuples share one key.
  String get key => [
    kind.name,
    Uri.encodeComponent(host),
    Uri.encodeComponent(projectId),
    Uri.encodeComponent(resourceId),
  ].join('|');

  /// What a chip shows: the display name, or the canonical id when the
  /// daemon wrote none — and for a host reference its host, whose identity
  /// is not repeated as a resource id. Newlines and credentials are never
  /// drawn.
  String get label {
    final shown = safeMarshalReferenceName(name);
    if (shown.isNotEmpty) return shown;
    final id = resourceId.trim();
    if (id.isNotEmpty) return id;
    return kind == MarshalReferenceKind.host ? host.trim() : '';
  }

  /// What a chip's tooltip or a row's description says: the kind, the owner
  /// and the project, so two equal titles on two hosts remain distinct.
  String get description {
    final owner = host.trim().isEmpty ? 'this host' : host.trim();
    final project = projectId.trim();
    return project.isEmpty
        ? '$kindWords on $owner'
        : '$kindWords on $owner in $project';
  }

  /// This reference as one bounded line of the plain-text reference block:
  /// the stable identifiers are always present; the display name is escaped
  /// and bounded, so a newline or a secret cannot become a new instruction.
  String get blockLine {
    final ids = <String>[
      if (host.trim().isNotEmpty) 'host=${_quote(host.trim())}',
      if (projectId.trim().isNotEmpty) 'project=${_quote(projectId.trim())}',
      if (resourceId.trim().isNotEmpty) 'id=${_quote(resourceId.trim())}',
    ];
    final shown = safeMarshalReferenceName(name);
    final label = shown.isEmpty ? '' : ' "$shown"';
    return '- $kindWords$label [${ids.join(' ')}]';
  }

  @override
  bool operator ==(Object other) =>
      other is MarshalReference && other.key == key;

  @override
  int get hashCode => key.hashCode;

  @override
  String toString() => 'MarshalReference(${kind.name}, $resourceId)';

  /// Whether one id is usable as a stable identifier: present when [required],
  /// and never holding a control character, a line break, a link or a
  /// credential shape. An id is carried into the plain-text block, so a
  /// hidden URL or a secret in it is refused rather than repeated.
  static bool _validId(String value, {required bool required}) {
    final trimmed = value.trim();
    if (trimmed.isEmpty) return !required;
    if (trimmed.length > idLimit) return false;
    for (final rune in trimmed.runes) {
      if (rune < 0x20 || rune == 0x7F) return false;
    }
    if (_linkShape.hasMatch(trimmed)) return false;
    if (_secretValueShape.hasMatch(trimmed)) return false;
    return true;
  }

  static String _quote(String value) => value.contains(RegExp(r'\s'))
      ? '"${value.replaceAll('\\', r'\\').replaceAll('"', r'\"')}"'
      : value;

  /// The longest stable identifier the block keeps: a daemon only ever mints
  /// short ids, and a client that sends a longer one is refused.
  static const int idLimit = 160;

  /// The longest display name one block line carries.
  static const int nameLimit = 60;
}

/// A hidden link or a credential shape: it is omitted from a display name and
/// refused in an identifier the block carries.
final RegExp _linkShape = RegExp(
  r'\b[a-z][a-z0-9+.-]*://\S+',
  caseSensitive: false,
);

/// A credential-shaped word, with or without a value, in a display name.
final RegExp _secretShape = RegExp(
  r'\b(?:token|secret|password|passwd|bearer|authorization|api[_-]?key)\s*[:=]?\s*\S*',
  caseSensitive: false,
);

/// A credential with an explicit value in an identifier: refused rather than
/// repeated into a block line. A sanitized placeholder such as
/// `[secret omitted]` carries no `:` or `=` and stays usable.
final RegExp _secretValueShape = RegExp(
  r'\b(?:token|secret|password|passwd|bearer|authorization|api[_-]?key)\s*[:=]\s*\S+',
  caseSensitive: false,
);

/// A display name made safe for one line of plain text: line breaks are
/// escaped rather than started over, control characters are dropped, hidden
/// links and credentials are omitted and the text is bounded.
String safeMarshalReferenceName(
  String value, {
  int limit = MarshalReference.nameLimit,
}) {
  var text = value
      .replaceAll('\\', r'\\')
      .replaceAll('\r\n', r'\n')
      .replaceAll('\n', r'\n')
      .replaceAll('\r', r'\r')
      .replaceAll('\t', r'\t');
  text = text.replaceAll(RegExp(r'[\x00-\x1F\x7F]'), ' ');
  // A hidden link or a credential in a title is never repeated into a prompt.
  text = text.replaceAll(_linkShape, '[link omitted]');
  text = text.replaceAll(_secretShape, '[secret omitted]');
  text = text.replaceAll(RegExp(r'\s+'), ' ').trim();
  if (text.length <= limit) return text;
  return '${text.substring(0, limit - 1)}…';
}

/// The most references one block carries.
const int marshalReferenceLimit = 8;

/// The most characters one whole block carries: a reference past this budget
/// is omitted, so a conversation with many references still sends a bounded
/// block. A send further bounds the title to the daemon's own title limit.
const int marshalReferenceBlockLimit = 400;

/// The bounded plain-text reference block appended to an outgoing message
/// (supervisor design D3).
///
/// References are deduplicated by typed identity and filtered by [isValid];
/// each line keeps the kind and stable identifiers, never raw logs, hidden
/// links, credentials or tool instructions. The block is deterministic — the
/// same references give the same bytes on a retry — and bounded by count and
/// by characters. It is the one function a preview and a send both call, so
/// what a person previews is exactly what is sent.
String marshalReferenceBlock(
  Iterable<MarshalReference> references, {
  int maxReferences = marshalReferenceLimit,
  int maxChars = marshalReferenceBlockLimit,
}) {
  final unique = <String, MarshalReference>{};
  for (final reference in references) {
    if (!reference.isValid) continue;
    unique.putIfAbsent(reference.key, () => reference);
  }
  if (unique.isEmpty || maxReferences <= 0 || maxChars <= 0) return '';
  const header = 'References:';
  final lines = <String>[];
  var used = header.length + 1;
  var omitted = 0;
  for (final reference in unique.values) {
    if (lines.length >= maxReferences) {
      omitted++;
      continue;
    }
    final line = reference.blockLine;
    final next = used + line.length + 1;
    if (next > maxChars) {
      omitted++;
      continue;
    }
    lines.add(line);
    used = next;
  }
  if (lines.isEmpty) return '';
  if (omitted > 0) {
    final tail =
        '- and $omitted more '
        '${omitted == 1 ? 'reference' : 'references'} (omitted)';
    if (used + tail.length + 1 <= maxChars) lines.add(tail);
  }
  return '$header\n${lines.join('\n')}';
}

/// The message [text] with [block] appended once, on its own lines.
///
/// The block is what a send carries; an empty block leaves the message byte
/// for byte as it was, so a send without references is unchanged.
String withMarshalReferenceBlock(String text, String block) {
  final trimmedBlock = block.trim();
  if (trimmedBlock.isEmpty) return text;
  return '${text.trimRight()}\n\n$trimmedBlock';
}
