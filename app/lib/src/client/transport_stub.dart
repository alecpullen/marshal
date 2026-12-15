import 'transport.dart';

// The stub is what a platform with no unix socket sees. The native transports
// are refused, and the caller is told why rather than getting one that cannot
// work.

const _reason =
    'this build has no socket and no address transport: it has no unix '
    'socket and no HTTPS client';

/// Refused: a unix socket needs a native build.
Transport unixTransport(
  String socketPath, {
  Duration? connectTimeout = unixConnectTimeout,
}) => throw UnsupportedError('unixTransport: $_reason');

/// Refused: reaching a daemon at an address needs a native build's HTTP
/// client. A browser reaches its daemon through the origin that served it
/// (`host_discovery_stub.dart`), and no other.
Transport httpsTransport(Uri base) =>
    throw UnsupportedError('httpsTransport: $_reason');
