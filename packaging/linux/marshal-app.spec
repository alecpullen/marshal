# A bundle packager, not a compiler. The Flutter bundle the `app-linux` job
# builds — with marshal, webbridge and the Studio copied into it by that job's
# tarball step — is what this lays out under /opt, so the .rpm and the .tar.gz
# hold the same bytes. Nothing is compiled here, which is what lets a stock
# `rpmbuild` (Ubuntu's `rpm` package) build it on the runner the tarball
# already uses.
#
#   rpmbuild -bb packaging/linux/marshal-app.spec \
#     --define "app_version 0.9.1" \
#     --define "app_arch x86_64" \
#     --define "bundle $PWD/app/build/linux/x64/release/bundle" \
#     --define "packaging_dir $PWD/packaging/linux" \
#     --define "_topdir $PWD/rpmbuild"

%{!?app_version:%global app_version 0.0.0}
%{!?app_arch:%global app_arch x86_64}
%{!?bundle:%{error:bundle is not set: pass --define "bundle <the Flutter bundle directory>"}}
%{!?packaging_dir:%{error:packaging_dir is not set: pass --define "packaging_dir <packaging/linux>"}}

# No compiler ran, so there is no debuginfo to split out, nothing worth
# stripping, and no shebang to mangle — the one script here is a committed
# file whose shebang is the point. The post-install steps are switched off
# rather than left to a Debian host's version of them.
%global debug_package %{nil}
%global __strip /bin/true
%global __os_install_post %{nil}

%global appdir /opt/marshal-app

Name:           marshal-app
Version:        %{app_version}
Release:        1%{?dist}
Summary:        Marshal: a local coding agent, the daemon it runs on, and the Studio

License:        MIT
URL:            https://github.com/alecpullen/marshal
BuildArch:      %{app_arch}

# What the bundle links, and so what a desktop must have: GTK 3 for the window,
# the Ayatana AppIndicator library tray_manager's plugin links, and xdg-utils
# for the `xdg-open` the tray runs. Fedora's names, because this is the package
# Fedora and its rebuilds install.
#
# AutoReqProv is off on purpose. A Debian host generating dependencies from
# this bundle guesses sonames; the names Fedora resolves a dependency by are
# the four above, and a package that requires two spellings of the same library
# fails to install on the distribution it is for.
AutoReqProv:    no
Requires:       gtk3
Requires:       libayatana-appindicator-gtk3
Requires:       xdg-utils
Requires:       /bin/sh

%description
Marshal is a local coding agent: it understands a repository, edits files,
runs a toolchain, and keeps the project's context across sessions. This
package installs the desktop app, the marshal and webbridge binaries the app
runs its daemon from, and the Studio that daemon serves.

The daemon's systemd user unit is written by `marshal daemon install` — from
the app's menu, or from a terminal. This package declares no service of its
own: the app and a service manager competing for one unit is a support burden
with no upside.

%prep
# Nothing to prepare: the bundle is built and handed to this spec.

%build
# Nothing to build: this package lays out a bundle.

%install
rm -rf %{buildroot}
install -d %{buildroot}%{appdir}
cp -a %{bundle}/. %{buildroot}%{appdir}/

# The rule D2 packaging set, enforced here: both binaries or neither. A
# package whose webbridge is missing installs a daemon that cannot start, and
# that is discovered later, by a person, as a broken install.
for b in marshal webbridge; do
  if [ ! -x "%{buildroot}%{appdir}/bin/$b" ]; then
    echo "the bundle has no executable bin/$b; the app and its daemon ship together or not at all" >&2
    exit 1
  fi
done
if [ ! -f "%{buildroot}%{appdir}/share/marshal/studio/index.html" ]; then
  echo "the bundle has no share/marshal/studio/index.html; the daemon would serve no Studio" >&2
  exit 1
fi

install -d %{buildroot}%{_bindir}
install -m 0755 %{packaging_dir}/marshal-app.sh %{buildroot}%{_bindir}/marshal-app
# The launcher names the install prefix, and rpm cannot substitute into a
# committed file: check the two agree rather than ship a launcher that execs
# nothing.
if ! grep -qF 'exec %{appdir}/marshal_app "$@"' %{buildroot}%{_bindir}/marshal-app; then
  echo "%{packaging_dir}/marshal-app.sh does not exec %{appdir}/marshal_app" >&2
  exit 1
fi

# Beside each other, which is the rule daemon.FindWebbridge applies: it takes
# the webbridge in the directory of the symlink-resolved marshal. Both links
# therefore resolve into /opt/marshal-app/bin, so the unit `marshal daemon
# install` writes names paths under /opt — not a wrapper on PATH that could
# move. A terminal user gets the same two commands the tarball install gives.
ln -s %{appdir}/bin/marshal %{buildroot}%{_bindir}/marshal
ln -s %{appdir}/bin/webbridge %{buildroot}%{_bindir}/webbridge

install -d %{buildroot}%{_datadir}/applications
install -m 0644 %{packaging_dir}/marshal-app.desktop %{buildroot}%{_datadir}/applications/marshal-app.desktop
install -d %{buildroot}%{_datadir}/icons/hicolor
cp -a %{packaging_dir}/icons/hicolor/. %{buildroot}%{_datadir}/icons/hicolor/

%files
%{appdir}
%{_bindir}/marshal-app
%{_bindir}/marshal
%{_bindir}/webbridge
%{_datadir}/applications/marshal-app.desktop
%{_datadir}/icons/hicolor/*/apps/marshal-app.png

# No %changelog: this spec describes one packaging of one release, the version
# comes from the tag on the command line, and a changelog entry invented here
# would name a version nobody built.
