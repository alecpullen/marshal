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
# POSIX sh, no bashisms: run it as `sh scripts/dev-daemon-drain_test.sh`. With no
# argument it runs every case; name one or more cases to run only those, plus
# any supporting case they name:
#
#   sh scripts/dev-daemon-drain_test.sh                    # all cases
#   sh scripts/dev-daemon-drain_test.sh legacy-adoption    # the first-adoption
#                                                          # journey alone
#
# Linux only: the fake `uname` answers Linux, so the helper takes the systemd
# path (a launchd fake exists so a stray call is recorded rather than executed).
# The macOS layout is not faked here: the plist, the stable launcher's path and
# the launcher's byte-for-byte copy are asserted from the production renderers
# in internal/daemon/generation_launcher_test.go, which is where a signing case
# can be read back without a Mac.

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
	# The two paths production resolves for this fixture's environment: the
	# unit Manager.UnitPath() writes under XDG_CONFIG_HOME, and the daemon
	# directory PathsForInstance() derives under XDG_DATA_HOME. Every layout
	# assertion below is against these, never a path of the fixture's own
	# invention.
	daemon_dir=$work/home/.local/share/marshal/daemon
	unit_file=$work/home/.config/systemd/user/marshal-daemon.service
	unit_hash=""
	launcher_argv=""
	cp "$here/dev-daemon.sh" "$work/repo/scripts/dev-daemon.sh"
	cp "$here/compress-studio.sh" "$work/repo/scripts/compress-studio.sh"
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
# installed, whether it runs, and the capability list. The two optional
# arguments name the running and staged pairs, so a case can show a managed
# daemon serving the pair its launcher runs, and a third names the Studio
# directory it serves — `daemon.studioDir`, which is what the unit's
# --studio-dir reaches the process as.
#
# The fourth names how that directory is spelled, because the helper reads
# either spelling: `both` (the default) writes `studioDir` and the unit's own
# argument list, `studio-dir` writes only the field, and `args` and
# `args-equals` write only the argument list, in the comma form and in the
# `--studio-dir=DIR` form a unit may use. A daemon whose directory does not
# exist yet reports no `studioDir` at all — `omitempty` drops the field — so the
# argument list alone is a shape production produces. Each spelling needs a case
# of its own, or a typo in one of the helper's patterns would ship invisibly.
write_status() {
	running=${5:-pair-running}
	staged=${6:-pair-staged}
	studio=${7:-}
	spelling=${8:-both}
	studio_field=""
	args_field=""
	if [ -n "$studio" ]; then
		case $spelling in
		both)
			studio_field=", \"studioDir\": \"$studio\""
			# The unit's own arguments, which is where --studio-dir reaches the
			# process: the helper reads the served directory from either.
			args_field=", \"serviceArgs\": [\"--socket\", \"$daemon_dir/marshal.sock\", \"--studio-dir\", \"$studio\"]"
			;;
		studio-dir)
			studio_field=", \"studioDir\": \"$studio\""
			;;
		args)
			args_field=", \"serviceArgs\": [\"--socket\", \"$daemon_dir/marshal.sock\", \"--studio-dir\", \"$studio\"]"
			;;
		args-equals)
			args_field=", \"serviceArgs\": [\"--socket\", \"$daemon_dir/marshal.sock\", \"--studio-dir=$studio\"]"
			;;
		*)
			# A case's own mistake, said out loud rather than testing nothing.
			fail "write_status: unknown studio spelling '$spelling'"
			;;
		esac
	fi
	cat >"$work/state/status.json" <<JSON
{
  "schemaVersion": 1,
  "answering": $1,
  "service": {"installed": $2, "running": $3, "pid": 4242},
  "daemon": {"version": "dev+pair-running", "capabilities": $4$studio_field$args_field},
  "drain": {
    "instanceId": "fixture",
    "revision": 1,
    "running": {"id": "$running", "version": "dev+pair-running"},
    "staged": {"id": "$staged", "version": "dev+built-1"}
  }
}
JSON
}

# install_unit writes the unit a release before managed generations installed:
# the webbridge itself as ExecStart, with its service arguments spelled out and
# the daemon directory's own paths — the layout internal/daemon's UnitSpec.Args
# and Manager.UnitPath produce for this HOME and XDG_CONFIG_HOME.
install_unit() {
	mkdir -p "${unit_file%/*}"
	cat >"$unit_file" <<UNIT
[Unit]
Description=Marshal daemon

[Service]
ExecStart="$work/repo/webbridge" "--socket" "$daemon_dir/marshal.sock" "--state-dir" "$daemon_dir/state" "--workspace" "$daemon_dir/fleet.json" "--marshal-bin" "$work/repo/marshal" "--idle-session-timeout" "30m0s" "--max-concurrent" "8" "--egress" "off"
Environment="PATH=/usr/local/bin:/usr/bin:/bin"
Restart=on-failure
StandardOutput=append:$daemon_dir/webbridge.log
StandardError=append:$daemon_dir/webbridge.log

[Install]
WantedBy=default.target
UNIT
}

# install_named_unit writes the unit `marshal daemon install --instance NAME`
# leaves behind: a unit of its own beside the default one, naming this
# checkout's binaries. The fixture installs no default unit in that case, so
# the host reads as uninstalled unless the helper looks for this one.
install_named_unit() {
	mkdir -p "${unit_file%/*}"
	cat >"${unit_file%/*}/marshal-daemon-$1.service" <<UNIT
[Unit]
Description=Marshal daemon ($1)

[Service]
ExecStart="$work/repo/webbridge" "--socket" "$daemon_dir/marshal.sock" "--state-dir" "$daemon_dir/state" "--marshal-bin" "$work/repo/marshal"
Restart=on-failure

[Install]
WantedBy=default.target
UNIT
}

# write_legacy_status is a daemon from before managed generations: it answers,
# it serves no durable restart, and its passive selfRestart is already pending
# because the binaries on disk moved underneath it. That pending restart is the
# old daemon's own decision, held in its existing waiting reason.
write_legacy_status() {
	cat >"$work/state/status.json" <<JSON
{
  "schemaVersion": 1,
  "answering": true,
  "service": {"installed": true, "running": true, "pid": 4242},
  "daemon": {
    "version": "dev+legacy",
    "capabilities": [],
    "restart": {
      "reasons": ["a new webbridge build was found on disk"],
      "waitingFor": "2 project runs"
    }
  }
}
JSON
}

# unit_before and expect_unit_untouched pin the service unit: a helper run that
# must not become the first adoption has to leave the file byte-identical, not
# merely leave it mentioning the same program.
unit_before() {
	unit_hash=$(hash_of "$unit_file")
}

expect_unit_untouched() {
	if [ ! -e "$unit_file" ]; then
		fail "the unit $unit_file disappeared"
		return
	fi
	now=$(hash_of "$unit_file")
	if [ "$now" != "$unit_hash" ]; then
		fail "the unit changed ($unit_hash -> $now): $(tr '\n' ';' <"$unit_file")"
	fi
}

# unit_exec_start prints the ExecStart words of the installed unit, one per
# line, so a case can name the program, the subcommand and the arguments after
# the separator separately. The fixture's own paths hold no spaces, so splitting
# on whitespace after stripping the platform's quotes is enough; production
# reads the same words back with each platform's own escaping
# (internal/daemon unitProgramArgs).
unit_exec_start() {
	sed -n 's/^ExecStart=//p' "$unit_file" | sed -e 's/"//g' | tr -s ' ' '\n' | sed -e '/^$/d'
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

# run_fixture runs one command in the fixture's own environment: its HOME, its
# config, data and temp directories, its fake PATH and its fake tools' log and
# state. Every executable a case starts goes through here, so none of them can
# resolve a path from the developer's machine.
run_fixture() {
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
		exec "$@"
	) >"$work/out.txt" 2>"$work/err.txt" || rc=$?
}

run_helper() {
	# dev-daemon.sh declares bash (`#!/usr/bin/env bash`) and uses arrays, so the
	# fixture must run it with bash. Running it with `sh` works on a host whose
	# /bin/sh is bash and fails on one whose /bin/sh is dash, which is exactly the
	# difference a CI runner has.
	run_fixture bash scripts/dev-daemon.sh "$@"
}

# run_marshal runs the checkout's marshal directly, which is how the operator's
# own commands (stage, install --adopt-generation, status) are exercised: the
# helper is not the only way to reach the daemon.
run_marshal() {
	run_fixture "$work/repo/marshal" "$@"
}

# run_unit_exec_start runs what the installed unit's ExecStart names. The
# fixture's paths hold no spaces, so recovering the words is enough; production
# reads the same words back with each platform's own escaping
# (internal/daemon/unitProgramArgs).
run_unit_exec_start() {
	set --
	while IFS= read -r word; do
		set -- "$@" "$word"
	done <<EOF
$(unit_exec_start)
EOF
	run_fixture "$@"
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
# check which location served the probe, the stage and the drain. The version
# defaults to dev+<stamp>, which is what a build without a -ldflags stamp
# reports; the fake `go` overrides it from the -ldflags it is given.
write_marshal() {
	sed -e "s|@STAMP@|$2|g" -e "s|@VERSION@|${3:-dev+$2}|g" "$root/marshal.tmpl" >"$1"
	chmod +x "$1"
}

init_tools() {
	mkdir -p "$root/bin"
	cat >"$root/marshal.tmpl" <<'MARSHAL'
#!/bin/sh
# fake marshal for scripts/dev-daemon-drain_test.sh; build stamp @STAMP@
stamp='@STAMP@'
version='@VERSION@'
state=${FAKE_STATE:?}
log=${FAKE_LOG:?}
printf 'marshal %s %s\n' "$stamp" "$*" >>"$log/marshal.log"

json=0
for arg in "$@"; do
	if [ "$arg" = "--json" ]; then json=1; fi
done

case ${1:-} in
--version)
	printf 'marshal %s\n' "$version"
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
		# The pair's private copies, in the layout drainstate.StagePair writes:
		# <state dir>/gen/<pair id>/{marshal,webbridge}. An adoption installs
		# the launcher from these bytes and serves this directory, so the
		# fixture keeps them rather than only naming them.
		daemon_dir=${XDG_DATA_HOME:?}/marshal/daemon
		gen="$daemon_dir/state/gen/$pair"
		mkdir -p "$gen"
		for file in marshal webbridge; do
			if [ -x "$from/$file" ]; then
				cp "$from/$file" "$gen/$file"
				chmod +x "$gen/$file"
			fi
		done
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
		supersede=""
		while [ $# -gt 0 ]; do
			case $1 in
			--drain) drain=1 ;;
			--target) shift; target=${1:-} ;;
			--target=*) target=${1#--target=} ;;
			--supersede) shift; supersede=${1:-} ;;
			--supersede=*) supersede=${1#--supersede=} ;;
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
		now=$(cat "$state/staged_now" 2>/dev/null || cat "$state/stage_id" 2>/dev/null || echo "$target")
		daemon_dir=${XDG_DATA_HOME:?}/marshal/daemon
		mkdir -p "$daemon_dir/state"
		if [ -n "$supersede" ]; then
			# A retarget of the operation the daemon already holds. It is one
			# commit, so the fixture records the retarget and the one activation
			# that follows the drain settling — never a second request.
			printf 'drain supersede=%s target=%s\n' "$supersede" "$target" >>"$log/marshal.log"
			if [ "$now" != "$target" ]; then
				printf 'marshal daemon restart --drain: the staged pair is %s, not %s: stage the build you mean, or drop --target\n' "$now" "$target" >&2
				exit 1
			fi
			waiting=$(cat "$state/drain_waiting" 2>/dev/null || true)
			if [ "$waiting" != "$supersede" ]; then
				printf 'marshal daemon restart --supersede: the daemon records drain %s, not %s: --supersede retargets the operation it names\n' "${waiting:-none}" "$supersede" >&2
				exit 1
			fi
			printf '%s\n' "$target" >"$state/drain_request"
			printf '%s\n' "$target" >>"$state/activations"
			printf '%s\n' "$target" >"$daemon_dir/state/active"
			printf 'drain: draining %s (target %s)\n' "$supersede" "$target"
			printf '  running %s, staged %s\n' "$(cat "$state/generation")" "$target"
			exit 0
		fi
		printf 'drain target=%s\n' "$target" >>"$log/marshal.log"
		if [ "$now" != "$target" ]; then
			printf 'marshal daemon restart --drain: the staged pair is %s, not %s: stage the build you mean, or drop --target\n' "$now" "$target" >&2
			exit 1
		fi
		printf '%s\n' "$target" >"$state/drain_request"
		if [ -f "$state/busy_drain" ]; then
			# A daemon with admitted work: the request waits, keeps an identity,
			# and is what a later staged pair supersedes. Nothing is activated.
			seq=$(cat "$state/drain_seq" 2>/dev/null || echo 0)
			seq=$((seq + 1))
			printf '%s\n' "$seq" >"$state/drain_seq"
			id="drain-$seq"
			printf '%s\n' "$id" >"$state/drain_waiting"
			cat >"$state/status.json" <<JSON
{"schemaVersion":1,"answering":true,"service":{"installed":true,"running":true,"pid":4242},"daemon":{"version":"dev+@STAMP@","capabilities":["durableRestartDrain"]},"drain":{"instanceId":"fixture","revision":$seq,"operationId":"$id","phase":"draining","running":{"id":"pair-running","version":"dev+@STAMP@"},"staged":{"id":"$target","version":"dev+@STAMP@"}}}
JSON
			printf 'drain: draining %s (target %s)\n' "$id" "$target"
			printf '  running %s, staged %s\n' "$(cat "$state/generation")" "$target"
			exit 0
		fi
		# The fixture daemon has no admitted work, so the drain it accepted
		# activates at once: the stable entry point serves the target from then
		# on. This is the pairing the plan asks the scenario to show — the
		# drain's target and the pair the launcher serves are the same one.
		printf '%s\n' "$target" >>"$state/activations"
		printf '%s\n' "$target" >"$daemon_dir/state/active"
		printf 'drain: draining drain-1 (target %s)\n' "$target"
		printf '  running %s, staged %s\n' "$(cat "$state/generation")" "$target"
		exit 0
		;;
	install)
		adopt=0
		for arg in "$@"; do
			if [ "$arg" = "--adopt-generation" ]; then adopt=1; fi
		done
		if [ "$adopt" = 0 ]; then
			printf 'install\n' >>"$log/marshal.log"
			: >"$state/installed"
			cat >"$state/status.json" <<JSON
{"schemaVersion":1,"answering":true,"service":{"installed":true,"running":true,"pid":4242},"daemon":{"version":"dev+@STAMP@","capabilities":["durableRestartDrain"]}}
JSON
			exit 0
		fi
		printf 'install adopt-generation\n' >>"$log/marshal.log"
		: >"$state/installed"
		# The first adoption: the unit that is already installed is migrated to
		# the stable entry point. The pair must be staged and verified first, the
		# launcher is a byte-for-byte copy of that pair's marshal, and the
		# installed unit's own service arguments are carried forward verbatim
		# after the launcher's separator — production's AdoptGeneration and
		# LaunchEntry.Argv.
		daemon_dir=${XDG_DATA_HOME:?}/marshal/daemon
		launcher="$daemon_dir/launcher/marshal"
		unit_file="${XDG_CONFIG_HOME:?}/systemd/user/marshal-daemon.service"
		pair=$(cat "$state/stage_id" 2>/dev/null || echo pair-staged)
		gen="$daemon_dir/state/gen/$pair"
		if [ ! -x "$gen/marshal" ] || [ ! -x "$gen/webbridge" ]; then
			printf 'fake marshal: install --adopt-generation: no verified pair is staged in %s; stage the candidate with `marshal daemon stage --from DIR` first, so the migration adopts a pair it can verify\n' "$daemon_dir/state" >&2
			exit 1
		fi
		if [ ! -f "$unit_file" ]; then
			printf 'fake marshal: install --adopt-generation: %s is not installed, so there is no running unit to migrate; install it without the flag\n' "$unit_file" >&2
			exit 1
		fi
		mkdir -p "$daemon_dir/launcher" "$daemon_dir/state"
		cp "$gen/marshal" "$launcher"
		chmod 755 "$launcher"
		printf '%s\n' "$pair" >"$daemon_dir/state/active"
		# The words the installed unit ran, so they can be carried verbatim. The
		# fixture's paths hold no spaces, so stripping the platform's quotes is
		# enough; production reads them with each platform's own escaping.
		set -- $(sed -n 's/^ExecStart=//p' "$unit_file" | sed -e 's/"//g')
		{
			printf '[Unit]\nDescription=Marshal daemon\n\n[Service]\n'
			printf 'ExecStart="%s" "daemon" "launch-generation" "--daemon-dir" "%s" "--state-dir" "%s/state" "--log" "%s/webbridge.log" "--"' \
				"$launcher" "$daemon_dir" "$daemon_dir" "$daemon_dir"
			for word in "$@"; do printf ' "%s"' "$word"; done
			# The pair's webbridge runs from the state directory, which holds no
			# Studio, so the Studio found beside the installed webbridge is named
			# to it, unless the unit already names one.
			studio="${1%/*}/share/marshal/studio"
			case " $* " in
			*" --studio-dir "*) ;;
			*) if [ -f "$studio/index.html" ]; then printf ' "--studio-dir" "%s"' "$studio"; fi ;;
			esac
			printf '\n'
			printf 'Environment="PATH=/usr/local/bin:/usr/bin:/bin"\n'
			printf 'Restart=on-failure\n'
			printf 'StandardOutput=append:%s/webbridge.log\n' "$daemon_dir"
			printf 'StandardError=append:%s/webbridge.log\n' "$daemon_dir"
			printf '\n[Install]\nWantedBy=default.target\n'
		} >"$unit_file"
		cat >"$state/status.json" <<JSON
{"schemaVersion":1,"answering":true,"service":{"installed":true,"running":true,"pid":4242},"daemon":{"version":"dev+@STAMP@","capabilities":["durableRestartDrain"]},"drain":{"instanceId":"fixture","revision":2,"running":{"id":"$pair","version":"dev+@STAMP@"},"staged":{"id":"$pair","version":"dev+@STAMP@"}}}
JSON
		printf 'unit: %s\n' "$unit_file"
		printf 'launcher: %s\n' "$launcher"
		printf 'generation: %s (dev+%s)\n' "$pair" "$stamp"
		exit 0
		;;
	launch-generation)
		# The stable entry point: it decides which verified generation to run
		# from the instance's private state, not from the unit. The fixture's
		# daemon records the pair it activated, so the scenario can observe
		# which generation this entry point serves.
		state_dir=""
		while [ $# -gt 0 ]; do
			case $1 in
			--state-dir) shift; state_dir=${1:-} ;;
			--state-dir=*) state_dir=${1#--state-dir=} ;;
			--daemon-dir | --log | --instance) shift ;;
			--daemon-dir=* | --log=* | --instance=*) ;;
			--) shift; break ;;
			esac
			if [ $# -gt 0 ]; then shift; fi
		done
		pair=$(cat "${state_dir:-$state}/active" 2>/dev/null || true)
		if [ -z "$pair" ]; then
			printf 'fake launcher: no verified generation is staged in %s; stage a pair with `marshal daemon stage --from DIR` and adopt it with `marshal daemon install --adopt-generation`\n' "${state_dir:-$state}" >&2
			exit 1
		fi
		printf 'launch-generation serving %s\n' "$pair"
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
ldflags=""
prev=""
for arg in "$@"; do
	if [ "$prev" = "-o" ]; then out=$arg; fi
	if [ "$prev" = "-ldflags" ]; then ldflags=$arg; fi
	prev=$arg
done
if [ "$out" = "." ]; then out=$(pwd -P); fi
n=$(cat "$state/builds" 2>/dev/null || echo 0)
n=$((n + 1))
printf '%s\n' "$n" >"$state/builds"
stamp="built-$n"
# The -ldflags a release stamps, so the fake binary reports the version the
# helper computed: -X main.version=dev+<12 hex>[+dirty]. Without one the
# version is dev+<build stamp>, which is what the helper printed before it
# stamped anything of its own.
version="dev+$stamp"
case $ldflags in
*main.version=*)
	version=${ldflags#*main.version=}
	version=${version%% *}
	;;
esac
printf 'ldflags %s\n' "$ldflags" >>"$log/go.log"
mkdir -p "$out"
sed -e "s|@STAMP@|$stamp|g" -e "s|@VERSION@|$version|g" "$FAKE_MARSHAL_TEMPLATE" >"$out/marshal"
chmod +x "$out/marshal"
printf 'built webbridge %s\n' "$stamp" >"$out/webbridge"
chmod +x "$out/webbridge"
printf 'built %s stamp %s cksum %s\n' "$out/marshal" "$stamp" "$(cksum <"$out/marshal" | awk '{print $1 "-" $2}')" >>"$log/go.log"
exit 0
GO

	# git answers for the nearest ancestor holding a .fake-git-HEAD, so a
	# checkout nested inside another one has a commit of its own and a case can
	# tell the two apart. A directory with no .fake-git-HEAD above it is not a
	# repository, which is the fixture's default: nothing is stamped, and the
	# build reports what it reported before this stamping existed.
	cat >"$root/bin/git" <<'GIT'
#!/bin/sh
log=${FAKE_LOG:?}
printf 'git %s\n' "$*" >>"$log/git.log"
dir=$(pwd -P)
prev=""
for arg in "$@"; do
	if [ "$prev" = "-C" ]; then dir=$arg; fi
	prev=$arg
done
marker=""
while :; do
	if [ -f "$dir/.fake-git-HEAD" ]; then
		marker=$dir
		break
	fi
	if [ "$dir" = "/" ]; then
		break
	fi
	dir=$(dirname "$dir")
done
if [ -z "$marker" ]; then
	printf 'fatal: not a git repository (or any of the parent directories): .git\n' >&2
	exit 128
fi
case "$*" in
*"rev-parse HEAD"*)
	cat "$marker/.fake-git-HEAD"
	;;
*"status --porcelain"*)
	if [ -f "$marker/.fake-git-dirty" ]; then
		printf ' M modified.go\n'
	fi
	;;
*)
	printf 'fake git: unsupported call: %s\n' "$*" >&2
	exit 2
	;;
esac
exit 0
GIT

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

# case_scratch_removed pins what the helper's own cleanup means for a drain it
# leaves running. The build is staged out of a scratch directory that is deleted
# when the helper exits; the drain is requested for the pair, and the pair's
# private copies are what stay, so nothing the daemon later verifies or launches
# lives in the directory that is gone.
case_scratch_removed() {
	begin scratch-removed
	install_unit
	write_status true true true '["durableRestartDrain"]'
	live_before
	run_helper
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'drain target=pair-staged'
	from=$(sed -n 's/^stage from=\(.*\)$/\1/p' "$work/log/marshal.log" | head -n 1)
	case $from in
	"$work/tmp"/dev-daemon-stage.*) ;;
	*) fail "the pair was staged from '$from', not a scratch directory under TMPDIR" ;;
	esac
	if [ -e "$from" ]; then
		fail "the scratch directory $from outlived the helper"
	fi
	for file in marshal webbridge; do
		if [ ! -x "$daemon_dir/state/gen/pair-staged/$file" ]; then
			fail "the staged pair lost its private copy of $file with the scratch directory"
		fi
	done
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
	expect_log "$work/log/studio.log" 'build web --wasm'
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

# case_named_instance is a host whose daemon is a named instance: its unit is
# marshal-daemon-work.service beside the default path, and the default unit does
# not exist. The helper drives the default instance only, so without a check
# this host would read as uninstalled and the run would build over ./marshal and
# ./webbridge — the executables that unit names.
case_named_instance() {
	begin named-instance
	install_named_unit work
	live_before
	run_helper
	expect_rc_nonzero
	expect_empty "$work/log/go.log"
	expect_no_log "$work/log/marshal.log" 'install'
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_no_service_mutation
	expect_live_untouched
	expect_err 'marshal-daemon-work.service'
	expect_err 'named instance'
	finish_case
}

# case_legacy_adoption is the first-adoption procedure of
# docs/daemon/durable-restart-first-adoption.md, run against the fixture's own
# service layout: a unit a release before managed generations installed, a busy
# daemon that cannot drain, its passive selfRestart already pending, the
# operator's controlled migration, and the drain that follows it.
case_legacy_adoption() {
	begin legacy-adoption
	install_unit
	write_legacy_status
	live_before
	unit_before
	unit_exec_start >"$work/legacy.argv"
	restart_before=$(hash_of "$work/state/status.json")

	# 1. The normal helper refuses while the legacy daemon is busy. It builds
	#    nothing, stages nothing, requests no drain and sends no plain restart,
	#    and every watched artifact — the two binaries, the Studio and the
	#    unit — is byte-identical afterwards.
	run_helper
	expect_rc_nonzero
	expect_empty "$work/log/go.log"
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_no_log "$work/log/marshal.log" 'restart plain'
	expect_no_log "$work/log/marshal.log" 'install'
	expect_no_service_mutation
	expect_live_untouched
	expect_unit_untouched
	expect_err 'durableRestartDrain'
	expect_err 'adopt-generation'

	# 2. The old build's passive selfRestart is already pending, with its own
	#    waiting reason. The helper neither turns it into a drain nor sends a
	#    second restart, and it leaves the daemon's own status untouched.
	expect_log "$work/state/status.json" 'a new webbridge build was found on disk'
	expect_log "$work/state/status.json" '2 project runs'
	if [ "$(hash_of "$work/state/status.json")" != "$restart_before" ]; then
		fail 'the helper rewrote the legacy daemon status'
	fi

	# 3. The controlled idle migration. A candidate is built into a private
	#    directory and staged, and then the candidate's own marshal adopts the
	#    installed unit — the one planned service transition.
	run_fixture go build -o "$work/candidate" ./cmd/marshal ./cmd/webbridge
	expect_rc_zero
	printf 'pair-adopted\n' >"$work/state/stage_id"
	run_marshal daemon stage --from "$work/candidate"
	expect_rc_zero
	expect_log "$work/log/marshal.log" "stage from=$work/candidate"
	run_fixture "$work/candidate/marshal" daemon install --adopt-generation
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'install adopt-generation'

	# The stable entry point is the launcher production's LauncherPath names,
	# it is a byte-for-byte copy of the staged marshal (a signed build keeps
	# its signature), and the unit now starts it instead of the webbridge.
	launcher="$daemon_dir/launcher/marshal"
	if [ ! -x "$launcher" ]; then
		fail "no executable launcher at $launcher"
	fi
	if [ ! -e "$launcher" ] || [ "$(hash_of "$launcher")" != "$(hash_of "$work/candidate/marshal")" ]; then
		fail 'the launcher is not a byte-for-byte copy of the staged marshal'
	fi
	if [ "$(unit_exec_start | sed -n 1p)" != "$launcher" ]; then
		fail "the unit does not start the launcher: $(unit_exec_start | tr '\n' ' ')"
	fi
	if [ "$(unit_exec_start | sed -n 2p)" != 'daemon' ] || [ "$(unit_exec_start | sed -n 3p)" != 'launch-generation' ]; then
		fail 'the unit does not run the launcher subcommand'
	fi
	# The installed unit's own service arguments follow the separator verbatim,
	# so a flag only the old unit knew (--max-concurrent 8) is not lost to a
	# re-render, and the Studio beside the installed webbridge is named to the
	# pair's webbridge, which has none beside itself.
	unit_exec_start | awk 'seen { print } /^--$/ { seen = 1 }' >"$work/adopted.argv"
	{
		cat "$work/legacy.argv"
		printf '%s\n' --studio-dir "$work/repo/share/marshal/studio"
	} >"$work/want.argv"
	if ! cmp -s "$work/want.argv" "$work/adopted.argv"; then
		fail "the adopted unit does not carry the installed arguments and the Studio: $(tr '\n' ' ' <"$work/adopted.argv")"
	fi
	# And the entry point the unit now runs serves the pair the migration
	# adopted, not the binary the old unit started.
	run_unit_exec_start
	expect_rc_zero
	expect_out 'launch-generation serving pair-adopted'

	# 4. The next busy update drains normally through the same helper: it
	#    stages a new pair and names that pair as the drain target, and the
	#    stable entry point serves it without the unit changing again.
	write_status true true true '["durableRestartDrain"]' pair-adopted pair-staged
	printf 'pair-staged\n' >"$work/state/stage_id"
	live_before
	unit_before
	run_helper
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'stage from='
	expect_log "$work/log/marshal.log" 'drain target=pair-staged'
	expect_no_log "$work/log/marshal.log" 'restart plain'
	expect_no_service_mutation
	expect_live_untouched
	expect_unit_untouched
	run_unit_exec_start
	expect_rc_zero
	expect_out 'launch-generation serving pair-staged'
	finish_case
}

# case_adopt is `scripts/dev-daemon.sh --adopt`: the operator's positive
# decision to run the first-adoption window now. Against a legacy daemon that
# answers without durable restarts — the state the plain helper refuses — it
# builds outside every watched path, stages the pair, and performs the one
# planned service transition, so the installed unit starts the stable launcher.
# Once the host is managed, the flag is refused: the staged route is the update.
case_adopt() {
	begin adopt
	install_unit
	write_legacy_status
	live_before
	unit_before
	unit_exec_start >"$work/legacy.argv"

	# 1. --no-restart stops after staging and names the command that adopts.
	run_helper --adopt --no-restart
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'install adopt-generation'
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_out 'adopt this pair with'
	expect_out 'daemon install --adopt-generation'
	expect_live_untouched
	expect_unit_untouched

	# 2. The full adoption: the build lands in a scratch directory, the pair is
	#    staged, and the installed unit is migrated to the stable launcher.
	run_helper --adopt
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'stage from='
	expect_log "$work/log/marshal.log" 'install adopt-generation'
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_no_log "$work/log/marshal.log" 'restart plain'
	expect_no_log "$work/log/go.log" "built $work/repo/marshal"
	expect_live_untouched
	launcher="$daemon_dir/launcher/marshal"
	if [ ! -x "$launcher" ]; then
		fail "no executable launcher at $launcher"
	fi
	built_from=$(sed -n 's/^stage from=//p' "$work/log/marshal.log" | tail -n 1)
	case $built_from in
	"$work/tmp"/dev-daemon-stage.*) ;;
	*) fail "the adopted pair was not staged from a scratch directory: '$built_from'" ;;
	esac
	if [ -e "$launcher" ] && [ "$(hash_of "$launcher")" != "$(hash_of "$daemon_dir/state/gen/pair-staged/marshal")" ]; then
		fail 'the launcher is not a byte-for-byte copy of the staged marshal'
	fi
	if [ "$(unit_exec_start | sed -n 1p)" != "$launcher" ]; then
		fail "the unit does not start the launcher: $(unit_exec_start | tr '\n' ' ')"
	fi
	if [ "$(unit_exec_start | sed -n 2p)" != 'daemon' ] || [ "$(unit_exec_start | sed -n 3p)" != 'launch-generation' ]; then
		fail 'the unit does not run the launcher subcommand'
	fi
	unit_exec_start | awk 'seen { print } /^--$/ { seen = 1 }' >"$work/adopted.argv"
	{
		cat "$work/legacy.argv"
		printf '%s\n' --studio-dir "$work/repo/share/marshal/studio"
	} >"$work/want.argv"
	if ! cmp -s "$work/want.argv" "$work/adopted.argv"; then
		fail "the adopted unit does not carry the installed arguments and the Studio: $(tr '\n' ' ' <"$work/adopted.argv")"
	fi
	run_unit_exec_start
	expect_rc_zero
	expect_out 'launch-generation serving pair-staged'

	# 3. The host is managed now: --adopt has nothing to migrate, and the flag
	#    is refused instead of rewriting the unit the staged route updates.
	unit_before
	build_count=$(wc -l <"$work/log/go.log")
	run_helper --adopt
	expect_rc_nonzero
	expect_err 'refusing --adopt'
	expect_err 'serves durable restarts'
	if [ "$(wc -l <"$work/log/go.log")" -ne "$build_count" ]; then
		fail 'the refused --adopt built something'
	fi
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_unit_untouched
	finish_case
}

# case_adopt_silent is --adopt on a host whose unit is installed but whose
# daemon is silent, and on a host with no unit at all. A silent installed unit
# is the state the plain helper refuses and the one an operator adopts out of;
# with no unit there is nothing to migrate, so --adopt is refused and the
# checkout's binaries stay untouched.
case_adopt_silent() {
	begin adopt-silent
	live_before

	# 1. No unit is installed: nothing to adopt, and the refusal writes nothing.
	run_helper --adopt
	expect_rc_nonzero
	expect_err 'refusing --adopt'
	expect_err 'no installed unit'
	expect_empty "$work/log/go.log"
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'install'
	expect_no_service_mutation
	expect_live_untouched

	# 2. An installed unit whose daemon does not answer adopts without one:
	#    staging and the transition need no answer from the dead daemon.
	install_unit
	unit_before
	run_helper --adopt
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'stage from='
	expect_log "$work/log/marshal.log" 'install adopt-generation'
	expect_no_log "$work/log/go.log" "built $work/repo/marshal"
	expect_live_untouched
	if [ "$(unit_exec_start | sed -n 1p)" != "$daemon_dir/launcher/marshal" ]; then
		fail "the unit does not start the launcher: $(unit_exec_start | tr '\n' ' ')"
	fi
	if [ "$(unit_exec_start | sed -n 2p)" != 'daemon' ] || [ "$(unit_exec_start | sed -n 3p)" != 'launch-generation' ]; then
		fail 'the unit does not run the launcher subcommand'
	fi
	run_unit_exec_start
	expect_rc_zero
	expect_out 'launch-generation serving pair-staged'
	finish_case
}

# ------------------------------------------------------------- selection ----

# case_supersede is two staged runs during one drain: the second pair supersedes
# the operation that is already waiting instead of asking for a second one, so
# the two deploys cost one restart (fast-restart R7). The fixture daemon has
# admitted work, so its first drain waits, keeps its identity, and is what the
# second run retargets.
case_supersede() {
	begin supersede
	install_unit
	write_status true true true '["durableRestartDrain"]'
	: >"$work/state/busy_drain"
	: >"$work/state/activations"
	live_before
	run_helper
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'drain target=pair-staged'
	expect_no_log "$work/log/marshal.log" 'drain supersede='
	if [ -s "$work/state/activations" ]; then
		fail "a waiting drain activated before its work finished: $(tr '\n' ';' <"$work/state/activations")"
	fi
	if [ "$(cat "$work/state/drain_waiting")" != "drain-1" ]; then
		fail "the waiting drain is $(cat "$work/state/drain_waiting"), want drain-1"
	fi

	# The second staged run finds the drain waiting and retargets it, rather than
	# asking for another operation that would have to wait behind the first.
	printf 'pair-second\n' >"$work/state/stage_id"
	: >"$work/log/marshal.log"
	run_helper
	expect_rc_zero
	expect_log "$work/log/marshal.log" 'drain supersede=drain-1 target=pair-second'
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_out 'retargeting drain drain-1'
	if [ "$(wc -l <"$work/state/activations" | tr -d ' ')" -ne 1 ]; then
		fail "the two staged runs activated $(wc -l <"$work/state/activations" | tr -d ' ') times, want one: $(tr '\n' ';' <"$work/state/activations")"
	fi
	if [ "$(cat "$daemon_dir/state/active")" != "pair-second" ]; then
		fail "the active pair is $(cat "$daemon_dir/state/active"), want pair-second"
	fi
	expect_no_service_mutation
	finish_case
}

# case_studio_published is a deploy from a worktree: the running daemon's unit
# names the main checkout's Studio, so a build made in the worktree has to reach
# that directory, and the copy it replaces has to be kept beside it.
case_studio_published() {
	begin studio-published
	install_unit
	served=$work/served-studio
	mkdir -p "$served/assets"
	printf 'old served studio\n' >"$served/index.html"
	printf 'old asset\n' >"$served/assets/app.js"
	write_status true true true '["durableRestartDrain"]' pair-running pair-staged "$served"
	live_before
	run_helper --studio --no-build --no-restart
	expect_rc_zero
	expect_log "$work/log/studio.log" 'build web --wasm'
	expect_no_log "$work/log/marshal.log" 'stage from='
	expect_no_log "$work/log/marshal.log" 'drain target='
	expect_no_service_mutation
	expect_binaries_untouched
	if ! grep -q 'new studio' "$work/repo/share/marshal/studio/index.html"; then
		fail 'the Studio was not built in the checkout'
	fi
	if ! grep -q 'new studio' "$served/index.html"; then
		fail "the served Studio was not replaced: $(cat "$served/index.html" 2>/dev/null)"
	fi
	# The copy the new build replaced is kept beside the served directory under
	# a dated name, so putting the old Studio back is one mv.
	previous=$(ls -d "$served".previous-* 2>/dev/null | head -n 1)
	if [ -z "$previous" ]; then
		fail "no copy of the replaced Studio beside $served: $(ls -A "${served%/*}" | tr '\n' ' ')"
	elif ! grep -q 'old served studio' "$previous/index.html"; then
		fail "the kept copy at $previous is not the Studio that was replaced"
	fi
	# Both paths are printed, and so is the build's own directory.
	expect_out "published: $served"
	expect_out 'previous:'
	expect_out "built in:  $work/repo/share/marshal/studio"

	# A daemon serving the checkout's own Studio directory needs no copy: the
	# build is already where it reads.
	write_status true true true '["durableRestartDrain"]' pair-running pair-staged "$work/repo/share/marshal/studio"
	run_helper --studio --no-build --no-restart
	expect_rc_zero
	expect_out "published: $work/repo/share/marshal/studio is the directory the daemon serves"
	finish_case
}

# case_studio_status_spellings pins every way the daemon's status names the
# Studio directory it serves. `daemon.studioDir` is one, but a unit whose
# directory does not exist yet reports no `studioDir` at all — `omitempty` drops
# the field — so the unit's own `--studio-dir` in `serviceArgs` is then the only
# answer the status carries, in the comma form or as `--studio-dir=DIR`. The
# helper's fallback patterns are only reached by a status shaped that way, so
# each spelling gets its own served directory and its own run; a typo in one
# pattern would otherwise leave the served Studio untouched and ship invisibly.
case_studio_status_spellings() {
	begin studio-status-spellings
	install_unit
	for spelling in studio-dir args args-equals; do
		served=$work/served-studio-$spelling
		mkdir -p "$served/assets"
		printf 'old served studio\n' >"$served/index.html"
		printf 'old asset\n' >"$served/assets/app.js"
		write_status true true true '["durableRestartDrain"]' pair-running pair-staged "$served" "$spelling"
		live_before
		run_helper --studio --no-build --no-restart
		expect_rc_zero
		if ! grep -q 'new studio' "$served/index.html"; then
			fail "with $spelling the served Studio was not replaced: $(cat "$served/index.html" 2>/dev/null)"
		fi
		expect_out "published: $served"
		previous=$(ls -d "$served".previous-* 2>/dev/null | head -n 1)
		if [ -z "$previous" ]; then
			fail "with $spelling no copy of the replaced Studio is beside $served"
		elif ! grep -q 'old served studio' "$previous/index.html"; then
			fail "with $spelling the copy at $previous is not the Studio that was replaced"
		fi
		expect_binaries_untouched
	done
	finish_case
}

# case_studio_served_unknown is a Studio refresh with nothing to publish to. Both
# shapes keep today's behaviour — the build stays in the checkout — and the
# helper says where it went: a status whose answering field is false, and an
# answering one whose document carries neither studioDir nor a --studio-dir
# argument (a unit with no --studio-dir, which is the shape case_studio_only runs
# in). The two differ only in that field, which served_studio_dir never reads, so
# asserting the note under both is what pins that the answer does not depend on
# it — the second shape having gone unasserted before.
case_studio_served_unknown() {
	begin studio-served-unknown
	install_unit
	for shape in silent nameless; do
		# silent: the daemon reports answering false. nameless: it answers, but
		# the document carries neither studioDir nor a --studio-dir argument.
		if [ "$shape" = silent ]; then
			write_status false true true '["durableRestartDrain"]'
		else
			write_status true true true '["durableRestartDrain"]'
		fi
		live_before
		run_helper --studio --no-build --no-restart
		expect_rc_zero
		expect_empty "$work/log/go.log"
		expect_log "$work/log/studio.log" 'build web --wasm'
		if ! grep -q 'new studio' "$work/repo/share/marshal/studio/index.html"; then
			fail "with a $shape daemon the Studio was not built in the checkout"
		fi
		expect_out 'no running daemon named a Studio directory; the build is in'
		expect_binaries_untouched
	done
	finish_case
}

# write_nested_worktree makes this fixture a worktree nested inside another
# checkout: the enclosing checkout has a commit of its own and a modified tree,
# and the checkout this run builds in has a different commit and a clean one.
# The fake git answers for the nearest of the two, so a version that names the
# enclosing checkout's commit — or adds its +dirty — is one read from the
# repository that encloses the tree rather than from the tree being built.
write_nested_worktree() {
	printf 'fedcba9876543210fedcba9876543210fedcba98\n' >"$work/repo/.fake-git-HEAD"
	printf '0123456789abcdef0123456789abcdef01234567\n' >"$work/.fake-git-HEAD"
	: >"$work/.fake-git-dirty"
}

# expect_worktree_version pins the version the helper printed: the worktree's
# own commit, without the enclosing checkout's commit or its dirty state.
expect_worktree_version() {
	expect_out 'built marshal dev+fedcba987654'
	expect_log "$work/log/git.log" 'rev-parse HEAD'
	if grep -q 'dev+0123456789ab' "$work/out.txt" "$work/log/go.log"; then
		fail 'the build was stamped with the enclosing checkout'"'"'s commit'
	fi
	if grep -q '+dirty' "$work/out.txt" "$work/log/go.log"; then
		fail 'the build was stamped with the enclosing checkout'"'"'s dirty state'
	fi
}

# case_worktree_version is a deploy from a worktree nested inside another
# checkout. The staged pair is built into a scratch directory, and both binaries
# are stamped from the worktree's own commit through the variable a release
# uses — so the pair reports the commit it was built from, not the main
# checkout's.
case_worktree_version() {
	begin worktree-version
	install_unit
	write_status true true true '["durableRestartDrain"]'
	write_nested_worktree
	run_helper --no-restart
	expect_rc_zero
	expect_worktree_version
	if ! grep -q 'ldflags -X main.version=dev+fedcba987654' "$work/log/go.log"; then
		fail "the build was not given the version stamp: $(grep '^ldflags' "$work/log/go.log" | tr '\n' ';')"
	fi
	finish_case
}

# case_version_in_place is the same stamp on the first install's in-place build:
# a host with no unit has no scratch directory, and its binaries report the same
# commit the checkout is on.
case_version_in_place() {
	begin version-in-place
	write_status false false false '[]'
	write_nested_worktree
	run_helper --no-restart
	expect_rc_zero
	expect_log "$work/log/go.log" "built $work/repo/marshal"
	expect_worktree_version
	finish_case
}

# all_cases lists every case in the order a bare run uses. A case named on the
# command line runs alone, plus any supporting case it names in needs_<case>.
all_cases='offline-installed offline-install-options unsupported failed-build
replaced-target scratch-removed no-build no-restart install-live dev-image studio-only
studio-only-offline studio-published studio-status-spellings studio-served-unknown
busy supersede bootstrap
named-instance legacy-adoption adopt adopt-silent worktree-version version-in-place'

# needs_of prints the cases a scenario builds on: `legacy-adoption` needs
# nothing, and the variable exists so a scenario that does can say so.
needs_of() {
	name=$(printf '%s' "$1" | tr '-' '_')
	eval "printf '%s\n' \"\${needs_$name:-}\""
}

ran_cases=""

run_case() {
	name=$1
	case " $ran_cases " in
	*" $name "*)
		return 0
		;;
	esac
	fn=case_$(printf '%s' "$name" | tr '-' '_')
	if ! command -v "$fn" >/dev/null 2>&1; then
		printf 'not ok - %s: no such case\n' "$name" >&2
		printf 'cases: %s\n' "$all_cases" >&2
		failures=$((failures + 1))
		return 1
	fi
	ran_cases="$ran_cases$name "
	for support in $(needs_of "$name"); do
		run_case "$support"
	done
	"$fn"
}

init_tools
if [ $# -eq 0 ]; then
	set -- $all_cases
fi
for name in "$@"; do
	run_case "$name"
done

if [ "$failures" -ne 0 ]; then
	printf '%d assertion(s) failed\n' "$failures" >&2
	exit 1
fi
printf 'all cases passed\n'
