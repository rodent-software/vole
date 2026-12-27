package web

// The `#42` alias at the web boundary.
//
// A number is not stored and not authoritative: it is the creation rank of the
// entity in the metadata branch's history (metadata.Numbers). The index keeps a
// copy so a page render does not walk history, and Ensure refreshes that copy
// whenever the branch moves. Every surface here reads the same table, so the
// number on the list page, the number in the URL and the number in a body agree.

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	voleid "rodent.software/vole/core/id"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/metadata"
)

// entityNumbers returns a repo's numbers, keyed by entity id, refreshing the
// derived rows if the metadata branch moved. A repo whose branch cannot be read
// gets an empty map: an unnumbered page is better than a failed one, and the
// templates render a missing number as `#?` rather than `#0`.
func (w *Web) entityNumbers(memo *requestMemo, m *repo.Meta) map[string]int {
	if err := w.ensureIndex(memo, m); err != nil {
		return map[string]int{}
	}
	nums, err := w.Index.Numbers(m.ID)
	if err != nil {
		return map[string]int{}
	}
	return nums
}

// numberLabel renders a number the way every surface writes it. Zero means the
// branch did not number the entity, which is a fact worth showing as unknown
// rather than as a number nobody assigned.
func numberLabel(number int) string {
	if number < 1 {
		return "#?"
	}
	return "#" + strconv.Itoa(number)
}

// numberedTitle names a page from the part the reader asked for to the place it
// lives: the number and title first, then a section when the page is a tab of
// the item, then the repository. The chrome appends the site name, so a
// browser tab or a bookmark reads most specific first. An empty section or
// repository is left out rather than rendered as a dangling separator.
func numberedTitle(number int, title, section, repo string) string {
	parts := []string{numberLabel(number) + " " + title}
	if section != "" {
		parts = append(parts, section)
	}
	if repo != "" {
		parts = append(parts, repo)
	}
	return strings.Join(parts, " · ")
}

// resolveCloses turns `42` and `#42` in a Closes field into the issue's ULID, the
// form the file stores. A number that names a change request is refused: a request
// cannot close a request, and the author is still looking at the form.
func (w *Web) resolveCloses(m *repo.Meta, values []string) ([]string, error) {
	out := make([]string, 0, len(values))
	nums := false
	for _, v := range values {
		num, ok := metadata.ParseNumber(v)
		if !ok {
			if v = metadata.TrimReference(v); v != "" {
				out = append(out, v)
			}
			continue
		}
		if !nums {
			// One refresh for the whole field, not one per number.
			if err := w.Index.Ensure(m); err != nil {
				return nil, fmt.Errorf("issue numbering unavailable: %w", err)
			}
			nums = true
		}
		id, kind, ok := w.Index.ByNumber(m.ID, num)
		if !ok {
			return nil, fmt.Errorf("no issue or change is #%d", num)
		}
		if kind != metadata.KindIssue {
			return nil, fmt.Errorf("#%d is a change, not an issue", num)
		}
		out = append(out, id)
	}
	return out, nil
}

// NumberAlias is /<name>/n/<alias>: one link that works for an issue and for a
// change request. The alias is either the `#42` number or a full durable ULID.
// A body can say `#42` or `#<ulid>` before anyone knows which kind it is, and the
// redirect resolves the question from the index instead of guessing.
func (w *Web) NumberAlias(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	ref := strings.ToUpper(metadata.TrimReference(r.PathValue("num")))
	num, isNumber := metadata.ParseNumber(ref)
	if !isNumber && !voleid.Valid(ref) {
		w.notFound(rw, r)
		return
	}
	if err := w.ensureIndex(memoOf(r), m); err != nil {
		w.serverError(rw, r, "number index unavailable: "+err.Error())
		return
	}
	var id, kind string
	if isNumber {
		id, kind, ok = w.Index.ByNumber(m.ID, num)
	} else {
		_, kind, ok = w.Index.Number(m.ID, ref)
		if ok {
			id = ref
		}
	}
	if !ok {
		w.notFound(rw, r)
		return
	}
	section := "issues"
	if kind == metadata.KindRequest {
		section = "changes"
	}
	http.Redirect(rw, r, "/"+m.Name+"/"+section+"/"+id, http.StatusSeeOther)
}
