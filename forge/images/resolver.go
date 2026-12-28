// Package images resolves cross-repository image-file references from the
// instance's repository store.
//
// Resolution reads one file at an exact commit from a public source repository.
// Cross-repository image sources are public-only in this version: resolution is
// anonymous and never uses the triggering account's repository access. Errors
// never include file contents.
package images

import (
	"fmt"

	"rodent.software/vole/ci"
	"rodent.software/vole/forge/repo"
)

// Resolver reads definitions from a public repository in the repository store.
type Resolver struct {
	Repos *repo.Store
}

// ResolveImage implements ci.ImageResolver. It validates the reference again so
// an SSH caller cannot bypass the workflow parser's rules. Missing, private, and
// otherwise inaccessible repositories answer with the same error so resolution
// cannot be used to probe private repository names.
func (r Resolver) ResolveImage(repoName, imagePath, commit string) (string, error) {
	if _, err := ci.ValidateImageSource(repoName, imagePath, commit); err != nil {
		return "", err
	}
	if r.Repos == nil {
		return "", fmt.Errorf("no repository store is configured")
	}
	notAccessible := func() error {
		return fmt.Errorf("repository %q does not exist or is not accessible", repoName)
	}
	m, err := r.Repos.Meta(repoName)
	if err != nil {
		return "", notAccessible()
	}
	acl, err := m.ACL()
	if err != nil || acl == nil || !acl.Public() {
		return "", notAccessible()
	}
	g := m.Git()
	resolved, err := g.RevParseFull(commit)
	if err != nil || resolved != commit {
		return "", fmt.Errorf("commit %s does not exist in repository %q", commit, repoName)
	}
	kind, err := g.ObjectType(commit + ":" + imagePath)
	if err != nil || kind == "" {
		return "", fmt.Errorf("%s does not exist in repository %q at %s", imagePath, repoName, commit)
	}
	if kind != "blob" {
		return "", fmt.Errorf("%s is not a file in repository %q at %s", imagePath, repoName, commit)
	}
	size, err := g.BlobSize(commit + ":" + imagePath)
	if err != nil {
		return "", fmt.Errorf("%s cannot be read from repository %q at %s: %w", imagePath, repoName, commit, err)
	}
	if size > ci.MaxImageFileBytes {
		return "", fmt.Errorf("%s is %d bytes, limit %d", imagePath, size, ci.MaxImageFileBytes)
	}
	data, err := g.BlobAt(commit, imagePath)
	if err != nil {
		return "", fmt.Errorf("%s cannot be read from repository %q at %s", imagePath, repoName, commit)
	}
	if len(data) > ci.MaxImageFileBytes {
		return "", fmt.Errorf("%s is %d bytes, limit %d", imagePath, len(data), ci.MaxImageFileBytes)
	}
	return string(data), nil
}
