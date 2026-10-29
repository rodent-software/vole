package web

// The repository overview: the page a visitor lands on before they have chosen
// a file or an issue. It answers "what is this, who works on it, and what
// happened lately" from git and the queue, with no stored counters to go stale.

import (
	"fmt"
	"html/template"
	"io"
	"net/http"
	"path"
	"sort"
	"strings"
	"time"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/index"
	"github.com/rodent-software/vole/forge/repo"
	"github.com/rodent-software/vole/internal/format"
	"github.com/rodent-software/vole/metadata"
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

type contributorView struct {
	Name    string
	Commits int
	Initial string
	Tone    int
}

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
	commit, _ := g.RevParse(ref)

	var commits []git.Commit
	var languages []languageShare
	if commit != "" {
		commits, _ = g.Log(commit, 5)
		if blobs, err := g.TreeBlobs(commit); err == nil {
			languages = languageShares(blobs)
		}
	}

	var tags []git.Tag
	if list, err := g.Tags(); err == nil {
		if len(list) > 5 {
			list = list[:5]
		}
		tags = list
	}

	var contributors []contributorView
	if list, err := g.Contributors(commit); err == nil {
		shown := list
		if len(shown) > 8 {
			shown = shown[:8]
		}
		for _, c := range shown {
			contributors = append(contributors, contributorView{
				Name: c.Name, Commits: c.Commits, Initial: initial(c.Name), Tone: tone(c.Name),
			})
		}
	}

	var recentRuns []*runs.Run
	if w.Runs != nil {
		recentRuns, _ = w.Runs.Recent(m.Name, 5)
	}

	recentIssues, recentRequests := w.overviewRecent(m)

	readme, readmeName := w.readmeAt(m, ref, commit)
	site := w.siteURL(r, m.Name)

	w.render(rw, "overview", struct {
		Page
		Name           string
		Ref            string
		Commit         string
		CloneURL       string
		SSHURL         string
		Site           string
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
		CloneURL:       w.cloneURL(r, m.Name),
		SSHURL:         sshURL(w.Cfg.SSHAddr, m.Name),
		Site:           site,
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

// overviewRecent returns the newest open issues and change requests for the
// overview sidebar. Closed and merged records are history and already have a
// home in their own lists; the overview is a map of what is still being worked
// on. A failed read leaves an empty section rather than failing the README page.
func (w *Web) overviewRecent(m *repo.Meta) (issues, requests []overviewEntity) {
	var numbers map[string]int
	if w.Index != nil {
		if err := w.Index.Ensure(m); err == nil {
			if nums, err := w.Index.Numbers(m.ID); err == nil {
				numbers = nums
			}
			if rows, err := w.Index.Issues(m.ID, index.Filter{State: "open"}); err == nil {
				for _, row := range rows {
					issues = append(issues, overviewEntity{
						ID: row.ID, Title: row.Title, Author: row.Author,
						Created: row.Created, Number: row.Number,
					})
				}
			}
		}
	}
	if list, err := metadata.LoadRequests(m.Git(), metadata.Ref); err == nil {
		for _, req := range list {
			if req.Open() {
				requests = append(requests, overviewEntity{
					ID: req.ID, Title: req.Title, Author: req.Author,
					Created: req.Created, Number: numbers[req.ID],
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
			return template.HTML(fmt.Sprintf(
				`<p class="muted">%s is %s, past the %s this page renders. <a href="/r/%s/blob/%s/%s">View the source</a>.</p>`,
				template.HTMLEscapeString(name), format.Bytes(size), format.Bytes(maxReadmeBytes),
				template.HTMLEscapeString(m.Name), template.HTMLEscapeString(ref),
				template.HTMLEscapeString(name))), name
		}
		data, err := io.ReadAll(io.LimitReader(stream, maxReadmeBytes))
		stream.Close()
		if err != nil {
			continue
		}
		doc := treeDoc{Repo: m.Name, Ref: ref, Path: name}
		return w.renderTreeMarkdown(doc, string(data)), name
	}
	return "", ""
}

// languageShares groups the current tree by file extension and returns the
// largest groups. It is a rough map, not a linguist: the point is to show what a
// repository is mostly made of, not to classify every generated file.
func languageShares(blobs map[string]git.Blob) []languageShare {
	byName := map[string]int64{}
	var total int64
	for _, b := range blobs {
		name := languageFor(b.Path)
		byName[name] += b.Size
		total += b.Size
	}
	if total == 0 {
		return nil
	}
	list := make([]languageShare, 0, len(byName))
	for name, n := range byName {
		pct := int(n * 100 / total)
		if pct == 0 && n > 0 {
			pct = 1
		}
		list = append(list, languageShare{Name: name, Bytes: n, Percent: pct})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Bytes != list[j].Bytes {
			return list[i].Bytes > list[j].Bytes
		}
		return list[i].Name < list[j].Name
	})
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

func languageFor(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".go":
		return "Go"
	case ".js", ".mjs", ".cjs":
		return "JavaScript"
	case ".ts", ".tsx":
		return "TypeScript"
	case ".jsx":
		return "JavaScript"
	case ".py":
		return "Python"
	case ".rs":
		return "Rust"
	case ".rb":
		return "Ruby"
	case ".java":
		return "Java"
	case ".kt", ".kts":
		return "Kotlin"
	case ".c", ".h":
		return "C"
	case ".cc", ".cpp", ".hpp":
		return "C++"
	case ".cs":
		return "C#"
	case ".sh", ".bash", ".zsh":
		return "Shell"
	case ".md", ".markdown":
		return "Markdown"
	case ".html", ".htm":
		return "HTML"
	case ".css", ".scss", ".sass":
		return "CSS"
	case ".json":
		return "JSON"
	case ".yml", ".yaml":
		return "YAML"
	case ".toml":
		return "TOML"
	case ".sql":
		return "SQL"
	case ".proto":
		return "Protocol Buffers"
	case ".lua":
		return "Lua"
	case ".php":
		return "PHP"
	case ".swift":
		return "Swift"
	case ".ex", ".exs":
		return "Elixir"
	case ".zig":
		return "Zig"
	case "":
		return "Other"
	}
	return "Other"
}
