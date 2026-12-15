import '../kit/kit.dart';

/// Stopping the work is destructive and cannot be undone, so it is confirmed
/// in a sheet (§9). One confirmation serves every surface that offers the
/// control — the work item page's header menu and its ask, and the Floor's
/// item view, which draws the same ask — so the same button never stops a run
/// on one surface and asks on another.
const stopWorkTitle = 'Stop the work?';

/// What the sheet says stopping leaves behind.
const stopWorkBody =
    'The run ends here. The branch, the commits and the pull request '
    'stay, and you can reopen the item later.';

const stopWorkConfirmLabel = 'Stop the work';
const stopWorkCancelLabel = 'Keep it running';

/// Asks whether to stop the work, and answers true only when the person
/// confirmed it. A dismissed sheet is no.
Future<bool> confirmStopWork(BuildContext context) async {
  final stop = await Sheet.show<bool>(
    context,
    Sheet(
      title: stopWorkTitle,
      actions: [
        Btn.primary(
          stopWorkConfirmLabel,
          onTap: () => Navigator.maybePop(context, true),
        ),
        Btn(
          stopWorkCancelLabel,
          onTap: () => Navigator.maybePop(context, false),
        ),
      ],
      child: Text(stopWorkBody, style: Ember.of(context).body),
    ),
  );
  return stop == true;
}
