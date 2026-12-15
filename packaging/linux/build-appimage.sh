#!/bin/sh
# Builds the AppImage from the bundle the `app-linux` job built: the same
# bytes the .tar.gz and the .rpm hold, plus the five libraries of the
# AppIndicator stack a base Fedora or Arch install may lack.
#
#   packaging/linux/build-appimage.sh \
#     --bundle app/build/linux/x64/release/bundle \
#     --tag v0.9.1 --out dist
#
# The build host needs squashfs-tools and curl. appimagetool is downloaded at
# the version pinned below and checked against its digest, so a rebuild of one
# tag produces one AppDir rather than whatever "continuous" means today.
set -eu

usage() {
  cat <<'EOF'
usage: build-appimage.sh --bundle DIR [--tag TAG] [--arch ARCH] [--out DIR]

  --bundle DIR   the Flutter bundle holding marshal_app, bin/marshal,
                 bin/webbridge and share/marshal/studio
  --tag TAG      the release tag, used verbatim in the output's name
                 (marshal-app_<TAG>_linux_x64.AppImage)
  --arch ARCH    x86_64 (default); nothing else is pinned
  --out DIR      where the .AppImage is written (default: .)
EOF
}

bundle=""
tag="dev"
arch="x86_64"
out="."

while [ $# -gt 0 ]; do
  case "$1" in
    --bundle) bundle=${2:?--bundle needs a directory}; shift 2 ;;
    --tag) tag=${2:?--tag needs a value}; shift 2 ;;
    --arch) arch=${2:?--arch needs a value}; shift 2 ;;
    --out) out=${2:?--out needs a directory}; shift 2 ;;
    -h | --help) usage; exit 0 ;;
    *) echo "build-appimage.sh: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

if [ -z "$bundle" ]; then
  echo "build-appimage.sh: --bundle is required" >&2
  usage >&2
  exit 2
fi
if [ ! -d "$bundle" ]; then
  echo "build-appimage.sh: no bundle at $bundle" >&2
  exit 1
fi

here=$(cd "$(dirname "$0")" && pwd)

# The bundle is only usable if both binaries and the Studio are in it: an
# AppImage missing webbridge runs a daemon that cannot start, and one missing
# the Studio serves a page telling the person to build it.
for binary in marshal_app bin/marshal bin/webbridge; do
  if [ ! -x "$bundle/$binary" ]; then
    echo "build-appimage.sh: $bundle/$binary is missing or not executable" >&2
    exit 1
  fi
done
if [ ! -f "$bundle/share/marshal/studio/index.html" ]; then
  echo "build-appimage.sh: $bundle/share/marshal/studio/index.html is missing" >&2
  exit 1
fi

if ! command -v mksquashfs >/dev/null 2>&1; then
  echo "build-appimage.sh: mksquashfs is missing; install squashfs-tools" >&2
  exit 2
fi

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# The bundle becomes AppDir/usr. That keeps the shape the app and the daemon
# resolve their neighbours from — <exe dir>/bin/marshal, <exe dir>/../share/
# marshal/studio — because the Flutter binary sits at usr/ and both of those
# are one level below it, exactly as in the tarball.
appdir="$work/Marshal.AppDir"
install -d "$appdir/usr"
cp -a "$bundle"/. "$appdir/usr"/

# appimagetool wants the desktop file's Exec to name something in the image.
# The committed entry says `marshal-app` because that is the .rpm's launcher on
# PATH; inside the image the entry point is this binary. The link gives both
# names one target, so a file manager that reads the AppDir sees the same app.
ln -s ../marshal_app "$appdir/usr/bin/marshal_app"
sed 's|^Exec=.*|Exec=marshal_app|' "$here/marshal-app.desktop" >"$appdir/marshal-app.desktop"
install -d "$appdir/usr/share/applications"
install -m 0644 "$appdir/marshal-app.desktop" "$appdir/usr/share/applications/marshal-app.desktop"

install -d "$appdir/usr/share/icons"
cp -a "$here/icons/hicolor" "$appdir/usr/share/icons/hicolor"
# appimagetool reads the icon from the AppDir root, and .DirIcon is what a file
# manager shows for the directory itself.
install -m 0644 "$here/icons/hicolor/256x256/apps/marshal-app.png" "$appdir/marshal-app.png"
ln -s marshal-app.png "$appdir/.DirIcon"

install -m 0755 "$here/AppRun" "$appdir/AppRun"

# The AppIndicator library is the one runtime piece a base Fedora or Arch
# install does not have: GTK 3 is everywhere, but nothing pulls
# libayatana-appindicator3 in. It and its own dependencies (libayatana-
# indicator3, libdbusmenu-gtk3, libdbusmenu-glib) ship beside the Flutter
# libraries, which is where AppRun puts them on the search path.
plugin=$(find "$appdir/usr/lib" -maxdepth 1 -name '*tray_manager*.so' -print -quit 2>/dev/null || true)
if [ -z "$plugin" ]; then
  echo "build-appimage.sh: no tray_manager plugin in $appdir/usr/lib; is this a Flutter Linux bundle?" >&2
  exit 1
fi
libdir="$appdir/usr/lib/marshal-app"
install -d "$libdir"
# The plugin links the Flutter engine, which is in this AppDir and nowhere on
# the build host's search path. Asking ldd without usr/lib reports
# `libflutter_linux_gtk.so => not found` for every real bundle and aborts a
# build that is in fact complete, so the AppDir's own libraries are what the
# copy loop and the check below resolve against.
for lib in $(LD_LIBRARY_PATH="$appdir/usr/lib" ldd "$plugin" | awk '{print $3}'); do
  case "$(basename "$lib")" in
    libayatana-* | libdbusmenu-*) cp -L "$lib" "$libdir/" ;;
  esac
done
if ! ls "$libdir" | grep -q '^libayatana-appindicator3\.so'; then
  echo "build-appimage.sh: the build host has no libayatana-appindicator3; install libayatana-appindicator3-dev" >&2
  exit 1
fi
# Checked once the image holds what it will ship: usr/lib for the Flutter
# engine, usr/lib/marshal-app for the indicator stack. A library that is
# neither in the image nor on a base Fedora or Arch install is the failure
# this check exists for.
if LD_LIBRARY_PATH="$appdir/usr/lib:$libdir" ldd "$plugin" | grep -q 'not found'; then
  echo "build-appimage.sh: $plugin has unresolved dependencies:" >&2
  LD_LIBRARY_PATH="$appdir/usr/lib:$libdir" ldd "$plugin" | grep 'not found' >&2
  exit 1
fi

# Pinned: a floating tag means a release builds with a tool nobody chose.
# APPIMAGETOOL overrides the pin for an architecture or a host this script has
# no digest for; it is checked first, because the pin is what a caller is
# escaping by setting it.
if [ -n "${APPIMAGETOOL:-}" ]; then
  tool=$APPIMAGETOOL
  if [ ! -x "$tool" ]; then
    echo "build-appimage.sh: APPIMAGETOOL=$tool is not an executable file" >&2
    exit 2
  fi
else
  case "$arch" in
    x86_64)
      appimagetool_version=1.9.1
      appimagetool_sha256=ed4ce84f0d9caff66f50bcca6ff6f35aae54ce8135408b3fa33abfc3cb384eb0
      ;;
    *)
      echo "build-appimage.sh: no pinned appimagetool for $arch; pass APPIMAGETOOL=/path/to/appimagetool" >&2
      exit 2
      ;;
  esac
  tool="$work/appimagetool"
  curl -fsSL -o "$tool" \
    "https://github.com/AppImage/appimagetool/releases/download/${appimagetool_version}/appimagetool-${arch}.AppImage"
  chmod 755 "$tool"
  echo "$appimagetool_sha256  $tool" | sha256sum -c -
fi

mkdir -p "$out"
out=$(cd "$out" && pwd)
case "$arch" in
  x86_64) target="$out/marshal-app_${tag}_linux_x64.AppImage" ;;
  aarch64 | arm64) target="$out/marshal-app_${tag}_linux_arm64.AppImage" ;;
  *) target="$out/marshal-app_${tag}_linux_${arch}.AppImage" ;;
esac

# APPIMAGE_EXTRACT_AND_RUN is how the tool runs where FUSE is absent, which is
# every CI container. --no-appstream keeps it from asking appstreamcli for a
# catalogue this repository does not have.
ARCH="$arch" APPIMAGE_EXTRACT_AND_RUN=1 "$tool" --no-appstream "$appdir" "$target"

echo "$target"
