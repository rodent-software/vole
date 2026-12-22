#!/bin/sh
# Runs after install and after every upgrade, as root. Debian and RPM run it as
# a maintainer script; Arch runs the same body from the post_install and
# post_upgrade functions in its .INSTALL file. It must not exit the shell, or
# pacman would end the transaction before its own work finishes.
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

# The front door's account.
#
# sshd authenticates a Vole key and runs the forced command as this account, which
# must not be able to read the instance's data: /var/lib/vole stays 0750 vole:vole,
# and this account is not in the vole group. Its shell is the wrapper that execs
# `vole ssh-shell`, because sshd runs a forced command through the login shell and
# an account name cannot be a command line.
#
# A machine may already have a `git` account for another forge. Taking it over
# would break that forge, and pointing its shell at Vole would make sshd hand it
# keys Vole answers for, so an existing account that is not ours is left exactly
# as it is. The operator then sets ssh_user to an account they create for Vole and
# changes the Match line in /usr/share/vole/sshd/vole.conf to name it.
SSH_ACCOUNT=git
SSH_SHELL=/usr/lib/vole/ssh-shell
if ! getent group "$SSH_ACCOUNT" >/dev/null 2>&1; then
	groupadd --system "$SSH_ACCOUNT"
fi
if ! getent passwd "$SSH_ACCOUNT" >/dev/null 2>&1; then
	useradd --system --gid "$SSH_ACCOUNT" --create-home \
		--home-dir "/home/$SSH_ACCOUNT" --shell "$SSH_SHELL" \
		--comment "Vole Git over SSH" "$SSH_ACCOUNT"
fi
# Present at install time rather than at the next boot: the package manager
# triggers tmpfiles on Debian, but a container or a chroot may not, and the unit's
# ReadWritePaths=/run/vole refuses to start when the directory is missing. The
# setgid bit is what gives the socket the group both sides share.
install -d -o vole -g "$SSH_ACCOUNT" -m 2770 /run/vole

if [ "$(getent passwd "$SSH_ACCOUNT" | cut -d: -f7)" = "$SSH_SHELL" ]; then
	# The service account is a member so the two sides stay in step if either the
	# account or the directory is changed later.
	if ! id -nG vole | tr ' ' '\n' | grep -qx "$SSH_ACCOUNT"; then
		usermod -aG "$SSH_ACCOUNT" vole
	fi
else
	echo "vole: an existing $SSH_ACCOUNT account was left alone; the sshd front door needs" >&2
	echo "vole: an account whose shell is $SSH_SHELL. Create one, set ssh_user to it, and" >&2
	echo "vole: change the Match line in /usr/share/vole/sshd/vole.conf to name it." >&2
fi

# Init is idempotent: it leaves an existing config, repository tree, and database
# alone. Running it as the service account keeps the data it creates writable by
# the service, and a failed upgrade never leaves root-owned state behind.
su -s /bin/sh vole -c 'umask 0027; /usr/bin/vole admin init --config /etc/vole/vole.toml' </dev/null

# The package ships a new unit (vole-ssh-setup.service) that vole.service pulls
# in before it starts. Reload systemd so an enabled forge sees it on the next
# start without waiting for a reboot. Unit files are the only thing this touches;
# no service is started or enabled here.
if command -v systemctl >/dev/null 2>&1; then
	systemctl daemon-reload >/dev/null 2>&1 || true
fi
