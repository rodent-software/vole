// Package acl implements Vole's role model. One policy function is used by both
// the pre-receive hook and the web handlers so the two can never disagree.
package acl

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

type Role int

const (
	None Role = iota
	Read
	Write
	Admin
)

func ParseRole(s string) (Role, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "none":
		return None, nil
	case "read":
		return Read, nil
	case "write":
		return Write, nil
	case "admin", "owner":
		return Admin, nil
	}
	return None, fmt.Errorf("unknown role %q (want none, read, write or admin)", s)
}

func (r Role) String() string {
	switch r {
	case Read:
		return "read"
	case Write:
		return "write"
	case Admin:
		return "admin"
	}
	return "none"
}

func (r Role) AtLeast(need Role) bool { return r >= need }

// ACL is one repository's rules. They live in the instance database beside the roster
// (see the access package), not inside the repository: they are configuration the
// instance owns, and they are keyed by account id, so a copy in a clone would mean
// nothing without the roster that gives those ids names.
type ACL struct {
	Version   int               `json:"version"`
	Default   string            `json:"default"`
	Entries   map[string]string `json:"entries"`
	Protected []string          `json:"protected,omitempty"`
	// ApprovalsRequired is how many approvals a change request needs before it
	// may be pushed to a protected branch. Nil means the default of 1; an
	// explicit 0 means only admins may push, which is the pre-reviews behaviour.
	ApprovalsRequired *int `json:"approvals_required,omitempty"`
	// ChecksRequired gates a protected branch on CI having passed for the commit
	// being landed. Nil means true: a repository with tests is expected to run
	// them before merging. A repository with no workflows is unaffected, because
	// there is nothing to run.
	ChecksRequired *bool `json:"checks_required,omitempty"`
	// Runners are the accounts whose CI results count as checks here. It is an
	// allowlist rather than a role because it answers a different question from
	// read/write: not "may this account touch the repository" but "may this
	// account's build be believed about it". Naming somebody a runner also lets
	// them lease jobs for this repository, which means executing its code.
	//
	// Admins are implicit: they can rewrite this list, and a protected branch
	// already lets them land anything with no checks at all, so restricting them
	// here would be theatre. Everyone else — a writer who runs CI on their laptop
	// included — gets their result recorded but not counted.
	Runners []string `json:"runners,omitempty"`
}

// CanReport says whether a CI result reported by this account counts as a check
// for this repository. An empty account never counts: an unattributed result is not
// a result anybody is answerable for.
func (a *ACL) CanReport(accountID string) bool {
	if accountID == "" {
		return false
	}
	if a.RoleFor(accountID).AtLeast(Admin) {
		return true
	}
	for _, r := range a.Runners {
		if r == accountID {
			return true
		}
	}
	return false
}

// SetRunners replaces the allowlist, dropping blanks and duplicates so the file
// does not depend on how an operator typed it.
func (a *ACL) SetRunners(ids []string) {
	seen := map[string]bool{}
	out := a.Runners[:0]
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	a.Runners = out
}

// RequiresChecks resolves the nil-means-true rule.
func (a *ACL) RequiresChecks() bool {
	if a.ChecksRequired == nil {
		return true
	}
	return *a.ChecksRequired
}

// RequiredApprovals resolves the nil-means-default rule.
func (a *ACL) RequiredApprovals() int {
	if a.ApprovalsRequired == nil {
		return 1
	}
	return *a.ApprovalsRequired
}

func Empty(owner string) *ACL {
	a := &ACL{Version: 1, Default: "none", Entries: map[string]string{}}
	if owner != "" {
		a.Entries[owner] = "admin"
	}
	return a
}

func Parse(data []byte) (*ACL, error) {
	a := &ACL{}
	if err := json.Unmarshal(data, a); err != nil {
		return nil, fmt.Errorf("acl: %w", err)
	}
	if a.Version == 0 {
		a.Version = 1
	}
	if a.Entries == nil {
		a.Entries = map[string]string{}
	}
	if _, err := ParseRole(a.Default); err != nil {
		return nil, err
	}
	if a.ApprovalsRequired != nil && *a.ApprovalsRequired < 0 {
		return nil, fmt.Errorf("approvals_required cannot be negative")
	}
	for k, v := range a.Entries {
		if _, err := ParseRole(v); err != nil {
			return nil, fmt.Errorf("acl entry %q: %w", k, err)
		}
	}
	a.SetRunners(a.Runners)
	return a, nil
}

func (a *ACL) Bytes() ([]byte, error) {
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

// RoleFor resolves a principal's effective role. Privilege only ever comes from
// an explicit entry: the default applies to everyone else, and it may never
// exceed read unless an operator explicitly says so.
func (a *ACL) RoleFor(user string) Role {
	if user != "" {
		if r, ok := a.Entries[user]; ok {
			if role, err := ParseRole(r); err == nil {
				return role
			}
		}
	}
	def, _ := ParseRole(a.Default)
	return def
}

func (a *ACL) Can(user string, need Role) bool { return a.RoleFor(user).AtLeast(need) }

// IsProtected reports whether ref matches a protected pattern. Patterns are an
// exact ref or a trailing "*" prefix such as "refs/heads/release/*".
func (a *ACL) IsProtected(ref string) bool {
	for _, p := range a.Protected {
		if strings.HasSuffix(p, "*") {
			if strings.HasPrefix(ref, strings.TrimSuffix(p, "*")) {
				return true
			}
			continue
		}
		if p == ref {
			return true
		}
	}
	return false
}

// SetEntry updates a principal's role. An empty role deletes the entry.
func (a *ACL) SetEntry(user, role string) error {
	r, err := ParseRole(role)
	if err != nil {
		return err
	}
	if r == None {
		delete(a.Entries, user)
		return nil
	}
	a.Entries[user] = r.String()
	return nil
}

func (a *ACL) Principals() []string {
	out := make([]string, 0, len(a.Entries))
	for k := range a.Entries {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
