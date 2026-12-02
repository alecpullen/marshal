#!/usr/bin/env bash
# Render the Studio's registered screens to PNGs so a change can be looked at
# rather than only read. Arguments are screen-name filters:
#
#   scripts/ui-shots.sh                      every screen, ready state, 1440px
#   scripts/ui-shots.sh "work item" handoff   only those whose name matches
#
# The environment variables behind it (UI_SHOTS_CASES=all, UI_SHOTS_WIDTHS=
# 390,1440, UI_SHOTS_BRIGHTNESS=dark) are documented at the top of
# app/test/ui_shots_test.dart. The PNGs land under .marshal/ui-shots/, which
# is gitignored, and their paths are printed for the caller to open.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

filter=""
for arg in "$@"; do
  filter="${filter:+$filter,}$arg"
done
export UI_SHOTS_FILTER="${UI_SHOTS_FILTER:-$filter}"
export UI_SHOTS_DIR="${UI_SHOTS_DIR:-$root/.marshal/ui-shots/$(date +%Y%m%d-%H%M%S)}"

echo "ui shots → $UI_SHOTS_DIR" >&2
echo "  filter: ${UI_SHOTS_FILTER:-(every screen)}" >&2
echo "  cases:  ${UI_SHOTS_CASES:-ready}" \
  " widths: ${UI_SHOTS_WIDTHS:-1440}" \
  " brightness: ${UI_SHOTS_BRIGHTNESS:-light}" >&2

cd "$root/app"
flutter test test/ui_shots_test.dart

if ! [ -d "$UI_SHOTS_DIR" ]; then
  echo "no screenshots written: the filter matched no registered screen" >&2
  exit 1
fi

# Absolute paths, one per line, so a caller can hand them straight to an
# image viewer or an agent's image tool.
abs_dir=$(cd "$UI_SHOTS_DIR" && pwd)
find "$abs_dir" -name '*.png' | sort
