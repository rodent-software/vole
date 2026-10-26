#!/bin/sh
# Runs after install and after every upgrade, as root, for both .deb and .rpm.
#
# It creates the service account and prepares the instance the shipped config
# names. It does not create an administrator or start the service: on Debian the
# package manager starts enabled units itself, and on RHEL the unit is not enabled
# until an operator does it. Either way, who may administer the instance is the
# operator's decision, not the package's.
set -e

if ! getent group vole >/dev/null 2>&1; then
	groupadd --system vole
fi
if ! getent passwd vole >/dev/null 2>&1; then
	useradd --system --gid vole --home-dir /var/lib/vole --no-create-home \
		--shell /usr/sbin/nologin --comment "Vole software forge" vole
fi

install -d -o vole -g vole -m 0750 /var/lib/vole

# Init is idempotent: it leaves an existing config, repository tree, and database
# alone. Running it as the service account keeps the data it creates writable by
# the service, and a failed upgrade never leaves root-owned state behind.
su -s /bin/sh vole -c 'umask 0027; /usr/bin/vole admin init --config /etc/vole/vole.toml' </dev/null

exit 0
