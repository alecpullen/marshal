import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/model/agent_accounts_model.dart';
import 'package:marshal_app/src/model/new_work_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart';

/// Who the account screens are drawn for.
const accountCaller = contract.CallerIdentity(
  actor: contract.Actor(kind: 'person', name: 'alex@example.com'),
  configured: true,
  trusted: true,
);

/// The caller's sign-in, which is the machine's, and two people's accounts.
Map<String, contract.ExternalAgent> accountAgents({bool limited = false}) => {
  'claude': const contract.ExternalAgent(
    command: 'claude-agent-acp',
    program: 'claude',
    title: 'Claude Agent',
    signIn: 'claude',
    ownSignIn: true,
    person: 'alex@example.com',
    plans: true,
  ),
  'claude@sam': contract.ExternalAgent(
    command: 'claude-agent-acp',
    program: 'claude',
    title: 'Claude Agent (Sam)',
    accountOf: 'claude',
    signIn: 'claude',
    ownSignIn: true,
    person: 'sam@example.com',
    ownerOnly: limited,
    plans: true,
  ),
};

/// A week's readings: the caller has used 45% and Sam 12%.
contract.ProviderUsageAnswer accountUsage({bool sam = false}) =>
    contract.ProviderUsageAnswer(
      providers: [
        for (final (name, used) in [
          ('claude', 0.45),
          if (sam) ('claude@sam', 0.12),
        ])
          contract.ProviderUsage(
            provider: 'agent:$name',
            windows: [contract.UsageWindow(label: 'week', used: used)],
          ),
      ],
    );

/// The page of Claude Agent's accounts. Sam is not signed in yet.
AgentAccountsModel accountsFixture({
  bool limited = false,
  String? selected,
  contract.CallerIdentity identity = accountCaller,
}) => AgentAccountsModel.fixture(
  agents: accountAgents(limited: limited),
  identity: identity,
  usage: accountUsage(),
  signIns: const {'claude@sam': SignInState.signedOut},
  open: 'claude',
  selected: selected,
);

/// Draws [child] and then does what a person would to open what stands over
/// it: a sheet, or a menu. [open] answers false while what it needs is not
/// drawn yet, and is asked again over the next few frames.
class Opened extends StatefulWidget {
  const Opened({super.key, required this.open, required this.child});

  final bool Function(BuildContext context) open;
  final Widget child;

  @override
  State<Opened> createState() => _OpenedState();
}

class _OpenedState extends State<Opened> {
  int _frames = 0;

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) => _open());
  }

  void _open() {
    if (!mounted || widget.open(context) || _frames++ > 4) return;
    WidgetsBinding.instance.addPostFrameCallback((_) => _open());
    WidgetsBinding.instance.scheduleFrame();
  }

  @override
  Widget build(BuildContext context) => widget.child;
}

/// Presses the chip of the menu that opens a sheet called [title].
bool pressMenu(BuildContext context, String title) {
  VoidCallback? press;
  void visit(Element element, bool inside) {
    if (press != null) return;
    final widget = element.widget;
    if (inside && widget is Press && widget.onTap != null) {
      press = widget.onTap;
      return;
    }
    element.visitChildren(
      (child) =>
          visit(child, inside || widget is Menu && widget.sheetTitle == title),
    );
  }

  (context as Element).visitChildren((child) => visit(child, false));
  press?.call();
  return press != null;
}

/// The host's agents as a new piece of work reads them: Marshal's own aside,
/// Claude Agent and Sam's account of it.
NewWorkModel accountWorkModel() {
  final model = NewWorkModel(
    defaults: NewWorkDefaults.fromProject(
      const contract.ProjectStatus(
        root: '/home/u/marshal',
        available: true,
        trust: contract.TrustState.trustTrusted,
        isolation: 'available',
      ),
    ),
    recentPrompts: () async => const contract.RecentPrompts(prompts: []),
    issues: (project) async => const [],
    recipes: () async => const [],
    spawn: (request) async => const contract.SpawnResult(agentID: 'a-9'),
    options: const {},
    notes: const {},
    agents: (project) async => contract.ExternalAgents(
      agents: accountAgents(),
      detected: const [],
      projects: const [],
      keyStore: 'keychain',
      allowed: true,
    ),
    projectAgent: (project) async => 'claude',
    person: () async => 'alex@example.com',
    usage: () async => accountUsage(sam: true),
  );
  return model;
}

/// Presses the first button called [label] that offers a press, as a person
/// opens the menu or sheet it leads to.
bool pressButton(BuildContext context, String label) {
  VoidCallback? press;
  void visit(Element element) {
    if (press != null) return;
    final widget = element.widget;
    if (widget is Btn && widget.label == label && widget.onTap != null) {
      press = widget.onTap;
      return;
    }
    element.visitChildren(visit);
  }

  if (!context.mounted) return false;
  (context as Element).visitChildren(visit);
  press?.call();
  return press != null;
}

/// Presses the first widget in the tree, from the root, that [pressOf] gives a
/// press for: a sheet is drawn above the page, so its rows are found from the
/// root rather than from the page. Returns whether one was pressed.
bool pressFromRoot(VoidCallback? Function(Widget widget) pressOf) {
  VoidCallback? found;
  void visit(Element element) {
    if (found != null) return;
    found = pressOf(element.widget);
    if (found == null) element.visitChildren(visit);
  }

  final root = WidgetsBinding.instance.rootElement;
  if (root == null) return false;
  root.visitChildren(visit);
  found?.call();
  return found != null;
}

/// Presses the outermost kit [Press] from the root whose subtree has a [Text]
/// that [matches] (a [RowItem] drawn by `Rows`, in a sheet or on the page).
/// Returns whether one was pressed.
bool pressRowWhere(bool Function(String text) matches) {
  VoidCallback? press;
  bool hasText(Element element) {
    var found = false;
    void visit(Element child) {
      if (found) return;
      final widget = child.widget;
      if (widget is Text && matches(widget.data ?? '')) {
        found = true;
        return;
      }
      child.visitChildren(visit);
    }

    visit(element);
    return found;
  }

  void visit(Element element) {
    if (press != null) return;
    final widget = element.widget;
    if (widget is Press && widget.onTap != null && hasText(element)) {
      press = widget.onTap;
      return;
    }
    element.visitChildren(visit);
  }

  final root = WidgetsBinding.instance.rootElement;
  if (root == null) return false;
  root.visitChildren(visit);
  press?.call();
  return press != null;
}
