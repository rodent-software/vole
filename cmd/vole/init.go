package main

import (
	"fmt"
	"os"
	"path/filepath"

	"rodent.software/vole/forge"
	"rodent.software/vole/forge/config"
)

// ---------- init ----------

var initGroup = &group{
	Name:    "init",
	Parent:  "admin",
	Summary: "create an instance: a config file and a directory of state",
	Flags: []flagSpec{
		{long: "dir", short: "d", arg: "<path>", desc: "create the instance here: <path>/vole.toml and the data beside it"},
		{long: "config", arg: "<path>", desc: "prepare the instance an existing config names"},
	},
	Subs: []subcommand{{
		Synopsis: "admin init [--dir <path> | --config <path>]",
		Flags:    []string{"dir", "config"},
		Notes: []string{
			"`--dir` creates an instance in <path>: the config at <path>/vole.toml, the\n" +
				"data beside it. `--config` prepares the instance an existing config names,\n" +
				"which is how a package ships /etc/vole/vole.toml and lets init create the\n" +
				"database and repository tree it points at. Give one or the other, not both.\n" +
				"It is local-only: it is not available over --remote.",
		},
	}},
	See: []seeAlso{{"Quickstart", "quickstart.md"}, {"Packages", "packaging.md"}},
}

func cmdInit(args []string) error {
	f, err := parseFlags(args, initGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(initGroup))
		return nil
	}
	if len(f.rest) > 0 {
		return usagef("unexpected argument %q", f.rest[0])
	}
	dir, cfgPath := f.one("dir"), f.one("config")
	if dir != "" && cfgPath != "" {
		return usagef("--dir and --config are different ways to name the instance; give one")
	}
	if cfgPath == "" {
		if dir == "" {
			dir = "."
		}
		cfgPath = filepath.Join(dir, "vole.toml")
	}
	cfgPath, err = forge.InitAt(cfgPath)
	if err != nil {
		return err
	}
	admin, serve := "vole admin", "vole serve"
	if !samePath(config.DefaultPath(), cfgPath) {
		admin += " --config " + cfgPath
		serve += " --config " + cfgPath
	}
	fmt.Printf("initialised in %s\n\nNext:\n  %s account create <you> --key ~/.ssh/id_ed25519.pub\n  %s repo create demo\n  %s acl set-role demo <you> admin\n  %s\n", filepath.Dir(cfgPath), admin, admin, admin, serve)
	return nil
}

// samePath reports whether two config paths name the same file, so init can
// print the plain commands when later invocations will discover the instance
// without --config.
func samePath(a, b string) bool {
	return resolvePath(a) == resolvePath(b)
}

// resolvePath is the identity of a config path: absolute, with the symlinks in
// its directory resolved. Resolving the directory rather than the file is what
// makes this work for a path that does not exist yet, and it is what makes macOS
// agree with itself: /var is a symlink to /private/var, so an instance named
// through one spelling and later through the other is one instance.
func resolvePath(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	dir, name := filepath.Dir(abs), filepath.Base(abs)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	return filepath.Join(dir, name)
}
