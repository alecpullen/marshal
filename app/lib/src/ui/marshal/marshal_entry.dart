import 'dart:async';

import '../../model/age.dart';
import '../../model/marshal_model.dart';
import '../../model/place.dart';
import '../kit/kit.dart';

/// One starter prompt on Marshal's entry: its name, what choosing it prepares,
/// and the editable text it puts in the composer.
///
/// A starter sends nothing: it opens a draft with the text prefilled, and the
/// person decides whether to change it or send it. Nothing is dispatched by
/// choosing one.
@immutable
class MarshalStarter {
  const MarshalStarter({
    required this.name,
    required this.description,
    required this.prompt,
  });

  final String name;
  final String description;

  /// The editable text the composer starts with. It is text only, never a send.
  final String prompt;
}

/// The three starters the approved supervisor design names: a briefing, a
/// proposal and a blocker.
const marshalStarters = <MarshalStarter>[
  MarshalStarter(
    name: 'Briefing',
    description: 'What needs you, what is running, and what is blocked',
    prompt:
        'Brief me on this host: what needs me, what is running, what is '
        'blocked, and which work is affected.',
  ),
  MarshalStarter(
    name: 'Proposal',
    description: 'A plan to review before anything is recorded',
    prompt:
        'Propose what we should do next and keep it as a proposal until I '
        'record it. Do not create or change any work.',
  ),
  MarshalStarter(
    name: 'Blocker',
    description: 'What is holding up the queue, and why',
    prompt:
        'What is holding up the queue on this host, why is it blocked, and '
        'which work is affected?',
  ),
];

/// The scope control shared by the entry, a draft and a task's header
/// disclosure.
///
/// A draft (and the entry, which is the draft New opens) toggles the projects
/// it will include: each target is retained by its owner and its project, so two
/// daemons with one project id remain two choices. A task shows the scope the
/// daemon recorded and never edits it: changing it is the explicit [onNewDraft]
/// choice, which opens a new conversation carrying the retained targets.
class MarshalScopeView extends StatefulWidget {
  const MarshalScopeView({
    super.key,
    required this.model,
    required this.host,
    this.draft,
    this.onNewDraft,
  });

  final MarshalModel model;

  /// The host serving the read: the one an entry with no host of its own
  /// belongs to.
  final String host;

  /// Whether the picker edits a draft's targets. Null reads the destination:
  /// a draft or the entry when no task is open, and a task's recorded scope
  /// otherwise.
  final bool? draft;

  /// Opens a new draft for changing a task's recorded scope. Null leaves the
  /// explicit choice out.
  final VoidCallback? onNewDraft;

  @override
  State<MarshalScopeView> createState() => _MarshalScopeViewState();
}

class _MarshalScopeViewState extends State<MarshalScopeView> {
  bool get _draft =>
      widget.draft ??
      (widget.model.draftId != null || widget.model.task == null);

  @override
  void initState() {
    super.initState();
    _maybeRead();
  }

  @override
  void didUpdateWidget(MarshalScopeView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.model != widget.model) _maybeRead();
  }

  /// The picker's catalogue is read when it is first drawn: a task already
  /// recorded its scope on the daemon, so only a draft (or the entry that New
  /// opens) has anything to list.
  void _maybeRead() {
    final model = widget.model;
    if (_draft &&
        model.offersTargets &&
        model.availableTargets.isEmpty &&
        !model.readingTargets) {
      unawaited(model.readTargets());
    }
  }

  @override
  Widget build(BuildContext context) {
    return AnimatedBuilder(
      animation: widget.model,
      builder: (context, _) {
        final e = Ember.of(context);
        final model = widget.model;
        final draft = _draft;
        final task = model.task;
        final targets = draft
            ? model.availableTargets
            : (task?.scope ?? const <MarshalTarget>[]);
        final chosen = model.chosenTargets;
        return Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Label(
              draft ? 'Projects in this task' : 'Projects this task reaches',
            ),
            const SizedBox(height: Space.s4),
            if (draft && model.readingTargets)
              Text(
                'Reading the fleet’s projects…',
                style: e.small.tint(e.muted),
              )
            else if (draft && model.targetsFailure != null)
              Text(
                'The fleet’s projects could not be read: this task will stay '
                'on ${widget.host}. ${model.targetsFailure}',
                style: e.small.tint(e.muted),
              )
            else if (targets.isEmpty)
              Text(
                draft
                    ? 'No project is offered to name here: this task starts '
                          'on ${widget.host} and reaches its own projects.'
                    : 'This task names no project yet.',
                style: e.small.tint(e.muted),
              )
            else
              Rows([
                for (final target in targets)
                  if (draft)
                    RowItem(
                      name: target.name,
                      description: _ownerLabel(target),
                      value: model.isTargetChosen(target) ? 'Chosen' : 'Add',
                      onTap: () => model.toggleTarget(target),
                    )
                  else
                    RowItem(
                      name: target.name,
                      description: _ownerLabel(target),
                    ),
              ]),
            if (draft && chosen.isNotEmpty)
              Padding(
                padding: const EdgeInsets.only(top: Space.s4),
                child: Text(
                  model.scopeSpansHosts
                      ? 'This task reaches ${chosen.length} projects on more '
                            'than one host. Each host decides about its own '
                            'work.'
                      : 'This task reaches ${chosen.length} '
                            '${chosen.length == 1 ? 'project' : 'projects'}.',
                  style: e.small.tint(e.muted),
                ),
              ),
            if (!draft && widget.onNewDraft != null) ...[
              const SizedBox(height: Space.s8),
              Align(
                alignment: Alignment.centerLeft,
                child: Btn(
                  'New conversation',
                  icon: Glyphs.plus,
                  onTap: widget.onNewDraft,
                ),
              ),
              const SizedBox(height: Space.s4),
              Text(
                'Changing the scope opens a new conversation. This task keeps '
                'the scope the daemon recorded.',
                style: e.small.tint(e.muted),
              ),
            ],
          ],
        );
      },
    );
  }

  /// Which daemon owns one target, in the words a person reads: the serving
  /// host is "this host" rather than a name they did not choose.
  String _ownerLabel(MarshalTarget target) {
    if (target.host.trim().isEmpty || target.host == widget.host) {
      return 'on this host';
    }
    return 'on ${target.host}';
  }
}

/// Marshal's entry: what an empty destination offers before any task exists
/// (D3: "What should we work on?").
///
/// It draws the scope picker, the host's recent conversations and one starter
/// each for a briefing, a proposal and a blocker. Choosing any of them prefills
/// editable text and dispatches nothing: a starter opens a draft whose text is
/// the prompt, and New always reaches a blank draft. Every open is a [Place]
/// this screen hands back; nothing here creates or sends a task.
class MarshalEntryView extends StatefulWidget {
  const MarshalEntryView({
    super.key,
    required this.model,
    required this.host,
    this.now,
    this.onOpen,
    this.onRetry,
    this.empty = false,
  });

  final MarshalModel model;
  final String host;
  final DateTime? now;

  /// Opens a place: a recent conversation, a new draft, the draft a starter
  /// prefilled.
  final void Function(Place place)? onOpen;

  /// Reads the host again, for the one action a state offers.
  final VoidCallback? onRetry;

  /// Whether the destination is in its empty state, so the entry draws the
  /// empty message beside its starters.
  final bool empty;

  @override
  State<MarshalEntryView> createState() => _MarshalEntryViewState();
}

class _MarshalEntryViewState extends State<MarshalEntryView> {
  @override
  void initState() {
    super.initState();
    _maybeRead();
  }

  @override
  void didUpdateWidget(MarshalEntryView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.model != widget.model) _maybeRead();
  }

  void _maybeRead() {
    final model = widget.model;
    if (model.offersTargets &&
        model.availableTargets.isEmpty &&
        !model.readingTargets) {
      unawaited(model.readTargets());
    }
  }

  /// New always reaches a blank draft: a fresh id, no text, and nothing sent.
  void _newConversation() {
    final draft = widget.model.newDraft();
    widget.onOpen?.call(Place.marshalDraft(draft, host: widget.host));
  }

  /// A starter prefills editable text only: it opens a draft that carries the
  /// prompt in its composer, and nothing is dispatched. The person decides
  /// whether to change it or send it.
  void _start(MarshalStarter starter) {
    final draft = widget.model.newDraft();
    widget.model.prefillComposer(text: starter.prompt, draft: draft);
    widget.onOpen?.call(Place.marshalDraft(draft, host: widget.host));
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final now = widget.now ?? DateTime.now();
    final tasks = model.tasks;
    return AnimatedBuilder(
      animation: model,
      builder: (context, _) => PageBody(
        title: 'What should we work on?',
        subtitle:
            'Start a conversation on ${widget.host}, or resume one this host '
            'holds. Nothing is dispatched until you send it.',
        children: [
          if (widget.empty || tasks.isEmpty)
            Padding(
              padding: const EdgeInsets.only(bottom: Space.s16),
              child: StateMessage.empty(
                message:
                    'No Marshal task on ${widget.host} yet. Start one, and '
                    'the asks this host holds show up here once it has.',
                action: StateAction('New task', onTap: _newConversation),
              ),
            ),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn.primary(
              'New conversation',
              icon: Glyphs.plus,
              onTap: _newConversation,
            ),
          ),
          const SizedBox(height: Space.s20),
          MarshalScopeView(model: model, host: widget.host),
          const SizedBox(height: Space.s20),
          const Label('Recent conversations'),
          const SizedBox(height: Space.s8),
          if (tasks.isEmpty)
            Text(
              'No Marshal conversation yet: New starts a blank draft.',
              style: e.small.tint(e.muted),
            )
          else
            Rows([
              for (final task in tasks)
                RowItem(
                  name: task.name,
                  description: task.state == MarshalTaskState.stopped
                      ? 'Stopped'
                      : 'Open',
                  value: relativeAge(task.updatedAt, now),
                  onTap: widget.onOpen == null
                      ? null
                      : () => widget.onOpen!(
                          Place.marshal(host: widget.host, id: task.id),
                        ),
                ),
            ]),
          const SizedBox(height: Space.s20),
          const Label('Starters'),
          const SizedBox(height: Space.s8),
          Rows([
            for (final starter in marshalStarters)
              RowItem(
                name: starter.name,
                description: starter.description,
                onTap: () => _start(starter),
              ),
          ]),
        ],
      ),
    );
  }
}
