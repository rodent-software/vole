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
	Maintain
	Admin
)

// Parse accepts the canonical names and the historical spellings used by ACL rows
// and scripts, so a workflow can say "write" or "maintain" and mean the same thing.
func Parse(s string) (Role, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "none":
		return None, nil
	case "read":
		return Read, nil
	case "contribute", "contributor", "contrib":
		return Contribute, nil
	case "maintain", "maintainer", "write":
		return Maintain, nil
	case "admin", "owner":
		return Admin, nil
	}
	return None, fmt.Errorf("unknown role %q (want none, read, contribute, maintain or admin)", s)
}

func (r Role) String() string {
	switch r {
	case Read:
		return "read"
	case Contribute:
		return "contribute"
	case Maintain:
		return "maintain"
	case Admin:
		return "admin"
	}
	return "none"
}

func (r Role) AtLeast(need Role) bool { return r >= need }
