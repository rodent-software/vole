#!/bin/sh
# Install and configure a Vole CI runner on Linux or macOS.
#
# The release publishes this file as runner-install.sh and serves it at
# /vole/channels/<channel>/runner-install.sh. It installs Vole and Paca from
# their release channels (or a pinned release), installs Paca's prebuilt Linux
# guest assets, creates the Linux runner account and SSH key, pins the forge
# host key, writes the service configuration, and starts the runner.
#
# Run with --help for the options. Use --dry-run to inspect the plan and
# --check after installation to verify the machine. This file is POSIX sh and
# is checked by scripts/check-runner-install.sh in every push.
set -eu

PROG=vole-runner-install
VOLE_BASE=${VOLE_BASE:-https://rodent.software/vole}
PACA_BASE=${PACA_BASE:-https://rodent.software/paca}
CHANNEL=stable
VERSION=
REMOTE=
REPOS=
LABELS=
GUESTS=
JOBS=1
NETWORK=bridge
MEMORY=4G
CPUS=2
DISK_RESERVE=2G
RUNNER_USER=ci-runner
RUNNER_DIR=
KNOWN_HOSTS=
ACCOUNT=
DRY_RUN=0
CHECK=0
FORCE_HOST_KEY=0
YES=0
OS=
ARCH=
PACA_HOME=
PACA_BIN=
VOLE_BIN=

usage() {
	cat <<'HELP'
Install a Vole CI runner.

Usage: runner-install.sh --remote <url> [options]

Options:
  --remote <url>        forge SSH URL, for example ssh://git@forge.example.com:2222
  --repo <name>         repository this runner may serve; repeatable
  --label <name>        machine or pool label; repeatable
  --guest <platform>/<arch>
                        guest this runner advertises; repeatable, empty derives
                        the set from the host and Paca
  --jobs <n>            concurrent jobs (default 1)
  --network <mode>      none or bridge (default bridge)
  --memory <size>       memory per VM (default 4G)
  --cpus <n>            CPUs per VM (default 2)
  --disk-reserve <size> free space kept under the runner directory (default 2G)
  --user <name>         Linux service account (default ci-runner)
  --dir <path>          runner checkouts/cache directory
  --account <name>      bot account name used in the printed registration commands
  --known-hosts <path>  SSH known-hosts file to pin the forge in
  --channel <name>      follow this release channel (default stable)
  --version <tag>       install a pinned Vole and Paca release, for example v0.2.0
  --dry-run             print the plan, change nothing
  --check               check an existing runner and exit without changing it
  --force-host-key      replace an existing known-hosts pin
  --yes                 accepted for non-interactive callers
  -h, --help            show this help

Linux installs as root (for example `curl ... | sudo sh -s -- --remote ...`).
macOS installs a per-user LaunchAgent and must run as the login account, not
root. Windows uses `vole service install --role runner`; see
https://vole.rodent.software/deploy/windows/#ci-runners-on-windows.
HELP
}

log() { printf '%s: %s\n' "$PROG" "$*"; }
warn() { printf '%s: warning: %s\n' "$PROG" "$*" >&2; }
die() { printf '%s: %s\n' "$PROG" "$*" >&2; exit 1; }

fetch() {
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 --retry-delay 2 -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		die "curl or wget is required to download $1"
	fi
}

need_value() {
	[ "$#" -ge 2 ] || die "$1 needs a value"
	[ -n "$2" ] || die "$1 needs a value"
}

validate_token() { # option value
	case "$2" in
	'' | *[[:space:]]*)
		die "$1 must not be empty or contain whitespace"
		;;
	esac
}

validate_path() { # option value
	case "$2" in
	'' | *[[:space:]]*)
		die "$1 must not be empty or contain whitespace"
		;;
	/*) ;;
	*)
		die "$1 must be an absolute path"
		;;
	esac
}

append_list() { # variable-name value option
	eval "current=\${$1:-}"
	if [ -n "$current" ]; then
		eval "$1=\"\$current \$2\""
	else
		eval "$1=\$2"
	fi
}

while [ "$#" -gt 0 ]; do
	case "$1" in
	--*=*)
		arg=${1%%=*}
		val=${1#*=}
		shift
		set -- "$arg" "$val" "$@"
		continue
		;;
	esac
	case "$1" in
	--remote)
		need_value "$@"
		REMOTE=$2
		shift 2
		;;
	--repo)
		need_value "$@"
		validate_token "--repo" "$2"
		append_list REPOS "$2"
		shift 2
		;;
	--label)
		need_value "$@"
		validate_token "--label" "$2"
		append_list LABELS "$2"
		shift 2
		;;
	--guest)
		need_value "$@"
		validate_token "--guest" "$2"
		append_list GUESTS "$2"
		shift 2
		;;
	--jobs)
		need_value "$@"
		JOBS=$2
		shift 2
		;;
	--network)
		need_value "$@"
		NETWORK=$2
		shift 2
		;;
	--memory)
		need_value "$@"
		MEMORY=$2
		shift 2
		;;
	--cpus)
		need_value "$@"
		CPUS=$2
		shift 2
		;;
	--disk-reserve)
		need_value "$@"
		DISK_RESERVE=$2
		shift 2
		;;
	--user)
		need_value "$@"
		RUNNER_USER=$2
		shift 2
		;;
	--dir)
		need_value "$@"
		RUNNER_DIR=$2
		shift 2
		;;
	--account)
		need_value "$@"
		ACCOUNT=$2
		shift 2
		;;
	--known-hosts)
		need_value "$@"
		KNOWN_HOSTS=$2
		shift 2
		;;
	--channel)
		need_value "$@"
		CHANNEL=$2
		shift 2
		;;
	--version)
		need_value "$@"
		VERSION=$2
		shift 2
		;;
	--dry-run)
		DRY_RUN=1
		shift
		;;
	--check)
		CHECK=1
		shift
		;;
	--force-host-key)
		FORCE_HOST_KEY=1
		shift
		;;
	--yes | -y)
		YES=1
		shift
		;;
	-h | --help)
		usage
		exit 0
		;;
	*)
		die "unknown option: $1 (try --help)"
		;;
	esac
done

case "$CHANNEL" in
'' | *[!A-Za-z0-9._-]*)
	die "invalid channel name: $CHANNEL"
	;;
esac
if [ -n "$VERSION" ]; then
	case "$VERSION" in
	v*) ;;
	*) VERSION="v$VERSION" ;;
	esac
	case "$VERSION" in
	*[!A-Za-z0-9._-]*)
		die "invalid release version: $VERSION"
		;;
	esac
fi
case "$JOBS" in
'' | *[!0-9]* | 0) die "--jobs must be a positive integer" ;;
esac
case "$CPUS" in
'' | *[!0-9]* | 0) die "--cpus must be a positive integer" ;;
esac
case "$NETWORK" in
none | bridge) ;;
*) die "--network must be none or bridge" ;;
esac
validate_token "--memory" "$MEMORY"
validate_token "--disk-reserve" "$DISK_RESERVE"
if [ -n "$REMOTE" ]; then
	case "$REMOTE" in
	ssh://*@*) ;;
	*) die "--remote must look like ssh://git@host[:port]" ;;
	esac
	case "$REMOTE" in
	*[[:space:]]*) die "--remote must not contain whitespace" ;;
	esac
fi
if [ -n "$RUNNER_USER" ]; then
	validate_token "--user" "$RUNNER_USER"
fi
if [ -n "$RUNNER_DIR" ]; then
	validate_path "--dir" "$RUNNER_DIR"
fi
if [ -n "$KNOWN_HOSTS" ]; then
	validate_path "--known-hosts" "$KNOWN_HOSTS"
fi

detect_os() {
	case "$(uname -s)" in
	Linux) OS=linux ;;
	Darwin) OS=darwin ;;
	*)
		die "this script configures runners on Linux and macOS; on Windows use vole service install --role runner"
		;;
	esac
	case "$(uname -m)" in
	x86_64 | amd64) ARCH=amd64 ;;
	arm64 | aarch64) ARCH=arm64 ;;
	*) die "unsupported architecture: $(uname -m)" ;;
	esac
}

detect_remote() {
	case "$REMOTE" in
	ssh://*@*) ;;
	*) return ;;
	esac
	rest=${REMOTE#ssh://}
	rest=${rest#*@}
	REMOTE_HOST=${rest%%/*}
	case "$REMOTE_HOST" in
	*:*)
		REMOTE_PORT=${REMOTE_HOST##*:}
		REMOTE_HOST=${REMOTE_HOST%:*}
		;;
	*) REMOTE_PORT=22 ;;
	esac
	[ -n "$REMOTE_HOST" ] || die "could not parse host from --remote"
	case "$REMOTE_PORT" in
	'' | *[!0-9]*) die "invalid SSH port in --remote: $REMOTE_PORT" ;;
	esac
}

release_base() { # base
	if [ -n "$VERSION" ]; then
		printf '%s/releases/%s/artifacts' "$1" "$VERSION"
	else
		printf '%s/channels/%s' "$1" "$CHANNEL"
	fi
}

detect_linux_family() {
	[ -r /etc/os-release ] || die "cannot read /etc/os-release"
	# shellcheck disable=SC1091
	. /etc/os-release
	ids=" ${ID:-} ${ID_LIKE:-} "
	case "$ids" in
	*" debian "* | *" ubuntu "*) LINUX_FAMILY=apt ;;
	*" fedora "* | *" rhel "* | *" centos "* | *" rocky "* | *" almalinux "*) LINUX_FAMILY=dnf ;;
	*" arch "*) LINUX_FAMILY=pacman ;;
	*) die "unsupported Linux distribution '${ID:-unknown}'; use a Debian/Ubuntu, Fedora/RHEL/Rocky/AlmaLinux, or Arch host" ;;
	esac
}

configure_defaults() {
	if [ "$OS" = linux ]; then
		[ -n "$RUNNER_DIR" ] || RUNNER_DIR=/var/lib/vole-runner
		[ -n "$KNOWN_HOSTS" ] || KNOWN_HOSTS=/etc/vole/runner_known_hosts
		PACA_HOME="$RUNNER_DIR/.paca"
	elif [ "$OS" = darwin ]; then
		[ -n "$RUNNER_DIR" ] || RUNNER_DIR="$HOME/Library/Caches/vole-runner"
		[ -n "$KNOWN_HOSTS" ] || KNOWN_HOSTS="$RUNNER_DIR/known_hosts"
		PACA_HOME=${PACA_HOME:-"$HOME/.paca"}
		PATH="$HOME/.local/bin:/opt/homebrew/bin:$PATH"
		export PATH
	fi
}

runner_args() {
	printf '%s' "--remote $REMOTE --network $NETWORK --dir $RUNNER_DIR --jobs $JOBS --memory $MEMORY --cpus $CPUS --disk-reserve $DISK_RESERVE --known-hosts $KNOWN_HOSTS"
	for repo in $REPOS; do
		printf ' --repos %s' "$repo"
	done
	for label in $LABELS; do
		printf ' --label %s' "$label"
	done
	for guest in $GUESTS; do
		printf ' --guest %s' "$guest"
	done
}

print_plan() {
	if [ -n "$REMOTE" ]; then
		detect_remote
	fi
	log "would configure a Vole runner on $OS ($ARCH)"
	if [ "$OS" = linux ]; then
		[ "$(id -u)" -eq 0 ] || log "would require root"
		log "would install Vole from $(release_base "$VOLE_BASE")"
		log "would install Paca from $(release_base "$PACA_BASE")"
		log "would install virtiofsd if it is missing"
		log "would ensure Linux guest assets under $PACA_HOME"
		log "would create account $RUNNER_USER, add it to kvm, and create its SSH key under $RUNNER_DIR/.ssh"
		if [ -n "$REMOTE" ] && [ "$FORCE_HOST_KEY" = 0 ] && [ -s "$KNOWN_HOSTS" ]; then
			log "would keep the existing host-key pin $KNOWN_HOSTS"
		elif [ -n "$REMOTE" ]; then
			log "would pin $REMOTE_HOST:$REMOTE_PORT in $KNOWN_HOSTS"
		else
			log "would pin the forge host key in $KNOWN_HOSTS"
		fi
		log "would write $KNOWN_HOSTS and /etc/vole/runner.env"
		log "would enable and restart vole-runner.service"
		if [ -n "$REMOTE" ]; then
			log "would run vole runner $(runner_args)"
		fi
	else
		log "would install Vole from $(release_base "$VOLE_BASE")"
		log "would install Paca from $(release_base "$PACA_BASE")"
		log "would ensure Linux guest assets under $PACA_HOME"
		log "would create a LaunchAgent for $RUNNER_DIR"
		if [ -n "$REMOTE" ]; then
			log "would run vole runner $(runner_args)"
		fi
	fi
	log "would print registration commands for the runner public key"
}

install_vole() {
	url="$(release_base "$VOLE_BASE")/install.sh"
	script="$tmp/vole-install.sh"
	log "installing Vole from $url"
	fetch "$url" "$script"
	set -- --channel "$CHANNEL" --yes
	if [ -n "$VERSION" ]; then
		set -- "$@" --version "$VERSION"
	fi
	sh "$script" "$@"
}

install_paca() {
	url="$(release_base "$PACA_BASE")/install.sh"
	script="$tmp/paca-install.sh"
	log "installing Paca from $url"
	fetch "$url" "$script"
	set -- --channel "$CHANNEL" --yes
	if [ -n "$VERSION" ]; then
		set -- "$@" --version "$VERSION"
	fi
	sh "$script" "$@"
}

refresh_binaries() {
	PATH="$PATH:/usr/local/bin"
	export PATH
	VOLE_BIN=$(command -v vole 2>/dev/null || true)
	[ -n "$VOLE_BIN" ] || die "vole was not found on PATH after installation"
	PACA_BIN=${PACA_BIN:-$(command -v paca 2>/dev/null || true)}
	[ -n "$PACA_BIN" ] && [ -x "$PACA_BIN" ] || die "paca was not found on PATH after installation"
}

install_runtime_packages_linux() {
	detect_linux_family
	if command -v virtiofsd >/dev/null 2>&1 || [ -x /usr/libexec/virtiofsd ]; then
		return
	fi
	log "installing virtiofsd"
	case "$LINUX_FAMILY" in
	apt)
		apt-get update
		DEBIAN_FRONTEND=noninteractive apt-get install -y virtiofsd
		;;
	dnf)
		dnf install -y virtiofsd
		;;
	pacman)
		pacman -S --needed --noconfirm virtiofsd
		;;
	esac
}

install_guest_assets() {
	log "installing Paca's Linux guest assets under $PACA_HOME"
	set -- "$PACA_BIN" assets install-linux --home "$PACA_HOME" --force
	if [ -n "$VERSION" ]; then
		set -- "$@" --version "$VERSION"
	else
		set -- "$@" --channel "$CHANNEL"
	fi
	"$@"
}

ensure_linux_account() {
	if ! getent group "$RUNNER_USER" >/dev/null 2>&1; then
		groupadd --system "$RUNNER_USER" || die "could not create group $RUNNER_USER"
	fi
	if ! id "$RUNNER_USER" >/dev/null 2>&1; then
		useradd --system --gid "$RUNNER_USER" --home-dir "$RUNNER_DIR" \
			--create-home --shell /usr/sbin/nologin \
			--comment "Vole CI runner" "$RUNNER_USER" || \
			die "could not create account $RUNNER_USER"
	fi
	if getent group kvm >/dev/null 2>&1; then
		usermod -aG kvm "$RUNNER_USER" || die "could not add $RUNNER_USER to kvm"
	else
		warn "the kvm group does not exist; /dev/kvm access still has to be arranged"
	fi
	install -d -o "$RUNNER_USER" -g "$RUNNER_USER" -m 0755 "$RUNNER_DIR" "$PACA_HOME"
	install -d -o "$RUNNER_USER" -g "$RUNNER_USER" -m 0700 "$RUNNER_DIR/.ssh"
	if [ ! -f "$RUNNER_DIR/.ssh/id_ed25519" ]; then
		su -s /bin/sh "$RUNNER_USER" -c "ssh-keygen -q -t ed25519 -N '' -C 'vole-runner@$(hostname)' -f $RUNNER_DIR/.ssh/id_ed25519" ||
			die "could not create the runner SSH key"
	fi
	chown -R "$RUNNER_USER:$RUNNER_USER" "$RUNNER_DIR/.ssh"
	chmod 0700 "$RUNNER_DIR/.ssh"
	chmod 0600 "$RUNNER_DIR/.ssh/id_ed25519"
}

pin_host_key() {
	[ -n "$REMOTE" ] || die "--remote is required to pin the forge host key"
	command -v ssh-keyscan >/dev/null 2>&1 || die "ssh-keyscan is required (install the OpenSSH client)"
	detect_remote
	if [ -e "$KNOWN_HOSTS" ] && [ -s "$KNOWN_HOSTS" ] && [ "$FORCE_HOST_KEY" = 0 ]; then
		log "keeping existing host-key pin at $KNOWN_HOSTS"
		return
	fi
	dir=$(dirname "$KNOWN_HOSTS")
	install -d -m 0755 "$dir"
	tmp_known="$tmp/known_hosts"
	i=0
	while [ "$i" -lt 5 ]; do
		if [ "$REMOTE_PORT" = 22 ]; then
			ssh-keyscan -T 5 "$REMOTE_HOST" >"$tmp_known" 2>/dev/null || true
		else
			ssh-keyscan -T 5 -p "$REMOTE_PORT" "$REMOTE_HOST" >"$tmp_known" 2>/dev/null || true
		fi
		if [ -s "$tmp_known" ]; then
			break
		fi
		i=$((i + 1))
		[ "$i" -ge 5 ] || sleep 2
	done
	[ -s "$tmp_known" ] || die "could not fetch the SSH host key for $REMOTE_HOST:$REMOTE_PORT"
	if [ "$OS" = linux ]; then
		install -m 0644 "$tmp_known" "$KNOWN_HOSTS"
	else
		install -m 0600 "$tmp_known" "$KNOWN_HOSTS"
	fi
	log "pinned $REMOTE_HOST:$REMOTE_PORT in $KNOWN_HOSTS"
}

write_linux_runner_env() {
	install -d -m 0755 /etc/vole
	{
		printf 'VOLE_RUNNER_ARGS=%s\n' "$(runner_args)"
		if [ -x /usr/libexec/virtiofsd ]; then
			printf 'PACA_VIRTIOFSD=/usr/libexec/virtiofsd\n'
		elif command -v virtiofsd >/dev/null 2>&1; then
			printf 'PACA_VIRTIOFSD=%s\n' "$(command -v virtiofsd)"
		fi
		# Kept for logical paca:// references and older runners; direct Git+LFS
		# image locators need no remote.
		printf 'PACA_REMOTE=%s/paca.git\n' "${REMOTE%/}"
	} >"$tmp/runner.env"
	install -m 0640 "$tmp/runner.env" /etc/vole/runner.env
}

start_linux_service() {
	command -v systemctl >/dev/null 2>&1 || die "systemctl is required to run the packaged vole-runner service"
	systemctl daemon-reload
	systemctl enable vole-runner >/dev/null
	systemctl restart vole-runner
	sleep 1
	if ! systemctl is-active --quiet vole-runner; then
		warn "vole-runner.service is not active yet; check: journalctl -u vole-runner"
	fi
}

install_linux() {
	[ -n "$REMOTE" ] || die "--remote is required"
	[ "$(id -u)" -eq 0 ] || die "run as root, for example: curl -fsSL $VOLE_BASE/channels/$CHANNEL/runner-install.sh | sudo sh -s -- --remote $REMOTE"
	detect_remote
	install_vole
	install_paca
	refresh_binaries
	install_runtime_packages_linux
	ensure_linux_account
	install_guest_assets
	chown -R "$RUNNER_USER:$RUNNER_USER" "$PACA_HOME"
	pin_host_key
	write_linux_runner_env
	start_linux_service
	log "installed vole-runner.service for $RUNNER_USER"
	print_registration "$RUNNER_DIR/.ssh/id_ed25519.pub"
}

install_darwin() {
	[ "$(id -u)" -ne 0 ] || die "run as the macOS login account, not root; launchd loads a per-user LaunchAgent"
	[ -n "$REMOTE" ] || die "--remote is required"
	detect_remote
	install_vole
	install_paca
	refresh_binaries
	if [ -z "${LABELS:-}" ]; then
		LABELS="macos $ARCH"
	fi
	install_guest_assets
	mkdir -p "$RUNNER_DIR" "$HOME/Library/Logs/vole-runner" "$HOME/Library/LaunchAgents"
	if [ ! -f "$HOME/.ssh/id_ed25519" ]; then
		install -d -m 0700 "$HOME/.ssh"
		ssh-keygen -q -t ed25519 -N '' -C "vole-runner@$(hostname)" -f "$HOME/.ssh/id_ed25519"
	fi
	pin_host_key
	plist="$HOME/Library/LaunchAgents/software.rodent.vole-runner.plist"
	args_xml=
	for repo in $REPOS; do
		args_xml="$args_xml
      <string>--repos</string><string>$repo</string>"
	done
	for label in $LABELS; do
		args_xml="$args_xml
      <string>--label</string><string>$label</string>"
	done
	for guest in $GUESTS; do
		args_xml="$args_xml
      <string>--guest</string><string>$guest</string>"
	done
	paca_remote="${REMOTE%/}/paca.git"
	paca_dir=$(dirname "$PACA_BIN")
	vole_dir=$(dirname "$VOLE_BIN")
	runner_path="$HOME/.local/bin:$paca_dir:$vole_dir:/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"
	cat >"$plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key><string>software.rodent.vole-runner</string>
  <key>ProgramArguments</key>
  <array>
    <string>$VOLE_BIN</string>
    <string>runner</string>
    <string>--remote</string><string>$REMOTE</string>
    <string>--dir</string><string>$RUNNER_DIR</string>
    <string>--jobs</string><string>$JOBS</string>
    <string>--known-hosts</string><string>$KNOWN_HOSTS</string>
    <string>--network</string><string>$NETWORK</string>
    <string>--memory</string><string>$MEMORY</string>
    <string>--cpus</string><string>$CPUS</string>
    <string>--disk-reserve</string><string>$DISK_RESERVE</string>$args_xml
  </array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>HOME</key><string>$HOME</string>
    <key>PATH</key><string>$runner_path</string>
    <key>PACA_BIN</key><string>$PACA_BIN</string>
    <key>PACA_HOME</key><string>$PACA_HOME</string>
    <key>PACA_REMOTE</key><string>$paca_remote</string>
  </dict>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key><true/>
  <key>ThrottleInterval</key><integer>10</integer>
  <key>ProcessType</key><string>Background</string>
  <key>StandardOutPath</key><string>$HOME/Library/Logs/vole-runner/runner.log</string>
  <key>StandardErrorPath</key><string>$HOME/Library/Logs/vole-runner/runner.err</string>
</dict>
</plist>
PLIST
	plutil -lint "$plist" >/dev/null
	launchctl bootout "gui/$(id -u)" "$plist" 2>/dev/null || true
	launchctl bootstrap "gui/$(id -u)" "$plist"
	launchctl kickstart -k "gui/$(id -u)/software.rodent.vole-runner"
	if [ ! -s "$PACA_HOME/vms/tahoe-base/agent.json" ]; then
		warn "no prepared tahoe-base image under $PACA_HOME; macOS jobs need a prepared image"
	fi
	log "installed macOS LaunchAgent software.rodent.vole-runner"
	print_registration "$HOME/.ssh/id_ed25519.pub"
}

print_registration() { # public-key-path
	key=$1
	account=${ACCOUNT:-ci-runner-1}
	log "public key: $key"
	if [ -f "$key" ]; then
		cat "$key"
	fi
	log "from a machine with admin access, pipe this public key to the forge:"
	cat <<REG
  vole admin --remote $REMOTE account create $account --bot --key -
REG
	if [ -n "$REPOS" ]; then
		for repo in $REPOS; do
			printf '  vole admin --remote %s acl set-role %s %s runner\n' "$REMOTE" "$repo" "$account"
		done
	else
		cat <<REG
  vole admin --remote $REMOTE acl set-role <repository> $account runner
REG
	fi
	log "then verify the machine: $PROG --check"
}

check_result() { # 0|1 label detail
	if [ "$1" = 0 ]; then
		printf 'ok: %s\n' "$2"
	else
		printf 'FAIL: %s%s\n' "$2" "${3:+ ($3)}"
		CHECK_FAILED=1
	fi
}

check_runner() {
	CHECK_FAILED=0
	if [ "$OS" = linux ]; then
		if command -v vole >/dev/null 2>&1; then
			check_result 0 "vole present ($(vole version 2>/dev/null || true))"
		else
			check_result 1 "vole is not on PATH"
		fi
		if command -v paca >/dev/null 2>&1; then
			check_result 0 "paca present ($(paca version 2>/dev/null || true))"
		else
			check_result 1 "paca is not on PATH"
		fi
		if [ -x /usr/libexec/virtiofsd ] || command -v virtiofsd >/dev/null 2>&1; then
			check_result 0 "virtiofsd present"
		else
			check_result 1 "virtiofsd not found"
		fi
		if id "$RUNNER_USER" >/dev/null 2>&1; then
			check_result 0 "runner account $RUNNER_USER exists"
			if id -nG "$RUNNER_USER" | tr ' ' '\n' | grep -qx kvm && su -s /bin/sh "$RUNNER_USER" -c 'test -r /dev/kvm' 2>/dev/null; then
				check_result 0 "$RUNNER_USER can read /dev/kvm"
			else
				check_result 1 "$RUNNER_USER cannot read /dev/kvm" "is the host KVM-enabled and is the account in kvm?"
			fi
		else
			check_result 1 "runner account $RUNNER_USER is missing"
		fi
		if [ -s "$RUNNER_DIR/.ssh/id_ed25519" ]; then
			check_result 0 "runner SSH key exists"
		else
			check_result 1 "runner SSH key is missing at $RUNNER_DIR/.ssh/id_ed25519"
		fi
		if [ -s /etc/vole/runner.env ] && grep -q '^VOLE_RUNNER_ARGS=--remote ' /etc/vole/runner.env; then
			check_result 0 "/etc/vole/runner.env is configured"
		else
			check_result 1 "/etc/vole/runner.env is missing VOLE_RUNNER_ARGS"
		fi
		if [ -s "$KNOWN_HOSTS" ]; then
			check_result 0 "host key pin exists at $KNOWN_HOSTS"
		else
			check_result 1 "host key pin is missing at $KNOWN_HOSTS"
		fi
		if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet vole-runner; then
			check_result 0 "vole-runner.service is active"
		else
			check_result 1 "vole-runner.service is not active"
		fi
	else
		if command -v vole >/dev/null 2>&1; then
			check_result 0 "vole present ($(vole version 2>/dev/null || true))"
		else
			check_result 1 "vole is not on PATH"
		fi
		if command -v paca >/dev/null 2>&1; then
			check_result 0 "paca present ($(paca version 2>/dev/null || true))"
		else
			check_result 1 "paca is not on PATH"
		fi
		if [ -s "$HOME/.ssh/id_ed25519" ]; then
			check_result 0 "runner SSH key exists"
		else
			check_result 1 "runner SSH key is missing at $HOME/.ssh/id_ed25519"
		fi
		if [ -s "$KNOWN_HOSTS" ]; then
			check_result 0 "host key pin exists at $KNOWN_HOSTS"
		else
			check_result 1 "host key pin is missing at $KNOWN_HOSTS"
		fi
		if [ -f "$HOME/Library/LaunchAgents/software.rodent.vole-runner.plist" ] && launchctl print "gui/$(id -u)/software.rodent.vole-runner" >/dev/null 2>&1; then
			check_result 0 "LaunchAgent software.rodent.vole-runner is loaded"
		else
			check_result 1 "LaunchAgent software.rodent.vole-runner is not loaded"
		fi
		if [ ! -s "$PACA_HOME/vms/tahoe-base/agent.json" ]; then
			warn "no prepared tahoe-base image under $PACA_HOME; macOS jobs need a prepared image"
		fi
	fi
	kernel=vmlinuz
	[ "$ARCH" = arm64 ] && [ -f "$PACA_HOME/assets/linux/Image" ] && kernel=Image
	for asset in "$PACA_HOME/assets/linux/$kernel" "$PACA_HOME/assets/linux/initramfs.cpio.gz" "$PACA_HOME/assets/linux/initramfs-net.cpio.gz" "$PACA_HOME/assets/linux/scratch.ext4"; do
		if [ -s "$asset" ]; then
			check_result 0 "guest asset $asset"
		else
			check_result 1 "guest asset missing: $asset"
		fi
	done
	[ "$CHECK_FAILED" = 0 ] || die "runner checks failed"
	log "runner checks passed"
}

detect_os
configure_defaults
if [ "$DRY_RUN" = 1 ]; then
	print_plan
	exit 0
fi
if [ "$CHECK" = 1 ]; then
	# Leave room to verify a configured runner without re-specifying its args.
	if [ "$OS" = linux ]; then
		[ -n "$RUNNER_DIR" ] || RUNNER_DIR=/var/lib/vole-runner
		PACA_HOME="$RUNNER_DIR/.paca"
	fi
	check_runner
	exit 0
fi

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' 0
if [ "$OS" = linux ]; then
	install_linux
else
	install_darwin
fi
