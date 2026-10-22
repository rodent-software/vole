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

	"github.com/rodent-software/vole/internal/acl"
	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/issues"
	"github.com/rodent-software/vole/internal/repo"
)

type Config struct {
	RepoDir      string
	Actor        string
	MaxBlobBytes int64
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
	m := &repo.Meta{Name: filepath.Base(cfg.RepoDir), Dir: cfg.RepoDir}
	a, err := m.ACL()
	if err != nil {
		reject(cfg.Out, "cannot read repository access rules: %v", err)
		return 1
	}

	actor := strings.TrimSpace(cfg.Actor)
	if actor == "" {
		reject(cfg.Out, "pushes must be authenticated; no user was supplied")
		return 1
	}
	role := a.RoleFor(actor)
	if !role.AtLeast(acl.Write) {
		reject(cfg.Out, "%s does not have write access to %s (role: %s)", actor, m.Name, role)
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

	g := gitx.Open(cfg.RepoDir)
	var problems []string
	for _, c := range changes {
		// Metadata refs belong to the server. Letting a client write refs/vole/*
		// would let them grant themselves access by pushing a new acl.json.
		if strings.HasPrefix(c.ref, "refs/vole/") {
			problems = append(problems, fmt.Sprintf(
				"%s is server-owned and cannot be pushed to", c.ref))
			continue
		}
		if !strings.HasPrefix(c.ref, "refs/heads/") && !strings.HasPrefix(c.ref, "refs/tags/") {
			problems = append(problems, fmt.Sprintf(
				"%s: only refs/heads/* and refs/tags/* may be pushed", c.ref))
			continue
		}
		// The metadata branch is append-only in shape: linear history, no merge
		// commits. A merge node in metadata says nothing and makes the log harder
		// to read than the change it describes.
		if c.ref == issues.Ref {
			if merges, err := g.CountMerges(c.old, c.new); err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot check history shape: %v", c.ref, err))
			} else if merges > 0 {
				problems = append(problems, fmt.Sprintf(
					"%s: metadata must have linear history (%d merge commit(s) would be added); rebase instead of merging", c.ref, merges))
			}
		}

		// A rewrite of the metadata branch is allowed, because discussion content
		// sometimes has to be redacted, but only by an admin and never silently.
		if c.old != "" && c.old != gitx.ZeroSHA && c.new != gitx.ZeroSHA {
			ff, err := g.IsAncestor(c.old, c.new)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot check fast-forward: %v", c.ref, err))
			} else if !ff {
				if !role.AtLeast(acl.Admin) {
					problems = append(problems, fmt.Sprintf(
						"%s: rewriting history requires admin access; %s is %s", c.ref, actor, role))
				} else {
					auditLine(cfg.AuditPath, fmt.Sprintf("force-push %s %s -> %s by %s in %s",
						c.ref, short(c.old), short(c.new), actor, m.Name))
				}
			}
		}

		if a.IsProtected(c.ref) && !role.AtLeast(acl.Admin) {
			problems = append(problems, fmt.Sprintf(
				"%s is protected: %s may not push it directly (role: %s). Open a change request instead.",
				c.ref, actor, role))
			continue
		}
		// The issues branch is user-authored content, so it is validated at the
		// boundary: bad data never reaches the tree the web reads.
		if c.ref == issues.Ref && c.new != gitx.ZeroSHA {
			for _, prob := range issues.Validate(g, c.new) {
				problems = append(problems, "issues: "+prob)
			}
		}
		if cfg.MaxBlobBytes > 0 && c.new != gitx.ZeroSHA {
			overs, err := oversizedBlobs(g, c, cfg.MaxBlobBytes)
			if err != nil {
				problems = append(problems, fmt.Sprintf("%s: cannot check object sizes: %v", c.ref, err))
				continue
			}
			problems = append(problems, overs...)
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

func oversizedBlobs(g *gitx.Repo, c change, max int64) ([]string, error) {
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

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

func reject(w io.Writer, format string, args ...any) {
	fmt.Fprintf(w, "vole: "+format+"\n", args...)
}
