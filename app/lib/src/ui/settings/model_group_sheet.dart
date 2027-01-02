import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/inference_model.dart';
import '../../model/model_choices.dart';
import '../../model/model_group_model.dart';
import '../../model/model_words.dart';
import '../../model/order_model.dart';
import '../kit/kit.dart';

/// Creates or edits a model group (model groups G1-G4).
Future<void> showModelGroupSheet(
  BuildContext context, {
  required OrderModel order,
  FactoryModelGroup? group,
  Future<ModelMatches> Function(String model)? lookup,
}) => Sheet.show<void>(
  context,
  Sheet(
    title: group == null ? 'New group' : 'Edit group',
    child: _ModelGroupSheetBody(order: order, group: group, lookup: lookup),
  ),
);

class _ModelGroupSheetBody extends StatefulWidget {
  const _ModelGroupSheetBody({required this.order, this.group, this.lookup});

  final OrderModel order;
  final FactoryModelGroup? group;
  final Future<ModelMatches> Function(String model)? lookup;

  @override
  State<_ModelGroupSheetBody> createState() => _ModelGroupSheetBodyState();
}

class _ModelGroupSheetBodyState extends State<_ModelGroupSheetBody> {
  late final TextEditingController _name = TextEditingController(
    text: widget.group?.name ?? '',
  );
  final _search = TextEditingController();
  late List<FactoryGroupModel> _models = [...?widget.group?.models];
  late bool _shared = widget.group?.inOrder != true;
  late bool _typed = widget.group != null;
  bool _saving = false;
  String? _refusal;

  ModelMatches? _matches;
  bool _loadingMatches = false;
  String? _matchesError;
  String? _matchesFor;

  OrderModel get _order => widget.order;

  @override
  void initState() {
    super.initState();
    if (_models.isNotEmpty) {
      unawaited(_loadMatches(_models.first.model));
    }
  }

  @override
  void dispose() {
    _name.dispose();
    _search.dispose();
    super.dispose();
  }

  Future<ModelMatches> _matchesOf(String model) {
    final lookup = widget.lookup;
    return lookup == null ? _order.matches(model) : lookup(model);
  }

  Future<void> _loadMatches(String model) async {
    setState(() {
      _loadingMatches = true;
      _matchesError = null;
      _matchesFor = model;
      _matches = null;
    });
    try {
      final matches = await _matchesOf(model);
      if (!mounted || _matchesFor != model) return;
      setState(() {
        _matches = matches;
        _loadingMatches = false;
      });
    } catch (error) {
      if (!mounted || _matchesFor != model) return;
      setState(() {
        _matchesError = describeFailure(error);
        _loadingMatches = false;
      });
    }
  }

  String _buildOf(String ref) {
    final id = providerOfModel(ref);
    final found = _order.models?.discovered[id]
        ?.where((d) => d.id == modelName(ref))
        .firstOrNull;
    return (found?.build ?? '').trim();
  }

  void _add(String ref, {String build = ''}) {
    if (_held(ref)) return;
    final made = build.isNotEmpty ? build : _buildOf(ref);
    setState(() {
      _models = [
        ..._models,
        FactoryGroupModel(model: ref, build: made.isEmpty ? null : made),
      ];
      if (_models.length == 1) {
        if (!_typed) {
          _name.text = modelDisplayName(modelName(ref));
        }
        unawaited(_loadMatches(ref));
      }
    });
  }

  void _remove(String ref) {
    setState(() {
      _models = [
        for (final m in _models)
          if (m.model != ref) m,
      ];
      if (_models.isEmpty) {
        _matches = null;
        _matchesError = null;
        _loadingMatches = false;
        _matchesFor = null;
      }
    });
    if (_models.isNotEmpty && _matchesFor != _models.first.model) {
      unawaited(_loadMatches(_models.first.model));
    }
  }

  bool _held(String ref) =>
      _models.any((m) => providerOfModel(m.model) == providerOfModel(ref));

  FactoryModelGroup get _draft => FactoryModelGroup(
    name: _name.text.trim(),
    models: _models,
    inOrder: _shared ? null : true,
  );

  Future<void> _save() async {
    if (_saving || _name.text.trim().isEmpty || _models.isEmpty) return;
    setState(() {
      _saving = true;
      _refusal = null;
    });
    await _order.saveGroup(_draft, was: widget.group?.name ?? '');
    if (!mounted) return;
    final refused = _order.refusal ?? _order.note;
    if (refused != null) {
      setState(() {
        _saving = false;
        _refusal = refused;
      });
      return;
    }
    Navigator.of(context).maybePop();
  }

  Future<void> _delete() async {
    final group = widget.group;
    if (group == null || _saving) return;
    setState(() {
      _saving = true;
      _refusal = null;
    });
    await _order.deleteGroup(group.name);
    if (!mounted) return;
    final refused = _order.refusal ?? _order.note;
    if (refused != null) {
      setState(() {
        _saving = false;
        _refusal = refused;
      });
      return;
    }
    Navigator.of(context).maybePop();
  }

  /// The models the defaults and the side's pools use now.
  List<String> get _usedToday {
    final out = <String>{};
    for (final side in OrderSide.values) {
      final role = _order.defaultFor(side);
      if (role.group.isNotEmpty) {
        final group = _order.groups
            .where((g) => g.name == role.group)
            .firstOrNull;
        if (group != null) {
          out.addAll(group.models.map((m) => m.model));
        }
      } else if (role.model.isNotEmpty) {
        out.add(role.model);
      }
    }
    for (final pool in [
      ..._order.pools.implementer,
      ..._order.pools.reviewer,
    ]) {
      out.addAll(pool.routes.map((r) => r.model));
    }
    return out.toList()..sort();
  }

  List<ModelChoice> get _allModels {
    final config = _order.models;
    return config == null ? const [] : modelChoicesOf(config);
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final editing = widget.group;
    final blocked = editing == null ? null : _order.deleteBlocked(editing.name);
    final query = _search.text.trim().toLowerCase();
    final searched = [
      for (final choice in _allModels)
        if (query.isEmpty || choice.ref.toLowerCase().contains(query)) choice,
    ];
    final matches = _matches == null
        ? const <MatchRow>[]
        : matchRows(_matches!, _draft, _order.models);
    final likely = [
      for (final row in matches)
        if (row.likely) row,
    ];
    final rest = [
      for (final row in matches)
        if (!row.likely) row,
    ];
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Field(
          label: 'Name',
          controller: _name,
          onChanged: (_) {
            _typed = true;
            setState(() {});
          },
        ),
        const SizedBox(height: Space.s16),
        Label('In this group'),
        const SizedBox(height: Space.s8),
        if (_models.isEmpty)
          Text('No models yet. Add one below.', style: e.small.tint(e.muted))
        else
          Box.flush(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                for (final (i, model) in _models.indexed) ...[
                  if (i > 0) const Hairline(),
                  _EntryRow(
                    provider: inferenceProviderName(
                      providerOfModel(model.model),
                      _order.models,
                    ),
                    model: model.model,
                    why: '',
                    action: Btn(
                      'Remove',
                      semanticLabel: 'Remove ${model.model}',
                      onTap: _saving ? null : () => _remove(model.model),
                    ),
                  ),
                ],
              ],
            ),
          ),
        if (_models.isEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Used today'),
          const SizedBox(height: Space.s8),
          if (_usedToday.isEmpty)
            Text('Nothing is used today yet.', style: e.small.tint(e.muted))
          else
            Box.flush(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  for (final (i, ref) in _usedToday.indexed) ...[
                    if (i > 0) const Hairline(),
                    _EntryRow(
                      provider: inferenceProviderName(
                        providerOfModel(ref),
                        _order.models,
                      ),
                      model: ref,
                      why: _held(ref)
                          ? 'This provider already has a model in the group'
                          : '',
                      action: Btn(
                        'Add',
                        semanticLabel: 'Add $ref',
                        onTap: _saving || _held(ref) ? null : () => _add(ref),
                        reason: _held(ref)
                            ? 'This provider already has a model in the group'
                            : null,
                      ),
                    ),
                  ],
                ],
              ),
            ),
        ],
        if (_models.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          if (_loadingMatches)
            const StateMessage.loading(lines: 2)
          else if (_matchesError case final why?)
            StateMessage.error(
              message: 'The matches could not be read. $why',
              retry: StateAction(
                'Try again',
                onTap: () => unawaited(_loadMatches(_models.first.model)),
              ),
            )
          else ...[
            if (likely.isNotEmpty) ...[
              Label('Likely the same model'),
              const SizedBox(height: Space.s8),
              _matchRows(likely),
              const SizedBox(height: Space.s16),
            ],
            if (rest.isNotEmpty) ...[
              Label('Similar, but not the same'),
              const SizedBox(height: Space.s8),
              _matchRows(rest),
            ],
          ],
        ],
        const SizedBox(height: Space.s16),
        Label('All models'),
        const SizedBox(height: Space.s8),
        Field.search(
          controller: _search,
          hint: 'Search all models',
          onChanged: (_) => setState(() {}),
        ),
        if (query.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          if (searched.isEmpty)
            Text('No model matches that.', style: e.small.tint(e.muted))
          else
            Box.flush(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  for (final (i, choice) in searched.take(40).indexed) ...[
                    if (i > 0) const Hairline(),
                    _EntryRow(
                      provider: inferenceProviderName(
                        choice.provider,
                        _order.models,
                      ),
                      model: choice.ref,
                      why: _held(choice.ref)
                          ? 'This provider already has a model in the group'
                          : '',
                      action: Btn(
                        'Add',
                        semanticLabel: 'Add ${choice.ref}',
                        onTap: _saving || _held(choice.ref)
                            ? null
                            : () => _add(choice.ref),
                        reason: _held(choice.ref)
                            ? 'This provider already has a model in the group'
                            : null,
                      ),
                    ),
                  ],
                ],
              ),
            ),
        ],
        const SizedBox(height: Space.s16),
        Row(
          children: [
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text('Share the work', style: e.bodyStrong),
                  const SizedBox(height: Space.s2),
                  Text(
                    _shared
                        ? 'On: the next turn goes where most of today\u2019s '
                              'share is left'
                        : 'Off: the first provider is used until it is full',
                    style: e.small.tint(e.muted),
                  ),
                ],
              ),
            ),
            const SizedBox(width: Space.s12),
            Toggle(
              value: _shared,
              tooltip: 'Share the work',
              onChanged: _saving ? null : (v) => setState(() => _shared = v),
            ),
          ],
        ),
        if (_refusal case final refusal?) ...[
          const SizedBox(height: Space.s12),
          Text('Not saved: $refusal', style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s24),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          alignment: WrapAlignment.end,
          children: [
            if (editing != null)
              Btn(
                'Delete this group',
                onTap: _saving || blocked != null ? null : () => _delete(),
                reason: blocked,
              ),
            Btn(
              'Cancel',
              onTap: _saving ? null : () => Navigator.of(context).maybePop(),
            ),
            Btn.primary(
              editing == null ? 'Make the group' : 'Save',
              onTap: _saving || _name.text.trim().isEmpty || _models.isEmpty
                  ? null
                  : () => _save(),
              reason: _name.text.trim().isEmpty
                  ? 'Name the group first'
                  : _models.isEmpty
                  ? 'Add a model first'
                  : null,
            ),
          ],
        ),
      ],
    );
  }

  Widget _matchRows(List<MatchRow> rows) => Box.flush(
    child: Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final (i, row) in rows.indexed) ...[
          if (i > 0) const Hairline(),
          _EntryRow(
            provider: row.provider,
            model: row.model,
            why: row.why,
            action: Btn(
              'Add',
              semanticLabel: 'Add ${row.model}',
              onTap: _saving || _held(row.model)
                  ? null
                  : () => _add(row.model, build: row.build),
              reason: _held(row.model)
                  ? 'This provider already has a model in the group'
                  : null,
            ),
          ),
        ],
      ],
    ),
  );
}

class _EntryRow extends StatelessWidget {
  const _EntryRow({
    required this.provider,
    required this.model,
    required this.why,
    required this.action,
  });

  final String provider;
  final String model;
  final String why;
  final Widget action;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.symmetric(
        horizontal: Space.s16,
        vertical: Space.s12,
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(provider, style: e.bodyStrong),
          const SizedBox(height: Space.s2),
          Text(model, style: e.mono.tint(e.muted)),
          if (why.isNotEmpty) ...[
            const SizedBox(height: Space.s2),
            Text(why, style: e.small.tint(e.muted)),
          ],
          const SizedBox(height: Space.s8),
          Align(alignment: Alignment.centerLeft, child: action),
        ],
      ),
    );
  }
}
