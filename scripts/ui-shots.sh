#!/usr/bin/env bash
# Render the Studio's registered screens to PNGs so a change can be looked at
# rather than only read. Arguments are screen-name filters:
#
#   scripts/ui-shots.sh                      every screen, ready state, 1440px
#   scripts/ui-shots.sh "work item" handoff   only those whose name matches
#   scripts/ui-shots.sh --review handoff      every state, 390 and 1440px, light
#                                             and dark, for the named screens
#   scripts/ui-shots.sh --compare BASE NAME…  the named screens on the working
#                                             tree and on BASE, leaving
#                                             .marshal/ui-shots/round.json
#
# `--review` is one command for everything a review needs (L3): it sets
# UI_SHOTS_CASES=all, UI_SHOTS_WIDTHS=390,1440 and UI_SHOTS_BRIGHTNESS=both,
# and refuses to run with no screen name.
#
# `--compare` renders the named screens as `--review` does on the working tree
# and, from a temporary worktree it always removes (interruption included), on
# BASE. It writes .marshal/ui-shots/round.json — one object per shot with the
# fields of FactoryShot, holding file paths relative to .marshal/ui-shots in
# place of the digests — so the daemon can keep before and after pictures on
# the work item (pictures P3). A screen BASE does not have gets no before.
#
# The environment variables behind it (UI_SHOTS_CASES=all, UI_SHOTS_WIDTHS=
# 390,1440, UI_SHOTS_BRIGHTNESS=dark|both) are documented at the top of
# app/test/ui_shots_test.dart. The PNGs land under .marshal/ui-shots/, which
# is gitignored, and their paths are printed for the caller to open.
set -euo pipefail

root=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

mode=shots
base=""
review=0
if [ "${1:-}" = "--review" ]; then
  mode=review
  review=1
  shift
elif [ "${1:-}" = "--compare" ]; then
  mode=compare
  if [ "$#" -lt 2 ]; then
    echo "usage: scripts/ui-shots.sh --compare BASE NAME..." >&2
    echo "--compare renders the named screens on the working tree and on BASE; name at least one screen." >&2
    exit 2
  fi
  base="$2"
  shift 2
fi

filter=""
for arg in "$@"; do
  if [ "$arg" = "--review" ]; then
    review=1
    mode=review
    continue
  fi
  filter="${filter:+$filter,}$arg"
done

# Validate the assembled filter, not the argument count: `--review ""` (or a
# name list built from an empty shell variable) would otherwise render every
# screen in every state, the exact outcome the refusal exists to prevent.
if [ "$review" -eq 1 ] && [ -z "${filter//[[:space:],]/}" ]; then
  echo "usage: scripts/ui-shots.sh --review NAME..." >&2
  echo "--review renders every state, both widths and both brightnesses for the named screens; name at least one." >&2
  exit 2
fi
if [ "$mode" = compare ] && [ -z "${filter//[[:space:],]/}" ]; then
  echo "usage: scripts/ui-shots.sh --compare BASE NAME..." >&2
  echo "--compare renders the named screens on the working tree and on BASE; name at least one screen." >&2
  exit 2
fi

# render DIR TREE runs the Flutter capture in TREE/app, writing to DIR, with
# --review's cases, widths and brightnesses.
render() {
  local dir="$1" tree="$2"
  (
    cd "$tree/app"
    UI_SHOTS_DIR="$dir" \
      UI_SHOTS_FILTER="${filter}" \
      UI_SHOTS_CASES=all \
      UI_SHOTS_WIDTHS=390,1440 \
      UI_SHOTS_BRIGHTNESS=both \
      flutter test test/ui_shots_test.dart
  )
}

if [ "$mode" = compare ]; then
  shots_root="$root/.marshal/ui-shots"
  mkdir -p "$shots_root"
  after_dir="$shots_root/after"
  before_dir="$shots_root/before"
  rm -rf "$after_dir" "$before_dir"
  mkdir -p "$after_dir" "$before_dir"

  echo "ui shots → $after_dir (working tree)" >&2
  render "$after_dir" "$root"

  worktree=$(mktemp -d "${TMPDIR:-/tmp}/marshal-ui-shots-before.XXXXXX")
  cleanup() {
    git -C "$root" worktree remove --force "$worktree" >/dev/null 2>&1 || true
    rm -rf "$worktree"
  }
  trap cleanup EXIT
  trap 'cleanup; exit 130' INT
  trap 'cleanup; exit 143' TERM
  trap 'cleanup; exit 129' HUP
  git -C "$root" worktree add --detach "$worktree" "$base" >/dev/null
  # The base tree may have no pub package config of its own; an offline fetch
  # uses the cache, and a failure only means the base pictures are omitted.
  (cd "$worktree/app" && flutter pub get --offline >/dev/null 2>&1) || true
  echo "ui shots → $before_dir (base $base)" >&2
  if ! render "$before_dir" "$worktree"; then
    echo "ui shots: could not render the base tree; before pictures are omitted" >&2
  fi

  if ! find "$after_dir" -name '*.png' -print -quit | grep -q .; then
    echo "no screenshots written: the filter matched no registered screen" >&2
    exit 1
  fi

  python3 - "$shots_root" <<'PY'
import json
import os
import re
import sys

root = sys.argv[1]

# A shot's file is <slug>--<case>--<width>px[--dark|--light].png. The base tree
# may predate the manifest file, so the pairing reads the file names on both
# sides; the working tree's manifest names the screen as the registry spells it.
pattern = re.compile(r"^(?P<slug>.+?)--(?P<case>.+)--(?P<width>\d+)px(?P<theme>--(?:dark|light))?\.png$")


def scan(side):
    base = os.path.join(root, side)
    out = {}
    try:
        names = os.listdir(base)
    except FileNotFoundError:
        return out
    for name in names:
        match = pattern.match(name)
        if not match:
            continue
        # The screen slug never contains "--", so a case name with a dash stays whole.
        slug = name.split("--")[0]
        suffix = match.group("theme")
        theme = suffix[2:] if suffix else "light"
        key = (slug, match.group("case"), int(match.group("width")), theme)
        out[key] = side + "/" + name
    return out


def screen_names():
    path = os.path.join(root, "after", "manifest.json")
    names = {}
    try:
        with open(path) as f:
            entries = json.load(f)
    except Exception:
        return names
    for entry in entries:
        names[entry["file"].split("--")[0]] = entry["screen"]
    return names


before = scan("before")
after = scan("after")
names = screen_names()
round_shots = []
for key in sorted(after, key=lambda k: (k[0], k[1], k[2], k[3])):
    slug, case, width, theme = key
    shot = {
        "screen": names.get(slug, slug),
        "case": case,
        "width": width,
        "theme": theme,
        "after": after[key],
    }
    if key in before:
        shot["before"] = before[key]
    round_shots.append(shot)

with open(os.path.join(root, "round.json"), "w") as f:
    json.dump(round_shots, f, indent=2)
    f.write("\n")
PY
  echo "$shots_root/round.json"
  exit 0
fi

export UI_SHOTS_FILTER="${UI_SHOTS_FILTER:-$filter}"
export UI_SHOTS_DIR="${UI_SHOTS_DIR:-$root/.marshal/ui-shots/$(date +%Y%m%d-%H%M%S)}"

if [ "$mode" = review ]; then
  export UI_SHOTS_CASES=all
  export UI_SHOTS_WIDTHS=390,1440
  export UI_SHOTS_BRIGHTNESS=both
fi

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
