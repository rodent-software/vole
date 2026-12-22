#!/bin/sh
# Check the one-command runner bootstrap without changing the host.
#
# This exercises --help, --dry-run, argument validation, pinned-release URLs,
# and the macOS dry-run path with a fake uname. The full install path is
# exercised by documentation/cloud-init checks and by a maintainer smoke test;
# this script catches syntax and plan regressions on every push.
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"

fail() {
	printf 'check-runner-install: %s\n' "$*" >&2
	exit 1
}

[ -f packaging/runner-install.sh ] || fail "packaging/runner-install.sh is missing"
[ -x packaging/runner-install.sh ] || fail "packaging/runner-install.sh is not executable"
sh -n packaging/runner-install.sh || fail "packaging/runner-install.sh has a syntax error"

help=$(sh packaging/runner-install.sh --help)
for flag in --remote --repo --version --dry-run --check; do
	printf '%s\n' "$help" | grep -q -- "$flag" || fail "--help does not mention $flag"
done

plan=$(sh packaging/runner-install.sh --dry-run \
	--remote ssh://git@forge.example.com:2222 --repo vole --label gpu \
	--guest linux/amd64 --jobs 2)
printf '%s\n' "$plan" | grep -q 'would install Vole from https://rodent.software/vole/channels/stable' ||
	fail "dry-run does not name the Vole channel"
printf '%s\n' "$plan" | grep -q 'would install Paca from https://rodent.software/paca/channels/stable' ||
	fail "dry-run does not name the Paca channel"
printf '%s\n' "$plan" | grep -q 'would run vole runner --remote ssh://git@forge.example.com:2222' ||
	fail "dry-run does not show the runner arguments"
printf '%s\n' "$plan" | grep -q -- '--repos vole' || fail "dry-run dropped --repo"
printf '%s\n' "$plan" | grep -q -- '--label gpu' || fail "dry-run dropped --label"
printf '%s\n' "$plan" | grep -q -- '--guest linux/amd64' || fail "dry-run dropped --guest"

plan=$(sh packaging/runner-install.sh --dry-run --version 0.2.0 \
	--remote ssh://git@forge.example.com)
printf '%s\n' "$plan" | grep -q 'https://rodent.software/vole/releases/v0.2.0/artifacts' ||
	fail "pinned Vole release URL is wrong"
printf '%s\n' "$plan" | grep -q 'https://rodent.software/paca/releases/v0.2.0/artifacts' ||
	fail "pinned Paca release URL is wrong"

if sh packaging/runner-install.sh --dry-run --network bogus >/dev/null 2>&1; then
	fail "an invalid network was accepted"
fi
if sh packaging/runner-install.sh --dry-run --remote https://example.com >/dev/null 2>&1; then
	fail "an invalid remote was accepted"
fi
if sh packaging/runner-install.sh --dry-run --channel '../bad' >/dev/null 2>&1; then
	fail "an invalid channel was accepted"
fi
if sh packaging/runner-install.sh --dry-run --jobs 0 >/dev/null 2>&1; then
	fail "zero jobs were accepted"
fi

# The macOS path is a LaunchAgent and per-user layout. Fake uname so the same
# dry-run runs on Linux CI.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' 0
cat >"$tmp/uname" <<'UNAME'
#!/bin/sh
case "$1" in
-s) printf 'Darwin\n' ;;
-m) printf 'arm64\n' ;;
*) printf 'Darwin\n' ;;
esac
UNAME
chmod +x "$tmp/uname"
plan=$(PATH="$tmp:$PATH" HOME="$tmp/home" sh packaging/runner-install.sh --dry-run \
	--remote ssh://git@forge.example.com:2222 --repo vole)
printf '%s\n' "$plan" | grep -q 'would configure a Vole runner on darwin (arm64)' ||
	fail "macOS dry-run was not detected"
printf '%s\n' "$plan" | grep -q 'LaunchAgent' || fail "macOS dry-run does not mention the LaunchAgent"
printf '%s\n' "$plan" | grep -q 'Library/Caches/vole-runner' ||
	fail "macOS dry-run uses the wrong runner directory"

printf 'check-runner-install: checks passed\n'
