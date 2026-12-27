import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/bots_model.dart';
import 'package:marshal_app/src/model/local_time.dart' show exactTimeLabel;
import 'package:marshal_app/src/model/recipes_model.dart';
import 'package:marshal_app/src/model/schedules_model.dart';
import 'package:marshal_app/src/model/section_model.dart';
import 'package:marshal_app/src/model/watches_model.dart';
import 'package:marshal_app/src/ui/automations/automations_place.dart';
import 'package:marshal_app/src/ui/automations/bots_tab.dart';
import 'package:marshal_app/src/ui/automations/recipes_tab.dart';
import 'package:marshal_app/src/ui/automations/schedules_tab.dart';
import 'package:marshal_app/src/ui/automations/watch_form.dart';
import 'package:marshal_app/src/ui/automations/watches_tab.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

/// A transport that answers canned routes and records what was asked, so a
/// widget test exercises the client and its routes without a socket: the
/// widget binding answers every real HTTP request with 400.
class _Scripted implements Transport {
  _Scripted(this._replies);

  /// `METHOD /route` to the answer it gets.
  final Map<String, Response> _replies;

  /// Every request, oldest first.
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final reply = _replies['${request.method} ${request.path}'];
    return reply ??
        Response(
          status: 404,
          body: jsonEncode({'error': 'no canned route for ${request.path}'}),
        );
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// The Schedules and Recipes sections of Automations (F7 decision 4): what a
/// create posts, what run now posts, that a delete confirms first, that a
/// built-in recipe is copy only, and that a recipe's own fields, inputs and
/// target are authored and run.
void main() {
  Map<String, Object?> scheduleJson({
    String id = 's-1',
    String name = 'nightly gate',
  }) => {
    'id': id,
    'name': name,
    'recipe': 'gate',
    'cron': '0 3 * * *',
    'enabled': true,
    'ownerId': 'owner-1',
  };

  Map<String, Object?> recipeJson({
    required String name,
    String? title,
    String? description,
    String kind = 'prompt',
    String? mode,
    bool? auto,
    String prompt = 'Run the gate',
    List<Map<String, Object?>>? inputs,
    Map<String, Object?>? limits,
    String? output,
    bool builtin = false,
  }) => {
    'name': name,
    'title': ?title,
    'description': ?description,
    'kind': kind,
    'mode': ?mode,
    'auto': ?auto,
    'inputs': ?inputs,
    'prompt': prompt,
    'limits': ?limits,
    'output': ?output,
    if (builtin) 'builtin': true,
  };

  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1000, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  /// Types [text] into the field labelled [label].
  Future<void> enter(WidgetTester tester, String label, String text) async {
    final field = find.ancestor(
      of: find.text(label),
      matching: find.byType(Field),
    );
    expect(field, findsWidgets, reason: 'a field labelled $label');
    await tester.enterText(
      find.descendant(of: field.first, matching: find.byType(EditableText)),
      text,
    );
    await tester.pump();
  }

  /// The text the field labelled [label] shows now.
  String fieldText(WidgetTester tester, String label) {
    final field = find.ancestor(
      of: find.text(label),
      matching: find.byType(Field),
    );
    final editable = find.descendant(
      of: field.first,
      matching: find.byType(EditableText),
    );
    return tester.widget<EditableText>(editable).controller.text;
  }

  /// The input inside the [index]th field labelled [label].
  Finder inputOf(String label, {int index = 0}) => find.descendant(
    of: find.ancestor(
      of: find.text(label).at(index),
      matching: find.byType(Field),
    ),
    matching: find.byType(EditableText),
  );

  /// Scrolls [finder] into view and taps it, as a person reading the sheet
  /// would.
  Future<void> tapAt(WidgetTester tester, Finder finder) async {
    await tester.ensureVisible(finder);
    await tester.pumpAndSettle();
    await tester.tap(finder);
    await tester.pumpAndSettle();
  }

  /// Scrolls the field [finder] names into view and types [text] into it.
  Future<void> type(WidgetTester tester, Finder finder, String text) async {
    await tester.ensureVisible(finder);
    await tester.pumpAndSettle();
    await tester.enterText(finder, text);
    await tester.pumpAndSettle();
  }

  testWidgets('create posts a schedule', (tester) async {
    final transport = _Scripted({
      'GET /api/schedules': const Response(status: 200, body: '[]'),
      'POST /api/schedules': Response(
        status: 201,
        body: jsonEncode(scheduleJson(id: 's-new', name: 'nightly gate')),
      ),
    });
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, SchedulesTab(model: model));
    // The header's create: the empty list offers the same one below it.
    await tester.tap(find.text('New schedule').first);
    await tester.pumpAndSettle();
    await enter(tester, 'Name', 'nightly gate');
    await enter(tester, 'Project', '/home/u/marshal');
    await enter(tester, 'Recipe', 'gate');
    await enter(tester, 'Cron', '0 3 * * *');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final posts = [
      for (final request in transport.requests)
        if (request.method == 'POST' && request.path == '/api/schedules')
          request,
    ];
    expect(posts, hasLength(1), reason: 'a create posts once');
    final body = posts.single.body! as Schedule;
    expect(body.name, 'nightly gate');
    expect(body.project, '/home/u/marshal');
    expect(body.recipe, 'gate');
    expect(body.cron, '0 3 * * *');
    expect(model.items.single.id, 's-new');
  });

  testWidgets('a new schedule picks its project, recipe and inputs', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/schedules': const Response(status: 200, body: '[]'),
      'GET /api/recipes': Response(
        status: 200,
        body: jsonEncode([
          {
            'name': 'gate',
            'title': 'The gate',
            'kind': 'prompt',
            'prompt': 'Run the gate on {{ since }}',
            'inputs': [
              {'name': 'since', 'label': 'Since', 'required': true},
            ],
          },
        ]),
      ),
      'POST /api/schedules': Response(
        status: 201,
        body: jsonEncode(scheduleJson(id: 's-new', name: 'nightly gate')),
      ),
    });
    final schedules = SchedulesModel(BridgeClient(transport));
    final recipes = RecipesModel(BridgeClient(transport));
    addTearDown(schedules.dispose);
    addTearDown(recipes.dispose);
    await schedules.load();

    await pump(
      tester,
      SchedulesTab(
        model: schedules,
        projects: const ['/home/u/alpha', '/home/u/app'],
        recipes: recipes,
      ),
    );
    await tester.tap(find.text('New schedule').first);
    await tester.pumpAndSettle();

    // The host's first project is filled in, and another one is picked from
    // the project menu.
    await tester.tap(find.text('Choose a project'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('/home/u/app'));
    await tester.pumpAndSettle();
    await enter(tester, 'Name', 'nightly gate');
    await tester.tap(find.text('Choose a recipe'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('The gate'));
    await tester.pumpAndSettle();
    await enter(tester, 'Since (required)', '1d');
    await enter(tester, 'Cron', '0 3 * * *');
    await enter(tester, 'Timezone', 'Australia/Sydney');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final body =
        transport.requests
                .firstWhere(
                  (request) =>
                      request.method == 'POST' &&
                      request.path == '/api/schedules',
                )
                .body!
            as Schedule;
    expect(body.project, '/home/u/app');
    expect(body.recipe, 'gate');
    expect(body.inputs, {'since': '1d'});
    expect(body.cron, '0 3 * * *');
    expect(body.timezone, 'Australia/Sydney');
  });

  testWidgets('switching to a registered repo clears the project', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/schedules': const Response(status: 200, body: '[]'),
      'GET /api/repos': Response(
        status: 200,
        body: jsonEncode([
          {
            'id': 'acme/widgets',
            'url': 'https://example.com/acme/widgets.git',
            'ownerId': 'owner-1',
            'forge': 'github',
          },
        ]),
      ),
      'POST /api/schedules': Response(
        status: 201,
        body: jsonEncode(scheduleJson(id: 's-new', name: 'nightly gate')),
      ),
    });
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(
      tester,
      SchedulesTab(model: model, projects: const ['/home/u/app']),
    );
    await tester.tap(find.text('New schedule').first);
    await tester.pumpAndSettle();
    await enter(tester, 'Name', 'nightly gate');
    await enter(tester, 'Recipe', 'gate');
    await enter(tester, 'Cron', '0 3 * * *');

    await tester.tap(find.text('Registered repo'));
    await tester.pumpAndSettle();
    expect(model.editing?.project, isNull);
    expect(
      transport.requests.where((request) => request.path == '/api/repos'),
      hasLength(1),
    );
    await tester.tap(find.text('Choose a repository'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('acme/widgets'));
    await tester.pumpAndSettle();
    await enter(tester, 'Ref', 'main');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final body =
        transport.requests
                .firstWhere(
                  (request) =>
                      request.method == 'POST' &&
                      request.path == '/api/schedules',
                )
                .body!
            as Schedule;
    expect(body.project, isNull);
    expect(body.repoID, 'acme/widgets');
    expect(body.ref, 'main');
  });

  testWidgets('switching recipes drops the keys the new one does not declare', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/schedules': const Response(status: 200, body: '[]'),
      'GET /api/recipes': Response(
        status: 200,
        body: jsonEncode([
          {
            'name': 'gate',
            'title': 'The gate',
            'kind': 'prompt',
            'prompt': 'Run the gate on {{ since }}',
            'inputs': [
              {'name': 'since', 'label': 'Since', 'required': true},
            ],
          },
          {
            'name': 'review',
            'title': 'Nightly review',
            'kind': 'prompt',
            'prompt': 'Review {{ branch }}',
            'inputs': [
              {'name': 'branch', 'label': 'Branch'},
            ],
          },
        ]),
      ),
      'POST /api/schedules': Response(
        status: 201,
        body: jsonEncode(scheduleJson(id: 's-new', name: 'nightly gate')),
      ),
    });
    final schedules = SchedulesModel(BridgeClient(transport));
    final recipes = RecipesModel(BridgeClient(transport));
    addTearDown(schedules.dispose);
    addTearDown(recipes.dispose);
    await schedules.load();

    await pump(
      tester,
      SchedulesTab(
        model: schedules,
        projects: const ['/home/u/app'],
        recipes: recipes,
      ),
    );
    await tester.tap(find.text('New schedule').first);
    await tester.pumpAndSettle();
    await enter(tester, 'Name', 'nightly gate');
    await tester.tap(find.text('Choose a recipe'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('The gate'));
    await tester.pumpAndSettle();
    await enter(tester, 'Since (required)', '1d');

    await tester.tap(find.text('The gate'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Nightly review'));
    await tester.pumpAndSettle();
    expect(find.text('Since (required)'), findsNothing);
    await enter(tester, 'Branch', 'main');
    await enter(tester, 'Cron', '0 3 * * *');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final body =
        transport.requests
                .firstWhere(
                  (request) =>
                      request.method == 'POST' &&
                      request.path == '/api/schedules',
                )
                .body!
            as Schedule;
    expect(body.recipe, 'review');
    expect(body.inputs, {'branch': 'main'});
    expect(body.inputs?.containsKey('since'), isFalse);
  });

  testWidgets('a saved schedule shows its diagnostic and runs', (tester) async {
    final transport = _Scripted({
      'GET /api/schedules': Response(
        status: 200,
        body: jsonEncode([
          {
            ...scheduleJson(),
            'project': '/home/u/marshal',
            'diagnostic': 'The recipe "gate" is not stored.',
            'nextRun': '2026-11-18T03:00:00Z',
            'lastRun': '2026-11-17T03:00:00Z',
            'lastRunAgent': 'a-9',
            'lastResult': 'passed',
          },
        ]),
      ),
    });
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    String? opened;

    await pump(
      tester,
      SchedulesTab(model: model, onOpenAgent: (agent) => opened = agent),
    );
    expect(find.textContaining('Needs attention · gate'), findsOneWidget);
    await tester.tap(find.text('nightly gate'));
    await tester.pumpAndSettle();

    expect(find.text('The recipe "gate" is not stored.'), findsOneWidget);
    expect(
      find.text('Next run: ${exactTimeLabel(DateTime.utc(2026, 11, 18, 3))}'),
      findsOneWidget,
    );
    expect(
      find.text(
        'Last run: ${exactTimeLabel(DateTime.utc(2026, 11, 17, 3))} · passed',
      ),
      findsOneWidget,
    );
    await tester.ensureVisible(find.text('Open last run'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Open last run'));
    await tester.pumpAndSettle();
    expect(opened, 'a-9');
  });

  testWidgets('a schedule with no zone of its own says its cron is in UTC', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/schedules': Response(
        status: 200,
        body: jsonEncode([
          {...scheduleJson(), 'project': '/home/u/marshal'},
        ]),
      ),
    });
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, SchedulesTab(model: model));

    expect(find.textContaining('0 3 * * * UTC'), findsOneWidget);
  });

  testWidgets('an unedited open schedule follows a live refresh', (
    tester,
  ) async {
    final replies = <String, Response>{
      'GET /api/schedules': Response(
        status: 200,
        body: jsonEncode([
          {
            ...scheduleJson(),
            'project': '/home/u/marshal',
            'cron': '0 3 * * *',
          },
        ]),
      ),
    };
    final transport = _Scripted(replies);
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, SchedulesTab(model: model));
    await tester.tap(find.text('nightly gate'));
    await tester.pumpAndSettle();
    expect(fieldText(tester, 'Cron'), '0 3 * * *');

    // Another surface changed the schedule; a live refresh follows the row,
    // its fields included, so the next edit does not save the stale values.
    replies['GET /api/schedules'] = Response(
      status: 200,
      body: jsonEncode([
        {
          ...scheduleJson(name: 'nightly updated'),
          'project': '/home/u/marshal',
          'cron': '0 5 * * *',
        },
      ]),
    );
    await model.refreshIfLoaded();
    await tester.pumpAndSettle();

    expect(fieldText(tester, 'Name'), 'nightly updated');
    expect(fieldText(tester, 'Cron'), '0 5 * * *');
  });

  testWidgets('a live refresh never clobbers an unsaved edit', (tester) async {
    final replies = <String, Response>{
      'GET /api/schedules': Response(
        status: 200,
        body: jsonEncode([
          {...scheduleJson(), 'project': '/home/u/marshal'},
        ]),
      ),
    };
    final transport = _Scripted(replies);
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, SchedulesTab(model: model));
    await tester.tap(find.text('nightly gate'));
    await tester.pumpAndSettle();
    await enter(tester, 'Name', 'my edit');

    replies['GET /api/schedules'] = Response(
      status: 200,
      body: jsonEncode([
        {
          ...scheduleJson(name: 'changed elsewhere'),
          'project': '/home/u/marshal',
          'cron': '0 5 * * *',
        },
      ]),
    );
    await model.refreshIfLoaded();
    await tester.pumpAndSettle();

    expect(fieldText(tester, 'Name'), 'my edit');
    expect(fieldText(tester, 'Cron'), '0 3 * * *');
  });

  testWidgets('run now posts', (tester) async {
    final transport = _Scripted({
      'GET /api/schedules': Response(
        status: 200,
        body: jsonEncode([scheduleJson()]),
      ),
      'POST /api/schedules/s-1/run': const Response(
        status: 202,
        body: '{"agentId":"a-9"}',
      ),
    });
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, SchedulesTab(model: model));
    await tester.tap(find.text('nightly gate'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Run it now'));
    await tester.pumpAndSettle();

    final runs = [
      for (final request in transport.requests)
        if (request.method == 'POST' &&
            request.path == '/api/schedules/s-1/run')
          request,
    ];
    expect(runs, hasLength(1));
    expect(find.textContaining('Started'), findsOneWidget);
  });

  testWidgets('delete confirms', (tester) async {
    final transport = _Scripted({
      'GET /api/schedules': Response(
        status: 200,
        body: jsonEncode([scheduleJson()]),
      ),
      'DELETE /api/schedules/s-1': const Response(
        status: 200,
        body: '{"status":"deleted"}',
      ),
    });
    final model = SchedulesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, SchedulesTab(model: model));
    await tester.tap(find.text('nightly gate'));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.text('Delete this schedule'));
    await tester.tap(find.text('Delete this schedule'));
    await tester.pumpAndSettle();

    // Nothing is deleted until the confirmation is answered, and it names
    // what is lost.
    expect(
      transport.requests.where((request) => request.method == 'DELETE'),
      isEmpty,
    );
    expect(find.text('Delete nightly gate?'), findsOneWidget);

    await tester.tap(find.text('Delete it'));
    await tester.pumpAndSettle();
    expect(
      transport.requests.where(
        (request) =>
            request.method == 'DELETE' && request.path == '/api/schedules/s-1',
      ),
      hasLength(1),
    );
    expect(model.items, isEmpty);
  });

  testWidgets('a built-in recipe is copy only', (tester) async {
    final transport = _Scripted({
      'GET /api/recipes': Response(
        status: 200,
        body: jsonEncode([
          recipeJson(name: 'gate', title: 'The gate', builtin: true),
          recipeJson(name: 'nightly-gate', title: 'Nightly gate'),
        ]),
      ),
      'POST /api/recipes/gate/copy': Response(
        status: 201,
        body: jsonEncode(recipeJson(name: 'my-gate')),
      ),
    });
    final model = RecipesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, RecipesTab(model: model));
    await tester.tap(find.text('The gate'));
    await tester.pumpAndSettle();

    // A built-in cannot be edited or deleted: Save has nothing to do, its
    // fields are read only, and no delete is offered.
    expect(tester.widget<Btn>(find.widgetWithText(Btn, 'Save')).onTap, isNull);
    expect(find.text('Delete this recipe'), findsNothing);
    final title = tester.widget<Field>(
      find.ancestor(of: find.text('Title'), matching: find.byType(Field)),
    );
    expect(title.enabled, isFalse);

    await type(tester, inputOf('Copy it as'), 'my-gate');
    await tapAt(tester, find.text('Copy it'));

    final copies = [
      for (final request in transport.requests)
        if (request.method == 'POST' &&
            request.path == '/api/recipes/gate/copy')
          request,
    ];
    expect(copies, hasLength(1));
    expect((copies.single.body! as RecipeCopy).name, 'my-gate');
    expect(model.items.map((recipe) => recipe.name), contains('my-gate'));
  });

  /// The place with every tab's real widget, wired the way `main.dart` wires
  /// its one New automation (F9 B4).
  Widget place({
    required BotsModel bots,
    required SchedulesModel schedules,
    required WatchesModel watches,
    required RecipesModel recipes,
    int tab = 0,
    void Function(int tab)? onNewCalled,
  }) => AutomationsPlace(
    tab: tab,
    bots: (tabs, state) => BotsTab(model: bots, tabs: tabs, state: state),
    schedules: (tabs, state) =>
        SchedulesTab(model: schedules, tabs: tabs, state: state),
    watches: (tabs, state) =>
        WatchesTab(model: watches, tabs: tabs, state: state),
    recipes: (tabs, state) =>
        RecipesTab(model: recipes, tabs: tabs, state: state),
    onNew: (tab, context) async {
      onNewCalled?.call(tab);
      switch (tab) {
        case 1:
          SchedulesTab.create(context, schedules);
        case 2:
          await showWatchForm(context, watches);
        case 3:
          RecipesTab.create(context, recipes);
      }
    },
  );

  testWidgets('New automation starts a schedule', (tester) async {
    final now = DateTime.utc(2026, 11, 17, 4);
    final bots = BotsModel.fixture(const [], now: now);
    final schedules = SchedulesModel.fixture(const <Schedule>[]);
    final watches = WatchesModel.fixture(const [], now: now, host: 'local');
    final recipes = RecipesModel.fixture(const []);
    for (final model in <SectionModel<Object>>[
      bots,
      schedules,
      watches,
      recipes,
    ]) {
      addTearDown(model.dispose);
      await model.load();
    }

    await pump(
      tester,
      place(
        bots: bots,
        schedules: schedules,
        watches: watches,
        recipes: recipes,
      ),
    );
    await tester.tap(find.text('New automation'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Schedule'));
    await tester.pumpAndSettle();

    // The form the section page's own New opens, for a blank schedule: the
    // shared detail with nothing typed and nothing to save yet.
    expect(find.text('New schedule'), findsOneWidget);
    expect(schedules.editing?.id, isEmpty);
    expect(schedules.isCreating, isTrue);
    expect(tester.widget<Btn>(find.widgetWithText(Btn, 'Save')).onTap, isNull);
    final fields = tester.widgetList<EditableText>(find.byType(EditableText));
    expect(fields, hasLength(5));
    expect(
      fields.every((field) => field.controller.text.isEmpty),
      isTrue,
      reason: 'a new schedule starts blank',
    );
  });

  testWidgets('Schedules has one New', (tester) async {
    final now = DateTime.utc(2026, 11, 17, 4);
    final bots = BotsModel.fixture(const [], now: now);
    final schedules = SchedulesModel.fixture(const <Schedule>[]);
    final watches = WatchesModel.fixture(const [], now: now, host: 'local');
    final recipes = RecipesModel.fixture(const []);
    for (final model in <SectionModel<Object>>[
      bots,
      schedules,
      watches,
      recipes,
    ]) {
      addTearDown(model.dispose);
      await model.load();
    }

    await pump(
      tester,
      place(
        bots: bots,
        schedules: schedules,
        watches: watches,
        recipes: recipes,
        tab: 1,
      ),
    );

    // Schedules draws its own New, so the place's one New is not drawn beside
    // it. On an empty list, SectionPage omits the duplicate header button so
    // the empty state offers the single create action (§7).
    expect(find.text('New automation'), findsNothing);
    expect(find.text('New schedule'), findsOneWidget);
  });

  testWidgets('the menu offers only the kinds that can be made', (
    tester,
  ) async {
    final now = DateTime.utc(2026, 11, 17, 4);
    final bots = BotsModel.fixture(const [], now: now);
    final schedules = SchedulesModel.fixture(const <Schedule>[]);
    final watches = WatchesModel.fixture(const [], now: now, host: 'local');
    final recipes = RecipesModel.fixture(const [
      Recipe(
        name: 'gate',
        title: 'The gate',
        kind: 'prompt',
        prompt: 'Run the gate',
        builtin: true,
      ),
    ]);
    for (final model in <SectionModel<Object>>[
      bots,
      schedules,
      watches,
      recipes,
    ]) {
      addTearDown(model.dispose);
      await model.load();
    }

    final called = <int>[];
    await pump(
      tester,
      place(
        bots: bots,
        schedules: schedules,
        watches: watches,
        recipes: recipes,
        onNewCalled: called.add,
      ),
    );
    await tester.tap(find.text('New automation'));
    await tester.pumpAndSettle();

    // Bots is set per project and has no create of its own, so it is not
    // offered; the three that can be started are.
    final menu = tester.widget<Menu>(find.byType(Menu));
    expect(
      [for (final choice in menu.choices) choice.name],
      ['Schedule', 'Watch', 'Recipe'],
    );

    // A recipe is started through its own create: the Recipe choice calls the
    // place's onNew with tab 3, which opens the blank recipe form.
    await tester.tap(find.text('Recipe'));
    await tester.pumpAndSettle();
    expect(called, [3]);
    expect(recipes.isCreating, isTrue);
    expect(find.text('New recipe'), findsOneWidget);
    expect(tester.widget<Btn>(find.widgetWithText(Btn, 'Save')).onTap, isNull);
    await type(tester, inputOf('Name'), 'nightly-gate');
    await type(tester, inputOf('Prompt'), 'Run the gate');
    expect(
      tester.widget<Btn>(find.widgetWithText(Btn, 'Save')).onTap,
      isNotNull,
    );
  });

  testWidgets('creating a recipe sends every field', (tester) async {
    final transport = _Scripted({
      'GET /api/recipes': Response(
        status: 200,
        body: jsonEncode([
          recipeJson(name: 'gate', title: 'The gate', builtin: true),
        ]),
      ),
      'GET /api/repos': const Response(status: 200, body: '[]'),
      'PUT /api/recipes/nightly-gate': Response(
        status: 200,
        body: jsonEncode(
          recipeJson(
            name: 'nightly-gate',
            title: 'Nightly gate',
            description: 'Run the gate nightly',
            kind: 'sdd',
            mode: 'ask',
            prompt: 'Run the gate on {{ branch }}',
            inputs: const [
              {'name': 'branch', 'label': 'Branch', 'required': true},
            ],
            limits: const {'maxMinutes': 30, 'maxUsd': 2.5},
            output: 'ci-result',
          ),
        ),
      ),
    });
    final model = RecipesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, RecipesTab(model: model));
    await tapAt(tester, find.text('New recipe'));
    expect(model.isCreating, isTrue);

    await type(tester, inputOf('Name'), 'nightly-gate');
    await type(tester, inputOf('Title'), 'Nightly gate');
    await type(tester, inputOf('Description'), 'Run the gate nightly');
    await type(tester, inputOf('Prompt'), 'Run the gate on {{ branch }}');

    await tapAt(tester, find.widgetWithText(Btn, 'sdd'));
    await tapAt(tester, find.widgetWithText(Btn, 'ask'));
    await tapAt(tester, find.widgetWithText(Btn, 'ci-result'));
    await type(tester, inputOf('Time limit, in minutes'), '30');
    await type(tester, inputOf('Spend limit, in dollars'), '2.5');

    await tapAt(tester, find.text('Add input'));
    await type(tester, inputOf('Name', index: 1), 'branch');
    await type(tester, inputOf('Label'), 'Branch');
    await tapAt(tester, find.widgetWithText(Btn, 'Required'));

    await tapAt(tester, find.widgetWithText(Btn, 'Save'));

    final puts = [
      for (final request in transport.requests)
        if (request.method == 'PUT' &&
            request.path == '/api/recipes/nightly-gate')
          request,
    ];
    expect(puts, hasLength(1));
    final body = puts.single.body! as Recipe;
    expect(body.name, 'nightly-gate');
    expect(body.title, 'Nightly gate');
    expect(body.description, 'Run the gate nightly');
    expect(body.kind, 'sdd');
    expect(body.mode, 'ask');
    expect(body.auto, isNull);
    expect(body.output, 'ci-result');
    expect(body.limits?.maxMinutes, 30);
    expect(body.limits?.maxUSD, 2.5);
    expect(body.inputs, hasLength(1));
    expect(body.inputs!.single.name, 'branch');
    expect(body.inputs!.single.label, 'Branch');
    expect(body.inputs!.single.required, isTrue);
    expect(body.prompt, 'Run the gate on {{ branch }}');
    expect(model.items.map((recipe) => recipe.name), contains('nightly-gate'));
    expect(model.isCreating, isFalse);
  });

  testWidgets('a built-in run takes its required inputs', (tester) async {
    final opened = <String>[];
    final transport = _Scripted({
      'GET /api/recipes': Response(
        status: 200,
        body: jsonEncode([
          recipeJson(
            name: 'gate',
            title: 'The gate',
            mode: 'ask',
            inputs: const [
              {'name': 'branch', 'label': 'Branch', 'required': true},
            ],
            builtin: true,
          ),
        ]),
      ),
      'GET /api/repos': const Response(status: 200, body: '[]'),
      'POST /api/recipes/gate/run': const Response(
        status: 202,
        body: '{"agentId":"a-7"}',
      ),
    });
    final model = RecipesModel(
      BridgeClient(transport),
      projects: const ['/home/u/marshal'],
    );
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, RecipesTab(model: model, onOpenAgent: opened.add));
    await tapAt(tester, find.text('The gate'));

    // A required input left blank refuses in place, before anything is posted.
    await tapAt(tester, find.widgetWithText(Btn, 'Run it'));
    expect(
      transport.requests.where((request) => request.path.endsWith('/run')),
      isEmpty,
    );
    expect(
      find.text('Answer Branch (required) before running it.'),
      findsOneWidget,
    );

    await type(tester, inputOf('Branch (required)'), 'main');
    await tapAt(tester, find.widgetWithText(Btn, 'Run it'));

    final runs = [
      for (final request in transport.requests)
        if (request.method == 'POST' && request.path == '/api/recipes/gate/run')
          request,
    ];
    expect(runs, hasLength(1));
    final body = runs.single.body! as RecipeRun;
    expect(body.project, '/home/u/marshal');
    expect(body.repoID, isEmpty);
    expect(body.ref, isEmpty);
    expect(body.inputs, {'branch': 'main'});

    await tapAt(tester, find.widgetWithText(Btn, 'Open agent'));
    expect(opened, ['a-7']);
  });

  testWidgets('a run can target a repository and ref', (tester) async {
    final transport = _Scripted({
      'GET /api/recipes': Response(
        status: 200,
        body: jsonEncode([
          recipeJson(
            name: 'gate',
            title: 'The gate',
            mode: 'ask',
            inputs: const [
              {'name': 'branch', 'label': 'Branch', 'required': true},
            ],
            builtin: true,
          ),
        ]),
      ),
      'GET /api/repos': Response(
        status: 200,
        body: jsonEncode([
          {
            'id': 'acme/widgets',
            'url': 'https://example.com/acme/widgets.git',
            'ownerId': 'owner-1',
          },
        ]),
      ),
      'POST /api/recipes/gate/run': const Response(
        status: 202,
        body: '{"agentId":"a-8"}',
      ),
    });
    final model = RecipesModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    expect(model.repos.single.id, 'acme/widgets');

    await pump(tester, RecipesTab(model: model));
    await tapAt(tester, find.text('The gate'));

    await type(tester, inputOf('Branch (required)'), 'main');
    await tapAt(tester, find.widgetWithText(Btn, 'Repository'));
    await tapAt(tester, find.widgetWithText(Btn, 'Choose a repository'));
    await tester.tap(find.text('acme/widgets'));
    await tester.pumpAndSettle();
    await type(tester, inputOf('Ref'), 'release');
    await tapAt(tester, find.widgetWithText(Btn, 'Run it'));

    final runs = [
      for (final request in transport.requests)
        if (request.method == 'POST' && request.path == '/api/recipes/gate/run')
          request,
    ];
    expect(runs, hasLength(1));
    final body = runs.single.body! as RecipeRun;
    expect(body.project, isEmpty);
    expect(body.repoID, 'acme/widgets');
    expect(body.ref, 'release');
    expect(body.inputs, {'branch': 'main'});
  });

  testWidgets('every tab carries its count', (tester) async {
    final now = DateTime.utc(2026, 11, 17, 4);
    final bots = BotsModel.fixture(const [
      Bot.review(project: '/home/u/marshal'),
      Bot.review(project: '/home/u/gadgets'),
    ], now: now);
    final schedules = SchedulesModel.fixture([
      for (var i = 0; i < 3; i++)
        Schedule(
          id: 's-$i',
          name: 'schedule $i',
          recipe: 'gate',
          cron: '0 3 * * *',
          enabled: true,
          ownerID: 'owner-1',
        ),
    ]);
    final watches = WatchesModel.fixture(
      const [
        WatchInfo(
          agentID: 'studio',
          id: 'w-1',
          name: 'the gate',
          kind: 'command',
          state: 'watching',
          mode: 'interval',
          intervalMs: 60000,
          fireCount: 0,
          createdAt: 1763352000000,
          samples: [],
        ),
      ],
      now: now,
      host: 'local',
    );
    final recipes = RecipesModel.fixture([
      for (var i = 0; i < 4; i++)
        Recipe(
          name: 'recipe-$i',
          title: 'Recipe $i',
          kind: 'prompt',
          prompt: 'Run it',
        ),
    ]);
    for (final model in <SectionModel<Object>>[
      bots,
      schedules,
      watches,
      recipes,
    ]) {
      addTearDown(model.dispose);
      await model.load();
    }

    await pump(
      tester,
      AutomationsPlace(
        bots: (tabs, state) => BotsTab(model: bots, tabs: tabs, state: state),
        schedules: (tabs, state) =>
            SchedulesTab(model: schedules, tabs: tabs, state: state),
        watches: (tabs, state) =>
            WatchesTab(model: watches, tabs: tabs, state: state),
        recipes: (tabs, state) =>
            RecipesTab(model: recipes, tabs: tabs, state: state),
        counts: () => {
          0: bots.items.length,
          1: schedules.items.length,
          2: watches.items.length,
          3: recipes.items.length,
        },
      ),
    );

    // Bots, Schedules, Watches and Recipes: the four tabs say how many entries
    // each one holds, from the model that holds them.
    final bar = tester.widget<Tabs>(find.byType(Tabs));
    expect([for (final item in bar.tabs) item.count], [2, 3, 1, 4]);
  });

  testWidgets('a section read after the place opened is counted', (
    tester,
  ) async {
    final now = DateTime.utc(2026, 11, 17, 4);
    final bots = BotsModel.fixture(const [
      Bot.review(project: '/home/u/marshal'),
      Bot.review(project: '/home/u/gadgets'),
    ], now: now);
    final schedules = SchedulesModel.fixture(const <Schedule>[]);
    final watches = WatchesModel.fixture(const [], now: now, host: 'local');
    final recipes = RecipesModel.fixture(const []);
    for (final model in <SectionModel<Object>>[
      bots,
      schedules,
      watches,
      recipes,
    ]) {
      addTearDown(model.dispose);
    }
    await pump(
      tester,
      AutomationsPlace(
        bots: (tabs, state) => BotsTab(model: bots, tabs: tabs, state: state),
        schedules: (tabs, state) =>
            SchedulesTab(model: schedules, tabs: tabs, state: state),
        watches: (tabs, state) =>
            WatchesTab(model: watches, tabs: tabs, state: state),
        recipes: (tabs, state) =>
            RecipesTab(model: recipes, tabs: tabs, state: state),
        changes: bots,
        counts: () => {0: bots.items.length},
      ),
    );
    int? count() => tester.widget<Tabs>(find.byType(Tabs)).tabs.first.count;
    expect(count(), 0);

    await bots.load();
    await tester.pumpAndSettle();
    expect(count(), 2);
  });
}
