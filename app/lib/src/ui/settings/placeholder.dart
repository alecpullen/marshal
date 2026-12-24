import '../kit/kit.dart';
import 'settings_place.dart';

/// Why a Settings section that is not built is drawn planned (F7 decision 9):
/// one line saying what it will hold, never a working row.
String plannedSettingsNote(SettingsSectionKind kind) => switch (kind) {
  SettingsSectionKind.hosts => 'Hosts, discovered and read-only',
  SettingsSectionKind.environments =>
    'The environment gallery, its builds and the designer are not available '
        'here yet',
  SettingsSectionKind.connections =>
    'Forges with what their credential permits, and model providers with '
        'their health, are not available here yet',
  SettingsSectionKind.models =>
    'Model slots, per-model overrides, budgets and what happens at the cap '
        'are not available here yet',
  SettingsSectionKind.agents =>
    'Other coding agents Marshal can run, the ones this machine was found to '
        'have, and the projects allowed to start one',
  SettingsSectionKind.secrets =>
    'Secret references and where each is used are not available here yet',
  SettingsSectionKind.network =>
    'Egress hosts with their rule and the pending request’s ask are not '
        'available here yet',
  SettingsSectionKind.usage =>
    'Cost and tokens by project, role and model, the audit log and disk with '
        'prune are not available here yet',
  SettingsSectionKind.notifications =>
    'Where Marshal reaches you, and Send a test, are not available here yet',
  SettingsSectionKind.access =>
    'The Studio token, the Library’s MCP clients and status links are not '
        'available here yet',
  SettingsSectionKind.general =>
    'Appearance, transcript density, the keyboard map and the local daemon',
  SettingsSectionKind.factory =>
    'How many work items this host runs at once, and how the rest queue',
  SettingsSectionKind.audit =>
    'What changed on this host, newest first, filtered by person, surface, '
        'project and item',
};

/// One Settings section that is not built: the §7 planned state, in
/// place of the section's rows.
Widget plannedSettingsSection(SettingsSectionKind kind) =>
    SingleChildScrollView(
      padding: const EdgeInsets.all(Layout.pageSide),
      child: StateMessage.planned(
        name: kind.label,
        note: plannedSettingsNote(kind),
      ),
    );
