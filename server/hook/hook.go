// Package hook enforces policy on the server side. It runs as pre-receive, so a
// rejected push moves no refs at all: the decision is per-push, never per-ref.
package hook

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/rodent-software/vole/ci"
	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/core/lfs"
	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/identity"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/metadata"
)

type Config struct {
	RepoDir      string
	Actor        string
	MaxBlobBytes int64
	// ActorID is the account id resolved at the SSH handshake. ACL entries and
	// approvals are keyed by it.
	ActorID string
	// UsersDB, when set, is the roster database, used only to render account ids
	// as names in messages.
	UsersDB string
	// SpoolDir receives one file per accepted ref update, for the CI queue.
	SpoolDir string
	// RunsDB is the run queue, read here so required checks are enforced at the
	// same single point as everything else.
	RunsDB string
	// LFS is the object store, read here so a pointer that names an object the
	// server does not have fails the push that introduced it.
	LFS *lfs.Store
	// LFSWarnBytes flags binaries committed straight into git above this size.
	// Zero disables the warning.
	LFSWarnBytes int64
	// AuditPath receives lines about privileged metadata operations. Empty means
	// no audit sink, which is only acceptable for tests.
	AuditPath string
	Out       io.Writer
	In        io.Reader
}

type change struct {
	old, new, ref string
}

// PreReceive returns a process exit code: 0 allows the push, 1 rejects it.
func PreReceive(cfg Config) int {
	if cfg.Out == nil {
		cfg.Out = io.Discard
	}
	if cfg.In == nil {
		cfg.In = strings.NewReader("")
	}
	// Access rules are in the instance database, keyed by the repository's stable id,
	// so the gate has to open the repository the same way the server does rather than
	// assume a directory is a repository.
	var (
		acls      *access.Store
		lockTable *lfs.LockStore
		err       error
	)
	if cfg.UsersDB != "" {
		acls, err = access.Open(cfg.UsersDB)
		if err != nil {
			reject(cfg.Out, "cannot open the access rules: %v", err)
			return 1
		}
		defer acls.Close()
		// The lock table shares that database, so the push path learns what is held
		// without a second endpoint and without the client's cooperation.
		lockTable, err = lfs.OpenLocks(cfg.UsersDB)
		if err != nil {
			reject(cfg.Out, "cannot open the lock table: %v", err)
			return 1
		}
		defer lockTable.Close()
	}
	// GIT_DIR may be "." — that is what git hands a hook — so the directory is made
	// absolute before anything is derived from it.
	dir, err := filepath.Abs(cfg.RepoDir)
	if err != nil {
		reject(cfg.Out, "cannot resolve %s: %v", cfg.RepoDir, err)
		return 1
	}
	m, mErr := repo.New(filepath.Dir(dir), "", acls).Open(repoNameFromDir(dir))
	if mErr != nil {
		reject(cfg.Out, "cannot open %s: %v", dir, mErr)
		return 1
	}
	a, err := m.ACL()
	if err != nil {
		reject(cfg.Out, "cannot read repository access rules: %v", err)
		return 1
	}

	actor := strings.TrimSpace(cfg.Actor)
	// The account id is the authorization identity; the name is what contributor
	// branches are named after and what messages show. Both come from the SSH key
	// the server resolved, never from the client. ACL entries and approval files
	// are keyed by id, so the two answer different questions about the same person.
	actorID := strings.TrimSpace(cfg.ActorID)
	if actorID == "" {
		actorID = actor // tolerate callers that only set a name (tests, manual runs)
	}
	if actor == "" {
		reject(cfg.Out, "pushes must be authenticated; no user was supplied")
		return 1
	}
	// Labels are a courtesy for the person reading the rejection; ids decide.
	labels := openLabels(cfg.UsersDB)
	who := func(accountID string) string { return labels(accountID) }

	role := a.RoleFor(actorID)
	if !role.AtLeast(access.Contributor) {
		reject(cfg.Out, "%s does not have maintain access or contributor access to %s (role: %s)", actor, m.Name, role)
		return 1
	}

	changes, err := readChanges(cfg.In)
	if err != nil {
		reject(cfg.Out, "cannot read ref updates: %v", err)
		return 1
	}
	if len(changes) == 0 {
		return 0
	}

	g := git.Open(cfg.RepoDir)
	// receive-pack reveals the pushed objects through a quarantine: it points
	// GIT_OBJECT_DIRECTORY at the temporary object directory and lists the real
	// one in the alternates. gitx scrubs those variables so commands against other
	// repositories are not redirected, so they are restored here for this one.
	if os.Getenv("GIT_QUARANTINE_PATH") != "" {
		for _, k := range []string{"GIT_QUARANTINE_PATH", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
			if v := os.Getenv(k); v != "" {
				g.ExtraEnv = append(g.ExtraEnv, k+"="+v)
			}
		}
	}
	var problems []string
	for _, c := range changes {
		// Only branches and tags are writable. The namespace beside them used to hold
		// the ACL; nothing lives there now (see the access package), so it needs no rule
		// of its own — the rule below already covers every ref that is not a branch or a
		// tag.
		if !strings.HasPrefix(c.ref, "refs/heads/") && !strings.HasPrefix(c.ref, "refs/tags/") {
			problems = append(problems, fmt.Sprintf(
				"%s: only refs/heads/* and refs/tags/* may be pushed", c.ref))
			continue
		}
		// A contributor gets one branch namespace, named after the account name.
		// The name is fixed at creation and never reissued, so it identifies the
		// owner without a lookup and no rename can strand a branch. Everything
		// else — metadata, shared branches, tags — belongs to write or admin
		// access. The check is here rather than at the role gate because the gate
		// only knows that the account may push something.
		if !role.AtLeast(access.Maintain) && !access.IsContributorRef(actor, c.ref) {
			problems = append(problems, fmt.Sprintf(
				"%s: contributors may only push branches under %s (role: %s)",
				c.ref, access.ContributorBranchPrefix(actor), role))
			continue
		}
		// The metadata branch is append-only in shape: linear history, no merge
		// commits. A merge node in metadata says nothing and makes the log harder
		// to read than the change it describes.
		if c.ref == metadata.Ref {
			if merges, err := g.CountMerges(c.old, c.new); err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot check history shape: %v", c.ref, err))
			} else if merges > 0 {
				problems = append(problems, fmt.Sprintf(
					"%s: metadata must have linear history (%d merge commit(s) would be added); rebase instead of merging", c.ref, merges))
			}
		}

		// A rewrite of the metadata branch is allowed, because discussion content
		// sometimes has to be redacted, but only by an admin and never silently.
		if c.old != "" && c.old != git.ZeroSHA && c.new != git.ZeroSHA {
			ff, err := g.IsAncestor(c.old, c.new)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot check fast-forward: %v", c.ref, err))
			} else if !ff {
				switch {
				case role.AtLeast(access.Admin):
					auditLine(cfg.AuditPath, fmt.Sprintf("force-push %s %s -> %s by %s in %s",
						c.ref, format.SHA(c.old), format.SHA(c.new), actor, m.Name))
				case role == access.Contributor && access.IsContributorRef(actor, c.ref):
					// The namespace is theirs: rebasing or deleting their own branch is
					// not a rewrite of shared history.
				default:
					problems = append(problems, fmt.Sprintf(
						"%s: rewriting history requires admin access; %s is %s", c.ref, actor, role))
				}
			}
		}

		// Workflows are executable policy, so the version being pushed is validated
		// here rather than when a runner picks it up.
		if strings.HasPrefix(c.ref, "refs/heads/") && c.new != "" && c.new != git.ZeroSHA {
			touches, err := touchesWorkflows(g, c)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot check %s: %v", c.ref, ci.Dir, err))
			} else if touches {
				problems = append(problems, ci.ValidateTree(g, c.new)...)
			}
		}

		// Integrity checks run before the protected-branch gate, because an admin's
		// approval bypass is about review, not about whether the repository works:
		// a pointer with no object behind it is broken no matter who pushed it.
		if cfg.MaxBlobBytes > 0 && c.new != git.ZeroSHA {
			overs, err := oversizedBlobs(g, c, cfg.MaxBlobBytes)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot check object sizes: %v", c.ref, err))
				continue
			}
			problems = append(problems, overs...)
		}
		// LFS objects live outside the pack, so receive-pack cannot notice that a
		// pointer names nothing. This is the only place that can.
		if cfg.LFS != nil && c.new != git.ZeroSHA {
			lfsProblems, warnings, err := lfsFindings(g, m.Name, c.new, cfg.LFS, cfg.LFSWarnBytes)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot check LFS pointers: %v", c.ref, err))
			} else {
				problems = append(problems, lfsProblems...)
				printWarnings(cfg.Out, warnings)
			}
		}

		// An LFS lock is held on a path, and a push that changes that path is exactly
		// what the holder asked to be told about. This sits with the integrity checks
		// rather than with review: a lock is not a review decision, and an admin may
		// override it, audited, because a lock whose holder has left would otherwise
		// make a path unpushable forever.
		if lockTable != nil {
			held, err := lockTable.Paths(m.ID)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot read the lock table: %v", c.ref, err))
			} else if lockProblems, err := lockedPathFindings(g, c, held, actorID, who); err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot check locks: %v", c.ref, err))
			} else if len(lockProblems) > 0 {
				if role.AtLeast(access.Admin) {
					for _, p := range lockProblems {
						auditLine(cfg.AuditPath, fmt.Sprintf("lock override %s by %s in %s: %s",
							c.ref, actor, m.Name, p))
						reject(cfg.Out, "admin override, audited: %s", p)
					}
				} else {
					problems = append(problems, lockProblems...)
				}
			}
		}

		// A published release is immutable: the tag that names it and the pointers
		// that carry its bytes. This sits with the integrity checks rather than
		// with the review gate, because a download that can change bytes is broken
		// no matter who pushed it — but an admin may override, audited, since a
		// mistyped tag is a real problem and the alternative is a repository
		// nobody can repair.
		if relProblems := releaseFindings(g, c); len(relProblems) > 0 {
			if role.AtLeast(access.Admin) {
				for _, p := range relProblems {
					auditLine(cfg.AuditPath, fmt.Sprintf("release rewrite %s by %s in %s: %s",
						c.ref, actor, m.Name, p))
					reject(cfg.Out, "admin override, audited: %s", p)
				}
			} else {
				problems = append(problems, relProblems...)
			}
		}

		if a.IsProtected(c.ref) {
			// Admins keep the bypass they always had. Everyone else needs an
			// approved request that names the exact commit they are landing.
			if role.AtLeast(access.Admin) {
				continue
			}
			if a.RequiredApprovals() <= 0 {
				problems = append(problems, fmt.Sprintf(
					"%s is protected and this repository requires approvals_required=0, so only admins may push it (role: %s)",
					c.ref, role))
				continue
			}
			reqs, err := metadata.LoadRequests(g, metadata.Ref)
			if err != nil {
				problems = append(problems, fmt.Sprintf(
					"%s: cannot read change requests, refusing the push: %v", c.ref, err))
				continue
			}
			branch := strings.TrimPrefix(c.ref, "refs/heads/")
			m, err := metadata.FindApprovedMatch(g, reqs, metadata.ApprovalRequirement{
				Branch:   branch,
				NewTip:   c.new,
				OldTip:   c.old,
				Required: a.RequiredApprovals(),
			})
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot evaluate approvals: %v", c.ref, err))
				continue
			}
			if m == nil {
				problems = append(problems, fmt.Sprintf(
					"%s is protected: %s needs %d approval(s) on an open change request whose head is exactly %s. "+
						"Add requests/<ulid>/request.md with base=%q and head=%s, then have an approver commit approvals/<their-account-id>.md naming that same head.",
					c.ref, actor, a.RequiredApprovals(), format.SHA(c.new), branch, format.SHA(c.new)))
				continue
			}
			// Approvals say a person read the change; checks say it works. Both are
			// required unless the repository turns checks off.
			if a.RequiresChecks() {
				gaps, err := checkGaps(g, cfg.RunsDB, repoNameFromDir(cfg.RepoDir), m.Request.Head, branch, a, who)
				if err != nil {
					problems = append(problems, fmt.Sprintf("%s: cannot verify required checks: %v", c.ref, err))
					continue
				}
				if len(gaps) > 0 {
					problems = append(problems, fmt.Sprintf("%s: checks have not passed for %s:\n    %s",
						c.ref, format.SHA(m.Request.Head), strings.Join(gaps, "\n    ")))
					continue
				}
			}
			auditLine(cfg.AuditPath, fmt.Sprintf("merge %s via request %s (head %s) approved by %s",
				c.ref, m.Request.ID, format.SHA(m.Request.Head), strings.Join(m.Approvers, ",")))
		}
		// The issues branch is user-authored content, so it is validated at the
		// boundary: bad data never reaches the tree the web reads.
		//
		// Run records share the branch but not the authorship: they are written by
		// the runner that ran the job, and the gate's question about them is who was
		// allowed to. See records.go.
		if c.ref == metadata.Ref {
			problems = append(problems, recordFindings(g, c, a, actor, actorID,
				m.Name, cfg.UsersDB, cfg.RunsDB, who)...)
		}
		if c.ref == metadata.Ref && c.new != git.ZeroSHA {
			for _, prob := range metadata.ValidateIssues(g, c.new) {
				problems = append(problems, "issues: "+prob)
			}
			for _, prob := range metadata.ValidateRequests(g, c.new) {
				problems = append(problems, "requests: "+prob)
			}
			// An approval is a statement about the actor's own review, so the file
			// name must be the actor's account id. Without this, anyone with write
			// access could commit approvals/<someone-else>.json and approve on their
			// behalf.
			for _, prob := range approvalOwnership(g, c, actor, actorID, role, cfg.AuditPath, who) {
				problems = append(problems, prob)
			}
			// A comment is somebody's own words, so changing or deleting it is
			// theirs too — checked against the author on the *old* blob, which is
			// the one that was validated when it landed.
			for _, prob := range commentOwnership(g, c, actor, actorID, role, cfg.AuditPath, cfg.UsersDB, cfg.Out) {
				problems = append(problems, prob)
			}
		}
	}

	if len(problems) == 0 {
		return 0
	}
	reject(cfg.Out, "push rejected (%d problem(s)):", len(problems))
	for _, p := range problems {
		fmt.Fprintf(cfg.Out, "vole:   %s\n", p)
	}
	return 1
}

func oversizedBlobs(g *git.Repo, c change, max int64) ([]string, error) {
	sizes, err := g.NewBlobSizes(c.old, c.new)
	if err != nil {
		return nil, err
	}
	var out []string
	for sha, n := range sizes {
		if n <= max {
			continue
		}
		out = append(out, fmt.Sprintf(
			"object %s is %d bytes, over the %d byte limit (consider git-lfs)", sha[:12], n, max))
		if len(out) >= 5 {
			out = append(out, "further oversized objects not listed")
			break
		}
	}
	return out, nil
}

func readChanges(r io.Reader) ([]change, error) {
	var out []change
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		f := strings.Fields(line)
		if len(f) != 3 {
			return nil, fmt.Errorf("malformed ref update %q", line)
		}
		out = append(out, change{old: f[0], new: f[1], ref: f[2]})
	}
	return out, sc.Err()
}

// approvalOwnership enforces that an approval is written by the principal it
// names. The file name is how the tree records "who approved", so it has to be
// backed by the SSH identity the server resolved, not by anything the pusher
// chose to type.
//
// Every write counts: added, modified, renamed, retyped. Checking only additions
// is not enough, because a file that already exists can simply be edited to name
// a different commit.
func approvalOwnership(g *git.Repo, c change, actor, actorID string, role access.Role, auditPath string, who func(string) string) []string {
	// On the first push the branch has no old commit, so every approval in the
	// tree is new and must be checked. Skipping that would let whoever creates the
	// branch seed approvals in other people's names.
	if c.old == "" || c.old == git.ZeroSHA {
		blobs, err := g.LsTreeR(c.new)
		if err != nil {
			return []string{fmt.Sprintf("requests: cannot verify approvals in this push: %v", err)}
		}
		var problems []string
		for _, b := range blobs {
			if owner := metadata.ApprovalPath(b.Name); owner != "" && owner != actorID {
				problems = append(problems, fmt.Sprintf(
					"requests: %s: %s may not create an approval for %s", b.Name, actor, who(owner)))
			}
		}
		return problems
	}

	status, err := g.DiffStatus(c.old, c.new)
	if err != nil {
		return []string{fmt.Sprintf("requests: cannot verify approvals in this push: %v", err)}
	}
	var problems []string
	for path, st := range status {
		owner := metadata.ApprovalPath(path)
		if owner == "" || owner == actorID {
			continue
		}
		if st == "D" {
			// Removing someone else's approval forges nothing, but it erases their
			// statement. The owner may withdraw; an admin may clean up, because the
			// alternative (force-push) is heavier for a one-line fix. Neither is
			// silent: the admin path is audited.
			if !role.AtLeast(access.Admin) {
				problems = append(problems, fmt.Sprintf(
					"requests: %s: %s may not delete %s's approval; only %s can withdraw it",
					path, actor, who(owner), who(owner)))
			} else {
				auditLine(auditPath, fmt.Sprintf("approval-removed %s by admin %s", path, actor))
			}
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"requests: %s: %s may not add or change %s's approval; only that account can approve",
			path, actor, who(owner)))
	}
	return problems
}

// commentOwnership enforces that a comment is changed or removed by the account
// whose words it is.//
// The author of a comment is a name in a file, and a name is not authentication.
// What makes this check sound is *which* file it reads: the old blob was
// validated when it landed, whereas the new one is whatever the pusher wrote.
// Comparing the old author is also what closes the obvious bypass — editing the
// author field to your own name and the body in the same push.
//
// Three things are deliberately not enforced here:
//
//   - Adding a comment is free. A new file's author is a claim, exactly like an
//     issue's author field, and the push boundary has never pretended otherwise.
//   - Issue files are not covered. They carry shared state — state, labels,
//     assignees — so closing or labelling somebody else's issue is normal triage,
//     and a description can be corrected by any writer, which it already could be.
//   - A request's own file is not covered either, for the same reason: its state,
//     head and base are shared, and updating them is the author's normal edit.
//   - A first push has nothing to compare against, so it is skipped.
func commentOwnership(g *git.Repo, c change, actor, actorID string, role access.Role, auditPath, usersDB string, out io.Writer) []string {
	if c.old == "" || c.old == git.ZeroSHA {
		return nil
	}
	status, err := g.DiffStatus(c.old, c.new)
	if err != nil {
		return []string{fmt.Sprintf("issues: cannot verify comment authorship: %v", err)}
	}
	var problems []string
	// Only open the roster when there is a comment in the push to check.
	var roster *identity.Store
	openRoster := func() *identity.Store {
		if roster != nil || usersDB == "" {
			return roster
		}
		store, err := identity.Open(usersDB)
		if err != nil {
			return nil
		}
		roster = store
		return roster
	}
	defer func() {
		if roster != nil {
			roster.Close()
		}
	}()

	for path, st := range status {
		// An issue comment and a review comment on a change request are the same
		// file shape, so one rule covers both.
		if !metadata.IsIssueCommentPath(path) && !metadata.IsRequestCommentPath(path) {
			continue
		}
		// A rename has no blob at the destination, so its author cannot be
		// established; that is a refusal rather than a pass.
		if st != "M" && st != "D" && st != "R" {
			continue
		}
		raw, err := g.BlobAt(c.old, path)
		if err != nil {
			problems = append(problems, fmt.Sprintf(
				"issues: %s: cannot establish whose comment this is, refusing the push: %v", path, err))
			continue
		}
		author, err := metadata.AuthorOf(raw)
		if err != nil {
			problems = append(problems, fmt.Sprintf(
				"issues: %s: cannot establish whose comment this is, refusing the push: %v", path, err))
			continue
		}
		if ownsAuthor(openRoster(), author, actor, actorID) {
			continue
		}
		verb := "change"
		if st == "D" {
			verb = "delete"
		}
		// An admin may repair a thread — a comment by somebody who has left
		// cannot be fixed by them — but never silently: the override is audited,
		// like a force-push and a release rewrite.
		if role.AtLeast(access.Admin) {
			auditLine(auditPath, fmt.Sprintf("comment-%s %s (author %s) by admin %s", st, path, author, actor))
			reject(out, "admin override, audited: %s %s %s's comment", actor, verb, author)
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"issues: %s: only %s can %s this comment; %s is not that account",
			path, author, verb, actor))
	}
	return problems
}

// ownsAuthor reports whether the name on a file is the pushing account. An
// account name is fixed at creation and never reissued, so the name written into
// a comment stays that account's for as long as the file exists.
//
// Without a roster the name the handshake supplied is all there is, and the
// comparison fails closed.
func ownsAuthor(roster *identity.Store, author, actor, actorID string) bool {
	if roster != nil {
		if id, ok := roster.ResolveID(author); ok {
			return id == actorID
		}
		// ResolveID covers active names; Find also covers retired ones, so an
		// account editing a comment it wrote before it retired still owns it.
		if a, err := roster.Find(author); err == nil {
			return a.ID == actorID
		}
		return false
	}
	return author == actor
}

// touchesWorkflows reports whether this push changes anything under the workflow
// directory, so repositories without CI pay one diff and no more.
func touchesWorkflows(g *git.Repo, c change) (bool, error) {
	if c.old == "" || c.old == git.ZeroSHA {
		blobs, err := g.LsTreeR(c.new)
		if err != nil {
			return false, err
		}
		for _, b := range blobs {
			if strings.HasPrefix(b.Name, ci.Dir+"/") {
				return true, nil
			}
		}
		return false, nil
	}
	status, err := g.DiffStatus(c.old, c.new)
	if err != nil {
		return false, err
	}
	for p := range status {
		if strings.HasPrefix(p, ci.Dir+"/") {
			return true, nil
		}
	}
	return false, nil
}

// repoNameFromDir derives the repository name from the directory git handed the
// hook. It cannot use the path as given: hooks run with GIT_DIR="." (relative to
// the repository), and receive-pack may pass a trailing separator, so a bare
// filepath.Base returns "." for both.
func repoNameFromDir(dir string) string {
	abs, err := filepath.Abs(dir)
	if err != nil {
		abs = dir
	}
	return strings.TrimSuffix(filepath.Base(abs), ".git")
}

// openLabels returns a function rendering account ids as display labels, falling
// back to the id when the roster is unavailable. Display only: nothing is
// authorized by the result.
func openLabels(usersDB string) func(string) string {
	if usersDB == "" {
		return func(accountID string) string { return accountID }
	}
	store, err := identity.Open(usersDB)
	if err != nil {
		return func(accountID string) string { return accountID }
	}
	return store.Label
}

// auditLine is best-effort: failing to write the log must not change policy.
func auditLine(path, line string) {
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s\t%s\n", time.Now().UTC().Format(time.RFC3339), line)
	f.Close()
}

func reject(w io.Writer, format string, args ...any) {
	fmt.Fprintf(w, "vole: "+format+"\n", args...)
}

// PostReceive hands accepted ref updates to the CI queue by writing one file per
// update into the spool directory. It runs after the refs have moved, so what it
// records is what actually landed, and it never fails a push: a spool write that
// does not happen costs a CI run, not a commit.
// PostReceive records what a push changed and queues its CI.
//
// The recording is the push log, and it is the whole of this forge's audit story for an
// ordinary push: attribution is established once, at the boundary (the SSH handshake names
// the account, and pre-receive refuses anything the account may not do), so what is left
// for the instance to do is *write down what it decided*. One line per accepted ref
// update, in the same append-only log as the privileged acts.
//
// It runs here rather than in pre-receive because this is the point at which the refs have
// actually moved: pre-receive returning 0 is a permission, not an event.
//
// Nothing here may fail the push. A push that landed is done, and a full disk must not
// turn it into an error the client reports as a rejected update.
func PostReceive(cfg Config) int {
	repo := repoNameFromDir(cfg.RepoDir)
	actor := strings.TrimSpace(cfg.Actor)
	actorID := strings.TrimSpace(cfg.ActorID)
	if actorID == "" {
		actorID = actor // tolerate callers that only set a name (tests, manual runs)
	}
	who := actor
	if actorID != "" && actorID != actor {
		who = fmt.Sprintf("%s (%s)", actor, actorID)
	}
	if who == "" {
		who = "unknown"
	}
	sc := bufio.NewScanner(cfg.In)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 3 {
			continue
		}
		old, next, ref := fields[0], fields[1], fields[2]
		auditLine(cfg.AuditPath, fmt.Sprintf("push %s %s -> %s by %s in %s",
			ref, shortOrNone(old), shortOrNone(next), who, repo))
		if cfg.SpoolDir == "" {
			continue
		}
		event := runs.Event{
			Repo: repo,
			Ref:  ref,
			Old:  old,
			New:  next,
			At:   time.Now().UTC().Format(time.RFC3339Nano),
		}
		if err := runs.WriteSpool(cfg.SpoolDir, event); err != nil {
			fmt.Fprintf(cfg.Out, "vole: could not queue CI for %s: %v\n", ref, err)
		}
	}
	return 0
}

// shortOrNone renders a sha for the log, naming the two states that are not a commit:
// a ref being created and one being deleted.
func shortOrNone(sha string) string {
	if sha == "" || sha == git.ZeroSHA {
		return "none"
	}
	return format.SHA(sha)
}
