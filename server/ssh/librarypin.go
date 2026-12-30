package ssh

// Scoped cross-repository library pin updates.
//
// A library repository's trusted job may propose a pin bump in a consumer
// repository, but only when the consumer's base branch explicitly declares that
// library and the exact file in .vole/dependencies.yaml. The server creates a
// contributor branch and a change request; it never pushes to a shared branch,
// never lands anything, and never grants broad git access to the consumer. The
// caller still needs its own account to hold the contributor role in the
// consumer, so each repository's ACL and path rules remain authoritative.
//
// The two verbs are:
//
//	vole-library-consumers <library-repo>
//	vole-library-pin-update <library-repo> <consumer-repo> <path> <commit> <title> <closes|->
//
// The update body travels on stdin. The pin update replaces only shared job
// definition uses: pins for that library in the declared path, validates the
// resulting consumer tree, and records one audit line. Proposals are rate-limited
// per account and per library/consumer pair.

import (
	"crypto/sha256"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"rodent.software/vole/ci"
	"rodent.software/vole/core/git"
	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/forge/access"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/audit"
	"rodent.software/vole/metadata"
	"rodent.software/vole/server/hook"
)

const (
	libraryProposalWindow     = 10 * time.Minute
	libraryProposalMaxPair    = 3
	libraryProposalMaxAccount = 20
)

func (s *Server) serveLibraryConsumers(ch Session, argv []string, user string) int {
	if len(argv) != 2 {
		fmt.Fprint(ch, "vole: usage: vole-library-consumers <repository>\n")
		return 129
	}
	library, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(ch, "vole: invalid repository name\n")
		return 129
	}
	libMeta, err := s.cfg.Repos.Meta(library)
	if err != nil {
		fmt.Fprintf(ch, "vole: repository %q not found\n", library)
		return 1
	}
	libACL, err := libMeta.ACL()
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read access rules for %s\n", library)
		return 1
	}
	if !libACL.RoleFor(user).AtLeast(access.Read) {
		fmt.Fprintf(ch, "vole: repository %q not found\n", library)
		return 1
	}
	repos, err := s.cfg.Repos.List()
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot list repositories: %v\n", err)
		return 1
	}
	var lines []string
	for _, m := range repos {
		if m.Name == library {
			continue
		}
		acl, err := m.ACL()
		if err != nil {
			continue
		}
		if !acl.RoleFor(user).AtLeast(access.Read) {
			continue
		}
		deps, _, _, err := readConsumerDependencies(m)
		if err != nil {
			s.cfg.Log.Warn("ssh: skipping an unreadable dependency declaration", "repo", m.Name, "err", err)
			continue
		}
		if deps == nil {
			continue
		}
		for _, p := range deps.PathsFor(library) {
			lines = append(lines, m.Name+"\t"+p)
		}
	}
	sort.Strings(lines)
	for _, line := range lines {
		fmt.Fprintln(ch, line)
	}
	return 0
}

func (s *Server) serveLibraryPinUpdate(ch Session, argv []string, user string) int {
	if len(argv) != 7 {
		fmt.Fprint(ch, "vole: usage: vole-library-pin-update <library-repo> <consumer-repo> <path> <commit> <title> <closes|->\n")
		return 129
	}
	library, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(ch, "vole: invalid library repository name\n")
		return 129
	}
	consumer, ok := repoName(argv[2])
	if !ok {
		fmt.Fprint(ch, "vole: invalid consumer repository name\n")
		return 129
	}
	path := strings.TrimSpace(argv[3])
	newRef := strings.TrimSpace(argv[4])
	title := strings.TrimSpace(argv[5])
	closesRaw := strings.TrimSpace(argv[6])
	if library == consumer {
		fmt.Fprint(ch, "vole: a library cannot propose a dependency update in itself\n")
		return 1
	}
	if err := ci.ValidateLibraryPath(path); err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 129
	}
	if err := ci.ValidateImageRef(newRef); err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 129
	}
	if title == "" {
		fmt.Fprint(ch, "vole: a change request title is required\n")
		return 129
	}
	body, err := io.ReadAll(io.LimitReader(ch, metadata.MaxBodyBytes+1))
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read the change description: %v\n", err)
		return 1
	}
	if len(body) > metadata.MaxBodyBytes {
		fmt.Fprintf(ch, "vole: the change description is larger than %d bytes\n", metadata.MaxBodyBytes)
		return 129
	}
	var closes []string
	if closesRaw != "" && closesRaw != "-" {
		seen := map[string]bool{}
		for _, closeID := range strings.Split(closesRaw, ",") {
			closeID = strings.TrimSpace(closeID)
			if closeID == "" {
				continue
			}
			if !voleid.Valid(closeID) {
				fmt.Fprintf(ch, "vole: closes %q is not a full 26-character issue id in %s\n", closeID, consumer)
				return 129
			}
			if seen[closeID] {
				continue
			}
			seen[closeID] = true
			closes = append(closes, closeID)
		}
		sort.Strings(closes)
	}

	libMeta, err := s.cfg.Repos.Meta(library)
	if err != nil {
		fmt.Fprintf(ch, "vole: repository %q not found\n", library)
		return 1
	}
	libACL, err := libMeta.ACL()
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read access rules for %s\n", library)
		return 1
	}
	if !libACL.RoleFor(user).AtLeast(access.Contribute) {
		fmt.Fprintf(ch, "vole: %s may not propose library updates for %s\n", user, library)
		return 1
	}
	libGit := libMeta.Git()
	resolved, err := libGit.RevParseFull(newRef)
	if err != nil || resolved != newRef {
		fmt.Fprintf(ch, "vole: commit %s does not exist in library %s\n", newRef, library)
		return 1
	}

	consumerMeta, err := s.cfg.Repos.Open(consumer)
	if err != nil {
		fmt.Fprintf(ch, "vole: repository %q not found\n", consumer)
		return 1
	}
	consumerACL, err := consumerMeta.ACL()
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot read access rules for %s\n", consumer)
		return 1
	}
	if !consumerACL.CanOpenRequest(user) {
		fmt.Fprintf(ch, "vole: %s may not open change requests in %s\n", user, consumer)
		return 1
	}
	base := strings.TrimSpace(consumerMeta.DefaultBranch)
	if base == "" {
		base = "main"
	}
	consumerGit := consumerMeta.Git()
	baseTip, err := consumerGit.RevParse("refs/heads/" + base)
	if err != nil || baseTip == "" {
		fmt.Fprintf(ch, "vole: %s has no base branch %s to propose against\n", consumer, base)
		return 1
	}

	deps, _, depFound, err := readConsumerDependencies(consumerMeta)
	if err != nil {
		fmt.Fprintf(ch, "vole: %s: %v\n", consumer, err)
		return 1
	}
	if !depFound {
		fmt.Fprintf(ch, "vole: %s does not declare library dependencies in %s on %s\n", consumer, ci.DependenciesPath, base)
		return 1
	}
	if !deps.Allows(library, path) {
		fmt.Fprintf(ch, "vole: %s does not declare library %s for %s in %s on %s\n",
			consumer, library, path, ci.DependenciesPath, base)
		return 1
	}
	oldContent, err := consumerGit.BlobAt(baseTip, path)
	if err != nil {
		fmt.Fprintf(ch, "vole: %s has no file %s on %s\n", consumer, path, base)
		return 1
	}
	updated, pins, oldRefs, changed, err := ci.UpdateLibraryJobPins(library, newRef, oldContent)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot update %s in %s: %v\n", path, consumer, err)
		return 1
	}
	if !changed {
		fmt.Fprintf(ch, "already up to date: %s pins %s@%s (was %s)\n",
			path, library, newRef, strings.Join(oldRefs, ","))
		return 0
	}
	for _, pinPath := range pins {
		if _, err := libGit.BlobAt(newRef, pinPath); err != nil {
			fmt.Fprintf(ch, "vole: library %s@%s has no %s; refusing to pin a missing definition\n",
				library, newRef, pinPath)
			return 1
		}
	}
	if len(closes) > 0 {
		metaCommit, err := consumerGit.RevParse(metadata.Ref)
		if err != nil || metaCommit == "" {
			fmt.Fprintf(ch, "vole: closes %s, and there is no such issue in %s\n", closes[0], consumer)
			return 1
		}
		for _, closeID := range closes {
			if _, found, err := metadata.LoadIssueAt(consumerGit, metaCommit, closeID); err != nil || !found {
				fmt.Fprintf(ch, "vole: closes %s, and there is no such issue in %s\n", closeID, consumer)
				return 1
			}
		}
	}

	now := time.Now().UTC()
	req, err := metadata.NewRequest(title, string(body), user, base, "", now)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	req.Closes = closes
	if consumerACL.RequiresLinkedIssue() && len(req.Closes) == 0 {
		fmt.Fprintf(ch, "vole: %s requires a linked issue for a new change request; pass --closes <issue>\n", consumer)
		return 1
	}
	branch := libraryProposalBranch(user, library, path, newRef)
	branchRef := "refs/heads/" + branch
	if existing, _ := consumerGit.RevParse(branchRef); existing != "" {
		fmt.Fprintf(ch, "vole: branch %s already exists; a proposal for this commit may already be open\n", branch)
		return 1
	}

	message := fmt.Sprintf("Update %s library pin in %s", library, path)
	newCommit, err := git.CommitFileFrom(consumerGit, baseTip, path, updated, message, user)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot build the update commit: %v\n", err)
		return 1
	}
	if problems := ci.ValidateTree(consumerGit, newCommit); len(problems) > 0 {
		fmt.Fprintf(ch, "vole: updated tree is invalid: %s\n", strings.Join(problems, "; "))
		return 1
	}
	role := consumerACL.EffectiveRole(user, s.cfg.Identity.IsAdmin(user))
	if problems := hook.CheckBranchProposal(hook.Config{
		RepoDir:            consumerMeta.Dir,
		Actor:              user,
		MaxBlobBytes:       s.cfg.MaxBlobBytes,
		MaxRefs:            s.cfg.MaxRefs,
		MaxMetadataEntries: s.cfg.MaxMetadataEntries,
		MaxMetadataBytes:   s.cfg.MaxMetadataBytes,
		MaxRepoBytes:       s.cfg.MaxRepoBytes,
		MaxLFSBytes:        s.cfg.MaxLFSBytes,
		RepoID:             consumerMeta.ID,
		LFS:                s.cfg.LFS,
		Locks:              s.cfg.Locks,
		AuditPath:          s.cfg.AuditPath,
		Out:                ch,
	}, consumerGit, consumerMeta.ID, user, branchRef, "", newCommit, role); len(problems) > 0 {
		fmt.Fprintf(ch, "vole: cannot create branch %s: %s\n", branch, strings.Join(problems, "; "))
		return 1
	}
	if !s.allowLibraryProposal(user, library, consumer, now) {
		fmt.Fprintf(ch, "vole: rate limit: too many library update proposals; wait before trying again\n")
		return 1
	}
	req.Head = newCommit
	req.HeadRef = branch
	if err := audit.Append(s.cfg.AuditPath, audit.Record{
		Action:  "library.propose_update",
		Actor:   user,
		Subject: consumer,
		Detail: fmt.Sprintf("library=%s path=%s to=%s branch=%s request=%s old=%s",
			library, path, newRef, branch, req.ID, strings.Join(oldRefs, ",")),
	}); err != nil {
		fmt.Fprintf(ch, "vole: cannot record the proposal, refusing it: %v\n", err)
		return 1
	}
	ok, err = consumerGit.UpdateRefCAS(branchRef, newCommit, "")
	if err != nil || !ok {
		fmt.Fprintf(ch, "vole: cannot create branch %s: %v\n", branch, err)
		return 1
	}
	if err := metadata.CreateRequest(consumerGit, req, user); err != nil {
		_ = consumerGit.DeleteRef(branchRef)
		fmt.Fprintf(ch, "vole: cannot open the change request: %v\n", err)
		return 1
	}
	fmt.Fprintf(ch, "proposed request %s in %s on branch %s (%s -> %s@%s)\n",
		req.ID, consumer, branch, path, library, newRef)
	return 0
}

// libraryProposalBranch names the contributor branch for one path and target
// commit. The short hash of the declared path keeps two paths for the same
// library and commit distinct while same-path duplicates still find the same
// branch and are refused. The path itself is not embedded because it may be up
// to the maximum library path length.
func libraryProposalBranch(user, library, path, newRef string) string {
	sum := sha256.Sum256([]byte(path))
	return fmt.Sprintf("contrib/%s/library-pin-%s-%s-%x", user, library, newRef[:12], sum[:4])
}

// readConsumerDependencies reads the declaration from the consumer's default
// branch tip, never from a proposed branch. It returns the parsed declaration,
// the raw bytes, whether the file existed, and a parse/read error. A missing
// file is not an error: it simply grants no library update permission.
func readConsumerDependencies(m *repo.Meta) (*ci.Dependencies, string, bool, error) {
	branch := strings.TrimSpace(m.DefaultBranch)
	if branch == "" {
		branch = "main"
	}
	g := m.Git()
	tip, err := g.RevParse("refs/heads/" + branch)
	if err != nil {
		return nil, "", false, err
	}
	if tip == "" {
		return nil, "", false, nil
	}
	// Look the declaration up by walking only the trees that lead to it, then
	// read that one blob with a size bound. Listing every blob in the consumer
	// would read large committed binaries into memory just to find one small
	// declaration.
	root, err := g.LsTree(tip)
	if err != nil {
		return nil, "", false, err
	}
	voleDir, ok := findTreeEntry(root, ".vole")
	if !ok {
		return nil, "", false, nil
	}
	if voleDir.Type != "tree" {
		return nil, "", false, fmt.Errorf(".vole is not a directory")
	}
	voleEntries, err := g.LsTree(voleDir.SHA)
	if err != nil {
		return nil, "", false, err
	}
	depEntry, ok := findTreeEntry(voleEntries, "dependencies.yaml")
	if !ok {
		return nil, "", false, nil
	}
	if depEntry.Type != "blob" {
		return nil, "", false, fmt.Errorf("%s is not a file", ci.DependenciesPath)
	}
	size, err := g.BlobSize(depEntry.SHA)
	if err != nil {
		return nil, "", false, err
	}
	if size > ci.MaxFileBytes {
		return nil, "", false, fmt.Errorf("%s is %d bytes, limit %d", ci.DependenciesPath, size, ci.MaxFileBytes)
	}
	raw, err := g.BlobBySHA(depEntry.SHA)
	if err != nil {
		return nil, "", false, err
	}
	if len(raw) > ci.MaxFileBytes {
		return nil, "", false, fmt.Errorf("%s is %d bytes, limit %d", ci.DependenciesPath, len(raw), ci.MaxFileBytes)
	}
	deps, problems := ci.ParseDependencies(ci.DependenciesPath, string(raw))
	if len(problems) > 0 {
		return nil, string(raw), true, fmt.Errorf("%s", strings.Join(problems, "; "))
	}
	return deps, string(raw), true, nil
}

func findTreeEntry(entries []git.Entry, name string) (git.Entry, bool) {
	for _, e := range entries {
		if e.Name == name {
			return e, true
		}
	}
	return git.Entry{}, false
}

// allowLibraryProposal applies the in-memory fixed windows. Vole serves one
// process per instance, so this bounds a runaway job without adding a schema to
// the database; a restart clears the counters, which is acceptable for a
// cooperation limit rather than an authorization rule.
func (s *Server) allowLibraryProposal(actor, library, consumer string, now time.Time) bool {
	key := func(parts ...string) string { return strings.Join(parts, "\x00") }
	pairKey := key("pair", actor, library, consumer)
	accountKey := key("account", actor)
	s.proposalMu.Lock()
	defer s.proposalMu.Unlock()
	if s.proposals == nil {
		s.proposals = map[string][]time.Time{}
	}
	cutoff := now.Add(-libraryProposalWindow)
	prune := func(k string) []time.Time {
		list := s.proposals[k]
		i := 0
		for i < len(list) && !list[i].After(cutoff) {
			i++
		}
		list = append([]time.Time(nil), list[i:]...)
		if len(list) == 0 {
			delete(s.proposals, k)
		} else {
			s.proposals[k] = list
		}
		return list
	}
	pair := prune(pairKey)
	if len(pair) >= libraryProposalMaxPair {
		return false
	}
	account := prune(accountKey)
	if len(account) >= libraryProposalMaxAccount {
		return false
	}
	s.proposals[pairKey] = append(pair, now)
	s.proposals[accountKey] = append(account, now)
	return true
}
