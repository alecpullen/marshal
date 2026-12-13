#!/bin/sh
# Generate optional gzip representations beside the Flutter originals.
set -eu

studio=${1:?usage: compress-studio.sh STUDIO_DIR}
test -f "$studio/index.html"

# Skip small scripts and write the result beside the source before renaming
# it, so a running webbridge never opens a partially written gzip stream.
find "$studio" -type f \( -name '*.js' -o -name '*.wasm' \) -size +32768c -exec sh -ec '
	tmp=
	trap '\''[ -z "$tmp" ] || rm -f "$tmp"'\'' EXIT
	for source do
		tmp=$(mktemp "$source.gz.XXXXXX")
		gzip -n -c "$source" > "$tmp"
		chmod a+r "$tmp"
		mv -f "$tmp" "$source.gz"
		tmp=
	done
' sh {} +
