package hook

// Quotas. A repository is a place several people write to, and every one of them
// can choose how much: a contributor can add branches in their own namespace, any
// writer can add issues and comments, and a maintainer can add tags. Without a
// bound, one account can make every anonymous page read slowly or fill the disk,
// and the instance's only answer is an admin deleting things by hand.
//
// The checks run in pre-receive, where a refusal moves no refs. They are counts at
// the *new* tip, so they describe the repository the push would leave behind, not
// the one it found. The one thing that cannot be seen here is bytes still in the
// quarantine; that is why a push is also bounded by receive_max_bytes, and why the
// size check refuses a repository that is already over its cap: growth is bounded
// by the cap plus one permitted push.

import (
	"fmt"
	"strings"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/metadata"
)

// quotaProblems reports every limit this push would break. An empty result means
// the push is inside every quota.
func quotaProblems(cfg Config, g *git.Repo, changes []change) []string {
	var problems []string

	if cfg.MaxRefs > 0 {
		if n, err := refsAfter(g, changes); err != nil {
			problems = append(problems, fmt.Sprintf("cannot count refs to check the repository quota: %v", err))
		} else if n > cfg.MaxRefs {
			problems = append(problems, fmt.Sprintf(
				"this push would leave %d branches and tags, over the limit of %d; delete some or raise repo_max_refs",
				n, cfg.MaxRefs))
		}
	}

	if cfg.MaxMetadataEntries > 0 || cfg.MaxMetadataBytes > 0 {
		if tip := metadataAfter(changes); tip != "" {
			entries, bytes, err := metadataSize(g, tip)
			if err != nil {
				problems = append(problems, fmt.Sprintf("cannot measure the metadata branch to check its quota: %v", err))
			} else {
				if cfg.MaxMetadataEntries > 0 && entries > cfg.MaxMetadataEntries {
					problems = append(problems, fmt.Sprintf(
						"%s would hold %d issues, requests, runs and releases, over the limit of %d; raise repo_max_metadata_entries or remove some",
						metadata.Ref, entries, cfg.MaxMetadataEntries))
				}
				if cfg.MaxMetadataBytes > 0 && bytes > cfg.MaxMetadataBytes {
					problems = append(problems, fmt.Sprintf(
						"%s would hold %s, over the limit of %s; raise repo_max_metadata_bytes or remove some",
						metadata.Ref, format.Bytes(bytes), format.Bytes(cfg.MaxMetadataBytes)))
				}
			}
		}
	}

	if cfg.MaxRepoBytes > 0 {
		if used, err := g.DiskUsage(); err != nil {
			problems = append(problems, fmt.Sprintf("cannot measure the repository to check its quota: %v", err))
		} else if used > cfg.MaxRepoBytes {
			problems = append(problems, fmt.Sprintf(
				"this repository holds %s, over the limit of %s; an admin can run `vole admin gc` or raise repo_max_bytes",
				format.Bytes(used), format.Bytes(cfg.MaxRepoBytes)))
		}
	}

	if cfg.MaxLFSBytes > 0 && cfg.LFS != nil && cfg.RepoID != "" {
		if used, err := lfsUsage(cfg.LFS, cfg.RepoID); err != nil {
			problems = append(problems, fmt.Sprintf("cannot measure the object store to check its quota: %v", err))
		} else if used > cfg.MaxLFSBytes {
			problems = append(problems, fmt.Sprintf(
				"this repository's LFS objects, logs and artifacts take %s, over the limit of %s; raise repo_max_lfs_bytes or remove some",
				format.Bytes(used), format.Bytes(cfg.MaxLFSBytes)))
		}
	}

	return problems
}

// refsAfter is the number of branches and tags the repository would hold if this
// push landed: what is there now, plus the refs the push creates, minus the ones it
// deletes. Pre-receive sees the refs as they were, so the change list is what makes
// the number describe the outcome.
func refsAfter(g *git.Repo, changes []change) (int, error) {
	now, err := g.RefCount()
	if err != nil {
		return 0, err
	}
	for _, c := range changes {
		if !strings.HasPrefix(c.ref, "refs/heads/") && !strings.HasPrefix(c.ref, "refs/tags/") {
			continue
		}
		switch {
		case c.old == "" || c.old == git.ZeroSHA:
			if c.new != "" && c.new != git.ZeroSHA {
				now++
			}
		case c.new == "" || c.new == git.ZeroSHA:
			if now > 0 {
				now--
			}
		}
	}
	return now, nil
}

// metadataAfter is the metadata tip the push would leave, or "" when it does not
// touch that branch (or deletes it).
func metadataAfter(changes []change) string {
	for _, c := range changes {
		if c.ref == metadata.Ref && c.new != "" && c.new != git.ZeroSHA {
			return c.new
		}
	}
	return ""
}

// metadataSize counts what a page load on a repository has to parse: every issue,
// request, comment and approval file, and their bytes.
func metadataSize(g *git.Repo, tip string) (entries int, bytes int64, err error) {
	es, err := g.LsTreeSizes(tip)
	if err != nil {
		return 0, 0, err
	}
	for _, e := range es {
		if e.Type != "blob" {
			continue
		}
		// Everything the metadata branch carries as a document: issues and their
		// comments, requests with approvals and comments, and the run and release
		// records a runner or a maintainer adds. These are what a page load parses.
		for _, dir := range []string{
			metadata.IssuesDir, metadata.RequestsDir, metadata.RunsDir, metadata.ReleasesDir,
		} {
			if strings.HasPrefix(e.Name, dir+"/") {
				entries++
				bytes += e.Size
				break
			}
		}
	}
	return entries, bytes, nil
}

func lfsUsage(store lfsStore, repoID string) (int64, error) {
	var total int64
	err := store.RepoWalk(repoID, func(_ string, size int64) error {
		total += size
		return nil
	})
	return total, err
}

// lfsStore is the part of the object store the quota check needs. It is an
// interface so a test can answer without a directory.
type lfsStore interface {
	RepoWalk(repo string, fn func(oid string, size int64) error) error
}
