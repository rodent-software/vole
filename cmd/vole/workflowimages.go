package main

import (
	"fmt"

	"rodent.software/vole/ci"
	"rodent.software/vole/client"
)

// workflowImageResolver resolves cross-repository image and shared job definition
// references through the clone's configured remote. It is lazy so local-only
// workflows still validate outside a checkout and without a forge.
type workflowImageResolver struct {
	dir    string
	remote string
}

func newWorkflowImageResolver(dir, remote string) ci.ImageResolver {
	return workflowImageResolver{dir: dir, remote: remote}
}

func (r workflowImageResolver) ResolveImage(repo, imagePath, ref string) (string, error) {
	res, err := r.ResolveImagePin(repo, imagePath, ref)
	return res.Content, err
}

func (r workflowImageResolver) ResolveImagePin(repo, imagePath, ref string) (ci.ImageResolution, error) {
	if client.IsRemoteURL(r.remote) {
		return client.ResolveImagePin("", r.remote, repo, imagePath, ref)
	}
	gitDir, err := client.GitDirOf(r.dir)
	if err != nil {
		return ci.ImageResolution{}, fmt.Errorf("cannot resolve image source %s:%s@%s: %s is not a git checkout, and remote image references need repository access; run this from a clone or pass a --remote ssh URL", repo, imagePath, ref, r.dir)
	}
	return client.ResolveImagePin(gitDir, r.remote, repo, imagePath, ref)
}

func (r workflowImageResolver) ResolveLibrary(repo, ref string) ([]ci.LibraryFile, error) {
	res, err := r.ResolveLibraryPin(repo, ref)
	return res.Files, err
}

func (r workflowImageResolver) ResolveLibraryPin(repo, ref string) (ci.LibraryResolution, error) {
	if client.IsRemoteURL(r.remote) {
		return client.ResolveLibraryPin("", r.remote, repo, ref)
	}
	gitDir, err := client.GitDirOf(r.dir)
	if err != nil {
		return ci.LibraryResolution{}, fmt.Errorf("cannot resolve library %s@%s: %s is not a git checkout, and shared job definition references need repository access; run this from a clone or pass a --remote ssh URL", repo, ref, r.dir)
	}
	return client.ResolveLibraryPin(gitDir, r.remote, repo, ref)
}
