import 'package:flutter/services.dart' show Clipboard, ClipboardData;
import 'package:flutter/widgets.dart';

import '../kit/kit.dart';
import '../kit/press.dart';

/// One work item's one-line facts: the stage strip and its words, the host, the
/// model, the pull request and the spend today (D11).
@immutable
class WorkItemMeta {
  const WorkItemMeta({
    required this.stage,
    required this.stageWords,
    this.host,
    this.model,
    this.pr,
    this.onOpenPr,
    this.spend,
  });

  final StageMarker stage;

  /// "Implement · round 1 of 3".
  final String stageWords;

  final String? host;

  /// A model identifier, drawn in mono.
  final String? model;

  /// "PR #108 draft".
  final String? pr;
  final VoidCallback? onOpenPr;

  /// Mono, "$0.84".
  final String? spend;
}

/// The work-item page's header (D11): a breadcrumb, a title row with at most
/// two buttons and `⋯`, and one meta line.
class WorkItemHeader extends StatelessWidget {
  const WorkItemHeader({
    super.key,
    required this.project,
    required this.id,
    required this.title,
    required this.status,
    required this.chip,
    this.primary,
    this.secondary,
    this.more = const [],
    required this.meta,
    this.onOpenWork,
  });

  /// Opens Work from the breadcrumb.
  final VoidCallback? onOpenWork;

  final String project;

  /// Mono; copies on tap.
  final String id;
  final String title;
  final Status status;

  /// "Stopped", "Needs you", "Running", "Ready to merge".
  final String chip;
  final AskAction? primary;
  final AskAction? secondary;
  final List<MenuChoice> more;
  final WorkItemMeta meta;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final actions = <Widget>[
      if (secondary case final secondary?) _action(secondary, primary: false),
      if (primary case final primary?) _action(primary, primary: true),
      if (more.isNotEmpty)
        Menu(
          choices: more,
          anchor: (context, toggle) =>
              IconBtn(Glyphs.ellipsis, tooltip: 'More actions', onTap: toggle),
        ),
    ];
    final heading = Wrap(
      crossAxisAlignment: WrapCrossAlignment.center,
      spacing: Space.s12,
      runSpacing: Space.s6,
      children: [
        Text(title, style: e.heading),
        Pill(chip, status: status),
      ],
    );
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        // Under the shell's bar the path is the bar's; the project and the
        // id the breadcrumb held join the facts below the title.
        if (!_underBar(context)) ...[
          _breadcrumb(context),
          const SizedBox(height: Space.s8),
        ],
        LayoutBuilder(
          builder: (context, box) {
            if (box.maxWidth < Layout.narrow) {
              return Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  heading,
                  if (actions.isNotEmpty) ...[
                    const SizedBox(height: Space.s8),
                    Wrap(
                      spacing: Space.s8,
                      runSpacing: Space.s8,
                      crossAxisAlignment: WrapCrossAlignment.center,
                      children: actions,
                    ),
                  ],
                ],
              );
            }
            return Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Expanded(child: heading),
                const SizedBox(width: Space.s12),
                for (final (index, action) in actions.indexed) ...[
                  if (index > 0) const SizedBox(width: Space.s8),
                  action,
                ],
              ],
            );
          },
        ),
        const SizedBox(height: Space.s8),
        _meta(context),
      ],
    );
  }

  bool _underBar(BuildContext context) =>
      TopBarScope.maybeOf(context) != null &&
      MediaQuery.sizeOf(context).width >= Layout.narrow;

  Widget _id(BuildContext context) {
    final e = Ember.of(context);
    return Tip(
      message: 'Copy id',
      child: Press(
        onTap: () => Clipboard.setData(ClipboardData(text: id)),
        builder: (context, state) =>
            Text(id, style: e.mono.tint(state.hovered ? e.fg : e.muted)),
      ),
    );
  }

  Widget _breadcrumb(BuildContext context) {
    final e = Ember.of(context);
    final small = e.small.tint(e.muted);
    Widget slash() => Text('/', style: small);
    return Wrap(
      crossAxisAlignment: WrapCrossAlignment.center,
      spacing: Space.s8,
      runSpacing: Space.s4,
      children: [
        Text(project, style: small),
        slash(),
        if (onOpenWork case final open?)
          Press(
            onTap: open,
            builder: (context, state) => Text(
              'Work',
              style: e.small.tint(state.hovered ? e.fg : e.muted),
            ),
          )
        else
          Text('Work', style: small),
        slash(),
        _id(context),
      ],
    );
  }

  Widget _meta(BuildContext context) {
    final e = Ember.of(context);
    final muted = e.small.tint(e.muted);
    if (_underBar(context)) return _barMeta(context);
    final parts = <Widget>[
      Flexible(
        child: Text(
          meta.stageWords,
          maxLines: 1,
          overflow: TextOverflow.ellipsis,
          style: muted,
        ),
      ),
      if (meta.host case final host? when host.isNotEmpty) ...[
        Text(' · ', style: muted),
        Flexible(
          child: Text(
            host,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: muted,
          ),
        ),
      ],
      if (meta.model case final model? when model.isNotEmpty) ...[
        Text(' · ', style: muted),
        Flexible(
          child: Text(
            model,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.mono.tint(e.muted),
          ),
        ),
      ],
      if (meta.pr case final pr? when pr.isNotEmpty) ...[
        Text(' · ', style: muted),
        Flexible(
          child: _link(pr, style: e.small.tint(e.accent), onTap: meta.onOpenPr),
        ),
      ],
      if (meta.spend case final spend? when spend.isNotEmpty) ...[
        Text(' · ', style: muted),
        Flexible(
          child: Text(
            spend,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: e.mono.tint(e.muted),
          ),
        ),
      ],
    ];
    return Row(
      crossAxisAlignment: CrossAxisAlignment.center,
      children: [
        meta.stage,
        const SizedBox(width: Space.s8),
        ...parts,
      ],
    );
  }

  /// The facts under the shell's bar. They wrap rather than cut, the project
  /// and the id the breadcrumb held last, so the stage is always read whole.
  Widget _barMeta(BuildContext context) {
    final e = Ember.of(context);
    final muted = e.small.tint(e.muted);
    Widget fact(Widget child) => Row(
      mainAxisSize: MainAxisSize.min,
      children: [
        Text('· ', style: muted),
        Flexible(child: child),
      ],
    );
    return Wrap(
      spacing: Space.s4,
      runSpacing: Space.s4,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            meta.stage,
            const SizedBox(width: Space.s8),
            Flexible(child: Text(meta.stageWords, style: muted)),
          ],
        ),
        if (meta.host case final host? when host.isNotEmpty)
          fact(Text(host, style: muted)),
        if (meta.model case final model? when model.isNotEmpty)
          fact(Text(model, style: e.mono.tint(e.muted))),
        if (meta.pr case final pr? when pr.isNotEmpty)
          fact(_link(pr, style: e.small.tint(e.accent), onTap: meta.onOpenPr)),
        if (meta.spend case final spend? when spend.isNotEmpty)
          fact(Text(spend, style: e.mono.tint(e.muted))),
        fact(Text(project, style: muted)),
        fact(_id(context)),
      ],
    );
  }

  Widget _link(String words, {required TextStyle style, VoidCallback? onTap}) {
    final text = Text(
      words,
      maxLines: 1,
      overflow: TextOverflow.ellipsis,
      style: onTap == null
          ? style
          : style.copyWith(decoration: TextDecoration.underline),
    );
    return onTap == null
        ? text
        : Press(onTap: onTap, builder: (context, state) => text);
  }

  Widget _action(AskAction action, {required bool primary}) {
    // A disabled acceptance is never primary: only an answer the bridge would
    // take is (design C5).
    final filled = primary && action.primary;
    final button = filled
        ? Btn.primary(action.label, onTap: action.onTap)
        : Btn(action.label, onTap: action.onTap);
    final note = action.note;
    return note == null ? button : Tip(message: note, child: button);
  }
}
