package ssh

import (
	"strings"
	"testing"

	"github.com/rodent-software/vole/forge/repo"
)

// FuzzSplitCommand drives the parser that turns an exec line from an
// unauthenticated connection into the argv the server acts on. The seeds are the
// shapes git actually sends, so `go test ./...` keeps refusing those; the
// fuzzer's job is everything between them.
//
// Two properties are checked, and neither is "it does not panic", which is the
// floor rather than the point:
//
//   - It cannot invent bytes. Every byte of every argument came from the command
//     line: a quote is consumed and writes nothing, an escape is consumed and
//     writes one byte.
//   - What it produces survives being written back out. The client builds these
//     command lines, and the server parses them; if a value does not round-trip
//     through git's quoting, one end misreads the other.
func FuzzSplitCommand(f *testing.F) {
	for _, seed := range []string{
		"git-upload-pack '/demo.git'",
		`git-upload-pack "/demo.git"`,
		"git-receive-pack demo.git",
		"git-upload-pack '/unterminated",
		`git-upload-pack "half\`,
		"git-upload-pack\t'demo.git'",
		"git-upload-pack  'demo.git'",
		"''",
		"",
		"vole-runner",
		"vole-change-merge demo 01M5XCHRQFT0FTM0CJYRYWVD3V",
		`git-upload-pack '/it'\''s.git'`,
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, command string) {
		argv, err := splitCommand(command)
		if err != nil {
			return
		}
		if total := argBytes(argv); total > len(command) {
			t.Fatalf("splitCommand(%q) produced %d bytes of arguments from %d bytes", command, total, len(command))
		}
		quoted := make([]string, len(argv))
		for i, arg := range argv {
			quoted[i] = quoteArg(arg)
		}
		command2 := strings.Join(quoted, " ")
		again, err := splitCommand(command2)
		if err != nil {
			t.Fatalf("re-quoted %q (from %q) does not parse: %v", command2, command, err)
		}
		if len(again) != len(argv) {
			t.Fatalf("%q split to %d arguments, but %q splits to %d", command, len(argv), command2, len(again))
		}
		for i := range argv {
			if again[i] != argv[i] {
				t.Fatalf("%q: argument %d is %q, but %q gives %q", command, i, argv[i], command2, again[i])
			}
		}
	})
}

func argBytes(argv []string) int {
	total := 0
	for _, arg := range argv {
		total += len(arg)
	}
	return total
}

// quoteArg writes one argument the way git does: single quoted, with an embedded
// quote closing the quoting, escaping itself, and reopening it.
func quoteArg(arg string) string {
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// FuzzRepoName drives the step after parsing: the argument becomes a repository
// name, not a path. It is the same untrusted text, so it belongs with the parser
// that produces it — fuzzing one and not the other leaves the decision that
// actually touches storage untested.
func FuzzRepoName(f *testing.F) {
	for _, seed := range []string{
		"/demo.git",
		"demo.git",
		"/demo",
		"../demo.git",
		"/a/b.git",
		"/.git",
		"/demo.git/",
		"//demo.git",
		"/demo.git/extra",
		"/..git",
		"/.a.git",
		"",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, arg string) {
		name, ok := repoName(arg)
		if !ok {
			return
		}
		// A name is one segment of a path under the repositories directory, so
		// nothing that could climb or descend may survive as a name.
		if strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
			t.Fatalf("repoName(%q) = %q, which is a path rather than a name", arg, name)
		}
		if err := repo.ValidateName(name); err != nil {
			t.Fatalf("repoName(%q) = %q, which the repository store refuses: %v", arg, name, err)
		}
		// The name has to be the one git sends back for it.
		again, ok := repoName("/" + name + ".git")
		if !ok || again != name {
			t.Fatalf("repoName(%q) = %q, but \"/%s.git\" gives %q, %v", arg, name, name, again, ok)
		}
	})
}
