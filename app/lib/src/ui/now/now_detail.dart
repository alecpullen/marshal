import '../../model/age.dart';
import '../../model/factory_priority.dart' show PriorityInfo;
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../../model/work_item_model.dart' show ActivityEntry, WorkItemView;
import '../inbox/answerable_ask.dart' show AnswerAsk;
import '../kit/kit.dart';
import '../kit/press.dart';

/// The Now detail pane (Studio redesign D10): the selected entry's ask or
/// cause, its excerpt, its choices, its properties and its latest activity.
///
/// It draws the [WorkItemView] it is given (`WorkItemView.of`), or the ask the
/// row carries, and never reads a store itself. Every choice answers inline
/// where it is drawn; after an answer is sent, [onAnswered] selects the next
/// entry in the group, or the next group's first when that group is empty.
class NowDetail extends StatefulWidget {
  const NowDetail({
    super.key,
    required this.entry,
    required this.now,
    this.view,
    this.excerpt,
    this.properties,
    this.model,
    this.spend,
    this.onAnswer,
    this.onAnswered,
    this.onOpenFullPage,
    this.onOpenActivity,
  });

  final NowEntry entry;

  /// What a relative age is measured against.
  final DateTime now;

  /// The item's data as `WorkItemView.of` builds it; null for an ask.
  final WorkItemView? view;

  /// An excerpt override, when the host has one; otherwise the approval's
  /// command or the item's findings are drawn.
  final String? excerpt;

  /// A properties override, when the host has one; otherwise they are read from
  /// [view] and the entry's item.
  final List<Property>? properties;

  /// The model the item's worker runs, when known.
  final String? model;

  /// Today's spend for the item, when known ("$0.62").
  final String? spend;

  final AnswerAsk? onAnswer;

  /// Selects the next entry after an answer is sent.
  final VoidCallback? onAnswered;

  /// Opens the work item's page.
  final VoidCallback? onOpenFullPage;

  /// Opens the whole activity.
  final VoidCallback? onOpenActivity;

  @override
  State<NowDetail> createState() => _NowDetailState();
}

class _NowDetailState extends State<NowDetail> {
  final _reply = TextEditingController();
  bool _replying = false;
  bool _showAll = false;

  @override
  void didUpdateWidget(NowDetail oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.entry.host != widget.entry.host ||
        oldWidget.entry.id != widget.entry.id) {
      _replying = false;
      _showAll = false;
      _reply.clear();
    }
  }

  @override
  void dispose() {
    _reply.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return DetailPane(
      width: Layout.inspector,
      header: _header(context),
      body: _body(context),
    );
  }

  /// "Question from the implementer", "Approval" or "Stopped", in its status
  /// colour; *Open full page ↗* at the right; the title; project · host · age.
  Widget _header(BuildContext context) {
    final e = Ember.of(context);
    final entry = widget.entry;
    final where = entry.where;
    final age = entry.since == null
        ? null
        : relativeAge(entry.since!, widget.now);
    final meta = [
      if (where != null && where.isNotEmpty) where,
      if (age != null && age.isNotEmpty) age,
    ].join(' · ');
    final tone = entry.kind == NowGroupKind.stopped
        ? Status.failed
        : Status.needsYou;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Expanded(
              child: Text(
                _toneLabel(entry),
                maxLines: 2,
                overflow: TextOverflow.ellipsis,
                style: e.label.tint(tone.color(e)),
              ),
            ),
            if (widget.onOpenFullPage != null) ...[
              const SizedBox(width: Space.s8),
              _link(context, 'Open full page ↗', widget.onOpenFullPage!),
            ],
          ],
        ),
        const SizedBox(height: Space.s8),
        Text(entry.title, style: e.title),
        if (meta.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Text(meta, style: e.small.tint(e.muted)),
        ],
      ],
    );
  }

  /// The ask or cause, the excerpt, the choices, the properties and the
  /// latest activity, `Space.s16` apart.
  Widget _body(BuildContext context) {
    final parts = <Widget>[];
    final entry = widget.entry;
    final ask = entry.ask;
    if (entry.kind == NowGroupKind.stopped) {
      parts.add(_whyBlock(context));
    } else if (ask != null) {
      parts.add(_askCard(context, ask));
    }
    final excerpt = _excerptText();
    if (excerpt != null && excerpt.trim().isNotEmpty) {
      parts.add(_excerpt(context, excerpt));
    }
    // A stopped item's ask is its retry actions, which the WhyBlock above
    // already draws; the choices row is for a needs-you ask alone.
    final choices = entry.kind == NowGroupKind.stopped
        ? null
        : _choices(context, ask);
    if (choices != null) parts.add(choices);
    final reply = _replyField(context, ask);
    if (reply != null) parts.add(reply);
    final properties = _propertyList();
    if (properties.isNotEmpty) {
      parts.add(
        Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            const Label('Properties'),
            const SizedBox(height: Space.s8),
            PropertyList(properties: properties),
          ],
        ),
      );
    }
    final latest = _latest(context);
    if (latest != null) parts.add(latest);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final (index, part) in parts.indexed) ...[
          if (index > 0) const SizedBox(height: Space.s16),
          part,
        ],
      ],
    );
  }

  Widget _askCard(BuildContext context, inbox.Ask ask) => AskCard(
    kind: _kind(ask.kind),
    title: ask.title,
    body: ask.body.trim().isEmpty ? null : ask.body,
    waiting: ask.state == inbox.AskState.sending
        ? 'sending…'
        : relativeAge(ask.since, widget.now),
    waitingSince: ask.since.toLocal().toString(),
    source: ask.provenance,
    placement: AskPlacement.detail,
    actions: const [],
  );

  /// A stopped item's WhyBlock: the bridge's cause, its evidence excerpt and
  /// the item's retry actions (primary first).
  Widget _whyBlock(BuildContext context) {
    final entry = widget.entry;
    final view = widget.view;
    final reason = view?.decisionReason.trim() ?? '';
    final cause = reason.isNotEmpty ? reason : entry.sentence;
    final excerpt = _excerptText();
    final lines = excerpt == null ? const <String>[] : excerpt.split('\n');
    final more = lines.length > 8;
    final shown = more && !_showAll ? lines.take(8).toList() : lines;
    final retry = _stoppedActions(context);
    return WhyBlock(
      status: Status.failed,
      heading: 'Why it stopped',
      sentence: cause,
      excerpt: shown.isEmpty ? null : shown.join('\n'),
      actions: [
        if (more && !_showAll)
          AskAction('Show all', onTap: () => setState(() => _showAll = true)),
        ...retry,
      ],
    );
  }

  /// A stopped item's retry actions, as the work-item screen offers them:
  /// primary first.
  List<AskAction> _stoppedActions(BuildContext context) {
    final ask = widget.entry.ask;
    if (ask == null) return const [];
    final ordered = _ordered(ask.actions);
    return [
      for (final action in ordered)
        AskAction(
          action.label,
          primary: action.primary,
          note: action.note,
          onTap: () => _choose(context, ask, action),
        ),
    ];
  }

  /// The excerpt, truncated to 8 lines with *Show all* below it.
  Widget _excerpt(BuildContext context, String excerpt) {
    final lines = excerpt.split('\n');
    final more = lines.length > 8;
    final shown = more && !_showAll ? lines.take(8).toList() : lines;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        OutputBlock(text: shown.join('\n')),
        if (more && !_showAll) ...[
          const SizedBox(height: Space.s8),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Show all',
              onTap: () => setState(() => _showAll = true),
            ),
          ),
        ],
      ],
    );
  }

  /// Every choice the ask offers, as `Btn`s with the primary first.
  Widget? _choices(BuildContext context, inbox.Ask? ask) {
    if (ask == null) return null;
    final choices = [
      for (final action in ask.actions)
        if (action.kind != inbox.AskActionKind.reply) action,
    ];
    if (choices.isEmpty) return null;
    final ordered = _ordered(choices);
    return Wrap(
      spacing: Space.s8,
      runSpacing: Space.s8,
      children: [
        for (final action in ordered)
          action.primary
              ? Btn.primary(
                  action.label,
                  onTap: _enabled(ask, action)
                      ? () => _choose(context, ask, action)
                      : null,
                )
              : Btn(
                  action.label,
                  onTap: _enabled(ask, action)
                      ? () => _choose(context, ask, action)
                      : null,
                ),
      ],
    );
  }

  /// *Or answer in your own words*, a link that reveals a `Field`, when the
  /// ask takes text.
  Widget? _replyField(BuildContext context, inbox.Ask? ask) {
    if (ask == null || !_takesText(ask)) return null;
    if (!_replying) {
      return Align(
        alignment: Alignment.centerLeft,
        child: _link(
          context,
          'Or answer in your own words',
          () => setState(() => _replying = true),
        ),
      );
    }
    return Field(
      label: 'Your answer',
      controller: _reply,
      hint: 'What the agent should hear',
      enabled: ask.state != inbox.AskState.sending,
      onSubmitted: (_) => _sendReply(ask),
    );
  }

  void _sendReply(inbox.Ask ask) {
    final reply = ask.actions
        .where((action) => action.kind == inbox.AskActionKind.reply)
        .firstOrNull;
    if (reply == null) return;
    widget.onAnswer?.call(ask, reply, reply: _reply.text);
    widget.onAnswered?.call();
  }

  void _choose(BuildContext context, inbox.Ask ask, inbox.AskAction action) {
    if (action.kind == inbox.AskActionKind.open) {
      widget.onOpenFullPage?.call();
      return;
    }
    widget.onAnswer?.call(ask, action);
    widget.onAnswered?.call();
  }

  /// A choice that opens a place, or an ask being sent, is disabled.
  bool _enabled(inbox.Ask ask, inbox.AskAction action) =>
      action.kind == inbox.AskActionKind.open ||
      ask.state != inbox.AskState.sending;

  /// The properties: stage and round, priority, model, branch, PR and spend.
  List<Property> _propertyList() {
    final explicit = widget.properties;
    if (explicit != null) return explicit;
    final entry = widget.entry;
    final view = widget.view;
    final order = entry.order;
    final properties = <Property>[];
    final stage = entry.round ?? view?.stageWords;
    if (stage != null && stage.isNotEmpty) {
      properties.add(Property('Stage', stage));
    }
    if (view != null) {
      properties.add(Property('Priority', _priorityWords(view.priority)));
    }
    final model = widget.model;
    if (model != null && model.isNotEmpty) {
      properties.add(Property('Model', model, mono: true));
    }
    final branch = order?.item.branch ?? view?.targetBranch ?? '';
    if (branch.isNotEmpty) {
      properties.add(Property('Branch', branch, mono: true));
    }
    final number = view?.merge?.number ?? order?.item.pRs.lastOrNull?.number;
    if (number != null) {
      properties.add(Property('PR', '#$number', mono: true));
    }
    final spend = widget.spend;
    if (spend != null && spend.isNotEmpty) {
      properties.add(Property('Spend', spend, mono: true));
    }
    return properties;
  }

  /// The three newest activity lines, with their ages, and *All activity →*.
  Widget? _latest(BuildContext context) {
    final view = widget.view;
    if (view == null || view.activity.isEmpty) return null;
    final entries = view.activity.reversed.take(3).toList();
    final open = widget.onOpenActivity ?? widget.onOpenFullPage;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        const Label('Latest'),
        const SizedBox(height: Space.s8),
        for (final (index, entry) in entries.indexed) ...[
          if (index > 0) const SizedBox(height: Space.s8),
          _activityRow(context, entry),
        ],
        if (open != null) ...[
          const SizedBox(height: Space.s12),
          Align(
            alignment: Alignment.centerLeft,
            child: _link(context, 'All activity →', open),
          ),
        ],
      ],
    );
  }

  Widget _activityRow(BuildContext context, ActivityEntry entry) {
    final e = Ember.of(context);
    final at = entry.at;
    final age = at == null ? 'Unknown' : relativeAge(at, widget.now);
    final who = entry.who.trim();
    final text = entry.text.trim();
    final line = who.isEmpty
        ? text
        : '${who[0].toLowerCase()}${who.substring(1)} $text';
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        SizedBox(
          width: Space.s32,
          child: Text(
            age,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.monoSmall.tint(e.muted),
          ),
        ),
        const SizedBox(width: Space.s8),
        Expanded(child: Text(line, style: e.small)),
      ],
    );
  }

  /// "Question from the implementer", "Approval" or "Stopped".
  static String _toneLabel(NowEntry entry) {
    if (entry.kind == NowGroupKind.stopped) return 'Stopped';
    final ask = entry.ask;
    if (ask == null) return 'Needs you';
    return switch (ask.kind) {
      inbox.AskKind.question => 'Question from the implementer',
      inbox.AskKind.approval => 'Approval',
      inbox.AskKind.intake => 'Intake',
      inbox.AskKind.pull => 'Pull request',
      inbox.AskKind.reviewDraft => 'Review draft',
      inbox.AskKind.network => 'Network',
      inbox.AskKind.approvalDraft => 'Approval',
      inbox.AskKind.decision => 'Decision',
      inbox.AskKind.recovery => 'Stopped',
      inbox.AskKind.completion => 'Completion',
      inbox.AskKind.planChange => 'Plan change',
      inbox.AskKind.budgetPaused => 'Budget',
    };
  }

  /// The excerpt: the host's own, else an approval's command or the item's
  /// findings.
  String? _excerptText() {
    if (widget.excerpt != null) return widget.excerpt;
    final ask = widget.entry.ask;
    if (ask != null && ask.kind == inbox.AskKind.approval) {
      final body = ask.body.trim();
      if (body.startsWith(r'$')) return body;
      final title = ask.title.trim();
      return title.isEmpty ? null : '\$ $title';
    }
    final findings = widget.view?.findings ?? const [];
    if (findings.isNotEmpty) {
      return [
        for (final finding in findings) '${finding.title}: ${finding.detail}',
      ].join('\n');
    }
    return null;
  }

  static bool _takesText(inbox.Ask ask) =>
      ask.actions.any(
        (action) =>
            action.kind == inbox.AskActionKind.reply ||
            action.kind == inbox.AskActionKind.answer,
      ) ||
      (ask.questions.isNotEmpty && ask.questions.first.options.isEmpty);

  static List<inbox.AskAction> _ordered(List<inbox.AskAction> actions) => [
    ...actions.where((action) => action.primary),
    ...actions.where((action) => !action.primary),
  ];

  static String _priorityWords(PriorityInfo info) {
    if (!info.inherited) return info.effective.label;
    final donor = (info.inheritedFromTitle ?? info.inheritedFrom ?? '').trim();
    return donor.isEmpty
        ? '${info.effective.label} ↑'
        : '${info.effective.label} ↑ inherited from $donor';
  }

  static AskKind _kind(inbox.AskKind kind) => switch (kind) {
    inbox.AskKind.approval => AskKind.approval,
    inbox.AskKind.question => AskKind.question,
    inbox.AskKind.intake => AskKind.intake,
    inbox.AskKind.pull => AskKind.pull,
    inbox.AskKind.reviewDraft => AskKind.review,
    inbox.AskKind.network => AskKind.network,
    inbox.AskKind.approvalDraft => AskKind.approval,
    inbox.AskKind.decision => AskKind.decision,
    inbox.AskKind.recovery => AskKind.decision,
    inbox.AskKind.completion => AskKind.decision,
    inbox.AskKind.planChange => AskKind.decision,
    inbox.AskKind.budgetPaused => AskKind.budgetPaused,
  };

  /// A link: `small` `accent`, underlined, `fg` on hover.
  Widget _link(BuildContext context, String label, VoidCallback onTap) {
    final e = Ember.of(context);
    return Press(
      onTap: onTap,
      builder: (context, state) => Text(
        label,
        maxLines: 1,
        overflow: TextOverflow.ellipsis,
        style: e.small
            .tint(state.hovered ? e.fg : e.accent)
            .copyWith(decoration: TextDecoration.underline),
      ),
    );
  }
}
