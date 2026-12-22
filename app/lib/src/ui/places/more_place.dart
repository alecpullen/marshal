import '../../model/fleet_store.dart' show HostView;
import '../../model/place.dart';
import '../kit/kit.dart';

/// The phone's *More* tab (Studio redesign D15): Marshal, Library, Automations
/// and Settings, then each host and whether it answers.
class MorePlace extends StatelessWidget {
  const MorePlace({
    super.key,
    required this.hosts,
    required this.onSelect,
    required this.now,
    this.host,
    this.onHost,
    this.onOpenFleetInTui,
  });

  final List<HostView> hosts;
  final void Function(Place place) onSelect;
  final DateTime now;

  /// The host the lists are narrowed to, or null for every host.
  final String? host;

  /// Narrows to one host, or back to every one, as a sidebar host row does.
  final void Function(String? host)? onHost;
  final VoidCallback? onOpenFleetInTui;

  RowItem _place(String name, String description, PlaceKind kind) => RowItem(
    name: name,
    description: description,
    onTap: () => onSelect(Place(kind)),
  );

  @override
  Widget build(BuildContext context) {
    final narrowTo = onHost;
    return PageBody(
      title: 'More',
      children: [
        Rows([
          _place(
            'Marshal',
            'The conversation across projects',
            PlaceKind.marshal,
          ),
          _place('Library', 'Skills, plugins and memory', PlaceKind.library),
          _place(
            'Automations',
            'Bots, schedules and watches',
            PlaceKind.automations,
          ),
          _place('Settings', 'Hosts, models and access', PlaceKind.settings),
        ]),
        if (hosts.isNotEmpty) ...[
          const SizedBox(height: Space.s20),
          const Label('Hosts'),
          const SizedBox(height: Space.s8),
          Rows([
            for (final each in hosts)
              RowItem(
                name: each.name,
                description: each.reachWords(now),
                selected: each.name == host,
                onTap: narrowTo == null
                    ? null
                    : () => narrowTo(each.name == host ? null : each.name),
              ),
          ]),
        ],
        if (onOpenFleetInTui case final open?) ...[
          const SizedBox(height: Space.s16),
          Align(
            alignment: Alignment.centerLeft,
            child: Btn('Open Fleet in TUI', onTap: open),
          ),
        ],
      ],
    );
  }
}
