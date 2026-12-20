import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/dag_model.dart' show FloorDag;
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/nav_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/rack_model.dart' show RackSlot;
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;
import 'package:marshal_app/src/ui/shell/search_popover.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 12, 20, 12);

  NavPlace place(PlaceKind kind, String label) =>
      NavPlace(kind: kind, label: label);

  ThreadRef thread(String id, String title) => ThreadRef(
    host: 'studio-box',
    id: id,
    project: '/home/u/alpha',
    title: title,
    kind: ThreadKind.agent,
    status: ThreadStatus.running,
    headline: '',
    lastActive: now,
  );

  FloorOrderSummary order({
    required String code,
    String title = 'Ship it',
    String project = 'alpha',
    String host = 'studio-box',
  }) => FloorOrderSummary(
    host: host,
    item: factoryItem(id: 'wo-1', title: title),
    code: code,
    projectName: project,
    stage: Stage.implement,
    status: ThreadStatus.running,
    doneSteps: 0,
    totalSteps: 0,
    progressLabel: '',
    summaryLabel: '',
    summaryStatus: ThreadStatus.running,
    dag: const FloorDag(nodes: [], edges: [], defaultSelectedId: null),
  );

  RackSlot slot(
    String id, {
    required String role,
    String? itemId,
    String host = 'studio-box',
  }) => RackSlot(
    slotCode: 'S01',
    host: host,
    role: role,
    detail: 'Item',
    status: ThreadStatus.running,
    agentId: id,
    itemId: itemId,
  );

  final fixed = [
    place(PlaceKind.overview, 'Overview'),
    place(PlaceKind.inbox, 'Needs you'),
  ];
  final projects = [
    NavProject(
      id: '/home/u/alpha',
      name: 'alpha',
      current: [thread('t-1', 'Cache the reads')],
      earlierThreads: const [],
    ),
  ];
  final orders = [order(code: 'WO-101', title: 'Cache the reads')];
  final workers = [
    slot('ag-1', role: 'Implementer', itemId: 'wo-1'),
    slot('ag-2', role: 'Reviewer'),
  ];

  Future<SearchHarness> pumpPopover(
    WidgetTester tester, {
    String query = '',
  }) async {
    final harness = SearchHarness();
    await pumpKit(
      tester,
      Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 320,
            child: _Host(harness, fixed, projects, orders, workers),
          ),
        ],
      ),
      width: 964,
      height: 900,
    );
    if (query.isNotEmpty) {
      // The host listens to the controller and rebuilds the popover with the
      // query it read; the field has the keyboard, as it does in the shell.
      harness.controller.text = query;
      harness.focus.requestFocus();
      await tester.pump();
      await tester.pump();
    }
    return harness;
  }

  testWidgets('tabs switch what the list shows', (tester) async {
    await pumpPopover(tester, query: 'cache');

    // All: the thread and the order both match.
    expect(find.text('Cache the reads'), findsWidgets);
    expect(find.text('WO-101'), findsOneWidget);

    await tester.tap(find.text('Places'));
    await tester.pump();
    expect(find.text('WO-101'), findsNothing);
    expect(find.text('Cache the reads'), findsOneWidget);

    await tester.tap(find.text('Work items'));
    await tester.pump();
    expect(find.text('WO-101'), findsOneWidget);
    expect(find.textContaining('Cache the reads'), findsOneWidget);
  });

  testWidgets('matches a place by ranking and work by its fields', (
    tester,
  ) async {
    await pumpPopover(tester, query: 'needs');
    expect(find.text('Needs you'), findsOneWidget);

    // A work item by code, title, project and host. The query is a part of
    // the code so the field's own text is not the row it finds.
    for (final query in ['WO-10', 'reads', 'alpha', 'studio-box']) {
      await pumpPopover(tester, query: query);
      await tester.tap(find.text('Work items'));
      await tester.pump();
      expect(find.text('WO-101'), findsOneWidget, reason: 'query $query');
    }

    // A worker by role.
    await pumpPopover(tester, query: 'reviewer');
    await tester.tap(find.text('Work items'));
    await tester.pump();
    expect(find.text('Reviewer'), findsOneWidget);
  });

  testWidgets('Enter opens the first result', (tester) async {
    final harness = await pumpPopover(tester, query: 'needs');
    await tester.testTextInput.receiveAction(TextInputAction.done);
    await tester.pump();
    expect(harness.selected, [const Place(PlaceKind.inbox)]);
  });

  testWidgets('Escape calls onClose', (tester) async {
    final harness = await pumpPopover(tester, query: 'needs');
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    expect(harness.closed, greaterThan(0));
  });

  testWidgets('selecting a work item calls onOpenWorkItem with its host', (
    tester,
  ) async {
    final harness = await pumpPopover(tester, query: 'cache');
    await tester.tap(find.text('WO-101'));
    await tester.pump();
    expect(harness.opened, [('studio-box', 'wo-1')]);
  });

  testWidgets('a blank query shows no list', (tester) async {
    await pumpPopover(tester);
    expect(find.text('WO-101'), findsNothing);
    expect(find.text('Needs you'), findsNothing);
    expect(find.text('Cache the reads'), findsNothing);
  });

  testWidgets('no match shows the one line', (tester) async {
    await pumpPopover(tester, query: 'nothing like this');
    expect(find.text('Nothing is called “nothing like this”'), findsOneWidget);
  });
}

/// The popover's host: the controller, focus and the callbacks a test reads.
class SearchHarness {
  final controller = TextEditingController();
  final focus = FocusNode();
  String query = '';
  final selected = <Place>[];
  final opened = <(String, String)>[];
  int closed = 0;
}

class _Host extends StatefulWidget {
  const _Host(
    this.harness,
    this.fixed,
    this.projects,
    this.orders,
    this.workers,
  );

  final SearchHarness harness;
  final List<NavPlace> fixed;
  final List<NavProject> projects;
  final List<FloorOrderSummary> orders;
  final List<RackSlot> workers;

  @override
  State<_Host> createState() => _HostState();
}

class _HostState extends State<_Host> {
  SearchHarness get h => widget.harness;

  void _onText() {
    if (h.controller.text == h.query) return;
    h.query = h.controller.text;
    setState(() {});
  }

  @override
  void initState() {
    super.initState();
    h.controller.addListener(_onText);
  }

  @override
  void didUpdateWidget(_Host old) {
    super.didUpdateWidget(old);
    if (old.harness != widget.harness) {
      old.harness.controller.removeListener(_onText);
      h.controller.addListener(_onText);
    }
  }

  @override
  void dispose() {
    h.controller.removeListener(_onText);
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => SearchPopover(
    controller: h.controller,
    focusNode: h.focus,
    query: h.query,
    fixed: widget.fixed,
    projects: widget.projects,
    workItems: widget.orders,
    workers: widget.workers,
    onQuery: (text) {
      h.query = text;
      setState(() {});
    },
    onSelect: h.selected.add,
    onOpenWorkItem: (host, item) => h.opened.add((host, item)),
    onClose: () {
      h.closed++;
      h.controller.clear();
      h.query = '';
      setState(() {});
    },
  );
}
