package landing

import (
	"fmt"
	"sort"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/metadata"
)

// PathRequirement is one path-scoped rule that matched the paths a landing
// changes, together with the approvals the request currently has for it. It is
// reported on the landing plan so the page, the CLI and the gate can explain the
// same requirement without asking different questions.
type PathRequirement struct {
	Pattern      string
	Approvals    int
	Required     int
	Role         string
	Approvers    []string
	RequireHuman bool
	Satisfied    bool
	Missing      []string
}

// Requirement is the human-readable rule in one phrase.
func (p PathRequirement) Requirement() string {
	var s string
	if len(p.Approvers) > 0 {
		s = "approvals from " + strings.Join(p.Approvers, ", ")
		if role := p.Role; role != "" && role != "maintainer" {
			s += " (" + role + " role required)"
		}
	} else {
		role := p.Role
		if role == "" {
			role = "maintainer"
		}
		s = fmt.Sprintf("%d %s from %s or higher", p.Required, pluralNoun(p.Required, "approval", "approvals"), role)
	}
	if p.RequireHuman {
		s += " (human accounts only)"
	}
	return s
}

// Status is the current progress against the rule in one phrase.
func (p PathRequirement) Status() string {
	if p.Satisfied {
		return fmt.Sprintf("%d of %d satisfied", p.Approvals, p.Required)
	}
	if len(p.Missing) > 0 {
		return fmt.Sprintf("%d of %d — missing %s", p.Approvals, p.Required, strings.Join(p.Missing, ", "))
	}
	return fmt.Sprintf("%d of %d required", p.Approvals, p.Required)
}

// PathRequirements evaluates every path rule that matches the landing's changed
// paths against req's current base/head approvals. Rules are additive: every
// returned rule must be satisfied before the landing is allowed.
func (g Gate) PathRequirements(req *metadata.Request, newTip, oldTip string) ([]PathRequirement, error) {
	if g.ACL == nil || len(g.ACL.PathRules) == 0 || req == nil {
		return nil, nil
	}
	paths, err := changedPaths(g.Repo, oldTip, newTip)
	if err != nil {
		return nil, err
	}
	rules := g.ACL.MatchingPathRules(paths)
	out := make([]PathRequirement, 0, len(rules))
	for _, rule := range rules {
		p := PathRequirement{
			Pattern:      rule.Pattern,
			Required:     rule.RequiredApprovals(),
			Role:         rule.MinRole().String(),
			Approvers:    append([]string(nil), rule.Approvers...),
			RequireHuman: rule.RequireHuman,
		}
		approved := map[string]bool{}
		for _, a := range req.Approvals {
			if a.Head != req.Head || a.Base != req.Base {
				continue
			}
			// Self-approval is rejected when the request tree is parsed; keeping
			// the check here too means a hand-built request in a test cannot count.
			if a.Principal == req.Author {
				continue
			}
			if g.ACL.PathApprover(rule, a.Principal) {
				approved[a.Principal] = true
			}
		}
		if len(rule.Approvers) > 0 {
			for _, name := range rule.Approvers {
				if approved[name] {
					p.Approvals++
				} else {
					p.Missing = append(p.Missing, name)
				}
			}
			p.Satisfied = len(p.Missing) == 0
		} else {
			p.Approvals = len(approved)
			if p.Approvals > p.Required {
				p.Approvals = p.Required
			}
			p.Satisfied = p.Approvals >= p.Required
		}
		out = append(out, p)
	}
	return out, nil
}

// pathRefusal words the missing path approvals as one refusal. It returns "" when
// all matched rules are satisfied.
func pathRefusal(reqs []PathRequirement) string {
	var blocked []string
	for _, r := range reqs {
		if r.Satisfied {
			continue
		}
		blocked = append(blocked, fmt.Sprintf(
			"path rule %s requires %s (%s)", r.Pattern, r.Requirement(), r.Status()))
	}
	if len(blocked) == 0 {
		return ""
	}
	return "path policy blocks this landing: " + strings.Join(blocked, "; ")
}

func pathRulePatterns(reqs []PathRequirement) []string {
	var out []string
	for _, r := range reqs {
		if r.Satisfied {
			out = append(out, r.Pattern)
		}
	}
	return out
}

// changedPaths lists every repository path a landing writes, including both
// sides of a rename and deletions. A fast-forward diffs oldTip..newTip; a merge
// diffs the base tip against the combined result, which is exactly what lands.
// Creating or deleting a branch has no other commit to diff against, so the
// existing tree is the set of touched paths.
func changedPaths(repo *git.Repo, oldTip, newTip string) ([]string, error) {
	if repo == nil {
		return nil, fmt.Errorf("no repository to evaluate the path policy in")
	}
	oldValid := oldTip != "" && oldTip != git.ZeroSHA
	newValid := newTip != "" && newTip != git.ZeroSHA
	names := map[string]bool{}
	switch {
	case !oldValid && !newValid:
		return nil, nil
	case !oldValid:
		entries, err := repo.LsTreeR(newTip)
		if err != nil {
			return nil, fmt.Errorf("cannot list paths for path policy: %w", err)
		}
		for _, e := range entries {
			if e.Type == "blob" || e.Type == "commit" {
				names[e.Name] = true
			}
		}
	case !newValid:
		entries, err := repo.LsTreeR(oldTip)
		if err != nil {
			return nil, fmt.Errorf("cannot list paths for path policy: %w", err)
		}
		for _, e := range entries {
			if e.Type == "blob" || e.Type == "commit" {
				names[e.Name] = true
			}
		}
	default:
		status, err := repo.DiffStatusPaths(oldTip, newTip)
		if err != nil {
			return nil, fmt.Errorf("cannot list changed paths for path policy: %w", err)
		}
		for name := range status {
			names[name] = true
		}
	}
	out := make([]string, 0, len(names))
	for name := range names {
		out = append(out, name)
	}
	sort.Strings(out)
	return out, nil
}
