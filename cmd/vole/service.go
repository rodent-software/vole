package main

import (
	"fmt"
	"os"
)

// ---------- service ----------

// serviceGroup talks to the Windows service manager. The verbs exist on every
// platform so the generated reference does not depend on the machine that built
// the binary; only Windows implements them.
var serviceGroup = &group{
	Name:    "service",
	Summary: "install, remove, and control the Windows service",
	Flags: []flagSpec{
		configFlag(),
		{long: "account", arg: "<account>", desc: "the account the service runs as (default NT SERVICE\\Vole)"},
		{long: "log-file", arg: "<path>", desc: "where the service appends its log (default <data_dir>/logs/serve.log)"},
	},
	Subs: []subcommand{
		{
			Name:     "install",
			Synopsis: "service install [--config <path>] [--account <account>] [--log-file <path>]",
			Flags:    []string{"config", "account", "log-file"},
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
			},
		},
		{
			Name:     "uninstall",
			Synopsis: "service uninstall",
			Notes:    []string{"Stops the service if it is running and removes it. The data directory and the configuration file are left in place."},
		},
		{
			Name:     "start",
			Synopsis: "service start",
			Notes:    []string{"Starts the installed service and waits until it reports running."},
		},
		{
			Name:     "stop",
			Synopsis: "service stop",
			Notes:    []string{"Stops the service and waits until it reports stopped. A CI job that is draining is allowed to finish first."},
		},
		{
			Name:     "status",
			Synopsis: "service status",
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
	return serviceCommand(verb, f)
}
