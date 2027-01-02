import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'fleet_store.dart' show describeFailure;
import 'provider_usage_model.dart';
import 'section_model.dart';
import 'subscription_sign_in_model.dart';

// The create-only profile the setup sheet builds is the contract's own type,
// and a screen reads it from here rather than reaching into client/ (which ui/
// never does — test/boundary_test.dart).
export '../client/contract.g.dart'
    show ProviderCreate, UsageBalance, UsageWindow;

/// What a forge credential lets Marshal do, worked out from its kind
/// (F7 decision 7). An ssh credential pushes; it cannot open a pull request or
/// read checks, because nothing turns a key into an API token.
@immutable
class ForgePermits {
  const ForgePermits({
    required this.canPush,
    required this.canOpenPullRequests,
    required this.canReadChecks,
  });

  final bool canPush;
  final bool canOpenPullRequests;
  final bool canReadChecks;

  /// What it permits in one line, for the row.
  String get summary => switch ((canPush, canOpenPullRequests, canReadChecks)) {
    (true, true, true) => 'Push, pull requests and checks',
    (true, false, false) =>
      'Push only — cannot open pull requests or read checks',
    (false, false, false) => 'Read only',
    _ => 'Partly permitted',
  };

  /// The same, one permission to a line, for the detail.
  List<String> get lines => [
    canPush ? 'Can push to the repository' : 'Cannot push',
    canOpenPullRequests
        ? 'Can open and comment on pull requests'
        : 'Cannot open pull requests',
    canReadChecks ? 'Can read checks' : 'Cannot read checks',
  ];
}

/// What [kind] of credential permits.
ForgePermits permitsFor(String kind) => switch (kind) {
  // A token is both an API key and a git credential.
  'pat' || 'vault' => const ForgePermits(
    canPush: true,
    canOpenPullRequests: true,
    canReadChecks: true,
  ),
  // An ssh key pushes and nothing more: the forge's API wants a token.
  'ssh' => const ForgePermits(
    canPush: true,
    canOpenPullRequests: false,
    canReadChecks: false,
  ),
  _ => const ForgePermits(
    canPush: false,
    canOpenPullRequests: false,
    canReadChecks: false,
  ),
};

/// The ids the bridge accepts for a credential: a letter or digit, then up to
/// 63 more letters, digits, `.`, `_` or `-` (`idPattern`, web/bridge/repos_http.go).
final _credentialIDPattern = RegExp(r'^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$');

/// The credential id a form suggests for the repository [repoID]: its id with
/// `-token` after it, made into one the bridge accepts.
///
/// A repository registered by its local path has an id like
/// `/home/me/projects/app`. Used as it is, that id put a `//` in the secret's
/// path, which read as a sign-out in a browser. Each run of other characters
/// becomes one `-`, leading and trailing ones are dropped, and the result is
/// kept to 64 characters.
String credentialIDFor(String repoID) {
  const suffix = '-token';
  var base = repoID
      .replaceAll(RegExp(r'[^A-Za-z0-9._-]+'), '-')
      .replaceAll(RegExp(r'^[^A-Za-z0-9]+'), '')
      .replaceAll(RegExp(r'-+$'), '');
  if (base.isEmpty) return 'repository$suffix';
  if (base.length > 64 - suffix.length) {
    base = base.substring(0, 64 - suffix.length).replaceAll(RegExp(r'-+$'), '');
  }
  return '$base$suffix';
}

/// Why the bridge would refuse [id] as a credential id, or null when it would
/// not.
String? credentialIDProblem(String id) => _credentialIDPattern.hasMatch(id)
    ? null
    : 'A credential id is 1 to 64 letters, digits, ".", "_" or "-", and starts '
          'with a letter or a digit.';

/// A create the host refused because a provider already has that name: the
/// existing endpoint and credentials are untouched, and the detail is where
/// they are verified.
class ProviderNameTaken implements Exception {
  const ProviderNameTaken(this.name);

  final String name;

  @override
  String toString() => 'A provider named $name already exists';
}

/// A value this Studio refuses before sending anything: its words are the
/// whole message.
class ConnectionInputError implements Exception {
  const ConnectionInputError(this.message);

  final String message;

  @override
  String toString() => message;
}

/// How a new forge credential holds its secret, as a person chooses it. The
/// bridge's own kinds are `vault`, `pat` and `ssh`; these say what each one
/// asks of the person.
enum CredentialSource {
  /// A token pasted here and kept in the bridge's secrets (`vault`).
  pastedToken,

  /// A token the daemon reads from an environment variable (`pat`).
  environmentVariable,

  /// A private key file on the daemon's machine (`ssh`).
  sshKey,
}

/// A stored credential a forge can be pointed at.
@immutable
class CredentialChoice {
  const CredentialChoice({
    required this.id,
    required this.kind,
    required this.isSet,
  });

  final String id;
  final String kind;

  /// Whether the secret it names exists now.
  final bool isSet;
}

/// The protocols a provider speaks, as the bridge's config names them.
const providerTypes = <(String, String, String)>[
  (
    'openai_compatible',
    'OpenAI-compatible',
    'LM Studio, vLLM, OpenRouter, OpenAI',
  ),
  ('anthropic', 'Anthropic', 'The Messages API'),
  ('ollama', 'Ollama', 'Ollama\'s own endpoints'),
];

/// One entry of the agent's provider catalog, as Connections offers it: what
/// the form is filled from. The model layer owns it so a screen imports no
/// wire type (`ui/` never imports `client/`).
@immutable
class ProviderTemplateChoice {
  const ProviderTemplateChoice({
    required this.id,
    required this.label,
    this.type = '',
    this.baseURL = '',
    this.local = false,
    this.toolCalling = false,
    this.auth = '',
    this.subscription = false,
    this.keyEnv = '',
    this.keyHint = '',
    this.models = const [],
  });

  /// Reads one wire entry.
  factory ProviderTemplateChoice.of(ProviderTemplate template) =>
      ProviderTemplateChoice(
        id: template.id,
        label: template.label,
        type: template.type,
        baseURL: (template.baseURL ?? '').trim(),
        local: template.local ?? false,
        // The wire omits `toolCalling` when it is false, so an absent field is
        // "this provider has no native tool calling", never "unset": the local
        // servers the catalog ships without the field stay on the envelope,
        // exactly as the TUI's connect flow reads them.
        toolCalling: template.toolCalling ?? false,
        auth: template.auth ?? '',
        subscription: (template.auth ?? '') == 'oauth',
        keyEnv: (template.keyEnv ?? '').trim(),
        keyHint: (template.keyHint ?? '').trim(),
        models: template.models ?? const [],
      );

  /// The template's id, which is also the provider name it suggests.
  final String id;
  final String label;
  final String type;
  final String baseURL;

  /// Whether this is a server on this machine, listed first.
  final bool local;
  final bool toolCalling;

  /// `oauth`, or empty for an API key.
  final String auth;
  final String keyEnv;
  final String keyHint;
  final List<String> models;

  /// Whether this one signs in with a subscription's code instead of a key.
  /// False on a host whose build cannot run a subscription sign-in yet.
  final bool subscription;

  /// The same template with the subscription made available or not, for a
  /// host that has no sign-in route.
  ProviderTemplateChoice offeringSubscription(bool offered) =>
      ProviderTemplateChoice(
        id: id,
        label: label,
        type: type,
        baseURL: baseURL,
        local: local,
        toolCalling: toolCalling,
        auth: auth,
        subscription: offered && auth == 'oauth',
        keyEnv: keyEnv,
        keyHint: keyHint,
        models: models,
      );
}

/// One row of Connections: a forge, or a model provider.
enum ConnectionKind { forge, provider }

/// A forge or a provider, as the section draws it: what it is, what it
/// permits, and what it answered when it was last asked.
@immutable
class Connection {
  const Connection({
    required this.kind,
    required this.id,
    required this.name,
    required this.description,
    required this.value,
    this.facts = const [],
    this.permits,
    this.credentialID,
    this.needsAttention = false,
    this.windows = const [],
    this.balances = const [],
    this.usageAge,
    this.usageError,
    this.signIn,
  });

  /// The plan windows this provider reported, when it is a model provider with
  /// a usage reader (usage UI design §2.6). Empty draws no meter.
  final List<UsageWindow> windows;

  /// The plan balances this provider reported.
  final List<UsageBalance> balances;

  /// How old this provider's reading is, in words: "4m". Null when it is not
  /// yet a minute old, or there is no reading.
  final String? usageAge;

  /// The sentence this provider's last poll failed with, when it did.
  final String? usageError;

  /// Where a subscription provider's sign-in stands, or null when it is not a
  /// subscription or the host could not say.
  final ProviderSignIn? signIn;

  final ConnectionKind kind;

  /// The repo's id, or the provider's name: what a probe is asked about.
  final String id;

  final String name;
  final String description;

  /// What it says now: what the credential permits, or the provider's health.
  final String value;

  /// The detail's named facts.
  final List<(String, String)> facts;

  /// What a forge's credential permits; null for a provider.
  final ForgePermits? permits;

  /// The stored credential a forge is reached with; null for a provider, and
  /// for a forge with none.
  final String? credentialID;

  /// Something here stops it working: a forge with no credential or one whose
  /// secret is missing, a provider whose last probe failed.
  final bool needsAttention;

  bool get isProvider => kind == ConnectionKind.provider;
}

/// One operation in a repository's factory capability report, as the section
/// draws it: what the forge can do, and why not when it cannot.
@immutable
class ForgeOperation {
  const ForgeOperation({
    required this.name,
    required this.supported,
    required this.required,
    this.reason = '',
  });

  final String name;
  final bool supported;

  /// Whether the factory lifecycle cannot run without this operation.
  final bool required;

  /// Why an unsupported operation is absent, in the forge's own words.
  final String reason;
}

/// A repository's factory capability report (design F1, decision 2): the
/// operations present, the reason a required one is missing, and the probed
/// product and version when the forge reports them.
@immutable
class ForgeCapabilityReport {
  const ForgeCapabilityReport({
    required this.forge,
    this.operations = const [],
    this.product = '',
    this.version = '',
    this.error = '',
  });

  factory ForgeCapabilityReport.of(ForgeCapabilities answer) =>
      ForgeCapabilityReport(
        forge: answer.forge,
        product: answer.product ?? '',
        version: answer.version ?? '',
        error: answer.error ?? '',
        operations: [
          for (final operation in answer.operations)
            ForgeOperation(
              name: operation.operation,
              supported: operation.supported,
              required: operation.required,
              reason: operation.reason ?? '',
            ),
        ],
      );

  /// The forge kind the repository declared.
  final String forge;

  final List<ForgeOperation> operations;
  final String product;
  final String version;

  /// Why the forge could not be asked, or '' when it answered.
  final String error;

  /// Whether the forge answered at all.
  bool get asked => error.isEmpty;

  /// The `product version` the instance reported, or '' when it reported none.
  /// The probe that fills this arrives with the Forgejo plan (F7).
  String get instanceWords {
    final parts = [product, version].where((part) => part.isNotEmpty).toList();
    return parts.join(' ');
  }

  int get presentCount => operations.where((one) => one.supported).length;

  /// The required operations the forge does not perform: what stops the
  /// factory running on this repository.
  List<ForgeOperation> get missingRequired => [
    for (final one in operations)
      if (one.required && !one.supported) one,
  ];

  /// What the row says in one line.
  String get summary {
    if (!asked) return 'The forge could not be asked';
    if (operations.isEmpty) return 'No capability was reported';
    final total = operations.length;
    final head = '$presentCount of $total operations';
    final missing = missingRequired;
    if (missing.isEmpty) return head;
    return '$head · missing ${missing.map((one) => one.name).join(', ')}';
  }
}

/// What a probe answered, as the section draws it: the models and their
/// windows, or what went wrong. The section reads this rather than a wire
/// type, because `ui/` reads `model/` and never `client/`.
@immutable
class ProbeAnswer {
  const ProbeAnswer({required this.models, this.error});

  final List<(String, int?)> models;
  final String? error;

  bool get failed => error != null && error!.isNotEmpty;

  int get count => models.length;
}

/// Settings' Connections section (F7 decision 7): the forges Marshal pushes
/// to and what each credential permits, and the model providers with their
/// health and a probe.
class ConnectionsModel extends SectionModel<Connection> {
  ConnectionsModel(this._client, {this.host = '', ProviderUsageModel? usage})
    // ignore: prefer_initializing_formals
    : _usage = usage {
    _usage?.addListener(_usageChanged);
  }

  /// The host this model is bound to: its client is that host's, so every write
  /// and probe reaches that host alone. Empty for a model built without one.
  final String host;

  /// The plan-usage readings the provider rows draw (usage UI design §2.6).
  final ProviderUsageModel? _usage;

  /// A model already holding [connections], for a test or the gallery.
  ConnectionsModel.fixture({
    this.host = '',
    List<Repo> repos = const [],
    List<Credential> credentials = const [],
    ModelsConfig? models,
    Map<String, ProbeResult> probes = const {},
    Map<String, ForgeCapabilityReport> capabilities = const {},
    Map<String, ProviderSignIn> signIns = const {},
    List<ProviderTemplateChoice> templates = const [],
    bool subscriptionsSupported = true,
    ProviderUsageModel? usage,
  }) : _client = null,
       // ignore: prefer_initializing_formals
       _usage = usage {
    _repos = repos;
    _credentials = {for (final one in credentials) one.id: one};
    _config = models;
    _probes.addAll(probes);
    _capabilities.addAll(capabilities);
    _signIns.addAll(signIns);
    _templates = [
      for (final template in templates)
        template.offeringSubscription(subscriptionsSupported),
    ];
    _subscriptionsSupported = subscriptionsSupported;
    _read = true;
    replaceItems(_connections());
  }

  void _usageChanged() {
    if (isDisposed) return;
    if (!_read) return;
    replaceItems(_connections());
  }

  /// What a reset time and a reading's age are measured against: the usage
  /// model's clock when one is wired, so a test pins both.
  DateTime get now => _usage?.now ?? DateTime.now();

  @override
  void dispose() {
    _usage?.removeListener(_usageChanged);
    super.dispose();
  }

  final BridgeClient? _client;

  List<Repo> _repos = const [];
  Map<String, Credential> _credentials = const {};
  ModelsConfig? _config;
  List<ProviderTemplateChoice> _templates = const [];
  final _probes = <String, ProbeResult>{};
  final _capabilities = <String, ForgeCapabilityReport>{};
  final _capabilityLoading = <String>{};
  final _capabilityErrors = <String, String>{};
  final _signIns = <String, ProviderSignIn>{};
  var _subscriptionsSupported = true;

  /// Whether a whole read has landed, so the rows may be rebuilt from what is
  /// held. A fixture has one from the start.
  bool _read = false;

  /// Where the subscription provider [name]'s sign-in stands, or null when
  /// the host did not say.
  ProviderSignIn? signInOf(String name) => _signIns[name];

  /// Whether this host's build runs a subscription sign-in at all. False on a
  /// daemon too old to hold the sign-in route, which leaves it out of the
  /// provider list.
  bool get subscriptionsSupported => _subscriptionsSupported;

  /// A sign-in model for [name] on this host, bound to this model's client.
  SubscriptionSignInModel signInFor(String name, {DateTime Function()? now}) =>
      SubscriptionSignInModel(_client, name: name, now: now);

  /// What [id]'s forge answered about the factory, or null before it was
  /// asked. A report that could not be obtained is not here: [capabilityError]
  /// says why instead.
  ForgeCapabilityReport? capabilitiesOf(String id) => _capabilities[id];

  /// True while [id]'s capability report is being read.
  bool capabilitiesLoading(String id) => _capabilityLoading.contains(id);

  /// Why [id]'s capability report could not be read, or null.
  String? capabilityError(String id) => _capabilityErrors[id];

  /// Asks [id]'s forge what it can do for the factory, and keeps the answer.
  /// A forge that answers with its own refusal is a report, not an error:
  /// [ForgeCapabilityReport.error] carries its words.
  Future<void> loadCapabilities(String id) async {
    final client = _client;
    if (client == null) return;
    _capabilityLoading.add(id);
    _capabilityErrors.remove(id);
    replaceItems(_connections());
    try {
      _capabilities[id] = ForgeCapabilityReport.of(
        await client.forgeCapabilities(id),
      );
    } catch (error) {
      _capabilityErrors[id] = describeFailure(error);
    } finally {
      _capabilityLoading.remove(id);
      replaceItems(_connections());
    }
  }

  /// The agent's provider catalog, read with the first load: the local
  /// servers first, then the hosted ones. Empty when the read failed or the
  /// agent is too old to hold the method, which leaves the form as it was —
  /// a blank set of fields.
  List<ProviderTemplateChoice> get templates => List.unmodifiable(_templates);

  /// What [id] answered when it was last probed, or null before it was.
  ProbeAnswer? probeOf(String id) {
    final probe = _probes[id];
    if (probe == null) return null;
    return ProbeAnswer(
      models: [
        for (final model in probe.models) (model.id, model.contextWindow),
      ],
      error: probe.error,
    );
  }

  /// True while a probe is in flight, so the button says so.
  bool probing = false;

  @override
  Future<List<Connection>> fetch() async {
    final client = _client;
    if (client == null) {
      _read = true;
      return _connections();
    }
    final repos = await client.repos();
    final credentials = await client.credentials();
    final config = await client.models();
    // The catalog is read with each refresh: it is built into the agent, so it
    // costs one small call, and a host that was restarted with a newer build
    // offers what that build ships. A failed read leaves the list empty, which
    // the form reads as "offer the blank fields", exactly as an older bridge
    // did.
    var templates = const <ProviderTemplateChoice>[];
    try {
      final wire = await client.providerTemplates();
      templates = [
        for (final template in wire) ProviderTemplateChoice.of(template),
      ];
    } catch (_) {
      templates = const [];
    }
    // Each oauth provider's sign-in is read with the rest of the section; one
    // failure leaves that provider without a sign-in answer and the others
    // untouched. An agent too old for the route answers 501, and the
    // subscription is then left out of the provider list.
    final signIns = <String, ProviderSignIn>{};
    var subscriptionsSupported = true;
    var probed = false;
    for (final entry in config.providers.entries) {
      if (entry.value.auth != 'oauth') continue;
      probed = true;
      try {
        signIns[entry.key] = await client.providerSignIn(entry.key);
      } catch (error) {
        if (_isUnsupportedSignIn(error)) subscriptionsSupported = false;
      }
    }
    final oauthTemplate = templates
        .where((template) => template.auth == 'oauth')
        .firstOrNull;
    if (!probed && oauthTemplate != null) {
      try {
        await client.providerSignIn(oauthTemplate.id);
      } catch (error) {
        if (_isUnsupportedSignIn(error)) subscriptionsSupported = false;
      }
    }
    // Every answer has landed: assign them together so a row rebuild never
    // draws half a read.
    _repos = repos;
    _credentials = {for (final one in credentials) one.id: one};
    _config = config;
    _signIns
      ..clear()
      ..addAll(signIns);
    _subscriptionsSupported = subscriptionsSupported;
    _templates = [
      for (final template in templates)
        template.offeringSubscription(subscriptionsSupported),
    ];
    _read = true;
    return _connections();
  }

  /// Whether [error] is an older host's answer to the sign-in route.
  static bool _isUnsupportedSignIn(Object error) {
    if (error is! BridgeFailure) return false;
    return error.status == 501 || error.code == 'unsupported';
  }

  @override
  Object keyOf(Connection item) => '${item.kind.name}/${item.id}';

  @override
  bool isNew(Connection item) => false;

  /// Connections are read here: the rows report what the bridge holds, and
  /// what a client writes for them — a repo, a credential, a provider — is
  /// the bridge's own config.
  @override
  Future<Connection> persist(Connection item) async => item;

  /// Every stored credential, for a forge to be pointed at.
  List<CredentialChoice> get credentialChoices => [
    for (final one in _credentials.values)
      CredentialChoice(id: one.id, kind: one.kind, isSet: one.set),
  ];

  /// Whether this model can write: one without a bridge is a fixture.
  bool get canWrite => _client != null;

  BridgeClient _bridge() =>
      _client ??
      (throw StateError('No bridge is connected, so nothing can be saved'));

  /// Reads what the bridge holds again after a write, so every row says what
  /// is true now.
  Future<void> _refresh() async => replaceItems(await fetch());

  /// Registers [url] under [id]. A refusal throws in the bridge's own words.
  Future<void> connectRepository({
    required String url,
    required String id,
    String forge = 'github',
    String? apiBase,
    String? credentialID,
    String? branch,
  }) async {
    await _bridge().registerRepo(
      Repo(
        id: id,
        url: url,
        ownerID: '',
        forge: forge,
        apiBase: apiBase,
        credRef: credentialID,
        branch: branch,
      ),
    );
    await _refresh();
    // The row says what the forge offers as soon as it exists (decision 2).
    await loadCapabilities(id);
    replaceItems(_connections());
  }

  /// Points [repoID] at [credentialID], or at none. The repo is registered
  /// again whole, so nothing else about it changes.
  ///
  /// The report on file was the previous credential's answer: a missing token
  /// is exactly what makes a forge unaskable, so the old one is dropped and
  /// the forge asked again. Otherwise a repository that was just given a
  /// token would keep saying it could not be asked (decision 2).
  Future<void> useCredential(String repoID, String? credentialID) async {
    final repo = _repos.firstWhere((one) => one.id == repoID);
    await _bridge().registerRepo(
      Repo(
        id: repo.id,
        url: repo.url,
        branch: repo.branch,
        credRef: credentialID,
        ownerID: repo.ownerID,
        forge: repo.forge,
        apiBase: repo.apiBase,
        watch: repo.watch,
        watchLabel: repo.watchLabel,
      ),
    );
    _forgetCapabilities(repoID);
    await _refresh();
    await loadCapabilities(repoID);
    replaceItems(_connections());
  }

  /// Forgets a repository. Its credential stays.
  Future<void> removeRepository(String id) async {
    await _bridge().removeRepo(id);
    _forgetCapabilities(id);
    await _refresh();
  }

  /// Drops what was known about [id]'s forge, so nothing answers for a
  /// repository that has changed or is gone.
  void _forgetCapabilities(String id) {
    _capabilities.remove(id);
    _capabilityErrors.remove(id);
    _capabilityLoading.remove(id);
  }

  /// Stores a credential named [id], and — for a pasted token — the token in
  /// the bridge's secrets. The token goes one way: nothing reads it back.
  ///
  /// [value] is the token, the environment variable's name or the key file's
  /// path, by [source]. When [repoID] is given the repository is pointed at
  /// the new credential in the same step.
  Future<void> addCredential({
    required String id,
    required CredentialSource source,
    required String value,
    String? user,
    String? repoID,
  }) async {
    // Checked before the token is stored: an id the bridge refuses would
    // otherwise leave a secret behind with no credential naming it.
    if (credentialIDProblem(id) case final problem?) {
      throw ConnectionInputError(problem);
    }
    final client = _bridge();
    final input = switch (source) {
      CredentialSource.pastedToken => CredentialInput(
        id: id,
        kind: 'vault',
        ref: 'vault:git/$id',
        user: user,
      ),
      CredentialSource.environmentVariable => CredentialInput(
        id: id,
        kind: 'pat',
        envVar: value,
        user: user,
      ),
      CredentialSource.sshKey => CredentialInput(
        id: id,
        kind: 'ssh',
        keyPath: value,
        user: user,
      ),
    };
    if (source == CredentialSource.pastedToken) {
      await client.putSecret('vault:git/$id', value);
    }
    await client.putCredential(input);
    _credentials = {
      ..._credentials,
      id: Credential(id: id, kind: input.kind, set: true),
    };
    if (repoID != null) {
      await useCredential(repoID, id);
    } else {
      await _refresh();
    }
  }

  /// Deletes a credential. The bridge refuses while a repository uses it.
  Future<void> removeCredential(String id) async {
    await _bridge().deleteCredential(id);
    await _refresh();
  }

  /// Adds or replaces the provider [name]. A key, when given, is stored with
  /// it and never read back.
  Future<void> saveProvider({
    required String name,
    required String type,
    required String baseURL,
    String? apiKeyEnv,
    bool toolCalling = true,
    String? key,
  }) async {
    final client = _bridge();
    await client.setProviders(
      ProvidersUpdate(
        providers: {
          name: ProviderWrite(
            type: type,
            baseURL: baseURL,
            apiKeyEnv: apiKeyEnv,
            toolCalling: toolCalling,
          ),
        },
      ),
    );
    if (key != null && key.isNotEmpty) await client.setProviderKey(name, key);
    await _refresh();
  }

  /// Adds the provider [request] — its profile, key and static request
  /// headers — in one write on this model's host, then reads the host again
  /// so the row says what it holds now.
  ///
  /// A name the host already holds throws [ProviderNameTaken]: the existing
  /// provider is untouched, and the caller links to its detail rather than
  /// retrying a write over it.
  ///
  /// A create that got no answer is reconciled against the host's own list
  /// rather than retried: the host, not the lost answer, says whether the
  /// profile landed, and a name it now holds is a [ProviderNameTaken] too.
  Future<ProviderCreated> createProvider(ProviderCreate request) async {
    final ProviderCreated created;
    try {
      created = await _bridge().createProvider(request);
    } on BridgeFailure catch (error) {
      if (error.code == 'provider_exists' || error.status == 409) {
        throw ProviderNameTaken(request.name);
      }
      // A failure that arrived as a refusal can still be an answer that was
      // lost on the way back (a gateway 5xx, a timeout, a proxy's page):
      // the host's own list says whether the profile landed.
      if (await _reconcileLostCreate(request.name)) {
        throw ProviderNameTaken(request.name);
      }
      rethrow;
    } catch (error) {
      if (await _reconcileLostCreate(request.name)) {
        throw ProviderNameTaken(request.name);
      }
      rethrow;
    }
    _probes.remove(request.name);
    await _refresh();
    return created;
  }

  /// Whether a create whose answer never arrived landed: the host's own list
  /// says so, not the failure that arrived. A list that cannot be read says
  /// nothing either way, so the create's own failure is what the person is
  /// shown.
  Future<bool> _reconcileLostCreate(String name) async {
    try {
      return await reconcileProvider(name);
    } catch (_) {
      return false;
    }
  }

  /// Reads the host's providers again and answers whether [name] exists now:
  /// the reconciliation a create whose answer was lost needs, since the host,
  /// not the lost response, says whether the profile landed.
  Future<bool> reconcileProvider(String name) async {
    await _refresh();
    return _config?.providers.containsKey(name) ?? false;
  }

  /// Stores a new key for [name]. It goes one way.
  Future<void> setProviderKey(String name, String key) async {
    await _bridge().setProviderKey(name, key);
    await _refresh();
  }

  /// Removes the provider [name] from the user's config. A subscription is
  /// signed out on this host first; a failure there stops the removal and is
  /// shown.
  Future<void> removeProvider(String name) async {
    final provider = _config?.providers[name];
    if (provider?.auth == 'oauth' &&
        (_subscriptionsSupported || _signIns.containsKey(name))) {
      await _bridge().endProviderSignIn(name);
      _signIns.remove(name);
    }
    await _bridge().setProviders(ProvidersUpdate(providers: {name: null}));
    _probes.remove(name);
    await _refresh();
  }

  /// Signs [name] out on this host, leaving the provider configured. The row
  /// then says it is signed out and needs attention.
  Future<void> signOutProvider(String name) async {
    final answer = await _bridge().endProviderSignIn(name);
    _signIns[name] = answer;
    replaceItems(_connections());
  }

  /// Makes [model] of [provider] the default slot, leaving the other three
  /// slots alone. It is the one step a person needs after a probe has shown
  /// them a model that runs: `provider/model`, written through the routing
  /// update every other slot write uses.
  Future<void> useAsDefault(String provider, String model) async {
    await _bridge().setRouting(RoutingUpdate(default_: '$provider/$model'));
    await _refresh();
  }

  /// The default slot's `provider/model` reference, or empty when none is
  /// set.
  String get defaultModel => (_config?.models.default_ ?? '').trim();

  /// Asks the provider [name] what models it answers with, for a provider the
  /// form has just saved and has no row object for yet, and keeps the answer
  /// in its row. A probe that fails is an answer too.
  Future<ProbeAnswer> probeProviderNamed(String name) async {
    final client = _client;
    if (client != null) {
      final result = await client.probeProvider(name);
      _probes[name] = result;
      replaceItems(_connections());
    }
    return probeOf(name) ??
        const ProbeAnswer(models: [], error: 'Nothing to probe');
  }

  /// Asks the provider what models it answers with and puts the answer in
  /// the row. A probe that fails is an answer too: it says what went wrong.
  Future<ProbeResult> probe(Connection connection) async {
    final client = _client;
    if (client == null) {
      return _probes[connection.id] ??
          const ProbeResult(models: [], error: 'Nothing to probe');
    }
    probing = true;
    notifyListeners();
    try {
      final result = await client.probeProvider(connection.id);
      _probes[connection.id] = result;
      replaceItems(_connections());
      return result;
    } finally {
      probing = false;
      notifyListeners();
    }
  }

  /// Whether the bridge already holds the secret [repoID]'s forge signs its
  /// deliveries with (F7's webhook setup, ported from the Svelte client).
  ///
  /// The answer is `true` or `false`, or `null` when the secrets backend
  /// cannot say — it may be switched off, and that is not an error the person
  /// made. It never throws for that case: the section says the state is
  /// unknown and Create secret reports why if issuing one fails.
  Future<bool?> webhookSecretSet(String repoID) async {
    final client = _client;
    if (client == null) return null;
    try {
      final refs = await client.secrets(prefix: 'hooks/');
      final wanted = 'hooks/$repoID';
      return refs.any((ref) {
        final bare = ref.startsWith('vault:') ? ref.substring(6) : ref;
        return bare == wanted;
      });
    } catch (_) {
      return null;
    }
  }

  /// Issues the secret [repoID]'s forge signs its deliveries with, and answers
  /// it the one time the bridge shows it. Without a secret the bridge polls
  /// for changes instead.
  Future<String> createWebhookSecret(String repoID) async {
    final client = _client;
    if (client == null) {
      throw StateError('No bridge is connected, so no secret can be issued');
    }
    return client.issueWebhookSecret(repoID);
  }

  /// What a provider's health says in one line: where its key comes from and
  /// what its last probe found.
  String _health(String name, ProviderView provider) {
    final key = switch (provider.keySource) {
      'config' => 'Key stored',
      'env' => 'Key from ${provider.apiKeyEnv ?? 'the environment'}',
      _ => 'No key',
    };
    final probe = _probes[name];
    if (probe == null) return '$key · not probed';
    final error = probe.error;
    if (error != null && error.isNotEmpty) return '$key · probe failed';
    final count = probe.models.length;
    return '$key · $count ${count == 1 ? 'model' : 'models'}';
  }

  /// What a repository's row says: what its credential permits, then what the
  /// forge offers the factory (decision 2). The credential is one short phrase
  /// here, because the report that follows it is the new answer and the row
  /// would otherwise truncate it; the detail states the permission in full.
  String _forgeValue(Repo repo, Credential? credential) {
    final permitted = switch (credential) {
      null => 'No credential — cannot push',
      Credential(set: false) => 'Credential secret missing',
      _ => _permitWord(permitsFor(credential.kind)),
    };
    if (_capabilityLoading.contains(repo.id)) {
      return '$permitted · asking the forge…';
    }
    if (_capabilities[repo.id] case final report?) {
      return '$permitted · ${report.summary}';
    }
    if (_capabilityErrors[repo.id] case final reason?) {
      return '$permitted · $reason';
    }
    return permitted;
  }

  /// A credential's permission in one short word for the row.
  static String _permitWord(ForgePermits permits) => switch ((
    permits.canPush,
    permits.canOpenPullRequests,
    permits.canReadChecks,
  )) {
    (true, true, true) => 'Ready',
    (true, false, false) => 'Push only',
    (false, false, false) => 'Read only',
    _ => 'Partly permitted',
  };

  /// The capability report's lines in the detail: the operations the forge
  /// performs, and — for one the factory needs and the forge lacks — why it is
  /// missing. What is optional and absent is left out: it changes nothing
  /// about whether the factory runs.
  List<(String, String)> _capabilityFacts(String repoID) {
    if (_capabilityLoading.contains(repoID)) {
      return [('Factory', 'Asking the forge what it can do…')];
    }
    if (_capabilityErrors[repoID] case final error?) {
      return [('Factory', error)];
    }
    final report = _capabilities[repoID];
    if (report == null) return const [];
    if (!report.asked) return [('Factory', report.error)];
    return [
      ('Factory', report.summary),
      if (report.instanceWords.isNotEmpty) ('Instance', report.instanceWords),
      for (final operation in report.operations)
        if (operation.supported) ('Can', operation.name),
      for (final operation in report.missingRequired)
        ('Cannot', '${operation.name} — ${operation.reason}'),
    ];
  }

  /// Every row: the forges first, then the providers.
  List<Connection> _connections() {
    final rows = <Connection>[];
    for (final repo in _repos) {
      final credential = repo.credRef == null
          ? null
          : _credentials[repo.credRef];
      final kind = credential?.kind ?? 'none';
      final permits = permitsFor(kind);
      final report = _capabilities[repo.id];
      final credentialWords = credential == null
          ? 'no credential'
          : '${credential.kind} credential ${credential.id}';
      rows.add(
        Connection(
          kind: ConnectionKind.forge,
          id: repo.id,
          name: repo.id,
          description: [
            repo.forge ?? 'git',
            credentialWords,
            if (report?.instanceWords case final words? when words.isNotEmpty)
              words,
          ].join(' · '),
          value: _forgeValue(repo, credential),
          permits: permits,
          credentialID: credential?.id,
          needsAttention: credential == null || !credential.set,
          facts: [
            ('Repository', repo.url),
            if (repo.branch != null) ('Branch', repo.branch!),
            if (repo.forge != null) ('Forge', repo.forge!),
            if (repo.apiBase != null && repo.apiBase!.isNotEmpty)
              ('API base', repo.apiBase!),
            (
              'Credential',
              credential == null
                  ? 'None: nothing can push to this repository'
                  : '${credential.kind} · ${credential.id}'
                        '${credential.set ? '' : ' · its secret is missing'}',
            ),
            for (final line in permits.lines) ('', line),
            ..._capabilityFacts(repo.id),
          ],
        ),
      );
    }
    final config = _config;
    if (config != null) {
      final names = config.providers.keys.toList()..sort();
      for (final name in names) {
        final provider = config.providers[name]!;
        final probe = _probes[name];
        final reading = _readingOf(name);
        final signIn = _signIns[name];
        final subscription = provider.auth == 'oauth';
        final needsSignIn =
            subscription &&
            (signIn?.state == 'out' || signIn?.state == 'failed');
        final keptIn = switch (signIn?.kept) {
          'file' => 'a private file',
          'keychain' => 'the keychain',
          _ => '',
        };
        rows.add(
          Connection(
            kind: ConnectionKind.provider,
            id: name,
            name: name,
            description: '${provider.type} · ${provider.baseURL}',
            value: subscription
                ? _subscriptionValue(signIn)
                : _health(name, provider),
            needsAttention: (probe?.error?.isNotEmpty ?? false) || needsSignIn,
            signIn: signIn,
            windows: reading?.windows ?? const [],
            balances: reading?.balances ?? const [],
            usageAge: _usage?.ageOf(host),
            usageError: _usageError(host, reading),
            facts: [
              ('Type', provider.type),
              ('Base URL', provider.baseURL),
              if (subscription)
                ('Kept in', keptIn.isEmpty ? 'Unknown' : keptIn)
              else
                (
                  'Key',
                  switch (provider.keySource) {
                    'config' => 'Stored in the user config',
                    'env' =>
                      'Read from ${provider.apiKeyEnv ?? 'the environment'}',
                    _ => 'None set',
                  },
                ),
              if (subscription && (signIn?.plan ?? '').isNotEmpty)
                ('Plan', signIn!.plan!),
              ('Tool calling', provider.toolCalling ? 'Yes' : 'No'),
            ],
          ),
        );
      }
    }
    return rows;
  }

  /// What a subscription provider's row says about its sign-in.
  String _subscriptionValue(ProviderSignIn? signIn) {
    if (signIn == null) {
      return _subscriptionsSupported
          ? 'Sign-in status unavailable'
          : 'Subscription sign-in is not available on this host';
    }
    switch (signIn.state) {
      case 'waiting':
        return 'Waiting for you to approve it';
      case 'in':
        final kept = switch (signIn.kept) {
          'file' => 'a private file',
          'keychain' => 'the keychain',
          _ => '',
        };
        return kept.isEmpty ? 'Signed in' : 'Signed in, kept in $kept';
      case 'failed':
        final message = (signIn.message ?? '').trim();
        return message.isEmpty ? 'Sign-in failed' : message;
      case 'out':
        return 'Signed out';
      default:
        return 'Sign-in status unavailable';
    }
  }

  /// The plan reading [name] reported on this host, or null when it has none.
  ProviderUsage? _readingOf(String name) {
    for (final provider
        in _usage?.answerFor(host)?.providers ?? const <ProviderUsage>[]) {
      if (provider.provider == name) return provider;
    }
    return null;
  }

  /// The failure sentence beside [name]'s last good reading: its own poll, or
  /// the host's read when that failed.
  String? _usageError(String host, ProviderUsage? reading) {
    final error = [
      if ((reading?.error ?? '').isNotEmpty) reading!.error!,
      if ((_usage?.usageFor(host)?.error ?? '').isNotEmpty)
        _usage!.usageFor(host)!.error!,
    ].join(' · ');
    return error.isEmpty ? null : error;
  }
}
