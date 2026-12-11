import '../../model/fleet_store.dart' show describeFailure;
import '../../model/model_choices.dart';
import '../kit/kit.dart';

/// Opens the one model picker (design-system.md §5, `Sheet`): a scrollable
/// sheet holding a `Field` that filters — or names a `provider/model`
/// outright — an optional "Probe providers" button, an optional clear, and
/// `Rows` of every choice the host offers.
///
/// It answers the chosen `provider/model`; `''` when the person cleared it
/// (only when [allowClear] is true, labelled [clearLabel]); and `null` when
/// they closed it without choosing.
Future<String?> showModelPickerSheet(
  BuildContext context, {
  required String title,
  required String current,
  required List<ModelChoice> choices,
  bool allowClear = false,
  String clearLabel = 'Inherit',
  Future<List<ModelChoice>> Function()? onProbe,
}) {
  return Sheet.show<String>(
    context,
    Sheet(
      title: title,
      child: _ModelPickerSheet(
        current: current,
        choices: choices,
        allowClear: allowClear,
        clearLabel: clearLabel,
        onProbe: onProbe,
      ),
    ),
  );
}

/// The picker's body: the filter, the actions that change the list, and the
/// rows. It holds the list it was opened with, so a probe replaces it without
/// reopening the sheet.
class _ModelPickerSheet extends StatefulWidget {
  const _ModelPickerSheet({
    required this.current,
    required this.choices,
    required this.allowClear,
    required this.clearLabel,
    required this.onProbe,
  });

  final String current;
  final List<ModelChoice> choices;
  final bool allowClear;
  final String clearLabel;
  final Future<List<ModelChoice>> Function()? onProbe;

  @override
  State<_ModelPickerSheet> createState() => _ModelPickerSheetState();
}

class _ModelPickerSheetState extends State<_ModelPickerSheet> {
  late List<ModelChoice> _choices = widget.choices;
  final _filter = TextEditingController();
  bool _probing = false;
  String? _probeError;

  @override
  void dispose() {
    _filter.dispose();
    super.dispose();
  }

  /// The choices the filter leaves, in the order the model layer sorted them.
  List<ModelChoice> get _visible {
    final needle = _filter.text.trim().toLowerCase();
    if (needle.isEmpty) return _choices;
    return [
      for (final choice in _choices)
        if (choice.ref.toLowerCase().contains(needle)) choice,
    ];
  }

  /// What a person typed, when it could be a ref the list does not hold: a
  /// picker that only offered the cache would refuse a model just added to
  /// the host.
  String? get _typed {
    final typed = _filter.text.trim();
    if (typed.isEmpty || !typed.contains('/')) return null;
    final (provider, model) = ModelChoice.split(typed);
    if (provider.isEmpty || model.isEmpty) return null;
    for (final choice in _choices) {
      if (choice.ref == typed) return null;
    }
    return typed;
  }

  Future<void> _probe() async {
    final onProbe = widget.onProbe;
    if (onProbe == null || _probing) return;
    setState(() {
      _probing = true;
      _probeError = null;
    });
    try {
      final probed = await onProbe();
      if (!mounted) return;
      setState(() => _choices = probed);
    } catch (error) {
      if (!mounted) return;
      setState(() => _probeError = describeFailure(error));
    } finally {
      if (mounted) setState(() => _probing = false);
    }
  }

  void _choose(String ref) => Navigator.of(context).pop(ref);

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final typed = _typed;
    final visible = _visible;
    final error = _probeError;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field(
          label: 'Model',
          hint: 'provider/model',
          controller: _filter,
          onChanged: (_) => setState(() {}),
        ),
        const SizedBox(height: Space.s12),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            if (widget.onProbe != null)
              Btn(
                _probing ? 'Probing' : 'Probe providers',
                onTap: _probing ? null : _probe,
              ),
            if (widget.allowClear)
              Btn(widget.clearLabel, onTap: () => _choose('')),
          ],
        ),
        if (error != null) ...[
          const SizedBox(height: Space.s12),
          StateMessage.error(
            message: error,
            retry: StateAction('Probe providers', onTap: _probe),
          ),
        ],
        const SizedBox(height: Space.s16),
        if (typed == null && visible.isEmpty)
          StateMessage.empty(
            message:
                'This host reports no model. Name one as provider/model '
                'above, or probe the providers again.',
            action: StateAction('Clear the filter', onTap: _clearFilter),
          )
        else
          Rows([
            if (typed != null)
              RowItem(
                name: typed,
                description: 'Use this model as typed',
                value: typed == widget.current ? 'Current' : null,
                mono: true,
                onTap: () => _choose(typed),
              ),
            for (final choice in visible)
              RowItem(
                name: choice.ref,
                description: _describe(choice),
                value: choice.ref == widget.current ? 'Current' : null,
                mono: true,
                selected: choice.ref == widget.current,
                onTap: () => _choose(choice.ref),
              ),
          ]),
        const SizedBox(height: Space.s12),
        Text(
          'The host reports ${_choices.length} model${_choices.length == 1 ? '' : 's'}'
          '${_probing ? '; probing…' : ''}.',
          style: e.small.tint(e.muted),
        ),
      ],
    );
  }

  void _clearFilter() {
    _filter.clear();
    setState(() {});
  }

  /// What one choice is, in the fewest words: its limits, and the thinking
  /// levels it advertises.
  static String _describe(ModelChoice choice) {
    final parts = <String>[
      if (choice.contextWindow > 0) '${_tokens(choice.contextWindow)} context',
      if (choice.maxOutputTokens > 0)
        '${_tokens(choice.maxOutputTokens)} output',
      if (choice.thinkingLevels.isNotEmpty)
        'thinking ${choice.thinkingLevels.join(', ')}',
    ];
    return parts.isEmpty ? 'No limits reported' : parts.join(' · ');
  }

  /// A token count in the shortest form that is still exact enough to read.
  static String _tokens(int count) {
    if (count >= 1000 && count % 1000 == 0) return '${count ~/ 1000}k';
    return '$count';
  }
}
