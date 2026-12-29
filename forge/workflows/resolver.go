// Package workflows resolves shared job definition libraries from the instance's
// repository store.
//
// Resolution reads the .vole/ tree at an exact commit from a public source
// repository. Library sources are public-only in this version: resolution is
// anonymous and never uses the triggering account's repository access. Errors
// never include file contents, and missing, private and inaccessible
// repositories answer with the same non-disclosing error.
package workflows

import (
	"fmt"

	"rodent.software/vole/ci"
	"rodent.software/vole/forge/images"
	"rodent.software/vole/forge/repo"
)

// Resolver reads shared job definition libraries and image definitions from public
// repositories in the repository store. It implements ci.ImageResolver and
// ci.LibraryResolver so every queue and landing path can use one value.
type Resolver struct {
	Repos *repo.Store
}

// ResolveImage delegates to the shared image resolver, keeping image and library
// resolution on the same public-only model and error shape.
func (r Resolver) ResolveImage(repoName, imagePath, commit string) (string, error) {
	return images.Resolver{Repos: r.Repos}.ResolveImage(repoName, imagePath, commit)
}

// ResolveLibrary validates the reference again so an SSH caller cannot bypass
// the workflow parser's rules, checks that the source repository is public, and
// reads its pinned .vole/ tree with the shared path and size limits.
func (r Resolver) ResolveLibrary(repoName, commit string) ([]ci.LibraryFile, error) {
	if err := ci.ValidateJobDefinitionRepo(repoName); err != nil {
		return nil, err
	}
	if err := ci.ValidateImageRef(commit); err != nil {
		return nil, err
	}
	if r.Repos == nil {
		return nil, fmt.Errorf("no repository store is configured")
	}
	notAccessible := func() error {
		return fmt.Errorf("repository %q does not exist or is not accessible", repoName)
	}
	m, err := r.Repos.Meta(repoName)
	if err != nil {
		return nil, notAccessible()
	}
	acl, err := m.ACL()
	if err != nil || acl == nil || !acl.Public() {
		return nil, notAccessible()
	}
	g := m.Git()
	resolved, err := g.RevParseFull(commit)
	if err != nil || resolved != commit {
		return nil, fmt.Errorf("commit %s does not exist in repository %q", commit, repoName)
	}
	files, err := ci.ReadLibraryTree(g, commit)
	if err != nil {
		return nil, fmt.Errorf("library %s@%s: %w", repoName, commit, err)
	}
	return files, nil
}
