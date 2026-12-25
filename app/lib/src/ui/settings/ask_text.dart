import '../kit/kit.dart';

/// Asks for one line of text in a sheet: the typed words, trimmed, or null
/// when the person backs out or types nothing.
Future<String?> askText(
  BuildContext context, {
  required String title,
  required String label,
  required String action,
  String initial = '',
  String? hint,
}) {
  final controller = TextEditingController(text: initial);
  void done(BuildContext context) {
    final text = controller.text.trim();
    Navigator.of(context).pop(text.isEmpty ? null : text);
  }

  return Sheet.show<String>(
    context,
    Sheet(
      title: title,
      actions: [
        Builder(
          builder: (context) => Btn.primary(action, onTap: () => done(context)),
        ),
        Builder(
          builder: (context) =>
              Btn('Cancel', onTap: () => Navigator.of(context).pop()),
        ),
      ],
      child: Builder(
        builder: (context) => Field(
          label: label,
          hint: hint,
          controller: controller,
          autofocus: true,
          onSubmitted: (_) => done(context),
        ),
      ),
    ),
  ).whenComplete(controller.dispose);
}
