#!/bin/sh
# Render deploy/cloud-init/vole.yaml for one instance, for the terminals that do
# not use Terraform.
#
# Usage:
#
#   HOSTNAME=forge.example.com \
#   ADMIN_ACCOUNT=you \
#   ADMIN_EMAIL=you@example.com \
#   ADMIN_SSH_KEY="$(cat ~/.ssh/id_ed25519.pub)" \
#   VOLE_PACKAGE_URL=https://example.com/r/vole/releases/v0.2.0/artifacts/vole_0.2.0-1_amd64.deb \
#     ./render.sh > user-data.yaml
#
# Unset values fall back to the defaults below. INSTANCE_NAME defaults to "Vole"
# and TLS_MODE to "acme"; set TLS_MODE=proxy to leave TLS to a proxy you run.
#
# The output is what a cloud provider's "user data" field wants. See
# docs/deploy/vps.md for providers that accept it through their web console.
set -eu

here="$(cd "$(dirname "$0")" && pwd)"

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

if ! command -v envsubst >/dev/null 2>&1; then
  echo "envsubst is missing; install gettext (Debian and Ubuntu: apt install gettext-base)" >&2
  exit 2
fi

# Only the placeholders are substituted. A name outside this list is a typo, and
# envsubst would silently leave it in the output as literal text, so the list is
# the contract between this script and the template.
export hostname="$HOSTNAME"
export admin_account="$ADMIN_ACCOUNT"
export admin_ssh_key="$ADMIN_SSH_KEY"
export admin_email="$ADMIN_EMAIL"
export instance_name="$INSTANCE_NAME"
export tls_mode="$TLS_MODE"
export vole_package_url="$VOLE_PACKAGE_URL"

placeholder_list='${hostname} ${admin_account} ${admin_ssh_key} ${admin_email} ${instance_name} ${tls_mode} ${vole_package_url}'

rendered="$(envsubst "$placeholder_list" <"$here/vole.yaml")"

# A placeholder means the caller's value did not arrive, and the instance would
# boot with the literal text in its configuration.
if printf '%s\n' "$rendered" | grep -q '\${'; then
  echo "unsubstituted placeholder in the rendered file:" >&2
  printf '%s\n' "$rendered" | grep -n '\${' >&2
  exit 1
fi

printf '%s\n' "$rendered"
