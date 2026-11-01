package ssh

import (
	"fmt"
	"strings"

	xssh "golang.org/x/crypto/ssh"
)

// serveWorkflowDispatch queues one manual run.
//
//	vole-workflow-dispatch <repository> <workflow-path> <ref|-> [name=value]...
//
// The ref "-" means the repository's default branch. The dispatcher on the
// instance resolves the workflow, validates the inputs and re-checks the caller's
// permission, so this function is only the wire.
func (s *Server) serveWorkflowDispatch(ch xssh.Channel, argv []string, user string) int {
	if len(argv) < 4 {
		fmt.Fprint(ch, "vole: usage: vole-workflow-dispatch <repository> <workflow> <ref|-> [name=value]...\n")
		return 129
	}
	name, ok := repoName(argv[1])
	if !ok {
		fmt.Fprint(ch, "vole: invalid repository name\n")
		return 129
	}
	workflow := strings.TrimSpace(argv[2])
	if workflow == "" {
		fmt.Fprint(ch, "vole: a workflow path is required\n")
		return 129
	}
	ref := strings.TrimSpace(argv[3])
	if ref == "-" {
		ref = ""
	}
	inputs := map[string]string{}
	for _, pair := range argv[4:] {
		key, value, ok := strings.Cut(pair, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			fmt.Fprintf(ch, "vole: input %q is not name=value\n", pair)
			return 129
		}
		inputs[key] = value
	}
	if s.cfg.DispatchWorkflow == nil {
		fmt.Fprint(ch, "vole: manual workflow runs are not configured on this server\n")
		return 1
	}
	n, err := s.cfg.DispatchWorkflow(name, workflow, ref, inputs, user)
	if err != nil {
		fmt.Fprintf(ch, "vole: %v\n", err)
		return 1
	}
	fmt.Fprintf(ch, "queued %d run(s)\n", n)
	return 0
}
