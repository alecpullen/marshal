import '../kit/kit.dart';

/// Conversations on a desktop (studio-work-layout S5): [list], every
/// project's threads, beside [page], the open one. A window without room for
/// both draws the page, or the list when none is open.
class ConversationsFrame extends StatelessWidget {
  const ConversationsFrame({super.key, required this.list, this.page});

  final Widget list;
  final Widget? page;

  @override
  Widget build(BuildContext context) => LayoutBuilder(
    builder: (context, box) {
      if (!SplitFrame.fits(box.maxWidth)) return page ?? list;
      return SplitFrame(
        list: list,
        page:
            page ??
            Center(
              child: Padding(
                padding: const EdgeInsets.all(Space.s24),
                child: StateMessage.empty(message: 'Choose a conversation'),
              ),
            ),
      );
    },
  );
}
