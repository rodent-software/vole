package web

// The activity feed as a stream.
//
// The rows come from forge/index (`Activity` and `ActivityCount`), which orders
// and limits them in SQL: a page no longer costs the whole history in this
// process. Releases are the one event source that is not an index row — a tag is
// a ref, not metadata — so their events are read from git (one call per
// repository, only when the feed can show a release) and merged with the page in
// time order. Tags are few, so that part does not grow with history.

import (
	"sort"
	"strings"
	"time"

	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/forge/repo"
)

// activityTagEvents reads the release events for the repositories in scope. A
// feed that cannot show a release, or is filtered by assignee (a tag has none),
// does not spend the git call.
func (w *Web) activityTagEvents(metas []*repo.Meta, kind, actor, assignee string, withRepo bool) []activityEvent {
	if kind != "" && kind != "release" {
		return nil
	}
	if assignee != "" {
		return nil
	}
	var out []activityEvent
	for _, m := range metas {
		tags, err := m.Git().Tags()
		if err != nil {
			continue
		}
		for _, t := range tags {
			if actor != "" && t.Tagger != actor {
				continue
			}
			ev := activityEvent{
				Kind: "release", Icon: "tag", Time: time.Unix(t.When, 0).UTC(),
				Actor: t.Tagger, ActorName: t.Tagger, Title: t.Name, Detail: "released",
				URL: "/r/" + m.Name + "/releases/" + t.Name,
			}
			if withRepo {
				ev.Repo = m.Name
			}
			out = append(out, ev)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Time.After(out[j].Time) })
	return out
}

// activityEventFromRow maps one database row to the event a template renders.
func (w *Web) activityEventFromRow(row index.ActivityRow, repoName string, withRepo bool) activityEvent {
	ev := activityEvent{
		Time: time.Unix(row.At, 0).UTC(), Actor: w.who(row.Actor), ActorName: row.Actor,
		Title: row.Title, Assignees: splitAssignees(row.Assignees),
	}
	if withRepo {
		ev.Repo = repoName
	}
	base := "/r/" + repoName
	switch row.Event {
	case "issue_open":
		ev.Kind, ev.Icon, ev.Detail = "issue", "circle-dot", "opened issue"
		ev.URL = base + "/issues/" + row.ID
	case "issue_comment":
		ev.Kind, ev.Icon, ev.Detail = "issue", "message-square", "commented on issue"
		ev.URL = base + "/issues/" + row.Parent + "#c-" + row.ID
	case "request_open":
		ev.Kind, ev.Icon, ev.Detail = "change", "git-pull-request", "opened change"
		ev.URL = base + "/requests/" + row.ID
	case "request_comment":
		ev.Kind, ev.Icon, ev.Detail = "change", "message-square", "commented on change"
		ev.URL = base + "/requests/" + row.Parent + "#c-" + row.ID
	case "approval":
		ev.Kind, ev.Icon, ev.Detail = "change", "check", "approved change"
		ev.URL = base + "/requests/" + row.ID
	case "state_issue":
		ev.Kind, ev.Icon, ev.Detail = "issue", "circle-dot", issueStateDetail(row.State)
		ev.URL = base + "/issues/" + row.ID
	case "state_request":
		ev.Kind, ev.Icon, ev.Detail = "change", "git-pull-request", requestStateDetail(row.State)
		ev.URL = base + "/requests/" + row.ID
	}
	return ev
}

// activityPage returns one page of the feed and the pager that describes it. The
// page is the SQL stream merged with the tag events, so the two sources share one
// chronological order and one total.
func (w *Web) activityPage(repoIDs []string, metas []*repo.Meta, names map[string]string,
	kind, actor, assignee string, withRepo bool, number, perPage int,
	urlFor func(int) string, label string) ([]activityEvent, pager, error) {
	count, err := w.Index.ActivityCount(repoIDs, kind, actor, assignee)
	if err != nil {
		return nil, pager{}, err
	}
	tags := w.activityTagEvents(metas, kind, actor, assignee, withRepo)
	p := newPager(count+len(tags), perPage, number, urlFor)
	p.Label = label
	if p.Total == 0 {
		return nil, p, nil
	}
	from, to := p.rows()
	rows, err := w.Index.Activity(repoIDs, kind, actor, assignee, to)
	if err != nil {
		return nil, p, err
	}
	events := make([]activityEvent, 0, len(rows)+len(tags))
	for _, row := range rows {
		events = append(events, w.activityEventFromRow(row, names[row.RepoID], withRepo))
	}
	return mergeActivity(events, tags, from, to-from), p, nil
}

// mergeActivity interleaves two time-ordered lists and takes one page. SQL events
// come first on a tie, which is the order the in-memory feed used (releases were
// added last).
func mergeActivity(sqlEvents, tags []activityEvent, from, limit int) []activityEvent {
	all := make([]activityEvent, 0, len(sqlEvents)+len(tags))
	i, j := 0, 0
	for i < len(sqlEvents) && j < len(tags) {
		if tags[j].Time.After(sqlEvents[i].Time) {
			all = append(all, tags[j])
			j++
			continue
		}
		all = append(all, sqlEvents[i])
		i++
	}
	all = append(all, sqlEvents[i:]...)
	all = append(all, tags[j:]...)
	if from >= len(all) {
		return nil
	}
	if from+limit > len(all) {
		limit = len(all) - from
	}
	return all[from : from+limit]
}

func splitAssignees(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x1f")
}
