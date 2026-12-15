# Linux packages: the .rpm and the AppImage

Status: implemented 2026-12-14. Part of the native apps programme (D5: Linux
ships as an `.rpm` and an AppImage beside the tarball). The packaging files are
in `packaging/linux/` and the release job that builds them is `app-linux` in
`.github/workflows/release.yaml`; the packaging rule they keep is
[D2 packaging](d2-packaging.md)'s.

Each release attaches three Linux artifacts, all holding the same bundle:

| Artifact | For |
|---|---|
| `marshal-app_<tag>_linux_x64.tar.gz` | any distribution, unpacked anywhere |
| `marshal-app-<version>-1.<arch>.rpm` | Fedora and its rebuilds |
| `marshal-app_<tag>_linux_x64.AppImage` | any distribution, no install |

All three contain the desktop app (`marshal_app`), the two daemon binaries
(`bin/marshal`, `bin/webbridge`) and the Studio (`share/marshal/studio`). D2
packaging's rule holds in every one of them: both daemon binaries or neither,
because `marshal daemon install` writes a unit around `webbridge` and a package
that installed only `marshal` would produce a service that never starts.

## The .rpm

### Install

```bash
sudo dnf install ./marshal-app-0.9.1-1.x86_64.rpm
```

`dnf` pulls in `gtk3`, `libayatana-appindicator-gtk3` and `xdg-utils`, which is
what the bundle links and needs at runtime. The package installs:

```
/opt/marshal-app/                     the bundle, unchanged
/opt/marshal-app/marshal_app          the app
/opt/marshal-app/bin/marshal          the daemon's CLI
/opt/marshal-app/bin/webbridge        the daemon itself
/opt/marshal-app/share/marshal/studio the Studio the daemon serves
/usr/bin/marshal-app                  launcher on PATH
/usr/bin/marshal -> /opt/marshal-app/bin/marshal
/usr/bin/webbridge -> /opt/marshal-app/bin/webbridge
/usr/share/applications/marshal-app.desktop
/usr/share/icons/hicolor/*/apps/marshal-app.png
```

The two symlinks are how `marshal daemon install` finds its neighbour.
`daemon.FindWebbridge` takes the `webbridge` in the directory of the
symlink-resolved `marshal`, so both links resolve into `/opt/marshal-app/bin`
and the systemd user unit names stable paths under `/opt` rather than whatever
was on `PATH` at the time.

The package declares no service. Starting the daemon is a choice, and it is the
app's: *Install Marshal Daemon…* in the tray menu, or

```bash
marshal daemon install
```

which writes `~/.config/systemd/user/marshal-daemon.service`, enables it, and
(from `d1-install-hardening`) enables linger so it survives a logout — opt out
with `--no-linger`.

### Upgrade

```bash
sudo dnf upgrade ./marshal-app-0.9.2-1.x86_64.rpm
```

An upgrade replaces `/opt/marshal-app` and leaves `~/.config/marshal`,
`~/.local/share/marshal` and the installed unit alone. The unit names paths,
not versions, so it keeps pointing at the same two binaries — which are now the
new ones. **Restart the daemon to run them:**

```bash
marshal daemon restart
```

`marshal daemon status` reports the running daemon's version beside the
binary's, so the two disagreeing after an upgrade is visible rather than
guessed.

### Uninstall

```bash
marshal daemon uninstall   # first: removes the unit
sudo dnf remove marshal-app
```

Order matters. The unit `ExecStart`s `/opt/marshal-app/bin/webbridge`; removing
the package first leaves a unit that fails at every login (systemd reports it as
`status=203/EXEC`).

`daemon uninstall` never deletes data. It stops and disables the service,
removes the unit, and keeps the data directory, reporting one line —

```
uninstalled; data kept in /home/you/.local/share/marshal/daemon
```

— plus, when linger is on, `linger: left enabled (per user, not per unit)`. There
is no prompt, and nothing else is printed.

What is left behind, to delete by hand: `~/.config/marshal` (config, trust
store, `fleet.toml`), `~/.local/share/marshal` (sessions, indexes, the daemon's
log; the line above names its `daemon/` subdirectory) and `~/projects` if
projects were created there. Only the data directory is named in the output; the
other two are not printed for you.

## The AppImage

### Run

```bash
chmod +x marshal-app_v0.9.1_linux_x64.AppImage
./marshal-app_v0.9.1_linux_x64.AppImage
```

Nothing is installed and nothing needs root. For the life of the process the
runtime mounts the image under a temporary directory of its own making —
`/tmp/.mount_*`, whose suffix comes from the image's file name — and unmounts it
when the app exits; the tray icon appears, and *Open Studio* opens the window.

The image carries the AppIndicator stack a base Fedora or Arch install does not
have — `libayatana-appindicator3`, `libayatana-indicator3`,
`libayatana-ido3-0.4`, `libdbusmenu-gtk3` and `libdbusmenu-glib`, the last three
because the first links them — since nothing pulls the indicator stack in. GTK 3
it does have, so GTK is taken from the distribution.

### Run here: installing the daemon from the AppImage

*Install Marshal Daemon…* works, with one visible difference: the app first
copies `marshal` and `webbridge` to `~/.local/bin` and installs from those
copies, and the daemon's log says so — *Open Log…* shows it. The first-run
screen's *On this machine* box says the copy happens; the pinned tray plugin
has no notification API, so nothing pops up.

That copy is not tidiness. `marshal daemon install` writes the *resolved* paths
of the binaries it was run from into `marshal-daemon.service`, and a path inside
the AppImage is `/tmp/.mount_…`, which stops existing when the app exits. A unit
written from the mount installs successfully and then fails at every login, with
no visible reason. Installing the copies makes the paths stable:

```
ExecStart="/home/you/.local/bin/webbridge" …
```

`~/.local/bin` is also where `scripts/install.sh` puts the binaries, so a
machine that later switches from the AppImage to the tarball finds its daemon
where it left it.

Consequences worth knowing:

- Upgrading the AppImage does not update `~/.local/bin`. While the service is
  installed the menu offers *Update Marshal Daemon…* — the install action under
  another name — which copies the new image's binaries over the old ones and
  reinstalls the unit in place. Nothing else refreshes them: the item is absent
  when no service is installed, because then *Install Marshal Daemon…* is the
  one that copies.
- `~/.local/bin/marshal` is then a real install of that release, and the AppImage
  and a terminal `marshal` may be different versions until you do. `marshal
  --version` says which.
- On a machine that also has the `.rpm` installed, *run here* from the AppImage
  points the unit at `~/.local/bin` rather than `/opt/marshal-app/bin`, so a
  later `dnf upgrade` alone will not change which daemon runs. Pick one package
  per machine.
- Uninstalling is `~/.local/bin/marshal daemon uninstall` and deleting the
  AppImage. The copies in `~/.local/bin` stay unless you remove them; they are
  ordinary files, not a package's.

### Connect instead

Nothing is copied when the app never installs a daemon: the binaries are only
needed to run one, and *Install Marshal Daemon…* is the only action that copies
them. Reaching a daemon elsewhere — design D3's *connect* — is the tray's other
mode (the first-run screen's *Somewhere else* box, and the tray menu that offers
no daemon command); this packaging does not depend on it either way, because a
client-only app copies nothing and leaves only its own preferences beside the
daemon's config in `~/.config/marshal`.

## A desktop with no AppIndicator host

The tray needs a StatusNotifier host: KDE, XFCE with the plugin, or GNOME with
the AppIndicator extension. On a bare GNOME session — the default Fedora
Workstation and a stock Arch GNOME install — the app starts, no icon appears,
and **no window opens either**: the window is shown by the tray's *Open Studio*,
not at launch (`app/linux/runner/my_application.cc`). Nothing reports an error,
because from the toolkit's point of view there is no tray to draw into, so the
app is running and has nothing to draw with.

What still works: the daemon. `marshal daemon install` and `marshal daemon
status` from a terminal are the way to install and watch the service, `marshal`
alone is the TUI, and the Studio is reachable in a browser once the daemon's web
listener is published (`[daemon] web_listen`).

What does not: every menu action, *Open Studio* included. Install, start, stop,
open-log and quit live in the tray, so on a hostless desktop they are the
`marshal daemon …` subcommands instead. If a window is what you need there,
launch the app from a session that has a host, or open the Studio in a browser.

The AppImage prints nothing when the indicator cannot attach; the tell is that
nothing appeared at all. `libayatana-appindicator3` being present is not the
same as a host being present — the library is in the image either way.

With a host present the menu under the icon is the app's own, built by
`menuFor` (`app/lib/src/menu/model.dart`). Until this round it was not, on any
Linux desktop: `RenderHost._ensureIcon` awaited `trayManager.setToolTip` before
setting the menu, and the pinned plugin (tray_manager 0.5.3) implements
`setIcon`, `setTitle` and `setContextMenu` on Linux and nothing else. So every
Linux start threw `MissingPluginException`, the menu was never set, and because
the exception escaped `TrayApp.start()` the five-second status poll never
began either — an icon with nothing under it, and a state line that never
changed. The tooltip is now what it always was, decoration: the renderer
survives its absence, and `app/test/menu_render_test.dart` holds the menu to
being set on a platform that refuses the tooltip.

## What was verified, and what was not

Verified against real tooling on a Fedora 44 host, in rootless containers:

- **The `.rpm` builds.** A real `rpmbuild -bb packaging/linux/marshal-app.spec`
  with `--define "app_version 0.9.1"` produced
  `marshal-app-0.9.1-1.fc44.x86_64.rpm`. Its `%install` checks passed — both
  binaries present, the Studio present, and the launcher's `exec` line naming
  `/opt/marshal-app/marshal_app`.
- **`dnf` resolves its dependencies.** `dnf install` on a fresh Fedora 44 pulled
  `gtk3`, `libayatana-appindicator-gtk3` and `xdg-utils`; the package's own
  `Requires` are exactly those three plus `/bin/sh`. Every documented path
  landed: the eight hicolor icons, the desktop entry, the launcher, and the two
  symlinks. `desktop-file-validate` reports the entry clean.
- **`FindWebbridge`'s rule holds.** `/usr/bin/marshal` resolves to
  `/opt/marshal-app/bin/marshal`, `webbridge` sits beside it, and
  `../share/marshal/studio` beside that.
- **The unit names stable paths.** `marshal daemon install` run from the
  packaged layout wrote
  `ExecStart="/opt/marshal-app/bin/webbridge" … --marshal-bin "/opt/marshal-app/bin/marshal"`.
  Run from `~/.local/bin` — the AppImage's route — it wrote those copies
  instead, and the unit contains **no `/tmp/` or `.mount_` path at all**. That
  is the failure this packaging exists to prevent.
- **The daemon runs from the package and answers.** `webbridge` from
  `/opt/marshal-app/bin` started, created its socket, and `marshal daemon status`
  reported `daemon: version dev+dad56f1a39d4 … studio:
  /opt/marshal-app/share/marshal/studio`.
- **Linger is a default, not a prompt.** A plain `marshal daemon install` calls
  `loginctl enable-linger` and prints `linger: enabled`; `--no-linger` calls
  nothing and prints `linger: left off (--no-linger)`.
- **Uninstall leaves nothing of the package.** `marshal daemon uninstall` printed
  `uninstalled; data kept in …/.local/share/marshal/daemon`, removed the unit and
  kept the data. `dnf remove marshal-app` then deleted `/opt/marshal-app`, both
  symlinks, the launcher, the desktop entry and all eight icons — no leftovers.
- **The AppImage builds with the pinned tool.** `build-appimage.sh` downloaded
  appimagetool 1.9.1, checked it against
  `ed4ce84f…384eb0`, and produced `marshal-app_v0.9.1_linux_x64.AppImage`. Its
  payload holds `AppRun`, `.DirIcon` → `marshal-app.png`, the desktop entry with
  `Exec=marshal_app`, all eight hicolor sizes, `bin/marshal`, `bin/webbridge`,
  `share/marshal/studio/index.html`, and five bundled libraries:
  `libayatana-appindicator3`, `libayatana-indicator3`, `libayatana-ido3-0.4`,
  `libdbusmenu-gtk3` and `libdbusmenu-glib`.
- **The bundle is what makes it work on Arch.** On a base Arch image with `gtk3`
  but no AppIndicator package, the tray plugin's `ldd` reports
  `libayatana-appindicator3.so.1 => not found`; with the image's
  `usr/lib/marshal-app` on the path, as `AppRun` sets it, **zero** libraries are
  unresolved. GTK is taken from the distribution and resolves either way.
- **The packaged app registers a tray item.** The bundle built as the release
  job builds it — the Flutter Linux bundle, `bin/marshal`, `bin/webbridge` —
  was started under Xvfb with a session bus and a `StatusNotifierWatcher`
  standing in for a panel. It registered
  `/org/ayatana/NotificationItem/<id>` as an `Active` item whose `IconName` is
  `assets/tray.png` and whose title is `dev.marshal.marshal_app`, on every
  status poll. That is the registration a panel draws the icon from.
- **The menu under that icon is the app's, and choosing an entry acts.** The
  stand-in panel also reads `com.canonical.dbusmenu`, which is the interface a
  panel draws its menu from and the one round 5's probe failed to reach: the
  item is exported on the app's *unique* connection name, so a probe that dials
  the well-known `org.kde.StatusNotifierItem-<pid>-1` finds nothing. Read that
  way, the menu is `Open Studio`, `Marshal — not installed`, `Open Fleet…`,
  `Install Marshal Daemon…`, `Open Log…`, `Launch at Login`, `Quit` — the
  entries `menuFor` built. Sending `Event` for `Install Marshal Daemon…`, which
  is what a panel sends when an entry is chosen, ran `marshal daemon install`:
  `systemctl --user daemon-reload`, `enable --now`, `restart`, and
  `loginctl enable-linger`, with
  `~/.config/systemd/user/marshal-daemon.service` written as
  `ExecStart="/opt/marshal-app/bin/webbridge" … --marshal-bin
  "/opt/marshal-app/bin/marshal"`. The menu then read
  `Marshal — daemon not answering` with `Stop Daemon`, and a second click on
  `Stop Daemon` moved it to `Marshal — daemon stopped` with `Start Daemon`.
  That is *run here*, chosen through the tray and observed after each click.
- **The AppImage does the same on a base Arch install.** Run from the image on
  an Arch system with `gtk3` and no AppIndicator package — extracted and run,
  because a container has no FUSE, which is the runtime's own
  `APPIMAGE_EXTRACT_AND_RUN` path — the item registered: the bundled stack
  resolving where the system has none. The same panel read the menu back.
  Choosing `Install Marshal Daemon…` copied `marshal` and
  `webbridge` to `~/.local/bin`, wrote a unit naming
  `…/.local/bin/webbridge` and `--marshal-bin …/.local/bin/marshal`, and left no
  `/tmp/` or `.mount_` path in it. The menu then offered
  `Update Marshal Daemon…` and `Stop Daemon`: the AppImage branch, because the
  app knew where it was running from.
- **The AppImage recipe could not have built in CI before this round.** Its
  dependency check ran `ldd` on the tray plugin without the AppDir's own
  `usr/lib` on the search path, so the plugin's link to the bundled
  `libflutter_linux_gtk.so` read as unresolved and the build aborted — every
  real bundle would have failed the `app-linux` job with
  `libflutter_linux_gtk.so => not found`. `packaging/linux/build-appimage.sh`
  now resolves against `usr/lib` and `usr/lib/marshal-app`, and checks for
  genuinely missing libraries after the indicator stack is copied in.

Still unverified, and each needs something this repository cannot supply:

- **A pointer in a real panel.** The entry was chosen with `com.canonical.dbusmenu`'s
  `Event`, the protocol a panel's menu sends, so the app-side path is proven
  end to end; what is not is a GTK panel drawing the icon and a person clicking
  it. Reading back the menu also showed the export sends only `label` for an
  entry, so the menu's `enabled` flag could not be read from it either way — the
  click working is the evidence that the entries are live.
- **Surviving a logout on Fedora.** Linger is verified to be enabled and the
  unit to be written with stable paths, but neither container has user systemd
  or a login manager, so no real logout ran. The `systemctl` and `loginctl`
  answers came from stubs that record the calls and report a state. What real
  logind did show, on a Fedora 44 host: with `Linger=yes`, a
  `marshal-daemon.service` stayed `active (running)` with `NRestarts=0` while
  the user's only login session was already dead — its leader pid gone, the
  session and the user both in `State=closing`. That is the linger mechanism
  working, which is what makes a logout survivable; it is not the packaged
  install surviving one, because that host's unit comes from a developer
  install, `/opt/marshal-app` was never installed there, and installing it
  would have restarted the very unit hosting the check.
- **The Arch run with *connect***. *Connect* exists in this tree (the first-run
  screen's *Somewhere else* box and the tray's connect menu), but the Arch
  container had no remote Marshal to reach, so only the *run here* half was
  exercised; the remote-daemon half is unproven.
- **A pre-release tag run of the release job.** Building a tag requires pushing
  one; this work was forbidden from pushing. The two builds were therefore
  driven by hand with the same arguments the job uses, which is what the results
  above come from.

Recorded honestly rather than claimed: the package, its dependencies, its paths,
its unit, its payload and the tray menu's actions are proven through a stand-in
panel; the pointer and the session-manager halves of the same flows are not.
