import '../../model/audit_log_model.dart';
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../kit/kit.dart';
import '../sections/section_page.dart';

/// Settings' Audit section (who-did-what D5): what changed on this host, newest
/// first, filtered by person, surface, project and item.
///
/// It is the settings list every other section is (design-system.md §5): one
/// `SectionPage` of rows, so loading, empty, stale, error and unavailable are
/// the kit's `StateMessage` and there is no second list to keep in step. A row
/// is a record worded for a person; its detail is the record's own facts and
/// the one action that opens what it names.
///
/// The log is read-only: it is append-only, and the only removal is the
/// daemon's retention sweep.
class AuditSection extends StatelessWidget {
  const AuditSection({
    super.key,
    required this.model,
    this.state,
    this.onOpenItem,
    this.onOpenSession,
    this.onOpenProject,
  });

  final AuditLogModel model;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  /// Opens a work item the record names, when this build can open one.
  final void Function(String id)? onOpenItem;

  /// Opens a session the record names, when this build can open one.
  final void Function(String id)? onOpenSession;

  /// Opens a project the record names, when this build can open one.
  final void Function(String project)? onOpenProject;

  @override
  Widget build(BuildContext context) {
    // The whole section listens, rather than only its rows: the filter menus
    // and the empty message both read what the last read answered, and a host
    // with no log says so in its empty message rather than in its rows.
    return AnimatedBuilder(
      animation: model,
      builder: (context, _) => SectionPage<AuditRow>(
        title: 'Audit',
        subtitle: 'What changed on this host, newest first',
        model: model,
        state: state,
        readOnly: true,
        emptyMessage: model.noLog
            ? 'This host keeps no audit log yet.'
            : 'Nothing has changed on this host yet.',
        header: [_AuditFilters(model: model)],
        footer: [_More(model: model)],
        row: (row, onTap) => RowItem(
          // The sentence a person reads, with the route behind it so a row
          // names itself exactly as well as it reads at a glance.
          name: '${row.who} ${row.what}',
          description: _rowDescription(row),
          value: row.age,
          // The exact time behind the relative age (design-system.md §8, T6).
          valueTip: exactTimeLabel(row.at),
          onTap: onTap,
        ),
        detail: (context, row) => _RecordDetail(
          row: row,
          onOpenItem: onOpenItem,
          onOpenSession: onOpenSession,
          onOpenProject: onOpenProject,
        ),
      ),
    );
  }
}

/// A row's one line under its name: where it came from, whether it was refused
/// and why, and — for a settings write — a short form of what changed (D2).
/// The route stays in the row's detail.
String _rowDescription(AuditRow row) {
  final parts = <String>[
    auditOriginWords(row.surface),
    if (row.refused) row.reason.isEmpty ? 'Refused' : 'Refused: ${row.reason}',
    auditChangesShort(row.changes),
  ];
  return parts.where((part) => part.isNotEmpty).join(' · ');
}

/// The four filters, as the kit's popover menus. Every one offers the choice
/// in force first, so a filter is cleared where it was set.
///
/// The persons on offer come from the records themselves (the model's
/// [AuditLogModel.people]): no account list exists to take them from.
class _AuditFilters extends StatelessWidget {
  const _AuditFilters({required this.model});

  final AuditLogModel model;

  @override
  Widget build(BuildContext context) {
    final people = model.people;
    final projects = model.projects;
    final items = model.itemsNamed;
    return Wrap(
      spacing: Space.s8,
      runSpacing: Space.s8,
      children: [
        Menu(
          choices: [
            MenuChoice(
              'Anyone',
              'Every person the log names',
              onSelect: () => model.filterPerson(''),
            ),
            for (final person in people)
              MenuChoice(
                person.label,
                'Only what ${person.label} did',
                onSelect: () => model.filterPerson(person.value),
              ),
          ],
          anchor: (context, toggle) => Btn(
            model.person.isEmpty
                ? 'Person: anyone'
                : 'Person: ${_personLabel(model)}',
            onTap: toggle,
          ),
        ),
        Menu(
          choices: [
            MenuChoice(
              'Every surface',
              'Requests from the socket, the web listener and MCP',
              onSelect: () => model.filterSurface(''),
            ),
            for (final (value, label) in auditSurfaces)
              MenuChoice(
                label,
                'Only requests that arrived over $label',
                onSelect: () => model.filterSurface(value),
              ),
          ],
          anchor: (context, toggle) => Btn(
            model.surface.isEmpty
                ? 'Surface: every one'
                : 'Surface: ${auditSurfaceWord(model.surface)}',
            onTap: toggle,
          ),
        ),
        Menu(
          choices: [
            MenuChoice(
              'Every project',
              'Every project the log names',
              onSelect: () => model.filterProject(''),
            ),
            for (final (root, label) in projects)
              MenuChoice(
                label,
                'Only changes in $root',
                onSelect: () => model.filterProject(root),
              ),
          ],
          anchor: (context, toggle) => Btn(
            model.project.isEmpty
                ? 'Project: every one'
                : 'Project: ${_projectLabel(model)}',
            onTap: toggle,
          ),
        ),
        Menu(
          choices: [
            MenuChoice(
              'Every item',
              'Every work item the log names',
              onSelect: () => model.filterItem(''),
            ),
            for (final (id, label) in items)
              MenuChoice(
                label,
                'Only changes to $id',
                onSelect: () => model.filterItem(id),
              ),
          ],
          anchor: (context, toggle) => Btn(
            model.item.isEmpty
                ? 'Item: every one'
                : 'Item: ${_itemLabel(model)}',
            onTap: toggle,
          ),
        ),
        if (model.filtered) Btn('Clear the filters', onTap: model.clearFilters),
      ],
    );
  }

  /// The person in force, by the words their menu listed them under.
  static String _personLabel(AuditLogModel model) {
    for (final person in model.people) {
      if (person.value == model.person) return person.label;
    }
    return model.person;
  }

  /// The project in force, by the name its menu listed it under.
  static String _projectLabel(AuditLogModel model) {
    for (final (root, label) in model.projects) {
      if (root == model.project) return label;
    }
    return model.project;
  }

  /// The item in force, by the name its menu listed it under.
  static String _itemLabel(AuditLogModel model) {
    for (final (id, label) in model.itemsNamed) {
      if (id == model.item) return label;
    }
    return model.item;
  }
}

/// The next page, and how reading it went: the log is paged because a person
/// reads it by scrolling, so the walk continues where it stopped rather than
/// reading the whole file at once.
class _More extends StatelessWidget {
  const _More({required this.model});

  final AuditLogModel model;

  @override
  Widget build(BuildContext context) {
    final failure = model.moreError;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (failure != null) ...[
          Notice(text: failure),
          const SizedBox(height: Space.s12),
        ],
        if (model.hasMore)
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              model.loadingMore
                  ? 'Reading older records…'
                  : 'Read older records',
              onTap: model.loadingMore ? null : model.loadMore,
            ),
          ),
      ],
    );
  }
}

/// One record's own facts, and the one action that opens the thing it names.
class _RecordDetail extends StatelessWidget {
  const _RecordDetail({
    required this.row,
    this.onOpenItem,
    this.onOpenSession,
    this.onOpenProject,
  });

  final AuditRow row;
  final void Function(String id)? onOpenItem;
  final void Function(String id)? onOpenSession;
  final void Function(String project)? onOpenProject;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final open = _open();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Box(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              _Fact('Who', row.who),
              _Fact('What', row.what),
              _Fact('When', row.age, tip: exactTimeLabel(row.at)),
              _Fact('Where', auditSurfaceWord(row.surface)),
              _Fact('Route', row.detail, mono: true),
              if (row.refused && row.reason.isNotEmpty)
                _Fact('Why it was refused', row.reason),
            ],
          ),
        ),
        if (row.changes.isNotEmpty) ...[
          const SizedBox(height: Space.s12),
          Box(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Label('What changed'),
                const SizedBox(height: Space.s8),
                for (var i = 0; i < row.changes.length; i++) ...[
                  if (i > 0) const SizedBox(height: Space.s6),
                  Text(row.changes[i].line, style: e.mono),
                ],
              ],
            ),
          ),
        ],
        if (open != null) ...[
          const SizedBox(height: Space.s16),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn.primary(open.$1, onTap: open.$2),
          ),
        ],
        const SizedBox(height: Space.s12),
        Text(
          'The audit log records what changed, never what was said: a prompt, '
          'an answer or a secret stays where it already lives.',
          style: e.small.tint(e.muted),
        ),
      ],
    );
  }

  /// The record's one action: what it names, when this build can open one.
  (String, VoidCallback)? _open() {
    switch (row.subject) {
      case AuditSubject.item:
        final open = onOpenItem;
        if (open == null) return null;
        return ('Open the work item', () => open(row.subjectId));
      case AuditSubject.session:
        final open = onOpenSession;
        if (open == null) return null;
        return ('Open the agent', () => open(row.subjectId));
      case AuditSubject.project:
        final open = onOpenProject;
        if (open == null) return null;
        return ('Open the project', () => open(row.subjectId));
      case AuditSubject.agent:
      case AuditSubject.host:
      case AuditSubject.none:
        return null;
    }
  }
}

/// One term and what it says, as a record's facts are read.
class _Fact extends StatelessWidget {
  const _Fact(this.term, this.meaning, {this.mono = false, this.tip});

  final String term;
  final String meaning;
  final bool mono;

  /// What the meaning says beyond its words, such as the exact time behind a
  /// relative age (§8, T6).
  final String? tip;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final meaningText = Text(meaning, style: mono ? e.mono : e.body);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(term, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s2),
          if (tip case final tip?)
            Tip(message: tip, child: meaningText)
          else
            meaningText,
        ],
      ),
    );
  }
}
