package web

// The two token inputs: labels and assignees. Both are a set of names the chip UI
// (static/app.js) writes into hidden form fields, so the parsing and normalising
// of that set lives here rather than beside either issue page.

import (
	"sort"

	"github.com/rodent-software/vole/forge/access"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

// tokenPickerData is the small view model behind the token input. It is used for
// labels and assignees: Selected seeds the current set, All is what to suggest,
// and Item names the hidden form field the chip UI writes.
type tokenPickerData struct {
	Selected    []string
	All         []string
	Item        string
	Placeholder string
}

func tokenPicker(selected, all []string, item, placeholder string) tokenPickerData {
	return tokenPickerData{Selected: selected, All: all, Item: item, Placeholder: placeholder}
}

// assignableAccounts lists active accounts that can see this repository. A
// read-only account is still a valid assignee: the point is that they can read
// the issue they were given, even if they cannot comment on it.
func (w *Web) assignableAccounts(m *repo.Meta) []string {
	if w.Ident == nil {
		return nil
	}
	acl, err := m.ACL()
	if err != nil {
		return nil
	}
	snap := w.Ident.Snapshot()
	if snap == nil {
		return nil
	}
	var names []string
	for _, acct := range snap.ByName {
		if acct.Active() && acl.Can(acct.Name, access.Read) {
			names = append(names, acct.Name)
		}
	}
	sort.Strings(names)
	return names
}

// unknownNames reports names that are not in the allowed set. It keeps the
// browser from storing an assignee nobody can resolve.
func unknownNames(want, allowed []string) []string {
	set := map[string]bool{}
	for _, n := range allowed {
		set[n] = true
	}
	var bad []string
	for _, n := range want {
		if !set[n] {
			bad = append(bad, n)
		}
	}
	return bad
}

// mergeNames returns the union of two name lists, sorted, without duplicates.
func mergeNames(a, b []string) []string {
	set := map[string]bool{}
	for _, n := range a {
		set[n] = true
	}
	for _, n := range b {
		set[n] = true
	}
	return metadata.SortedNames(set)
}

// normalizeLabelSet is what the browser writes: NormalizeLabels plus dedupe, so
// checking two spellings of the same label cannot store it twice.
func normalizeLabelSet(in []string) []string {
	set := map[string]bool{}
	for _, v := range metadata.NormalizeLabels(in) {
		set[v] = true
	}
	return metadata.SortedNames(set)
}

// sameStrings compares the normalised label lists a writer would store.
func sameStrings(a, b []string) bool {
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
