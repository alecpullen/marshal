import 'dart:async';

import '../../model/age.dart';
import '../../model/backlog_picker_model.dart';
import '../../model/backlog_picks.dart';
import '../kit/kit.dart';

/// Opens the backlog over the new thread's screen and answers what the thread
/// is to hold, or null when the person only closed it.
Future<List<BacklogPick>?> showBacklogPicker(
  BuildContext context,
  BacklogPickerModel model, {
  required String host,
  void Function(String itemID)? onOpenItem,
}) {
  unawaited(model.load());
  return Sheet.showLive<List<BacklogPick>>(
    context,
    listenable: model,
    build: (context) =>
        backlogSheet(context, model, host: host, onOpenItem: onOpenItem),
  );
}

/// The picker's sheet as the model stands (backlog-care, "The picker").
Sheet backlogSheet(
  BuildContext context,
  BacklogPickerModel model, {
  required String host,
  void Function(String itemID)? onOpenItem,
}) {
  final chosen = model.chosen;
  final noun = backlogNoun(chosen);
  void close(List<BacklogPick> picks) => Navigator.of(context).pop(picks);
  return Sheet(
    title: 'Backlog',
    scrollable: false,
    fullHeightNarrow: true,
    actions: [
      if (chosen.isNotEmpty) ...[
        Btn.primary(
          'Add ${chosen.length} $noun to the thread',
          onTap: model.busy ? null : () => close(chosen),
        ),
        Btn(
          model.busy ? 'Dropping…' : 'Drop ${chosen.length}',
          onTap: model.busy ? null : () => unawaited(model.drop(chosen)),
        ),
      ] else if (model.added > 0)
        Btn('Take all out of the thread', onTap: () => close(const [])),
    ],
    child: _Body(model: model, host: host, onOpenItem: onOpenItem),
  );
}

/// 2561 as "2,561".
String _count(int value) {
  final digits = '$value';
  final out = StringBuffer();
  for (var i = 0; i < digits.length; i++) {
    if (i > 0 && (digits.length - i) % 3 == 0) out.write(',');
    out.write(digits[i]);
  }
  return '$out';
}

String _plural(int value, String one) =>
    '${_count(value)} $one${value == 1 ? '' : 's'}';

String _ago(String at, DateTime now) {
  final then = DateTime.tryParse(at);
  if (then == null) return '';
  final age = relativeAge(then, now);
  return age == 'now' ? 'just now' : '$age ago';
}

/// One thing the list draws; built only when it comes into view.
typedef _Item = Widget Function(BuildContext context);

class _Body extends StatefulWidget {
  const _Body({required this.model, required this.host, this.onOpenItem});

  final BacklogPickerModel model;
  final String host;
  final void Function(String itemID)? onOpenItem;

  @override
  State<_Body> createState() => _BodyState();
}

class _BodyState extends State<_Body> {
  late final _search = TextEditingController(text: widget.model.query);
  final _scroll = ScrollController();
  String _place = '';

  BacklogPickerModel get _model => widget.model;

  @override
  void dispose() {
    _search.dispose();
    _scroll.dispose();
    super.dispose();
  }

  @override
  void didUpdateWidget(_Body old) {
    super.didUpdateWidget(old);
    // Another view starts at its top.
    final place = '${_model.view.name}/${_model.area}/${_model.filtering}';
    if (place != _place && _scroll.hasClients) _scroll.jumpTo(0);
    _place = place;
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final narrow = MediaQuery.sizeOf(context).width < Layout.narrow;
    final items = _items();
    final header =
        _model.view == BacklogView.all &&
        _model.failure == null &&
        !_model.unread;
    final words = [?_model.outcome, ?_model.limitWords];
    return Column(
      mainAxisSize: narrow ? MainAxisSize.max : MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (header)
          Padding(
            padding: const EdgeInsets.fromLTRB(
              Space.s12,
              Space.s12,
              Space.s12,
              Space.s4,
            ),
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Field.search(
                  controller: _search,
                  hint: 'Search titles, notes and files',
                  onChanged: _model.search,
                ),
                if (_model.shouldFixCount > 0 || _model.shouldFixOnly) ...[
                  const SizedBox(height: Space.s8),
                  Btn(
                    'Should-fix · ${_count(_model.shouldFixCount)}',
                    selected: _model.shouldFixOnly,
                    onTap: _model.toggleShouldFix,
                  ),
                ],
              ],
            ),
          ),
        Flexible(
          child: ListView.builder(
            controller: _scroll,
            shrinkWrap: true,
            padding: const EdgeInsets.all(Space.s8),
            itemCount: items.length,
            itemBuilder: (context, index) => items[index](context),
          ),
        ),
        if (words.isNotEmpty) ...[
          const Hairline(),
          Padding(
            padding: const EdgeInsets.symmetric(
              horizontal: Space.s16,
              vertical: Space.s8,
            ),
            child: Row(
              children: [
                Expanded(
                  child: Semantics(
                    liveRegion: true,
                    child: Text(words.join(' '), style: e.small),
                  ),
                ),
                if (_model.canUndoDrop) ...[
                  const SizedBox(width: Space.s8),
                  Btn('Undo', onTap: () => unawaited(_model.undoDrop())),
                ],
              ],
            ),
          ),
        ],
      ],
    );
  }

  List<_Item> _items() {
    final model = _model;
    final retry = StateAction(
      'Try again',
      onTap: () => unawaited(model.load()),
    );
    if (model.unread) {
      return [
        (_) => switch (model.failure) {
          null => const StateMessage.loading(),
          BacklogReadFailure.unreachable => StateMessage.unavailable(
            host: widget.host,
            action: retry,
          ),
          BacklogReadFailure.unauthorized => const StateMessage.unauthorized(),
          _ => StateMessage.error(
            message: 'The backlog could not be read. ${model.failureWords}'
                .trim(),
            retry: retry,
          ),
        },
      ];
    }
    final stale = model.staleSince;
    return [
      if (stale != null)
        (_) => Padding(
          padding: const EdgeInsets.all(Space.s8),
          child: StateMessage.stale(age: relativeAge(stale, model.now)),
        ),
      ...switch (model.view) {
        BacklogView.area => _areaItems(),
        BacklogView.smallerAreas => [
          _back(),
          for (final area in model.smallerAreas) _areaRow(area),
        ],
        BacklogView.all when model.filtering => _matchItems(),
        BacklogView.all => _allItems(retry),
      },
    ];
  }

  _Item _label(String text) =>
      (_) => Padding(
        padding: const EdgeInsets.fromLTRB(
          Space.s8,
          Space.s12,
          Space.s8,
          Space.s8,
        ),
        child: Label(text),
      );

  _Item _words(String text) => (context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.s8, 0, Space.s8, Space.s12),
      child: Text(text, style: e.small.tint(e.muted)),
    );
  };

  _Item _back() =>
      (_) => Padding(
        padding: const EdgeInsets.all(Space.s4),
        child: Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'All areas',
            icon: Glyphs.chevron_left,
            onTap: _model.showAll,
          ),
        ),
      );

  List<_Item> _allItems(StateAction retry) {
    final model = _model;
    final written = model.written;
    final areas = model.areas;
    final writtenFailed = model.writtenFailure != null;
    if (written.isEmpty &&
        areas.isEmpty &&
        !writtenFailed &&
        model.notesFailure == null) {
      return [
        (_) => const StateMessage.empty(
          message: 'Nothing is waiting. What you or an agent add appears here.',
        ),
      ];
    }
    final smaller = model.smallerAreas;
    return [
      _label(
        written.isEmpty
            ? 'Written by you and agents'
            : 'Written by you and agents · ${_count(written.length)}',
      ),
      if (writtenFailed)
        (_) => StateMessage.error(
          message: 'What was written could not be read.',
          retry: retry,
        )
      else if (written.isEmpty)
        _words('Nothing yet. What you or an agent add is listed here first.')
      else
        for (final entry in written) _writtenRow(entry),
      if (model.notesFailure case final failure?) ...[
        _label('Review notes'),
        (_) => failure == BacklogReadFailure.unsupported
            ? const StateMessage.unreadable(
                what: 'Review notes',
                reason: 'Update the daemon on this host to see them here.',
              )
            : StateMessage.error(
                message: 'The review notes could not be read.',
                retry: retry,
              ),
      ] else if (areas.isNotEmpty) ...[
        _label(
          'Review notes by area · ${_count(model.noteCount)}'
          '${model.fileCount > 0 ? ' in ${_plural(model.fileCount, 'file')}' : ''}',
        ),
        for (final area in model.topAreas) _areaRow(area),
        if (smaller.isNotEmpty)
          _groupRow(
            name: '${smaller.length} smaller areas',
            open: smaller.fold(0, (sum, a) => sum + a.open),
            files: smaller.fold(0, (sum, a) => sum + (a.files ?? 0)),
            shouldFix: smaller.fold(0, (sum, a) => sum + a.shouldFix),
            onTap: model.showSmallerAreas,
          ),
      ],
    ];
  }

  _Item _areaRow(BacklogNoteArea area) => _groupRow(
    name: area.area,
    open: area.open,
    files: area.files ?? 0,
    shouldFix: area.shouldFix,
    onTap: () => _model.showArea(area.area),
  );

  _Item _groupRow({
    required String name,
    required int open,
    required int files,
    required int shouldFix,
    required VoidCallback onTap,
  }) =>
      (_) => Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          GroupRow(
            name: name,
            line:
                '${_plural(open, 'note')}'
                '${files > 0 ? ' in ${_plural(files, 'file')}' : ''}',
            warn: shouldFix > 0 ? '${_count(shouldFix)} should-fix' : null,
            onTap: onTap,
          ),
          const Hairline(),
        ],
      );

  List<_Item> _matchItems() {
    final model = _model;
    final written = model.shouldFixOnly
        ? const <BacklogEntry>[]
        : model.written;
    final searching = !model.notesLoaded && model.notesError == null;
    if (model.notesFailure == null &&
        model.notesLoaded &&
        model.notes.isEmpty &&
        written.isEmpty) {
      return [
        (_) => const StateMessage.empty(message: 'Nothing matches that.'),
      ];
    }
    return [
      if (written.isNotEmpty) ...[
        _label('Written by you and agents · ${_count(written.length)}'),
        for (final entry in written) _writtenRow(entry),
      ],
      if (model.notesFailure == null) ...[
        _label(
          searching
              ? 'Review notes'
              : 'Review notes · ${_count(model.matches)}',
        ),
        for (final note in model.notes) _noteRow(note),
        ..._tail(),
      ],
    ];
  }

  /// What stands under the loaded notes: the next page on its way, or why it
  /// did not come. Coming into view reads it.
  List<_Item> _tail() {
    final model = _model;
    if (model.notesError case final words?) {
      return [
        (_) => StateMessage.error(
          message: 'The review notes could not be read. $words',
          retry: StateAction(
            'Try again',
            onTap: () => unawaited(model.loadMore()),
          ),
        ),
      ];
    }
    if (model.notesLoaded && !model.more) return const [];
    return [
      (context) {
        WidgetsBinding.instance.addPostFrameCallback((_) {
          if (mounted && model.notesError == null) {
            unawaited(model.loadMore());
          }
        });
        return const Padding(
          padding: EdgeInsets.all(Space.s8),
          child: StateMessage.loading(shape: LoadingShape.rows, lines: 2),
        );
      },
    ];
  }

  List<_Item> _areaItems() {
    final model = _model;
    final area = model.openArea;
    final files = area?.files ?? 0;
    final notes = model.notes;
    return [
      _back(),
      (context) {
        final e = Ember.of(context);
        return Padding(
          padding: const EdgeInsets.fromLTRB(
            Space.s8,
            Space.s4,
            Space.s8,
            Space.s4,
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(model.area, style: e.strong),
              const SizedBox(height: Space.s4),
              Text(
                '${area == null ? '' : '${_plural(area.open, 'note')}'
                          '${files > 0 ? ' in ${_plural(files, 'file')}' : ''}. '}'
                'One thread takes up to $backlogPickLimit.',
                style: e.small.tint(e.muted),
              ),
            ],
          ),
        );
      },
      if (model.notesLoaded && notes.isEmpty)
        (_) => const StateMessage.empty(
          message: 'No open notes are left in this area.',
        ),
      for (final (index, note) in notes.indexed) ...[
        if (index == 0 || notes[index - 1].path != note.path)
          _fileRow(note.path ?? ''),
        _noteRow(note, inFile: true),
      ],
      ..._tail(),
    ];
  }

  /// A file's name under the area it is in, its count and its one button.
  _Item _fileRow(String path) => (context) {
    final e = Ember.of(context);
    final model = _model;
    final inArea = '${model.area}/';
    final name = path.isEmpty
        ? 'No file'
        : path.startsWith(inArea)
        ? path.substring(inArea.length)
        : path;
    final rows = model.fileRows(path);
    final all = model.fileChosen(path);
    final room = model.fileRoom(path);
    final label = all
        ? 'Clear these ${model.fileChosenCount(path)}'
        : room > 0 && room < rows
        ? 'Choose $room of these $rows'
        : 'Choose all $rows';
    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.s8, Space.s12, 0, 0),
      child: Row(
        children: [
          Expanded(child: Text('$name · $rows', style: e.mono)),
          const SizedBox(width: Space.s8),
          Btn(
            label,
            onTap: all
                ? () => model.clearFile(path)
                : room > 0
                ? () => unawaited(model.chooseFile(path))
                : null,
          ),
        ],
      ),
    );
  };

  _Item _noteRow(BacklogNote note, {bool inFile = false}) {
    final pick = BacklogPick.note(note);
    final line = inFile
        ? (pick.line > 0 ? 'line ${pick.line}' : '')
        : pick.where;
    return _pickRow(
      pick,
      warn: pick.severity == 'nit' || pick.severity.isEmpty
          ? null
          : severityWords(pick.severity),
      meta: [
        if (line.isNotEmpty) line,
        if (pick.filed > 1) 'filed ${pick.filed} times',
      ].join(' · '),
      entry: note.entry,
    );
  }

  _Item _writtenRow(BacklogEntry entry) {
    final client = entry.source.clientID ?? '';
    final priority = entry.priority ?? '';
    return _pickRow(
      BacklogPick.written(entry),
      meta: [
        entry.source.kind == 'client'
            ? (client.isEmpty ? 'A client' : client)
            : 'You',
        if (priority.isNotEmpty) '$priority priority',
        _ago(entry.createdAt, _model.now),
      ].where((part) => part.isNotEmpty).join(' · '),
      entry: entry,
    );
  }

  _Item _pickRow(
    BacklogPick pick, {
    required BacklogEntry entry,
    String meta = '',
    String? warn,
  }) => (context) {
    final model = _model;
    final chosen = model.isChosen(pick.id);
    final expanded = model.expanded == pick.id;
    return Column(
      key: ValueKey(pick.id),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        PickRow(
          title: pick.title,
          meta: meta,
          warn: warn,
          chosen: chosen,
          onChoose: model.busy || (!chosen && model.full)
              ? null
              : () => model.toggle(pick),
          refusal: model.busy
              ? 'A drop is under way'
              : 'One thread takes at most $backlogPickLimit',
          expanded: expanded,
          onExpand: () => model.toggleExpanded(pick.id),
          details: expanded ? _details(context, pick, entry) : null,
        ),
        const Hairline(),
      ],
    );
  };

  Widget _details(BuildContext context, BacklogPick pick, BacklogEntry entry) {
    final e = Ember.of(context);
    final links = entry.links ?? const <BacklogLink>[];
    final item = links.where((link) => link.kind == 'item').firstOrNull;
    final finding = links.where((link) => link.kind == 'finding').firstOrNull;
    final parts = finding?.ref.split('/') ?? const <String>[];
    final round = parts.length == 3 ? parts[1] : null;
    final from = item == null
        ? ''
        : [
            'from “${item.title ?? item.ref}”',
            if (round != null) 'round $round',
          ].join(', ');
    final facts = [
      if (pick.severity.isNotEmpty) severityWords(pick.severity),
      if (from.isNotEmpty) from,
      if (pick.note) _ago(entry.createdAt, _model.now),
    ].where((part) => part.isNotEmpty).join(' · ');
    final open = widget.onOpenItem;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          pick.body.isEmpty ? 'No details were written.' : pick.body,
          style: pick.body.isEmpty ? e.small.tint(e.muted) : e.body,
        ),
        if (pick.where.isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text(pick.where, style: e.mono),
        ],
        if (facts.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Text(facts, style: e.small.tint(e.muted)),
        ],
        const SizedBox(height: Space.s8),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'Drop',
              onTap: _model.busy ? null : () => unawaited(_model.drop([pick])),
            ),
            if (item != null && open != null)
              Btn(
                'Open the item',
                onTap: () {
                  Navigator.of(context).pop();
                  open(item.ref);
                },
              ),
          ],
        ),
      ],
    );
  }
}
