import '../../model/age.dart';
import '../../model/thread_paper.dart';
import '../kit/kit.dart';

/// The documents of a thread (marshal-threads T21, T23, T24): the kit's
/// panel, bound to a [ThreadPaper]. Beside the talk when [docked], else the
/// page a phone opens them on.
class TalkDocuments extends StatefulWidget {
  const TalkDocuments({
    super.key,
    required this.paper,
    required this.now,
    this.docked = true,
    this.onClose,
    this.stale = false,
    this.state,
  });

  final ThreadPaper paper;
  final DateTime Function() now;
  final bool docked;
  final VoidCallback? onClose;

  /// Whether the host has stopped answering, so what is shown may be old.
  final bool stale;

  /// The data state a fixture draws this in (§7).
  final StateKind? state;

  @override
  State<TalkDocuments> createState() => _TalkDocumentsState();
}

class _TalkDocumentsState extends State<TalkDocuments> {
  ThreadPaper get _paper => widget.paper;

  @override
  void initState() {
    super.initState();
    _show(_paper);
  }

  /// After the frame: seeing the words changes what the paper remembers.
  void _show(ThreadPaper paper) =>
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && paper == _paper) paper.show();
      });

  @override
  void didUpdateWidget(TalkDocuments old) {
    super.didUpdateWidget(old);
    if (old.paper == _paper) return;
    old.paper.hide();
    _show(_paper);
  }

  @override
  void dispose() {
    _paper.hide();
    super.dispose();
  }

  /// A tab is short: its number and the start of its title, in full on hover.
  static String _short(String title) =>
      title.length <= 18 ? title : '${title.substring(0, 17).trimRight()}…';

  Widget? _state() {
    final host = _paper.host;
    switch (widget.state) {
      case StateKind.loading:
        return const StateMessage.loading(lines: 6);
      case StateKind.unavailable:
        return StateMessage.unavailable(host: host);
      case StateKind.unauthorized:
        return const StateMessage.unauthorized();
      case StateKind.empty:
        return const StateMessage.empty(
          message: 'The spec and the plans show here once they are written.',
        );
      case StateKind.error:
        return _error('The documents could not be read.');
      default:
    }
    final documents = _paper.documents;
    if (documents == null) {
      final failure = _paper.failure;
      if (failure == null) return const StateMessage.loading(lines: 6);
      return widget.stale
          ? StateMessage.unavailable(host: host)
          : _error(failure);
    }
    if (documents.isEmpty) {
      return const StateMessage.empty(
        message: 'The spec and the plans show here once they are written.',
      );
    }
    if (_paper.page == null) {
      final failure = _paper.textFailure;
      return failure == null
          ? const StateMessage.loading(lines: 6)
          : _error(failure);
    }
    return null;
  }

  Widget _error(String words) => StateMessage.error(
    message: words,
    retry: StateAction('Try again', onTap: _paper.retry),
  );

  @override
  Widget build(BuildContext context) {
    return ListenableBuilder(
      listenable: _paper,
      builder: (context, _) {
        final documents = _paper.documents ?? const <ThreadDocument>[];
        final selected = _paper.selected;
        final state = _state();
        final page = state == null ? _paper.page : null;
        final version = _paper.version;
        final latest = selected?.version ?? 0;
        final stale =
            widget.state == StateKind.stale ||
            (state == null && (widget.stale || _paper.failure != null));
        return DocumentPanel(
          docked: widget.docked,
          tabs: [
            for (final each in documents)
              if (_paper.planNumber(each.id) case final number?)
                TabItem(
                  '$number ${_short(each.title)}',
                  tip: 'Plan $number: ${each.title}',
                )
              else
                TabItem('Spec', tip: each.title),
          ],
          index: documents.indexWhere((each) => each.id == selected?.id),
          onTab: (i) => _paper.select(documents[i].id),
          onClose: widget.onClose,
          documentKey: '${selected?.id ?? ''}@${_paper.earlier ? version : ''}',
          title: state == null ? selected?.title ?? '' : '',
          state: state,
          notices: [
            if (stale)
              const StateMessage.stale(
                age: 'now',
                detail: 'These may have changed since.',
              ),
          ],
          versionWords: state == null && latest > 1
              ? 'Version $version of $latest'
              : null,
          onEarlier: version > 1 ? () => _paper.view(version - 1) : null,
          onLater: _paper.earlier ? () => _paper.view(version + 1) : null,
          onNewest: _paper.earlier ? () => _paper.view(null) : null,
          removed: page?.removed ?? 0,
          jump: _paper.jumps,
          blocks: [
            for (final block in page?.blocks ?? const <PaperBlock>[])
              DocBlock(
                text: block.text,
                nth: block.nth,
                changed: block.changed,
                notes: [
                  for (final c in block.comments)
                    DocNote(
                      who: [
                        'You',
                        relativeAge(c.at, widget.now()),
                        if (!c.sent) 'not sent yet',
                      ].join(' · '),
                      text: c.text,
                      onResolve: () => _paper.resolve(c.id),
                    ),
                ],
              ),
          ],
          onComment: _paper.earlier || selected == null
              ? null
              : (text, nth, comment) => _paper.comment(selected.id, (
                  text: text,
                  nth: nth,
                  changed: false,
                  comments: const [],
                ), comment),
        );
      },
    );
  }
}
