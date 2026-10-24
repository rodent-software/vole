package main

import (
	"fmt"
	"os"

	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/metadata"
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
	repos, recorded, err := st.RebuildIndex()
	if err != nil {
		return err
	}
	fmt.Printf("index rebuilt: %d repo(s)\n", repos)
	// The finished half of the run queue is derived too: the records on the
	// metadata branch are the copy a clone carries, so a fresh box rebuilds the
	// run history from git rather than asking for a backup of runs.db.
	fmt.Printf("runs rebuilt: %d run(s) from records on %s\n", recorded, metadata.Ref)
	return nil
}
