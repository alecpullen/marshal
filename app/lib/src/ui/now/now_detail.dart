import '../../model/age.dart';
import '../../model/factory_priority.dart' show PriorityInfo;
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../../model/work_item_model.dart'
    show ActivityEntry, WorkItemView, exactTimeLabel;
import '../kit/kit.dart';
import '../kit/press.dart';

/// The Now detail pane (Studio redesign D10): the selected entry's ask or
/// cause, its excerpt, its choices, its properties and its latest activity.
///
/// It draws the [WorkItemView] it is given (`WorkItemView.of`) and never reads
/// a store itself. The ask and its answers are the [card] the place builds from
/// the one set of ask rules (a work item's `ItemAsks`, or an inbox ask's
/// `AnswerableAsk`), so a choice here does what it does on the item's page and
/// in the Inbox; the pane draws no second implementation of them.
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
    this.card,
    this.cardHasReason = false,
    this.width = Layout.inspector,
    this.onClose,
    this.onOpenFullPage,
    this.onOpenActivity,
    this.label,
    this.tone,
  });

  final NowEntry entry;

  /// What the header's status word says, when the entry's kind and ask would
  /// not say it: Work's pane words a running or queued item by who has its
  /// next move. Null leaves the word to the entry.
  final String? label;

  /// The status colour of [label]. Null is the entry's own.
  final Status? tone;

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

  /// The ask and its answers, as the place builds them, or null when the entry
  /// has none to answer here.
  final Widget? card;

  /// Whether [card] is the one box that also says why the item stopped, so the
  /// pane draws no second *Why it stopped* box.
  final bool cardHasReason;

  /// The pane's width: the inspector's, or the window's when it covers a phone.
  final double width;

  /// Closes the pane when it covers the list.
  final VoidCallback? onClose;

  /// Opens the work item's page.
  final VoidCallback? onOpenFullPage;

  /// Opens the whole activity.
  final VoidCallback? onOpenActivity;

  @override
  State<NowDetail> createState() => _NowDetailState();
}

class _NowDetailState extends State<NowDetail> {
  bool _showAll = false;

  @override
  void didUpdateWidget(NowDetail oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.entry.host != widget.entry.host ||
        oldWidget.entry.id != widget.entry.id) {
      _showAll = false;
    }
  }

  @override
  Widget build(BuildContext context) {
    return DetailPane(
      width: widget.width,
      onClose: widget.onClose,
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
    final tone =
        widget.tone ??
        (entry.kind == NowGroupKind.stopped ? Status.failed : Status.needsYou);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Row(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Expanded(
              child: CutText(
                widget.label ?? _toneLabel(entry),
                maxLines: 2,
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
          // The exact time behind the age in the meta line (T6).
          if (entry.since case final since?)
            Tip(
              message: exactTimeLabel(since),
              child: Text(meta, style: e.small.tint(e.muted)),
            )
          else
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
    final card = widget.card;
    final excerpt = _excerptText();
    if (entry.kind == NowGroupKind.stopped && !widget.cardHasReason) {
      // The cause, its evidence and nothing to press: the item's own cards
      // (when it has any) carry the decisions.
      parts.add(_whyBlock(context));
    } else if (excerpt != null && excerpt.trim().isNotEmpty) {
      parts.add(_excerpt(context, excerpt));
    }
    if (card != null) parts.add(card);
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
    return WhyBlock(
      status: Status.failed,
      heading: 'Why it stopped',
      sentence: cause,
      excerpt: shown.isEmpty ? null : shown.join('\n'),
      actions: [
        if (more && !_showAll)
          AskAction('Show all', onTap: () => setState(() => _showAll = true)),
      ],
    );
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

  /// The properties: stage and round, priority, model, branch, PR and spend.
  List<Property> _propertyList() {
    final explicit = widget.properties;
    if (explicit != null) return explicit;
    final entry = widget.entry;
    final view = widget.view;
    final order = entry.order;
    final properties = <Property>[];
    final stage =
        entry.round ??
        (entry.kind == NowGroupKind.stopped
            ? view?.stageName
            : view?.stageWords);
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
    // The compact age: "5h", not "5h 30m", so the column never cuts it.
    final age = at == null ? '?' : relativeAge(at, widget.now).split(' ').first;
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
          child: at == null
              ? Text(
                  age,
                  maxLines: 1,
                  softWrap: false,
                  style: e.monoSmall.tint(e.muted),
                )
              : Tip(
                  message: exactTimeLabel(at),
                  child: Text(
                    age,
                    maxLines: 1,
                    softWrap: false,
                    style: e.monoSmall.tint(e.muted),
                  ),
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
      inbox.AskKind.plans => 'Plans ready',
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

  static String _priorityWords(PriorityInfo info) {
    if (!info.inherited) return info.effective.label;
    final donor = (info.inheritedFromTitle ?? info.inheritedFrom ?? '').trim();
    return donor.isEmpty
        ? '${info.effective.label} ↑'
        : '${info.effective.label} ↑ inherited from $donor';
  }

  /// A link: `small` `accent`, underlined, `fg` on hover.
  Widget _link(BuildContext context, String label, VoidCallback onTap) {
    final e = Ember.of(context);
    return Press(
      onTap: onTap,
      builder: (context, state) => CutText(
        label,
        maxLines: 1,
        style: e.small
            .tint(state.hovered ? e.fg : e.accent)
            .copyWith(decoration: TextDecoration.underline),
      ),
    );
  }
}
