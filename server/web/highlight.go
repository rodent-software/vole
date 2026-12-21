package web

// The code browser does not highlight; it names a blob's language and the
// browser tokenises it (static/prism-worker.js). So the server carries no lexer
// and does no lexing work per blob, and a file whose language is not in the
// table below is served as plain text with its line numbers — the honest result
// for a file we cannot classify.
//
// The worker loads a grammar when a blob first names it (static/prism-manifest.js
// and static/prism-languages/), so the table is also what decides which of
// Prism's grammars a page ever reads.

import (
	"path"
	"strings"
)

// prismLanguages maps a lower-case file extension (without the dot) or a whole
// lower-case file name to the Prism language that colours it. Prism has no file
// extension table of its own, so this is the work its grammars cannot do: every
// language the manifest can load is reachable from here, and a name this table
// does not claim stays plain.
//
// Names are matched before extensions because a Dockerfile has no extension and
// nginx.conf would otherwise be read as an ini file. Where two languages want
// the same extension the more common one on a forge wins: `.v` is Verilog,
// `.m` is Objective-C, `.h` is C, `.pp` is Puppet, `.cls` is LaTeX.
var prismLanguages = map[string]string{
	// Systems and compiled languages.
	"go": "go",
	"c":  "c", "h": "c",
	"cc": "cpp", "cpp": "cpp", "cxx": "cpp", "hpp": "cpp", "hh": "cpp", "hxx": "cpp", "ino": "cpp",
	"cs": "csharp",
	"m":  "objectivec", "mm": "objectivec",
	"java": "java", "kt": "kotlin", "kts": "kotlin", "scala": "scala", "sc": "scala",
	"groovy": "groovy", "gvy": "groovy", "gradle": "gradle",
	"rs": "rust", "zig": "zig", "swift": "swift", "nix": "nix",
	"d": "d", "nim": "nim", "nims": "nim", "odin": "odin", "cr": "crystal",
	"ada": "ada", "adb": "ada", "ads": "ada",
	"pas": "pascal", "p": "pascal", "dpr": "pascal", "pp": "puppet",
	"f": "fortran", "for": "fortran", "f77": "fortran", "f90": "fortran", "f95": "fortran", "f03": "fortran",
	"fs": "fsharp", "fsx": "fsharp", "fsi": "fsharp",
	"ml": "ocaml", "mli": "ocaml",
	"hs": "haskell", "lhs": "haskell",
	"vala": "vala", "vapi": "vala",
	"cobol": "cobol", "cbl": "cobol", "cpy": "cobol",
	"eiffel": "eiffel", "e": "eiffel",
	"dart": "dart", "elm": "elm", "purs": "purescript", "pure": "purebasic",
	"hx": "haxe", "v": "verilog", "sv": "verilog", "svh": "verilog",
	"vhd": "vhdl", "vhdl": "vhdl",
	"wat": "wasm", "wasm": "wasm", "ll": "llvm", "cl": "opencl",
	"glsl": "glsl", "vert": "glsl", "frag": "glsl", "geom": "glsl", "comp": "glsl",
	"hlsl": "hlsl", "wgsl": "wgsl", "sol": "solidity",
	"s": "armasm", "asm": "nasm", "nasm": "nasm",
	"basic": "basic", "bb": "bbj", "vba": "vba", "bas": "visual-basic",

	// Scripting and dynamic languages.
	"js": "javascript", "mjs": "javascript", "cjs": "javascript", "jsx": "javascript",
	"ts": "typescript", "tsx": "typescript", "mts": "typescript", "cts": "typescript",
	"py": "python", "pyw": "python", "pyi": "python", "py3": "python",
	"rb": "ruby", "rake": "ruby", "gemspec": "ruby",
	"php": "php", "phtml": "php", "php3": "php", "php4": "php", "php5": "php", "php7": "php", "php8": "php",
	"pl": "perl", "pm": "perl", "t": "perl",
	"lua": "lua", "tcl": "tcl", "tm": "tcl",
	"sh": "bash", "bash": "bash", "zsh": "bash", "ksh": "bash",
	"fish": "bash", "bat": "batch", "cmd": "batch",
	"ps1": "powershell", "psm1": "powershell", "psd1": "powershell",
	"ex": "elixir", "exs": "elixir", "erl": "erlang", "hrl": "erlang",
	"clj": "clojure", "cljs": "clojure", "cljc": "clojure", "edn": "clojure",
	"scm": "scheme", "ss": "scheme", "rkt": "racket",
	"lisp": "lisp", "lsp": "lisp", "el": "elisp",
	"jl": "julia", "r": "r", "mata": "stata", "do": "stata", "ado": "stata", "sas": "sas",
	"awk": "awk", "gawk": "awk", "coffee": "coffeescript", "ls": "livescript",
	"vim": "vim", "sml": "sml", "sig": "sml", "fun": "sml",
	"re": "reason", "rei": "reason", "res": "rescript", "resi": "rescript",
	"robot": "robot", "rpy": "renpy", "gd": "gdscript", "gdshader": "glsl", "nut": "squirrel",
	"usf": "hlsl", "ush": "hlsl", "shader": "hlsl", "tscn": "ini", "tres": "ini", "godot": "ini",
	"unity": "yaml", "prefab": "yaml", "uproject": "json", "uplugin": "json",
	"ahk": "autohotkey", "au3": "autoit", "applescript": "applescript", "scpt": "applescript",
	"pro": "prolog", "prolog": "prolog", "rego": "rego", "dhall": "dhall",
	"agda": "agda", "idr": "idris", "miz": "mizar", "oz": "oz", "factor": "factor",
	"jolie": "jolie", "ol": "jolie", "iol": "jolie", "bbj": "bbj",
	"bsl": "bsl", "os": "oscript", "jq": "jq", "gml": "gml",
	"monkey": "monkey", "moon": "moonscript", "lol": "lolcode",
	"bf": "brainfuck", "bqn": "bqn", "cook": "cooklang",
	"inform7": "inform7", "ni": "inform7", "gcode": "gcode", "nc": "gcode",
	"cue": "cue", "bicep": "bicep", "as": "actionscript",

	// Markup, data, and configuration.
	"html": "markup", "htm": "markup", "xhtml": "markup", "svg": "markup",
	"xml": "markup", "xsl": "markup", "xslt": "markup", "xsd": "markup",
	"rss": "markup", "atom": "markup", "plist": "markup", "mathml": "markup", "ssml": "markup",
	"csproj": "markup", "fsproj": "markup", "vbproj": "markup", "props": "markup", "targets": "markup",
	"nuspec": "markup", "rdf": "markup",
	"css": "css", "scss": "scss", "sass": "sass", "less": "less", "styl": "stylus",
	"graphql": "graphql", "gql": "graphql", "http": "http", "rest": "rest",
	"json": "json", "json5": "json5", "jsonp": "jsonp", "webmanifest": "webmanifest",
	"yaml": "yaml", "yml": "yaml", "toml": "toml",
	"ini": "ini", "cfg": "ini", "conf": "ini", "properties": "properties",
	"editorconfig": "editorconfig", "env": "ini",
	"hcl": "hcl", "tf": "hcl", "tfvars": "hcl",
	"proto": "protobuf", "avdl": "avdl", "yang": "yang",
	"csv": "csv", "tsv": "csv", "po": "gettext", "pot": "gettext",
	"diff": "diff", "patch": "diff",
	"sql": "sql", "plsql": "plsql", "pks": "plsql", "pkb": "plsql",
	"cypher": "cypher", "sparql": "sparql", "rq": "sparql", "ttl": "turtle",
	"dns": "dns-zone-file", "zone": "dns-zone-file",
	"md": "markdown", "markdown": "markdown", "mdown": "markdown", "mkd": "markdown",
	"rst": "rest", "adoc": "asciidoc", "asciidoc": "asciidoc", "textile": "textile", "wiki": "wiki",
	"tex": "latex", "latex": "latex", "sty": "latex", "cls": "latex",
	"puml": "plant-uml", "plantuml": "plant-uml", "iuml": "plant-uml", "mmd": "mermaid",
	"dot": "dot", "gv": "dot", "feature": "gherkin", "sln": "sln",
	"tt": "t4", "tt2": "tt2", "tpl": "smarty",
	"ejs": "ejs", "hbs": "handlebars", "mustache": "mustache", "pug": "pug", "jade": "pug",
	"haml": "haml", "erb": "erb", "twig": "twig", "liquid": "liquid",
	"jinja": "jinja2", "jinja2": "jinja2", "j2": "jinja2",
	"cshtml": "cshtml", "razor": "razor",
	"vm": "velocity", "vtl": "velocity", "soy": "soy", "ftl": "ftl",
	"xq": "xquery", "xquery": "xquery", "xqy": "xquery",
	"uri": "uri", "url": "uri", "regex": "regex", "webidl": "webidl", "idl": "webidl",
	"log": "log", "spl": "splunk-spl", "promql": "promql", "kql": "kusto",

	// Build, packaging, and tool configuration.
	"mk": "makefile", "mak": "makefile", "cmake": "cmake",
	"nsi": "nsis", "nsh": "nsis", "phpdoc": "phpdoc", "javadoc": "javadoc",
	"gitignore": "gitignore", "npmignore": "npmignore", "hgignore": "hgignore",
	"service": "systemd", "socket": "systemd", "timer": "systemd",

	// Whole names, matched before the extension.
	"dockerfile": "docker", "containerfile": "docker",
	"makefile": "makefile", "gnumakefile": "makefile", "bsdmakefile": "makefile", "makefile.am": "makefile",
	"justfile": "makefile", "pkgbuild": "bash",
	"cmakelists.txt": "cmake",
	"gemfile":        "ruby", "rakefile": "ruby", "vagrantfile": "ruby", "brewfile": "ruby",
	"podfile": "ruby", "fastfile": "ruby", "jenkinsfile": "groovy",
	"go.mod": "go-module", "go.sum": "go-module",
	"cargo.lock": "toml", "poetry.lock": "toml", "pipfile": "toml",
	"nginx.conf": "nginx", "httpd.conf": "apacheconf", ".htaccess": "apacheconf",
	".gitignore": "gitignore", ".npmignore": "npmignore", ".hgignore": "hgignore",
	".dockerignore": "ignore", ".eslintignore": "ignore",
	".editorconfig": "editorconfig", ".env": "ini",
	".babelrc": "json", ".eslintrc": "json", ".prettierrc": "json",
}

// prismLanguage returns the Prism language for a path, or "" when the file is
// one the highlighter does not know.
func prismLanguage(name string) string {
	base := strings.ToLower(path.Base(name))
	if lang, ok := prismLanguages[base]; ok {
		return lang
	}
	if lang, ok := prismLanguages[strings.TrimPrefix(path.Ext(base), ".")]; ok {
		return lang
	}
	return ""
}
