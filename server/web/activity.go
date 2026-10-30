package web

// The repository activity feed. It is derived, never stored: issues, changes,
// comments, and state changes come from the metadata branch; releases come from
// tags. Commits and CI runs are deliberately not events: the feed is for things
// people said and shipped. That means there is no notification table or unread
// state to keep in sync, and a private repository's feed follows the same read
// rule as every other page.

import (
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

// activityPage is how many events one page of the repository feed shows. The
// whole feed is paginated, so this is a reading size rather than a bound on how
// far back someone can look.
const activityPage = 50

type activityEvent struct {
	Kind      string
	Icon      string
	Time      time.Time
	Actor     string
	ActorName string
	Title     string
	Detail    string
	URL       string
	// Assignees is kept on issue events so a filter can narrow the feed to
	// "things assigned to me" without changing the event source.
	Assignees []string
	// Repo is set only by the instance-wide feed, so an event row can name the
	// repository it came from without every repository page repeating itself.
	Repo string
}

type activityActor struct {
	Name  string
	Label string
}

type activityFeed struct {
	Events    []activityEvent
	Assignees []string
	// Summary fields describe the repository itself rather than the feed. The
	// landing page builds its cards from the same read, so listing a repository
	// costs one pass instead of one for the card and another for the events.
	LastCommit  *git.Commit
	LastTag     *git.Tag
	OpenIssues  int
	OpenChanges int
}

type activityView struct {
	Page
	Name      string
	Kind      string
	Actor     string
	Assignee  string
	Actors    []activityActor
	Assignees []string
	Events    []activityEvent
	Pager     pager
}

func normalizeActivityKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "issue", "issues":
		return "issue"
	case "change", "changes":
		return "change"
	case "release", "releases":
		return "release"
	}
	return ""
}

func (w *Web) repoActivity(memo *requestMemo, m *repo.Meta, kind, actor, assignee string, limit int) activityFeed {
	g := m.Git()
	var events []activityEvent
	var lastCommit *git.Commit
	var lastTag *git.Tag
	openIssues, openChanges := 0, 0

	var stateChanges []metadata.StateChange
	if kind == "" || kind == "issue" || kind == "change" {
		stateChanges = w.stateChanges(memo, m)
	}
	issuesByID := map[string]*activityIssue{}
	requestsByID := map[string]*activityRequest{}

	// The landing page card still needs the head commit; commits themselves are
	// not feed events, so only the newest one is read.
	if kind == "" {
		if commit, _ := g.RevParse(m.DefaultBranch); commit != "" {
			if commits, err := g.Log(commit, 1); err == nil && len(commits) > 0 {
				lastCommit = &commits[0]
			}
		}
	}

	if kind == "" || kind == "issue" {
		issues := w.activityIssues(memo, m)
		for i := range issues {
			iss := &issues[i]
			if iss.Open {
				openIssues++
			}
			issuesByID[iss.ID] = iss
			events = append(events, activityEvent{
				Kind: "issue", Icon: "circle-dot", Time: iss.Created,
				Actor: w.who(iss.Author), ActorName: iss.Author, Title: iss.Title,
				Detail: "opened issue", URL: "/r/" + m.Name + "/issues/" + iss.ID,
				Assignees: iss.Assignees,
			})
			for _, c := range iss.Comments {
				events = append(events, activityEvent{
					Kind: "issue", Icon: "message-square", Time: c.Created,
					Actor: w.who(c.Author), ActorName: c.Author, Title: iss.Title,
					Detail:    "commented on issue",
					URL:       "/r/" + m.Name + "/issues/" + iss.ID + "#c-" + c.ID,
					Assignees: iss.Assignees,
				})
			}
		}
	}

	if kind == "" || kind == "change" {
		requests := w.activityRequests(memo, m)
		for i := range requests {
			req := &requests[i]
			if req.Open {
				openChanges++
			}
			requestsByID[req.ID] = req
			events = append(events, activityEvent{
				Kind: "change", Icon: "git-pull-request", Time: req.Created,
				Actor: w.who(req.Author), ActorName: req.Author, Title: req.Title,
				Detail: "opened change", URL: "/r/" + m.Name + "/requests/" + req.ID,
			})
			for _, c := range req.Comments {
				events = append(events, activityEvent{
					Kind: "change", Icon: "message-square", Time: c.Created,
					Actor: w.who(c.Author), ActorName: c.Author, Title: req.Title,
					Detail: "commented on change",
					URL:    "/r/" + m.Name + "/requests/" + req.ID + "#c-" + c.ID,
				})
			}
			for _, a := range req.Approvals {
				events = append(events, activityEvent{
					Kind: "change", Icon: "check", Time: a.Created,
					Actor: w.who(a.Principal), ActorName: a.Principal, Title: req.Title,
					Detail: "approved change",
					URL:    "/r/" + m.Name + "/requests/" + req.ID,
				})
			}
		}
	}

	// State changes come from the metadata log rather than the current files:
	// a reopened issue is two events, and the file only knows the latest one.
	for _, sc := range stateChanges {
		switch sc.Kind {
		case "issue":
			if kind != "" && kind != "issue" {
				continue
			}
			iss := issuesByID[sc.ID]
			if iss == nil {
				continue
			}
			events = append(events, activityEvent{
				Kind: "issue", Icon: "circle-dot", Time: sc.Time,
				Actor: w.who(sc.Actor), ActorName: sc.Actor, Title: iss.Title,
				Detail: issueStateDetail(sc.State), URL: "/r/" + m.Name + "/issues/" + sc.ID,
				Assignees: iss.Assignees,
			})
		case "request":
			if kind != "" && kind != "change" {
				continue
			}
			req := requestsByID[sc.ID]
			if req == nil {
				continue
			}
			events = append(events, activityEvent{
				Kind: "change", Icon: "git-pull-request", Time: sc.Time,
				Actor: w.who(sc.Actor), ActorName: sc.Actor, Title: req.Title,
				Detail: requestStateDetail(sc.State), URL: "/r/" + m.Name + "/requests/" + sc.ID,
			})
		}
	}

	if kind == "" || kind == "release" {
		if tags, err := g.Tags(); err == nil {
			if len(tags) > 0 {
				lastTag = &tags[0]
			}
			for _, t := range tags {
				events = append(events, activityEvent{
					Kind: "release", Icon: "tag", Time: time.Unix(t.When, 0).UTC(),
					Actor: t.Tagger, ActorName: t.Tagger, Title: t.Name, Detail: "released",
					URL: "/r/" + m.Name + "/releases/" + t.Name,
				})
			}
		}
	}

	sort.SliceStable(events, func(i, j int) bool {
		return events[i].Time.After(events[j].Time)
	})
	assignees := activityAssignees(events)
	if actor != "" || assignee != "" {
		filtered := events[:0]
		for _, e := range events {
			if actor != "" && e.ActorName != actor {
				continue
			}
			if assignee != "" && !slices.Contains(e.Assignees, assignee) {
				continue
			}
			filtered = append(filtered, e)
		}
		events = filtered
	}
	// The activity pages want the whole feed (they paginate it); the home page
	// asks for what fits in its rail.
	if limit > 0 && len(events) > limit {
		events = events[:limit]
	}
	return activityFeed{
		Events: events, Assignees: assignees,
		LastCommit: lastCommit, LastTag: lastTag,
		OpenIssues: openIssues, OpenChanges: openChanges,
	}
}

// activityIssue, activityRequest, activityComment and activityApproval are the
// fields the feed needs, whichever store it reads them from: the index for a
// read request, git for a server without one.
type activityIssue struct {
	ID, Title, Author string
	Created           time.Time
	Open              bool
	Assignees         []string
	Comments          []activityComment
}

type activityRequest struct {
	ID, Title, Author string
	Created           time.Time
	Open              bool
	Comments          []activityComment
	Approvals         []activityApproval
}

type activityComment struct {
	ID, Author string
	Created    time.Time
}

type activityApproval struct {
	Principal string
	Created   time.Time
}

// activityIssues reads every issue and its comments, from the index when it is
// current and from git otherwise. The order is the id order git's tree listing
// gives, so equal timestamps sort the same either way.
func (w *Web) activityIssues(memo *requestMemo, m *repo.Meta) []activityIssue {
	if w.Index != nil {
		if err := w.ensureIndex(memo, m); err == nil {
			rows, err := w.Index.Issues(m.ID, index.Filter{})
			if err == nil {
				comments, err := w.Index.CommentSummaries(m.ID, index.KindIssueComment)
				if err == nil {
					byParent := map[string][]activityComment{}
					for _, c := range comments {
						byParent[c.Parent] = append(byParent[c.Parent], activityComment{ID: c.ID, Author: c.Author, Created: c.Created})
					}
					out := make([]activityIssue, 0, len(rows))
					for _, row := range rows {
						out = append(out, activityIssue{
							ID: row.ID, Title: row.Title, Author: row.Author, Created: row.Created,
							Open: row.State == "open", Assignees: row.Assignees, Comments: byParent[row.ID],
						})
					}
					sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
					return out
				}
			}
		}
	}
	issues, err := metadata.LoadIssues(m.Git(), metadata.Ref)
	if err != nil {
		return nil
	}
	out := make([]activityIssue, 0, len(issues))
	for _, iss := range issues {
		item := activityIssue{
			ID: iss.ID, Title: iss.Title, Author: iss.Author, Created: iss.Created,
			Open: iss.Open(), Assignees: iss.Assignees,
		}
		for _, c := range iss.Comments {
			item.Comments = append(item.Comments, activityComment{ID: c.ID, Author: c.Author, Created: c.Created})
		}
		out = append(out, item)
	}
	return out
}

// activityRequests is the same for change requests, including the approvals that
// are their own events.
func (w *Web) activityRequests(memo *requestMemo, m *repo.Meta) []activityRequest {
	if w.Index != nil {
		if err := w.ensureIndex(memo, m); err == nil {
			rows, err := w.Index.Requests(m.ID, index.RequestFilter{})
			if err == nil {
				comments, err := w.Index.CommentSummaries(m.ID, index.KindRequestComment)
				if err == nil {
					approvals, err := w.Index.AllApprovals(m.ID)
					if err == nil {
						byParent := map[string][]activityComment{}
						for _, c := range comments {
							byParent[c.Parent] = append(byParent[c.Parent], activityComment{ID: c.ID, Author: c.Author, Created: c.Created})
						}
						out := make([]activityRequest, 0, len(rows))
						for _, row := range rows {
							item := activityRequest{
								ID: row.ID, Title: row.Title, Author: row.Author,
								Created: row.Created, Open: row.State == "open",
								Comments: byParent[row.ID],
							}
							for _, a := range approvals[row.ID] {
								item.Approvals = append(item.Approvals, activityApproval{Principal: a.Principal, Created: a.Created})
							}
							out = append(out, item)
						}
						sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
						return out
					}
				}
			}
		}
	}
	list, err := w.requestsAt(memo, m)
	if err != nil {
		return nil
	}
	out := make([]activityRequest, 0, len(list))
	for _, req := range list {
		item := activityRequest{
			ID: req.ID, Title: req.Title, Author: req.Author, Created: req.Created,
			Open: req.Open(),
		}
		for _, c := range req.Comments {
			item.Comments = append(item.Comments, activityComment{ID: c.ID, Author: c.Author, Created: c.Created})
		}
		for _, a := range req.Approvals {
			item.Approvals = append(item.Approvals, activityApproval{Principal: a.Principal, Created: a.Created})
		}
		out = append(out, item)
	}
	return out
}

// repoActivityURL builds a page link for a repository's feed, keeping the
// filters so paging never widens what the reader asked for.
func repoActivityURL(name, kind, actor, assignee string) func(int) string {
	return func(n int) string {
		v := url.Values{}
		if kind != "" {
			v.Set("kind", kind)
		}
		if actor != "" {
			v.Set("actor", actor)
		}
		if assignee != "" {
			v.Set("assignee", assignee)
		}
		if n > 1 {
			v.Set("page", strconv.Itoa(n))
		}
		if q := v.Encode(); q != "" {
			return "/r/" + name + "/activity?" + q
		}
		return "/r/" + name + "/activity"
	}
}

// activityHistory is how far back the feed looks for state changes. The feed
// itself keeps fewer events; this is the window a closed issue has to be seen in.
const activityHistory = 200

// stateChanges reads closed, reopened and merged events from the index for a read
// request. A Web without an index, or a failed read, falls back to the metadata
// log, which is where the events come from either way.
func (w *Web) stateChanges(memo *requestMemo, m *repo.Meta) []metadata.StateChange {
	if w.Index != nil {
		if err := w.ensureIndex(memo, m); err == nil {
			if list, err := w.Index.StateChanges(m.ID, activityHistory); err == nil {
				return list
			}
		}
	}
	list, _ := metadata.LoadStateChanges(m.Git(), activityHistory)
	return list
}

func activityAssignees(events []activityEvent) []string {
	seen := map[string]bool{}
	var out []string
	for _, e := range events {
		for _, a := range e.Assignees {
			if a != "" && !seen[a] {
				seen[a] = true
				out = append(out, a)
			}
		}
	}
	sort.Strings(out)
	return out
}

func issueStateDetail(state string) string {
	if state == "closed" {
		return "closed issue"
	}
	return "reopened issue"
}

func requestStateDetail(state string) string {
	switch state {
	case "closed":
		return "closed change"
	case "merged":
		return "merged change"
	}
	return "reopened change"
}

func (w *Web) activityActors() []activityActor {
	if w.Ident == nil {
		return nil
	}
	var out []activityActor
	for _, acct := range w.Ident.All() {
		if !acct.Active() {
			continue
		}
		out = append(out, activityActor{Name: acct.Name, Label: acct.Name})
	}
	return out
}

// Activity serves the repository activity tab. It is separate from Overview so
// the repository summary and the chronological feed can both exist without either
// becoming a compromise.
func (w *Web) Activity(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	kind := normalizeActivityKind(r.URL.Query().Get("kind"))
	actor := strings.TrimSpace(r.URL.Query().Get("actor"))
	assignee := strings.TrimSpace(r.URL.Query().Get("assignee"))
	number, _ := strconv.Atoi(r.URL.Query().Get("page"))
	urlFor := repoActivityURL(m.Name, kind, actor, assignee)

	var events []activityEvent
	var pages pager
	var assignees []string
	if w.Index != nil {
		if err := w.ensureIndex(memoOf(r), m); err != nil {
			w.serverError(rw, r, "cannot read activity: "+err.Error())
			return
		}
		var err error
		events, pages, err = w.activityPage(
			[]string{m.ID}, []*repo.Meta{m}, map[string]string{m.ID: m.Name},
			kind, actor, assignee, false, number, activityPage, urlFor, "Activity pages")
		if err != nil {
			w.serverError(rw, r, "cannot read activity: "+err.Error())
			return
		}
		assignees, _ = w.Index.Assignees(m.ID)
	} else {
		// A Web without an index (a test, or a CLI-shaped Web) builds the feed
		// in memory, as every page used to.
		feed := w.repoActivity(memoOf(r), m, kind, actor, assignee, 0)
		events, pages = paginate(feed.Events, number, activityPage, urlFor, "Activity pages")
		assignees = feed.Assignees
	}
	pages.Target = "#activity-feed"
	view := activityView{
		Page: w.page(r, m.Name+" · activity"), Name: m.Name, Kind: kind,
		Actor: actor, Assignee: assignee,
		Actors: w.activityActors(), Assignees: assignees, Events: events, Pager: pages,
	}
	if htmxRequest(r) {
		w.render(rw, "activity_feed", view, 0)
		return
	}
	w.render(rw, "activity", view, 0)
}
