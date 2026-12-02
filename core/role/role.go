// Package role is the ordered access role shared by a repository's rules and by
// workflow event filters. It lives in core because both the access store and the
// workflow schema need to name a role without one importing the other.
package role

import (
	"fmt"
	"strings"
)

type Role int

const (
	None Role = iota
	Read
	Contribute
	// Runner is the trusted automation role: it may execute this repository's
	// code and publish the outputs a workflow declares, but it is below Maintain
	// so it cannot move shared branches, triage, or approve. It implies Read and
	// Contribute, which is what lets a job clone, write its contributor branch,
	// and file the metadata a build produces.
	Runner
	Maintain
	Admin
)

// Parse accepts the canonical noun names and the older verb spellings used by
// existing ACL rows, workflow files, and scripts, so a repository keeps working
// across the rename.
func Parse(s string) (Role, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "none":
		return None, nil
	case "reader", "read":
		return Read, nil
	case "contributor", "contribute", "contrib":
		return Contribute, nil
	case "runner":
		return Runner, nil
	case "maintainer", "maintain", "write":
		return Maintain, nil
	case "admin", "administrator", "owner":
		return Admin, nil
	}
	return None, fmt.Errorf("unknown role %q (want none, reader, contributor, runner, maintainer or admin)", s)
}

// String returns the canonical noun name. Reading a rule set written with the old
// verb spellings normalizes it to these names without a separate migration.
func (r Role) String() string {
	switch r {
	case Read:
		return "reader"
	case Contribute:
		return "contributor"
	case Runner:
		return "runner"
	case Maintain:
		return "maintainer"
	case Admin:
		return "admin"
	}
	return "none"
}

func (r Role) AtLeast(need Role) bool { return r >= need }
