import 'package:flutter/foundation.dart';

import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'agent_accounts.dart';
import 'drafts_model.dart';
import 'expected_checks.dart';
import 'factory_priority.dart';
import 'fleet_store.dart' show describeFailure;
import 'handoff_choices.dart';
import 'model_choices.dart';
import 'plan_snapshot.dart';

export '../client/contract.g.dart'
    show FactoryAcceptanceCriterion, FactoryVerificationProfileView;

// The create route and the defaults are passed in, so their fields stay
// private: Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

/// Where a handoff field's value came from (F6 decision 8): the project's
/// defaults, or a choice the person made in the sheet.
enum FieldSource {
  inherited('Inherited'),
  overridden('Overridden');

  const FieldSource(this.word);

  /// The word the sheet marks the field with.
  final String word;
}

/// The fields a handoff states, in the order the sheet draws them.
///
/// They are named rather than positional so a test and the sheet cannot
/// disagree about which field a value belongs to.
abstract final class HandoffField {
  /// What the work is: its title, its plan and its specification.
  static const scope = 'Scope';

  /// What repository the work lands in.
  static const repository = 'Repository';

  /// The branch the pull request lands on.
  static const branch = 'Target branch';

  /// Where it runs: on this host, or in a workspace.
  static const environment = 'Environment';

  /// The host provider pool the implementer's turns draw their route from
  /// (factory provider pools design). Choosing one takes the place of the
  /// implementer's model: the pool chooses the route at each admitted turn.
  static const implementerPool = 'Implementer pool';

  /// The model the implementer pass runs on.
  static const implementer = 'Implementer model';

  /// The thinking level the implementer pass runs at.
  static const implementerThinking = 'Implementer thinking';

  /// The model the reviewer pass runs on.
  static const reviewer = 'Reviewer model';

  /// The thinking level the reviewer pass runs at.
  static const reviewerThinking = 'Reviewer thinking';

  /// What must pass before the work is ready.
  static const checks = 'Expected checks';

  /// How many repair rounds it may take.
  static const rounds = 'Round allowance';

  /// The Open Code Review destination a shadow run would send the change to
  /// (factory OCR D1-D4). The sheet shows the project's choice and what
  /// leaves the machine; the choice itself is the project's, made in Settings,
  /// because a working draft does not carry it.
  static const ocr = 'Open Code Review';

  /// Every field, in the order the sheet draws them.
  static const all = [
    scope,
    repository,
    branch,
    environment,
    implementerPool,
    implementer,
    implementerThinking,
    reviewer,
    reviewerThinking,
    checks,
    rounds,
    ocr,
  ];
}

/// One Open Code Review profile a host offers a project (factory OCR D2): the
/// alias a project default names, the digest that names its nonsecret
/// settings, the destination a shadow run would send the change to, the model
/// it would call there, the engine version, and whether its local
/// prerequisites hold on this host now.
///
/// It carries no credential, binary path or rule path: those stay on the host,
/// and inspecting a profile never contacts a provider.
@immutable
class OcrProfile {
  const OcrProfile({
    required this.alias,
    required this.digest,
    this.origin = '',
    this.model = '',
    this.version = '',
    required this.available,
  });

  /// Reads one safe descriptor the bridge sent on a settings read.
  factory OcrProfile.of(FactoryOCRProfile profile) => OcrProfile(
    alias: profile.alias.trim(),
    digest: profile.digest.trim(),
    origin: (profile.origin ?? '').trim(),
    model: (profile.model ?? '').trim(),
    version: (profile.version ?? '').trim(),
    available: profile.available,
  );

  final String alias;

  /// The digest of the profile's nonsecret settings — endpoint, model, budgets
  /// and effective rules. A different digest is a different destination, so
  /// the choice must be made again (factory OCR D2).
  final String digest;

  /// The scheme://host[:port] a shadow run would send the change to.
  final String origin;

  /// The model the shadow run would call at [origin].
  final String model;

  /// The engine version the profile pins.
  final String version;

  /// Whether the host's local prerequisites hold for it right now.
  final bool available;

  /// Whether a shadow run could use it: available here, and naming a
  /// destination and a model to send the change to.
  bool get usable => available && origin.isNotEmpty && model.isNotEmpty;
}

/// What the person is told leaves the machine when a shadow run is on: the
/// change and the review context go to the profile's endpoint, and nothing the
/// run finds reaches the verdict, the pull request or the backlog (factory OCR
/// D3, D4). Empty when no usable destination is named.
String ocrDisclosureOf(OcrProfile? profile, {String mode = 'shadow'}) {
  if (profile == null || !profile.usable) return '';
  if (mode.trim().toLowerCase() == 'assisted') {
    return 'Assisted sends this change and its review context to '
        '${profile.origin} with ${profile.model}. Its findings are quoted '
        'evidence to the reviewer; only the reviewer\'s confirmed findings '
        'reach the verdict, the pull request and the backlog.';
  }
  return 'Shadow sends this change and its review context to '
      '${profile.origin} with ${profile.model}. Its findings stay outside the '
      'verdict, the pull request and the backlog.';
}

/// The Open Code Review setting a project default or a handoff states: off, or
/// shadow with one profile the host offers, named by its alias. A descriptor
/// is never stated here — the host resolves it from the alias.
@immutable
class OcrSetting {
  const OcrSetting({this.mode = 'off', this.profile = ''});

  const OcrSetting.off() : mode = 'off', profile = '';

  const OcrSetting.shadow(this.profile) : mode = 'shadow';

  const OcrSetting.assisted(this.profile) : mode = 'assisted';

  /// `off`, `shadow` or `assisted`, as the bridge's `FactoryOCRConfig.Mode`
  /// spells them.
  final String mode;

  /// The alias of the profile the setting names, or empty for none.
  final String profile;

  bool get isShadow => mode == 'shadow';

  /// Whether the second reviewer supplies its findings as quoted evidence to
  /// the reviewer, who decides alone (factory OCR D5).
  bool get isAssisted => mode == 'assisted';

  /// Whether either opt-in mode runs an OCR review.
  bool get isActive => isShadow || isAssisted;

  @override
  bool operator ==(Object other) =>
      other is OcrSetting && other.mode == mode && other.profile == profile;

  @override
  int get hashCode => Object.hash(mode, profile);
}

/// What a project's factory defaults say (web/bridge/factory_types.go's
/// `FactoryDefaults`): every field a handoff inherits unless the person
/// overrides it.
///
/// A value the project does not state is empty here, and the model then
/// falls back to what the bridge itself would do rather than inventing a
/// project default.
@immutable
class ProjectDefaults {
  const ProjectDefaults({
    this.repoID = '',
    this.targetBranch = '',
    this.implementerRouting,
    this.reviewerRouting,
    this.agentRoute = const RouteSpec(),
    this.factoryWorkspace = '',
    this.agentWorkspace = '',
    this.expectedChecks = const [],
    this.maxRounds = 5,
    this.ciPollSeconds = 0,
    this.ciWaitSeconds = 0,
    this.ocrMode = 'off',
    this.ocrProfile = '',
    this.ocrProfiles = const [],
  });

  /// The repository the project's work lands in. Empty means the project
  /// names none, and a handoff that leaves it empty is blocked.
  final String repoID;

  /// The branch a pull request lands on, as the project states it.
  final String targetBranch;

  /// The implementer's route exactly as the project stores it, overrides and
  /// all, or null when the project stores none.
  final Object? implementerRouting;

  /// The reviewer's route, as the project stores it.
  final Object? reviewerRouting;

  /// The project's own routing: what an unstated pass route falls back to
  /// before the host's default slot.
  final RouteSpec agentRoute;

  /// The workspace the project runs its factory work in, when it names one.
  final String factoryWorkspace;

  /// The workspace the project's own agents run in, when it names one.
  final String agentWorkspace;

  /// Every check that must pass, exactly as the forge names it: its kind, its
  /// name and, for a `check_run`, the app that runs it.
  final List<ExpectedCheck> expectedChecks;

  /// How many repair rounds the work may take.
  final int maxRounds;

  /// How long the factory polls for CI, in seconds. 0 lets the bridge state
  /// its own default.
  final int ciPollSeconds;

  /// How long the factory waits for CI, in seconds. 0 lets the bridge state
  /// its own default.
  final int ciWaitSeconds;

  /// The project's Open Code Review mode: `off` unless it states `shadow`.
  final String ocrMode;

  /// The profile alias the project's `shadow` setting names, or empty for
  /// none. A default names a profile by alias only — never a descriptor.
  final String ocrProfile;

  /// The safe profiles the host offered on the settings read: the aliases a
  /// project may name, and the destination each resolves to. Empty on a host
  /// that offers none, which keeps OCR off there (factory OCR D2).
  final List<OcrProfile> ocrProfiles;

  /// The Open Code Review setting the project states.
  OcrSetting get ocr => OcrSetting(mode: ocrMode, profile: ocrProfile);

  /// The offered profile [alias] names, or null when the host offers none
  /// under that alias.
  OcrProfile? ocrProfileNamed(String alias) {
    final name = alias.trim();
    if (name.isEmpty) return null;
    for (final profile in ocrProfiles) {
      if (profile.alias == name) return profile;
    }
    return null;
  }

  /// The factory defaults a project's settings state (F6 decision 8): what a
  /// handoff review inherits from the project the plan was made for.
  ///
  /// The roles are inherited as the project stores them — a route with
  /// overrides included — and the profile each one names is read out of that
  /// object. A project that states nothing leaves the model on the host's own
  /// default rather than inventing a project default.
  factory ProjectDefaults.fromSettings(ProjectSettings settings) {
    final factory = settings.factoryDefaults;
    return ProjectDefaults(
      repoID: (settings.intake.repoID ?? '').trim(),
      targetBranch: (factory?.targetBranch ?? '').trim(),
      implementerRouting: factory?.implementerRouting,
      reviewerRouting: factory?.reviewerRouting,
      agentRoute: RouteSpec.of(settings.routing),
      factoryWorkspace: (factory?.workspace ?? '').trim(),
      agentWorkspace: (settings.workspace ?? '').trim(),
      expectedChecks: [
        // Every key the bridge sent is kept, in its order: a check with an
        // empty name is the bridge's to refuse, not this mapping's to drop.
        for (final check
            in factory?.expectedChecks ?? const <FactoryCheckKey>[])
          ExpectedCheck.of(check),
      ],
      // The bridge's own default, so a project that states no allowance hands
      // over the same number the factory would have used.
      maxRounds: factory?.maxRounds ?? 5,
      ciPollSeconds: factory?.ciPollSeconds ?? 0,
      ciWaitSeconds: factory?.ciWaitSeconds ?? 0,
      // A default states a mode and a profile alias; the descriptor is the
      // host's, resolved for the handoff from the profiles the same read
      // offered, and never inherited as authority.
      ocrMode: _ocrModeWord(factory?.ocr?.mode),
      ocrProfile: (factory?.ocr?.profile ?? '').trim(),
      ocrProfiles: [
        for (final profile
            in settings.ocrProfiles ?? const <FactoryOCRProfile>[])
          OcrProfile.of(profile),
      ],
    );
  }

  /// The bridge's own spelling of a stated mode: anything but `shadow` or
  /// `assisted` is off, which is what the bridge normalizes an empty mode to.
  static String _ocrModeWord(String? mode) {
    final word = (mode ?? '').trim().toLowerCase();
    return word == 'shadow' || word == 'assisted' ? word : 'off';
  }
}

/// One handoff review (F6 decision 8): the plan a planning thread produced,
/// the settings it will run with, and what approving authorises.
///
/// Every field is either inherited from the project's factory defaults or
/// overridden here; [sourceOf] says which, and [reset] puts a field back.
/// [blockers] is what stops approval, in plain words, so the sheet can disable
/// its one primary action and say why rather than letting the bridge refuse it.
class HandoffModel extends ChangeNotifier {
  HandoffModel({
    required this.defaults,
    required this.projectRoot,
    required String title,
    required String plan,
    required String spec,
    required this.choices,
    required Future<FactoryItem> Function(FactoryCreate draft) create,
    DraftsModel? drafts,
    String? settingsVersion,
    Future<String> Function(String projectRoot)? readSettingsVersion,
    this.reviewedSnapshot,
    this.agentID,
    WorkingDraftContent? restoring,
    Future<FactoryItem> Function(
      String agentID,
      String snapshotID,
      FactoryCreate request,
    )?
    handoffSnapshot,
    String? failure,
    String? failureField,
    this.agents = const {},
    this.person,
  }) : _title = title,
       _plan = plan,
       _spec = spec,
       _create = create,
       _handoffSnapshot = handoffSnapshot,
       drafts = drafts,
       _reviewed = settingsVersion,
       _readVersion = readSettingsVersion,
       _overrides = {},
       _failure = failure,
       _failureField = failureField {
    // A review reopened from a working draft shows the draft's choices, not
    // the project's defaults: every non-blank field the draft stored becomes
    // this review's own value.
    if (restoring != null) _applyStored(restoring);
    // A save the bridge refused turns into a blocker, and a conversion's state
    // into the action's words: both are the store's, so a conflict arriving
    // mid-review has to redraw what this review says stops approval.
    drafts?.addListener(notifyListeners);
  }

  /// The project's factory defaults: what every unset field inherits.
  final ProjectDefaults defaults;

  /// This host's configured external agents, by the name an entry is stored
  /// under, for suggesting an account when a pass inherits a route that names
  /// an agent.
  final Map<String, ExternalAgent> agents;

  /// Who is asking, for the account suggestion: the identity's trusted login,
  /// or null when nobody is named.
  final String? person;

  final String projectRoot;

  /// What the item is called.
  ///
  /// Not final: the text is part of the editor's input state (spec §2), so
  /// taking the bridge's version after a conflict replaces it. Leaving the
  /// review's own words in place would let the next autosave write them back
  /// over the version the person just chose.
  String get title => _title;
  String _title;

  /// The plan text the person approved, verbatim.
  String get plan => _plan;
  String _plan;

  /// The specification text, verbatim.
  String get spec => _spec;
  String _spec;

  /// The host's repositories and profiles: what a handoff may choose from.
  final HandoffChoices choices;

  /// The structured acceptance criteria this draft declares (design D4). A
  /// prose-only plan declares none, and keeps the draft it always sent.
  List<FactoryAcceptanceCriterion> get acceptanceCriteria =>
      List.unmodifiable(_acceptanceCriteria);
  final List<FactoryAcceptanceCriterion> _acceptanceCriteria = [];

  /// The host-advertised verification profiles a criterion may select.
  List<FactoryVerificationProfileView> get verificationProfiles =>
      choices.verificationProfiles;

  /// The host-advertised profile named [name], or null when there is none.
  FactoryVerificationProfileView? profileNamed(String name) =>
      choices.verificationProfile(name);

  /// Whether [profileName] can run a required criterion: the host advertised
  /// it and reports it available. Until execution capability exists only
  /// observation is accepted in drafts, which the bridge enforces too.
  bool canUseRequiredMode(String profileName) =>
      profileNamed(profileName)?.available ?? false;

  /// Whether the host advertised a profile with at least one case a new
  /// criterion can select.
  bool get canAddCriterion => choices.verificationProfiles.any(
    (profile) => (profile.cases ?? const <String>[]).isNotEmpty,
  );

  /// Adds one criterion on the first host-advertised profile and case, in
  /// observation mode.
  void addCriterion() {
    FactoryVerificationProfileView? profile;
    for (final candidate in choices.verificationProfiles) {
      if ((candidate.cases ?? const <String>[]).isNotEmpty) {
        profile = candidate;
        break;
      }
    }
    final cases = profile?.cases ?? const <String>[];
    if (profile == null || cases.isEmpty) return;
    final firstCase = cases.first;
    final used = {for (final criterion in _acceptanceCriteria) criterion.id};
    var n = _acceptanceCriteria.length + 1;
    while (used.contains('criterion-$n')) {
      n++;
    }
    _acceptanceCriteria.add(
      FactoryAcceptanceCriterion(
        id: 'criterion-$n',
        assertion: 'The change meets its acceptance check',
        profile: profile.name,
        caseID: firstCase,
        mode: 'observe',
      ),
    );
    _autosave();
    notifyListeners();
  }

  /// Changes one criterion in place. Changing the profile selects its first
  /// declared case when the current one is not declared; a required mode is
  /// kept only when the host reports that profile available.
  void updateCriterion(
    String id, {
    String? assertion,
    String? profile,
    String? caseID,
    String? mode,
  }) {
    final at = _acceptanceCriteria.indexWhere((c) => c.id == id);
    if (at < 0) return;
    final current = _acceptanceCriteria[at];
    final nextProfile = profile ?? current.profile;
    var nextCase = caseID ?? current.caseID;
    if (profile != null && profile != current.profile) {
      final cases = profileNamed(nextProfile)?.cases ?? const <String>[];
      if (cases.isNotEmpty && !cases.contains(nextCase)) nextCase = cases.first;
    }
    var nextMode = mode ?? current.mode;
    if (nextMode == 'required' && !canUseRequiredMode(nextProfile)) {
      nextMode = 'observe';
    }
    if (current.assertion == (assertion ?? current.assertion) &&
        current.profile == nextProfile &&
        current.caseID == nextCase &&
        current.mode == nextMode) {
      return;
    }
    _acceptanceCriteria[at] = FactoryAcceptanceCriterion(
      id: current.id,
      assertion: assertion ?? current.assertion,
      profile: nextProfile,
      caseID: nextCase,
      mode: nextMode,
    );
    _autosave();
    notifyListeners();
  }

  /// Removes one criterion.
  void removeCriterion(String id) {
    final before = _acceptanceCriteria.length;
    _acceptanceCriteria.removeWhere((c) => c.id == id);
    if (_acceptanceCriteria.length == before) return;
    _autosave();
    notifyListeners();
  }

  /// The host whose factory the item is created on. Every bridge is `local` to
  /// itself, so the Studio always names that one (factory-ready decision 1).
  static const localHost = 'local';

  final Future<FactoryItem> Function(FactoryCreate draft) _create;

  /// The capture this review is bound to, when the review came from a planning
  /// thread's frozen snapshot. Null leaves the review unbound: the new-work
  /// dialog has no capture, and the plan text the sheet shows is what it sends.
  final PlanSnapshot? reviewedSnapshot;

  /// The planning thread the capture came from, which the snapshot handoff
  /// route names.
  final String? agentID;

  /// The capture-bound route: the bridge rewrites the draft's plan and spec
  /// from the snapshot's frozen artifacts and verifies every captured file's
  /// hash before it stores anything. Null leaves [approve] on the create route.
  final Future<FactoryItem> Function(
    String agentID,
    String snapshotID,
    FactoryCreate request,
  )?
  _handoffSnapshot;

  /// Whether this review binds the draft it submits to a frozen capture: the
  /// snapshot, the thread it belongs to and the handoff route all present.
  bool get boundToSnapshot =>
      reviewedSnapshot != null && agentID != null && _handoffSnapshot != null;

  /// The working draft this review autosaves as (F6 decision 10). Null leaves
  /// the review unsaved, which a host that keeps no drafts does.
  final DraftsModel? drafts;

  /// Whether this review is kept as a working draft: the host keeps drafts and
  /// the review is not bound to a capture.
  ///
  /// A capture-bound review is not one: its plan and spec are the frozen
  /// artifacts of a planning thread, which are already durable, and the
  /// handoff route rewrites them from the capture. Saving an editable copy of
  /// them would offer a second, different text to approve.
  bool get keepsDraft => drafts != null && !boundToSnapshot;

  final Map<String, Object?> _overrides;

  String? _failure;
  String? _failureField;
  FactoryItem? _created;

  /// The tier the item is authored at (factory queue priority D5). Normal is
  /// the default, and a handoff left at normal sends no priority at all.
  FactoryPriority get priority => _priority;
  FactoryPriority _priority = FactoryPriority.normal;

  /// Sets the tier the draft is authored at.
  void setPriority(FactoryPriority value) {
    if (_priority == value) return;
    _priority = value;
    _autosave();
    notifyListeners();
  }

  /// Whether this review has been disposed: a create, save or conversion that
  /// answers after its sheet closed has no listener left to tell.
  bool _disposed = false;

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }

  /// The item a kept draft became when approving converted it, and where that
  /// conversion stands.
  String? _convertedItemID;
  DraftConversion _conversionOutcome = DraftConversion.none;

  /// The request id this review posts, made once and kept for the review's
  /// lifetime: a deliberate retry after an uncertain failure replays the same
  /// request, so the bridge answers the item it already made instead of
  /// creating a second one. A new review is a new model and names a new
  /// request.
  String? _requestID;

  /// One number per review, so two reviews opened in the same microsecond
  /// still name different requests.
  static int _reviews = 0;
  final int _review = _reviews++;

  /// Whether the person acknowledged that this work requires no checks at
  /// all. Theirs to choose, never derived: a project that states no checks is
  /// still followed until they say otherwise.
  bool _noRequiredCIAcknowledged = false;

  /// The expected checks as the person typed them, verbatim, or null while
  /// they have typed none and the field follows the project. Text the parser
  /// refuses is kept here rather than replaced by the checks that happened to
  /// parse (the project editor keeps its own text the same way).
  String? _checksText;

  /// The settings version this review is bound to, and the one in force when
  /// an approval last checked. [settingsConflict] is worded from the two.
  String? _reviewed;
  String? _current;
  bool _moved = false;

  /// Reads the combined settings version; null when the caller supplied none,
  /// which leaves the review unbound rather than blocking it.
  final Future<String> Function(String projectRoot)? _readVersion;

  /// Why the last approval failed, in the bridge's words.
  String? get failure => _failure;

  /// The request field the last refusal named, when it named one
  /// (factory-authoring 2 D2): a JSON path such as `config.repoId`, `plan` or
  /// `spec`, which the sheet maps to the control it draws. Null when the
  /// refusal named none, and then [failure] is the whole answer.
  String? get failureField => _failureField;

  /// The item the last [approve] created, if it created one.
  FactoryItem? get created => _created;

  /// The id of the item approving produced: the created item's, or the one a
  /// kept draft became by conversion.
  ///
  /// [approve] answers a [FactoryItem] on the create route, where the bridge
  /// answers with a whole item. A conversion answers only an id, so [created]
  /// is null there and [approve]'s return says nothing; a caller asking
  /// "which item is there now" reads this, which is null only when nothing was
  /// made.
  String? get approvedItemID => _created?.id ?? _convertedItemID;

  /// Whether the person acknowledged that this work requires no checks. The
  /// acknowledgement is theirs to give or take back; it is never read out of
  /// how many checks are stated.
  bool get noRequiredCIAcknowledged => _noRequiredCIAcknowledged;

  /// The settings-version conflict, in the words the sheet needs: the version
  /// this review displayed and the one now in force. Null when they agree, or
  /// when the bridge could not answer either.
  ///
  /// It is never worded as a generic failure: nothing failed. The settings the
  /// review would freeze moved, so approving this page would freeze settings
  /// nobody read.
  String? get settingsConflict {
    if (!_moved) return null;
    final reviewed = _reviewed ?? 'unversioned';
    final current = _current ?? 'unversioned';
    return 'The settings moved after this review was opened (reviewed '
        '$reviewed, now $current). Reopen the review to read the current '
        'settings; approving this page would freeze settings nobody read.';
  }

  /// Reads the settings version again and binds this review to it the first
  /// time. It answers false when the settings moved, so an approval refuses
  /// rather than freezing a version nobody read.
  ///
  /// A version the bridge cannot answer is stated, never guessed: the review
  /// proceeds unbound, exactly as it did before this check existed, rather
  /// than blocking on a settings read the bridge refused.
  Future<bool> checkSettings() async {
    final read = _readVersion;
    if (read == null) return true;
    final String current;
    try {
      current = await read(projectRoot);
    } catch (_) {
      _current = null;
      _moved = false;
      notifyListeners();
      return true;
    }
    _current = current;
    _reviewed ??= current;
    _moved = _reviewed != null && _reviewed != current;
    notifyListeners();
    return !_moved;
  }

  /// Where [field]'s value came from.
  FieldSource sourceOf(String field) => _overrides.containsKey(field)
      ? FieldSource.overridden
      : FieldSource.inherited;

  /// Whether the person has changed [field].
  bool isOverridden(String field) => _overrides.containsKey(field);

  /// The value [field] runs with: the person's, or the project's.
  Object? valueOf(String field) {
    if (_overrides.containsKey(field)) return _overrides[field];
    return switch (field) {
      HandoffField.scope => title,
      HandoffField.repository => defaults.repoID,
      HandoffField.branch => _defaultBranch,
      HandoffField.environment => environmentOptions.first,
      HandoffField.implementerPool => '',
      HandoffField.implementer => _defaultRoute(
        defaults.implementerRouting,
        choices.defaultModel,
      ).model,
      HandoffField.implementerThinking => _defaultRoute(
        defaults.implementerRouting,
        choices.defaultModel,
      ).thinking,
      HandoffField.reviewer => _defaultRoute(
        defaults.reviewerRouting,
        choices.reviewerModel,
      ).model,
      HandoffField.reviewerThinking => _defaultRoute(
        defaults.reviewerRouting,
        choices.reviewerModel,
      ).thinking,
      HandoffField.checks => defaults.expectedChecks,
      HandoffField.rounds => defaults.maxRounds,
      HandoffField.ocr => defaults.ocr,
      _ => null,
    };
  }

  /// The Open Code Review setting this handoff runs with: the project's
  /// default. A working draft carries no OCR setting of its own, so the
  /// handoff review shows the project's choice rather than making a second
  /// one the conversion would lose.
  OcrSetting get ocrSetting =>
      (valueOf(HandoffField.ocr) as OcrSetting?) ?? defaults.ocr;

  /// The offered profile the OCR setting names, or null when the host offers
  /// none under that alias — a saved profile that is gone must stay visible
  /// and block, never silently point somewhere else (factory OCR D2).
  OcrProfile? get ocrProfile {
    if (!ocrSetting.isActive) return null;
    return defaults.ocrProfileNamed(ocrSetting.profile);
  }

  /// What the person is told leaves the machine, in the sheet's words. Empty
  /// while Open Code Review is off or names no usable destination.
  String get ocrDisclosure =>
      ocrDisclosureOf(ocrProfile, mode: ocrSetting.mode);

  /// Whether the approval runs the assisted opt-in mode, where the second
  /// reviewer's findings are quoted evidence to the reviewer alone (D5).
  bool get ocrAssisted => ocrSetting.isAssisted;

  /// Why the Open Code Review setting cannot run as it stands, in the sheet's
  /// words, or null when it can. A project that keeps OCR off is never blocked
  /// by it: an old host that offers no profile stays usable (factory OCR D2).
  String? get ocrBlocker {
    final setting = ocrSetting;
    if (!setting.isActive) return null;
    final alias = setting.profile.trim();
    if (alias.isEmpty) {
      return 'Choose the Open Code Review profile the run uses, or turn '
          'Open Code Review off.';
    }
    final offered = defaults.ocrProfileNamed(alias);
    if (offered == null) {
      return 'This host does not offer the Open Code Review profile "$alias". '
          'Choose it again in the project settings, or turn Open Code Review '
          'off.';
    }
    if (!offered.available) {
      return 'The Open Code Review profile "$alias" is not available on this '
          'host now. It runs once the host can start it, or you can turn Open '
          'Code Review off.';
    }
    if (!offered.usable) {
      return 'The Open Code Review profile "$alias" names no destination, so a '
          'run cannot send the change anywhere.';
    }
    return null;
  }

  /// The Open Code Review setting the request carries: none while it is off,
  /// so a handoff of a project that never enabled it keeps the bytes it always
  /// sent; and mode and profile alias only while it is opt-in, because the
  /// host resolves the descriptor and never trusts one this build sent
  /// (factory OCR D2, D3, D5).
  FactoryOCRConfig? _ocrConfig() {
    final setting = ocrSetting;
    if (!setting.isActive) return null;
    final alias = setting.profile.trim();
    if (alias.isEmpty) return null;
    return FactoryOCRConfig(mode: setting.mode, profile: alias);
  }

  /// The branch the field shows while nobody has typed one: the project's
  /// target branch, else the branch the chosen repository was registered
  /// with. It follows the repository until the person types their own, because
  /// until then the repository is what decides where the pull request lands.
  String get _defaultBranch {
    final stated = defaults.targetBranch.trim();
    if (stated.isNotEmpty) return stated;
    return _repository?.branch ?? '';
  }

  /// The route a pass starts on: the one the project states for it, else the
  /// project's own agent route, else the host's slot — the implementer on
  /// `[models] default`, the reviewer on the reviewer slot.
  RouteSpec _defaultRoute(Object? routing, String fallbackModel) {
    final routed = RouteSpec.of(routing);
    if (!routed.isEmpty) return _preferredRoute(routed);
    if (!defaults.agentRoute.isEmpty) {
      return _preferredRoute(defaults.agentRoute);
    }
    return RouteSpec(model: fallbackModel);
  }

  /// A route that names an agent rather than one of its accounts starts on the
  /// account that belongs to the person asking.
  RouteSpec _preferredRoute(RouteSpec route) {
    if (route.agent.isEmpty) return route;
    final name = preferredRunnableAccount(agents, route.agent, person);
    return name == route.agent ? route : route.copyWith(agent: name);
  }

  /// The chosen repository, when the host has one under that id.
  HandoffRepository? get _repository => choices.repository(_repoID);

  /// The value [field] runs with, as words the sheet draws.
  String words(String field) {
    if (field == HandoffField.implementerPool) {
      final pool = _pool;
      return pool.isEmpty ? 'No pool — choose a model' : pool;
    }
    return switch (valueOf(field)) {
      final OcrSetting setting =>
        setting.isActive
            ? (setting.profile.trim().isEmpty
                  ? (setting.isAssisted ? 'Assisted' : 'Shadow')
                  : '${setting.isAssisted ? 'Assisted' : 'Shadow'} \u00b7 ${setting.profile.trim()}')
            : 'Off',
      final List<ExpectedCheck> checks =>
        checks.isEmpty
            ? 'None required'
            : [for (final check in checks) check.words].join(', '),
      final String value => value.trim().isEmpty ? 'Not stated' : value.trim(),
      final Object value => '$value',
      null => 'Not stated',
    };
  }

  /// The host provider pool the person chose for the implementer, or empty
  /// when the implementer runs on a chosen model.
  String get implementerPool => _pool;

  /// The host provider pool the person chose, or empty.
  String get _pool =>
      (valueOf(HandoffField.implementerPool) as String? ?? '').trim();

  /// Sets one field to the person's own value, which marks it overridden.
  ///
  /// The expected checks are typed as raw lines, so a set of them is written
  /// as those lines and kept verbatim. The sheet does not come through here
  /// for them: its field types through [setChecksText], which is the same
  /// path with the text the person actually wrote.
  void set(String field, Object value) {
    if (!HandoffField.all.contains(field)) return;
    if (field == HandoffField.checks && value is List<ExpectedCheck>) {
      setChecksText(formatExpectedChecks(value));
      return;
    }
    _overrides[field] = value;
    _autosave();
    notifyListeners();
  }

  /// Puts one field back to the project's value.
  ///
  /// Resetting the expected checks also takes back the no-checks
  /// acknowledgement: they cannot both be live, so the project's own checks
  /// come back with nothing claiming they are unused.
  void reset(String field) {
    final overridden = _overrides.remove(field) != null;
    final acknowledged =
        field == HandoffField.checks && _noRequiredCIAcknowledged;
    if (field == HandoffField.checks) {
      _checksText = null;
      _noRequiredCIAcknowledged = false;
    }
    if (!overridden && !acknowledged) return;
    _autosave();
    notifyListeners();
  }

  /// Records the person's acknowledgement that this work requires no checks,
  /// or takes it back. Like a field edit it autosaves the draft, so the
  /// acknowledgement survives a page that closes.
  ///
  /// Acknowledging clears the stated checks: the working draft sends
  /// `checksMode: 'none'` for an acknowledgement, which drops stated checks,
  /// so keeping them here would make the draft and the item's config encode
  /// different work. Taking the acknowledgement back states no checks either;
  /// the project is followed again until the person states some.
  void setNoRequiredCIAcknowledged(bool acknowledged) {
    _noRequiredCIAcknowledged = acknowledged;
    if (acknowledged) {
      _checksText = null;
      _overrides[HandoffField.checks] = const <ExpectedCheck>[];
    } else {
      _dropEmptyChecksOverride();
    }
    _autosave();
    notifyListeners();
  }

  /// The expected checks as the person typed them, verbatim: their own raw
  /// lines, or the project's as canonical lines while they have typed none.
  String get checksText => _checksText ?? formatExpectedChecks(_checks);

  /// Why the typed checks text cannot be read as checks, in the parser's own
  /// words — the ones the project editor shows — or null when it can.
  String? get checksError => parseExpectedChecks(checksText).error;

  /// Types the expected checks as canonical raw lines.
  ///
  /// Text that does not parse is kept verbatim, with the checks that did
  /// parse beside it, so nothing the person typed is rewritten away; the
  /// [blockers] list refuses approval until it can be read. Stating a check
  /// also takes back the no-checks acknowledgement, because the two cannot
  /// both be live. A field with no checks in it is not an override at all:
  /// the project's checks are followed again until the person states some,
  /// while the field itself stays as empty as they left it.
  void setChecksText(String text) {
    final parsed = parseExpectedChecks(text);
    _checksText = text;
    _overrides[HandoffField.checks] = parsed.checks;
    if (parsed.checks.isNotEmpty) _noRequiredCIAcknowledged = false;
    _dropEmptyChecksOverride();
    _autosave();
    notifyListeners();
  }

  /// Forgets a checks override that holds nothing.
  ///
  /// An empty override says "overridden to no checks", which is not a choice
  /// a cleared field makes: the project's checks still apply, so the row reads
  /// as inherited and the draft encodes `inherit` with it. The one empty
  /// override that stays is the acknowledgement's own, which is what makes
  /// the stated checks empty while `checksMode` says `none`.
  void _dropEmptyChecksOverride() {
    if (_noRequiredCIAcknowledged) return;
    final checks = _overrides[HandoffField.checks];
    if (checks is List<ExpectedCheck> && checks.isEmpty) {
      _overrides.remove(HandoffField.checks);
    }
  }

  /// Queues the draft the review is, two seconds after the last edit (F6
  /// decision 10): a review that is never approved is not lost.
  void _autosave() => drafts?.scheduleSave(draftContent);

  /// Saves the queued draft now. The sheet calls this as it closes, so an edit
  /// made inside the autosave window is not lost to a timer.
  Future<void> flush() async => drafts?.saveNow();

  /// The review as a working draft holds it: the person's choices, with a
  /// blank override meaning "follow the project's".
  ///
  /// A field the project states is stored blank while it is inherited, because
  /// a blank is what follows the project when the draft is converted — storing
  /// the displayed value instead would freeze today's default into tomorrow's
  /// handoff. A value the sheet had to choose because the project states none
  /// (a repository's own branch, the host's default profile) is stored, because
  /// a blank there would inherit nothing.
  WorkingDraftContent get draftContent => WorkingDraftContent(
    title: title,
    plan: plan,
    spec: spec,
    repoID: _storedRepo,
    targetBranchOverride: _storedBranch,
    workspaceOverride: _workspace,
    // A selected pool replaces the implementer's pinned route (factory
    // provider pools design), so a pool stores no model override beside it:
    // the bridge refuses both, and the model fields are not what the pool
    // runs. A blank pool is omitted rather than written empty, so a draft
    // that selects none keeps the bytes it always had.
    implementerPoolOverride: _pool.isEmpty ? null : _pool,
    implementerOverride: _pool.isEmpty
        ? _storedRoute(
            HandoffField.implementer,
            defaults.implementerRouting,
            _implementer,
          )
        : '',
    implementerThinkingOverride: _pool.isEmpty
        ? _storedThinking(HandoffField.implementerThinking)
        : null,
    reviewerOverride: _storedRoute(
      HandoffField.reviewer,
      defaults.reviewerRouting,
      _reviewer,
    ),
    reviewerThinkingOverride: _storedThinking(HandoffField.reviewerThinking),
    reviewerInstructions: '',
    maxRoundsOverride: isOverridden(HandoffField.rounds) ? '$_rounds' : '',
    ciPollOverride: '',
    ciWaitOverride: '',
    // The checks mode states which of the three shapes the review holds: the
    // person acknowledged that nothing is required ('none'), they typed checks
    // of their own ('custom'), or the project's own checks are followed
    // ('inherit').
    checksMode: _noRequiredCIAcknowledged
        ? 'none'
        : (isOverridden(HandoffField.checks) ? 'custom' : 'inherit'),
    expectedChecksText:
        isOverridden(HandoffField.checks) && !_overriddenChecksEmpty
        ? checksText
        : '',
    native: _native,
    nativeChosen: true,
    implementerAuto: true,
    noRequiredCIAcknowledged: _noRequiredCIAcknowledged,
    // Normal is stored empty, so a draft authored at normal keeps the bytes it
    // always had.
    priority: _priority == FactoryPriority.normal ? null : _priority.wire,
    acceptanceCriteria: _acceptanceCriteria.isEmpty
        ? null
        : List.unmodifiable(_acceptanceCriteria),
  );

  /// The repository the draft stores: the person's own when they chose one, and
  /// blank otherwise.
  ///
  /// Unlike a branch, a repository has no displayed value to fall back to: the
  /// sheet shows the project's intake or nothing, so a blank already means
  /// "whatever the project names". Storing the effective value instead would
  /// mark the project's repository as the person's choice when they reopen the
  /// draft, and would keep converting into it after the project's intake moved.
  String get _storedRepo =>
      isOverridden(HandoffField.repository) ? _repoID : '';

  /// The branch the draft stores: the person's own when they typed one, else
  /// the branch the sheet shows only if the project states none. A project
  /// that states a target branch is followed, so its branch is not frozen.
  String get _storedBranch {
    if (isOverridden(HandoffField.branch)) return _branch;
    return defaults.targetBranch.trim().isEmpty ? _branch : '';
  }

  /// The model a pass stores: the person's own when they chose one, else the
  /// ref the sheet falls back to only if neither the project's route nor the
  /// project's own agent route supplies it. The host's slot is the only value
  /// left, and a blank would inherit nothing.
  String _storedRoute(String field, Object? stored, String shown) {
    if (isOverridden(field)) return shown;
    if (!RouteSpec.of(stored).isEmpty || !defaults.agentRoute.isEmpty) {
      return '';
    }
    return shown;
  }

  /// The thinking level a pass stores, or null when it inherits one: only the
  /// person's own choice is written, because a level the project or the model
  /// supplies is already inherited. Null rather than empty keeps a draft that
  /// states no level byte-identical to one written before the field existed.
  String? _storedThinking(String field) {
    if (!isOverridden(field)) return null;
    final level = (valueOf(field) as String).trim();
    return level.isEmpty ? null : level;
  }

  /// Whether the checks field is overridden by an empty set, which is the
  /// acknowledgement's own shape rather than typed text.
  bool get _overriddenChecksEmpty =>
      _overrides[HandoffField.checks] is List<ExpectedCheck> &&
      (_overrides[HandoffField.checks] as List<ExpectedCheck>).isEmpty;

  /// Puts back the choices a working draft holds: what a person sees when they
  /// reopen it, and what taking the bridge's version applies after a conflict.
  ///
  /// The review becomes what the draft says rather than gaining what it adds:
  /// a field the draft stored becomes an override, and one it left blank goes
  /// back to inherited. The distinction is what makes "take theirs" take
  /// theirs — a field this form overrode that the bridge's version inherits
  /// must stop being overridden, or the review would keep showing the person's
  /// value and the next autosave would write it back over the version they
  /// just chose.
  ///
  /// Nothing is autosaved: reading a draft back is not an edit.
  void restore(WorkingDraftContent content) {
    if (!_applyStored(content)) return;
    notifyListeners();
  }

  /// The environment [content] names: the host for a native run, the project's
  /// own workspace when the stored path is the one this project names, and the
  /// stored path itself when it is not.
  ///
  /// That last case is an older draft's workspace. This build only ever stores
  /// the workspace it derives, so re-deriving it was enough for every draft it
  /// wrote — but a draft that stored a different one would silently reopen on
  /// the project's current workspace and autosave the move. A stored value is
  /// the person's choice, which is what the plan keeps for every other field.
  String? _storedEnvironment(WorkingDraftContent content) {
    if (content.native && content.nativeChosen) return nativeEnvironment;
    final workspace = content.workspaceOverride.trim();
    if (workspace.isEmpty) return null;
    return workspace == _projectWorkspace ? workspaceEnvironment : workspace;
  }

  /// Applies [content]'s choices and answers whether anything changed, so a
  /// reopening does not notify over a draft identical to the defaults.
  bool _applyStored(WorkingDraftContent content) {
    var changed = false;

    // The text is part of the draft, not a heading above it: a version that
    // won a conflict brings its own title, plan and spec, and restoring the
    // override fields alone would leave the review showing words that version
    // does not hold — and writing them back over it on the next autosave.
    if (_title != content.title) {
      _title = content.title;
      changed = true;
    }
    if (_plan != content.plan) {
      _plan = content.plan;
      changed = true;
    }
    if (_spec != content.spec) {
      _spec = content.spec;
      changed = true;
    }
    // The tier the entry was authored at: the hand-off's picker defaults to
    // it, so the work item is created at that priority unless the person
    // changes it here (queue page D4).
    final priority = FactoryPriority.parse(content.priority);
    if (_priority != priority) {
      _priority = priority;
      changed = true;
    }

    /// Whether [current] and [next] say the same thing. The checks override is
    /// a list, which compares by identity, so restoring a draft whose checks
    /// the review already shows would otherwise look like a change and notify
    /// over an identical form.
    bool sameOverride(Object? current, Object? next) =>
        current is List<ExpectedCheck> && next is List<ExpectedCheck>
        ? listEquals(current, next)
        : current == next;

    /// Sets [field] to [value], or puts it back to inherited when [value] is
    /// null. Restoring states what the review *is*, so a blank field is a
    /// choice to follow the project, not a field to leave as it was.
    void choose(String field, Object? value) {
      final had = _overrides.containsKey(field);
      if (value == null) {
        if (had) {
          _overrides.remove(field);
          changed = true;
        }
        return;
      }
      if (!had || !sameOverride(_overrides[field], value)) {
        _overrides[field] = value;
        changed = true;
      }
    }

    /// Puts the acknowledgement box and the typed text where [content] says
    /// they belong. Neither is an override, so [choose] cannot see them move,
    /// and `changed` has to account for them itself: otherwise a restore that
    /// moved only the box would report no change and leave the review drawing
    /// the acknowledgement it had. Nothing reachable moves only the box today —
    /// an empty checks override survives only while it is ticked, and the text
    /// moves with it — but this is what keeps "restore states what the review
    /// is" true for the next path that can.
    void acknowledge({required bool acknowledged, required String? text}) {
      if (_noRequiredCIAcknowledged != acknowledged) {
        _noRequiredCIAcknowledged = acknowledged;
        changed = true;
      }
      if (_checksText != text) {
        _checksText = text;
        changed = true;
      }
    }

    final repo = content.repoID.trim();
    choose(HandoffField.repository, repo.isEmpty ? null : repo);
    final branch = content.targetBranchOverride.trim();
    choose(HandoffField.branch, branch.isEmpty ? null : branch);
    // A selected pool replaces the implementer's pinned route (factory
    // provider pools design): the sheet shows the pool, so a draft that
    // stored both reopens on the pool alone and sends no route with it.
    final pool = (content.implementerPoolOverride ?? '').trim();
    choose(HandoffField.implementerPool, pool.isEmpty ? null : pool);
    final implementer = content.implementerOverride.trim();
    choose(
      HandoffField.implementer,
      pool.isNotEmpty || implementer.isEmpty ? null : implementer,
    );
    final implementerThinking = (content.implementerThinkingOverride ?? '')
        .trim();
    choose(
      HandoffField.implementerThinking,
      pool.isNotEmpty || implementerThinking.isEmpty
          ? null
          : implementerThinking,
    );
    final reviewer = content.reviewerOverride.trim();
    choose(HandoffField.reviewer, reviewer.isEmpty ? null : reviewer);
    final reviewerThinking = (content.reviewerThinkingOverride ?? '').trim();
    choose(
      HandoffField.reviewerThinking,
      reviewerThinking.isEmpty ? null : reviewerThinking,
    );
    final rounds = int.tryParse(content.maxRoundsOverride.trim());
    choose(HandoffField.rounds, rounds);
    // The environment the draft ran in: a native run is the host, a workspace
    // run names one, and an unchosen native flag says nothing, exactly as it
    // does on the wire, so it follows the project.
    choose(HandoffField.environment, _storedEnvironment(content));
    switch (content.checksMode) {
      case 'none':
        acknowledge(acknowledged: true, text: null);
        choose(HandoffField.checks, const <ExpectedCheck>[]);
      case 'custom':
        // Typed text is kept verbatim, so a draft saved mid-edit reopens with
        // what the person actually wrote rather than what happened to parse.
        final text = content.expectedChecksText;
        if (text.isEmpty) {
          acknowledge(acknowledged: false, text: null);
          choose(HandoffField.checks, null);
        } else {
          acknowledge(acknowledged: false, text: text);
          choose(HandoffField.checks, parseExpectedChecks(text).checks);
        }
      default:
        // The project's own checks are followed: the acknowledgement and any
        // typed text are put back, and the field stops being overridden.
        acknowledge(acknowledged: false, text: null);
        choose(HandoffField.checks, null);
    }
    final storedCriteria =
        content.acceptanceCriteria ?? const <FactoryAcceptanceCriterion>[];
    if (!_sameAcceptanceCriteria(_acceptanceCriteria, storedCriteria)) {
      _acceptanceCriteria
        ..clear()
        ..addAll(storedCriteria);
      changed = true;
    }
    return changed;
  }

  /// Whether two criteria lists name the same criteria in the same order.
  static bool _sameAcceptanceCriteria(
    List<FactoryAcceptanceCriterion> a,
    List<FactoryAcceptanceCriterion> b,
  ) {
    if (a.length != b.length) return false;
    for (var n = 0; n < a.length; n++) {
      if (a[n].id != b[n].id ||
          a[n].assertion != b[n].assertion ||
          a[n].profile != b[n].profile ||
          a[n].caseID != b[n].caseID ||
          a[n].mode != b[n].mode) {
        return false;
      }
    }
    return true;
  }

  /// What stops approval, in plain words. Empty means the action may be
  /// pressed.
  ///
  /// Everything the bridge would refuse is stated here first: an unreadable
  /// host, a repository it cannot use, a branch or a profile it cannot resolve,
  /// and a work item that states no checks and does not acknowledge that none
  /// are required.
  List<String> get blockers => List.unmodifiable([
    if (_repoID.isEmpty) 'Choose the repository the work is on.',
    if (planToSend.trim().isEmpty) 'There is no plan text to hand over.',
    // Open Code Review is shadow evidence: a setting the host cannot resolve
    // stops approval rather than running against an unknown destination. A
    // project that keeps it off is never blocked (factory OCR D2).
    ?ocrBlocker,
    if (_rounds < 1) 'The round allowance must be at least one.',
    if (title.trim().isEmpty) 'Give the work a name.',
    // Checks text that cannot be read is not approvable: posting it would
    // drop every line the parser refused, which is exactly what the sheet
    // shows the person as typed.
    ?checksError,
    // A conversion the bridge already reserved is not refused for moved
    // settings: the settlement question is about that reservation, and the
    // bridge's resume does not read the version.
    if (!_replayingConversion) ?settingsConflict,
    if (choices.failure != null)
      "The host's repositories and models could not be read: "
          '${choices.failure}',
    if (_repoID.isNotEmpty && _repository == null)
      '$_repoID is not a connected repository.',
    ?_repository?.problem,
    ?draftConflictBlocker,
    if (_branch.isEmpty) 'Name the branch the pull request lands on.',
    // A selected pool is the implementer's route (factory provider pools
    // design): the model fields below it are not sent with it, so they are
    // not required, and the pool the host no longer defines stops approval.
    if (_pool.isEmpty) ...[
      if (_implementer.isEmpty) 'Choose a model for the implementer.',
      if (_implementer.isNotEmpty && !choices.hasProviderFor(_implementer))
        'The host configures no provider for $_implementer.',
    ] else if (!choices.hasPool(_pool))
      'The host defines no implementer pool named $_pool.',
    if (_reviewer.isEmpty) 'Choose a model for the reviewer.',
    if (_reviewer.isNotEmpty && !choices.hasProviderFor(_reviewer))
      'The host configures no provider for $_reviewer.',
    if (_checks.isEmpty && !_noRequiredCIAcknowledged)
      'State the checks that must pass, or acknowledge that none is required.',
    for (final criterion in _acceptanceCriteria)
      if (criterion.assertion.trim().isEmpty)
        'Give criterion ${criterion.id} an assertion.',
    for (final criterion in _acceptanceCriteria)
      if (criterion.profile.isNotEmpty &&
          profileNamed(criterion.profile) == null)
        'Criterion ${criterion.id} names a profile the host does not offer.',
  ]);

  /// Whether every field the bridge needs is stated.
  bool get canApprove => blockers.isEmpty;

  /// What a standing draft conflict stops, in the sheet's words, or null.
  ///
  /// Approving a kept draft converts it, and a draft that changed or was
  /// deleted elsewhere is not one this review may freeze. Without this the
  /// primary action stays enabled and [DraftsModel.convert] declines to send
  /// anything — an inert press that reports nothing.
  String? get draftConflictBlocker {
    if (!keepsDraft) return null;
    return switch (drafts!.conflict) {
      DraftConflict.none => null,
      DraftConflict.changedElsewhere =>
        'This draft changed elsewhere. Choose which version to keep before '
            'creating the item.',
      DraftConflict.deletedElsewhere =>
        'This draft was deleted elsewhere. Keep its work as a new draft, or '
            'discard it.',
    };
  }

  /// The plan text this review sends. With a capture bound it is the frozen
  /// plan the bridge froze, never the sheet's editable copy: the capture is
  /// the evidence the person reviewed.
  String get planToSend => boundToSnapshot ? reviewedSnapshot!.plan : plan;

  /// The specification text this review sends: the capture's frozen spec when
  /// one is bound, else the sheet's own.
  String get specToSend => boundToSnapshot ? reviewedSnapshot!.spec : spec;

  /// The selection the draft binds to its capture, when one is bound: the base
  /// commit the capture was taken at, every file it froze with the operation
  /// and the hashes it recorded, and the capture's digest.
  ///
  /// It is null for an unbound review — the new-work dialog reviewed no
  /// capture — because "no selection" and "an empty selection" are different
  /// approvals, and only the first one is true there.
  EditSnapshot? get editSnapshot {
    final snapshot = reviewedSnapshot;
    if (!boundToSnapshot || snapshot == null) return null;
    return EditSnapshot(
      baseCommit: snapshot.baseCommit,
      files: [
        for (final file in snapshot.files)
          SelectedFile(
            path: file.path,
            operation: file.operation,
            baseSHA256: file.baseSHA256,
            contentSHA256: file.contentSHA256,
            executable: file.executable,
          ),
      ],
      sha256: snapshot.sha256,
    );
  }

  /// What the one action does, in plain words (F6 decision 8).
  ///
  /// Creating a factory item is not starting work: the bridge stores a draft,
  /// and the item runs when it is approved in the factory. The words say so
  /// rather than promising a started job.
  String get consequence {
    final rounds = _rounds;
    final snapshot = reviewedSnapshot;
    final draft = boundToSnapshot && snapshot != null
        ? 'This creates a factory draft from the frozen capture '
              '${_short(snapshot.id)} — its plan, its specification and the '
              'files it verified, not the text edited here. Changing the '
              'evidence means taking a fresh capture.'
        : 'This creates a factory draft from the plan text shown here. '
              'Changing the plan means editing it and reviewing it again.';
    return '$draft Work starts when the item is approved in the factory; '
        'nothing runs before that. It then works on $_repoWords, repairs up to '
        '$rounds ${rounds == 1 ? 'round' : 'rounds'} and stops at a pull '
        'request, and the reviewer reads the change.';
  }

  /// The draft the sheet's fields describe. The action posts exactly this.
  FactoryCreate get draft => FactoryCreate(
    requestID: requestID(),
    title: title.trim(),
    plan: planToSend,
    spec: specToSend,
    config: FactoryConfig(
      repoID: _repoID,
      projectRoot: projectRoot,
      // Every bridge is `local` to itself, so the host a handoff names is that
      // one whatever the screen calls it.
      hostID: localHost,
      targetBranch: _branch,
      workspace: _workspace,
      native: _native,
      // A selected pool replaces the implementer's model (factory provider
      // pools design): the bridge refuses a pool and a pinned route together,
      // so the route is not sent with it.
      implementerPool: _pool.isEmpty ? null : _pool,
      implementerRouting: _pool.isEmpty
          ? _route(
              HandoffField.implementer,
              HandoffField.implementerThinking,
              defaults.implementerRouting,
            )
          : null,
      reviewerRouting: _route(
        HandoffField.reviewer,
        HandoffField.reviewerThinking,
        defaults.reviewerRouting,
      ),
      reviewerInstructions: '',
      implementerAuto: true,
      expectedChecks: [for (final check in _checks) check.toKey()],
      noRequiredCIAcknowledged: _noRequiredCIAcknowledged,
      maxRounds: _rounds,
      // The project's own intervals, and 0 where it states none: the bridge
      // then applies its own defaults rather than the sheet inventing them.
      ciPollSeconds: defaults.ciPollSeconds,
      ciWaitSeconds: defaults.ciWaitSeconds,
      ocr: _ocrConfig(),
    ),
    acceptanceCriteria: _acceptanceCriteria.isEmpty
        ? null
        : List.unmodifiable(_acceptanceCriteria),
    editSnapshot: editSnapshot,
    // Normal is the shape a draft authored at normal stores: the field is
    // omitted so an unprioritized handoff keeps the bytes it always had.
    priority: _priority == FactoryPriority.normal ? null : _priority.wire,
  );

  /// This review's request id, made once and kept: two approvals in one review
  /// name the same request, so the second one replays the first rather than
  /// creating a second item. A new review names a new one.
  String requestID() => _requestID ??=
      'app-handoff-$projectRoot-${DateTime.now().microsecondsSinceEpoch}-'
      '$_review';

  /// Posts the draft and keeps the item it made, through the capture's handoff
  /// route when a snapshot is bound and the create route otherwise.
  ///
  /// It refuses while a blocker stands, so a screen cannot post what it is
  /// showing as blocked, and it reads the settings version once more first: an
  /// approval that would freeze settings nobody read is refused, not posted. A
  /// failure leaves [failure] set and posts nothing more: a retry is the
  /// person's decision, and its stable request id makes it a replay.
  ///
  /// A review kept as a working draft is approved by converting it, and the
  /// bridge answers that conversion with an id rather than an item: this
  /// answers null there, and [approvedItemID] is what names the item.
  Future<FactoryItem?> approve() async {
    if (!canApprove) {
      _failure = blockers.first;
      notifyListeners();
      return null;
    }
    // Asking the bridge again about a conversion it already reserved does not
    // re-read the settings: that reservation is bound to the version this
    // review read, and the bridge's resume ignores it. Reading it here would
    // turn the one control offered for an unknown outcome into a complaint
    // about settings the conversion no longer depends on.
    if (!_replayingConversion && !await checkSettings()) {
      _failure = settingsConflict;
      notifyListeners();
      return null;
    }
    _failure = null;
    _failureField = null;
    _convertedItemID = null;
    notifyListeners();
    // A review kept as a working draft is approved by converting that draft:
    // the bridge builds the item from the content it stored, so the item and
    // the draft become one handoff instead of two. A review with no draft, or
    // one bound to a capture, still posts its own request.
    if (keepsDraft) return _convertKeptDraft();
    final request = draft;
    final snapshot = reviewedSnapshot;
    final agent = agentID;
    final handoff = _handoffSnapshot;
    try {
      _created = boundToSnapshot && snapshot != null && agent != null
          ? await handoff!(agent, snapshot.id, request)
          : await _create(request);
    } catch (error) {
      _noteFailure(error);
      notifyListeners();
      return null;
    }
    notifyListeners();
    return _created;
  }

  /// Records a refusal together with the field it names, when it names one
  /// (factory-authoring 2 D2).
  ///
  /// The sheet puts the reason under the control for that field where it draws
  /// one, and in its notice otherwise; keeping the field is what lets it choose.
  void _noteFailure(Object error) {
    _failure = describeFailure(error);
    _failureField = error is BridgeFailure ? error.field : null;
  }

  /// Converts the working draft this review holds and reports what happened.
  ///
  /// A refusal leaves the draft editable with the bridge's reason in
  /// [failure]; an unknown outcome says so and leaves approving available, so
  /// pressing again replays the same conversion rather than starting a second
  /// one. The item the conversion names is [approvedItemID]: the bridge
  /// answers an id, and inventing a whole item here would say more than the
  /// bridge did.
  Future<FactoryItem?> _convertKeptDraft() async {
    final store = drafts!;
    // The review as it stands is what is converted, whether or not the autosave
    // window has passed: an approval before the first edit's window closes —
    // or an untouched review — still names this handoff, and `convert` creates
    // the draft when nothing has been saved yet.
    //
    // Only a draft that takes a write is queued again. A `converting` one has
    // already stored what it is being converted from, and queueing here would
    // leave the review holding text nothing can store — which `convert`
    // declines to freeze, turning "check again" into a refusal to replay.
    if (store.editable) _autosave();
    // The version the review displayed is the one the conversion is bound to,
    // so a project whose settings moved is refused rather than converted
    // against values nobody read.
    final String? id;
    try {
      id = await store.convert(settingsVersion: _reviewed ?? _current);
    } catch (error) {
      _noteFailure(error);
      _conversionOutcome = DraftConversion.uncertain;
      notifyListeners();
      return null;
    }
    _conversionOutcome = store.conversion;
    switch (store.conversion) {
      case DraftConversion.converted:
        _convertedItemID = id ?? store.itemID;
        _failure = null;
        _failureField = null;
      case DraftConversion.refused:
        _failure = store.conversionWords ?? store.failure;
      case DraftConversion.uncertain:
        _failure = store.conversionWords;
      case DraftConversion.none:
        // Nothing was sent. The draft's own failure says why when it has one;
        // otherwise say what the store already knows, so an approval is never
        // a press that answers nothing.
        _failure =
            store.failure ??
            draftConflictBlocker ??
            'Nothing was sent: this draft can no longer be converted.';
    }
    notifyListeners();
    return _created;
  }

  /// Where the last conversion of a kept draft stands.
  DraftConversion get conversionOutcome => _conversionOutcome;

  /// Whether approving asks the bridge again about a conversion that already
  /// reserved its draft.
  ///
  /// A draft the bridge holds as `converting` has been reserved against the
  /// settings this review read, and settling that reservation is not a
  /// decision about settings: the bridge's resume does not read the version.
  /// So the one control offered for an unknown outcome is not refused for
  /// settings that moved after it.
  bool get _replayingConversion =>
      keepsDraft && _conversionOutcome == DraftConversion.uncertain;

  /// An id or a digest, short enough to read on one line.
  static String _short(String value) =>
      value.length <= 8 ? value : value.substring(0, 8);

  // The effective values, each read once so a getter cannot disagree with
  // the draft it builds.
  String get _repoID => (valueOf(HandoffField.repository) as String).trim();
  int get _rounds => (valueOf(HandoffField.rounds) as num).toInt();
  String get _branch => (valueOf(HandoffField.branch) as String).trim();
  String get _environmentValue => valueOf(HandoffField.environment) as String;

  /// The workspace this project's handoff runs in, when it names one: the
  /// factory's own, else the project's agent workspace — never a literal this
  /// build invents.
  String get _projectWorkspace {
    final factory = defaults.factoryWorkspace.trim();
    return factory.isNotEmpty ? factory : defaults.agentWorkspace.trim();
  }

  /// The workspace the draft names: the project's own while the environment
  /// follows it, the path a draft stored when it is one this project no longer
  /// names — an older Studio's, whose value survives as the person's choice
  /// rather than being rewritten to today's project — and empty while the work
  /// runs on the host.
  String get _workspace {
    final value = _environmentValue;
    if (value == workspaceEnvironment) return _projectWorkspace;
    if (value == nativeEnvironment) return '';
    return value;
  }

  bool get _native => _workspace.isEmpty;
  List<ExpectedCheck> get _checks =>
      (valueOf(HandoffField.checks) as List<ExpectedCheck>).toList();
  String get _implementer =>
      (valueOf(HandoffField.implementer) as String).trim();
  String get _reviewer => (valueOf(HandoffField.reviewer) as String).trim();

  String get _repoWords => _repoID.isEmpty ? 'the repository' : _repoID;

  /// The environments this project's handoff may run in, the default first.
  ///
  /// A factory workspace is the only choice there is: that is where the
  /// project's factory work runs. A project that names only an agent workspace
  /// may still run this work on the host. A project that names neither has
  /// nothing but the host, and no menu offers a workspace it does not have.
  List<String> get environmentOptions {
    final offered = <String>[];
    if (defaults.factoryWorkspace.trim().isNotEmpty) {
      offered.add(workspaceEnvironment);
    } else if (defaults.agentWorkspace.trim().isNotEmpty) {
      offered.addAll(const [nativeEnvironment, workspaceEnvironment]);
    } else {
      offered.add(nativeEnvironment);
    }
    // A workspace a draft stored that this project no longer names is still the
    // review's value, so it is offered beside the project's own: the menu can
    // mark what is in force, and choosing one of the project's replaces it.
    // Only an explicit override can add a value, which is what keeps `valueOf`'s
    // default — `environmentOptions.first` — from recursing through here.
    final stored = _overrides[HandoffField.environment];
    if (stored is String &&
        stored != nativeEnvironment &&
        !offered.contains(stored)) {
      offered.add(stored);
    }
    return offered;
  }

  /// The environment's two values: on this host, or in a workspace.
  static const nativeEnvironment = 'On this host';
  static const workspaceEnvironment = 'In a workspace';

  @override
  void dispose() {
    _disposed = true;
    // Added in the constructor, so a draft's conflict reaches what this review
    // says stops approval. Removing it here keeps a store that outlives the
    // review — the composer's menu holds one — from notifying a disposed
    // model.
    drafts?.removeListener(notifyListeners);
    super.dispose();
  }

  /// A pass's routing for the draft: the project's stored object while both
  /// fields are inherited, and the `{model, thinking}` the sheet shows once
  /// either is the person's own.
  ///
  /// The stored object is what the project means, overrides included, so it
  /// travels verbatim — but only while it says what the sheet displays. A
  /// stored object that names no model is not that route: the sheet shows the
  /// route it fell back to, and the draft then sends that one.
  Object? _route(String modelField, String thinkingField, Object? stored) {
    final spec = RouteSpec(
      model: (valueOf(modelField) as String).trim(),
      thinking: (valueOf(thinkingField) as String).trim(),
    );
    if (!isOverridden(modelField) &&
        !isOverridden(thinkingField) &&
        stored != null) {
      final routed = RouteSpec.of(stored);
      if (spec.isEmpty || routed == spec) {
        if (routed.agent.isNotEmpty) {
          final name = preferredRunnableAccount(agents, routed.agent, person);
          if (name != routed.agent) {
            return routed.copyWith(agent: name).toJson();
          }
        }
        return stored;
      }
    }
    final json = spec.toJson();
    return json.isEmpty ? null : json;
  }
}
