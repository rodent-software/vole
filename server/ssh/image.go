package ssh

import (
	"encoding/json"
	"fmt"
	"strings"

	"rodent.software/vole/forge/images"
)

// serveWorkflowImage resolves one cross-repository image-file definition for
// `vole workflow check` and local runs.
//
//	vole-workflow-image <repository> <path> <commit-or-ref>
//	vole-workflow-image-pinned <repository> <path> <commit-or-ref>
//
// The legacy verb returns the definition bytes. The pinned verb returns a JSON
// resolution with both the bytes and the exact commit the ref resolved to.
// Cross-repository image sources are public-only in this version: resolution is
// anonymous and never uses the channel account's repository access. Contents are
// written only on success; errors name the repository, path, or commit and never
// include the file's bytes.
func (s *Server) serveWorkflowImage(ch Session, argv []string) int {
	if len(argv) != 4 {
		verb := "vole-workflow-image"
		if len(argv) > 0 && argv[0] == "vole-workflow-image-pinned" {
			verb = argv[0]
		}
		fmt.Fprintf(ch, "vole: usage: %s <repository> <path> <commit-or-ref>\n", verb)
		return 129
	}
	name, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(ch, "vole: invalid repository name\n")
		return 129
	}
	imagePath := strings.TrimSpace(argv[2])
	ref := strings.TrimSpace(argv[3])
	release, ok := s.acquireGitProcess(gitProcessWait)
	if !ok {
		fmt.Fprint(ch, "vole: the server is busy; try again shortly\n")
		return 1
	}
	defer release()
	resolver := images.Resolver{Repos: s.cfg.Repos}
	res, err := resolver.ResolveImagePin(name, imagePath, ref)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	if argv[0] == "vole-workflow-image-pinned" {
		body, err := json.Marshal(res)
		if err != nil {
			fmt.Fprintf(ch, "vole: cannot encode image resolution: %v\n", err)
			return 1
		}
		if _, err := ch.Write(body); err != nil {
			return 1
		}
		return 0
	}
	fmt.Fprint(ch, res.Content)
	return 0
}
