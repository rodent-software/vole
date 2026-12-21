// Package lang names the language a filename suggests and picks the language a
// tree is mostly made of.
//
// It is shared by the web pages and by the index's head summary: the home card
// shows the same answer the repository overview groups by, and the summary is
// computed when a push lands rather than on every page read.

package lang

import (
	"path"
	"sort"
	"strings"

	"rodent.software/vole/core/git"
)

// For names the language a filename suggests. Unknown types are "Other"; the
// map is a hint, not a classifier.
func For(name string) string {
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
	case ".stl", ".obj", ".gltf", ".glb", ".3mf":
		return "3D model"
	case ".json":
		return "JSON"
	case ".yml", ".yaml", ".unity", ".prefab":
		return "YAML"
	case ".toml":
		return "TOML"
	case ".sql":
		return "SQL"
	case ".proto":
		return "Protocol Buffers"
	case ".lua":
		return "Lua"
	case ".gd":
		return "GDScript"
	case ".gdshader", ".glsl", ".vert", ".frag", ".geom", ".comp", ".hlsl", ".wgsl", ".usf", ".ush", ".shader":
		return "Shader"
	case ".tscn", ".tres", ".godot":
		return "Godot"
	case ".uproject", ".uplugin":
		return "JSON"
	case ".php":
		return "PHP"
	case ".swift":
		return "Swift"
	case ".ex", ".exs":
		return "Elixir"
	case ".zig":
		return "Zig"
	}
	return "Other"
}

// Class is the CSS class a filename's language is drawn with. It is empty for a
// name the table does not know.
func Class(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".go":
		return "lang-go"
	case ".rs":
		return "lang-rust"
	case ".js", ".mjs", ".cjs", ".jsx":
		return "lang-js"
	case ".ts", ".tsx":
		return "lang-ts"
	case ".py":
		return "lang-py"
	case ".rb":
		return "lang-rb"
	case ".java", ".kt", ".scala":
		return "lang-jvm"
	case ".c", ".h":
		return "lang-c"
	case ".cc", ".cpp", ".cxx", ".hpp":
		return "lang-cpp"
	case ".cs":
		return "lang-cs"
	case ".php":
		return "lang-php"
	case ".sh", ".bash", ".zsh", ".fish":
		return "lang-sh"
	case ".html", ".htm":
		return "lang-html"
	case ".css", ".scss", ".sass":
		return "lang-css"
	case ".stl", ".obj", ".gltf", ".glb", ".3mf":
		return "lang-model"
	case ".gd":
		return "lang-gd"
	case ".gdshader", ".glsl", ".vert", ".frag", ".geom", ".comp", ".hlsl", ".wgsl", ".usf", ".ush", ".shader":
		return "lang-shader"
	case ".tscn", ".tres", ".godot":
		return "lang-gd"
	case ".json", ".yaml", ".yml", ".toml", ".ini", ".xml", ".conf", ".uproject", ".uplugin", ".unity", ".prefab":
		return "lang-config"
	case ".md", ".markdown", ".mdown", ".mkd", ".txt", ".rst":
		return "lang-text"
	case ".sql":
		return "lang-sql"
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico":
		return "lang-image"
	case ".lock":
		return "lang-lock"
	}
	switch strings.ToLower(name) {
	case "dockerfile", "containerfile", "makefile", "makefile.am", "cmakelists.txt":
		return "lang-build"
	case "go.mod", "go.sum":
		return "lang-go"
	}
	return ""
}

// Share is how many bytes one language accounts for in a tree. The overview's
// bar is about size; a card's label is about file count, so the two use
// different counts on purpose.
type Share struct {
	Name  string
	Bytes int64
}

// Breakdown groups a tree's blobs by language, largest first, by bytes. Unknown
// types stay in the list under "Other" so the percentages add up.
func Breakdown(tree []git.EntrySize) []Share {
	byName := map[string]int64{}
	for _, e := range tree {
		if e.Type != "blob" {
			continue
		}
		byName[For(e.Name)] += e.Size
	}
	list := make([]Share, 0, len(byName))
	for name, n := range byName {
		list = append(list, Share{Name: name, Bytes: n})
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Bytes != list[j].Bytes {
			return list[i].Bytes > list[j].Bytes
		}
		return list[i].Name < list[j].Name
	})
	return list
}

// TopSizes is Top for a sized listing, which is what a push already reads for
// the language breakdown.
func TopSizes(tree []git.EntrySize) (name, class string) {
	entries := make([]git.Entry, len(tree))
	for i, e := range tree {
		entries[i] = e.Entry
	}
	return Top(entries)
}

// Top picks the language with the most files in a tree. Counting files rather
// than bytes is deliberate: one generated binary or lock file should not decide
// the label. Unknown types are ignored unless the tree contains nothing else.
func Top(tree []git.Entry) (name, class string) {
	counts := map[string]int{}
	sample := map[string]string{}
	for _, e := range tree {
		if e.Type != "blob" {
			continue
		}
		l := For(e.Name)
		counts[l]++
		if _, ok := sample[l]; !ok {
			sample[l] = e.Name
		}
	}
	best := ""
	for l, n := range counts {
		if l == "Other" {
			continue
		}
		if best == "" || n > counts[best] || (n == counts[best] && l < best) {
			best = l
		}
	}
	if best == "" {
		return "", ""
	}
	return best, Class(sample[best])
}
