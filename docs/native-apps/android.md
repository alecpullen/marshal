# The Android app

Marshal's Studio on a phone. The app is a **client and nothing else**: it has
no `marshal` binary, starts no daemon, opens no socket, and has no tray. It
reaches a daemon that runs somewhere else — the machine the daemon is installed
on, or a host it is tunnelled to — over HTTPS at the address that daemon's proxy
publishes (native apps D1, D6).

The screens are the Studio's, in the phone layout the browser already uses on a
narrow screen. There is no second client to keep in step.

- **Application id**: `dev.marshal.app`. It is the app's identity as well as its
  name: a phone will only install an update signed with the same key.
- **Minimum Android**: 7.0 (API 24), which is Flutter 3.50's own floor.
- **Transport**: HTTPS only. There is no clear-text exception in the manifest,
  because a daemon published by `tailscale serve` has a valid certificate.

## Install it

The APK is attached to each GitHub release as
`marshal-app_<tag>_android.apk`. It is signed with the release keystore and is
not distributed through a store, so it is **sideloaded**:

1. Open the release's assets on the phone and download the `.apk`.
2. Open the downloaded file. Android asks whether to allow installs from the app
   that opened it (usually Files or Chrome); allow it, then install.
3. Later releases install over the old one as an update: the settings, the hosts
   you added and the drafts on the device are kept.

By cable, from a checkout:

```bash
cd app
flutter build apk --debug          # the debug build needs no keystore
adb install -r build/app/outputs/flutter-apk/app-debug.apk
```

A `--release` build from a checkout that has no `android/key.properties` is
signed with the debug key. It runs, but it is not the release artifact and no
phone will accept it as an update to a release install.

The release job in `.github/workflows/release.yaml` builds and signs the APK
from four repository secrets — `ANDROID_KEYSTORE_BASE64`,
`ANDROID_KEYSTORE_PASSWORD`, `ANDROID_KEY_ALIAS`, `ANDROID_KEY_PASSWORD`. The
keystore and its passwords never enter the repository. A release run without
them fails by name rather than publishing an APK no installed app could update.

The job does not trust a green build: after building, it runs
`apksigner verify --print-certs` on the APK and fails if the certificate is the
debug key's, because a keystore path the module cannot read falls back to the
debug key silently. Set the optional `ANDROID_RELEASE_CERT_SHA256` secret to
the release certificate's SHA-256 digest and the job checks the identity too —
that is the same guarantee a phone applies when it installs an update.

## Add a host

The app opens on **Add your first host** when it has no host; there is no fleet
to draw before one is added. The same form is in **Settings › Hosts › Add a host
by its address**.

The address is the daemon's `[daemon] web_url` — the one its proxy publishes,
starting `https://`. On the daemon's machine, `marshal daemon status` names it,
or read `web_url` in the user `config.toml`. The phone has to be able to reach
that address, so the network is set up before the app is:

1. **Join the network.** With Tailscale, install Tailscale on the phone and sign
   in to the same tailnet as the machine that runs Marshal. (Any network that
   reaches the daemon's published address works; the tailnet is the one that
   needs no certificate exception.)
2. **Publish the daemon on it.** On the machine that runs Marshal:

   ```bash
   tailscale serve --bg 8787        # whatever port [daemon] web_listen uses
   tailscale serve status           # prints the https://…ts.net address
   ```

   Set that address as `[daemon] web_url` in the daemon's config. `tailscale
   serve` presents a certificate for the tailnet name, which is why the app needs
   no clear-text exception.
3. **Add it in the app.** Name the host (for example `strix`) and paste the
   address. **Check the address** reads `GET /api/daemon` and shows the Marshal
   version and profile that answered; **Add** repeats that read and keeps the
   host only if a daemon answered. The host is kept in the app's own preferences
   on the phone, not in the daemon's `fleet.toml`.

Adding several hosts is supported: the Studio's host switcher moves between
them. A host that stops answering is kept and marked unreachable, never dropped.

### When the address is refused

The add form refuses an address rather than saving one that cannot work:

- **"this address asks for a browser sign-in, which this app cannot do yet"** —
  the proxy in front of that daemon (Authentik, oauth2-proxy, Cloudflare Access)
  answers with a redirect to its login page. The app has no browser to sign in
  with, so it does not follow the redirect and does not show a login page in a
  web view. This is not a bug to work around: publish the daemon on a network
  that admits the device (Tailscale does), or reach it through a daemon that
  does. Signing in through the system browser and carrying a bearer token is a
  later version.
- **"the certificate at … was not accepted by this device"** — the address
  answered, but with a certificate the phone does not trust: self-signed,
  expired, or issued for another name. Android will not let the app accept it,
  and the app does not try.
- **"nothing answered at …"** — the phone cannot reach the address. Check the
  tailnet is signed in and `tailscale serve` is running on the daemon's machine.
- **"… answered HTTP n, but not as a Marshal daemon"** — something is at that
  address, but it is not Marshal's web listener.

## Notifications

**Settings › Notifications › This device** turns notifications on for one host,
through a UnifiedPush distributor such as ntfy (native apps D4). Install a
distributor first: with none installed the section says so, names ntfy, and
offers no enable action.

Turning them on asks the distributor for an endpoint, registers this phone with
the host's push route, and keeps the endpoint and its keys in the daemon's
secret store. The phone keeps only the daemon's opaque device ID for that host,
in `studio.json`. A new endpoint from the distributor replaces the
subscription on every host that held one.

Each notification is shown in Android's channel for its kind of event (Needs
you, Run finished, Budget cap, Automation, Watch fired, Network block), so a
kind can be muted in Android's own settings. Tapping one opens the host and the
place its link names through the Studio's existing place links. A message for a
host the app no longer knows is dropped without showing anything.

## What it keeps on the phone

The hosts you add by address, the appearance and density you chose, the
Floor's grouping, and one push destination ID per host are kept in
`studio.json`, in the app's own support directory: the package's files
directory, which Android names rather than a home directory
(`…/dev.marshal.app/files`). Uninstalling the app clears them; the daemon is
unaffected, and its own record of where you were is what a fresh install is
offered.

## What is not there yet

- **Firebase Cloud Messaging.** UnifiedPush needs a distributor app
  installed. Notifications that need none are later.
- **Signing in through a browser.** See above: the network admits the app.
- **Running a daemon.** A phone runs no Marshal and starts no agents. That is
  the desktop's job, or a host the daemon keeps a tunnel to.

## Checking it on a phone, before a rollout

The automated suites cover the split, the phone shapes and the back and resume
rules, and a debug APK is built on every pull request that touches `app/`. None
of that draws a real frame on a real device, so the walk-through below is a
**pre-rollout step**, done on a phone joined to the tailnet, before an APK is
handed out:

1. Install the build (`adb install -r build/app/outputs/flutter-apk/app-debug.apk`,
   or the release asset) and open it. It should open on **Add your first host**,
   not on an empty studio.
2. Add the daemon by its `web_url`, named for the machine (for example
   `strix`). The **Check the address** read must show that daemon's version.
3. Open the **Floor**, open an item, and answer a question — one round trip that
   proves the HTTPS transport, the host's stream and a write.
4. Rotate the phone in both orientations, then set the system font scale to
   **130%** and repeat steps 2–3. Any overflow is a kit or screen fix.
5. Send the app to the background and bring it back. The Floor must refresh once
   and the item you had open must still be open; it must not reload.
6. Press back from an item, from Settings, and from the Floor: back goes inside
   the Studio first (item → Settings → Floor) and leaves the app only from the
   Floor.

Record the result with screenshots on the pull request or the release.

## Developing on it

```bash
cd app
flutter pub get
flutter analyze
flutter test                       # includes the phone shapes and the split
flutter run -d <device>            # a device joined to the same network
flutter build apk --debug          # what CI builds on a pull request
```

`.github/workflows/android.yml` builds a debug APK on pull requests that touch
`app/`, so the build cannot rot between releases. It is not a required check.
