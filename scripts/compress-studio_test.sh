#!/bin/sh
# Offline tests for scripts/compress-studio.sh: gzip sidecars, Brotli sidecars
# when brotli is installed, and a stated fallback when it is not.
#
# No network and no real brotli: a stub on PATH records what it compressed, and
# a narrow PATH built from symlinks to this machine's own tools keeps any real
# brotli out of the way, so the fallback case holds on a machine that has it.
set -eu

here=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
compressor="$here/compress-studio.sh"

failures=0
sandboxes=""

cleanup() {
	for dir in $sandboxes; do
		rm -rf "$dir"
	done
}
trap cleanup EXIT INT TERM

fail() {
	echo "not ok - $*" >&2
	failures=$((failures + 1))
}

ok() {
	echo "ok - $*"
}

# new_sandbox: a temporary tree with a Studio holding one large file of each
# compressed kind and one small script.
new_sandbox() {
	_name=$1
	_dir=$(mktemp -d "${TMPDIR:-/tmp}/compress-studio-test.XXXXXX")
	sandboxes="$sandboxes $_dir"
	_studio=$_dir/studio
	mkdir -p "$_studio"
	printf '<!doctype html>\n' >"$_studio/index.html"
	_fill=$_dir/fill
	dd if=/dev/zero of="$_fill" bs=1024 count=40 2>/dev/null
	for _file in main.dart.js canvaskit.wasm assets/font.ttf; do
		mkdir -p "$(dirname "$_studio/$_file")"
		cp "$_fill" "$_studio/$_file"
	done
	mkdir -p "$_studio/assets"
	printf 'small\n' >"$_studio/tiny.js"
	rm -f "$_fill"
	# make_path builds a PATH with every tool the compressor runs and no
	# brotli, so the caller can add a stub or leave it absent.
	_bin=$_dir/bin
	mkdir -p "$_bin"
	for _tool in sh find gzip mktemp chmod mv rm xargs getconf nproc cat; do
		_where=$(command -v "$_tool" 2>/dev/null || true)
		case $_where in
		/*) ln -sf "$_where" "$_bin/$_tool" ;;
		esac
	done
}

# write_brotli DEST [exit-status]: a stub brotli that writes a small marker and
# fails when asked.
write_brotli() {
	cat >"$1" <<EOF
#!/bin/sh
if [ "${2:-0}" != 0 ]; then
	echo 'stub brotli: failed' >&2
	exit "${2:-0}"
fi
printf 'stub-brotli\n'
EOF
	chmod +x "$1"
}

# case_both: with brotli on PATH, every large .js, .wasm and .ttf gets both
# sidecars, and a small script gets neither.
case_both() {
	new_sandbox both
	write_brotli "$_bin/brotli" 0
	PATH="$_bin" sh "$compressor" "$_studio"
	for _file in main.dart.js canvaskit.wasm assets/font.ttf; do
		[ -s "$_studio/$_file.gz" ] || fail "$_file has no .gz"
		[ -s "$_studio/$_file.br" ] || fail "$_file has no .br"
		if [ -s "$_studio/$_file.br" ] && [ "$(cat "$_studio/$_file.br")" != 'stub-brotli' ]; then
			fail "$_file.br does not hold brotli's output"
		fi
	done
	for _file in tiny.js.gz tiny.js.br; do
		[ ! -e "$_studio/$_file" ] || fail "the small script got $_file"
	done
	ok 'large files get gzip and Brotli, small files get neither'
}

# case_no_brotli: without brotli, gzip sidecars are still written, an old .br
# is removed, the message is printed and the exit status is 0.
case_no_brotli() {
	new_sandbox no-brotli
	printf 'old brotli\n' >"$_studio/main.dart.js.br"
	_err=$_dir/err
	PATH="$_bin" sh "$compressor" "$_studio" 2>"$_err"
	for _file in main.dart.js canvaskit.wasm assets/font.ttf; do
		[ -s "$_studio/$_file.gz" ] || fail "$_file has no .gz"
		[ ! -e "$_studio/$_file.br" ] || fail "$_file.br survived without brotli"
	done
	if ! grep -q 'compress-studio: brotli is not installed; the Studio is served with gzip only' "$_err"; then
		fail "the fallback message was not printed: $(tr '\n' ';' <"$_err")"
	fi
	ok 'without brotli gzip is written, stale Brotli is removed, and the message is printed'
}

# case_brotli_fails: a brotli that fails makes the script fail and leaves no
# temporary file behind.
case_brotli_fails() {
	new_sandbox brotli-fails
	write_brotli "$_bin/brotli" 1
	_rc=0
	PATH="$_bin" sh "$compressor" "$_studio" >"$_dir/out" 2>"$_dir/err" || _rc=$?
	if [ "$_rc" -eq 0 ]; then
		fail 'the script exited 0 although brotli failed'
	fi
	_left=$(find "$_studio" -type f \( -name '*.gz.*' -o -name '*.br.*' \) | head -n 1)
	if [ -n "$_left" ]; then
		fail "a temporary file was left behind: $_left"
	fi
	ok 'a failed brotli fails the run and leaves no temporary file'
}

case_both
case_no_brotli
case_brotli_fails

if [ "$failures" -ne 0 ]; then
	echo "$failures assertion(s) failed" >&2
	exit 1
fi
echo 'all cases passed'
