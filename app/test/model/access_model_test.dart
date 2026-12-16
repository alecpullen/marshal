import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/access_model.dart';

/// The Access section's identity line (who-did-what D2). The line renders on
/// every view, so what it says in each state — and especially what it says to
/// a caller on the daemon's socket, who is the owner and not a proxy subject —
/// is pinned here rather than only in a tap-opened detail sheet.
AccessModel _model(CallerIdentity? identity) =>
    AccessModel.fixture(identity: identity);

void main() {
  test('no identity yet says nothing', () {
    expect(_model(null).identityWords, isNull);
  });

  test('the socket caller is named the owner, not a proxy subject', () {
    // GET /api/identity stamps owner on the socket, and carries the web
    // listener's trust state alongside it. That state says nothing about this
    // caller: reading it would claim a proxy is involved where none is.
    for (final identity in [
      const CallerIdentity(
        actor: Actor(kind: 'owner'),
        configured: true,
        trusted: true,
      ),
      const CallerIdentity(
        actor: Actor(kind: 'owner'),
        configured: false,
        trusted: false,
      ),
      const CallerIdentity(
        actor: Actor(kind: 'owner'),
        configured: true,
        trusted: false,
        reason: 'the listener is loopback and no proxy secret is set',
      ),
    ]) {
      expect(
        _model(identity).identityWords,
        "You are the daemon's owner",
        reason: 'owner with $identity',
      );
    }
  });

  test('an unconfigured proxy is reported as not saying who you are', () {
    expect(
      _model(
        const CallerIdentity(
          actor: Actor(kind: 'unidentified'),
          configured: false,
          trusted: false,
        ),
      ).identityWords,
      'The proxy does not say who you are',
    );
  });

  test('a configured but untrusted header gives the reason', () {
    expect(
      _model(
        const CallerIdentity(
          actor: Actor(kind: 'unidentified'),
          configured: true,
          trusted: false,
          reason: 'the web listener is a loopback address and no proxy secret is set',
        ),
      ).identityWords,
      'This daemon cannot see who you are: the web listener is a loopback '
      'address and no proxy secret is set',
    );
    expect(
      _model(
        const CallerIdentity(
          actor: Actor(kind: 'unidentified'),
          configured: true,
          trusted: false,
        ),
      ).identityWords,
      'This daemon cannot see who you are',
    );
  });

  test('a Tailscale header the listener cannot trust suggests the setup', () {
    // tailscale serve adds Tailscale-User-Login and Tailscale-User-Name, and
    // can proxy to a unix web listener, which the listener trusts (who-did-what
    // D9). A loopback listener with a Tailscale header and no secret has no
    // way to believe it, so the Access section suggests the setup.
    expect(
      _model(
        const CallerIdentity(
          actor: Actor(kind: 'unidentified'),
          configured: true,
          trusted: false,
          reason:
              'the web listener is a loopback address and no proxy secret '
              'is set ([daemon] web_proxy_secret)',
          header: 'Tailscale-User-Login',
        ),
      ).identityWords,
      'This daemon cannot see who you are: the web listener is a loopback '
      'address and no proxy secret is set ([daemon] web_proxy_secret). For a '
      'tailnet, set [daemon] web_listen = "unix", web_url = the address '
      'tailscale serve publishes, web_identity_header = '
      '"Tailscale-User-Login" and web_identity_name_header = '
      '"Tailscale-User-Name", then run marshal daemon install and tailscale '
      'serve unix:<web.sock>',
    );
  });

  test('a Tailscale display-name header suggests it too', () {
    expect(
      _model(
        const CallerIdentity(
          actor: Actor(kind: 'unidentified'),
          configured: true,
          trusted: false,
          reason: 'the web listener is a loopback address and no proxy secret is set',
          header: 'tailscale-user-name',
        ),
      ).identityWords,
      contains('tailscale serve unix:<web.sock>'),
    );
  });

  test('another proxy header gets no Tailscale suggestion', () {
    expect(
      _model(
        const CallerIdentity(
          actor: Actor(kind: 'unidentified'),
          configured: true,
          trusted: false,
          reason: 'the web listener is a loopback address and no proxy secret is set',
          header: 'X-authentik-username',
        ),
      ).identityWords,
      'This daemon cannot see who you are: the web listener is a loopback '
      'address and no proxy secret is set',
    );
  });

  test('a trusted name is reported as who you are signed in as', () {
    expect(
      _model(
        const CallerIdentity(
          actor: Actor(kind: 'person', name: 'alice'),
          configured: true,
          trusted: true,
        ),
      ).identityWords,
      'Signed in as alice',
    );
  });

  test('a trusted request that named nobody says so', () {
    expect(
      _model(
        const CallerIdentity(
          actor: Actor(kind: 'unidentified'),
          configured: true,
          trusted: true,
        ),
      ).identityWords,
      'Signed in, but the proxy named nobody',
    );
  });
}
