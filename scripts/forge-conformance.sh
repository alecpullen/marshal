#!/bin/sh
#
# scripts/forge-conformance.sh — run the factory forge behaviour suite against a
# live Gitea or Forgejo instance (design F8, plan 4).
#
# The suite is one statement of what every factory forge must do
# (web/bridge/factoryforgetest). The ordinary tests run it against each forge's
# recorded fake, and the "Forge conformance" CI job runs it against current
# Gitea and Forgejo containers. This script is the third setting: a named
# instance, by hand, before a rollout — NearArc's Forgejo before it moves, and
# the home Gitea before Marshal's own development moves.
#
#   scripts/forge-conformance.sh URL PRODUCT OWNER
#
#     URL      the instance's web address, e.g. https://git.home.example
#     PRODUCT  gitea or forgejo — the kind the suite holds it to
#     OWNER    the user or organisation the scratch repository is made in
#
# The token is read from MARSHAL_FORGE_LIVE_TOKEN (name another variable with
# --token-env). It needs to create and delete a repository in OWNER and push to
# it. The token is never printed, never passed on a command line, and never
# written to a file: it reaches the suite through the environment and appears in
# no report.
#
# The suite makes its own scratch repository, pushes to it, posts commit
# statuses, and removes it at the end — pass or fail. Nothing on the instance is
# touched outside that repository.
#
# Options:
#   --workflow         also run the Actions job-log check, which needs an Actions
#                      runner registered with the instance (off by default; the
#                      report says so when it is off)
#   --token-env NAME   read the token from NAME instead of MARSHAL_FORGE_LIVE_TOKEN
#   --insecure         accept the instance's own certificate chain (self-signed)
#   -h, --help         this text
#
# Examples:
#
#   scripts/forge-conformance.sh https://git.home.alecpullen.dev gitea alice
#   scripts/forge-conformance.sh https://forgejo.neararc.example forgejo neararc \
#     --token-env NEARARC_FORGE_TOKEN --workflow
#
# POSIX sh, no bashisms: it runs under `sh` on the small boxes this is used on.
# The exit status is the suite's: 0 when every behaviour passed, 1 when one
# failed, 2 when the run could not be made.

set -eu

root=$(cd -P "$(dirname "$0")/.." && pwd -P)

usage() {
	cat <<'USAGE'
usage: scripts/forge-conformance.sh [--workflow] [--token-env NAME] [--insecure] URL PRODUCT OWNER

  URL      the instance's web address, e.g. https://git.home.example
  PRODUCT  gitea or forgejo
  OWNER    the user or organisation the scratch repository is made in

  The token is read from MARSHAL_FORGE_LIVE_TOKEN, or from the variable
  --token-env names. It is never printed.

  --workflow         also check an Actions job's log (needs a runner on the instance)
  --token-env NAME   read the token from NAME
  --insecure         accept the instance's own certificate chain (self-signed)
  -h, --help         this text
USAGE
}

workflow=no
insecure=no
token_env=MARSHAL_FORGE_LIVE_TOKEN
while [ $# -gt 0 ]; do
	case "$1" in
	--workflow)
		workflow=yes
		shift
		;;
	--insecure)
		insecure=yes
		shift
		;;
	--token-env)
		if [ $# -lt 2 ] || [ -z "$2" ]; then
			echo "forge-conformance: --token-env needs a variable name" >&2
			exit 2
		fi
		token_env=$2
		shift 2
		;;
	-h | --help)
		usage
		exit 0
		;;
	--)
		shift
		break
		;;
	-*)
		echo "forge-conformance: unknown option $1" >&2
		usage >&2
		exit 2
		;;
	*)
		break
		;;
	esac
done

if [ $# -ne 3 ]; then
	usage >&2
	exit 2
fi
url=$1
product=$2
owner=$3

case "$product" in
gitea | forgejo) ;;
*)
	echo "forge-conformance: PRODUCT must be gitea or forgejo, not '$product'" >&2
	exit 2
	;;
esac

case "$url" in
http://* | https://*) ;;
*)
	echo "forge-conformance: URL must start with http:// or https://, not '$url'" >&2
	exit 2
	;;
esac

# POSIX sh has no indirect expansion, so the named variable is read through eval.
# Only a name that looks like a variable name is accepted, so the eval cannot be
# handed anything else.
case "$token_env" in
"" | *[!A-Za-z0-9_]* | [0-9]*)
	echo "forge-conformance: '$token_env' is not a variable name" >&2
	exit 2
	;;
esac
eval "token=\${$token_env:-}"
if [ -z "$token" ]; then
	echo "forge-conformance: $token_env is empty; it must hold a token that can create and delete a repository in $owner" >&2
	exit 2
fi

command -v go >/dev/null 2>&1 || {
	echo "forge-conformance: go is not on PATH" >&2
	exit 2
}
command -v git >/dev/null 2>&1 || {
	echo "forge-conformance: git is not on PATH" >&2
	exit 2
}

out=$(mktemp "${TMPDIR:-/tmp}/forge-conformance.XXXXXX")
trap 'rm -f "$out"' EXIT
trap 'exit 130' INT TERM

echo "forge conformance: $url ($product), owner $owner"
echo "scratch repository: made and removed by the run"
if [ "$workflow" = yes ]; then
	echo "Actions job logs: asked for — the instance needs a registered runner"
fi
if [ "$insecure" = yes ]; then
	echo "certificate: the instance's own chain is accepted (--insecure)"
fi

status=0
(
	cd "$root"
	MARSHAL_FORGE_LIVE_URL=$url
	MARSHAL_FORGE_LIVE_PRODUCT=$product
	MARSHAL_FORGE_LIVE_OWNER=$owner
	MARSHAL_FORGE_LIVE_TOKEN=$token
	if [ "$insecure" = yes ]; then
		MARSHAL_FORGE_LIVE_INSECURE=1
	fi
	if [ "$workflow" = yes ]; then
		MARSHAL_FORGE_LIVE_WORKFLOW=1
	fi
	export MARSHAL_FORGE_LIVE_URL MARSHAL_FORGE_LIVE_PRODUCT MARSHAL_FORGE_LIVE_OWNER
	export MARSHAL_FORGE_LIVE_TOKEN
	if [ "$insecure" = yes ]; then
		export MARSHAL_FORGE_LIVE_INSECURE
	fi
	if [ "$workflow" = yes ]; then
		export MARSHAL_FORGE_LIVE_WORKFLOW
	fi
	go test -tags forgelive ./web/bridge \
		-run 'TestLiveForgeConformance|TestLiveForgeJobLogs' \
		-v -count=1 -timeout 20m
) >"$out" 2>&1 || status=$?

# What the instance said about itself, and what this driver could not ask it for.
# These are the suite's own log lines, printed as it wrote them.
grep -E '^ +[a-z_]+\.go:[0-9]+: ' "$out" | sed -e 's/^ *[a-z_]*\.go:[0-9]*: //' | sed -e 's/^/  /' || true

echo
echo "behaviour outcomes:"
# `go test -v` streams a subtest's log line (including its skip reason) as the
# subtest runs, but prints the `--- SKIP:` rows together when the parent
# finishes: the two are not adjacent, and with two or more skips a single
# buffered reason mispairs them. So the reason is keyed by the `=== RUN` name
# that precedes it, and looked up under the row with that name.
awk '
	/^=== RUN   TestLiveForgeConformance\// {
		cur = $0
		sub(/^=== RUN   /, "", cur)
		next
	}
	/this server cannot arrange it: / {
		reason = $0
		sub(/^.*this server cannot arrange it: /, "", reason)
		if (cur != "") {
			why[cur] = reason
		}
		next
	}
	/--- (PASS|SKIP|FAIL): TestLiveForgeConformance\// {
		line = $0
		outcome = line
		sub(/^.*--- /, "", outcome)
		sub(/:.*/, "", outcome)
		key = line
		sub(/^.*--- [A-Z]+: /, "", key)
		sub(/ \(.*/, "", key)
		name = key
		sub(/^TestLiveForgeConformance\//, "", name)
		gsub(/_/, " ", name)
		printf "  %-4s %s\n", outcome, name
		if (outcome == "SKIP" && why[key] != "") {
			printf "       why: %s\n", why[key]
		}
		next
	}
' "$out"

echo
# Counted from the same lines, so the summary cannot say something the table does
# not.
passed=$(grep -cE '^ *--- PASS: TestLiveForgeConformance/' "$out" || true)
failed=$(grep -cE '^ *--- FAIL: TestLiveForgeConformance/' "$out" || true)
skipped=$(grep -cE '^ *--- SKIP: TestLiveForgeConformance/' "$out" || true)
echo "behaviours: $passed passed, $failed failed, $skipped unarranged"

# A build failure, a missing instance or a suite that never started has no
# outcome lines at all: say that plainly rather than reporting zero failures.
if [ "$passed" -eq 0 ] && [ "$failed" -eq 0 ]; then
	echo
	echo "the suite did not run:"
	sed -e 's/^/  /' "$out"
	exit 2
fi

if [ "$workflow" = yes ]; then
	if grep -qE '^ *--- SKIP: TestLiveForgeJobLogs' "$out"; then
		echo "Actions job logs: not checked"
		sed -n 's/^ *[a-z_]*\.go:[0-9]*: no Actions /  why: no Actions /p' "$out" | head -1
	elif grep -qE '^ *--- PASS: TestLiveForgeJobLogs' "$out"; then
		echo "Actions job logs: the failed check carried the job's own log"
	else
		echo "Actions job logs: FAILED"
		status=1
	fi
fi

if [ "$failed" -gt 0 ]; then
	echo
	echo "failures:"
	grep -E '^ +[a-z_]+\.go:[0-9]+: ' "$out" | sed -e 's/^ *[a-z_]*\.go:[0-9]*: //' | sed -e 's/^/  /' || true
	status=1
fi

if [ "$status" -eq 0 ]; then
	echo
	echo "forge conformance: every behaviour this instance can be given held."
else
	echo
	echo "forge conformance: failed."
fi
exit "$status"
