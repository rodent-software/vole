package main

import (
	"fmt"
	"os"
	"strings"
)

// ---------- service ----------

// serviceRunnerFlags returns the runner options accepted by `service install
// --role runner`, sharing the runnerGroup definitions so the two commands cannot
// drift. log-file is already in the service table with the same name.
func serviceRunnerFlags() []flagSpec {
	out := make([]flagSpec, 0, len(runnerGroup.Flags))
	for _, s := range runnerGroup.Flags {
		if s.long == "log-file" {
			continue
		}
		out = append(out, s)
	}
	return out
}

func serviceInstallFlagNames() []string {
	names := []string{"config", "role", "account", "password-stdin", "log-file"}
	for _, s := range serviceRunnerFlags() {
		names = append(names, s.long)
	}
	return names
}

// serviceRole reads the --role option shared by every service subcommand. An
// absent role keeps the original behaviour and names the forge server service.
func serviceRole(f *flags) (string, error) {
	switch role := strings.TrimSpace(f.one("role")); role {
	case "", "serve":
		return "serve", nil
	case "runner":
		return "runner", nil
	default:
		return "", usagef("--role %q is not serve or runner", role)
	}
}

// serviceGroup talks to the Windows service manager. The verbs exist on every
// platform so the generated reference does not depend on the machine that built
// the binary; only Windows implements them.
var serviceGroup = &group{
	Name:    "service",
	Summary: "install, remove, and control the Windows service",
	Flags: append([]flagSpec{
		configFlag(),
		{long: "role", arg: "<serve|runner>", desc: "which service to manage: serve (default) or runner"},
		{long: "account", arg: "<account>", desc: "the account the service runs as (default NT SERVICE\\Vole; runner requires --account)"},
		{long: "password-stdin", boolean: true, desc: "read the service account password from standard input"},
		{long: "log-file", arg: "<path>", desc: "where the service appends its log (default: under its data or runner directory)"},
	}, serviceRunnerFlags()...),
	Subs: []subcommand{
		{
			Name:     "install",
			Synopsis: "service install [--role serve|runner] [--account <account>] [--password-stdin] [--log-file <path>] [--config <path>] [vole runner options]",
			Flags:    serviceInstallFlagNames(),
			Notes: []string{
				"Registers `Vole` with the Windows service manager to run this binary as\n" +
					"`serve --config <path> --log-file <path>`, and prepares what the service\n" +
					"account needs: the data directory, the log directory, and read access to the\n" +
					"configuration file. The service starts automatically, after a short delay,\n" +
					"and is restarted if it fails. It needs an elevated prompt.\n" +
					"`--config` defaults to %ProgramData%\\Vole\\vole.toml, which is written with a\n" +
					"documented default when it does not exist; the configuration is not part of\n" +
					"any package, so uninstalling leaves it and the data it names. The instance's\n" +
					"database and instance repository are created when they are missing, as the\n" +
					"Linux package's post-install step does; no account is created.\n" +
					"`data_dir` must be an absolute path: a service starts in %SystemRoot%\\System32,\n" +
					"not in the directory it was installed from.",
				"`--role runner` registers a separate `VoleRunner` service that runs `vole runner`\n" +
					"with the same options as the runner command (for example --remote, --dir,\n" +
					"--known-hosts and --guest). --remote, --account, and either --known-hosts or\n" +
					"--insecure-host-key are required. --dir defaults to %ProgramData%\\Vole\\runner\n" +
					"and --log-file to <dir>\\runner.log. A user account needs --password-stdin;\n" +
					"NT AUTHORITY\\SYSTEM and virtual accounts need no password. The runner account\n" +
					"must be able to manage Hyper-V VMs, read and write Paca's home directory, and\n" +
					"read the runner's SSH key. --once is refused for a service because a process\n" +
					"that exits after one job would restart in a loop.",
			},
		},
		{
			Name:     "uninstall",
			Synopsis: "service uninstall [--role serve|runner]",
			Flags:    []string{"role"},
			Notes:    []string{"Stops the service if it is running and removes it. The data directory and the configuration file are left in place."},
		},
		{
			Name:     "start",
			Synopsis: "service start [--role serve|runner]",
			Flags:    []string{"role"},
			Notes:    []string{"Starts the installed service and waits until it reports running."},
		},
		{
			Name:     "stop",
			Synopsis: "service stop [--role serve|runner]",
			Flags:    []string{"role"},
			Notes:    []string{"Stops the service and waits until it reports stopped. A CI job that is draining is allowed to finish first."},
		},
		{
			Name:     "status",
			Synopsis: "service status [--role serve|runner]",
			Flags:    []string{"role"},
			Notes:    []string{"Prints the state the service manager reports, and the command line it runs."},
		},
	},
	See: []seeAlso{{"Deploy on Windows", "deploy/windows.md"}, {"Install on Windows", "install.md#install-on-windows"}},
}

func cmdService(args []string) error {
	f, err := parseFlags(args, serviceGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(serviceGroup))
		return nil
	}
	if len(f.rest) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(serviceGroup))
		return usageErr{msg: "no service command given"}
	}
	verb, rest := f.rest[0], f.rest[1:]
	if verb == "-h" || verb == "--help" || verb == "help" {
		fmt.Fprint(os.Stdout, renderHelpText(serviceGroup))
		return nil
	}
	if !hasSubcommand("service", verb) {
		fmt.Fprint(os.Stderr, renderHelpText(serviceGroup))
		return usagef("unknown service command %q", verb)
	}
	if len(rest) > 0 {
		return usagef("unexpected argument %q", rest[0])
	}
	if err := f.checkAllowed("vole service " + verb); err != nil {
		return err
	}
	if _, err := serviceRole(f); err != nil {
		return err
	}
	return serviceCommand(verb, f)
}
