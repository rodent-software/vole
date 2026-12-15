package metadata

import (
	"sort"
	"strings"
)

// NormalizeLabels accepts what people type: a comma-separated list or the option
// repeated. Labels are sorted so the written file does not depend on argument
// order.
func NormalizeLabels(in []string) []string {
	var out []string
	for _, v := range in {
		for _, part := range strings.Split(v, ",") {
			if l := strings.TrimSpace(part); l != "" {
				out = append(out, l)
			}
		}
	}
	sort.Strings(out)
	return out
}

// NormalizeAssignees accepts an optional leading @, a comma-separated list, or
// the option repeated. Names are returned sorted and unique.
func NormalizeAssignees(in []string) []string {
	seen := map[string]bool{}
	for _, v := range in {
		for _, part := range strings.Split(v, ",") {
			n := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(part), "@"))
			if n != "" {
				seen[n] = true
			}
		}
	}
	return SortedNames(seen)
}

// SortedNames renders a set of names in the order the writer stores them.
func SortedNames(set map[string]bool) []string {
	if len(set) == 0 {
		return nil
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// SameNames reports whether have is already exactly set, so a command that
// changes nothing commits nothing.
func SameNames(have []string, set map[string]bool) bool {
	if len(have) != len(set) {
		return false
	}
	for _, n := range have {
		if !set[n] {
			return false
		}
	}
	return true
}

// IncludesAll reports whether every wanted value is present in have.
func IncludesAll(have, want []string) bool {
	if len(want) == 0 {
		return true
	}
	present := map[string]bool{}
	for _, v := range have {
		present[v] = true
	}
	for _, v := range want {
		if !present[v] {
			return false
		}
	}
	return true
}

// Same reports whether two issues would render to the same file. Slices are
// compared position by position because the writer sorts them: a different order
// is not a different file.
func Same(a, b Issue) bool {
	if a.Title != b.Title || a.State != b.State || a.Description != b.Description {
		return false
	}
	if !sameList(a.Labels, b.Labels) || !sameList(a.Assignees, b.Assignees) {
		return false
	}
	if len(a.Attachments) != len(b.Attachments) {
		return false
	}
	for i := range a.Attachments {
		if a.Attachments[i] != b.Attachments[i] {
			return false
		}
	}
	return true
}

func sameList(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
