package main

import (
	"fmt"

	"github.com/rodent-software/vole/forge"
)

// ---------- init ----------

func cmdInit(args []string) error {
	f, err := parseFlags(args, flagSpec{long: "dir", short: "d"})
	if err != nil {
		return err
	}
	dir := f.one("dir")
	if dir == "" {
		dir = "."
	}
	dir, err = forge.Init(dir)
	if err != nil {
		return err
	}
	fmt.Printf("initialised in %s\n\nNext:\n  vole admin user create <you>\n  vole admin user add-key <you> --key ~/.ssh/id_ed25519.pub\n  vole admin repo create demo --owner <you>\n  vole serve\n", dir)
	return nil
}
