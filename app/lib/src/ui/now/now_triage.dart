import 'dart:math' as math;

import 'package:flutter/widgets.dart';

import '../../model/age.dart';
import '../../model/inbox_model.dart' as inbox;
import '../../model/now_model.dart';
import '../../model/triage_model.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../inbox/answerable_ask.dart' show askKindOf;
import '../kit/kit.dart';
import '../kit/press.dart';
import 'now_asks.dart';
import 'now_list.dart' show nowSentenceOf;

/// The card for [entry], shared by the deck and Now's Triage view.
TriageCard triageCardOf(
  BuildContext context,
  NowEntry entry, {
  required DateTime now,
  required NowAskDesk desk,
  required TriageModel model,
  double? minHeight,
}) {
  final e = Ember.of(context);
  final ask = entry.ask;
  final stopped = entry.kind == NowGroupKind.stopped;
  final eyebrow = [
    stopped
        ? 'Stopped'
        : ask != null
        ? askKindOf(ask.kind).word
        : 'Needs you',
    if (ask?.state == inbox.AskState.sending) 'sending',
  ].join(' · ');
  final title = stopped ? entry.sentence : (ask?.title ?? entry.title);
  final contextParts = <String>[
    if (entry.title.trim().isNotEmpty && entry.title.trim() != title.trim())
      entry.title.trim(),
    if ((entry.where ?? '').trim().isNotEmpty) entry.where!.trim(),
  ];
  final approval = ask?.kind == inbox.AskKind.approval;
  final rawBody = ask?.body.trim() ?? '';
  final body = approval || rawBody.isEmpty ? null : ask!.body;
  final detailParts = <Widget>[];
  if (approval && rawBody.isNotEmpty) {
    detailParts.add(OutputBlock(text: _firstLines(rawBody, 6)));
  }
  if (ask?.state == inbox.AskState.failed) {
    detailParts.add(Text(nowSentenceOf(entry), style: e.small.tint(e.err)));
  }
  final detail = detailParts.isEmpty
      ? null
      : Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (var i = 0; i < detailParts.length; i++) ...[
              if (i > 0) const SizedBox(height: Space.s8),
              detailParts[i],
            ],
          ],
        );
  final offered = desk.deckActions(context, entry);
  AskAction wrap(AskAction action) => AskAction(
    action.label,
    primary: action.primary,
    destructive: action.destructive,
    needsTap: action.needsTap,
    note: action.note,
    onTap: action.onTap == null
        ? null
        : () {
            model.acted(entry);
            action.onTap!();
          },
  );
  final actions = [for (final action in offered.choices) wrap(action)];
  final footer = <AskAction>[
    if (offered.words != null)
      AskAction(
        'Answer in words',
        onTap: () {
          model.acted(entry);
          offered.words!();
        },
      ),
    AskAction(
      'Skip for now',
      onTap: () {
        model.acted(entry);
        model.skip();
      },
    ),
  ];
  return TriageCard(
    eyebrow: eyebrow,
    age: entry.since == null ? '' : relativeAge(entry.since!, now),
    // The exact time behind the relative age (T6); none when no time is known.
    ageTip: entry.since == null ? null : exactTimeLabel(entry.since!),
    context: contextParts.join(' · '),
    title: title,
    body: body,
    detail: detail,
    actions: actions,
    footer: footer,
    minHeight: minHeight,
    status: stopped || ask?.state == inbox.AskState.failed
        ? Status.failed
        : Status.needsYou,
  );
}

String _firstLines(String text, int count) =>
    text.split('\n').take(count).join('\n');

/// The deck across the screen (T2).
class TriagePage extends StatelessWidget {
  const TriagePage({
    super.key,
    required this.model,
    required this.desk,
    required this.groups,
    required this.now,
    required this.onBack,
    required this.onFullItem,
    this.state,
  });

  final TriageModel model;
  final NowAskDesk desk;
  final List<NowGroup> groups;
  final DateTime now;
  final VoidCallback? onBack;
  final ValueChanged<NowEntry>? onFullItem;

  /// Loading, an error or an unreachable fleet, instead of the deck.
  final Widget? state;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final entry = model.current;
    final hasFullItem =
        entry != null &&
        (entry.order != null || entry.ask?.thread != null) &&
        onFullItem != null;
    final header = Padding(
      padding: const EdgeInsets.fromLTRB(Space.s8, Space.s4, Space.s16, 0),
      child: Row(
        children: [
          if (onBack != null) BackLink('Now', onTap: onBack!),
          const Spacer(),
          if (hasFullItem) Btn('Full item', onTap: () => onFullItem!(entry)),
        ],
      ),
    );
    if (state != null) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          header,
          Expanded(
            child: Padding(
              padding: const EdgeInsets.all(Space.s16),
              child: state!,
            ),
          ),
        ],
      );
    }
    if (entry == null) {
      final summary = nowSummary([
        for (final group in groups)
          if (group.kind == NowGroupKind.running ||
              group.kind == NowGroupKind.ready)
            group,
      ]);
      return SingleChildScrollView(
        padding: const EdgeInsets.all(Space.s16),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            const StateMessage.empty(message: 'All clear'),
            if (summary.isNotEmpty) ...[
              const SizedBox(height: Space.s8),
              Text(summary, style: e.small.tint(e.muted)),
            ],
            const SizedBox(height: Space.s16),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn('Back to Now', onTap: onBack),
            ),
          ],
        ),
      );
    }
    final notice = model.notice;
    final position = model.deck.indexWhere(
      (each) => each.host == entry.host && each.id == entry.id,
    );
    final total = model.deck.length;
    final hasNext = position >= 0 && position < total - 1;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        header,
        if (notice != null)
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s20,
              Space.s4,
              Space.s16,
              0,
            ),
            child: Text(notice, style: e.small.tint(e.muted)),
          ),
        Expanded(
          child: LayoutBuilder(
            builder: (context, box) {
              final headerHeight = _deckHeaderHeight(context) + Space.s12;
              final lip = hasNext ? Space.s12 : 0.0;
              final minHeight = math.max(
                0.0,
                box.maxHeight - headerHeight - lip,
              );
              return SingleChildScrollView(
                padding: const EdgeInsets.symmetric(horizontal: Space.s16),
                child: TriageDeck(
                  position: position < 0 ? 1 : position + 1,
                  total: total,
                  next: hasNext ? const SizedBox(height: Space.s12) : null,
                  onNext: model.next,
                  onPrevious: model.previous,
                  card: triageCardOf(
                    context,
                    entry,
                    now: now,
                    desk: desk,
                    model: model,
                    minHeight: minHeight,
                  ),
                ),
              );
            },
          ),
        ),
      ],
    );
  }

  double _deckHeaderHeight(BuildContext context) {
    final e = Ember.of(context);
    final painter = TextPainter(
      text: TextSpan(text: 'Needs you · 1 of 4', style: e.label),
      textDirection: Directionality.of(context),
      textScaler: MediaQuery.textScalerOf(context),
      maxLines: 1,
    )..layout();
    return painter.height + Space.s12;
  }
}

/// Now's Triage view, under its title (T3).
class NowTriageView extends StatelessWidget {
  const NowTriageView({
    super.key,
    required this.model,
    required this.desk,
    required this.groups,
    required this.now,
    required this.downHosts,
    required this.onOpen,
    required this.onList,
  });

  final TriageModel model;
  final NowAskDesk desk;
  final List<NowGroup> groups;
  final DateTime now;
  final List<String> downHosts;

  /// Opens the deck at an entry.
  final ValueChanged<NowEntry> onOpen;

  /// Goes back to the list.
  final VoidCallback onList;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final entry = model.current;
    final upcoming = model.upNext;
    final said = nowSummary([
      for (final group in groups)
        if (group.kind == NowGroupKind.running ||
            group.kind == NowGroupKind.ready)
          group,
    ]);
    final parts = <String>[
      if (said.isNotEmpty) ...said.split(' \u00B7 '),
      for (final host in downHosts) '$host down',
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Padding(
          padding: const EdgeInsets.symmetric(horizontal: Space.s16),
          child: entry == null
              ? const StateMessage.empty(message: 'Nothing needs you')
              : TriageDeck(
                  position: model.index + 1,
                  total: model.deck.length,
                  card: triageCardOf(
                    context,
                    entry,
                    now: now,
                    desk: desk,
                    model: model,
                  ),
                  onNext: model.next,
                  onPrevious: model.previous,
                ),
        ),
        if (entry != null && upcoming.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: Space.s16),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text('Up next', style: e.label.tint(e.muted)),
                const SizedBox(height: Space.s8),
                Surface(
                  padding: EdgeInsets.zero,
                  child: Column(
                    children: [
                      for (final (index, item) in upcoming.indexed) ...[
                        if (index > 0) const Hairline(),
                        _upNextRow(context, item),
                      ],
                    ],
                  ),
                ),
              ],
            ),
          ),
        ],
        if (parts.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: Space.s16),
            child: Surface.flush(
              onTap: onList,
              child: Padding(
                padding: const EdgeInsets.all(Space.s12),
                child: Row(
                  children: [
                    Expanded(
                      child: Text.rich(
                        TextSpan(
                          children: [
                            for (final (index, part) in parts.indexed) ...[
                              if (index > 0)
                                TextSpan(
                                  text: ' \u00B7 ',
                                  style: e.small.tint(e.muted),
                                ),
                              TextSpan(
                                text: part,
                                style: e.small.tint(
                                  part.endsWith('down') ? e.err : e.muted,
                                ),
                              ),
                            ],
                          ],
                        ),
                      ),
                    ),
                    Icon(
                      Glyphs.chevron_right,
                      size: Sizes.iconRow,
                      color: e.muted,
                    ),
                  ],
                ),
              ),
            ),
          ),
        ],
        const SizedBox(height: Space.s16),
      ],
    );
  }

  Widget _upNextRow(BuildContext context, NowEntry entry) {
    final e = Ember.of(context);
    final stopped = entry.kind == NowGroupKind.stopped;
    final ask = entry.ask;
    final word = stopped
        ? 'Stopped'
        : ask != null
        ? askKindOf(ask.kind).word
        : 'Needs you';
    return Press(
      onTap: () => onOpen(entry),
      builder: (context, state) => Padding(
        padding: const EdgeInsets.symmetric(
          horizontal: Space.s12,
          vertical: Space.s12,
        ),
        child: Row(
          children: [
            Container(
              width: Dot.size,
              height: Dot.size,
              decoration: BoxDecoration(
                shape: BoxShape.circle,
                color: stopped ? e.err : e.warn,
              ),
            ),
            const SizedBox(width: Space.s8),
            Expanded(child: CutText(entry.title, maxLines: 1, style: e.body)),
            const SizedBox(width: Space.s8),
            Text(word, style: e.caption.tint(stopped ? e.err : e.warn)),
          ],
        ),
      ),
    );
  }
}
