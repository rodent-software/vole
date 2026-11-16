// Release artifacts are the files attached to a release.
//
// The artifact list is a directory tree on the metadata branch:
// releases/<tag>/<path> holds a standard git-lfs pointer blob, and the pointer is
// the whole record. A path is slash-separated and may be one segment (the flat
// names every existing release uses) or a tree such as apt/Packages or
// yum/repodata/repomd.xml.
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

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/internal/artifactpath"
)

// Artifact is one file attached to a release. Name is the slash-separated path
// under releases/<tag>/, so a flat attachment is one segment.
type Artifact struct {
	Name string
	OID  string
	Size int64
}

// Path is where an artifact's pointer lives on the metadata branch.
func ReleasePath(tag, path string) string { return ReleasesDir + "/" + tag + "/" + path }

// ValidArtifactPath checks an artifact path under releases/<tag>/. The rule is
// shared with run outputs and with the download routes, so a path one layer
// writes is a path the next layer can name.
func ValidArtifactPath(path string) error { return artifactpath.Valid(path) }

// List reads the artifacts of one tag, sorted by path. A tag with nothing
// attached is an empty list rather than an error: the directory only exists once
// something is attached to it.
func ListReleaseArtifacts(g *git.Repo, tag string) ([]Artifact, error) {
	entries, err := g.LsTreeR("refs/heads/vole:" + ReleasesDir + "/" + tag)
	if err != nil {
		return nil, nil // no releases/<tag>/ directory: no artifacts
	}
	out := make([]Artifact, 0, len(entries))
	for _, e := range entries {
		if e.Type != "blob" {
			continue
		}
		if err := ValidArtifactPath(e.Name); err != nil {
			// The validator refuses these at push time; a reader skips a path a
			// human put there by hand rather than naming it in a link.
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
// that is not releases/<tag>/<path> pointing at an object nobody uploaded is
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
		// The tag is one segment; the artifact is everything after it. A tag
		// containing '/' cannot be told apart from a path here, and the attach
		// writer refuses it for the same reason.
		parts := strings.SplitN(e.Name, "/", 3)
		switch {
		case len(parts) != 3:
			problems = append(problems, fmt.Sprintf(
				"%s: releases are %s/<tag>/<path>", e.Name, ReleasesDir))
			continue
		case parts[1] == "":
			problems = append(problems, fmt.Sprintf("%s: missing tag name", e.Name))
			continue
		}
		if err := ValidArtifactPath(parts[1]); err != nil {
			problems = append(problems, fmt.Sprintf("%s: invalid release tag: %v", e.Name, err))
			continue
		}
		if err := ValidArtifactPath(parts[2]); err != nil {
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

// validReleaseTag checks the segment between releases/ and the artifact path.
// A tag containing '/' would make releases/<tag>/<path> ambiguous, and every
// writer and reader of the tree uses the same rule.
func validReleaseTag(tag string) error {
	if strings.Contains(tag, "/") {
		return fmt.Errorf("release tag %q must not contain '/'; an artifact path is ambiguous after it", tag)
	}
	if err := ValidArtifactPath(tag); err != nil {
		return fmt.Errorf("release tag %q: %w", tag, err)
	}
	return nil
}

// pointerAt reads the artifact pointer at name out of a flat metadata tree. A
// missing path and a path holding something other than a pointer are both "not
// an artifact": a hand-written note in the release directory is not a file the
// release managers may move or delete.
func pointerAt(files map[string][]byte, tag, name string) (lfs.Pointer, bool) {
	body, ok := files[ReleasePath(tag, name)]
	if !ok {
		return lfs.Pointer{}, false
	}
	p, ok := lfs.ParsePointer(body)
	return p, ok
}

// artifactPaths is the set of artifact names in one flat tree for tag. It is
// used to refuse a move that would turn a file into a directory or the reverse.
func artifactPaths(files map[string][]byte, tag string) map[string]bool {
	prefix := ReleasesDir + "/" + tag + "/"
	out := map[string]bool{}
	for path, body := range files {
		if !strings.HasPrefix(path, prefix) {
			continue
		}
		name := strings.TrimPrefix(path, prefix)
		if ValidArtifactPath(name) != nil {
			continue
		}
		if _, ok := lfs.ParsePointer(body); ok {
			out[name] = true
		}
	}
	return out
}

// WritePointers records artifacts on the metadata branch, one literal LFS
// pointer per path. It starts from the branch's current tree, so applying it
// again after a lost push race is idempotent.
func WriteReleasePointers(g *git.Repo, ref, tag string, arts []Artifact, message, author string) error {
	if err := validReleaseTag(tag); err != nil {
		return err
	}
	for _, a := range arts {
		if err := ValidArtifactPath(a.Name); err != nil {
			return err
		}
	}
	_, err := git.CommitFiles(g, ref, func(files map[string][]byte) error {
		for _, a := range arts {
			files[ReleasePath(tag, a.Name)] = lfs.Pointer{OID: a.OID, Size: a.Size}.Encode()
		}
		return nil
	}, message, author)
	return err
}

// MoveReleasePointer renames or moves one attached file. The pointer bytes are
// unchanged: only the path under releases/<tag>/ moves, so the object store still
// holds one copy of the content. The destination must not already be an artifact
// and must not conflict with the file/directory shape of the remaining tree; a
// caller that wants to replace a file attaches over it instead.
func MoveReleasePointer(g *git.Repo, ref, tag, from, to, message, author string) error {
	if err := validReleaseTag(tag); err != nil {
		return err
	}
	for _, name := range []string{from, to} {
		if err := ValidArtifactPath(name); err != nil {
			return err
		}
	}
	if from == to {
		return fmt.Errorf("%s is already the path of that file", from)
	}
	_, err := git.CommitFiles(g, ref, func(files map[string][]byte) error {
		pointer, ok := pointerAt(files, tag, from)
		if !ok {
			return fmt.Errorf("%s is not an attached file of %s", from, tag)
		}
		if _, exists := pointerAt(files, tag, to); exists {
			return fmt.Errorf("%s is already attached to %s; remove it first or choose another path", to, tag)
		}
		for name := range artifactPaths(files, tag) {
			if name == from {
				continue
			}
			if strings.HasPrefix(to, name+"/") {
				return fmt.Errorf("%s is a file on this release, so %s cannot move under it", name, to)
			}
			if strings.HasPrefix(name, to+"/") {
				return fmt.Errorf("%s is a directory on this release, so %s cannot move to that path", name, to)
			}
		}
		delete(files, ReleasePath(tag, from))
		files[ReleasePath(tag, to)] = pointer.Encode()
		return nil
	}, message, author)
	return err
}

// RemoveReleasePointers deletes attached files from one release. Each named path
// must still be an artifact: a removal that silently did nothing would leave the
// caller believing the file is gone. The bytes stay in the content-addressed
// store until gc finds no pointer to them.
func RemoveReleasePointers(g *git.Repo, ref, tag string, names []string, message, author string) error {
	if err := validReleaseTag(tag); err != nil {
		return err
	}
	if len(names) == 0 {
		return fmt.Errorf("no artifact path given")
	}
	seen := make(map[string]bool, len(names))
	unique := make([]string, 0, len(names))
	for _, name := range names {
		if err := ValidArtifactPath(name); err != nil {
			return err
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		unique = append(unique, name)
	}
	_, err := git.CommitFiles(g, ref, func(files map[string][]byte) error {
		for _, name := range unique {
			if _, ok := pointerAt(files, tag, name); !ok {
				return fmt.Errorf("%s is not an attached file of %s", name, tag)
			}
		}
		for _, name := range unique {
			delete(files, ReleasePath(tag, name))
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
		// releases/<tag>/<path>; the tag is one segment and the path may be
		// nested. A malformed hand edit is skipped, not served.
		parts := strings.SplitN(e.Name, "/", 3)
		if len(parts) != 3 || ValidArtifactPath(parts[1]) != nil || ValidArtifactPath(parts[2]) != nil {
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
		parts := strings.SplitN(path, "/", 3)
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
