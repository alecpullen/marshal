import 'dart:async';

import '../../model/marshal_watch_model.dart';
import '../../model/place.dart';
import '../../model/talk_desk.dart';
import '../../model/watch_box_model.dart';
import '../kit/kit.dart';
import '../shared/item_link.dart';

/// The Factory watch box above the Marshal page's list (marshal-page P6 to
/// P8): closed it says what Factory watch is doing or its newest update and
/// its question, and opened it shows the question, the last three updates, the
/// message sent and its reply, and a field to send another.
class WatchCard extends StatefulWidget {
  const WatchCard({
    super.key,
    required this.desk,
    required this.host,
    required this.now,
    required this.onOpen,
    this.watchedItems,
    this.selected = false,
  });

  final TalkDesk desk;
  final String host;
  final DateTime now;
  final void Function(Place place) onOpen;

  /// How many work items it watches, when they have been read.
  final int? watchedItems;
  final bool selected;

  @override
  State<WatchCard> createState() => _WatchCardState();
}

class _WatchCardState extends State<WatchCard> {
  late final WatchBoxModel _box = widget.desk.watchBox(widget.host);
  late final TextEditingController _controller = TextEditingController(
    text: _box.draft,
  );

  @override
  void initState() {
    super.initState();
    _box.addListener(_syncDraft);
  }

  void _syncDraft() {
    if (_controller.text == _box.draft) return;
    _controller.value = TextEditingValue(
      text: _box.draft,
      selection: TextSelection.collapsed(offset: _box.draft.length),
    );
  }

  @override
  void dispose() {
    _box.removeListener(_syncDraft);
    _controller.dispose();
    super.dispose();
  }

  void _send() {
    if (_box.draft.trim().isEmpty || _box.sending) return;
    unawaited(_box.send());
  }

  @override
  Widget build(BuildContext context) => ListenableBuilder(
    listenable: _box,
    builder: (context, _) => _card(context),
  );

  Widget _card(BuildContext context) {
    final watch = _box.watch;
    final hasAsk = widget.desk.threads.watchAsk(widget.host) != null;
    final decision = _box.question;
    final line = _box.open
        ? _watchLine(watch)
        : _recentUpdateLine(_box, widget.now) ?? _watchLine(watch);
    final question =
        decision?.question ?? (hasAsk ? 'Needs your permission' : null);
    return WatchBox(
      title: 'Factory watch',
      line: line,
      question: question,
      open: _box.open,
      selected: widget.selected,
      onToggle: _box.toggle,
      onTap: () => widget.onOpen(Place.marshal(host: widget.host)),
      child: _openContent(context, watch, hasAsk, decision),
    );
  }

  /// The newest update of the last hour as its time and its text, or null
  /// when there is none.
  static String? _recentUpdateLine(WatchBoxModel box, DateTime now) {
    final updates = box.updates;
    if (updates.isEmpty) return null;
    final newest = updates.first;
    if (now.difference(newest.at) >= const Duration(hours: 1)) return null;
    return '${MarshalWatchModel.clock(newest.at, now)} · ${newest.text}';
  }

  String _watchLine(MarshalWatchModel watch) {
    if (watch.readAt == null) return 'What the factory is doing';
    final open = watch.openDecisions.length;
    if (open > 0) {
      return open == 1 ? '1 decision waiting' : '$open decisions waiting';
    }
    if (watch.paused) return 'Watching paused';
    final items = widget.watchedItems;
    final what = items == null
        ? 'Watching'
        : 'Watching $items ${items == 1 ? 'item' : 'items'}';
    final at = watch.lastCheckAt;
    return at == null
        ? '$what · not checked yet'
        : '$what · checked ${MarshalWatchModel.ago(at, widget.now)}';
  }

  Widget _openContent(
    BuildContext context,
    MarshalWatchModel watch,
    bool hasAsk,
    MarshalDecisionView? decision,
  ) {
    final e = Ember.of(context);
    final blocked = watch.blocked;
    final updates = _box.updates;
    final sent = _box.sent;
    final reply = _box.reply;
    final hasQuestion = decision != null || hasAsk;
    final nothing = !hasQuestion && updates.isEmpty && sent == null;

    final questionParts = <Widget>[
      if (decision != null) _decision(context, decision, blocked),
      if (hasAsk) _ask(context, blocked),
    ];

    final content = <Widget>[
      if (questionParts.isNotEmpty) ...[
        for (final (index, part) in questionParts.indexed) ...[
          if (index > 0) const SizedBox(height: Space.s12),
          part,
        ],
        const Padding(
          padding: EdgeInsets.symmetric(vertical: Space.s12),
          child: Hairline(),
        ),
      ],
      if (updates.isNotEmpty)
        Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            for (final (index, update) in updates.indexed) ...[
              if (index > 0) const SizedBox(height: Space.s12),
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    MarshalWatchModel.clock(update.at, widget.now),
                    style: e.monoSmall.tint(e.muted),
                  ),
                  const SizedBox(width: Space.s8),
                  Expanded(child: Text(update.text, style: e.body)),
                ],
              ),
            ],
          ],
        ),
      if (sent != null) ...[
        const SizedBox(height: Space.s12),
        TurnPrompt(text: sent),
        if (reply != null)
          AgentBubble(
            child: Padding(
              padding: const EdgeInsets.only(bottom: Space.s12),
              child: Text(reply, style: e.reading),
            ),
          ),
      ],
      if (nothing) Text('Nothing new yet.', style: e.small.tint(e.muted)),
      const SizedBox(height: Space.s12),
      _message(context, blocked),
      if (blocked != null) ...[
        const SizedBox(height: Space.s4),
        Text(blocked, style: e.small.tint(e.muted)),
      ],
      if (_box.failure != null) ...[
        const SizedBox(height: Space.s4),
        Text(_box.failure!, style: e.small.tint(e.err)),
      ],
    ];

    return Padding(
      padding: const EdgeInsets.fromLTRB(Space.s12, 0, Space.s12, Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: content,
      ),
    );
  }

  Widget _decision(
    BuildContext context,
    MarshalDecisionView decision,
    String? blocked,
  ) {
    final e = Ember.of(context);
    final refusal = decision.refusal;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text(decision.question, style: e.body),
        if (decision.why.trim().isNotEmpty) ...[
          const SizedBox(height: Space.s8),
          Text(decision.why.trim(), style: e.small.tint(e.muted)),
        ],
        for (final option in decision.options) ...[
          const SizedBox(height: Space.s8),
          _option(context, decision, option, blocked),
        ],
        if (refusal != null) ...[
          const SizedBox(height: Space.s8),
          Text(refusal, style: e.small.tint(e.err)),
        ],
      ],
    );
  }

  Widget _option(
    BuildContext context,
    MarshalDecisionView decision,
    MarshalOptionView option,
    String? blocked,
  ) {
    final sendingThis = decision.sending == option.id;
    final opensItem = option.opensItem;
    VoidCallback? tap;
    String? reason;
    if (blocked != null) {
      reason = blocked;
    } else if (opensItem != null) {
      tap = () => widget.onOpen(itemLink(context, widget.host, opensItem));
    } else if (sendingThis) {
      // The button names what is under way, so it needs no reason.
    } else if (decision.sending != null) {
      reason = 'An answer is already being sent';
    } else if (decision.canAnswer) {
      tap = () => unawaited(_box.answer(option.id));
    } else {
      reason = 'This decision cannot be answered here';
    }
    return Btn(
      sendingThis ? 'Sending…' : option.label,
      expand: true,
      onTap: tap,
      reason: reason,
    );
  }

  Widget _ask(BuildContext context, String? blocked) {
    final e = Ember.of(context);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text('Needs your permission', style: e.body),
        const SizedBox(height: Space.s8),
        Btn(
          'Open',
          expand: true,
          onTap: blocked == null
              ? () => widget.onOpen(Place.marshal(host: widget.host))
              : null,
          reason: blocked,
        ),
      ],
    );
  }

  Widget _message(BuildContext context, String? blocked) {
    final canSend =
        blocked == null && !_box.sending && _box.draft.trim().isNotEmpty;
    final sendReason =
        blocked ??
        (_box.sending
            ? 'Sending…'
            : (_box.draft.trim().isEmpty ? 'Type a message first' : null));
    final field = Field.grow(
      controller: _controller,
      hint: 'Ask, or say what to do',
      enabled: blocked == null && !_box.sending,
      onChanged: (value) {
        _box.draft = value;
        setState(() {});
      },
      onSend: _send,
    );
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Expanded(
          child: blocked == null ? field : Tip(message: blocked, child: field),
        ),
        const SizedBox(width: Space.s8),
        Btn(
          'Send',
          tall: true,
          onTap: canSend ? _send : null,
          reason: sendReason,
        ),
      ],
    );
  }
}
