import '../../model/fleet_store.dart' show describeFailure;
import '../../model/secrets_model.dart';
import '../automations/confirm_action.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';

/// Settings' Secrets section (F7 decision 7): every reference the backend
/// holds, the credential that names each, and a value that is written and
/// never read back.
class SecretsSection extends StatelessWidget {
  const SecretsSection({super.key, required this.model, this.state});

  final SecretsModel model;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  @override
  Widget build(BuildContext context) {
    return SectionPage<SecretRow>(
      title: 'Secrets',
      subtitle: 'The values Marshal injects, and where each is used',
      model: model,
      state: state,
      createLabel: 'New secret',
      blank: SecretsModel.blank,
      detailTitle: (row) => row.ref.isEmpty ? 'New secret' : row.ref,
      emptyMessage: 'No secret is stored yet.',
      row: (row, onTap) => RowItem(
        name: row.name.isEmpty ? 'New secret' : row.name,
        description: row.description,
        value: row.value,
        onTap: onTap,
      ),
      detail: (context, row) => _SecretDetail(model: model, row: row),
    );
  }
}

/// One secret's detail: the reference it is stored under, and a value to
/// write. The value field starts empty every time, because a value cannot be
/// read back to show.
class _SecretDetail extends StatefulWidget {
  const _SecretDetail({required this.model, required this.row});

  final SecretsModel model;
  final SecretRow row;

  @override
  State<_SecretDetail> createState() => _SecretDetailState();
}

class _SecretDetailState extends State<_SecretDetail> {
  final _reference = TextEditingController();
  final _value = TextEditingController();

  /// Deleting asks first, in place (§9).
  bool _confirming = false;

  /// Why the deletion failed, in the bridge's own words.
  String? _deleteFailure;

  @override
  void initState() {
    super.initState();
    _reference.text = widget.row.ref;
  }

  @override
  void dispose() {
    _reference.dispose();
    _value.dispose();
    super.dispose();
  }

  /// Asks before deleting, with the dependents read again first.
  ///
  /// A webhook saved in Notifications since Settings loaded names this secret
  /// too (decision 6); without the read, the loss words under-state what
  /// breaks. A read the bridge refuses keeps what the screen already had and
  /// still shows the confirmation.
  Future<void> _askToDelete() async {
    try {
      await widget.model.refreshUsers();
    } catch (_) {
      // Best effort: the loss falls back to what the screen already read.
    }
    if (!mounted) return;
    setState(() {
      _confirming = true;
      _deleteFailure = null;
    });
  }

  /// Deletes the value and leaves the detail: the row the list holds is gone
  /// once the bridge confirms.
  Future<void> _remove() async {
    final navigator = Navigator.of(context);
    setState(() {
      _confirming = false;
      _deleteFailure = null;
    });
    try {
      await widget.model.remove(widget.row);
    } catch (failure) {
      if (!mounted) return;
      setState(() => _deleteFailure = describeFailure(failure));
      return;
    }
    if (!mounted) return;
    widget.model.cancel();
    navigator.maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final row = widget.row;
    if (row.kind == SecretRowKind.status) {
      return Text(
        'The bridge keeps the values in its own backend. This row reports '
        'whether that backend answers; nothing here is editable.',
        style: e.body.tint(e.muted),
      );
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (row.kind == SecretRowKind.newSecret) ...[
          Field(
            label: 'Reference',
            hint: 'forge/github-token',
            controller: _reference,
            onChanged: (text) => widget.model.change(row.withRef(text)),
          ),
          const SizedBox(height: Space.s16),
        ],
        Field(
          label: 'New value',
          hint: 'The value is written and never shown again',
          controller: _value,
          onChanged: (text) => widget.model.change(row.withValue(text)),
        ),
        const SizedBox(height: Space.s12),
        Text(
          'A value cannot be read back: the bridge answers references only, '
          'so writing a new one replaces what is there.',
          style: e.small.tint(e.muted),
        ),
        if (row.kind == SecretRowKind.secret) ...[
          const SizedBox(height: Space.s20),
          if (widget.model.readOnly)
            // The backend the bridge names `env` refuses a delete, so there
            // is no action to offer — only why (web/bridge/secrets.go).
            Text(SecretsModel.readOnlyNote, style: e.small.tint(e.muted))
          else ...[
            if (_confirming)
              ConfirmAction(
                question: 'Delete this secret?',
                loss: _lossWords(widget.model, row),
                confirmLabel: 'Delete it',
                onConfirm: _remove,
                onCancel: () => setState(() => _confirming = false),
              )
            else
              Align(
                alignment: Alignment.centerLeft,
                child: Btn('Delete…', onTap: _askToDelete),
              ),
            if (_deleteFailure case final failure?) ...[
              const SizedBox(height: Space.s8),
              Text(failure, style: e.small.tint(e.err)),
            ],
          ],
        ],
      ],
    );
  }

  /// What deleting [row] costs, and what the bridge is about to stop serving.
  static String _lossWords(SecretsModel model, SecretRow row) {
    const base = 'Anything that signs or signs in with it stops working.';
    final users = model.usersOf(row);
    if (users.isEmpty) return base;
    return '$base It is named by ${_listWords(users)}.';
  }

  /// [items] as one sentence says them: "a", "a and b", "a, b and c".
  static String _listWords(List<String> items) {
    if (items.length == 1) return items.single;
    return '${items.take(items.length - 1).join(', ')} and ${items.last}';
  }
}
