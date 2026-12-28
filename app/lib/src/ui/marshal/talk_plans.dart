import 'dart:async';

import '../../model/crew_choices.dart';
import '../../model/thread_press.dart';
import '../factory/crew_rows.dart';
import '../kit/kit.dart';

/// The card that approves a thread's plans (marshal-threads T26 to T29),
/// drawn from [card] exactly as the daemon made it. A press carries that
/// card's fingerprint and no other.
class TalkPlans extends StatefulWidget {
  const TalkPlans({
    super.key,
    required this.press,
    required this.card,
    required this.projectName,
    required this.live,
    this.onKeepTalking,
  });

  final ThreadPress press;
  final ThreadReady card;

  /// What a project is called.
  final String Function(String projectId) projectName;

  /// Whether the host is answering. Nothing is pressed on an old card.
  final bool live;

  /// Puts the keyboard in the message box.
  final VoidCallback? onKeepTalking;

  @override
  State<TalkPlans> createState() => _TalkPlansState();
}

class _TalkPlansState extends State<TalkPlans> {
  /// The plans of a card of several whose pickers are shown.
  final _crewOpen = <String>{};

  /// Whether this card took the place of one the person could see.
  bool _replaced = false;

  @override
  void didUpdateWidget(TalkPlans old) {
    super.didUpdateWidget(old);
    final same =
        old.card.id == widget.card.id &&
        old.card.fingerprint == widget.card.fingerprint;
    if (!same && !widget.press.takeOwnChange()) _replaced = true;
  }

  ThreadReady get _card => widget.card;

  Future<void> _keepTalking() async {
    final card = _card;
    await widget.press.keepTalking(card);
    if (mounted && widget.press.note == null) widget.onKeepTalking?.call();
  }

  static String _many(int n, String one) => n == 1 ? '1 $one' : '$n ${one}s';

  static String _and(List<String> names) => switch (names.length) {
    0 => '',
    1 => names.first,
    2 => '${names.first} and ${names.last}',
    _ => '${names.take(names.length - 1).join(', ')} and ${names.last}',
  };

  /// What a need or a neighbour is called: another plan of this card, or work
  /// the factory already holds.
  String _called(String ref) {
    final key = ref.startsWith('key:') ? ref.substring(4) : null;
    for (final plan in _card.plans) {
      if (key != null ? plan.key == key : plan.itemID == ref) {
        return plan.title;
      }
    }
    return key ?? 'work item $ref';
  }

  /// Which plans there are, in build order, and which wait on which.
  List<String> _order() {
    final plans = _card.plans;
    final several = {for (final plan in plans) plan.projectID}.length > 1;
    String where(ThreadReadyPlan plan) =>
        several ? ' in ${widget.projectName(plan.projectID)}' : '';
    var chain = !several && plans.length > 1;
    for (final (i, plan) in plans.indexed) {
      final needs = plan.needs ?? const [];
      chain =
          chain &&
          (plan.notAlongside ?? const []).isEmpty &&
          (i == 0
              ? needs.isEmpty
              : needs.length == 1 && needs.single == 'key:${plans[i - 1].key}');
    }
    if (chain) {
      final names = [for (final plan in plans) plan.title];
      final last = names.removeLast();
      return [
        '${names.join(', ')}, then $last. Each is one pull request, and they '
            'build in that order.',
      ];
    }
    return [
      for (final (i, plan) in plans.indexed)
        [
          '${i + 1}. ${plan.title}${where(plan)}',
          if ((plan.needs ?? const []).isNotEmpty)
            'after ${_and([for (final n in plan.needs!) _called(n)])}',
          if ((plan.notAlongside ?? const []).isNotEmpty)
            'not alongside '
                '${_and([for (final n in plan.notAlongside!) _called(n)])}',
        ].join(', '),
      plans.length == 1
          ? 'It is one pull request.'
          : 'Each is one pull request.',
    ];
  }

  /// What the factory's own check found.
  List<PlanNote> _found() => [
    for (final plan in _card.plans) ...[
      if ((plan.missing ?? const []).isNotEmpty)
        PlanNote(
          '${plan.title} names what the branch does not have: '
          '${[for (final m in plan.missing!) m.name].join(', ')}',
          warn: true,
        ),
      if (plan.unchecked ?? false)
        PlanNote(
          '${plan.title} could not be checked against the code.',
          warn: true,
        ),
    ],
  ];

  /// What moved since the card was made.
  String _moved() {
    final names = <String>[];
    for (final id in _card.changed ?? const <String>[]) {
      if (id == 'settings') {
        names.add("the project's settings");
      } else if (_card.spec?.id == id) {
        names.add('the spec');
      } else {
        final at = _card.plans.indexWhere((plan) => plan.documentID == id);
        names.add(
          at < 0 ? 'a document' : 'plan ${at + 1} (${_card.plans[at].title})',
        );
      }
    }
    return names.isEmpty ? 'something' : _and(names);
  }

  bool _made(ThreadReadyPlan plan) =>
      (plan.itemID ?? '').isNotEmpty &&
      (_card.press != ThreadReadyPress.threadPressStart ||
          (plan.started ?? false));

  /// Who builds and reviews each plan, as the daemon says, with a way to
  /// change it while the card can still be pressed. A card of several plans
  /// says each in a line, so it does not grow to a page.
  List<Widget> _crews(
    BuildContext context,
    ThreadReady card,
    ThreadPress press,
  ) {
    final e = Ember.of(context);
    final several = card.plans.length > 1;
    Widget rows(ThreadReadyPlan plan, FactoryOverviewCrew crew) => CrewRows(
      key: ValueKey('crew/${card.id}/${plan.key}'),
      crew: crew,
      choices: press.crewChoices,
      onChoose: !widget.live || press.lost
          ? null
          : (command) => press.chooseCrew(widget.card, plan.key, command),
    );
    return [
      for (final plan in card.plans)
        if (plan.crew case final crew?)
          if (!several) ...[
            const SizedBox(height: Space.s12),
            Text('Who does it', style: e.body),
            const SizedBox(height: Space.s6),
            rows(plan, crew),
          ] else ...[
            const SizedBox(height: Space.s12),
            Row(
              children: [
                Expanded(
                  child: Column(
                    crossAxisAlignment: CrossAxisAlignment.start,
                    children: [
                      Text(plan.title, style: e.body),
                      Text(
                        '${crewRoleName(crew.implementer)} builds, '
                        '${crewRoleName(crew.reviewer)} reviews',
                        style: e.small.tint(e.muted),
                      ),
                      if ((crew.problem ?? '').trim().isNotEmpty)
                        Text(
                          'Cannot run now: ${crew.problem}',
                          style: e.small.tint(e.warn),
                        ),
                    ],
                  ),
                ),
                const SizedBox(width: Space.s12),
                Btn(
                  _crewOpen.contains(plan.key) ? 'Done' : 'Who does it',
                  semanticLabel:
                      '${_crewOpen.contains(plan.key) ? 'Done with' : 'Who does'} '
                      '${plan.title}',
                  onTap: () => setState(
                    () => _crewOpen.remove(plan.key) || _crewOpen.add(plan.key),
                  ),
                ),
              ],
            ),
            if (_crewOpen.contains(plan.key)) ...[
              const SizedBox(height: Space.s8),
              rows(plan, crew),
            ],
          ],
    ];
  }

  @override
  Widget build(BuildContext context) {
    final press = widget.press;
    return ListenableBuilder(
      listenable: press,
      builder: (context, _) {
        final card = _card;
        final plans = card.plans;
        final starting = card.press == ThreadReadyPress.threadPressStart;
        final notes = <PlanNote>[];
        final lines = <String>[];
        var actions = <AskAction>[];
        AskAction? quiet;
        var attention = true;
        final String title;
        // A button answers only for the card it was drawn with, and only if
        // nothing was sent since.
        final drawn = press.sends;
        VoidCallback pressing(ThreadReadyPress how) => () {
          if (press.sends != drawn) return;
          unawaited(press.press(card, how));
        };

        switch (card.state) {
          case ThreadReadyState.threadReadyOpen:
            title = '${_many(plans.length, 'plan')} ready';
            lines.addAll(_order());
            notes.addAll(_found());
            actions = [
              AskAction(
                'Approve and start',
                primary: true,
                onTap: pressing(ThreadReadyPress.threadPressStart),
              ),
              AskAction(
                'Submit as drafts',
                onTap: pressing(ThreadReadyPress.threadPressDrafts),
              ),
            ];
            quiet = AskAction(
              'Keep talking',
              onTap: () {
                if (press.sends == drawn) unawaited(_keepTalking());
              },
            );
          case ThreadReadyState.threadReadyChanged:
            title = 'The plans changed';
            lines.add('Changed since they were shown: ${_moved()}.');
            lines.add(
              'Nothing was submitted. Ask Marshal to show the plans again.',
            );
            quiet = AskAction(
              'Keep talking',
              onTap: () {
                if (press.sends == drawn) unawaited(_keepTalking());
              },
            );
          case ThreadReadyState.threadReadyPartial:
            final left = [
              for (final plan in plans)
                if (!_made(plan)) plan,
            ];
            title =
                '${plans.length - left.length} of '
                '${_many(plans.length, 'plan')} ${starting ? 'started' : 'submitted'}';
            for (final plan in left) {
              final why = plan.problem ?? '';
              notes.add(
                PlanNote(
                  '${plan.title}: ${why.isNotEmpty
                      ? why
                      : (plan.itemID ?? '').isNotEmpty
                      ? 'a draft, not started.'
                      : 'not submitted.'}',
                  warn: true,
                ),
              );
            }
            final settings = (card.changed ?? const []).contains('settings');
            if (starting && settings) {
              // The daemon refuses to approve under settings that moved.
              lines.add(
                "The project's settings changed, so the rest cannot be started "
                'from here. Review the drafts on the Work page, or put the '
                'rest away and ask Marshal to show them again.',
              );
            } else {
              if ((card.changed ?? const []).isNotEmpty) {
                lines.add(
                  'Changed since: ${_moved()}. The rest go as they were shown.',
                );
              } else {
                lines.add('What was made is kept. Press to finish the rest.');
              }
              final how = card.press;
              if (how != null && how != ThreadReadyPress.unknown) {
                actions = [
                  AskAction(
                    starting ? 'Start the rest' : 'Submit the rest',
                    primary: true,
                    onTap: pressing(how),
                  ),
                ];
              }
            }
            quiet = AskAction(
              'Put the rest away',
              onTap: () {
                if (press.sends == drawn) unawaited(_keepTalking());
              },
            );
          case ThreadReadyState.threadReadyDone:
            attention = false;
            final started = plans.where((p) => p.started ?? false).length;
            title = starting
                ? 'Started ${_many(started, 'item')}'
                : 'Created ${_many(plans.length, 'draft')}';
            for (final (i, plan) in plans.indexed) {
              lines.add(
                '${i + 1}. ${plan.title} · '
                '${(plan.started ?? false) ? 'started' : 'draft'}',
              );
              if ((plan.problem ?? '').isNotEmpty) {
                notes.add(
                  PlanNote('${plan.title}: ${plan.problem}', warn: true),
                );
              }
            }
            if (!starting) {
              lines.add('Review them on the Work page to approve them.');
            }
          case ThreadReadyState.threadReadyClosed:
            attention = false;
            title = 'Plans put away';
            lines.add('Nothing was submitted.');
          case ThreadReadyState.unknown:
            title = 'Plans';
            lines.add('This Studio cannot read this card. Update it.');
        }

        if (press.note case final note?) notes.add(PlanNote(note, warn: true));
        if (_replaced && card.state == ThreadReadyState.threadReadyOpen) {
          notes.add(
            const PlanNote(
              'These plans are new since you last looked. Read them before you '
              'press.',
              warn: true,
            ),
          );
        }
        if (press.lost) {
          notes.add(
            const PlanNote(
              'The card could not be read again, so where it stands is not '
              'known.',
              warn: true,
            ),
          );
          actions = [
            AskAction('Check again', onTap: () => unawaited(press.check())),
          ];
          quiet = null;
        } else if (!widget.live && (actions.isNotEmpty || quiet != null)) {
          notes.add(
            const PlanNote(
              'This host is not answering, so nothing can be pressed.',
              warn: true,
            ),
          );
          actions = [];
          quiet = null;
        }

        return PlansCard(
          identity:
              '${card.id}/${card.fingerprint}/${card.state.wire}/'
              '${card.press?.wire}/${press.lost}/${press.sends}',
          title: title,
          lines: lines,
          notes: notes,
          actions: actions,
          quiet: quiet,
          details: card.state == ThreadReadyState.threadReadyOpen
              ? _crews(context, card, press)
              : const [],
          busy: !press.busy
              ? null
              : switch (press.pressing) {
                  ThreadReadyPress.threadPressStart => 'Starting…',
                  ThreadReadyPress.threadPressDrafts => 'Submitting…',
                  _ => 'One moment…',
                },
          attention: attention,
        );
      },
    );
  }
}
