import 'dart:async';

import '../../model/fleet_store.dart' show describeFailure;
import '../../model/library_model.dart';
import '../../model/nav_model.dart' show projectName;
import '../../model/preferences_model.dart';
import '../../model/suggestions_model.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';
import '../automations/confirm_action.dart';
import 'library_place.dart' show LibraryTabs;
import 'preferences_section.dart';
import 'suggestions_section.dart';

/// The Memory tab of Library (F7 decision 5): the project's memories with
/// their scope, provenance and confidence, and the suggestions to promote one
/// to a wider scope.
///
/// A promotion is an action the person approves, never something this section
/// does on its own.
class MemoryTab extends StatefulWidget {
  const MemoryTab({
    super.key,
    required this.model,
    this.tabs,
    this.state,
    this.projects = const [],
    this.project = '',
    this.modelFor,
    this.suggestions,
    this.suggestionsFor,
    this.preferences,
    this.preferencesFor,
  });

  final MemoryModel model;
  final LibraryTabs? tabs;
  final StateKind? state;

  /// The suggestions to review for the project the tab shows. Null leaves
  /// the Suggestions section out.
  final SuggestionsModel? suggestions;

  /// The suggestions model for another project on the same host, or null to
  /// keep the one the tab was given. It follows [modelFor].
  final SuggestionsModel? Function(String project)? suggestionsFor;

  /// The personal preferences to review for the project the tab shows. Null
  /// leaves the Preferences section out.
  final PreferencesModel? preferences;

  /// The preferences model for another project on the same host, or null to
  /// keep the one the tab was given. It follows [modelFor].
  final PreferencesModel? Function(String project)? preferencesFor;

  /// The projects the host lists, in its order: what the tab's project menu
  /// offers. A host that lists none leaves the menu out.
  final List<String> projects;

  /// The project whose memory is shown. The tab names it, because memory is
  /// kept per project and a list that did not say which would read as the
  /// host's (access finding 6).
  final String project;

  /// The model for another project on the same host, or null when that
  /// project has one nothing can be read from yet. A null builder leaves the
  /// tab showing the model it was given.
  final MemoryModel? Function(String project)? modelFor;

  @override
  State<MemoryTab> createState() => _MemoryTabState();
}

class _MemoryTabState extends State<MemoryTab> {
  /// The project the tab is showing: the one it opened on, or one a person
  /// chose from its menu.
  late String _project = widget.project;

  /// The model for [_project]. It is the one the tab was built with until a
  /// person chooses another, so the first read is not made twice.
  late MemoryModel _model = widget.model;

  /// The suggestions model for [_project], built beside the memory model.
  late SuggestionsModel? _suggestions = widget.suggestions;

  /// The personal preferences model for [_project], built beside the memory
  /// model.
  late PreferencesModel? _preferences = widget.preferences;

  /// The suggestion whose promotion is being confirmed.
  MemorySuggestion? _promoting;
  String? _error;
  var _busy = false;

  @override
  void initState() {
    super.initState();
    final suggestions = _suggestions;
    if (suggestions != null && !suggestions.loaded && !suggestions.loading) {
      unawaited(suggestions.load());
    }
    final preferences = _preferences;
    if (preferences != null && !preferences.loaded && !preferences.loading) {
      unawaited(preferences.load());
    }
  }

  /// Rebuilds the preferences model for [project], as [_followSuggestions]
  /// rebuilds the suggestions model.
  void _followPreferences(String project) {
    final next = widget.preferencesFor?.call(project) ?? widget.preferences;
    _preferences = next;
    if (next != null && !next.loaded && !next.loading) {
      unawaited(next.load());
    }
  }

  /// Rebuilds the suggestions model for [project], as [_chooseProject]
  /// rebuilds the memory model. The previous scope's visible content and
  /// decisions are cleared, and the new scope's read is refreshed.
  void _followSuggestions(String project) {
    final next = widget.suggestionsFor?.call(project) ?? widget.suggestions;
    if (_suggestions != null && _suggestions != next) {
      _suggestions!.invalidate(clearDecisions: true);
    }
    _suggestions = next;
    if (next != null && !next.loading) {
      unawaited(next.load());
    }
  }

  @override
  void didUpdateWidget(MemoryTab oldWidget) {
    super.didUpdateWidget(oldWidget);
    // The place can be rebuilt for another project, or with another model for
    // it: the host answers its projects list after the page opened, and the
    // one last opened changes as the sidebar is used. The tab follows the
    // widget it was given then, rather than reading, and naming, the project
    // it was first given.
    if (widget.project != oldWidget.project) {
      _project = widget.project;
      _model = widget.model;
      _followSuggestions(_project);
      _followPreferences(_project);
      _promoting = null;
      _error = null;
      _busy = false;
    } else if (widget.model != oldWidget.model && _project == widget.project) {
      _model = widget.model;
      _followSuggestions(_project);
      _followPreferences(_project);
      _promoting = null;
      _error = null;
      _busy = false;
    } else if (widget.preferences != oldWidget.preferences &&
        _project == widget.project) {
      _followPreferences(_project);
    }
    // Returning to the live state (a reconnect) refreshes the suggestions.
    if (oldWidget.state != null && widget.state == null) {
      final suggestions = _suggestions;
      if (suggestions != null && !suggestions.loading) {
        unawaited(suggestions.load());
      }
    }
  }

  Future<void> _promote(MemorySuggestion suggestion) async {
    // A promotion in flight belongs to the model it started on: once the tab
    // shows another project, its answer is dropped rather than written into
    // the new project's header.
    final model = _model;
    setState(() {
      _busy = true;
      _error = null;
    });
    try {
      await model.promote(suggestion);
    } catch (error) {
      if (!mounted || _model != model) return;
      setState(() {
        _busy = false;
        _error = describeFailure(error);
      });
      return;
    }
    if (!mounted || _model != model) return;
    setState(() {
      _busy = false;
      _promoting = null;
    });
  }

  @override
  Widget build(BuildContext context) {
    return SectionPage<MemoryEntry>(
      title: 'Memory',
      subtitle: 'What this project has learned, and how sure it is',
      model: _model,
      tabs: widget.tabs?.items,
      tabIndex: widget.tabs?.index ?? 0,
      onTab: widget.tabs?.onChanged,
      state: widget.state,
      readOnly: true,
      header: _header(context),
      footer: [
        if (_suggestions != null) ...[
          const SizedBox(height: Space.s32),
          SuggestionsSection(model: _suggestions!, state: widget.state),
        ],
        if (_preferences != null) ...[
          const SizedBox(height: Space.s32),
          PreferencesSection(
            model: _preferences!,
            state: widget.state,
            suggestions: _suggestions,
          ),
        ],
      ],
      emptyMessage:
          'What an agent learns in this project is listed here, with where it '
          'learned it.',
      row: (entry, onTap) => RowItem(
        name: entry.content,
        description: _provenance(entry),
        value: entry.confidence,
        onTap: onTap,
      ),
      detail: (context, entry) => _MemoryDetail(model: _model, entry: entry),
    );
  }

  /// The project the list belongs to, then the suggestions to promote, then
  /// the confirmation of the one being promoted.
  ///
  /// The project row is always here: memory is kept per project, so a list
  /// that did not name its own would read as the host's.
  List<Widget> _header(BuildContext context) {
    final e = Ember.of(context);
    final suggestions = _model.suggestions;
    final project = _projectRow(context);
    if (suggestions.isEmpty) return [?project];
    final promoting = _promoting;
    return [
      if (project != null) ...[project, const SizedBox(height: Space.s16)],
      Label('Suggested promotions', count: suggestions.length),
      const SizedBox(height: Space.s8),
      Rows([
        for (final suggestion in suggestions)
          RowItem(
            name: _content(context, suggestion),
            description:
                'Also held in ${suggestion.matchProjectRoot} · promote it to '
                '${suggestion.suggestedScope}',
            value: 'Promote',
            onTap: _busy
                ? null
                : () => setState(() {
                    _promoting = suggestion;
                    _error = null;
                  }),
          ),
      ]),
      if (promoting != null) ...[
        const SizedBox(height: Space.s12),
        ConfirmAction(
          question: 'Promote this memory to ${promoting.suggestedScope}?',
          loss:
              'Every project that reads the wider scope sees it. The memory '
              'itself does not change.',
          confirmLabel: 'Promote it',
          onConfirm: () => _promote(promoting),
          onCancel: () => setState(() => _promoting = null),
        ),
      ],
      if (_error != null) ...[
        const SizedBox(height: Space.s12),
        Text(_error!, style: e.small.tint(e.err)),
      ],
    ];
  }

  /// The project the list is for: a row that names it, and a menu of the
  /// host's other projects when there is more than one to choose.
  Widget? _projectRow(BuildContext context) {
    if (widget.project.isEmpty) return null;
    final chooseable = widget.modelFor != null && widget.projects.length > 1;
    return Rows([
      RowItem(
        name: 'Project',
        description: chooseable
            ? 'Memory is kept per project; this is the one shown'
            : 'Memory is kept per project',
        value: projectName(_project),
        onTap: chooseable ? () => _chooseProject(context) : null,
      ),
    ]);
  }

  /// Offers the host's projects, and shows the memory of the one chosen.
  Future<void> _chooseProject(BuildContext context) async {
    final build = widget.modelFor;
    if (build == null) return;
    final chosen = await Sheet.show<String>(
      context,
      Sheet(
        title: 'Project',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: Rows([
          for (final root in widget.projects)
            RowItem(
              name: projectName(root),
              description: root,
              value: root == _project ? 'Showing' : null,
              onTap: () => Navigator.maybePop(context, root),
            ),
        ]),
      ),
    );
    if (chosen == null || chosen == _project || !mounted) return;
    final model = build(chosen);
    if (model == null) return;
    setState(() {
      _project = chosen;
      _model = model;
      _followSuggestions(chosen);
      _followPreferences(chosen);
      _promoting = null;
      _error = null;
      _busy = false;
    });
  }

  /// The suggested memory's text, when the list holds it.
  String _content(BuildContext context, MemorySuggestion suggestion) {
    for (final entry in _model.items) {
      if (entry.id == suggestion.memoryID) return entry.content;
    }
    return 'Memory ${suggestion.memoryID}';
  }

  /// Where a memory came from: the agent and step that learned it, and the
  /// project it was learned in.
  static String _provenance(MemoryEntry entry) {
    final parts = <String>[
      if (entry.scope != null && entry.scope!.isNotEmpty) entry.scope!,
      if (entry.learnedAgent != null && entry.learnedAgent!.isNotEmpty)
        'learned by ${entry.learnedAgent}',
      if (entry.learnedStep != null && entry.learnedStep! > 0)
        'at step ${entry.learnedStep}',
      if (entry.learnedProjectRoot != null &&
          entry.learnedProjectRoot!.isNotEmpty)
        entry.learnedProjectRoot!,
    ];
    return parts.isEmpty ? entry.kind : parts.join(' · ');
  }
}

/// One memory's detail: what it says, where it came from, and the two things
/// a person does with it — say whether it still holds, or delete it.
class _MemoryDetail extends StatefulWidget {
  const _MemoryDetail({required this.model, required this.entry});

  final MemoryModel model;
  final MemoryEntry entry;

  @override
  State<_MemoryDetail> createState() => _MemoryDetailState();
}

class _MemoryDetailState extends State<_MemoryDetail> {
  var _confirming = false;
  var _busy = false;
  String? _note;
  String? _error;

  Future<void> _setConfidence(String confidence) async {
    setState(() {
      _busy = true;
      _note = null;
      _error = null;
    });
    try {
      await widget.model.setConfidence(widget.entry, confidence);
      if (!mounted) return;
      setState(() {
        _busy = false;
        _note = confidence == 'stale'
            ? 'Marked stale: agents stop relying on it.'
            : 'Confirmed: it still holds.';
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _busy = false;
        _error = describeFailure(error);
      });
    }
  }

  Future<void> _delete() async {
    setState(() => _error = null);
    try {
      await widget.model.delete(widget.entry);
    } catch (error) {
      if (!mounted) return;
      setState(() => _error = describeFailure(error));
      return;
    }
    if (!mounted) return;
    Navigator.of(context).maybePop();
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final entry = widget.entry;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _Fact(label: 'It says', value: entry.content),
        _Fact(label: 'Kind', value: entry.kind),
        _Fact(
          label: 'Scope',
          value: (entry.scope ?? '').isEmpty ? 'Not recorded' : entry.scope!,
        ),
        _Fact(label: 'Learned', value: _MemoryTabState._provenance(entry)),
        _Fact(label: 'Confidence', value: entry.confidence),
        if (_note != null) ...[
          const SizedBox(height: Space.s12),
          Text(_note!, style: e.small.tint(e.muted)),
        ],
        if (_error != null) ...[
          const SizedBox(height: Space.s12),
          Text(_error!, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s20),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              'Confirm it',
              onTap: _busy ? null : () => _setConfidence('confirmed'),
            ),
            Btn(
              'Mark it stale',
              onTap: _busy ? null : () => _setConfidence('stale'),
            ),
          ],
        ),
        const SizedBox(height: Space.s20),
        if (_confirming)
          ConfirmAction(
            question: 'Delete this memory?',
            loss: 'Agents stop relying on it, and it is not recovered.',
            confirmLabel: 'Delete it',
            onConfirm: _delete,
            onCancel: () => setState(() => _confirming = false),
          )
        else
          Align(
            alignment: Alignment.centerLeft,
            child: Btn(
              'Delete this memory',
              onTap: () => setState(() => _confirming = true),
            ),
          ),
      ],
    );
  }
}

/// One labelled fact of a read-only detail.
class _Fact extends StatelessWidget {
  const _Fact({required this.label, required this.value});

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s8),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(label, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s2),
          Text(value, style: e.body),
        ],
      ),
    );
  }
}
