import '../../model/bots_model.dart';
import '../../model/fleet_store.dart' show describeFailure;
import '../kit/kit.dart';
import 'confirm_action.dart';

/// One finding while its review draft is being edited: the parts that stay
/// fixed and the fields a person changes.
class _EditableFinding {
  _EditableFinding(Finding finding)
    : id = finding.id,
      path = finding.path,
      line = finding.line,
      stepNode = finding.stepNode,
      severity = finding.severity,
      title = TextEditingController(text: finding.title),
      body = TextEditingController(text: finding.body ?? '');

  final String id;
  final String? path;
  final int? line;
  final String? stepNode;
  String severity;
  final TextEditingController title;
  final TextEditingController body;

  void dispose() {
    title.dispose();
    body.dispose();
  }
}

/// One held review, with its findings by severity and the four things a
/// person does with it: Post, Edit, Send to the author's agent, Discard
/// (F7 decision 4).
///
/// It is drawn inside the bot's own detail rather than in a second sheet
/// (design-system.md §5 keeps one sheet per screen), so [onClose] returns to
/// the bot.
class ReviewDraftView extends StatefulWidget {
  const ReviewDraftView({
    super.key,
    required this.model,
    required this.draft,
    required this.onClose,
    this.onOpenAgent,
  });

  final BotsModel model;
  final ReviewDraft draft;

  /// Goes back to the bot's own detail.
  final VoidCallback onClose;

  /// Opens the agent that owns the pull request, when it names one.
  final ValueChanged<String>? onOpenAgent;

  @override
  State<ReviewDraftView> createState() => _ReviewDraftViewState();
}

class _ReviewDraftViewState extends State<ReviewDraftView> {
  var _editing = false;
  var _confirming = false;
  var _posting = false;
  var _sending = false;
  var _saving = false;
  String? _note;
  String? _error;

  late final _summary = TextEditingController(text: widget.draft.summary);
  late List<_EditableFinding> _findings = _editableFindings(widget.draft);

  static List<_EditableFinding> _editableFindings(ReviewDraft draft) => [
    for (final finding in draft.findings) _EditableFinding(finding),
  ];

  @override
  void didUpdateWidget(ReviewDraftView oldWidget) {
    super.didUpdateWidget(oldWidget);
    // A live update from the bot (an edit, a post, a discard) shows at once,
    // unless the person is in the middle of an edit of their own.
    if (_editing) return;
    if (!_draftChanged(oldWidget.draft, widget.draft)) return;
    _resetFrom(widget.draft);
  }

  static bool _draftChanged(ReviewDraft before, ReviewDraft after) {
    if (before.id != after.id ||
        before.summary != after.summary ||
        before.status != after.status ||
        before.prurl != after.prurl ||
        before.reviewURL != after.reviewURL ||
        before.agentID != after.agentID ||
        before.title != after.title ||
        before.number != after.number ||
        before.repoID != after.repoID) {
      return true;
    }
    if (before.findings.length != after.findings.length) return true;
    for (var i = 0; i < before.findings.length; i++) {
      final a = before.findings[i];
      final b = after.findings[i];
      if (a.id != b.id ||
          a.severity != b.severity ||
          a.path != b.path ||
          a.line != b.line ||
          a.title != b.title ||
          a.body != b.body ||
          a.stepNode != b.stepNode) {
        return true;
      }
    }
    return false;
  }

  /// Rebuilds the fields from [draft], disposing the ones they replace.
  void _resetFrom(ReviewDraft draft) {
    _summary.text = draft.summary;
    for (final finding in _findings) {
      finding.dispose();
    }
    _findings = _editableFindings(draft);
  }

  @override
  void dispose() {
    _summary.dispose();
    for (final finding in _findings) {
      finding.dispose();
    }
    super.dispose();
  }

  Future<void> _post() async {
    setState(() {
      _posting = true;
      _note = null;
      _error = null;
    });
    try {
      final posted = await widget.model.postDraft(widget.draft);
      if (!mounted) return;
      setState(() {
        _posting = false;
        _note = posted.reviewURL == null || posted.reviewURL!.isEmpty
            ? 'Posted.'
            : 'Posted at ${posted.reviewURL}.';
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _posting = false;
        _error = describeFailure(error);
      });
    }
  }

  Future<void> _sendToAuthor() async {
    setState(() {
      _sending = true;
      _note = null;
      _error = null;
    });
    try {
      await widget.model.sendDraftToAuthor(widget.draft);
      if (!mounted) return;
      setState(() {
        _sending = false;
        _note = 'Sent to the agent that owns the pull request.';
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _sending = false;
        _error = describeFailure(error);
      });
    }
  }

  Future<void> _discard() async {
    setState(() => _error = null);
    try {
      await widget.model.discardDraft(widget.draft);
    } catch (error) {
      if (!mounted) return;
      setState(() => _error = describeFailure(error));
      return;
    }
    if (!mounted) return;
    widget.onClose();
  }

  void _enterEdit() {
    setState(() {
      _note = null;
      _error = null;
      _confirming = false;
      _editing = true;
      _resetFrom(widget.draft);
    });
  }

  void _cancelEdit() {
    setState(() {
      _editing = false;
      _note = null;
      _error = null;
      _resetFrom(widget.draft);
    });
  }

  void _removeFinding(_EditableFinding finding) {
    setState(() {
      _findings.remove(finding);
      _note = null;
      _error = null;
    });
    finding.dispose();
  }

  Future<void> _saveEdit() async {
    // The bridge refuses a finding without a title; say so here first, beside
    // the fields rather than after a round trip.
    if (_findings.any((finding) => finding.title.text.trim().isEmpty)) {
      setState(() {
        _note = null;
        _error = 'Every finding needs a title.';
      });
      return;
    }
    setState(() {
      _saving = true;
      _note = null;
      _error = null;
    });
    try {
      await widget.model.editDraft(
        widget.draft,
        findings: [
          for (final finding in _findings)
            Finding(
              id: finding.id,
              severity: finding.severity,
              path: finding.path,
              line: finding.line,
              title: finding.title.text.trim(),
              body: finding.body.text.trim().isEmpty
                  ? null
                  : finding.body.text.trim(),
              stepNode: finding.stepNode,
            ),
        ],
        summary: _summary.text,
      );
      if (!mounted) return;
      setState(() {
        _saving = false;
        _editing = false;
        _note = 'Saved. Nothing is posted until you post it.';
      });
    } catch (error) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = describeFailure(error);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final draft = widget.draft;
    // A draft that left 'draft' (posted, discarded, failed) is settled: Post,
    // Edit and Discard are no longer offered.
    final settled = draft.status != 'draft';
    final prurl = draft.prurl;
    final reviewURL = draft.reviewURL;
    final agentID = draft.agentID;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn('Back to the bot', onTap: widget.onClose),
        ),
        const SizedBox(height: Space.s16),
        Text(draft.title ?? 'Pull request #${draft.number}', style: e.title),
        const SizedBox(height: Space.s4),
        Text(
          '${draft.repoID} #${draft.number} · ${draft.status} · '
          '${widget.model.ageLabel(draft.createdAt)} ago',
          style: e.small.tint(e.muted),
        ),
        if (prurl != null && prurl.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Text(prurl, style: e.monoSmall.tint(e.muted)),
        ],
        if (reviewURL != null && reviewURL.isNotEmpty) ...[
          const SizedBox(height: Space.s4),
          Text(reviewURL, style: e.monoSmall.tint(e.muted)),
        ],
        const SizedBox(height: Space.s16),
        if (_editing)
          ..._editingFindings(context)
        else
          ..._readFindings(context),
        const SizedBox(height: Space.s16),
        if (_editing)
          Field.multiline(label: 'Summary', controller: _summary)
        else ...[
          Text('Summary', style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s4),
          Text(draft.summary, style: e.body),
        ],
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
            if (_editing) ...[
              Btn.primary(
                _saving ? 'Saving' : 'Save the edit',
                onTap: _saving ? null : _saveEdit,
              ),
              Btn('Cancel', onTap: _saving ? null : _cancelEdit),
            ] else ...[
              Btn.primary(
                _posting ? 'Posting' : 'Post',
                onTap: _posting || settled ? null : _post,
              ),
              Btn('Edit', onTap: settled ? null : _enterEdit),
              Btn(
                _sending ? 'Sending' : 'Send to the author’s agent',
                onTap: _sending ? null : _sendToAuthor,
              ),
              Btn(
                'Discard',
                onTap: settled || _confirming
                    ? null
                    : () => setState(() => _confirming = true),
              ),
              if (agentID != null &&
                  agentID.isNotEmpty &&
                  widget.onOpenAgent != null)
                Btn('Open agent', onTap: () => widget.onOpenAgent!(agentID)),
            ],
          ],
        ),
        if (_confirming && !_editing) ...[
          const SizedBox(height: Space.s16),
          ConfirmAction(
            question: 'Discard this review of #${draft.number}?',
            loss:
                'The findings and the summary are deleted. The pull request '
                'itself is unchanged.',
            confirmLabel: 'Discard it',
            onConfirm: _discard,
            onCancel: () => setState(() => _confirming = false),
          ),
        ],
      ],
    );
  }

  /// The findings as they stand, by severity, with no fields.
  List<Widget> _readFindings(BuildContext context) {
    final e = Ember.of(context);
    final draft = widget.draft;
    return [
      for (final severity in const ['blocking', 'should-fix', 'nit'])
        ..._findingsOf(context, severity, e),
      if (draft.findings.isEmpty)
        Text('No findings: the review found nothing to flag.', style: e.body),
    ];
  }

  /// One severity's findings, in the order the bridge listed them. A heading
  /// appears only when there is something under it.
  List<Widget> _findingsOf(BuildContext context, String severity, Ember e) {
    final findings = [
      for (final finding in widget.draft.findings)
        if (finding.severity == severity) finding,
    ];
    if (findings.isEmpty) return const [];
    return [
      Label(_severityName(severity), count: findings.length),
      const SizedBox(height: Space.s8),
      for (final finding in findings) ...[
        Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(finding.title, style: e.bodyStrong),
            if (finding.body != null && finding.body!.isNotEmpty) ...[
              const SizedBox(height: Space.s2),
              Text(finding.body!, style: e.small.tint(e.muted)),
            ],
            if (finding.path != null && finding.path!.isNotEmpty) ...[
              const SizedBox(height: Space.s2),
              Text(
                finding.line == null
                    ? finding.path!
                    : '${finding.path}:${finding.line}',
                style: e.monoSmall.tint(e.muted),
              ),
            ],
          ],
        ),
        const SizedBox(height: Space.s12),
      ],
    ];
  }

  /// The findings while the draft is being edited: each one's location,
  /// title, body, severity and a way to remove it.
  List<Widget> _editingFindings(BuildContext context) {
    final e = Ember.of(context);
    if (_findings.isEmpty) {
      return [
        Text(
          'All findings removed. Save to keep only the summary.',
          style: e.body,
        ),
        const SizedBox(height: Space.s12),
      ];
    }
    return [
      for (final finding in _findings) ...[
        if (finding.path != null && finding.path!.isNotEmpty) ...[
          Text(
            finding.line == null
                ? finding.path!
                : '${finding.path}:${finding.line}',
            style: e.monoSmall.tint(e.muted),
          ),
          const SizedBox(height: Space.s8),
        ],
        Field(label: 'Title', controller: finding.title),
        const SizedBox(height: Space.s12),
        Field.multiline(label: 'Body', controller: finding.body),
        const SizedBox(height: Space.s12),
        Text('Severity', style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s6),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            for (final (value, name) in const [
              ('blocking', 'Blocking'),
              ('should-fix', 'Should fix'),
              ('nit', 'Nit'),
            ])
              Btn(
                name,
                selected: finding.severity == value,
                onTap: () => setState(() => finding.severity = value),
              ),
          ],
        ),
        const SizedBox(height: Space.s12),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Remove finding',
            onTap: _saving ? null : () => _removeFinding(finding),
          ),
        ),
        const SizedBox(height: Space.s20),
      ],
    ];
  }

  /// What a severity is called where a person reads it.
  static String _severityName(String severity) => switch (severity) {
    'blocking' => 'Blocking',
    'should-fix' => 'Should fix',
    'nit' => 'Nits',
    _ => severity,
  };
}
