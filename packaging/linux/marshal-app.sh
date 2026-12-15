#!/bin/sh
# The launcher the .rpm puts on PATH. It execs the real binary rather than
# copying it or wrapping it in a shell that stays alive: the app finds
# `bin/marshal`, `bin/webbridge` and `share/marshal/studio` from its own
# resolved path (app/lib/src/daemon/cli.dart, web/bridge/assets.go), so it
# must be exec'd in place under /opt.
#
# The path is the same literal the spec installs to; marshal-app.spec refuses
# to build if the two disagree.
set -eu
exec /opt/marshal-app/marshal_app "$@"
