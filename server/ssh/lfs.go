package ssh

import (
	"fmt"
	"strconv"
	"time"

	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/access"
)

// serveLFS runs a git-lfs transfer session: `ssh host git-lfs-transfer <repo>
// upload|download`. Uploads require contributor access or higher, the same write
// rule a push uses, so a contributor can push a branch that references LFS assets
// and take a lock on them; downloads use the same read rule the web and clone use —
// but resolved against the account that owns the key, so a private repository's
// members can pull objects over SSH while anonymous readers cannot.
func (s *Server) serveLFS(ch Session, pathArg, op, user string) {
	refuse := func(format string, args ...any) {
		ch.Accept()
		fmt.Fprintf(ch, "vole: "+format+"\n", args...)
		ch.CloseWrite()
		ch.Close()
	}

	if s.cfg.LFS == nil {
		refuse("this instance has no LFS store")
		return
	}
	if op != "upload" && op != "download" {
		refuse("%q is not an LFS operation; expected upload or download", op)
		return
	}
	name, ok := repoName(pathArg)
	if !ok {
		refuse("invalid repository path")
		return
	}
	m, err := s.cfg.Repos.Open(name)
	if err != nil {
		refuse("repository %q not found", name)
		return
	}
	a, err := m.ACL()
	if err != nil {
		refuse("cannot read access rules for %s", name)
		return
	}
	role := a.EffectiveRole(user, s.cfg.Identity.IsAdmin(user))
	canRead := role.AtLeast(access.Read)
	canWrite := role.AtLeast(access.Contribute)
	if op == "upload" && !canWrite {
		s.cfg.Log.Warn("ssh: refused lfs upload", "user", user, "repo", name, "role", role)
		refuse("%s does not have contributor, runner or maintainer access to %s (role: %s)", user, name, role)
		return
	}
	if op == "download" && !canRead {
		s.cfg.Log.Warn("ssh: refused lfs download", "user", user, "repo", name)
		// Same shape as clone: do not confirm that the repository exists.
		refuse("repository %q not found", name)
		return
	}

	if err := ch.Accept(); err != nil {
		return
	}
	start := time.Now()
	t := &lfs.Transfer{
		Store:    s.cfg.LFS,
		Repo:     name,
		RepoID:   m.ID,
		User:     user,
		CanRead:  canRead,
		CanWrite: canWrite,
		// Releasing somebody else's lock is an admin act, the same rule a force-push
		// follows: the alternative is a lock nobody can clear once its holder leaves.
		IsAdmin: role.AtLeast(access.Admin),
		Locks:   s.cfg.Locks,
		// The same per-repository object bound pre-receive uses for metadata:
		// artifacts and logs arrive through this transfer, so it is where their
		// bytes can be refused rather than counted after the fact.
		RepoMaxBytes: s.cfg.MaxLFSBytes,
		Log:          s.cfg.Log,
	}
	serveErr := t.Serve(op, ch, ch)
	code := 0
	if serveErr != nil {
		code = 1
		fmt.Fprintf(ch.Stderr(), "vole: lfs %s: %v\n", op, serveErr)
	}
	s.cfg.Log.Info("ssh lfs", "user", user, "op", op, "repo", name,
		"exit", code, "duration", time.Since(start).String())
	ch.Exit(code)
}

// lfsObjectSize is a small helper for messages and tests.
func lfsObjectSize(n int64) string { return strconv.FormatInt(n, 10) }

// lfsRoot and lfsMax keep the hook environment well-defined on an instance built
// without a store (tests, embedders): pre-receive then has nothing to check.
func lfsRoot(s *lfs.Store) string {
	if s == nil {
		return ""
	}
	return s.Root
}

func lfsMax(s *lfs.Store) int64 {
	if s == nil {
		return 0
	}
	return s.MaxBytes
}
