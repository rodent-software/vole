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

	"rodent.software/vole/ci"
	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/channel"
	"rodent.software/vole/forge/identity"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/landing"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/forge/workflows"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

type Config struct {
	RepoDir string
	Actor   string
	// KeyID is the fingerprint the session authenticated with. It is not the account:
	// it is what tells a run credential apart from the account's own key, because a
	// credential may write less than the account it acts as.
	KeyID        string
	MaxBlobBytes int64
	// PagesRef is the branch the instance serves a repository site from. A runner
	// role may publish it; empty means the instance default, "pages".
	PagesRef string
	// InstanceDB, when set, is the instance database, read here for access rules,
	// account standing and file locks. Attribution itself is the Actor name
	// resolved at the handshake.
	InstanceDB string
	// SpoolDir receives one file per accepted ref update, for the CI queue.
	SpoolDir string
	// RunsDB is the database holding the run queue. In an instance it is the
	// same file as InstanceDB; the separate field keeps tests and the post-receive
	// hook able to point at a queue without opening the whole instance.
	RunsDB string
	// LFS is the object store, read here so a pointer that names an object the
	// server does not have fails the push that introduced it.
	LFS *lfs.Store
	// LFSWarnBytes flags binaries committed straight into git above this size.
	// Zero disables the warning.
	LFSWarnBytes int64
	// Locks, when set, lets CheckBranchProposal apply the same path-lock rules to a
	// branch a server-side operation creates without git-receive-pack. PreReceive
	// opens its own reader from InstanceDB and ignores this field.
	Locks *lfs.LockStore
	// Quota bounds for this repository. Zero disables the check, which is what a
	// test or an offline command wants; the instance always sets them.
	MaxRefs            int
	MaxMetadataEntries int
	MaxMetadataBytes   int64
	MaxRepoBytes       int64
	MaxLFSBytes        int64
	// RepoID is the repository's stable id, which is how the LFS store keys its
	// links. Empty disables the LFS quota.
	RepoID string
	// IndexDB, with RepoID, lets post-receive bring the read model up to the
	// branch the push left behind, so the next page does not apply the delta.
	// Empty disables the refresh.
	IndexDB string
	// AuditPath receives lines about privileged metadata operations. When it is
	// empty or unwritable, an override is refused and an ordinary push is answered
	// with a warning: the refs have already moved by the time post-receive runs.
	AuditPath string
	Out       io.Writer
	In        io.Reader
}

type change struct {
	old, new, ref string
}

// pageRef is the full ref a site is served from. An instance that configures no
// pages_ref serves "pages", which is the config default.
func pageRef(pagesRef string) string {
	if p := strings.TrimSpace(pagesRef); p != "" {
		return "refs/heads/" + p
	}
	return "refs/heads/pages"
}

// onlyPages reports whether every ref in a push is the site branch. An empty push
// is not a site publish.
func onlyPages(changes []change, pagesRef string) bool {
	if len(changes) == 0 {
		return false
	}
	want := pageRef(pagesRef)
	for _, c := range changes {
		if c.ref != want {
			return false
		}
	}
	return true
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
		chanStore *channel.Store
		err       error
	)
	if cfg.InstanceDB != "" {
		acls, err = access.OpenReader(cfg.InstanceDB)
		if err != nil {
			reject(cfg.Out, "cannot open the access rules: %v", err)
			return 1
		}
		defer acls.Close()
		// The push gate runs as a separate process, so it opens the instance
		// database itself to learn the actor's instance-wide role. Without this the
		// hook would enforce only repository entries and silently ignore an
		// invitation that granted contribute everywhere. Every handle the hook opens
		// is read-only: a push is a check, never a schema change.
		ident, err := identity.OpenReader(cfg.InstanceDB)
		if err != nil {
			reject(cfg.Out, "cannot open the roster: %v", err)
			return 1
		}
		defer ident.Close()
		acls.InstanceRole = ident.InstanceRole
		// An entry outlives the account: a retired
		// approver or runner must not keep satisfying this gate.
		acls.Active = ident.Active
		acls.Bot = ident.IsBot
		// The lock table shares that database, so the push path learns what is held
		// without a second endpoint and without the client's cooperation.
		lockTable, err = lfs.OpenLocksReader(cfg.InstanceDB)
		if err != nil {
			reject(cfg.Out, "cannot open the lock table: %v", err)
			return 1
		}
		defer lockTable.Close()
		// Channels share that database and decide whether a release may change, so
		// the push path reads them at the same single point as the rest of the gate.
		chanStore, err = channel.OpenReader(cfg.InstanceDB)
		if err != nil {
			reject(cfg.Out, "cannot open the channel table: %v", err)
			return 1
		}
		defer chanStore.Close()
	}
	// GIT_DIR may be "." — that is what git hands a hook — so the directory is made
	// absolute before anything is derived from it.
	dir, err := filepath.Abs(cfg.RepoDir)
	if err != nil {
		reject(cfg.Out, "cannot resolve %s: %v", cfg.RepoDir, err)
		return 1
	}
	repos := repo.New(filepath.Dir(dir), "", acls)
	m, mErr := repos.Open(repoNameFromDir(dir))
	if mErr != nil {
		reject(cfg.Out, "cannot open %s: %v", dir, mErr)
		return 1
	}
	a, err := m.ACL()
	if err != nil {
		reject(cfg.Out, "cannot read repository access rules: %v", err)
		return 1
	}

	// The account name is the authorization identity: it comes from the SSH key
	// the server resolved, never from the client, and every ACL entry, approval
	// and record is keyed by it.
	actor := strings.TrimSpace(cfg.Actor)
	if actor == "" {
		reject(cfg.Out, "pushes must be authenticated; no user was supplied")
		return 1
	}

	role := a.RoleFor(actor)

	// A session opened with a run credential acts for one job, in one repository,
	// until that job ends. The role is still the account's and the per-path rules below
	// are the same ones a key gets; what the credential adds is the binding: this
	// repository, and no other.
	if keyID := strings.TrimSpace(cfg.KeyID); keyID != "" {
		found, err := lookupRunCredential(cfg, keyID)
		if err != nil {
			reject(cfg.Out, "cannot read this job's credential: %v", err)
			return 1
		}
		if found != nil {
			switch {
			case found.Account != actor:
				reject(cfg.Out, "this job's credential is for %s, not %s", found.Account, actor)
				return 1
			case found.Repo != m.Name:
				reject(cfg.Out, "this job's credential is for %s, not %s", found.Repo, m.Name)
				return 1
			}
		}
	}

	changes, err := readChanges(cfg.In)
	if err != nil {
		reject(cfg.Out, "cannot read ref updates: %v", err)
		return 1
	}
	if len(changes) == 0 {
		return 0
	}

	// A contributor may push its own namespace, and a runner adds the site branch to
	// that. Everything else is a maintainer's write. The role gate is asked once for
	// the whole push; the per-ref rule below answers which refs the role may move.
	if !role.AtLeast(access.Contribute) {
		if onlyPages(changes, cfg.PagesRef) {
			reject(cfg.Out, "%s does not have the runner role for %s, so it cannot publish %s (role: %s); "+
				"grant it with `vole admin acl set-role %s %s runner`, or give it maintain access",
				actor, m.Name, pageRef(cfg.PagesRef), role, m.Name, actor)
		} else {
			reject(cfg.Out, "%s does not have maintainer, runner, or contributor access to %s (role: %s)", actor, m.Name, role)
		}
		return 1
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
	// Quotas are checked once, against the repository this push would leave, and
	// before any per-ref work: a push that cannot be accepted should say so in one
	// line rather than after a page of review findings.
	problems := quotaProblems(cfg, g, changes)
	// Which channels name a tag decides whether that release may change. One
	// closure serves every ref in the push, and an unreadable table refuses the
	// change rather than letting it through.
	channels := func(tag string) ([]string, error) {
		if chanStore == nil || cfg.RepoID == "" {
			return nil, nil
		}
		return chanStore.ForTag(cfg.RepoID, tag)
	}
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
		// owner without a lookup and no rename can strand a branch. A runner may
		// also publish the site ref, which is the one branch the instance names.
		// Everything else — shared branches and tags — belongs to maintain or admin
		// access. The check is here rather than at the role gate because the gate
		// only knows that the account may push something.
		site := pageRef(cfg.PagesRef)
		if !role.AtLeast(access.Maintain) && !access.IsContributorRef(actor, c.ref) &&
			c.ref != metadata.Ref && (!role.AtLeast(access.Runner) || c.ref != site) {
			if role.AtLeast(access.Runner) {
				problems = append(problems, fmt.Sprintf(
					"%s: the runner role may push its contrib branches, the issues branch, and %s (role: %s)",
					c.ref, site, role))
			} else {
				problems = append(problems, fmt.Sprintf(
					"%s: the contributor role may only push branches under %s and the issues branch (role: %s)",
					c.ref, access.ContributorBranchPrefix(actor), role))
			}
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
					// A rewrite is allowed, but only on the record: an override that
					// cannot be written is refused, which is the whole value of it.
					if err := auditLine(cfg.AuditPath, audit.Record{
						Action:  "push.force",
						Actor:   actor,
						Subject: m.Name,
						Detail:  fmt.Sprintf("%s %s -> %s", c.ref, format.SHA(c.old), format.SHA(c.new)),
					}); err != nil {
						problems = append(problems, fmt.Sprintf(
							"%s: cannot record the forced push, refusing it: %v", c.ref, err))
					}
				case role == access.Contribute && access.IsContributorRef(actor, c.ref):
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
			} else if lockProblems, err := lockedPathFindings(g, c, held, actor); err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot check locks: %v", c.ref, err))
			} else if len(lockProblems) > 0 {
				if role.AtLeast(access.Admin) {
					for _, p := range lockProblems {
						if err := auditLine(cfg.AuditPath, audit.Record{
							Action:  "lock.override",
							Actor:   actor,
							Subject: m.Name,
							Detail:  c.ref + ": " + p,
						}); err != nil {
							problems = append(problems, fmt.Sprintf(
								"%s: cannot record the lock override, refusing it: %v", c.ref, err))
							continue
						}
						reject(cfg.Out, "admin override, audited: %s", p)
					}
				} else {
					problems = append(problems, lockProblems...)
				}
			}
		}

		// A release may be edited, but not while a channel serves it: the channel is
		// the stable URL, and its record pins this tag object. This sits with the
		// integrity checks rather than with the review gate, because a channel that
		// silently served different bytes would have been a broken promise no matter
		// who pushed it — but an admin may override, audited, since a release a
		// maintainer cannot move out from under a channel is still a release nobody
		// can repair.
		if relProblems := releaseFindings(g, c, channels); len(relProblems) > 0 {
			if role.AtLeast(access.Admin) {
				for _, p := range relProblems {
					if err := auditLine(cfg.AuditPath, audit.Record{
						Action:  "release.rewrite",
						Actor:   actor,
						Subject: m.Name,
						Detail:  c.ref + ": " + p,
					}); err != nil {
						problems = append(problems, fmt.Sprintf(
							"%s: cannot record the release rewrite, refusing it: %v", c.ref, err))
						continue
					}
					reject(cfg.Out, "admin override, audited: %s", p)
				}
			} else {
				problems = append(problems, relProblems...)
			}
		}

		// The gate a push meets is the same one a server-side merge meets, so it is
		// asked here in the same function the merge operation calls
		// (forge/landing). An unprotected ref needs nothing; an admin keeps the bypass
		// it always had; everyone else needs an approved request naming this exact
		// commit, with the required checks passing.
		if a.IsProtected(c.ref) {
			branch := strings.TrimPrefix(c.ref, "refs/heads/")
			merge, gateErr := landing.Gate{
				Repo: g, Name: repoNameFromDir(cfg.RepoDir),
				Runs: openRuns(cfg.RunsDB),
				ACL:  a, Actor: actor, Role: role,
				Images: workflows.Resolver{Repos: repos},
			}.Check(branch, c.new, c.old)
			if gateErr != nil {
				problems = append(problems, gateErr.Error())
				continue
			}
			if merge != nil {
				// The landing itself is in the repository's history, so a log that
				// cannot be written is reported rather than turned into a refusal.
				detail := fmt.Sprintf("%s via request %s (head %s) approved by %s",
					c.ref, merge.Request.ID, format.SHA(merge.Request.Head), strings.Join(merge.Approvers, ","))
				if len(merge.PathRules) > 0 {
					detail += " under path rules " + strings.Join(merge.PathRules, ",")
				}
				if err := auditLine(cfg.AuditPath, audit.Record{
					Action:  "merge",
					Actor:   actor,
					Subject: m.Name,
					Detail:  detail,
				}); err != nil {
					reject(cfg.Out, "audit log write failed: %v", err)
				}
			}
		}
		// The issues branch is user-authored content, so it is validated at the
		// boundary: bad data never reaches the tree the web reads.
		if c.ref == metadata.Ref && c.new != git.ZeroSHA {
			for _, prob := range metadata.ValidateIssues(g, c.new) {
				problems = append(problems, "issues: "+prob)
			}
			for _, prob := range metadata.ValidateRequests(g, c.new) {
				problems = append(problems, "requests: "+prob)
			}
			// The repository may require a linked issue when a request is opened.
			// Check only the requests this push adds: existing requests keep their
			// history when the policy is turned on, and an edit to one is not a new
			// opening. The browser writes metadata directly, so it makes the same
			// check in CreateChangeRequest.
			if a.RequiresLinkedIssue() {
				added, err := metadata.NewRequests(g, c.old, c.new)
				if err != nil {
					problems = append(problems, "requests: cannot check the linked-issue rule: "+err.Error())
				} else {
					for _, req := range added {
						if len(req.Closes) == 0 {
							problems = append(problems, fmt.Sprintf(
								"requests: %s: opening a change request here requires at least one linked issue (use --closes <issue>)", req.ID))
						}
					}
				}
			}
			// An approval is a statement about the actor's own review, so the file
			// name must be the actor's account name. Without this, anyone with write
			// access could commit approvals/<someone-else>.json and approve on their
			// behalf.
			problems = append(problems, approvalOwnership(g, c, actor, role, cfg.AuditPath, m.Name)...)
			// A comment is somebody's own words, so changing or deleting it is
			// theirs too — checked against the author on the *old* blob, which is
			// the one that was validated when it landed.
			problems = append(problems, commentOwnership(g, c, actor, role, cfg.AuditPath, cfg.Out, m.Name)...)
			// What this push may write there is the account's capabilities, per path.
			// The browser applies the same rules one action at a time, and the two
			// transports have to keep offering the same account the same things.
			problems = append(problems, writableMetadata(g, c, a, actor)...)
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
func approvalOwnership(g *git.Repo, c change, actor string, role access.Role, auditPath, repoName string) []string {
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
			if owner := metadata.ApprovalPath(b.Name); owner != "" && owner != actor {
				problems = append(problems, fmt.Sprintf(
					"requests: %s: %s may not create an approval for %s", b.Name, actor, owner))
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
		if owner == "" || owner == actor {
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
					path, actor, owner, owner))
			} else if err := auditLine(auditPath, audit.Record{
				Action:  "approval.remove",
				Actor:   actor,
				Subject: repoName,
				Detail:  path,
			}); err != nil {
				problems = append(problems, fmt.Sprintf(
					"requests: %s: cannot record the removal of an approval, refusing the push: %v", path, err))
			}
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"requests: %s: %s may not add or change %s's approval; only that account can approve",
			path, actor, owner))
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
func commentOwnership(g *git.Repo, c change, actor string, role access.Role, auditPath string, out io.Writer, repoName string) []string {
	if c.old == "" || c.old == git.ZeroSHA {
		return nil
	}
	status, err := g.DiffStatus(c.old, c.new)
	if err != nil {
		return []string{fmt.Sprintf("issues: cannot verify comment authorship: %v", err)}
	}
	var problems []string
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
		if author == actor {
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
			action := "comment.change"
			if st == "D" {
				action = "comment.delete"
			}
			if err := auditLine(auditPath, audit.Record{
				Action:  action,
				Actor:   actor,
				Subject: repoName,
				Detail:  fmt.Sprintf("%s (author %s)", path, author),
			}); err != nil {
				problems = append(problems, fmt.Sprintf(
					"issues: %s: cannot record the override, refusing the push: %v", path, err))
				continue
			}
			reject(out, "admin override, audited: %s %s %s's comment", actor, verb, author)
			continue
		}
		problems = append(problems, fmt.Sprintf(
			"issues: %s: only %s can %s this comment; %s is not that account",
			path, author, verb, actor))
	}
	return problems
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
			if strings.HasPrefix(b.Name, ci.Dir+"/") || strings.HasPrefix(b.Name, ci.JobDefinitionDir+"/") ||
				b.Name == ci.DependenciesPath {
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
		if strings.HasPrefix(p, ci.Dir+"/") || strings.HasPrefix(p, ci.JobDefinitionDir+"/") ||
			p == ci.DependenciesPath {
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

// auditLine is best-effort: failing to write the log must not change policy.
// auditLine appends one record. Pre-receive treats an error as a refusal, because
// the alternative is an override that happened and cannot be found; post-receive
// reports it on the pusher's terminal, because the refs have already moved.
func auditLine(path string, r audit.Record) error {
	return audit.Append(path, r)
}

func reject(w io.Writer, format string, args ...any) {
	fmt.Fprintf(w, "vole: "+format+"\n", args...)
}

// CheckBranchProposal applies the pre-receive checks that do not depend on the
// caller's role namespace to a branch a server-side operation is about to
// create: repository quotas, object size, and LFS path locks. Access, review,
// and branch-naming rules remain the caller's responsibility. The returned
// messages are refusals; an empty result means the ref may be published.
//
// old is the ref's current value; pass "" or git.ZeroSHA when creating a new
// branch. role controls the audited admin lock override, exactly as PreReceive
// does.
func CheckBranchProposal(cfg Config, g *git.Repo, repoID, actor, ref, old, newRef string, role access.Role) []string {
	if cfg.Out == nil {
		cfg.Out = io.Discard
	}
	if old == "" {
		old = git.ZeroSHA
	}
	c := change{old: old, new: newRef, ref: ref}
	changes := []change{c}
	var problems []string
	problems = append(problems, quotaProblems(cfg, g, changes)...)
	if cfg.MaxBlobBytes > 0 && newRef != "" && newRef != git.ZeroSHA {
		overs, err := oversizedBlobs(g, c, cfg.MaxBlobBytes)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: cannot check object sizes: %v", ref, err))
		} else {
			problems = append(problems, overs...)
		}
	}
	if cfg.Locks != nil {
		held, err := cfg.Locks.Paths(repoID)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: cannot read the lock table: %v", ref, err))
		} else if lockProblems, err := lockedPathFindings(g, c, held, actor); err != nil {
			problems = append(problems, fmt.Sprintf("%s: cannot check locks: %v", ref, err))
		} else if len(lockProblems) > 0 {
			if role.AtLeast(access.Admin) {
				for _, p := range lockProblems {
					if err := auditLine(cfg.AuditPath, audit.Record{
						Action:  "lock.override",
						Actor:   actor,
						Subject: repoNameFromDir(cfg.RepoDir),
						Detail:  ref + ": " + p,
					}); err != nil {
						problems = append(problems, fmt.Sprintf(
							"%s: cannot record the lock override, refusing it: %v", ref, err))
						continue
					}
					reject(cfg.Out, "admin override, audited: %s", p)
				}
			} else {
				problems = append(problems, lockProblems...)
			}
		}
	}
	return problems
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
	if cfg.Out == nil {
		cfg.Out = io.Discard
	}
	repo := repoNameFromDir(cfg.RepoDir)
	actor := strings.TrimSpace(cfg.Actor)
	who := actor
	if who == "" {
		who = "unknown"
	}
	following := openFollower(cfg)
	defer following.close()
	sc := bufio.NewScanner(cfg.In)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) != 3 {
			continue
		}
		old, next, ref := fields[0], fields[1], fields[2]
		if err := auditLine(cfg.AuditPath, audit.Record{
			Action:  "push",
			Actor:   who,
			Subject: repo,
			Detail:  fmt.Sprintf("%s %s -> %s", ref, shortOrNone(old), shortOrNone(next)),
		}); err != nil {
			// The update landed before this process ran, so the only honest report
			// is on the pusher's terminal; failing the hook would make the client
			// re-send something that already worked.
			fmt.Fprintf(cfg.Out, "vole: audit log write failed: %v\n", err)
		}
		// A change request opened from a branch follows it: the push that just moved
		// the ref moves the request's head in the same breath. It runs here, after the
		// ref update, because the new tip is the event; pre-receive could only guess.
		// Nothing about this may fail the push, and a sync that does not happen leaves
		// the previous (already reviewed) head in place rather than approving new work.
		//
		// A branch no open request follows is the common case by a long way, and the
		// answer is one indexed row: leaving it out of this block would make every
		// push read the metadata branch and queue behind every comment.
		if strings.HasPrefix(ref, "refs/heads/") && ref != metadata.Ref &&
			next != "" && next != git.ZeroSHA && actor != "" {
			branch := strings.TrimPrefix(ref, "refs/heads/")
			if following.follows(branch) {
				n, err := metadata.SyncBranchHead(git.Open(cfg.RepoDir), branch, next, actor)
				switch {
				case err != nil:
					fmt.Fprintf(cfg.Out, "vole: could not move requests following %s: %v\n", branch, err)
				case n > 0:
					if err := auditLine(cfg.AuditPath, audit.Record{
						Action:  "request.follow",
						Actor:   actor,
						Subject: repo,
						Detail:  fmt.Sprintf("%s -> %s (%d request(s))", ref, shortOrNone(next), n),
					}); err != nil {
						fmt.Fprintf(cfg.Out, "vole: audit log write failed: %v\n", err)
					}
				}
			}
		}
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
	if err := RefreshIndex(cfg); err != nil {
		fmt.Fprintf(cfg.Out, "vole: could not refresh the index: %v\n", err)
	}
	return 0
}

// RefreshIndex brings the derived rows up to the metadata branch the push left
// behind. It runs in post-receive, after the ref update and after a followed
// request's head has moved, so a page or a search finds the work already applied.
//
// A failure is reported and ignored: the refs have moved and the push cannot be
// failed now, and the next read still checks the branch and repairs the rows.
func RefreshIndex(cfg Config) error {
	if cfg.IndexDB == "" || cfg.RepoID == "" {
		return nil
	}
	store, err := index.Open(cfg.IndexDB)
	if err != nil {
		return err
	}
	defer store.Close()
	m := &repo.Meta{ID: cfg.RepoID, Dir: cfg.RepoDir}
	if err := store.Ensure(m); err != nil {
		return err
	}
	// A tag is a ref, not metadata: no metadata commit announces a release, so
	// the feed's release events are refreshed from the refs on every push.
	if err := store.RefreshTags(m); err != nil {
		return err
	}
	// The default branch tip, its tree and its newest commits are what the
	// landing and overview pages show. RefreshHead compares the tip first, so a
	// metadata or tag push does not walk the tree or the history.
	_, err = store.RefreshHead(m)
	return err
}

// requestsFollow reports whether any open change request follows branch, which is
// the question post-receive asks before it reads the metadata branch to move a
// request's head.
//
// Every doubt answers yes. A missing, unreadable, or stale index means the caller
// does the work, because skipping the sync leaves a request naming an old head and
// nothing repairs that afterwards; doing it unnecessarily costs one metadata commit
// that changes nothing.
type follower struct {
	cfg   Config
	store *index.Store
	tried bool
}

// openFollower prepares the question a push asks once per branch it moved. The index
// is opened at most once for the whole push, and not at all for a push that touched
// no branch.
func openFollower(cfg Config) *follower { return &follower{cfg: cfg} }

func (f *follower) follows(branch string) bool {
	if f.cfg.IndexDB == "" || f.cfg.RepoID == "" {
		return true
	}
	if !f.tried {
		f.tried = true
		if store, err := index.Open(f.cfg.IndexDB); err == nil {
			f.store = store
		}
	}
	if f.store == nil {
		return true
	}
	m := &repo.Meta{ID: f.cfg.RepoID, Dir: f.cfg.RepoDir}
	follows, ok, err := f.store.RequestsFollowing(m, branch)
	if err != nil || !ok {
		return true
	}
	return follows
}

func (f *follower) close() {
	if f.store != nil {
		_ = f.store.Close()
	}
}

// shortOrNone renders a sha for the log, naming the two states that are not a commit:
// a ref being created and one being deleted.
func shortOrNone(sha string) string {
	if sha == "" || sha == git.ZeroSHA {
		return "none"
	}
	return format.SHA(sha)
}

// openRuns opens the run queue for one gate check. The pre-receive hook is a
// process that answers one push and exits, so the store is opened per check and not
// closed: the close would come after the answer, and the process ends there anyway.
// The server, which is long-lived, passes its own open handle instead.
//
// The handle is read-only. A push asks the queue which checks passed; it must not
// create a schema or rebuild an index inside the push it is deciding.
func openRuns(path string) func() (*runs.Store, error) {
	if path == "" {
		return nil
	}
	return func() (*runs.Store, error) { return runs.OpenReader(path) }
}
