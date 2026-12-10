#!/bin/sh
#
# scripts/dev-daemon-drain_test.sh — drive scripts/dev-daemon.sh against fake
# tools, so the development loop's update path can be checked without touching
# this machine's daemon, its unit, its binaries, its Studio or its images.
#
# Every case builds a throwaway checkout under a temp directory, puts fake
# `go`, `marshal`, `systemctl`/`launchctl`, `uname`, `flutter`, `tailscale` and
# `podman`/`docker` on PATH, and points HOME, XDG_CONFIG_HOME, XDG_DATA_HOME and
# TMPDIR inside it. The fakes record what ran and where: the build directory and
# each binary's checksum, the staged pair and the directory it was staged from,
# the drain target, the image build context and the marshal copied into it, and
# every service-manager call. Each case also records the checksums of the live
# artifacts before the run and asserts they are untouched wherever the helper
# is supposed to refuse.
#
# The real service is isolated by construction: the unit path lives under the
# fixture's XDG_CONFIG_HOME, the daemon's log and state under its
# XDG_DATA_HOME, and every executable the helper runs comes from its fake PATH
# or its fake checkout. Nothing here resolves a path from the developer's HOME,
# starts a real service, or runs a real container build.
#
# POSIX sh, no bashisms: run it as `sh scripts/dev-daemon-drain_test.sh`.
# Linux only: the fake `uname` answers Linux, so the helper takes the systemd
# path (a launchd fake exists so a stray call is recorded rather than executed,
# but no macOS signing case is covered here).

set -eu

here=$(cd -P "$(dirname "$0")" && pwd -P)
root=$(mktemp -d "${TMPDIR:-/tmp}/marshal-drain-fixture.XXXXXX")
trap 'rm -rf "$root"' EXIT INT TERM

failures=0
current=""
case_failures=0
rc=0
work=""

# ---------------------------------------------------------------- harness ---

fail() {
	printf 'not ok - %s: %s\n' "$current" "$*" >&2
	failures=$((failures + 1))
	case_failures=$((case_failures + 1))
}

finish_case() {
	if [ "$case_failures" -eq 0 ]; then
		printf 'ok - %s\n' "$current"
	fi
}

hash_of() {
	cksum <"$1" | awk '{print $1 "-" $2}'
}

begin() {
	current=$1
	case_failures=0
	work=$root/$1
	mkdir -p "$work/repo/scripts" "$work/repo/app" "$work/repo/build" \
		"$work/repo/share/marshal/studio" "$work/home" \
		"$work/log" "$work/state" "$work/tmp"
	cp "$here/dev-daemon.sh" "$work/repo/scripts/dev-daemon.sh"
	: >"$work/repo/app/pubspec.yaml"
	printf 'FROM scratch\n' >"$work/repo/build/Dockerfile.dev"
	printf 'FROM golang:1\n' >"$work/repo/build/Dockerfile"
	printf 'old studio\n' >"$work/repo/share/marshal/studio/index.html"
	printf 'old webbridge\n' >"$work/repo/webbridge"
	chmod +x "$work/repo/webbridge"
	write_marshal "$work/repo/marshal" old
	: >"$work/log/go.log"
	: >"$work/log/marshal.log"
	: >"$work/log/service.log"
	: >"$work/log/image.log"
	: >"$work/log/studio.log"
	printf 'pair-running\n' >"$work/state/generation"
}

# write_status is the daemon's own answer: answering, whether the unit is
# installed, whether it runs, and the capability list.
write_status() {
	cat >"$work/state/status.json" <<JSON
{
  "schemaVersion": 1,
  "answering": $1,
  "service": {"installed": $2, "running": $3, "pid": 4242},
  "daemon": {"version": "dev+pair-running", "capabilities": $4},
  "drain": {
    "instanceId": "fixture",
    "revision": 1,
    "running": {"id": "pair-running", "version": "dev+pair-running"},
    "staged": {"id": "pair-staged", "version": "dev+built-1"}
  }
}
JSON
}

install_unit() {
	mkdir -p "$work/home/.config/systemd/user"
	cat >"$work/home/.config/systemd/user/marshal-daemon.service" <<UNIT
[Unit]
Description=Marshal daemon
[Service]
ExecStart="$work/repo/webbridge"
UNIT
}

# live_before records the checksums of every watched artifact, so a case that
# must not touch them can prove it did not.
live_before() {
	: >"$work/live.before"
	for path in marshal webbridge share/marshal/studio/index.html; do
		if [ -e "$work/repo/$path" ]; then
			printf '%s %s\n' "$path" "$(hash_of "$work/repo/$path")" >>"$work/live.before"
		fi
	done
}

run_helper() {
	rc=0
	(
		cd "$work/repo"
		unset MARSHAL_CONFIG_DIR MARSHAL_DATA_DIR FLUTTER
		HOME="$work/home"
		PATH="$root/bin:$PATH"
		XDG_CONFIG_HOME="$work/home/.config"
		XDG_DATA_HOME="$work/home/.local/share"
		TMPDIR="$work/tmp"
		FAKE_LOG="$work/log"
		FAKE_STATE="$work/state"
		FAKE_MARSHAL_TEMPLATE="$root/marshal.tmpl"
		export HOME PATH XDG_CONFIG_HOME XDG_DATA_HOME TMPDIR FAKE_LOG FAKE_STATE FAKE_MARSHAL_TEMPLATE
		exec sh scripts/dev-daemon.sh "$@"
	) >"$work/out.txt" 2>"$work/err.txt" || rc=$?
}

# -------------------------------------------------------------- assertions --

expect_rc_zero() {
	if [ "$rc" -ne 0 ]; then
		fail "exit code $rc, wanted 0 (stderr: $(head -n 2 "$work/err.txt" | tr '\n' ' '))"
	fi
}

expect_rc_nonzero() {
	if [ "$rc" -eq 0 ]; then
		fail "exit code 0, wanted a refusal"
	fi
}

expect_empty() {
	if [ -s "$1" ]; then
		fail "${1##*/} is not empty: $(tr '\n' ';' <"$1")"
	fi
}

expect_log() {
	if ! grep -q -- "$2" "$1"; then
		fail "no '$2' in ${1##*/}: $(tr '\n' ';' <"$1")"
	fi
}

expect_no_log() {
	if grep -q -- "$2" "$1"; then
		fail "'$2' in ${1##*/}: $(tr '\n' ';' <"$1")"
	fi
}

expect_err() {
	if ! grep -q -- "$1" "$work/err.txt"; then
		fail "stderr does not say '$1': $(tr '\n' ' ' <"$work/err.txt")"
	fi
}

expect_out() {
	if ! grep -q -- "$1" "$work/out.txt"; then
		fail "stdout does not say '$1': $(tr '\n' ';' <"$work/out.txt")"
	fi
}

expect_no_service_mutation() {
	if [ -s "$work/log/service.log" ]; then
		if grep -Eq '(^| )(restart|start|stop|enable|kickstart|bootstrap|bootout|daemon-reload)( |$)' "$work/log/service.log"; then
			fail "the helper touched the service: $(tr '\n' ';' <"$work/log/service.log")"
		fi
	fi
}

expect_live_untouched() {
	while read -r path hash; do
		if [ ! -e "$work/repo/$path" ]; then
			fail "$path disappeared"
			continue
		fi
		now=$(hash_of "$work/repo/$path")
		if [ "$now" != "$hash" ]; then
			fail "$path changed ($hash -> $now)"
		fi
	done <"$work/live.before"
}

# expect_binaries_untouched is expect_live_untouched for a run that may rewrite
# the Studio: the two executables are what a restart would re-exec.
expect_binaries_untouched() {
	while read -r path hash; do
		case $path in
		marshal | webbridge) ;;
		*) continue ;;
		esac
		if [ ! -e "$work/repo/$path" ]; then
			fail "$path disappeared"
			continue
		fi
		now=$(hash_of "$work/repo/$path")
		if [ "$now" != "$hash" ]; then
			fail "$path changed ($hash -> $now)"
		fi
	done <"$work/live.before"
}

expect_live_changed() {
	while read -r path hash; do
		[ "$path" = "$1" ] || continue
		if [ ! -e "$work/repo/$path" ]; then
			fail "$path disappeared"
			return
		fi
		if [ "$(hash_of "$work/repo/$path")" = "$hash" ]; then
			fail "$path was not rebuilt"
		fi
		return
	done <"$work/live.before"
	fail "$path was never recorded"
}

# ------------------------------------------------------------ fake tools ----

# write_marshal renders the fake marshal. The stamp is what tells the old
# binary in the checkout apart from one the fake `go` just built: the fake
# records every call with the stamp of the binary that made it, so a case can
# check which location served the probe, the stage and the drain.
write_marshal() {
	sed "s|@STAMP@|$2|g" "$root/marshal.tmpl" >"$1"
	chmod +x "$1"
}

init_tools() {
	mkdir -p "$root/bin"
	cat >"$root/marshal.tmpl" <<'MARSHAL'
#!/bin/sh
# fake marshal for scripts/dev-daemon-drain_test.sh; build stamp @STAMP@
stamp='@STAMP@'
state=${FAKE_STATE:?}
log=${FAKE_LOG:?}
printf 'marshal %s %s\n' "$stamp" "$*" >>"$log/marshal.log"

json=0
for arg in "$@"; do
	if [ "$arg" = "--json" ]; then json=1; fi
done

case ${1:-} in
--version)
	printf 'marshal dev+%s\n' "$stamp"
	exit 0
	;;
daemon)
	shift
	sub=${1:-}
	if [ $# -gt 0 ]; then shift; fi
	case $sub in
	status)
		if [ ! -f "$state/status.json" ]; then
			echo 'fake marshal: the daemon is not answering' >&2
			exit 1
		fi
		if [ "$json" = 1 ]; then
			cat "$state/status.json"
		else
			printf 'service: running\nstaged: %s\n' "$(cat "$state/stage_id" 2>/dev/null || echo pair-staged)"
		fi
		exit 0
		;;
	stage)
		from=""
		while [ $# -gt 0 ]; do
			case $1 in
			--from) shift; from=${1:-} ;;
			--from=*) from=${1#--from=} ;;
			esac
			if [ $# -gt 0 ]; then shift; fi
		done
		printf 'stage from=%s\n' "$from" >>"$log/marshal.log"
		if [ -f "$state/stage_fail" ]; then
			echo 'fake marshal: staging failed' >&2
			exit 1
		fi
		pair=$(cat "$state/stage_id" 2>/dev/null || echo pair-staged)
		if [ "$json" = 1 ]; then
			printf '{"id":"%s","version":"dev+%s","dir":"%s/pairs/%s","source":"%s","marshal":{"name":"marshal","path":"%s/pairs/%s/marshal","digest":"sha256:aa","version":"dev+%s","size":1},"bridge":{"name":"webbridge","path":"%s/pairs/%s/webbridge","digest":"sha256:bb","version":"dev+%s","size":1}}\n' \
				"$pair" "$stamp" "$state" "$pair" "$from" "$state" "$pair" "$stamp" "$state" "$pair" "$stamp"
		else
			printf 'staged %s (dev+%s)\n' "$pair" "$stamp"
		fi
		exit 0
		;;
	restart)
		drain=0
		target=""
		while [ $# -gt 0 ]; do
			case $1 in
			--drain) drain=1 ;;
			--target) shift; target=${1:-} ;;
			--target=*) target=${1#--target=} ;;
			--cancel-drain)
				shift
				printf 'cancel %s\n' "${1:-}" >>"$log/marshal.log"
				;;
			esac
			if [ $# -gt 0 ]; then shift; fi
		done
		if [ "$drain" = 0 ]; then
			printf 'restart plain\n' >>"$log/marshal.log"
			exit 0
		fi
		printf 'drain target=%s\n' "$target" >>"$log/marshal.log"
		now=$(cat "$state/staged_now" 2>/dev/null || cat "$state/stage_id" 2>/dev/null || echo "$target")
		if [ "$now" != "$target" ]; then
			printf 'marshal daemon restart --drain: the staged pair is %s, not %s: stage the build you mean, or drop --target\n' "$now" "$target" >&2
			exit 1
		fi
		printf '%s\n' "$target" >"$state/drain_request"
		printf 'drain: draining drain-1 (target %s)\n' "$target"
		printf '  running %s, staged %s\n' "$(cat "$state/generation")" "$target"
		exit 0
		;;
	install)
		printf 'install\n' >>"$log/marshal.log"
		: >"$state/installed"
		cat >"$state/status.json" <<JSON
{"schemaVersion":1,"answering":true,"service":{"installed":true,"running":true,"pid":4242},"daemon":{"version":"dev+@STAMP@","capabilities":["durableRestartDrain"]}}
JSON
		exit 0
		;;
	esac
	;;
esac
printf 'fake marshal: unsupported call: %s\n' "$*" >&2
exit 2
MARSHAL

	cat >"$root/bin/go" <<'GO'
#!/bin/sh
log=${FAKE_LOG:?}
state=${FAKE_STATE:?}
printf 'go %s\n' "$*" >>"$log/go.log"
if [ -f "$state/go_fail" ]; then
	echo 'fake go: the build failed' >&2
	exit 1
fi
out=.
prev=""
for arg in "$@"; do
	if [ "$prev" = "-o" ]; then out=$arg; fi
	prev=$arg
done
if [ "$out" = "." ]; then out=$(pwd -P); fi
n=$(cat "$state/builds" 2>/dev/null || echo 0)
n=$((n + 1))
printf '%s\n' "$n" >"$state/builds"
stamp="built-$n"
mkdir -p "$out"
sed "s|@STAMP@|$stamp|g" "$FAKE_MARSHAL_TEMPLATE" >"$out/marshal"
chmod +x "$out/marshal"
printf 'built webbridge %s\n' "$stamp" >"$out/webbridge"
chmod +x "$out/webbridge"
printf 'built %s stamp %s cksum %s\n' "$out/marshal" "$stamp" "$(cksum <"$out/marshal" | awk '{print $1 "-" $2}')" >>"$log/go.log"
exit 0
GO

	cat >"$root/bin/podman" <<'RUNTIME'
#!/bin/sh
tool=$(basename "$0")
log=${FAKE_LOG:?}
state=${FAKE_STATE:?}
printf '%s %s\n' "$tool" "$*" >>"$log/image.log"
case ${1:-} in
build)
	ctx=""
	for arg in "$@"; do ctx=$arg; done
	if [ -f "$ctx/marshal" ]; then
		printf '%s context %s marshal-cksum %s\n' "$tool" "$ctx" "$(cksum <"$ctx/marshal" | awk '{print $1 "-" $2}')" >>"$log/image.log"
	fi
	: >"$state/image"
	printf '1700000000\n' >"$state/image-label"
	exit 0
	;;
image)
	if [ ! -f "$state/image" ]; then
		exit 1
	fi
	case "$*" in
	*"-f"*) cat "$state/image-label" ;;
	esac
	exit 0
	;;
esac
exit 0
RUNTIME
	cp "$root/bin/podman" "$root/bin/docker"

	cat >"$root/bin/systemctl" <<'SYSTEMCTL'
#!/bin/sh
printf 'systemctl %s\n' "$*" >>"${FAKE_LOG:?}/service.log"
case "$*" in
*" show "*)
	printf 'LoadState=%s\nActiveState=%s\nMainPID=%s\n' "${FAKE_LOAD:-loaded}" "${FAKE_ACTIVE:-active}" "${FAKE_PID:-4242}"
	;;
esac
exit 0
SYSTEMCTL

	cat >"$root/bin/launchctl" <<'LAUNCHCTL'
#!/bin/sh
printf 'launchctl %s\n' "$*" >>"${FAKE_LOG:?}/service.log"
exit 0
LAUNCHCTL

	cat >"$root/bin/uname" <<'UNAME'
#!/bin/sh
for arg in "$@"; do
	if [ "$arg" = "-s" ]; then
		printf '%s\n' "${FAKE_UNAME:-Linux}"
		exit 0
	fi
done
printf '%s\n' "${FAKE_UNAME:-Linux}"
UNAME

	cat >"$root/bin/flutter" <<'FLUTTER'
#!/bin/sh
printf 'flutter %s\n' "$*" >>"${FAKE_LOG:?}/studio.log"
out=""
prev=""
for arg in "$@"; do
	if [ "$prev" = "--output" ]; then out=$arg; fi
	prev=$arg
done
if [ -n "$out" ]; then
	mkdir -p "$out"
	printf 'new studio\n' >"$out/index.html"
fi
exit 0
FLUTTER

	cat >"$root/bin/tailscale" <<'TAILSCALE'
#!/bin/sh
exit 0
TAILSCALE

	chmod +x "$root/bin"/*
}

# ---------------------------------------------------------------- cases -----

case_offline_installed() {
	begin offline-installed
	install_unit
	write_status false true true '["durableRestartDrain"]'
	live_before
	run_helper
	expect_rc_nonzero
	expect_empty "$work/log/go.log"
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_no_log "$work/log/marshal.log" 'install'
	expect_no_service_mutation
	expect_live_untouched
	expect_err 'not answering'
	finish_case
}

case_offline_install_options() {
	begin offline-install-options
	install_unit
	write_status false true true '["durableRestartDrain"]'
	live_before
	run_helper --install --studio --dev-image
	expect_rc_nonzero
	expect_empty "$work/log/go.log"
	expect_empty "$work/log/studio.log"
	expect_empty "$work/log/image.log"
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_no_log "$work/log/marshal.log" 'install'
	expect_no_service_mutation
	expect_live_untouched
	finish_case
}

case_unsupported() {
	begin unsupported
	install_unit
	write_status true true true '[]'
	live_before
	run_helper
	expect_rc_nonzero
	expect_empty "$work/log/go.log"
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_no_service_mutation
	expect_live_untouched
	expect_err 'durableRestartDrain'
	expect_err 'adopt-generation'
	finish_case
}

case_failed_build() {
	begin failed-build
	install_unit
	write_status true true true '["durableRestartDrain"]'
	: >"$work/state/go_fail"
	live_before
	run_helper
	expect_rc_nonzero
	expect_log "$work/log/go.log" 'build'
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_no_service_mutation
	expect_live_untouched
	expect_err 'build'
	finish_case
}

case_replaced_target() {
	begin replaced-target
	install_unit
	write_status true true true '["durableRestartDrain"]'
	printf 'pair-a\n' >"$work/state/stage_id"
	printf 'pair-b\n' >"$work/state/staged_now"
	live_before
	run_helper
	expect_rc_nonzero
	expect_log "$work/log/marshal.log" 'stage from='
	expect_log "$work/log/marshal.log" 'drain target=pair-a'
	expect_no_log "$work/log/marshal.log" 'cancel '
	expect_no_service_mutation
	expect_live_untouched
	expect_err 'the staged pair is pair-b, not pair-a'
	finish_case
}

case_no_build() {
	begin no-build
	install_unit
	write_status true true true '["durableRestartDrain"]'
	live_before
	run_helper --no-build
	expect_rc_zero
	expect_empty "$work/log/go.log"
	expect_log "$work/log/marshal.log" "stage from=$work/repo"
	expect_log "$work/log/marshal.log" 'drain target=pair-staged'
	expect_no_log "$work/log/marshal.log" 'cancel '
	expect_no_service_mutation
	expect_live_untouched
	finish_case
}

case_no_restart() {
	begin no-restart
	install_unit
	write_status true true true '["durableRestartDrain"]'
	live_before
	run_helper --no-restart
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_no_service_mutation
	expect_live_untouched
	expect_out 'pair-staged'
	expect_out 'marshal daemon restart --drain --target pair-staged'
	finish_case
}

case_install_live() {
	begin install-live
	install_unit
	write_status true true true '["durableRestartDrain"]'
	live_before
	run_helper --install
	expect_rc_nonzero
	expect_empty "$work/log/go.log"
	expect_no_log "$work/log/marshal.log" 'install'
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_service_mutation
	expect_live_untouched
	expect_err 'adopt-generation'
	finish_case
}

case_dev_image() {
	begin dev-image
	install_unit
	write_status true true true '["durableRestartDrain"]'
	live_before
	old=$(hash_of "$work/repo/marshal")
	run_helper --dev-image
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'drain target=pair-staged'
	built=$(sed -n 's/^built \(.*\)\/marshal stamp built-[0-9]* cksum \([0-9-]*\)$/\2/p' "$work/log/go.log")
	if [ -z "$built" ]; then
		fail "the build recorded no checksum: $(tr '\n' ';' <"$work/log/go.log")"
	fi
	copied=$(sed -n 's/^[a-z]* context .* marshal-cksum \([0-9-]*\)$/\1/p' "$work/log/image.log")
	if [ -z "$copied" ]; then
		fail "the image build copied no marshal: $(tr '\n' ';' <"$work/log/image.log")"
	fi
	if [ "$built" != "$copied" ]; then
		fail "the image holds $copied, but the staged marshal is $built"
	fi
	if [ "$copied" = "$old" ]; then
		fail "the image was built from the checkout's old marshal"
	fi
	expect_out 'built from the staged marshal'
	expect_live_untouched
	finish_case
}

case_studio_only() {
	begin studio-only
	install_unit
	write_status true true true '["durableRestartDrain"]'
	live_before
	run_helper --studio --no-build --no-restart
	expect_rc_zero
	expect_empty "$work/log/go.log"
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_log "$work/log/studio.log" 'build web'
	expect_no_service_mutation
	expect_binaries_untouched
	if ! grep -q 'new studio' "$work/repo/share/marshal/studio/index.html"; then
		fail 'the Studio was not rebuilt'
	fi
	finish_case
}

case_studio_only_offline() {
	begin studio-only-offline
	install_unit
	write_status false true true '["durableRestartDrain"]'
	live_before
	run_helper --studio --no-build --no-restart
	expect_empty "$work/log/go.log"
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_service_mutation
	# The Studio's files are read on each request, so a Studio-only refresh
	# touches neither a binary nor the service even while the daemon is silent.
	if ! grep -q 'new studio' "$work/repo/share/marshal/studio/index.html"; then
		fail 'the Studio was not rebuilt'
	fi
	expect_binaries_untouched
	finish_case
}

case_busy() {
	begin busy
	install_unit
	write_status true true true '["durableRestartDrain"]'
	live_before
	run_helper
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'drain target=pair-staged'
	expect_no_log "$work/log/marshal.log" 'cancel '
	expect_no_service_mutation
	expect_live_untouched
	expect_out 'drain-1'
	if [ "$(cat "$work/state/generation")" != "pair-running" ]; then
		fail "the running generation changed: $(cat "$work/state/generation")"
	fi
	finish_case
}

case_bootstrap() {
	begin bootstrap
	live_before
	run_helper
	expect_rc_zero
	expect_log "$work/log/go.log" "built $work/repo/marshal"
	expect_log "$work/log/marshal.log" 'install'
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_live_changed marshal
	finish_case
}

init_tools
case_offline_installed
case_offline_install_options
case_unsupported
case_failed_build
case_replaced_target
case_no_build
case_no_restart
case_install_live
case_dev_image
case_studio_only
case_studio_only_offline
case_busy
case_bootstrap

if [ "$failures" -ne 0 ]; then
	printf '%d assertion(s) failed\n' "$failures" >&2
	exit 1
fi
printf 'all cases passed\n'
