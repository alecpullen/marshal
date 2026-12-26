#!/bin/sh
# Generate optional compressed representations beside the Flutter originals.
#
# gzip sidecars are always written. Brotli sidecars are written when the
# brotli program is installed, as a release machine has it; without it the
# Studio is still served, with gzip only.
set -eu

studio=${1:?usage: compress-studio.sh STUDIO_DIR}
test -f "$studio/index.html"

brotli=0
if command -v brotli >/dev/null 2>&1; then
	brotli=1
else
	printf '%s\n' 'compress-studio: brotli is not installed; the Studio is served with gzip only' >&2
	# A stale .br from an earlier build would be served beside a source this
	# build replaced, so it goes.
	find "$studio" -type f -name '*.br' -exec rm -f {} +
fi

# compress_one BROTLI SOURCE: write SOURCE.gz, and SOURCE.br when BROTLI is 1.
# Each result is written beside its source under a temporary name and renamed,
# so a running webbridge never opens a partially written stream.
compress_one='
set -eu
brotli=$1
source=${2:-}
[ -n "$source" ] || exit 0
tmp=
cleanup() { [ -z "$tmp" ] || rm -f "$tmp"; }
trap cleanup EXIT
tmp=$(mktemp "$source.gz.XXXXXX")
gzip -n -c "$source" > "$tmp"
chmod a+r "$tmp"
mv -f "$tmp" "$source.gz"
tmp=
if [ "$brotli" = 1 ]; then
	tmp=$(mktemp "$source.br.XXXXXX")
	brotli -q 11 -w 24 -c "$source" > "$tmp"
	chmod a+r "$tmp"
	mv -f "$tmp" "$source.br"
	tmp=
fi
'

# Compress at the same time, one file per worker, up to the processor count.
procs=$(getconf _NPROCESSORS_ONLN 2>/dev/null || nproc 2>/dev/null || echo 1)
case $procs in '' | *[!0-9]* | 0) procs=1 ;; esac

# Skip small files: with only the Flutter originals below, the compressed copy
# is not worth the request. The result is renamed into place beside the source
# as each file finishes.
find "$studio" -type f \
	\( -name '*.js' -o -name '*.wasm' -o -name '*.ttf' -o -name '*.otf' \) \
	-size +32768c -print0 |
	xargs -0 -P "$procs" -n 1 sh -c "$compress_one" sh "$brotli"
