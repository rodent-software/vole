package main

// `vole ssh-config` renders the sshd drop-in that puts the system sshd in front
// of Vole. It exists because the drop-in names the running binary, the real
// config, and the configured ssh_user, and those cannot be guessed on the
// machine that is about to run it: an operator who installed Vole under a
// non-default prefix renders the file with that prefix and reads it before
// installing it.

import (
	"fmt"
	"os"
	"runtime"

	"rodent.software/vole/internal/sshdconfig"
)

var sshConfigGroup = &group{
	Name:    "ssh-config",
	Summary: "render the sshd drop-in that puts system sshd in front of Vole",
	Flags: []flagSpec{
		{long: "platform", arg: "<os>", desc: "the platform the drop-in's commands are written for: linux or darwin (default this machine's OS)"},
		{long: "destination", arg: "<path>", desc: "the path the drop-in will be installed at, named in the header's Include line"},
		{long: "user", arg: "<account>", desc: "the account sshd runs the forced command as; also the Match User"},
		{long: "service-user", arg: "<account>", desc: "the account vole serve runs as, which sshd runs AuthorizedKeysCommand as"},
		{long: "shell", arg: "<path>", desc: "the login shell of the user, the wrapper that runs the forced command"},
		{long: "socket", arg: "<path>", desc: "the front door's Unix socket, printed as ssh_socket"},
		{long: "vole", arg: "<path>", desc: "the absolute path to the binary sshd runs"},
		configFlag(),
	},
	Subs: []subcommand{{
		Synopsis: "ssh-config [--platform linux|darwin] [--user <account>] [--socket <path>]",
		Flags:    []string{"platform", "destination", "user", "service-user", "shell", "socket", "vole", "config"},
		Notes: []string{
			"Renders the drop-in against the platform's defaults, then applies each\n" +
				"explicit flag over the default it names. It prints the file and changes\n" +
				"nothing: installing it is the operator's job, and the header says so.",
			"The platform changes the commands and paths, not the Match block. The same\n" +
				"Match block disables everything but the forced command on both.",
		},
	}},
}

func cmdSSHConfig(args []string) error {
	f, err := parseFlags(args, sshConfigGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(sshConfigGroup))
		return nil
	}
	if err := f.checkAllowed("vole ssh-config"); err != nil {
		return err
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}

	platform := f.one("platform")
	if platform == "" {
		platform = runtime.GOOS
	}
	if platform != "linux" && platform != "darwin" {
		return usagef("--platform %q is not linux or darwin", platform)
	}

	o := sshdconfig.Options{Platform: platform}
	if v := f.one("destination"); v != "" {
		o.Destination = v
	}
	if v := f.one("user"); v != "" {
		o.User = v
	}
	if v := f.one("service-user"); v != "" {
		o.ServiceUser = v
	}
	if v := f.one("shell"); v != "" {
		o.Shell = v
	}
	if v := f.one("socket"); v != "" {
		o.Socket = v
	}
	if v := f.one("vole"); v != "" {
		o.Vole = v
	}
	if v := f.one("config"); v != "" {
		o.Config = v
	}

	fmt.Print(sshdconfig.Render(o))
	return nil
}
