import 'package:flutter/scheduler.dart';
import 'package:flutter/widgets.dart';

/// The views of a page, as the bar switches them: their names, the one on
/// screen and what choosing another does.
@immutable
class PageViews {
  const PageViews({
    required this.labels,
    required this.index,
    required this.onChanged,
  });

  final List<String> labels;
  final int index;
  final ValueChanged<int> onChanged;
}

/// What one page puts in the shell's one bar (design-system.md §10): its title
/// path, its short facts and its own actions. The rest of the bar is the
/// shell's.
@immutable
class PageBarData {
  const PageBarData({
    required this.title,
    this.parentLabel,
    this.onParent,
    this.views,
    this.facts = const [],
    this.actions = const [],
  });

  /// The last part of the path: what is open, or the place's name.
  final String title;

  /// The first part of the path, when something is open: it goes back.
  final String? parentLabel;
  final VoidCallback? onParent;

  /// The page's views, switched beside the title.
  final PageViews? views;

  /// Short facts beside the title, the first kept longest.
  final List<Widget> facts;

  /// The page's own actions, at most one primary and it first.
  final List<Widget> actions;
}

/// Holds what the pages on screen put in the bar.
///
/// A page registers as it is built, which is too late to rebuild the bar above
/// it in the same frame, so a change is told after the frame. What the bar
/// reads is kept per page, so it never draws one page's title over another.
class PageBarController extends ChangeNotifier {
  final _entries = <Object, (Object, PageBarData)>{};
  bool _scheduled = false;
  bool _disposed = false;

  /// What [page] has put in the bar, or null before it has.
  ///
  /// The entry registered last wins, which is the innermost one.
  PageBarData? dataFor(Object page) {
    PageBarData? found;
    for (final (entryPage, data) in _entries.values) {
      if (entryPage == page) found = data;
    }
    return found;
  }

  void _set(Object owner, Object page, PageBarData data) {
    _entries[owner] = (page, data);
    _changed();
  }

  void _remove(Object owner) {
    if (_entries.remove(owner) != null) _changed();
  }

  void _changed() {
    if (_scheduled || _disposed) return;
    _scheduled = true;
    SchedulerBinding.instance.addPostFrameCallback((_) {
      _scheduled = false;
      if (!_disposed) notifyListeners();
    });
    SchedulerBinding.instance.ensureVisualUpdate();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}

/// Says which page a [PageBarEntry] below belongs to, and where it registers.
/// A null [controller] silences the entries below: a page drawn inside another
/// whose bar is the one that shows.
class PageBarScope extends InheritedWidget {
  const PageBarScope({
    super.key,
    required this.controller,
    required this.page,
    required super.child,
  });

  /// Silences the entries below.
  const PageBarScope.muted({super.key, required super.child})
    : controller = null,
      page = null;

  final PageBarController? controller;
  final Object? page;

  static PageBarScope? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<PageBarScope>();

  @override
  bool updateShouldNotify(PageBarScope oldWidget) =>
      controller != oldWidget.controller || page != oldWidget.page;
}

/// A page's contribution to the bar, drawn as nothing where the page stands.
class PageBarEntry extends StatefulWidget {
  const PageBarEntry(this.data, {super.key});

  final PageBarData data;

  @override
  State<PageBarEntry> createState() => _PageBarEntryState();
}

class _PageBarEntryState extends State<PageBarEntry> {
  PageBarScope? _scope;

  void _register() {
    final scope = _scope;
    final page = scope?.page;
    if (scope?.controller != null && page != null) {
      scope!.controller!._set(this, page, widget.data);
    }
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    final next = PageBarScope.maybeOf(context);
    if (next?.controller != _scope?.controller) {
      _scope?.controller?._remove(this);
    }
    _scope = next;
    _register();
  }

  @override
  void didUpdateWidget(PageBarEntry oldWidget) {
    super.didUpdateWidget(oldWidget);
    _register();
  }

  @override
  void activate() {
    super.activate();
    _register();
  }

  @override
  void deactivate() {
    _scope?.controller?._remove(this);
    super.deactivate();
  }

  @override
  Widget build(BuildContext context) => const SizedBox.shrink();
}
