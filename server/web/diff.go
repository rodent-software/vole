package web

// Unified diff parsing for the web views. Git is the source of truth for what
// changed, so nothing here computes a diff: it reads the patch git prints and
// shapes it for a template. Two rules matter: every line is escaped by
// html/template on the way out, and a patch that is cut off (the cap) is shown
// as cut off rather than as a smaller change.

import (
	"html/template"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type diffFile struct {
	OldPath  string
	NewPath  string
	Binary   bool
	Language string // the Prism language for Label, or "" when it is not known
	Hunks    []diffHunk
	Added    int
	Removed  int
}

// Label is what to show as the file's name: the new path, or the old one for a
// deletion.
func (f diffFile) Label() string {
	if f.NewPath != "" {
		return f.NewPath
	}
	return f.OldPath
}

// pathspec is what git has to be told to print this file's patch. A rename needs
// both of its paths: filtered to the destination alone, git reports what is left
// as a new file and the rename is lost.
//
// A deletion has one path, on the old side, and must not hand git the empty new
// side: git refuses an empty pathspec outright, so asking for a deleted file used
// to fail the whole page. Nothing at all is the one answer a caller has to
// handle: it means there is no patch to ask for, not "every path".
func (f diffFile) pathspec() []string {
	if f.OldPath == "" && f.NewPath == "" {
		return nil
	}
	if f.OldPath != "" && f.NewPath != "" && f.OldPath != f.NewPath {
		return []string{f.OldPath, f.NewPath}
	}
	if f.NewPath != "" {
		return []string{f.NewPath}
	}
	return []string{f.OldPath}
}

type diffHunk struct {
	Header string
	Lines  []diffLine
}

type diffLine struct {
	Kind  string // "add", "del" or "ctx"
	OldNo int
	NewNo int
	Text  string
	// Comments are review comments anchored to this line, filled in by the request
	// view rather than by the parser. They are rendered beneath the line so the
	// reviewer can read the note where it applies.
	Comments []diffComment
}

// diffComment is one review comment shown beneath the line it is anchored to.
type diffComment struct {
	ID      string
	Author  string
	Created time.Time
	Body    template.HTML
}

var (
	hunkRE  = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)
	metaRE  = regexp.MustCompile(`^(index |old mode|new mode|similarity index|rename (from|to)|copy (from|to)|new file mode|deleted file mode)`)
	quoteRE = regexp.MustCompile(`^"(.*)"$`)
)

// parseDiff turns `git diff`/`git show` output into files, hunks and numbered
// lines. Unrecognised metadata is dropped: a viewer that shows "index 3f2a.." is
// showing the plumbing, not the change.
func parseDiff(patch string) []diffFile {
	var files []diffFile
	var cur *diffFile
	var hunk *diffHunk
	oldNo, newNo := 0, 0

	flushHunk := func() {
		if cur != nil && hunk != nil {
			cur.Hunks = append(cur.Hunks, *hunk)
			hunk = nil
		}
	}
	flushFile := func() {
		flushHunk()
		if cur != nil {
			name := cur.NewPath
			if name == "" {
				name = cur.OldPath
			}
			cur.Language = prismLanguage(name)
			files = append(files, *cur)
			cur = nil
		}
	}

	for _, line := range strings.Split(patch, "\n") {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flushFile()
			cur = &diffFile{}
		case cur == nil:
			continue
		case strings.HasPrefix(line, "--- "):
			cur.OldPath = diffPath(strings.TrimPrefix(line, "--- "))
		case strings.HasPrefix(line, "+++ "):
			cur.NewPath = diffPath(strings.TrimPrefix(line, "+++ "))
		case strings.HasPrefix(line, "Binary files ") || strings.HasPrefix(line, "GIT binary patch"):
			cur.Binary = true
		case metaRE.MatchString(line):
			// plumbing: shown nowhere
		case hunkRE.MatchString(line):
			flushHunk()
			m := hunkRE.FindStringSubmatch(line)
			oldNo, _ = strconv.Atoi(m[1])
			newNo, _ = strconv.Atoi(m[2])
			hunk = &diffHunk{Header: line}
		case hunk != nil && strings.HasPrefix(line, "+"):
			hunk.Lines = append(hunk.Lines, diffLine{Kind: "add", NewNo: newNo, Text: line[1:]})
			cur.Added++
			newNo++
		case hunk != nil && strings.HasPrefix(line, "-"):
			hunk.Lines = append(hunk.Lines, diffLine{Kind: "del", OldNo: oldNo, Text: line[1:]})
			cur.Removed++
			oldNo++
		case hunk != nil && strings.HasPrefix(line, " "):
			hunk.Lines = append(hunk.Lines, diffLine{Kind: "ctx", OldNo: oldNo, NewNo: newNo, Text: line[1:]})
			oldNo++
			newNo++
		case hunk != nil && strings.HasPrefix(line, `\`):
			// "\ No newline at end of file" belongs to the previous line.
		}
	}
	flushFile()
	return files
}

// diffPath normalises a ---/+++ path: strips the a/ or b/ prefix and the tab
// git appends when a path contains spaces.
func diffPath(p string) string {
	if i := strings.IndexByte(p, '\t'); i >= 0 {
		p = p[:i]
	}
	p = strings.TrimSpace(p)
	if m := quoteRE.FindStringSubmatch(p); m != nil {
		if q, err := strconv.Unquote(`"` + m[1] + `"`); err == nil {
			p = q
		}
	}
	if p == "/dev/null" {
		return ""
	}
	if len(p) > 2 && (strings.HasPrefix(p, "a/") || strings.HasPrefix(p, "b/")) {
		return p[2:]
	}
	return p
}

// diffSummary is the "3 files changed, +12 −4" line under a heading.
func diffSummary(files []diffFile) (added, removed int) {
	for _, f := range files {
		added += f.Added
		removed += f.Removed
	}
	return added, removed
}
