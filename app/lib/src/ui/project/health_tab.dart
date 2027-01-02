import 'dart:async';

import '../../model/age.dart';
import '../../model/hooks_model.dart';
import '../../model/project_model.dart';
import '../kit/kit.dart';

/// A project's health (F6 decision 12): whether its verify gate can run, how
/// fresh its mirrors are, its retained workspaces, its trust and its workspace,
/// and the discovery report the person asks for.
///
/// Every check is a fact the bridge reported, in words: the report says what it
/// cannot read rather than drawing it as passing. Discovery never writes
/// anything, so it is a plain action on this tab and nothing else changes when
/// it runs (design-system.md §7).
class HealthTab extends StatelessWidget {
  const HealthTab({super.key, required this.model, this.state, this.now});

  final ProjectModel model;

  /// The tab's data state, when it is not ready (§7).
  final StateKind? state;

  /// What a relative age is measured against.
  final DateTime? now;

  @override
  Widget build(BuildContext context) {
    final state = this.state;
    if (state != null && state != StateKind.stale) {
      return _stateMessage(state);
    }
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        if (state == StateKind.stale) ...[
          StateMessage.stale(age: relativeAge(model.lastRead, _now)),
          const SizedBox(height: Space.s16),
        ],
        Label('Health'),
        const SizedBox(height: Space.s8),
        _health(context),
        const SizedBox(height: Space.s20),
        Label('Discovery'),
        const SizedBox(height: Space.s8),
        _discoveryHeader(context),
        if (model.discoveryError != null) ...[
          const SizedBox(height: Space.s8),
          Text(
            model.discoveryError!,
            style: Ember.of(context).small.tint(Ember.of(context).err),
          ),
        ],
        if (model.discovery != null) ...[
          const SizedBox(height: Space.s16),
          _report(context, model.discovery!),
        ],
      ],
    );
  }

  DateTime get _now => now ?? DateTime.now();

  /// The gate, the mirrors, the retained workspaces, the trust and the
  /// workspace, each a row of the kit's settings list.
  Widget _health(BuildContext context) {
    final health = model.health;
    if (health == null) {
      if (model.healthLoading) return const StateMessage.loading(lines: 4);
      final error = model.healthError;
      if (error != null) {
        return StateMessage.error(
          message: error,
          retry: StateAction('Read the health again', onTap: _loadHealth),
        );
      }
      return StateMessage.empty(
        message: 'The health has not been read yet.',
        action: StateAction('Read the health', onTap: _loadHealth),
      );
    }
    final gate = switch (health.gateRunnable) {
      'yes' => 'Runs on this project',
      'no' => 'The last verify was skipped: nothing to run',
      _ => 'No agent has verified yet',
    };
    final commands = [
      if (health.verifyBuild.trim().isNotEmpty)
        'build: ${health.verifyBuild.trim()}',
      if (health.verifyTest.trim().isNotEmpty)
        'test: ${health.verifyTest.trim()}',
    ];
    final workspace = health.workspace;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Rows([
          RowItem(
            name: 'Verify gate',
            description: commands.isEmpty
                ? 'What runs before a change is ready'
                : commands.join(' · '),
            value: gate,
          ),
          for (final mirror in health.mirrors)
            RowItem(
              name: 'Mirror ${mirror.repoID}',
              description: mirror.present
                  ? 'Fetched ${_age(mirror.ageSeconds)} ago'
                  : 'The repository has no mirror yet',
              value: mirror.present
                  ? (mirror.head.isEmpty ? 'Present' : mirror.head)
                  : 'Missing',
              mono: mirror.head.isNotEmpty,
            ),
          RowItem(
            name: 'Retained workspaces',
            description: health.orphans.isEmpty
                ? 'Every workspace belongs to an agent'
                : health.orphans.join(' · '),
            value: health.orphans.isEmpty ? 'None' : '${health.orphans.length}',
          ),
          RowItem(
            name: 'Folder trust',
            description: 'Whether this project may run its own config',
            value: _trustWord(health.trust),
          ),
          if (workspace != null)
            RowItem(
              name: 'Default workspace',
              description: _workspaceWords(workspace),
              value: workspace.resolves
                  ? (workspace.built ? 'Ready' : 'Not built')
                  : 'Does not resolve',
            ),
          RowItem(
            name: 'Forge connection',
            description: model.discovery == null
                ? 'Run discovery to check it'
                : 'The forge ${model.discovery!.forge} answered',
            value: model.discovery == null
                ? 'Not checked'
                : _statusWord(model.discovery!.status),
          ),
        ]),
        const SizedBox(height: Space.s16),
        _TrustSection(model: model),
      ],
    );
  }

  /// The discovery action and what it needs: a repository to probe.
  Widget _discoveryHeader(BuildContext context) {
    final e = Ember.of(context);
    if (model.repoID.isEmpty) {
      return Text(
        'Discovery needs a repository: wire one in the project\'s intake '
        'before it can check the forge.',
        style: e.small.tint(e.muted),
      );
    }
    if (model.discovering) {
      return Row(
        children: [
          Btn('Running discovery…'),
          const SizedBox(width: Space.s8),
          Flexible(
            child: Text(
              'Reading the checkout and the forge. Nothing is changed.',
              style: e.small.tint(e.muted),
            ),
          ),
        ],
      );
    }
    return Align(
      alignment: Alignment.centerLeft,
      child: Btn(
        model.discovery == null ? 'Run discovery' : 'Run discovery again',
        icon: Glyphs.arrow_clockwise,
        onTap: () => unawaited(model.runDiscovery()),
      ),
    );
  }

  /// The report: what was found, what is recommended and what is missing.
  Widget _report(BuildContext context, DiscoveryView report) {
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label('Discovery report', count: report.capabilities.length),
        const SizedBox(height: Space.s8),
        Rows([
          RowItem(
            name: 'Status',
            description: report.error.isEmpty
                ? 'What the probe found'
                : report.error,
            value: _statusWord(report.status),
          ),
          RowItem(
            name: 'Checkout',
            description: report.branch.isEmpty
                ? 'No branch was read'
                : 'On ${report.branch}',
            value: report.revision.isEmpty
                ? 'Unknown'
                : _short(report.revision),
            mono: report.revision.isNotEmpty,
          ),
          if (report.worktreePath.isNotEmpty)
            RowItem(
              name: 'Linked checkout',
              description: report.worktreePath,
              value: report.worktreeDirty ? 'Dirty' : 'Clean',
              mono: true,
            ),
          for (final row in report.capabilities)
            RowItem(
              name: row.name,
              description: row.description,
              value: row.value,
            ),
        ]),
        if (report.recommended.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Recommended', count: report.recommended.length),
          const SizedBox(height: Space.s8),
          Rows([
            for (final row in report.recommended)
              RowItem(
                name: row.name,
                description: row.description,
                value: row.value,
                mono: true,
              ),
          ]),
        ],
        if (report.facts.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Found', count: report.facts.length),
          const SizedBox(height: Space.s8),
          Rows([
            for (final row in report.facts)
              RowItem(
                name: row.name,
                description: row.description,
                value: row.value,
              ),
          ]),
        ],
        if (report.gaps.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          Label('Gaps', count: report.gaps.length),
          const SizedBox(height: Space.s8),
          Rows([
            for (final row in report.gaps)
              RowItem(
                name: row.name,
                description: row.description,
                value: row.value,
              ),
          ]),
        ],
      ],
    );
  }

  void _loadHealth() {
    unawaited(model.loadHealth());
    unawaited(model.loadTrust());
  }

  static String _statusWord(String status) =>
      status.trim().isEmpty ? 'Unknown' : status.trim();

  static String _trustWord(String trust) => switch (trust) {
    'trusted' => 'Trusted',
    'untrusted' => 'Not trusted',
    'na' => 'Not applicable',
    // The host did not report the engine's answer. That is not "not trusted":
    // nobody could ask, so the row says so and the remedy is the host.
    'unavailable' => 'Unavailable, not reported by the host',
    _ => trust,
  };

  static String _workspaceWords(ProjectWorkspaceHealth workspace) {
    if (!workspace.resolves) {
      return workspace.error.isEmpty ? 'It does not resolve' : workspace.error;
    }
    return workspace.built
        ? '${workspace.ref} resolves and is built'
        : '${workspace.ref} resolves, not built yet';
  }

  /// A digest short enough for a row.
  static String _short(String hash) =>
      hash.length <= 8 ? hash : hash.substring(0, 8);

  /// An age from seconds, as the design system writes durations.
  static String _age(int seconds) {
    if (seconds < 90) return '${seconds}s';
    if (seconds < 5400) return '${(seconds / 60).round()}m';
    if (seconds < 172800) return '${(seconds / 3600).round()}h';
    return '${(seconds / 86400).round()}d';
  }

  Widget _stateMessage(StateKind state) {
    final retry = StateAction('Read the health again', onTap: _loadHealth);
    return switch (state) {
      StateKind.loading => const StateMessage.loading(lines: 4),
      StateKind.empty => StateMessage.empty(
        message: 'Nothing has been read about this project yet.',
        action: retry,
      ),
      StateKind.error => StateMessage.error(
        message: model.healthError ?? 'The health could not be read.',
        retry: retry,
      ),
      StateKind.unauthorized => const StateMessage.unauthorized(),
      StateKind.unavailable => StateMessage.unavailable(
        host: model.name,
        lastSeen: relativeAge(model.lastRead, _now),
        action: retry,
      ),
      StateKind.stale => StateMessage.stale(
        age: relativeAge(model.lastRead, _now),
      ),
      StateKind.planned => StateMessage.planned(
        name: 'Project health',
        note: 'Not built yet',
      ),
    };
  }
}

/// The owner's folder-trust review beside the Healthy tab's trust row: the
/// files the revision covers, the project's executable hooks and the
/// permanent decision. Session-only trust stays with the terminal that made
/// it, so it is never offered here.
class _TrustSection extends StatelessWidget {
  const _TrustSection({required this.model});

  final ProjectModel model;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return AnimatedBuilder(
      animation: model,
      builder: (context, _) {
        final review = model.trustReview;
        if (review == null) {
          if (model.trustBusy) return const StateMessage.loading(lines: 2);
          if (model.trustError != null) {
            return StateMessage.error(
              message: model.trustError!,
              retry: StateAction(
                'Read the review again',
                onTap: () => unawaited(model.loadTrust()),
              ),
            );
          }
          return Text(
            'This host does not offer folder-trust decisions from Studio. '
            'Use the terminal on the host that owns this project.',
            style: e.small.tint(e.muted),
          );
        }
        final unavailable = review['unavailable'];
        if (unavailable is String && unavailable.trim().isNotEmpty) {
          return StateMessage.unreadable(
            what: 'Folder trust',
            reason: unavailable.trim(),
            action: StateAction(
              'Read the review again',
              onTap: () => unawaited(model.loadTrust()),
            ),
          );
        }
        // Hook scripts live outside the project config, so a script edit
        // changes a hook's fingerprint while the project fingerprint and
        // state stay the same. The key carries every hook identity and
        // fingerprint so a refreshed review always resets the choices,
        // never approving changed bytes unseen.
        final hooksKey = model.trustHooks
            .map(
              (h) =>
                  '${h.source}:${h.id}:${h.fingerprint ?? ''}:'
                  '${h.approval ?? ''}:${h.state}',
            )
            .join(',');
        final key =
            '${review['project']}|${review['fingerprint']}|'
            '${review['stale']}|${review['state']}|$hooksKey';
        return KeyedSubtree(
          key: ValueKey(key),
          child: _TrustReview(model: model, review: review),
        );
      },
    );
  }
}

class _TrustReview extends StatefulWidget {
  const _TrustReview({required this.model, required this.review});

  final ProjectModel model;
  final Map<String, dynamic> review;

  @override
  State<_TrustReview> createState() => _TrustReviewState();
}

class _TrustReviewState extends State<_TrustReview> {
  /// The executable-hooks master starts unchecked: trusting a project never
  /// implies consent for its commands.
  bool _hooksEnabled = false;

  /// The hooks explicitly chosen for approval. Already-approved hooks start
  /// ticked, so unticking one means decline rather than "keep unchanged".
  final _selected = <String>{};

  /// One-shot: stored approvals are shown as chosen the first time the master
  /// is switched on, so toggling it off and on keeps an explicit decline.
  bool _seededApprovalsOnEnable = false;

  @override
  void initState() {
    super.initState();
    for (final hook in widget.model.trustHooks) {
      if (_reviewable(hook) && _keepsApproval(hook)) {
        _selected.add(_key(hook));
      }
    }
  }

  static String _key(HookInfo hook) => '${hook.source}:${hook.id}';

  static String _name(HookInfo hook) {
    final name = hook.definition.name?.trim() ?? '';
    return name.isNotEmpty ? name : hook.id;
  }

  static String _word(Object? state) => switch (state) {
    'trusted' => 'Trusted',
    'untrusted' => 'Not trusted',
    'na' => 'Not applicable',
    'unavailable' => 'Unavailable',
    _ => '${state ?? ''}',
  };

  static bool _reviewable(HookInfo hook) =>
      (hook.fingerprint ?? '').trim().isNotEmpty;

  static bool _placeholder(HookInfo hook) =>
      hook.source.trim().isEmpty && hook.id.trim().isEmpty;

  static String _approval(HookInfo hook) =>
      (hook.approval ?? '').trim().toLowerCase();

  /// An unchanged approval (or a previously approved hook whose script is
  /// unavailable) keeps its stored consent while the hooks master is off:
  /// emitting `decline` for it would revoke consent the owner never changed.
  /// With the master on, it starts ticked and unticking it declines it.
  static bool _keepsApproval(HookInfo hook) {
    final approval = _approval(hook);
    return approval == 'approved' || approval == 'unavailable';
  }

  Future<void> _decide(bool permanent) async {
    if (permanent) {
      // A hook whose command or script cannot be inspected carries no
      // fingerprint, and the host rejects any selection that has one. Omit
      // it from the batch: it stays unapproved and never blocks trusting the
      // project forever.
      //
      // Duplicate (source, id) entries are one identity to the host, which
      // rejects a batch naming the same hook twice. Keep the last occurrence,
      // matching the host's own by-key map.
      final byKey = <String, HookInfo>{};
      for (final hook in widget.model.trustHooks) {
        if (_reviewable(hook)) byKey[_key(hook)] = hook;
      }
      final selections = <HookSelection>[];
      for (final hook in byKey.values) {
        // With the master off, an unchanged approval is left as it is (no
        // selection at all) rather than silently declined.
        if (!_hooksEnabled && _keepsApproval(hook)) continue;
        final selected = _hooksEnabled && _selected.contains(_key(hook));
        selections.add(
          HookSelection(
            source: hook.source,
            id: hook.id,
            fingerprint: hook.fingerprint!,
            decision: selected ? 'approve' : 'decline',
          ),
        );
      }
      await widget.model.decideTrust(true, selections);
    } else {
      await widget.model.decideTrust(false, const []);
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final model = widget.model;
    final review = widget.review;
    final rawFiles = review['files'];
    final files = [
      if (rawFiles is List)
        for (final value in rawFiles)
          if (value is Map<String, dynamic>)
            (
              path: value['path'] is String ? value['path'] as String : '',
              kind: value['kind'] is String ? value['kind'] as String : '',
              digest: value['sha256'] is String
                  ? value['sha256'] as String
                  : '',
            ),
    ];
    final placeholders = [
      for (final hook in model.trustHooks)
        if (_placeholder(hook)) hook,
    ];
    final namedHooks = [
      for (final hook in model.trustHooks)
        if (!_placeholder(hook)) hook,
    ];
    final reviewable = [
      for (final hook in namedHooks)
        if (_reviewable(hook)) hook,
    ];
    final uninspectable = [
      for (final hook in namedHooks)
        if (!_reviewable(hook)) hook,
    ];
    final busy = model.trustBusy;
    final fingerprint = review['fingerprint'] is String
        ? review['fingerprint'] as String
        : '';
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Label(
          'Folder trust · files',
          count: files.isEmpty ? null : files.length,
        ),
        const SizedBox(height: Space.s8),
        Rows([
          RowItem(
            name: 'Reviewed state',
            description: fingerprint.isEmpty
                ? 'No revision fingerprint was reported'
                : 'Fingerprint ${fingerprint.length > 12 ? fingerprint.substring(0, 12) : fingerprint}',
            value: _word(review['state']),
          ),
          for (final file in files)
            RowItem(
              name: file.path.isEmpty ? 'Unnamed file' : file.path,
              description: [
                if (file.kind.isNotEmpty) 'Kind ${file.kind}',
                file.digest.isEmpty
                    ? 'No digest reported'
                    : 'Digest ${file.digest.length > 12 ? file.digest.substring(0, 12) : file.digest}',
              ].join(' · '),
              value: 'Included',
              mono: true,
            ),
        ]),
        if (files.isEmpty) ...[
          const SizedBox(height: Space.s8),
          Text(
            'No project files are covered by this review.',
            style: e.small.tint(e.muted),
          ),
        ],
        if (model.trustHooks.isNotEmpty) ...[
          const SizedBox(height: Space.s16),
          if (namedHooks.isNotEmpty)
            Text(
              '${namedHooks.length} '
              '${namedHooks.length == 1 ? 'command' : 'commands'}: '
              '${namedHooks.map((h) {
                final event = (h.definition.event ?? '').trim();
                return event.isEmpty ? _name(h) : '${_name(h)}/$event';
              }).join(' · ')}',
              style: e.small.tint(e.muted),
            ),
          if (placeholders.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            Text(
              'Hook review unavailable: '
              '${placeholders.map((h) {
                final reason = (h.reason ?? '').trim();
                if (reason.isNotEmpty) return reason;
                final name = _name(h).trim();
                return name.isEmpty ? 'Unnamed hook' : name;
              }).join(' · ')}',
              style: e.small.tint(e.warn),
            ),
          ],
          if (reviewable.isNotEmpty) ...[
            const SizedBox(height: Space.s12),
            OptionList(
              several: true,
              chosen: _hooksEnabled ? const {0} : const <int>{},
              onChoose: busy
                  ? null
                  : (_) => setState(() {
                      _hooksEnabled = !_hooksEnabled;
                      if (_hooksEnabled && !_seededApprovalsOnEnable) {
                        _seededApprovalsOnEnable = true;
                        // Show stored approvals as chosen, so leaving one
                        // unticked is read as a decline rather than silently
                        // keeping consent the owner no longer sees.
                        for (final hook in reviewable) {
                          if (_keepsApproval(hook)) _selected.add(_key(hook));
                        }
                      }
                    }),
              options: [
                const OptionItem(
                  "Enable this project's executable hooks",
                  description:
                      'Off unless you select commands below. Trusting the '
                      'project alone leaves them disabled.',
                ),
              ],
            ),
            if (_hooksEnabled) ...[
              const SizedBox(height: Space.s12),
              Wrap(
                spacing: Space.s8,
                runSpacing: Space.s8,
                children: [
                  Btn(
                    'Select all',
                    onTap: busy
                        ? null
                        : () => setState(
                            () => _selected.addAll(reviewable.map(_key)),
                          ),
                  ),
                  Btn(
                    'Select none',
                    onTap: busy ? null : () => setState(_selected.clear),
                  ),
                ],
              ),
              const SizedBox(height: Space.s8),
              OptionList(
                several: true,
                chosen: {
                  for (final (i, hook) in reviewable.indexed)
                    if (_selected.contains(_key(hook))) i,
                },
                onChoose: busy
                    ? null
                    : (index) {
                        final hook = reviewable[index];
                        setState(() {
                          if (!_selected.remove(_key(hook))) {
                            _selected.add(_key(hook));
                          }
                        });
                      },
                options: [
                  for (final hook in reviewable)
                    OptionItem(
                      _name(hook),
                      description: [
                        '${hook.source} · ${hook.definition.event ?? ''}',
                        if ((hook.approval ?? '').trim().isNotEmpty)
                          'approval ${hook.approval!.trim()}',
                        'access ${(hook.definition.dataAccess ?? '').trim().isNotEmpty ? hook.definition.dataAccess!.trim() : 'summary'}',
                        'policy ${(hook.definition.onError ?? '').trim().isNotEmpty ? hook.definition.onError!.trim() : 'warn'}',
                        if ((hook.definition.command ?? '').trim().isNotEmpty)
                          'command ${hook.definition.command!.trim()}'
                        else if ((hook.scriptPath ?? '').trim().isNotEmpty)
                          'script ${hook.scriptPath!.trim()}',
                        if ((hook.workingDirectory ?? '').trim().isNotEmpty)
                          'cwd ${hook.workingDirectory!.trim()}',
                      ].join(' · '),
                    ),
                ],
              ),
            ],
            const SizedBox(height: Space.s8),
            Text(
              'Reviewing a hook does not pin transitive imports, interpreters '
              'or tools its script calls.',
              style: e.small.tint(e.muted),
            ),
          ],
          if (uninspectable.isNotEmpty) ...[
            const SizedBox(height: Space.s8),
            Text(
              'Cannot be reviewed from Studio: '
              '${uninspectable.map(_name).join(' · ')}. '
              'Existing approvals keep their failure policy; hooks that were '
              'never approved stay off.',
              style: e.small.tint(e.warn),
            ),
          ],
        ],
        if (model.trustError != null) ...[
          const SizedBox(height: Space.s12),
          Text(model.trustError!, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s12),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          crossAxisAlignment: WrapCrossAlignment.center,
          children: [
            Btn.primary(
              'Trust permanently',
              reason: !model.trustDecidable
                  ? 'This host does not accept trust decisions'
                  : busy
                  ? 'Wait for the decision to finish'
                  : null,
              onTap: busy || !model.trustDecidable
                  ? null
                  : () => unawaited(_decide(true)),
            ),
            Btn(
              "Don't trust",
              reason: !model.trustDecidable
                  ? 'This host does not accept trust decisions'
                  : busy
                  ? 'Wait for the decision to finish'
                  : null,
              onTap: busy || !model.trustDecidable
                  ? null
                  : () => unawaited(_decide(false)),
            ),
            Text(
              busy
                  ? 'Saving the decision…'
                  : 'Terminal-only trust: use the terminal',
              style: e.small.tint(e.muted),
            ),
          ],
        ),
      ],
    );
  }
}
