// Spike: is frontmatter a better on-disk format for issues on refs/heads/vole
// than the current meta.json + description.md pair?
//
// Two modes:
//
//	go run . -mode probe   # which YAML scalar forms need quoting, for titles and labels
//	go run . -mode diffs   # real git diffs of both formats for the same edit sequence
//
// Throwaway. Nothing here ships.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

const created = "2026-10-23T12:00:00Z"

func main() {
	mode := flag.String("mode", "probe", "probe = YAML edge cases; diffs = real git diffs of both formats")
	noUpdated := flag.Bool("no-updated", false, "diffs: drop the updated field from both formats")
	flag.Parse()
	switch *mode {
	case "probe":
		probeTitles()
		probeLabels()
	case "diffs":
		if err := diffs(*noUpdated); err != nil {
			fmt.Fprintln(os.Stderr, "diffs:", err)
			os.Exit(1)
		}
	default:
		fmt.Fprintln(os.Stderr, "unknown -mode", *mode)
		os.Exit(2)
	}
}

// ---------------------------------------------------------------- the format

// fm is the frontmatter block. Field names are the public format.
type fm struct {
	Title     string   `yaml:"title"`
	State     string   `yaml:"state"`
	Author    string   `yaml:"author"`
	Created   string   `yaml:"created"`
	Updated   string   `yaml:"updated,omitempty"`
	Labels    []string `yaml:"labels,omitempty"`
	Assignees []string `yaml:"assignees,omitempty"`
}

// quote renders a YAML double-quoted scalar. Control characters are refused
// rather than escaped, so a title can never become two lines.
func quote(s string) (string, error) {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch {
		case r == '"':
			b.WriteString(`\"`)
		case r == '\\':
			b.WriteString(`\\`)
		case r < 0x20 || r == 0x7f:
			return "", fmt.Errorf("control character %q is not allowed in a title", r)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String(), nil
}

// plainSafe reports whether s survives an unquoted (plain) YAML scalar
// unchanged. It asks the parser instead of carrying a list of YAML's reserved
// words, so the answer cannot drift from the reader.
func plainSafe(s string) bool {
	if strings.TrimSpace(s) != s || s == "" {
		return false
	}
	var probe struct {
		K string `yaml:"k"`
	}
	if err := yaml.Unmarshal([]byte("k: "+s+"\n"), &probe); err != nil {
		return false
	}
	return probe.K == s
}

// renderIssue writes one issue as a single frontmatter markdown file: metadata
// first, body below the closing fence.
func renderIssue(i issue) (string, error) {
	title, err := quote(i.Title)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("---\n")
	fmt.Fprintf(&b, "title: %s\n", title)
	fmt.Fprintf(&b, "state: %s\n", i.State)
	fmt.Fprintf(&b, "author: %s\n", i.Author)
	fmt.Fprintf(&b, "created: %s\n", i.Created)
	if i.Updated != "" {
		fmt.Fprintf(&b, "updated: %s\n", i.Updated)
	}
	if len(i.Labels) > 0 {
		b.WriteString("labels:\n")
		labels := append([]string(nil), i.Labels...)
		sort.Strings(labels)
		for _, l := range labels {
			if plainSafe(l) {
				fmt.Fprintf(&b, "  - %s\n", l)
				continue
			}
			q, err := quote(l)
			if err != nil {
				return "", err
			}
			fmt.Fprintf(&b, "  - %s\n", q)
		}
	}
	b.WriteString("---\n")
	b.WriteString(i.Body)
	if !strings.HasSuffix(i.Body, "\n") {
		b.WriteString("\n")
	}
	return b.String(), nil
}

// parseIssue is the reader: find the fence, decode the head, keep the rest as
// the body.
func parseIssue(raw string) (fm, string, error) {
	var out fm
	if !strings.HasPrefix(raw, "---\n") {
		return out, "", fmt.Errorf("no frontmatter fence")
	}
	rest := raw[4:]
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return out, "", fmt.Errorf("unterminated frontmatter")
	}
	head, body := rest[:end], rest[end+5:]
	dec := yaml.NewDecoder(strings.NewReader(head))
	dec.KnownFields(true)
	if err := dec.Decode(&out); err != nil {
		return out, "", err
	}
	return out, body, nil
}

// ---------------------------------------------------------------- probe mode

func probeTitles() {
	tests := []struct{ name, title string }{
		{"plain", "crash on startup"},
		{"colon-space", "panic: nil map"},
		{"colon-nospace", "panic:nil map"},
		{"hash-space", "fix #12 crash"},
		{"hash-nospace", "fix#12 crash"},
		{"leading-dash", "- not a list"},
		{"leading-star", "*anchor"},
		{"leading-amp", "&anchor"},
		{"leading-bang", "!tag"},
		{"leading-pct", "%dir"},
		{"leading-at", "@mention"},
		{"leading-tick", "`tick`"},
		{"leading-brace", "{a: b}"},
		{"leading-bracket", "[a, b]"},
		{"leading-gt", "> folded"},
		{"leading-pipe", "| literal"},
		{"leading-question", "? maybe"},
		{"reserved-true", "true"},
		{"reserved-yes", "yes"},
		{"reserved-on", "on"},
		{"reserved-null", "null"},
		{"reserved-tilde", "~"},
		{"number-int", "123"},
		{"number-float", "1.5"},
		{"number-hex", "0x10"},
		{"doc-start", "--- separator"},
		{"doc-end", "... and so on"},
		{"double-quote", `say "hi"`},
		{"single-quote", "it's broken"},
		{"backslash", `path C:\temp`},
		{"html", "crash on a<b> & c"},
		{"unicode", "café ☕ breaks"},
		{"long-200", strings.Repeat("very long title ", 14)[:200]},
		{"trailing-space", "trailing space "},
		{"leading-space", " leading space"},
		{"empty", ""},
	}

	fmt.Println("== titles: library emission vs always-quoted vs a hand-edit that forgets the quotes ==")
	fmt.Printf("%-18s %5s %4s %6s  %-28s %s\n", "case", "lines", "rt", "quoted", "hand-edit without quotes", "validator")

	var wrap, altered, silently, rejected, quotedBad int
	for _, t := range tests {
		// (a) what yaml.v3 emits for the struct.
		lib, err := yaml.Marshal(struct {
			Title string `yaml:"title"`
			State string `yaml:"state"`
		}{t.title, "open"})
		if err != nil {
			fmt.Printf("%-18s marshal error: %v\n", t.name, err)
			continue
		}
		head := strings.SplitN(string(lib), "\nstate:", 2)[0]
		lines := strings.Count(head, "\n") + 1
		var back struct {
			Title string `yaml:"title"`
		}
		if err := yaml.Unmarshal(lib, &back); err != nil || back.Title != t.title {
			fmt.Printf("%-18s library round-trip FAILED (%v)\n", t.name, err)
		}

		// (b) our writer: always double-quoted.
		q, qerr := quote(t.title)
		quotedOK := false
		if qerr == nil {
			var pb struct {
				Title string `yaml:"title"`
			}
			if err := yaml.Unmarshal([]byte("title: "+q+"\n"), &pb); err == nil && pb.Title == t.title {
				quotedOK = true
			}
		}
		if !quotedOK {
			quotedBad++
		}

		// (c) a human editing by hand without quotes.
		var raw struct {
			Title string `yaml:"title"`
		}
		rerr := yaml.Unmarshal([]byte("title: "+t.title+"\n"), &raw)
		handEdit := "ok"
		switch {
		case rerr != nil:
			handEdit = "parse error (loud)"
		case raw.Title != t.title && raw.Title == "":
			handEdit = "silently empty"
		case raw.Title != t.title:
			handEdit = "silently " + truncate(raw.Title, 20)
		}
		// The proposed validator rule: an unquoted title line must parse back to
		// exactly its own text; a quoted one is taken at face value.
		plainLine := "title: " + t.title
		accepts := strings.HasPrefix(strings.TrimSpace(plainLine[len("title:"):]), `"`) ||
			(rerr == nil && raw.Title == strings.TrimSpace(t.title))
		validator := "accept"
		if !accepts {
			validator = "REJECT"
		}
		if handEdit != "ok" {
			altered++
			if accepts {
				silently++
			}
		}
		if !accepts {
			rejected++
		}
		if lines > 1 {
			wrap++
		}
		fmt.Printf("%-18s %5d %4s %6s  %-28s %s\n", t.name, lines, "ok", okStr(quotedOK), handEdit, validator)
	}
	fmt.Printf("\ntitles: %d cases. Library emission folds %d past one line. %d hand-edits without quotes change the value, %d of them silently; the validator rejects %d and accepts the rest. Our writer: %d failures.\n",
		len(tests), wrap, altered, silently, rejected, quotedBad)
}

func probeLabels() {
	tests := []string{"bug", "needs-repro", "yes", "on", "no", "off", "null", "true", "~", "1.5", "123", "0x10", "y", "n", "a-b_c.d"}

	fmt.Println("\n== labels: block sequence, unquoted vs quoted-when-needed ==")
	fmt.Printf("%-12s %-10s %-10s %s\n", "label", "unquoted", "as written", "note")

	var unquotedBad int
	for _, l := range tests {
		var back struct {
			Labels []string `yaml:"labels"`
		}
		_ = yaml.Unmarshal([]byte("labels:\n  - "+l+"\n"), &back)
		got := "<parse error>"
		switch {
		case len(back.Labels) == 1:
			got = back.Labels[0]
		}
		ok := got == l
		if !ok {
			unquotedBad++
		}
		asWritten := l
		if !plainSafe(l) {
			asWritten, _ = quote(l)
		}
		note := ""
		if !ok {
			note = "silently changes value"
		}
		fmt.Printf("%-12s %-10s %-10s %s\n", l, got, asWritten, note)
	}
	fmt.Printf("\nlabels: %d of %d unquoted labels do not survive the parse; quoting-when-needed writes %d of %d unchanged\n",
		unquotedBad, len(tests), countPlain(tests), len(tests))
}

func countPlain(ls []string) int {
	n := 0
	for _, l := range ls {
		if plainSafe(l) {
			n++
		}
	}
	return n
}

func okStr(b bool) string {
	if b {
		return "ok"
	}
	return "FAIL"
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n-1] + "…"
}

// ---------------------------------------------------------------- diff mode

type issue struct {
	Title   string
	State   string
	Author  string
	Created string
	Updated string
	Labels  []string
	Body    string
}

// jsonMeta mirrors internal/issues/meta exactly, including omitempty and the
// 200-byte title limit the real writer applies.
type jsonMeta struct {
	Title     string   `json:"title"`
	State     string   `json:"state"`
	Author    string   `json:"author"`
	Created   string   `json:"created"`
	Updated   string   `json:"updated,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
}

func diffs(noUpdated bool) error {
	steps := []step{
		{"create", issue{Title: "crash on startup", State: "open", Author: "keenan", Created: created,
			Labels: []string{"bug"}, Body: "It broke.\n"}},
		{"add label needs-repro", issue{Title: "crash on startup", State: "open", Author: "keenan", Created: created,
			Updated: "2026-10-23T12:10:00Z", Labels: []string{"bug", "needs-repro"}, Body: "It broke.\n"}},
		{"close", issue{Title: "crash on startup", State: "closed", Author: "keenan", Created: created,
			Updated: "2026-10-23T12:20:00Z", Labels: []string{"bug", "needs-repro"}, Body: "It broke.\n"}},
		{"reopen", issue{Title: "crash on startup", State: "open", Author: "keenan", Created: created,
			Updated: "2026-10-23T12:30:00Z", Labels: []string{"bug", "needs-repro"}, Body: "It broke.\n"}},
		{"retitle", issue{Title: "crash on a<b> & c", State: "open", Author: "keenan", Created: created,
			Updated: "2026-10-23T12:40:00Z", Labels: []string{"bug", "needs-repro"}, Body: "It broke.\n"}},
		{"edit body", issue{Title: "crash on a<b> & c", State: "open", Author: "keenan", Created: created,
			Updated: "2026-10-23T12:50:00Z", Labels: []string{"bug", "needs-repro"},
			Body: "It broke.\n\nRepro: run vole.\n"}},
		{"remove last label", issue{Title: "crash on a<b> & c", State: "open", Author: "keenan", Created: created,
			Updated: "2026-10-23T13:00:00Z", Labels: []string{"bug"}, Body: "It broke.\n\nRepro: run vole.\n"}},
	}
	totals, err := runSequence("one issue, six edits", steps, noUpdated, true)
	if err != nil {
		return err
	}
	fmt.Printf("\n================ changed lines across %d edits ================\n", len(steps)-1)
	fmt.Printf("%-14s %d\n%-14s %d\n", "json", totals["json"], "frontmatter", totals["frontmatter"])

	first, err := runSequence("first label on a labelless issue", firstLabelSteps(), noUpdated, true)
	if err != nil {
		return err
	}
	fmt.Printf("\n================ changed lines, first label ever ================\n")
	fmt.Printf("%-14s %d\n%-14s %d\n", "json", first["json"], "frontmatter", first["frontmatter"])
	return nil
}

// firstLabelSteps covers the case the JSON writer wastes the most lines on: the
// labels key does not exist until the first label does.
func firstLabelSteps() []step {
	base := issue{Title: "slow query", State: "open", Author: "keenan", Created: created,
		Body: "Queries take four seconds.\n"}
	withBug := base
	withBug.Updated = "2026-10-23T14:10:00Z"
	withBug.Labels = []string{"bug"}
	back := withBug
	back.Updated = "2026-10-23T14:20:00Z"
	back.Labels = nil
	return []step{{"create", base}, {"add first label", withBug}, {"remove it again", back}}
}

type step struct {
	name string
	iss  issue
}

// runSequence commits the same edits in both formats and counts the lines git
// reports as changed.
func runSequence(header string, steps []step, noUpdated, showPatches bool) (map[string]int, error) {
	root, err := os.MkdirTemp("", "fm-diff-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(root)

	totals := map[string]int{}
	for _, format := range []string{"json", "frontmatter"} {
		dir := filepath.Join(root, format)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, err
		}
		if _, err := git(dir, "init", "-q", "-b", "vole"); err != nil {
			return nil, err
		}
		fmt.Printf("\n================ %s [%s] ================\n", header, format)
		for _, s := range steps {
			if noUpdated {
				s.iss.Updated = ""
			}
			if err := writeIssue(dir, format, "01JBISSUE0000000000000000A", s.iss); err != nil {
				return nil, err
			}
			if _, err := git(dir, "add", "-A"); err != nil {
				return nil, err
			}
			if _, err := git(dir, "commit", "-q", "-m", s.name); err != nil {
				return nil, err
			}
			if s.name == "create" {
				continue // the initial add is not a diff
			}
			stat, err := git(dir, "diff", "--numstat", "HEAD~1", "HEAD")
			if err != nil {
				return nil, err
			}
			added, removed := numstat(stat)
			totals[format] += added + removed
			fmt.Printf("\n--- %-22s +%d -%d = %d\n", s.name, added, removed, added+removed)
			if showPatches {
				patch, err := git(dir, "diff", "-U1", "HEAD~1", "HEAD")
				if err != nil {
					return nil, err
				}
				fmt.Print(patch)
			}
		}
	}
	return totals, nil
}

func writeIssue(dir, format string, id string, iss issue) error {
	switch format {
	case "json":
		base := filepath.Join(dir, "issues", id)
		if err := os.MkdirAll(base, 0o755); err != nil {
			return err
		}
		m := jsonMeta{
			Title: iss.Title, State: iss.State, Author: iss.Author, Created: iss.Created,
			Updated: iss.Updated, Labels: iss.Labels, Assignees: nil,
		}
		b, err := json.MarshalIndent(m, "", "  ")
		if err != nil {
			return err
		}
		b = append(b, '\n')
		if err := os.WriteFile(filepath.Join(base, "meta.json"), b, 0o644); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(base, "description.md"), []byte(iss.Body), 0o644)
	case "frontmatter":
		base := filepath.Join(dir, "issues", id)
		if err := os.MkdirAll(base, 0o755); err != nil {
			return err
		}
		raw, err := renderIssue(iss)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(base, "issue.md"), []byte(raw), 0o644)
	}
	return fmt.Errorf("unknown format %q", format)
}

func numstat(out string) (added, removed int) {
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		var a, r int
		fmt.Sscanf(f[0], "%d", &a)
		fmt.Sscanf(f[1], "%d", &r)
		added += a
		removed += r
	}
	return added, removed
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=spike", "GIT_AUTHOR_EMAIL=spike@example.com",
		"GIT_COMMITTER_NAME=spike", "GIT_COMMITTER_EMAIL=spike@example.com",
		"GIT_AUTHOR_DATE="+created, "GIT_COMMITTER_DATE="+created,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return string(out), nil
}
