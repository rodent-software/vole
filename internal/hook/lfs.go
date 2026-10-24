package hook

// LFS policy at the gate.
//
// Two different rules, because they answer two different mistakes:
//
//   - A pointer whose object is missing is a broken repository. The checkout
//     cannot be completed by anyone, so the push is refused, before the ref moves.
//   - A large binary committed straight into git is a repository that will get
//     slow, but it is not broken. The push is accepted and the user is told how
//     to move it to LFS.

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/lfs"
)

// lfsFindings scans the blobs of the tree a pushed ref will serve. problems
// reject the push, warnings are printed and the push proceeds.
func lfsFindings(g *gitx.Repo, repo, new string, store *lfs.Store, warnBytes int64) (problems, warnings []string, err error) {
	if store == nil {
		return nil, nil, fmt.Errorf("no LFS store configured")
	}
	blobs, err := g.TreeBlobs(new)
	if err != nil {
		return nil, nil, err
	}
	shas := make([]string, 0, len(blobs))
	for sha := range blobs {
		shas = append(shas, sha)
	}
	sort.Strings(shas) // stable messages, so a test and a human see the same order

	for _, sha := range shas {
		b := blobs[sha]
		if b.Size <= lfs.MaxPointerBytes {
			head, err := g.BlobPrefix(sha, int(lfs.MaxPointerBytes))
			if err != nil {
				return nil, nil, err
			}
			p, ok := lfs.ParsePointer(head)
			if !ok {
				continue
			}
			problems = append(problems, pointerProblem(store, repo, p, b.Path)...)
			continue
		}
		if warnBytes <= 0 || b.Size <= warnBytes {
			continue
		}
		head, err := g.BlobPrefix(sha, 8000)
		if err != nil {
			return nil, nil, err
		}
		if !looksBinary(head) {
			continue
		}
		warnings = append(warnings, fmt.Sprintf(
			"%s is %s and stored in git. Track it with LFS instead:\n"+
				"    git lfs track %q && git add .gitattributes %s\n"+
				"    (a file already in history needs `git lfs migrate import --include=%q`)",
			b.Path, humanSize(b.Size), trackPattern(b.Path), b.Path, trackPattern(b.Path)))
	}
	return problems, warnings, nil
}

func pointerProblem(store *lfs.Store, repo string, p lfs.Pointer, path string) []string {
	size, err := store.Stat(repo, p.OID)
	if err != nil {
		return []string{fmt.Sprintf(
			"%s points at LFS object %s (%s), which is not on this server. "+
				"Upload it first: git lfs push origin <ref> for a tracked file, "+
				"or vole release attach <tag> <file> for a release artifact",
			path, oidShort(p.OID), humanSize(p.Size))}
	}
	if p.Size > 0 && size != p.Size {
		return []string{fmt.Sprintf(
			"%s points at LFS object %s and says it is %d bytes, but the stored object is %d",
			path, oidShort(p.OID), p.Size, size)}
	}
	return nil
}

// oidShort is longer than short(): when the message tells someone which object to
// upload, twelve hex characters are enough to find it in `git lfs ls-files`
// without being a wall of hex.
func oidShort(oid string) string {
	if len(oid) > 12 {
		return oid[:12]
	}
	return oid
}

// looksBinary is git's own heuristic, narrowed to "contains a NUL in the first
// 8 KiB". A file that could be a pointer was already handled: only blobs larger
// than the pointer cap reach here.
func looksBinary(head []byte) bool {
	for _, c := range head {
		if c == 0 {
			return true
		}
	}
	return false
}

// trackPattern suggests the narrowest useful gitattributes pattern: the
// extension when there is one, otherwise the path itself.
func trackPattern(path string) string {
	base := path
	if i := strings.LastIndexByte(base, '/'); i >= 0 {
		base = base[i+1:]
	}
	if i := strings.LastIndexByte(base, '.'); i > 0 && i < len(base)-1 {
		return "*" + base[i:]
	}
	return path
}

func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// printWarnings writes findings the push accepts anyway. They go to the same
// stream as rejections, which git forwards to the client as remote: lines.
func printWarnings(w io.Writer, warnings []string) {
	for _, warn := range warnings {
		fmt.Fprintf(w, "vole: warning: %s\n", strings.TrimSpace(warn))
	}
}
