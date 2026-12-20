import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/tui_command.dart';
import 'package:marshal_app/src/ui/floor/transcript_modal.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../support/kit.dart';

void main() {
  Future<void> openModal(
    WidgetTester tester, {
    double width = 1440,
    double height = 900,
    Status status = Status.running,
    String title = 'Implementer · Factory floor DAG',
    String subtitle = 'studio-box · Running step 3',
    TuiAttach attach = const TuiAttach(
      command: 'marshal attach ag-impl --host studio-box',
      scope: TuiAttachScope.matchingProfile,
      host: 'studio-box',
    ),
    VoidCallback? onCopyTui,
    VoidCallback? onOpenFullPage,
    VoidCallback? onClose,
    Widget? composer,
  }) async {
    await pumpKit(
      tester,
      Builder(
        builder: (context) => Btn(
          'Open modal',
          onTap: () => Sheet.show<void>(
            context,
            buildTranscriptModalSheet(
              title: title,
              subtitle: subtitle,
              status: status,
              attach: attach,
              onCopyTui: onCopyTui ?? () {},
              transcript: ListView.builder(
                itemCount: 20,
                itemBuilder: (_, i) => Text('Transcript line $i'),
              ),
              composer: composer,
              onOpenFullPage: onOpenFullPage,
              onClose: onClose ?? () => Navigator.of(context).maybePop(),
            ),
          ),
        ),
      ),
      width: width,
      height: height,
    );
    await tester.tap(find.text('Open modal'));
    await tester.pump();
  }

  testWidgets(
    'renders title, status bar, RunningBar, transcript, and composer',
    (tester) async {
      await openModal(tester, composer: const Text('Composer stub'));

      expect(find.byType(Sheet), findsOneWidget);
      expect(
        tester.widget<Sheet>(find.byType(Sheet)).maxWidth,
        Layout.pageList,
      );
      expect(find.text('Implementer · Factory floor DAG'), findsOneWidget);
      expect(find.text('studio-box · Running step 3'), findsOneWidget);
      expect(find.byType(Dot), findsOneWidget);
      expect(find.byType(RunningBar), findsOneWidget);
      expect(find.text('Transcript line 0'), findsOneWidget);
      expect(find.text('Composer stub'), findsOneWidget);
      expect(tester.takeException(), isNull);
    },
  );

  testWidgets('omits RunningBar when status is not running', (tester) async {
    await openModal(tester, status: Status.ready);

    expect(find.byType(Dot), findsOneWidget);
    expect(find.byType(RunningBar), findsNothing);
  });

  testWidgets('TuiAttachBtn invokes onCopyTui and shows Copied for 2s', (
    tester,
  ) async {
    var copies = 0;
    await openModal(tester, onCopyTui: () => copies++);

    expect(find.byType(TuiAttachBtn), findsOneWidget);
    expect(find.text('Copy TUI cmd'), findsOneWidget);

    await tester.tap(find.byType(TuiAttachBtn));
    await tester.pump();

    expect(copies, 1);
    expect(find.text('Copied'), findsOneWidget);
    expect(find.text('Copy TUI cmd'), findsNothing);

    await tester.pump(const Duration(seconds: 2));
    expect(find.text('Copy TUI cmd'), findsOneWidget);
    expect(find.text('Copied'), findsNothing);
  });

  testWidgets('Open full page and Close callbacks fire', (tester) async {
    var fullPageOpens = 0;
    var closes = 0;
    await openModal(
      tester,
      onOpenFullPage: () => fullPageOpens++,
      onClose: () => closes++,
    );

    await tester.tap(find.widgetWithText(Btn, 'Open full page'));
    await tester.pump();
    expect(fullPageOpens, 1);

    await tester.tap(find.widgetWithText(Btn, 'Close'));
    await tester.pump();
    expect(closes, 1);
  });

  for (final width in [390.0, 1440.0]) {
    testWidgets('zero overflow at ${width.toInt()}px', (tester) async {
      await openModal(
        tester,
        width: width,
        height: 900,
        composer: const Text('Composer stub'),
        onOpenFullPage: () {},
      );

      expect(find.byType(Sheet), findsOneWidget);
      expect(tester.takeException(), isNull);
    });
  }

  testWidgets('a read-only modal draws no input control', (tester) async {
    await openModal(tester);

    expect(find.byType(Sheet), findsOneWidget);
    expect(find.text('Transcript line 0'), findsOneWidget);
    expect(find.byType(EditableText), findsNothing);
    expect(find.text('Composer stub'), findsNothing);
    expect(tester.takeException(), isNull);
  });
}
