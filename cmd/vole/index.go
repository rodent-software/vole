package main

import (
	"fmt"
	"os"

	"rodent.software/vole/forge"
)

// ---------- index ----------

var indexGroup = &group{
	Name:    "index",
	Parent:  "admin",
	Summary: "rebuild the search index from the repositories",
	Flags:   []flagSpec{configFlag()},
	Subs: []subcommand{{
		Synopsis: "admin index rebuild",
		Flags:    []string{"config"},
		Notes:    []string{"Rebuilds the index every search and listing reads. It is derived, so this\nrepairs it rather than losing anything. Local-only: it is not available over\n--remote."},
	}},
}

func cmdIndex(args []string) error {
	f, err := parseFlags(args, indexGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprint(os.Stdout, renderHelpText(indexGroup))
		return nil
	}
	if len(f.rest) != 1 || f.rest[0] != "rebuild" {
		fmt.Fprint(os.Stderr, renderHelpText(indexGroup))
		return usageErr{msg: "usage: vole admin index rebuild"}
	}
	st, err := forge.OpenPath(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()
	repos, err := st.RebuildIndex()
	if err != nil {
		return err
	}
	fmt.Printf("index rebuilt: %d repo(s)\n", repos)
	return nil
}
