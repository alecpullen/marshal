import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();
  const cmd = 'marshal attach ag-42 --host studio-box';

  testWidgets('tooltip contains the exact command', (tester) async {
    await pumpKit(
      tester,
      TuiAttachBtn(command: cmd, onTap: () {}),
    );
    expect(
      hasTip(
        tester,
        find.text('Open in TUI'),
        'Copy and attach in terminal: $cmd',
      ),
      isTrue,
    );
  });

  testWidgets('compact mode shows TUI and default mode shows Open in TUI', (
    tester,
  ) async {
    await pumpKit(
      tester,
      TuiAttachBtn(command: cmd, onTap: () {}),
    );
    expect(find.text('Open in TUI'), findsOneWidget);
    expect(find.text('TUI'), findsNothing);
    expect(styleOf(tester, 'Open in TUI'), e.monoSmall.tint(e.accent));

    await pumpKit(
      tester,
      TuiAttachBtn(command: cmd, onTap: () {}, compact: true),
    );
    expect(find.text('TUI'), findsOneWidget);
    expect(find.text('Open in TUI'), findsNothing);
    expect(styleOf(tester, 'TUI'), e.monoSmall.tint(e.accent));
  });

  testWidgets('tapping fires onTap', (tester) async {
    var taps = 0;
    await pumpKit(
      tester,
      TuiAttachBtn(command: cmd, onTap: () => taps++),
    );
    await tester.tap(find.text('Open in TUI'));
    expect(taps, 1);
  });
}
