import java.util.Properties

plugins {
    id("com.android.application")
    // The Flutter Gradle Plugin must be applied after the Android and Kotlin Gradle plugins.
    id("dev.flutter.flutter-gradle-plugin")
}

// A release build is signed with the keystore the repository's secrets provide
// (native apps D5: the APK is sideloaded, so it has to carry a key that stays
// the same between releases). CI writes `android/key.properties` from those
// secrets before it builds; the file and the keystore it names are gitignored
// and never enter the repository. A build without them — a developer's, or CI's
// debug APK on a pull request — falls back to the debug key, which installs but
// is not what a release is signed with.
//
// It is read from the *root* project, because that is where it is written: a
// bare `file("key.properties")` resolves against the `:app` module directory
// (`android/app/`), where nothing writes it, so the release job used to fall
// back to the debug key while its artifact check passed and the unsigned APK
// was attached to the release. `storeFile` stays relative to this module
// (`../keys/release.jks`), which is where the job puts the keystore.
val keystore: Properties? = rootProject.file("key.properties")
    .takeIf { it.exists() }
    ?.let {
        Properties().apply { it.inputStream().use { stream -> load(stream) } }
    }

android {
    namespace = "dev.marshal.app"
    // flutter_local_notifications / androidx.core:core:1.19.0 require API 37.
    compileSdk = 37
    ndkVersion = flutter.ndkVersion

    compileOptions {
        // flutter_local_notifications requires core library desugaring.
        isCoreLibraryDesugaringEnabled = true
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    defaultConfig {
        // The one id this app is known by, on the phone and in the release its
        // APK is attached to.
        applicationId = "dev.marshal.app"
        // 24 is Flutter 3.50's own floor (`flutter.minSdkVersion`), named here
        // so the phones the app installs on is a fact in this file rather than
        // in whichever Flutter release built it.
        minSdk = 24
        targetSdk = flutter.targetSdkVersion
        // The version comes from pubspec.yaml, so the APK names the same
        // version the other bundles do; CI passes --build-number for the code
        // sideloading compares.
        versionCode = flutter.versionCode
        versionName = flutter.versionName
    }

    signingConfigs {
        if (keystore != null) {
            create("release") {
                storeFile = file(keystore.getProperty("storeFile"))
                storePassword = keystore.getProperty("storePassword")
                keyAlias = keystore.getProperty("keyAlias")
                keyPassword = keystore.getProperty("keyPassword")
            }
        }
    }

    buildTypes {
        release {
            signingConfig = if (keystore != null) {
                signingConfigs.getByName("release")
            } else {
                // No keystore: `flutter build apk --release` still produces an
                // installable APK, signed with the debug key. It is not a
                // release artifact, and the release job refuses to run without
                // the secrets rather than publishing one.
                signingConfigs.getByName("debug")
            }
        }
    }
}

kotlin {
    compilerOptions {
        jvmTarget = org.jetbrains.kotlin.gradle.dsl.JvmTarget.JVM_17
    }
}

flutter {
    source = "../.."
}

dependencies {
    coreLibraryDesugaring("com.android.tools:desugar_jdk_libs:2.1.5")
}
