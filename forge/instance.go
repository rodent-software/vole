// Package forge opens and owns the state of a Vole instance.
//
// An instance is one directory of durable state: the authoritative instance
// database (accounts, access rules, release channels, the CI queue, and sealed
// secrets), the derived index, the object store, and the bare repositories. This
// package is the one place that knows how those fit together, so the server, the
// CLI's administrative commands and an embedding application all open the same set
// in the same order.
package forge

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"rodent.software/vole/ci/logs"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/config"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/pin"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/forge/secret"
	"rodent.software/vole/forge/session"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/secure"
)

// Instance is the state a running or administered Vole instance owns.
type Instance struct {
	Cfg      *config.Config
	Repos    *repo.Store
	Identity *identity.Store
	Sessions *session.Store
	Index    *index.Store
	Runs     *runs.Store
	ACLs     *access.Store
	Locks    *lfs.LockStore
	LFS      *lfs.Store
	Logs     *logs.Store
	// Secrets holds each repository's sealed values. It is a separate database
	// from the instance database because it is the one whose contents are
	// encrypted, and it is opened last because nothing else depends on it.
	Secrets *secret.Store
	// Channels is the authoritative release-channel store. It is server-side
	// source state, not a derived index: a channel is consumed from the public
	// URL, not cloned. It shares the instance database with the roster, because a
	// channel move has no Git worktree to touch and an index rebuild must not be
	// able to discard one.
	Channels *channel.Store
	// Pins is the set of repositories an instance admin has pinned to the home
	// page, keyed by stable repository id so a rename keeps the pin.
	Pins *pin.Store

	// ImportedACLs is how many legacy refs/vole/acl rule sets were imported by
	// Open, so a caller that logs startup can say so.
	ImportedACLs int
}

// Open opens every store an instance needs, in the order their dependencies
// require, and releases what it opened if one of them fails.
func Open(cfg *config.Config, binPath string) (*Instance, error) {
	// Directories that hold secrets are created at 0700. The repositories tree is
	// content, not secrets, but it lives inside the data directory and there is no
	// reason for it to be wider than the directory that contains it.
	for _, dir := range []string{cfg.DataDir, cfg.ReposDir(), cfg.SpoolDir(), cfg.LFSDir(), cfg.LogsDir()} {
		if err := secure.Mkdir(dir); err != nil {
			return nil, fmt.Errorf("data directory %s: %w", dir, err)
		}
	}
	// An instance that cannot record privileged actions must not start. Checking
	// here, before a single store or listener is open, turns "the audit log has
	// been silently broken since the last upgrade" into a startup failure with a
	// path in it. The write path itself still refuses individual changes; this is
	// the difference between one failed command and an instance that cannot serve
	// its promise at all.
	if err := audit.Check(cfg.AuditLog()); err != nil {
		return nil, err
	}
	if err := checkDatabases(cfg); err != nil {
		return nil, err
	}
	ident, err := identity.Open(cfg.InstanceDB())
	if err != nil {
		return nil, fmt.Errorf("%w\nrun `vole admin init` first", err)
	}
	ident.AuditPath = cfg.AuditLog()

	sessions, err := session.Open(cfg.InstanceDB())
	if err != nil {
		ident.Close()
		return nil, fmt.Errorf("open sessions: %w", err)
	}
	sessions.AuditPath = cfg.AuditLog()

	ix, err := index.Open(cfg.IndexDB())
	if err != nil {
		sessions.Close()
		ident.Close()
		return nil, fmt.Errorf("open index: %w", err)
	}
	rn, err := runs.Open(cfg.InstanceDB())
	if err != nil {
		ix.Close()
		sessions.Close()
		ident.Close()
		return nil, fmt.Errorf("open run queue: %w", err)
	}
	acls, err := access.Open(cfg.InstanceDB())
	if err != nil {
		rn.Close()
		ix.Close()
		sessions.Close()
		ident.Close()
		return nil, fmt.Errorf("open access rules: %w", err)
	}
	acls.AuditPath = cfg.AuditLog()
	// Instance roles are account standing, owned by the roster. Wiring the
	// lookup here means every ACL read from this instance applies them.
	acls.InstanceRole = ident.InstanceRole
	// Retirement has to reach the rules too: an entry
	// outlives the account that holds it, and a retired approver or runner must not
	// keep satisfying a gate.
	acls.Active = ident.Active
	acls.Bot = ident.IsBot

	lk, err := lfs.OpenLocks(cfg.InstanceDB())
	if err != nil {
		acls.Close()
		rn.Close()
		ix.Close()
		sessions.Close()
		ident.Close()
		return nil, fmt.Errorf("open locks: %w", err)
	}
	lk.AuditPath = cfg.AuditLog()

	rs := repo.New(cfg.ReposDir(), binPath, acls)
	rs.MaxInputBytes = cfg.ReceiveMaxBytes
	imported, err := rs.ImportACLs()
	if err != nil {
		lk.Close()
		acls.Close()
		rn.Close()
		ix.Close()
		sessions.Close()
		ident.Close()
		return nil, err
	}

	// Secrets are opened last because nothing else depends on them, and they are
	// the one store whose failure an operator can act on: a key file that does not
	// match the database is a restore that cannot read what it restored.
	secrets, err := secret.Open(cfg.InstanceDB(), cfg.SecretsKeyPath())
	if err != nil {
		lk.Close()
		acls.Close()
		rn.Close()
		ix.Close()
		sessions.Close()
		ident.Close()
		return nil, fmt.Errorf("open secrets: %w", err)
	}
	secrets.AuditPath = cfg.AuditLog()
	// The repository store deletes a repository's secrets with the repository, so
	// it needs the store it deletes from. Wiring it here is what keeps a deleted
	// repository from leaving values behind for a name that is created again.
	rs.Secrets = secrets

	channels, err := channel.Open(cfg.InstanceDB())
	if err != nil {
		secrets.Close()
		lk.Close()
		acls.Close()
		rn.Close()
		ix.Close()
		sessions.Close()
		ident.Close()
		return nil, fmt.Errorf("open channels: %w", err)
	}
	pins, err := pin.Open(cfg.InstanceDB())
	if err != nil {
		channels.Close()
		secrets.Close()
		lk.Close()
		acls.Close()
		rn.Close()
		ix.Close()
		sessions.Close()
		ident.Close()
		return nil, fmt.Errorf("open pins: %w", err)
	}

	return &Instance{
		Cfg:          cfg,
		Repos:        rs,
		Identity:     ident,
		Sessions:     sessions,
		Index:        ix,
		Runs:         rn,
		ACLs:         acls,
		Locks:        lk,
		LFS:          lfs.New(cfg.LFSDir(), cfg.LFSObjectMaxBytes),
		Logs:         logs.New(cfg.LogsDir()),
		Secrets:      secrets,
		Channels:     channels,
		Pins:         pins,
		ImportedACLs: imported,
	}, nil
}

// TightenSecrets brings the modes of everything that holds a credential to what
// they must be: the account database and its write-ahead files, the sealed secret
// store and its key, the SSH host key, the ACME account directory and the audit
// log. It runs after the stores are open
// because opening a store may create its file, and it reports what it changed so
// the caller can say so — an upgraded instance silently changing modes is better
// than one that leaves a private key readable, but it should not be silent.
//
// A path that cannot be tightened is an error: the instance is about to serve
// credentials it cannot protect.
func TightenSecrets(cfg *config.Config) ([]string, error) {
	paths := []string{
		cfg.DataDir,
		cfg.ReposDir(),
		cfg.SpoolDir(),
		cfg.LFSDir(),
		cfg.LogsDir(),
	}
	// SQLite keeps a -wal and a -shm sibling beside every open database. The
	// write-ahead file carries committed pages until the next checkpoint, so it
	// is as sensitive as the database and is never left out of this list.
	for _, db := range cfg.Databases() {
		paths = append(paths, db.Path, db.Path+"-wal", db.Path+"-shm")
	}
	paths = append(paths,
		cfg.SecretsKeyPath(),
		cfg.AuditLog(),
		cfg.SSHHostKey(),
		cfg.ACMECachePath(),
	)
	results, err := secure.Harden(paths...)
	var changed []string
	for _, r := range results {
		changed = append(changed, r.Path)
	}
	if err != nil {
		return changed, err
	}
	return changed, nil
}

// checkDatabases refuses a data directory still laid out for an older Vole.
//
// Moving the file is the operator's step, by decision: an automatic rename would
// run under a live server whose hook subprocesses have the database open, where
// losing the -wal is silent. Creating an empty instance.db beside the old
// users.db is worse than either — it looks like a successful upgrade and starts
// a second roster with no accounts in it.
func checkDatabases(cfg *config.Config) error {
	if _, err := os.Stat(cfg.InstanceDB()); err == nil {
		if _, err := os.Stat(cfg.LegacyChannelsDB()); err == nil {
			return fmt.Errorf("%s is no longer used: release channels live in %s now.\n"+
				"No release shipped that file, so an instance that has one tracked main.\n"+
				"Copy anything it holds, then delete it with its -wal and -shm files:\n"+
				"  sqlite3 %s \"ATTACH '%s' AS old;\n"+
				"    INSERT OR IGNORE INTO release_channels SELECT * FROM old.release_channels;\"\n"+
				"See docs/install.md#upgrade-an-installed-server",
				cfg.LegacyChannelsDB(), cfg.InstanceDB(), cfg.InstanceDB(), cfg.LegacyChannelsDB())
		}
		return nil
	}
	if _, err := os.Stat(cfg.LegacyInstanceDB()); err == nil {
		return fmt.Errorf("found %s, which this version reads as %s.\n"+
			"Stop Vole and move it, taking the write-ahead file with it:\n"+
			"  mv %s %s\n"+
			"  mv %s-wal %s-wal\n"+
			"A database moved without its -wal file silently loses the last writes.\n"+
			"See docs/install.md#upgrade-an-installed-server",
			cfg.LegacyInstanceDB(), cfg.InstanceDB(),
			cfg.LegacyInstanceDB(), cfg.InstanceDB(),
			cfg.LegacyInstanceDB(), cfg.InstanceDB())
	}
	return nil
}

// OpenPath loads the configuration at cfgPath and opens the instance it names.
func OpenPath(cfgPath string) (*Instance, error) {
	cfg, err := config.Load(config.ResolvePath(cfgPath))
	if err != nil {
		return nil, err
	}
	bin, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return Open(cfg, bin)
}

// Close releases every store, reporting the first error but closing the rest.
func (i *Instance) Close() error {
	if i == nil {
		return nil
	}
	var err error
	for _, closeFn := range []func() error{
		i.Pins.Close,
		i.Channels.Close,
		i.Secrets.Close,
		i.Locks.Close,
		i.ACLs.Close,
		i.Runs.Close,
		i.Index.Close,
		i.Sessions.Close,
		i.Identity.Close,
	} {
		if closeFn == nil {
			continue
		}
		if cerr := closeFn(); cerr != nil && err == nil {
			err = cerr
		}
	}
	return err
}

// Init creates the three things an instance lives in — the config file, the
// repository directory and the instance database — and leaves existing state
// alone. It returns the absolute instance directory.
func Init(dir string) (string, error) {
	if dir == "" {
		dir = "."
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return "", err
	}
	path, err := InitAt(filepath.Join(abs, "vole.toml"))
	if err != nil {
		return "", err
	}
	return filepath.Dir(path), nil
}

// InitAt prepares the instance a config file describes and returns that file's
// absolute path. A missing config is created beside its own data directory, so
// `init --dir` keeps its one-directory shape. An existing config is used as
// written, which is how a package ships /etc/vole/vole.toml and still has init
// create the repositories and roster database it names.
func InitAt(cfgPath string) (string, error) {
	abs, err := filepath.Abs(cfgPath)
	if err != nil {
		return "", err
	}
	// An absolute data_dir lets `serve` run from any working directory.
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return "", err
	}
	if _, err := os.Stat(abs); errors.Is(err, os.ErrNotExist) {
		body := strings.Replace(config.Sample(),
			`data_dir = "./data"`, fmt.Sprintf("data_dir = %q", filepath.Join(filepath.Dir(abs), "data")), 1)
		if err := os.WriteFile(abs, []byte(body), 0o644); err != nil {
			return "", err
		}
	}
	cfg, err := config.Load(abs)
	if err != nil {
		return "", err
	}
	if err := checkDatabases(cfg); err != nil {
		return "", err
	}
	if err := secure.Mkdir(cfg.DataDir); err != nil {
		return "", err
	}
	if err := secure.Mkdir(cfg.ReposDir()); err != nil {
		return "", err
	}
	if err := identity.Init(cfg.InstanceDB()); err != nil {
		return "", err
	}
	// An instance created by an older install keeps whatever mode it was created
	// with; init is also an upgrade path, so tighten it here too.
	if _, err := secure.HardenFileIfExists(cfg.InstanceDB()); err != nil {
		return "", err
	}
	return abs, nil
}

// RepoSettings is a partial update to the repository facts the web settings
// page and the admin CLI share. A nil field is left unchanged.
type RepoSettings struct {
	Description   *string
	DefaultBranch *string
	Visibility    *repo.Visibility
}

// EditRepo applies a partial update to a repository's description, default
// branch, and visibility, then refreshes the derived index. Validation happens
// before any field is written, so a bad request leaves the repository alone.
func (i *Instance) EditRepo(name, actor string, settings RepoSettings) (*repo.Meta, error) {
	if settings.Description == nil && settings.DefaultBranch == nil && settings.Visibility == nil {
		return nil, errors.New("no repository settings given")
	}
	m, err := i.Repos.Open(name)
	if err != nil {
		return nil, fmt.Errorf("repository %q not found", name)
	}
	var (
		description string
		branch      string
		visibility  repo.Visibility
	)
	if settings.Description != nil {
		description = strings.TrimSpace(*settings.Description)
		if err := repo.ValidateDescription(description); err != nil {
			return nil, err
		}
	}
	if settings.DefaultBranch != nil {
		branch = strings.TrimPrefix(strings.TrimSpace(*settings.DefaultBranch), "refs/heads/")
		if branch == "" {
			return nil, errors.New("default branch is required")
		}
	}
	if settings.Visibility != nil {
		visibility = *settings.Visibility
		switch visibility {
		case repo.Private, repo.Public:
		default:
			return nil, fmt.Errorf("unknown repository visibility %q", visibility)
		}
	}

	changed := false
	oldBranch := m.DefaultBranch
	if settings.DefaultBranch != nil && branch != oldBranch {
		if err := m.SetDefaultBranch(branch); err != nil {
			return nil, err
		}
		changed = true
	}
	if settings.Description != nil && description != m.Description {
		if err := m.SetDescription(description); err != nil {
			return nil, err
		}
		changed = true
	}
	if settings.Visibility != nil {
		acl, err := m.ACL()
		if err != nil {
			return nil, err
		}
		if acl.Can("", access.Read) != (visibility == repo.Public) {
			if _, err := m.SetVisibility(actor, visibility); err != nil {
				return nil, err
			}
			changed = true
		}
	}
	if changed {
		if err := i.Index.Upsert(m); err != nil {
			return nil, err
		}
		if branch != oldBranch {
			// The card's head and language belong to the default branch. The
			// setting itself already landed, so a refresh failure is left to the
			// next push or explicit index rebuild, matching the web settings page.
			_, _ = i.Index.RefreshHead(m)
		}
	}
	return m, nil
}

// RenameRepo moves a repository and everything keyed by its old name: the
// derived index rows, the CI queue's rows and cursors, and the object store's
// per-repository namespace.
func (i *Instance) RenameRepo(old, next string) error {
	m, err := i.Repos.Open(old)
	if err != nil {
		return err
	}
	if err := i.Repos.Rename(old, next); err != nil {
		return err
	}
	_ = i.Index.Remove(m.ID)
	if renamed, err := i.Repos.Open(next); err == nil {
		_ = i.Index.Upsert(renamed)
	}
	if err := i.Runs.RenameRepo(old, next); err != nil {
		return err
	}
	if err := i.LFS.RenameRepo(old, next); err != nil {
		return fmt.Errorf("renamed in the database, but the object namespace did not move: %w", err)
	}
	return nil
}

// DeleteRepo removes a repository and the state that would otherwise point at
// something nobody can clone: index rows, queue rows and cursors, and locks.
// The actor is recorded with the deletion.
func (i *Instance) DeleteRepo(name, actor string) error {
	e, _ := i.Index.Get(name)
	if err := i.Repos.Delete(name, actor); err != nil {
		return err
	}
	if e != nil {
		_ = i.Index.Remove(e.ID)
	}
	_ = i.Runs.ForgetRepo(name)
	if e != nil {
		_, _ = i.Locks.ForgetRepo(e.ID)
		if i.Pins != nil {
			_, _ = i.Pins.Unpin(e.ID)
		}
	}
	return nil
}

// RebuildIndex reconstructs the derived repository and issue rows.
func (i *Instance) RebuildIndex() (repos int, err error) {
	return i.Index.Rebuild(i.Repos)
}
