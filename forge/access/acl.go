// The role model below is used by both
// the pre-receive hook and the web handlers so the two can never disagree.
package access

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
	Contribute
	Maintain
	Admin
)

func ParseRole(s string) (Role, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "none":
		return None, nil
	case "read":
		return Read, nil
	case "contribute", "contributor", "contrib":
		return Contribute, nil
	case "maintain", "maintainer", "write":
		// "write" is the historical spelling. Existing ACL rows and scripts keep
		// working; new entries are written as "maintain".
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

// Write is the historical name for Maintain. It stays so external code using the
// access package, and ACL rows written before the rename, keep compiling and
// parsing. New code should say Maintain.
const Write = Maintain

// Contributor is the historical spelling of Contribute. It stays so external
// code and ACL rows written before the rename keep compiling and parsing. New
// code should say Contribute.
const Contributor = Contribute

// ACL is one repository's rules. They live in the instance database beside the roster
// (see the access package), not inside the repository: they are configuration the
// instance owns, and they are keyed by account name, so a copy in a clone would mean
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
	// RequireLinkedIssue makes opening a new change request require at least one
	// linked issue in its closes list. It is about how a team files work, not who
	// may write: existing requests keep their history and can still be edited,
	// approved, and landed after the setting is turned on.
	RequireLinkedIssue bool `json:"require_linked_issue,omitempty"`
	// Runners are the accounts whose CI results count as checks here. It is an
	// allowlist rather than a role because it answers a different question from
	// read/write: not "may this account touch the repository" but "may this
	// account's build be believed about it". Naming somebody a runner also lets
	// them lease jobs for this repository, which means executing its code.
	//
	// Admins are implicit: they can rewrite this list, and a protected branch
	// already lets them land anything with no checks at all, so restricting them
	// here would be theatre. Everyone else — a maintainer who runs CI on their laptop
	// included — gets their result recorded but not counted.
	Runners []string `json:"runners,omitempty"`

	// instanceRole is not part of the repository document. The access store
	// attaches the roster's instance-wide role when it loads the ACL, so every
	// capability check below sees a global grant without every caller having to
	// pass it in. It is deliberately unexported: instance roles belong to the
	// account, and writing one into repo_acl would freeze it at that moment.
	instanceRole func(string) Role
	// active is the roster's answer to "is this account still active", attached by
	// the store beside instanceRole. An explicit entry or runners-list membership
	// outlives retirement otherwise: the row stays after the account is retired,
	// and a retired account that still counts as an approver or a runner is a
	// permission nobody revoked. Nil means the caller has no roster (a test).
	active func(string) bool
	// revision is the version of the row this rule set was read from, attached by
	// the store. It is what makes a write compare-and-swap: a rule set read before
	// somebody else's change carries the old revision and is refused. Zero means a
	// rule set built from scratch for a repository that has no row yet.
	revision int64
}

// Active reports whether the account is still active. A rule set with no roster
// attached treats every name as active, which is only true in a test: every
// instance wires the lookup.
func (a *ACL) Active(name string) bool {
	if a == nil || a.active == nil {
		return true
	}
	return a.active(name)
}

// EligibleApprover reports whether this account's approval still counts. An
// approval says "I read this change and I am answerable for it"; that statement is
// worth nothing if the account has been retired or no longer maintains the
// repository. The gate and the page count approvals through this rule, so they
// cannot disagree about how many there are.
func (a *ACL) EligibleApprover(name string) bool {
	if a == nil || name == "" || !a.Active(name) {
		return false
	}
	return a.RoleFor(name).AtLeast(Maintain)
}

// CanReport says whether a CI result reported by this account counts as a check
// for this repository. An empty account never counts: an unattributed result is not
// a result anybody is answerable for. Neither does a retired account: the runners
// list is edited by hand and the row stays after retirement, so membership alone
// would let a revoked account keep vouching for builds — and keep leasing jobs,
// which means executing repository code.
//
// A repository role is deliberately not required of an explicit runner. The
// runners list answers a different question from read/write ("may this account's
// build be believed about it"), and a machine that only builds may hold no role.
func (a *ACL) CanReport(accountID string) bool {
	if accountID == "" || !a.Active(accountID) {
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

// RequiresLinkedIssue reports whether new change requests must name at least
// one issue they close.
func (a *ACL) RequiresLinkedIssue() bool {
	return a != nil && a.RequireLinkedIssue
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
	def, err := ParseRole(a.Default)
	if err != nil {
		return nil, err
	}
	a.Default = def.String()
	if a.ApprovalsRequired != nil && *a.ApprovalsRequired < 0 {
		return nil, fmt.Errorf("approvals_required cannot be negative")
	}
	for k, v := range a.Entries {
		role, err := ParseRole(v)
		if err != nil {
			return nil, fmt.Errorf("acl entry %q: %w", k, err)
		}
		a.Entries[k] = role.String()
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

// RoleFor resolves a principal's effective role.
//
// A repository grant or the repository default is the base. An instance-wide
// role raises that base, but only on a public repository: a private repository
// is not made readable by an instance grant, because "contribute on everything"
// should not mean "reader of every draft". The exception is the instance Admin
// role: an instance administrator may govern every repository, private ones
// included, so they are Admin everywhere.
func (a *ACL) RoleFor(user string) Role {
	role := a.RepositoryRoleFor(user)
	if user == "" || a.instanceRole == nil {
		return role
	}
	instance := a.instanceRole(user)
	if instance.AtLeast(Admin) {
		return Admin
	}
	if a.Public() && instance > role {
		return instance
	}
	return role
}

// RepositoryRoleFor is RoleFor without the instance-wide overlay. Repository
// settings use it so an inherited instance role is never mistaken for a
// repository-specific entry.
func (a *ACL) RepositoryRoleFor(user string) Role {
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

// Public reports whether anonymous readers may read the repository. Instance
// roles only apply where this is true.
func (a *ACL) Public() bool {
	def, _ := ParseRole(a.Default)
	return def.AtLeast(Read)
}

func (a *ACL) Can(user string, need Role) bool { return a.RoleFor(user).AtLeast(need) }

// EffectiveRole keeps the old call shape. The bool is retained for callers that
// already know the account is an instance administrator; the role itself is
// already part of RoleFor when the access store is wired to the roster. The
// explicit check makes the rule true even for a bare ACL in a test.
func (a *ACL) EffectiveRole(user string, instanceAdmin bool) Role {
	if user != "" && instanceAdmin {
		return Admin
	}
	return a.RoleFor(user)
}

// ContributorBranchPrefix is the only branch namespace a contributor may push.
// The account name is in the path: it is chosen by the person, fixed at creation
// and never reissued, so one contributor cannot move another's branch and a
// maintainer can see whose work a ref belongs to without a join. No rename can
// strand a branch, because there is nothing to rename.
func ContributorBranchPrefix(name string) string {
	return "refs/heads/contrib/" + name + "/"
}

// IsContributorRef reports whether ref is a non-empty branch inside name's
// namespace. name is the account name.
func IsContributorRef(name, ref string) bool {
	if name == "" {
		return false
	}
	prefix := ContributorBranchPrefix(name)
	return strings.HasPrefix(ref, prefix) && len(ref) > len(prefix)
}

// ContributorRefName returns the account name embedded in a contributor ref.
// It is the reverse of ContributorBranchPrefix, used by the CI gate before it
// has a principal in hand. The name is a path component, so it is returned as
// written; resolving it to an account is the roster's job.
func ContributorRefName(ref string) (name string, ok bool) {
	const prefix = "refs/heads/contrib/"
	if !strings.HasPrefix(ref, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(ref, prefix)
	i := strings.IndexByte(rest, '/')
	if i <= 0 || i == len(rest)-1 {
		return "", false
	}
	return rest[:i], true
}

// CandidateRoot is the server-only namespace a combined result is published under.
// It lives here rather than in forge/landing so the runner can read the trust of a
// ref without importing the landing rules.
const CandidateRoot = "refs/vole/candidates/"

// TrustNamespace names the cache namespace a run's ref belongs to. A contributor
// branch and a combined result derived from one are both untrusted code, and a
// cache is shared mutable state: they may not seed the cache a protected branch
// builds into. Everything else is direct.
func TrustNamespace(ref string) string {
	if name, ok := ContributorRefName(ref); ok {
		return "contrib-" + name
	}
	if rest, ok := strings.CutPrefix(ref, CandidateRoot+"contrib/"); ok {
		if i := strings.IndexByte(rest, '/'); i > 0 {
			return "contrib-" + rest[:i]
		}
	}
	return "direct"
}

// CanDiscuss covers filing issues and commenting. The Contribute role may do
// this without being able to move a shared branch.
func (a *ACL) CanDiscuss(user string) bool { return a.RoleFor(user).AtLeast(Contribute) }

// CanOpenRequest covers opening a change request. The head must still be a
// branch the caller may push: the web checks the contributor namespace.
func (a *ACL) CanOpenRequest(user string) bool { return a.RoleFor(user).AtLeast(Contribute) }

// CanPush says the account may push somewhere. Which refs the Contribute role
// may write is a namespace question and needs the account *name*, not the id the ACL
// is keyed by, so that half of the rule lives where the push is gate-kept: the
// pre-receive hook, which has the name the SSH key resolved to.
func (a *ACL) CanPush(user string) bool { return a.RoleFor(user).AtLeast(Contribute) }

// CanTriage covers changing somebody else's issue: labels, assignees, state.
func (a *ACL) CanTriage(user string) bool { return a.RoleFor(user).AtLeast(Maintain) }

// CanApprove covers review approvals. Self-approval is a separate check against
// the request's author id.
func (a *ACL) CanApprove(user string) bool { return a.RoleFor(user).AtLeast(Maintain) }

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
