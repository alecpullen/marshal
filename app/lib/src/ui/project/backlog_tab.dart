import 'dart:async';

import '../../model/age.dart';
import '../../model/backlog_model.dart';
import '../../model/drafts_model.dart' show DraftVersion;
import '../../model/factory_priority.dart';
import '../automations/confirm_action.dart';
import '../factory/priority_control.dart';
import '../kit/kit.dart';

/// A project's backlog (queue spec §8): the ranked work that is not a plan
/// yet.
///
/// It is the person's own list: a title added with Enter goes to the bottom,
/// the open entries are drawn in the bridge's rank order, and what is
/// finished — done or dropped — is folded away until it is asked for. An
/// entry opens a sheet with its notes, its tags, the links it carries and the
/// things a person does with it: start it, drop or reopen it, and delete it
/// after confirming.
///
/// A start creates the working draft the entry becomes (spec §6.3), so it
/// opens that draft's review the way the composer's Drafts menu does — the
/// same `onOpenDraft` callback. A build that wires no draft review says where
/// the draft went instead, rather than opening nothing.
///
/// The tab draws what the model holds: [BacklogModel] is one project's read
/// of the bridge, and a refusal it recorded is the model's line to show (§7).
class BacklogTab extends StatefulWidget {
  const BacklogTab({
    super.key,
    required this.backlog,
    this.state,
    this.now,
    this.readAt,
    this.onOpenDraft,
    this.onOpenItem,
  });

  /// The project's backlog, as the shell built it.
  final BacklogModel backlog;

  /// The tab's data state, when it is not ready (§7).
  final StateKind? state;

  /// What a relative age is measured against.
  final DateTime? now;

  /// When the backlog was last read, for the stale line.
  final DateTime? readAt;

  /// Opens the working draft a start created, as the composer's Drafts menu
  /// does. Null leaves the sheet saying where the draft went.
  final void Function(DraftVersion draft)? onOpenDraft;

  /// Opens the work item a started entry became. Null leaves the entry's own
  /// sheet as the only way in.
  final void Function(String itemID)? onOpenItem;

  /// Where an entry stands, in one word.
  static String stateWord(String state) => switch (state) {
    'open' => 'Open',
    'started' => 'Started',
    'done' => 'Done',
    'dropped' => 'Dropped',
    _ => state.isEmpty ? 'Unknown' : state,
  };

  /// Who asked for an entry, in the design's words (§8): the person, the
  /// client by its id, or the bridge for one it filed from a review.
  static String sourceWords(String kind, String? clientID) {
    if (kind == 'factory') return 'From a review';
    if (kind != 'client') return 'Added by you';
    final client = clientID ?? '';
    return client.isEmpty ? 'Added by a client' : 'Added by $client';
  }

  /// One entry's priority: the backlog entry carries its own tier and no
  /// derived one, so both are the tier it stores. An absent value reads as
  /// normal, the same way the bridge reads `""`.
  static PriorityInfo priorityInfo(String? raw) {
    final tier = FactoryPriority.parse(raw);
    return PriorityInfo(own: tier, effective: tier);
  }

  @override
  State<BacklogTab> createState() => _BacklogTabState();
}

class _BacklogTabState extends State<BacklogTab> {
  /// The quick-add field's text.
  final _add = TextEditingController();

  /// What was wrong with the last add, under the field.
  String? _addError;

  /// Whether the finished entries are shown.
  bool _finishedOpen = false;

  /// Whether an add is in flight.
  bool _adding = false;

  @override
  void initState() {
    super.initState();
    widget.backlog.addListener(_changed);
    if (!widget.backlog.loaded && !widget.backlog.loading) {
      unawaited(widget.backlog.load());
    }
  }

  @override
  void didUpdateWidget(BacklogTab oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.backlog != widget.backlog) {
      oldWidget.backlog.removeListener(_changed);
      widget.backlog.addListener(_changed);
    }
  }

  @override
  void dispose() {
    widget.backlog.removeListener(_changed);
    _add.dispose();
    super.dispose();
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  DateTime get _now => widget.now ?? DateTime.now();

  /// Adds what the field holds at the bottom of the list (spec §6.2).
  Future<void> _addEntry() async {
    final title = _add.text.trim();
    if (title.isEmpty || _adding) return;
    setState(() {
      _adding = true;
      _addError = null;
    });
    final entry = await widget.backlog.add(title: title);
    if (!mounted) return;
    setState(() {
      _adding = false;
      if (entry == null) {
        _addError = widget.backlog.failure ?? 'The entry was not added.';
      } else {
        _add.clear();
      }
    });
  }

  @override
  Widget build(BuildContext context) {
    final state = widget.state;
    // Unavailable is the page's one call-out above the tabs, and stale keeps
    // the entries it has: both are the page's to draw (§7).
    if (state != null &&
        state != StateKind.stale &&
        state != StateKind.unavailable) {
      return _stateMessage(state);
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (state == StateKind.stale) ...[
          StateMessage.stale(age: relativeAge(widget.readAt ?? _now, _now)),
          const SizedBox(height: Space.s16),
        ],
        Field(
          label: 'Add an entry',
          hint: 'What should be done later?',
          controller: _add,
          error: _addError,
          enabled: !_adding,
          onSubmitted: (_) => unawaited(_addEntry()),
        ),
        const SizedBox(height: Space.s16),
        ..._list(),
      ],
    );
  }

  /// The list, in the model's rank order: what is open, then what is finished
  /// behind its own label.
  List<Widget> _list() {
    final e = Ember.of(context);
    final model = widget.backlog;
    if (model.loading && !model.loaded) {
      return const [StateMessage.loading(shape: LoadingShape.rows, lines: 3)];
    }
    final failure = model.failure;
    if (failure != null && model.entries.isEmpty) {
      return [
        StateMessage.error(
          message: failure,
          retry: StateAction(
            'Read the backlog again',
            onTap: () => unawaited(model.load()),
          ),
        ),
      ];
    }
    if (model.entries.isEmpty) {
      return [
        StateMessage.empty(
          message: 'Nothing in the backlog. Add what you want done later.',
        ),
      ];
    }
    final open = [
      for (final entry in model.entries)
        if (entry.state == 'open' || entry.state == 'started') entry,
    ];
    final finished = [
      for (final entry in model.entries)
        if (entry.state == 'done' || entry.state == 'dropped') entry,
    ];
    return [
      if (open.isNotEmpty)
        RankedList(
          items: [
            for (var n = 0; n < open.length; n++)
              RankedItem(
                id: open[n].id,
                rank: n + 1,
                title: open[n].title,
                reason: _about(
                  open[n].tags,
                  open[n].source.kind,
                  open[n].source.clientID,
                ),
                // A non-normal entry shows its tier as a quiet pill; normal
                // stays silent, as on the Floor (queue page D4).
                trailing: BacklogTab.priorityInfo(open[n].priority).isNotable
                    ? PriorityPill(BacklogTab.priorityInfo(open[n].priority))
                    : null,
                onTap: _tapFor(
                  open[n].id,
                  open[n].state,
                  open[n].started?.itemID,
                  open[n].started?.draftID,
                ),
              ),
          ],
          onMove: (from, to) =>
              _move([for (final entry in open) entry.id], from, to),
          empty: 'Nothing in the backlog.',
        ),
      if (open.isEmpty)
        Text('Nothing is open: what is left is finished.', style: e.body),
      if (finished.isNotEmpty) ...[
        const SizedBox(height: Space.s16),
        Label(
          'Finished',
          count: finished.length,
          link: LabelLink(
            _finishedOpen ? 'Hide' : 'Show',
            onTap: () => setState(() => _finishedOpen = !_finishedOpen),
          ),
        ),
        if (_finishedOpen) ...[
          const SizedBox(height: Space.s8),
          Rows([
            for (final entry in finished)
              _row(
                id: entry.id,
                title: entry.title,
                tags: entry.tags,
                sourceKey: entry.source.kind,
                clientID: entry.source.clientID,
                state: entry.state,
                priority: entry.priority,
                itemID: entry.started?.itemID,
                draftID: entry.started?.draftID,
              ),
          ]),
        ],
      ],
    ];
  }

  /// What a row does when tapped: a started entry opens the work it became —
  /// the draft a start created, or the item a converted draft became, when the
  /// page has one to open. Only an entry that is not started (open or dropped)
  /// opens its own sheet, which offers Start and the rest.
  VoidCallback _tapFor(
    String id,
    String state,
    String? itemID,
    String? draftID,
  ) {
    if (state == 'started') {
      final item = itemID ?? '';
      final openItem = widget.onOpenItem;
      if (item.isNotEmpty && openItem != null) return () => openItem(item);
      final draft = draftID ?? '';
      if (draft.isNotEmpty && widget.onOpenDraft != null) {
        return () => unawaited(_openDraft(draft));
      }
    }
    return () => _open(id);
  }

  /// Opens the working draft a start created, as the composer's Drafts menu
  /// does (spec §6.3): the row holds the draft's id, so it is read and its
  /// review opened. A draft the bridge cannot answer for leaves the tab as it
  /// was, saying why through the model's failure.
  Future<void> _openDraft(String draftID) async {
    final open = widget.onOpenDraft;
    if (open == null) return;
    final draft = await widget.backlog.draftOf(draftID);
    if (!mounted || draft == null) return;
    open(draft);
  }

  /// Ranks one entry between its neighbours: the bridge stores the rank, so a
  /// move writes the moved entry against the neighbour it landed beside (§6.2).
  ///
  /// `RankedList` reports the row's index and the index of the row it landed
  /// on, both in the list as it was. Removing the moved id first is what makes
  /// the second index mean the place it should take.
  void _move(List<String> ids, int from, int to) {
    if (from == to || from < 0 || from >= ids.length) return;
    final moved = ids[from];
    final rest = [...ids]..removeAt(from);
    if (to < rest.length) {
      unawaited(widget.backlog.move(moved, before: rest[to]));
    } else if (rest.isNotEmpty) {
      unawaited(widget.backlog.move(moved, after: rest.last));
    }
  }

  /// One entry as a row, from what the row shows: the title, what it carries,
  /// where it stands, and where tapping it goes.
  ///
  /// The entry's own type is the bridge's, and `ui/` never names one
  /// (`test/boundary_test.dart`), so its values come in rather than the entry.
  RowItem _row({
    required String id,
    required String title,
    required List<String>? tags,
    required String sourceKey,
    required String? clientID,
    required String state,
    required String? priority,
    required String? itemID,
    required String? draftID,
  }) {
    final info = BacklogTab.priorityInfo(priority);
    return RowItem(
      name: title,
      description: _about(tags, sourceKey, clientID),
      value: BacklogTab.stateWord(state),
      trailing: info.isNotable ? PriorityPill(info) : null,
      onTap: _tapFor(id, state, itemID, draftID),
    );
  }

  /// What a row says about its entry: the tags it carries and who asked for
  /// it.
  static String _about(List<String>? tags, String kind, String? clientID) {
    final carried = tags == null || tags.isEmpty ? '' : tags.join(', ');
    return [
      if (carried.isNotEmpty) carried,
      BacklogTab.sourceWords(kind, clientID),
    ].join(' · ');
  }

  /// Opens one entry's sheet.
  Future<void> _open(String id) => Sheet.show<void>(
    context,
    backlogEntrySheet(
      context,
      widget.backlog,
      id,
      now: widget.now,
      onOpenDraft: widget.onOpenDraft,
      onOpenItem: widget.onOpenItem,
    ),
  );

  /// A state's message, for the ones that replace the tab's content.
  Widget _stateMessage(StateKind state) {
    final retry = StateAction(
      'Read the backlog again',
      onTap: () => unawaited(widget.backlog.load()),
    );
    return switch (state) {
      StateKind.loading => const StateMessage.loading(
        shape: LoadingShape.rows,
        lines: 4,
      ),
      StateKind.empty => StateMessage.empty(
        message: 'Nothing in the backlog. Add what you want done later.',
        action: retry,
      ),
      StateKind.error => StateMessage.error(
        message: widget.backlog.failure ?? 'The backlog could not be read.',
        retry: retry,
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.unavailable => StateMessage.unavailable(
        host: widget.backlog.projectRoot,
        lastSeen: relativeAge(widget.readAt ?? _now, _now),
        action: retry,
      ),
      StateKind.stale => StateMessage.stale(
        age: relativeAge(widget.readAt ?? _now, _now),
      ),
      StateKind.planned => StateMessage.planned(
        name: 'The backlog',
        note: 'Not built yet',
      ),
    };
  }
}

/// One entry's sheet, ready for `Sheet.show`, as the tab opens it: what the
/// entry says, its priority picker and the things a person does with it.
Sheet backlogEntrySheet(
  BuildContext context,
  BacklogModel model,
  String entryID, {
  DateTime? now,
  void Function(DraftVersion draft)? onOpenDraft,
  void Function(String itemID)? onOpenItem,
}) => Sheet(
  title: 'Backlog entry',
  actions: [Btn('Close', onTap: () => Navigator.of(context).maybePop())],
  child: _EntrySheet(
    model: model,
    entryID: entryID,
    now: now,
    onOpenDraft: onOpenDraft,
    onOpenItem: onOpenItem,
  ),
);

/// One entry's sheet: what it says, and the things a person does with it.
///
/// Every write names the version the entry was read at, so an edit decided
/// against an entry that moved is refused rather than overwriting work the
/// person has not seen; the model reads the list again and keeps the words
/// typed here, which is what the line above Save says (spec §6.2).
class _EntrySheet extends StatefulWidget {
  const _EntrySheet({
    required this.model,
    required this.entryID,
    this.now,
    this.onOpenDraft,
    this.onOpenItem,
  });

  final BacklogModel model;
  final String entryID;
  final DateTime? now;

  /// Opens the working draft a start created, as the composer's Drafts menu
  /// does.
  final void Function(DraftVersion draft)? onOpenDraft;

  /// Opens the work item an entry's item link names, when the tab can.
  final void Function(String itemID)? onOpenItem;

  @override
  State<_EntrySheet> createState() => _EntrySheetState();
}

class _EntrySheetState extends State<_EntrySheet> {
  late final TextEditingController _notes;
  late final TextEditingController _tags;

  /// Where the last action went, in one line.
  String? _note;

  /// What the last action was refused with, in the bridge's words.
  String? _failure;

  /// Whether a write is in flight.
  bool _busy = false;

  /// Whether the delete is waiting to be confirmed.
  bool _confirming = false;

  @override
  void initState() {
    super.initState();
    final entry = widget.model.entryOf(widget.entryID);
    _notes = TextEditingController(text: entry?.notes ?? '');
    final tags = entry?.tags;
    _tags = TextEditingController(text: tags == null ? '' : tags.join(', '));
    widget.model.addListener(_changed);
  }

  @override
  void dispose() {
    widget.model.removeListener(_changed);
    _notes.dispose();
    _tags.dispose();
    super.dispose();
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  /// The tags the field holds: trimmed, in the order they were typed.
  List<String> get _tagValues => [
    for (final tag in _tags.text.split(','))
      if (tag.trim().isNotEmpty) tag.trim(),
  ];

  DateTime get _now => widget.now ?? DateTime.now();

  /// Whether the sheet holds an edit the entry does not.
  bool get _dirty {
    final entry = widget.model.entryOf(widget.entryID);
    if (entry == null) return false;
    final tags = entry.tags;
    final stored = tags == null || tags.isEmpty ? '' : tags.join(',');
    return _notes.text != (entry.notes ?? '') || _tagValues.join(',') != stored;
  }

  /// Sends the notes and tags over the version the entry was read at.
  Future<void> _save() async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _failure = null;
      _note = null;
    });
    final saved = await widget.model.edit(
      widget.entryID,
      notes: _notes.text,
      tags: _tagValues,
    );
    if (!mounted) return;
    setState(() {
      _busy = false;
      if (saved != null) {
        _note = 'Saved.';
        return;
      }
      if (widget.model.kept != null) {
        // A stale edit: the list was read again and these words are kept, so
        // saving again writes over what won.
        _note =
            'This entry changed elsewhere. Your words are kept: save again '
            'to keep them.';
        return;
      }
      _failure = widget.model.failure ?? 'The edit was not saved.';
    });
  }

  /// Sets the entry's priority over the version it was read at.
  Future<void> _setPriority(FactoryPriority priority) async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _failure = null;
      _note = null;
    });
    final saved = await widget.model.setPriority(widget.entryID, priority);
    if (!mounted) return;
    setState(() {
      _busy = false;
      if (saved != null) {
        _note = 'Saved.';
        return;
      }
      _failure = widget.model.failure ?? 'The priority was not saved.';
    });
  }

  /// Drops or reopens the entry.
  Future<void> _setState(String state, String note) async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _failure = null;
      _note = null;
    });
    if (state == 'dropped') {
      await widget.model.drop(widget.entryID);
    } else {
      await widget.model.reopen(widget.entryID);
    }
    if (!mounted) return;
    setState(() {
      _busy = false;
      final failure = widget.model.failure;
      if (failure != null) {
        _failure = failure;
      } else {
        _note = note;
      }
    });
  }

  /// Deletes the entry, after the confirmation this sheet drew.
  Future<void> _delete() async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _failure = null;
    });
    await widget.model.delete(widget.entryID);
    if (!mounted) return;
    final failure = widget.model.failure;
    if (failure != null) {
      setState(() {
        _busy = false;
        _confirming = false;
        _failure = failure;
      });
      return;
    }
    Navigator.of(context).maybePop();
  }

  /// Starts the entry: the bridge creates the working draft it becomes, and
  /// the draft's review opens where the composer's Drafts menu would open it.
  Future<void> _start() async {
    if (_busy) return;
    setState(() {
      _busy = true;
      _failure = null;
      _note = null;
    });
    final started = await widget.model.start(widget.entryID);
    if (!mounted) return;
    if (started == null) {
      setState(() {
        _busy = false;
        _failure = widget.model.failure ?? 'The entry was not started.';
      });
      return;
    }
    final open = widget.onOpenDraft;
    final draft = DraftVersion.of(started.draft);
    if (open == null) {
      setState(() {
        _busy = false;
        _note = 'Started: it is working draft ${started.draft.id}.';
      });
      return;
    }
    Navigator.of(context).maybePop();
    open(draft);
  }

  /// Opens the item an entry's link names. The sheet holds the entry and the
  /// item opens in the screen beneath it, so the sheet closes first, exactly as
  /// a start does before it opens the draft it made (§8).
  void _openItem(String itemRef) {
    final open = widget.onOpenItem;
    if (open == null) return;
    Navigator.of(context).maybePop();
    open(itemRef);
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final entry = widget.model.entryOf(widget.entryID);
    if (entry == null) {
      return Text(
        'This entry is no longer in the backlog.',
        style: e.body.tint(e.muted),
      );
    }
    final links = entry.links;
    String? itemRef;
    for (final link in links ?? const []) {
      if (link.kind == 'item') itemRef = link.ref;
    }
    final open = entry.state == 'open';
    final editable = !_busy && entry.state != 'dropped';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(entry.title, style: e.strong),
        const SizedBox(height: Space.s4),
        Text(
          [
            BacklogTab.stateWord(entry.state),
            BacklogTab.sourceWords(entry.source.kind, entry.source.clientID),
            'added ${relativeAge(_addedAt(entry.createdAt), _now)} ago',
          ].join(' · '),
          style: e.small.tint(e.muted),
        ),
        if (links != null && links.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Links', count: links.length),
          const SizedBox(height: Space.s8),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              for (final link in links)
                Pill(link.title ?? '${link.kind} ${link.ref}'),
            ],
          ),
        ],
        const SizedBox(height: Space.s16),
        Text('Priority', style: e.bodyStrong),
        const SizedBox(height: Space.s6),
        PriorityPickerMenu(
          info: BacklogTab.priorityInfo(entry.priority),
          onSelect: _busy
              ? null
              : (priority) => unawaited(_setPriority(priority)),
        ),
        const SizedBox(height: Space.s16),
        Field.multiline(
          label: 'Notes',
          hint: 'Markdown: what this work is',
          controller: _notes,
          enabled: editable,
        ),
        const SizedBox(height: Space.s12),
        Field(
          label: 'Tags',
          hint: 'docs, intake',
          controller: _tags,
          enabled: editable,
        ),
        if (_dirty) ...[
          const SizedBox(height: Space.s12),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              _busy ? 'Saving…' : 'Save',
              onTap: _busy ? null : () => unawaited(_save()),
            ),
          ),
        ],
        if (_note != null) ...[
          const SizedBox(height: Space.s12),
          Text(_note!, style: e.small.tint(e.muted)),
        ],
        if (_failure != null) ...[
          const SizedBox(height: Space.s12),
          Text(_failure!, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s20),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            if (itemRef != null && widget.onOpenItem != null)
              Btn('Open the item', onTap: () => _openItem(itemRef!)),
            if (open)
              Btn(
                'Start it',
                icon: Glyphs.play,
                onTap: _busy ? null : () => unawaited(_start()),
              ),
            if (entry.state == 'dropped')
              Btn(
                'Reopen it',
                onTap: _busy
                    ? null
                    : () => unawaited(_setState('open', 'Reopened.')),
              )
            else if (entry.state != 'started')
              Btn(
                'Drop it',
                onTap: _busy
                    ? null
                    : () => unawaited(
                        _setState('dropped', 'Dropped: it is under Finished.'),
                      ),
              ),
          ],
        ),
        if (entry.state != 'started') ...[
          const SizedBox(height: Space.s20),
          if (_confirming)
            ConfirmAction(
              question: 'Delete "${entry.title}"?',
              loss:
                  'The entry is deleted. Work it already started keeps '
                  'running.',
              confirmLabel: 'Delete it',
              onConfirm: () => unawaited(_delete()),
              onCancel: () => setState(() => _confirming = false),
            )
          else
            Align(
              alignment: Alignment.centerLeft,
              child: Btn(
                'Delete this entry',
                onTap: _busy ? null : () => setState(() => _confirming = true),
              ),
            ),
        ],
      ],
    );
  }

  /// When an entry was added, for the sheet's one line. A time this build
  /// cannot read is the moment the sheet opened rather than an epoch.
  DateTime _addedAt(String createdAt) => DateTime.tryParse(createdAt) ?? _now;
}
