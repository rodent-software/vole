package web

// Presentation helpers that no single surface owns: relative time, avatar
// initials and colours, breadcrumbs, path validation, and the page control the
// list pages share. Nothing here reads a store or decides anything about
// access; a value it returns is only ever printed.

import (
	"fmt"
	"strings"
	"time"
)

func humanSince(t int64) string {
	if t == 0 {
		return ""
	}
	d := time.Since(time.Unix(t, 0))
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// initial is the one-letter avatar label. Account names are authoritative, so the first
// rune is enough; an empty name gets "?" rather than an empty circle.
func initial(name string) string {
	for _, r := range strings.TrimSpace(name) {
		return strings.ToUpper(string(r))
	}
	return "?"
}

// tone picks one of the avatar colour classes deterministically, so a person
// keeps the same colour on every page and between visits.
func tone(name string) int {
	var sum uint32
	for _, r := range name {
		sum = sum*31 + uint32(r)
	}
	return int(sum%7) + 1
}

func safePath(p string) bool {
	if strings.Contains(p, "\x00") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	return true
}

type crumb struct {
	Name string
	Path string
}

func crumbs(p string) []crumb {
	var out []crumb
	cur := ""
	for _, seg := range strings.Split(p, "/") {
		if seg == "" {
			continue
		}
		if cur == "" {
			cur = seg
		} else {
			cur += "/" + seg
		}
		out = append(out, crumb{Name: seg, Path: cur})
	}
	return out
}

// listPageSize is how many rows one page of an issue or change-request list
// shows. The instance activity feed has its own, larger, page size (home.go).
const listPageSize = 25

// pager is one page of a list. The handler builds the URLs, so it keeps control
// of which filters survive; everything a template needs to draw the control is
// here, including the label and the fragment a page link swaps.
type pager struct {
	// Label names the nav for a screen reader ("Issue pages").
	Label string
	// Target is the HTMX selector a page link replaces. Empty navigates
	// normally, which is the no-JavaScript behaviour and the fallback.
	Target  string
	Page    int
	Pages   int
	Total   int
	Per     int
	From    int
	To      int
	PrevURL string
	NextURL string
}

func newPager(total, per, page int, urlFor func(int) string) pager {
	if per < 1 {
		per = 1
	}
	pages := (total + per - 1) / per
	if pages < 1 {
		pages = 1
	}
	if page < 1 {
		page = 1
	}
	if page > pages {
		page = pages
	}
	p := pager{Page: page, Pages: pages, Total: total, Per: per}
	if total > 0 {
		p.From = (page-1)*per + 1
		p.To = min(page*per, total)
	}
	if page > 1 {
		p.PrevURL = urlFor(page - 1)
	}
	if page < pages {
		p.NextURL = urlFor(page + 1)
	}
	return p
}

// forSwap names the control and the fragment it replaces, for a list that pages
// in place through HTMX. A list without it pages by navigation.
func (p pager) forSwap(label, target string) pager {
	p.Label = label
	p.Target = target
	return p
}

// rows returns the half-open range of rows on this page, so a handler that has
// already collected and counted them does not repeat the arithmetic.
func (p pager) rows() (int, int) {
	if p.Total == 0 {
		return 0, 0
	}
	return (p.Page - 1) * p.Per, p.To
}
