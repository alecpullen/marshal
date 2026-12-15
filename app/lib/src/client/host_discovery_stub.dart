import 'app_mode.dart';
import 'bridge_client.dart';
import 'host.dart';
import 'relayed_transport.dart';
import 'transport.dart';
import 'transport_web.dart';
import 'url_hosts.dart';

// The stub is what a platform with no process to run sees. A browser cannot
// ask `marshal daemon status`, so the one host it can reach is the daemon that
// served the page: the same origin, relative URLs, and no credential of its
// own — the operator's proxy admits the page (F1's goal, decision 8). Every
// host that daemon keeps a tunnel to is reached through it (one-daemon D10).
//
// The page's own address is the only thing a browser knows about its daemon,
// so it is read here rather than passed in: `Uri.base` is the document's URL,
// which includes the mount point the build was served from. The transport
// resolves every request against it, so the prefix needs no handling of its
// own.

/// The daemon that served this page, as one host, and every host it keeps a
/// tunnel to (one-daemon D10), and then the hosts the person added by their
/// address.
///
/// A page no daemon served — opened from a file, or from a test harness — finds
/// nothing rather than a host that cannot answer.
///
/// [mode] is a desktop's choice (native apps D3) and a page has none: it was
/// served by a daemon, which is the host it starts from, so the parameter is
/// accepted and ignored rather than narrowing what a page can reach.
Future<List<HostSpec>> discoverHosts({
  UrlHosts? urls,
  AppMode mode = AppMode.runHere,
}) async {
  final page = Uri.base;
  if (page.scheme != 'http' && page.scheme != 'https') {
    // No page's daemon to reach. The addresses the person typed are still
    // theirs to see, and are reached the same way from here.
    return _urlHosts(urls);
  }
  final name = page.host.isEmpty ? 'studio' : page.host;
  final client = BridgeClient(WebTransport());
  return [
    HostSpec(name: name, kind: HostKind.server, client: client),
    ...await _daemonHosts(name, client),
    ..._urlHosts(urls),
  ];
}

/// Whether a daemon is answering on this machine, which is what decides a
/// first start (native apps D3, task 1).
///
/// A page was served by a daemon, so one always answers here: a browser is
/// never asked how to run Marshal, and never draws the first-run screen.
Future<bool> localDaemonAnswers() async => true;

/// The hosts the daemon that served the page keeps a tunnel to, each reached
/// through that daemon (one-daemon D10).
///
/// A host's `via` is the page's own host's name: the row says where it is
/// reached, and its destination is the SSH target the daemon opened the tunnel
/// to.
///
/// A daemon that reports no hosts answers a list with none in it, and any other
/// failure is the daemon not answering at all. Either way the page lists the
/// daemon it was served by and no host behind it, rather than losing the daemon
/// it can reach. A tunnel that names the page's own host adds no second row for
/// one host.
Future<List<HostSpec>> _daemonHosts(String page, BridgeClient daemon) async {
  try {
    final reported = await daemon.hosts();
    return [
      for (final host in reported.hosts)
        if (host.name != page)
          HostSpec(
            name: host.name,
            kind: HostKind.server,
            via: page,
            destination: host.ssh,
            client: BridgeClient(
              relayedTransport(WebTransport(), host: host.name),
            ),
          ),
    ];
  } catch (_) {
    return const [];
  }
}

/// The hosts the person added by their address (native apps D1), each reached
/// straight at that address rather than through the page's daemon.
///
/// A page may make that request only when the daemon behind the address lets
/// this page's origin — most do not, and their answer is a refusal the fleet
/// reads as unreachable. The host is listed either way: it is the person's, and
/// a host that does not answer is never dropped (F1 decision 8).
List<HostSpec> _urlHosts(UrlHosts? urls) => [
  for (final host in urls?.read() ?? const <UrlHost>[])
    HostSpec(
      name: host.name,
      kind: HostKind.server,
      url: host.url,
      client: BridgeClient(WebTransport(base: host.url)),
    ),
];

/// Asks [url] for its daemon document, and answers what came back in words a
/// form shows as they stand (native apps D2).
///
/// It is the same read the native build makes, made the one way a page can:
/// through `fetch`. A daemon that does not let this page's origin answers
/// nothing here, and the form says so rather than keeping an address it could
/// not reach.
Future<UrlHostAnswer> probeUrlHost(Uri url) async {
  try {
    final info = await BridgeClient(WebTransport(base: url)).daemon();
    return UrlHostAnswer.answered(version: info.version, profile: info.profile);
  } on SignInRequired catch (failure) {
    return UrlHostAnswer.failed(failure.message);
  } on Unauthorized {
    return UrlHostAnswer.failed(
      'the proxy at ${url.host} refused the request: this app holds no '
      'credential of its own, and the network is what admits it.',
    );
  } on BridgeUnreachable {
    return UrlHostAnswer.failed(
      'nothing answered at ${url.host} that this page may read. A daemon in '
      'another origin has to allow this page before a browser can reach it.',
    );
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
