package hook

// Published releases are immutable, and this is the only place that can enforce
// it: the tag and the pointers arrive in ordinary pushes, and nothing else sees
// both. A download link whose bytes can change is worse than no link — the ETag
// moves with the bytes, so a cache tells the truth while the human who saved the
// old file has no way to notice.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/issues"
	"github.com/rodent-software/vole/internal/releases"
)

// releaseFindings reports the changes that would detach a published artifact from
// the bytes its link serves:
//
//   - moving or deleting a tag that releases/<tag>/ holds artifacts for;
//   - deleting a pointer, or re-pointing one at different bytes.
//
// Adding artifacts is allowed: an artifact is published when its pointer lands, so
// there is nothing for an addition to invalidate.
func releaseFindings(g *gitx.Repo, c change) []string {
	if strings.HasPrefix(c.ref, "refs/tags/") {
		name := strings.TrimPrefix(c.ref, "refs/tags/")
		if !tagHasArtifacts(g, name) {
			return nil
		}
		verb := "moved"
		if c.new == gitx.ZeroSHA || c.new == "" {
			verb = "deleted"
		}
		return []string{fmt.Sprintf(
			"%s: this tag has release artifacts attached, so it cannot be %s; "+
				"a release is immutable once published. Tag the new commit with a new name",
			c.ref, verb)}
	}
	if c.ref != issues.Ref {
		return nil
	}
	if c.old == "" || c.old == gitx.ZeroSHA {
		return nil // a new metadata branch publishes nothing old
	}
	before := releaseBlobs(g, c.old)
	if len(before) == 0 {
		return nil
	}
	after := releaseBlobs(g, c.new) // an empty map when the branch is deleted
	var problems []string
	for path, sha := range before {
		now, ok := after[path]
		switch {
		case !ok:
			problems = append(problems, fmt.Sprintf(
				"%s: a published artifact cannot be removed; publish a new release instead", path))
		case now != sha:
			problems = append(problems, fmt.Sprintf(
				"%s: a published artifact cannot be re-pointed at different bytes; "+
					"attach the new file under a new name", path))
		}
	}
	sort.Strings(problems)
	return problems
}

// releaseBlobs maps every path under releases/ in a commit to its blob id. The
// blob id is the pointer text, so an unchanged artifact has an unchanged id: the
// comparison needs no parsing and cannot be fooled by a reformatted pointer.
func releaseBlobs(g *gitx.Repo, commit string) map[string]string {
	if commit == "" || commit == gitx.ZeroSHA {
		return nil
	}
	entries, err := g.LsTreeR(commit)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, e := range entries {
		if strings.HasPrefix(e.Name, releases.Dir+"/") {
			out[e.Name] = e.SHA
		}
	}
	return out
}

// tagHasArtifacts reports whether the metadata branch has a releases/<tag>/
// directory. It reads the current tip rather than the pushed tree: a tag push and
// a pointer push can arrive in either order, and a tag is only bound to artifacts
// that already exist.
func tagHasArtifacts(g *gitx.Repo, tag string) bool {
	tip, err := g.RevParse(issues.Ref)
	if err != nil || tip == "" {
		return false
	}
	entries, err := g.LsTreeR(tip)
	if err != nil {
		return false
	}
	prefix := releases.Dir + "/" + tag + "/"
	for _, e := range entries {
		if strings.HasPrefix(e.Name, prefix) {
			return true
		}
	}
	return false
}
