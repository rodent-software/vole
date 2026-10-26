package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/forge/config"
)

// ---------- init ----------

const initUsage = `usage: vole admin init [--dir <path> | --config <path>]

--dir creates an instance in <path>: the config at <path>/vole.toml, the data
beside it. --config prepares the instance an existing config names, which is how
a package ships /etc/vole/vole.toml and lets init create the database and
repository tree it points at. Give one or the other, not both.`

func cmdInit(args []string) error {
	f, err := parseFlags(args, flagSpec{long: "dir", short: "d"}, flagSpec{long: "config"})
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, initUsage)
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
	fmt.Printf("initialised in %s\n\nNext:\n  %s account create <you> --key ~/.ssh/id_ed25519.pub\n  %s repo create demo --owner <you>\n  %s\n", filepath.Dir(cfgPath), admin, admin, serve)
	return nil
}

// samePath reports whether two config paths name the same file, so init can
// print the plain commands when later invocations will discover the instance
// without --config.
func samePath(a, b string) bool {
	aa, err := filepath.Abs(a)
	if err != nil {
		return false
	}
	bb, err := filepath.Abs(b)
	if err != nil {
		return false
	}
	return filepath.Clean(aa) == filepath.Clean(bb)
}
