package main

import (
	"fmt"
	"os"

	"github.com/rodent-software/vole/forge"
)

// ---------- index ----------

const indexUsage = `usage: vole admin index rebuild`

func cmdIndex(args []string) error {
	f, err := parseFlags(args, configFlag())
	if err != nil {
		return err
	}
	if f.help {
		fmt.Fprintln(os.Stdout, indexUsage)
		return nil
	}
	if len(f.rest) != 1 || f.rest[0] != "rebuild" {
		fmt.Fprintln(os.Stderr, indexUsage)
		return usageErr{msg: "usage: vole admin index rebuild"}
	}
	st, err := forge.OpenPath(f.cfgPath)
	if err != nil {
		return err
	}
	defer st.Close()
	repos, imported, err := st.RebuildIndex()
	if err != nil {
		return err
	}
	fmt.Printf("index rebuilt: %d repo(s)\n", repos)
	// Run records written before CI history moved into the database are still on
	// the metadata branch. Import them; records written since are already in
	// runs.db and are never deleted by a rebuild.
	fmt.Printf("legacy run records imported: %d (current records are already in runs.db)\n", imported)
	return nil
}
