import 'dart:async';

import '../../model/crew_choices.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../kit/kit.dart';
import '../shared/model_picker_sheet.dart';

/// Which of a plan's passes a row and its picker are about.
enum _Role {
  builds('Builds'),
  reviews('Reviews'),
  later('Later rounds');

  const _Role(this.label);
  final String label;
}

/// Who builds and who reviews one plan, each with a picker (issue drafts I4).
/// The review page and a thread's plans card draw the same rows.
class CrewRows extends StatefulWidget {
  const CrewRows({
    super.key,
    required this.crew,
    required this.choices,
    this.onChoose,
    this.builderOpen = false,
  });

  final FactoryOverviewCrew crew;

  /// Whether the builder's picker is open from the start.
  final bool builderOpen;

  /// Reads what can be chosen, when a picker is first opened.
  final Future<CrewChoices> Function() choices;

  /// Sends a choice. A refusal is thrown and said under the picker. Null
  /// draws no way to change.
  final Future<void> Function(FactoryCrewCommand command)? onChoose;

  @override
  State<CrewRows> createState() => _CrewRowsState();
}

class _CrewRowsState extends State<CrewRows> {
  _Role? _open;

  /// The kind of choice the open picker shows: a list, a model or an agent.
  String? _kind;

  CrewChoices? _choices;
  String? _unread;
  bool _sending = false;
  String? _refused;

  @override
  void initState() {
    super.initState();
    if (widget.builderOpen) _open = _Role.builds;
    unawaited(_load());
  }

  FactoryOverviewRole _roleOf(_Role role) => switch (role) {
    _Role.builds => widget.crew.implementer,
    _Role.reviews => widget.crew.reviewer,
    _Role.later => widget.crew.followUpReviewer ?? widget.crew.reviewer,
  };

  void _toggle(_Role role) {
    setState(() {
      _open = _open == role ? null : role;
      _kind = null;
      _refused = null;
    });
    if (_open != null && _choices == null) unawaited(_load());
  }

  Future<void> _load() async {
    setState(() => _unread = null);
    try {
      final choices = await widget.choices();
      if (mounted) setState(() => _choices = choices);
    } catch (error) {
      if (mounted) setState(() => _unread = describeFailure(error));
    }
  }

  Future<void> _send(_Role role, FactoryCrewPick pick) async {
    final onChoose = widget.onChoose;
    if (onChoose == null || _sending) return;
    setState(() {
      _sending = true;
      _refused = null;
    });
    try {
      await onChoose(
        FactoryCrewCommand(
          implementer: role == _Role.builds ? pick : null,
          reviewer: role == _Role.reviews ? pick : null,
          followUpReviewer: role == _Role.later ? pick : null,
        ),
      );
    } catch (error) {
      if (mounted) setState(() => _refused = describeFailure(error));
    } finally {
      if (mounted) setState(() => _sending = false);
    }
  }

  /// The row a problem is about.
  _Role get _troubled {
    final field = (widget.crew.problemField ?? '').toLowerCase();
    if (field.contains('followup')) return _Role.later;
    return field.contains('review') ? _Role.reviews : _Role.builds;
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final crew = widget.crew;
    final later = crew.followUpReviewer != null || _open == _Role.later;
    final roles = [_Role.builds, _Role.reviews, if (later) _Role.later];
    final problem = (crew.problem ?? '').trim();
    final troubled = roles.contains(_troubled) ? _troubled : _Role.builds;
    final changeable = widget.onChoose != null && crew.canChange;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final (i, role) in roles.indexed) ...[
          if (i > 0) ...[
            const SizedBox(height: Space.s8),
            const Hairline(),
            const SizedBox(height: Space.s8),
          ],
          Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text.rich(
                      TextSpan(
                        children: [
                          TextSpan(
                            text: '${role.label}  ',
                            style: e.body.tint(e.muted),
                          ),
                          TextSpan(text: _roleWords(_roleOf(role))),
                        ],
                      ),
                      style: e.body,
                    ),
                    if (crewRoleDetail(_roleOf(role)) case final detail
                        when detail.isNotEmpty) ...[
                      const SizedBox(height: Space.s2),
                      Text(detail, style: e.small.tint(e.muted)),
                    ],
                    if (problem.isNotEmpty && role == troubled) ...[
                      const SizedBox(height: Space.s2),
                      Text(
                        'Cannot run now: $problem',
                        style: e.small.tint(e.warn),
                      ),
                    ],
                  ],
                ),
              ),
              if (changeable) ...[
                const SizedBox(width: Space.s12),
                Btn(
                  _open == role ? 'Done' : 'Change',
                  semanticLabel:
                      '${_open == role ? 'Done with' : 'Change'} '
                      '${role.label.toLowerCase()}',
                  onTap: () => _toggle(role),
                ),
              ],
            ],
          ),
          if (changeable && _open == role) ...[
            const SizedBox(height: Space.s8),
            Box(child: _picker(context, role)),
          ],
        ],
      ],
    );
  }

  Widget _picker(BuildContext context, _Role role) {
    final e = Ember.of(context);
    final choices = _choices;
    if (choices == null) {
      final unread = _unread;
      return unread == null
          ? const StateMessage.loading(lines: 2)
          : StateMessage.error(
              message: 'The choices could not be read. $unread',
              retry: StateAction('Try again', onTap: () => unawaited(_load())),
            );
    }
    final current = _roleOf(role);
    // A provider list reviews every round, so it cannot take later rounds only.
    final kinds = [
      if (choices.pools.isNotEmpty && role != _Role.later) 'pool',
      'model',
      if (choices.agents.isNotEmpty) 'agent',
    ];
    var kind = _kind ?? current.kind;
    if (!kinds.contains(kind)) kind = kinds.first;
    final usable = [
      for (final pool in choices.pools)
        if (pool.problem(choices.providers) == null) pool,
    ];
    String label(String each) => switch (each) {
      'pool' =>
        usable.length == 1 ? _poolLabel(usable.single, usable) : 'A list',
      'model' => 'A model',
      _ => 'An agent',
    };
    final someoneElse =
        role == _Role.reviews &&
        current.kind != 'pool' &&
        widget.crew.followUpReviewer == null;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Segmented(
          labels: [for (final each in kinds) label(each)],
          index: kinds.indexOf(kind),
          onChanged: (i) => setState(() {
            _kind = kinds[i];
            _refused = null;
          }),
        ),
        const SizedBox(height: Space.s12),
        ...switch (kind) {
          'pool' => _pools(e, role, current, choices),
          'agent' => _agents(e, role, current, choices),
          _ => _model(context, e, role, current, choices),
        },
        const SizedBox(height: Space.s12),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'Use the project default',
              onTap: _sending || (current.projectDefault ?? false)
                  ? null
                  : () => unawaited(
                      _send(role, const FactoryCrewPick(default_: true)),
                    ),
              reason: (current.projectDefault ?? false)
                  ? 'This is the project default'
                  : null,
            ),
            if (someoneElse)
              Btn(
                'Someone else for later rounds',
                onTap: () => _toggle(_Role.later),
              ),
          ],
        ),
        if (_sending) ...[
          const SizedBox(height: Space.s8),
          Text('Saving…', style: e.small.tint(e.muted)),
        ],
        if (_refused case final refused?) ...[
          const SizedBox(height: Space.s8),
          Text(refused, style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  List<Widget> _cannot(Ember e, List<(String, String)> unrunnable) => [
    for (final (name, why) in unrunnable) ...[
      const SizedBox(height: Space.s8),
      Text('$name cannot run now: $why', style: e.small.tint(e.muted)),
    ],
  ];

  /// One pool's name as a person reads it, with its own name in brackets
  /// when two pools share the same words.
  static String _poolLabel(CrewPool pool, List<CrewPool> runnable) {
    final words = pool.words.trim().isEmpty ? pool.name : pool.words.trim();
    final same = runnable.where((other) {
      final label = other.words.trim().isEmpty
          ? other.name
          : other.words.trim();
      return label == words;
    }).length;
    return same > 1 ? '$words (${pool.name})' : words;
  }

  /// A role's words for the summary row, bracketing a pool's own name when
  /// another runnable pool shares its words.
  String _roleWords(FactoryOverviewRole role) {
    final choices = _choices;
    if (role.kind == 'pool' && choices != null) {
      final runnable = [
        for (final pool in choices.pools)
          if (pool.problem(choices.providers) == null) pool,
      ];
      final name = (role.name ?? '').trim();
      for (final pool in choices.pools) {
        if (pool.name == name) return _poolLabel(pool, runnable);
      }
    }
    return crewRoleName(role, pools: choices?.pools ?? const []);
  }

  List<Widget> _pools(
    Ember e,
    _Role role,
    FactoryOverviewRole current,
    CrewChoices choices,
  ) {
    final runnable = [
      for (final pool in choices.pools)
        if (pool.problem(choices.providers) == null) pool,
    ];
    return [
      OptionList(
        options: [
          for (final pool in runnable)
            OptionItem(
              _poolLabel(pool, runnable),
              description: pool.routes.join(', '),
            ),
        ],
        chosen: {
          for (final (i, pool) in runnable.indexed)
            if (current.kind == 'pool' && current.name == pool.name) i,
        },
        onChoose: _sending
            ? null
            : (i) => unawaited(
                _send(role, FactoryCrewPick(pool: runnable[i].name)),
              ),
      ),
      ..._cannot(e, [
        for (final pool in choices.pools)
          if (pool.problem(choices.providers) case final why?) (pool.name, why),
      ]),
    ];
  }

  List<Widget> _model(
    BuildContext context,
    Ember e,
    _Role role,
    FactoryOverviewRole current,
    CrewChoices choices,
  ) {
    final ref = current.kind == 'model' ? (current.name ?? '') : '';
    final thinking = (current.thinking ?? '').trim();
    final levels = ref.isEmpty
        ? const <String>[]
        : thinkingLevelsFor(choices.models, ref);
    void send(String model, String effort) => unawaited(
      _send(
        role,
        FactoryCrewPick(
          route: RouteSpec(model: model, thinking: effort).toJson(),
        ),
      ),
    );
    return [
      Btn(
        ref.isEmpty ? 'Choose a model' : ref,
        expand: true,
        opens: true,
        onTap: _sending
            ? null
            : () => unawaited(
                showModelPickerSheet(
                  context,
                  title: '${role.label}: model',
                  current: ref,
                  choices: [
                    for (final choice in choices.models)
                      if (choices.providers.isEmpty ||
                          choices.providers.contains(choice.provider))
                        choice,
                  ],
                ).then((picked) {
                  if (picked != null && picked.isNotEmpty && mounted) {
                    send(picked, '');
                  }
                }),
              ),
      ),
      if (ref.isNotEmpty) ...[
        const SizedBox(height: Space.s12),
        Text('Effort', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Segmented(
          labels: ['Default', ...levels.map(_capital)],
          index: levels.indexOf(thinking) + 1,
          onChanged: (i) => send(ref, i == 0 ? '' : levels[i - 1]),
        ),
      ],
    ];
  }

  List<Widget> _agents(
    Ember e,
    _Role role,
    FactoryOverviewRole current,
    CrewChoices choices,
  ) {
    final names = choices.agents.keys.toList()..sort();
    String problem(String name) => (choices.agents[name]!.problem ?? '').trim();
    final runnable = [
      for (final name in names)
        if (problem(name).isEmpty) name,
    ];
    final chosen = current.kind == 'agent' ? (current.name ?? '') : '';
    final options = current.options ?? const <String, String>{};
    void send(String agent, Map<String, String> options) => unawaited(
      _send(
        role,
        FactoryCrewPick(
          route: RouteSpec(agent: agent, options: options).toJson(),
        ),
      ),
    );
    return [
      OptionList(
        options: [
          for (final name in runnable)
            OptionItem(name, description: choices.agents[name]!.title),
        ],
        chosen: {
          for (final (i, name) in runnable.indexed)
            if (name == chosen) i,
        },
        onChoose: _sending ? null : (i) => send(runnable[i], const {}),
      ),
      ..._cannot(e, [
        for (final name in names)
          if (problem(name).isNotEmpty) (name, problem(name)),
      ]),
      for (final option in choices.agents[chosen]?.options ?? const [])
        if (option.values.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Text(option.name, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s6),
          Segmented(
            labels: ['Default', for (final v in option.values) v.name],
            index:
                option.values.indexWhere((v) => v.value == options[option.id]) +
                1,
            onChanged: (i) => send(chosen, {
              for (final entry in options.entries)
                if (entry.key != option.id) entry.key: entry.value,
              if (i > 0) option.id: option.values[i - 1].value,
            }),
          ),
        ],
    ];
  }

  static String _capital(String word) =>
      word.isEmpty ? word : '${word[0].toUpperCase()}${word.substring(1)}';
}
