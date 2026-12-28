package ssh

import (
	"fmt"
	"strings"

	"rodent.software/vole/forge/images"
)

// serveWorkflowImage resolves one cross-repository image-file definition for
// `vole workflow check` and local runs.
//
//	vole-workflow-image <repository> <path> <commit>
//
// The source repository's read rule is enforced for the account that
// authenticated the channel. Contents are written only on success; errors name
// the repository, path, or commit and never include the file's bytes.
func (s *Server) serveWorkflowImage(ch Session, argv []string, user string) int {
	if len(argv) != 4 {
		fmt.Fprint(ch, "vole: usage: vole-workflow-image <repository> <path> <commit>\n")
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
	resolver := images.Resolver{
		Repos: s.cfg.Repos, Actor: user,
		IsAdmin: func(account string) bool {
			return s.cfg.Identity != nil && s.cfg.Identity.IsAdmin(account)
		},
	}
	content, err := resolver.ResolveImage(name, imagePath, ref)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	fmt.Fprint(ch, content)
	return 0
}
