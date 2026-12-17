import '../daemon/cli.dart';
import '../daemon/status.dart';
import 'app_mode.dart';
import 'bridge_client.dart';
import 'host.dart';
import 'platform.dart' show runsLocalDaemon;
import 'transport.dart';
import 'url_hosts.dart';

/// The name the local daemon's host is known by.
const localHostName = 'local';

/// Finds the hosts a native app can reach: the local daemon, when its status
/// document names a socket, then each host that daemon keeps a tunnel to,
/// dialled over the tunnel's own socket, and then the hosts the person added
/// by their address (native apps D1).
///
/// The daemon is asked through the tray's [DaemonCli], so the app learns every
/// socket from the document rather than computing a path (F1 decision 4, one
/// daemon D9). The hosts are that daemon's tunnels: the app runs no `fleet`
/// command, and holds no token of its own.
///
/// The URL hosts are this device's own, kept in its preferences, so they are
/// answered whether or not a local daemon runs: a build with no daemon at all
/// — a phone, or a desktop told to reach a Marshal elsewhere — still lists
/// them. One that does not answer is kept and marked unreachable by the fleet,
/// never dropped (F1 decision 8).
///
/// Two things keep the daemon part from being asked, and each is the whole of
/// its own answer. A phone asks no daemon and looks for no socket at all
/// (native apps D6): `marshal` is not installed there, so the binary is never
/// spawned and the only hosts discovered are the ones the person added.
/// [runsDaemon] says which of the two this call is — it is the build's own
/// answer by default, and a test asks for the other to pin the split down. In
/// [AppMode.connect] the daemon part is not discovered either (native apps D3):
/// there is no local daemon to ask, the binary is not run, and the hosts are
/// only the addresses the person added. Both are one check here, because both
/// mean the same thing to the list — no daemon to ask, the same list with one
/// way in.
Future<List<HostSpec>> discoverHosts({
  DaemonCli? cli,
  UrlHosts? urls,
  bool? runsDaemon,
  AppMode mode = AppMode.runHere,
}) async {
  final asksDaemon = (runsDaemon ?? runsLocalDaemon) && mode == AppMode.runHere;
  return [
    if (asksDaemon) ...await _daemonHosts(cli ?? DaemonCli()),
    ..._urlHosts(urls),
  ];
}

/// Whether a daemon is answering on this machine right now, asked the one way
/// the app asks: `marshal daemon status --json`, through the tray's [DaemonCli]
/// (D3, task 1).
///
/// It is what decides a first start: a machine with a daemon already answering
/// is one where the app already runs, so *run here* is taken without asking
/// rather than putting a question in front of somebody who has been using the
/// app for months. A binary that is not there, says nothing, or answers a
/// document this app does not speak is no daemon: the start asks instead of
/// guessing.
Future<bool> localDaemonAnswers({DaemonCli? cli}) async {
  final status = await _status(cli ?? DaemonCli());
  final daemon = status?.daemon;
  return status != null &&
      status.answering &&
      daemon != null &&
      daemon.socket.isNotEmpty;
}

/// The hosts the local daemon knows: itself, and each tunnel it keeps.
///
/// A daemon that did not answer, or one whose document names no socket, is no
/// way to reach anything through it, so this part is empty — and the URL hosts
/// are still listed.
Future<List<HostSpec>> _daemonHosts(DaemonCli command) async {
  final status = await _status(command);
  final daemon = status?.daemon;
  if (status == null || !status.answering || daemon == null) return const [];
  if (daemon.socket.isEmpty) return const [];

  return [
    HostSpec(
      name: localHostName,
      kind: HostKind.local,
      client: BridgeClient(unixTransport(daemon.socket)),
    ),
    // A host with no socket has no tunnel to dial, so it is not listed.
    for (final host in daemon.hosts)
      if (host.socket.isNotEmpty)
        HostSpec(
          name: host.name,
          kind: HostKind.server,
          destination: host.ssh,
          // A preview of work on this host is opened through the loopback
          // port the daemon forwards to the host's preview listener, so the
          // request names that way there; a host serving no previews names
          // none, as the local host does not.
          client: BridgeClient(
            unixTransport(host.socket),
            previewOrigin: host.previewPort > 0
                ? 'http://localhost:${host.previewPort}'
                : null,
          ),
        ),
  ];
}

/// The hosts the person added by their account's address, each reached the way
/// a browser reaches a daemon: over HTTPS at the URL its proxy publishes
/// (native apps D1).
///
/// The address is the transport, so nothing is dialled here: a host that does
/// not answer is discovered all the same, and its reach is what the fleet says
/// it is.
List<HostSpec> _urlHosts(UrlHosts? urls) => [
  for (final host in urls?.read() ?? const <UrlHost>[])
    HostSpec(
      name: host.name,
      kind: HostKind.server,
      url: host.url,
      client: BridgeClient(httpsTransport(host.url)),
    ),
];

/// Asks [url] for its daemon document, and answers what came back in words a
/// form shows as they stand (native apps D2).
///
/// It is the read the add form makes before it saves a host, so a person sees
/// a Marshal daemon's name and version before the host is kept, and is told
/// plainly when the address answers nothing, answers with a certificate this
/// device will not accept, wants a browser sign-in, or is not a Marshal daemon
/// at all.
Future<UrlHostAnswer> probeUrlHost(Uri url) async {
  try {
    final info = await BridgeClient(httpsTransport(url)).daemon();
    return UrlHostAnswer.answered(version: info.version, profile: info.profile);
  } on SignInRequired catch (failure) {
    // The proxy's own words already say a browser sign-in is wanted and this
    // app cannot give one; the address it pointed at is worth keeping.
    return UrlHostAnswer.failed(failure.message);
  } on CertificateProblem {
    return UrlHostAnswer.failed(
      'the certificate at ${url.host} was not accepted by this device, so the '
      'app cannot talk to it. It may be self-signed, expired, or for another '
      'name.',
    );
  } on Unauthorized {
    return UrlHostAnswer.failed(
      'the proxy at ${url.host} refused the request: this app holds no '
      'credential of its own, and the network is what admits it.',
    );
  } on BridgeUnreachable {
    return UrlHostAnswer.failed('nothing answered at ${url.host}.');
  } on BridgeFailure catch (failure) {
    return UrlHostAnswer.failed(
      '${url.host} answered HTTP ${failure.status}, but not as a Marshal '
      'daemon.',
    );
  } on FormatException {
    return UrlHostAnswer.failed(
      '${url.host} answered, but not as a Marshal daemon.',
    );
  } on TypeError {
    return UrlHostAnswer.failed(
      '${url.host} answered, but not as a Marshal daemon.',
    );
  }
}

/// The daemon's status document, or null when there is no document to read: a
/// build with no marshal binary, a daemon that said nothing, or a document
/// this app does not speak reaches no host rather than failing the fleet.
Future<DaemonStatus?> _status(DaemonCli cli) async {
  try {
    return await cli.status();
  } on MarshalMissingException {
    return null;
  } on DaemonException {
    return null;
  } on FormatException {
    return null;
  } on TypeError {
    // A document whose shape this app cannot read. `DaemonStatus.fromJson`
    // refuses one as a FormatException, so this is the second net: a mistyped
    // field must never reach the app as an uncaught error.
    return null;
  }
}
