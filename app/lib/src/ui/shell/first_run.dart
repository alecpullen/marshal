import '../../model/hosts_model.dart';
import '../kit/kit.dart';
import '../settings/hosts_section.dart' show HostUrlForm;

/// What the app opens on when it reaches no host at all (native apps D3, D6):
/// the add-a-host-by-address form itself, with what a person needs to have done
/// before an address can answer.
///
/// A phone is a client only, so it has no daemon of its own to list its hosts:
/// with nothing added there is no fleet behind this screen, and the Studio
/// cannot open a Settings section that belongs to a host. That is why the form
/// stands alone here rather than inside Settings › Hosts, and why the app moves
/// to the Studio the moment a host answers.
class FirstRun extends StatelessWidget {
  const FirstRun({super.key, required this.model, required this.onAdded});

  /// The hosts model this form adds through: the app's own store of hosts by
  /// address, and the read that checks one before it is kept.
  final HostsModel model;

  /// Called once a host answered and was kept: the app opens the Studio on it.
  final VoidCallback onAdded;

  @override
  Widget build(BuildContext context) {
    final e = Ember.of(context);
    return PageBody(
      title: 'Add your first host',
      subtitle:
          'This app reaches a Marshal that runs somewhere else, at the address '
          'its web listener publishes.',
      width: PageWidth.list,
      children: [
        Surface(
          level: SurfaceLevel.card,
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              Text('Before the address answers', style: e.bodyStrong),
              const SizedBox(height: Space.s8),
              Text(
                'The phone has to be on the same network as the daemon. With '
                'Tailscale that means signing the phone in to the same '
                'tailnet, and publishing the daemon there with '
                '`tailscale serve`.',
                style: e.small.tint(e.muted),
              ),
              const SizedBox(height: Space.s8),
              Text(
                'The address is the daemon\'s `[daemon] web_url` — the one its '
                'proxy publishes, starting `https://`. Marshal\'s own settings '
                'on the daemon that runs it name it.',
                style: e.small.tint(e.muted),
              ),
            ],
          ),
        ),
        const SizedBox(height: Space.s24),
        Label('The host'),
        const SizedBox(height: Space.s12),
        HostUrlForm(model: model, onAdded: onAdded),
        const SizedBox(height: Space.s24),
        Text(
          'An address that answers with a sign-in page is refused rather than '
          'opened: this app has no browser to sign in with yet. A daemon '
          'published on a tailnet does not ask.',
          style: e.small.tint(e.muted),
        ),
      ],
    );
  }
}

/// The app with nothing reachable yet: the add-a-host form until one answers,
/// and [studio] from then on.
///
/// It is a gate rather than a route inside the Studio because there is no host
/// for a Studio route to belong to: the fleet, the switcher and every section
/// are per host, and a phone with no host has none of them.
class FirstRunGate extends StatefulWidget {
  const FirstRunGate({
    super.key,
    required this.enabled,
    required this.model,
    required this.studio,
  });

  /// Whether this build opens on the form at all: a phone with no host added
  /// (native apps D6). A desktop, a browser, and a phone that already reaches a
  /// host open the Studio.
  final bool enabled;

  /// The hosts model the form adds through.
  final HostsModel model;

  /// The Studio, opened once a host is kept.
  final Widget studio;

  @override
  State<FirstRunGate> createState() => _FirstRunGateState();
}

class _FirstRunGateState extends State<FirstRunGate> {
  /// A host was added on this screen: the Studio opens on it, without waiting
  /// for the fleet's next read.
  bool _added = false;

  @override
  Widget build(BuildContext context) {
    if (!widget.enabled || _added) return widget.studio;
    return FirstRun(
      model: widget.model,
      onAdded: () {
        if (!mounted) return;
        setState(() => _added = true);
      },
    );
  }
}
