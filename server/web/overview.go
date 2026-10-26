package web

// The repository overview: the page a visitor lands on before they have chosen
// a file or an issue. It answers "what is this, who works on it, and what
// happened lately" from git and the queue, with no stored counters to go stale.

import (
	"html/template"
	"net/http"
	"path"
	"sort"
	"strings"

	"github.com/rodent-software/vole/ci/runs"
	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/forge/repo"
)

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

func (w *Web) Overview(rw http.ResponseWriter, r *http.Request) {
	m, ok := w.open(rw, r)
	if !ok {
		return
	}
	g := m.Git()
	ref := m.DefaultBranch
	commit, _ := g.RevParse(ref)

	var size int64
	var commits []git.Commit
	var languages []languageShare
	if commit != "" {
		commits, _ = g.Log(commit, 5)
		if blobs, err := g.TreeBlobs(commit); err == nil {
			for _, b := range blobs {
				size += b.Size
			}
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

	readme, readmeName := w.readmeAt(m, commit)
	site := ""
	if w.Cfg.PagesDomain != "" {
		site = "http://" + m.Name + "." + w.Cfg.PagesDomain
	}

	w.render(rw, "overview", struct {
		Page
		Name         string
		Ref          string
		Commit       string
		CloneURL     string
		SSHURL       string
		Site         string
		Readme       template.HTML
		ReadmeName   string
		Size         int64
		Languages    []languageShare
		Commits      []git.Commit
		Runs         []*runs.Run
		Tags         []git.Tag
		Contributors []contributorView
	}{
		Page:         w.page(r, m.Name),
		Name:         m.Name,
		Ref:          ref,
		Commit:       commit,
		CloneURL:     cloneURL(r, m.Name),
		SSHURL:       sshURL(w.Cfg.SSHAddr, m.Name),
		Site:         site,
		Readme:       readme,
		ReadmeName:   readmeName,
		Size:         size,
		Languages:    languages,
		Commits:      commits,
		Runs:         recentRuns,
		Tags:         tags,
		Contributors: contributors,
	}, 0)
}

// readmeAt returns the rendered README and the name it was found under. The name
// is shown above the body: a rendered file with no filename is harder to trust.
func (w *Web) readmeAt(m *repo.Meta, commit string) (template.HTML, string) {
	if commit == "" {
		return "", ""
	}
	for _, name := range []string{"README.md", "readme.md", "Readme.md", "README.markdown"} {
		if data, err := m.Git().BlobAt(commit, name); err == nil {
			return w.renderMarkdown(m.Name, string(data)), name
		}
	}
	return "", ""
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
