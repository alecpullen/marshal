import 'dart:async';

import '../../model/connect_repo_model.dart' show ConnectRepoModel;
import '../../model/connections_model.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../kit/kit.dart';
import 'subscription_sheet.dart';

/// The sheet the Connections footer opens to connect a repository: its URL,
/// the forge, and the credential it is reached with.
///
/// A repository with no credential is still connected — it can be read for
/// issues — and its row then says it cannot push, so the next step is in
/// front of the person rather than in a document.
Future<void> showConnectRepositorySheet(
  BuildContext context,
  ConnectionsModel model,
) => Sheet.show<void>(
  context,
  Sheet(
    title: 'Connect a repository',
    child: ConnectRepositoryForm(model: model),
  ),
);

/// Whether this host's write capability is confirmed: a model without a bridge
/// is a fixture, and a stale, unauthorized or unavailable host has none. Its
/// reads stay visible, and the setup action is disabled rather than writing to
/// a host the shell has not confirmed.
bool providerSetupWritable({required bool canWrite, StateKind? state}) =>
    canWrite &&
    state != StateKind.stale &&
    state != StateKind.unauthorized &&
    state != StateKind.unavailable;

/// What the provider setup sheet answered: a provider the host now holds that
/// the sheet created (so its caller reads its list again), and a name the host
/// already held, which the person chose to verify in its detail.
@immutable
class ProviderSetupResult {
  const ProviderSetupResult({this.created = false, this.open});

  final bool created;
  final String? open;
}

/// The sheet the Connections section's top action and Models and routing both
/// open: adding a model provider on [host].
///
/// [model] is that host's host-bound Connections model, captured when the
/// sheet opens, so a host switch behind the sheet never sends this input to
/// another host. [enabled] is false when the shell has not confirmed this
/// host's write capability, and the form then has no write action.
Future<ProviderSetupResult> showProviderSheet(
  BuildContext context,
  ConnectionsModel model, {
  required String host,
  bool enabled = true,
  VoidCallback? onChanged,
}) async =>
    await Sheet.show<ProviderSetupResult>(
      context,
      Sheet(
        title: 'Add a provider',
        child: ProviderForm(
          model: model,
          host: host,
          enabled: enabled,
          onChanged: onChanged,
        ),
      ),
    ) ??
    const ProviderSetupResult();

/// One form's submit, shared by all four: it shows saving, keeps what was
/// typed when the bridge refuses, and says why in the bridge's own words.
mixin _Submitting<T extends StatefulWidget> on State<T> {
  var busy = false;
  String? failure;

  /// Runs [action]; returns whether it succeeded.
  Future<bool> submit(Future<void> Function() action) async {
    setState(() {
      busy = true;
      failure = null;
    });
    try {
      await action();
      return true;
    } catch (error) {
      if (mounted) setState(() => failure = describeFailure(error));
      return false;
    } finally {
      if (mounted) setState(() => busy = false);
    }
  }

  /// Typing clears the last refusal: it was about what was there before.
  void typed(String _) {
    if (failure != null) setState(() => failure = null);
  }
}

/// A field's emptiness means "not stated", not the empty string.
String? _optional(String text) {
  final trimmed = text.trim();
  return trimmed.isEmpty ? null : trimmed;
}

/// A choice from a short list, drawn as a button that opens a [Menu].
class _Choice extends StatelessWidget {
  const _Choice({
    required this.label,
    required this.value,
    required this.choices,
    required this.enabled,
  });

  final String label;
  final String value;
  final List<MenuChoice> choices;
  final bool enabled;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(label, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Menu(
          choices: choices,
          anchor: (context, toggle) =>
              Btn(value, onTap: enabled ? toggle : null),
        ),
      ],
    );
  }
}

class _Refusal extends StatelessWidget {
  const _Refusal(this.message);

  final String message;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(top: Space.s12),
      child: Text(message, style: e.small.tint(e.err)),
    );
  }
}

/// Connecting a repository.
class ConnectRepositoryForm extends StatefulWidget {
  const ConnectRepositoryForm({super.key, required this.model});

  final ConnectionsModel model;

  @override
  State<ConnectRepositoryForm> createState() => _ConnectRepositoryFormState();
}

class _ConnectRepositoryFormState extends State<ConnectRepositoryForm>
    with _Submitting {
  final _url = TextEditingController();
  final _id = TextEditingController();
  final _branch = TextEditingController();
  final _apiBase = TextEditingController();
  var _forge = 'github';
  String? _credential;

  /// Whether a credential is being made here, for the repository this sheet
  /// connects: the repository does not exist yet, so the credential names it
  /// and is chosen for it.
  var _addingCredential = false;

  /// The id follows the URL until someone edits it themselves.
  var _idEdited = false;

  /// The API base follows the URL's host until someone edits it themselves.
  var _apiBaseEdited = false;

  /// The API base's own refusal, shown as it is typed and before anything is
  /// sent: a Gitea or Forgejo repository cannot be registered without one.
  String? _apiBaseError;

  @override
  void dispose() {
    _url.dispose();
    _id.dispose();
    _branch.dispose();
    _apiBase.dispose();
    super.dispose();
  }

  bool get _selfHosted => _forge != 'github';

  /// Chooses a forge: a self-hosted one is given the API base its URL
  /// suggests, and GitHub is left without one.
  void _chooseForge(String forge) {
    setState(() {
      _forge = forge;
      _apiBaseError = null;
      if (forge == 'github') {
        _apiBaseEdited = false;
        _apiBase.clear();
      } else if (!_apiBaseEdited) {
        _apiBase.text = ConnectRepoModel.apiBaseFor(_url.text);
      }
    });
  }

  Future<void> _connect() async {
    final url = _url.text.trim();
    final id = _id.text.trim();
    final apiBase = _selfHosted ? _apiBase.text.trim() : null;
    if (_selfHosted) {
      final problem = ConnectRepoModel.apiBaseProblem(apiBase!);
      if (problem != null) {
        setState(() => _apiBaseError = problem);
        return;
      }
    }
    final done = await submit(
      () => widget.model.connectRepository(
        url: url,
        id: id.isEmpty ? ConnectRepoModel.idFor(url) : id,
        forge: _forge,
        apiBase: apiBase,
        credentialID: _credential,
        branch: _optional(_branch.text),
      ),
    );
    if (done && mounted) Navigator.of(context).maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final choices = widget.model.credentialChoices;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Field(
          label: 'Repository URL',
          hint: 'https://github.com/acme/marshal.git',
          controller: _url,
          enabled: !busy,
          onChanged: (url) {
            if (!_idEdited) _id.text = ConnectRepoModel.idFor(url);
            if (_selfHosted && !_apiBaseEdited) {
              _apiBase.text = ConnectRepoModel.apiBaseFor(url);
            }
            typed(url);
            setState(() => _apiBaseError = null);
          },
        ),
        const SizedBox(height: Space.s16),
        Field(
          label: 'Name',
          hint: 'acme-marshal',
          controller: _id,
          enabled: !busy,
          onChanged: (text) {
            _idEdited = true;
            typed(text);
          },
        ),
        const SizedBox(height: Space.s16),
        _Choice(
          label: 'Forge',
          value: _forgeName,
          enabled: !busy,
          choices: [
            MenuChoice(
              'GitHub',
              'github.com, or an enterprise GitHub',
              onSelect: () => _chooseForge('github'),
            ),
            MenuChoice(
              'Gitea',
              'A self-hosted Gitea, reached at its API base',
              onSelect: () => _chooseForge('gitea'),
            ),
            MenuChoice(
              'Forgejo',
              'A self-hosted Forgejo, reached at its API base',
              onSelect: () => _chooseForge('forgejo'),
            ),
          ],
        ),
        if (_selfHosted) ...[
          const SizedBox(height: Space.s16),
          Field(
            label: 'API base',
            hint: 'https://git.example.com/api/v1',
            controller: _apiBase,
            mono: true,
            enabled: !busy,
            onChanged: (text) {
              _apiBaseEdited = true;
              typed(text);
              setState(() => _apiBaseError = null);
            },
            onSubmitted: (_) => unawaited(_connect()),
          ),
          const SizedBox(height: Space.s6),
          Text(
            'Where this $_forgeName instance serves its API. Suggested from '
            'the repository URL; edit it if the instance answers elsewhere.',
            style: e.small.tint(e.muted),
          ),
          if (_apiBaseError case final problem?) ...[
            const SizedBox(height: Space.s6),
            Text(problem, style: e.small.tint(e.err)),
          ],
        ],
        const SizedBox(height: Space.s16),
        _Choice(
          label: 'Credential',
          value: _credential ?? 'None yet',
          enabled: !busy,
          choices: [
            MenuChoice(
              'None yet',
              'It can be read for issues; add one to let Marshal push',
              onSelect: () => setState(() {
                _credential = null;
                _addingCredential = false;
              }),
            ),
            for (final choice in choices)
              MenuChoice(
                choice.id,
                '${choice.kind}${choice.isSet ? '' : ' · its secret is missing'}',
                onSelect: () => setState(() {
                  _credential = choice.id;
                  _addingCredential = false;
                }),
              ),
            MenuChoice(
              'A new credential',
              'Paste a token, or name an environment variable or an SSH key',
              onSelect: () => setState(() => _addingCredential = true),
            ),
          ],
        ),
        if (_addingCredential) ...[
          const SizedBox(height: Space.s16),
          CredentialForm(
            model: widget.model,
            suggestedID: credentialIDFor(
              _id.text.trim().isEmpty ? 'repository' : _id.text.trim(),
            ),
            onDone: (id) => setState(() {
              _addingCredential = false;
              _credential = id;
            }),
            onCancel: () => setState(() => _addingCredential = false),
          ),
        ],
        const SizedBox(height: Space.s16),
        Field(
          label: 'Branch',
          hint: 'optional: the branch intake reads',
          controller: _branch,
          enabled: !busy,
          onChanged: typed,
          onSubmitted: (_) => unawaited(_connect()),
        ),
        const SizedBox(height: Space.s12),
        Text(
          'A repository is connected for issue intake. A project appears when '
          'the daemon discovers one, not when a repository is connected.',
          style: e.small.tint(e.muted),
        ),
        if (failure case final message?) _Refusal(message),
        const SizedBox(height: Space.s20),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn.primary(
            busy ? 'Connecting' : 'Connect the repository',
            onTap: busy || _url.text.trim().isEmpty
                ? null
                : () => unawaited(_connect()),
          ),
        ),
      ],
    );
  }

  /// The forge's own name, as the choice and the API-base note say it.
  String get _forgeName => switch (_forge) {
    'gitea' => 'Gitea',
    'forgejo' => 'Forgejo',
    _ => 'GitHub',
  };
}

/// A credential: a token pasted here, an environment variable the daemon
/// reads, or an SSH key file on the daemon's machine.
///
/// It is made in place in a repository's detail, which points that
/// repository at it once it is stored, or in the sheet that connects one,
/// which has no repository to point at it yet and uses it for the one it adds.
class CredentialForm extends StatefulWidget {
  const CredentialForm({
    super.key,
    required this.model,
    this.repoID,
    this.suggestedID,
    required this.onDone,
    required this.onCancel,
  });

  final ConnectionsModel model;

  /// The repository the credential is for, which is pointed at it once it is
  /// stored. Null when the credential is made before the repository that uses
  /// it exists.
  final String? repoID;

  /// The id the form starts with, when [repoID] names no repository: the
  /// repository a sheet is connecting names the credential it suggests.
  final String? suggestedID;

  /// Told the id the credential was stored under.
  final void Function(String id) onDone;
  final VoidCallback onCancel;

  @override
  State<CredentialForm> createState() => _CredentialFormState();
}

class _CredentialFormState extends State<CredentialForm> with _Submitting {
  late final _id = TextEditingController(
    text: widget.suggestedID ?? credentialIDFor(widget.repoID ?? 'repository'),
  );
  final _value = TextEditingController();
  var _source = CredentialSource.pastedToken;

  @override
  void dispose() {
    _id.dispose();
    _value.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final id = _id.text.trim();
    final done = await submit(
      () => widget.model.addCredential(
        id: id,
        source: _source,
        value: _value.text.trim(),
        repoID: widget.repoID,
      ),
    );
    if (done) widget.onDone(id);
  }

  void _pick(CredentialSource source) {
    _value.clear();
    setState(() {
      _source = source;
      failure = null;
    });
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final (label, hint, note) = switch (_source) {
      CredentialSource.pastedToken => (
        'Token',
        'A personal access token with repo scope',
        'Stored in the daemon’s secrets and never shown again. It can push, '
            'open pull requests and read checks.',
      ),
      CredentialSource.environmentVariable => (
        'Variable name',
        'GITHUB_TOKEN',
        'The daemon reads this variable from its own environment. It must '
            'be set where the daemon runs.',
      ),
      CredentialSource.sshKey => (
        'Key file',
        '/home/you/.ssh/id_ed25519',
        'Pushes only: an SSH key cannot open pull requests or read checks.',
      ),
    };
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text('New credential', style: e.bodyStrong),
          const SizedBox(height: Space.s12),
          _Choice(
            label: 'It holds',
            enabled: !busy,
            value: switch (_source) {
              CredentialSource.pastedToken => 'A pasted token',
              CredentialSource.environmentVariable => 'An environment variable',
              CredentialSource.sshKey => 'An SSH key file',
            },
            choices: [
              MenuChoice(
                'A pasted token',
                'The easiest: nothing to set on the daemon’s machine',
                onSelect: () => _pick(CredentialSource.pastedToken),
              ),
              MenuChoice(
                'An environment variable',
                'A token the daemon already has in its environment',
                onSelect: () => _pick(CredentialSource.environmentVariable),
              ),
              MenuChoice(
                'An SSH key file',
                'A private key on the daemon’s machine',
                onSelect: () => _pick(CredentialSource.sshKey),
              ),
            ],
          ),
          const SizedBox(height: Space.s12),
          Field(
            label: 'Name',
            controller: _id,
            enabled: !busy,
            onChanged: typed,
          ),
          const SizedBox(height: Space.s12),
          Field(
            key: ValueKey(_source),
            label: label,
            hint: hint,
            controller: _value,
            enabled: !busy,
            mono: _source != CredentialSource.pastedToken,
            onChanged: (text) {
              typed(text);
              setState(() {});
            },
            onSubmitted: (_) => unawaited(_save()),
          ),
          const SizedBox(height: Space.s8),
          Text(note, style: e.small.tint(e.muted)),
          if (failure case final message?) _Refusal(message),
          const SizedBox(height: Space.s16),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              Btn.primary(
                busy ? 'Saving' : 'Save credential',
                onTap: busy || _value.text.trim().isEmpty
                    ? null
                    : () => unawaited(_save()),
              ),
              Btn('Cancel', onTap: busy ? null : widget.onCancel),
            ],
          ),
        ],
      ),
    );
  }
}

/// How a provider authenticates, chosen explicitly: a key pasted here, a
/// variable on this host's environment, or no authentication at all.
enum _Auth { apiKey, environment, none }

/// Adding a provider on [host]: its name, the protocol it speaks, where it
/// answers, and how it authenticates. The advanced area holds tool calling
/// and any static request headers.
///
/// [model] is that host's host-bound Connections model: the sheet captures it
/// when it opens, so an unfinished form never writes to another host. The
/// whole profile — with its key and headers — is one create, and discovery of
/// the models the selected host answers with follows it.
class ProviderForm extends StatefulWidget {
  const ProviderForm({
    super.key,
    required this.model,
    required this.host,
    this.enabled = true,
    this.onChanged,
  });

  final ConnectionsModel model;

  /// The host this setup applies to. Its user's global config holds the
  /// provider, so every project on [host] can use it, and a loopback URL is
  /// that host's.
  final String host;

  /// Whether this host's write capability is confirmed. False leaves the form
  /// with no write action: a stale, unauthorized or unavailable host is read
  /// but never written.
  final bool enabled;

  /// Called when the host holds the provider now, so its caller reads its own
  /// list again: Models and routing, for the key row and discovered models.
  final VoidCallback? onChanged;

  @override
  State<ProviderForm> createState() => _ProviderFormState();
}

class _ProviderFormState extends State<ProviderForm> with _Submitting {
  final _name = TextEditingController();
  final _url = TextEditingController(text: 'http://127.0.0.1:1234/v1');
  final _key = TextEditingController();
  final _keyEnv = TextEditingController();
  final _headers = <(TextEditingController, TextEditingController)>[];
  var _type = providerTypes.first.$1;
  var _auth = _Auth.apiKey;

  /// Whether the person chose the authentication themselves: a switch to a
  /// local Ollama protocol only then sets "no authentication" by default.
  var _authChosen = false;

  /// The URL follows the protocol until someone edits it themselves.
  var _urlEdited = false;

  var _toolCalling = true;
  var _advanced = false;

  /// The provider the host holds now, whose discovery runs or answered: its
  /// sensitive input left the form the moment it was stored.
  String? _saved;

  /// What the probe answered for [_saved], or null while it is still
  /// running. A failed probe leaves the provider saved and offers a retry
  /// that probes again, never writing it over.
  ProbeAnswer? _answer;
  var _discovering = false;

  /// A name the host already holds: the person verifies it in its detail
  /// rather than treating this sheet as a success or writing over it.
  String? _taken;

  @override
  void dispose() {
    _name.dispose();
    _url.dispose();
    _key.dispose();
    _keyEnv.dispose();
    for (final (name, value) in _headers) {
      name.dispose();
      value.dispose();
    }
    super.dispose();
  }

  static String _defaultUrl(String type) => switch (type) {
    'anthropic' => 'https://api.anthropic.com',
    'ollama' => 'http://127.0.0.1:11434',
    _ => 'http://127.0.0.1:1234/v1',
  };

  /// Choosing a protocol fills its default URL unless the person edited the
  /// URL themselves, and a local Ollama speaks to its native URL without a
  /// key.
  void _chooseType(String type) {
    setState(() {
      _type = type;
      if (!_urlEdited) _url.text = _defaultUrl(type);
      if (type == 'ollama' && !_authChosen) _auth = _Auth.none;
    });
  }

  void _chooseAuth(_Auth auth) {
    setState(() {
      _auth = auth;
      _authChosen = true;
    });
  }

  void _addHeader() => setState(
    () => _headers.add((TextEditingController(), TextEditingController())),
  );

  void _removeHeader(int index) {
    final (name, value) = _headers.removeAt(index);
    name.dispose();
    value.dispose();
    setState(() {});
  }

  /// Saves and discovers in one request: the whole profile — name, protocol,
  /// base URL, authentication, tool calling and headers — is one create, and
  /// the host is discovered afterwards. Submitting twice is one create.
  ///
  /// This input stays on the host the sheet opened on: every write and probe
  /// goes through the captured host-bound [ProviderForm.model], so a host
  /// switch behind the sheet never sends it to another host.
  Future<void> _save() async {
    if (busy || _discovering || _saved != null || _taken != null) return;
    final name = _name.text.trim();
    final baseURL = _url.text.trim();
    if (name.isEmpty || baseURL.isEmpty || !widget.enabled) return;
    final headers = <String, String>{};
    for (final (name, value) in _headers) {
      final header = name.text.trim();
      if (header.isEmpty) continue;
      headers[header] = value.text.trim();
    }
    final request = ProviderCreate(
      name: name,
      type: _type,
      baseURL: baseURL,
      apiKey: _auth == _Auth.apiKey ? _optional(_key.text) : null,
      apiKeyEnv: _auth == _Auth.environment ? _optional(_keyEnv.text) : null,
      headers: headers.isEmpty ? null : headers,
      toolCalling: _toolCalling,
    );
    setState(() {
      busy = true;
      failure = null;
    });
    try {
      final created = await widget.model.createProvider(request);
      if (!mounted) return;
      // The host holds it: secret input leaves the form now, and nothing
      // here draws a key or a header value again.
      _key.clear();
      for (final (_, value) in _headers) {
        value.clear();
      }
      setState(() {
        busy = false;
        _saved = created.name;
      });
    } on ProviderNameTaken catch (taken) {
      if (!mounted) return;
      setState(() {
        busy = false;
        _taken = taken.name;
      });
      return;
    } catch (error) {
      if (!mounted) return;
      setState(() {
        busy = false;
        failure = describeFailure(error);
      });
      return;
    }
    await _discover();
  }

  /// Probes the saved provider on this host. A failure leaves the provider
  /// saved and says so, offering a retry that probes again rather than
  /// writing it over; an empty model list is reported as its own answer.
  Future<void> _discover() async {
    final name = _saved;
    if (name == null || _discovering) return;
    setState(() {
      _discovering = true;
      _answer = null;
    });
    ProbeAnswer answer;
    try {
      answer = await widget.model.probeProviderNamed(name);
    } catch (error) {
      answer = ProbeAnswer(models: const [], error: describeFailure(error));
    }
    if (!mounted) return;
    setState(() {
      _discovering = false;
      _answer = answer;
    });
    // The caller reads its own list again whichever way discovery answered:
    // the host holds the provider either way, and the key row is its.
    widget.onChanged?.call();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    if (_taken case final name?) return _alreadyExists(context, e, name);
    if (_saved case final name?) return _discovery(context, e, name);
    return _form(context, e);
  }

  /// The name a subscription row shows. The template's own label names the
  /// provider family; the row's verb is what a person does here.
  static String _subscriptionName(ProviderTemplateChoice template) =>
      template.id == 'openai-codex' ? 'ChatGPT subscription' : template.label;

  /// Closes this sheet and opens the subscription's sign-in, named by the
  /// template's id. When that provider already exists as a subscription, the
  /// sheet signs it in again.
  Future<void> _openSubscription(
    BuildContext context,
    ProviderTemplateChoice template,
  ) async {
    final model = widget.model;
    final host = widget.host;
    final onChanged = widget.onChanged;
    Navigator.of(context).pop(const ProviderSetupResult());
    final signedIn = await showSubscriptionSheet(
      context,
      model,
      name: template.id,
      host: host,
    );
    if (!signedIn) return;
    await model.load();
    onChanged?.call();
  }

  /// The setup form itself: the host it applies to, the profile's fields, the
  /// expandable advanced area, any refusal, and one primary action.
  Widget _form(BuildContext context, Ember e) {
    final subscriptions = widget.model.templates
        .where((template) => template.subscription)
        .toList();
    final typeName = providerTypes.firstWhere((one) => one.$1 == _type).$2;
    final canSubmit =
        widget.enabled &&
        !busy &&
        _name.text.trim().isNotEmpty &&
        _url.text.trim().isNotEmpty;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (subscriptions.isNotEmpty) ...[
          Rows([
            for (final template in subscriptions)
              RowItem(
                name: _subscriptionName(template),
                description: 'Sign in with your account. No API key needed',
                onTap: () => unawaited(_openSubscription(context, template)),
              ),
          ]),
          const SizedBox(height: Space.s16),
          Row(
            children: [
              const Expanded(child: Hairline()),
              Padding(
                padding: const EdgeInsets.symmetric(horizontal: Space.s12),
                child: Text(
                  'or use a key or an address',
                  style: e.small.tint(e.muted),
                ),
              ),
              const Expanded(child: Hairline()),
            ],
          ),
          const SizedBox(height: Space.s16),
        ],
        _hostNote(e),
        const SizedBox(height: Space.s16),
        Field(
          label: 'Name',
          hint: 'lmstudio',
          controller: _name,
          enabled: !busy,
          onChanged: (text) {
            typed(text);
            setState(() {});
          },
        ),
        const SizedBox(height: Space.s16),
        _Choice(
          label: 'Protocol',
          value: typeName,
          enabled: !busy,
          choices: [
            for (final (type, name, about) in providerTypes)
              MenuChoice(name, about, onSelect: () => _chooseType(type)),
          ],
        ),
        const SizedBox(height: Space.s16),
        Field(
          label: 'Base URL',
          controller: _url,
          mono: true,
          enabled: !busy,
          onChanged: (text) {
            _urlEdited = true;
            typed(text);
            setState(() {});
          },
        ),
        const SizedBox(height: Space.s16),
        _Choice(
          label: 'Authentication',
          value: switch (_auth) {
            _Auth.apiKey => 'API key',
            _Auth.environment => 'Host environment variable',
            _Auth.none => 'No authentication',
          },
          enabled: !busy,
          choices: [
            MenuChoice(
              'API key',
              'Pasted here and stored write-only; never read back',
              onSelect: () => _chooseAuth(_Auth.apiKey),
            ),
            MenuChoice(
              'Host environment variable',
              'A variable the daemon on this host reads the key from',
              onSelect: () => _chooseAuth(_Auth.environment),
            ),
            MenuChoice(
              'No authentication',
              'A local server that needs no key',
              onSelect: () => _chooseAuth(_Auth.none),
            ),
          ],
        ),
        if (_auth == _Auth.apiKey) ...[
          const SizedBox(height: Space.s16),
          Field.secret(
            label: 'API key',
            hint: 'Paste the key; it is never shown again',
            controller: _key,
            enabled: !busy,
            onChanged: typed,
            onSubmitted: (_) => unawaited(_save()),
          ),
        ],
        if (_auth == _Auth.environment) ...[
          const SizedBox(height: Space.s16),
          Field(
            label: 'Host environment variable',
            hint: 'OPENAI_API_KEY',
            controller: _keyEnv,
            mono: true,
            enabled: !busy,
            onChanged: typed,
          ),
        ],
        const SizedBox(height: Space.s16),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            _advanced ? 'Hide advanced' : 'Advanced',
            onTap: busy ? null : () => setState(() => _advanced = !_advanced),
          ),
        ),
        if (_advanced) ...[
          const SizedBox(height: Space.s16),
          _Choice(
            label: 'Tool calling',
            value: _toolCalling ? 'On' : 'Off',
            enabled: !busy,
            choices: [
              MenuChoice(
                'On',
                'The provider’s native tool calls',
                onSelect: () => setState(() => _toolCalling = true),
              ),
              MenuChoice(
                'Off',
                'The prompt envelope, without native calls',
                onSelect: () => setState(() => _toolCalling = false),
              ),
            ],
          ),
          const SizedBox(height: Space.s16),
          Text('Static request headers', style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s4),
          Text(
            'Sent to this provider’s own address and never followed to '
            'another origin. Values are write-only.',
            style: e.small.tint(e.muted),
          ),
          for (final (index, (name, value)) in _headers.indexed) ...[
            const SizedBox(height: Space.s12),
            Field(
              label: 'Header name',
              hint: 'X-Wait-For-Slot',
              controller: name,
              enabled: !busy,
              onChanged: typed,
            ),
            const SizedBox(height: Space.s8),
            Field.secret(
              label: 'Header value',
              hint: 'Value',
              controller: value,
              enabled: !busy,
              onChanged: typed,
            ),
            const SizedBox(height: Space.s4),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Remove header',
                onTap: busy ? null : () => _removeHeader(index),
              ),
            ),
          ],
          const SizedBox(height: Space.s12),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn('Add header', onTap: busy ? null : _addHeader),
          ),
        ],
        if (failure case final message?) _Refusal(message),
        const SizedBox(height: Space.s12),
        Text(
          'Saved to ${widget.host} in one write, so every project on that '
          'host can use it. A key and header values are written and never '
          'read back, and a loopback URL refers to ${widget.host}.',
          style: e.small.tint(e.muted),
        ),
        if (!widget.enabled) ...[
          const SizedBox(height: Space.s8),
          Text(
            'This host is not confirmed for writing now. Its status is '
            'unchanged, and setup waits until it answers again.',
            style: e.small.tint(e.muted),
          ),
        ],
        const SizedBox(height: Space.s20),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn.primary(
            busy ? 'Saving' : 'Save and discover models',
            onTap: canSubmit ? () => unawaited(_save()) : null,
          ),
        ),
      ],
    );
  }

  /// Where setup lands: the selected host's user config, so a loopback URL is
  /// that host's.
  Widget _hostNote(Ember e) => Box(
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('On ${widget.host}', style: e.bodyStrong),
        const SizedBox(height: Space.s4),
        Text(
          'The provider is saved in the config of the user Marshal runs as '
          'on ${widget.host}, so every project on that host can use it. A '
          'loopback URL is ${widget.host}’s.',
          style: e.small.tint(e.muted),
        ),
      ],
    ),
  );

  /// A name the host already holds: said plainly, and the provider's detail
  /// in Connections is where the person verifies it. Nothing here writes over
  /// it or treats it as a saved provider.
  Widget _alreadyExists(BuildContext context, Ember e, String name) => Column(
    crossAxisAlignment: CrossAxisAlignment.stretch,
    mainAxisSize: MainAxisSize.min,
    children: [
      Text('A provider named $name already exists', style: e.bodyStrong),
      const SizedBox(height: Space.s8),
      Text(
        'Its endpoint and credentials are untouched, and this sheet wrote '
        'nothing over it. Open it in Connections to verify what is stored.',
        style: e.small.tint(e.muted),
      ),
      const SizedBox(height: Space.s20),
      Wrap(
        spacing: Space.s8,
        runSpacing: Space.s8,
        children: [
          Btn.primary(
            'Open $name',
            onTap: () =>
                Navigator.of(context).pop(ProviderSetupResult(open: name)),
          ),
          Btn('Close', onTap: () => Navigator.of(context).maybePop()),
        ],
      ),
    ],
  );

  /// The provider saved, and the discovery this host runs: progress, the
  /// discovered model IDs, an empty answer, or a failure with a retry that
  /// probes again without rewriting it.
  Widget _discovery(BuildContext context, Ember e, String name) {
    final answer = _answer;
    final running = _discovering || answer == null;
    final failed = answer != null && answer.failed;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text('$name is saved', style: e.bodyStrong),
        const SizedBox(height: Space.s8),
        Text(
          'Its key and headers are stored write-only on ${widget.host}; '
          'nothing here shows them again.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s16),
        if (running)
          Text(
            'Discovering the models $name answers with…',
            style: e.small.tint(e.muted),
          )
        else if (failed)
          Text('Discovery failed: ${answer.error}', style: e.body.tint(e.err))
        else if (answer.count == 0)
          Text(
            'The provider answered, and no model was discovered. Name one as '
            '$name/<model> in Models and routing; it does not need discovery.',
            style: e.small.tint(e.muted),
          )
        else ...[
          Text(
            '${answer.count} ${answer.count == 1 ? 'model' : 'models'} '
            'discovered',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s8),
          for (final (id, window) in answer.models)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s4),
              child: Row(
                children: [
                  Expanded(
                    child: Text(
                      '$name/$id',
                      style: e.mono,
                      overflow: TextOverflow.ellipsis,
                    ),
                  ),
                  if (window != null)
                    Text('$window tokens', style: e.small.tint(e.muted)),
                ],
              ),
            ),
        ],
        if (failed) ...[
          const SizedBox(height: Space.s16),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn.primary(
              'Retry discovery',
              onTap: _discovering ? null : () => unawaited(_discover()),
            ),
          ),
        ],
        const SizedBox(height: Space.s20),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Close',
            onTap: () =>
                Navigator.of(context)
                    .pop(const ProviderSetupResult(created: true)),
          ),
        ),
      ],
    );
  }
}

/// A provider's key, set or replaced in place in its detail.
class ProviderKeyForm extends StatefulWidget {
  const ProviderKeyForm({
    super.key,
    required this.model,
    required this.name,
    required this.onDone,
    required this.onCancel,
  });

  final ConnectionsModel model;
  final String name;
  final VoidCallback onDone;
  final VoidCallback onCancel;

  @override
  State<ProviderKeyForm> createState() => _ProviderKeyFormState();
}

class _ProviderKeyFormState extends State<ProviderKeyForm> with _Submitting {
  final _key = TextEditingController();

  @override
  void dispose() {
    _key.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final done = await submit(
      () => widget.model.setProviderKey(widget.name, _key.text.trim()),
    );
    if (done) widget.onDone();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Field(
            label: 'New key',
            hint: 'Paste the key; it is never shown again',
            controller: _key,
            enabled: !busy,
            onChanged: (text) {
              typed(text);
              setState(() {});
            },
            onSubmitted: (_) => unawaited(_save()),
          ),
          const SizedBox(height: Space.s8),
          Text(
            'Replaces the key this provider has now.',
            style: e.small.tint(e.muted),
          ),
          if (failure case final message?) _Refusal(message),
          const SizedBox(height: Space.s12),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              Btn.primary(
                busy ? 'Saving' : 'Save key',
                onTap: busy || _key.text.trim().isEmpty
                    ? null
                    : () => unawaited(_save()),
              ),
              Btn('Cancel', onTap: busy ? null : widget.onCancel),
            ],
          ),
        ],
      ),
    );
  }
}
