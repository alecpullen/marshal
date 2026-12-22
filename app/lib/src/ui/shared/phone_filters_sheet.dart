import '../kit/kit.dart';

/// What a phone list is narrowed to, chosen from a sheet behind one button
/// (Studio redesign D15): a host and a project, or every one.
class PhoneFilters extends StatelessWidget {
  const PhoneFilters({
    super.key,
    required this.hosts,
    required this.projects,
    required this.onHost,
    required this.onProject,
    this.host,
    this.project,
  });

  final List<String> hosts;

  /// Each project's key and name.
  final List<(String key, String name)> projects;

  final String? host;
  final String? project;
  final ValueChanged<String?> onHost;
  final ValueChanged<String?> onProject;

  /// The button's words: what the list is narrowed to now.
  String get _words {
    final name = projects
        .where((each) => each.$1 == project)
        .map((each) => each.$2)
        .firstOrNull;
    return '${host ?? 'All hosts'} \u00B7 ${name ?? 'All projects'} \u25BE';
  }

  Future<void> _choose(BuildContext context) => Sheet.show<void>(
    context,
    Sheet(
      title: 'Filters',
      child: Builder(
        builder: (sheet) {
          void pick(VoidCallback choose) {
            Navigator.pop(sheet);
            choose();
          }

          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              const Label('Host'),
              const SizedBox(height: Space.s8),
              Rows([
                for (final each in <String?>[null, ...hosts])
                  RowItem(
                    name: each ?? 'All hosts',
                    description: '',
                    selected: each == host,
                    onTap: () => pick(() => onHost(each)),
                  ),
              ]),
              const SizedBox(height: Space.s16),
              const Label('Project'),
              const SizedBox(height: Space.s8),
              Rows([
                for (final each in <(String?, String)>[
                  (null, 'All projects'),
                  ...projects,
                ])
                  RowItem(
                    name: each.$2,
                    description: '',
                    selected: each.$1 == project,
                    onTap: () => pick(() => onProject(each.$1)),
                  ),
              ]),
            ],
          );
        },
      ),
    ),
  );

  @override
  Widget build(BuildContext context) =>
      Btn(_words, onTap: () => _choose(context));
}
