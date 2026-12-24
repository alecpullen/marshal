import 'dart:async';

import 'package:flutter/semantics.dart';
import 'package:flutter/widgets.dart';

/// Says each of [messages] to assistive technology, politely and once.
///
/// One of these stands above every screen, so a change drawn in several places
/// is still said once, and a row that is rebuilt says nothing again.
class Announcer extends StatefulWidget {
  const Announcer({super.key, required this.messages, required this.child});

  /// Null while there is nothing to listen to.
  final Stream<String>? messages;
  final Widget child;

  @override
  State<Announcer> createState() => _AnnouncerState();
}

class _AnnouncerState extends State<Announcer> {
  StreamSubscription<String>? _subscription;

  @override
  void initState() {
    super.initState();
    _listen();
  }

  @override
  void didUpdateWidget(Announcer old) {
    super.didUpdateWidget(old);
    if (old.messages == widget.messages) return;
    unawaited(_subscription?.cancel());
    _listen();
  }

  void _listen() {
    _subscription = widget.messages?.listen((message) {
      if (!mounted) return;
      unawaited(
        SemanticsService.sendAnnouncement(
          View.of(context),
          message,
          Directionality.of(context),
        ),
      );
    });
  }

  @override
  void dispose() {
    unawaited(_subscription?.cancel());
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => widget.child;
}
