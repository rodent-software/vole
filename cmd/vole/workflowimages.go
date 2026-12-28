package main

import (
	"fmt"

	"rodent.software/vole/ci"
	"rodent.software/vole/client"
)

// workflowImageResolver resolves a cross-repository image reference through the
// clone's configured remote. It is lazy so local-only workflows still validate
// outside a checkout and without a forge.
type workflowImageResolver struct {
	dir    string
	remote string
}

func newWorkflowImageResolver(dir, remote string) ci.ImageResolver {
	return workflowImageResolver{dir: dir, remote: remote}
}

func (r workflowImageResolver) ResolveImage(repo, imagePath, ref string) (string, error) {
	if client.IsRemoteURL(r.remote) {
		return client.ResolveImage("", r.remote, repo, imagePath, ref)
	}
	gitDir, err := client.GitDirOf(r.dir)
	if err != nil {
		return "", fmt.Errorf("cannot resolve image source %s:%s@%s: %s is not a git checkout, and remote image references need repository access; run this from a clone or pass a --remote ssh URL", repo, imagePath, ref, r.dir)
	}
	return client.ResolveImage(gitDir, r.remote, repo, imagePath, ref)
}
