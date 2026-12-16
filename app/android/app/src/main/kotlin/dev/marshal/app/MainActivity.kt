package dev.marshal.app

import io.flutter.embedding.android.FlutterActivity

// The Android runner is the whole platform side of the app. It answers no
// method channel: the phone build has no tray, no window to show or hide and no
// `marshal` binary to run, so there is nothing for Kotlin to do but start the
// Flutter engine (native apps D6).
class MainActivity : FlutterActivity()
