import 'platform.dart' show isPhone;
import 'preference_store.dart';
import 'push.dart';
import 'push_android_io.dart';

// The desktop Studio has no Web Push: a window is not a browser page, and
// there is no service worker to hand a subscription to. Notifications there
// are the fleet screen's own, so this answers nothing and the Notifications
// section says so rather than offering a button that cannot work.
//
// The phone is a native `_io` platform too, so its UnifiedPush adapter is
// chosen here (native apps 4, task 2). `isPhone` is the one seam that asks the
// platform which build this is (test/boundary_test.dart), never a second
// `Platform.isAndroid` beside it.

/// No adapter on the desktop; the UnifiedPush one on the phone.
PushAdapter? openPushAdapter({PreferenceStore? preferences}) =>
    isPhone ? AndroidPushAdapter(store: preferences) : null;
