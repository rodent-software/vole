#!/bin/sh
# Render a first-boot file for one machine, to paste into a provider's user-data
# field.
#
#   ./render.sh          > user-data.yaml          # the forge
#   ./render.sh runner   > runner-user-data.yaml   # a CI runner
#
# Values come from the environment. Anything unset falls back to the default
# below. The output goes into a cloud provider's "user data" field. See
# docs/deploy/cloud-init.md and docs/deploy/cloud-init.md#set-up-a-runner-with-cloud-init.
set -eu

here="$(cd "$(dirname "$0")" && pwd)"
what="${1:-vole}"

if ! command -v envsubst >/dev/null 2>&1; then
  echo "envsubst is missing; install gettext (Debian and Ubuntu: apt install gettext-base)" >&2
  exit 2
fi

# render <template> <placeholder names...>
#
# Only the named placeholders are substituted. A name outside the list is a typo,
# and envsubst would leave it in the output as literal text, so the list is the
# contract between this script and the template.
render() {
  template="$1"
  shift
  list=""
  for name in "$@"; do
    list="$list\${$name} "
  done
  rendered="$(envsubst "$list" <"$here/$template")"
  if printf '%s\n' "$rendered" | grep -q '\${'; then
    echo "unsubstituted placeholder in $template:" >&2
    printf '%s\n' "$rendered" | grep -n '\${' >&2
    exit 1
  fi
  printf '%s\n' "$rendered"
}

# ssh_port is the port the instance's SSH answers on. The default, 22, means the
# system sshd is the front door, and then nothing rendered here may name a port: a
# clone URL with :22 works but is not what the mode is for, and anything still
# pointing at :2222 points at a listener that does not exist. Set 2222 (or another
# port) to use Vole's own listener instead.
: "${SSH_PORT:=22}"
case "$SSH_PORT" in
"" | *[!0-9]*)
  echo "SSH_PORT must be a port number, got $SSH_PORT" >&2
  exit 2
  ;;
22)
  # The system sshd authenticates and Vole answers on a Unix socket, which is the
  # only way 22 can be Vole's without fighting sshd for it.
  ssh_listen="socket"
  ssh_public_host_key_file="/etc/ssh/ssh_host_ed25519_key.pub"
  ssh_front_door="true"
  ssh_url_port=""
  ssh_scan_args=""
  ;;
*)
  ssh_listen="tcp"
  ssh_public_host_key_file=""
  ssh_front_door="false"
  ssh_url_port=":$SSH_PORT"
  ssh_scan_args="-p $SSH_PORT"
  ;;
esac
export ssh_port="$SSH_PORT" ssh_listen ssh_public_host_key_file ssh_front_door ssh_url_port ssh_scan_args

case "$what" in
vole)
  : "${HOSTNAME:?set HOSTNAME to the DNS name the instance will answer on}"
  : "${ADMIN_ACCOUNT:?set ADMIN_ACCOUNT to the account name to create}"
  : "${ADMIN_SSH_KEY:?set ADMIN_SSH_KEY to the public key of that account}"
  : "${VOLE_PACKAGE_URL:?set VOLE_PACKAGE_URL to the .deb for this machine's architecture}"
  : "${ADMIN_EMAIL:=}"
  : "${INSTANCE_NAME:=Vole}"
  : "${TLS_MODE:=acme}"

  case "$TLS_MODE" in
  acme | proxy) ;;
  *)
    echo "TLS_MODE must be acme or proxy, got $TLS_MODE" >&2
    exit 2
    ;;
  esac

  export hostname="$HOSTNAME"
  export admin_account="$ADMIN_ACCOUNT"
  export admin_ssh_key="$ADMIN_SSH_KEY"
  export admin_email="$ADMIN_EMAIL"
  export instance_name="$INSTANCE_NAME"
  export tls_mode="$TLS_MODE"
  export vole_package_url="$VOLE_PACKAGE_URL"

  render vole.yaml hostname admin_account admin_ssh_key admin_email instance_name tls_mode vole_package_url ssh_port ssh_listen ssh_public_host_key_file ssh_front_door ssh_url_port
  ;;
runner)
  : "${FORGE_HOST:?set FORGE_HOST to the instance's DNS name}"
  : "${VOLE_PACKAGE_URL:?set VOLE_PACKAGE_URL to the .deb for this machine's architecture}"
  : "${RUNNER_HOSTNAME:=vole-runner}"
  : "${PACA_PACKAGE_URL:?set PACA_PACKAGE_URL to the Paca .deb for this machine's architecture}"
  : "${PACA_ASSETS_URL:?set PACA_ASSETS_URL to the prebuilt Paca Linux guest assets archive}"
  : "${RUNNER_NETWORK:=bridge}"
  : "${RUNNER_DIR:=/var/lib/vole-runner}"
  # Machine or pool labels a job's runs-on can ask for, space separated: "gpu".
  # A platform is not a label; name guests with RUNNER_GUEST_NAMES instead.
  : "${RUNNER_LABEL_NAMES:=}"
  # Platform/architecture pairs this runner advertises, space separated:
  # "linux/amd64". Empty derives them from what the host and Paca can boot.
  : "${RUNNER_GUEST_NAMES:=}"
  # How many jobs this machine runs at once. Each is a Paca VM, so the machine
  # has to carry this many times the VM limits.
  : "${RUNNER_JOBS:=1}"
  # What one job may take, and what the machine keeps for itself. The memory limit
  # is the one to size for: RUNNER_JOBS times RUNNER_MEMORY is the runner at full
  # stretch, and the unit's MemoryMax backstop is a percentage of the machine above
  # it. RUNNER_DISK_RESERVE is free space kept under RUNNER_DIR: a job that takes
  # the filesystem below it is stopped while it runs.
  : "${RUNNER_MEMORY:=4G}"
  : "${RUNNER_CPUS:=2}"
  : "${RUNNER_DISK_RESERVE:=2G}"

  labels=""
  for name in $RUNNER_LABEL_NAMES; do
    labels="$labels--label $name "
  done
  guests=""
  for name in $RUNNER_GUEST_NAMES; do
    guests="$guests--guest $name "
  done

  export runner_hostname="$RUNNER_HOSTNAME"
  export forge_host="$FORGE_HOST"
  export runner_network="$RUNNER_NETWORK"
  export runner_dir="$RUNNER_DIR"
  export runner_jobs="--jobs $RUNNER_JOBS"
  export runner_memory="$RUNNER_MEMORY"
  export runner_cpus="$RUNNER_CPUS"
  export runner_disk_reserve="$RUNNER_DISK_RESERVE"
  export runner_labels="$labels"
  export runner_guests="$guests"
  export vole_package_url="$VOLE_PACKAGE_URL"
  export paca_package_url="$PACA_PACKAGE_URL"
  export paca_assets_url="$PACA_ASSETS_URL"

  render runner.yaml runner_hostname forge_host runner_network runner_dir runner_jobs runner_labels runner_guests runner_memory runner_cpus runner_disk_reserve vole_package_url paca_package_url paca_assets_url ssh_port ssh_url_port ssh_scan_args
  ;;
*)
  echo "unknown template $what; use vole or runner" >&2
  exit 2
  ;;
esac
