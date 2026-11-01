package web

// The activity feed as a page of events.
//
// The rows come from forge/index (`Events` and `EventCount`), which keeps a row
// per feed event with a (repository, time) index: a page is an index range read,
// and an unfiltered page total is a stored count. Releases are rows there too, so
// nothing is fetched from git to render a page.

import (
	"strings"
	"time"

	"github.com/rodent-software/vole/forge/index"
)

// activityEventFromRow maps one indexed event to the event a template renders.
func (w *Web) activityEventFromRow(row index.EventRow, repoName string, withRepo bool) activityEvent {
	ev := activityEvent{
		Time: time.Unix(row.At, 0).UTC(), ActorName: row.Actor,
		Title: row.Title, Assignees: splitAssignees(row.Assignees),
	}
	if withRepo {
		ev.Repo = repoName
	}
	base := "/r/" + repoName
	switch row.Kind {
	case "release":
		ev.Kind, ev.Icon, ev.Detail = "release", "tag", "released"
		ev.Actor = row.Actor // the tagger identity, as the tag records it
		// A tag's tagger is a Git identity, not the credential that proves an
		// account, so it is shown as text and never linked to a profile.
		ev.ActorName = ""
		ev.URL = base + "/releases/" + row.EntityID
		return ev
	case "issue":
		ev.Kind, ev.Icon = "issue", "circle-dot"
	case "change":
		ev.Kind, ev.Icon = "change", "git-pull-request"
	}
	ev.Actor = w.who(row.Actor)
	switch row.Type {
	case "open":
		if row.Kind == "issue" {
			ev.Detail = "opened issue"
			ev.URL = base + "/issues/" + row.EntityID
		} else {
			ev.Detail = "opened change"
			ev.URL = base + "/requests/" + row.EntityID
		}
	case "comment":
		ev.Icon = "message-square"
		if row.Kind == "issue" {
			ev.Detail = "commented on issue"
			ev.URL = base + "/issues/" + row.ParentID + "#c-" + row.CommentID
		} else {
			ev.Detail = "commented on change"
			ev.URL = base + "/requests/" + row.ParentID + "#c-" + row.CommentID
		}
	case "approval":
		ev.Icon, ev.Detail = "check", "approved change"
		ev.URL = base + "/requests/" + row.EntityID
	case "state":
		if row.Kind == "issue" {
			ev.Detail = issueStateDetail(row.State)
			ev.URL = base + "/issues/" + row.EntityID
		} else {
			ev.Detail = requestStateDetail(row.State)
			ev.URL = base + "/requests/" + row.EntityID
		}
	}
	return ev
}

// activityPage returns one page of the feed and the pager that describes it.
func (w *Web) activityPage(repoIDs []string, names map[string]string,
	kind, actor, assignee string, withRepo bool, number, perPage int,
	urlFor func(int) string, label string) ([]activityEvent, pager, error) {
	count, err := w.Index.EventCount(repoIDs, kind, actor, assignee)
	if err != nil {
		return nil, pager{}, err
	}
	p := newPager(count, perPage, number, urlFor)
	p.Label = label
	if p.Total == 0 {
		return nil, p, nil
	}
	from, _ := p.rows()
	rows, err := w.Index.Events(repoIDs, kind, actor, assignee, perPage, from)
	if err != nil {
		return nil, p, err
	}
	events := make([]activityEvent, 0, len(rows))
	for _, row := range rows {
		events = append(events, w.activityEventFromRow(row, names[row.RepoID], withRepo))
	}
	return events, p, nil
}

func splitAssignees(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x1f")
}
