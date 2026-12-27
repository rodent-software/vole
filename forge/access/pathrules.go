package access

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

const (
	// MaxPathRules bounds the stored path policy list. A repository policy is
	// meant to name a handful of contracts, not to become a second file tree.
	MaxPathRules = 64
	// MaxPathPatternBytes bounds one repository-relative path pattern.
	MaxPathPatternBytes = 256
	// MaxPathApprovals bounds an approval count in one path rule.
	MaxPathApprovals = 64
	// MaxPathApprovers bounds named approvers in one path rule.
	MaxPathApprovers = 64
)

var pathAccountRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,31}$`)

// PathRule is one path-scoped merge requirement. Rules are additive with the
// repository's global approval policy: a rule never removes the global gate,
// and every matching rule must be satisfied.
//
// A rule has one of two approval shapes:
//
//   - count: Approvals is the number of eligible approvals required, from
//     active accounts holding Role or higher;
//   - named: Approvers lists the accounts whose approvals are required (all of
//     them), each still active and at Role or higher.
//
// RequireHuman excludes bot accounts from satisfying this rule. Role defaults to
// maintainer; a path rule can strengthen the role requirement to maintainer or
// admin, never weaken the repository's normal eligible-approver rule.
type PathRule struct {
	Pattern      string   `json:"pattern"`
	Approvals    int      `json:"approvals,omitempty"`
	Role         string   `json:"role,omitempty"`
	Approvers    []string `json:"approvers,omitempty"`
	RequireHuman bool     `json:"require_human,omitempty"`
}

// RequiredApprovals is how many distinct approvals this rule needs. Named
// approver rules need every listed account; count rules need Approvals (with
// the omitted-value default of one).
func (r PathRule) RequiredApprovals() int {
	if len(r.Approvers) > 0 {
		return len(r.Approvers)
	}
	if r.Approvals <= 0 {
		return 1
	}
	return r.Approvals
}

// MinRole is the minimum repository role an approval must hold to count for
// this rule. The canonical value is always maintainer or admin.
func (r PathRule) MinRole() Role {
	role, err := ParseRole(r.Role)
	if err != nil || role < Maintain {
		return Maintain
	}
	return role
}

// ValidatePathPattern accepts repository-relative glob patterns. `*`, `?` and
// character classes match within one path segment; a whole segment `**` matches
// zero or more segments. Paths are case-sensitive and use `/`. A pattern without
// a slash is rooted at the repository root, like every other pattern here.
func ValidatePathPattern(pattern string) error {
	if pattern == "" {
		return fmt.Errorf("a path pattern cannot be empty")
	}
	if len(pattern) > MaxPathPatternBytes {
		return fmt.Errorf("path pattern %q is %d bytes, limit %d", pattern, len(pattern), MaxPathPatternBytes)
	}
	if pattern != strings.TrimSpace(pattern) || strings.ContainsFunc(pattern, unicode.IsControl) || strings.ContainsAny(pattern, " \t\r\n") {
		return fmt.Errorf("path pattern %q cannot contain whitespace or control characters", pattern)
	}
	if strings.HasPrefix(pattern, "/") {
		return fmt.Errorf("path pattern %q must be repository-relative, without a leading slash", pattern)
	}
	if strings.HasSuffix(pattern, "/") {
		return fmt.Errorf("path pattern %q cannot end in a slash; use %q to protect everything below it", pattern, pattern+"**")
	}
	if strings.Contains(pattern, "\\") {
		return fmt.Errorf("path pattern %q cannot contain a backslash; Git paths use /", pattern)
	}
	segments := strings.Split(pattern, "/")
	for _, seg := range segments {
		switch {
		case seg == "":
			return fmt.Errorf("path pattern %q cannot contain an empty path segment", pattern)
		case seg == "." || seg == "..":
			return fmt.Errorf("path pattern %q cannot contain %q", pattern, seg)
		case seg != "**" && strings.Contains(seg, "**"):
			return fmt.Errorf("path pattern %q may only use ** as a whole path segment", pattern)
		}
		if seg == "**" {
			continue
		}
		if _, err := path.Match(seg, "probe"); err != nil {
			return fmt.Errorf("path pattern %q has invalid wildcard syntax: %w", pattern, err)
		}
	}
	return nil
}

// NormalizePathRule validates one rule, fills defaults, and returns its
// canonical form. Approver names are sorted and de-duplicated.
func NormalizePathRule(r PathRule) (PathRule, error) {
	if err := ValidatePathPattern(r.Pattern); err != nil {
		return PathRule{}, err
	}
	if r.Approvals < 0 {
		return PathRule{}, fmt.Errorf("path rule %q: approvals cannot be negative", r.Pattern)
	}
	if r.Approvals > MaxPathApprovals {
		return PathRule{}, fmt.Errorf("path rule %q: approvals %d exceeds limit %d", r.Pattern, r.Approvals, MaxPathApprovals)
	}
	if len(r.Approvers) > 0 {
		if r.Approvals > 0 {
			return PathRule{}, fmt.Errorf("path rule %q: use either approvals or approvers, not both", r.Pattern)
		}
		if len(r.Approvers) > MaxPathApprovers {
			return PathRule{}, fmt.Errorf("path rule %q: %d named approvers exceeds limit %d", r.Pattern, len(r.Approvers), MaxPathApprovers)
		}
		seen := map[string]bool{}
		approvers := make([]string, 0, len(r.Approvers))
		for _, name := range r.Approvers {
			name = strings.TrimSpace(name)
			if !pathAccountRE.MatchString(name) {
				return PathRule{}, fmt.Errorf("path rule %q: %q is not an account name", r.Pattern, name)
			}
			if seen[name] {
				continue
			}
			seen[name] = true
			approvers = append(approvers, name)
		}
		sort.Strings(approvers)
		r.Approvers = approvers
	}
	if r.Approvals == 0 && len(r.Approvers) == 0 {
		r.Approvals = 1
	}
	role := Maintain
	if strings.TrimSpace(r.Role) != "" {
		parsed, err := ParseRole(r.Role)
		if err != nil {
			return PathRule{}, fmt.Errorf("path rule %q: %w", r.Pattern, err)
		}
		role = parsed
	}
	if role < Maintain {
		return PathRule{}, fmt.Errorf("path rule %q: approver role must be maintainer or admin, not %s", r.Pattern, role)
	}
	r.Role = role.String()
	return r, nil
}

// NormalizePathRules validates a whole policy list and returns canonical copies.
// Duplicate patterns are refused because two rules for one path make the policy
// ambiguous and one of them would silently be unreachable in the editor.
func NormalizePathRules(rules []PathRule) ([]PathRule, error) {
	if len(rules) > MaxPathRules {
		return nil, fmt.Errorf("%d path rules exceeds limit %d", len(rules), MaxPathRules)
	}
	seen := map[string]bool{}
	out := make([]PathRule, 0, len(rules))
	for _, r := range rules {
		n, err := NormalizePathRule(r)
		if err != nil {
			return nil, err
		}
		if seen[n.Pattern] {
			return nil, fmt.Errorf("path rule %q is listed more than once", n.Pattern)
		}
		seen[n.Pattern] = true
		out = append(out, n)
	}
	return out, nil
}

// ValidatePathRules reports whether a policy list is valid.
func ValidatePathRules(rules []PathRule) error {
	_, err := NormalizePathRules(rules)
	return err
}

// ParsePathRuleLine parses the compact one-line form used by the CLI and the
// settings editor:
//
//	<pattern> [approvals=<n> | approvers=<a,b>] [role=<maintainer|admin>] [human]
//
// The first token is always the pattern. Remaining tokens are key=value flags or
// the bare word human.
func ParsePathRuleLine(line string) (PathRule, error) {
	line = strings.TrimSpace(line)
	if line == "" {
		return PathRule{}, fmt.Errorf("an empty path rule is not valid")
	}
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return PathRule{}, fmt.Errorf("an empty path rule is not valid")
	}
	r := PathRule{Pattern: fields[0]}
	seen := map[string]bool{}
	for _, field := range fields[1:] {
		if field == "human" {
			if seen["human"] {
				return PathRule{}, fmt.Errorf("path rule %q: human is given more than once", r.Pattern)
			}
			seen["human"] = true
			r.RequireHuman = true
			continue
		}
		key, value, ok := strings.Cut(field, "=")
		if !ok || key == "" || value == "" {
			return PathRule{}, fmt.Errorf("path rule %q: %q is not key=value or human", r.Pattern, field)
		}
		if seen[key] {
			return PathRule{}, fmt.Errorf("path rule %q: %s is given more than once", r.Pattern, key)
		}
		seen[key] = true
		switch key {
		case "approvals":
			n, err := parseSmallInt(value, MaxPathApprovals)
			if err != nil || n < 1 {
				return PathRule{}, fmt.Errorf("path rule %q: approvals must be a number from 1 to %d", r.Pattern, MaxPathApprovals)
			}
			r.Approvals = n
		case "role":
			r.Role = value
		case "approvers":
			names := strings.Split(value, ",")
			if len(names) == 0 {
				return PathRule{}, fmt.Errorf("path rule %q: approvers cannot be empty", r.Pattern)
			}
			r.Approvers = names
		default:
			return PathRule{}, fmt.Errorf("path rule %q: unknown option %q", r.Pattern, key)
		}
	}
	return NormalizePathRule(r)
}

func parseSmallInt(s string, max int) (int, error) {
	n := 0
	if s == "" {
		return 0, fmt.Errorf("empty number")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, fmt.Errorf("not a number")
		}
		n = n*10 + int(s[i]-'0')
		if n > max {
			return 0, fmt.Errorf("too large")
		}
	}
	return n, nil
}

// FormatPathRule returns the canonical line for a normalized rule.
func FormatPathRule(r PathRule) string {
	parts := []string{r.Pattern}
	if len(r.Approvers) > 0 {
		parts = append(parts, "approvers="+strings.Join(r.Approvers, ","))
	} else {
		parts = append(parts, fmt.Sprintf("approvals=%d", r.RequiredApprovals()))
	}
	role := r.Role
	if role == "" {
		role = Maintain.String()
	}
	parts = append(parts, "role="+role)
	if r.RequireHuman {
		parts = append(parts, "human")
	}
	return strings.Join(parts, " ")
}

// MatchPath reports whether one repository-relative path matches the pattern.
func (r PathRule) MatchPath(name string) bool {
	return matchPathPattern(r.Pattern, name)
}

func matchPathPattern(pattern, name string) bool {
	if name == "" || strings.HasPrefix(name, "/") {
		return false
	}
	return matchPathSegments(strings.Split(pattern, "/"), strings.Split(name, "/"))
}

func matchPathSegments(pattern, name []string) bool {
	if len(pattern) == 0 {
		return len(name) == 0
	}
	if pattern[0] == "**" {
		for i := 0; i <= len(name); i++ {
			if matchPathSegments(pattern[1:], name[i:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	ok, err := path.Match(pattern[0], name[0])
	if err != nil || !ok {
		return false
	}
	return matchPathSegments(pattern[1:], name[1:])
}

// MatchingPathRules returns the rules that match at least one changed path, in
// policy order. Each matching rule is reported once, no matter how many changed
// paths match it.
func (a *ACL) MatchingPathRules(paths []string) []PathRule {
	if a == nil || len(a.PathRules) == 0 || len(paths) == 0 {
		return nil
	}
	var out []PathRule
	for _, rule := range a.PathRules {
		for _, name := range paths {
			if rule.MatchPath(name) {
				copied := rule
				copied.Approvers = append([]string(nil), rule.Approvers...)
				out = append(out, copied)
				break
			}
		}
	}
	return out
}

// IsBot reports whether the roster identifies this account as an automation
// identity. Without a roster attached no account is known to be a bot, which is
// only appropriate for a test with no bot callback.
func (a *ACL) IsBot(name string) bool {
	return a != nil && a.isBot != nil && a.isBot(name)
}

// PathApprover reports whether principal's approval counts for this rule. It
// applies the rule's role, named-approver, human and active-account limits; the
// caller still has to check that the approval names the current base and head.
func (a *ACL) PathApprover(rule PathRule, principal string) bool {
	if a == nil || principal == "" || !a.Active(principal) {
		return false
	}
	if a.RoleFor(principal) < rule.MinRole() {
		return false
	}
	if rule.RequireHuman && a.IsBot(principal) {
		return false
	}
	if len(rule.Approvers) > 0 {
		found := false
		for _, name := range rule.Approvers {
			if name == principal {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
