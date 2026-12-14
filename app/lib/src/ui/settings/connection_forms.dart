import 'dart:async';

import '../../model/connect_repo_model.dart' show ConnectRepoModel;
import '../../model/connections_model.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../kit/kit.dart';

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

/// The sheet the Connections footer opens to add a model provider.
Future<void> showProviderSheet(BuildContext context, ConnectionsModel model) =>
    Sheet.show<void>(
      context,
      Sheet(
        title: 'Add a model provider',
        child: ProviderForm(model: model),
      ),
    );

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
              onSelect: () => setState(() => _credential = null),
            ),
            for (final choice in choices)
              MenuChoice(
                choice.id,
                '${choice.kind}${choice.isSet ? '' : ' · its secret is missing'}',
                onSelect: () => setState(() => _credential = choice.id),
              ),
          ],
        ),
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

/// A credential for one repository, made in place in its detail: a token
/// pasted here, an environment variable the daemon reads, or an SSH key file
/// on the daemon's machine.
class CredentialForm extends StatefulWidget {
  const CredentialForm({
    super.key,
    required this.model,
    required this.repoID,
    required this.onDone,
    required this.onCancel,
  });

  final ConnectionsModel model;

  /// The repository the credential is for, which is pointed at it once it is
  /// stored.
  final String repoID;

  final VoidCallback onDone;
  final VoidCallback onCancel;

  @override
  State<CredentialForm> createState() => _CredentialFormState();
}

class _CredentialFormState extends State<CredentialForm> with _Submitting {
  late final _id = TextEditingController(text: credentialIDFor(widget.repoID));
  final _value = TextEditingController();
  var _source = CredentialSource.pastedToken;

  @override
  void dispose() {
    _id.dispose();
    _value.dispose();
    super.dispose();
  }

  Future<void> _save() async {
    final done = await submit(
      () => widget.model.addCredential(
        id: _id.text.trim(),
        source: _source,
        value: _value.text.trim(),
        repoID: widget.repoID,
      ),
    );
    if (done) widget.onDone();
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

/// Adding a provider: a name, the protocol it speaks, where it answers, and
/// optionally its key.
class ProviderForm extends StatefulWidget {
  const ProviderForm({super.key, required this.model});

  final ConnectionsModel model;

  @override
  State<ProviderForm> createState() => _ProviderFormState();
}

class _ProviderFormState extends State<ProviderForm> with _Submitting {
  final _name = TextEditingController();
  final _url = TextEditingController(text: 'http://127.0.0.1:1234/v1');
  final _key = TextEditingController();

  /// The environment variable a key is read from instead of the stored one:
  /// the chosen template's, still editable. Empty is "the stored key only".
  final _keyEnv = TextEditingController();
  var _type = providerTypes.first.$1;

  /// The URL follows the type until someone edits it themselves.
  var _urlEdited = false;

  /// The template the form was filled from, or null while the list is still
  /// being chosen from or after "Something else" was picked.
  ProviderTemplateChoice? _template;

  /// Whether the person has left the list for the fields: a chosen template,
  /// or "Something else" on a catalog host.
  var _chosen = false;

  /// The template's tool-calling support, saved with the provider.
  var _toolCalling = true;

  /// The key field's hint: the chosen template's, or the generic one.
  String? _keyHint;

  @override
  void dispose() {
    _name.dispose();
    _url.dispose();
    _key.dispose();
    _keyEnv.dispose();
    super.dispose();
  }

  static String _defaultUrl(String type) => switch (type) {
    'anthropic' => 'https://api.anthropic.com',
    'ollama' => 'http://127.0.0.1:11434',
    _ => 'http://127.0.0.1:1234/v1',
  };

  /// Fills the fields from [template], which they can still be edited from.
  void _useTemplate(ProviderTemplateChoice template) {
    setState(() {
      _template = template;
      _chosen = true;
      // A type the protocol menu does not know is left as it was: the fields
      // stay editable, and the save would otherwise have no protocol.
      if (providerTypes.any((one) => one.$1 == template.type)) {
        _type = template.type;
      }
      final name = template.id.trim();
      if (name.isNotEmpty) _name.text = name;
      final url = template.baseURL;
      if (url.isNotEmpty) {
        _url.text = url;
        _urlEdited = true;
      }
      _toolCalling = template.toolCalling;
      final env = template.keyEnv.trim();
      if (env.isNotEmpty) _keyEnv.text = env;
      final hint = template.keyHint.trim();
      _keyHint = hint.isEmpty ? null : hint;
    });
  }

  Future<void> _save() async {
    final name = _name.text.trim();
    final baseURL = _url.text.trim();
    final local = _template?.local ?? false;
    final keyEnv = _keyEnv.text.trim();
    setState(() => failure = null);
    final done = await submit(
      () => widget.model.saveProvider(
        name: name,
        type: _type,
        baseURL: baseURL,
        // The variable a key is read from, when the provider has one: without
        // it a hosted template saved with the key field blank would store a
        // provider with neither a key nor a way to find one.
        apiKeyEnv: keyEnv.isEmpty ? null : keyEnv,
        key: _optional(_key.text),
        toolCalling: _toolCalling,
      ),
    );
    if (!done || !mounted) return;
    // A local server is the one case where "saved" and "works" are different
    // things: it is saved and probed here, so a server that is not running is
    // said where it was added rather than left to be discovered later. The
    // provider is kept either way — starting the server is all it needs.
    if (local) {
      ProbeAnswer answer;
      try {
        answer = await widget.model.probeProviderNamed(name);
      } catch (error) {
        answer = ProbeAnswer(models: const [], error: describeFailure(error));
      }
      if (!mounted) return;
      if (answer.failed) {
        setState(
          () => failure =
              'Nothing answered at $baseURL. Start the server, then probe '
              'again.',
        );
        return;
      }
    }
    if (mounted) Navigator.of(context).maybePop();
  }

  /// The list a person adds a provider from: the agent's catalog, the local
  /// servers first, then the hosted ones, then a blank form.
  Widget _templateList(BuildContext context) {
    final e = Ember.of(context);
    final templates = widget.model.templates;
    final local = [
      for (final one in templates)
        if (one.local) one,
    ];
    final hosted = [
      for (final one in templates)
        if (!one.local && !one.terminalSignIn) one,
    ];
    final oauth = [
      for (final one in templates)
        if (!one.local && one.terminalSignIn) one,
    ];
    Widget heading(String text) => Padding(
      padding: const EdgeInsets.only(top: Space.s12, bottom: Space.s4),
      child: Text(text, style: e.small.tint(e.muted)),
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (local.isNotEmpty) ...[
          heading('On this machine'),
          for (final one in local)
            _TemplateRow(template: one, onChoose: _useTemplate),
        ],
        if (hosted.isNotEmpty) ...[
          heading('Hosted'),
          for (final one in hosted)
            _TemplateRow(template: one, onChoose: _useTemplate),
        ],
        if (oauth.isNotEmpty) ...[
          heading('Sign in from the terminal'),
          for (final one in oauth)
            Tip(
              message: 'Sign in from the terminal: run marshal, then /connect',
              child: _TemplateRow(template: one, onChoose: null),
            ),
        ],
        heading('Something else'),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Set the fields myself',
            onTap: () {
              setState(() => _chosen = true);
            },
          ),
        ),
      ],
    );
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final typeName = providerTypes.firstWhere((one) => one.$1 == _type).$2;
    // A host with no catalog — an agent too old to hold the method, or a
    // catalog read that failed — offers the fields straight away, exactly as
    // it did before the catalog existed.
    if (!_chosen && widget.model.templates.isNotEmpty) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [_templateList(context)],
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        if (_template case final template?)
          Padding(
            padding: const EdgeInsets.only(bottom: Space.s16),
            child: Row(
              children: [
                Expanded(
                  child: Text(template.label, style: e.small.tint(e.muted)),
                ),
                Btn(
                  'Choose another',
                  onTap: busy
                      ? null
                      : () => setState(() {
                          _template = null;
                          _chosen = false;
                        }),
                ),
              ],
            ),
          ),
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
              MenuChoice(
                name,
                about,
                onSelect: () => setState(() {
                  _type = type;
                  if (!_urlEdited) _url.text = _defaultUrl(type);
                }),
              ),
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
        Field(
          label: 'API key',
          hint: _keyHint ?? 'optional: a local server needs none',
          controller: _key,
          enabled: !busy,
          onChanged: typed,
          onSubmitted: (_) => unawaited(_save()),
        ),
        const SizedBox(height: Space.s16),
        Field(
          label: 'Key variable',
          hint: 'optional: a variable the daemon reads the key from',
          controller: _keyEnv,
          mono: true,
          enabled: !busy,
          onChanged: typed,
        ),
        const SizedBox(height: Space.s12),
        Text(
          'Saved to your global config, so every project can use it. A key is '
          'written and never read back; a key variable names the environment '
          'variable the daemon reads one from instead. Probe the provider '
          'afterwards to check it answers.',
          style: e.small.tint(e.muted),
        ),
        if (failure case final message?) _Refusal(message),
        const SizedBox(height: Space.s20),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn.primary(
            busy ? 'Saving' : 'Add the provider',
            onTap: busy || _name.text.trim().isEmpty || _url.text.trim().isEmpty
                ? null
                : () => unawaited(_save()),
          ),
        ),
      ],
    );
  }
}

/// One entry of the provider catalog: its name, what it is, and the action
/// that fills the form from it. A null [onChoose] draws it disabled — the
/// OAuth entries, which are signed in from the terminal — inside a [Tip] that
/// says where.
class _TemplateRow extends StatelessWidget {
  const _TemplateRow({required this.template, required this.onChoose});

  final ProviderTemplateChoice template;
  final void Function(ProviderTemplateChoice template)? onChoose;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final about = [
      if (template.baseURL.isNotEmpty) template.baseURL,
      if (template.keyEnv.isNotEmpty) template.keyEnv,
    ].join(' · ');
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s4),
      child: Row(
        children: [
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(template.label, style: e.body),
                if (about.isNotEmpty) Text(about, style: e.small.tint(e.muted)),
              ],
            ),
          ),
          Btn(
            'Use',
            onTap: onChoose == null ? null : () => onChoose!(template),
          ),
        ],
      ),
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
