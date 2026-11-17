// Package sshdconfig renders the sshd drop-in that puts the system sshd in front
// of Vole.
//
// It exists so one function decides what the file says. The package ships the
// result of Render(PackageDefaults()) as /usr/share/vole/sshd/vole.conf, and a
// test compares the shipped file with this function's output, so the Match block,
// the account sshd runs, the binary path, and the config path cannot drift from
// what `vole ssh-authorized-keys` is given.
package sshdconfig

import (
	"fmt"
	"strings"
)

// Options are the three things the drop-in names.
type Options struct {
	// User is the operating-system account sshd runs the forced command as, and
	// the account in generated clone URLs (ssh_user).
	User string
	// Vole is the absolute path to the binary sshd runs. It is the same binary
	// whose ssh-exec becomes the forced command, so the two cannot disagree.
	Vole string
	// Config is the absolute path to vole.toml, handed to ssh-authorized-keys.
	Config string
}

// PackageDefaults is what the shipped file is rendered from: the account and
// paths the package installs. An operator who changes ssh_user changes the Match
// line in their copy of the file, and the header says so.
func PackageDefaults() Options {
	return Options{
		User:   "git",
		Vole:   "/usr/bin/vole",
		Config: "/etc/vole/vole.toml",
	}
}

// Render is the whole drop-in, comments included.
func Render(o Options) string {
	var b strings.Builder
	fmt.Fprintf(&b, `# The system sshd as Vole's front door.
#
# The package ships this file and does not install it, and it never edits
# /etc/ssh. To enable the front door:
#
#   1. Append this line at the END of /etc/ssh/sshd_config. It must be last: a
#      Match block applies to everything after it, so an Include placed above
#      other settings would silently scope them to the matched user.
#
#        Include /usr/share/vole/sshd/vole.conf
#
#   2. sshd -t && systemctl reload ssh      # the unit is sshd on RHEL
#
#   3. In /etc/vole/vole.toml set:
#
#        ssh_listen = "socket"
#        ssh_addr = "0.0.0.0:22"
#        ssh_public_host_key_file = "/etc/ssh/ssh_host_ed25519_key.pub"
#
#      ssh_addr is what generated clone URLs carry: port 22 is omitted, so the
#      URL is ssh://git@host/repo.git.
#
#   4. systemctl restart vole
#
# If this instance uses a different ssh_user, change the Match line below to
# name it, and create that account with this file as its shell:
#
#        useradd --system --shell /usr/lib/vole/ssh-shell ...
#
# AuthorizedKeysCommandUser is the service account: it reads the roster and mints
# a session token. The forced command runs as %s, which has no access to
# /var/lib/vole. AuthorizedKeysFile none means sshd never reads an
# authorized_keys file on this machine: the only keys it accepts are the ones
# Vole answers for.

Match User %s
    AuthorizedKeysFile none
    AuthorizedKeysCommand %s ssh-authorized-keys --config %s --fingerprint %%f --type %%t --key %%k --connection %%C
    AuthorizedKeysCommandUser vole
    PasswordAuthentication no
    KbdInteractiveAuthentication no
    DisableForwarding yes
    PermitTTY no
    PermitUserRC no
`, o.User, o.User, o.Vole, o.Config)
	return b.String()
}
