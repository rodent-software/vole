package web

// The audit log tab: a read-only, paginated view of the instance's record of
// privileged actions. It shows the columns internal/audit writes and nothing
// else, newest first, because the file is the record and this page must not
// become a second one. A damaged line is skipped by the reader rather than
// failing the page; the file remains the authority.

import (
	"net/http"
	"strconv"
	"time"

	"github.com/rodent-software/vole/internal/audit"
)

// auditPerPage is how many records one page shows. An audit line is short, and
// the page is read for a specific action rather than skimmed, so a hundred rows
// is a screenful that still pages.
const auditPerPage = 100

// auditMaxPage bounds the page number so a hand-written query cannot overflow
// the offset arithmetic. A page past the end is simply empty.
const auditMaxPage = 1_000_000

type auditEntryView struct {
	Time    time.Time
	Action  string
	Actor   string
	Subject string
	Detail  string
}

type auditPageView struct {
	Entries  []auditEntryView
	Page     int
	HasNewer bool
	HasOlder bool
	NewerURL string
	OlderURL string
	Err      string
}

// adminOverviewAudit is how many recent records the overview shows before it
// hands the reader to the full log. It is a glance, not a second audit page.
const adminOverviewAudit = 6

// adminAuditSummary is the overview's short look at the log.
type adminAuditSummary struct {
	Entries []auditEntryView
	Err     string
}

func (w *Web) auditPath() string {
	if w.Cfg == nil {
		return ""
	}
	return w.Cfg.AuditLog()
}

func (w *Web) auditView(r *http.Request) auditPageView {
	v := auditPageView{Page: auditPageNumber(r.URL.Query().Get("page"))}
	entries, older, err := audit.Tail(w.auditPath(), (v.Page-1)*auditPerPage, auditPerPage)
	if err != nil {
		v.Err = err.Error()
		return v
	}
	v.Entries = auditEntryViews(entries)
	v.HasOlder = older
	v.HasNewer = v.Page > 1
	if v.HasNewer {
		v.NewerURL = auditURL(v.Page - 1)
	}
	if v.HasOlder {
		v.OlderURL = auditURL(v.Page + 1)
	}
	return v
}

func (w *Web) recentAudit() adminAuditSummary {
	var v adminAuditSummary
	entries, _, err := audit.Tail(w.auditPath(), 0, adminOverviewAudit)
	if err != nil {
		v.Err = err.Error()
		return v
	}
	v.Entries = auditEntryViews(entries)
	return v
}

func auditEntryViews(entries []audit.Entry) []auditEntryView {
	views := make([]auditEntryView, 0, len(entries))
	for _, e := range entries {
		views = append(views, auditEntryView{
			Time: e.Time, Action: e.Action, Actor: e.Actor,
			Subject: e.Subject, Detail: e.Detail,
		})
	}
	return views
}

func auditPageNumber(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 {
		return 1
	}
	if n > auditMaxPage {
		return auditMaxPage
	}
	return n
}

func auditURL(page int) string {
	if page <= 1 {
		return "/admin?tab=audit"
	}
	return "/admin?tab=audit&page=" + strconv.Itoa(page)
}
