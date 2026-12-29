package ssh

import (
	"encoding/json"
	"fmt"
	"strings"

	"rodent.software/vole/forge/workflows"
)

// serveJobDefinitionLibrary resolves a public repository's pinned .vole/ tree for
// `vole workflow check` and local runs.
//
//	vole-job-definition-library <repository> <commit>
//	vole-workflow-library <repository> <commit>   (accepted legacy alias)
//
// Library sources are public-only in this version: resolution is anonymous and
// never uses the channel account's repository access. Contents are written only
// on success; errors name the repository, path or commit and never include file
// bytes.
func (s *Server) serveJobDefinitionLibrary(ch Session, argv []string) int {
	if len(argv) != 3 {
		verb := "vole-job-definition-library"
		if len(argv) > 0 && argv[0] == "vole-workflow-library" {
			verb = argv[0]
		}
		fmt.Fprintf(ch, "vole: usage: %s <repository> <commit>\n", verb)
		return 129
	}
	name, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(ch, "vole: invalid repository name\n")
		return 129
	}
	ref := strings.TrimSpace(argv[2])
	release, ok := s.acquireGitProcess(gitProcessWait)
	if !ok {
		fmt.Fprint(ch, "vole: the server is busy; try again shortly\n")
		return 1
	}
	defer release()
	resolver := workflows.Resolver{Repos: s.cfg.Repos}
	files, err := resolver.ResolveLibrary(name, ref)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	body, err := json.Marshal(files)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot encode library: %v\n", err)
		return 1
	}
	if _, err := ch.Write(body); err != nil {
		return 1
	}
	return 0
}
