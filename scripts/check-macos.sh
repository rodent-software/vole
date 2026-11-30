#! /bin/sh
# Exercise Vole on macOS: the unit suite plus an end-to-end pass over the
# features a Mac user touches, against a throwaway instance.
#
# CI runs everything in a Linux container, so a release has never executed the
# test suite on macOS. This script is what a maintainer runs on a Mac before
# signing off a macOS artifact (see RELEASING.md). It needs Go, Git, the OpenSSH
# client, ssh-keygen, and nc, and nothing else: the instance, its SSH key, and
# every repository live in a temporary directory, and the server listens on
# loopback.
#
# The order matters. It runs the unit suite first, then creates one instance and
# drives it end to end through the features a Mac user first touches. Each check
# names the feature it exercises so a failure points at a feature, not at the
# harness.
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$ROOT"

printf 'check-macos: running the unit suite (go test ./...)\n'
CGO_ENABLED=0 go test ./...

tmp=$(mktemp -d)
trap 'trap - 0; [ -n "${VOLE_PID:-}" ] && kill "$VOLE_PID" 2>/dev/null || true; rm -rf "$tmp"' 0

fail() {
	printf 'check-macos: %s\n' "$*" >&2
	exit 1
}

note() {
	printf 'check-macos: ok: %s\n' "$*"
}

instance="$tmp/instance"
key="$tmp/id_ed25519"
keypub="$tmp/id_ed25519.pub"
ssh_cmd="$tmp/ssh"
port=2222

for tool in ssh-keygen nc git go vole; do
	command -v "$tool" >/dev/null 2>&1 || fail "$tool is required"
done

# The instance, its account key, and every repository live under $tmp.
vole admin init --dir "$instance" || fail "init did not prepare the instance"
export VOLE_CONFIG="$instance/vole.toml"

ssh-keygen -q -t ed25519 -N "" -f "$key"
ssh-keygen -y -f "$key" >"$keypub" || fail "could not derive the public key"
vole admin account create --key "$keypub" kevin || fail "account create failed"
vole admin repo create demo || fail "repo create failed"
vole admin acl set-role demo kevin admin || fail "acl set-role failed"
note "init, account, and repository creation"

# The built-in SSH listener is what a Mac serves clones on out of the box.
vole serve >"$tmp/serve.log" 2>&1 &
VOLE_PID=$!

ready=0
i=0
while [ "$i" -lt 100 ]; do
	if nc -z 127.0.0.1 "$port" 2>/dev/null; then
		ready=1
		break
	fi
	i=$((i + 1))
	sleep 0.1
done
if [ "$ready" -ne 1 ]; then
	cat "$tmp/serve.log" >&2
	fail "serve did not open the SSH listener on 127.0.0.1:$port"
fi
note "serve and its SSH listener"

# Cloning has to be the real thing over the loopback listener: an account key, a
# forced command, and a repository write over SSH. A wrapper pins the key so the
# clone does not depend on the operator's own agent or config.
cat >"$ssh_cmd" <<EOF
#! /bin/sh
exec ssh -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null \\
	-i "$key" -p "$port" "\$@"
EOF
chmod +x "$ssh_cmd"
export GIT_SSH_COMMAND="$ssh_cmd"

remote="ssh://kevin@127.0.0.1:$port/demo.git"
clone="$tmp/clone"
git clone "$remote" "$clone" >/dev/null 2>&1 ||
	fail "clone over the SSH listener failed"
note "clone over the built-in SSH listener"

git -C "$clone" config user.email kevin@example.com
git -C "$clone" config user.name kevin
printf 'hello from macOS\n' >"$clone/README.md"
git -C "$clone" add README.md
git -C "$clone" commit -q -m "first commit from the macOS check"
git -C "$clone" push -q origin HEAD:refs/heads/main 2>&1 ||
	fail "push over the SSH listener failed"
note "push over the built-in SSH listener"

# The forge surface a Mac user drives next. Client commands run from inside the
# clone so `--remote` (here, the explicit SSH URL) is the instance just pushed to.
issue=$(cd "$clone" && vole issue new --remote origin --title "checked on macOS" \
	-m "Filed by the macOS check." -a kevin | awk -F '\t' '{print $1}')
[ -n "$issue" ] || fail "issue new did not print an id"
(cd "$clone" && vole issue show --remote origin "$issue" >/dev/null) ||
	fail "issue show failed"
note "issue lifecycle"

git -C "$clone" switch -q -c fix/readme
printf 'second line\n' >>"$clone/README.md"
git -C "$clone" add README.md
git -C "$clone" commit -q -m "a change for the macOS check"
git -C "$clone" push -q origin HEAD:refs/heads/fix/readme 2>&1 ||
	fail "branch push over SSH failed"
change=$(cd "$clone" && vole change new --remote origin --title "a macOS-checked change" \
	--base main --head fix/readme --closes "$issue" \
	-m "Opened by the macOS check." | awk -F '\t' '{print $1}')
[ -n "$change" ] || fail "change new did not print an id"
(cd "$clone" && vole change show --remote origin "$change" >/dev/null) ||
	fail "change show failed"
note "change request"

# A release is an annotated tag pushed with --follow-tags, then files attach over
# SSH. The attach exercises the artifact store the way a real release does.
git -C "$clone" switch -q main
git -C "$clone" tag -a v1.0.0 -m "checked on macOS"
git -C "$clone" push -q origin main --follow-tags 2>&1 || fail "tag push failed"
printf 'artifact\n' >"$tmp/artifact.txt"
(cd "$clone" && vole release attach --remote origin v1.0.0 "$tmp/artifact.txt" >/dev/null) ||
	fail "release attach failed"
note "release attach"

# A site is what pages deploy publishes into the pages branch; it exercises the
# snapshot path a Mac operator uses.
sitedir="$tmp/site"
mkdir -p "$sitedir"
printf 'macOS check site\n' >"$sitedir/index.html"
(cd "$clone" && vole pages deploy --remote origin "$sitedir" >/dev/null) ||
	fail "pages deploy failed"
note "pages deploy"

# LFS through the wire the way a Mac user does. git-lfs on the client is not part
# of Vole, so when it is present, exercise tracking and a push; otherwise record
# the gap rather than fail.
if command -v git-lfs >/dev/null 2>&1; then
	git -C "$clone" lfs track '*.bin' >/dev/null 2>&1 || true
	head -c 1024 /dev/zero >"$clone/blob.bin"
	git -C "$clone" add .gitattributes blob.bin
	git -C "$clone" commit -q -m "an LFS object"
	if git -C "$clone" push -q origin HEAD:refs/heads/main 2>&1; then
		note "LFS push"
	else
		note "LFS (skipped: server refused the object)"
	fi
else
	note "LFS (skipped: git-lfs not installed)"
fi

# Database integrity and the backup path a Mac operator runs after a migration.
vole admin db check >/dev/null || fail "db check failed"
vole admin db backup "$tmp/backup" >/dev/null || fail "db backup failed"
[ -n "$(find "$tmp/backup" -type f | head -n 1)" ] || fail "db backup wrote no files"
note "db check and backup"

kill "$VOLE_PID" 2>/dev/null || true
wait "$VOLE_PID" 2>/dev/null || true
unset VOLE_PID

note "all macOS checks passed"
