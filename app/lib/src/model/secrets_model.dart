import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart';
import 'section_model.dart';

/// What one row of Secrets is (F7 decision 7).
enum SecretRowKind {
  /// The backend that holds the secrets and whether it answers.
  status,

  /// One stored reference.
  secret,

  /// A reference a person is about to write.
  newSecret,
}

/// A failure the person made, in words: an empty reference, or an empty value.
@immutable
class SecretValueError implements Exception {
  const SecretValueError(this.message);

  final String message;

  @override
  String toString() => message;
}

/// One row of Secrets: the backend, a reference, or a reference being created.
///
/// A row never holds a value for longer than the save that writes it: the
/// bridge has no route that answers one back, so nothing here could show one
/// even if it wanted to.
@immutable
class SecretRow {
  const SecretRow({
    required this.kind,
    required this.ref,
    required this.name,
    required this.description,
    required this.value,
    this.usedBy = const [],
  });

  final SecretRowKind kind;

  /// The reference, as `vault:<path>`; empty for one being created.
  final String ref;

  final String name;
  final String description;

  /// What the row says now, or what was typed into it.
  final String value;

  /// The credentials that name this reference, by id.
  final List<String> usedBy;

  SecretRow withRef(String ref) => SecretRow(
    kind: kind,
    ref: ref,
    name: ref,
    description: description,
    value: value,
    usedBy: usedBy,
  );

  SecretRow withValue(String value) => SecretRow(
    kind: kind,
    ref: ref,
    name: name,
    description: description,
    value: value,
    usedBy: usedBy,
  );
}

/// Settings' Secrets section (F7 decision 7): every reference the backend
/// holds, where each is used, and a value that can be written and never read
/// back.
class SecretsModel extends SectionModel<SecretRow> {
  SecretsModel(this._client);

  /// A model already holding its rows, for a test or the gallery.
  SecretsModel.fixture({
    SecretsStatus? status,
    List<String> refs = const [],
    List<Credential> credentials = const [],
    List<NotifyWebhook> webhooks = const [],
  }) : _client = null {
    _status = status ?? const SecretsStatus(backend: 'local', healthy: true);
    _refs = refs;
    _credentials = credentials;
    _webhooks = webhooks;
    replaceItems(_rows());
  }

  final BridgeClient? _client;

  SecretsStatus? _status;
  List<String> _refs = const [];
  List<Credential> _credentials = const [];

  /// The notification destinations, for what a secret is used by. The bridge
  /// posts to a destination with a signing secret's value, so a webhook that
  /// names a reference is one that stops signing when it is deleted.
  List<NotifyWebhook> _webhooks = const [];

  /// The references a value was written for in this window: no route says a
  /// stored value exists, so this is the only thing the row can report.
  final _written = <String>{};

  @override
  Future<List<SecretRow>> fetch() async {
    final client = _client;
    if (client == null) return _rows();
    _status = await client.secretsStatus();
    _refs = await client.secrets();
    _credentials = await client.credentials();
    try {
      _webhooks = (await client.notifications()).webhooks;
    } on BridgeFailure {
      // A notifications read the bridge refused leaves the credentials as the
      // only users this screen can name. It never hides the secrets
      // themselves. A read that fails to decode is not that: it is a build
      // and contract that disagree, and it surfaces as the section's error.
      _webhooks = const [];
    }
    return _rows();
  }

  /// Whether the backend that holds the values refuses a write and a delete.
  ///
  /// The environment backend names itself `env` and answers both a put and a
  /// delete with `ErrSecretsReadOnly` (`web/bridge/secrets.go`), so nothing it
  /// holds can be written or deleted from here. The status route reports that
  /// name (`web/bridge/secrets_http.go`), which is the whole of what the
  /// Studio needs to know.
  bool get readOnly => _status?.backend == 'env';

  /// The Studio's wording of that backend's rule, for a detail that cannot
  /// offer a write or a delete. It stands in for the refusal a person would
  /// otherwise meet by attempting an action that cannot succeed:
  /// `ErrSecretsReadOnly`, `bridge: secrets backend is read-only; configure a
  /// secrets backend (--secrets local|openbao)` (`web/bridge/secrets.go`).
  static const readOnlyNote =
      'This backend is read-only: configure a secrets backend '
      '(--secrets local|openbao) to write or delete a value.';

  @override
  Object keyOf(SecretRow item) => '${item.kind.name}/${item.ref}';

  @override
  bool isNew(SecretRow item) => item.kind == SecretRowKind.newSecret;

  /// What naming [row]'s reference stops working: the credentials that sign in
  /// with it, and the notification destinations it signs for. A deletion's
  /// confirmation lists these, so the loss is the person's to weigh.
  List<String> usersOf(SecretRow row) {
    final ref = row.ref.trim();
    if (ref.isEmpty) return const [];
    return [
      for (final credential in _credentials)
        if (_names(credential.ref, ref)) 'credential ${credential.id}',
      for (final webhook in _webhooks)
        if (webhook.secretRef != null && _names(webhook.secretRef!, ref))
          'the webhook to ${webhook.url}',
    ];
  }

  /// Re-reads the two sources [usersOf] names — credentials and notification
  /// destinations — before a delete asks what breaks.
  ///
  /// The settings models read once at construction, so a destination saved in
  /// Notifications earlier in this same session would otherwise be missing
  /// from the loss words (decision 6), and one deleted there would still be
  /// named. Only those two sources are refreshed; the references and their
  /// written state stay as they were. A refused read keeps what the screen
  /// already had, so the action is never hidden by a backend that will not
  /// answer.
  Future<void> refreshUsers() async {
    final client = _client;
    if (client == null) return;
    try {
      _credentials = await client.credentials();
    } on BridgeFailure {
      // Keep the credentials this screen already had.
    }
    try {
      _webhooks = (await client.notifications()).webhooks;
    } on BridgeFailure {
      // Keep what this screen already had: a refusal never makes the loss
      // words claim more than they know.
    }
    replaceItems(_rows());
  }

  /// Deletes [row]'s value at the bridge and drops the row.
  Future<void> remove(SecretRow row) async {
    final ref = row.ref.trim();
    if (ref.isEmpty) return;
    final client = _client;
    if (client != null) await client.deleteSecret(ref);
    _refs = [
      for (final held in _refs)
        if (held != ref) held,
    ];
    _written.remove(ref);
    // `removed` drops the row by key and clears the open edit; the rows are
    // otherwise what they were.
    removed(row);
  }

  /// Writes the value the person typed to the row's reference, and answers
  /// the row it makes. The value is not kept: what a row reports afterwards is
  /// that one was written.
  @override
  Future<SecretRow> persist(SecretRow item) async {
    if (item.kind == SecretRowKind.status) return item;
    final ref = item.ref.trim();
    if (ref.isEmpty) {
      throw const SecretValueError(
        'A secret needs a reference, as vault:<path>',
      );
    }
    if (item.value.isEmpty) {
      throw const SecretValueError('A secret needs a value');
    }
    final client = _client;
    if (client != null) await client.putSecret(ref, item.value);
    _written.add(ref);
    if (!_refs.contains(ref)) _refs = [..._refs, ref]..sort();
    replaceItems(_rows());
    return _rows().firstWhere((row) => row.ref == ref);
  }

  /// The reference a person starts a new secret with.
  static SecretRow blank() => const SecretRow(
    kind: SecretRowKind.newSecret,
    ref: '',
    name: '',
    description: 'A new reference and the value it holds',
    value: '',
  );

  /// Whether [held] names the reference [ref]: a credential may write it with
  /// or without the `vault:` prefix the row shows.
  static bool _names(String? held, String ref) =>
      held == ref || held == 'vault:$ref';

  /// Where [ref] is used: the credentials that name it.
  List<String> _usesOf(String ref) => [
    for (final credential in _credentials)
      if (_names(credential.ref, ref)) credential.id,
  ];

  /// What a reference's row says about where it is used.
  String _useWords(String ref) {
    final uses = _usesOf(ref);
    return uses.isEmpty
        ? 'No credential names it'
        : 'Used by credential ${uses.join(', ')}';
  }

  List<SecretRow> _rows() {
    final status = _status;
    return [
      if (status != null)
        SecretRow(
          kind: SecretRowKind.status,
          ref: '',
          name: 'Secrets backend',
          description: 'Where the values are kept',
          value: status.healthy
              ? '${status.backend} · answering'
              : '${status.backend} · not answering',
        ),
      for (final ref in _refs)
        SecretRow(
          kind: SecretRowKind.secret,
          ref: ref,
          name: ref,
          description: _useWords(ref),
          value: _written.contains(ref) ? 'Written' : 'Value not readable',
          usedBy: _usesOf(ref),
        ),
    ];
  }
}
