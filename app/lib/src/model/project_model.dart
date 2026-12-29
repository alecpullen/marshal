import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart' show ProjectSettingsVersion;
import '../client/contract.g.dart';
import '../client/transport.dart' show BridgeFailure;
import 'agent_accounts.dart';
import 'expected_checks.dart';
import 'fleet_store.dart' show describeFailure;
import 'handoff_model.dart' show FieldSource, OcrProfile, ocrDisclosureOf;
import 'model_choices.dart';
import 'section_model.dart' show SaveState, UnsavedEditsSource;
import 'thread_ref.dart' show ThreadStatus;

// The schedule and watch types the Automations tab lists reach their screens
// through the model, so `ui/` reads `model/` and never `client/`
// (test/boundary_test.dart).
export '../client/contract.g.dart' show Schedule, WatchInfo;

// The readers and the writer are passed in, so their fields stay private: Dart
// has no private named parameter.
// ignore_for_file: prefer_initializing_formals

/// The two interaction modes a project may default new agents to.
const projectModes = ['ask', 'act'];

/// The three places a finished change can land (F6 decision 12).
const projectShipTargets = ['merge', 'push', 'patch'];

/// `auto` is a tri-state: inherit, an explicit on, or an explicit revocation.
///
/// Inherit is not a mode and is never collapsed into false: the settings
/// record stores an absent value for it, and only a deliberate choice writes a
/// boolean.
enum AutoChoice { inherit, on, off }

/// `isolated` is a tri-state too: unset leaves the caller's default.
enum IsolationChoice { inherit, isolated, shared }

/// The copyWith sentinel: a parameter left at this value keeps the draft's
/// own, so an empty list and an inherit choice can still be set on purpose.
const _unset = _Unset();

class _Unset {
  const _Unset();
}

/// One editable field of a project's defaults, as the Defaults tab lists it
/// (F6 decision 12).
///
/// A field is named rather than positional so the tab and a test cannot
/// disagree about which value a row shows.
enum ProjectField {
  agentModel,
  implementerRoute,
  reviewerRoute,
  mode,
  agent,
  agentAccount,
  auto,
  isolation,
  shipTarget,
  targetBranch,
  rounds,
  ciPoll,
  ciWait,
  expectedChecks,
  checksNotWaited,
  reviewerInstructions,
  plannerDelegation,
  answerRecommendation,
  ocr,
  pictureReview,
  quickChecks,
}

/// The Argos project page: its site and its two path segments, when the
/// address is an https project page with exactly two of them; null otherwise.
({String site, List<String> segments})? _argosProject(String raw) {
  final uri = Uri.tryParse(raw.trim());
  if (uri == null || uri.scheme != 'https' || uri.host.isEmpty) return null;
  if (uri.userInfo.isNotEmpty || uri.hasQuery || uri.hasFragment) return null;
  // A single trailing slash is allowed, as the bridge allows it; an empty
  // segment inside the path is not.
  final rawSegments = uri.pathSegments;
  final segments = rawSegments.length == 3 && rawSegments.last.isEmpty
      ? rawSegments.sublist(0, 2)
      : rawSegments;
  if (segments.length != 2 || segments.any((segment) => segment.isEmpty)) {
    return null;
  }
  final host = uri.host.toLowerCase();
  final site = uri.hasPort ? '$host:${uri.port}' : host;
  return (site: site, segments: segments);
}

/// A vault-path-safe, injective slug: lower-case letters and digits stay as
/// they are and anything else, including an upper-case letter, becomes
/// `-<hex>-`, so two different names never slug alike, even across case.
String _argosSlug(String part) {
  final out = StringBuffer();
  for (final rune in part.runes) {
    final letter = rune >= 0x61 && rune <= 0x7a;
    final digit = rune >= 0x30 && rune <= 0x39;
    if (letter || digit) {
      out.writeCharCode(rune);
    } else {
      out.write('-${rune.toRadixString(16)}-');
    }
  }
  return out.toString();
}

/// The vault reference a picture review token is stored under, as
/// `vault:argos/<site>/<owner>/<project>`: the site is named so a token for
/// one Argos site is never sent to another, and each segment is injectively
/// slugged. Empty when the address is not a project page.
String pictureReviewTokenRef(String projectUrl) {
  final project = _argosProject(projectUrl);
  if (project == null) return '';
  final segments = project.segments;
  return 'vault:argos/${_argosSlug(project.site)}/'
      '${_argosSlug(segments[0])}/${_argosSlug(segments[1])}';
}

/// The Argos project the address names, as "owner/project", or null when the
/// address is not a project page.
String? pictureReviewProjectName(String projectUrl) {
  final project = _argosProject(projectUrl);
  return project == null
      ? null
      : '${project.segments[0]}/${project.segments[1]}';
}

/// The site the address names: its host, or null when the address is not a
/// project page.
String? pictureReviewSite(String projectUrl) => _argosProject(projectUrl)?.site;

/// What the Picture review row shows for a model reference: the model's own
/// half of it, or the whole reference when it names no provider.
String pictureReviewModelNameOf(String ref) {
  final model = ref.trim();
  if (model.isEmpty) return '';
  final slash = model.indexOf('/');
  return slash >= 0 && slash < model.length - 1
      ? model.substring(slash + 1)
      : model;
}

/// A picture review setting that cannot be saved as it stands, in plain words.
class PictureReviewError implements Exception {
  const PictureReviewError(this.message);
  final String message;

  @override
  String toString() => message;
}

/// One project's settings as a person is editing them.
///
/// It is a typed view of [ProjectSettings], not a second wire shape: [toJson]
/// produces the document the bridge stores, keeping every member this build
/// does not edit — an unknown routing member, a workspace, a stored host — so
/// opening the page and saving an unrelated field never drops one.
@immutable
class ProjectDraft {
  const ProjectDraft({
    this.agentRoute = const RouteSpec(),
    this.implementerRoute = const RouteSpec(),
    this.reviewerRoute = const RouteSpec(),
    this.mode = '',
    this.agent = '',
    this.agentAccount = '',
    this.auto = AutoChoice.inherit,
    this.isolation = IsolationChoice.inherit,
    this.shipTarget = '',
    this.targetBranch = '',
    this.rounds = '',
    this.ciPoll = '',
    this.ciWait = '',
    this.expectedChecksChoice = ExpectedChecksChoice.inherit,
    this.expectedChecks = const [],
    this.expectedChecksText = '',
    this.checksNotWaited = const [],
    this.reviewerInstructions = '',
    this.plannerDelegation = false,
    this.designatedClient = '',
    this.answerRecommendation = true,
    this.ocrMode = '',
    this.ocrProfile = '',
    this.ocrDigest = '',
    this.pictureReviewEnabled = false,
    this.pictureReviewProjectUrl = '',
    this.pictureReviewTokenRef = '',
    this.pictureReviewModel = '',
    this.pictureReviewFirstLook = '',
    this.quickChecksNits = '',
    this.quickChecksScreens = '',
    this.quickChecksScreensModel = '',
  });

  /// Reads [settings] as the tab draws it. An absent value stays empty, which
  /// is what "inherit" looks like.
  ///
  /// [ocrProfiles] is the offered list the model read, when the document being
  /// read did not carry one: a write's answer names the stored settings alone,
  /// so the profile choices the page is showing come from the read that
  /// offered them.
  factory ProjectDraft.of(
    ProjectSettings settings, {
    List<FactoryOCRProfile>? ocrProfiles,
  }) {
    final factory = settings.factoryDefaults;
    final expectedChecks = [
      for (final check in factory?.expectedChecks ?? const <FactoryCheckKey>[])
        ExpectedCheck.of(check),
    ];
    final checksNotWaited = [
      for (final check in factory?.checksNotWaited ?? const <FactoryCheckKey>[])
        ExpectedCheck.of(check),
    ];
    return ProjectDraft(
      agentRoute: RouteSpec.of(settings.routing),
      implementerRoute: RouteSpec.of(factory?.implementerRouting),
      reviewerRoute: RouteSpec.of(factory?.reviewerRouting),
      mode: settings.mode ?? '',
      agent: settings.agent ?? '',
      agentAccount: settings.agentAccount ?? '',
      auto: switch (settings.auto) {
        true => AutoChoice.on,
        false => AutoChoice.off,
        null => AutoChoice.inherit,
      },
      isolation: switch (settings.isolated) {
        true => IsolationChoice.isolated,
        false => IsolationChoice.shared,
        null => IsolationChoice.inherit,
      },
      shipTarget: settings.shipTarget ?? '',
      targetBranch: factory?.targetBranch ?? '',
      rounds: _number(factory?.maxRounds),
      ciPoll: _number(factory?.ciPollSeconds),
      ciWait: _number(factory?.ciWaitSeconds),
      expectedChecksChoice: expectedChecks.isEmpty
          ? ExpectedChecksChoice.inherit
          : ExpectedChecksChoice.custom,
      expectedChecks: expectedChecks,
      expectedChecksText: formatExpectedChecks(expectedChecks),
      checksNotWaited: checksNotWaited,
      reviewerInstructions: factory?.reviewerInstructions ?? '',
      plannerDelegation: settings.plannerDelegationEnabled ?? false,
      designatedClient: settings.designatedMCPClientID ?? '',
      answerRecommendation: factory?.autoAnswerRecommendation ?? true,
      ocrMode: _ocrMode(factory?.ocr?.mode),
      ocrProfile: (factory?.ocr?.profile ?? '').trim(),
      ocrDigest: _ocrDigestOf(
        ocrProfiles ?? settings.ocrProfiles,
        factory?.ocr?.profile,
      ),
      pictureReviewEnabled: settings.pictureReview?.enabled ?? false,
      pictureReviewProjectUrl: settings.pictureReview?.projectURL ?? '',
      pictureReviewTokenRef: settings.pictureReview?.tokenRef ?? '',
      pictureReviewModel: settings.pictureReview?.model ?? '',
      pictureReviewFirstLook: settings.pictureReview?.firstLook ?? '',
      quickChecksNits: (settings.quickChecks?.nits ?? '').trim(),
      quickChecksScreens: (settings.quickChecks?.screens ?? '').trim(),
      quickChecksScreensModel: (settings.quickChecks?.screensModel ?? '')
          .trim(),
    );
  }

  /// The bridge's own spelling of a stated mode: `off`, `shadow`, `assisted`,
  /// or empty when the project states none — an absent setting stays absent,
  /// so a project that never chose OCR carries no `ocr` member at all.
  static String _ocrMode(String? mode) {
    final word = (mode ?? '').trim().toLowerCase();
    return word == 'shadow' || word == 'assisted' || word == 'off' ? word : '';
  }

  /// The digest the host offered for [alias] when the draft was read: what the
  /// person's choice was made against. Empty when the host offers no such
  /// profile, which is a choice that has to be made again anyway.
  static String _ocrDigestOf(List<FactoryOCRProfile>? offered, String? alias) {
    final name = (alias ?? '').trim();
    if (name.isEmpty) return '';
    for (final profile in offered ?? const <FactoryOCRProfile>[]) {
      if (profile.alias.trim() == name) return profile.digest.trim();
    }
    return '';
  }

  /// The `{model, thinking}` new agents of the project run as.
  final RouteSpec agentRoute;

  /// The implementer pass's own route, or empty when it follows [agentRoute].
  final RouteSpec implementerRoute;

  /// The reviewer pass's own route, or empty when it follows [agentRoute].
  final RouteSpec reviewerRoute;

  final String mode;

  /// The external agent a person's own start uses in this project, by the name
  /// the settings store, or "" for Marshal's own.
  ///
  /// A stored name this host no longer configures is kept as it is: the
  /// composer reports it, and an unrelated save must not drop it.
  final String agent;

  /// Whose external agent account approved work uses: `''` the one the work
  /// names, `approver` the approver's own (docs/team-accounts, T10).
  final String agentAccount;

  final AutoChoice auto;
  final IsolationChoice isolation;
  final String shipTarget;

  final String targetBranch;

  /// Counts are held as typed text, so a cleared field stays absent rather
  /// than becoming a zero the bridge would store.
  final String rounds;
  final String ciPoll;
  final String ciWait;

  /// Whether the project states its own checks.
  ///
  /// [ExpectedChecksChoice.inherit] states nothing, which is the only state
  /// that clears a stored list: `FactoryDefaults.ExpectedChecks` carries
  /// `omitempty`, so an empty custom list serialises as absent too, and only
  /// inherit restores the follow-the-defaults behaviour.
  final ExpectedChecksChoice expectedChecksChoice;

  /// The project's own checks, when it states any.
  final List<ExpectedCheck> expectedChecks;

  /// The checks as the canonical raw lines the person edits. Kept verbatim
  /// while it does not parse, so an edit is never silently dropped.
  final String expectedChecksText;

  /// Checks the factory does not wait for in this project while they are
  /// pending. A check a plan expects is waited for all the same.
  final List<ExpectedCheck> checksNotWaited;

  final String reviewerInstructions;
  final bool plannerDelegation;
  final String designatedClient;

  /// Whether the factory answers a worker's question with the worker's own
  /// in-scope recommendation instead of waiting for a person. On is the
  /// default, so a project that says nothing gets the behaviour.
  final bool answerRecommendation;

  /// The project's Open Code Review mode: `off` unless it states `shadow`
  /// (factory OCR D1-D4).
  final String ocrMode;

  /// The profile alias the shadow setting names, or empty for none. A project
  /// default names a profile, never a destination: the host resolves it.
  final String ocrProfile;

  /// The digest the host offered for [ocrProfile] when this draft was read —
  /// what the person's choice was made against. A profile whose offered digest
  /// has changed since is a different destination, so the choice has to be
  /// made again (factory OCR D2). It is never written: a default carries no
  /// descriptor.
  ///
  /// This comparison holds while the page holds the draft. A choice saved
  /// before the profile changed is refused by the bridge at approval
  /// (`factoryVerifyOCRConfig`), which compares the stored digest against the
  /// profile the host offers now.
  final String ocrDigest;

  /// Whether the factory has the model look at the screens a visual test build
  /// changed (factory picture review P1).
  final bool pictureReviewEnabled;

  /// The Argos project's page address, such as
  /// "https://argos.example.com/team/site".
  final String pictureReviewProjectUrl;

  /// The stored read-only project token's reference, as `vault:<path>`. The
  /// token itself is never part of the draft.
  final String pictureReviewTokenRef;

  /// The provider/model that looks at the pictures.
  final String pictureReviewModel;

  /// How quick decisions take part in the picture review: '', 'record' or
  /// 'decide'.
  final String pictureReviewFirstLook;

  /// How quick decisions treat a review's nits: '' is off, 'record' keeps the
  /// answers, 'on' uses them (spec O3).
  final String quickChecksNits;

  /// How quick decisions look at a worker's screens: '' is off, 'record' keeps
  /// the answers, 'on' tells the reviewer where to look (own screens V4).
  final String quickChecksScreens;

  /// The provider/model that takes the second look at a flagged screen.
  final String quickChecksScreensModel;

  /// This draft with the named fields replaced.
  ///
  /// The checks members take a sentinel rather than `??`, so an empty list,
  /// an empty text and [ExpectedChecksChoice.inherit] can be set on purpose.
  ProjectDraft copyWith({
    RouteSpec? agentRoute,
    RouteSpec? implementerRoute,
    RouteSpec? reviewerRoute,
    String? mode,
    String? agent,
    String? agentAccount,
    AutoChoice? auto,
    IsolationChoice? isolation,
    String? shipTarget,
    String? targetBranch,
    String? rounds,
    String? ciPoll,
    String? ciWait,
    Object? expectedChecksChoice = _unset,
    Object? expectedChecks = _unset,
    Object? expectedChecksText = _unset,
    Object? checksNotWaited = _unset,
    String? reviewerInstructions,
    bool? plannerDelegation,
    String? designatedClient,
    bool? answerRecommendation,
    String? ocrMode,
    String? ocrProfile,
    String? ocrDigest,
    bool? pictureReviewEnabled,
    String? pictureReviewProjectUrl,
    String? pictureReviewTokenRef,
    String? pictureReviewModel,
    String? pictureReviewFirstLook,
    String? quickChecksNits,
    String? quickChecksScreens,
    String? quickChecksScreensModel,
  }) => ProjectDraft(
    agentRoute: agentRoute ?? this.agentRoute,
    implementerRoute: implementerRoute ?? this.implementerRoute,
    reviewerRoute: reviewerRoute ?? this.reviewerRoute,
    mode: mode ?? this.mode,
    agent: agent ?? this.agent,
    agentAccount: agentAccount ?? this.agentAccount,
    auto: auto ?? this.auto,
    isolation: isolation ?? this.isolation,
    shipTarget: shipTarget ?? this.shipTarget,
    targetBranch: targetBranch ?? this.targetBranch,
    rounds: rounds ?? this.rounds,
    ciPoll: ciPoll ?? this.ciPoll,
    ciWait: ciWait ?? this.ciWait,
    expectedChecksChoice: expectedChecksChoice == _unset
        ? this.expectedChecksChoice
        : expectedChecksChoice as ExpectedChecksChoice,
    expectedChecks: expectedChecks == _unset
        ? this.expectedChecks
        : expectedChecks as List<ExpectedCheck>,
    expectedChecksText: expectedChecksText == _unset
        ? this.expectedChecksText
        : expectedChecksText as String,
    checksNotWaited: checksNotWaited == _unset
        ? this.checksNotWaited
        : checksNotWaited as List<ExpectedCheck>,
    reviewerInstructions: reviewerInstructions ?? this.reviewerInstructions,
    plannerDelegation: plannerDelegation ?? this.plannerDelegation,
    designatedClient: designatedClient ?? this.designatedClient,
    answerRecommendation: answerRecommendation ?? this.answerRecommendation,
    ocrMode: ocrMode ?? this.ocrMode,
    ocrProfile: ocrProfile ?? this.ocrProfile,
    ocrDigest: ocrDigest ?? this.ocrDigest,
    pictureReviewEnabled: pictureReviewEnabled ?? this.pictureReviewEnabled,
    pictureReviewProjectUrl:
        pictureReviewProjectUrl ?? this.pictureReviewProjectUrl,
    pictureReviewTokenRef: pictureReviewTokenRef ?? this.pictureReviewTokenRef,
    pictureReviewModel: pictureReviewModel ?? this.pictureReviewModel,
    pictureReviewFirstLook:
        pictureReviewFirstLook ?? this.pictureReviewFirstLook,
    quickChecksNits: quickChecksNits ?? this.quickChecksNits,
    quickChecksScreens: quickChecksScreens ?? this.quickChecksScreens,
    quickChecksScreensModel:
        quickChecksScreensModel ?? this.quickChecksScreensModel,
  );

  /// What the implementer pass runs on right now: its own route, or the
  /// project's agent default when it states none (F6 decision 12).
  RouteSpec get effectiveImplementer =>
      implementerRoute.isEmpty ? agentRoute : implementerRoute;

  /// What the reviewer pass runs on right now, the same way.
  RouteSpec get effectiveReviewer =>
      reviewerRoute.isEmpty ? agentRoute : reviewerRoute;

  /// The document the bridge stores: every member it already holds, with the
  /// fields this draft edits replaced. A field the person did not state is
  /// absent, never a fallback.
  Map<String, dynamic> toJson(ProjectSettings stored) {
    final json = stored.toJson();
    // The host's safe OCR profile choices ride a settings read and are never
    // stored: a document this build writes does not carry them, so saving an
    // unrelated field never echoes host state back as project configuration
    // (factory OCR D2).
    json.remove('ocrProfiles');
    _putRoute(json, 'routing', stored.routing, agentRoute);
    _putOrRemove(json, 'mode', mode.trim());
    _putOrRemove(json, 'agent', agent.trim());
    // "" and "approver" are the two answers; "" is stored as nothing.
    _putOrRemove(json, 'agentAccount', agentAccount.trim());
    switch (auto) {
      case AutoChoice.inherit:
        json.remove('auto');
      case AutoChoice.on:
        json['auto'] = true;
      case AutoChoice.off:
        json['auto'] = false;
    }
    switch (isolation) {
      case IsolationChoice.inherit:
        json.remove('isolated');
      case IsolationChoice.isolated:
        json['isolated'] = true;
      case IsolationChoice.shared:
        json['isolated'] = false;
    }
    _putOrRemove(json, 'shipTarget', shipTarget);

    final factory = <String, dynamic>{...?stored.factoryDefaults?.toJson()};
    _putRoute(
      factory,
      'implementerRouting',
      stored.factoryDefaults?.implementerRouting,
      implementerRoute,
    );
    _putRoute(
      factory,
      'reviewerRouting',
      stored.factoryDefaults?.reviewerRouting,
      reviewerRoute,
    );
    _putOrRemove(factory, 'targetBranch', targetBranch.trim());
    _putCount(factory, 'maxRounds', rounds);
    _putCount(factory, 'ciPollSeconds', ciPoll);
    _putCount(factory, 'ciWaitSeconds', ciWait);
    switch (expectedChecksChoice) {
      case ExpectedChecksChoice.inherit:
        factory.remove('expectedChecks');
      case ExpectedChecksChoice.custom:
        factory['expectedChecks'] = [
          for (final check in expectedChecks) check.toKey().toJson(),
        ];
    }
    _putOrRemove(factory, 'reviewerInstructions', reviewerInstructions.trim());
    if (checksNotWaited.isEmpty) {
      factory.remove('checksNotWaited');
    } else {
      factory['checksNotWaited'] = [
        for (final check in checksNotWaited) check.toKey().toJson(),
      ];
    }
    // On is the bridge's own default, so a project that leaves it on stores
    // nothing; only turning it off is a value worth carrying.
    if (answerRecommendation) {
      factory.remove('autoAnswerRecommendation');
    } else {
      factory['autoAnswerRecommendation'] = false;
    }
    // Open Code Review: a default states a mode and a profile alias, never a
    // descriptor — the host resolves it for each handoff (factory OCR D2). A
    // project that states nothing carries no `ocr` member at all, so a
    // document written before OCR existed keeps its bytes.
    final ocrModeWord = ocrMode.trim().toLowerCase();
    final profile = ocrProfile.trim();
    if (ocrModeWord.isEmpty && profile.isEmpty) {
      factory.remove('ocr');
    } else {
      final ocr = <String, dynamic>{...?stored.factoryDefaults?.ocr?.toJson()};
      // A resolved descriptor is never stored as a default, even one a stored
      // record somehow carried: only the mode and the alias are the project's.
      ocr.remove('digest');
      ocr.remove('origin');
      ocr.remove('model');
      ocr.remove('version');
      ocr['mode'] = ocrModeWord == 'assisted'
          ? 'assisted'
          : (ocrModeWord == 'shadow' ? 'shadow' : 'off');
      if (profile.isEmpty) {
        ocr.remove('profile');
      } else {
        ocr['profile'] = profile;
      }
      factory['ocr'] = ocr;
    }
    if (factory.isEmpty) {
      json.remove('factoryDefaults');
    } else {
      json['factoryDefaults'] = factory;
    }

    // Picture review: written only when something is set, keeping members this
    // build does not know, as `ocr` does.
    final pictureUrl = pictureReviewProjectUrl.trim();
    final pictureToken = pictureReviewTokenRef.trim();
    final pictureModel = pictureReviewModel.trim();
    final firstLook = switch (pictureReviewFirstLook.trim().toLowerCase()) {
      'record' => 'record',
      'decide' => 'decide',
      _ => '',
    };
    if (!pictureReviewEnabled &&
        pictureUrl.isEmpty &&
        pictureToken.isEmpty &&
        pictureModel.isEmpty &&
        firstLook.isEmpty) {
      json.remove('pictureReview');
    } else {
      final review = <String, dynamic>{...?stored.pictureReview?.toJson()};
      review['enabled'] = pictureReviewEnabled;
      review['projectUrl'] = pictureUrl;
      review['tokenRef'] = pictureToken;
      review['model'] = pictureModel;
      if (firstLook.isEmpty) {
        review.remove('firstLook');
      } else {
        review['firstLook'] = firstLook;
      }
      json['pictureReview'] = review;
    }

    // Quick decisions: a mode for each use, keeping members this build does
    // not know, as `ocr` and `pictureReview` do.
    final quickNits = quickChecksNits.trim();
    final quickScreens = quickChecksScreens.trim();
    final quickScreensModel = quickChecksScreensModel.trim();
    final quick = <String, dynamic>{...?stored.quickChecks?.toJson()};
    if (quickNits.isEmpty) {
      quick.remove('nits');
    } else {
      quick['nits'] = quickNits;
    }
    if (quickScreens.isEmpty) {
      quick.remove('screens');
    } else {
      quick['screens'] = quickScreens;
    }
    if (quickScreensModel.isEmpty) {
      quick.remove('screensModel');
    } else {
      quick['screensModel'] = quickScreensModel;
    }
    if (quick.isEmpty) {
      json.remove('quickChecks');
    } else {
      json['quickChecks'] = quick;
    }

    if (plannerDelegation) {
      json['plannerDelegationEnabled'] = true;
      _putOrRemove(json, 'designatedMCPClientId', designatedClient.trim());
    } else {
      // Off stores no client at all: a client that was never designated
      // answers nothing, and a stale id would name one that could.
      json.remove('plannerDelegationEnabled');
      json.remove('designatedMCPClientId');
    }
    return json;
  }

  /// Writes [spec] onto [target]'s routing object, keeping every member the
  /// bridge sent that this build does not edit. An empty spec removes the
  /// keys it owns, so an inherited pass stores nothing.
  static void _putRoute(
    Map<String, dynamic> target,
    String key,
    Object? routing,
    RouteSpec spec,
  ) {
    final route = <String, dynamic>{
      if (routing is Map<String, dynamic>) ...routing,
    };
    route
      ..remove('model')
      ..remove('thinking');
    route.addAll(spec.toJson());
    if (route.isEmpty) {
      target.remove(key);
    } else {
      target[key] = route;
    }
  }

  static void _putOrRemove(
    Map<String, dynamic> target,
    String key,
    String value,
  ) {
    if (value.isEmpty) {
      target.remove(key);
    } else {
      target[key] = value;
    }
  }

  /// A count the person typed: a positive whole number is stored, anything
  /// else (empty, zero, not a number) is an absent field.
  static void _putCount(Map<String, dynamic> target, String key, String text) {
    final value = int.tryParse(text.trim());
    if (value == null || value <= 0) {
      target.remove(key);
    } else {
      target[key] = value;
    }
  }

  static String _number(int? value) =>
      value == null || value <= 0 ? '' : '$value';
}

/// One agent a new conversation in a project may start on, as the Defaults
/// tab lists it (plan 2 Task 12): the name the settings store, and the title a
/// row shows.
///
/// It is a view of one entry of the host's `ExternalAgents`, so `ui/` draws
/// model data and never touches the wire types (`app/test/boundary_test.dart`).
@immutable
class ProjectAgent {
  const ProjectAgent({required this.name, required this.title});

  /// What the project's settings store: the entry's name.
  final String name;

  /// What a row shows: the entry's title, or its name when it has none.
  final String title;
}

/// One plan run as a project page lists it (F6 decision 12): the agent it runs
/// on, what it is doing and how far it has got.
///
/// It is a view of the contract's `RunListEntry`, so the page draws model data
/// and never touches the wire types (`app/test/boundary_test.dart`). The digest
/// travels beside the words, so the shell can open the run's own thread from a
/// row without a second read.
@immutable
class ProjectRun {
  const ProjectRun({
    required this.agentID,
    required this.name,
    required this.project,
    required this.at,
    required this.status,
    required this.headline,
    required this.line,
    required this.progress,
    this.digest,
  });

  factory ProjectRun.of(RunListEntry entry) {
    final raw = entry.run;
    final digest = raw is Map<String, dynamic> ? _readDigest(raw) : null;
    final error = (entry.error ?? '').trim();
    final phase = (digest?.phase ?? '').trim();
    final branch = (digest?.branch ?? '').trim();
    final line = error.isNotEmpty
        ? error
        : [
            if (phase.isNotEmpty) phase,
            if (branch.isNotEmpty) branch,
          ].join(' · ');
    final progress = digest == null
        ? 'No digest yet'
        : '${digest.doneTasks} of ${digest.totalTasks}';
    return ProjectRun(
      agentID: entry.agentID,
      name: (entry.name ?? '').trim(),
      project: entry.project,
      at: DateTime.fromMillisecondsSinceEpoch(entry.at),
      status: _statusOf(digest),
      headline: progress,
      line: line.isEmpty ? 'On ${entry.agentID}' : line,
      progress: progress,
      digest: raw is Map<String, dynamic> ? raw : null,
    );
  }

  /// The agent whose session the run is.
  final String agentID;

  /// What the bridge calls the run, or "" when it names none.
  final String name;

  /// The project the agent works in.
  final String project;

  /// When the digest last arrived.
  final DateTime at;

  /// What the run's thread row says it is doing.
  final ThreadStatus status;

  /// How far it has got, in one line.
  final String headline;

  /// What it is doing now: its phase and branch, or its error.
  final String line;

  /// How many tasks are done, in words.
  final String progress;

  /// The digest the list carried, raw, so a thread opened from this row can
  /// draw the run's lanes.
  final Map<String, dynamic>? digest;

  /// A run's digest, when the entry carries one this build can read.
  static SDDRun? _readDigest(Map<String, dynamic> raw) {
    try {
      return SDDRun.fromJson(raw);
    } catch (_) {
      return null;
    }
  }

  static ThreadStatus _statusOf(SDDRun? digest) {
    if (digest == null) return ThreadStatus.idle;
    if (digest.finished) {
      return digest.succeeded ? ThreadStatus.ready : ThreadStatus.failed;
    }
    return digest.active ? ThreadStatus.running : ThreadStatus.idle;
  }
}

/// One repository mirror's freshness, as the Health tab reads it.
@immutable
class ProjectMirror {
  const ProjectMirror({
    required this.repoID,
    required this.present,
    required this.ageSeconds,
    required this.head,
  });

  final String repoID;
  final bool present;
  final int ageSeconds;
  final String head;
}

/// Whether a project's default workspace resolves and is built.
@immutable
class ProjectWorkspaceHealth {
  const ProjectWorkspaceHealth({
    required this.ref,
    required this.resolves,
    required this.built,
    required this.error,
  });

  final String ref;
  final bool resolves;
  final bool built;
  final String error;
}

/// A project's health as the Health tab draws it (F6 decision 12).
@immutable
class ProjectHealthView {
  const ProjectHealthView({
    required this.gateRunnable,
    required this.mirrors,
    required this.orphans,
    required this.trust,
    required this.verifyBuild,
    required this.verifyTest,
    this.workspace,
  });

  factory ProjectHealthView.of(ProjectHealth health) => ProjectHealthView(
    gateRunnable: health.gateRunnable,
    mirrors: [
      for (final mirror in health.mirrorFresh)
        ProjectMirror(
          repoID: mirror.repoID,
          present: mirror.present,
          ageSeconds: mirror.ageSeconds ?? 0,
          head: mirror.head ?? '',
        ),
    ],
    orphans: health.orphanWorktrees,
    trust: health.trust,
    verifyBuild: health.verify.build,
    verifyTest: health.verify.test,
    workspace: health.workspaceResolves == null
        ? null
        : ProjectWorkspaceHealth(
            ref: health.workspaceResolves!.ref,
            resolves: health.workspaceResolves!.resolves,
            built: health.workspaceResolves!.built,
            error: health.workspaceResolves!.error ?? '',
          ),
  );

  /// "yes", "no" or "unknown": whether the verify gate can run.
  final String gateRunnable;

  final List<ProjectMirror> mirrors;
  final List<String> orphans;
  final String trust;

  /// The gate's commands, or "" when unset.
  final String verifyBuild;
  final String verifyTest;

  final ProjectWorkspaceHealth? workspace;
}

/// One row of a discovery report, in words the Health tab prints.
@immutable
class DiscoveryRow {
  const DiscoveryRow(this.name, this.description, this.value);

  final String name;
  final String description;
  final String value;
}

/// A repository discovery report as the Health tab draws it (F6 decision 12).
@immutable
class DiscoveryView {
  const DiscoveryView({
    required this.status,
    required this.forge,
    required this.revision,
    required this.branch,
    required this.error,
    required this.capabilities,
    required this.facts,
    required this.recommended,
    required this.gaps,
    this.worktreePath = '',
    this.worktreeDirty = false,
  });

  factory DiscoveryView.of(DiscoveryReport report) => DiscoveryView(
    status: report.status,
    forge: report.forge,
    revision: report.revision ?? '',
    branch: report.branch ?? '',
    error: report.error ?? '',
    worktreePath: report.worktree?.path ?? '',
    worktreeDirty: report.worktree?.dirty == true,
    capabilities: [
      for (final capability in report.capabilities)
        DiscoveryRow(
          capability.key,
          (capability.detail ?? '').isEmpty
              ? 'A capability the forge offers'
              : capability.detail!,
          _word(capability.state.wire),
        ),
    ],
    facts: [
      for (final fact in report.facts)
        DiscoveryRow(
          fact.kind,
          (fact.detail ?? '').isEmpty
              ? 'Detected in ${fact.source}'
              : fact.detail!,
          fact.value,
        ),
    ],
    recommended: [
      for (final suggestion in report.recommended)
        DiscoveryRow(suggestion.kind, suggestion.reason, suggestion.value),
    ],
    gaps: [
      for (final gap in report.gaps)
        DiscoveryRow(gap.key, gap.detail, _word(gap.state.wire)),
    ],
  );

  final String status;
  final String forge;
  final String revision;
  final String branch;
  final String error;
  final String worktreePath;
  final bool worktreeDirty;
  final List<DiscoveryRow> capabilities;
  final List<DiscoveryRow> facts;
  final List<DiscoveryRow> recommended;
  final List<DiscoveryRow> gaps;

  /// A capability state in words: the bridge's own spelling, spaced.
  static String _word(String state) => state.trim().replaceAll('_', ' ');
}

/// A project's forge automations, as the Automations tab summarises them.
@immutable
class ProjectAutomations {
  const ProjectAutomations({
    required this.reviewBotOn,
    required this.reviewBotRepo,
    required this.ciFixerOn,
    required this.ciFixerBranches,
    required this.autoFix,
  });

  factory ProjectAutomations.of(Automations automations) => ProjectAutomations(
    reviewBotOn: automations.reviewBot?.enabled,
    reviewBotRepo: automations.reviewBot?.repoID ?? '',
    ciFixerOn: automations.ciFixer?.enabled,
    ciFixerBranches: automations.ciFixer?.branches ?? const [],
    autoFix: automations.autoFix,
  );

  final bool? reviewBotOn;
  final String reviewBotRepo;
  final bool? ciFixerOn;
  final List<String> ciFixerBranches;
  final bool? autoFix;
}

/// One project's page state (F6 decision 12): its settings and the ETag that
/// names them, its health, its discovery report and the runs it has.
///
/// Saves are conditional: every write sends the tag the screen read as
/// `If-Match`, so a change another surface made in between is never
/// overwritten. A refusal that names a tag the bridge no longer holds is
/// [SaveState.stale]: the edit is kept, the page says so, and a reload puts
/// the bridge's document beneath it.
///
/// The model reads settings, health, runs and discovery and nothing else; the
/// board's items come from the one factory store that polls them (F6 decision
/// 14) and the tab draws what this model holds (design-system.md §5).
class ProjectModel extends ChangeNotifier implements UnsavedEditsSource {
  ProjectModel({
    required this.root,
    required this.name,
    required Future<ProjectSettingsVersion> Function() read,
    required Future<ProjectSettingsVersion> Function(
      ProjectSettings settings,
      String? etag,
    )
    write,
    Future<ProjectHealth> Function()? readHealth,
    Future<Map<String, dynamic>> Function()? readTrust,
    Future<Map<String, dynamic>> Function(HookTrustDecision)? writeTrust,
    Future<List<RunListEntry>> Function()? readRuns,
    Future<DiscoveryReport> Function(String repoID)? discover,
    Future<List<Schedule>> Function()? readSchedules,
    Future<List<WatchInfo>> Function()? readWatches,
    Future<ExternalAgents> Function()? readAgents,
    Future<String?> Function()? person,
    Future<List<ModelChoice>> Function()? readModels,
    Future<String?> Function()? readQuickDecisions,
    Future<List<Repo>> Function()? readRepos,
    Future<CommitStatusContexts> Function(String repoID, String? branch)?
    readStatusContexts,
    Future<void> Function(String ref, String value)? putSecret,
    String? Function(String agentID)? projectOfAgent,
    DateTime Function()? now,
  }) : _read = read,
       _write = write,
       _readHealth = readHealth,
       _readTrust = readTrust,
       _writeTrust = writeTrust,
       _readRuns = readRuns,
       _discover = discover,
       _readSchedules = readSchedules,
       _readWatches = readWatches,
       _readAgents = readAgents,
       _readPerson = person,
       _readModels = readModels,
       _readQuickDecisions = readQuickDecisions,
       _readRepos = readRepos,
       _readStatusContexts = readStatusContexts,
       _putSecret = putSecret,
       _projectOfAgent = projectOfAgent,
       _now = now ?? DateTime.now;

  /// A model holding fixture state for screen tests and the gallery.
  factory ProjectModel.fixture({
    required String root,
    required String name,
    ProjectHealthView? health,
    Map<String, dynamic>? trustReview,
    List<HookInfo>? trustHooks,
    bool trustBusy = false,
    String? trustError,
    String? healthError,
    bool healthLoading = false,
    DateTime Function()? now,
  }) {
    final model = ProjectModel(
      root: root,
      name: name,
      read: () async => ProjectSettingsVersion(
        settings: const ProjectSettings(intake: ProjectIntake()),
        etag: '',
      ),
      write: (settings, etag) async =>
          ProjectSettingsVersion(settings: settings, etag: etag ?? ''),
      now: now,
    );
    model._health = health;
    model._trustReview = trustReview;
    // Derive the hooks from the review payload when the caller doesn't pass
    // them separately, so fixtures catch a regression in hook derivation.
    model._trustHooks =
        trustHooks ?? _hooksFrom(trustReview ?? const <String, dynamic>{});
    model._trustBusy = trustBusy;
    model._trustError = trustError;
    model._healthError = healthError;
    model._healthLoading = healthLoading;
    return model;
  }

  /// The project's root, its id everywhere else in the app.
  final String root;

  /// What the page calls it: its directory's name.
  final String name;

  final Future<ProjectSettingsVersion> Function() _read;
  final Future<ProjectSettingsVersion> Function(
    ProjectSettings settings,
    String? etag,
  )
  _write;

  /// The health report's reader. Null leaves the Health tab saying that it
  /// cannot read one rather than drawing an empty report.
  final Future<ProjectHealth> Function()? _readHealth;

  /// The owner review of this project's trust, and its writer. Both are
  /// optional: a host that wires neither leaves the Health tab with the plain
  /// trust row and no decision controls.
  final Future<Map<String, dynamic>> Function()? _readTrust;
  final Future<Map<String, dynamic>> Function(HookTrustDecision)? _writeTrust;

  /// The run list's reader. Null leaves the Work tab's runs section saying
  /// that it is not read here.
  final Future<List<RunListEntry>> Function()? _readRuns;

  final Future<DiscoveryReport> Function(String repoID)? _discover;

  /// The schedules and watches read for the Automations tab, and the resolver
  /// that says which project a watch's agent belongs to. All three are
  /// optional: a host that wires none leaves the tab with its forge rows.
  final Future<List<Schedule>> Function()? _readSchedules;
  final Future<List<WatchInfo>> Function()? _readWatches;
  final String? Function(String agentID)? _projectOfAgent;

  /// The host's external agents, read for the Defaults tab's Agent row. Null
  /// leaves the row offering Marshal alone.
  final Future<ExternalAgents> Function()? _readAgents;

  /// Who is asking on this host, for suggesting their account when the Agent
  /// row starts on an agent they have not chosen here before.
  final Future<String?> Function()? _readPerson;

  /// The models the host serves, read for the Defaults tab's model pickers.
  /// Null leaves each picker offering the ref it already holds, which is what
  /// the sheet's own text field is for.
  final Future<List<ModelChoice>> Function()? _readModels;

  /// The quick decisions model the host names, read for the picture review
  /// sheet's hint. Null or empty means the host names none.
  final Future<String?> Function()? _readQuickDecisions;

  /// The host's registered repositories, read for the Defaults tab's
  /// expected-checks editor: the project's repository says which forge the
  /// checks are for, and a Gitea or Forgejo repository offers commit status
  /// contexts only. Null leaves the editor offering both kinds.
  final Future<List<Repo>> Function()? _readRepos;

  /// The commit status contexts a branch's recent commits carry, read when the
  /// checks editor is asked to suggest them. Null leaves the editor asking a
  /// person to type them.
  final Future<CommitStatusContexts> Function(String repoID, String? branch)?
  _readStatusContexts;

  /// Stores one secret value by its vault reference. Null leaves the picture
  /// review sheet saying this host cannot store the token.
  final Future<void> Function(String ref, String value)? _putSecret;

  final DateTime Function() _now;

  ProjectSettings? _stored;
  String? _etag;
  ProjectDraft? _draft;
  SaveState _saveState = SaveState.clean;
  String? _saveError;
  bool _loading = false;
  bool _loaded = false;
  String? _error;
  ProjectHealthView? _health;
  bool _healthLoading = false;
  String? _healthError;
  Map<String, dynamic>? _trustReview;
  List<HookInfo> _trustHooks = const [];
  bool _trustBusy = false;
  String? _trustError;
  List<ProjectRun> _runs = const [];
  bool _runsLoading = false;
  String? _runsError;
  DiscoveryView? _discovery;
  bool _discovering = false;
  String? _discoveryError;

  /// The project's repository and the commit status contexts its branch was
  /// seen to carry, for the Defaults tab's expected-checks editor. Both are
  /// read on demand: nothing here changes a setting.
  Repo? _projectRepo;
  bool _repoRead = false;
  List<String> _statusContexts = const [];
  bool _statusContextsLoading = false;
  String? _statusContextsError;
  bool _statusContextsAsked = false;

  /// The project's own schedules and the watches its agents started, as the
  /// Automations tab lists them. Empty until a read answers, and after a read
  /// that fails: the tab draws what it has.
  List<Schedule> _schedules = const [];
  List<WatchInfo> _watches = const [];

  /// The host's configured external agents, by title, as the Defaults tab's
  /// Agent row offers them. Empty until a read answers, and after one that
  /// fails: the row then offers Marshal alone.
  List<ProjectAgent> _agents = const [];
  Map<String, ExternalAgent> _agentEntries = const {};
  String? _person;

  /// Whether the person has chosen the project's agent on this page. A choice
  /// keeps [shownAgent] on the draft's own value even when it names the same
  /// agent the stored default already holds.
  bool _agentChosen = false;
  List<ModelChoice> _models = const [];

  /// The Open Code Review profiles the host offered on the last settings read.
  ///
  /// They ride a read and are never stored, so a write's answer carries none
  /// of its own: keeping them here is what lets a save and its answer leave
  /// the destination the person is looking at intact (factory OCR D2).
  List<FactoryOCRProfile> _ocrProfiles = const [];

  /// Whether this model has been disposed: a read that answers after its page
  /// closed has no listener left to tell.
  bool _disposed = false;

  @override
  void notifyListeners() {
    if (_disposed) return;
    super.notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }

  /// The document the bridge last answered with, or null before the first
  /// read.
  ProjectSettings? get settings => _stored;

  /// The ETag naming [settings], or null when the bridge sent none.
  String? get etag => _etag;

  /// The settings as the person is editing them.
  ProjectDraft? get draft => _draft;

  /// The first read is in flight.
  bool get loading => _loading;

  /// Whether the settings were read at least once.
  bool get loaded => _loaded;

  /// Why the last settings read failed, in the bridge's own words.
  String? get error => _error;

  /// Where the draft stands: clean, edited, saving, refused or stale.
  SaveState get saveState => _saveState;

  /// Why the last save failed, in the bridge's own words.
  String? get saveError => _saveError;

  /// Whether the draft holds a change the bridge has not accepted.
  bool get dirty => _saveState != SaveState.clean;

  /// Whether the last save was refused because the settings moved on — a
  /// conflict, not an error the person made.
  bool get stale => _saveState == SaveState.stale;

  /// The gate, the mirrors, the retained workspaces and the trust state.
  ProjectHealthView? get health => _health;
  bool get healthLoading => _healthLoading;
  String? get healthError => _healthError;

  /// The owner review read from `GET /api/projects/trust`, or null.
  Map<String, dynamic>? get trustReview => _trustReview;

  /// Whether this host can write a trust decision; a read-only host shows
  /// the review without offering buttons that do nothing.
  bool get trustDecidable => _writeTrust != null;

  /// The executable hooks the review covers, in review order.
  List<HookInfo> get trustHooks => _trustHooks;
  bool get trustBusy => _trustBusy;
  String? get trustError => _trustError;

  /// The project's plan runs, as `GET /api/runs` lists them.
  List<ProjectRun> get runs => _runs;
  bool get runsLoading => _runsLoading;
  String? get runsError => _runsError;

  /// The last discovery report, or null before one is run.
  DiscoveryView? get discovery => _discovery;
  bool get discovering => _discovering;
  String? get discoveryError => _discoveryError;

  /// The project's forge automations, or null when it configures none.
  ProjectAutomations? get automations {
    final configured = _stored?.automations;
    return configured == null ? null : ProjectAutomations.of(configured);
  }

  /// The schedules this project owns, as the Automations tab lists them: the
  /// bridge's list filtered to those whose project is this root.
  List<Schedule> get automationSchedules => _schedules;

  /// The watches this project's agents started: the bridge's list filtered to
  /// those whose agent resolves to this root.
  List<WatchInfo> get automationWatches => _watches;

  /// The host's configured external agents, by title, as the Defaults tab's
  /// Agent row offers them beside Marshal. A stored default this host does not
  /// configure is not in this list; the row shows that name as it is.
  List<ProjectAgent> get configuredAgents => _agents;

  /// The models the host serves, for the Defaults tab's model pickers: its
  /// discovery cache unioned with the refs its config names. Empty until a read
  /// answers, and after one that fails.
  List<ModelChoice> get modelChoices => _models;

  /// The labels an intake issue must carry to be picked up, and none when the
  /// project watches every issue of its repository.
  List<String> get intakeLabels => _stored?.intake.labels ?? const [];

  /// The repository discovery probes: the intake wiring's repo, or "" when the
  /// project names none, in which case discovery is not offered.
  String get repoID => _stored?.intake.repoID ?? '';

  /// The repository this project's work targets, once [loadRepo] has read it.
  /// Null before that read, and after one that found none.
  Repo? get projectRepo => _projectRepo;

  /// The forge the project's repository declares, or '' before it is read.
  String get forge => _projectRepo?.forge ?? '';

  /// Whether the forge's CI evidence is commit statuses only: Gitea and
  /// Forgejo report CI that way, so the expected-checks editor offers no check
  /// runs and no app id for them (design F2).
  bool get commitStatusesOnly {
    final kind = forge;
    return kind == 'gitea' || kind == 'forgejo';
  }

  /// Reads the project's repository, so the expected-checks editor knows which
  /// forge it is writing checks for. A read that fails leaves the forge
  /// unknown, and the editor then offers both kinds rather than guessing.
  Future<void> loadRepo() async {
    final read = _readRepos;
    final id = repoID;
    if (read == null || id.isEmpty || _projectRepo != null || _repoRead) return;
    _repoRead = true;
    try {
      for (final repo in await read()) {
        if (repo.id != id) continue;
        _projectRepo = repo;
        notifyListeners();
        return;
      }
    } catch (_) {
      // The editor's default (both kinds) is the safe answer when the
      // repository cannot be read: it narrows nothing a person may need.
    }
  }

  /// The commit status contexts seen on a branch's recent commits, once
  /// [loadStatusContexts] has asked.
  List<String> get observedContexts => _statusContexts;

  bool get contextsLoading => _statusContextsLoading;

  /// Whether the contexts could not be read, or null.
  String? get contextsError => _statusContextsError;

  /// Whether this host can ask the project's forge for contexts at all: no
  /// reader, or a project with no repository, has nothing to ask.
  bool get canDiscoverContexts =>
      _readStatusContexts != null && repoID.isNotEmpty;

  /// Whether the person has asked for the contexts at all, so the editor can
  /// say "nothing seen yet" only after asking.
  bool get contextsAsked => _statusContextsAsked;

  /// Asks the project's forge which commit status contexts its branch's recent
  /// commits carry. An answer with an error is kept as the error; an empty
  /// answer is a real one.
  Future<void> loadStatusContexts(String branch) async {
    final read = _readStatusContexts;
    final id = repoID;
    if (read == null || id.isEmpty) return;
    _statusContextsAsked = true;
    _statusContextsLoading = true;
    _statusContextsError = null;
    notifyListeners();
    try {
      final answer = await read(id, branch.isEmpty ? null : branch);
      if ((answer.error ?? '').isNotEmpty) {
        _statusContextsError = answer.error;
        _statusContexts = const [];
      } else {
        _statusContexts = answer.contexts;
      }
    } catch (error) {
      _statusContextsError = describeFailure(error);
      _statusContexts = const [];
    } finally {
      _statusContextsLoading = false;
      notifyListeners();
    }
  }

  /// When the settings were last read, for a stale banner's age.
  DateTime get lastRead => _lastRead ?? _now();
  DateTime? _lastRead;

  /// Whether [field] holds a value the person chose rather than one inherited
  /// from the project's defaults.
  ///
  /// A role's profile is inherited while it names none of its own; every other
  /// field is overridden when the draft differs from the stored document.
  FieldSource sourceOf(ProjectField field) {
    final draft = _draft;
    final stored = _stored;
    if (draft == null || stored == null) return FieldSource.inherited;
    final base = ProjectDraft.of(stored, ocrProfiles: _ocrProfiles);
    final overridden = switch (field) {
      ProjectField.agentModel => draft.agentRoute != base.agentRoute,
      ProjectField.implementerRoute => !draft.implementerRoute.isEmpty,
      ProjectField.reviewerRoute => !draft.reviewerRoute.isEmpty,
      ProjectField.mode => draft.mode != base.mode,
      ProjectField.agent => draft.agent != base.agent,
      ProjectField.agentAccount => draft.agentAccount != base.agentAccount,
      ProjectField.auto => draft.auto != base.auto,
      ProjectField.isolation => draft.isolation != base.isolation,
      ProjectField.shipTarget => draft.shipTarget != base.shipTarget,
      ProjectField.targetBranch => draft.targetBranch != base.targetBranch,
      ProjectField.rounds => draft.rounds != base.rounds,
      ProjectField.ciPoll => draft.ciPoll != base.ciPoll,
      ProjectField.ciWait => draft.ciWait != base.ciWait,
      ProjectField.expectedChecks =>
        draft.expectedChecksChoice != base.expectedChecksChoice ||
            !listEquals(draft.expectedChecks, base.expectedChecks),
      ProjectField.checksNotWaited => !listEquals(
        draft.checksNotWaited,
        base.checksNotWaited,
      ),
      ProjectField.reviewerInstructions =>
        draft.reviewerInstructions != base.reviewerInstructions,
      ProjectField.plannerDelegation =>
        draft.plannerDelegation != base.plannerDelegation,
      ProjectField.answerRecommendation =>
        draft.answerRecommendation != base.answerRecommendation,
      ProjectField.ocr =>
        draft.ocrMode != base.ocrMode || draft.ocrProfile != base.ocrProfile,
      ProjectField.pictureReview =>
        draft.pictureReviewEnabled != base.pictureReviewEnabled ||
            draft.pictureReviewProjectUrl != base.pictureReviewProjectUrl ||
            draft.pictureReviewTokenRef != base.pictureReviewTokenRef ||
            draft.pictureReviewModel != base.pictureReviewModel ||
            draft.pictureReviewFirstLook != base.pictureReviewFirstLook,
      ProjectField.quickChecks =>
        draft.quickChecksNits != base.quickChecksNits ||
            draft.quickChecksScreens != base.quickChecksScreens ||
            draft.quickChecksScreensModel != base.quickChecksScreensModel,
    };
    return overridden ? FieldSource.overridden : FieldSource.inherited;
  }

  /// Reads the settings, and the health and runs beside them, showing loading
  /// while the first read is in flight and the bridge's refusal in place when
  /// it fails.
  Future<void> load() async {
    if (_loading) return;
    _loading = true;
    _error = null;
    notifyListeners();
    var read = true;
    try {
      final version = await _read();
      _stored = version.settings;
      _etag = version.etag;
      _ocrProfiles = [
        for (final profile
            in version.settings.ocrProfiles ?? const <FactoryOCRProfile>[])
          profile,
      ];
      _draft = ProjectDraft.of(version.settings, ocrProfiles: _ocrProfiles);
      _agentChosen = false;
      _saveState = SaveState.clean;
      _saveError = null;
      _lastRead = _now();
      _loaded = true;
    } on BridgeFailure catch (failure) {
      read = false;
      _error = describeFailure(failure);
    } catch (error) {
      read = false;
      _error = describeFailure(error);
    } finally {
      _loading = false;
      notifyListeners();
    }
    // A read that failed has nothing to attach these lists to: the page's own
    // error state is what it draws, and asking for schedules and agents
    // against a bridge that just refused the settings only piles up more
    // failures.
    if (!read) return;
    // The schedules and watches the Automations tab lists, and the agents the
    // Defaults tab's Agent row offers: read in the same load, and never
    // failing it. A list the bridge will not answer is empty, and the page's
    // own state already says the read failed.
    await _readAutomations();
    await _readConfiguredAgents();
    await _readModelChoices();
    await _readQuickDecisionsValue();
  }

  /// Reads the quick decisions model the host names. A read that fails leaves
  /// it empty, so the sheet shows its hint rather than blocking.
  Future<void> _readQuickDecisionsValue() async {
    final read = _readQuickDecisions;
    if (read == null) return;
    try {
      _quickDecisionsModel = (await read())?.trim() ?? '';
    } catch (_) {
      _quickDecisionsModel = '';
    }
    notifyListeners();
  }

  String _quickDecisionsModel = '';

  /// Whether the host names a quick decisions model the picture review can use.
  bool get hasQuickDecisionsModel => _quickDecisionsModel.isNotEmpty;

  /// Reads the models the host serves, for the Defaults tab's pickers. A list
  /// the bridge will not answer is empty: the picker's own text field still
  /// names a ref, so the row stays usable.
  Future<void> _readModelChoices() async {
    final read = _readModels;
    if (read == null) return;
    try {
      _models = List.unmodifiable(await read());
      notifyListeners();
    } catch (_) {
      _models = const [];
    }
  }

  /// Reads the host's configured external agents, by the title each is shown
  /// by. A failed read leaves the list empty rather than failing the page: the
  /// Agent row then offers Marshal alone.
  Future<void> _readConfiguredAgents() async {
    final read = _readAgents;
    if (read == null) return;
    try {
      final answer = await read();
      _agentEntries = Map.unmodifiable(answer.agents);
      _agents = List.unmodifiable(
        [
          for (final entry in answer.agents.entries)
            ProjectAgent(
              name: entry.key,
              title: entry.value.title.trim().isEmpty
                  ? entry.key
                  : entry.value.title.trim(),
            ),
        ]..sort(
          (a, b) => a.title.toLowerCase().compareTo(b.title.toLowerCase()),
        ),
      );
      String? person;
      try {
        person = await _readPerson?.call();
      } catch (_) {
        person = null;
      }
      _person = person;
    } catch (_) {
      _agents = const [];
      _agentEntries = const {};
    }
    notifyListeners();
  }

  /// The agent the Defaults tab's Agent row shows and its picker starts on:
  /// the draft's own value, except while the person has not chosen here and
  /// the draft still holds the stored default untouched, where it is the
  /// account that belongs to the person asking.
  ///
  /// It is a suggestion beside the draft, never written into it: saving an
  /// unrelated field writes the stored default back, not one person's account.
  String get shownAgent {
    final draft = _draft;
    final stored = _stored;
    if (draft == null || stored == null) return draft?.agent ?? '';
    final held = draft.agent.trim();
    if (_agentChosen || held.isEmpty || held != (stored.agent ?? '').trim()) {
      return draft.agent;
    }
    return preferredRunnableAccount(_agentEntries, held, _person);
  }

  /// Reads the project's schedules and its agents' watches, each filtered to
  /// this root. A failed read leaves that list empty rather than failing the
  /// page: the Automations tab draws what it has.
  Future<void> _readAutomations() async {
    final readSchedules = _readSchedules;
    final readWatches = _readWatches;
    final projectOf = _projectOfAgent;
    if (readSchedules == null && readWatches == null) return;
    if (readSchedules != null) {
      try {
        _schedules = List.unmodifiable([
          for (final schedule in await readSchedules())
            if (schedule.project == root) schedule,
        ]);
      } catch (_) {
        _schedules = const [];
      }
    }
    if (readWatches != null && projectOf != null) {
      try {
        _watches = List.unmodifiable([
          for (final watch in await readWatches())
            if (projectOf(watch.agentID) == root) watch,
        ]);
      } catch (_) {
        _watches = const [];
      }
    }
    notifyListeners();
  }

  /// Reads the health report. A failure is its own line in the Health tab; it
  /// never fails the settings the page is editing.
  Future<void> loadHealth() async {
    final read = _readHealth;
    if (read == null || _healthLoading) return;
    _healthLoading = true;
    _healthError = null;
    notifyListeners();
    try {
      _health = ProjectHealthView.of(await read());
    } on BridgeFailure catch (failure) {
      _healthError = describeFailure(failure);
    } catch (error) {
      _healthError = describeFailure(error);
    } finally {
      _healthLoading = false;
      notifyListeners();
    }
  }

  /// Reads the owner review of this project's trust and executable hooks.
  Future<void> loadTrust() async {
    final read = _readTrust;
    if (read == null || _trustBusy) return;
    _trustBusy = true;
    _trustError = null;
    notifyListeners();
    try {
      final review = await read();
      if (_disposed) return;
      _trustReview = review;
      _trustHooks = _hooksFrom(review);
    } catch (error) {
      if (_disposed) return;
      _trustError = describeFailure(error);
    } finally {
      if (!_disposed) {
        _trustBusy = false;
        notifyListeners();
      }
    }
  }

  /// Settles the review: [permanent] is trust or a refusal, never session-only
  /// (that stays with the terminal that made it). Selections are sent only on
  /// permanent trust; a decline strips them. A stale 409 replaces the review
  /// and requires fresh choices.
  Future<void> decideTrust(
    bool permanent,
    List<HookSelection> selections,
  ) async {
    final write = _writeTrust;
    final review = _trustReview;
    if (write == null || review == null || _trustBusy) return;
    final project = review['project'] is String
        ? review['project'] as String
        : '';
    final daemon = review['daemon'] is String ? review['daemon'] as String : '';
    final fingerprint = review['fingerprint'] is String
        ? review['fingerprint'] as String
        : '';
    if (project.isEmpty) {
      _trustError = 'The review names no registered project.';
      notifyListeners();
      return;
    }
    // A review read for another root must not settle this project's trust.
    if (root.trim().isNotEmpty && project != root) {
      _trustError = 'The review names a different project: $project';
      notifyListeners();
      return;
    }
    _trustBusy = true;
    _trustError = null;
    notifyListeners();
    try {
      final next = await write(
        HookTrustDecision(
          project: project,
          daemon: daemon,
          fingerprint: fingerprint,
          decision: permanent ? 'trust_permanent' : 'dont_trust',
          hookSelections: permanent && selections.isNotEmpty
              ? List.unmodifiable(selections)
              : null,
        ),
      );
      if (_disposed) return;
      _trustReview = next;
      _trustHooks = _hooksFrom(next);
      if (next['stale'] == true) {
        _trustError =
            'The project changed since it was reviewed. Check the new files '
            'and choose again.';
      } else {
        _trustError = null;
        await loadHealth();
      }
    } catch (error) {
      if (_disposed) return;
      _trustError = describeFailure(error);
    } finally {
      if (!_disposed) {
        _trustBusy = false;
        notifyListeners();
      }
    }
  }

  static List<HookInfo> _hooksFrom(Map<String, dynamic> review) {
    final raw = review['hooks'];
    if (raw is! List) return const [];
    final hooks = <HookInfo>[];
    for (final value in raw) {
      if (value is! Map<String, dynamic>) continue;
      try {
        hooks.add(HookInfo.fromJson(value));
      } catch (_) {
        // One malformed entry must not hide the rest of the review.
      }
    }
    return hooks;
  }

  /// Reads the project's plan runs.
  Future<void> loadRuns() async {
    final read = _readRuns;
    if (read == null || _runsLoading) return;
    _runsLoading = true;
    _runsError = null;
    notifyListeners();
    try {
      _runs = List.unmodifiable([
        for (final entry in await read()) ProjectRun.of(entry),
      ]);
    } on BridgeFailure catch (failure) {
      _runsError = describeFailure(failure);
    } catch (error) {
      _runsError = describeFailure(error);
    } finally {
      _runsLoading = false;
      notifyListeners();
    }
  }

  /// Probes the project's repository for what it has and what it is missing.
  /// Discovery never writes anything, so it is safe to run at any time.
  Future<void> runDiscovery() async {
    final probe = _discover;
    final repo = repoID;
    if (probe == null || repo.isEmpty || _discovering) return;
    _discovering = true;
    _discoveryError = null;
    notifyListeners();
    try {
      _discovery = DiscoveryView.of(await probe(repo));
    } on BridgeFailure catch (failure) {
      _discoveryError = describeFailure(failure);
    } catch (error) {
      _discoveryError = describeFailure(error);
    } finally {
      _discovering = false;
      notifyListeners();
    }
  }

  /// Sets the `{model, thinking}` new agents of the project run as.
  void setAgentRoute(RouteSpec route) =>
      _edit((draft) => draft.copyWith(agentRoute: route));

  /// Sets the implementer pass's own route, which marks it overridden.
  void setImplementerRoute(RouteSpec route) =>
      _edit((draft) => draft.copyWith(implementerRoute: route));

  /// Sets the reviewer pass's own route, which marks it overridden.
  void setReviewerRoute(RouteSpec route) =>
      _edit((draft) => draft.copyWith(reviewerRoute: route));

  void setMode(String mode) => _edit((draft) => draft.copyWith(mode: mode));

  /// Whether this host has a sign-in *Work on Claude uses* is about: an agent
  /// that keeps accounts, or a choice already stored.
  bool get offersAgentAccount =>
      (_draft?.agentAccount ?? '').isNotEmpty ||
      _agentEntries.values.any(supportsAccounts);

  void setAgentAccount(String value) =>
      _edit((draft) => draft.copyWith(agentAccount: value));

  /// Sets the external agent a new conversation starts on, by the name the
  /// settings store; "" is Marshal's own.
  void setAgent(String agent) {
    _agentChosen = true;
    _edit((draft) => draft.copyWith(agent: agent));
  }

  void setAuto(AutoChoice choice) =>
      _edit((draft) => draft.copyWith(auto: choice));
  void setIsolation(IsolationChoice choice) =>
      _edit((draft) => draft.copyWith(isolation: choice));
  void setShipTarget(String target) =>
      _edit((draft) => draft.copyWith(shipTarget: target));
  void setTargetBranch(String branch) =>
      _edit((draft) => draft.copyWith(targetBranch: branch));
  void setRounds(String rounds) =>
      _edit((draft) => draft.copyWith(rounds: rounds));
  void setCIPoll(String seconds) =>
      _edit((draft) => draft.copyWith(ciPoll: seconds));
  void setCIWait(String seconds) =>
      _edit((draft) => draft.copyWith(ciWait: seconds));

  /// Sets the project's own checks, which stops them following the defaults.
  void setExpectedChecks(List<ExpectedCheck> checks) => _edit(
    (draft) => draft.copyWith(
      expectedChecksChoice: ExpectedChecksChoice.custom,
      expectedChecks: checks,
      expectedChecksText: formatExpectedChecks(checks),
    ),
  );

  /// Types the project's own checks as the canonical raw lines. Text that
  /// does not parse is kept verbatim, with the checks that did parse beside
  /// it, and [save] refuses until it does.
  void setExpectedChecksText(String text) => _edit(
    (draft) => draft.copyWith(
      expectedChecksChoice: ExpectedChecksChoice.custom,
      expectedChecks: parseExpectedChecks(text).checks,
      expectedChecksText: text,
    ),
  );

  /// Returns the checks to the bridge's follow-the-defaults behaviour: the
  /// project states none of its own.
  void clearExpectedChecks() => _edit(
    (draft) => draft.copyWith(
      expectedChecksChoice: ExpectedChecksChoice.inherit,
      expectedChecks: const <ExpectedCheck>[],
      expectedChecksText: '',
    ),
  );

  /// Sets the checks this project does not wait for while they are pending.
  void setChecksNotWaited(List<ExpectedCheck> checks) =>
      _edit((draft) => draft.copyWith(checksNotWaited: checks));

  void setReviewerInstructions(String text) =>
      _edit((draft) => draft.copyWith(reviewerInstructions: text));
  void setPlannerDelegation(bool enabled) =>
      _edit((draft) => draft.copyWith(plannerDelegation: enabled));
  void setDesignatedClient(String client) =>
      _edit((draft) => draft.copyWith(designatedClient: client));
  void setAnswerRecommendation(bool enabled) =>
      _edit((draft) => draft.copyWith(answerRecommendation: enabled));

  /// Turns Open Code Review on in shadow with [alias], one of the profiles the
  /// host offers. The digest the host offered for it is kept with the choice,
  /// so a profile that changes before the save asks to be chosen again
  /// (factory OCR D2).
  void setOcrShadow(String alias) => _setOcrMode('shadow', alias);

  /// Turns Open Code Review on in assisted mode with [alias]: the second
  /// reviewer supplies quoted evidence to the reviewer, who decides alone
  /// (factory OCR D5). The digest travels with the choice as shadow's does.
  void setOcrAssisted(String alias) => _setOcrMode('assisted', alias);

  void _setOcrMode(String mode, String alias) {
    final name = alias.trim();
    final offered = ocrProfiles.where((p) => p.alias == name).firstOrNull;
    _edit(
      (draft) => draft.copyWith(
        ocrMode: mode,
        ocrProfile: name,
        ocrDigest: offered?.digest ?? '',
      ),
    );
  }

  /// Turns Open Code Review off. The profile the project named stays named, so
  /// switching it back on is one choice, and the bridge freezes no descriptor
  /// for an off setting.
  void setOcrOff() => _edit((draft) => draft.copyWith(ocrMode: 'off'));

  void setPictureReviewEnabled(bool enabled) =>
      _edit((draft) => draft.copyWith(pictureReviewEnabled: enabled));
  void setPictureReviewProjectUrl(String url) =>
      _edit((draft) => draft.copyWith(pictureReviewProjectUrl: url.trim()));
  void setPictureReviewModel(String model) =>
      _edit((draft) => draft.copyWith(pictureReviewModel: model.trim()));
  void setPictureReviewFirstLook(String mode) =>
      _edit((draft) => draft.copyWith(pictureReviewFirstLook: mode.trim()));
  void setQuickChecksNits(String mode) =>
      _edit((draft) => draft.copyWith(quickChecksNits: mode.trim()));
  void setQuickChecksScreens(String mode) =>
      _edit((draft) => draft.copyWith(quickChecksScreens: mode.trim()));
  void setQuickChecksScreensModel(String model) =>
      _edit((draft) => draft.copyWith(quickChecksScreensModel: model.trim()));
  void setPictureReviewTokenRef(String ref) =>
      _edit((draft) => draft.copyWith(pictureReviewTokenRef: ref.trim()));

  /// Stores [token] as the project's read-only Argos token and, when
  /// [applyToDraft] is true, puts its reference in the draft. The token itself
  /// never enters the draft, a log or an error.
  ///
  /// Answers false when the draft is no longer the one this token was stored
  /// for: a reload or a project switch during the store leads elsewhere.
  Future<bool> storePictureReviewToken(
    String token, {
    String? projectUrl,
    bool applyToDraft = true,
  }) async {
    final draft = _draft;
    if (draft == null) return false;
    final secret = token.trim();
    if (secret.isEmpty) {
      throw const PictureReviewError('The Argos token is missing.');
    }
    final ref = pictureReviewTokenRef(
      projectUrl ?? draft.pictureReviewProjectUrl,
    );
    if (ref.isEmpty) {
      throw const PictureReviewError(
        'The Argos project address is not readable.',
      );
    }
    final put = _putSecret;
    if (put == null) {
      throw const PictureReviewError('This host cannot store secrets.');
    }
    await put(ref, secret);
    if (_draft == null || !identical(_draft, draft)) return false;
    if (applyToDraft) {
      _edit((current) => current.copyWith(pictureReviewTokenRef: ref));
    }
    return true;
  }

  /// The model name the picture review row shows: the model's own half of the
  /// reference, or the whole reference when it names no provider.
  String get pictureReviewModelName =>
      pictureReviewModelNameOf(_draft?.pictureReviewModel ?? '');

  /// The Open Code Review profiles the host offered on the settings read, as
  /// safe descriptors: alias, digest, destination origin, model and whether it
  /// can run here. Empty on a host that offers none — an old host stays usable
  /// with OCR off.
  List<OcrProfile> get ocrProfiles => [
    for (final profile in _ocrProfiles) OcrProfile.of(profile),
  ];

  /// The offered profile the draft names, or null when the host offers none
  /// under that alias.
  OcrProfile? get ocrOffered {
    final name = (_draft?.ocrProfile ?? '').trim();
    if (name.isEmpty) return null;
    return ocrProfiles.where((p) => p.alias == name).firstOrNull;
  }

  /// Why the draft's OCR choice cannot be saved as it stands, in plain words,
  /// or null when it can.
  ///
  /// A profile the host no longer offers, one it cannot run now, and one whose
  /// digest changed since it was chosen all have to be chosen again: saving
  /// either would point the project at a destination nobody read (factory OCR
  /// D2).
  String? get ocrProblem {
    final draft = _draft;
    if (draft == null) return null;
    if (draft.ocrMode != 'shadow' && draft.ocrMode != 'assisted') return null;
    final alias = draft.ocrProfile.trim();
    if (alias.isEmpty) {
      return 'Choose the Open Code Review profile the run uses, or turn '
          'Open Code Review off.';
    }
    final offered = ocrOffered;
    if (offered == null) {
      return 'This host does not offer the Open Code Review profile "$alias". '
          'Choose another profile, or turn Open Code Review off.';
    }
    if (!offered.available) {
      return 'The Open Code Review profile "$alias" is not available on this '
          'host now. Choose it again once it is, or turn it off.';
    }
    if (!offered.usable) {
      return 'The Open Code Review profile "$alias" names no destination, so a '
          'run cannot send the change anywhere.';
    }
    if (draft.ocrDigest.isNotEmpty && draft.ocrDigest != offered.digest) {
      return 'The Open Code Review profile "$alias" changed since it was '
          'chosen: it now sends the change to ${offered.origin} with '
          '${offered.model}. Choose it again to accept the new destination.';
    }
    return null;
  }

  /// Whether the draft's OCR choice runs the assisted opt-in mode (D5).
  bool get ocrAssisted => _draft?.ocrMode == 'assisted';

  /// The Open Code Review destination the draft's choice would send the change
  /// to, as words, or null while it is off or names no usable profile.
  String? get ocrDestination {
    final offered = ocrOffered;
    final mode = _draft?.ocrMode;
    if ((mode != 'shadow' && mode != 'assisted') ||
        offered == null ||
        !offered.usable) {
      return null;
    }
    return '${offered.origin} with ${offered.model}';
  }

  /// What the person is told leaves the machine for the destination the draft
  /// names (factory OCR D3, D4, D5). Empty while it is off or names no
  /// usable profile.
  String get ocrDisclosure {
    final mode = _draft?.ocrMode;
    if (mode != 'shadow' && mode != 'assisted') return '';
    return ocrDisclosureOf(ocrOffered, mode: mode ?? 'shadow');
  }

  /// Puts one pass back on the project's agent default: its own route is
  /// removed, so it follows the project again.
  void resetImplementerRoute() => setImplementerRoute(const RouteSpec());

  /// Puts the reviewer pass back on the project's agent default.
  void resetReviewerRoute() => setReviewerRoute(const RouteSpec());

  /// Puts [field] back the way the bridge holds it.
  void reset(ProjectField field) {
    final stored = _stored;
    if (stored == null) return;
    final base = ProjectDraft.of(stored, ocrProfiles: _ocrProfiles);
    if (field == ProjectField.agent) _agentChosen = false;
    _edit(
      (draft) => switch (field) {
        ProjectField.agentModel => draft.copyWith(agentRoute: base.agentRoute),
        ProjectField.implementerRoute => draft.copyWith(
          implementerRoute: const RouteSpec(),
        ),
        ProjectField.reviewerRoute => draft.copyWith(
          reviewerRoute: const RouteSpec(),
        ),
        ProjectField.mode => draft.copyWith(mode: base.mode),
        ProjectField.agent => draft.copyWith(agent: base.agent),
        ProjectField.agentAccount => draft.copyWith(
          agentAccount: base.agentAccount,
        ),
        ProjectField.auto => draft.copyWith(auto: base.auto),
        ProjectField.isolation => draft.copyWith(isolation: base.isolation),
        ProjectField.shipTarget => draft.copyWith(shipTarget: base.shipTarget),
        ProjectField.targetBranch => draft.copyWith(
          targetBranch: base.targetBranch,
        ),
        ProjectField.rounds => draft.copyWith(rounds: base.rounds),
        ProjectField.ciPoll => draft.copyWith(ciPoll: base.ciPoll),
        ProjectField.ciWait => draft.copyWith(ciWait: base.ciWait),
        ProjectField.expectedChecks => draft.copyWith(
          expectedChecksChoice: base.expectedChecksChoice,
          expectedChecks: base.expectedChecks,
          expectedChecksText: base.expectedChecksText,
        ),
        ProjectField.checksNotWaited => draft.copyWith(
          checksNotWaited: base.checksNotWaited,
        ),
        ProjectField.reviewerInstructions => draft.copyWith(
          reviewerInstructions: base.reviewerInstructions,
        ),
        ProjectField.plannerDelegation => draft.copyWith(
          plannerDelegation: base.plannerDelegation,
          designatedClient: base.designatedClient,
        ),
        ProjectField.answerRecommendation => draft.copyWith(
          answerRecommendation: base.answerRecommendation,
        ),
        ProjectField.ocr => draft.copyWith(
          ocrMode: base.ocrMode,
          ocrProfile: base.ocrProfile,
          ocrDigest: base.ocrDigest,
        ),
        ProjectField.pictureReview => draft.copyWith(
          pictureReviewEnabled: base.pictureReviewEnabled,
          pictureReviewProjectUrl: base.pictureReviewProjectUrl,
          pictureReviewTokenRef: base.pictureReviewTokenRef,
          pictureReviewModel: base.pictureReviewModel,
          pictureReviewFirstLook: base.pictureReviewFirstLook,
        ),
        ProjectField.quickChecks => draft.copyWith(
          quickChecksNits: base.quickChecksNits,
          quickChecksScreens: base.quickChecksScreens,
          quickChecksScreensModel: base.quickChecksScreensModel,
        ),
      },
    );
  }

  /// Saves the draft with the tag the page read as `If-Match`.
  ///
  /// It shows saving while the write is in flight; a refusal keeps the edit
  /// and says why, and one that names a tag the bridge no longer holds is
  /// stale, which offers a reload (F6 decision 12).
  Future<void> save() async {
    final stored = _stored;
    final draft = _draft;
    if (stored == null || draft == null || _saveState == SaveState.saving) {
      return;
    }
    // Raw check text that does not parse is kept as typed so it can be fixed;
    // the save is refused here, in the parser's own words, rather than
    // storing something other than what the person sees.
    if (draft.expectedChecksChoice == ExpectedChecksChoice.custom) {
      final error = parseExpectedChecks(draft.expectedChecksText).error;
      if (error != null) {
        _refuse(null, error);
        return;
      }
    }
    // An OCR profile the host does not offer, cannot run or describes
    // differently than when it was chosen is chosen again before the save:
    // storing it would point the project at a destination nobody read
    // (factory OCR D2).
    final ocrProblem = this.ocrProblem;
    if (ocrProblem != null) {
      _refuse(null, ocrProblem);
      return;
    }
    _saveState = SaveState.saving;
    _saveError = null;
    notifyListeners();
    final ProjectSettings next;
    try {
      next = ProjectSettings.fromJson(draft.toJson(stored));
    } catch (error) {
      _refuse(null, describeFailure(error));
      return;
    }
    try {
      final version = await _write(next, _etag);
      if ((version.settings.agentAccount ?? '') != (next.agentAccount ?? '')) {
        // A daemon older than the field stores the rest and drops it.
        _etag = version.etag;
        _stored = version.settings;
        _refuse(
          null,
          'This daemon does not keep whose account work uses yet. The other '
          'settings were saved; update Marshal there.',
        );
        return;
      }
      _stored = version.settings;
      _etag = version.etag;
      _draft = ProjectDraft.of(version.settings, ocrProfiles: _ocrProfiles);
      _saveState = SaveState.clean;
      _saveError = null;
      _lastRead = _now();
      notifyListeners();
    } on BridgeFailure catch (failure) {
      _refuse(failure.status, describeFailure(failure));
    } catch (error) {
      _refuse(null, describeFailure(error));
    }
  }

  /// After the bridge refused an edit as stale: reads the settings again and
  /// keeps the edit, so it can be saved against what is there now.
  Future<void> reloadAfterStale() async {
    final edit = _draft;
    final chosenBefore = _agentChosen;
    _saveState = SaveState.clean;
    _saveError = null;
    notifyListeners();
    await load();
    // A reload that failed kept what it had; the edit is not marked dirty
    // against settings nobody could read, because a save would write it over
    // a document this page never saw.
    if (edit == null || _stored == null || _error != null) return;
    _draft = edit;
    // An explicit pick of the plain agent survives the reload's reset, or the
    // row would fall back to the suggested account while saving the plain one.
    _agentChosen = chosenBefore;
    _saveState = SaveState.dirty;
    notifyListeners();
  }

  @override
  bool get hasUnsavedEdits => dirty;

  @override
  void discardEdits() {
    final stored = _stored;
    if (stored == null) return;
    _draft = ProjectDraft.of(stored, ocrProfiles: _ocrProfiles);
    _agentChosen = false;
    _saveState = SaveState.clean;
    _saveError = null;
    notifyListeners();
  }

  /// Saves the refusal: a conflict is stale, which keeps the edit and offers a
  /// reload; anything else is a failure the person corrects.
  void _refuse(int? status, String message) {
    _saveState = status == 409 || status == 412
        ? SaveState.stale
        : SaveState.failed;
    _saveError = message;
    notifyListeners();
  }

  /// Applies [change] to the draft and marks the page dirty.
  void _edit(ProjectDraft Function(ProjectDraft draft) change) {
    final draft = _draft;
    if (draft == null) return;
    _draft = change(draft);
    if (_saveState != SaveState.saving) _saveState = SaveState.dirty;
    _saveError = null;
    notifyListeners();
  }
}
