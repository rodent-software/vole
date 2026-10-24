package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/forge/config"
)

// ---------- init ----------

const initUsage = `usage: vole admin init [--dir <path>]`

func cmdInit(args []string) error {
	f, err := parseFlags(args, flagSpec{long: "dir", short: "d"})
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
	dir := f.one("dir")
	if dir == "" {
		dir = "."
	}
	dir, err = forge.Init(dir)
	if err != nil {
		return err
	}
	admin, serve := "vole admin", "vole serve"
	cfgPath := filepath.Join(dir, "vole.toml")
	if !samePath(config.DefaultPath(), cfgPath) {
		admin += " --config " + cfgPath
		serve += " --config " + cfgPath
	}
	fmt.Printf("initialised in %s\n\nNext:\n  %s user create <you> --key ~/.ssh/id_ed25519.pub\n  %s repo create demo --owner <you>\n  %s\n", dir, admin, admin, serve)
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
