package web

// The repository overview: the page a visitor lands on before they have chosen
// a file or an issue. It answers "what is this, who works on it, and what
// happened lately" from git and the queue, with no stored counters to go stale.

import (
	"fmt"
	"html/template"
	"io"
	"net/http"
	"sort"
	"time"

	"rodent.software/vole/ci/runs"
	"rodent.software/vole/core/git"
	"rodent.software/vole/forge/index"
	"rodent.software/vole/forge/repo"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/internal/lang"
)

// maxReadmeBytes is the largest README rendered on the overview. A file past it
// is not a README but a payload, and the page says so instead of rendering it:
// the markdown renderer and the DOM both scale with the input, and neither is
// worth spending on a file nobody reads.
const maxReadmeBytes = 1 << 20

type languageShare struct {
	Name    string
	Bytes   int64
	Percent int
}

// contributorView is one account in the overview's short list. The counts are
// the repository's own, so the same account can rank differently in another
// repository.
type contributorView struct {
	Name     string
	Merged   int
	Fixed    int
	Reported int
	Reviews  int
	Bot      bool
}

func (c contributorView) total() int { return c.Merged + c.Fixed + c.Reported + c.Reviews }

// contributorStat is one icon beside an account's name. The label is the whole
// sentence the icon stands for, shown as a tooltip and read by assistive tech;
// a zero count is left out rather than drawn as an empty mark.
type contributorStat struct {
	Icon  string
	Count int
	Label string
}

// Stats returns the counts that are not zero, in the order the section explains
// them. The labels name the outcome, not the record behind it, and each count is
// pluralised on its own so "1 issue reported" does not read like a schema dump.
func (c contributorView) Stats() []contributorStat {
	all := []contributorStat{
		{Icon: "git-merge", Count: c.Merged, Label: countLabel(c.Merged, "change merged", "changes merged")},
		{Icon: "circle-check", Count: c.Fixed, Label: countLabel(c.Fixed, "issue fixed", "issues fixed")},
		{Icon: "circle-dot", Count: c.Reported, Label: countLabel(c.Reported, "issue reported", "issues reported")},
		{Icon: "check", Count: c.Reviews, Label: countLabel(c.Reviews, "review", "reviews")},
	}
	out := all[:0]
	for _, stat := range all {
		if stat.Count > 0 {
			out = append(out, stat)
		}
	}
	return out
}

func countLabel(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// overviewContributorLimit is how many accounts the sidebar names. The list is
// a pointer to the work, not a directory of everybody who ever touched the
// repository.
const overviewContributorLimit = 8

// overviewEntity is the small shape the overview's issue and change sections
// need: enough to link, title, name the author and say how old it is. The list
// pages carry richer rows; the sidebar says only what fits beside a README.
type overviewEntity struct {
	ID      string
	Title   string
	Author  string
	Created time.Time
	Number  int
}

// overviewSideLimit is how many open issues and change requests the overview
// shows. Like the commit and run sections, it is a pointer to the full list, not
// a replacement for it.
const overviewSideLimit = 5

func (w *Web) Overview(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	g := m.Git()
	ref := m.DefaultBranch
	// A loose branch is a file read. RefCommit still falls back to rev-parse for
	// a packed ref, and the answer is what the index's summary is checked against.
	commit, _ := g.RefCommit("refs/heads/" + ref)

	memo := memoOf(r)
	commits, languages, tags := w.overviewSummaries(memo, m, commit)
	contributors := w.overviewContributors(memo, m)

	recentRuns, _ := w.overviewRecentRuns(m)

	recentIssues, recentRequests := w.overviewRecent(memo, m)

	readme, readmeName := w.readmeAt(m, ref, commit)

	w.render(rw, "overview", struct {
		Page
		Name           string
		Ref            string
		Commit         string
		Readme         template.HTML
		ReadmeName     string
		Languages      []languageShare
		Commits        []git.Commit
		RecentIssues   []overviewEntity
		RecentRequests []overviewEntity
		Runs           []*runs.Run
		Tags           []git.Tag
		Contributors   []contributorView
	}{
		Page:           w.page(r, m.Name),
		Name:           m.Name,
		Ref:            ref,
		Commit:         commit,
		Readme:         readme,
		ReadmeName:     readmeName,
		Languages:      languages,
		Commits:        commits,
		RecentIssues:   recentIssues,
		RecentRequests: recentRequests,
		Runs:           recentRuns,
		Tags:           tags,
		Contributors:   contributors,
	}, 0)
}

// overviewRunCount is how many jobs the overview's sidebar shows. The poll and
// the first render read the same number, so a refresh cannot change the shape of
// the section under the reader.
const overviewRunCount = 5

// overviewRecentRuns is the overview's short list of jobs, newest first.
func (w *Web) overviewRecentRuns(m *repo.Meta) ([]*runs.Run, error) {
	if w.Runs == nil {
		return nil, nil
	}
	return w.Runs.Recent(m.Name, overviewRunCount)
}

// OverviewRuns answers the overview's poll: the recent run rows alone, so a job
// that starts or finishes arrives without re-rendering the README, the commit
// list, or the rest of the sidebar.
func (w *Web) OverviewRuns(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	if w.Runs == nil {
		w.notFound(rw, r)
		return
	}
	recent, err := w.overviewRecentRuns(m)
	if err != nil {
		w.Logger("overview runs %s: %v", m.Name, err)
		w.serverError(rw, r, "cannot read the queue: "+err.Error())
		return
	}
	w.render(rw, "overview_runs", struct {
		Name string
		Runs []*runs.Run
	}{Name: m.Name, Runs: recent}, 0)
}

// overviewSummaries returns the parts of the overview that describe the default
// branch: its newest commits, its languages, and the repository's tags. When the
// index has the summary for this exact tip they are rows; when it does not (no
// index, or a tip the push hook has not recorded) they are read from git, which
// is the fallback that keeps the page correct.
func (w *Web) overviewSummaries(memo *requestMemo, m *repo.Meta, commit string) (
	commits []git.Commit, languages []languageShare, tags []git.Tag) {
	g := m.Git()
	if w.Index != nil {
		if err := w.ensureIndex(memo, m); err == nil {
			if e, err := w.Index.Get(m.Name); err == nil && e.HeadSHA == commit {
				if list, err := w.Index.RecentCommits(e.ID, 5); err == nil {
					commits = make([]git.Commit, 0, len(list))
					for _, c := range list {
						commits = append(commits, git.Commit{SHA: c.SHA, Subject: c.Subject, Author: c.Author, When: c.When})
					}
				}
				if shares, err := w.Index.Languages(e.ID); err == nil {
					languages = languageShares(shares)
				}
				if list, err := w.Index.Tags(e.ID, 5); err == nil {
					tags = make([]git.Tag, 0, len(list))
					for _, t := range list {
						tags = append(tags, git.Tag{
							Name: t.Name, OID: t.OID, Commit: t.Commit, Annotated: t.Annotated,
							Tagger: t.Tagger, When: t.When, Subject: t.Subject,
						})
					}
				}
				// A repository with commits has at least one of each; an empty
				// section means the summary was written without it (a tree walk
				// that failed), so read that part from git rather than leave the
				// page blank until the next push.
				if commit != "" {
					if len(commits) == 0 {
						commits, _ = g.Log(commit, 5)
					}
					if len(languages) == 0 {
						languages = w.languages(g, commit)
					}
				}
				return commits, languages, tags
			}
		}
	}
	if commit != "" {
		commits, _ = g.Log(commit, 5)
		languages = w.languages(g, commit)
	}
	if list, err := g.Tags(); err == nil {
		if len(list) > 5 {
			list = list[:5]
		}
		tags = list
	}
	return commits, languages, tags
}

// overviewContributors ranks the accounts whose work the metadata branch
// records: changes that merged, issues those changes fixed, issues the account
// reported that were fixed, and reviews that named the merged head. Commit
// authors are deliberately absent: a git name is text somebody typed, not an
// account, and there is no field that joins the two.
func (w *Web) overviewContributors(memo *requestMemo, m *repo.Meta) []contributorView {
	if w.Index == nil {
		return nil
	}
	if err := w.ensureIndex(memo, m); err != nil {
		return nil
	}
	sums, err := w.Index.ContributorSummaries(m.ID)
	if err != nil {
		return nil
	}
	return w.rankContributors(sums, overviewContributorLimit)
}

// rankContributors turns contributor sums into the ordered short list both the
// repository overview and the landing page render: only known accounts, never
// a zero row, and never past the caller's limit.
func (w *Web) rankContributors(sums map[string]index.ContributorSummary, limit int) []contributorView {
	list := make([]contributorView, 0, len(sums))
	for name, sum := range sums {
		view := contributorView{
			Name: name, Merged: sum.Merged, Fixed: sum.Fixed,
			Reported: sum.Reported, Reviews: sum.Reviews,
		}
		if w.Ident != nil {
			// A name in metadata that the roster does not know is not an
			// account. It can be left behind by a rewrite or a hand-edited
			// branch, and the page should not present it as a person.
			acct, err := w.Ident.Find(name)
			if err != nil {
				continue
			}
			view.Name = acct.Name
			view.Bot = acct.Bot()
		}
		if view.total() == 0 {
			continue
		}
		list = append(list, view)
	}
	sort.SliceStable(list, func(i, j int) bool {
		if a, b := list[i].total(), list[j].total(); a != b {
			return a > b
		}
		if list[i].Merged != list[j].Merged {
			return list[i].Merged > list[j].Merged
		}
		if list[i].Fixed != list[j].Fixed {
			return list[i].Fixed > list[j].Fixed
		}
		if list[i].Reported != list[j].Reported {
			return list[i].Reported > list[j].Reported
		}
		if list[i].Reviews != list[j].Reviews {
			return list[i].Reviews > list[j].Reviews
		}
		return list[i].Name < list[j].Name
	})
	if limit > 0 && len(list) > limit {
		list = list[:limit]
	}
	return list
}

// overviewRecent returns the newest open issues and change requests for the
// overview sidebar. Closed and merged records are history and already have a
// home in their own lists; the overview is a map of what is still being worked
// on. A failed read leaves an empty section rather than failing the README page.
func (w *Web) overviewRecent(memo *requestMemo, m *repo.Meta) (issues, requests []overviewEntity) {
	if w.Index != nil {
		if err := w.ensureIndex(memo, m); err == nil {
			if rows, err := w.Index.Issues(m.ID, index.Filter{State: "open", Limit: overviewSideLimit}); err == nil {
				for _, row := range rows {
					issues = append(issues, overviewEntity{
						ID: row.ID, Title: row.Title, Author: row.Author,
						Created: row.Created, Number: row.Number,
					})
				}
			}
			if rows, err := w.Index.Requests(m.ID, index.RequestFilter{State: "open", Limit: overviewSideLimit}); err == nil {
				for _, row := range rows {
					requests = append(requests, overviewEntity{
						ID: row.ID, Title: row.Title, Author: row.Author,
						Created: row.Created, Number: row.Number,
					})
				}
			}
			return newestOverview(issues), newestOverview(requests)
		}
	}
	if list, err := w.requestsAt(memo, m); err == nil {
		for _, req := range list {
			if req.Open() {
				requests = append(requests, overviewEntity{
					ID: req.ID, Title: req.Title, Author: req.Author,
					Created: req.Created,
				})
			}
		}
	}
	return newestOverview(issues), newestOverview(requests)
}

// newestOverview puts the newest entity first and keeps only what the sidebar
// shows. Created is the human fact the row prints, so it decides the order;
// the id breaks a tie without depending on map iteration or a ULID's spelling.
func newestOverview(list []overviewEntity) []overviewEntity {
	sort.SliceStable(list, func(i, j int) bool {
		if !list[i].Created.Equal(list[j].Created) {
			return list[i].Created.After(list[j].Created)
		}
		return list[i].ID > list[j].ID
	})
	if len(list) > overviewSideLimit {
		list = list[:overviewSideLimit]
	}
	return list
}

// readmeAt returns the rendered README and the name it was found under. The name
// is shown above the body: a rendered file with no filename is harder to trust.
// The ref travels with it because a relative link in the README has to resolve to
// a URL under the branch the reader is looking at.
func (w *Web) readmeAt(m *repo.Meta, ref, commit string) (template.HTML, string) {
	if commit == "" {
		return "", ""
	}
	key := commitKey(m.Dir, commit) + "\x00" + ref
	if v, ok := w.readmes.get(key); ok {
		return v.html, v.name
	}
	for _, name := range []string{"README.md", "readme.md", "Readme.md", "README.markdown"} {
		stream, err := m.Git().OpenBlobAt(commit, name)
		if err != nil {
			continue
		}
		size := stream.Size
		if size > maxReadmeBytes {
			stream.Close()
			// Name the file and the size: a README block that is silently absent
			// looks like a bug in the forge rather than a decision about the file.
			note := template.HTML(fmt.Sprintf(
				`<p class="muted">%s is %s, past the %s this page renders. <a href="/%s/blob/%s/%s">View the source</a>.</p>`,
				template.HTMLEscapeString(name), format.Bytes(size), format.Bytes(maxReadmeBytes),
				template.HTMLEscapeString(m.Name), template.HTMLEscapeString(ref),
				template.HTMLEscapeString(name)))
			w.readmes.put(key, readmeAnswer{html: note, name: name})
			return note, name
		}
		data, err := io.ReadAll(io.LimitReader(stream, maxReadmeBytes))
		stream.Close()
		if err != nil {
			continue
		}
		doc := treeDoc{Repo: m.Name, Ref: ref, Path: name}
		rendered := w.renderTreeMarkdown(doc, string(data))
		w.readmes.put(key, readmeAnswer{html: rendered, name: name})
		return rendered, name
	}
	// A repository without a README would otherwise look for four names on every
	// visit; remember that the answer is none.
	w.readmes.put(key, readmeAnswer{})
	return "", ""
}

// languageShares turns stored or freshly read language groups into the bar the
// overview draws: the six largest by bytes and everything else folded together.
// It is a rough map, not a linguist: the point is to show what a repository is
// mostly made of, not to classify every generated file.
func languageShares(groups []lang.Share) []languageShare {
	var total int64
	for _, g := range groups {
		total += g.Bytes
	}
	if total == 0 {
		return nil
	}
	list := make([]languageShare, 0, len(groups))
	for _, g := range groups {
		pct := int(g.Bytes * 100 / total)
		if pct == 0 && g.Bytes > 0 {
			pct = 1
		}
		list = append(list, languageShare{Name: g.Name, Bytes: g.Bytes, Percent: pct})
	}
	if len(list) > 6 {
		other := languageShare{Name: "Other"}
		for _, l := range list[6:] {
			other.Bytes += l.Bytes
			other.Percent += l.Percent
		}
		list = append(list[:6], other)
	}
	return list
}
