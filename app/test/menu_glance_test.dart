import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/app_mode.dart';
import 'package:marshal_app/src/daemon/cli.dart';
import 'package:marshal_app/src/daemon/status.dart';
import 'package:marshal_app/src/menu/desktop.dart';
import 'package:marshal_app/src/menu/host.dart';
import 'package:marshal_app/src/menu/model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/tray_glance.dart';
import 'package:marshal_app/src/ui/shell/window_host.dart';

void main() {
  DaemonStatus running() => DaemonStatus(
    schemaVersion: DaemonStatus.supportedSchema,
    answering: true,
    service: const ServiceState(installed: true, running: true, pid: 4321),
    linger: const LingerState(supported: true, enabled: true),
    daemon: const DaemonInfo(
      version: '0.9.1',
      projects: ['/home/u/src/marshal'],
      children: [],
    ),
  );

  TrayNeed need(String id, String label, {String host = 'local'}) => TrayNeed(
    host: host,
    id: id,
    label: label,
    place: Place.now(host: host, id: id),
  );

  TrayProviderLine provider(
    String id, {
    String label = 'A provider: 1 working',
    List<String> details = const ['Week: 10%'],
    String? full,
  }) => TrayProviderLine(id: id, label: label, details: details, full: full);

  List<String> labelsOf(List<Object> entries) => [
    for (final entry in entries)
      entry is TraySeparator ? '---' : (entry as TrayItem).label,
  ];

  TrayHostGlance hostGlance({
    String name = 'strix',
    bool connected = true,
    String state = 'connected',
    List<TrayNeed> needs = const [],
    bool? paused,
    List<TrayProviderLine> providers = const [],
  }) => TrayHostGlance(
    name: name,
    connected: connected,
    state: state,
    needs: needs,
    paused: paused,
    providers: providers,
  );

  TrayApp appFor({
    required _RecordingTray tray,
    required _RecordingWindow window,
    required List<TrayHostGlance> Function() glances,
    List<TrayHostLine> hosts = const [
      TrayHostLine(name: 'strix', reach: TrayReach.connected),
    ],
    void Function(Place place)? openPlace,
    Future<void> Function(String host, bool paused)? setPaused,
  }) => TrayApp(
    // A missing binary is never spawned: these apps run in connect mode, which
    // asks the daemon nothing. The log path points nowhere writable, so a
    // failure line cannot touch the developer's own log.
    cli: DaemonCli(
      binary: 'not-a-marshal',
      environment: const {'XDG_DATA_HOME': '/dev/null'},
    ),
    window: WindowController(window),
    mode: AppModeStore(null)..choose(AppMode.connect),
    hosts: () => hosts,
    glances: glances,
    openPlace: openPlace,
    setPaused: setPaused,
    host: tray,
  );

  test('one host’s menu reads as the spec’s example', () {
    final glances = [
      TrayHostGlance(
        name: 'local',
        connected: true,
        state: 'connected',
        needs: [need('a', 'Alpha'), need('b', 'Beta')],
        working: 6,
        waiting: 1,
        paused: false,
        providers: [
          provider(
            'opencode-go',
            label: 'OpenCode Go: 43% of the week, 4 working',
          ),
          provider('openscale', label: 'Openscale: 2 of 2 lanes, 3 slower'),
          provider('claude', label: 'Claude: 85% of the week'),
          provider(
            'ollama-cloud',
            label: 'Ollama Cloud: full, back Monday 11:00',
            full: 'Ollama Cloud back Monday',
          ),
        ],
      ),
    ];
    final menu = menuFor(
      appVersion: '0.9.1',
      logExists: true,
      launchAtLogin: false,
      status: running(),
      glances: glances,
    );

    expect(labelsOf(menu.entries), [
      '2 things need you',
      '6 working, 1 waiting',
      '---',
      'OpenCode Go: 43% of the week, 4 working',
      'Openscale: 2 of 2 lanes, 3 slower',
      'Claude: 85% of the week',
      'Ollama Cloud: full, back Monday 11:00',
      'Open Inference…',
      '---',
      'Pause factory',
      'Open Studio',
      'Open Fleet…',
      'Marshal is running',
      '---',
      'Quit',
    ]);
    expect(menu.iconText, 'Ollama Cloud back Monday');
  });

  test('more than ten needs end in a line that opens Now', () {
    final glances = [
      TrayHostGlance(
        name: 'local',
        connected: true,
        state: 'connected',
        needs: [for (var i = 0; i < 12; i++) need('n$i', 'Need $i')],
      ),
    ];
    final entries = glanceEntries(glances);
    final row = entries.first as TrayItem;
    expect(row.id, 'needs');
    expect(row.label, '12 things need you');
    expect(row.children, hasLength(11));
    final children = row.children.cast<TrayItem>();
    expect(children.take(10).map((c) => c.id), [
      for (var i = 0; i < 10; i++) 'need:local|n$i',
    ]);
    final more = children.last;
    expect(more.id, 'needs:more');
    expect(more.label, '2 more…');
    expect(more.place, const Place.now(show: 'needs'));
  });

  test('nothing to do and nothing running say so', () {
    final entries = glanceEntries([
      const TrayHostGlance(name: 'local', connected: true, state: 'connected'),
    ]);
    final needs = entries[0] as TrayItem;
    expect(needs.label, 'Nothing needs you');
    expect(needs.enabled, isFalse);
    expect(needs.children, isEmpty);
    final work = entries[1] as TrayItem;
    expect(work.label, 'Nothing is running');
    expect(work.enabled, isFalse);
  });

  test('a paused factory says what is still finishing', () {
    final entries = glanceEntries([
      const TrayHostGlance(
        name: 'local',
        connected: true,
        state: 'connected',
        working: 6,
        waiting: 1,
        paused: true,
      ),
    ]);
    expect((entries[1] as TrayItem).label, 'Factory paused, 6 finishing');

    final idle = glanceEntries([
      const TrayHostGlance(
        name: 'local',
        connected: true,
        state: 'connected',
        paused: true,
      ),
    ]);
    expect((idle[1] as TrayItem).label, 'Factory paused');
  });

  test('several hosts are each named, and an unreachable one has one line', () {
    final entries = glanceEntries([
      TrayHostGlance(
        name: 'strix',
        connected: true,
        state: 'connected',
        needs: [need('a', 'Alpha', host: 'strix')],
        working: 2,
        providers: [provider('opencode-go')],
      ),
      const TrayHostGlance(
        name: 'tower',
        connected: false,
        state: 'unreachable',
      ),
    ]);
    final items = entries.whereType<TrayItem>().toList();
    expect(items.first.label, '1 thing needs you');
    expect((items.first.children.single as TrayItem).label, 'Alpha (strix)');
    expect(items.firstWhere((i) => i.id == 'work').label, '2 working');
    expect(items.firstWhere((i) => i.id == 'host:strix').label, 'strix');
    expect(
      items.firstWhere((i) => i.id == 'host:tower').label,
      'tower: unreachable',
    );
    expect(items.where((i) => i.id.startsWith('provider:tower|')), isEmpty);
    expect(
      items.firstWhere((i) => i.id == 'provider:strix|opencode-go').children,
      hasLength(1),
    );
    expect(items.last.id, 'inference');
  });

  test('pause names its host only when there are several', () {
    final one = pauseEntries([
      const TrayHostGlance(
        name: 'strix',
        connected: true,
        state: 'connected',
        paused: false,
      ),
    ]);
    expect(one.single.id, 'pause:strix');
    expect(one.single.label, 'Pause factory');

    final several = pauseEntries([
      const TrayHostGlance(
        name: 'strix',
        connected: true,
        state: 'connected',
        paused: false,
      ),
      const TrayHostGlance(
        name: 'tower',
        connected: true,
        state: 'connected',
        paused: true,
      ),
    ]);
    expect(several.map((e) => e.id), ['pause:strix', 'resume:tower']);
    expect(several.map((e) => e.label), [
      'Pause factory on strix',
      'Resume factory on tower',
    ]);
  });

  test('a host whose pause is not known offers none', () {
    expect(
      pauseEntries([
        const TrayHostGlance(
          name: 'strix',
          connected: true,
          state: 'connected',
        ),
      ]),
      isEmpty,
    );
  });

  test('a refused pause is said under the pause row', () {
    final entries = pauseEntries([
      const TrayHostGlance(
        name: 'strix',
        connected: true,
        state: 'connected',
        paused: false,
      ),
    ], failure: 'Could not pause: the daemon refused');
    expect(entries, hasLength(2));
    expect(entries.first.label, 'Pause factory');
    expect(entries.last.id, 'pause-failure');
    expect(entries.last.label, 'Could not pause: the daemon refused');
    expect(entries.last.enabled, isFalse);

    final alone = pauseEntries(
      const [],
      failure: 'Could not resume: the daemon refused',
    );
    expect(alone.single.id, 'pause-failure');
  });

  test('the icon names the first full provider, and nothing when none is', () {
    final glances = [
      TrayHostGlance(
        name: 'local',
        connected: true,
        state: 'connected',
        providers: [
          provider('a'),
          provider('b', full: 'Claude back 04:36'),
          provider('c', full: 'Other full'),
        ],
      ),
    ];
    expect(trayIconText(glances), 'Claude back 04:36');
    expect(
      menuFor(
        appVersion: '0.9.1',
        logExists: true,
        launchAtLogin: false,
        status: running(),
        glances: glances,
      ).iconText,
      'Claude back 04:36',
    );
    expect(
      trayIconText([
        TrayHostGlance(
          name: 'local',
          connected: true,
          state: 'connected',
          providers: [provider('a')],
        ),
      ]),
      '',
    );
  });

  test('choosing what needs you shows the window and opens it there', () async {
    final tray = _RecordingTray();
    final window = _RecordingWindow();
    final opened = <Place>[];
    final app = appFor(
      tray: tray,
      window: window,
      glances: () => [
        hostGlance(
          paused: false,
          needs: [
            const TrayNeed(
              host: 'strix',
              id: 'a',
              label: 'Alpha: waiting',
              place: Place.now(host: 'strix', id: 'a'),
            ),
          ],
        ),
      ],
      openPlace: (place) {
        window.events.add('openPlace');
        opened.add(place);
      },
    );

    await app.refresh();
    await app.select('need:strix|a');

    expect(window.events, ['window.show', 'openPlace']);
    expect(opened, [const Place.now(host: 'strix', id: 'a')]);
  });

  test('Open Inference opens Settings on its Inference section', () async {
    final tray = _RecordingTray();
    final window = _RecordingWindow();
    final opened = <Place>[];
    final app = appFor(
      tray: tray,
      window: window,
      glances: () => [hostGlance(paused: false)],
      openPlace: (place) {
        window.events.add('openPlace');
        opened.add(place);
      },
    );

    await app.refresh();
    await app.select('inference');

    expect(window.events, ['window.show', 'openPlace']);
    expect(opened, [const Place(PlaceKind.settings, section: 'inference')]);
  });

  test('pause and resume ask the host they name', () async {
    final tray = _RecordingTray();
    final window = _RecordingWindow();
    final calls = <(String, bool)>[];
    var paused = false;
    final app = appFor(
      tray: tray,
      window: window,
      glances: () => [hostGlance(paused: paused)],
      setPaused: (host, next) async {
        calls.add((host, next));
        paused = next;
      },
    );

    await app.refresh();
    await app.select('pause:strix');
    expect(calls, [('strix', true)]);
    expect(tray.last.item('resume:strix'), isNotNull);

    await app.select('resume:strix');
    expect(calls, [('strix', true), ('strix', false)]);
    expect(tray.last.item('pause:strix'), isNotNull);
  });

  test(
    'a refused pause is said in the menu and not as a lost daemon',
    () async {
      final tray = _RecordingTray();
      final window = _RecordingWindow();
      final app = appFor(
        tray: tray,
        window: window,
        glances: () => [hostGlance(paused: false)],
        setPaused: (host, paused) async => throw StateError('the lane is busy'),
      );

      await app.refresh();
      await app.select('pause:strix');

      final menu = tray.last;
      final failure = menu.item('pause-failure');
      expect(failure, isNotNull);
      expect(failure!.enabled, isFalse);
      expect(failure.label, startsWith('Could not pause:'));
      expect(failure.label, contains('the lane is busy'));
      expect(
        menu.item('status')!.label,
        isNot(contains('status unavailable')),
        reason: 'a refused pause is not a lost daemon',
      );
      expect(window.events, isEmpty);
    },
  );

  test('the next pause clears the last refusal', () async {
    final tray = _RecordingTray();
    final window = _RecordingWindow();
    var fail = true;
    var paused = false;
    final app = appFor(
      tray: tray,
      window: window,
      glances: () => [hostGlance(paused: paused)],
      setPaused: (host, next) async {
        if (fail) {
          fail = false;
          throw StateError('the lane is busy');
        }
        paused = next;
      },
    );

    await app.refresh();
    await app.select('pause:strix');
    expect(tray.last.item('pause-failure'), isNotNull);

    await app.select('pause:strix');
    expect(tray.last.item('pause-failure'), isNull);
    expect(tray.last.item('resume:strix'), isNotNull);
  });

  test('a failed read of the app’s own state keeps the last menu', () async {
    final tray = _RecordingTray();
    final window = _RecordingWindow();
    var fail = false;
    final app = appFor(
      tray: tray,
      window: window,
      glances: () {
        if (fail) throw StateError('the fleet is not ready');
        return [
          hostGlance(
            paused: false,
            needs: [
              const TrayNeed(
                host: 'strix',
                id: 'a',
                label: 'Alpha: waiting',
                place: Place.now(host: 'strix', id: 'a'),
              ),
            ],
          ),
        ];
      },
    );

    await app.refresh();
    final first = tray.last;
    fail = true;
    await app.refresh();

    expect(tray.shown, hasLength(2));
    expect(tray.last, first);
    expect(tray.last.item('needs')!.label, '1 thing needs you');
  });
}

/// A tray host that records the menus it was shown.
class _RecordingTray implements TrayHost {
  final shown = <TrayMenu>[];

  TrayMenu get last => shown.last;

  @override
  Future<void> show(TrayMenu menu) async => shown.add(menu);

  @override
  Future<void> notify(String message) async {}
}

/// A window that records the calls it got and the order they arrived in.
class _RecordingWindow implements WindowHost {
  final events = <String>[];

  @override
  Future<void> show() async => events.add('window.show');

  @override
  Future<void> hide() async => events.add('window.hide');

  @override
  Future<void> quit() async => events.add('window.quit');

  @override
  void addCloseListener(void Function() listener) {}

  @override
  void removeCloseListener(void Function() listener) {}
}
