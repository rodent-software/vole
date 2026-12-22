// Package sshdconfig renders the sshd drop-in that puts the system sshd in front
// of Vole.
//
// It exists so one function decides what the files say. Two are shipped:
// packaging/sshd/vole-linux.conf, installed as /usr/share/vole/sshd/vole.conf,
// and packaging/sshd/vole-darwin.conf for macOS. A test compares each with
// Render(LinuxDefaults()) and Render(DarwinDefaults()), so the Match block, the
// account sshd runs, the binary path, and the config path cannot drift from what
// `vole ssh-authorized-keys` is given. The platform changes the commands in the
// header, the paths, and the accounts; the Match block is the same on both.
package sshdconfig

import (
	"fmt"
	"strings"
)

// Options are the things the drop-in names.
type Options struct {
	// Platform selects the commands and defaults in the header: "linux" or
	// "darwin". It is the platform sshd runs on, not the one that rendered the
	// file.
	Platform string
	// Destination is where the operator will put this file; the header's Include
	// line names it.
	Destination string
	// User is the operating-system account sshd runs the forced command as, and
	// the account in generated clone URLs (ssh_user).
	User string
	// ServiceUser is the account sshd runs AuthorizedKeysCommand as. It reads the
	// roster and mints a session token, so it is the account Vole itself runs as.
	ServiceUser string
	// Shell is the login shell of User: the wrapper that recognises the one
	// command sshd is allowed to run.
	Shell string
	// Socket is the front door's Unix socket, printed as ssh_socket.
	Socket string
	// Vole is the absolute path to the binary sshd runs. It is the same binary
	// whose ssh-exec becomes the forced command, so the two cannot disagree.
	Vole string
	// Config is the absolute path to vole.toml, handed to ssh-authorized-keys.
	Config string
}

// LinuxDefaults is what packaging/sshd/vole-linux.conf is rendered from: the
// account and paths the Linux package installs. An operator who changes ssh_user
// changes the Match line in their copy of the file, and the header says so.
func LinuxDefaults() Options {
	return defaultsFor("linux")
}

// DarwinDefaults is what packaging/sshd/vole-darwin.conf is rendered from: a
// /usr/local install, which is where a system install puts its files. Apple
// Silicon Homebrew uses /opt/homebrew instead; the header tells the reader to
// substitute the prefix it prints.
func DarwinDefaults() Options {
	return defaultsFor("darwin")
}

// defaultsFor is the fallback for every field an Options leaves empty. The two
// platforms differ in where a package puts its files and in which service
// manager owns sshd and Vole.
func defaultsFor(platform string) Options {
	if platform == "darwin" {
		return Options{
			Platform:    "darwin",
			Destination: "/etc/ssh/vole.conf",
			User:        "git",
			ServiceUser: "vole",
			Shell:       "/usr/local/lib/vole/ssh-shell",
			Socket:      "/usr/local/var/vole/ssh.sock",
			Vole:        "/usr/local/bin/vole",
			Config:      "/usr/local/etc/vole/vole.toml",
		}
	}
	return Options{
		Platform:    "linux",
		Destination: "/usr/share/vole/sshd/vole.conf",
		User:        "git",
		ServiceUser: "vole",
		Shell:       "/usr/lib/vole/ssh-shell",
		Socket:      "/run/vole/ssh.sock",
		Vole:        "/usr/bin/vole",
		Config:      "/etc/vole/vole.toml",
	}
}

// filled replaces every empty field with the default for its platform.
func (o Options) filled() Options {
	d := defaultsFor(o.Platform)
	if o.Platform == "" {
		o.Platform = d.Platform
	}
	if o.Destination == "" {
		o.Destination = d.Destination
	}
	if o.User == "" {
		o.User = d.User
	}
	if o.ServiceUser == "" {
		o.ServiceUser = d.ServiceUser
	}
	if o.Shell == "" {
		o.Shell = d.Shell
	}
	if o.Socket == "" {
		o.Socket = d.Socket
	}
	if o.Vole == "" {
		o.Vole = d.Vole
	}
	if o.Config == "" {
		o.Config = d.Config
	}
	return o
}

// Render is the whole drop-in, comments included.
func Render(o Options) string {
	o = o.filled()
	var b strings.Builder
	fmt.Fprintf(&b, `# The system sshd as Vole's front door.
#
# This file is rendered by 'vole ssh-config', or installed by 'vole ssh-setup'
# for the packaged ssh_listen = "auto" mode. To enable the front door by hand:
#
#   1. Append this line at the END of /etc/ssh/sshd_config. It must be last: a
#      Match block applies to everything after it, so an Include placed above
#      other settings would silently scope them to the matched user.
#
#        Include %s
#
`, o.Destination)
	if o.Platform == "darwin" {
		fmt.Fprint(&b, `#   2. sudo sshd -t && sudo launchctl kickstart -k system/com.openssh.sshd
#
#      Remote Login must be on: sudo systemsetup -setremotelogin on
#
`)
	} else {
		fmt.Fprint(&b, `#   2. sshd -t && systemctl reload ssh      # the unit is sshd on RHEL
#
`)
	}
	fmt.Fprintf(&b, `#   3. In %s set:
#
#        ssh_listen = "socket"
#        ssh_addr = "0.0.0.0:22"
#        ssh_socket = %q
#        ssh_public_host_key_file = "/etc/ssh/ssh_host_ed25519_key.pub"
#
#      ssh_addr is what generated clone URLs carry: port 22 is omitted, so the
#      URL is ssh://git@host/repo.git.
#
`, o.Config, o.Socket)
	if o.Platform == "darwin" {
		fmt.Fprint(&b, `#   4. Restart vole serve the way it was started: brew services restart vole,
#      or the launchd job or shell that runs it.
#
`)
	} else {
		fmt.Fprint(&b, `#   4. systemctl restart vole
#
`)
	}
	fmt.Fprintf(&b, `# If this instance uses a different ssh_user, change the Match line below to
# name it, and `)
	if o.Platform == "darwin" {
		fmt.Fprintf(&b, `give that account this file as its shell:
#
#        sudo sysadminctl -addUser %s -shell %s ...
#
`, o.User, o.Shell)
	} else {
		fmt.Fprintf(&b, `create that account with this file as its shell:
#
#        useradd --system --shell %s ...
#
`, o.Shell)
	}
	if o.Platform == "darwin" {
		if strings.HasPrefix(o.Vole, "/usr/local/") {
			fmt.Fprint(&b, `# The command below runs /usr/local/bin/vole with
# /usr/local/etc/vole/vole.toml, the paths of a system install. A Homebrew
# install uses the prefix "brew --prefix" prints (/opt/homebrew on Apple
# Silicon): change both paths to match, or sshd will run a binary that is not
# there.
#
`)
		}
		fmt.Fprintf(&b, `# AuthorizedKeysCommandUser below names %s: the account that runs
# vole serve. Give the launchd job that name, or change this line to the account
# it uses, because sshd runs the roster lookup as it.
#
`, o.ServiceUser)
	} else {
		fmt.Fprint(&b, `# AuthorizedKeysCommandUser is the service account.
#
`)
	}
	fmt.Fprintf(&b, `# That account reads the roster and mints a session token. The forced command
# runs as %s, which has no access to the instance's data directory.
# AuthorizedKeysFile none means sshd never reads an authorized_keys file on this
# machine: the only keys it accepts are the ones Vole answers for.

Match User %s
    AuthorizedKeysFile none
    AuthorizedKeysCommand %s ssh-authorized-keys --config %s --fingerprint %%f --type %%t --key %%k --connection %%C
    AuthorizedKeysCommandUser %s
    PasswordAuthentication no
    KbdInteractiveAuthentication no
    DisableForwarding yes
    PermitTTY no
    PermitUserRC no
`, o.User, o.User, o.Vole, o.Config, o.ServiceUser)
	return b.String()
}
