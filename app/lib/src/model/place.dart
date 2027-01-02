import 'package:flutter/foundation.dart';

/// The places the Studio has (F2 decision 4), and only these.
///
/// A place is where a person is, not what is drawn: two places may draw the
/// same widget for now, and a planned place draws the message that says which
/// phase brings it.
enum PlaceKind {
  /// Work (Studio redesign D14): the place that was the Factory Floor. The
  /// kind keeps its old name because every caller that asks which place is on
  /// screen already says `floor`; [work] is the name a reader looks for.
  floor,
  overview,
  inbox,
  pulls,

  /// The Studio's start page (Studio redesign D3): what needs a person, has
  /// stopped, is running or is ready to merge, across every host and project.
  now,

  /// Marshal's own destination: the host-local coordinator conversation
  /// (agent-first Studio, task 5). Its links name a task, so a reload and
  /// Back land on the conversation they were written for.
  marshal,

  /// One draft, read before it is approved (issue drafts I1): `/review` or
  /// `/review/<host>/<id>`.
  review,

  /// A plan run a link names by its agent id (plan 3.1). It is work no fleet
  /// list carries, so the kind is what makes a cold open find it.
  run,
  project,
  thread,
  automations,
  library,
  settings,

  /// The phone's *Agents* tab: the projects and their threads (Studio redesign
  /// D15). A desktop reaches them in the sidebar.
  chats,

  /// The phone's *More* tab: Marshal, Library, Automations, Settings and the
  /// hosts (D15).
  more;

  /// Work: the Factory Floor's new name. A link that says `/floor` parses to
  /// it, and `/work` is what it is written as.
  static const PlaceKind work = floor;
}

/// The path segment that names a draft's review page.
const reviewSegment = 'review';

/// The path segment that names a plan run: `/run/<id>` or `/run/<host>/<id>`.
///
/// The legacy Svelte route `#runs/<id>` is the plural and stays a thread link,
/// so a bookmark written for the old Studio keeps opening the agent's thread.
const runSegment = 'run';

/// The path segment that names Marshal's destination: `/marshal`,
/// `/marshal/<task>`, `/marshal/<host>/<task>`, or `/marshal/new/<draft>`.
const marshalSegment = 'marshal';

/// The path segment a draft's id follows: `/marshal/new/<draft>`.
///
/// It is reserved: the second segment of a Marshal link is a host, and `new`
/// is never one. A task id cannot collide with it either — the daemon mints
/// sixteen bytes of hex (`coordinatorRandomID`).
const marshalNewSegment = 'new';

/// What follows a host to name its one conversation without naming a task:
/// `/marshal/<host>/home`. It is reserved as [marshalNewSegment] is, and no
/// task id is ever this word.
const marshalHomeSegment = 'home';

/// What names a thread of Marshal's: `/marshal/thread` is one not started yet,
/// and `/marshal/thread/<host>/<id>` is one. It is reserved as
/// [marshalNewSegment] is.
const marshalThreadSegment = 'thread';

/// What follows a thread to name the page of its documents.
const marshalDocumentsSegment = 'documents';

/// The word after `/marshal` that names the list of threads.
const marshalThreadsSegment = 'threads';

/// The path segment of the Agents place: `/agents` is the place itself,
/// `/agents/<host>/<root>` (or `/agents/<root>`, for no named host) a project's
/// new agent, and `/agents/new` that entry before a project is chosen.
///
/// A project's board keeps `/project/<id>` (agent-first Studio, task 2): an
/// explicit board link still opens the board, while the sidebar's project row
/// and New open the project's agent.
const agentsSegment = 'agents';

/// The segment that follows [agentsSegment] for the entry with no project
/// chosen. A project is named by its root, an absolute path, so none is this
/// word.
const agentsNewSegment = 'new';

/// What a project's agent was written as before the place was called Agents.
/// It is still read, and redirected to [agentsSegment].
const legacyConversationSegment = 'conversation';

/// What the Agents place itself was written as. It is still read, and
/// redirected to [agentsSegment].
const legacyChatsSegment = 'chats';

/// The query key a link carries the inspector's width under.
const linkWidthKey = 'w';

/// The query key a link carries the inspector's tab under.
const linkTabKey = 't';

/// The query key a thread link carries a subagent's id under: the same place
/// with one child's transcript open in it, so a reload returns to the child
/// (agent control, decision 1).
const linkSubagentKey = 'subagent';

/// The query key a work item's link names its open worker under: the same
/// place with that worker's transcript in it, so Back returns to the item.
const linkWorkerKey = 'worker';

/// The query key a Floor link names its open item under (floor-attention D10):
/// `/floor?item=<id>`, or `/floor?item=<host>/<id>` for another host, so a
/// notification lands on the ask it is about.
const linkItemKey = 'item';

/// The query key a Now link carries its selected group under: `/now?show=needs`
/// expands *Needs you* only (Studio redesign D9).
const linkShowKey = 'show';

/// The path segment that names Now: `/now`, `/now/<host>/<id>`.
const nowSegment = 'now';

/// The query key Work's link names its view under: `/work?view=factory`. The
/// list is the place's own view and writes no key; an old `timeline` link
/// opens Factory view and an old `queue` link opens the list.
const linkViewKey = 'view';

/// The path segment that names Work: `/work`, `/work/<host>/<id>`. The Floor's
/// old `/floor` parses to the same place and is redirected to this one.
const workSegment = 'work';

/// The host a Floor item link leaves out of its value: the daemon on the
/// machine the Studio is served from, which is the one a bare item id means.
const floorLocalHost = 'local';

/// One place, with the target it names: a project's id, or a thread's host
/// and id.
///
/// In the browser the place and its target are the URL path under the
/// studio's base (`/next/`), so a reload and Back work (F2 decision 4); the
/// same parser serves a deep link on the desktop, where there is no URL.
@immutable
class Place {
  const Place(
    this.kind, {
    this.host,
    this.id,
    this.section,
    this.query = const {},
    this.conversation = false,
    this.draft,
    this.show,
    this.talk,
    this.documents = false,
    this.threadList = false,
  }) : assert(
         kind != PlaceKind.project || id != null || conversation,
         'a project place names its project, unless it is the conversation '
         'entry that asks which one',
       ),
       assert(
         kind != PlaceKind.thread || id != null,
         'a thread place names its thread',
       ),
       assert(
         kind != PlaceKind.run || id != null,
         'a run place names the agent its run is on',
       ),
       assert(
         kind != PlaceKind.project || !conversation || section == null,
         'a project conversation has no section',
       ),
       assert(
         section == null ||
             kind == PlaceKind.automations ||
             kind == PlaceKind.library ||
             kind == PlaceKind.settings,
         'only Automations, Library and Settings have sections',
       ),
       assert(
         draft == null || (kind == PlaceKind.marshal && id == null),
         'only a Marshal place has a draft, and a draft names no task',
       ),
       assert(
         !threadList ||
             (kind == PlaceKind.marshal &&
                 host == null &&
                 id == null &&
                 talk == null &&
                 draft == null),
         'only the Marshal list of threads sets threadList',
       );

  /// The Factory Floor: Studio's default home screen.
  const Place.floor() : this(PlaceKind.floor);

  /// The review page of the draft [id] on [host], or with neither the first
  /// draft that waits.
  const Place.review({String? host, String? id})
    : this(PlaceKind.review, host: host, id: id);

  /// The overview: the fleet at a glance.
  const Place.overview() : this(PlaceKind.overview);

  /// The inbox: every ask, oldest first.
  const Place.inbox() : this(PlaceKind.inbox);

  /// Now (Studio redesign D3, D8): the list of what needs a person, has
  /// stopped, is running or is ready to merge, with the selection named by
  /// [host] and [id] when one is.
  ///
  /// [show] is `needs` for `/now?show=needs`, which expands *Needs you*
  /// only (D9).
  const Place.now({String? host, String? id, String? show})
    : this(PlaceKind.now, host: host, id: id, show: show);

  /// A project's conversation: what the sidebar's project row and New open
  /// (agent-first Studio, task 2).
  ///
  /// It is a project place with [conversation] set, not a place kind of its
  /// own: the project's board stays `/project/<id>`, and the conversation is
  /// `/agents/<root>` (or `/agents/<host>/<root>`). An [id] names
  /// the project to talk to; null is the entry with no project chosen yet,
  /// which offers the last project, a selector, or Add a project.
  const Place.conversation({String? host, String? id})
    : this(PlaceKind.project, host: host, id: id, conversation: true);

  /// A project's board on [host], or — with no host — the project the fleet is
  /// asked about (remote-studio F06).
  ///
  /// Two daemons can list the same root, so a board link written by one bridge
  /// names none of them: the shell offers the host-qualified choices before it
  /// draws the board, which is where a person writes.
  const Place.project({String? host, required String id})
    : this(PlaceKind.project, host: host, id: id);

  /// Marshal's destination (agent-first Studio, task 5): the host-local
  /// coordinated task a person talks to.
  ///
  /// [id] names one task and is what makes the link survive a reload and
  /// Back; [host] names the daemon that holds it, and is omitted by a link
  /// that was written without knowing which one answers — the fleet is asked
  /// instead, exactly as a host-less thread link is. Neither is set by the
  /// sidebar's entry, which opens the bare Marshal place: the last page the
  /// person was on when it is recent, a new thread otherwise (marshal-page
  /// P1 to P4).
  const Place.marshal({String? host, String? id})
    : this(PlaceKind.marshal, host: host, id: id);

  /// The list of threads as a page of its own (`/marshal/threads`), for a
  /// window with no room for it beside what is open. Where there is room it
  /// opens on what the bare place opens on, since the list is already on
  /// screen.
  const Place.threads() : this(PlaceKind.marshal, threadList: true);

  /// A talk with Marshal (marshal-threads T11): the thread [id] on [host], or
  /// with no [id] one not started yet.
  const Place.talk({String? host, String? id, bool documents = false})
    : this(PlaceKind.marshal, host: host, talk: id ?? '', documents: documents);

  /// Whether a talk's place is the page of its documents, which a window
  /// with no room beside the talk opens them on.
  final bool documents;

  /// Whether this is [Place.threads].
  final bool threadList;

  /// The thread a Marshal place shows: its id, empty for one not started, or
  /// null for any other place.
  final String? talk;

  /// A Marshal conversation that has no task yet: what New opens, and what Ask
  /// Marshal starts when no conversation is open on the item's host.
  ///
  /// [draft] is its own id, minted by the app rather than the daemon, so two
  /// drafts never share a composer and the first send's request id is the
  /// draft's own — a retry creates the task once. The task it becomes is
  /// `/marshal/<host>/<task>`, and this link never resolves to one.
  ///
  /// [host] names the daemon whose coordinator answers, for the paths that
  /// already know it — Ask Marshal opened on a Floor item, say. It is omitted
  /// when the person chose New themselves: the sidebar's entry restores the
  /// selected host's conversation, and a host-less draft is resolved the same
  /// way.
  const Place.marshalDraft(String draft, {String? host})
    : this(PlaceKind.marshal, host: host, draft: draft);

  /// A plan run a link names by its agent id (plan 3.1).
  ///
  /// A run is an agent's session, but a fresh window's fleet lists neither, so
  /// the place names the run and lets the shell read it back.
  const Place.run({String? host, required String id})
    : this(PlaceKind.run, host: host, id: id);

  /// A thread's subagent, inside its parent's place (agent control, decision
  /// 1): the same thread with one child's transcript open, named by the query
  /// so a reload and Back return to it.
  Place.withSubagent({String? host, required String id, required int subagent})
    : this(
        PlaceKind.thread,
        host: host,
        id: id,
        query: {linkSubagentKey: '$subagent'},
      );

  /// The child transcript this thread place names, or null for the parent's.
  int? get subagent {
    final raw = query[linkSubagentKey];
    if (raw == null) return null;
    final id = int.tryParse(raw);
    return id == null || id <= 0 ? null : id;
  }

  /// Work (Studio redesign D14), with [host]'s [id] selected when both are
  /// given and [view] shown instead of the list (`factory`; the old `timeline`
  /// also opens Factory view, and `queue` or anything else opens the list).
  ///
  /// `/work`, `/work/<host>/<id>` and `/work?view=factory`. It is the
  /// place the Floor was: the kind is still [PlaceKind.floor], the same as
  /// [PlaceKind.work].
  Place.work({String? host, String? id, String? view})
    : this(
        PlaceKind.floor,
        host: id == null
            ? null
            : (host == null || host.isEmpty ? floorLocalHost : host),
        id: id,
        query: view == null || view.isEmpty
            ? const {}
            : Map<String, String>.unmodifiable({linkViewKey: view}),
      );

  /// Work with [host]'s [id] selected: what a notification points at, so a tap
  /// on a phone lands on the ask, one tap from answering it (floor-attention
  /// D10). It is `/work/<host>/<id>`, with `local` for a host-less link.
  static Place floorWithItem(String host, String id) =>
      Place.work(host: host, id: id);

  /// The item a Work link opens, or null when it names none.
  ///
  /// A Floor link written before Work (`/floor?item=<host>/<id>`) names its
  /// item in the query, and is still read: the query map's values arrive
  /// decoded, so this splits and does not decode again. Only the first slash
  /// separates, because an id may hold slashes of its own.
  ({String host, String id})? get floorItem {
    if (kind != PlaceKind.floor) return null;
    final named = id;
    if (named != null && named.isNotEmpty) {
      return (host: host ?? floorLocalHost, id: named);
    }
    final raw = query[linkItemKey];
    if (raw == null || raw.isEmpty) return null;
    final cut = raw.indexOf('/');
    if (cut < 0) return (host: floorLocalHost, id: raw);
    return (host: raw.substring(0, cut), id: raw.substring(cut + 1));
  }

  /// The view a Work link names: `factory` (or the old `timeline`), `queue`
  /// for the old queue link, or null for the list.
  String? get workView => kind == PlaceKind.floor ? query[linkViewKey] : null;

  final PlaceKind kind;

  /// Whether this project place is the project's conversation rather than its
  /// board.
  ///
  /// The two are different entries on purpose (agent-first Studio, task 2): a
  /// person selecting a project in the sidebar, or pressing New, wants to talk
  /// to its agent, while an explicit board link — the `/project/<id>` deep
  /// link, the Overview's project row — still opens the board.
  final bool conversation;

  /// The host a thread belongs to, the host a project conversation is on, or
  /// the host that owns a project place. Every other place spans hosts.
  ///
  /// A thread a link names by its id alone has none: a link written for the
  /// one-bridge Studio could not know which host answers for it, so the fleet
  /// is asked instead (F8 decision 2). A conversation a link names the same
  /// way is answered the same way. A project place names its owner as well
  /// (remote-studio F06): two daemons can list the same root, and a place that
  /// names none of them is a choice the person makes, never a guess.
  final String? host;

  /// The project's id (its root) or the thread's id.
  final String? id;

  /// A Marshal draft's own id: a conversation New opened that has not become a
  /// task on any daemon yet (agent-first Studio, task 5).
  ///
  /// It is the app's, not the daemon's, so it survives Back to the draft and
  /// keys that draft's composer. It becomes the first send's request id, which
  /// is what keeps a retry from minting a second task.
  final String? draft;

  /// The selected entry of Now: `/now/<host>/<id>` names one (Studio redesign
  /// D8), and null when none is selected.
  final String? show;

  /// Whether Now is asked to show only *Needs you*: `?show=needs` (D9).
  bool get showNeeds => kind == PlaceKind.now && show == 'needs';

  /// Whether Now is asked for the deck: `?show=triage` (T2).
  bool get showTriage => kind == PlaceKind.now && show == 'triage';

  /// The section of Automations, Library or Settings a link names, in the
  /// vocabulary those places use for it ([automationsSections] and its
  /// siblings). Null is the place's first section.
  final String? section;

  /// What a link carries beyond the place itself: the inspector's width
  /// ([linkWidthKey]) and tab ([linkTabKey]) (F4 decision 3). Only the keys
  /// this build honours are kept, so a query a person adds by hand does not
  /// make a link a different place.
  final Map<String, String> query;

  /// This place with [query] instead of its own.
  ///
  /// A `show` key is lifted into [show] for Now (D9), so `/now?show=needs`
  /// reads as the field the Now list answers to.
  Place withQuery(Map<String, String> query) {
    final show = query[linkShowKey];
    final rest = <String, String>{
      for (final entry in query.entries)
        if (entry.key != linkShowKey) entry.key: entry.value,
    };
    return Place(
      kind,
      host: host,
      id: id,
      section: section,
      query: Map<String, String>.unmodifiable(rest),
      conversation: conversation,
      draft: draft,
      talk: talk,
      documents: documents,
      threadList: threadList,
      show: kind == PlaceKind.now ? (show ?? this.show) : this.show,
    );
  }

  /// The worker whose transcript a work item's place has open, or null.
  String? get worker => query[linkWorkerKey];

  /// This place with [worker]'s transcript open, or with none for null.
  Place withWorker(String? worker) => withQuery({
    for (final entry in query.entries)
      if (entry.key != linkWorkerKey) entry.key: entry.value,
    linkWorkerKey: ?worker,
  });

  /// This place on [host] instead of the one it names: what a host switcher
  /// asks when the place pins a host of its own.
  ///
  /// A per-host place that names its host — the Overview's setup card, a
  /// composer's "Set up a model" — reads that host ahead of the switcher, so
  /// choosing another one there has to move the place as well, or the
  /// switcher would draw a host the page ignores.
  Place withHost(String? host) => Place(
    kind,
    host: host,
    id: id,
    section: section,
    query: query,
    conversation: conversation,
    draft: draft,
    show: show,
    talk: talk,
    documents: documents,
    threadList: threadList,
  );

  @override
  bool operator ==(Object other) =>
      other is Place &&
      other.kind == kind &&
      other.host == host &&
      other.id == id &&
      other.section == section &&
      other.conversation == conversation &&
      other.draft == draft &&
      other.talk == talk &&
      other.documents == documents &&
      other.threadList == threadList &&
      other.show == show &&
      mapEquals(other.query, query);

  @override
  int get hashCode => Object.hash(
    kind,
    host,
    id,
    section,
    conversation,
    draft,
    show,
    talk,
    documents,
    threadList,
    Object.hashAllUnordered(
      query.entries.map((entry) => Object.hash(entry.key, entry.value)),
    ),
  );

  @override
  String toString() =>
      'Place(${kind.name}${conversation ? ', conversation' : ''}'
      '${host == null ? '' : ', $host'}'
      '${id == null ? '' : ', $id'}'
      '${draft == null ? '' : ', draft $draft'}'
      '${talk == null ? '' : ', thread $talk'}'
      '${documents ? ', documents' : ''}'
      '${threadList ? ', threads' : ''}'
      '${show == null ? '' : ', show $show'}'
      '${section == null ? '' : ', $section'}'
      '${query.isEmpty ? '' : ', $query'})';
}

/// Automations' section names, in tab order.
const automationsSections = ['bots', 'schedules', 'watches', 'recipes'];

/// Library's section names, in tab order.
const librarySections = ['skills', 'plugins', 'mcp', 'memory'];

/// Settings' section names, in the design's order (F7 decision 7), which is
/// also `SettingsSectionKind`'s. `agents` is external-agents plan 2's addition,
/// after `models`.
const settingsSections = [
  'hosts',
  'environments',
  'connections',
  'models',
  'inference',
  'agents',
  'secrets',
  'network',
  'notifications',
  'access',
  'general',
  'factory',
  'audit',
];

/// The section names [kind] accepts, or null for a place with no sections.
List<String>? sectionsOf(PlaceKind kind) => switch (kind) {
  PlaceKind.automations => automationsSections,
  PlaceKind.library => librarySections,
  PlaceKind.settings => settingsSections,
  _ => null,
};

/// Which section of [place] a link names: `0` when it names none, or a
/// section this build does not know — the place opens, at its first section.
int sectionIndex(Place place) {
  final names = sectionsOf(place.kind);
  final name = place.section;
  if (names == null || name == null) return 0;
  // *Usage and audit* became *Inference*: a link a person saved still lands.
  final index = names.indexOf(
    place.kind == PlaceKind.settings && name == 'usage' ? 'inference' : name,
  );
  return index < 0 ? 0 : index;
}

/// The path segment of each simple place. `project` and `thread` carry a
/// target and are formatted by [formatPlace].
///
/// The overview has a segment of its own, `/overview`, rather than living at
/// the root: `/` is the app's root route, which the surrounding `MaterialApp`
/// answers itself by pushing its home route, so an arrival at `/` never
/// reaches the screen that would open it (F8 decision 2). `/` still parses to
/// the overview, because anything this build does not know does.
const _segments = {
  PlaceKind.overview: 'overview',
  PlaceKind.inbox: 'inbox',
  PlaceKind.pulls: 'pulls',
  PlaceKind.automations: 'automations',
  PlaceKind.library: 'library',
  PlaceKind.settings: 'settings',
  PlaceKind.chats: agentsSegment,
  PlaceKind.more: 'more',
};

/// The place [path] names. Anything this build does not know — a place a
/// later phase adds, a truncated deep link — is the Factory Floor: a link that
/// cannot be honoured shows the floor rather than nothing.
///
/// [path] is the part below the studio's base, so `/inbox` rather than
/// `/next/inbox`; a fragment is ignored, and the query carries the keys in
/// [linkQuery] and no others.
Place parsePlace(String path) {
  final cut = path.indexOf(RegExp(r'[?#]'));
  final bare = cut < 0 ? path : path.substring(0, cut);
  final parts = <String>[];
  for (final raw in bare.split('/')) {
    if (raw.isEmpty) continue;
    try {
      parts.add(Uri.decodeComponent(raw));
    } on ArgumentError {
      // A malformed escape is not a place this build can honour.
      return const Place.floor();
    }
  }
  final query = linkQuery(path);
  final place = _placeOf(parts);
  if (place.kind == PlaceKind.floor) return _workWithQuery(place, query);
  return query.isEmpty ? place : place.withQuery(query);
}

/// Work with a link's query: the `view` it names, and — for a link written
/// before Work — the `item` it names, which becomes the place's own host and
/// id as `/work/<host>/<id>` has them.
Place _workWithQuery(Place place, Map<String, String> query) {
  if (query.isEmpty) return place;
  var host = place.host;
  var id = place.id;
  final item = query[linkItemKey];
  if (id == null && item != null && item.isNotEmpty) {
    final cut = item.indexOf('/');
    host = cut < 0 ? floorLocalHost : item.substring(0, cut);
    id = cut < 0 ? item : item.substring(cut + 1);
  }
  final rest = <String, String>{
    for (final entry in query.entries)
      if (entry.key != linkItemKey && entry.key != linkShowKey)
        entry.key: entry.value,
  };
  return Place(
    PlaceKind.floor,
    host: host,
    id: id,
    query: Map<String, String>.unmodifiable(rest),
  );
}

/// The link keys [path]'s query carries, and no others: a query a person
/// adds by hand does not make a link a different place.
Map<String, String> linkQuery(String path) {
  final start = path.indexOf('?');
  if (start < 0) return const {};
  var end = path.indexOf('#', start);
  if (end < 0) end = path.length;
  final out = <String, String>{};
  try {
    final params = Uri.splitQueryString(path.substring(start + 1, end));
    for (final key in const [
      linkWidthKey,
      linkTabKey,
      linkSubagentKey,
      linkWorkerKey,
      linkItemKey,
      linkShowKey,
      linkViewKey,
    ]) {
      final value = params[key];
      if (value != null && value.isNotEmpty) out[key] = value;
    }
  } on ArgumentError {
    // A malformed query names no link keys; the place still stands.
  } on FormatException {
    // The same, for a percent escape the parser refuses.
  }
  return out.isEmpty ? const {} : Map<String, String>.unmodifiable(out);
}

/// The place [parts] name, with no query.
Place _placeOf(List<String> parts) {
  if (parts.isEmpty) return const Place.floor();

  switch (parts.first) {
    case 'floor' || workSegment:
      // `/work` names Work; `/work/<host>/<id>` names the selection in it. The
      // old `/floor` is the same place, and `/floor/<host>/<id>` too.
      if (parts.length == 1) return const Place.floor();
      return parts.length == 3
          ? Place.work(host: parts[1], id: parts[2])
          : _unknown;
    case reviewSegment:
      if (parts.length == 1) return const Place.review();
      return parts.length == 3
          ? Place.review(host: parts[1], id: parts[2])
          : _unknown;
    case 'overview':
      return parts.length == 1 ? const Place.overview() : _unknown;
    case 'inbox':
      return parts.length == 1 ? const Place(PlaceKind.inbox) : _unknown;
    case 'pulls':
      return parts.length == 1 ? const Place(PlaceKind.pulls) : _unknown;
    case nowSegment:
      // `/now` names Now; `/now/<host>/<id>` names the selection in it
      // (Studio redesign D8). A place deeper than that is not one this build
      // knows, and shows the floor.
      if (parts.length == 1) return const Place.now();
      return parts.length == 3
          ? Place.now(host: parts[1], id: parts[2])
          : _unknown;
    case legacyChatsSegment:
      return parts.length == 1 ? const Place(PlaceKind.chats) : _unknown;
    case agentsSegment:
      if (parts.length == 1) return const Place(PlaceKind.chats);
      if (parts.length == 2 && parts[1] == agentsNewSegment) {
        return const Place.conversation();
      }
      return _conversation(parts);
    case 'more':
      return parts.length == 1 ? const Place(PlaceKind.more) : _unknown;
    case 'automations':
      return _sectioned(PlaceKind.automations, parts);
    case 'library':
      return _sectioned(PlaceKind.library, parts);
    case 'settings':
      return _sectioned(PlaceKind.settings, parts);
    case 'project':
      // `/project/<root>` is the board a link written before hosts were named
      // carries; `/project/<host>/<root>` is the same board with the daemon
      // that owns it (remote-studio F06).
      if (parts.length == 2) return Place.project(id: parts[1]);
      return parts.length == 3
          ? Place.project(host: parts[1], id: parts[2])
          : _unknown;
    case legacyConversationSegment:
      if (parts.length == 1) return const Place.conversation();
      return _conversation(parts);
    case runSegment:
      // `/run/<id>` names a plan run by the agent it is on, and
      // `/run/<host>/<id>` names the daemon as well (plan 3.1). The legacy
      // `#runs/<id>` route is the plural and stays a thread link.
      if (parts.length == 2) return Place.run(id: parts[1]);
      return parts.length == 3
          ? Place.run(host: parts[1], id: parts[2])
          : _unknown;
    case 'thread':
      // `/thread/<id>` names a thread no host is named for: a link written
      // before the app knew which host answers for it (F8 decision 2), or one
      // a person typed. The shell asks the fleet.
      if (parts.length == 2) return Place(PlaceKind.thread, id: parts[1]);
      return parts.length == 3
          ? Place(PlaceKind.thread, host: parts[1], id: parts[2])
          : _unknown;
    case marshalSegment:
      // `/marshal` with nothing after it is the bare place: it opens on the
      // last Marshal page this device showed within 30 minutes, or a new
      // thread (marshal-page P1, P2). `/marshal/threads` is the list as a page
      // of its own on a narrow window, and resolves like the bare place where
      // the list stands beside it. `/marshal/<task>` names a task and asks the
      // hosts which one holds it; `/marshal/<host>/<task>` names the host as
      // well;
      // `/marshal/new/<draft>` is a draft New opened, which is no task yet,
      // and `/marshal/<host>/new/<draft>` is a draft started for a host
      // already known (Ask Marshal on a Floor item). `new` is a host's
      // position, which is what reserves it. `/marshal/<host>/home` is that
      // host's own conversation, for a link that knows the host and no task.
      if (parts.length == 1) return const Place.marshal();
      if (parts[1] == marshalThreadsSegment) {
        return parts.length == 2 ? const Place.threads() : _unknown;
      }
      if (parts[1] == marshalThreadSegment) {
        if (parts.length == 2) return const Place.talk();
        if (parts.length == 4) {
          return Place.talk(host: parts[2], id: parts[3]);
        }
        return parts.length == 5 && parts[4] == marshalDocumentsSegment
            ? Place.talk(host: parts[2], id: parts[3], documents: true)
            : _unknown;
      }
      if (parts.length == 2) return Place.marshal(id: parts[1]);
      if (parts.length == 3) {
        return parts[1] == marshalNewSegment
            ? Place.marshalDraft(parts[2])
            : parts[2] == marshalHomeSegment
            ? Place.marshal(host: parts[1])
            : Place.marshal(host: parts[1], id: parts[2]);
      }
      if (parts.length == 4 && parts[2] == marshalNewSegment) {
        return Place.marshalDraft(parts[3], host: parts[1]);
      }
      return _unknown;
  }
  return _unknown;
}

/// A project's agent: `<segment>/<root>` or `<segment>/<host>/<root>`.
Place _conversation(List<String> parts) {
  if (parts.length == 2) return Place.conversation(id: parts[1]);
  return parts.length == 3
      ? Place.conversation(host: parts[1], id: parts[2])
      : _unknown;
}

/// The place [parts] name within a place that has sections: the place
/// itself, or one of its sections, and nothing deeper.
Place _sectioned(PlaceKind kind, List<String> parts) {
  if (parts.length == 1) return Place(kind);
  if (parts.length > 2) return _unknown;
  final names = sectionsOf(kind);
  if (names == null || !names.contains(parts[1])) return _unknown;
  return Place(kind, section: parts[1]);
}

const _unknown = Place.floor();

/// The path that names [place], the inverse of [parsePlace] for every place
/// that carries its target, its query keys in order.
String formatPlace(Place place) {
  final segment = _segments[place.kind];
  final section = place.section;
  final path = segment != null
      ? (section == null
            ? '/$segment'
            : '/$segment/${Uri.encodeComponent(section)}')
      : switch (place.kind) {
          PlaceKind.floor => _workPath(place),
          PlaceKind.now => _nowPath(place),
          PlaceKind.marshal => _marshalPath(place),
          PlaceKind.run => _targetPath(runSegment, place),
          PlaceKind.review when place.id == null => '/$reviewSegment',
          PlaceKind.review => _targetPath(reviewSegment, place),
          PlaceKind.project when place.conversation => _conversationPath(place),
          PlaceKind.project => _projectPath(place),
          // A thread a link names without its host keeps that form: the path
          // says no more than the link did.
          PlaceKind.thread when place.host == null =>
            '/thread/${Uri.encodeComponent(place.id ?? '')}',
          PlaceKind.thread =>
            '/thread/${Uri.encodeComponent(place.host ?? '')}'
                '/${Uri.encodeComponent(place.id ?? '')}',
          // Unreachable: every simple place is in _segments.
          _ => '/',
        };
  final show = place.show;
  if (place.query.isEmpty && show == null) return path;
  final entries = <String, String>{...place.query, linkShowKey: ?show};
  final keys = entries.keys.toList()..sort();
  final query = [
    for (final key in keys)
      '${Uri.encodeQueryComponent(key)}='
          '${Uri.encodeQueryComponent(entries[key]!)}',
  ].join('&');
  return '$path?$query';
}

/// `/work` or `/work/<host>/<id>`: the path [parsePlace] reads back as Work.
String _workPath(Place place) {
  final id = place.id;
  if (id == null) return '/$workSegment';
  return '/$workSegment/${Uri.encodeComponent(place.host ?? floorLocalHost)}/'
      '${Uri.encodeComponent(id)}';
}

/// `/now` or `/now/<host>/<id>`: the path [parsePlace] reads back as Now.
String _nowPath(Place place) {
  final id = place.id;
  final host = place.host;
  if (id == null || host == null) return '/$nowSegment';
  return '/$nowSegment/${Uri.encodeComponent(host)}/'
      '${Uri.encodeComponent(id)}';
}

/// `/project/<root>` or `/project/<host>/<root>`: the path [parsePlace] reads
/// back as a project board, naming the daemon that owns it when the place does
/// (remote-studio F06).
String _projectPath(Place place) {
  final encoded = Uri.encodeComponent(place.id ?? '');
  final host = place.host;
  if (host == null) return '/project/$encoded';
  return '/project/${Uri.encodeComponent(host)}/$encoded';
}

/// `/run/<id>` or `/run/<host>/<id>`: the path [parsePlace] reads back as the
/// same typed destination, naming the daemon that holds it when the place does
/// (plan 3.1).
String _targetPath(String segment, Place place) {
  final encoded = Uri.encodeComponent(place.id ?? '');
  final host = place.host;
  if (host == null) return '/$segment/$encoded';
  return '/$segment/${Uri.encodeComponent(host)}/$encoded';
}

/// `/agents/new`, `/agents/<root>` or `/agents/<host>/<root>`:
/// the path [parsePlace] reads back as [Place.conversation].
String _conversationPath(Place place) {
  final id = place.id;
  final host = place.host;
  if (id == null) return '/$agentsSegment/$agentsNewSegment';
  final encoded = Uri.encodeComponent(id);
  if (host == null) return '/$agentsSegment/$encoded';
  return '/$agentsSegment/${Uri.encodeComponent(host)}/$encoded';
}

/// `/marshal`, `/marshal/<host>/home`, `/marshal/new/<draft>`, `/marshal/<host>/new/<draft>`,
/// `/marshal/<task>` or `/marshal/<host>/<task>`: the path [parsePlace] reads
/// back as a Marshal place.
String _marshalPath(Place place) {
  if (place.threadList) return '/$marshalSegment/$marshalThreadsSegment';
  final talk = place.talk;
  if (talk != null) {
    final base = '/$marshalSegment/$marshalThreadSegment';
    final host = place.host;
    if (talk.isEmpty || host == null) return base;
    final path =
        '$base/${Uri.encodeComponent(host)}/${Uri.encodeComponent(talk)}';
    return place.documents ? '$path/$marshalDocumentsSegment' : path;
  }
  final draft = place.draft;
  final host = place.host;
  if (draft != null) {
    final encoded = Uri.encodeComponent(draft);
    if (host == null) {
      return '/$marshalSegment/$marshalNewSegment/$encoded';
    }
    return '/$marshalSegment/${Uri.encodeComponent(host)}'
        '/$marshalNewSegment/$encoded';
  }
  final id = place.id;
  if (id == null) {
    return host == null
        ? '/$marshalSegment'
        : '/$marshalSegment/${Uri.encodeComponent(host)}/$marshalHomeSegment';
  }
  final encoded = Uri.encodeComponent(id);
  if (host == null) return '/$marshalSegment/$encoded';
  return '/$marshalSegment/${Uri.encodeComponent(host)}/$encoded';
}
