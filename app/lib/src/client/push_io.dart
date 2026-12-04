import 'push.dart';

// The desktop Studio has no Web Push: a window is not a browser page, and
// there is no service worker to hand a subscription to. Notifications there
// are the fleet screen's own, so this answers nothing and the Notifications
// section says so rather than offering a button that cannot work.

/// No adapter: the desktop build has no Web Push.
PushAdapter? openPushAdapter() => null;
