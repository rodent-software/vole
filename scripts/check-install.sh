#!/bin/sh
# Check the one-command installer without a package manager.
#
# The script pins the release key's SHA-256 and fingerprint, so this check fails
# when either constant disagrees with packaging/keys/vole-release.asc. It then
# runs install.sh against temporary roots for the three supported families and
# asserts the files it writes, that a second run changes nothing, and that bad
# input is refused. No network, root, or package manager is needed: the key is
# supplied with --key and --root implies --repo-only.
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' 0

fail() {
	printf 'check-install: %s\n' "$*" >&2
	exit 1
}

note() {
	printf 'check-install: %s\n' "$*"
}

sha256() {
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{print $1}'
	else
		fail "sha256sum or shasum is required"
	fi
}

[ -f packaging/install.sh ] || fail "packaging/install.sh is missing"
[ -x packaging/install.sh ] || fail "packaging/install.sh is not executable"
[ -f packaging/keys/vole-release.asc ] || fail "packaging/keys/vole-release.asc is missing"

sh -n packaging/install.sh || fail "packaging/install.sh has a syntax error"

pinned_sha=$(sed -n 's/^VOLE_KEY_SHA256=//p' packaging/install.sh)
pinned_fpr=$(sed -n 's/^VOLE_KEY_FPR=//p' packaging/install.sh)
[ -n "$pinned_sha" ] || fail "VOLE_KEY_SHA256 is missing from packaging/install.sh"
[ -n "$pinned_fpr" ] || fail "VOLE_KEY_FPR is missing from packaging/install.sh"

actual_sha=$(sha256 packaging/keys/vole-release.asc)
[ "$pinned_sha" = "$actual_sha" ] ||
	fail "VOLE_KEY_SHA256 ($pinned_sha) does not match packaging/keys/vole-release.asc ($actual_sha)"

if command -v gpg >/dev/null 2>&1; then
	actual_fpr=$(gpg --batch --with-colons --import-options show-only \
		--import packaging/keys/vole-release.asc 2>/dev/null |
		awk -F: '$1 == "fpr" {print $10; exit}')
	[ "$pinned_fpr" = "$actual_fpr" ] ||
		fail "VOLE_KEY_FPR ($pinned_fpr) does not match packaging/keys/vole-release.asc (${actual_fpr:-none})"
fi

make_root() { # name ID ID_LIKE
	root="$tmp/$1"
	mkdir -p "$root/etc"
	{
		printf 'ID=%s\n' "$2"
		if [ -n "${3:-}" ]; then
			printf 'ID_LIKE="%s"\n' "$3"
		fi
	} >"$root/etc/os-release"
	printf '%s\n' "$root"
}

run_install() { # root [extra arguments...]
	root=$1
	shift
	sh packaging/install.sh --root "$root" --key packaging/keys/vole-release.asc \
		--repo-only --yes "$@" >/dev/null
}

# Debian and Ubuntu use a signed-by keyring and a one-line source.
debian=$(make_root debian debian "")
run_install "$debian"
[ -f "$debian/etc/apt/keyrings/vole.asc" ] || fail "apt: keyring was not written"
[ -f "$debian/etc/apt/sources.list.d/vole.list" ] || fail "apt: source list was not written"
grep -q 'signed-by=/etc/apt/keyrings/vole.asc' "$debian/etc/apt/sources.list.d/vole.list" ||
	fail "apt: source list does not name the keyring"
grep -q '/channels/stable/apt \./' "$debian/etc/apt/sources.list.d/vole.list" ||
	fail "apt: source list does not name the stable apt tree"
run_install "$debian"
[ "$(wc -l <"$debian/etc/apt/sources.list.d/vole.list")" -eq 1 ] ||
	fail "apt: a second run rewrote the source list more than once"

ubuntu=$(make_root ubuntu ubuntu "debian")
run_install "$ubuntu"
[ -f "$ubuntu/etc/apt/sources.list.d/vole.list" ] || fail "ubuntu: apt was not detected from ID_LIKE"

# Fedora and its derivatives use an RPM repository file with both checks on.
fedora=$(make_root fedora fedora "")
run_install "$fedora"
repo="$fedora/etc/yum.repos.d/vole.repo"
[ -f "$repo" ] || fail "dnf: repository file was not written"
[ -f "$fedora/etc/pki/rpm-gpg/RPM-GPG-KEY-vole" ] || fail "dnf: key was not written"
grep -q '^baseurl=.*/channels/stable/yum/$' "$repo" || fail "dnf: baseurl is wrong"
grep -q '^gpgcheck=1$' "$repo" || fail "dnf: gpgcheck is not enabled"
grep -q '^repo_gpgcheck=1$' "$repo" || fail "dnf: repo_gpgcheck is not enabled"
grep -q '^gpgkey=file:///etc/pki/rpm-gpg/RPM-GPG-KEY-vole$' "$repo" || fail "dnf: gpgkey is wrong"
run_install "$fedora"

rocky=$(make_root rocky rocky "rhel centos fedora")
run_install "$rocky"
[ -f "$rocky/etc/yum.repos.d/vole.repo" ] || fail "rocky: dnf was not detected from ID_LIKE"

# Arch reads a section in pacman.conf and a keyring that was marked trusted.
arch=$(make_root arch arch "")
run_install "$arch"
conf="$arch/etc/pacman.conf"
[ -f "$conf" ] || fail "pacman: pacman.conf was not written"
grep -q '^\[vole\]$' "$conf" || fail "pacman: repository section is missing"
grep -Fq 'Server = https://rodent.software/vole/channels/stable/pacman/$arch' "$conf" ||
	fail "pacman: Server line is wrong"
grep -q '^SigLevel = Required DatabaseRequired$' "$conf" || fail "pacman: SigLevel is wrong"
run_install "$arch"
[ "$(grep -c '^\[vole\]$' "$conf" || true)" -eq 1 ] ||
	fail "pacman: a second run duplicated the repository section"

# --version replaces the channel with one release's artifact tree.
pinned=$(make_root pinned debian "")
run_install "$pinned" --version v0.2.0
grep -q '/releases/v0.2.0/artifacts/apt \./' "$pinned/etc/apt/sources.list.d/vole.list" ||
	fail "version: the pinned apt tree is wrong"

# --dry-run works without root and writes nothing.
plan=$(sh packaging/install.sh --dry-run)
printf '%s\n' "$plan" | grep -q 'would run:' || fail "dry-run: no install command in the plan"
printf '%s\n' "$plan" | grep -q 'detected ' || fail "dry-run: no detected distribution in the plan"
printf '%s\n' "$plan" | grep -q 'would follow channel stable' ||
	fail "dry-run: no channel in the plan"

plan=$(sh packaging/install.sh --dry-run --version v0.2.0)
printf '%s\n' "$plan" | grep -q 'would install release v0.2.0' ||
	fail "dry-run: the pinned release was not reported"

# A key that is not the release key is refused before anything is written.
bad=$(make_root bad debian "")
: >"$tmp/wrong-key.asc"
if sh packaging/install.sh --root "$bad" --key "$tmp/wrong-key.asc" --repo-only \
	>"$tmp/wrong-key.log" 2>&1; then
	fail "an empty key was accepted"
fi
grep -q 'checksum mismatch' "$tmp/wrong-key.log" || fail "a bad key did not report a checksum mismatch"
[ ! -e "$bad/etc/apt" ] || fail "a bad key still wrote apt configuration"

# Unsupported distributions and invalid options fail with a clear message.
other=$(make_root other gentoo "")
if sh packaging/install.sh --root "$other" --key packaging/keys/vole-release.asc \
	--repo-only >"$tmp/other.log" 2>&1; then
	fail "an unsupported distribution was accepted"
fi
grep -q 'unsupported distribution' "$tmp/other.log" || fail "an unsupported distribution did not say so"

if sh packaging/install.sh --dry-run --channel '../bad' >"$tmp/channel.log" 2>&1; then
	fail "an invalid channel name was accepted"
fi
grep -q 'invalid channel name' "$tmp/channel.log" || fail "an invalid channel name did not say so"

sh packaging/install.sh --help >/dev/null || fail "--help failed"

note "install script checks passed"
