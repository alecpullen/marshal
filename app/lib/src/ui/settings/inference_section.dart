import 'dart:async';

import 'package:flutter/widgets.dart';

import '../../model/factory_store.dart' show DefaultReach;
import '../../model/inference_model.dart';
import '../../model/model_group_model.dart';
import '../../model/model_words.dart';
import '../../model/order_model.dart';
import '../../model/usage_model.dart';
import '../inference/inference_button.dart';
import '../kit/kit.dart';
import 'ask_text.dart';
import 'default_role_sheet.dart';
import 'model_group_sheet.dart';
import 'order_tier_sheet.dart';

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
    this.onOpenProject,
    this.reachFor,
  });

  final InferenceModel model;
  final UsageModel usage;
  final OrderModel order;
  final String host;

  /// Opens a project's own settings from *Who does the work*.
  final void Function(String root)? onOpenProject;

  /// How many live items follow [side]'s default, over the projects not in
  /// [except], when the shell can count them.
  final DefaultReach? Function(OrderSide side, Set<String> except)? reachFor;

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
      ..._whoDoesWork(context),
      const SizedBox(height: Space.s32),
      ..._modelGroups(context),
      const SizedBox(height: Space.s32),
      ..._orderPriorities(context),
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

  String _roleWords(OrderSide side) {
    final role = order.defaultFor(side);
    if (role.pool.isEmpty && role.group.isEmpty && role.model.isEmpty) {
      return 'Not set. Each project says who.';
    }
    final effort = role.thinking.isEmpty
        ? 'default effort'
        : '${role.thinking} effort';
    if (role.group.isNotEmpty) return '${role.group}, $effort';
    if (role.model.isNotEmpty) {
      return '${modelDisplayName(modelName(role.model))}, $effort';
    }
    for (final pool in [...order.pools.implementer, ...order.pools.reviewer]) {
      if (pool.name == role.pool) return poolWords(pool);
    }
    return role.pool;
  }

  List<Widget> _whoDoesWork(BuildContext context) {
    final e = Ember.of(context);
    final own = order.ownDefaults;
    final except = {for (final project in own) project.root};
    Widget roleRow(OrderSide side, String label, String semantic) => _Rule(
      title: label,
      detail: _roleWords(side),
      control: Btn(
        'Change',
        semanticLabel: 'Change $semantic',
        onTap: () => unawaited(
          showDefaultRoleSheet(
            context,
            order: order,
            side: side,
            reach: reachFor?.call(side, except),
          ),
        ),
      ),
    );
    return [
      const Label('Who does the work'),
      const SizedBox(height: Space.s4),
      Text(
        'Every project uses these unless it has its own. A change also moves '
        'approved items, from their next turn.',
        style: e.small.tint(e.muted),
      ),
      const SizedBox(height: Space.s8),
      Box.flush(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            roleRow(OrderSide.builds, 'Builds', 'who builds by default'),
            const Hairline(),
            roleRow(OrderSide.reviews, 'Reviews', 'who reviews by default'),
            for (final project in own) ...[
              const Hairline(),
              _Rule(
                title: _projectName(project.root),
                detail: 'Has its own: ${project.words}',
                control: Btn(
                  'Open',
                  semanticLabel: 'Open ${_projectName(project.root)}',
                  onTap: onOpenProject == null
                      ? null
                      : () => onOpenProject!(project.root),
                  reason: onOpenProject == null
                      ? 'Projects cannot be opened from here'
                      : null,
                ),
              ),
            ],
          ],
        ),
      ),
    ];
  }

  static String _projectName(String root) {
    var clean = root.trim();
    while (clean.length > 1 && clean.endsWith('/')) {
      clean = clean.substring(0, clean.length - 1);
    }
    final cut = clean.lastIndexOf('/');
    final name = cut >= 0 ? clean.substring(cut + 1) : clean;
    return name.isEmpty ? root : name;
  }

  List<Widget> _modelGroups(BuildContext context) {
    final e = Ember.of(context);
    final groups = order.groups;
    return [
      Row(
        children: [
          const Expanded(child: Label('Model groups')),
          const SizedBox(width: Space.s8),
          Btn(
            'New group',
            onTap: () => unawaited(showModelGroupSheet(context, order: order)),
          ),
        ],
      ),
      const SizedBox(height: Space.s4),
      Text(
        'One model, and every provider you can get it from.',
        style: e.small.tint(e.muted),
      ),
      const SizedBox(height: Space.s8),
      if (groups.isEmpty)
        Text(
          'No groups yet. Make one to use the same model from several '
          'providers.',
          style: e.small.tint(e.muted),
        )
      else
        for (final (i, group) in groups.indexed) ...[
          if (i > 0) const SizedBox(height: Space.s12),
          _groupCard(context, group),
        ],
    ];
  }

  Widget _groupCard(BuildContext context, FactoryModelGroup group) {
    final members = order.members(group, model);
    String noteOf(GroupMember member) {
      if (member.next) return '';
      if (member.unlimited) {
        if (member.lanes <= 0 || member.busy <= 0) return '';
        if (member.busy >= member.lanes) {
          return member.lanes == 2
              ? 'Both lanes busy'
              : 'All ${member.lanes} lanes busy';
        }
        return '${member.busy} of ${member.lanes} lanes busy';
      }
      if (member.busy <= 0) return '';
      return member.busy == 1 ? '1 working' : '${member.busy} working';
    }

    String wordsOf(GroupMember member) {
      if (member.left != null) {
        return '${(member.left!.clamp(0.0, 1.0) * 100).round()}% of '
            'today\u2019s share left';
      }
      if (member.unlimited) return 'No usage limit';
      return 'Does not say what is left';
    }

    return GroupCard(
      name: group.name,
      shared: group.inOrder != true,
      rows: [
        for (final member in members)
          GroupCardRow(
            provider: member.provider,
            model: member.model,
            words: wordsOf(member),
            fraction: member.left,
            lanes: member.lanes,
            busy: member.busy,
            note: noteOf(member),
            next: member.next,
            warning: member.movedTo.isEmpty
                ? ''
                : '${member.provider} now serves build ${member.movedTo} '
                      'here. This group was made with ${member.madeWith}.',
          ),
      ],
      onEdit: () =>
          unawaited(showModelGroupSheet(context, order: order, group: group)),
      onShared: (value) => unawaited(
        order.saveGroup(
          FactoryModelGroup(
            name: group.name,
            models: group.models,
            inOrder: value ? null : true,
          ),
          was: group.name,
        ),
      ),
      onKeep: (row) =>
          unawaited(order.acceptBuild(group.name, members[row].model)),
      onRemove: group.models.length > 1
          ? (row) => unawaited(
              order.saveGroup(
                FactoryModelGroup(
                  name: group.name,
                  inOrder: group.inOrder,
                  models: [
                    for (final (i, m) in group.models.indexed)
                      if (i != row) m,
                  ],
                ),
                was: group.name,
              ),
            )
          : null,
    );
  }

  List<Widget> _orderPriorities(BuildContext context) {
    return [
      const Label('Order for each priority'),
      const SizedBox(height: Space.s8),
      Box.flush(
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final (i, tier) in orderTiers.indexed) ...[
              if (i > 0) const Hairline(),
              _tierRow(context, tier),
            ],
          ],
        ),
      ),
    ];
  }

  Widget _tierRow(BuildContext context, String tier) {
    final e = Ember.of(context);
    final name = switch (tier) {
      'high' => 'High',
      'normal' => 'Normal',
      _ => 'Low',
    };
    final steps = order.steps(tier);
    final chips = Wrap(
      spacing: Space.s8,
      runSpacing: Space.s8,
      children: [
        for (final (i, step) in steps.indexed)
          Container(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s8,
              vertical: Space.s4,
            ),
            decoration: BoxDecoration(
              color: step.shared ? e.selected : null,
              border: Border.all(color: e.border, width: Sizes.border),
              borderRadius: BorderRadius.circular(Radii.control),
            ),
            child: Text('${i + 1}. ${step.words}', style: e.small),
          ),
      ],
    );
    final change = Btn(
      'Change',
      semanticLabel: 'Change the $name order',
      onTap: () => unawaited(
        showOrderTierSheet(context, order: order, model: model, tier: tier),
      ),
    );
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s16,
        vertical: Space.s12,
      ),
      child: LayoutBuilder(
        builder: (context, constraints) {
          if (constraints.maxWidth < Layout.narrow) {
            return Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Row(
                  children: [
                    Expanded(child: Text(name, style: e.bodyStrong)),
                    change,
                  ],
                ),
                if (steps.isNotEmpty) ...[
                  const SizedBox(height: Space.s8),
                  chips,
                ],
              ],
            );
          }
          return Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Padding(
                padding: const EdgeInsets.only(top: Space.s4),
                child: Text(name, style: e.bodyStrong),
              ),
              const SizedBox(width: Space.s16),
              Expanded(child: chips),
              const SizedBox(width: Space.s12),
              change,
            ],
          );
        },
      ),
    );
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
