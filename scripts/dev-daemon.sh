#!/usr/bin/env bash
#
# scripts/dev-daemon.sh — put this checkout's build in front of the local
# daemon, without cutting a release.
#
# The unit pins binary *paths*, not contents: `marshal daemon install` resolves
# ./marshal and the webbridge beside it once, and systemd/launchd re-executes
# whatever sits at those paths. A rebuild in place therefore publishes itself
# the moment it lands, and a restart ends whatever the daemon is doing. The
# normal update no longer does either.
#
# It stages instead. The helper asks the daemon that is actually running what
# it is, builds into a scratch directory outside every watched path, signs the
# copies on a Mac, and hands them to `marshal daemon stage --from DIR`, which
# verifies both and keeps them in the instance's private state. One request,
# `marshal daemon restart --drain --target PAIR_ID` for exactly the pair the
# staging receipt named, then asks the daemon to activate that pair once the
# work it is doing has finished. Nothing under the checkout is replaced, so a
# half-written build cannot be exec'd by a service restart, and the request is
# the daemon's: closing this shell, or losing the connection, does not withdraw
# it, and this helper never sends the withdrawal.
#
#   scripts/dev-daemon.sh                 # build, stage, request a drain, print status
#   scripts/dev-daemon.sh --studio        # also build the Studio into share/marshal/studio
#   scripts/dev-daemon.sh --no-build      # stage the binaries already on disk, then drain
#   scripts/dev-daemon.sh --no-restart    # build and stage only; no drain is requested
#   scripts/dev-daemon.sh --install       # the first install, on a host with no unit
#   scripts/dev-daemon.sh --adopt         # first adoption of an installed unit the staged route cannot update
#   scripts/dev-daemon.sh --status        # print status; build, stage and restart nothing
#   scripts/dev-daemon.sh --dev-image     # also refresh the agent image from the staged marshal
#   scripts/dev-daemon.sh --agent-image   # also rebuild the container agent image (slow)
#
#   --studio         build the Studio, then publish it where the running daemon
#                    serves it. The daemon reads those files on each request, so
#                    a Studio-only change needs `--studio --no-build
#                    --no-restart`: no relink, no stage, no restart, and that one
#                    invocation is safe even while the daemon is silent
#   --timeout SECS   how long to wait for the daemon to answer (default 20)
#   --force          install even though a location variable points outside $HOME
#   -h, --help       this text
#
# A daemon that is not answering, or one that answers without durable restarts,
# is not updated at all: the helper says why and leaves every watched artifact
# alone. Replacing the binaries such a process would re-exec, or restarting it,
# is exactly the unattended restart the drain exists to avoid. The first update
# of a host in that state is the explicit adoption procedure in
# docs/daemon/durable-restart-first-adoption.md, run by an operator in a window
# they chose: stage a candidate, then `marshal daemon install --adopt-generation`.
# `--install` is refused for the same reason whenever a unit is already there.
#
# `--adopt` is the operator saying that window is now. It performs the same
# three steps for a unit the staged route cannot update — installed but silent,
# or answering without durable restarts: build into a scratch directory outside
# every watched path, stage the pair, then run
# `marshal daemon install --adopt-generation` as the one planned service
# transition. Without --adopt the same state is still refused, and every
# watched artifact stays untouched.
#
# The browser Studio is this daemon's web listener, set with `[daemon]
# web_listen`: the daemon serves share/marshal/studio from that address on each
# request, and `marshal studio` opens it. There is no second service and no
# second unit — this script only ever touches marshal-daemon.
#
# The Studio is a Flutter build, so --studio needs a Flutter toolchain, and its
# files are a second artifact beside the two binaries. It is built into
# share/marshal/studio, which is where the daemon looks for it: beside the
# binaries, and under the prefix for an installed one. --studio finds the
# toolchain as `flutter` on PATH, or through fvm — `fvm flutter`, which is how
# a version-managed machine installs Flutter without putting it on PATH — and
# FLUTTER names the command outright for anything else.
#
# A daemon started from another checkout — the main checkout, when this deploy
# runs from a worktree — serves that checkout's Studio, not this one's, so the
# build would land where nothing reads it. --studio asks the running daemon
# which directory it serves (`daemon.studioDir`, else the unit's --studio-dir as
# the status mirrors it) and, when that is a different path, replaces its
# contents with this build, keeping the copy it replaced beside it under a dated
# name. The paths are printed, the previous copy's only when there was one. A
# daemon that does not answer, or one that names no directory, leaves the build
# where it was made and says so — and asking takes this checkout's own ./marshal,
# so a worktree that has never been built cannot ask at all.
#
# The agent image is a third: an agent inside a container runs the marshal
# baked into the image, not this checkout's, so a host rebuild does not reach
# it.
#
#   --dev-image   builds build/Dockerfile.dev, which COPYs the host-built
#                 ./marshal into a base matching this machine's release. The
#                 copy makes it seconds, and it is tagged :latest, which is what
#                 a source build's default project settings resolve to — this is
#                 the one to use on the dev loop.
#   --agent-image builds build/Dockerfile, which compiles marshal in a golang
#                 builder stage. Portable, publishable, and slow: it recompiles
#                 the module and runs on the release base, whose glibc this host
#                 cannot link against.
#
# The status every run ends with says when the image is missing or older than
# ./marshal, and names the origins another machine can reach the web listener
# on.
#
# Nothing here restarts the service, and that is structural rather than a
# promise: every host that has a unit takes the staged route, and one whose
# daemon is installed but silent stops the run, so the first install is the
# only service transition this script can perform. The daemon activates a
# staged pair itself when the work depending on the old build has finished,
# which is why an update no longer ends running turns. Nothing here watches the
# tree — an automatic trigger would land mid-turn — so run it between turns.
#
# `go build ./cmd/marshal ./cmd/webbridge` without -o only type-checks the two
# mains and writes nothing; `-o .` is what puts both binaries in the repo root,
# which is the path the unit holds. CGO is required: tree-sitter
# (internal/repo/symbols.go) links a C library.
#
# On a Mac the two binaries are signed after the build, when this machine has a
# development identity in ~/Library/Keychains/marshal-dev.keychain-db: macOS
# grants keychain access to a *program*, and an unsigned rebuild is a new one
# every time, so the dialog returns on every rebuild. `scripts/dev-sign.sh
# setup` makes that identity once, by hand — this script never runs it. A
# signing failure is a warning: the build is kept, and the keychain will ask.
#
# One thing this cannot prove on its own: two `+dirty` builds of the same
# commit share a version string, so `daemon status` cannot tell them apart.
# The daemon's "started" time is what proves the restart happened; the version
# line moves on commit.

set -euo pipefail

# -P: the physical path, so it matches what the unit holds even from a
# symlinked checkout.
repo_root=$(cd -P "$(dirname "$0")/.." && pwd -P)
cd "$repo_root"

build=1
studio=0
restart=1
install=0
adopt=0
force=0
status=0
timeout=20
agent_image=0
dev_image=0

# flutter_cmd is the command --studio runs, filled by flutter_ready: `flutter`,
# `fvm flutter`, or whatever FLUTTER names.
flutter_cmd=()

# agent_image_ref is the tag the daemon resolves for a source build: a dev
# version has no published tag to pin to, so defaultAgentImageFor answers
# :latest. Both image builds tag this, so a project's default agent settings
# resolve to whatever was built here.
agent_image_ref=ghcr.io/marshal/agent:latest

# runtime is the container runtime the image flags need, empty when neither is
# installed: without one there is no image to build and nothing to report on.
runtime=$(command -v podman || command -v docker || true)

# usage prints the header comment: every leading `#` line after the shebang,
# stopping at the first line that is not one.
usage() {
	awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"
}

while [ $# -gt 0 ]; do
	case $1 in
	--no-build) build=0 ;;
	--studio) studio=1 ;;
	--no-restart) restart=0 ;;
	--install) install=1 ;;
	--adopt) adopt=1 ;;
	--status)
		status=1
		build=0
		studio=0
		restart=0
		adopt=0
		agent_image=0
		dev_image=0
		;;
	--agent-image) agent_image=1 ;;
	--dev-image) dev_image=1 ;;
	--force) force=1 ;;
	--timeout)
		shift
		if [ $# -eq 0 ]; then
			echo "dev-daemon.sh: --timeout wants whole seconds" >&2
			exit 2
		fi
		case $1 in
		'' | *[!0-9]*)
			echo "dev-daemon.sh: --timeout wants whole seconds, got '$1'" >&2
			exit 2
			;;
		esac
		timeout=$1
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		echo "dev-daemon.sh: unknown option '$1' (try --help)" >&2
		exit 2
		;;
	esac
	shift
done

# --status is a query, so it wins over the flags that ask for work whichever
# order they were given in: `--status --dev-image` must not build an image any
# more than `--dev-image --status` does.
if [ "$status" -eq 1 ]; then
	build=0
	studio=0
	restart=0
	adopt=0
	agent_image=0
	dev_image=0
fi

if [ "$adopt" -eq 1 ] && [ "$install" -eq 1 ]; then
	echo "dev-daemon.sh: --adopt and --install are different transitions; pick one" >&2
	exit 2
fi

case $(uname -s) in
Linux)
	unit_path="${XDG_CONFIG_HOME:-$HOME/.config}/systemd/user/marshal-daemon.service"
	;;
Darwin)
	unit_path="$HOME/Library/LaunchAgents/dev.marshal.daemon.plist"
	;;
*)
	echo "dev-daemon.sh: the local daemon runs on macOS and Linux only (this is $(uname -s))" >&2
	exit 1
	;;
esac
unit_dir=${unit_path%/*}

# The daemon's directory mirrors config.DataDir: MARSHAL_DATA_DIR outright,
# else XDG_DATA_HOME/marshal, else ~/.local/share/marshal.
if [ -n "${MARSHAL_DATA_DIR:-}" ]; then
	daemon_dir="$MARSHAL_DATA_DIR/daemon"
elif [ -n "${XDG_DATA_HOME:-}" ]; then
	daemon_dir="$XDG_DATA_HOME/marshal/daemon"
else
	daemon_dir="$HOME/.local/share/marshal/daemon"
fi
daemon_log="$daemon_dir/webbridge.log"
daemon_socket="$daemon_dir/marshal.sock"

# under_home reports whether $1 is $HOME or below it.
under_home() {
	case $1 in
	"$HOME" | "$HOME"/*) return 0 ;;
	*) return 1 ;;
	esac
}

# check_location_env guards the one irreversible half: `daemon install` copies
# the location variables that are set into the unit, so an install from a test
# shell would pin the daemon to a temporary directory for good. A value under
# $HOME is a layout someone chose deliberately and only gets a note.
check_location_env() {
	local var value outside="" inside=""
	for var in MARSHAL_CONFIG_DIR MARSHAL_DATA_DIR XDG_CONFIG_HOME XDG_DATA_HOME; do
		value=${!var:-}
		[ -n "$value" ] || continue
		if under_home "$value"; then
			inside="$inside $var=$value"
		else
			outside="$outside $var=$value"
		fi
	done
	if [ -n "$outside" ] && [ "$force" -eq 0 ]; then
		printf 'dev-daemon.sh: refusing to write a unit that pins these paths:%s\n' "$outside" >&2
		printf 'dev-daemon.sh: daemon install copies the location variables into the unit,\n' >&2
		printf 'dev-daemon.sh: so the service would outlive the directory. Unset them, or pass --force.\n' >&2
		exit 1
	fi
	if [ -n "$inside" ]; then
		printf 'note: the unit will pin%s\n' "$inside"
	fi
}

# There is deliberately no restart here, and that is structural rather than a
# promise: probe_and_decide sends every host that has a unit down the staged
# route, and stops a run whose daemon is installed but silent, so the first
# install is the only service transition left that this script can perform.
# Restarting a live unit is `marshal daemon restart --drain`, or the operator's
# first-adoption procedure.

# wait_ready polls until the daemon answers on its socket. `daemon status`
# exits non-zero exactly when the socket is silent, so it is the probe; it only
# runs after a first install, which starts the service itself, so an answer
# here is always the binary that install just wrote.
wait_ready() {
	local deadline client_bin=${1:-./marshal}
	deadline=$(($(date +%s) + timeout))
	while :; do
		if "$client_bin" daemon status >/dev/null 2>&1; then
			return 0
		fi
		if [ "$(date +%s)" -ge "$deadline" ]; then
			return 1
		fi
		sleep 0.2
	done
}

# ----------------------------------------------------------------- probe ---

# The daemon that is actually running is asked what it is before anything it
# could execute is replaced. `daemon status --json` is the one document with
# all three answers, and it is written even with the socket down, so a silent
# daemon still reports the state of the unit that names it.
#
# The three answers are: does it answer; is a service installed at all; and
# does it serve a durable restart (`durableRestartDrain`). A daemon that
# answers without that capability cannot let running work finish, and a
# daemon that is installed but silent is not the same as one that was never
# installed — either way there is no staging path this loop may take, and the
# first update of such a host is the explicit adoption in
# docs/daemon/durable-restart-first-adoption.md.
daemon_answering=0
daemon_installed=0
daemon_capable=0
daemon_version=""

# json_has greps one field out of a status document. The daemon writes compact
# JSON, and a fixture or an older reader may have spaces around the colon, so
# the pattern allows both.
json_has() {
	printf '%s' "$1" | grep -Eq "$2"
}

probe_daemon() {
	local doc
	[ -x "$repo_root/marshal" ] || return 0
	doc=$("$repo_root/marshal" daemon status --json 2>/dev/null) || doc=""
	[ -n "$doc" ] || return 0
	if json_has "$doc" '"answering"[[:space:]]*:[[:space:]]*true'; then
		daemon_answering=1
	fi
	if json_has "$doc" '"installed"[[:space:]]*:[[:space:]]*true'; then
		daemon_installed=1
	fi
	if json_has "$doc" '"durableRestartDrain"'; then
		daemon_capable=1
	fi
	daemon_version=$(printf '%s' "$doc" | awk '
		/"version"[[:space:]]*:/ {
			line = $0
			sub(/.*"version"[[:space:]]*:[[:space:]]*"/, "", line)
			sub(/".*/, "", line)
			print line
			exit
		}')
}

# named_instance_units lists the units this host has for daemon instances other
# than the default one: `marshal daemon install --instance NAME` writes
# marshal-daemon-NAME.service, or dev.marshal.daemon.NAME.plist on macOS, and
# that unit names the binaries of whichever checkout installed it.
named_instance_units() {
	local unit
	[ -d "$unit_dir" ] || return 0
	for unit in "$unit_dir"/marshal-daemon-*.service "$unit_dir"/dev.marshal.daemon.*.plist; do
		[ -e "$unit" ] || continue
		printf '%s\n' "$unit"
	done
}

# refuse_named_instance stops a run on a host whose daemon is a named instance.
# This helper drives the default instance only: it probes the default socket
# (`daemon status --json` asks for no instance) and rewrites the default unit,
# so such a host reads as one with no daemon installed and the run would
# bootstrap in place over ./marshal and ./webbridge — the executables that unit
# names. Nothing is built or written, and the instance's own commands are named.
refuse_named_instance() {
	printf 'dev-daemon.sh: this host runs a daemon instance this helper does not drive:\n' >&2
	printf '%s\n' "$1" | while IFS= read -r unit; do
		printf 'dev-daemon.sh:   %s\n' "$unit" >&2
	done
	printf 'dev-daemon.sh: it is a named instance, and this script drives the default one only, so the run\n' >&2
	printf 'dev-daemon.sh: would read as an uninstalled host and build over what that unit executes.\n' >&2
	printf 'dev-daemon.sh: Nothing was built, staged or restarted. Drive that instance with its own commands\n' >&2
	printf 'dev-daemon.sh: (`marshal daemon stage --instance NAME`, `marshal daemon restart --drain --instance NAME`).\n' >&2
	exit 1
}

# refuse_unreachable stops an update of a service that is installed but does
# not answer. Its replacement binaries would be exec'd by a restart nobody
# asked for, so nothing is built or written, and the way forward is named.
refuse_unreachable() {
	printf 'dev-daemon.sh: %s is installed, but the daemon on %s is not answering.\n' "$unit_path" "$daemon_socket" >&2
	printf 'dev-daemon.sh: an installed service that is down is not the same as one that was never installed:\n' >&2
	printf 'dev-daemon.sh: replacing the binaries it would re-exec and starting it again is exactly the\n' >&2
	printf 'dev-daemon.sh: unattended restart this loop does not do. Nothing was built, staged or restarted.\n' >&2
	printf 'dev-daemon.sh: start it with `marshal daemon start` and run this again, or, if that build cannot\n' >&2
	printf 'dev-daemon.sh: drain, follow docs/daemon/durable-restart-first-adoption.md, or run this with --adopt.\n' >&2
	exit 1
}

# refuse_adopt_unnecessary stops `--adopt` against a daemon that already serves
# durable restarts: the staged route updates it without rewriting the unit,
# which is the transition --adopt exists for.
refuse_adopt_unnecessary() {
	printf 'dev-daemon.sh: refusing --adopt: the daemon on %s answers%s and serves durable restarts.\n' \
		"$daemon_socket" "${daemon_version:+ as $daemon_version}" >&2
	printf 'dev-daemon.sh: the staged route updates it without rewriting the unit; run without --adopt.\n' >&2
	exit 1
}

# refuse_adopt_no_unit stops `--adopt` on a host with no installed unit: there
# is nothing to migrate, and a first install is `--install` or a plain run.
refuse_adopt_no_unit() {
	printf 'dev-daemon.sh: refusing --adopt: there is no installed unit at %s to migrate.\n' "$unit_path" >&2
	printf 'dev-daemon.sh: --adopt is the first-adoption transition for an installed unit; run without it to\n' >&2
	printf 'dev-daemon.sh: install this checkout for the first time.\n' >&2
	exit 1
}

# refuse_unsupported stops an update of a daemon that answers but cannot serve
# a durable restart. Nothing here is allowed to become a plain service restart.
refuse_unsupported() {
	printf 'dev-daemon.sh: the daemon on %s answers%s but does not serve durable restarts\n' \
		"$daemon_socket" "${daemon_version:+ as $daemon_version}" >&2
	printf 'dev-daemon.sh: (durableRestartDrain is absent), so there is no way to stage this build and\n' >&2
	printf 'dev-daemon.sh: let the work it is doing finish. Nothing was built, staged or restarted.\n' >&2
	printf 'dev-daemon.sh: a daemon this old is updated by the explicit first-adoption procedure in\n' >&2
	printf 'dev-daemon.sh: docs/daemon/durable-restart-first-adoption.md: stage a candidate outside every\n' >&2
	printf 'dev-daemon.sh: watched path, then `marshal daemon install --adopt-generation` in a window you chose.\n' >&2
	printf 'dev-daemon.sh: `scripts/dev-daemon.sh --adopt` performs that procedure now.\n' >&2
	exit 1
}

# refuse_install_live stops `--install` from rewriting the unit of a daemon
# that is running. The unit names the binaries the live process is executing,
# so replacing it underneath that process is the first-adoption step, and it
# also restarts the service, which this loop must never do unattended.
refuse_install_live() {
	printf 'dev-daemon.sh: refusing --install: the daemon on %s is running, and the unit at %s names\n' \
		"$daemon_socket" "$unit_path" >&2
	printf 'dev-daemon.sh: the binaries it is executing. Rewriting that unit underneath a live daemon is\n' >&2
	printf 'dev-daemon.sh: the explicit first-adoption step, not a rebuild. Nothing was built, staged or\n' >&2
	printf 'dev-daemon.sh: restarted. Stop the daemon first, or stage a candidate and run\n' >&2
	printf 'dev-daemon.sh: `marshal daemon install --adopt-generation` in a window you chose\n' >&2
	printf 'dev-daemon.sh: (docs/daemon/durable-restart-first-adoption.md).\n' >&2
	exit 1
}

# probe_and_decide fixes what this run is, before a watched artifact is built,
# replaced or handed to a service manager. It is the one place the install and
# restart options are weighed against what is actually there:
#
#   query      --status: read the daemon, write nothing
#   staged     the daemon serves durable restarts: build outside every watched
#              path, stage the pair, request a drain for that pair
#   adopt      --adopt on an installed unit the staged route cannot update:
#              build outside every watched path, stage the pair, then migrate
#              the unit to the stable launcher
#   bootstrap  nothing is installed here: build in place and install, as the
#              first run always has
#   studio     neither a binary nor the unit nor the service changes; the
#              Studio files are read per request, so this is safe even while
#              the daemon is silent (it is what `--studio --no-build
#              --no-restart` means)
mode=query
probe_and_decide() {
	# A run that neither builds a binary nor writes the unit nor restarts the
	# service touches nothing the daemon executes, so it needs no capability
	# and no service state: it is a Studio refresh (`--studio --no-build
	# --no-restart`), an image build, or `--status`.
	if [ "$build" -eq 0 ] && [ "$restart" -eq 0 ] && [ "$install" -eq 0 ] && [ "$adopt" -eq 0 ]; then
		mode=studio
		return 0
	fi

	probe_daemon
	# A unit file on disk is the installation, whether or not its service is
	# answering: it is the state this run must not disturb.
	if [ -e "$unit_path" ]; then
		daemon_installed=1
	fi
	if [ "$daemon_answering" -eq 1 ]; then
		if [ "$install" -eq 1 ]; then
			refuse_install_live
		fi
		if [ "$daemon_capable" -eq 0 ]; then
			if [ "$adopt" -eq 1 ]; then
				mode=adopt
				return 0
			fi
			refuse_unsupported
		fi
		if [ "$adopt" -eq 1 ]; then
			refuse_adopt_unnecessary
		fi
		mode=staged
		return 0
	fi
	if [ "$daemon_installed" -eq 1 ]; then
		if [ "$adopt" -eq 1 ]; then
			mode=adopt
			return 0
		fi
		refuse_unreachable
	fi
	# Nothing is installed at the default instance's path, but a unit for
	# another instance is still an installation: a named instance's unit names
	# this checkout's binaries when it was installed from here, and bootstrapping
	# would build over them. The probe cannot see that — it asks the default
	# daemon and reads the default unit — so this run refuses rather than guess.
	# Staging above is unaffected: it writes only the instance's private state.
	other_instance_units=$(named_instance_units)
	if [ -n "$other_instance_units" ]; then
		refuse_named_instance "$other_instance_units"
	fi
	if [ "$adopt" -eq 1 ]; then
		refuse_adopt_no_unit
	fi
	mode=bootstrap
	return 0
}

probe_and_decide

# ---------------------------------------------------------------- build ----

# flutter_ready names the toolchain the Studio build needs, in flutter_cmd.
# There is no npm step and no web/ui to install into: the Studio is the Flutter
# app in app/, built with `flutter build web` run from there.
#
# `flutter` on PATH is the plain case and fvm is the other: a version-manager
# machine has no flutter on PATH at all, so the test is the toolchain, not the
# binary name. An fvm pin gets `fvm flutter`, which runs the pinned SDK: fvm
# takes it from the project, so the pin may sit in app/ or at the checkout's
# root, the directory it walks up to (`.fvm/fvm_config.json` is the older
# form). Without a pin, fvm is the fallback only when nothing answers to
# `flutter`, so an ordinary install keeps its PATH's Flutter. FLUTTER overrides
# the whole search, taking its words as the command, which covers asdf and an
# absolute path.
flutter_ready() {
	if [ ! -f app/pubspec.yaml ]; then
		echo "dev-daemon.sh: app/pubspec.yaml is missing, so this checkout has no Studio to build" >&2
		exit 1
	fi
	if [ -n "${FLUTTER:-}" ]; then
		read -r -a flutter_cmd <<<"$FLUTTER"
		return 0
	fi
	# The script has cd'd to the checkout's root, so these are the two
	# directories an fvm pin can be in.
	local pinned=0 pin
	for pin in .fvmrc .fvm/fvm_config.json app/.fvmrc app/.fvm/fvm_config.json; do
		if [ -f "$pin" ]; then
			pinned=1
			break
		fi
	done
	if command -v fvm >/dev/null 2>&1 &&
		{ [ "$pinned" -eq 1 ] || ! command -v flutter >/dev/null 2>&1; }; then
		flutter_cmd=(fvm flutter)
		return 0
	fi
	if command -v flutter >/dev/null 2>&1; then
		flutter_cmd=(flutter)
		return 0
	fi
	echo "dev-daemon.sh: no Flutter toolchain, so the Studio cannot be built" >&2
	echo "dev-daemon.sh: put flutter on PATH, install fvm (this script runs 'fvm flutter')," >&2
	echo "dev-daemon.sh: or set FLUTTER to the command that runs it" >&2
	echo "dev-daemon.sh: install Flutter 3.50+, or drop --studio to rebuild the binaries only" >&2
	exit 1
}

# ---------------------------------------------------------------- studio ---

# served_studio_dir prints the Studio directory the running daemon serves, as the
# daemon itself reports it. `daemon.studioDir` is the directory it read the
# Studio from (one-daemon D12). When that field is absent — `omitempty` drops it
# for a unit whose directory does not exist yet — the answer is the unit's own
# `--studio-dir`, which the status mirrors in `serviceArgs` in either spelling.
# So there are three patterns: the field, then `--studio-dir DIR`, then
# `--studio-dir=DIR`. Nothing is ever read from the unit file on disk.
#
# Nothing prints when no daemon answers, which is the case a Studio-only refresh
# (`--studio --no-build --no-restart`) is allowed to run in — and also when this
# checkout has no ./marshal to ask with, which a fresh worktree is until its
# first deploy. That second case is why a publish can report no serving daemon
# while one is in fact running.
served_studio_dir() {
	local doc dir
	[ -x "$repo_root/marshal" ] || return 0
	doc=$("$repo_root/marshal" daemon status --json 2>/dev/null) || return 0
	[ -n "$doc" ] || return 0
	# `head -n 1` closes the pipe after the first match, so a status document
	# that ever carried a second one would kill sed with SIGPIPE; under pipefail
	# that aborts the run instead of answering, so each assignment is guarded.
	dir=$(printf '%s' "$doc" | sed -n 's/.*"studioDir"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1 || true)
	if [ -z "$dir" ]; then
		dir=$(printf '%s' "$doc" | sed -n 's/.*"--studio-dir"[[:space:]]*,[[:space:]]*"\([^"]*\)".*/\1/p' | head -n 1 || true)
	fi
	if [ -z "$dir" ]; then
		dir=$(printf '%s' "$doc" | sed -n 's/.*"--studio-dir=\([^"]*\)".*/\1/p' | head -n 1 || true)
	fi
	printf '%s\n' "$dir"
}

# physical_path resolves $1 as far as it exists, so the daemon's spelling of a
# directory and this checkout's can be compared. A path that does not exist yet
# is resolved through its parent.
physical_path() {
	local parent
	if [ -d "$1" ]; then
		(cd -P "$1" && pwd -P)
		return 0
	fi
	parent=$(dirname "$1")
	if [ -d "$parent" ]; then
		printf '%s/%s\n' "$(cd -P "$parent" && pwd -P)" "$(basename "$1")"
		return 0
	fi
	printf '%s\n' "$1"
}

# publish_studio puts the Studio this run just built in front of the daemon that
# serves it. The build always lands in this checkout's share/marshal/studio,
# which is what the daemon beside these binaries reads; a daemon started from
# another checkout — the main checkout, when this deploy runs from a worktree —
# serves its own directory, so the build would otherwise land where nothing
# reads it.
#
# That directory's contents are replaced with this build, and the copy they
# replace is kept beside it under a dated name, so a bad Studio is two `mv`s
# away: the served one aside, the kept one back. The build is copied to a
# sibling of the served directory first and moved into place, so a request
# during the copy reads the old files rather than half of the new ones. A first
# publish — the served directory does not exist yet — has no copy to keep.
#
# Finding the daemon needs this checkout's own ./marshal (see served_studio_dir),
# so a worktree that has never been built publishes nothing and says where the
# build went.
publish_studio() {
	local built=$repo_root/share/marshal/studio served previous staging stamp
	[ -d "$built" ] || return 0
	served=$(served_studio_dir)
	if [ -z "$served" ]; then
		printf 'note:    no running daemon named a Studio directory; the build is in %s\n' "$built"
		return 0
	fi
	served=$(physical_path "$served")
	if [ "$served" = "$(physical_path "$built")" ]; then
		printf 'published: %s is the directory the daemon serves\n' "$built"
		return 0
	fi
	stamp=$(date +%Y%m%dT%H%M%S)
	previous="$served.previous-$stamp"
	if [ -e "$previous" ]; then
		previous="$previous-$$"
	fi
	staging="$served.new-$stamp-$$"
	rm -rf "$staging"
	if ! mkdir -p "$staging" || ! cp -R "$built"/. "$staging"/; then
		rm -rf "$staging"
		printf 'dev-daemon.sh: could not copy %s beside %s.\n' "$built" "$served" >&2
		printf 'dev-daemon.sh: the daemon keeps the Studio it has, and the new build is still in %s.\n' "$built" >&2
		printf 'dev-daemon.sh: Nothing was staged or restarted, and no binary was built: publishing comes\n' >&2
		printf 'dev-daemon.sh: first, so the deploy stopped at the Studio.\n' >&2
		exit 1
	fi
	if [ -e "$served" ] && ! mv "$served" "$previous"; then
		rm -rf "$staging"
		printf 'dev-daemon.sh: could not move %s aside to %s.\n' "$served" "$previous" >&2
		printf 'dev-daemon.sh: the daemon keeps the Studio it has, and the new build is still in %s.\n' "$built" >&2
		printf 'dev-daemon.sh: Nothing was staged or restarted, and no binary was built: publishing comes\n' >&2
		printf 'dev-daemon.sh: first, so the deploy stopped at the Studio.\n' >&2
		exit 1
	fi
	if ! mv "$staging" "$served"; then
		printf 'dev-daemon.sh: could not move %s into %s.\n' "$staging" "$served" >&2
		printf 'dev-daemon.sh: the new build is still in %s, and the Studio it replaces is in %s.\n' "$staging" "$previous" >&2
		printf 'dev-daemon.sh: Nothing was staged or restarted, and no binary was built: publishing comes\n' >&2
		printf 'dev-daemon.sh: first, so the deploy stopped at the Studio.\n' >&2
		exit 1
	fi
	printf 'published: %s (the directory the daemon serves)\n' "$served"
	if [ -e "$previous" ]; then
		printf 'previous:  %s\n' "$previous"
	fi
	printf 'built in:  %s\n' "$built"
}

if [ "$studio" -eq 1 ]; then
	flutter_ready
	# --base-href / is where the daemon serves the Studio, and
	# --no-web-resources-cdn is not optional: without it the build fetches the
	# CanvasKit engine from gstatic, and a private network that cannot reach
	# that CDN never starts the Studio. --output is relative to app/, which is
	# where the command runs, and share/marshal/studio is one of the two places
	# the daemon looks — beside the binaries, which is what this checkout is.
	echo "building the Studio into share/marshal/studio with ${flutter_cmd[*]}"
	(cd app && "${flutter_cmd[@]}" build web --wasm --web-content-hash --base-href / --no-web-resources-cdn --output ../share/marshal/studio)
	sh scripts/compress-studio.sh share/marshal/studio
	publish_studio
fi

# sign_development_build signs the two binaries just built with this machine's
# development identity, when it has one: setup is `scripts/dev-sign.sh setup`,
# run once by hand, and nothing here runs it. The check is the keychain and the
# identity in it, so a Mac without one builds exactly what it built before.
#
# Signing is the difference between the keychain asking once and asking on
# every rebuild (macOS grants access to a program, and an unsigned rebuild is a
# new one), but it is not worth failing a build over: a warning keeps the
# binary and says the prompt will come back.
# sign_development_build signs the two binaries in the directory it is given:
# $repo_root when this run publishes in place, or the scratch directory a
# staged pair is copied out of. Signing after the build and before staging
# means the pair's digests are over the signed bytes.
sign_development_build() {
	local dir=${1:-$repo_root}
	[ "$(uname -s)" = "Darwin" ] || return 0
	local keychain="$HOME/Library/Keychains/marshal-dev.keychain-db" signer file bundle
	[ -f "$keychain" ] || return 0
	command -v security >/dev/null 2>&1 || return 0
	security find-identity -v -p codesigning "$keychain" 2>/dev/null |
		grep -q '"Marshal development"' || return 0
	signer="$repo_root/scripts/dev-sign.sh"
	[ -x "$signer" ] || {
		echo "warning: $signer is missing; $dir/marshal and $dir/webbridge are unsigned" >&2
		return 0
	}
	for file in marshal webbridge; do
		[ -f "$dir/$file" ] || continue
		case $file in
		marshal) bundle=dev.marshal.marshal ;;
		*) bundle=dev.marshal.webbridge ;;
		esac
		if ! "$signer" sign "$dir/$file" "$bundle"; then
			echo "warning: could not sign $dir/$file; the build is kept and the keychain will ask" >&2
		fi
	done
}

# ---------------------------------------------------------------- build ----

# stage_source is the directory the pair is copied out of, and client is the
# marshal that stages it and requests the drain. A staged run builds into a
# scratch directory and talks to the daemon with the build it just made; a
# --no-build run stages the pair already on disk with the marshal that is
# there. Nothing here writes the paths the unit names.
#
# The scratch directory is removed when this shell exits, and an accepted drain
# outlives the shell: it may activate minutes or hours later. That is by design
# and needs nothing from the scratch directory. `daemon stage` copies exactly the
# two executables into the daemon's private state, and the daemon verifies and
# launches those copies by digest. The directory they were copied from is only
# remembered, to notice a *different* build appearing there; one that has simply
# gone is not a different build (drainstate.Target.VerifySource), so the drain
# is not held for it. A --no-build run stages the checkout's own binaries, which
# do stay on disk: rebuilding them under a waiting drain is a different build
# appearing there, and holds that drain at target_changed.
stage_source=""
scratch=""
client="$repo_root/marshal"
cleanup_scratch() {
	if [ -n "$scratch" ] && [ -d "$scratch" ]; then
		rm -rf "$scratch"
	fi
	return 0
}
trap cleanup_scratch EXIT

# checkout_version prints the version the binaries this run builds report: the
# same string buildinfo derives for an unstamped build — dev+ and the first 12
# hex characters of the commit, with +dirty for a modified tree.
#
# It is computed here, with git run in the checkout being built, because Go's
# own version-control stamping looks for the *enclosing repository*: a build
# from a worktree (`.marshal/worktrees/deploy-main`) stamps the main checkout's
# commit and modified state, not the worktree's. `go build -ldflags -X
# main.version=…` is the same variable a release stamps (.goreleaser.yaml), and
# buildinfo.Version prefers it, so passing it here makes the pair report the
# commit it was actually built from.
#
# Without git, or outside a repository, nothing prints and the build is exactly
# what it was: Go's own stamps, however they resolve.
checkout_version() {
	local commit dirty
	command -v git >/dev/null 2>&1 || return 0
	commit=$(git -C "$repo_root" rev-parse HEAD 2>/dev/null) || return 0
	commit=$(printf '%s' "$commit" | cut -c1-12)
	[ -n "$commit" ] || return 0
	dirty=""
	if [ -n "$(git -C "$repo_root" status --porcelain 2>/dev/null)" ]; then
		dirty="+dirty"
	fi
	printf 'dev+%s%s\n' "$commit" "$dirty"
}

# build_ldflags is the -ldflags argument both builds pass, empty when this
# checkout has no version to stamp.
build_ldflags=""
if [ "$build" -eq 1 ]; then
	version_stamp=$(checkout_version)
	if [ -n "$version_stamp" ]; then
		build_ldflags="-X main.version=$version_stamp"
	fi
fi

if [ "$build" -eq 1 ] && { [ "$mode" = staged ] || [ "$mode" = adopt ]; }; then
	# Outside every watched path, so a compile that is still running can never
	# be exec'd by a service restart, and a failed build leaves the running
	# generation exactly as it was.
	scratch=$(mktemp -d "${TMPDIR:-/tmp}/dev-daemon-stage.XXXXXX")
	echo "building marshal and webbridge into $scratch"
	CGO_ENABLED=1 go build ${build_ldflags:+-ldflags "$build_ldflags"} -o "$scratch" ./cmd/marshal ./cmd/webbridge
	version=$("$scratch/marshal" --version)
	version=${version#marshal }
	echo "built marshal ${version%% *}"
	sign_development_build "$scratch"
	stage_source=$scratch
	client="$scratch/marshal"
elif [ "$build" -eq 1 ]; then
	# Nothing is installed here, so the checkout's own paths are nobody's
	# watched artifact yet: this is the first install, and it may publish in
	# place exactly as it always has.
	echo "building marshal and webbridge"
	CGO_ENABLED=1 go build ${build_ldflags:+-ldflags "$build_ldflags"} -o . ./cmd/marshal ./cmd/webbridge
	version=$(./marshal --version)
	version=${version#marshal }
	echo "built marshal ${version%% *}"
	sign_development_build "$repo_root"
fi

if { [ "$mode" = staged ] || [ "$mode" = adopt ]; } && [ "$build" -eq 0 ]; then
	# --no-build stages the pair already on disk: those bytes are what the
	# running daemon was started from, and staging them is how the loop asks
	# for a restart without relinking.
	stage_source=$repo_root
	if [ ! -x "$repo_root/marshal" ] || [ ! -x "$repo_root/webbridge" ]; then
		echo "dev-daemon.sh: --no-build stages $repo_root/marshal and $repo_root/webbridge, and one is missing" >&2
		exit 1
	fi
fi

# host_base_image names the container base whose glibc matches this machine's.
# The fast image copies a host-built binary, and marshal links tree-sitter
# through cgo, so that binary needs a libc at least as new as the one it was
# linked against — debian:bookworm-slim is too old on a Fedora/Ubuntu host
# newer than bookworm, and the mismatch surfaces as "GLIBC_2.x not found".
host_base_image() {
	local os_id os_ver
	os_id=$(. /etc/os-release 2>/dev/null && printf '%s' "${ID:-}")
	os_ver=$(. /etc/os-release 2>/dev/null && printf '%s' "${VERSION_ID:-}")
	case $os_id in
	fedora | debian | ubuntu)
		[ -n "$os_ver" ] || return 1
		printf 'docker.io/library/%s:%s\n' "$os_id" "$os_ver"
		return 0
		;;
	esac
	return 1
}

# build_dev_image refreshes the agent image from a host build. It copies the
# binary instead of compiling it in the image, so a rebuild is a copy rather
# than a module compile — which is what makes it usable on every commit.
#
# The binary it copies is the one this run would activate: the scratch build a
# staged pair was made from, or ./marshal when nothing is installed and the
# checkout's own paths are still the daemon's. The label records that binary's
# mtime and the caller reports the image separately, because a container that
# is already running keeps the image it was started with.
build_dev_image() {
	local src=${1:-./marshal}
	if [ -z "$runtime" ]; then
		echo "dev-daemon.sh: --dev-image needs podman or docker on PATH" >&2
		exit 1
	fi
	if [ ! -x "$src" ]; then
		echo "dev-daemon.sh: --dev-image needs a built marshal at $src; drop --no-build" >&2
		exit 1
	fi
	local base ctx stamp
	if ! base=$(host_base_image); then
		base=docker.io/library/debian:stable-slim
		echo "note: no base could be derived from /etc/os-release" >&2
		echo "note: building on ${base}; if the agent reports 'GLIBC_2.x not found'," >&2
		echo "note: rebuild with --build-arg BASE_IMAGE=<an image matching this host>" >&2
	fi
	# The repository root as a build context would hand app/build, the Flutter
	# tree's own artifacts, and .marshal/worktrees to the runtime; the image
	# needs the one binary.
	ctx=$(mktemp -d)
	cp "$src" "$ctx/marshal" || {
		rm -rf "$ctx"
		return 1
	}
	# The label records which marshal went in, so the status can tell a stale
	# image from a current one by comparing integers. -c is GNU's spelling and
	# -f is BSD's, and macOS has no -c: probing both keeps --dev-image from
	# dying under `set -e` on a host this script supports. With neither, there
	# is no mtime to record, so the label is 0 and the image always reads as
	# one to rebuild.
	stamp=$(stat -c %Y "$src" 2>/dev/null || stat -f %m "$src" 2>/dev/null || true)
	case $stamp in
	'' | *[!0-9]*)
		echo "note:    cannot read $src's mtime (neither stat -c nor stat -f); the image will always read as stale" >&2
		stamp=0
		;;
	esac
	echo "building the dev agent image from $src on ${base}"
	if ! "$runtime" build --build-arg "BASE_IMAGE=$base" \
		--label "marshal.dev.bin-mtime=$stamp" \
		-f build/Dockerfile.dev -t "$agent_image_ref" "$ctx"; then
		rm -rf "$ctx"
		return 1
	fi
	rm -rf "$ctx"
}

# build_agent_image is the slow, release-shaped image: it compiles the module
# inside a golang builder stage from this checkout, so it is independent of the
# pair being staged.
build_agent_image() {
	if [ -z "$runtime" ]; then
		echo "dev-daemon.sh: --agent-image needs podman or docker on PATH" >&2
		exit 1
	fi
	# A source build's default image is the untagged-build fallback
	# (defaultAgentImageFor), so tagging :latest is what makes a project's
	# default agent settings resolve to the image built here. It is the slow
	# step: it compiles marshal inside the image, on the release base.
	echo "building the agent image (slow; the agent binary is baked in)"
	"$runtime" build -f build/Dockerfile -t "$agent_image_ref" .
}

# ----------------------------------------------------- stage and drain ----

# A staged run publishes one verified pair outside every watched path and asks
# the daemon for it by identity. Nothing here restarts a service, and nothing
# withdraws a request: an accepted drain is the daemon's, and this shell going
# away does not end it.
#
# The adopt run publishes its pair the same way, then performs the one planned
# service transition of the first-adoption procedure instead of requesting a
# drain: `marshal daemon install --adopt-generation` migrates the installed
# unit to the stable launcher.
if [ "$mode" = staged ] || [ "$mode" = adopt ]; then
	echo "staging the pair from $stage_source"
	receipt=$("$client" daemon stage --from "$stage_source" --json) || {
		echo "dev-daemon.sh: staging $stage_source failed; the daemon keeps the generation it is running" >&2
		exit 1
	}
	pair=$(printf '%s' "$receipt" | awk '
		/"id"[[:space:]]*:/ {
			line = $0
			sub(/.*"id"[[:space:]]*:[[:space:]]*"/, "", line)
			sub(/".*/, "", line)
			print line
			exit
		}')
	pair_version=$(printf '%s' "$receipt" | awk '
		/"version"[[:space:]]*:/ {
			line = $0
			sub(/.*"version"[[:space:]]*:[[:space:]]*"/, "", line)
			sub(/".*/, "", line)
			print line
			exit
		}')
	if [ -z "$pair" ]; then
		echo "dev-daemon.sh: the staging receipt named no pair; nothing was requested" >&2
		exit 1
	fi
	echo "staged $pair ${pair_version:+($pair_version)}"

	if [ "$dev_image" -eq 1 ]; then
		build_dev_image "$stage_source/marshal"
		printf 'image:   %s built from the staged marshal %s\n' "$agent_image_ref" "$pair"
	fi
	if [ "$agent_image" -eq 1 ]; then
		build_agent_image
	fi

	if [ "$mode" = adopt ]; then
		if [ "$restart" -eq 0 ]; then
			echo "note: --no-restart staged the pair and did not adopt the unit"
			echo "note: adopt this pair with:"
			echo "  $client daemon install --adopt-generation"
			exit 0
		fi
		echo "adopting the installed unit at $unit_path with the stable launcher"
		if ! "$client" daemon install --adopt-generation; then
			echo "dev-daemon.sh: the adoption did not complete; $pair is staged and the unit is unchanged" >&2
			echo "dev-daemon.sh: once the cause is fixed, run:" >&2
			echo "dev-daemon.sh:   $client daemon install --adopt-generation" >&2
			exit 1
		fi
		if ! wait_ready "$client"; then
			echo "dev-daemon.sh: the daemon did not answer within ${timeout}s of the adoption" >&2
			echo "dev-daemon.sh: last lines of $daemon_log" >&2
			tail -n 20 "$daemon_log" >&2 || true
			echo "dev-daemon.sh: systemctl --user status marshal-daemon.service says why" >&2
			exit 1
		fi
		./marshal daemon status || true
		exit 0
	fi

	if [ "$restart" -eq 0 ]; then
		echo "note: --no-restart staged the pair and requested no drain"
		echo "note: the running daemon keeps the generation it has; request this pair with:"
		echo "  marshal daemon restart --drain --target $pair"
		exit 0
	fi

	# A drain that is already waiting is retargeted at the pair just staged, not
	# asked for again: merging several fixes in a row then costs one restart, not
	# one per fix. The daemon cannot tell whether one build descends from
	# another, so this helper — the operator's stand-in — is the party that
	# decides (fast-restart R7, docs/daemon/durable-restart-drain.md, "Operator
	# workflow").
	drain_id=""
	drain_phase=""
	if status_json=$("$client" daemon status --json 2>/dev/null); then
		drain_id=$(printf '%s' "$status_json" | sed -n 's/.*"operationId"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')
		drain_phase=$(printf '%s' "$status_json" | sed -n 's/.*"phase"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')
	fi
	case $drain_phase in
	installing | draining | target_changed) ;;
	*) drain_id="" ;;
	esac

	if [ -n "$drain_id" ]; then
		echo "a drain of an earlier pair is waiting; retargeting drain $drain_id at $pair"
		if ! "$client" daemon restart --drain --target "$pair" --supersede "$drain_id"; then
			echo "dev-daemon.sh: the daemon did not accept the retarget; nothing was restarted" >&2
			echo "dev-daemon.sh: $pair is staged; retarget the waiting drain with" >&2
			echo "dev-daemon.sh:   $client daemon restart --drain --target $pair --supersede $drain_id" >&2
			exit 1
		fi
	else
		echo "requesting a drain of $pair"
		if ! "$client" daemon restart --drain --target "$pair"; then
			echo "dev-daemon.sh: the daemon did not accept the drain; nothing was restarted" >&2
			echo "dev-daemon.sh: $pair is staged; request it again with" >&2
			echo "dev-daemon.sh:   $client daemon restart --drain --target $pair" >&2
			exit 1
		fi
	fi
	# The request is durable and belongs to the daemon now. It is never
	# withdrawn here, and ctrl+c does not withdraw it either: --cancel-drain is
	# a separate, explicit action. The status below is read-only and its exit
	# code is not this run's, because an activation may already be underway.
	echo "note: the drain is recorded; leaving this shell does not withdraw it"
	# A drain has a kind (fast-restart R3). Say which one was asked for, so an
	# operator knows whether to expect a few seconds or the longest turn: a
	# hand-over waits only for the bridge's own work and leaves every agent
	# running, and a full drain waits for the turns too. `daemon status` names the
	# live kind and, for a full drain, the reason it cannot hand over.
	drain_kind=""
	full_reason=""
	if live_status=$("$client" daemon status --json 2>/dev/null); then
		drain_kind=$(printf '%s' "$live_status" | sed -n 's/.*"kind"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')
		full_reason=$(printf '%s' "$live_status" | sed -n 's/.*"fullReason"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')
	fi
	case $drain_kind in
	handover)
		echo "note: this is a hand-over: the agents keep running, and activation waits only for the bridge's own work"
		;;
	full)
		if [ -n "$full_reason" ]; then
			echo "note: this is a full drain, so it waits for running turns: $full_reason"
		else
			echo "note: this is a full drain, so it waits for running turns (agents that are not socket-served, or a pair that cannot drive them)"
		fi
		;;
	esac
	./marshal daemon status || true
	exit 0
fi

if [ "$dev_image" -eq 1 ]; then
	build_dev_image ./marshal
fi

if [ "$agent_image" -eq 1 ]; then
	build_agent_image
fi

if [ "$install" -eq 1 ]; then
	if [ ! -x "$repo_root/webbridge" ]; then
		echo "dev-daemon.sh: $repo_root/webbridge is missing; drop --no-build or build it first" >&2
		exit 1
	fi
fi

if [ "$restart" -eq 1 ] || [ "$install" -eq 1 ]; then
	if [ ! -x "$repo_root/marshal" ]; then
		echo "dev-daemon.sh: $repo_root/marshal is missing; drop --no-build" >&2
		exit 1
	fi
fi

# ------------------------------------------------------- install -----------

# The first install is the only service transition left here, and that is
# structural: a run that reaches this point has no unit on disk, because
# probe_and_decide sends an answering daemon down the staged route (which
# exited above) and stops one that is installed but silent. So there is
# nothing to restart — `daemon install` starts the service it just wrote.
installed=0
if [ "$install" -eq 1 ]; then
	check_location_env
	echo "rewriting the unit at $unit_path"
	./marshal daemon install
	installed=1
elif [ "$restart" -eq 1 ]; then
	# The unit has to name this checkout's binaries anyway, so the first run
	# installs rather than restarting anything.
	check_location_env
	echo "unit not installed; installing it for this checkout"
	./marshal daemon install
	installed=1
fi

if [ "$installed" -eq 1 ] && ! wait_ready; then
	echo "dev-daemon.sh: the daemon did not answer within ${timeout}s of the install" >&2
	echo "dev-daemon.sh: last lines of $daemon_log" >&2
	tail -n 20 "$daemon_log" >&2 || true
	echo "dev-daemon.sh: systemctl --user status marshal-daemon.service says why" >&2
	exit 1
fi

# Only --no-restart leaves a *freshly built* binary out of the daemon's reach;
# a plain --status is a query and needs no such warning.
if [ "$build" -eq 1 ] && [ "$restart" -eq 0 ] && [ "$install" -eq 0 ]; then
	echo "note: the daemon was not restarted; it keeps the binary it launched with"
fi

# ---------------------------------------------------------------- status ---

# print_agent_image_notes says when the agent image is missing or older than
# ./marshal. The agent's marshal comes from the image, so a host rebuild does
# not reach a container: this is the third artifact to refresh beside the two
# binaries and the Studio. Nothing prints without a container runtime, because
# nothing could use the image.
print_agent_image_notes() {
	local bin_epoch stamp
	[ -n "$runtime" ] || return 0
	if ! "$runtime" image inspect "$agent_image_ref" >/dev/null 2>&1; then
		printf 'note:    no %s image; spawning an agent needs one\n' "$agent_image_ref"
		printf 'note:    scripts/dev-daemon.sh --dev-image builds it from ./marshal in seconds\n'
		return 0
	fi
	# build_dev_image stamps ./marshal's mtime into the image, so staleness is
	# a comparison of two integers. The image's own created time cannot be
	# used: podman prints it with nanoseconds, which date -d refuses, and it is
	# not what the agent runs.
	bin_epoch=$(stat -c %Y ./marshal 2>/dev/null || true)
	stamp=$("$runtime" image inspect -f '{{index .Labels "marshal.dev.bin-mtime"}}' "$agent_image_ref" 2>/dev/null || true)
	case $stamp in
	'' | *[!0-9]*) return 0 ;;
	esac
	if [ -n "$bin_epoch" ] && [ "$bin_epoch" -gt "$stamp" ]; then
		printf 'note:    %s was built from an older ./marshal; agents would run a stale build\n' "$agent_image_ref"
		printf 'note:    scripts/dev-daemon.sh --dev-image refreshes it\n'
	fi
}

# remote_urls prints the origins another machine can reach the daemon's web
# listener on: every `tailscale serve` entry whose proxy target is the
# listener's own port. The listener binds loopback or a unix socket, so a
# loopback address is the only case with routes of this shape, and the tailnet
# root is usually someone else's service (443 here proxies :8200) — so the port
# comes from the daemon's own report, and only an entry forwarding to it is
# named. jq is not assumed: python3 reads the one field.
remote_urls() {
	local info listen port
	info=$(./marshal daemon status --json 2>/dev/null) || return 0
	listen=$(printf '%s' "$info" | python3 -c '
import json, sys
try:
    doc = json.load(sys.stdin)
except ValueError:
    sys.exit(0)
info = doc.get("daemon") or {}
print(info.get("webListen", ""))
' 2>/dev/null) || return 0
	case $listen in
	127.0.0.1:* | localhost:* | \[::1\]:*) port=${listen##*:} ;;
	*) return 0 ;;
	esac
	[ -n "$port" ] || return 0
	command -v tailscale >/dev/null 2>&1 || return 0
	tailscale serve status 2>/dev/null | awk -v port="$port" '
		$1 ~ /^https?:\/\// { url = $1; next }
		$NF ~ ("^https?://(127\\.0\\.0\\.1|localhost|\\[::1\\]):" port "$") && url != "" {
			print url
		}
	' || true
}

# `daemon status` exits non-zero exactly when the socket is silent, and that
# answer is this script's own, so the notes below it must not swallow it.
daemon_exit=0
./marshal daemon status || daemon_exit=$?

print_agent_image_notes
remotes=$(remote_urls)
if [ -n "$remotes" ]; then
	while IFS= read -r remote; do
		printf 'remote:  %s/\n' "$remote"
	done <<<"$remotes"
fi
exit "$daemon_exit"
