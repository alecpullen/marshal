import '../../model/bots_model.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';
import 'automations_place.dart' show AutomationsTabs;
import 'review_draft_sheet.dart';

/// The Bots tab of Automations (F7 decision 4): every project's review bot and
/// CI fixer, each with its settings and what it has done lately.
///
/// The review bot's held reviews open in place, with Post, Edit, Send to the
/// author's agent and Discard. The CI fixer's rule — it never deletes, skips
/// or disables a test — is stated as text, not as a setting.
class BotsTab extends StatelessWidget {
  const BotsTab({
    super.key,
    required this.model,
    this.tabs,
    this.state,
    this.onOpenAgent,
  });

  final BotsModel model;

  /// The tab bar the section page draws; null when the tab is shown alone.
  final AutomationsTabs? tabs;

  /// The state the shell knows.
  final StateKind? state;

  /// Opens the agent a review or a fixer run names.
  final ValueChanged<String>? onOpenAgent;

  @override
  Widget build(BuildContext context) {
    return SectionPage<Bot>(
      title: 'Bots',
      subtitle: 'What reviews and fixes a pull request without you',
      model: model,
      tabs: tabs?.items,
      tabIndex: tabs?.index ?? 0,
      onTab: tabs?.onChanged,
      trailing: tabs?.trailing,
      state: state,
      emptyMessage:
          'A project with a review bot or a CI fixer lists it here, with its '
          'recent work.',
      group: (bot) => model.projectLabel(bot.project),
      detailTitle: (bot) => '${bot.name} · ${model.projectLabel(bot.project)}',
      row: (bot, onTap) => RowItem(
        name: bot.name,
        description: bot.repoID.isEmpty ? 'No repository named' : bot.repoID,
        value: bot.enabled ? bot.summary : 'Off',
        onTap: onTap,
      ),
      detail: (context, bot) => _BotDetail(
        model: model,
        bot: model.current(bot),
        onOpenAgent: onOpenAgent,
      ),
    );
  }
}

/// One bot's detail: its settings, what it has done, and — for the CI fixer —
/// the rule it keeps.
class _BotDetail extends StatefulWidget {
  const _BotDetail({required this.model, required this.bot, this.onOpenAgent});

  final BotsModel model;
  final Bot bot;

  /// Opens the agent a review or a fixer run names.
  final ValueChanged<String>? onOpenAgent;

  @override
  State<_BotDetail> createState() => _BotDetailState();
}

class _BotDetailState extends State<_BotDetail> {
  /// The held review open in place, by id: read from the bot on every build so
  /// an edit or a post shows at once. Null shows the bot itself.
  String? _openDraftID;

  /// The CI fixer run open in place, by id. Null shows the bot itself.
  String? _openRunID;

  ReviewDraft? _draftByID(String? id) {
    for (final draft in widget.bot.drafts) {
      if (draft.id == id) return draft;
    }
    return null;
  }

  CIHistory? _runByID(String? id) {
    for (final run in widget.bot.history) {
      if (run.id == id) return run;
    }
    return null;
  }

  @override
  Widget build(BuildContext context) {
    final draft = _draftByID(_openDraftID);
    if (draft != null) {
      return ReviewDraftView(
        model: widget.model,
        draft: draft,
        onOpenAgent: widget.onOpenAgent,
        onClose: () => setState(() => _openDraftID = null),
      );
    }
    final run = _runByID(_openRunID);
    if (run != null) {
      return _CIRunDetail(
        model: widget.model,
        run: run,
        onOpenAgent: widget.onOpenAgent,
        onClose: () => setState(() => _openRunID = null),
      );
    }
    final e = Ember.of(context);
    final bot = widget.bot;
    final review = bot.kind == BotKind.review;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (review)
          _ReviewForm(model: widget.model, bot: bot)
        else ...[
          _FixerForm(model: widget.model, bot: bot),
          const SizedBox(height: Space.s16),
          Text(
            'It never deletes, skips or disables a test. A failing check is '
            'reproduced, the cause fixed, and the suite run again.',
            style: e.body,
          ),
        ],
        const SizedBox(height: Space.s20),
        if (review)
          ..._drafts(context, bot.drafts)
        else
          ..._history(context, bot.history),
      ],
    );
  }

  /// The review bot's held reviews: one row each.
  List<Widget> _drafts(BuildContext context, List<ReviewDraft> drafts) {
    final e = Ember.of(context);
    if (drafts.isEmpty) {
      return [
        Text('No review is waiting on you.', style: e.small.tint(e.muted)),
      ];
    }
    return [
      Label('Waiting on you', count: drafts.length),
      const SizedBox(height: Space.s8),
      Rows([
        for (final draft in drafts)
          RowItem(
            name: draft.title ?? 'Pull request #${draft.number}',
            description:
                '${draft.repoID} #${draft.number} · '
                '${draft.findings.length} '
                '${draft.findings.length == 1 ? 'finding' : 'findings'}',
            value: '${widget.model.ageLabel(draft.createdAt)} ago',
            onTap: () => setState(() => _openDraftID = draft.id),
          ),
      ]),
    ];
  }

  /// The CI fixer's recent runs, newest first.
  List<Widget> _history(BuildContext context, List<CIHistory> history) {
    final e = Ember.of(context);
    if (history.isEmpty) {
      return [
        Text('It has not fixed a check yet.', style: e.small.tint(e.muted)),
      ];
    }
    return [
      Label('Recent runs', count: history.length),
      const SizedBox(height: Space.s8),
      Rows([
        for (final run in history)
          RowItem(
            name: run.check,
            description:
                '${run.branch ?? run.sha} · ${run.status}'
                '${run.reason == null || run.reason!.isEmpty ? '' : ' · ${run.reason}'}'
                '${run.costUSD > 0 ? ' · \$${run.costUSD.toStringAsFixed(2)}' : ''}',
            value: '${widget.model.ageLabel(run.createdAt)} ago',
            onTap: () => setState(() => _openRunID = run.id),
          ),
      ]),
    ];
  }
}

/// One CI fixer run in place: what it fixed, where it went, what it cost and
/// the agent it ran on. It is drawn inside the bot's own detail rather than in
/// a second sheet (design-system.md §5), so [onClose] returns to the bot.
class _CIRunDetail extends StatelessWidget {
  const _CIRunDetail({
    required this.model,
    required this.run,
    required this.onClose,
    this.onOpenAgent,
  });

  final BotsModel model;
  final CIHistory run;
  final VoidCallback onClose;

  /// Opens the agent the run names.
  final ValueChanged<String>? onOpenAgent;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final agentID = run.agentID;
    final prurl = run.prurl;
    final reason = run.reason;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Back to the bot', onTap: onClose),
        ),
        const SizedBox(height: Space.s16),
        Text('${run.check} · ${run.status}', style: e.title),
        const SizedBox(height: Space.s4),
        Text(
          '${run.repoID} · ${model.ageLabel(run.createdAt)} ago',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s16),
        Rows([
          RowItem(name: 'Repository', description: run.repoID),
          RowItem(name: 'Branch', description: run.branch ?? run.sha),
          RowItem(name: 'Commit', description: run.sha),
          RowItem(name: 'Status', description: run.status),
          if (reason != null && reason.isNotEmpty)
            RowItem(name: 'Reason', description: reason),
          if (run.pushed == true)
            RowItem(name: 'Delivery', description: 'Pushed to branch')
          else if (prurl != null && prurl.isNotEmpty)
            RowItem(name: 'Delivery', description: prurl),
          if (run.costUSD > 0)
            RowItem(
              name: 'Cost',
              description: '\$${run.costUSD.toStringAsFixed(2)}',
            ),
          RowItem(
            name: 'Ran',
            description: '${model.ageLabel(run.createdAt)} ago',
          ),
        ]),
        if (agentID != null && agentID.isNotEmpty && onOpenAgent != null) ...[
          const SizedBox(height: Space.s16),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn('Open agent', onTap: () => onOpenAgent!(agentID)),
          ),
        ],
      ],
    );
  }
}

/// One switch of a bot's settings: a row that says On or Off and changes it.
RowItem _toggle(
  String name,
  String description, {
  required bool on,
  required VoidCallback onTap,
}) => RowItem(
  name: name,
  description: description,
  value: on ? 'On' : 'Off',
  onTap: onTap,
);

/// What was typed as a comma-separated list, without its blanks.
List<String> _listOf(String typed) => [
  for (final part in typed.split(','))
    if (part.trim().isNotEmpty) part.trim(),
];

String _typed(List<String>? values) => (values ?? const []).join(', ');

/// Turning a bot on or off. One turned on with no repository takes the one the
/// project's issues come from, which the person still sees before saving.
void _switch(BotsModel model, Bot bot) {
  final on = !bot.enabled;
  model.change(
    bot.change(
      enabled: on,
      repoID: on && bot.repoID.isEmpty
          ? model.suggestedRepo(bot.project)
          : null,
    ),
  );
}

/// The repository a bot acts on, and what stands in the way of it doing so.
class _Repository extends StatelessWidget {
  const _Repository({required this.model, required this.bot});

  final BotsModel model;
  final Bot bot;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final rival = model.rivalOf(bot);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text('Repository', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        if (model.repositories.isEmpty)
          Text(
            'No connected repository names its forge. Connect one in '
            'Settings, under Connections.',
            style: e.body,
          )
        else
          Menu(
            choices: [
              for (final repo in model.repositories)
                MenuChoice(
                  repo.id,
                  repo.url,
                  onSelect: () => model.change(bot.change(repoID: repo.id)),
                ),
            ],
            anchor: (context, toggle) => Btn(
              bot.repoID.isEmpty ? 'Choose a repository' : bot.repoID,
              onTap: toggle,
            ),
          ),
        if (rival != null) ...[
          const SizedBox(height: Space.s8),
          Text(
            '${model.projectLabel(rival)} has this bot on for the same '
            'repository. Only one of them runs.',
            style: e.small.tint(e.muted),
          ),
        ],
      ],
    );
  }
}

/// The review bot's settings. Every change is an edit of the model's open
/// item, so Save is the shared one and leaving asks about it.
class _ReviewForm extends StatefulWidget {
  const _ReviewForm({required this.model, required this.bot});

  final BotsModel model;
  final Bot bot;

  @override
  State<_ReviewForm> createState() => _ReviewFormState();
}

class _ReviewFormState extends State<_ReviewForm> {
  late final _labels = TextEditingController(
    text: _typed(widget.bot.review.labels),
  );
  late final _authors = TextEditingController(
    text: _typed(widget.bot.review.authors),
  );

  @override
  void dispose() {
    _labels.dispose();
    _authors.dispose();
    super.dispose();
  }

  void _hold(String severity) {
    final held = widget.bot.review.holdSeverities ?? const [];
    widget.model.change(
      widget.bot.change(
        holdSeverities: held.contains(severity)
            ? [
                for (final other in held)
                  if (other != severity) other,
              ]
            : [...held, severity],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final model = widget.model;
    final bot = widget.bot;
    final review = bot.review;
    final held = review.holdSeverities ?? const [];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Rows([
          _toggle(
            'Review pull requests',
            'An agent reviews each one that matches',
            on: review.enabled,
            onTap: () => _switch(model, bot),
          ),
          _toggle(
            'Skip drafts',
            'Leave a draft pull request alone',
            on: review.skipDrafts,
            onTap: () =>
                model.change(bot.change(skipDrafts: !review.skipDrafts)),
          ),
          _toggle(
            'Post on its own',
            'Off holds every review for you',
            on: review.autoPost,
            onTap: () => model.change(bot.change(autoPost: !review.autoPost)),
          ),
        ]),
        const SizedBox(height: Space.s16),
        _Repository(model: model, bot: bot),
        const SizedBox(height: Space.s16),
        Field(
          label: 'Only with one of these labels',
          controller: _labels,
          hint: 'Any label',
          onChanged: (typed) =>
              model.change(bot.change(labels: _listOf(typed))),
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Only by these authors',
          controller: _authors,
          hint: 'Any author',
          onChanged: (typed) =>
              model.change(bot.change(authors: _listOf(typed))),
        ),
        if (review.autoPost) ...[
          const SizedBox(height: Space.s16),
          Label('Hold a review that finds'),
          const SizedBox(height: Space.s8),
          Rows([
            for (final (severity, description) in const [
              ('blocking', 'Must change before it merges'),
              ('should-fix', 'Worth changing'),
              ('nit', 'A small thing'),
            ])
              _toggle(
                severity,
                description,
                on: held.contains(severity),
                onTap: () => _hold(severity),
              ),
          ]),
        ],
      ],
    );
  }
}

/// The CI fixer's settings, edited as the review bot's are.
class _FixerForm extends StatefulWidget {
  const _FixerForm({required this.model, required this.bot});

  final BotsModel model;
  final Bot bot;

  @override
  State<_FixerForm> createState() => _FixerFormState();
}

class _FixerFormState extends State<_FixerForm> {
  late final _branches = TextEditingController(
    text: _typed(widget.bot.fixer.branches),
  );
  late final _pushBranches = TextEditingController(
    text: _typed(widget.bot.fixer.pushBranches),
  );
  late final _minutes = TextEditingController(text: widget.bot.minutes);
  late final _spend = TextEditingController(text: widget.bot.spend);

  @override
  void dispose() {
    _branches.dispose();
    _pushBranches.dispose();
    _minutes.dispose();
    _spend.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final model = widget.model;
    final bot = widget.bot;
    final fixer = bot.fixer;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Rows([
          _toggle(
            'Fix failed checks',
            'An agent fixes a check that fails on a watched branch',
            on: fixer.enabled,
            onTap: () => _switch(model, bot),
          ),
          _toggle(
            'Push a fix straight to its branch',
            'Off opens a pull request for every fix',
            on: fixer.push,
            onTap: () => model.change(bot.change(push: !fixer.push)),
          ),
          _toggle(
            'Automatic fixing',
            'Fix this project’s own Marshal pull requests without being asked',
            on: bot.autoFix,
            onTap: () => model.change(bot.change(autoFix: !bot.autoFix)),
          ),
        ]),
        const SizedBox(height: Space.s16),
        _Repository(model: model, bot: bot),
        const SizedBox(height: Space.s16),
        Field(
          label: 'Branches to watch',
          controller: _branches,
          hint: 'main, release/*',
          onChanged: (typed) =>
              model.change(bot.change(branches: _listOf(typed))),
        ),
        if (fixer.push) ...[
          const SizedBox(height: Space.s12),
          Field(
            label: 'Branches a fix may be pushed to',
            controller: _pushBranches,
            hint: 'release/*',
            onChanged: (typed) =>
                model.change(bot.change(pushBranches: _listOf(typed))),
          ),
        ],
        const SizedBox(height: Space.s12),
        Field(
          label: 'Time limit, in minutes',
          controller: _minutes,
          hint: 'No limit',
          onChanged: (typed) => model.change(bot.change(minutes: typed)),
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Spend limit, in dollars',
          controller: _spend,
          hint: 'No limit',
          onChanged: (typed) => model.change(bot.change(spend: typed)),
        ),
      ],
    );
  }
}
