import 'dart:async';

import 'package:flutter/services.dart' show Clipboard, ClipboardData;

import '../../model/agent_accounts_model.dart';
import '../../model/agents_model.dart';
import '../automations/confirm_action.dart';
import '../kit/kit.dart';
import 'ask_text.dart';

/// One agent's page under Settings › External agents (docs/team-accounts):
/// its accounts, the settings of the one chosen, and how the agent runs.
///
/// Every limit is off until a person turns it on here, and nothing suggests
/// turning one on.
class AgentAccountsPage extends StatelessWidget {
  const AgentAccountsPage({
    super.key,
    required this.model,
    required this.agent,
    required this.machine,
    required this.onSettings,
    this.state,
  });

  final AgentAccountsModel model;

  /// The agent's configured row, for how it runs. Null before it is read.
  final AgentRow? agent;

  /// The machine the daemon runs on, as a sentence says it.
  final String machine;

  /// Opens the settings for how the agent runs.
  final VoidCallback? onSettings;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: model,
    builder: (context, _) => PopScope(
      canPop: false,
      onPopInvokedWithResult: (didPop, _) {
        if (!didPop) model.close();
      },
      child: PageBody(
        title: model.title.isEmpty ? (agent?.title ?? 'Agent') : model.title,
        parentLabel: 'External agents',
        onParent: model.close,
        width: PageWidth.list,
        children: _content(context),
      ),
    ),
  );

  List<Widget> _content(BuildContext context) {
    final again = StateAction(
      'Try again',
      onTap: () => unawaited(model.load()),
    );
    final kind =
        state ??
        (model.unavailable
            ? StateKind.unavailable
            : !model.loaded
            ? (model.error != null
                  ? StateKind.error
                  : model.loading
                  ? StateKind.loading
                  : StateKind.empty)
            : model.stale
            ? StateKind.stale
            : null);
    switch (kind) {
      case StateKind.loading:
        return const [
          StateMessage.loading(shape: LoadingShape.fields, lines: 4),
        ];
      case StateKind.empty:
        return [
          StateMessage.empty(
            message: 'This agent is not configured on $machine any more.',
            action: StateAction('Back to the agents', onTap: model.close),
          ),
        ];
      case StateKind.error:
        return [
          StateMessage.error(
            message: model.error ?? 'The accounts could not be read.',
            retry: again,
          ),
        ];
      case StateKind.unauthorized:
        return const [StateMessage.unauthorized()];
      case StateKind.unavailable:
        return [
          StateMessage.unavailable(
            host: machine,
            lastSeen: 'a minute',
            action: again,
          ),
        ];
      case StateKind.planned:
        return const [
          StateMessage.planned(
            name: 'Accounts',
            note: 'This daemon does not report them yet.',
          ),
        ];
      case StateKind.stale:
        return [
          const StateMessage.stale(age: 'a minute'),
          const SizedBox(height: Space.s16),
          ..._body(context),
        ];
      case null:
        return _body(context);
    }
  }

  List<Widget> _body(BuildContext context) {
    final e = Ember.of(context);
    final accounts = model.accounts;
    final selected = model.selected;
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    return [
      const Label('Accounts'),
      const SizedBox(height: Space.s8),
      Box.flush(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final (i, account) in accounts.indexed) ...[
              if (i > 0) const Hairline(),
              _row(context, account),
            ],
            if (model.canAdd) ...[
              const Hairline(),
              ActionRow(
                'Add an account',
                onTap: model.saving ? null : () => unawaited(_add(context)),
              ),
            ],
          ],
        ),
      ),
      const SizedBox(height: Space.s8),
      Text(_note(accounts), style: e.small.tint(e.muted)),
      if (model.refusal case final refusal?) ...[
        const SizedBox(height: Space.s8),
        Text(refusal, style: e.small.tint(e.err)),
      ],
      // A phone shows the list alone until a person picks a row.
      if (selected != null && (!narrow || model.chosen)) ...[
        const SizedBox(height: Space.s24),
        _AccountCard(
          key: ValueKey(selected.name),
          model: model,
          account: selected,
          machine: machine,
        ),
      ],
      if (agent case final agent?) ...[
        const SizedBox(height: Space.s24),
        const Label('How it runs'),
        const SizedBox(height: Space.s8),
        Rows([
          RowItem(
            name: _program(agent),
            description: _modes(agent),
            value: agent.value,
            onTap: onSettings,
          ),
        ]),
      ],
    ];
  }

  /// What the list means for who may use what. It claims everyone can use
  /// every account only while no limit is on.
  String _note(List<AccountView> accounts) {
    final limited = [
      for (final account in accounts)
        if (account.ownerOnly) model.ownerName(account.name) ?? account.label,
    ];
    return switch (limited) {
      [] => 'Everyone can use every account. Yours is chosen first for you.',
      [final one] =>
        'Only $one sends messages on $one’s account. Yours is chosen first '
            'for you.',
      _ =>
        'Some accounts take messages from their owner alone. Yours is chosen '
            'first for you.',
    };
  }

  static String _program(AgentRow agent) {
    final command = agent.commandLine.split(' ').first;
    return command.split(RegExp(r'[/\\]')).last;
  }

  static String _modes(AgentRow agent) {
    final ask = agent.askMode;
    final act = agent.actMode;
    if (ask.isEmpty || ask == 'default') {
      if (act == 'acceptEdits') {
        return 'Asks before acting, then edits by itself';
      }
      if (act.isEmpty || act == 'default') return 'Asks before acting';
    }
    if (ask.isEmpty && act.isEmpty) return 'In its own modes';
    String said(String mode) => mode.isEmpty ? 'its own' : mode;
    return 'Asks in ${said(ask)}, acts in ${said(act)}';
  }

  Widget _row(BuildContext context, AccountView account) {
    final signedOut = account.signIn == SignInState.signedOut;
    final checking = account.signIn == SignInState.checking;
    final failed = model.checkFailure(account.name) != null;
    final used = account.used;
    return AccountRow(
      name: account.label,
      initial: account.initial,
      detail: account.own
          ? 'The sign-in this machine already had'
          : account.person.isEmpty
          ? 'Nobody yet'
          : account.person,
      used: signedOut ? null : used,
      usedWords: used == null ? '' : '${(used * 100).round()}% of the week',
      status: signedOut
          ? 'Not signed in'
          : checking
          ? 'Checking sign-in'
          : failed
          ? 'Sign-in not checked'
          : '',
      warn: signedOut,
      selected: model.chosen && model.selected?.name == account.name,
      onTap: () => model.select(account.name),
      action: signedOut && account.canSignIn
          ? Btn('Sign in', onTap: () => unawaited(_signIn(context, account)))
          : null,
      menu: Menu(
        icon: true,
        alignEnd: true,
        sheetTitle: account.label,
        choices: [
          if (account.canSignIn) ...[
            MenuChoice(
              signedOut ? 'Sign in' : 'Sign in again',
              'The command to run on $machine',
              onSelect: () => unawaited(_signIn(context, account)),
            ),
            MenuChoice(
              'Check sign-in',
              'Start it once and ask',
              onSelect: checking
                  ? null
                  : () => unawaited(model.check(account.name)),
            ),
          ],
          MenuChoice(
            'Its settings',
            'Who it belongs to, and its limit',
            onSelect: () => model.select(account.name),
          ),
        ],
        anchor: (context, toggle) => IconBtn(
          Glyphs.ellipsis,
          tooltip: 'Actions for ${account.label}',
          onTap: toggle,
        ),
      ),
    );
  }

  Future<void> _add(BuildContext context) => Sheet.show<void>(
    context,
    Sheet(
      title: 'Add an account',
      child: _AddForm(model: model),
    ),
  );

  Future<void> _signIn(BuildContext context, AccountView account) =>
      showSignInSheet(
        context,
        model: model,
        account: account,
        machine: machine,
      );
}

/// The settings of one account: its name, whose it is, its limit and
/// removing it.
class _AccountCard extends StatefulWidget {
  const _AccountCard({
    super.key,
    required this.model,
    required this.account,
    required this.machine,
  });

  final AgentAccountsModel model;
  final AccountView account;
  final String machine;

  @override
  State<_AccountCard> createState() => _AccountCardState();
}

class _AccountCardState extends State<_AccountCard> {
  var _removing = false;

  AgentAccountsModel get model => widget.model;
  AccountView get account => widget.account;

  @override
  Widget build(BuildContext context) {
    final owner = model.ownerName(account.name);
    final blocked = model.limitBlocked;
    final on = account.ownerOnly;
    // Turning a limit off is always possible.
    final cannot =
        !on && (account.person.isEmpty || blocked != null) || model.saving;
    final heading = !account.own
        ? '${account.label}’s account'
        : account.mine || account.label == 'You'
        ? 'Your account'
        : owner == null
        ? 'This machine’s sign-in'
        : '$owner’s account';
    final only = owner ?? 'its owner';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label(heading),
        const SizedBox(height: Space.s8),
        Box.flush(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (!account.own) ...[
                _Setting(
                  title: 'Name',
                  control: Btn(
                    account.label,
                    semanticLabel: 'Name: ${account.label}',
                    onTap: model.saving
                        ? null
                        : () => unawaited(_rename(context)),
                  ),
                ),
                const Hairline(),
              ],
              _Setting(
                title: 'Belongs to',
                detail: 'Suggested first for this person',
                control: _belongs(context),
              ),
              const Hairline(),
              _Setting(
                title: 'Only $only sends messages on it',
                detail: on
                    ? 'On: only $only can. Others can still read, stop it and '
                          'answer its questions.'
                    : blocked ??
                          (account.person.isEmpty
                              ? 'Say who it belongs to first.'
                              : 'Off: anyone can. Others can always read, stop '
                                    'it and answer its questions.'),
                control: Toggle(
                  value: on,
                  tooltip: 'Only $only sends messages on it',
                  onChanged: cannot
                      ? null
                      : (value) =>
                            unawaited(model.setOwnerOnly(account.name, value)),
                ),
              ),
              if (!account.own && !_removing) ...[
                const Hairline(),
                ActionRow(
                  'Remove this account',
                  onTap: model.saving
                      ? null
                      : () => setState(() => _removing = true),
                ),
              ],
            ],
          ),
        ),
        if (_removing) ...[
          const SizedBox(height: Space.s12),
          ConfirmAction(
            question: 'Remove ${account.label}’s account?',
            loss:
                'Marshal stops offering it. The folder with its sign-in is '
                'kept on ${widget.machine}.',
            confirmLabel: 'Remove the account',
            onConfirm: () => unawaited(model.remove(account.name)),
            onCancel: () => setState(() => _removing = false),
          ),
        ],
      ],
    );
  }

  Widget _belongs(BuildContext context) {
    final person = account.person;
    void set(String login) => unawaited(model.setPerson(account.name, login));
    final words = person.isEmpty ? 'Nobody' : person;
    return Menu(
      alignEnd: true,
      sheetTitle: 'Belongs to',
      choices: [
        MenuChoice(
          'Nobody',
          account.ownerOnly ? 'Also turns its limit off' : '',
          selected: person.isEmpty,
          onSelect: () => set(''),
        ),
        for (final login in model.people)
          MenuChoice(
            login,
            '',
            selected: login.toLowerCase() == person.toLowerCase(),
            onSelect: () => set(login),
          ),
        MenuChoice(
          'Another login',
          'Type the login of someone else',
          onSelect: () => unawaited(
            askText(
              context,
              title: 'Belongs to',
              label: 'Login',
              hint: 'sam@example.com',
              action: 'Save',
            ).then((login) {
              if (login != null) set(login);
            }),
          ),
        ),
      ],
      anchor: (context, toggle) => Btn(
        words,
        opens: true,
        semanticLabel: 'Belongs to: $words',
        onTap: model.saving ? null : toggle,
      ),
    );
  }

  Future<void> _rename(BuildContext context) async {
    final name = await askText(
      context,
      title: 'Name',
      label: 'Name',
      initial: account.label,
      action: 'Save',
    );
    if (name != null) await model.rename(account.name, name);
  }
}

/// One setting of an account: what it is, a line about it and its control.
class _Setting extends StatelessWidget {
  const _Setting({required this.title, required this.control, this.detail});

  final String title;
  final String? detail;
  final Widget control;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final words = Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(title, style: e.bodyStrong),
        if (detail case final detail?) ...[
          const SizedBox(height: Space.s2),
          Text(detail, style: e.small.tint(e.muted)),
        ],
      ],
    );
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s16,
        vertical: Space.s12,
      ),
      child: LayoutBuilder(
        builder: (context, constraints) => Row(
          children: [
            Expanded(child: words),
            const SizedBox(width: Space.s12),
            // At most half the row, so a long login leaves the words room.
            ConstrainedBox(
              constraints: BoxConstraints(maxWidth: constraints.maxWidth / 2),
              child: control,
            ),
          ],
        ),
      ),
    );
  }
}

/// The name and owner of an account being added.
class _AddForm extends StatefulWidget {
  const _AddForm({required this.model});

  final AgentAccountsModel model;

  @override
  State<_AddForm> createState() => _AddFormState();
}

class _AddFormState extends State<_AddForm> {
  final _name = TextEditingController();
  final _person = TextEditingController();

  @override
  void dispose() {
    _name.dispose();
    _person.dispose();
    super.dispose();
  }

  Future<void> _add() async {
    if (await widget.model.add(_name.text, _person.text) && mounted) {
      Navigator.of(context).pop();
    }
  }

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: widget.model,
    builder: (context, _) {
      final e = Ember.of(context);
      final model = widget.model;
      final people = model.people;
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Field(
            label: 'Name',
            hint: 'Sam',
            controller: _name,
            autofocus: true,
            onChanged: (_) => setState(() {}),
          ),
          const SizedBox(height: Space.s16),
          Field(
            label: 'Belongs to (optional)',
            hint: 'sam@example.com',
            controller: _person,
          ),
          if (people.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            Wrap(
              spacing: Space.s8,
              runSpacing: Space.s8,
              children: [
                for (final login in people)
                  Btn(login, onTap: () => setState(() => _person.text = login)),
              ],
            ),
          ],
          if (model.refusal case final refusal?) ...[
            const SizedBox(height: Space.s8),
            Text(refusal, style: e.small.tint(e.err)),
          ],
          const SizedBox(height: Space.s20),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              Btn.primary(
                model.saving ? 'Adding' : 'Add',
                onTap: model.saving || _name.text.trim().isEmpty
                    ? null
                    : () => unawaited(_add()),
              ),
              Btn('Cancel', onTap: () => Navigator.of(context).pop()),
            ],
          ),
        ],
      );
    },
  );
}

/// The steps to sign [account] in: the command to run on [machine], and a
/// check of whether it worked. Marshal never sees the login.
Future<void> showSignInSheet(
  BuildContext context, {
  required AgentAccountsModel model,
  required AccountView account,
  required String machine,
}) => Sheet.show<void>(
  context,
  Sheet(
    title: account.own
        ? 'Sign in to ${model.title}'
        : 'Sign in as ${account.label}',
    child: SignInSteps(model: model, account: account, machine: machine),
  ),
);

class SignInSteps extends StatefulWidget {
  const SignInSteps({
    super.key,
    required this.model,
    required this.account,
    required this.machine,
  });

  final AgentAccountsModel model;
  final AccountView account;
  final String machine;

  @override
  State<SignInSteps> createState() => _SignInStepsState();
}

class _SignInStepsState extends State<SignInSteps> {
  String? _answer;
  var _checking = false;

  Future<void> _check() async {
    setState(() {
      _checking = true;
      _answer = null;
    });
    final state = await widget.model.check(widget.account.name);
    if (!mounted) return;
    if (state == SignInState.signedIn) {
      Navigator.of(context).pop();
      return;
    }
    setState(() {
      _checking = false;
      _answer = state == SignInState.signedOut
          ? 'Not signed in yet.'
          : widget.model.checkFailure(widget.account.name) ??
                'Marshal could not tell.';
    });
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final account = widget.account;
    final machine = widget.machine;
    final command = widget.model.loginCommand(account.name);
    final who = account.own || account.mine
        ? null
        : widget.model.ownerName(account.name);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          '${widget.model.programName}’s own sign-in runs on $machine. '
          'Marshal never sees the login.',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s16),
        Text('1. Open a terminal on $machine and run', style: e.body),
        const SizedBox(height: Space.s8),
        Row(
          children: [
            Expanded(child: OutputBlock(text: command)),
            const SizedBox(width: Space.s8),
            Btn(
              'Copy',
              onTap: () =>
                  unawaited(Clipboard.setData(ClipboardData(text: command))),
            ),
          ],
        ),
        const SizedBox(height: Space.s16),
        Text(
          who == null
              ? '2. Follow the link it shows'
              : '2. $who follows the link it shows',
          style: e.body,
        ),
        const SizedBox(height: Space.s2),
        Text('It can be opened on any device.', style: e.small.tint(e.muted)),
        if (_answer case final answer?) ...[
          const SizedBox(height: Space.s12),
          Text(answer, style: e.small.tint(e.warn)),
        ],
        const SizedBox(height: Space.s20),
        Wrap(
          alignment: WrapAlignment.end,
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn.primary(
              _checking ? 'Checking' : 'Check sign-in',
              onTap: _checking ? null : () => unawaited(_check()),
            ),
            Btn('Later', onTap: () => Navigator.of(context).pop()),
          ],
        ),
      ],
    );
  }
}
