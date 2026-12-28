import 'dart:async';

import '../../model/inference_model.dart';
import '../../model/order_model.dart';
import '../../model/usage_model.dart';
import '../inference/inference_button.dart';
import '../kit/kit.dart';
import 'ask_text.dart';
import 'order_add_sheet.dart';

/// Settings' *Inference* page (priority routing, "One Inference panel and
/// page"): *Usage*, what the plans and the tokens came to, and *Order*, which
/// provider work goes to.
class InferenceSection extends StatelessWidget {
  const InferenceSection({
    super.key,
    required this.model,
    required this.usage,
    required this.order,
    this.host = '',
    this.state,
  });

  final InferenceModel model;
  final UsageModel usage;
  final OrderModel order;
  final String host;

  /// The state the shell knows, when it knows more than the models do.
  final StateKind? state;

  @override
  Widget build(BuildContext context) => _OnOpen(
    // Each visit reads the tokens and the lists again.
    onOpen: () {
      unawaited(usage.load());
      unawaited(order.load());
      // The states on the Order tab are only as new as the health report.
      unawaited(model.refresh());
    },
    child: _page(context),
  );

  Widget _page(BuildContext context) => ListenableBuilder(
    listenable: Listenable.merge([model, model.tab, usage, order]),
    builder: (context, _) {
      final tab = model.tab.value;
      return PageBody(
        title: 'Inference',
        width: PageWidth.list,
        children: [
          Tabs(
            tabs: const [TabItem('Usage'), TabItem('Order')],
            index: tab,
            onChanged: (next) => model.tab.value = next,
          ),
          const SizedBox(height: Space.s20),
          ..._content(context, tab),
        ],
      );
    },
  );

  List<Widget> _content(BuildContext context, int tab) {
    void retry() {
      unawaited(tab == 0 ? usage.load() : order.load());
      unawaited(model.open());
    }

    final again = StateAction('Try again', onTap: retry);
    switch (state) {
      case StateKind.loading:
        return const [StateMessage.loading(lines: 3)];
      case StateKind.empty:
        return [
          StateMessage.empty(
            message: 'No provider is set up on this host yet.',
            action: again,
          ),
        ];
      case StateKind.error:
        return [
          StateMessage.error(
            message:
                (tab == 0 ? usage.error : order.error) ??
                'This page could not be read.',
            retry: again,
          ),
        ];
      case StateKind.unauthorized:
        return const [StateMessage.unauthorized()];
      case StateKind.unavailable:
        return [
          StateMessage.unavailable(
            host: host.isEmpty ? 'The daemon' : host,
            lastSeen: 'a minute',
            action: again,
          ),
        ];
      case StateKind.planned:
        return const [
          StateMessage.planned(
            name: 'Inference',
            note: 'This host does not report it yet.',
          ),
        ];
      case StateKind.stale:
        return [
          const StateMessage.stale(age: 'a minute'),
          const SizedBox(height: Space.s16),
          ...(tab == 0 ? _usage(context) : _order(context)),
        ];
      case null:
        return tab == 0 ? _usage(context) : _order(context);
    }
  }

  // Usage.

  List<Widget> _usage(BuildContext context) => [
    const Label('Plans'),
    const SizedBox(height: Space.s8),
    ..._plans(context),
    const SizedBox(height: Space.s32),
    ..._tokens(context),
  ];

  List<Widget> _plans(BuildContext context) {
    final e = Ember.of(context);
    final plans = model.usage;
    final all = model.providersOn(host);
    final used = [
      for (final p in all)
        if (p.inUse) p,
    ];
    final unused = [
      for (final p in all)
        if (!p.inUse) p,
    ];
    if (all.isEmpty) {
      if (!plans.loaded) return const [StateMessage.loading(lines: 3)];
      final error = plans.error;
      return [
        error != null && error.isNotEmpty
            ? StateMessage.error(
                message: error,
                retry: StateAction(
                  'Try again',
                  onTap: () => unawaited(model.open()),
                ),
              )
            : const StateMessage.empty(message: 'No provider is set up yet.'),
      ];
    }
    return [
      if (plans.stale) ...[
        StateMessage.stale(age: plans.oldestAge ?? 'a while'),
        const SizedBox(height: Space.s12),
      ],
      LayoutBuilder(
        builder: (context, constraints) {
          final two = constraints.maxWidth >= Layout.pageList / 2 + Space.s32;
          final width = two
              ? (constraints.maxWidth - Space.s12) / 2
              : constraints.maxWidth;
          return Wrap(
            spacing: Space.s12,
            runSpacing: Space.s12,
            children: [
              for (final p in used)
                SizedBox(
                  width: width,
                  child: _UsageProvider(
                    key: ValueKey('${p.host}/${p.id}'),
                    provider: p,
                    model: model,
                  ),
                ),
            ],
          );
        },
      ),
      if (unused.isNotEmpty) ...[
        const SizedBox(height: Space.s12),
        Text(
          'Not in use: ${[for (final p in unused) p.unusedFact.isEmpty ? p.name : '${p.name}, ${p.unusedFact}'].join('; ')}',
          style: e.small.tint(e.muted),
        ),
      ],
    ];
  }

  List<Widget> _tokens(BuildContext context) {
    final e = Ember.of(context);
    final days = usage.days;
    final shares = usage.shares;
    final header = Wrap(
      alignment: WrapAlignment.spaceBetween,
      crossAxisAlignment: WrapCrossAlignment.center,
      spacing: Space.s12,
      runSpacing: Space.s8,
      children: [
        Text('Tokens', style: e.label.tint(e.muted)),
        Segmented(
          labels: [for (final days in usageWindows) '$days days'],
          index: usageWindows.indexOf(usage.window),
          onChanged: (i) => unawaited(usage.setWindow(usageWindows[i])),
        ),
      ],
    );
    final error = usage.error;
    if (usage.loading) {
      return [
        header,
        const SizedBox(height: Space.s8),
        const StateMessage.loading(lines: 3),
      ];
    }
    if (error != null && days.isEmpty) {
      return [
        header,
        const SizedBox(height: Space.s8),
        StateMessage.error(
          message: error,
          retry: StateAction('Try again', onTap: () => unawaited(usage.load())),
        ),
      ];
    }
    if (usage.totalTokens == 0) {
      return [
        header,
        const SizedBox(height: Space.s8),
        StateMessage.empty(
          message: 'No tokens were used in the last ${usage.window} days.',
        ),
      ];
    }
    final paid = usage.paidUSD;
    return [
      header,
      const SizedBox(height: Space.s8),
      if (usage.stale) ...[
        const StateMessage.stale(age: 'a while'),
        const SizedBox(height: Space.s12),
      ],
      Box(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Wrap(
              alignment: WrapAlignment.spaceBetween,
              crossAxisAlignment: WrapCrossAlignment.center,
              spacing: Space.s12,
              children: [
                Text(
                  '${spokenTokens(usage.totalTokens)} in ${usage.window} days',
                  style: e.title,
                ),
                if (paid > 0)
                  Text(
                    '\$${paid.toStringAsFixed(2)} paid',
                    style: e.mono.tint(e.muted),
                  ),
              ],
            ),
            const SizedBox(height: Space.s16),
            DayChart(
              days: [
                for (final day in days)
                  DayBar(
                    label: day.label,
                    value: day.tokens.toDouble(),
                    words: barTokens(day.tokens),
                    tip:
                        '${day.label}, ${day.date}: ${shortTokens(day.tokens)} '
                        'tokens',
                    current: day.today,
                  ),
              ],
            ),
          ],
        ),
      ),
      const SizedBox(height: Space.s32),
      Wrap(
        alignment: WrapAlignment.spaceBetween,
        crossAxisAlignment: WrapCrossAlignment.center,
        spacing: Space.s12,
        runSpacing: Space.s8,
        children: [
          Text('Where they went', style: e.label.tint(e.muted)),
          Segmented(
            labels: [for (final (_, label) in usageSplits) label],
            index: usageSplits.indexWhere((s) => s.$1 == usage.by),
            onChanged: (i) => unawaited(usage.splitBy(usageSplits[i].$1)),
          ),
        ],
      ),
      const SizedBox(height: Space.s8),
      if (shares.isEmpty)
        const StateMessage.empty(message: 'Nothing is recorded here yet.')
      else
        ShareList([
          for (final share in shares.take(_shareLimit))
            Share(
              name: share.name,
              value: shortTokens(share.tokens),
              fraction: share.fraction,
            ),
        ]),
      if (shares.length > _shareLimit) ...[
        const SizedBox(height: Space.s8),
        Text(
          'And ${shares.length - _shareLimit} smaller ones.',
          style: e.small.tint(e.muted),
        ),
      ],
    ];
  }

  static const _shareLimit = 12;

  // Order.

  List<Widget> _order(BuildContext context) {
    final e = Ember.of(context);
    final again = StateAction(
      'Try again',
      onTap: () => unawaited(order.load()),
    );
    if (order.routing == null) {
      final error = order.error;
      return [
        error == null
            ? const StateMessage.loading(lines: 3)
            : StateMessage.error(message: error, retry: again),
      ];
    }
    if (order.unread.isNotEmpty) {
      return [
        StateMessage.error(
          message:
              'The factory defaults of ${order.unread.join(' and ')} could not '
              'be read, so it is not known which pools are used. Nothing can '
              'be changed until they are.',
          retry: again,
        ),
      ];
    }
    final pools = order.pools;
    if (pools.shown == null) {
      return [
        if (order.note case final note?) ...[
          _Message(note),
          const SizedBox(height: Space.s12),
        ],
        if (order.refusal case final refusal?) ...[
          _Message('Not saved: $refusal', failed: true),
          const SizedBox(height: Space.s12),
        ],
        const StateMessage.empty(
          message:
              'No provider pool is set up on this host. Add one to the host\u2019s '
              'factory settings and name it in a project\u2019s factory '
              'defaults, then put it in order here.',
        ),
        const SizedBox(height: Space.s32),
        ..._quickDecisions(context),
      ];
    }
    return [
      Wrap(
        alignment: WrapAlignment.spaceBetween,
        crossAxisAlignment: WrapCrossAlignment.center,
        spacing: Space.s16,
        runSpacing: Space.s8,
        children: [
          Text(
            'Work goes to the first in its list that has room.',
            style: e.body.tint(e.muted),
          ),
          if (order.hasSides)
            Segmented(
              labels: const ['Builds', 'Reviews'],
              index: order.side == OrderSide.reviews ? 1 : 0,
              onChanged: (i) => order.chooseSide(
                i == 1 ? OrderSide.reviews : OrderSide.builds,
              ),
            ),
        ],
      ),
      const SizedBox(height: Space.s16),
      if (order.stale) ...[
        const StateMessage.stale(age: 'a while'),
        const SizedBox(height: Space.s12),
      ],
      if (order.note case final note?) ...[
        _Message(note),
        const SizedBox(height: Space.s12),
      ],
      if (order.refusal case final refusal?) ...[
        _Message('Not saved: $refusal', failed: true),
        const SizedBox(height: Space.s12),
      ],
      if (pools.choices.isNotEmpty) ...[
        Wrap(
          spacing: Space.s12,
          runSpacing: Space.s8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            Text('Pool', style: e.small.tint(e.muted)),
            Segmented(
              labels: pools.choices,
              index: pools.choices.indexOf(pools.shown!.name),
              onChanged: (i) => order.choosePool(pools.choices[i]),
            ),
          ],
        ),
        const SizedBox(height: Space.s16),
      ],
      LayoutBuilder(
        builder: (context, constraints) {
          final wide = constraints.maxWidth >= Layout.narrow;
          final lists = [for (final tier in orderTiers) _tier(context, tier)];
          if (!wide) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                for (final (i, list) in lists.indexed) ...[
                  if (i > 0) const SizedBox(height: Space.s20),
                  list,
                ],
              ],
            );
          }
          return Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              for (final (i, list) in lists.indexed) ...[
                if (i > 0) const SizedBox(width: Space.s12),
                Expanded(child: list),
              ],
            ],
          );
        },
      ),
      const SizedBox(height: Space.s8),
      Text(
        [
          if (order.side == OrderSide.reviews && order.hasLocalModel)
            'The model on this machine never reviews.',
          order.poolWords,
        ].join(' '),
        style: e.small.tint(e.muted),
      ),
      const SizedBox(height: Space.s32),
      ..._spreadWeek(context),
      const Label('When a provider is busy'),
      const SizedBox(height: Space.s8),
      if (order.metered.isNotEmpty ||
          order.unlimited.isNotEmpty ||
          order.hasLocalModel)
        Box.flush(child: _rules(context)),
      const SizedBox(height: Space.s32),
      ..._quickDecisions(context),
    ];
  }

  /// *Spread the week out*, one switch for each provider that reports a week
  /// or a month and one for urgent work. Absent when no provider reports one.
  List<Widget> _spreadWeek(BuildContext context) {
    final e = Ember.of(context);
    final reported = {for (final p in model.providersOn(host)) p.id: p};
    final sharing = [
      for (final id in order.providers)
        if (reported[id]?.day != null) (id, reported[id]!),
    ];
    if (sharing.isEmpty) return const [];
    final saving = order.saving;
    return [
      const Label('Spread the week out'),
      const SizedBox(height: Space.s8),
      Text(
        'Work uses a day\u2019s share at most, then goes to the next provider. '
        'Work that is already running finishes.',
        style: e.body.tint(e.muted),
      ),
      const SizedBox(height: Space.s8),
      Box.flush(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final (i, (id, p)) in sharing.indexed) ...[
              if (i > 0) const Hairline(),
              _Rule(
                title: order.profileName(id),
                detail: _shareDetail(order.dailyShare(id), p),
                control: Toggle(
                  value: order.dailyShare(id),
                  tooltip: 'Spread the week out for ${order.profileName(id)}',
                  onChanged: saving
                      ? null
                      : (v) => unawaited(order.setDailyShare(id, v)),
                ),
              ),
            ],
            const Hairline(),
            _Rule(
              title: 'Urgent work may go over',
              detail: order.urgentMayGoOver
                  ? 'On: urgent work can use more than today\u2019s share'
                  : 'Off: urgent work waits for tomorrow\u2019s share too',
              control: Toggle(
                value: order.urgentMayGoOver,
                tooltip: 'Urgent work may go over',
                onChanged: saving
                    ? null
                    : (v) => unawaited(order.setUrgentMayGoOver(v)),
              ),
            ),
          ],
        ),
      ),
      const SizedBox(height: Space.s32),
    ];
  }

  static String _shareDetail(bool on, InferenceProvider provider) {
    final day = provider.day;
    final window = day?.window.toLowerCase() ?? 'week';
    if (!on) return 'Off: a busy day can use the whole $window';
    final pct = ((day?.share ?? 0).clamp(0.0, 1.0) * 100).round();
    return 'On: about $pct% of the $window today';
  }

  List<Widget> _quickDecisions(BuildContext context) {
    final e = Ember.of(context);
    final saving = order.saving;
    final models = order.decisionModels;
    final chosen = order.quickDecisions;
    final model = chosen?.model.trim() ?? '';
    final fallback = (chosen?.fallback ?? '').trim();
    return [
      const Label('Quick decisions'),
      const SizedBox(height: Space.s8),
      if (models.isEmpty)
        Box.flush(
          child: Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s16,
              vertical: Space.s12,
            ),
            child: Text(
              'None of your providers lists a decision model yet.',
              style: e.small.tint(e.muted),
            ),
          ),
        )
      else
        Box.flush(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              _Rule(
                title: 'Model',
                detail:
                    'Answers small yes/no questions for the factory, such as '
                    'whether a picture has a fault',
                control: _pickModel(
                  tooltip: 'Change the quick decisions model',
                  display: model.isEmpty ? 'None' : modelName(model),
                  choices: ['', ...models],
                  words: (ref) => ref.isEmpty ? 'None' : ref,
                  selected: model,
                  onSelect: saving
                      ? null
                      : (value) =>
                            unawaited(order.setQuickDecisions(value, fallback)),
                ),
              ),
              if (model.isNotEmpty) ...[
                const Hairline(),
                _Rule(
                  title: 'If it does not answer',
                  detail:
                      'Tried next. With none, the project\u2019s own model '
                      'looks instead',
                  control: _pickModel(
                    tooltip: 'Change the quick decisions fallback',
                    display: fallback.isEmpty ? 'None' : modelName(fallback),
                    choices: ['', ...models],
                    words: (ref) => ref.isEmpty ? 'None' : ref,
                    selected: fallback,
                    onSelect: saving
                        ? null
                        : (value) =>
                              unawaited(order.setQuickDecisions(model, value)),
                  ),
                ),
              ],
            ],
          ),
        ),
    ];
  }

  Widget _pickModel({
    required String tooltip,
    required String display,
    required List<String> choices,
    required String Function(String) words,
    required String selected,
    required ValueChanged<String>? onSelect,
  }) => Menu(
    alignEnd: true,
    choices: [
      for (final choice in choices)
        MenuChoice(
          words(choice),
          '',
          selected: choice == selected,
          onSelect: onSelect == null ? null : () => onSelect(choice),
        ),
    ],
    anchor: (context, toggle) =>
        Btn(display, semanticLabel: '$tooltip: $display', onTap: toggle),
  );

  Widget _tier(BuildContext context, String tier) {
    final e = Ember.of(context);
    final (name, hint) = switch (tier) {
      'high' => ('High', 'Work you want soonest'),
      'normal' => ('Normal', 'Most work'),
      _ => ('Low', 'No hurry'),
    };
    final rows = order.rows(tier, model);
    final busy = order.saving;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(name, style: e.strong),
        Text(hint, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s8),
        OrderList(
          name: name,
          items: [
            for (final row in rows)
              OrderItem(
                id: row.model,
                title: row.provider,
                detail: row.detail,
                state: row.state,
                tight: row.tight,
                next: row.next,
              ),
          ],
          onMove: busy
              ? null
              : (from, to) => unawaited(order.move(tier, from, to)),
          onRemove: busy ? null : (i) => unawaited(order.remove(tier, i)),
          onChange: busy
              ? null
              : (i) => unawaited(_change(context, name, tier, rows[i].model)),
          onAdd: busy ? null : () => unawaited(_add(context, name, tier)),
        ),
      ],
    );
  }

  /// Asks what to add to [tier]'s list and puts it at the end.
  Future<void> _add(BuildContext context, String name, String tier) async {
    final picked = await showOrderSheet(
      context,
      list: name,
      side: order.side,
      additions: order.additions(tier, model),
    );
    if (picked == null) return;
    await order.addRoute(tier, picked.model, picked.thinking);
  }

  /// Asks which model and effort [reference]'s provider runs, in every list of
  /// the side.
  Future<void> _change(
    BuildContext context,
    String name,
    String tier,
    String reference,
  ) async {
    final picked = await showOrderSheet(
      context,
      list: name,
      side: order.side,
      additions: const [],
      editing: order.changing(reference),
    );
    if (picked == null) return;
    await order.changeRoute(reference, picked.model, picked.thinking);
  }

  Widget _rules(BuildContext context) {
    final saving = order.saving;
    final rows = <Widget>[
      if (order.metered.isNotEmpty)
        _Rule(
          title: 'Keep some for high priority',
          detail:
              'For providers without a daily share: normal and low work '
              'stops at this much of the week',
          control: _pick(
            tooltip: 'Change the share kept for high priority',
            value: '${order.spillPercent}%',
            choices: const [30, 40, 50, 60, 70, 80, 90, 100],
            words: (v) => '$v%',
            selected: order.spillPercent,
            onSelect: saving
                ? null
                : (v) => unawaited(order.setSpillPercent(v)),
          ),
        ),
      if (order.unlimited.isNotEmpty) ...[
        _Rule(
          title: 'Wait for a full-speed lane',
          detail: order.waitForFullSpeed
              ? 'On: work waits for a full-speed lane'
              : 'Off: work starts anyway, more slowly',
          control: Toggle(
            value: order.waitForFullSpeed,
            tooltip: 'Wait for a full-speed lane',
            onChanged: saving
                ? null
                : (v) => unawaited(order.setWaitForFullSpeed(v)),
          ),
        ),
        for (final profile in order.unlimited)
          _Rule(
            title: '${order.profileName(profile)}\u2019s full-speed lanes',
            detail:
                'More than this still run, but slower. At most '
                '${order.turnLimit(profile)}.',
            control: _pick(
              tooltip:
                  'Change the full-speed lanes of ${order.profileName(profile)}',
              value: '${order.fullSpeedTurns(profile)}',
              choices: [for (var i = 1; i <= order.turnLimit(profile); i++) i],
              words: (v) => '$v',
              selected: order.fullSpeedTurns(profile),
              onSelect: saving
                  ? null
                  : (v) => unawaited(order.setFullSpeedTurns(profile, v)),
            ),
          ),
      ],
      for (final profile in order.providers) _worksFor(context, profile),
      if (order.hasLocalModel && !order.hasSides)
        _Rule(
          title: 'Never review on this machine',
          detail:
              order.neverReviewBlocked ??
              'Reviews use the same order without it',
          control: Toggle(
            value:
                order.neverReviewBlocked == null && order.neverReviewsLocally,
            tooltip: 'Never review on this machine',
            onChanged: saving || order.neverReviewBlocked != null
                ? null
                : (v) => unawaited(order.setNeverReviewLocally(v)),
          ),
        ),
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final (i, row) in rows.indexed) ...[
          if (i > 0) const Hairline(),
          row,
        ],
      ],
    );
  }

  /// Whose approved work a provider takes: everyone's, or chosen people's.
  Widget _worksFor(BuildContext context, String profile) {
    final name = order.profileName(profile);
    final chosen = order.peopleFor(profile);
    final held = {for (final login in chosen) login.toLowerCase()};
    final value = switch (chosen) {
      [] => 'Everyone',
      [final only] => only,
      _ => '${chosen.length} people',
    };
    final onSelect = order.saving
        ? null
        : (List<String> people) => unawaited(order.setPeople(profile, people));
    final known = {
      for (final login in [...order.knownPeople, ...chosen])
        login.toLowerCase(): login,
    };
    return _Rule(
      title: '$name works for',
      detail: 'Work approved by someone else skips it',
      control: Menu(
        alignEnd: true,
        sheetTitle: '$name works for',
        choices: [
          MenuChoice(
            'Everyone',
            '',
            selected: chosen.isEmpty,
            onSelect: onSelect == null ? null : () => onSelect(const []),
          ),
          for (final MapEntry(:key, value: login) in known.entries)
            MenuChoice(
              login,
              held.contains(key) ? 'Press to take out' : 'Press to add',
              selected: held.contains(key),
              onSelect: onSelect == null
                  ? null
                  : () => onSelect(
                      held.contains(key)
                          ? [
                              for (final other in chosen)
                                if (other.toLowerCase() != key) other,
                            ]
                          : [...chosen, login],
                    ),
            ),
          MenuChoice(
            'Another login',
            'Type the login of someone else',
            onSelect: onSelect == null
                ? null
                : () => unawaited(
                    askText(
                      context,
                      title: '$name works for',
                      label: 'Login',
                      hint: 'sam@example.com',
                      action: 'Add',
                    ).then((login) {
                      if (login != null &&
                          !held.contains(login.toLowerCase())) {
                        onSelect([...chosen, login]);
                      }
                    }),
                  ),
          ),
        ],
        anchor: (context, toggle) => Btn(
          value,
          opens: true,
          semanticLabel: '$name works for: $value',
          onTap: toggle,
        ),
      ),
    );
  }

  Widget _pick({
    required String tooltip,
    required String value,
    required List<int> choices,
    required String Function(int) words,
    required int selected,
    required ValueChanged<int>? onSelect,
  }) => Menu(
    alignEnd: true,
    choices: [
      for (final choice in choices)
        MenuChoice(
          words(choice),
          '',
          selected: choice == selected,
          onSelect: onSelect == null ? null : () => onSelect(choice),
        ),
    ],
    anchor: (context, toggle) =>
        Btn(value, semanticLabel: '$tooltip: $value', onTap: toggle),
  );
}

/// One rule: what it does in words, and its control.
class _Rule extends StatelessWidget {
  const _Rule({
    required this.title,
    required this.detail,
    required this.control,
  });

  final String title;
  final String detail;
  final Widget control;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s16,
        vertical: Space.s12,
      ),
      child: LayoutBuilder(
        builder: (context, constraints) => Row(
          children: [
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(title, style: e.bodyStrong),
                  const SizedBox(height: Space.s2),
                  Text(detail, style: e.small.tint(e.muted)),
                ],
              ),
            ),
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

/// What happened to the last change.
class _Message extends StatelessWidget {
  const _Message(this.text, {this.failed = false});

  final String text;
  final bool failed;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Semantics(
      liveRegion: true,
      child: Surface(
        level: SurfaceLevel.surface,
        tone: failed ? SurfaceTone.failing : SurfaceTone.attention,
        child: Text(text, style: e.body),
      ),
    );
  }
}

/// One provider's plan in the *Usage* tab: its block with its days and the
/// choices about today's share, and what the host answered to the last one.
class _UsageProvider extends StatefulWidget {
  const _UsageProvider({
    super.key,
    required this.provider,
    required this.model,
  });

  final InferenceProvider provider;
  final InferenceModel model;

  @override
  State<_UsageProvider> createState() => _UsageProviderState();
}

class _UsageProviderState extends State<_UsageProvider> {
  bool _sending = false;
  String? _failure;

  Future<void> _choose(String action) async {
    if (_sending) return;
    setState(() {
      _sending = true;
      _failure = null;
    });
    final failure = await widget.model.chooseShare(
      widget.provider.host,
      widget.provider.id,
      action,
    );
    if (!mounted) return;
    setState(() {
      _sending = false;
      _failure = failure;
    });
  }

  @override
  Widget build(BuildContext context) {
    final p = widget.provider;
    final now = widget.model.now;
    return Box(
      child: ProviderBlock(
        providerReading(
          p,
          now,
          actions: shareActions(
            p,
            now,
            enabled: !_sending,
            onChoose: (action) => unawaited(_choose(action)),
          ),
          failure: _failure,
        ),
        showDays: true,
      ),
    );
  }
}

/// Runs [onOpen] once, after the first frame that shows [child].
class _OnOpen extends StatefulWidget {
  const _OnOpen({required this.onOpen, required this.child});

  final VoidCallback onOpen;
  final Widget child;

  @override
  State<_OnOpen> createState() => _OnOpenState();
}

class _OnOpenState extends State<_OnOpen> {
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) widget.onOpen();
    });
  }

  @override
  Widget build(BuildContext context) => widget.child;
}
