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
(from `d1-install-hardening`) offers to enable linger so it survives a logout.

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
`status=203/EXEC`). `daemon uninstall` also asks whether to keep the data
directory.

What is left behind: `~/.config/marshal` (config, trust store, fleet.toml),
`~/.local/share/marshal` (sessions, indexes, logs) and `~/projects` if projects
were created there. Delete them by hand; `marshal daemon uninstall` prints the
paths.

## The AppImage

### Run

```bash
chmod +x marshal-app_v0.9.1_linux_x64.AppImage
./marshal-app_v0.9.1_linux_x64.AppImage
```

Nothing is installed and nothing needs root. The runtime mounts the image under
`/tmp/.mount_marshal*` for the life of the process; the tray icon appears, and
*Open Studio* opens the window.

The image carries the Ayatana AppIndicator library and its two dependencies,
because a base Fedora or Arch install does not have them — GTK 3 it does, so
GTK is taken from the distribution.

### Run here: installing the daemon from the AppImage

*Install Marshal Daemon…* works, with one visible difference: the app first
copies `marshal` and `webbridge` to `~/.local/bin` and installs from those
copies, and a desktop notification says so.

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

- Upgrading the AppImage does not update `~/.local/bin`. Choose *Install Marshal
  Daemon…* again to refresh the copies; that reinstalls the unit in place.
- `~/.local/bin/marshal` is then a real install of that release, and the AppImage
  and a terminal `marshal` may be different versions until you do. `marshal
  --version` says which.
- Uninstalling is `~/.local/bin/marshal daemon uninstall` and deleting the
  AppImage. The copies in `~/.local/bin` stay unless you remove them; they are
  ordinary files, not a package's.

### Connect instead

Nothing is copied when the app never installs a daemon: the binaries are only
needed to run one, and *Install Marshal Daemon…* is the only action that copies
them. Reaching a daemon elsewhere — design D3's *connect* — is the tray's other
mode and arrives with the native apps programme's plan 2, *Desktop: run here or
connect*; this packaging does not depend on it either way, because a client-only
app copies nothing and leaves only its own preferences beside the daemon's
config in `~/.config/marshal`.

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

## What was verified, and what was not

Verified in the repository:

- `packaging/linux/build-appimage.sh` assembles the AppDir against a stub bundle
  (`marshal_app`, `bin/marshal`, `bin/webbridge`, a Studio `index.html` and a
  tray plugin whose `ldd` output names the AppIndicator stack): the desktop
  file's `Exec` lands as `Exec=marshal_app`, a symlinked `usr/bin/marshal_app`
  resolves to the bundle's own binary at `usr/marshal_app` — which is what makes
  `bin/` and `share/` resolve as they do in the tarball — all eight hicolor
  sizes and `.DirIcon` are in place, and the four AppIndicator libraries are
  copied into `usr/lib/marshal-app`.
- `app/test/daemon_cli_test.dart` pins the AppImage install: the copies land in
  `~/.local/bin` and are executable, `daemon install` runs from the copy with
  the menu's arguments, and a bundle with no `bin/marshal` refuses instead of
  installing from the mount.
- The icon set is generated from the app's 1024px master at 16…512, the sizes
  the hicolor theme asks for.
- `.github/workflows/release.yaml` parses, and its `app-linux` job builds the
  `.rpm` and the AppImage from the one bundle and uploads both.

Not verified here, and needed before this is called done:

- An `.rpm` built by the release job installed on Fedora with `dnf`, choosing
  *run here*, confirming the systemd user unit survives a logout and the tray
  shows the daemon. `rpmbuild` is not installed on the machine these files were
  written on, so the spec has not been through a real build.
- The AppImage run on Arch, choosing *connect* against a remote daemon and then
  *run here*, and the copies in `~/.local/bin` being what the unit names.
- A pre-release tag run of the release job, which is what builds either package
  for the first time.
