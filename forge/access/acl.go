// The role model below is used by both
// the pre-receive hook and the web handlers so the two can never disagree.
package access

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"unicode"

	"rodent.software/vole/core/role"
)

// Role is the ordered access role. The vocabulary lives in core/role so a
// workflow can validate an author role without importing the access store.
type Role = role.Role

const (
	None       = role.None
	Read       = role.Read
	Contribute = role.Contribute
	Runner     = role.Runner
	Maintain   = role.Maintain
	Admin      = role.Admin
)

// ParseRole keeps the historical call shape.
func ParseRole(s string) (Role, error) { return role.Parse(s) }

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
	// RequireResolvedFindings gates landing a change request on every review
	// finding being resolved. Nil means true, so repositories get the review-debt
	// gate by default; false lets a repository land with open requests for changes.
	RequireResolvedFindings *bool `json:"require_resolved_findings,omitempty"`
	// PathRules add extra approval requirements when a change touching matching
	// paths lands on a protected branch. They are server-side policy: the rules
	// live with the ACL in the instance database, not in a file a change can edit.
	PathRules []PathRule `json:"path_rules,omitempty"`
	// instanceRole is not part of the repository document. The access store
	// attaches the roster's instance-wide role when it loads the ACL, so every
	// capability check below sees a global grant without every caller having to
	// pass it in. It is deliberately unexported: instance roles belong to the
	// account, and writing one into repo_acl would freeze it at that moment.
	instanceRole func(string) Role
	// active is the roster's answer to "is this account still active", attached by
	// the store beside instanceRole. An explicit entry outlives retirement
	// otherwise: the row stays after the account is retired, and a retired account
	// that still counts as an approver or a runner is a permission nobody revoked.
	// Nil means the caller has no roster (a test).
	active func(string) bool
	// isBot answers whether an account is an automation identity, attached by the
	// store beside active. A path rule with RequireHuman uses it.
	isBot func(string) bool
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
// for this repository. The runner role is the trust decision: an account allowed
// to execute this repository's code and publish its declared outputs may have its
// result believed. Maintainers and admins sit above it, so they count too; a
// retired account never does. The decision is per-repository because running code
// is a per-repository grant, not an instance-wide one.
func (a *ACL) CanReport(accountID string) bool {
	if accountID == "" || !a.Active(accountID) {
		return false
	}
	return a.RoleFor(accountID).AtLeast(Runner)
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

// RequiresResolvedFindings resolves the nil-means-true rule for the merge gate.
func (a *ACL) RequiresResolvedFindings() bool {
	if a == nil || a.RequireResolvedFindings == nil {
		return true
	}
	return *a.RequireResolvedFindings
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

// aclDocument is the on-disk shape of a rule set. Runners is the retired
// allowlist: it is read so an upgrade can fold each entry into the runner role,
// and it is never written. A rule set produced by this build has no such field.
type aclDocument struct {
	Version                 int               `json:"version"`
	Default                 string            `json:"default"`
	Entries                 map[string]string `json:"entries"`
	Protected               []string          `json:"protected,omitempty"`
	ApprovalsRequired       *int              `json:"approvals_required,omitempty"`
	ChecksRequired          *bool             `json:"checks_required,omitempty"`
	RequireLinkedIssue      bool              `json:"require_linked_issue,omitempty"`
	RequireResolvedFindings *bool             `json:"require_resolved_findings,omitempty"`
	PathRules               []PathRule        `json:"path_rules,omitempty"`
	Runners                 []string          `json:"runners,omitempty"`
}

func Parse(data []byte) (*ACL, error) {
	var doc aclDocument
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("acl: %w", err)
	}
	a := &ACL{
		Version: doc.Version, Default: doc.Default, Entries: doc.Entries,
		Protected: doc.Protected, ApprovalsRequired: doc.ApprovalsRequired,
		ChecksRequired: doc.ChecksRequired, RequireLinkedIssue: doc.RequireLinkedIssue,
		RequireResolvedFindings: doc.RequireResolvedFindings,
		PathRules:               doc.PathRules,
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
	pathRules, err := NormalizePathRules(a.PathRules)
	if err != nil {
		return nil, err
	}
	a.PathRules = pathRules
	for k, v := range a.Entries {
		role, err := ParseRole(v)
		if err != nil {
			return nil, fmt.Errorf("acl entry %q: %w", k, err)
		}
		a.Entries[k] = role.String()
	}
	// The runner allowlist became a role. An account named there was trusted to
	// run this repository's code, so it becomes a runner unless the rule set
	// already gives it more. The comparison uses the repository role, not the
	// instance overlay: an instance maintainer is already a runner on public
	// repositories, and adding an explicit entry must not lower that.
	for _, name := range doc.Runners {
		name = strings.TrimSpace(name)
		if name == "" || a.RepositoryRoleFor(name) >= Runner {
			continue
		}
		a.Entries[name] = Runner.String()
	}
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

// ValidateProtectedPattern checks a pattern where an operator writes it, because
// a pattern IsProtected can never match is worse than none at all: the repository
// reads as protected while the branch is open. Only the two shapes IsProtected
// understands are accepted, an exact ref and a ref prefix ending in one "*", and
// the ref part must be a name Git could actually store. A prefix for a namespace
// with nothing in it yet is allowed: "refs/heads/release/*" is a legitimate rule
// for the first release branch.
//
// The rule lives here, not in the CLI, so the browser form and any other writer
// cannot store what the CLI refuses.
func ValidateProtectedPattern(pattern string) error {
	if pattern == "" {
		return errors.New(`a protected pattern cannot be empty: name a ref, as in "refs/heads/main"`)
	}
	if pattern != strings.TrimSpace(pattern) || strings.ContainsFunc(pattern, unicode.IsControl) {
		return fmt.Errorf("protected pattern %q cannot match any ref: it carries whitespace or control characters", pattern)
	}
	if !strings.HasPrefix(pattern, "refs/") {
		if fixed, ok := likelyRef(pattern); ok {
			return fmt.Errorf("protected pattern %q cannot match any ref: did you mean %q?", pattern, fixed)
		}
		return fmt.Errorf(`protected pattern %q cannot match any ref: it must start with "refs/", like "refs/heads/main"`, pattern)
	}
	if fixed, ok := likelyRef(pattern); ok {
		return fmt.Errorf("protected pattern %q cannot match any ref: did you mean %q?", pattern, fixed)
	}
	prefix := strings.HasSuffix(pattern, "*")
	if n := strings.Count(pattern, "*"); n > 1 || (n == 1 && !prefix) {
		return fmt.Errorf(`protected pattern %q cannot match any ref: the only wildcard understood is one trailing "*", as in "refs/heads/release/*"`, pattern)
	}
	base := strings.TrimSuffix(pattern, "*")
	// "refs/*" is the one base with no name left after the wildcard; it matches
	// every ref by design and there is nothing further to check.
	if prefix && base == "refs/" {
		return nil
	}
	// A prefix names the namespace refs live in, so its trailing slash is the
	// boundary the wildcard stands in for, and the name before it may end in a
	// dot or ".lock" the way a real ref may not.
	name := base
	if prefix {
		name = strings.TrimSuffix(base, "/")
	}
	if reason := refNameProblem(name, !prefix); reason != "" {
		if !prefix && strings.HasSuffix(base, "/") {
			return fmt.Errorf("protected pattern %q cannot match any ref: %s; use %q to protect everything beneath it", pattern, reason, base+"*")
		}
		return fmt.Errorf("protected pattern %q cannot match any ref: %s", pattern, reason)
	}
	// A ref is at least a category and a name (refs/heads/main), so a base that
	// stops after one slash names a category the repository does not store.
	if !prefix && strings.Count(base, "/") < 2 {
		return fmt.Errorf("protected pattern %q names a ref category, not a ref: use %q to protect everything in it", pattern, base+"/*")
	}
	return nil
}

// ValidateProtectedPatterns is ValidateProtectedPattern for a whole list, so a
// surface that accepts several patterns rejects the first bad one before it
// writes any of them.
func ValidateProtectedPatterns(patterns []string) error {
	for _, p := range patterns {
		if err := ValidateProtectedPattern(p); err != nil {
			return err
		}
	}
	return nil
}

// likelyRef turns the singular category names Git does not use into the ref the
// operator probably meant. A one-letter slip is the whole difference between a
// protected branch and a rule that never fires.
func likelyRef(pattern string) (string, bool) {
	for _, fix := range []struct{ wrong, right string }{
		{"refs/head/", "refs/heads/"},
		{"refs/tag/", "refs/tags/"},
		{"heads/", "refs/heads/"},
		{"tags/", "refs/tags/"},
	} {
		if rest, ok := strings.CutPrefix(pattern, fix.wrong); ok {
			return fix.right + rest, true
		}
	}
	return "", false
}

// refNameProblem reports why a string cannot be a ref name, using git's own
// ref-format rules, or "" when it can. exact says the whole string is the ref;
// without it the string is a prefix a wildcard stands after, so its last element
// is incomplete and the rules about how a name ends do not apply.
func refNameProblem(name string, exact bool) string {
	switch {
	case strings.Contains(name, "//"):
		return "a ref never contains an empty path component"
	case strings.Contains(name, ".."):
		return `a ref never contains ".."`
	case strings.Contains(name, "@{"):
		return `a ref never contains "@{"`
	case strings.ContainsAny(name, " ~^:?*[\\"):
		return `a ref never contains a space or one of ~ ^ : ? * [ \`
	case name == "refs":
		return `a ref has a category and a name, not "refs" alone`
	case strings.HasSuffix(name, "/"):
		return "a ref never ends in a slash"
	}
	if exact {
		switch {
		case strings.HasSuffix(name, "."):
			return "a ref never ends in a dot"
		case strings.HasSuffix(name, ".lock"):
			return `a ref never ends in ".lock"`
		}
	}
	return ""
}

// IsProtected reports whether ref matches a protected pattern. Patterns are an
// exact ref or a trailing "*" prefix such as "refs/heads/release/*". Every
// pattern stored through ValidateProtectedPattern is one of the two.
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
