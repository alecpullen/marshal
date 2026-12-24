/// The four questions a hold asks (factory hold D2, D10, D12, D13, D18): take
/// one, extend it, release it, take it over.
///
/// Each sheet sends its own command and stays open when the bridge refuses, so
/// a reason already typed is never lost: it says what was refused and who holds
/// the item now.
library;

import 'dart:async';

import 'package:flutter/widgets.dart' show TextStyle;

import '../../model/age.dart';
import '../../model/bulk_hold.dart';
import '../../model/factory_hold.dart';
import '../../model/factory_store.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../../model/work_item_model.dart' show exactTimeLabel;
import '../kit/kit.dart';

/// The menu entry that takes a hold.
const holdLabel = 'Hold\u2026';
const holdTip = 'You have it: the factory starts nothing on it';

const releaseLabel = 'Release\u2026';
const extendLabel = 'Extend\u2026';
const takeOverLabel = 'Take over\u2026';

/// The two things a release can say (D10).
const handBackLabel = 'Hand it back to the factory';
const handBackWords = 'It carries on from what is on the branch.';
const finishedLabel = 'It is finished';
const finishedWords =
    'It is checked and reviewed as finished work, with no more implementing '
    'unless the review finds something.';

/// What a sheet reads of the item it asks about, as it stands now.
@immutable
class HoldSubject {
  const HoldSubject({
    required this.title,
    this.hold,
    this.stepRunning = false,
    this.hasRound = false,
    this.namesOff = false,
    this.canHold = true,
  });

  final String title;

  /// The hold on it, or null when nobody has it.
  final HoldView? hold;

  /// Whether the bridge's status offers a new hold on the item now (W4).
  /// True when unknown, so a hand-built subject is not refused.
  final bool canHold;

  /// Whether a step is running, which a new hold waits for or stops.
  final bool stepRunning;

  /// Whether anything has been published that could be finished.
  final bool hasRound;

  /// Whether this caller has no name (D16).
  final bool namesOff;
}

/// One item's hold commands, and the item as it stands.
class HoldCommands {
  const HoldCommands({
    required this.changes,
    required this.read,
    required this.hold,
    required this.extend,
    required this.release,
    required this.takeOver,
    this.prepare,
    this.host = '',
    this.itemID = '',
  });

  /// The commands of [store]'s item [id] on [host].
  factory HoldCommands.of(FactoryStore store, String host, String id) =>
      HoldCommands(
        host: host,
        itemID: id,
        changes: store,
        prepare: () => store.readCaller(host),
        read: () {
          final item = store.byId(host, id);
          if (item == null) return HoldSubject(title: id);
          final caller = store.callerOf(host);
          final status = store.statusOf(host, id);
          return HoldSubject(
            title: item.title.trim().isEmpty ? id : item.title.trim(),
            hold: HoldView.of(
              item,
              status,
              caller: caller,
              callerState: store.callerStateOf(host),
            ),
            canHold:
                item.hold == null &&
                (status?.actions?.contains('hold') ?? false),
            stepRunning: item.effects.any((e) => e.status == 'dispatched'),
            hasRound: item.rounds.isNotEmpty,
            namesOff: caller?.kind == 'unidentified',
          );
        },
        hold: ({required reason, until, stopStep = false}) => store.hold(
          host,
          id,
          reason: reason,
          until: until,
          stopStep: stopStep,
        ),
        extend: (holdID, until) =>
            store.extendHold(host, id, holdID: holdID, until: until),
        release: (holdID, mode) =>
            store.releaseHold(host, id, holdID: holdID, mode: mode),
        takeOver: (holdID, reason) =>
            store.takeOver(host, id, holdID: holdID, reason: reason),
      );

  /// Where the item lives, for a bulk hold or release result (W4). Empty on a
  /// hand-built command that acts on one item.
  final String host;
  final String itemID;

  /// What [read] changes with.
  final Listenable changes;
  final HoldSubject Function() read;

  /// Reads what a sheet needs before it can word itself: who is asking.
  final Future<void> Function()? prepare;

  final Future<Object?> Function({
    required String reason,
    DateTime? until,
    bool stopStep,
  })
  hold;
  final Future<Object?> Function(String holdID, DateTime until) extend;
  final Future<Object?> Function(String holdID, FactoryReleaseMode mode)
  release;
  final Future<Object?> Function(String holdID, String reason) takeOver;
}

/// Which of the four a sheet asks.
enum HoldAsk { take, extend, release, takeOver }

String holdSheetTitle(HoldAsk ask, {int count = 1}) {
  if (count <= 1) {
    return switch (ask) {
      HoldAsk.take => 'Hold this item?',
      HoldAsk.extend => 'Extend the hold',
      HoldAsk.release => 'Release the hold',
      HoldAsk.takeOver => 'Take over the hold?',
    };
  }
  return switch (ask) {
    HoldAsk.take => 'Hold $count items?',
    HoldAsk.extend => 'Extend $count holds',
    HoldAsk.release => 'Release $count holds',
    HoldAsk.takeOver => 'Take over $count holds?',
  };
}

/// The sheet that asks [ask], built over [commands]: one builder, so the screen
/// and the gallery open the same sheet. Several commands are one form acting
/// on all of them (W4): the heading counts them, and one reason and end time
/// go to all.
Sheet holdSheetFor(
  HoldAsk ask,
  List<HoldCommands> commands, {
  DateTime Function()? now,
  String reason = '',
  String refused = '',
}) => Sheet(
  title: holdSheetTitle(ask, count: commands.length),
  child: HoldForm(
    ask: ask,
    commands: commands,
    now: now ?? DateTime.now,
    reason: reason,
    refused: refused,
  ),
);

/// Opens the sheet that asks [ask] and answers what became of each item, in
/// list order. Empty when the person closed the sheet without sending.
Future<List<BulkHoldResult>> showHoldSheet(
  BuildContext context,
  HoldAsk ask,
  List<HoldCommands> commands, {
  DateTime Function()? now,
}) {
  for (final each in commands) {
    final prepare = each.prepare;
    if (prepare != null) unawaited(prepare());
  }
  return Sheet.show<List<BulkHoldResult>>(
        context,
        holdSheetFor(ask, commands, now: now),
      ).then((results) => results ?? const <BulkHoldResult>[]);
}

/// A hold sheet's body.
class HoldForm extends StatefulWidget {
  const HoldForm({
    super.key,
    required this.ask,
    required this.commands,
    required this.now,
    this.reason = '',
    this.refused = '',
  });

  /// The reason the field starts with, and a refusal already answered: how a
  /// sheet the bridge refused is drawn.
  final String reason;
  final String refused;

  final HoldAsk ask;

  /// The items this sheet acts on: one, or several together (W4).
  final List<HoldCommands> commands;
  final DateTime Function() now;

  @override
  State<HoldForm> createState() => _HoldFormState();
}

class _HoldFormState extends State<HoldForm> {
  late final _reason = TextEditingController(text: widget.reason);

  /// Which of [holdDurations] is chosen.
  late int _duration = widget.ask == HoldAsk.extend ? _day : 0;
  static final _day = holdDurations.indexWhere(
    (each) => each.$2 == const Duration(days: 1),
  );

  FactoryReleaseMode? _mode;
  bool _stopStep = false;
  bool _sending = false;
  late String _refused = widget.refused;

  /// Each hold as the sheet opened on it: a change since is said.
  late final List<HoldView?> _opened = [
    for (final commands in widget.commands) commands.read().hold,
  ];

  @override
  void initState() {
    super.initState();
    for (final changes in {
      for (final commands in widget.commands) commands.changes,
    }) {
      changes.addListener(_changed);
    }
    // Read now, before anything can move it.
    _opened;
  }

  @override
  void dispose() {
    for (final changes in {
      for (final commands in widget.commands) commands.changes,
    }) {
      changes.removeListener(_changed);
    }
    _reason.dispose();
    super.dispose();
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  String get _words => _reason.text.trim();

  bool get _asksReason =>
      widget.ask == HoldAsk.take || widget.ask == HoldAsk.takeOver;

  /// The subjects of every command, in list order.
  List<HoldSubject> _subjects() => [
    for (final commands in widget.commands) commands.read(),
  ];

  /// Whether [hold] on the item at [index] is no longer the one the sheet
  /// opened on.
  bool _moved(int index, HoldView? hold) {
    final opened = index < _opened.length ? _opened[index] : null;
    if (opened == null || hold == null) {
      return (opened == null) != (hold == null);
    }
    return opened.id != hold.id ||
        opened.hold.owner.kind != hold.hold.owner.kind ||
        opened.hold.owner.name != hold.hold.owner.name;
  }

  /// Whether this sheet's command acts on a hold the factory lets this caller
  /// release or extend.
  bool _admitted(HoldView? hold) =>
      hold != null &&
      (widget.ask == HoldAsk.release && hold.admits('release_hold') ||
          widget.ask == HoldAsk.extend && hold.admits('extend_hold'));

  /// Why the primary is disabled, or null when the command can be sent.
  String? _blocked(List<HoldSubject> subjects) {
    if (_sending) return 'Sending\u2026';
    for (final subject in subjects) {
      final hold = subject.hold;
      if (widget.ask == HoldAsk.take) {
        if (hold != null) return '${hold.holder} already holds this item';
        if (!subject.canHold) return 'The factory does not offer a hold now';
      } else {
        if (hold == null) return 'Nobody holds it now';
        final note = hold.holdNote(switch (widget.ask) {
          HoldAsk.extend => 'extend_hold',
          HoldAsk.release => 'release_hold',
          _ => 'take_over',
        });
        if (note != null) return note;
      }
    }
    if (_asksReason && _words.isEmpty) {
      return widget.ask == HoldAsk.take
          ? 'A hold needs a reason'
          : 'Taking over needs a reason';
    }
    if (widget.ask == HoldAsk.release && _mode == null) {
      return 'Choose which is true';
    }
    return null;
  }

  Future<void> _send() async {
    final subjects = _subjects();
    if (_blocked(subjects) != null) return;
    final commands = widget.commands;
    final span = holdDurations[_duration].$2;
    final until = span == null ? null : widget.now().add(span);
    setState(() {
      _sending = true;
      _refused = '';
    });
    Future<void> act(HoldCommands commands, HoldSubject subject) async {
      final id = subject.hold?.id ?? '';
      switch (widget.ask) {
        case HoldAsk.take:
          await commands.hold(
            reason: _words,
            until: until,
            stopStep: _stopStep && subject.stepRunning,
          );
        case HoldAsk.extend:
          await commands.extend(id, until!);
        case HoldAsk.release:
          await commands.release(id, _mode!);
        case HoldAsk.takeOver:
          await commands.takeOver(id, _words);
      }
    }

    if (commands.length == 1) {
      try {
        await act(commands.single, subjects.single);
        if (mounted) {
          Navigator.maybePop(context, [
            (
              host: commands.single.host,
              itemID: commands.single.itemID,
              failure: null,
            ),
          ]);
        }
      } catch (error) {
        if (!mounted) return;
        setState(() {
          _sending = false;
          _refused = describeFailure(error);
        });
      }
      return;
    }
    // Several: one form, each item answering for itself (W4). A failure does
    // not stop the rest; the floor keeps the failed rows selected.
    var next = 0;
    final results = await holdEach(
      [
        for (final commands in commands)
          (host: commands.host, itemID: commands.itemID),
      ],
      (host, itemID) {
        final index = next++;
        return act(commands[index], subjects[index]);
      },
    );
    if (mounted) Navigator.maybePop(context, results);
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final subjects = _subjects();
    final subject = subjects.first;
    final blocked = _blocked(subjects);
    final muted = e.small.tint(e.muted);
    Widget line(String text, [TextStyle? style]) => Padding(
      padding: const EdgeInsets.only(top: Space.s8),
      child: Text(text, style: style ?? muted),
    );
    final label = switch (widget.ask) {
      HoldAsk.take => 'Hold',
      HoldAsk.extend => 'Extend',
      HoldAsk.release => 'Release',
      HoldAsk.takeOver => 'Take over',
    };
    final namesOff = subjects.any(
      (each) => each.namesOff || (each.hold?.unnamed ?? false),
    );
    final admitted = subjects.every((each) => _admitted(each.hold));
    final changed = [
      for (var i = 0; i < subjects.length; i++)
        if (_moved(i, subjects[i].hold)) subjects[i],
    ].firstOrNull;
    final anyRunning = subjects.any((each) => each.stepRunning);
    final primary = Btn.primary(label, onTap: blocked == null ? _send : null);
    return Column(
      mainAxisSize: MainAxisSize.min,
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          subjects.length == 1 ? subject.title : '${subjects.length} items',
          style: e.bodyStrong,
        ),
        ...switch (widget.ask) {
          HoldAsk.take => [
            line(
              'While it is held the factory starts nothing on it, and only '
              'the holder can act on it.',
            ),
          ],
          HoldAsk.extend => [
            if (subject.hold != null)
              line('Ends: ${subject.hold!.untilWords(widget.now())}.'),
          ],
          HoldAsk.release => [
            line(
              'The branch is read first: new commits are adopted, and a '
              'rewritten branch is asked about. Which is true?',
            ),
          ],
          HoldAsk.takeOver => [
            if (subject.hold != null)
              ..._takingFrom(subject.hold!).map(line),
          ],
        },
        if (widget.ask == HoldAsk.release) ..._modes(e, subjects),
        if (_asksReason) ...[
          const SizedBox(height: Space.s12),
          Field(
            label: 'Reason',
            controller: _reason,
            hint: widget.ask == HoldAsk.take
                ? 'finishing the UI by hand'
                : 'why you are taking it',
            onChanged: (_) => setState(() {}),
            onSubmitted: (_) => _send(),
          ),
        ],
        if (widget.ask == HoldAsk.take || widget.ask == HoldAsk.extend) ...[
          const SizedBox(height: Space.s12),
          Text(
            widget.ask == HoldAsk.take ? 'Until (optional)' : 'For another',
            style: muted,
          ),
          const SizedBox(height: Space.s6),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              for (final (index, (name, span)) in holdDurations.indexed)
                if (span != null || widget.ask == HoldAsk.take)
                  Btn(
                    name,
                    selected: index == _duration,
                    onTap: () => setState(() => _duration = index),
                  ),
            ],
          ),
        ],
        if (widget.ask == HoldAsk.take && anyRunning) ...[
          const SizedBox(height: Space.s12),
          Text('A step is running', style: muted),
          const SizedBox(height: Space.s6),
          Wrap(
            spacing: Space.s8,
            runSpacing: Space.s8,
            children: [
              Btn(
                'Let it finish',
                selected: !_stopStep,
                onTap: () => setState(() => _stopStep = false),
              ),
              Btn(
                'Stop it now',
                selected: _stopStep,
                onTap: () => setState(() => _stopStep = true),
              ),
            ],
          ),
          line('Do not push until the hold is in force.'),
        ],
        if (namesOff) ...[
          // Where the factory does let the command through, everyone is
          // asked to confirm; where it refuses, that is what is said.
          if (admitted)
            line(
              'Names are off: anyone here may have taken this hold. Go on '
              'only if it is yours.',
              e.small,
            )
          else
            line(namesOffWords, e.small),
          line(turnNamesOnWords),
        ],
        if (changed != null && widget.ask != HoldAsk.take)
          line(
            'This hold changed while you were deciding. '
            '${holdNowWords(changed.hold?.hold)}',
            e.small,
          ),
        if (_refused.isNotEmpty) ...[
          line(_refused, e.small.tint(e.err)),
          line(holdNowWords(subject.hold?.hold), e.small),
        ],
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            blocked == null ? primary : Tip(message: blocked, child: primary),
            Btn('Cancel', onTap: () => Navigator.maybePop(context)),
          ],
        ),
        // The reason it is disabled is said as well as shown in the tooltip;
        // an empty field says its own.
        if (blocked != null && !_sending && !(_asksReason && _words.isEmpty))
          line(blocked),
      ],
    );
  }

/// What a person sees before taking a hold over (D12).
  List<String> _takingFrom(HoldView hold) {
    final now = widget.now();
    final since = hold.since;
    final at = hold.pushedAt;
    return [
      since == null
          ? 'Held by ${hold.holder}.'
          : 'Held by ${hold.holder} since ${exactTimeLabel(since)} '
                '(${relativeAge(since, now)}).',
      'Why: ${hold.reason}',
      at == null
          ? 'The branch has not moved since the hold began.'
          : 'The branch last moved ${relativeAge(at, now)} ago.',
      'The holder is told, and both names stay in the history.',
    ];
  }

  List<Widget> _modes(Ember e, List<HoldSubject> subjects) {
    final hasRound = subjects.every((each) => each.hasRound);
    Widget option(
      FactoryReleaseMode mode,
      String name,
      String words, {
      String? blocked,
    }) {
      final button = Btn(
        name,
        selected: _mode == mode,
        onTap: blocked == null ? () => setState(() => _mode = mode) : null,
      );
      return Padding(
        padding: const EdgeInsets.only(top: Space.s12),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            blocked == null ? button : Tip(message: blocked, child: button),
            const SizedBox(height: Space.s4),
            Text(
              blocked == null ? words : '$words $blocked.',
              style: e.small.tint(e.muted),
            ),
          ],
        ),
      );
    }

    return [
      option(
        FactoryReleaseMode.factoryReleaseContinue,
        handBackLabel,
        handBackWords,
      ),
      option(
        FactoryReleaseMode.factoryReleaseFinished,
        finishedLabel,
        finishedWords,
        blocked: hasRound
            ? null
            : 'Nothing has been published to finish yet',
      ),
    ];
  }
}
