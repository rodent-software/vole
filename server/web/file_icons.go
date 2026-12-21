package web

// File icons are a small extension table rather than a language detector: they
// decorate the tree and the directory list, and a wrong colour is a hint, not a
// fact the page depends on.

import (
	"path"
	"strings"
)

func fileIcon(name string) string {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
	case ".go", ".rs", ".js", ".mjs", ".cjs", ".jsx", ".ts", ".tsx", ".py",
		".rb", ".java", ".c", ".h", ".cc", ".cpp", ".cxx", ".hpp", ".cs",
		".php", ".swift", ".kt", ".scala", ".lua", ".pl", ".ex", ".exs",
		".gd", ".gdshader", ".glsl", ".vert", ".frag", ".geom", ".comp",
		".hlsl", ".wgsl", ".usf", ".ush", ".shader":
		return "file-code"
	case ".sh", ".bash", ".zsh", ".fish":
		return "terminal"
	case ".md", ".markdown", ".mdown", ".mkd", ".txt", ".rst":
		return "book-open"
	case ".json", ".yaml", ".yml", ".toml", ".ini", ".xml", ".conf",
		".tscn", ".tres", ".godot", ".uproject", ".uplugin", ".unity", ".prefab":
		return "sliders-horizontal"
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico":
		return "image"
	case ".stl", ".obj", ".gltf", ".glb", ".3mf":
		return "box"
	case ".lock":
		return "lock"
	}
	switch strings.ToLower(name) {
	case "dockerfile", "containerfile", "makefile", "makefile.am", "cmakelists.txt":
		return "server"
	case "go.mod", "go.sum":
		return "file-code"
	case ".gitignore", ".gitattributes", ".editorconfig":
		return "sliders-horizontal"
	}
	return "file"
}
