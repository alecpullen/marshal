import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'age.dart';
import 'section_model.dart';

/// What one row of Access is (F7 decision 7).
enum AccessRowKind {
  /// How this Studio reaches its daemon.
  connection,

  /// Where the MCP clients live: Library's MCP tab, not a second list here.
  mcp,

  /// One status link.
  link,

  /// A link a person is about to make.
  newLink,
}

/// Whether [header] is one Tailscale's `tailscale serve` fills for a tailnet
/// user: `Tailscale-User-Login` or `Tailscale-User-Name` (who-did-what D9).
/// HTTP header names ignore case.
bool _tailscaleHeader(String? header) {
  final name = (header ?? '').trim().toLowerCase();
  return name == 'tailscale-user-login' || name == 'tailscale-user-name';
}

/// A failure of the person's own making: a link with no agent, or a lifetime
/// outside the bridge's bounds.
@immutable
class AccessError implements Exception {
  const AccessError(this.message);

  final String message;

  @override
  String toString() => message;
}

/// One row of Access.
@immutable
class AccessRow {
  const AccessRow({
    required this.kind,
    required this.id,
    required this.name,
    required this.description,
    required this.value,
    this.agentID = '',
    this.hours = 24,
    this.link,
  });

  final AccessRowKind kind;
  final String id;
  final String name;
  final String description;
  final String value;

  /// The agent a link is for, or an agent a new link is about.
  final String agentID;

  /// How long a new link lasts, in hours.
  final int hours;

  /// The link's own record, for a row that has one.
  final StatusLink? link;

  AccessRow withAgent(String agentID) => AccessRow(
    kind: kind,
    id: id,
    name: agentID,
    description: description,
    value: value,
    agentID: agentID,
    hours: hours,
    link: link,
  );

  AccessRow withHours(int hours) => AccessRow(
    kind: kind,
    id: id,
    name: name,
    description: description,
    value: value,
    agentID: agentID,
    hours: hours,
    link: link,
  );
}

/// Settings' Access section (F7 decision 7): how this Studio reaches its
/// daemon, where the MCP clients are, and the status links — made, listed,
/// revoked.
///
/// The plan's decision: Access links to Library's MCP tab rather than listing
/// the clients twice, so its row says where they are and what they hold.
class AccessModel extends SectionModel<AccessRow> {
  AccessModel(
    this._client, {
    this.viaWebListener = false,
    DateTime Function()? now,
  }) : _now = now ?? DateTime.now;

  /// A model already holding its rows, for a test or the gallery.
  AccessModel.fixture({
    this.viaWebListener = true,
    List<StatusLink> links = const [],
    CallerIdentity? identity,
    DateTime Function()? now,
  }) : _client = null,
       _now = now ?? DateTime.now {
    _links = links;
    _identity = identity;
    replaceItems(_rows());
  }

  final BridgeClient? _client;
  final DateTime Function() _now;

  /// Whether this Studio reaches its daemon through the daemon's web listener
  /// (a browser), rather than over the daemon's socket (the native app). The
  /// web listener has no authentication of its own: the operator's proxy in
  /// front of it decides who may use it (one-daemon D10).
  final bool viaWebListener;

  List<StatusLink> _links = const [];

  /// Who this daemon attributes *this* caller to, and whether the proxy's
  /// identity header is trusted where the request came through (who-did-what
  /// D1, D2). Null until it is read, and on a daemon older than the route.
  CallerIdentity? _identity;

  /// Who you are signed in as, as the bridge reports it.
  CallerIdentity? get identity => _identity;

  /// What Access says about who you are (who-did-what D2): the person the proxy
  /// named, that the proxy does not say, or why the name it gives is not
  /// believed. A caller on the daemon's socket is the owner by the kernel's
  /// peer check, so the proxy's trust state says nothing about it and must not
  /// be read as though it did.
  String? get identityWords {
    final id = _identity;
    if (id == null) return null;
    if (id.actor.kind == 'owner') {
      return "You are the daemon's owner";
    }
    if (!id.configured) {
      return 'The proxy does not say who you are';
    }
    if (!id.trusted) {
      final reason = (id.reason ?? '').trim();
      final why = reason.isEmpty
          ? 'This daemon cannot see who you are'
          : 'This daemon cannot see who you are: $reason';
      if (!_tailscaleHeader(id.header)) return why;
      // tailscale serve adds Tailscale-User-Login and Tailscale-User-Name and
      // can proxy to a unix web listener, which the listener trusts
      // (who-did-what D9): suggest that setup where it cannot trust them.
      return '$why. For a tailnet, set [daemon] web_listen = "unix", '
          'web_url = the address tailscale serve publishes, '
          'web_identity_header = "Tailscale-User-Login" and '
          'web_identity_name_header = "Tailscale-User-Name", then run '
          'marshal daemon install and tailscale serve unix:<web.sock>';
    }
    final name = (id.actor.name ?? '').trim();
    if (name.isEmpty) {
      // Trusted, but this request carried no name: the proxy let a request
      // through without saying who it was for, and nothing is refused for it.
      return 'Signed in, but the proxy named nobody';
    }
    return 'Signed in as $name';
  }

  /// The URL of the link made in this window, which is the only time any route
  /// gives it out.
  StatusLinkCreated? _made;

  /// The link made in this window, and its URL — shown once.
  StatusLinkCreated? get made => _made;

  @override
  Future<List<AccessRow>> fetch() async {
    final client = _client;
    if (client == null) return _rows();
    _links = await client.statusLinks();
    // Who you are is a nicety the section can lose: a daemon older than the
    // route answers 404, and Access still lists the links it always did
    // (who-did-what D2). Losing this line is the only failure swallowed here:
    // the links read above is unwrapped, so a section that cannot load still
    // surfaces as a section failure.
    try {
      _identity = await client.identity();
    } on Object {
      _identity = null;
    }
    return _rows();
  }

  @override
  Object keyOf(AccessRow item) => '${item.kind.name}/${item.id}';

  @override
  bool isNew(AccessRow item) => item.kind == AccessRowKind.newLink;

  /// Makes the link the row describes and answers it, with the one URL the
  /// bridge will ever give out.
  @override
  Future<AccessRow> persist(AccessRow item) async {
    if (item.kind != AccessRowKind.newLink) return item;
    final agent = item.agentID.trim();
    if (agent.isEmpty) {
      throw const AccessError('A status link needs an agent');
    }
    if (item.hours < 1 || item.hours > 720) {
      throw const AccessError('A status link lasts between 1 and 720 hours');
    }
    final client = _client;
    if (client == null) {
      throw const AccessError('Nothing to make the link with');
    }
    final made = await client.createStatusLink(agent, ttlHours: item.hours);
    _made = made;
    await load();
    return _rows().firstWhere((row) => row.id == 'link/${made.id}');
  }

  /// Revokes [row]'s link: its URL stops working at once.
  Future<void> revoke(AccessRow row) async {
    final client = _client;
    if (client == null) return;
    await client.revokeStatusLink(row.id.replaceFirst('link/', ''));
    await load();
  }

  /// Makes a status link for [agentID] — the thread header's Share — and
  /// answers the one URL it has.
  Future<StatusLinkCreated> share(String agentID, {int hours = 24}) async {
    final client = _client;
    if (client == null) {
      throw const AccessError('Nothing to make the link with');
    }
    final made = await client.createStatusLink(agentID, ttlHours: hours);
    _made = made;
    await load();
    return made;
  }

  /// The row a person starts a new link with.
  static AccessRow blank() => const AccessRow(
    kind: AccessRowKind.newLink,
    id: 'new',
    name: '',
    description: 'An agent, and how long the link lasts',
    value: '',
  );

  List<AccessRow> _rows() {
    final now = _now();
    return [
      AccessRow(
        kind: AccessRowKind.connection,
        id: 'connection',
        name: 'Connection',
        description: 'How this Studio reaches its daemon',
        value: viaWebListener
            ? 'Through the daemon’s web listener'
            : 'Over the daemon’s socket',
      ),
      const AccessRow(
        kind: AccessRowKind.mcp,
        id: 'mcp',
        name: 'MCP clients',
        description:
            'Library’s MCP tab lists them, with their tokens and their '
            'factory grants',
        value: 'Library › MCP',
      ),
      for (final link in _links)
        AccessRow(
          kind: AccessRowKind.link,
          id: 'link/${link.id}',
          name: link.agentID,
          description: link.revokedAt == null
              ? 'Expires in ${relativeAge(DateTime.tryParse(link.expiresAt) ?? now, now)}'
              : 'Revoked',
          value: link.revokedAt == null
              ? 'Live'
              : 'Revoked ${relativeAge(DateTime.tryParse(link.revokedAt!) ?? now, now)} ago',
          agentID: link.agentID,
          link: link,
        ),
    ];
  }
}
