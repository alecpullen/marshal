import 'dart:async';

import '../../model/project_friction_model.dart';
import '../kit/kit.dart';

/// Renders the project's read-only harness friction review (ML-09): a bounded
/// sample of the selected project's recent sessions, per-signal coverage and
/// recurrence, and inspectable examples opened from the project page.
///
/// It renders only: the model owns the review, its generations and the open
/// example read, and the view calls it. The selected project and host are
/// shown on the summary and in example detail.
class ProjectFrictionView extends StatefulWidget {
  const ProjectFrictionView({
    super.key,
    required this.model,
    required this.hostLabel,
    required this.projectLabel,
    this.state,
  });

  /// The host/project review this view draws.
  final ProjectFrictionModel model;

  /// The host the project is on, shown beside the project and in detail.
  final String hostLabel;

  /// The project's name, shown beside the host.
  final String projectLabel;

  /// The data state, when it is not ready (§7): the screen registry pumps each
  /// state through this.
  final StateKind? state;

  @override
  State<ProjectFrictionView> createState() => _ProjectFrictionViewState();
}

class _ProjectFrictionViewState extends State<ProjectFrictionView> {
  @override
  void initState() {
    super.initState();
    widget.model.addListener(_changed);
    // Opening the view runs the review on demand.
    unawaited(widget.model.refresh());
  }

  @override
  void didUpdateWidget(ProjectFrictionView oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.model != widget.model) {
      oldWidget.model.removeListener(_changed);
      widget.model.addListener(_changed);
      unawaited(widget.model.refresh());
    }
  }

  @override
  void dispose() {
    widget.model.removeListener(_changed);
    super.dispose();
  }

  void _changed() {
    if (!mounted) return;
    setState(() {});
  }

  void _refresh() {
    unawaited(widget.model.refresh());
  }

  void _inspect(FrictionRef ref) {
    unawaited(widget.model.inspect(ref));
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return SingleChildScrollView(
      padding: const EdgeInsets.all(Space.s16),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text('Review harness friction', style: e.bodyStrong),
                    const SizedBox(height: Space.s2),
                    Text(
                      '${widget.projectLabel} · ${widget.hostLabel}',
                      style: e.small.tint(e.muted),
                    ),
                  ],
                ),
              ),
              const SizedBox(width: Space.s8),
              Btn('Refresh', onTap: _refresh),
            ],
          ),
          const SizedBox(height: Space.s12),
          _body(context, widget.model),
        ],
      ),
    );
  }

  Widget _body(BuildContext context, ProjectFrictionModel m) {
    final forced = widget.state;
    if (forced != null) return _stateMessage(forced);
    if (m.accessDenied) {
      return StateMessage.unreadable(
        what: 'Harness friction review',
        reason:
            'Access denied for this project on ${widget.hostLabel}. You no '
            'longer have access to its saved reports.',
      );
    }
    if (m.featureUnavailable) {
      return StateMessage.unreadable(
        what: 'Harness friction review',
        reason:
            'Not available on ${widget.hostLabel}: this host does not support '
            'reviewing saved postmortems.',
      );
    }
    if (m.disconnected) {
      return StateMessage.unreadable(
        what: 'The connection to ${widget.hostLabel}',
        reason:
            'Disconnected. The connection closed; the review was hidden until '
            'a fresh review succeeds.',
        action: StateAction('Try again', onTap: _refresh),
      );
    }
    if (m.reviewFailure != null) {
      return StateMessage.error(
        message: m.reviewFailure!,
        retry: StateAction('Try again', onTap: _refresh),
      );
    }
    if (m.detail != null ||
        m.loadingDetail ||
        m.detailFailure != null ||
        m.sourceUnavailable) {
      return _detailView(context, m);
    }
    if (m.loadingReview || !m.started) {
      return const StateMessage.loading(lines: 3);
    }
    final review = m.review;
    if (review == null) {
      return StateMessage.error(
        message: 'The harness friction review failed.',
        retry: StateAction('Try again', onTap: _refresh),
      );
    }
    return _reviewView(context, review);
  }

  Widget _reviewView(BuildContext context, FrictionReview review) {
    final e = Ember.of(context);
    final partial =
        review.sampled > 0 &&
        review.buckets.any((bucket) => bucket.covered < review.sampled);
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Text(
          'Sampled ${review.sampled} recent transcripts · reviewed '
          '${review.reviewedAt}',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s8),
        if (partial) ...[
          Text(
            'Partial coverage — some sampled reports or sections were '
            'unavailable or unreadable.',
            style: e.small.tint(e.warn),
          ),
          const SizedBox(height: Space.s8),
        ],
        if (review.sampled == 0)
          StateMessage.empty(
            message: 'No accessible transcripts in this project to review.',
            action: StateAction('Refresh', onTap: _refresh),
          )
        else if (review.buckets.isEmpty)
          StateMessage.empty(
            message: 'No friction signals were reported for this project.',
            action: StateAction('Refresh', onTap: _refresh),
          )
        else
          for (final bucket in review.buckets) ...[
            _bucketView(context, review, bucket),
            const SizedBox(height: Space.s12),
          ],
      ],
    );
  }

  Widget _bucketView(
    BuildContext context,
    FrictionReview review,
    FrictionBucket bucket,
  ) {
    final e = Ember.of(context);
    final recurring = bucket.affected >= 2;
    final String verdict;
    if (bucket.covered < 2) {
      verdict = 'Insufficient evidence to assess recurrence.';
    } else if (recurring) {
      verdict =
          'Recurring: ${bucket.affected} affected transcripts, '
          '${bucket.occurrences} recorded occurrences.';
    } else if (bucket.affected == 1) {
      verdict =
          'No recurrence in the reports reviewed. 1 affected transcript, '
          '${bucket.occurrences} recorded occurrences.';
    } else {
      verdict = 'No recurrence in the reports reviewed.';
    }
    return Box(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Text(_signalLabel(bucket.signal), style: e.bodyStrong),
          const SizedBox(height: Space.s4),
          Text(
            '${bucket.covered} of ${review.sampled} sampled transcripts had '
            'usable evidence',
            style: e.small.tint(e.muted),
          ),
          const SizedBox(height: Space.s4),
          Text(verdict, style: recurring ? e.bodyStrong : e.body),
          if (recurring && bucket.examples.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            for (final example in bucket.examples) ...[
              Row(
                children: [
                  Expanded(
                    child: Text(
                      'Transcript ${example.sessionID}',
                      style: e.small.tint(e.muted),
                    ),
                  ),
                  const SizedBox(width: Space.s8),
                  Btn('Inspect', onTap: () => _inspect(example)),
                ],
              ),
              const SizedBox(height: Space.s4),
            ],
          ],
        ],
      ),
    );
  }

  Widget _detailView(BuildContext context, ProjectFrictionModel m) {
    final e = Ember.of(context);
    final d = m.detail;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Align(
          alignment: Alignment.centerLeft,
          child: Btn(
            'Back to review',
            icon: Glyphs.arrow_left,
            onTap: m.closeDetail,
          ),
        ),
        const SizedBox(height: Space.s8),
        Text(
          '${widget.projectLabel} · ${widget.hostLabel}',
          style: e.small.tint(e.muted),
        ),
        const SizedBox(height: Space.s8),
        if (m.loadingDetail) const StateMessage.loading(lines: 3),
        if (m.detailFailure != null)
          StateMessage.error(
            message: m.detailFailure!,
            retry: StateAction(
              'Try again',
              onTap: () {
                final ref = m.detailRef;
                if (ref != null) _inspect(ref);
              },
            ),
          ),
        if (m.sourceUnavailable)
          StateMessage.unreadable(
            what: 'Source',
            reason:
                'Source unavailable: that saved report revision or entry is '
                'no longer available. Run a fresh review to recalculate the '
                'summary.',
            action: StateAction('Fresh review', onTap: _refresh),
          ),
        if (d != null)
          Box(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.stretch,
              children: [
                Text('Transcript ${d.sessionID ?? ''}', style: e.bodyStrong),
                const SizedBox(height: Space.s4),
                Text(
                  'Reported ${d.reportedAt ?? ''}',
                  style: e.small.tint(e.muted),
                ),
                const SizedBox(height: Space.s4),
                Text(
                  'Signal: ${_signalLabel(d.signal)}',
                  style: e.small.tint(e.muted),
                ),
                const SizedBox(height: Space.s4),
                Text('Recorded occurrences: ${d.count ?? 0}', style: e.small),
                if (d.detail != null && d.detail!.isNotEmpty) ...[
                  const SizedBox(height: Space.s8),
                  Text(d.detail!, style: e.body),
                ],
                if (d.tool != null && d.tool!.isNotEmpty) ...[
                  const SizedBox(height: Space.s8),
                  Text('Tool: ${d.tool}', style: e.body),
                ],
                if (d.finishReason != null && d.finishReason!.isNotEmpty) ...[
                  const SizedBox(height: Space.s8),
                  Text('Finish reason: ${d.finishReason}', style: e.body),
                ],
              ],
            ),
          ),
      ],
    );
  }

  static String _signalLabel(String? signal) => switch (signal) {
    'tool_call_parse_failure' => 'Tool-call parse failures',
    'tool_call_output_limit' => 'Tool calls at the model output limit',
    null => 'Unknown signal',
    _ => signal,
  };

  Widget _stateMessage(StateKind kind) {
    final retry = StateAction('Try again', onTap: _refresh);
    return switch (kind) {
      StateKind.loading => const StateMessage.loading(lines: 3),
      StateKind.empty => StateMessage.empty(
        message: 'No accessible transcripts in this project to review.',
        action: retry,
      ),
      StateKind.stale => const StateMessage.stale(age: '4m'),
      StateKind.error => StateMessage.error(
        message: 'The harness friction review could not be read.',
        retry: retry,
      ),
      StateKind.unavailable => StateMessage.unavailable(
        host: widget.hostLabel,
        lastSeen: '4m',
        action: retry,
      ),
      StateKind.unauthorized => StateMessage.unauthorized(
        host: widget.hostLabel,
      ),
      StateKind.planned => const StateMessage.planned(
        name: 'Harness friction review',
        note: 'Not built yet',
      ),
    };
  }
}
