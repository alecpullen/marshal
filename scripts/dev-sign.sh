#!/usr/bin/env bash
#
# scripts/dev-sign.sh — a code-signing identity of this machine's own, so that
# rebuilding a development binary does not make the keychain ask again.
#
#   scripts/dev-sign.sh setup          # make the keychain and its certificate
#   scripts/dev-sign.sh sign FILE ID   # sign FILE with the identifier ID
#   scripts/dev-sign.sh remove         # delete the keychain and its password
#   scripts/dev-sign.sh help           # this text
#
# This is a macOS concern: the thing being made is a keychain, and there is
# nothing to make anywhere else, so every subcommand says so and exits 0
# elsewhere. It is also opt-in — nothing runs `setup` for you, and a build
# without it is exactly what it was before.
#
# What it is for: macOS grants access to a *program*, not to a path, and an
# unsigned rebuild is a different program each time. So the "always allow"
# decision taken on the last build does not cover this one, and the dialog
# comes back on every rebuild that reads a stored secret. Signed with one
# stable identity, the rebuild is the same program and the decision sticks.
#
# `setup` makes a keychain of its own, so nothing here can change the login
# keychain or what the user's other tools see:
#
#   ~/Library/Keychains/marshal-dev.keychain-db   the keychain, with a random
#                                                 password of its own
#   <data dir>/dev-sign/password                  that password, 0600 in a 0700
#                                                 directory
#
# in it, a self-signed code-signing certificate named "Marshal development",
# valid for ten years, imported so that /usr/bin/codesign may use its key
# without a dialog, with the key's partition list set to match. It is not added
# to the search list — that is what --keychain in `sign` is for. Run again, it
# changes nothing.
#
# The identity is this machine's alone: no CA vouches for it, it is not a
# release signature, and it says nothing about who built a program. `remove`
# deletes the keychain and the password; if the password file is lost before
# that, deleting the keychain is the way out, because nothing can unlock it.
#
# The keychain's password is passed to `security` in argv for the three calls
# that take it that way (create-keychain, set-key-partition-list and
# unlock-keychain). It is this keychain's own password, kept as above, and it
# is not the login keychain's.

set -euo pipefail
umask 077

# tmp_work is the private scratch directory setup builds the certificate in,
# removed on exit whatever happened.
tmp_work=""
cleanup() {
	[ -z "$tmp_work" ] || rm -rf "$tmp_work"
}
trap cleanup EXIT

usage() {
	awk 'NR > 1 && /^#/ { sub(/^# ?/, ""); print; next } NR > 1 { exit }' "$0"
}

die() {
	printf 'dev-sign.sh: %s\n' "$*" >&2
	exit 1
}

# data_dir mirrors config.DataDir, the directory the daemon's state sits in and
# the one dev-daemon.sh resolves its log from: MARSHAL_DATA_DIR outright, else
# $XDG_DATA_HOME/marshal, else ~/.local/share/marshal.
data_dir() {
	if [ -n "${MARSHAL_DATA_DIR:-}" ]; then
		printf '%s\n' "$MARSHAL_DATA_DIR"
	elif [ -n "${XDG_DATA_HOME:-}" ]; then
		printf '%s/marshal\n' "$XDG_DATA_HOME"
	else
		printf '%s/.local/share/marshal\n' "$HOME"
	fi
}

keychain="$HOME/Library/Keychains/marshal-dev.keychain-db"
password_file="$(data_dir)/dev-sign/password"
identity_name="Marshal development"

# identity_hash prints the SHA-1 of the certificate in $keychain whose common
# name is identity_name, and nothing when there is none. `codesign -s` takes
# either the name or the hash, and the hash is what cannot be ambiguous on a
# machine that holds a second "Marshal development".
identity_hash() {
	security find-identity -v -p codesigning "$keychain" 2>/dev/null |
		awk -v want="\"$identity_name\"" '
			index($0, want) {
				for (i = 1; i <= NF; i++)
					if ($i ~ /^[0-9A-F]{40}$/) { print $i; exit }
			}'
}

# random_password prints 64 hex characters from the system's randomness. openssl
# is on every Mac; od is the fallback so a missing one is not fatal.
random_password() {
	if command -v openssl >/dev/null 2>&1; then
		openssl rand -hex 32
		return
	fi
	od -An -tx1 -N32 /dev/urandom | tr -d ' \n'
}

# setup makes the keychain, its password and the certificate, and changes
# nothing when all three are already there.
setup() {
	command -v security >/dev/null 2>&1 || die "no security(1) on PATH"
	command -v openssl >/dev/null 2>&1 || die "no openssl(1) on PATH, which makes the certificate"

	local password hash
	if [ -f "$keychain" ]; then
		[ -f "$password_file" ] ||
			die "$keychain exists but $password_file does not, so it cannot be unlocked: run 'dev-sign.sh remove', then 'dev-sign.sh setup'"
		hash=$(identity_hash)
		if [ -n "$hash" ]; then
			printf 'already set up: %s holds "%s" (%s); nothing changed\n' \
				"$keychain" "$identity_name" "$hash"
			return 0
		fi
		# A run that stopped halfway leaves the keychain and the password but
		# no certificate. Reuse both rather than replacing a keychain the
		# password still opens.
		password=$(cat "$password_file")
		printf 'using %s, which holds no identity yet\n' "$keychain"
	else
		mkdir -p "$(dirname "$password_file")"
		chmod 0700 "$(dirname "$password_file")"
		password=$(random_password)
		printf '%s\n' "$password" >"$password_file"
		chmod 0600 "$password_file"
		printf 'creating %s\n' "$keychain"
		security create-keychain -p "$password" "$keychain"
	fi

	tmp_work=$(mktemp -d "${TMPDIR:-/tmp}/marshal-dev-sign.XXXXXX")
	# -x509 with an extensions section in the config: LibreSSL's req(1) has no
	# -addext, and codesign refuses a certificate without the codeSigning EKU.
	cat >"$tmp_work/openssl.cnf" <<EOF
[req]
distinguished_name = dn
prompt = no
x509_extensions = v3_req

[dn]
CN = $identity_name

[v3_req]
basicConstraints = critical,CA:false
keyUsage = critical,digitalSignature
extendedKeyUsage = critical,codeSigning
EOF
	openssl req -x509 -newkey rsa:2048 -sha256 -nodes -days 3650 \
		-keyout "$tmp_work/key.pem" -out "$tmp_work/cert.pem" \
		-config "$tmp_work/openssl.cnf" 2>/dev/null ||
		die "could not make the certificate"
	# The import wants one bundle; its passphrase is this throwaway, because
	# the bundle is deleted with the directory it sits in.
	openssl pkcs12 -export -inkey "$tmp_work/key.pem" -in "$tmp_work/cert.pem" \
		-out "$tmp_work/bundle.p12" -name "$identity_name" \
		-passout pass:marshal-dev-import 2>/dev/null ||
		die "could not bundle the certificate"
	security import "$tmp_work/bundle.p12" -k "$keychain" \
		-P marshal-dev-import -T /usr/bin/codesign ||
		die "could not import the certificate into $keychain"
	# Without the partition list, codesign's use of the key is another dialog —
	# which is the thing this exists to stop.
	security set-key-partition-list -S apple-tool:,apple:,codesign: \
		-s -k "$password" "$keychain" >/dev/null ||
		die "could not set the key's partition list in $keychain"

	hash=$(identity_hash)
	[ -n "$hash" ] || die "the certificate was imported but $keychain reports no \"$identity_name\" identity for codesigning"
	printf 'made "%s" (%s) in %s\n' "$identity_name" "$hash" "$keychain"
	printf 'sign a binary with: %s sign FILE dev.marshal.marshal\n' "$0"
}

# sign unlocks the keychain and signs FILE with the identity in it, giving the
# binary the identifier ID. -f replaces an existing signature, which is what a
# rebuild needs.
sign() {
	local file=${1:-} id=${2:-} hash
	[ -n "$file" ] && [ -n "$id" ] ||
		die "sign wants FILE and ID, e.g. sign ./marshal dev.marshal.marshal"
	[ -f "$file" ] || die "no such file: $file"
	[ -f "$keychain" ] && [ -f "$password_file" ] ||
		die "no development keychain at $keychain; run 'dev-sign.sh setup' first"
	hash=$(identity_hash)
	[ -n "$hash" ] ||
		die "$keychain holds no \"$identity_name\" identity; run 'dev-sign.sh setup'"
	security unlock-keychain -p "$(cat "$password_file")" "$keychain"
	codesign -f -s "$hash" --keychain "$keychain" -i "$id" "$file"
	printf 'signed %s as %s\n' "$file" "$id"
}

# remove deletes the keychain and the password: the whole footprint, and the
# only undo there is.
remove() {
	if [ -f "$keychain" ]; then
		security delete-keychain "$keychain"
		printf 'deleted %s\n' "$keychain"
	else
		printf 'no %s; nothing to delete\n' "$keychain"
	fi
	if [ -f "$password_file" ]; then
		rm -f "$password_file"
		rmdir "$(dirname "$password_file")" 2>/dev/null || true
		printf 'deleted %s\n' "$password_file"
	fi
}

command=${1:-}
case $command in
'')
	usage
	exit 2
	;;
-h | --help | help)
	usage
	exit 0
	;;
setup | sign | remove) ;;
*)
	printf 'dev-sign.sh: unknown command %s (try: dev-sign.sh help)\n' "$command" >&2
	exit 2
	;;
esac
shift

case $(uname -s) in
Darwin) ;;
*)
	printf 'dev-sign.sh: %s is a macOS concern (this is %s); nothing to do\n' \
		"$command" "$(uname -s)" >&2
	exit 0
	;;
esac

case $command in
setup) setup "$@" ;;
sign) sign "$@" ;;
remove) remove "$@" ;;
esac
