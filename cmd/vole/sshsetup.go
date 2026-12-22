package main

// `vole ssh-setup` is the root boot helper behind ssh_listen = "auto". It is
// deliberately a subcommand of the server binary rather than a shell script:
// the paths and the drop-in come from the same Go values the server uses.

import (
	"fmt"
	"os"

	"rodent.software/vole/forge/config"
	"rodent.software/vole/internal/sshsetup"
)

var sshSetupGroup = &group{
	Name:    "ssh-setup",
	Summary: "resolve ssh_listen = \"auto\" for this boot: sshd on 22, else Vole on 22 or 2222",
	Flags: []flagSpec{
		configFlag(),
	},
	Subs: []subcommand{{
		Synopsis: "ssh-setup [--config <path>]",
		Flags:    []string{"config"},
		Notes: []string{
			"Run as root before vole.service (the packaged systemd unit does this at\n" +
				"boot). When ssh_listen is \"auto\", it puts the system sshd in front of\n" +
				"Vole on port 22 if sshd is available, otherwise lets Vole bind port 22\n" +
				"directly if it is free, and falls back to 2222. It writes the decision\n" +
				"to the runtime file beside ssh_socket; your vole.toml is not rewritten.",
			"An explicit ssh_listen or ssh_addr is left alone. On Linux the front door\n" +
				"edits OpenSSH's configuration and reloads it with systemd. On Windows this\n" +
				"command is not used: vole serve resolves auto at startup by binding port 22\n" +
				"when it is free and otherwise falling back to 2222, without changing OpenSSH.",
		},
	}},
	See: []seeAlso{{"Configuration", "configuration.md"}, {"Deploy on Linux", "deploy/linux.md"}},
}

func cmdSSHSetup(args []string) error {
	f, err := parseFlags(args, sshSetupGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(sshSetupGroup))
		return nil
	}
	if err := f.checkAllowed("vole ssh-setup"); err != nil {
		return err
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}
	result, err := sshsetup.Run(sshsetup.Options{ConfigPath: config.ResolvePath(f.cfgPath)})
	if err != nil {
		return err
	}
	fmt.Printf("ssh: %s\n", result.Detail)
	return nil
}
