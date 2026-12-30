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
//	vole-job-definition-library <repository> <commit-or-ref>
//	vole-workflow-library <repository> <commit-or-ref>          (accepted legacy alias)
//	vole-workflow-library-pinned <repository> <commit-or-ref>   (JSON with resolved commit)
//
// Library sources are public-only in this version: resolution is anonymous and
// never uses the channel account's repository access. Contents are written only
// on success; errors name the repository, path or commit and never include file
// bytes.
func (s *Server) serveJobDefinitionLibrary(ch Session, argv []string) int {
	verb := "vole-job-definition-library"
	if len(argv) > 0 {
		switch argv[0] {
		case "vole-workflow-library", "vole-workflow-library-pinned":
			verb = argv[0]
		}
	}
	if len(argv) != 3 {
		fmt.Fprintf(ch, "vole: usage: %s <repository> <commit-or-ref>\n", verb)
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
	res, err := resolver.ResolveLibraryPin(name, ref)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	var payload any = res.Files
	if verb == "vole-workflow-library-pinned" {
		payload = res
	}
	body, err := json.Marshal(payload)
	if err != nil {
		fmt.Fprintf(ch, "vole: cannot encode library: %v\n", err)
		return 1
	}
	if _, err := ch.Write(body); err != nil {
		return 1
	}
	return 0
}
