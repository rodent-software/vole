package main

// vole admin db: the databases the instance owns, in one place.
//
// Before this command the list lived in whichever file needed it: the config
// accessors, the server's startup path, the hook plumbing, and this documentation.
// A missed -wal file is silent, so the list is read from config.Databases and
// nothing here names a database itself.

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"text/tabwriter"

	"rodent.software/vole/forge/config"
	"rodent.software/vole/internal/secure"
)

var dbGroup = &group{
	Name:    "db",
	Parent:  "admin",
	Summary: "list, check and back up the instance's databases",
	Flags:   []flagSpec{configFlag()},
	Subs: []subcommand{
		{Name: "list", Synopsis: "admin db list", Flags: []string{"config"},
			Notes: []string{"Prints every SQLite file in the data directory and what it is for. It reads\n" +
				"the configuration only: no database has to exist, and nothing is opened."}},
		{Name: "check", Synopsis: "admin db check", Flags: []string{"config"},
			Notes: []string{"Runs SQLite's quick integrity check on each existing database and reports the\n" +
				"first problem. The sealed store is checked without its key: the file is an\n" +
				"ordinary database whose values are ciphertext."}},
		{Name: "backup", Synopsis: "admin db backup <dir>", Flags: []string{"config"},
			Notes: []string{"Writes a consistent copy of every authoritative database into <dir> with\n" +
				"VACUUM INTO, which takes a read transaction and cannot lose the rows still\n" +
				"sitting in a -wal file. The derived index is skipped: it is rebuilt from the\n" +
				"repositories with `vole admin index rebuild`.",
				"The copies are created at 0600. `secrets.db` is included and is still\n" +
					"ciphertext: copy the key from `secrets_key` separately, because a backup that\n" +
					"holds both is a backup of plaintext.",
				"Local-only: it is not available over --remote."}},
	},
	See: []seeAlso{{"Operations § Back up an instance", "operations.md#back-up-an-instance"}},
}

func cmdDB(args []string) error {
	f, err := parseFlags(args, dbGroup.Flags...)
	if err != nil {
		return err
	}
	if f.help || (len(f.rest) == 1 && f.rest[0] == "help") {
		fmt.Fprint(os.Stdout, renderHelpText(dbGroup))
		return nil
	}
	if len(f.rest) == 0 {
		fmt.Fprint(os.Stderr, renderHelpText(dbGroup))
		return usageErr{msg: "no db command given"}
	}
	cfg, err := config.Load(config.ResolvePath(f.cfgPath))
	if err != nil {
		return err
	}
	switch f.rest[0] {
	case "list":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin db list"}
		}
		return dbList(cfg)
	case "check":
		if len(f.rest) != 1 {
			return usageErr{msg: "usage: vole admin db check"}
		}
		return dbCheck(cfg)
	case "backup":
		if len(f.rest) != 2 {
			return usageErr{msg: "usage: vole admin db backup <dir>"}
		}
		return dbBackup(cfg, f.rest[1])
	}
	fmt.Fprint(os.Stderr, renderHelpText(dbGroup))
	return usagef("unknown db command %q", f.rest[0])
}

// dbRole is the one line a listing shows beside a database: what an operator has
// to do about it, not what it contains.
func dbRole(db config.Database) string {
	switch {
	case db.Sealed:
		return "authoritative; sealed, back it up with secrets.key"
	case db.Rebuildable:
		return "derived; `vole admin index rebuild` recreates it"
	default:
		return "authoritative; back it up"
	}
}

func dbList(cfg *config.Config) error {
	tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, db := range cfg.Databases() {
		_, err := os.Stat(db.Path)
		state := "present"
		if os.IsNotExist(err) {
			state = "missing"
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", db.Name, db.Path, state, dbRole(db))
	}
	return tw.Flush()
}

func dbCheck(cfg *config.Config) error {
	failed := 0
	for _, db := range cfg.Databases() {
		if _, err := os.Stat(db.Path); os.IsNotExist(err) {
			fmt.Printf("%s: not created yet\n", db.Name)
			continue
		}
		verdict, err := quickCheck(db.Path)
		if err != nil {
			return fmt.Errorf("%s: %w", db.Name, err)
		}
		if verdict != "ok" {
			failed++
		}
		fmt.Printf("%s: %s\n", db.Name, verdict)
	}
	if failed > 0 {
		return fmt.Errorf("%d database(s) failed the integrity check", failed)
	}
	return nil
}

// quickCheck opens one database and asks SQLite to verify every page and index.
// It is read-only in effect; the open is not read-only because a WAL database
// needs its -shm file.
func quickCheck(path string) (string, error) {
	db, err := sql.Open("sqlite3", path+"?_busy_timeout=5000")
	if err != nil {
		return "", err
	}
	defer db.Close()
	rows, err := db.Query(`PRAGMA quick_check`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var verdict, first string
	for rows.Next() {
		if err := rows.Scan(&verdict); err != nil {
			return "", err
		}
		if first == "" {
			first = verdict
		}
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	if first == "" {
		return "no verdict", nil
	}
	return first, nil
}

func dbBackup(cfg *config.Config, dir string) error {
	if err := secure.Mkdir(dir); err != nil {
		return err
	}
	sealed := false
	for _, db := range cfg.Databases() {
		if db.Rebuildable {
			fmt.Printf("skipped %s: derived, `vole admin index rebuild` recreates it\n", db.Name)
			continue
		}
		if _, err := os.Stat(db.Path); os.IsNotExist(err) {
			fmt.Printf("skipped %s: not created yet\n", db.Name)
			continue
		}
		dst := filepath.Join(dir, db.Name)
		if err := backupOne(db.Path, dst); err != nil {
			return fmt.Errorf("%s: %w", db.Name, err)
		}
		fmt.Printf("wrote %s\n", dst)
		sealed = sealed || db.Sealed
	}
	if sealed {
		// The whole point of the split is that a copy of the database alone is
		// ciphertext. Saying so here is cheaper than an operator discovering it
		// after a rebuild.
		fmt.Println("secrets.key is not copied: store it separately, or the backup holds both halves")
	}
	return nil
}

// backupOne copies one live database. VACUUM INTO takes a read transaction, so
// the copy cannot lose the rows still sitting in the -wal file, and it compacts
// what it writes. The copy holds whatever the source holds — keys, passkeys,
// session hashes, sealed values — so it is created private.
func backupOne(src, dst string) error {
	if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
		return err
	}
	db, err := sql.Open("sqlite3", src+"?_busy_timeout=5000")
	if err != nil {
		return err
	}
	defer db.Close()
	if _, err := db.Exec(`VACUUM INTO ?`, dst); err != nil {
		return err
	}
	_, err = secure.HardenFile(dst)
	return err
}
