// Release artifacts are the files attached to a release.
//
// The artifact list is a directory on the metadata branch: releases/<tag>/<name>
// holds a standard git-lfs pointer blob, and the pointer is the whole record.
// Nothing else names the bytes, which is deliberate:
//
//   - gc marks LFS objects named by pointer blobs in any tree reachable from any
//     ref, and refs/heads/vole is one of those refs, so a published artifact is
//     reachable without teaching the sweep a second file format;
//   - pre-receive's pointer hygiene runs on the metadata branch like any other,
//     so a pointer whose object was never uploaded cannot be published at all;
//   - `git clone` of the metadata branch carries the artifact list, which is what
//     makes the repository a complete backup of its own releases.
//
// A JSON manifest listing sha256 strings would have been none of those things: it
// parses as no pointer, so the sweep would treat every published artifact as
// garbage once the grace period passed.
package metadata

import (
	"fmt"
	"sort"
	"strings"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/core/lfs"
)

// Artifact is one file attached to a release.
type Artifact struct {
	Name string
	OID  string
	Size int64
}

// Path is where an artifact's pointer lives on the metadata branch.
func ReleasePath(tag, name string) string { return ReleasesDir + "/" + tag + "/" + name }

// ValidName rejects artifact names that would not be one path segment under the
// release's directory. A name is a filename, not a path: allowing "/" would let
// an attach write outside releases/<tag>/, and the download route could not name
// the result.
func ValidReleaseName(name string) error {
	switch {
	case name == "":
		return fmt.Errorf("an artifact needs a name")
	case name == "." || name == "..":
		return fmt.Errorf("%q is not a filename", name)
	case strings.ContainsAny(name, "/\\"):
		return fmt.Errorf("artifact name %q contains a path separator; attach a file, not a path tree", name)
	case len(name) > 200:
		return fmt.Errorf("artifact name is %d bytes, limit 200", len(name))
	case strings.ContainsAny(name, "\x00\n\r\t"):
		return fmt.Errorf("artifact name %q contains a control character", name)
	}
	return nil
}

// List reads the artifacts of one tag, sorted by name. A tag with nothing
// attached is an empty list rather than an error: the directory only exists once
// something is attached to it.
func ListReleaseArtifacts(g *git.Repo, tag string) ([]Artifact, error) {
	entries, err := g.LsTree("refs/heads/vole:" + ReleasesDir + "/" + tag)
	if err != nil {
		return nil, nil // no releases/<tag>/ directory: no artifacts
	}
	out := make([]Artifact, 0, len(entries))
	for _, e := range entries {
		if e.Type != "blob" {
			continue
		}
		data, err := g.BlobAt("refs/heads/vole", ReleasePath(tag, e.Name))
		if err != nil {
			return nil, fmt.Errorf("read artifact pointer %s: %w", e.Name, err)
		}
		p, ok := lfs.ParsePointer(data)
		if !ok {
			// A file that is not a pointer is not an artifact: it may be a note a
			// human put there. Serving it would mean serving something no upload
			// ever vouched for.
			continue
		}
		out = append(out, Artifact{Name: e.Name, OID: p.OID, Size: p.Size})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Problems validates the releases/ portion of the metadata tree at commit. The
// layout is closed for the same reason the rest of the metadata branch is: a file
// that is not releases/<tag>/<name> pointing at an object nobody uploaded is
// either a mistake or a download that will 404, and both are cheaper to refuse
// here than to discover later.
func ReleaseProblems(g *git.Repo, commit string) []string {
	if commit == "" {
		return nil
	}
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return []string{fmt.Sprintf("cannot read the metadata tree: %v", err)}
	}
	var problems []string
	var paths, shas []string
	for _, e := range blobs {
		if !strings.HasPrefix(e.Name, ReleasesDir+"/") {
			continue
		}
		parts := strings.Split(e.Name, "/")
		switch {
		case len(parts) != 3:
			problems = append(problems, fmt.Sprintf(
				"%s: releases are %s/<tag>/<name>; a release directory holds files, not more directories",
				e.Name, ReleasesDir))
			continue
		case parts[1] == "":
			problems = append(problems, fmt.Sprintf("%s: missing tag name", e.Name))
			continue
		}
		if err := ValidReleaseName(parts[2]); err != nil {
			problems = append(problems, e.Name+": "+err.Error())
			continue
		}
		paths = append(paths, e.Name)
		shas = append(shas, e.SHA)
	}
	files, err := readBlobs(g, paths, shas)
	if err != nil {
		return append(problems, err.Error())
	}
	// The pointers are read together: a tree with many artifacts is one call, not
	// one process per file.
	for _, path := range paths {
		if _, ok := lfs.ParsePointer([]byte(files[path])); !ok {
			problems = append(problems, fmt.Sprintf(
				"%s: an artifact must be a git-lfs pointer; write it with vole release attach", path))
		}
	}
	return problems
}

// TagWithArtifacts reports whether a tag has an artifacts directory. The release
// page uses it to say "no artifacts" without a second tree read.
func TagWithArtifacts(g *git.Repo, tag string) bool {
	_, err := g.LsTree("refs/heads/vole:" + ReleasesDir + "/" + tag)
	return err == nil
}

// WritePointers records artifacts on the metadata branch, one literal LFS
// pointer per name. It starts from the branch's current tree, so applying it
// again after a lost push race is idempotent.
func WriteReleasePointers(g *git.Repo, ref, tag string, arts []Artifact, message, author string) error {
	_, err := git.CommitFiles(g, ref, func(files map[string][]byte) error {
		for _, a := range arts {
			files[ReleasePath(tag, a.Name)] = lfs.Pointer{OID: a.OID, Size: a.Size}.Encode()
		}
		return nil
	}, message, author)
	return err
}

// LoadArtifactsAt reads every release artifact on the metadata branch at commit,
// keyed by tag. It is one tree listing and one blob read for the whole set: a
// release with fifty files is not fifty processes, and the index reads the set to
// answer the artifact list without touching git.
func LoadArtifactsAt(g *git.Repo, commit string) (map[string][]Artifact, error) {
	out := map[string][]Artifact{}
	if commit == "" {
		return out, nil
	}
	entries, err := g.LsTreeR(commit)
	if err != nil {
		return nil, err
	}
	var paths, shas []string
	for _, e := range entries {
		if e.Type != "blob" || !strings.HasPrefix(e.Name, ReleasesDir+"/") {
			continue
		}
		// releases/<tag>/<name>; anything deeper is not an artifact.
		if parts := strings.Split(e.Name, "/"); len(parts) != 3 {
			continue
		}
		paths = append(paths, e.Name)
		shas = append(shas, e.SHA)
	}
	files, err := readBlobs(g, paths, shas)
	if err != nil {
		return nil, err
	}
	for _, path := range paths {
		parts := strings.Split(path, "/")
		p, ok := lfs.ParsePointer([]byte(files[path]))
		if !ok {
			// A file that is not a pointer is not an artifact; the release
			// validator refuses those at push time, and a reader skips one a
			// human put there by hand.
			continue
		}
		out[parts[1]] = append(out[parts[1]], Artifact{Name: parts[2], OID: p.OID, Size: p.Size})
	}
	for _, list := range out {
		sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	}
	return out, nil
}
