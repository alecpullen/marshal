# Native apps 5: Linux packages, .rpm and AppImage

**Goal**: each release ships the Linux desktop app as an `.rpm` and as an AppImage, beside today's tarball. Both install the app with `marshal`, `webbridge` and the Studio it serves, and both run in either of plan 2's modes.

**Base**: `6a4ae292f`. **Design**: [Native apps](../design.md), D5.

**Scope and assumptions**: the `app-linux` job in `.github/workflows/release.yaml`, packaging files under a new `packaging/linux/`, and `docs/distribution/`. The tarball job already builds the Flutter bundle on Ubuntu with the GTK and AppIndicator headers, and copies `marshal`, `webbridge` and `share` from the release archive into it (D2 packaging's rule: both binaries or neither). The test machines are Fedora and Arch. There is no `.deb` and no Flatpak.

## Task 1: the .rpm

**Files**: an rpm spec under `packaging/linux/`, the release job, and a desktop entry and icon.

- [ ] Package the same bundle the tarball holds, under `/opt/marshal-app/`, with a `marshal-app` launcher on `PATH`, a `.desktop` entry, and the icon at the sizes the freedesktop icon theme expects.
- [ ] Put `marshal` and `webbridge` where `marshal daemon install` finds them. Check `daemon.FindWebbridge` and follow the rule it applies, rather than adding a path.
- [ ] Declare the runtime libraries the bundle links (GTK 3 and the Ayatana AppIndicator library) as dependencies, by their Fedora names.
- [ ] Build it in CI with a tool that runs on the existing Ubuntu runner, so the job gains no new runner. Attach it to the release.

## Task 2: the AppImage

**Files**: the AppImage recipe under `packaging/linux/` and the release job.

- [ ] Build the AppImage from the same bundle, with the desktop entry and icon inside it and the libraries a base Arch or Fedora install may lack bundled.
- [ ] A daemon installed from inside an AppImage must not point at the AppImage's temporary mount. *Run here* copies `marshal` and `webbridge` to `~/.local/bin` before `marshal daemon install`, and says so in the first-run text. Check what `marshal daemon install` writes into the systemd user unit and make the paths in it stable.
- [ ] Attach it to the release.

## Task 3: prove it on both machines

**Files**: `docs/distribution/linux-packages.md`.

- [ ] On Fedora, install the `.rpm` with `dnf`, choose *run here*, and confirm that the daemon runs as a systemd user service, survives a logout, and the app's tray shows it. Uninstall and confirm what is left behind.
- [ ] On Arch, run the AppImage, choose *connect* against strix, then *run here*, and confirm the same.
- [ ] Write `docs/distribution/linux-packages.md` with the install, upgrade and uninstall steps for both packages, and what a desktop without AppIndicator support shows.

## Verify

- The release workflow builds both packages on a tag. Run it against a pre-release tag first.
- Record the Fedora and Arch runs in the pull request.
- Commit each task separately.
