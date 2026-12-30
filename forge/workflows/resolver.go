// Package workflows resolves shared job definition libraries from the instance's
// repository store.
//
// Resolution reads the .vole/ tree at a requested commit or branch/tag ref from a
// public source repository, resolving a mutable ref once to an exact commit.
// Library sources are public-only in this version: resolution is anonymous and
// never uses the triggering account's repository access. Errors never include
// file contents, and missing, private and inaccessible repositories answer with
// the same non-disclosing error.
package workflows

import (
	"fmt"

	"rodent.software/vole/ci"
	"rodent.software/vole/forge/images"
	"rodent.software/vole/forge/repo"
)

// Resolver reads shared job definition libraries and image definitions from public
// repositories in the repository store. It implements ci.ImageResolver,
// ci.PinnedImageResolver, ci.LibraryResolver and ci.PinnedLibraryResolver so every
// queue and landing path can use one value.
type Resolver struct {
	Repos *repo.Store
}

// ResolveImage delegates to the shared image resolver, keeping image and library
// resolution on the same public-only model and error shape.
func (r Resolver) ResolveImage(repoName, imagePath, ref string) (string, error) {
	return images.Resolver{Repos: r.Repos}.ResolveImage(repoName, imagePath, ref)
}

// ResolveImagePin resolves an image reference and reports the exact commit.
func (r Resolver) ResolveImagePin(repoName, imagePath, ref string) (ci.ImageResolution, error) {
	return images.Resolver{Repos: r.Repos}.ResolveImagePin(repoName, imagePath, ref)
}

// ResolveLibrary implements ci.LibraryResolver for callers that only need files.
func (r Resolver) ResolveLibrary(repoName, ref string) ([]ci.LibraryFile, error) {
	res, err := r.ResolveLibraryPin(repoName, ref)
	return res.Files, err
}

// ResolveLibraryPin validates the reference again so an SSH caller cannot bypass
// the workflow parser's rules, checks that the source repository is public,
// resolves a mutable ref to an exact commit, and reads its pinned .vole/ tree
// with the shared path and size limits.
func (r Resolver) ResolveLibraryPin(repoName, ref string) (ci.LibraryResolution, error) {
	if err := ci.ValidateJobDefinitionRepo(repoName); err != nil {
		return ci.LibraryResolution{}, err
	}
	if _, err := ci.ParsePinRef(ref); err != nil {
		return ci.LibraryResolution{}, err
	}
	if r.Repos == nil {
		return ci.LibraryResolution{}, fmt.Errorf("no repository store is configured")
	}
	notAccessible := func() error {
		return fmt.Errorf("repository %q does not exist or is not accessible", repoName)
	}
	m, err := r.Repos.Meta(repoName)
	if err != nil {
		return ci.LibraryResolution{}, notAccessible()
	}
	acl, err := m.ACL()
	if err != nil || acl == nil || !acl.Public() {
		return ci.LibraryResolution{}, notAccessible()
	}
	g := m.Git()
	commit, err := ci.ResolvePinRef(g, ref)
	if err != nil {
		return ci.LibraryResolution{}, fmt.Errorf("%w in repository %q", err, repoName)
	}
	files, err := ci.ReadLibraryTree(g, commit)
	if err != nil {
		return ci.LibraryResolution{}, fmt.Errorf("library %s@%s: %w", repoName, commit, err)
	}
	return ci.LibraryResolution{Files: files, Commit: commit}, nil
}
