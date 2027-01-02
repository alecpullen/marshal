/// The kit gallery: one screen showing every kit component in every variant
/// and state (design-system.md §10, f0-foundations.md decision 2).
///
/// It is reachable only from the tests and from the debug entry
/// `lib/gallery_main.dart`; the shipped app never shows it. It is a screen
/// like any other, so it imports the kit and nothing else, and it is the
/// first entry in the registry of screens the enforcement tests pump.
library;

import 'dart:convert';
import 'dart:typed_data';

import 'package:flutter/widgets.dart' show ColoredBox;

import '../../model/run_model.dart' show RunLane;
import '../../model/section_model.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';

/// The file-name form of a gallery section's [name]: lower case, with every run
/// of characters other than letters and digits as one hyphen, and none at
/// either end. 'RowMotion, Announcer' is 'rowmotion-announcer'.
String gallerySlug(String name) => name
    .toLowerCase()
    .replaceAll(RegExp(r'[^a-z0-9]+'), '-')
    .replaceAll(RegExp(r'^-+|-+$'), '');

/// One section of the gallery: its label and its specimens on the page's own
/// background, in a boundary that is pictured by itself.
class GallerySection extends StatelessWidget {
  const GallerySection({
    super.key,
    required this.name,
    required this.specimens,
  });

  final String name;
  final List<Widget> specimens;

  /// The key of the boundary a test pictures.
  static Key pictureKey(String name) =>
      ValueKey('gallery-section-${gallerySlug(name)}');

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return RepaintBoundary(
      key: pictureKey(name),
      child: ColoredBox(
        color: e.bg,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Label(name),
            const SizedBox(height: Space.s12),
            for (final (i, specimen) in specimens.indexed) ...[
              if (i > 0) const SizedBox(height: Space.s12),
              specimen,
            ],
          ],
        ),
      ),
    );
  }
}

/// The gallery. With [state] it draws that §7 state instead of its content,
/// as every screen that shows data must be able to.
class Gallery extends StatefulWidget {
  const Gallery({super.key, this.state, this.onToggleTheme});

  /// The data state to show; null is the ready state, with everything.
  final StateKind? state;

  /// Switches between light and dark, when the host offers it.
  final VoidCallback? onToggleTheme;

  @override
  State<Gallery> createState() => _GalleryState();
}

/// The fixed times the status line's specimens are drawn with, so no
/// specimen keeps a timer running.
final _galleryNow = DateTime.utc(2026, 12, 28, 10, 0, 12);
final _gallerySince = DateTime.utc(2026, 12, 28, 10, 0, 0);

class _GalleryState extends State<Gallery> {
  int _tab = 0;
  int _filter = 0;
  bool _boxOpened = false;

  /// The composer specimen's text, which the gallery never edits.
  late final TextEditingController _composer = TextEditingController();

  static void _noop() {}

  static void _choose(int _) {}

  @override
  void dispose() {
    _composer.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final toggle = widget.onToggleTheme;
    final actions = <Widget>[
      Btn.primary(
        'Open the sheet',
        icon: Glyphs.rectangle_on_rectangle,
        onTap: () => Sheet.show<void>(context, _sheet(context)),
      ),
      if (toggle != null)
        Btn(e.isDark ? 'Show light' : 'Show dark', onTap: toggle),
    ];

    final state = widget.state;
    if (state != null && state != StateKind.stale) {
      return PageBody(
        title: 'Kit gallery',
        subtitle: 'Every component in every variant and state',
        actions: actions,
        children: [_stateOnly(state)],
      );
    }

    return PageBody(
      title: 'Kit gallery',
      subtitle: 'Every component in every variant and state',
      actions: actions,
      children: [
        if (state == StateKind.stale) ...[
          const StateMessage.stale(
            age: '4m',
            detail: 'Reconnecting to studio-box',
          ),
          const SizedBox(height: Space.s24),
        ],
        ..._section('Type', _type(e)),
        ..._section('Box', _boxes()),
        ..._section('Hairline', _hairlines()),
        ..._section('Btn', _buttons()),
        ..._section('LinkActions', _linkActions()),
        ..._section('SplitBtn', _splitButtons()),
        ..._section('IconBtn', _iconButtons()),
        ..._section('NewButton', _newButtons()),
        ..._section('Pill', _pills()),
        ..._section('Dot', _dots(e)),
        ..._section('RunningBar', _runningBars()),
        ..._section('RowMotion, Announcer', _rowMotions()),
        ..._section('MotionColumn, Disclose, Appear, FadeOnChange', _motion(e)),
        ..._section('Label', _labels()),
        ..._section('Tabs', _tabs()),
        ..._section('Segments', _segments()),
        ..._section('StageMarker', _stageMarkers()),
        ..._section('ChoiceRow', _choiceRow()),
        ..._section('OptionList', _optionLists()),
        ..._section('ChoiceMark, PickRow, GroupRow', _pickRows()),
        ..._section('Activity', _activity()),
        ..._section('Lanes', _lanes()),
        ..._section('TaskGraph', _graphs()),
        ..._section('Meter', _meters()),
        ..._section('Spark', _spark()),
        ..._section('TimeTrack', _timeTracks()),
        ..._section('Chart', _charts()),
        ..._section('DayChart', _dayCharts()),
        ..._section('ShareWeek', _shareWeeks()),
        ..._section('CheckStrip', _strips()),
        ..._section('DiffView', _diffViews()),
        ..._section('GateList', _gateLists()),
        ..._section('Rows', _rows()),
        ..._section('PropertyList', _propertyLists()),
        ..._section('FactList', _factLists()),
        ..._section('WorkRow', _workRows()),
        ..._section('LargeTitleScaffold', _largeTitles()),
        ..._section('PlanChecklist', _planChecklists()),
        ..._section('PhaseBar', _phaseBars()),
        ..._section('WorkerLine', _workerLines()),
        ..._section('DocumentPanel', _documentPanels()),
        ..._section('PlansCard', _plansCards()),
        ..._section('KitTable', _kitTables()),
        ..._section('SwipeRow', _swipeRows()),
        ..._section('ActionBar', _actionBars()),
        ..._section('TabBarBottom', _tabBarBottoms()),
        ..._section('TriageDeck', _triageDecks()),
        ..._section('CommandPalette', _commandPalettes()),
        ..._section('RankedList', _rankedLists()),
        ..._section('NavRow', _navRows()),
        ..._section('NavPanel', _navPanels()),
        ..._section('BrandMark, SearchButton', _brand()),
        ..._section('StudioBar, BrandToggle, BarFilter', _barParts()),
        ..._section('SplitFrame, ListHeader', _splitFrames()),
        ..._section('HoverMenu', _hoverMenus()),
        ..._section('AskCard', _asks()),
        ..._section('WhyBlock', _whyBlocks()),
        ..._section('DetailPane', _detailPanes()),
        ..._section('PrCard', _pulls()),
        ..._section('ThreadRow', _threads()),
        ..._section('TalkRow', _talkRows()),
        ..._section('WatchBox', _watchBoxes(context)),
        ..._section('TurnPrompt', _turnPrompts()),
        ..._section('StepHeader', _stepHeaders()),
        ..._section('TaskCard', _taskCards()),
        ..._section('WorkLine', _workLines()),
        ..._section('ProgressLines', _progressLines()),
        ..._section('FindingRow', _findingRows()),
        ..._section('ToolRow', _toolRows()),
        ..._section('Narration', _narrations()),
        ..._section('Notice', _notices()),
        ..._section('ThinkingPeek, ThoughtLine', _thinking()),
        ..._section('OutputBlock', _outputBlocks()),
        ..._section('CodeDisplay', _codeDisplays()),
        ..._section('LiveRow', _liveRows()),
        ..._section('Composer', _composers()),
        ..._section('StateMessage', _states()),
        ..._section('PicturePair', _picturePairs()),
        ..._section('Field', _fields()),
        ..._section('Menu', _menus()),
        ..._section('AccountRow, ActionRow', _accountRows()),
        ..._section('GaugeButton', _gaugeButtons()),
        ..._section('ProviderBlock', _providerBlocks()),
        ..._section('InferencePanel', _inferencePanels()),
        ..._section('Segmented, Toggle, TickRow', _controls()),
        ..._section('OrderList', _orderLists()),
        ..._section('GroupCard', _groupCards()),
        ..._section('AttentionLine', [
          AttentionLine(
            'Ollama is paused until 23:40. Its work is going to Openscale.',
            action: 'See',
            onAction: _nothing,
          ),
        ]),
        ..._section('AlertCard', [
          AlertCard(
            title: 'The factory has stopped',
            detail:
                'Nothing moves until Marshal restarts. Run this on '
                'studio-box:',
            status: Status.failed,
            age: '4m',
            command: 'marshal daemon restart',
            actions: [Btn('Copy command', onTap: _nothing)],
          ),
          AlertCard(
            title: 'The factory hit an error 3 times in a row',
            detail:
                'It keeps trying. The error: tick: item item-1 failed, and '
                'the next step is waiting for you to look at the work item '
                'and decide what to do about it.',
            status: Status.needsYou,
          ),
          AlertCard(
            title: 'A new build is ready',
            detail: 'It loads when nothing is running.',
            status: Status.idle,
          ),
        ]),
        ..._section('ShareList', _shares()),
        ..._section('SuggestionMenu', _suggestions()),
        ..._section('Sheet', [
          Box(child: _sheet(context)),
          _fullHeightSheet(context),
          _wideFullHeightSheet(context),
        ]),
        ..._section('Tip', [_tip(e)]),
        ..._section('Peek', [_peek()]),
        ..._section('Factory Floor', _factoryFloor(e)),
        ..._section('SectionPage', [_sectionPage()]),
        ..._section('CutText', _cutTexts(e)),
      ],
    );
  }

  /// `PicturePair`: two captioned pictures, a press opening one full size, and
  /// its loading, missing and failed states.
  List<Widget> _picturePairs() {
    // A 1x1 transparent PNG: the gallery specimen needs real decodable bytes.
    final png = Uint8List.fromList(
      base64Decode(
        'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR4nGP4z8DwHwAFAAH/iZk9HQAAAABJRU5ErkJggg==',
      ),
    );
    return [
      PicturePair(
        before: PictureTile(caption: 'Before', bytes: png),
        after: PictureTile(caption: 'After', bytes: png),
        semanticLabel: 'work item, ready, 390, light',
      ),
      PicturePair(
        after: PictureTile(caption: 'After', bytes: png),
        semanticLabel: 'a new screen, ready, 390, light',
      ),
      PicturePair(
        before: PictureTile(caption: 'Before', missing: true),
        after: PictureTile(
          caption: 'After',
          failure: 'The picture could not be read.',
          onRetry: _noop,
        ),
        semanticLabel: 'work item, error, 1440, dark',
      ),
      PicturePair(
        before: PictureTile(caption: 'Before', loading: true),
        after: PictureTile(caption: 'After', loading: true),
        semanticLabel: 'work item, loading, 390, dark',
      ),
    ];
  }

  /// One section: its label, then its specimens a gap apart.
  /// The lanes view of a run: two tasks, each with what its four roles did.
  List<Widget> _lanes() => [
    Lanes(
      lanes: RunLane.all,
      rows: const [
        LaneRow(
          title: 'Task 1 · Read the item',
          detail: 'Committed',
          cells: [
            LaneCell(status: Status.ready, words: 'Passed'),
            LaneCell(
              status: Status.ready,
              words: 'Passed',
              note: 'go test ./... passed',
            ),
            LaneCell(status: Status.ready, words: 'Approved'),
            LaneCell(status: Status.ready, words: 'Passed', note: 'a1b2c3d'),
          ],
        ),
        LaneRow(
          title: 'Task 2 · Approve it',
          detail: 'Repairing',
          cells: [
            LaneCell(status: Status.running, words: 'Running'),
            LaneCell(status: Status.idle, words: 'Pending'),
            LaneCell(status: Status.failed, words: 'Failed', note: '1 round'),
            LaneCell(status: Status.idle, words: 'Pending'),
          ],
        ),
      ],
    ),
  ];

  /// The graph view: three tasks in two dependency layers, with straight edges.
  List<Widget> _graphs() => [
    TaskGraph(
      nodes: const [
        GraphNode(number: 1, label: '1 · Read', layer: 0, index: 0),
        GraphNode(number: 2, label: '2 · Approve', layer: 1, index: 0),
        GraphNode(
          number: 3,
          label: '3 · Ship',
          layer: 2,
          index: 0,
          status: Status.running,
        ),
      ],
      edges: const [GraphEdge(from: 1, to: 2), GraphEdge(from: 2, to: 3)],
    ),
    const TaskGraph(nodes: [], edges: []),
  ];

  List<Widget> _section(String name, List<Widget> specimens) => [
    GallerySection(name: name, specimens: specimens),
    const SizedBox(height: Space.s32),
  ];

  /// Specimens side by side, wrapping on a narrow window.
  Widget _row(List<Widget> children) => Wrap(
    spacing: Space.s12,
    runSpacing: Space.s12,
    crossAxisAlignment: WrapCrossAlignment.center,
    children: children,
  );

  Widget _stateOnly(StateKind state) => switch (state) {
    StateKind.loading => const StateMessage.loading(lines: 4),
    StateKind.empty => StateMessage.empty(
      message: 'Components you add to the kit appear here.',
      action: StateAction('Read the design system', onTap: () {}),
    ),
    StateKind.error => StateMessage.error(
      message: 'The gallery could not be drawn.',
      retry: StateAction('Try again', onTap: () {}),
    ),
    StateKind.unauthorized => const StateMessage.unauthorized(
      host: 'studio-box',
    ),
    StateKind.unavailable => StateMessage.unavailable(
      host: 'studio-box',
      lastSeen: '4m',
      action: StateAction('Try again', onTap: () {}),
    ),
    StateKind.planned => const StateMessage.planned(
      name: 'Gallery search',
      note: 'Finding a component by name is planned.',
    ),
    StateKind.stale => const SizedBox.shrink(),
  };

  List<Widget> _type(Ember e) => [
    for (final MapEntry(key: name, value: style) in e.roles.entries)
      Row(
        crossAxisAlignment: CrossAxisAlignment.baseline,
        textBaseline: TextBaseline.alphabetic,
        children: [
          Flexible(
            child: CutText(
              name == 'label'
                  ? 'Section label'
                  : 'Should recovery survive a daemon restart?',
              maxLines: 1,
              style: style,
            ),
          ),
          const SizedBox(width: Space.s12),
          Text(name, style: e.monoSmall.tint(e.muted)),
        ],
      ),
  ];

  List<Widget> _cutTexts(Ember e) => [
    SizedBox(
      width: 96,
      child: CutText(
        'A sentence long enough to be cut with an ellipsis',
        style: e.body,
      ),
    ),
    SizedBox(width: 400, child: CutText('A sentence that fits', style: e.body)),
  ];

  List<Widget> _boxes() => [
    const Box(child: Text('A plain group: the border is border')),
    const Box(
      tone: BoxTone.attention,
      child: Text('Something that needs you: the border is attention'),
    ),
    const Box(
      tone: BoxTone.failing,
      child: Text('Something that failed: the border is failing'),
    ),
    Box(
      onTap: () => setState(() => _boxOpened = !_boxOpened),
      child: Text(
        _boxOpened
            ? 'Opened. Clickable boxes fill on hover'
            : 'A clickable box: it fills on hover',
      ),
    ),
    const Box.flush(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: EdgeInsets.all(Space.s16),
            child: Text('Box.flush: rows pad themselves'),
          ),
          Hairline(),
          Padding(
            padding: EdgeInsets.all(Space.s16),
            child: Text('and a hairline separates them'),
          ),
        ],
      ),
    ),
  ];

  List<Widget> _hairlines() => [
    const Hairline(),
    const SizedBox(
      height: Space.s32,
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text('Left'),
          SizedBox(width: Space.s12),
          Hairline.vertical(),
          SizedBox(width: Space.s12),
          Text('Right'),
        ],
      ),
    ),
  ];

  // One group of actions per row: at most one primary in a group, first.
  List<Widget> _buttons() => [
    _row([
      Btn.primary('Review', onTap: () {}),
      Btn('Merge', onTap: () {}),
      Btn('Open on forge', icon: Glyphs.arrow_up_right, onTap: () {}),
    ]),
    _row([
      Btn.primary('Fix with a worker', icon: Glyphs.wrench, onTap: () {}),
      Btn('Full log', onTap: () {}),
    ]),
    _row(const [
      Btn.primary('Start agent', reason: 'Nothing has changed'),
      Btn('Discard', reason: 'Nothing to discard'),
      Btn(
        'Open on forge',
        icon: Glyphs.arrow_up_right,
        reason: 'This sample has no forge link',
      ),
    ]),
  ];

  List<Widget> _linkActions() => [
    LinkOpener(
      open: (_) {},
      child: const LinkActions(address: 'https://argos.example.com/approval/1'),
    ),
  ];

  List<Widget> _iconButtons() => [
    _row([
      IconBtn(Glyphs.plus, tooltip: 'New agent', onTap: () {}),
      IconBtn(Glyphs.search, tooltip: 'Search', onTap: () {}),
      IconBtn(
        Glyphs.sidebar_left,
        tooltip: 'Projects and agents',
        onTap: () {},
      ),
      const IconBtn(Glyphs.paperclip, tooltip: 'Attach a text file'),
    ]),
  ];

  List<Widget> _pills() => [
    _row(const [
      Pill('Draft', tooltip: 'Not yet marked ready on the forge'),
      Pill('Auto'),
      Pill.icon('marshal', icon: Glyphs.folder, tooltip: 'Project'),
      Pill.icon(
        'main',
        icon: Glyphs.arrow_branch,
        tooltip: 'Base branch',
        mono: true,
      ),
      Pill('qwen3.5-9b · local', mono: true),
    ]),
  ];

  List<Widget> _dots(Ember e) => [
    _row([
      for (final status in Status.values)
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Dot(status),
            const SizedBox(width: Space.s6),
            Text(status.word, style: e.small.tint(e.muted)),
          ],
        ),
    ]),
  ];

  List<Widget> _runningBars() => [_narrow(Layout.reading, const RunningBar())];

  List<Widget> _rowMotions() => [
    const Announcer(
      messages: null,
      child: RowMotion(
        move: RowMove.rest,
        child: Text('A row that can move to another group'),
      ),
    ),
  ];

  List<Widget> _motion(Ember e) => [
    const MotionColumn(
      items: [
        MotionGroup(
          'ready',
          heading: Label('Ready to merge', count: 1),
          items: [
            MotionRow('one', Text('A list whose rows open and close up')),
          ],
        ),
      ],
    ),
    Disclose(
      open: true,
      child: Text('What a disclosure holds', style: e.small.tint(e.muted)),
    ),
    const Appear(child: Text('A menu fades in as it opens')),
    const Arrive(child: Text('A row rises in as it arrives')),
    const FadeOnChange(
      on: Status.ready,
      child: Text('What has changed fades in'),
    ),
  ];

  List<Widget> _labels() => [
    const Label('Projects'),
    const Label('Needs you', count: 6),
    Label(
      'Pull requests',
      count: 5,
      link: LabelLink('All pull requests', onTap: () {}),
    ),
  ];

  List<Widget> _tabs() => [
    Tabs(
      tabs: const [
        TabItem('Changes'),
        TabItem('Files'),
        TabItem('Terminal'),
        TabItem('Preview'),
        TabItem('Inspect'),
      ],
      index: _tab,
      onChanged: (i) => setState(() => _tab = i),
    ),
    Tabs(
      tabs: const [
        TabItem('All', count: 9),
        TabItem('Blocking', count: 4),
        TabItem('To look at', count: 2),
        TabItem('Ready', count: 3),
      ],
      index: _filter,
      onChanged: (i) => setState(() => _filter = i),
    ),
  ];

  List<Widget> _segments() => const [
    Segments(done: 2, total: 5, status: Status.needsYou),
    Segments(done: 3, total: 6, status: Status.running),
    Segments(done: 1, total: 4, status: Status.failed),
    Segments(done: 4, total: 4, status: Status.ready),
    StageStrip(
      labels: ['Plan', 'Implement', 'Checks', 'Review', 'Ready'],
      current: 1,
      status: Status.running,
    ),
    // Waiting on CI: the item is at the Checks step.
    StageStrip(
      labels: ['Plan', 'Implement', 'Checks', 'Review', 'Ready'],
      current: 2,
      status: Status.running,
    ),
    StageStrip(
      labels: ['Plan', 'Implement', 'Checks', 'Review', 'Ready'],
      current: 4,
      status: Status.idle,
      endWord: 'Closed',
    ),
  ];

  /// The marker under a title: five short segments, no labels.
  List<Widget> _stageMarkers() => const [
    StageMarker(
      stages: 5,
      current: 1,
      status: Status.running,
      tooltip: 'Implement · round 1 of 3',
    ),
    StageMarker(
      stages: 5,
      current: 2,
      status: Status.failed,
      tooltip: 'Checks · round 1 of 3',
    ),
    StageMarker(
      stages: 5,
      current: 4,
      status: Status.idle,
      tooltip: 'Ready · closed',
    ),
  ];

  List<Widget> _pickRows() => [
    PickRow(
      title: 'A tunnel dial has no timeout',
      warn: 'Should-fix',
      meta: 'internal/tunnels/forward.go:88',
      chosen: false,
      onChoose: () {},
      expanded: false,
      onExpand: () {},
    ),
    PickRow(
      title: 'The retry timer outlives a failed dial',
      meta: 'line 118',
      chosen: true,
      onChoose: () {},
      expanded: true,
      onExpand: () {},
      details: const Text('The timer is stopped on the success path only.'),
    ),
    PickRow(
      title: 'Past the limit',
      meta: 'line 12',
      chosen: false,
      onChoose: null,
      refusal: 'One thread takes at most 25',
      expanded: false,
      onExpand: () {},
    ),
    GroupRow(
      name: 'internal/app/tui',
      line: '412 notes in 96 files',
      warn: '3 should-fix',
      onTap: () {},
    ),
  ];

  List<Widget> _choiceRow() => const [
    ChoiceRow(
      name: 'Create a draft',
      description: 'Draft a change for a person to review',
      value: 'On, from the built-in default',
      choice: Choice.inherit,
    ),
    ChoiceRow(
      name: 'Edit a draft',
      description: 'Change a draft before it is reviewed',
      value: 'Off, set here',
      choice: Choice.off,
    ),
    ChoiceRow(
      name: 'Answer a question',
      description: 'Answer an agent’s question',
      value: 'On, set here',
      choice: Choice.on,
    ),
  ];

  List<Widget> _optionLists() => [
    _narrow(
      Layout.workList,
      OptionList(
        options: const [
          OptionItem(
            'Use the existing sign-in',
            description: 'Keep the token that is already saved.',
          ),
          OptionItem(
            'Add a second sign-in',
            description: 'Ask for a fresh token the next time it runs.',
          ),
        ],
        chosen: const {0},
        onChoose: _choose,
      ),
    ),
    _narrow(
      Layout.workList,
      OptionList(
        options: const [
          OptionItem(
            'Clone with the saved token',
            description: 'Read the token already in the keychain.',
          ),
          OptionItem(
            'Clone with a new token',
            description: 'Prompt for a token before cloning.',
          ),
          OptionItem(
            'Reuse the local checkout',
            description: 'Skip the clone when the folder is already here.',
          ),
        ],
        chosen: const {0, 2},
        several: true,
        onChoose: _choose,
      ),
    ),
    _narrow(
      320,
      OptionList(
        options: const [
          OptionItem(
            'Keep the saved token for this host, and ask for a new one only '
            'when the old one is refused',
            description:
                'A saved token that the server rejects is cleared so the next '
                'run asks for one instead of failing the same way again.',
          ),
          OptionItem(
            'Add a second sign-in',
            description: 'Ask for a fresh token the next time it runs.',
          ),
        ],
        chosen: const {1},
        onChoose: _choose,
      ),
    ),
    _narrow(
      Layout.workList,
      const OptionList(
        options: [
          OptionItem(
            'Use the existing sign-in',
            description: 'Keep the token that is already saved.',
          ),
          OptionItem(
            'Add a second sign-in',
            description: 'Ask for a fresh token the next time it runs.',
          ),
        ],
        chosen: {0},
      ),
    ),
  ];

  List<Widget> _activity() => const [
    ActivityRow(
      who: 'The implementer',
      text: 'started round 1',
      age: '8m',
      ageTip: '2026-11-17 11:52',
      detail: 'implement_started',
    ),
    ActivityRow(
      who: 'You',
      text: 'revision 1 was approved',
      age: '12m',
      ageTip: '2026-11-17 11:48',
    ),
    ActivityRow(
      who: 'The reviewer',
      text: 'left one finding',
      age: '4m',
      ageTip: '2026-11-17 11:56',
      detail: 'review_completed',
    ),
    // The factory's own check in place of a person (factory auto-settle R3):
    // the row says "automatically" after its time.
    ActivityRow(
      who: 'The factory',
      text: 'checked again automatically',
      age: '2m',
      ageTip: '2026-11-17 11:50',
      detail: 'auto_reconcile',
      auto: true,
    ),
  ];

  List<Widget> _meters() => const [
    Meter(label: 'studio-box', value: '6 of 8 slots', fraction: 0.75),
    Meter(label: 'Local daemon', value: '1 of 2 slots', fraction: 0.5),
    Meter.fault(label: 'vps-syd', value: 'unreachable 4m', fraction: 0),
    Meter(label: 'week', value: '40%', fraction: 0.4, onTap: _nothing),
  ];

  static void _nothing() {}

  /// Marshal's mark and the sidebar's search.
  List<Widget> _brand() => [
    const Align(alignment: Alignment.centerLeft, child: BrandMark()),
    _row([
      for (final size in [Sizes.iconNav, Sizes.iconTab])
        Builder(
          builder: (context) =>
              MarshalIcon(size: size, color: Ember.of(context).muted),
        ),
    ]),
    _narrow(
      Layout.sidebarLabelled,
      SearchButton(
        label: 'Search or run a command',
        shortcut: '⌘K',
        onTap: _nothing,
      ),
    ),
  ];

  List<Widget> _hoverMenus() => [
    _narrow(
      Layout.workList,
      HoverMenu(
        choices: const [
          MenuChoice('Hold', 'Keep it from starting', onSelect: null),
        ],
        tooltip: 'Row actions',
        builder: (context, trailing) => Row(
          children: [
            const Expanded(
              child: Text('A row whose fact gives way to its menu'),
            ),
            trailing(const Text('6h')),
          ],
        ),
      ),
    ),
  ];

  /// A list column beside its page, with the column's head.
  List<Widget> _splitFrames() => [
    _narrow(Layout.workList, const ListHeader(title: 'Work', count: 4)),
    SizedBox(
      height: Space.s32 * 4,
      child: SplitFrame(
        list: const ListHeader(title: 'Agents'),
        page: const Center(child: Text('Choose an agent')),
      ),
    ),
  ];

  /// The one chart: a single series in `fg`, and bars whose height is a
  /// status, with no legend beyond their own labels.
  List<Widget> _charts() => const [
    Chart(
      unit: 'usd',
      bars: [
        ChartBar(label: 'go-service', value: 7.25),
        ChartBar(label: 'widgets', value: 5.15),
        ChartBar(label: 'docs', value: 1.4),
      ],
    ),
    Chart(
      unit: 'checks',
      bars: [
        ChartBar(label: 'passed', value: 8, tone: Status.ready),
        ChartBar(label: 'needs you', value: 2, tone: Status.needsYou),
        ChartBar(label: 'failed', value: 1, tone: Status.failed),
      ],
    ),
  ];

  List<Widget> _spark() => const [
    Spark([
      0.2,
      0.3,
      0.3,
      0.6,
      0.9,
      1.4,
      1.5,
      2.2,
      3.1,
      3.4,
      4.6,
      5.1,
      5.9,
    ], semanticLabel: 'Spend today, rising to 5.92 dollars'),
  ];

  /// One item's time on an axis: every kind, an open span and the now line,
  /// then a narrow track holding a one-minute span, for its minimum width.
  ///
  /// The times are fixed, never `now`: the goldens record this row and would
  /// differ on every run otherwise.
  List<Widget> _timeTracks() {
    final since = DateTime.utc(2026, 12, 12);
    final until = since.add(const Duration(hours: 12));
    DateTime at(int hours, [int minutes = 0]) =>
        since.add(Duration(hours: hours, minutes: minutes));
    return [
      TimeTrack(
        since: since,
        until: until,
        now: at(11),
        spans: [
          TimeSpanData(
            kind: TimeSpanKind.queued,
            start: at(0),
            end: at(1),
            label: 'Queued for a lane, 00:00 to 01:00, 1h',
          ),
          TimeSpanData(
            kind: TimeSpanKind.working,
            start: at(1),
            end: at(3, 30),
            label: 'Implementing, 01:00 to 03:30, 2h 30m',
          ),
          TimeSpanData(
            kind: TimeSpanKind.person,
            start: at(3, 30),
            end: at(4),
            label: 'Waiting on you, 03:30 to 04:00, 30m',
          ),
          TimeSpanData(
            kind: TimeSpanKind.checks,
            start: at(4),
            end: at(5, 15),
            label: 'Waiting on checks, 04:00 to 05:15, 1h 15m',
          ),
          TimeSpanData(
            kind: TimeSpanKind.reviewing,
            start: at(5, 15),
            end: at(6),
            label: 'Reviewing, 05:15 to 06:00, 45m',
          ),
          TimeSpanData(
            kind: TimeSpanKind.lost,
            start: at(6),
            end: at(8),
            label: 'Lost, 06:00 to 08:00, 2h: the factory could not tell',
          ),
          TimeSpanData(
            kind: TimeSpanKind.working,
            start: at(8),
            end: at(9, 30),
            label: 'Restacking, 08:00 to 09:30, 1h 30m',
          ),
          TimeSpanData(
            kind: TimeSpanKind.merged,
            start: at(9, 30),
            end: at(9, 35),
            label: 'Merged, 09:30',
          ),
          TimeSpanData(
            kind: TimeSpanKind.person,
            start: at(9, 35),
            end: null,
            label: 'Waiting on you, 09:35 to now, 1h 25m',
          ),
        ],
      ),
      // A narrow track: one minute of a twelve hour range is under half a
      // pixel, so it shows at the minimum span width.
      _narrow(
        400,
        TimeTrack(
          since: since,
          until: until,
          now: at(6),
          spans: [
            TimeSpanData(
              kind: TimeSpanKind.working,
              start: at(2, 40),
              end: at(2, 41),
              label: 'A one-minute step, 02:40 to 02:41',
            ),
          ],
        ),
      ),
    ];
  }

  static const _checks = [
    Check('build', CheckState.passed),
    Check('vet', CheckState.passed),
    Check('lint', CheckState.passed),
    Check('unit', CheckState.failed),
    Check('race', CheckState.running),
    Check('usability', CheckState.running),
    Check('web', CheckState.pending),
    Check('release config', CheckState.pending),
  ];

  List<Widget> _strips() => const [
    CheckStrip(_checks),
    CheckStrip([
      Check('build', CheckState.passed),
      Check('test', CheckState.passed),
      Check('lint', CheckState.passed),
    ]),
  ];

  /// A diff a person reads: a header, two hunks and the three body kinds.
  static const _diff =
      'diff --git a/internal/viewmodel/index.json b/internal/viewmodel/index.json\n'
      'index 3f1c2aa..a09e771 100644\n'
      '--- a/internal/viewmodel/index.json\n'
      '+++ b/internal/viewmodel/index.json\n'
      '@@ -4,3 +4,1 @@\n'
      '     "fixtures": [\n'
      '-     "turn_legacy_v1.json",\n'
      '-     "turn_legacy_v2.json",\n'
      '     "turn_fixtures.json"\n'
      '\\ No newline at end of file\n';

  List<Widget> _diffViews() => [
    const DiffView(diff: _diff),
    DiffView(diff: _diff, onComment: (line) {}),
    const DiffView(diff: '', emptyNote: 'No changes in this file'),
  ];

  /// Every state a gate check can be in, and a check with nothing to say
  /// beside it.
  List<Widget> _gateLists() => const [
    GateList([
      GateCheck('Build', CheckState.passed, detail: '4.1s'),
      GateCheck('Tests', CheckState.passed, detail: '412 passed'),
      GateCheck('Lint', CheckState.failed, detail: '1 warning'),
      GateCheck('Usability', CheckState.running, detail: 'running'),
      GateCheck('Release config', CheckState.pending),
    ]),
    GateList([GateCheck('Ran 2m ago', CheckState.passed)]),
  ];

  List<Widget> _rows() => [
    Rows([
      RowItem(
        name: 'studio-box',
        description: 'Server · Tailscale · linux/arm64 · containers',
        value: '6 of 8 slots',
        onTap: () {},
      ),
      RowItem(
        name: 'Local daemon',
        description: 'This Mac · host processes · launch at login',
        value: '1 of 2 slots',
        onTap: () {},
      ),
      const RowItem(
        name: 'Disk',
        description: 'Mirrors, workspaces and images',
        value: '41 of 120 GB',
      ),
      const RowItem(
        name: 'The gate',
        description: 'command · exit != 0 · every 5s',
        spark: RowSpark([
          0,
          0,
          1,
          1,
          0,
          1,
          0,
        ], label: 'Today’s readings of the gate'),
        value: 'Fired 2m ago',
      ),
      RowItem(
        name: 'Picture review',
        description: 'Check changed screens for clear faults',
        control: Toggle(
          value: true,
          tooltip: 'Look at the screens Argos took',
          onChanged: (_) {},
        ),
      ),
      const RowItem.planned(
        name: 'Signal and Element',
        description: 'Notifications there are planned.',
      ),
    ]),
    // A row whose name is an identifier, and the row the list is showing.
    Rows([
      RowItem(
        name: 'internal/viewmodel/index.json',
        description: 'Changed by this agent',
        value: '+0 −9',
        mono: true,
        selected: true,
        onTap: () {},
      ),
      RowItem(
        name: 'internal/repo/symbols_test.go',
        description: 'Changed by this agent',
        value: '+3 −11',
        mono: true,
        onTap: () {},
      ),
    ]),
  ];

  /// The property column of a work item: a two-column list of facts.
  List<Widget> _propertyLists() => [
    _narrow(
      250,
      PropertyList(
        properties: [
          const Property('Priority', '↑ Urgent · inherited from Urgent fix'),
          const Property('Rounds', '1 of 3 used'),
          const Property('Branch', 'agent/restack-rebase', mono: true),
          const Property('Checks', '1 of 1 passed', tone: Status.ready),
          const Property('Started', '5h ago by you'),
          Property('Owner', 'Urgent fix', onTap: _noop),
        ],
      ),
    ),
  ];

  /// A confirmation's short facts: a muted word in a fixed column and what it
  /// stands for beside it.
  List<Widget> _factLists() => [
    _narrow(
      Layout.reading,
      const FactList(
        facts: [
          Fact('Stops', '1 idle agent, “hello claude”'),
          Fact('Hidden', '4 finished work items, 1 thread'),
          Fact('Stays', 'The folder, its branches and its open pull requests'),
        ],
      ),
    ),
  ];

  /// A work item's plan checklist (D11): done, stopped and pending steps,
  /// with a duration on the ones that have one.
  List<Widget> _planChecklists() => [
    _narrow(
      Layout.reading,
      const PlanChecklist(
        steps: [
          PlanStep(
            'Map the routes the restack touches',
            state: PlanStepState.done,
            duration: '8m',
          ),
          PlanStep(
            'Move route validation onto the selection',
            state: PlanStepState.done,
            duration: '21m',
          ),
          PlanStep(
            'Restack onto main and re-run the bridge tests',
            state: PlanStepState.stopped,
            duration: '12m',
          ),
          PlanStep('Regenerate the Dart contract'),
          PlanStep('Write down what changed'),
        ],
      ),
    ),
    _narrow(
      Layout.reading,
      const PlanChecklist(
        steps: [
          PlanStep(
            'Waking the thread',
            state: PlanStepState.doing,
            duration: '4m so far',
          ),
          PlanStep('Answering', state: PlanStepState.left),
          PlanStep('One owner each', state: PlanStepState.unconfirmed),
        ],
      ),
    ),
    _narrow(
      Layout.reading,
      const PlanChecklist(
        fold: true,
        total: '53m',
        steps: [
          PlanStep('Waking the thread', state: PlanStepState.done),
          PlanStep('Answering', state: PlanStepState.done),
        ],
      ),
    ),
  ];

  /// A round's time by phase: finished, running, and with phases to come.
  List<Widget> _phaseBars() => [
    for (final (words, open, spans) in const [
      (
        'Build 53m \u00B7 Checks under 1m \u00B7 Review 7m',
        false,
        [
          PhaseSpan(Phase.build, 3180),
          PhaseSpan(Phase.checks, 40),
          PhaseSpan(Phase.review, 420),
        ],
      ),
      (
        'Build 10m \u00B7 Checks 1m \u00B7 Review 12m',
        false,
        [
          PhaseSpan(Phase.build, 600),
          PhaseSpan(Phase.checks, 60),
          PhaseSpan(Phase.review, 720, running: true),
        ],
      ),
      ('Build 31m', true, [PhaseSpan(Phase.build, 1860, running: true)]),
    ])
      _narrow(
        Layout.reading,
        PhaseBar(tooltip: words, open: open, spans: spans),
      ),
  ];

  /// A work item's workers: one working, one finished and openable.
  List<Widget> _workerLines() => [
    _narrow(
      Layout.reading,
      Column(
        children: [
          const WorkerLine(
            name: 'Implementer',
            line: 'Working on step 3',
            status: Status.running,
            time: '31m',
          ),
          const Hairline(),
          WorkerLine(
            name: 'Reviewer, round 1',
            line: 'Finished \u00B7 sent it back',
            status: Status.idle,
            time: '7m',
            onTap: _noop,
          ),
        ],
      ),
    ),
  ];

  /// The documents beside a talk: what changed, a comment, an earlier
  /// version, and a part that could not be read.
  List<Widget> _documentPanels() => [
    _narrow(
      Layout.documents,
      SizedBox(
        height: Layout.pageList,
        child: DocumentPanel(
          tabs: const [
            TabItem('Spec', tip: 'Switching accounts'),
            TabItem('1 Accounts', tip: 'Plan 1: Accounts'),
            TabItem('2 Sign-in', tip: 'Plan 2: Sign-in'),
          ],
          index: 0,
          onTab: (_) {},
          onClose: _noop,
          title: 'Switching accounts',
          versionWords: 'Version 2 of 2',
          onEarlier: _noop,
          removed: 1,
          onComment: (_, _, _) {},
          blocks: const [
            DocBlock(text: '## Decisions'),
            DocBlock(
              text: '- **Sign-in is per account.** Each keeps its own token.',
              notes: [
                DocNote(
                  who: 'You · 4m',
                  text: 'Also keep the last-used account across restarts.',
                  onResolve: _noop,
                ),
              ],
            ),
            DocBlock(
              text: '- **One account is active at a time.**',
              changed: true,
            ),
          ],
        ),
      ),
    ),
    _narrow(
      Layout.documents,
      SizedBox(
        height: Layout.documents,
        child: DocumentPanel(
          tabs: const [TabItem('Spec')],
          index: 0,
          onTab: (_) {},
          docked: false,
          state: StateMessage.error(
            message: 'The documents could not be read.',
            retry: const StateAction('Try again', onTap: _noop),
          ),
        ),
      ),
    ),
  ];

  /// The card that approves plans, in each of its states.
  List<Widget> _plansCards() => const [
    PlansCard(
      identity: 'open',
      title: '3 plans ready',
      lines: [
        'Accounts, Sign-in, then Switcher. Each is one pull request, and they '
            'build in that order.',
      ],
      notes: [PlanNote('Sign-in could not be checked.', warn: true)],
      details: [
        SizedBox(height: Space.s12),
        Text('Who does it: By priority builds and reviews.'),
      ],
      actions: [
        AskAction('Approve and start', onTap: _noop, primary: true),
        AskAction('Submit as drafts', onTap: _noop),
      ],
      quiet: AskAction('Keep talking', onTap: _noop),
    ),
    PlansCard(identity: 'busy', title: '3 plans ready', busy: 'Starting…'),
    PlansCard(
      identity: 'done',
      title: 'Started 3 items',
      lines: ['1. Accounts · started'],
      attention: false,
    ),
  ];

  /// A small table of facts (D11): the agents table.
  List<Widget> _kitTables() => [
    _narrow(
      Layout.reading,
      KitTable(
        columns: const [
          KitColumn('Role', flex: 2),
          KitColumn('Model', flex: 2),
          KitColumn('Last', flex: 3),
          KitColumn('Time', flex: 1, end: true),
        ],
        rows: [
          KitRow([
            const Text('Implementer'),
            const Text('claude-sonnet-5-5'),
            const Text('Stopped at the restack'),
            const Text('41m'),
          ]),
          KitRow(onTap: _noop, [
            const Text('Reviewer'),
            const Text('gpt-x'),
            const Text('Not started'),
            const Text('—'),
          ]),
        ],
      ),
    ),
  ];

  /// One row drawing an item, an ask or a stopped item, in the wide form on
  /// desktop and the narrow form on a phone (D6).
  List<Widget> _largeTitles() => [
    Align(
      alignment: Alignment.centerLeft,
      child: BackLink('Now', onTap: () {}),
    ),
    SizedBox(
      height: 200,
      child: LargeTitleScaffold(
        title: 'Now',
        actions: [
          TitleButton(Glyphs.ellipsis, tooltip: 'More', onTap: () {}),
          TitleButton(
            Glyphs.plus,
            tooltip: 'New work item',
            primary: true,
            onTap: () {},
          ),
        ],
        slivers: [
          SliverToBoxAdapter(
            child: WorkRow(
              status: Status.needsYou,
              title: 'Restack the capture branch',
              sentence: 'Should the capture branch keep the old shim?',
              where: 'marshal',
              age: '6h',
              ageTip: '2026-11-17 11:52',
              flush: true,
              form: WorkRowForm.narrow,
              actions: [
                AskAction('Drop it', primary: true, onTap: () {}),
                AskAction('Keep shim', onTap: () {}),
              ],
            ),
          ),
        ],
      ),
    ),
  ];

  static const _high = RowPriority(RowPriorityLevel.high, tooltip: 'High');
  static const _moved = RowMoved(
    when: 'Moved · 5m ago',
    what: 'Stage: Checks → Review',
  );

  List<Widget> _workRows() => [
    _narrow(
      Layout.workList,
      WorkRow(
        status: Status.idle,
        number: 1,
        statusTip: 'Queued',
        title: 'Prioritize intake queue labels',
        sentence: 'Starts next, when a lane frees',
        age: '8m',
        ageTip: '2026-11-17 11:44',
        onTap: _noop,
        form: WorkRowForm.list,
      ),
    ),
    _narrow(
      Layout.workList,
      RankTarget<int>(
        accepts: (data) => data == 1,
        onDrop: (_) {},
        child: WorkRow(
          key: const ValueKey('gallery-grip-row'),
          status: Status.idle,
          number: 2,
          statusTip: 'Queued',
          title: 'Factory floor DAG & conduits',
          sentence: 'Waits for a free lane',
          age: '3m',
          ageTip: '2026-11-17 11:49',
          onTap: _noop,
          form: WorkRowForm.list,
          grip: const RankGrip<int>(
            data: 2,
            title: 'Factory floor DAG & conduits',
            tooltip: 'Drag to rank this work item',
          ),
        ),
      ),
    ),
    Builder(
      builder: (context) => _narrow(
        Layout.workList,
        WorkRow(
          status: Status.running,
          title: 'Telemetry host reachability chips',
          sentence: 'Reviewer reading telemetry_bar.dart',
          age: '12m',
          ageTip: '2026-11-17 11:52',
          onTap: _noop,
          form: WorkRowForm.list,
          tail: const RowTail(
            set: RowSet(
              'The queue spec',
              tooltip: 'Show only the items submitted together',
            ),
            priority: _high,
          ),
        ),
      ),
    ),
    _narrow(
      Layout.workList,
      WorkRow(
        status: Status.running,
        title: 'Checks station on the assembly line',
        sentence: '',
        age: '40m',
        ageTip: '2026-11-17 11:52',
        onTap: _noop,
        selected: true,
        form: WorkRowForm.list,
        tail: const RowTail(priority: _high, moved: _moved),
        warning: const RowWarning.longTurn(
          'Reviewing for 21m',
          time: '21m',
          usual: 'usually 9m',
        ),
      ),
    ),
    _narrow(
      Layout.workList,
      WorkRow(
        status: Status.running,
        title: 'Worker rack TUI attach handoff',
        sentence: '10 of 12 checks passed',
        age: '4m',
        ageTip: '2026-11-17 11:48',
        onTap: _noop,
        form: WorkRowForm.list,
        tail: const RowTail(moved: _moved),
      ),
    ),
    _narrow(
      Layout.workList,
      WorkRow(
        status: Status.running,
        title: 'Telemetry host reachability chips',
        sentence: 'Implementer is working · step 4 of 7',
        age: '3m',
        ageTip: '2026-11-17 11:47',
        onTap: _noop,
        form: WorkRowForm.list,
        tail: const RowTail(
          priority: RowPriority(RowPriorityLevel.low, tooltip: 'Low'),
        ),
        warning: const RowWarning('last repair round'),
      ),
    ),
    LayoutBuilder(
      builder: (context, box) {
        final form = box.maxWidth < Layout.narrow
            ? WorkRowForm.narrow
            : WorkRowForm.wide;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            WorkRow(
              status: Status.needsYou,
              title: 'Restack the capture branch',
              sentence: 'Should the capture branch keep the old shim?',
              stage: const StageMarker(
                stages: 5,
                current: 1,
                status: Status.needsYou,
                tooltip: 'Implement · round 1 of 3',
              ),
              where: 'marshal · studio-box',
              age: '6h',
              ageTip: '2026-11-17 11:52',
              tail: const RowTail(
                priority: RowPriority(
                  RowPriorityLevel.urgent,
                  tooltip: 'Urgent',
                ),
                moved: _moved,
              ),
              actions: [
                AskAction('Drop it', primary: true, onTap: _noop),
                AskAction('Keep shim', onTap: _noop),
              ],
              onTap: _noop,
              form: form,
            ),
            const SizedBox(height: Space.s4),
            WorkRow(
              status: Status.failed,
              title: 'Restack after the rebase',
              sentence: 'Stopped: main moved 3 commits since the plan',
              stage: const StageMarker(
                stages: 5,
                current: 1,
                status: Status.failed,
                tooltip: 'Implement · round 1 of 3',
              ),
              where: 'marshal · studio-box',
              age: '5h',
              ageTip: '2026-11-17 11:10',
              actions: [
                AskAction('Retry on new base', primary: true, onTap: _noop),
              ],
              onTap: _noop,
              form: form,
            ),
            const SizedBox(height: Space.s4),
            WorkRow(
              status: Status.running,
              title: 'Telemetry host reachability chips',
              sentence: 'Reviewer reading telemetry_bar.dart',
              stage: const StageMarker(
                stages: 5,
                current: 3,
                status: Status.running,
                tooltip: 'Review · round 1 of 3',
              ),
              where: 'marshal · mac-mini',
              age: '12m',
              ageTip: '2026-11-17 11:52',
              tail: const RowTail(priority: _high, moved: _moved),
              warning: const RowWarning('same finding in 3 reviews'),
              selected: true,
              onTap: _noop,
              form: form,
            ),
            const SizedBox(height: Space.s4),
            WorkRow(
              status: Status.ready,
              title: 'Worker rack TUI attach handoff',
              sentence: '#104 · 5 of 5 checks · 2 reviews passed',
              stage: const StageMarker(
                stages: 5,
                current: 4,
                status: Status.ready,
                tooltip: 'Ready · round 1 of 3',
              ),
              where: 'marshal · studio-box',
              age: '1h',
              ageTip: '2026-11-17 11:10',
              actions: [AskAction('Merge', primary: true, onTap: _noop)],
              menu: [MenuChoice('Hold\u2026', 'You have it', onSelect: _noop)],
              onTap: _noop,
              form: form,
            ),
          ],
        );
      },
    ),
  ];

  /// A ranked list: what a person moves with a drag or its arrows.
  List<Widget> _rankedLists() => [
    RankedList(
      items: const [
        RankedItem(
          id: 'wo-15',
          rank: 1,
          title: 'Prioritize intake queue labels',
          reason: 'Waiting for a lane',
        ),
        RankedItem(
          id: 'wo-12',
          rank: 2,
          title: 'Factory floor DAG & conduits',
          reason: 'Waiting for WO-15 · Prioritize intake queue labels',
        ),
        RankedItem(
          id: 'wo-13',
          rank: 3,
          title: 'Telemetry host reachability chips',
          reason: 'Not alongside WO-12 · Factory floor DAG & conduits',
        ),
      ],
      onMove: (from, to) {},
    ),
    RankedList(
      items: const [
        RankedItem(id: 'wo-14', rank: 1, title: 'Worker rack TUI handoff'),
      ],
    ),
    // Grouped rows with a row-local control (factory queue priority D8): the
    // tier header is a fact about the rows, and the trailing control sits
    // beside the arrows on a wide row and under the title on a narrow one.
    RankedList(
      items: [
        RankedItem(
          id: 'wo-21',
          rank: 1,
          title: 'Fix the broken sign-in redirect',
          reason: 'Waiting for a lane',
          group: 'Urgent',
          trailing: Menu(
            choices: [
              for (final (name, why) in _priorityChoices)
                MenuChoice(name, why, onSelect: _noop),
            ],
            anchor: (context, toggle) => IconBtn(
              Glyphs.chevron_down,
              tooltip: 'Set priority',
              onTap: toggle,
            ),
          ),
        ),
        RankedItem(
          id: 'wo-22',
          rank: 2,
          title: 'Telemetry host reachability chips',
          reason: 'Waiting for WO-21 · Fix the broken sign-in redirect',
          group: 'Urgent',
          trailing: Menu(
            choices: [
              for (final (name, why) in _priorityChoices)
                MenuChoice(name, why, onSelect: _noop),
            ],
            anchor: (context, toggle) => IconBtn(
              Glyphs.chevron_down,
              tooltip: 'Set priority',
              onTap: toggle,
            ),
          ),
        ),
        RankedItem(
          id: 'wo-23',
          rank: 3,
          title: 'Clean up the stale fixture snapshots',
          reason: 'Waiting for a lane',
          group: 'Low',
          trailing: Menu(
            choices: [
              for (final (name, why) in _priorityChoices)
                MenuChoice(name, why, onSelect: _noop),
            ],
            anchor: (context, toggle) => IconBtn(
              Glyphs.chevron_down,
              tooltip: 'Set priority',
              onTap: toggle,
            ),
          ),
        ),
      ],
      onMove: (from, to) {},
    ),
  ];

  /// The priority tiers a queue row's picker offers: its name and one line
  /// saying when it runs (factory queue priority D1).
  static const _priorityChoices = [
    ('Urgent', 'Takes the next free lane ahead of all lower tiers'),
    ('High', 'Runs ahead of normal and low work'),
    ('Normal', 'Standard queue order'),
    ('Low', 'Runs when no higher-priority work needs a lane'),
  ];

  List<Widget> _asks() => [
    AskCard(
      kind: AskKind.decision,
      title: 'The work is ready to finish',
      waiting: '7m',
      quiet: true,
      actions: const [
        AskAction('Complete', onTap: null, note: 'sam holds this item'),
      ],
    ),
    AskCard(
      kind: AskKind.decision,
      title: 'Should recovery survive a daemon restart?',
      body:
          'The plan covers reconnects. Persisting approvals across a restart '
          'widens the scope by one pull request.',
      waiting: '12m',
      waitingSince: 'Asked at 14:02',
      source: 'marshal › Reliable session recovery',
      onOpenSource: () {},
      actions: [
        AskAction('Keep to reconnects', primary: true, onTap: () {}),
        AskAction('Expand scope', onTap: () {}),
        AskAction('Discuss', onTap: () {}),
      ],
    ),
    // A stop told plainly carries its cause in a pill beside the wait
    // (factory decision cards R3).
    AskCard(
      kind: AskKind.decision,
      title: 'The worker’s turn ended without finishing.',
      body: 'Already tried:\n• retried after a stall',
      cause: 'environment',
      waiting: '3m',
      source: 'marshal › Reliable session recovery',
      actions: [
        AskAction('Retry', primary: true, onTap: () {}),
        AskAction('Pause', onTap: () {}),
      ],
    ),
    AskCard(
      kind: AskKind.question,
      title: 'Keep the legacy test fixtures?',
      body: 'Three fixtures are read by nothing since the recorder moved.',
      waiting: '8m',
      source: 'marshal › Fixture cleanup',
      placement: AskPlacement.overview,
      // A question's options are equals: it marks none of them.
      actions: [
        AskAction('Remove them', onTap: () {}),
        AskAction('Keep them', onTap: () {}),
      ],
    ),
    AskCard(
      kind: AskKind.approval,
      title: 'go test ./internal/... -run TestRecorder',
      body: 'Runs the recorder tests in the workspace.',
      waiting: '1m',
      placement: AskPlacement.thread,
      actions: [
        AskAction('Allow once', primary: true, onTap: () {}),
        AskAction('Allow for this agent', onTap: () {}),
        AskAction('Refuse', onTap: () {}),
      ],
    ),
    AskCard(
      kind: AskKind.network,
      title: 'Allow api.stripe.com?',
      body: 'Booking updates asked to reach it from node-web.',
      waiting: '3m',
      source: 'av-portal › Booking updates',
      actions: [
        AskAction('Allow for this agent', primary: true, onTap: () {}),
        AskAction('Add to environment', onTap: () {}),
        AskAction('Block', onTap: () {}),
      ],
    ),
    AskCard(
      kind: AskKind.review,
      title: 'Review draft for #131: 2 blocking findings',
      body: 'The review bot holds anything blocking until you look.',
      waiting: '20m',
      source: 'marshal › PR review bot',
      actions: [
        AskAction('Post it', primary: true, onTap: () {}),
        AskAction('Edit', onTap: () {}),
      ],
    ),
    AskCard(
      kind: AskKind.intake,
      title: 'Issue #127 proposed as an agent',
      body: 'Fleet screen loses selection after reconnect.',
      waiting: '1h 4m',
      source: 'marshal › Issue intake',
      actions: [
        AskAction('Start it', primary: true, onTap: () {}),
        AskAction('Dismiss', onTap: () {}),
      ],
    ),
    AskCard(
      kind: AskKind.pull,
      title: '#131 · the fix was refused as a forbidden change',
      body:
          'unit · it wanted to delete the failing test · the test is right '
          'and the code is wrong · Fix it by hand, or ask a worker with a note',
      waiting: '6m',
      source: 'acme/widgets › Quiet capture mode',
      actions: [
        AskAction('Open', primary: true, onTap: () {}),
        AskAction('Try again', onTap: () {}),
        AskAction('Dismiss', onTap: () {}),
      ],
    ),
    // An agent stopped at its own cap (agent control, decision 4). It does not
    // block: the work is already stopped, and the one action lets it continue.
    AskCard(
      kind: AskKind.budgetPaused,
      title: 'Fixture cleanup stopped at its budget',
      body: 'Spent \$2.40 of \$2.00 per agent.',
      waiting: '4m',
      source: 'marshal › Fixture cleanup',
      actions: [
        AskAction('Continue past the budget', primary: true, onTap: () {}),
      ],
    ),
    // A settled personal preference (ML-03): not waiting on an answer, so a
    // plain border and its own eyebrow rather than a review draft.
    AskCard(
      kind: AskKind.preference,
      title: 'Keep commits small and focused',
      body: 'active · author: you',
      waiting: '2h',
      actions: [
        AskAction('Edit', primary: true, onTap: () {}),
        AskAction('Forget', onTap: () {}),
      ],
    ),
    // The ask in the detail pane: no outer border, the pane is the border.
    _narrow(
      Layout.inspector,
      AskCard(
        kind: AskKind.question,
        title: 'Should the capture branch keep the old shim?',
        body:
            'The plan names both: keeping it means two code paths until '
            '0.9; dropping it breaks the TUI attach on older daemons.',
        waiting: '6h',
        placement: AskPlacement.detail,
        actions: [
          AskAction('Drop it (recommended)', primary: true, onTap: () {}),
          AskAction('Keep the shim', onTap: () {}),
        ],
      ),
    ),
    // The ask in the triage deck: its actions are full width and stacked.
    _narrow(
      Layout.phone,
      AskCard(
        kind: AskKind.approval,
        title: 'git push agent/quiet-capture',
        body: 'Approval · 3 commits, checks passed.',
        waiting: '12m',
        placement: AskPlacement.deck,
        actions: [
          AskAction('Approve', primary: true, onTap: () {}),
          AskAction('Deny', onTap: () {}),
          AskAction('Answer in words', onTap: () {}),
        ],
      ),
    ),
  ];

  /// The one block a stopped or failed item explains itself in (D12).
  List<Widget> _whyBlocks() => [
    _narrow(
      Layout.reading,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          WhyBlock(
            status: Status.failed,
            heading: 'Why it stopped',
            sentence:
                'The restack was refused: **main moved 3 commits** since the '
                'plan was approved, and two of them touch files this item '
                'changes. Retrying on the new base re-runs round 1 against '
                '**7c2d4b1**.',
            excerpt:
                'restack refused: base a1f3e09 → 7c2d4b1\n'
                'conflict  web/bridge/factory_routing.go   '
                '(+41 −12 on main)\n'
                'conflict  web/bridge/factory_store.go     '
                '(+8 −3 on main)\n'
                'clean     web/bridge/factory_http.go',
            actions: [
              AskAction('Retry as is', onTap: _noop),
              AskAction('Retry on new base', primary: true, onTap: _noop),
            ],
          ),
          const SizedBox(height: Space.s16),
          WhyBlock(
            status: Status.needsYou,
            heading: 'Why it needs you',
            sentence:
                'A worker is waiting on **your answer** before it '
                'changes the test.',
            excerpt:
                'go test ./internal/acp -run TestStack\n'
                '--- FAIL: TestStack (3.42s)',
            actions: [AskAction('Answer', primary: true, onTap: _noop)],
          ),
        ],
      ),
    ),
  ];

  /// The phone's pinned actions (D18) and its bottom navigation (D15).
  List<Widget> _actionBars() => [
    _narrow(
      Layout.phone,
      ActionBar(
        actions: [
          AskAction('Retry as is', onTap: _noop),
          AskAction('Retry on new base', primary: true, onTap: _noop),
        ],
      ),
    ),
  ];

  List<Widget> _splitButtons() => [
    SplitBtn(
      label: 'New thread',
      icon: Glyphs.plus,
      onTap: _noop,
      menuTooltip: 'What to start',
      choices: [
        MenuChoice(
          'New thread',
          'Talk a feature through with Marshal',
          selected: true,
          onSelect: _noop,
        ),
        MenuChoice(
          'New agent',
          'A coding agent working in a project',
          onSelect: _noop,
        ),
      ],
    ),
  ];

  /// A phone's New: in an ordinary bar, and in a large title's row.
  List<Widget> _newButtons() {
    final choices = [
      MenuChoice(
        'New thread',
        'Talk a feature through with Marshal',
        onSelect: _noop,
      ),
      MenuChoice(
        'New agent',
        'A coding agent working in a project',
        onSelect: _noop,
      ),
    ];
    Widget direct({required bool words}) => NewScope(
      choices: choices,
      direct: NewDirect('New thread', words: words, onTap: _noop),
      child: SizedBox(
        width: Layout.phone,
        child: TopBar(
          title: 'Factory watch',
          compact: true,
          actions: [NewButton(choices)],
        ),
      ),
    );
    return [
      NewButton(choices),
      NewButton(choices, large: true),
      direct(words: true),
      direct(words: false),
    ];
  }

  List<Widget> _talkRows() => [
    _narrow(
      Layout.workList,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          TalkRow(
            title: 'Factory watch',
            line: 'Watching 3 items',
            draw: MarshalIcon.draw,
            card: true,
            onTap: _noop,
          ),
          TalkRow(
            title: 'Export to CSV',
            line: 'Which columns should it have?',
            status: Status.needsYou,
            age: '2m',
            ageTip: '2026-11-17 11:52',
            selected: true,
            asks: true,
            open: false,
            onToggle: _noop,
            onTap: _noop,
          ),
          TalkRow(
            title: 'Sign-in after a password change',
            line: 'Should other devices be signed out too?',
            status: Status.needsYou,
            age: '6m',
            ageTip: '2026-11-17 11:46',
            asks: true,
            open: true,
            onToggle: _noop,
            onTap: _noop,
            detail: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Btn('Yes, all of them', expand: true, onTap: _noop),
                const SizedBox(height: Space.s8),
                Btn(
                  'Only when the person asks for it',
                  expand: true,
                  onTap: _noop,
                ),
              ],
            ),
          ),
          TalkRow(
            title: 'Sign-in redirect',
            line: 'Working',
            status: Status.running,
            age: '1h',
            ageTip: '2026-11-17 11:10',
            onTap: _noop,
          ),
        ],
      ),
    ),
  ];

  List<Widget> _watchBoxes(BuildContext context) {
    final e = Ember.of(context);
    return [
      _narrow(
        Layout.workList,
        Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            WatchBox(
              title: 'Factory watch',
              line: 'Watching 13 items',
              open: false,
              onToggle: _noop,
              onTap: _noop,
            ),
            const SizedBox(height: Space.s12),
            WatchBox(
              title: 'Factory watch',
              line: 'Watching 13 items',
              question: 'Which of two items should go first?',
              open: false,
              onToggle: _noop,
              onTap: _noop,
            ),
            const SizedBox(height: Space.s12),
            WatchBox(
              title: 'Factory watch',
              line: 'Watching 13 items',
              open: true,
              onToggle: _noop,
              onTap: _noop,
              child: Padding(
                padding: const EdgeInsets.all(Space.s12),
                child: Text(
                  'The question, its answers, the updates and a message.',
                  style: e.small,
                ),
              ),
            ),
          ],
        ),
      ),
    ];
  }

  List<Widget> _tabBarBottoms() => [
    _narrow(
      Layout.phone,
      TabBarBottom(
        tabs: const [
          BottomTab('Now', Glyphs.clock, badge: 3),
          BottomTab('Work', Glyphs.line_horizontal_3),
          BottomTab.drawn('Marshal', MarshalIcon.draw),
          BottomTab('Agents', Glyphs.text_bubble),
          BottomTab('More', Glyphs.ellipsis),
        ],
        current: 0,
        onSelect: (i) {},
      ),
    ),
  ];

  /// One ask at a time, with its answers in thumb reach and the next card
  /// peeking below (D19, D20).
  List<Widget> _triageDecks() => [
    _narrow(
      Layout.phone,
      TriageDeck(
        position: 1,
        total: 4,
        next: const SizedBox(height: Space.s12),
        card: TriageCard(
          eyebrow: 'Question · implementer',
          age: '6h',
          ageTip: '2026-12-26 08:00',
          context: 'Restack the capture branch · marshal',
          title: 'Should the capture branch keep the old shim?',
          body:
              'Keeping it means two code paths until 0.9. Dropping it breaks '
              'TUI attach on daemons older than 0.8.',
          actions: [
            AskAction('Drop it · recommended', primary: true, onTap: _noop),
            AskAction('Keep the shim', onTap: _noop),
          ],
          footer: [
            AskAction('Answer in words', onTap: _noop),
            AskAction('Skip for now', onTap: _noop),
          ],
          status: Status.needsYou,
        ),
      ),
    ),
    _narrow(
      Layout.phone,
      TriageDeck(
        position: 4,
        total: 4,
        card: TriageCard(
          eyebrow: 'Stopped',
          age: '5h',
          ageTip: '2026-12-26 09:00',
          context: 'marshal · studio-box · Implement, round 1 of 3',
          title: 'Restack after the rebase',
          body:
              '**main moved 3 commits** since the plan was approved, and two '
              'of them touch files this item changes.',
          detail: const OutputBlock(
            text:
                'base a1f3e09 → 7c2d4b1\n'
                'conflict  factory_routing.go\n'
                'conflict  factory_store.go\n'
                'clean     factory_http.go',
          ),
          actions: [
            AskAction('Retry on new base', primary: true, onTap: _noop),
            AskAction('Retry as is', onTap: _noop),
            AskAction('Ask Marshal', onTap: _noop),
            AskAction('Leave it stopped', onTap: _noop),
          ],
          status: Status.failed,
        ),
      ),
    ),
    _narrow(
      Layout.phone,
      TriageDeck(
        position: 2,
        total: 3,
        next: const SizedBox(height: Space.s12),
        card: TriageCard(
          eyebrow: 'Question · implementer',
          age: '1h',
          ageTip: '2026-12-26 13:00',
          context: 'Restack the capture branch · marshal',
          title: 'Which branch should this land on?',
          body:
              'The plan touches the release notes, so the base decides what '
              'else changes.',
          minHeight: 400,
          actions: [
            AskAction('main', primary: true, onTap: _noop),
            AskAction('release', onTap: _noop),
          ],
          footer: [
            AskAction('Answer in words', onTap: _noop),
            AskAction('Skip for now', onTap: _noop),
          ],
          status: Status.needsYou,
        ),
      ),
    ),
  ];

  /// The searchable list of places, items and actions (R7).
  List<Widget> _commandPalettes() => [
    _row([
      SizedBox(
        width: Layout.palette,
        height: Layout.inspector,
        child: CommandPalette(
          entries: [
            PaletteEntry(
              'Open pull request',
              subtitle: 'Review #108 on the forge',
              group: 'Places',
              shortcut: '⌘P',
              onRun: _noop,
            ),
            PaletteEntry(
              'Restack after the rebase',
              subtitle: 'marshal · studio-box',
              group: 'Items',
              onRun: _noop,
            ),
            PaletteEntry(
              'New work item',
              subtitle: 'Start on marshal',
              group: 'Actions',
              shortcut: '⌘N',
              onRun: _noop,
            ),
          ],
          onClose: _noop,
        ),
      ),
    ]),
  ];

  /// A phone row that reveals its actions on a left swipe (D17).
  List<Widget> _swipeRows() => [
    _narrow(
      Layout.phone,
      SwipeRow(
        leading: SwipeAction('Open', onTap: _noop, status: Status.ready),
        trailing: [
          SwipeAction('Deny', onTap: _noop, status: Status.failed),
          SwipeAction('Approve', onTap: _noop, status: Status.ready),
        ],
        child: const Padding(
          padding: EdgeInsets.symmetric(
            horizontal: Space.s12,
            vertical: Space.s12,
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text('Restack the capture branch'),
              SizedBox(height: Space.s2),
              Text('Should the capture branch keep the old shim?'),
            ],
          ),
        ),
      ),
    ),
  ];

  /// The pane the shell shows beside a list on desktop: a card with a
  /// leading border, a header and a scrolling body.
  List<Widget> _detailPanes() => [
    SizedBox(
      height: 360,
      child: _narrow(
        Layout.inspector,
        DetailPane(
          header: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Row(
                children: [
                  Dot(Status.failed),
                  SizedBox(width: Space.s6),
                  Text('Stopped'),
                ],
              ),
              const SizedBox(height: Space.s8),
              const Text('Restack after the rebase'),
              const SizedBox(height: Space.s4),
              Text('marshal · studio-box · 5h'),
            ],
          ),
          onClose: _noop,
          body: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              WhyBlock(
                status: Status.failed,
                heading: 'Why it stopped',
                sentence:
                    'The restack was refused: **main moved 3 commits** since '
                    'the plan was approved.',
                actions: [
                  AskAction('Retry as is', onTap: _noop),
                  AskAction('Retry on new base', primary: true, onTap: _noop),
                ],
              ),
              const SizedBox(height: Space.s16),
              const PropertyList(
                properties: [
                  Property('Stage', 'Implement · round 1 of 3'),
                  Property('Priority', 'Urgent ↑ inherited'),
                ],
              ),
            ],
          ),
        ),
      ),
    ),
  ];

  static const _fixChoices = [
    ('Investigate only', 'Report the cause, change nothing'),
    ('Fix with a note', 'Tell the worker what you suspect'),
    ('Always fix failures in marshal', 'For every pull request here'),
  ];

  List<Widget> _pulls() => [
    PrCard(
      pull: const PullRequestFacts(
        number: 118,
        title: 'CI-first change review',
        repo: 'alecpullen/marshal',
        branch: 'factory/ci-first-review',
        adds: 412,
        dels: 96,
        checks: [
          Check('build', CheckState.passed),
          Check('vet', CheckState.passed),
          Check('lint', CheckState.passed),
          Check('unit', CheckState.passed),
        ],
        reviews: '2 reviews passed',
        age: '26m',
        state: PrState.ready,
        checkSummary: '4 of 4 checks passed',
        sourceKind: ThreadKind.workItem,
        sourceTitle: 'CI-first change review',
      ),
      actions: PrActions(
        review: () {},
        merge: () {},
        openOnForge: () {},
        openSource: () {},
      ),
    ),
    PrCard(
      pull: const PullRequestFacts(
        number: 123,
        title: 'Voice planning: quiet capture mode',
        repo: 'alecpullen/marshal',
        branch: 'factory/voice-planning',
        adds: 288,
        dels: 41,
        checks: _checks,
        reviews: 'review waits for checks',
        age: '4m',
        state: PrState.failing,
        checkSummary: '1 failing: unit',
        failureTail:
            '--- FAIL: TestScriptedRecorderQuietMode (4.21s)\n'
            '    recorder_test.go:88: planner question interrupted a quiet '
            'capture',
        sourceKind: ThreadKind.workItem,
        sourceTitle: 'Voice planning',
      ),
      actions: PrActions(
        fix: () {},
        fixChoices: [
          for (final (name, why) in _fixChoices)
            MenuChoice(name, why, onSelect: () {}),
        ],
        fullLog: () {},
        openOnForge: () {},
        openSource: () {},
      ),
    ),
    PrCard(
      pull: const PullRequestFacts(
        number: 122,
        title: 'Fix flaky calendar test',
        repo: 'alecpullen/av-portal',
        branch: 'agent/flaky-calendar',
        adds: 18,
        dels: 6,
        checks: [
          Check('build', CheckState.passed),
          Check('test', CheckState.failed),
        ],
        reviews: 'no reviewers configured',
        age: '31m',
        state: PrState.fixing,
        checkSummary: '1 failing: test',
        sourceKind: ThreadKind.agent,
        sourceTitle: 'Fix flaky calendar test',
      ),
      actions: PrActions(watch: () {}, stop: () {}, openSource: () {}),
    ),
    PrCard(
      pull: const PullRequestFacts(
        number: 124,
        title: 'P6 plan 4: daemon upgrade',
        repo: 'alecpullen/marshal',
        branch: 'plan/p6-4',
        adds: 96,
        dels: 12,
        checks: [
          Check('build', CheckState.passed),
          Check('test', CheckState.running),
          Check('lint', CheckState.pending),
        ],
        reviews: 'no reviews yet',
        age: '2m',
        state: PrState.inProgress,
        checkSummary: '1 of 3 checks passed, the rest running',
        draft: true,
        sourceKind: ThreadKind.planRun,
        sourceTitle: 'P6 plan 4',
      ),
      actions: PrActions(openOnForge: () {}, openSource: () {}),
    ),
    PrCard(
      pull: const PullRequestFacts(
        number: 125,
        title: 'Release config: sign the binaries',
        repo: 'alecpullen/marshal',
        branch: 'agent/sign-binaries',
        adds: 24,
        dels: 3,
        checks: [],
        reviews: 'no reviews yet',
        age: '8m',
        state: PrState.unavailable,
        checkSummary:
            'Checks unavailable: the credential is an SSH key, which cannot '
            'call the API',
        sourceKind: ThreadKind.agent,
        sourceTitle: 'Sign the binaries',
      ),
      actions: PrActions(openOnForge: () {}, openSource: () {}),
    ),
    // A pull request based on another item's branch: Merge is replaced by the
    // item that has to land first, never drawn beside it as a button that
    // would be refused.
    PrCard(
      pull: const PullRequestFacts(
        number: 126,
        title: 'Queue: rank and needs',
        repo: 'alecpullen/marshal',
        branch: 'factory/queue-ranks',
        base: 'factory/queue-needs',
        adds: 512,
        dels: 74,
        checks: [
          Check('build', CheckState.passed),
          Check('vet', CheckState.passed),
          Check('unit', CheckState.passed),
        ],
        reviews: '1 review passed',
        age: '12m',
        state: PrState.ready,
        checkSummary: '3 of 3 checks passed',
        sourceKind: ThreadKind.workItem,
        sourceTitle: 'Queue: rank and needs',
      ),
      actions: PrActions(
        review: () {},
        mergeFirst: PrMergeFirst(
          label: 'Merge Queue: needs and edges first',
          onOpen: () {},
        ),
        openOnForge: () {},
        openSource: () {},
      ),
    ),
  ];

  List<Widget> _threads() => [
    _narrow(
      Layout.sidebar,
      Column(
        children: [
          ThreadRow(
            status: Status.needsYou,
            title: 'Reliable session recovery',
            kind: ThreadKind.workItem,
            selected: true,
            onTap: () {},
          ),
          ThreadRow(
            status: Status.running,
            title: 'Voice planning',
            kind: ThreadKind.workItem,
            onTap: () {},
          ),
          ThreadRow(
            status: Status.ready,
            title: 'CI-first change review',
            kind: ThreadKind.workItem,
            onTap: () {},
          ),
          ThreadRow(
            status: Status.failed,
            title: 'Fix flaky calendar test',
            kind: ThreadKind.agent,
            onTap: () {},
          ),
          ThreadRow(
            status: Status.idle,
            title: 'P6 plan 4: daemon upgrade',
            kind: ThreadKind.planRun,
            onTap: () {},
          ),
          ThreadRow(
            status: Status.idle,
            title: 'Other agent',
            kind: ThreadKind.session,
            onTap: () {},
          ),
        ],
      ),
    ),
  ];

  /// A specimen held to [width], as it would be in a sidebar or a form.
  /// The sidebar's rows (F2): a selected place with a count, a plain place,
  /// and a project open and closed.
  List<Widget> _navRows() => [
    _narrow(
      Layout.sidebar,
      Column(
        children: [
          NavRow(
            icon: Glyphs.tray,
            label: 'Needs you',
            count: 3,
            selected: true,
            onTap: () {},
          ),
          NavRow(
            icon: Glyphs.arrow_merge,
            label: 'Pull requests',
            onTap: () {},
          ),
          NavRow(
            label: 'marshal',
            expanded: true,
            onToggle: () {},
            onTap: () {},
          ),
          NavRow(
            label: 'Design docs',
            expanded: false,
            onToggle: () {},
            onTap: () {},
          ),
          NavRow(
            icon: Glyphs.gear,
            label: 'Settings',
            indent: true,
            onTap: () {},
          ),
          NavRow(
            label: 'go-service',
            mark: Status.running,
            count: 2,
            menu: const [
              MenuChoice('Project page', 'Open the project', onSelect: null),
            ],
            menuTooltip: 'Project actions',
            onTap: () {},
          ),
          NavRow(
            icon: Glyphs.arrow_merge,
            label: 'Pull requests',
            note: '1 ready',
            noteTone: Status.ready,
            onTap: () {},
          ),
        ],
      ),
    ),
  ];

  /// The one navigation panel in each of its two states, and Settings' sections
  /// in the same panel: slim and expanded side by side, so the icons can be
  /// seen not to move.
  List<Widget> _navPanels() {
    NavPanelItem item(
      IconData icon,
      String label, {
      bool active = false,
      int? count,
      Status tone = Status.needsYou,
    }) => NavPanelItem(
      icon: icon,
      label: label,
      active: active,
      count: count,
      countTone: tone,
      onTap: () {},
    );
    final places = [
      item(Glyphs.square_grid_2x2, 'Factory floor', active: true),
      item(Glyphs.tray, 'Needs you', count: 3),
      item(Glyphs.arrow_merge, 'Pull requests', count: 1, tone: Status.ready),
      item(Glyphs.bolt, 'Automations'),
      item(Glyphs.gear, 'Settings'),
    ];
    final sections = [
      item(Glyphs.slider_horizontal_3, 'General', active: true),
      item(Glyphs.link, 'Connections'),
      item(Glyphs.desktopcomputer, 'Hosts'),
    ];
    final back = item(Glyphs.chevron_left, 'Back');
    Widget panel(NavPanel panel) => SizedBox(height: 360, child: panel);
    return [
      _row([
        panel(NavPanel(expanded: false, onToggle: () {}, items: places)),
        panel(
          NavPanel(
            onToggle: () {},
            items: places,
            header: const Padding(
              padding: EdgeInsets.symmetric(horizontal: Space.s8),
              child: Pill('All hosts'),
            ),
            body: const [Label('Projects')],
            footer: [item(Glyphs.chevron_right_square, 'Open Fleet in TUI')],
          ),
        ),
        panel(
          NavPanel(
            expanded: false,
            onToggle: () {},
            back: back,
            heading: 'Settings',
            items: sections,
          ),
        ),
        panel(
          NavPanel(
            onToggle: () {},
            back: back,
            heading: 'Settings',
            items: sections,
          ),
        ),
      ]),
    ];
  }

  /// The one bar of a wide window, and the pieces pages and the shell put in
  /// it.
  List<Widget> _barParts() => [
    // The bar is a wide window's: a narrower gallery has no room to show it,
    // as the Studio never draws it there.
    LayoutBuilder(
      builder: (context, constraints) => constraints.maxWidth < Layout.narrow
          ? const SizedBox.shrink()
          : MediaQuery(
              data: MediaQuery.of(context)
                  .copyWith(size: Size(constraints.maxWidth, Layout.topBar)),
              child: StudioBar(
                data: PageBarData(
                  parentLabel: 'Work',
                  title: 'Restack after the rebase',
                  onParent: _nothing,
                  views: PageViews(
                    labels: const ['Items', 'Timeline', 'Queue'],
                    index: 0,
                    onChanged: (_) {},
                  ),
                ),
                expanded: false,
                onToggle: _nothing,
                brandWidth: Layout.rail,
                onSearch: _nothing,
                searchShortcut: 'Ctrl K',
                fixed: const SizedBox.shrink(),
              ),
            ),
    ),
    _row([
      BrandToggle(brand: 'Marshal', expanded: false, onToggle: _nothing),
      const BarFilter(
        label: 'Project: marshal',
        clearLabel: 'Show every project',
        onClear: _nothing,
      ),
      const BarFilter(
        label: 'All projects',
        choices: [MenuChoice('marshal', '', onSelect: _nothing)],
      ),
      // Draws nothing: it hands the bar what a page says.
      const PageBarEntry(PageBarData(title: 'Now')),
    ]),
  ];

  Widget _narrow(double width, Widget child) => Align(
    alignment: Alignment.topLeft,
    child: ConstrainedBox(
      constraints: BoxConstraints(maxWidth: width),
      child: child,
    ),
  );

  List<Widget> _states() => [
    const StateMessage.loading(),
    // Each loading shape, drawn through LoadingPlaceholder by StateMessage.
    for (final shape in LoadingShape.values)
      if (shape != LoadingShape.lines)
        StateMessage.loading(shape: shape, lines: 4),
    StateMessage.empty(
      message: 'Agents you start in this project appear here.',
      action: StateAction('Start an agent', onTap: () {}),
    ),
    const StateMessage.stale(age: '4m', detail: 'Reconnecting to studio-box'),
    StateMessage.error(
      message: 'The fleet could not be read.',
      retry: StateAction('Try again', onTap: () {}),
    ),
    StateMessage.unavailable(
      host: 'vps-syd',
      lastSeen: '4m',
      action: StateAction('Try again', onTap: () {}),
    ),
    StateMessage.unreadable(
      what: 'The saved transcript',
      reason: 'The worker ran in a container, so its history stays inside it.',
      action: StateAction('Try again', onTap: () {}),
    ),
    const StateMessage.unauthorized(host: 'studio-box'),
    const Box.flush(
      child: StateMessage.planned(
        name: 'Voice planning',
        note: 'Talking a plan through is planned.',
      ),
    ),
  ];

  List<Widget> _fields() => [
    _narrow(
      Layout.inspector,
      const Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Field(label: 'Branch', hint: 'main'),
          SizedBox(height: Space.s16),
          Field.secret(label: 'API key', hint: 'Paste the key'),
          SizedBox(height: Space.s16),
          Field.search(hint: 'Search or jump to'),
          SizedBox(height: Space.s16),
          Field(
            label: 'Base branch',
            error: 'That branch does not exist on the forge',
          ),
          SizedBox(height: Space.s16),
          Field(label: 'Workspace', hint: 'new workspace', enabled: false),
          SizedBox(height: Space.s16),
          Field.multiline(
            label: 'Prompt',
            hint: 'Run the gate on {{ branch }}',
          ),
          SizedBox(height: Space.s16),
          Field.multiline(
            label: 'Source',
            hint: '[[mounts]]\npath = "/src"',
            mono: true,
          ),
        ],
      ),
    ),
  ];

  /// Accounts as their list shows them, wide and as a phone does.
  List<Widget> _accountRows() {
    Widget list() => Box.flush(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          AccountRow(
            name: 'You',
            initial: 'alex@example.com',
            detail: 'The sign-in this machine already had',
            used: 0.45,
            usedWords: '45% of the week',
            onTap: _nothing,
            menu: IconBtn(
              Glyphs.ellipsis,
              tooltip: 'Actions for You',
              onTap: _nothing,
            ),
          ),
          const Hairline(),
          AccountRow(
            name: 'Sam',
            detail: 'sam@example.com',
            status: 'Not signed in',
            warn: true,
            selected: true,
            onTap: _nothing,
            action: Btn('Sign in', onTap: _nothing),
            menu: IconBtn(
              Glyphs.ellipsis,
              tooltip: 'Actions for Sam',
              onTap: _nothing,
            ),
          ),
          const Hairline(),
          ActionRow('Add an account', onTap: _nothing),
        ],
      ),
    );
    return [
      list(),
      _narrow(Layout.sidebar, list()),
      _row([Btn('Everyone', opens: true, onTap: _nothing)]),
    ];
  }

  List<Widget> _menus() => [
    _row([
      Menu(
        choices: [
          for (final (name, why) in _fixChoices)
            MenuChoice(name, why, onSelect: () {}),
        ],
        anchor: (context, toggle) => IconBtn(
          Glyphs.chevron_down,
          tooltip: 'Other ways to send this',
          onTap: toggle,
        ),
      ),
      Menu(
        choices: [
          MenuChoice('studio-box', 'Server · 6 of 8 slots', onSelect: () {}),
          MenuChoice(
            'Local daemon',
            'This Mac · 1 of 2 slots',
            onSelect: () {},
          ),
          const MenuChoice(
            'mac-mini',
            'Unreachable since 4:05',
            onSelect: null,
          ),
        ],
        anchor: (context, toggle) =>
            Btn('All hosts', icon: Glyphs.chevron_down, onTap: toggle),
      ),
    ]),
  ];

  /// The bar's gauge button: quiet, with today's spend, nearly full and at a
  /// limit.
  List<Widget> _gaugeButtons() => [
    _row([
      GaugeButton(tooltip: 'Inference', onTap: _nothing),
      GaugeButton(
        tooltip: 'Inference. Spent \$4.20 today',
        spend: '\$4.20 today',
        onTap: _nothing,
      ),
      GaugeButton(
        tooltip: 'Inference. Ollama 82%',
        warning: 'Ollama 82%',
        onTap: _nothing,
      ),
      GaugeButton(
        tooltip: 'Inference. Claude Agent back at 03:20',
        warning: 'Claude Agent back at 03:20',
        fault: true,
        onTap: _nothing,
      ),
      GaugeButton(
        tooltip: 'Inference. Ollama 82%',
        warning: 'Ollama 82%',
        iconOnly: true,
        onTap: _nothing,
      ),
      GaugeButton(
        tooltip: 'Inference. Claude Agent back at 03:20',
        warning: 'Claude Agent back at 03:20',
        fault: true,
        iconOnly: true,
        onTap: _nothing,
      ),
    ]),
  ];

  static const _quota = ProviderReading(
    name: 'Ollama',
    tag: '3 working',
    bars: [
      ProviderBar(label: '5 hours', fraction: 0.26),
      ProviderBar(label: 'Week', fraction: 0.82, tone: Status.needsYou),
    ],
    notes: ['5 hours resets at 03:00, the week on Monday'],
  );

  static const _unmetered = ProviderReading(
    name: 'Openscale',
    tag: '2 working',
    lanes: 2,
    lanesBusy: 2,
    notes: ['No usage limit'],
  );

  /// A share with room left: today is under the line, later days are still
  /// to come.
  static const _shareRoomDays = [
    ShareDay(label: 'Mon', value: 0.15, tip: 'Mon: 15% of the week'),
    ShareDay(
      label: 'Today',
      value: 0.10,
      tip: 'Today: 10% of the week, 15% is today\u2019s share',
      today: true,
      limit: 0.15,
    ),
    ShareDay(
      label: 'Wed',
      value: 0.12,
      tip: 'Wed: about 12% of the week',
      later: true,
    ),
    ShareDay(
      label: 'Thu',
      value: 0.12,
      tip: 'Thu: about 12% of the week',
      later: true,
    ),
    ShareDay(
      label: 'Fri',
      value: 0.12,
      tip: 'Fri: about 12% of the week',
      later: true,
    ),
  ];

  /// A share used: today is at the line, and the block offers the two ways on.
  static const _shareUsedDays = [
    ShareDay(label: 'Mon', value: 0.20, tip: 'Mon: 20% of the week'),
    ShareDay(
      label: 'Today',
      value: 0.15,
      tip: 'Today: 15% of the week, 15% is today\u2019s share',
      today: true,
      limit: 0.15,
    ),
    ShareDay(
      label: 'Wed',
      value: 0.13,
      tip: 'Wed: about 13% of the week',
      later: true,
    ),
    ShareDay(
      label: 'Thu',
      value: 0.13,
      tip: 'Thu: about 13% of the week',
      later: true,
    ),
  ];

  /// A share with a day added: a second share stands above the line.
  static const _shareAddedDays = [
    ShareDay(label: 'Mon', value: 0.15, tip: 'Mon: 15% of the week'),
    ShareDay(
      label: 'Today',
      value: 0.15,
      tip: 'Today: 15% of the week, 30% is today\u2019s share',
      today: true,
      limit: 0.30,
    ),
    ShareDay(
      label: 'Wed',
      value: 0.11,
      tip: 'Wed: about 11% of the week',
      later: true,
    ),
    ShareDay(
      label: 'Thu',
      value: 0.11,
      tip: 'Thu: about 11% of the week',
      later: true,
    ),
  ];

  static const _shareRoom = ProviderReading(
    name: 'Claude',
    tag: 'Pro',
    bars: [
      ProviderBar(label: 'Week', fraction: 0.40, mark: 0.15),
      ProviderBar(label: 'Today', fraction: 0.10, value: '10/15%'),
    ],
    notes: [
      'Today\u2019s share is 15% of the week. What you do not use moves to '
          'later days.',
    ],
    days: _shareRoomDays,
    actions: [StateAction('Ignore until the week resets', onTap: _nothing)],
  );

  static const _shareUsed = ProviderReading(
    name: 'Claude',
    tag: 'Pro',
    bars: [
      ProviderBar(label: 'Week', fraction: 0.40, mark: 0.15),
      ProviderBar(
        label: 'Today',
        fraction: 0.15,
        tone: Status.needsYou,
        value: '15/15%',
      ),
    ],
    notes: [
      'Today\u2019s share is used. New work goes to the next provider until '
          'midnight.',
    ],
    warnNote: true,
    days: _shareUsedDays,
    actions: [
      StateAction('Use more today', onTap: _nothing),
      StateAction('Ignore until the week resets', onTap: _nothing),
    ],
  );

  static const _shareAdded = ProviderReading(
    name: 'Claude',
    tag: 'Pro',
    bars: [
      ProviderBar(label: 'Week', fraction: 0.40, mark: 0.15),
      ProviderBar(label: 'Today', fraction: 0.15, value: '15/30%'),
    ],
    notes: [
      'One more day\u2019s share added. That leaves about 11% a day until '
          'the week resets.',
    ],
    days: _shareAddedDays,
    actions: [
      StateAction('Use more today', onTap: _nothing),
      StateAction('Ignore until the week resets', onTap: _nothing),
    ],
  );

  List<Widget> _providerBlocks() => [
    _row([
      const SizedBox(width: Layout.inference, child: ProviderBlock(_quota)),
      const SizedBox(width: Layout.inference, child: ProviderBlock(_unmetered)),
    ]),
    _row([
      const SizedBox(
        width: Layout.inference,
        child: ProviderBlock(_shareRoom, showDays: true),
      ),
      const SizedBox(
        width: Layout.inference,
        child: ProviderBlock(_shareUsed, showDays: true),
      ),
      const SizedBox(
        width: Layout.inference,
        child: ProviderBlock(_shareAdded, showDays: true),
      ),
    ]),
  ];

  List<Widget> _shareWeeks() => const [
    SizedBox(
      width: Layout.inference,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          ShareWeek(days: _shareRoomDays),
          SizedBox(height: Space.s16),
          ShareWeek(days: _shareUsedDays),
          SizedBox(height: Space.s16),
          ShareWeek(days: _shareAddedDays),
        ],
      ),
    ),
  ];

  List<Widget> _inferencePanels() => [
    _row([
      InferencePanel(
        providers: const [_quota, _unmetered],
        unused: const [('OpenCode Go', '82% of the month')],
        updated: 'Updated just now',
        onAllUsage: _nothing,
        onOrder: _nothing,
      ),
      const InferencePanel(loading: true),
    ]),
  ];

  List<Widget> _controls() => [
    _row([
      Segmented(
        labels: const ['7 days', '30 days'],
        index: 0,
        onChanged: (_) {},
      ),
      Toggle(value: true, tooltip: 'Wait for a lane', onChanged: (_) {}),
      Toggle(value: false, tooltip: 'Wait for a lane', onChanged: (_) {}),
      const Toggle(value: false, tooltip: 'Not set here', onChanged: null),
    ]),
    _narrow(
      Layout.reading,
      TickRow(
        label: 'Also disconnect its repository',
        description:
            'Deletes the token saved for the repository. Nothing changes at '
            'the forge.',
        value: true,
        onChanged: (_) {},
      ),
    ),
    _narrow(
      Layout.reading,
      const TickRow(
        label: 'Also disconnect its repository',
        value: false,
        onChanged: null,
      ),
    ),
  ];

  List<Widget> _orderLists() => [
    _narrow(
      Layout.inference,
      OrderList(
        name: 'High',
        items: const [
          OrderItem(
            id: 'a',
            title: 'Ollama Cloud',
            detail: 'DeepSeek V4.1 Flash',
            state: '82% used, kept for high priority',
            tight: true,
          ),
          OrderItem(
            id: 'b',
            title: 'Openscale',
            detail: 'DeepSeek V4.1 Flash',
            state: 'Both full-speed lanes busy, runs slower',
            next: true,
          ),
        ],
        onMove: (_, _) {},
        onRemove: (_) {},
        onChange: (_) {},
        onAdd: () {},
      ),
    ),
  ];

  List<Widget> _groupCards() => [
    _narrow(
      Layout.inference,
      GroupCard(
        name: 'DeepSeek V4.1 Flash',
        shared: true,
        onEdit: _nothing,
        onShared: (_) {},
        onKeep: (_) {},
        onRemove: (_) {},
        rows: const [
          GroupCardRow(
            provider: 'Ollama Cloud',
            model: 'deepseek-v4.1-flash:1214',
            words: '34% of today\u2019s share left',
            fraction: 0.34,
            note: '2 working',
          ),
          GroupCardRow(
            provider: 'Opencode Go',
            model: 'deepseek-v4.1-flash',
            words: '92% of today\u2019s share left',
            fraction: 0.92,
            next: true,
          ),
          GroupCardRow(
            provider: 'Openscale',
            model: 'deepseek/deepseek-v4.1-flash',
            words: 'No usage limit',
            lanes: 2,
            busy: 2,
            note: 'Both lanes busy',
          ),
        ],
      ),
    ),
    _narrow(
      Layout.inference,
      GroupCard(
        name: 'DeepSeek V4.1 Flash',
        shared: false,
        onEdit: _nothing,
        onShared: (_) {},
        onKeep: (_) {},
        onRemove: (_) {},
        rows: const [
          GroupCardRow(
            provider: 'Opencode Go',
            model: 'deepseek-v4.1-flash',
            words: 'Does not say what is left',
            warning:
                'Opencode Go now serves build 0105 here. This group was made '
                'with 1214.',
          ),
        ],
      ),
    ),
  ];

  List<Widget> _shares() => const [
    ShareList([
      Share(name: 'deepseek-v4.1-flash', value: '5.50 bn', fraction: 1),
      Share(name: 'claude-sonnet-5', value: '340 m', fraction: 0.06),
    ]),
  ];

  List<Widget> _dayCharts() => const [
    DayChart(
      days: [
        DayBar(label: 'Mon', value: 9, words: '900m', tip: 'Mon: 900m tokens'),
        DayBar(
          label: 'Tue',
          value: 14,
          words: '1.4bn',
          tip: 'Tue: 1.4bn tokens',
        ),
        DayBar(
          label: 'Today',
          value: 6,
          words: '600m',
          tip: 'Today: 600m tokens',
          current: true,
        ),
      ],
    ),
  ];

  /// The suggestion list a composer opens at the caret: some items, an empty
  /// list, and one too long to show at once.
  List<Widget> _suggestions() => [
    _narrow(
      Layout.sidebar,
      SuggestionMenu(
        items: const [
          Suggestion(title: '/help', detail: 'Show the commands'),
          Suggestion(title: '/review', detail: 'Review the working diff'),
          Suggestion(title: '/model', detail: 'Change the model'),
        ],
        selected: 0,
        onChoose: (_) {},
      ),
    ),
    _narrow(
      Layout.sidebar,
      SuggestionMenu(items: const [], selected: 0, onChoose: (_) {}),
    ),
  ];

  /// The transcript rows (F3): what the user said, a step's header, its calls,
  /// the agent's words and output, the live row, and the field that drives it.
  List<Widget> _turnPrompts() => [
    _narrow(
      Layout.reading,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const TurnPrompt(
            text: 'Clean up test fixtures nobody uses any more.',
          ),
          AgentBubble(
            child: Narration(text: 'Twelve of them are read by nothing.'),
          ),
          TurnPrompt(text: 'Keep the golden ones.', note: 'You steered'),
          WorkLine(
            quiet: true,
            words: 'Worked for 2 min · 3 steps',
            open: false,
            onTap: _noop,
          ),
          TurnPrompt(text: 'Two lines\nstay two lines', speaker: 'You'),
          TranscriptSpeaker('Agent'),
          PendingMessage(
            message: TurnPrompt(text: 'And check the callers.'),
            status: 'Waiting for the current step',
          ),
          PendingMessage(
            message: TurnPrompt(text: 'And keep the golden ones.'),
            status: 'Sent',
            tick: true,
          ),
          PendingMessage(
            message: TurnPrompt(text: 'Then write the test.'),
            status: 'Not sent. The daemon could not be reached.',
            failed: true,
            actions: [Btn('Dismiss', onTap: _noop)],
          ),
          StatusLine(
            'Running go test ./web',
            since: _gallerySince,
            now: _galleryNow,
            detail: 'ok marshal/internal/web',
          ),
          StatusLine(
            'Still waiting for the model. It is slower than usual',
            since: _gallerySince,
            now: _galleryNow,
            tone: StatusLineTone.quiet,
          ),
          StatusLine(
            'Reconnecting. Marshal keeps working',
            tone: StatusLineTone.off,
          ),
          SentMark('Sending'),
          SentMark('Sent', tick: true),
        ],
      ),
    ),
  ];

  List<Widget> _stepHeaders() => [
    _narrow(
      Layout.reading,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          const StepHeader(
            headline: 'Mapped the fixtures and who reads them',
            result: 'Read 9 files',
          ),
          const StepHeader(
            headline: 'Removed the fixtures that are plainly dead',
            result: '2 failed',
            resultFailed: true,
            foldable: true,
            onTap: _noop,
          ),
          const StepHeader(
            headline: 'Waiting for your call on testdata/legacy',
            large: true,
            live: true,
          ),
          StepHeader(
            headline: 'Ran the suite',
            result: 'Tests passed',
            foldable: true,
            folded: true,
            onTap: _noop,
          ),
        ],
      ),
    ),
  ];

  /// The rows a transcript folds behind: the task a long prompt is, the line
  /// for a finished turn's work, and a recorded review's findings.
  List<Widget> _taskCards() => [
    _narrow(
      Layout.reading,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          TaskCard(
            title: 'Review R6, round 1',
            summary:
                'Check the finished change against its approved plan and '
                'report what must be fixed.',
            body: '',
            open: false,
            onToggle: _noop,
            links: const [
              LabelLink('Plan', onTap: _noop),
              LabelLink('Spec', onTap: _noop),
              LabelLink('Changes to review', onTap: _noop),
            ],
          ),
          const TaskCard(
            excerpt:
                'Move the fixtures into one package and delete the ones '
                'nothing reads.',
            body: '',
            open: false,
            onToggle: _noop,
          ),
          const TaskCard(
            body:
                'Move the fixtures into one package.\n\nThen delete the rest.',
            open: true,
            onToggle: _noop,
          ),
        ],
      ),
    ),
  ];

  List<Widget> _workLines() => [
    _narrow(
      Layout.reading,
      const Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          WorkLine(
            words: 'Worked for 13 min · 4 steps',
            open: false,
            onTap: _noop,
          ),
          WorkLine(
            words: 'Worked for 2 min · 2 steps',
            failed: '2 commands failed',
            open: true,
            onTap: _noop,
          ),
          WorkLine(
            words: 'Updated the spec and plan 2 · 40 s',
            open: false,
            onTap: _noop,
            lead: _noop,
          ),
        ],
      ),
    ),
  ];

  List<Widget> _progressLines() {
    const lines = [
      ProgressLine(time: '13:40', text: 'Approved'),
      ProgressLine(time: '13:41', name: 'Accounts', text: 'Work started'),
      ProgressLine(time: '13:58', name: 'Accounts', text: 'Sent to review'),
      ProgressLine(
        time: '14:02',
        name: 'Accounts',
        text: 'Review sent it back: the thread does not keep its account',
      ),
      ProgressLine(time: '14:20', name: 'Sign-in', text: 'Work started'),
      ProgressLine(time: '14:31', name: 'Sign-in', text: 'Sent to review'),
    ];
    return [
      _narrow(
        Layout.reading,
        const ProgressLines(lines: lines, onToggle: _noop),
      ),
      _narrow(
        Layout.reading,
        const ProgressLines(lines: lines, open: true, onToggle: _noop),
      ),
    ];
  }

  List<Widget> _findingRows() => [
    _narrow(
      Layout.reading,
      const Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          FindingRow(
            title: 'The deck builds its own list of `actions`',
            severity: 'blocking',
            detail: 'The plan asked for the ones **WorkPlace** already offers.',
            file: 'app/lib/src/model/now_asks.dart:42',
          ),
          FindingRow(
            title: 'A question with no text still gets buttons',
            severity: 'should-fix',
            file: 'web/bridge/occurrences.go',
          ),
          FindingRow(title: 'Wording only', severity: 'nit'),
        ],
      ),
    ),
  ];

  List<Widget> _toolRows() => [
    _narrow(
      Layout.reading,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          ToolRow(
            verb: 'read',
            target: 'internal/acp/acptest/fixtures.go',
            result: '148 lines',
            onTap: _noop,
          ),
          ToolRow(
            verb: 'shell',
            target: 'scripts/test.sh',
            result: '412 passed',
            onTap: _noop,
          ),
          ToolRow(
            verb: 'shell',
            target: 'go test ./internal/nope',
            result: 'exit 1',
            outcome: ToolOutcome.failed,
            onTap: _noop,
          ),
          ToolRow(
            verb: 'search',
            target: 'testdata/ --type go',
            result: 'running',
            outcome: ToolOutcome.running,
            selected: true,
            onTap: _noop,
          ),
        ],
      ),
    ),
  ];

  List<Widget> _narrations() => [
    _narrow(
      Layout.reading,
      const Narration(
        text:
            'There are **96** fixture files. `82` are loaded by a test.\n\n'
            '- 82 are loaded\n'
            '- 14 are referenced nowhere\n\n'
            '1. Remove them\n'
            '2. Run the suite\n\n'
            '> The legacy directory is different.\n\n'
            '```\nok  marshal/internal/viewmodel  0.12s\n```',
      ),
    ),
  ];

  List<Widget> _notices() => [
    _narrow(
      Layout.reading,
      const Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Notice(
            text:
                'Context compacted: the earlier turns were summarised to fit '
                'the window.',
          ),
          Notice(
            text:
                'Snapshot not recorded for acme-app (unrecorded): the '
                'repository is larger than the snapshot limit.\n'
                'No rollback snapshot was recorded, so the tool may proceed '
                'WITHOUT a rollback snapshot; a later /rewind cannot undo '
                'this change.\n'
                'Limit: 512 MiB of working tree.\n'
                'Recover: raise snapshot.max_bytes, then run '
                '/snapshots verify.',
          ),
        ],
      ),
    ),
  ];

  /// [ThinkingWords] is drawn by [StatusLine] with `thinking: true`.
  List<Widget> _thinking() => [
    _narrow(
      Layout.reading,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          StatusLine(
            'Thinking',
            since: _gallerySince,
            now: _galleryNow,
            thinking: true,
            child: ThinkingPeek(
              'The parser is the first stop. The fixtures it reads matter '
              'more than the rest.\n'
              'So I am reading the parser first, then the fixtures it loads.',
              open: false,
              onToggle: _noop,
            ),
          ),
          const SizedBox(height: Space.s16),
          StatusLine(
            'Thinking',
            since: _gallerySince,
            now: _galleryNow,
            thinking: true,
            child: ThinkingPeek(
              'The parser is the first stop. The fixtures it reads matter '
              'more than the rest.\n'
              'So I am reading the parser first, then the fixtures it loads.\n'
              'Nothing in the tests loads the rest.',
              open: true,
              onToggle: _noop,
            ),
          ),
          const SizedBox(height: Space.s16),
          ThoughtLine(
            words: 'Thought for 12s',
            thoughts: const [
              (
                text:
                    'The parser is the first stop, and the fixtures it reads '
                    'matter more, so I read them both.\n'
                    'The fixtures it reads matter more.',
                time: '12s',
              ),
            ],
            open: false,
            onToggle: _noop,
          ),
          ThoughtLine(
            words: 'Thought for 12s',
            thoughts: const [
              (
                text:
                    'The parser is the first stop.\n'
                    'The fixtures it reads matter more.',
                time: '12s',
              ),
            ],
            open: true,
            onToggle: _noop,
          ),
          ThoughtLine(
            words: 'Thought 4 times · 1m 10s',
            thoughts: const [
              (text: 'The parser is the first stop.', time: '10s'),
              (text: 'The fixtures it reads matter more.', time: '10s'),
              (text: 'Nothing loads the rest.', time: '25s'),
              (text: 'So I leave them alone.', time: '25s'),
            ],
            open: true,
            onToggle: _noop,
          ),
        ],
      ),
    ),
  ];

  List<Widget> _codeDisplays() => [
    _narrow(
      Layout.reading,
      const Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [CodeDisplay(code: 'WXKT-4R9QZ')],
      ),
    ),
  ];

  List<Widget> _outputBlocks() => [
    _narrow(
      Layout.reading,
      const Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          OutputBlock(
            text:
                'ok  marshal/internal/viewmodel\t0.12s\n'
                'FAIL marshal/internal/repo\t0.44s',
          ),
          SizedBox(height: Space.s12),
          OutputBlock(text: '… 4096 bytes kept', truncated: true),
          SizedBox(height: Space.s12),
          OutputBlock(
            text:
                '┌────────┬────────┐\n'
                '│  name  │ value  │\n'
                '├────────┼────────┤\n'
                '│  alpha │     12 │\n'
                '└────────┴────────┘\n'
                '├─ src\n'
                '│  ├─ a.dart\n'
                '│  └─ b.dart\n'
                '└─ test █▓▒░',
          ),
        ],
      ),
    ),
  ];

  List<Widget> _liveRows() => [
    _narrow(
      Layout.reading,
      const Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          LiveRow(
            headline: 'Running the tests',
            inline: true,
            detail: 'ok marshal/internal/viewmodel',
            mono: true,
          ),
          LiveRow(
            headline: 'Waiting for your call',
            detail: 'Approval needed for shell.run',
          ),
          LiveRow(
            headline: 'The command failed',
            detail: 'exit 1',
            mono: true,
            failed: true,
          ),
        ],
      ),
    ),
  ];

  List<Widget> _composers() => [
    _narrow(
      Layout.reading,
      Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Composer(
            controller: _composer,
            hint: 'Message Marshal',
            talk: true,
            mode: null,
            quotes: const [
              ComposerQuote(
                on: 'Plan 2 (Sign-in)',
                quote: 'The sign-in page offers the last account first.',
                text: 'Only when it was used this week.',
                onRemove: _noop,
              ),
            ],
          ),
          const SizedBox(height: Space.s12),
          Composer(
            controller: _composer,
            hint: 'What do you want to build?',
            talk: true,
            mode: null,
            picks: [
              ComposerPick(
                label: 'marshal',
                tooltip: 'Project',
                choices: [
                  MenuChoice('marshal', 'This project', onSelect: _noop),
                ],
              ),
              ComposerPick(
                label: 'Marshal',
                tooltip: 'Who runs it',
                choices: [
                  MenuChoice('Marshal', 'On this host', onSelect: _noop),
                ],
              ),
            ],
            onSend: _noop,
          ),
          const SizedBox(height: Space.s16),
          // The phone's blank box: its three settings and Send in one row,
          // the picks shortened from the longest with the effort kept. The
          // composer reads the window's width, so the specimen tells it the
          // phone's through `MediaQuery`, as the narrow graph does.
          _narrow(
            Layout.phone,
            Builder(
              builder: (context) => MediaQuery(
                data: MediaQuery.of(context)
                    .copyWith(size: const Size(Layout.phone, Layout.narrow)),
                child: Composer(
                  controller: _composer,
                  hint: 'What do you want to build?',
                  talk: true,
                  mode: null,
                  picks: [
                    ComposerPick(
                      label: 'marshal',
                      tooltip: 'Project',
                      choices: [
                        MenuChoice('marshal', 'This project', onSelect: _noop),
                      ],
                    ),
                    ComposerPick(
                      label: 'Marshal',
                      tooltip: 'Who runs it',
                      choices: [
                        MenuChoice('Marshal', 'On this host', onSelect: _noop),
                      ],
                    ),
                    ComposerPick(
                      label: 'Claude Sonnet 4.5',
                      tail: ' · High',
                      tooltip: 'Model and effort',
                      choices: [
                        MenuChoice(
                          'Claude Sonnet 4.5',
                          'Most capable',
                          onSelect: _noop,
                        ),
                      ],
                    ),
                  ],
                  onSend: _noop,
                ),
              ),
            ),
          ),
          const SizedBox(height: Space.s16),
          Composer(
            controller: _composer,
            hint: 'Reply to the agent…',
            mode: 'Act',
            model: 'qwen3-coder',
            onSend: _noop,
          ),
          const SizedBox(height: Space.s16),
          Composer(
            controller: _composer,
            hint: 'Steer the agent…',
            running: true,
            mode: 'Auto',
            model: 'Opus 5.6',
            modelTooltip: "Claude Agent's model",
            modelChoices: [
              MenuChoice(
                'Opus 5.6',
                'Most capable',
                selected: true,
                onSelect: _noop,
              ),
              MenuChoice('Sonnet 5', 'Balanced', onSelect: _noop),
            ],
            effort: 'High',
            effortTooltip: "Claude Agent's effort",
            effortChoices: [
              MenuChoice('Low', 'Answers quickly', onSelect: _noop),
              MenuChoice(
                'High',
                'Thinks more',
                selected: true,
                onSelect: _noop,
              ),
            ],
            menuFooter: 'Applies from your next message',
            onSend: _noop,
            onStop: _noop,
          ),
          const SizedBox(height: Space.s16),
          Composer(
            controller: _composer,
            hint: 'Reply to the agent…',
            readOnly: true,
            readOnlyReason:
                'This agent is in ask mode with no editing granted.',
          ),
        ],
      ),
    ),
  ];

  /// A tooltip a screen adds itself: the exact time behind a relative one.
  Widget _tip(Ember e) => Row(
    children: [
      Text('Asked', style: e.small.tint(e.muted)),
      const SizedBox(width: Space.s6),
      Tip(
        message: 'Asked at 14:02 today',
        child: Text('12m ago', style: e.monoSmall.tint(e.muted)),
      ),
    ],
  );

  /// The bubble a row opens to say several facts about itself.
  Widget _peek() => Peek(
    builder: (context) {
      final e = Ember.of(context);
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text('Restack after the rebase', style: e.bodyStrong),
          const SizedBox(height: Space.s4),
          Text(
            'Builder, reviewer, plan and checks.',
            style: e.small.tint(e.muted),
          ),
        ],
      );
    },
    child: Text('Rest on this row', style: Ember.of(context).small),
  );

  /// The gallery DAG's three nodes: each carries its status in words and its
  /// chain, so a focus can show one chain and fade the rest.
  List<DagNodeData> _dagNodes() => [
    DagNodeData(
      id: 'ff-1',
      badge: 'PR #101',
      title: 'Tokens and rules',
      status: Status.ready,
      layer: 0,
      index: 0,
      workerLabel: 'impl · studio-box',
      metricLabel: '4m',
      statusWord: 'Ready',
      chain: const {'ff-1', 'ff-2', 'ff-3'},
      onOpen: _noop,
    ),
    DagNodeData(
      id: 'ff-2',
      badge: 'PR #102',
      title: 'Floor kit primitives',
      status: Status.running,
      layer: 1,
      index: 0,
      workerLabel: 'impl · studio-box',
      metricLabel: '2m',
      statusWord: 'Running',
      chain: const {'ff-1', 'ff-2', 'ff-3'},
      selected: true,
      onOpen: _noop,
    ),
    DagNodeData(
      id: 'ff-3',
      badge: 'PR #103',
      title: 'Verify & ship',
      status: Status.idle,
      layer: 2,
      index: 0,
      workerLabel: 'waiting',
      metricLabel: '—',
      statusWord: 'Waiting for a lane',
      chain: const {'ff-1', 'ff-2', 'ff-3'},
      onOpen: _noop,
    ),
  ];

  /// The gallery DAG's edges, each on its own track in the gap it crosses.
  List<DagEdgeData> _dagEdges() => const [
    DagEdgeData(from: 'ff-1', to: 'ff-2', status: Status.ready, tracks: [0]),
    DagEdgeData(from: 'ff-2', to: 'ff-3', status: Status.running, tracks: [0]),
  ];

  /// One edge per gap: `Space.s24` plus one track, and no trailing gap.
  List<double> get _dagGaps => const [
    Space.s24 + Space.s8,
    Space.s24 + Space.s8,
    0,
  ];

  /// Factory Floor primitives: Surface, TopBar, DagCanvas,
  /// WorkerRack, and TuiAttachBtn.
  List<Widget> _factoryFloor(Ember e) => [
    _row([
      Surface(
        level: SurfaceLevel.surface,
        child: Text('Surface · surface', style: e.body),
      ),
      Surface(
        level: SurfaceLevel.card,
        tone: SurfaceTone.active,
        child: Text('Surface · active card', style: e.body),
      ),
      TuiAttachBtn(
        command: 'marshal attach ag-42 --host studio-box',
        onTap: _noop,
      ),
      TuiAttachBtn(
        command: 'marshal attach ag-42',
        compact: true,
        onTap: _noop,
      ),
    ]),
    // The wide bar at the window's width: below `Layout.narrow` its caller
    // picks the compact bar, as the shell does (design-system.md §4), so the
    // specimen does the same rather than overflowing a phone.
    LayoutBuilder(
      builder: (context, constraints) => TopBar(
        compact: constraints.maxWidth < Layout.narrow,
        title: 'Floor',
        subtitle: '3 active',
        extras: [
          const RunningPill(count: 2),
          HostChip(
            label: 'studio-box',
            status: Status.running,
            tooltip: 'studio-box: 2 workers running',
            onTap: _noop,
          ),
          const HostChip(
            label: 'mac-mini',
            status: Status.ready,
            tooltip: 'mac-mini: ready',
          ),
        ],
        facts: const [
          SpendMeter(
            label: r'$4.20 / $10',
            fraction: 0.42,
            tooltip: 'Daily spend: 42% of cap',
          ),
          Pill('All projects'),
        ],
        actions: [Btn.primary('New order', onTap: _noop)],
      ),
    ),
    // The compact bar: two rows, the second one a wrap of the page's own
    // facts.
    TopBar(
      title: 'Floor',
      subtitle: '3 active',
      compact: true,
      extras: [
        HostChip(
          label: 'studio-box',
          status: Status.running,
          tooltip: 'studio-box: 2 workers running',
          onTap: _noop,
        ),
      ],
      facts: const [Pill('All projects')],
      actions: [Btn.primary('New order', onTap: _noop)],
    ),
    DagCanvas(nodes: _dagNodes(), edges: _dagEdges(), gaps: _dagGaps),
    // The narrow graph: one item's chain — its needs above, the item, and
    // its dependents below (factory queue page D3). The canvas decides narrow
    // from the window's width, as the rest of the Studio does; the gallery has
    // no route to size it, so it tells the canvas that width through
    // `MediaQuery`, as the full-height sheet specimen does. `_narrow` holds
    // the frame to the phone's width the specimen is meant to show.
    _narrow(
      Layout.phone - Space.s32 * 2,
      Builder(
        builder: (context) => MediaQuery(
          data: MediaQuery.of(context)
              .copyWith(size: const Size(Layout.phone, Layout.narrow)),
          child: DagCanvas(
            nodes: _dagNodes(),
            edges: _dagEdges(),
            gaps: _dagGaps,
            selected: 'ff-2',
          ),
        ),
      ),
    ),
    // The rack closed: one line, which is what it is until it is opened.
    const WorkerRack(
      label: 'Workers',
      summary: '8 of 8 lanes busy · 1 needs you · 4 running · 31 parked',
      open: false,
      onToggle: _noop,
      groups: [],
    ),
    WorkerRack(
      label: 'Workers',
      summary: '2 of 3 lanes busy · 1 needs you · 1 running · 2 parked',
      open: true,
      onToggle: _noop,
      parkedOpen: true,
      onToggleParked: _noop,
      hint: 'Click a slot to open in TUI',
      groups: [
        RackGroupData(
          name: 'studio-box',
          facts: '3 lanes · 2 held',
          notes: const [
            'Reachable',
            '4 free slots · 12 GiB above its disk floor',
          ],
          slots: [
            RackSlotData(
              slotCode: 'L1',
              laneNumber: 1,
              host: 'studio-box',
              role: 'Rack collapse and the lane row',
              detail: 'Implementer · Ollama Cloud',
              status: Status.running,
              tooltip: 'Lane 1 · Rack collapse · Implementer',
              onTap: _noop,
              age: '2m',
              progress: const [
                RackProgressData(label: 'Todos', total: 7, done: 3),
                RackProgressData(label: 'Plan tasks', total: 5, done: 2),
              ],
              childrenLine: '1 failed · 2 running',
              childrenOpen: true,
              onToggleChildren: _noop,
              children: const [
                RackChildData(
                  label: 'scout',
                  statusWord: 'running',
                  tone: RackChildTone.running,
                  tooltip: "Open scout's transcript",
                  route: 'gpt-oss:120b · ollama-cloud',
                  headline: 'Reading the config loader.',
                ),
              ],
            ),
            const RackSlotData(
              slotCode: 'L2',
              laneNumber: 2,
              host: 'studio-box',
              role: 'WO-13 · Decision',
              detail: 'Holds its lane, waiting for you',
              status: Status.needsYou,
              tooltip: 'Lane 2 · WO-13 · waiting for you',
              onTap: _noop,
            ),
            const RackSlotData(
              slotCode: 'L3',
              laneNumber: 3,
              host: 'studio-box',
              role: 'Free',
              detail: 'Lane 3',
              status: Status.idle,
              stateWord: 'Free',
              tooltip: 'Lane 3 · empty',
            ),
            const RackSlotData(
              slotCode: 'W1',
              host: 'studio-box',
              role: 'Reviewer',
              detail: 'WO-14 · Decision',
              status: Status.needsYou,
              tooltip: 'Reviewer on studio-box · WO-14',
              summary: 'Waiting for you',
              route: 'gpt-x · openai',
              progress: [RackProgressData(label: 'Plan tasks', total: 4)],
              childrenLine: '1 subagent: 1 done',
              children: [
                RackChildData(
                  label: 'verify',
                  statusWord: 'done',
                  tone: RackChildTone.done,
                  tooltip: "Open verify's transcript",
                  integration: 'merged',
                ),
              ],
            ),
            const RackSlotData(
              slotCode: 'S03',
              host: 'studio-box',
              role: 'Reviewer',
              detail: 'WO-14 · Decision',
              status: Status.needsYou,
              tooltip: 'Reviewer on studio-box · parked',
              parked: true,
              onTap: _noop,
            ),
            const RackSlotData(
              slotCode: 'S04',
              host: 'studio-box',
              role: 'Implementer',
              detail: 'WO-09 · Parked',
              status: Status.idle,
              tooltip: 'Implementer on studio-box · parked',
              parked: true,
              onTap: _noop,
            ),
          ],
        ),
      ],
    ),
    const WorkerRack(
      label: 'Workers',
      open: true,
      groups: [
        RackGroupData(
          name: 'mac-mini',
          facts: '1 lane · 1 held',
          notes: ['Unreachable since 09:12', 'no capacity reported'],
          lost: true,
          slots: [],
        ),
      ],
    ),
  ];

  /// The one list-and-detail pattern of F7 (decision 2), drawn from a
  /// fixture section: every section of Automations, Library and Settings is
  /// this page.
  Widget _sectionPage() => SectionPage<String>(
    title: 'Schedules',
    subtitle: 'What starts work without you',
    model: _GallerySection(),
    emptyMessage: 'A schedule you add appears here.',
    row: (name, onTap) => RowItem(
      name: name,
      description: 'The nightly gate, on a cron',
      value: 'Daily · 03:00',
      onTap: onTap,
    ),
    detail: (context, name) => Field(label: 'Recipe', hint: name),
  );

  Sheet _sheet(BuildContext context) => Sheet(
    title: 'Discard this work?',
    actions: [
      Btn(
        'Discard 14 changed files',
        onTap: () => Navigator.of(context).maybePop(),
      ),
      Btn('Keep it', onTap: () => Navigator.of(context).maybePop()),
    ],
    child: const Text(
      'The workspace and its 14 changed files are deleted. The branch on '
      'the forge is kept.',
    ),
  );

  /// A full-height sheet at a phone's width (floor-attention D10): the handle
  /// above the title, and the body holding the height under it.
  ///
  /// The gallery has no route to size it, so it is drawn in a frame of the
  /// phone's own height and tells the sheet that width through `MediaQuery`,
  /// which is what the sheet reads to decide it is narrow.
  Widget _fullHeightSheet(BuildContext context) => MediaQuery(
    data: MediaQuery.of(context)
        .copyWith(size: const Size(Layout.phone, Layout.narrow)),
    child: const SizedBox(
      width: Layout.phone,
      height: Layout.narrow,
      child: Sheet(
        title: 'Fix the flaky check',
        fullHeightNarrow: true,
        child: Text(
          'The check fails on the retry, not the first run. A worker is '
          'waiting on your answer before it changes the test.',
        ),
      ),
    ),
  );

  /// A `fullHeightWide` sheet at the review's width: a short body still fills
  /// the height the frame leaves (design-system.md §10).
  Widget _wideFullHeightSheet(BuildContext context) => SizedBox(
    width: Layout.reviewSheet,
    height: Layout.narrow,
    child: Sheet(
      title: 'Review',
      maxWidth: Layout.reviewSheet,
      fullHeightWide: true,
      scrollable: false,
      child: Center(
        child: Text(
          'A short body that still fills the frame.',
          style: Ember.of(context).body,
        ),
      ),
    ),
  );
}

/// A section with fixture rows, so the gallery draws `SectionPage` without
/// reaching a bridge. Its rows are there from the first frame, so the
/// specimen is the same pixels every time.
class _GallerySection extends SectionModel<String> {
  static const _rows = ['nightly gate', 'weekly review'];

  @override
  List<String> get items => _rows;

  @override
  Future<List<String>> fetch() async => _rows;

  @override
  Object keyOf(String item) => item;

  @override
  bool isNew(String item) => !_rows.contains(item);

  @override
  Future<String> persist(String item) async => item;
}
