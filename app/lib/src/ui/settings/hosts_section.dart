import 'dart:async';

import '../../model/age.dart';
import '../../model/fleet_store.dart'
    show HostTunnel, HostView, describeFailure;
import '../../model/hosts_model.dart';
import '../../model/place.dart';
import '../kit/kit.dart';
import '../sections/section_page.dart';
import 'preview_capability.dart';

/// Settings' Hosts section (F7 decision 7): every host discovery found, with
/// its kind, what this app can reach of it and when it was last heard from.
///
/// A host is named in `fleet.toml` and found by discovery. A host is added
/// here, and a server profile removed here, in either build: the commands run
/// on the daemon this app is attached to, which is the one that keeps the
/// tunnels (one-daemon D15). A build with no daemon to add through keeps the
/// row and marks it planned.
class HostsSection extends StatelessWidget {
  const HostsSection({
    super.key,
    required this.model,
    this.state,
    this.now,
    this.onOpenWork,
  });

  final HostsModel model;

  /// The state the shell knows, when it knows more than the model does.
  final StateKind? state;

  /// The clock the last contacts are read against.
  final DateTime? now;

  /// Opens the work a blocker names — an existing session, approval or Factory
  /// item — on the host that owns it. Null in a build that hands the section no
  /// way to leave it, which draws the blocker as a fact rather than a link.
  final void Function(Place place)? onOpenWork;

  @override
  Widget build(BuildContext context) {
    final clock = now ?? DateTime.now();
    return SectionPage<HostView>(
      title: 'Hosts',
      subtitle: 'Where Marshal runs, and what this app can reach of each',
      model: model,
      state: state,
      readOnly: true,
      emptyMessage: 'No host has answered yet.',
      row: (host, onTap) {
        // A build staged, a drain underway or activation needing attention is
        // said on the row itself, so the list a person scans is where the
        // update is noticed (durable-restart-drain § Marshal Studio).
        final update = _updateWords(model.drainFor(host.name), clock);
        return RowItem(
          name: host.name,
          description: update == null
              ? _kind(host)
              : '${_kind(host)} · $update',
          value: host.reachWords(clock),
          onTap: onTap,
        );
      },
      footer: [
        // Previews are the daemon's, not one host's: what a link it issues
        // would open on this device, and what sets one up when nothing would
        // (plan 2, task 2).
        PreviewCapabilityRow(capability: model.preview),
        Rows([
          if (model.canAdd)
            RowItem(
              name: 'Add a host',
              description: _addDescription,
              onTap: () => _add(context),
            )
          else
            RowItem.planned(name: 'Add a host', description: _addDescription),
          // A host by its address is this device's own: it is kept in the
          // Studio's preferences, not in the daemon's fleet file, so it is
          // offered wherever a store exists (native apps D1).
          if (model.canAddUrl)
            RowItem(
              name: 'Add a host by its address',
              description: _addUrlDescription,
              onTap: () => _addUrl(context),
            )
          else
            RowItem.planned(
              name: 'Add a host by its address',
              description: _addUrlDescription,
            ),
        ]),
      ],
      detail: (context, host) => HostDetail(
        model: model,
        host: host,
        now: clock,
        onOpenWork: onOpenWork,
      ),
    );
  }

  /// What the add row says the host is: another machine's daemon, which the
  /// daemon this app is attached to reaches over SSH. It reads the same in
  /// both builds, and where there is no daemon to add through.
  static const _addDescription =
      'Another machine\'s daemon, reached over SSH from the machine this '
      'daemon runs on';

  /// What the address add row says: a daemon reached the way a browser on the
  /// same network reaches it, at the URL its proxy publishes (native apps D1).
  static const _addUrlDescription =
      'A daemon at the address its proxy publishes, reached over HTTPS the way '
      'a browser on the same network reaches it';

  /// Adds a host: its name and the SSH destination it is reached at. A draft
  /// that holds anything counts for the shell's guard while the sheet is open
  /// (design-system.md §9).
  Future<void> _add(BuildContext context) async {
    await Sheet.show<void>(
      context,
      Sheet(
        title: 'Add a host',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: HostForm(model: model),
      ),
    );
    model.draftChanged(null);
  }

  /// Adds a host by the address its proxy publishes: its name and that
  /// address, read before anything is kept (native apps D1, D2).
  Future<void> _addUrl(BuildContext context) async {
    await Sheet.show<void>(
      context,
      Sheet(
        title: 'Add a host by its address',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: HostUrlForm(model: model),
      ),
    );
    model.draftChanged(null);
  }

  /// The host's daemon update in one line for its row — a build staged, a
  /// drain underway, or the outcome that asks for attention — or null when the
  /// host reports nothing worth a row of its own.
  ///
  /// A host that stopped answering keeps what it last reported, and the row
  /// says so: the phase is what was last seen, never a claim about what the
  /// host is doing now (durable-restart-drain: silence is not an answer).
  static String? _updateWords(HostDrain drain, DateTime now) {
    final words = _reportedWords(drain);
    if (words == null || drain.reachable) return words;
    final at = drain.confirmedAt;
    return at == null
        ? '$words, as last reported'
        : '$words, as last reported ${relativeAge(at, now)} ago';
  }

  /// What the host last reported, in a row's words.
  static String? _reportedWords(HostDrain drain) {
    final legacy = drain.legacy;
    final status = drain.status;
    final waiting = legacy?.waitingFor?.trim() ?? '';
    if (status == null) {
      if (waiting.isNotEmpty) return 'Restart waiting for $waiting';
      if (legacy != null) return 'Restart waiting';
      return null;
    }
    final staging = status.staged;
    return switch (status.phase) {
      DrainPhase.drainPhaseInstalling => 'Preparing to drain',
      DrainPhase.drainPhaseDraining => 'Draining',
      DrainPhase.drainPhaseTargetChanged => 'A different build was staged',
      DrainPhase.drainPhaseWithdrawing => 'Withdrawing the restart',
      DrainPhase.drainPhaseWithdrawn => 'Restart withdrawn',
      DrainPhase.drainPhaseActivating => 'Activating the new build',
      DrainPhase.drainPhaseActive => 'Update active',
      DrainPhase.drainPhaseFailed => 'Update failed',
      DrainPhase.drainPhaseOverridden => 'Restart overridden',
      _ => staging == null ? null : '${_versionOf(staging)} staged',
    };
  }

  /// A pair's version, or "a build that names none": a pair that exits before
  /// it opens its socket still has an identity, and that is what a failure
  /// names.
  static String _versionOf(DrainPair pair) => _versionWords(pair);

  /// What the host is, in one line: a local daemon, a host reached over SSH,
  /// a daemon reached at an address its proxy publishes, or a page's own host
  /// — and a forwarded one says where it is reached through, and where to
  /// (spec D23, native apps D1).
  static String _kind(HostView host) {
    if (host.kind.name == 'local') return 'A local daemon, on this machine';
    final url = host.url;
    if (url != null) return 'Over HTTPS at ${url.toString()}';
    final destination = host.destination;
    final via = host.via;
    if (via != null) {
      return destination == null
          ? 'Through $via'
          : 'Through $via, over SSH to $destination';
    }
    if (destination != null) return 'Over SSH to $destination';
    return 'The daemon that served this page';
  }
}

/// What the add sheet holds (spec D6): the host's name, and the SSH
/// destination it is reached at — `you@machine`, or a Host from
/// `~/.ssh/config`.
///
/// A failed add keeps the fields and says why under them.
class HostForm extends StatefulWidget {
  const HostForm({super.key, required this.model, this.initialFailure});

  final HostsModel model;

  /// A failure shown under the fields before anything is submitted: what the
  /// caller already knows, or a fixture's.
  final String? initialFailure;

  @override
  State<HostForm> createState() => _HostFormState();
}

class _HostFormState extends State<HostForm> {
  final _name = TextEditingController();
  final _destination = TextEditingController();
  final _marshal = TextEditingController();
  String? _failure;
  bool _adding = false;

  @override
  void initState() {
    super.initState();
    _failure = widget.initialFailure;
  }

  @override
  void dispose() {
    _name.dispose();
    _destination.dispose();
    _marshal.dispose();
    super.dispose();
  }

  HostDraft get _draft => HostDraft(
    name: _name.text,
    destination: _destination.text,
    marshal: _marshal.text,
  );

  void _changed(String _) {
    widget.model.draftChanged(_draft);
    if (_failure != null) setState(() => _failure = null);
  }

  Future<void> _add() async {
    setState(() {
      _adding = true;
      _failure = null;
    });
    try {
      await widget.model.add(_draft);
      if (!mounted) return;
      Navigator.maybePop(context);
    } catch (failure) {
      if (!mounted) return;
      setState(() {
        _adding = false;
        _failure = describeFailure(failure);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final failure = _failure;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field(
          label: 'Name',
          hint: 'box',
          controller: _name,
          enabled: !_adding,
          onChanged: _changed,
        ),
        const SizedBox(height: Space.s16),
        Field(
          label: 'SSH destination',
          hint: 'you@machine, or a Host from ~/.ssh/config',
          controller: _destination,
          enabled: !_adding,
          onChanged: _changed,
          onSubmitted: (_) => _add(),
        ),
        const SizedBox(height: Space.s16),
        // Optional, and left empty for the host's own PATH. It is where
        // marshal lives on the other machine when that account cannot find
        // it, which is one of the failures the row beside the host names
        // (plan 2, task 2).
        Field(
          label: 'Remote marshal path (optional)',
          hint: '/path/to/marshal, or empty for the host\'s PATH',
          controller: _marshal,
          enabled: !_adding,
          onChanged: _changed,
          onSubmitted: (_) => _add(),
        ),
        if (failure != null) ...[
          const SizedBox(height: Space.s12),
          Text(failure, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s16),
        Align(
          alignment: Alignment.centerLeft,
          child: Btn.primary(
            _adding ? 'Adding' : 'Add',
            onTap: _adding ? null : _add,
          ),
        ),
      ],
    );
  }
}

/// What the address add sheet holds (native apps D1): the host's name, and the
/// address its proxy publishes — `https://box.tailnet.ts.net`, or the same with
/// the path the proxy mounts it under.
///
/// Before anything is kept, the form reads `GET /api/daemon` at that address
/// (D2): "Check the address" shows the daemon that answered and its version, or
/// the reason nothing usable did, and Add repeats that read, so a host is never
/// saved at an address nothing has answered on. A failed add keeps the fields
/// and says why under them.
class HostUrlForm extends StatefulWidget {
  const HostUrlForm({
    super.key,
    required this.model,
    this.initialFailure,
    this.onAdded,
  });

  final HostsModel model;

  /// A failure shown under the fields before anything is submitted: what the
  /// caller already knows, or a fixture's.
  final String? initialFailure;

  /// Called after a host answered and was kept. The sheet this form is usually
  /// in closes itself; the phone's first run stands the form alone and uses
  /// this to open the Studio on the host it just added (native apps D6).
  final VoidCallback? onAdded;

  @override
  State<HostUrlForm> createState() => _HostUrlFormState();
}

class _HostUrlFormState extends State<HostUrlForm> {
  final _name = TextEditingController();
  final _address = TextEditingController();
  String? _failure;

  /// What the address answered, once it has been read: the daemon's version
  /// and profile, in the words the read gives.
  String? _answer;
  bool _checking = false;
  bool _adding = false;

  @override
  void initState() {
    super.initState();
    _failure = widget.initialFailure;
  }

  @override
  void dispose() {
    _name.dispose();
    _address.dispose();
    super.dispose();
  }

  HostDraft get _draft => HostDraft(name: _name.text, url: _address.text);

  bool get _busy => _checking || _adding;

  void _changed(String _) {
    widget.model.draftChanged(_draft);
    if (_failure != null || _answer != null) {
      setState(() {
        _failure = null;
        _answer = null;
      });
    }
  }

  /// Reads the address, and shows what it answered or why nothing did.
  Future<void> _check() async {
    setState(() {
      _checking = true;
      _failure = null;
      _answer = null;
    });
    try {
      final answer = await widget.model.checkUrl(_draft);
      if (!mounted) return;
      setState(() {
        _checking = false;
        if (answer.ok) {
          _answer = _answerWords(answer);
        } else {
          _failure = answer.failure;
        }
      });
    } catch (failure) {
      if (!mounted) return;
      setState(() {
        _checking = false;
        _failure = describeFailure(failure);
      });
    }
  }

  Future<void> _add() async {
    setState(() {
      _adding = true;
      _failure = null;
      // A check that succeeded a moment ago is not this attempt's answer: left
      // in place it would sit above a new failure, contradicting it.
      _answer = null;
    });
    try {
      final answer = await widget.model.addUrl(_draft);
      if (!mounted) return;
      if (!answer.ok) {
        // Nothing was kept: the address is shown as it is, with what it
        // answered instead, so the person can correct it or leave it.
        setState(() {
          _adding = false;
          _failure = answer.failure;
        });
        return;
      }
      Navigator.maybePop(context);
      widget.onAdded?.call();
    } catch (failure) {
      if (!mounted) return;
      setState(() {
        _adding = false;
        _failure = describeFailure(failure);
      });
    }
  }

  /// What answered, as a person reads it: the daemon's version, and the profile
  /// it runs when it names one.
  static String _answerWords(UrlHostAnswer answer) {
    final profile = answer.profile.trim();
    return profile.isEmpty
        ? 'A Marshal ${answer.version} daemon answered.'
        : 'A Marshal ${answer.version} daemon answered, on profile $profile.';
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final failure = _failure;
    final answered = _answer;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Field(
          label: 'Name',
          hint: 'strix',
          controller: _name,
          enabled: !_busy,
          onChanged: _changed,
        ),
        const SizedBox(height: Space.s16),
        Field(
          label: 'Address',
          hint: 'https://box.tailnet.ts.net',
          controller: _address,
          enabled: !_busy,
          onChanged: _changed,
          onSubmitted: (_) => _add(),
        ),
        if (answered != null) ...[
          const SizedBox(height: Space.s12),
          Text(answered, style: e.small.tint(e.muted)),
        ],
        if (failure != null) ...[
          const SizedBox(height: Space.s12),
          Text(failure, style: e.small.tint(e.err)),
        ],
        const SizedBox(height: Space.s16),
        Wrap(
          spacing: Space.s8,
          runSpacing: Space.s8,
          children: [
            Btn(
              _checking ? 'Checking' : 'Check the address',
              onTap: _busy ? null : _check,
            ),
            Btn.primary(_adding ? 'Adding' : 'Add', onTap: _busy ? null : _add),
          ],
        ),
      ],
    );
  }
}

/// What a host is, and what a person can do about it: a server profile is
/// removed. The local daemon is never — it is this machine's, and its profile
/// is not the Studio's to write. Nothing here signs in: the operator's proxy
/// admits the page, and a refusal is cleared by reloading it (one-daemon D13).
class HostDetail extends StatefulWidget {
  const HostDetail({
    super.key,
    required this.model,
    required this.host,
    required this.now,
    this.onOpenWork,
  });

  final HostsModel model;
  final HostView host;
  final DateTime now;

  /// Opens the work a blocker names on the host that owns it. Null draws the
  /// blocker as a fact, because this build has nowhere to open it.
  final void Function(Place place)? onOpenWork;

  @override
  State<HostDetail> createState() => _HostDetailState();
}

class _HostDetailState extends State<HostDetail> {
  /// A removal's words, shown under the button that asked for it: a host
  /// that answered every request can still be refused a removal (an inline
  /// definition, a file whose mode went loose), and that refusal is the
  /// Studio's own, not the proxy's.
  String? _removeFailure;

  @override
  void initState() {
    super.initState();
    _readUpdate();
  }

  @override
  void didUpdateWidget(covariant HostDetail old) {
    super.didUpdateWidget(old);
    // A host switch is another daemon: what the last one reported says nothing
    // about this one, so the operation is read where it now is.
    if (old.host.name != widget.host.name) _readUpdate();
  }

  /// Reads the host's daemon update on opening its detail. It is done after the
  /// frame rather than in [initState] itself: the read starts by telling the
  /// model's listeners, and this widget is what they are building.
  void _readUpdate() {
    final model = widget.model;
    final name = widget.host.name;
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      unawaited(model.observeDrain(name));
    });
  }

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final host = widget.host;
    // The detail is the row the list holds now (the model follows the fleet),
    // so a host that left it — removed from another window, or forgotten by
    // the daemon — is said to be gone rather than drawn from what it was.
    if (!widget.model.items.any((held) => held.name == host.name)) {
      return StateMessage.empty(
        message: '${host.name} is no longer one of this daemon\'s hosts.',
        action: StateAction('Close', onTap: _close),
      );
    }
    final seen = host.lastContact;
    final server = host.kind.name != 'local';
    final destination = host.destination;
    final tunnel = host.tunnel;
    final removeFailure = _removeFailure;
    final enrolled = widget.model.enrolledAtFor(host.name);
    final problem = widget.model.problemFor(host.name);
    // A host is removed from where it came from: a fleet profile from the
    // daemon's `fleet.toml`, a host added by its address from this device's
    // own preferences (native apps D1). A build with no command runner and a
    // build with no preference store each offer only what they can do.
    final byUrl = widget.model.urlOf(host.name) != null;
    final canRemove = byUrl
        ? widget.model.canKeepUrl
        : server && widget.model.canAdd && destination != null;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _Fact('Kind', HostsSection._kind(host)),
        if (destination != null) _Fact('SSH', destination),
        // Enrollment is a fact about this machine's fleet file, and the tunnel
        // is a fact about the transport: a profile can be added while nothing
        // answers on it, and a tunnel can be live for a profile written long
        // ago. They are asked and answered separately (plan 2, task 2).
        if (widget.model.reported && enrolled != null)
          _Fact(
            'Enrolled',
            'In this daemon\'s fleet file since '
                '${relativeAge(enrolled, widget.now)} ago · '
                '${_stamp(enrolled)}',
          ),
        if (tunnel != null) _Fact('Tunnel', _tunnelWords(tunnel)),
        if (problem != null)
          _FactWidget('Why not', HostProblemLines(problem: problem))
        else if (tunnel != null && tunnel.lastError.isNotEmpty)
          _Fact('Last error', tunnel.lastError),
        _Fact('Reach', host.reachWords(widget.now)),
        _Fact(
          'Last contact',
          seen == null
              ? 'Never'
              : '${relativeAge(seen, widget.now)} ago · ${_stamp(seen)}',
        ),
        // The daemon update is a fact about this host like the ones over it,
        // and it is drawn where a person already looks for what a host is —
        // except in a build that cannot reach a host itself, which has no
        // update to read and so shows none (durable-restart-drain § Marshal
        // Studio).
        if (widget.model.drainClient != null)
          _FactWidget(
            'Daemon update',
            _DaemonUpdate(
              model: widget.model,
              host: host,
              now: widget.now,
              onOpenWork: widget.onOpenWork,
            ),
          ),
        const SizedBox(height: Space.s12),
        Text(
          host.live
              ? 'This host is answering: its agents, projects and asks are in '
                    'the fleet.'
              : 'This host is not answering now. Its agents and projects stay '
                    'where they were, marked with how long ago they were last '
                    'heard from.',
          style: e.small.tint(e.muted),
        ),
        // The affordance follows where the host comes from rather than the
        // host's kind: a fleet profile has a table in `fleet.toml` to delete,
        // and a host added by its address is this device's own (native apps
        // D1). A build that can do neither offers nothing.
        if (canRemove) ...[
          const SizedBox(height: Space.s16),
          Row(children: [Btn('Remove…', onTap: () => _remove(context))]),
          if (removeFailure != null) ...[
            const SizedBox(height: Space.s12),
            Text(removeFailure, style: e.small.tint(e.err)),
          ],
        ],
      ],
    );
  }

  /// The tunnel's state in words, with how long it has been in it when the
  /// daemon said when that changed: "live", "down 4m since", and so on.
  String _tunnelWords(HostTunnel tunnel) {
    final since = tunnel.since;
    if (since == null) return tunnel.state;
    return '${tunnel.state} since '
        '${relativeAge(since, widget.now)} ago';
  }

  /// Removes the profile, after the confirmation Access asks before a revoke:
  /// it names what is lost, and what keeps running.
  Future<void> _remove(BuildContext context) async {
    final host = widget.host;
    // Where this host came from decides what is lost: a fleet profile's table
    // is deleted on the daemon, and an address the person added is forgotten
    // here, on this device, with nothing on that machine touched (native apps
    // D1).
    final byUrl = widget.model.urlOf(host.name) != null;
    if (_removeFailure != null) setState(() => _removeFailure = null);
    // The sheet's navigator, taken before the first await: after it the
    // widget's context may be gone, and this is the pop that closes the
    // confirmation.
    final navigator = Navigator.of(context);
    final confirmed = await Sheet.show<bool>(
      context,
      Sheet(
        title: 'Remove ${host.name}?',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              byUrl
                  ? 'This app stops remembering the address and forgets the '
                        'host. Nothing on that machine changes, and its daemon '
                        'keeps running.'
                  : 'The Studio stops showing it, and this daemon deletes its '
                        'table from fleet.toml. Its own daemon keeps running.',
            ),
            const SizedBox(height: Space.s16),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn.primary(
                'Remove',
                onTap: () => Navigator.maybePop(context, true),
              ),
            ),
          ],
        ),
      ),
    );
    if (confirmed != true) return;
    try {
      await widget.model.remove(host.name);
    } catch (failure) {
      if (!mounted) return;
      setState(() => _removeFailure = describeFailure(failure));
      return;
    }
    // The row has gone from the list, and the detail with it, so this widget
    // may already be unmounted: the sheet is closed through the navigator
    // taken before the first await.
    widget.model.cancel();
    unawaited(navigator.maybePop());
  }

  void _close() {
    widget.model.cancel();
    unawaited(Navigator.of(context).maybePop());
  }

  /// The exact moment, in the tooltip's manner: a date and a time in UTC, so
  /// it reads the same wherever the window is.
  static String _stamp(DateTime at) => _stampIn(at);
}

/// One named fact of a host.
class _Fact extends StatelessWidget {
  const _Fact(this.term, this.meaning);

  final String term;
  final String meaning;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(term, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s2),
          Text(meaning, style: e.body),
        ],
      ),
    );
  }
}

/// One named fact of a host whose meaning is drawn rather than written as a
/// line: a problem, with its reason, its remedy and the tunnel's own words.
class _FactWidget extends StatelessWidget {
  const _FactWidget(this.term, this.child);

  final String term;
  final Widget child;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return Padding(
      padding: const EdgeInsets.only(bottom: Space.s12),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(term, style: e.small.tint(e.muted)),
          const SizedBox(height: Space.s2),
          child,
        ],
      ),
    );
  }
}

/// One host's daemon update (durable-restart-drain § Marshal Studio): the builds
/// it runs and has staged, where the operation stands, what still holds it, and
/// the one or two things this Studio may ask of a host that lets it.
///
/// Everything drawn here is the host's, read from that host: a read that has not
/// answered is loading, one that failed on a host that answers is an error, one
/// that failed on a host that does not is unreachability, and a host reporting
/// no operation and no staging is empty — never "nothing is draining", which
/// this panel cannot know.
class _DaemonUpdate extends StatelessWidget {
  const _DaemonUpdate({
    required this.model,
    required this.host,
    required this.now,
    this.onOpenWork,
  });

  final HostsModel model;
  final HostView host;

  /// The clock the host's observation is read against.
  final DateTime now;

  /// Opens the work a blocker names, on the host that owns it.
  final void Function(Place place)? onOpenWork;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    final drain = model.drainFor(host.name);
    final retry = StateAction(
      'Read the update again',
      onTap: () => model.observeDrain(host.name),
    );
    final status = drain.status;
    final legacy = drain.legacy;

    if (status == null && legacy == null) {
      final error = drain.error?.trim() ?? '';
      // Nothing has answered yet: the placeholders, which is what a read in
      // flight and a host never asked both are. Neither is an empty answer.
      if (error.isEmpty) {
        if (!drain.reachable || drain.reading) {
          return const StateMessage.loading(
            shape: LoadingShape.fields,
            lines: 3,
          );
        }
        if (drain.control != HostDrainControl.unavailable) {
          return StateMessage.empty(
            message: 'No update is staged on ${host.name}.',
            action: retry,
          );
        }
      } else if (host.live) {
        return StateMessage.error(message: error, retry: retry);
      } else {
        return StateMessage.unavailable(
          host: host.name,
          lastSeen: host.lastContact == null
              ? null
              : relativeAge(host.lastContact!, now),
          action: retry,
        );
      }
      return Text(
        'This host does not report a daemon update.',
        style: e.small.tint(e.muted),
      );
    }

    final children = <Widget>[];
    // A host that stopped answering keeps what it last reported, and says it
    // is no longer current: silence is never read as a fresh answer.
    if (!drain.reachable) {
      children.add(
        StateMessage.stale(
          age: drain.confirmedAt == null
              ? 'a while'
              : relativeAge(drain.confirmedAt!, now),
          detail: 'What this host last reported, before it stopped answering.',
        ),
      );
      children.add(const SizedBox(height: Space.s12));
    }
    if (status != null) {
      children.addAll(_facts(context, status, drain));
    } else if (legacy != null) {
      children.addAll(_legacy(context, legacy));
    }
    final conflict = drain.conflict?.trim() ?? '';
    if (conflict.isNotEmpty) {
      children.add(Text(conflict, style: e.small.tint(e.err)));
      children.add(const SizedBox(height: Space.s12));
    }
    children.addAll(_actions(context, drain));
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: children,
    );
  }

  /// The builds and the phase, the host's own words about where it stands, and
  /// the owners still holding activation.
  List<Widget> _facts(
    BuildContext context,
    DrainStatus status,
    HostDrain drain,
  ) {
    final rows = <RowItem>[
      if (status.running != null)
        RowItem(
          name: 'Running',
          description: 'The build this host serves now',
          value: _versionWords(status.running),
        ),
      if (status.staged != null)
        RowItem(
          name: 'Staged',
          description: 'A verified build waiting to be activated',
          value: _versionWords(status.staged),
        ),
      // A pair the newest operation asked for is only news when it is not also
      // the pair that is staged: otherwise one build would be listed twice.
      if (status.target != null && status.staged == null)
        RowItem(
          name: 'Target',
          description: 'The build the newest operation asked for',
          value: _versionWords(status.target),
        ),
    ];
    final reason = status.reason?.trim() ?? '';
    final next = status.action?.trim() ?? '';
    final observed = drain.confirmedAt;
    final kind = (status.kind ?? '').trim();
    final fullReason = (status.fullReason ?? '').trim();
    return [
      if (rows.isNotEmpty) ...[Rows(rows), const SizedBox(height: Space.s12)],
      _Fact('Phase', _phaseWords(status)),
      if (kind.isNotEmpty)
        _Fact(
          'Kind',
          kind == 'handover'
              ? 'Hand-over — the agents keep running for the next daemon'
              : 'Full drain — '
                    '${fullReason.isEmpty ? 'the agents finish before activation' : fullReason}',
        ),
      if (observed != null)
        _Fact(
          'Last observed',
          '${relativeAge(observed, now)} ago · ${_stampIn(observed)}',
        ),
      ..._timing(status),
      if (reason.isNotEmpty) _Fact('Why', reason),
      if (next.isNotEmpty) _Fact('Next', next),
      if (drain.blockers.isNotEmpty) ...[
        Label('Holding the restart', count: drain.blockers.length),
        const SizedBox(height: Space.s8),
        Rows([for (final blocker in drain.blockers) _blocker(blocker)]),
        const SizedBox(height: Space.s12),
      ],
      // The agents still on an older build, each with what holds its roll
      // back (fast restart, R4 decision 5). The roll holds no drain and no
      // admission: it is how an operator watches the agents move onto the new
      // build after a hand-over, so the list stands on its own and offers
      // nothing to press.
      if (drain.rolling.isNotEmpty) ...[
        Label(_rollingLabel(drain)),
        const SizedBox(height: Space.s8),
        Rows([for (final agent in drain.rolling) _rollingAgent(agent)]),
        const SizedBox(height: Space.s12),
      ],
    ];
  }

  /// The heading over the agents still on an older build: how many are moving
  /// to the build this daemon serves (fast restart, R4 decision 5).
  String _rollingLabel(HostDrain drain) {
    final n = drain.rolling.length;
    final version = drain.version?.trim() ?? '';
    final to = version.isEmpty ? 'the new build' : version;
    return '${n == 1 ? '1 agent' : '$n agents'} moving to $to';
  }

  /// One agent still on an older build: which agent it is, the build it runs,
  /// and why it has not rolled yet. A roll nothing holds says it moves at its
  /// next quiet moment, which is what the host reported by naming no wait.
  RowItem _rollingAgent(DaemonRolling agent) {
    final build = agent.build?.trim() ?? '';
    final waiting = agent.waiting?.trim() ?? '';
    return RowItem(
      name: agent.agentID,
      description: [
        if (waiting.isEmpty) 'moving at its next quiet moment' else waiting,
        if (build.isNotEmpty) 'on $build',
      ].join(' · '),
    );
  }

  /// How long this operation has waited and what it cost: when it was asked
  /// for, when it activated, and the work that held it longest (fast restart,
  /// R8). Each is drawn only when the record carries it, so a daemon older than
  /// the field shows none of them.
  List<Widget> _timing(DrainStatus status) {
    final requestedAt = status.requestedAt;
    final activatedAt = status.activatedAt;
    final longest = status.longestBlocker;
    final facts = <Widget>[
      if (requestedAt != null && requestedAt > 0)
        _Fact(
          'Requested',
          _whenWords(
            DateTime.fromMillisecondsSinceEpoch(requestedAt, isUtc: true),
          ),
        ),
      if (activatedAt != null && activatedAt > 0)
        _Fact(
          'Activated',
          _whenWords(
            DateTime.fromMillisecondsSinceEpoch(activatedAt, isUtc: true),
          ),
        ),
    ];
    final seconds = longest?.seconds ?? 0;
    if (longest != null && seconds > 0) {
      final name = (longest.name ?? '').trim();
      facts.add(
        _Fact(
          'Held longest',
          '${name.isEmpty ? 'the work' : name}, for ${_heldWords(seconds)}',
        ),
      );
    }
    return facts;
  }

  /// A moment in the panel's two ways: its exact time, and how long ago it was.
  String _whenWords(DateTime at) =>
      '${_stampIn(at)} · ${relativeAge(at, now)} ago';

  /// What an older daemon reports through its own restart field: the reason it
  /// is waiting, and the new build's failure when it refused one.
  List<Widget> _legacy(BuildContext context, DaemonRestart legacy) {
    final e = Ember.of(context);
    final waiting = legacy.waitingFor?.trim() ?? '';
    final reasons = [
      for (final reason in legacy.reasons)
        if (reason.trim().isNotEmpty) reason.trim(),
    ];
    final refused = legacy.refused?.trim() ?? '';
    return [
      Rows([
        RowItem(
          name: 'Restart',
          description: 'A restart this daemon is holding, as it reports it',
          value: waiting.isEmpty ? 'waiting' : waiting,
        ),
      ]),
      const SizedBox(height: Space.s12),
      for (final reason in reasons)
        Padding(
          padding: const EdgeInsets.only(bottom: Space.s4),
          child: Text(reason, style: e.small.tint(e.muted)),
        ),
      if (refused.isNotEmpty) ...[
        const SizedBox(height: Space.s4),
        Text(refused, style: e.small.tint(e.err)),
      ],
      const SizedBox(height: Space.s12),
    ];
  }

  /// The permitted actions, and what this Studio cannot do here.
  ///
  /// A host that drains without Studio control is read-only: the operator runs
  /// the command on the host itself. A host that advertises neither reports no
  /// update, and nothing is drawn for it above.
  List<Widget> _actions(BuildContext context, HostDrain drain) {
    final e = Ember.of(context);
    final status = drain.status;
    final operation = status?.operationID?.trim() ?? '';
    final staged = status?.staged;
    final asking = switch (drain.action) {
      HostDrainAction.starting =>
        'Asking ${host.name} to restart when its work finishes.',
      HostDrainAction.withdrawing =>
        'Asking ${host.name} to withdraw the restart.',
      HostDrainAction.yielding =>
        'Asking ${host.name} to pause the running turns.',
      HostDrainAction.unknown =>
        'The host has not said what became of the last request. Read it again '
            'before asking for anything else.',
      HostDrainAction.none => null,
    };
    final children = <Widget>[
      if (asking != null) ...[
        Text(asking, style: e.small.tint(e.muted)),
        const SizedBox(height: Space.s8),
      ],
    ];
    if (drain.control == HostDrainControl.readOnly) {
      children.addAll(_commands(context, drain));
      return children;
    }
    if (drain.control != HostDrainControl.permitted) return children;
    // One request at a time: while one is unconfirmed nothing else is asked.
    // An operation the host reports still under way is withdrawn rather than
    // restarted; a pair the host has staged is asked for whether or not an
    // earlier operation already reached its outcome, because the daemon
    // reports the settled operation and the newly staged pair independently
    // (durable-restart-drain § Marshal Studio).
    final idle = drain.action == HostDrainAction.none;
    final canRestart =
        idle && status != null && staged != null && !drain.pending;
    final canWithdraw =
        idle && status != null && operation.isNotEmpty && drain.pending;
    if (!canRestart && !canWithdraw) return children;
    children.add(
      Wrap(
        spacing: Space.s8,
        runSpacing: Space.s8,
        children: [
          if (canRestart)
            Btn(
              'Restart when work finishes',
              onTap: () => _restart(context, drain),
            ),
          if (canWithdraw)
            Btn('Withdraw restart', onTap: () => _withdraw(context, drain)),
        ],
      ),
    );
    return children;
  }

  /// What a host that does not let this Studio act is waiting for: the command
  /// its operator runs on that machine, in the kit's mono role because it is a
  /// command rather than prose.
  List<Widget> _commands(BuildContext context, HostDrain drain) {
    final e = Ember.of(context);
    final status = drain.status;
    final staged = status?.staged;
    final operation = status?.operationID?.trim() ?? '';
    final lines = <Widget>[
      Text(
        'This host reports its update but does not let this Studio ask for '
        'one. Run this on ${host.name}:',
        style: e.small.tint(e.muted),
      ),
    ];
    if (staged != null) {
      lines.add(
        Text(
          'marshal daemon restart --drain --target ${staged.id}',
          style: e.mono,
        ),
      );
    }
    if (operation.isNotEmpty && drain.pending) {
      lines.add(
        Text('marshal daemon restart --cancel-drain $operation', style: e.mono),
      );
    }
    return [const SizedBox(height: Space.s8), ...lines];
  }

  /// Asks for a restart of the staged pair, after a confirmation that names the
  /// host and both builds.
  Future<void> _restart(BuildContext context, HostDrain drain) async {
    final status = drain.status;
    final staged = status?.staged;
    final instance = drain.instanceId;
    if (status == null || staged == null || instance == null) return;
    final confirmed = await Sheet.show<bool>(
      context,
      Sheet(
        title: 'Restart ${host.name} when work finishes?',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              '${host.name} runs ${_versionWords(status.running)} now, and would '
              'run ${_versionWords(staged)} when its work finishes. A turn '
              'already doing work gets to finish, including the tool calls and '
              'answers it still needs; new work waits until the new build '
              'answers.',
            ),
            const SizedBox(height: Space.s16),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn.primary(
                'Restart when work finishes',
                onTap: () => Navigator.maybePop(context, true),
              ),
            ),
          ],
        ),
      ),
    );
    if (confirmed != true) return;
    // The confirmation was for the instance and the pair it named. A host that
    // has moved on since is read again rather than asked for what it no longer
    // holds.
    final current = model.drainFor(host.name);
    if (current.instanceId != instance ||
        current.status?.staged?.id != staged.id) {
      await model.observeDrain(host.name);
      return;
    }
    model.selectDrainTarget(host.name, staged.id);
    await model.startDrain(host.name);
  }

  /// Withdraws the operation this host recorded, after a confirmation that
  /// names that drain.
  Future<void> _withdraw(BuildContext context, HostDrain drain) async {
    final status = drain.status;
    final instance = drain.instanceId;
    final operation = status?.operationID?.trim() ?? '';
    if (status == null || instance == null || operation.isEmpty) return;
    final confirmed = await Sheet.show<bool>(
      context,
      Sheet(
        title: 'Withdraw the restart of ${host.name}?',
        actions: [Btn('Cancel', onTap: () => Navigator.maybePop(context))],
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Text(
              'Withdrawing $operation reopens ${host.name} to new work on '
              '${_versionWords(status.running)}. The staged build stays where '
              'the deployment left it, and another request asks for it again.',
            ),
            const SizedBox(height: Space.s16),
            Align(
              alignment: Alignment.centerLeft,
              child: Btn.primary(
                'Withdraw restart',
                onTap: () => Navigator.maybePop(context, true),
              ),
            ),
          ],
        ),
      ),
    );
    if (confirmed != true) return;
    final current = model.drainFor(host.name);
    if (current.instanceId != instance ||
        (current.status?.operationID ?? '') != operation) {
      await model.observeDrain(host.name);
      return;
    }
    await model.withdrawDrain(host.name);
  }

  /// One owner holding activation: who it is, what it still has, and — where
  /// the daemon names one — the work to open on this host.
  RowItem _blocker(DrainBlocker blocker) {
    final name = blocker.name?.trim() ?? '';
    final work = blocker.work;
    final open = onOpenWork;
    // Where a blocker's work reference opens on this host: a session, an agent
    // or a Factory item are threads here. A reference this build has no
    // destination for — a project named by an opaque id — stays a fact.
    final id = work?.id.trim() ?? '';
    final Place? place = open == null || id.isEmpty
        ? null
        : switch (work!.kind.wire) {
            'session' ||
            'agent' ||
            'task' => Place(PlaceKind.thread, host: host.name, id: id),
            _ => null,
          };
    VoidCallback? onTap;
    if (place != null && open != null) {
      final opens = place;
      onTap = () => open(opens);
    }
    return RowItem(
      name: name.isEmpty ? blocker.owner : name,
      description: _blockerWords(blocker),
      onTap: onTap,
    );
  }

  /// What a blocker still holds, in the host's own numbers: zero running agents
  /// is written as zero, and a gate not yet installed says so. A hand-over's
  /// carried blockers say so too — that work runs on in the next daemon rather
  /// than holding activation (fast restart, R3).
  static String _blockerWords(DrainBlocker blocker) {
    final waiting = blocker.waiting;
    final detail = blocker.detail?.trim() ?? '';
    return [
      '${blocker.running} running',
      if (waiting != null) '$waiting waiting',
      if (blocker.installing == true) 'its gate is installing',
      if (blocker.carriedOver == true) 'carried over',
      if (detail.isNotEmpty) detail,
    ].join(' · ');
  }

  /// How long a hold lasted, in the design system's manner: minutes under an
  /// hour, hours and minutes under a day.
  static String _heldWords(int seconds) {
    if (seconds < 60) return '${seconds}s';
    final minutes = seconds ~/ 60;
    if (minutes < 60) return '${minutes}m';
    final hours = minutes ~/ 60;
    final rest = minutes % 60;
    return rest == 0 ? '${hours}h' : '${hours}h ${rest}m';
  }

  /// Where the operation stands, in the design's words. "Preparing to drain"
  /// is the phase's own name while gates install, which is what a person sees
  /// for as long as nothing is yet waiting on them.
  static String _phaseWords(DrainStatus status) => switch (status.phase) {
    DrainPhase.drainPhaseInstalling => 'Preparing to drain',
    DrainPhase.drainPhaseDraining => 'Waiting for work to finish',
    DrainPhase.drainPhaseTargetChanged => 'A different build was staged',
    DrainPhase.drainPhaseWithdrawing => 'Withdrawing the restart',
    DrainPhase.drainPhaseWithdrawn => 'Withdrawn',
    DrainPhase.drainPhaseActivating => 'Activating the new build',
    DrainPhase.drainPhaseActive => 'Active',
    DrainPhase.drainPhaseFailed => 'Failed',
    DrainPhase.drainPhaseOverridden => 'Overridden by a forced restart',
    _ =>
      (status.operationID ?? '').isEmpty
          ? 'Ready to restart'
          : 'Recorded, with no phase this build knows',
  };
}

/// A pair's version, or a name for a pair that reports none: a build that exits
/// before it opens its socket still has an identity, and that is what a failure
/// names.
String _versionWords(DrainPair? pair) {
  final version = pair?.version?.trim() ?? '';
  return version.isEmpty ? 'a build that names no version' : version;
}

/// The exact moment, in the tooltip's manner: a date and a time in UTC, so it
/// reads the same wherever the window is.
String _stampIn(DateTime at) {
  final utc = at.toUtc();
  String two(int value) => value.toString().padLeft(2, '0');
  return '${utc.year}-${two(utc.month)}-${two(utc.day)} '
      '${two(utc.hour)}:${two(utc.minute)} UTC';
}
