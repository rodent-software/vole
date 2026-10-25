package web

// The repository activity feed. It is derived, never stored: commits come from
// git, issues and changes from the metadata branch, releases from tags, and runs
// from the queue. That means there is no notification table or unread state to
// keep in sync, and a private repository's feed follows the same read rule as
// every other page.

import (
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/metadata"
)

const activityLimit = 100

type activityEvent struct {
	Kind       string
	Icon       string
	Time       time.Time
	Actor      string
	ActorName  string
	Title      string
	Detail     string
	URL        string
	Badge      string
	BadgeClass string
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
}

func normalizeActivityKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "commit", "commits":
		return "commit"
	case "issue", "issues":
		return "issue"
	case "change", "changes":
		return "change"
	case "release", "releases":
		return "release"
	case "run", "runs":
		return "run"
	}
	return ""
}

func (w *Web) repoActivity(m *repo.Meta, kind, actor, assignee string) activityFeed {
	g := m.Git()
	var events []activityEvent

	var stateChanges []metadata.StateChange
	if kind == "" || kind == "issue" || kind == "change" {
		stateChanges, _ = metadata.LoadStateChanges(g, 200)
	}
	issuesByID := map[string]*metadata.Issue{}
	requestsByID := map[string]*metadata.Request{}

	if kind == "" || kind == "commit" {
		if commit, _ := g.RevParse(m.DefaultBranch); commit != "" {
			if commits, err := g.Log(commit, 20); err == nil {
				for _, c := range commits {
					events = append(events, activityEvent{
						Kind: "commit", Icon: "git-commit-horizontal",
						Time: time.Unix(c.When, 0).UTC(), Actor: c.Author, ActorName: c.Author,
						Title: c.Subject, Detail: "committed",
						URL: "/r/" + m.Name + "/commit/" + c.SHA,
					})
				}
			}
		}
	}

	if kind == "" || kind == "issue" {
		if issues, err := metadata.LoadIssues(g, metadata.Ref); err == nil {
			for _, iss := range issues {
				issuesByID[iss.ID] = iss
				actor := w.who(iss.Author)
				events = append(events, activityEvent{
					Kind: "issue", Icon: "circle-dot", Time: iss.Created,
					Actor: actor, ActorName: iss.Author, Title: iss.Title,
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
	}

	if kind == "" || kind == "change" {
		if requests, err := metadata.LoadRequests(g, metadata.Ref); err == nil {
			for _, req := range requests {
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
					name, account := "", ""
					if w.Ident != nil {
						name = w.Ident.Label(a.Principal)
						account = w.Ident.Name(a.Principal)
					}
					events = append(events, activityEvent{
						Kind: "change", Icon: "check", Time: a.Created,
						Actor: name, ActorName: account, Title: req.Title,
						Detail: "approved",
						URL:    "/r/" + m.Name + "/requests/" + req.ID,
					})
				}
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
			for _, t := range tags {
				events = append(events, activityEvent{
					Kind: "release", Icon: "tag", Time: time.Unix(t.When, 0).UTC(),
					Actor: t.Tagger, ActorName: t.Tagger, Title: t.Name, Detail: "released",
					URL: "/r/" + m.Name + "/releases/" + t.Name,
				})
			}
		}
	}

	if (kind == "" || kind == "run") && w.Runs != nil {
		if runs, err := w.Runs.Recent(m.Name, 20); err == nil {
			for _, run := range runs {
				at := run.Finished
				if at.IsZero() {
					at = run.Created
				}
				ref := run.Branch
				if run.Tag != "" {
					ref = "tag " + run.Tag
				}
				events = append(events, activityEvent{
					Kind: "run", Icon: "play", Time: at,
					Title: run.Job, Detail: run.Workflow + " · " + ref,
					URL:   "/r/" + m.Name + "/runs/" + run.ID,
					Badge: run.Status, BadgeClass: run.Status,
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
	if len(events) > activityLimit {
		events = events[:activityLimit]
	}
	return activityFeed{Events: events, Assignees: assignees}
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
		out = append(out, activityActor{Name: acct.Name, Label: acct.Label()})
	}
	return out
}

// Activity serves the repository activity tab. It is separate from Overview so
// the project summary and the chronological feed can both exist without either
// becoming a compromise.
func (w *Web) Activity(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	kind := normalizeActivityKind(r.URL.Query().Get("kind"))
	actor := strings.TrimSpace(r.URL.Query().Get("actor"))
	assignee := strings.TrimSpace(r.URL.Query().Get("assignee"))
	feed := w.repoActivity(m, kind, actor, assignee)
	view := activityView{
		Page: w.page(r, m.Name+" · activity"), Name: m.Name, Kind: kind,
		Actor: actor, Assignee: assignee,
		Actors: w.activityActors(), Assignees: feed.Assignees, Events: feed.Events,
	}
	if htmxRequest(r) {
		w.render(rw, "activity_feed", view, 0)
		return
	}
	w.render(rw, "activity", view, 0)
}
