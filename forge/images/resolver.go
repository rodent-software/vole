// Package images resolves cross-repository image-file references from the
// instance's repository store.
//
// Resolution reads one file at a requested commit or branch/tag ref from a
// public source repository, resolving a mutable ref once to an exact commit.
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

// ResolveImage implements ci.ImageResolver. It keeps the bytes-only method for
// callers that do not need the resolved commit; queue paths use ResolveImagePin.
func (r Resolver) ResolveImage(repoName, imagePath, ref string) (string, error) {
	res, err := r.ResolveImagePin(repoName, imagePath, ref)
	return res.Content, err
}

// ResolveImagePin implements ci.PinnedImageResolver. It validates the reference
// again so an SSH caller cannot bypass the workflow parser's rules, resolves a
// mutable ref to an exact commit, and reads the definition at that commit.
// Missing, private, and otherwise inaccessible repositories answer with the same
// error so resolution cannot be used to probe private repository names.
func (r Resolver) ResolveImagePin(repoName, imagePath, ref string) (ci.ImageResolution, error) {
	if _, err := ci.ValidateImageSource(repoName, imagePath, ref); err != nil {
		return ci.ImageResolution{}, err
	}
	if r.Repos == nil {
		return ci.ImageResolution{}, fmt.Errorf("no repository store is configured")
	}
	notAccessible := func() error {
		return fmt.Errorf("repository %q does not exist or is not accessible", repoName)
	}
	m, err := r.Repos.Meta(repoName)
	if err != nil {
		return ci.ImageResolution{}, notAccessible()
	}
	acl, err := m.ACL()
	if err != nil || acl == nil || !acl.Public() {
		return ci.ImageResolution{}, notAccessible()
	}
	g := m.Git()
	commit, err := ci.ResolvePinRef(g, ref)
	if err != nil {
		return ci.ImageResolution{}, fmt.Errorf("%w in repository %q", err, repoName)
	}
	kind, err := g.ObjectType(commit + ":" + imagePath)
	if err != nil || kind == "" {
		return ci.ImageResolution{}, fmt.Errorf("%s does not exist in repository %q at %s", imagePath, repoName, commit)
	}
	if kind != "blob" {
		return ci.ImageResolution{}, fmt.Errorf("%s is not a file in repository %q at %s", imagePath, repoName, commit)
	}
	size, err := g.BlobSize(commit + ":" + imagePath)
	if err != nil {
		return ci.ImageResolution{}, fmt.Errorf("%s cannot be read from repository %q at %s: %w", imagePath, repoName, commit, err)
	}
	if size > ci.MaxImageFileBytes {
		return ci.ImageResolution{}, fmt.Errorf("%s is %d bytes, limit %d", imagePath, size, ci.MaxImageFileBytes)
	}
	data, err := g.BlobAt(commit, imagePath)
	if err != nil {
		return ci.ImageResolution{}, fmt.Errorf("%s cannot be read from repository %q at %s", imagePath, repoName, commit)
	}
	if len(data) > ci.MaxImageFileBytes {
		return ci.ImageResolution{}, fmt.Errorf("%s is %d bytes, limit %d", imagePath, len(data), ci.MaxImageFileBytes)
	}
	return ci.ImageResolution{Content: string(data), Commit: commit}, nil
}
