package git

// Repository statistics. These are read from git on demand and never stored:
// the same rule as every other page, and it means a stat cannot go stale after a
// push. The calls are bounded (one shortlog, one tree walk) because the overview
// is the first page a visitor sees.

import (
	"fmt"
	"strconv"
	"strings"
)

// Contributor is one author in shortlog order (most commits first).
type Contributor struct {
	Name    string
	Email   string
	Commits int
}

// Contributors summarises the authors reachable from rev. Merge commits are
// excluded: a maintainer who merges ten branches did not write those changes,
// and counting the merges would rank them above the people who did.
func (r *Repo) Contributors(rev string) ([]Contributor, error) {
	if rev == "" {
		return nil, nil
	}
	out, errs, err := r.run(nil, "shortlog", "-sne", "--no-merges", rev)
	if err != nil {
		return nil, fmt.Errorf("shortlog %s: %w: %s", rev, err, errs)
	}
	var list []Contributor
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		count, identity, ok := strings.Cut(line, "\t")
		if !ok {
			// shortlog separates with a tab; a line without one is not a record.
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(count))
		if err != nil || n == 0 {
			continue
		}
		name, email := splitIdentity(identity)
		list = append(list, Contributor{Name: name, Email: email, Commits: n})
	}
	return list, nil
}

// splitIdentity turns "Name <email>" into its parts. A malformed identity keeps
// the whole string as the name rather than dropping the author.
func splitIdentity(s string) (name, email string) {
	s = strings.TrimSpace(s)
	i := strings.LastIndex(s, " <")
	if i < 0 || !strings.HasSuffix(s, ">") {
		return s, ""
	}
	return strings.TrimSpace(s[:i]), s[i+2 : len(s)-1]
}
