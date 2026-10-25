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
		".php", ".swift", ".kt", ".scala", ".lua", ".pl", ".ex", ".exs":
		return "file-code"
	case ".sh", ".bash", ".zsh", ".fish":
		return "terminal"
	case ".md", ".markdown", ".mdown", ".mkd", ".txt", ".rst":
		return "book-open"
	case ".json", ".yaml", ".yml", ".toml", ".ini", ".xml", ".conf":
		return "sliders-horizontal"
	case ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".ico":
		return "image"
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

func fileClass(name string) string {
	ext := strings.ToLower(path.Ext(name))
	switch ext {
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
	case ".json", ".yaml", ".yml", ".toml", ".ini", ".xml", ".conf":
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
