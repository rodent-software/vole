package main

import (
	"errors"
	"fmt"

	"github.com/rodent-software/vole/forge"
	"github.com/rodent-software/vole/metadata"
)

// ---------- index ----------

func cmdIndex(args []string) error {
	if len(args) == 0 || args[0] != "rebuild" {
		return errors.New("usage: vole admin index rebuild")
	}
	f, err := parseFlags(args[1:], configFlag())
	if err != nil {
		return err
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
