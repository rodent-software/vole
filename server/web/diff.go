package web

// Unified diff parsing for the web views. Git is the source of truth for what
// changed, so nothing here computes a diff: it reads the patch git prints and
// shapes it for a template. Two rules matter: every line is escaped by
// html/template on the way out, and a patch that is cut off (the cap) is shown
// as cut off rather than as a smaller change.

import (
	"html/template"
	"net/url"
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
	// OutdatedComments are anchored threads on this file whose blob has moved on
	// since they were written. They cannot be attached to a current line without
	// lying about where the code is, so the file header links to the discussion.
	OutdatedComments []diffComment

	// Repo, OldRef and NewRef locate each side of the file in the raw route,
	// which is what lets an image be shown instead of a "binary file" note. A
	// view that cannot name a commit for a side leaves that ref empty, and the
	// side is not previewed; the URL builders report that with "".
	Repo   string
	OldRef string
	NewRef string
}

// Label is what to show as the file's name: the new path, or the old one for a
// deletion.
func (f diffFile) Label() string {
	if f.NewPath != "" {
		return f.NewPath
	}
	return f.OldPath
}

// CommentCount is the number of current inline review comments attached to the
// file's lines. The file header uses it so a folded file still says discussion
// is inside.
func (f diffFile) CommentCount() int {
	n := 0
	for _, h := range f.Hunks {
		n += h.CommentCount()
	}
	return n
}

// CommentCount is the number of current inline review comments inside the hunk.
// A collapsed hunk keeps the count in its summary so comments remain
// discoverable without unfolding every hunk.
func (h diffHunk) CommentCount() int {
	n := 0
	for _, l := range h.Lines {
		n += len(l.Comments)
	}
	return n
}

// diffMedia is one side of a changed file that can be shown rather than read: a
// picture, or a 3D model. Src is the raw URL and "" when that side does not
// exist or has nothing to preview; Model says which kind it is, and Format names
// the model loader ("stl", "obj", "gltf", "glb" or "3mf").
type diffMedia struct {
	Src    string
	Format string
	Model  bool
}

// OldMedia and NewMedia locate the two sides in the raw route. The old side of a
// deletion and the new side of an addition are the only file that exists, so
// each is answered on its own.
func (f diffFile) OldMedia() diffMedia { return f.media(f.OldRef, f.OldPath) }
func (f diffFile) NewMedia() diffMedia { return f.media(f.NewRef, f.NewPath) }

func (f diffFile) media(ref, p string) diffMedia {
	if f.Repo == "" || ref == "" || p == "" {
		return diffMedia{}
	}
	src := "/" + url.PathEscape(f.Repo) + "/raw/" + url.PathEscape(ref) + "/" + pathURL(p)
	switch {
	case isImage(p):
		return diffMedia{Src: src}
	case isModel(p):
		return diffMedia{Src: src, Format: modelFormat(p), Model: true}
	}
	return diffMedia{}
}

// withDiffMedia records where each changed file's two sides can be read. The
// refs are commits, not ranges, because the raw route resolves one revision.
func withDiffMedia(repo, oldRef, newRef string, files []diffFile) {
	for i := range files {
		files[i].Repo = repo
		files[i].OldRef = oldRef
		files[i].NewRef = newRef
	}
}

// diffHasMedia reports whether any file in the diff would be shown rather than
// read. A request view resolves the commits behind its range only when one is.
func diffHasMedia(files []diffFile) bool {
	for _, f := range files {
		if isImage(f.OldPath) || isImage(f.NewPath) || isModel(f.OldPath) || isModel(f.NewPath) {
			return true
		}
	}
	return false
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
	// Coverage is "covered" or "uncovered" on an added line named by a coverage
	// report, and empty when no report names the line. It is filled in by the
	// request view, not by the diff parser.
	Coverage string
	// Comments are review comments anchored to this line, filled in by the request
	// view rather than by the parser. They are rendered beneath the line so the
	// reviewer can read the note where it applies.
	Comments []diffComment
}

// diffComment is one review comment shown beneath the line it is anchored to.
type diffComment struct {
	ID            string
	Author        string
	Created       time.Time
	Body          template.HTML
	Attachments   []attachmentView
	Finding       bool
	Resolved      bool
	HeadShort     string
	OlderRevision bool
	Path          string
	Line          int
	Side          string
}

var (
	hunkRE  = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)
	metaRE  = regexp.MustCompile(`^(index |old mode|new mode|similarity index|rename (from|to)|copy (from|to)|new file mode|deleted file mode)`)
	quoteRE = regexp.MustCompile(`^"(.*)"$`)
)

// parseDiff turns `git diff`/`git show` output into files, hunks and numbered
// lines. Unrecognised metadata is dropped: a viewer that shows "index 3f2a.." is
// showing the plumbing, not the change. Every file is named, whether git printed
// its names in the diff --git header, in a ---/+++ pair, or in both.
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
			// The header names both sides, and for a binary file it is the only
			// place that does: git prints "Binary files ... differ" instead of a
			// ---/+++ pair, and a pure rename has neither. Without this a picture
			// has no path to build a raw URL from, and a renamed file has no name.
			cur.OldPath, cur.NewPath = diffGitPaths(strings.TrimPrefix(line, "diff --git "))
		case cur == nil:
			continue
		case strings.HasPrefix(line, "--- "):
			cur.OldPath = diffPath(strings.TrimPrefix(line, "--- "))
		case strings.HasPrefix(line, "+++ "):
			cur.NewPath = diffPath(strings.TrimPrefix(line, "+++ "))
		// The header cannot say which side is absent; these two mode lines can,
		// and they come before the binary marker rather than after a /dev/null
		// pair that a binary file never gets.
		case strings.HasPrefix(line, "new file mode"):
			cur.OldPath = ""
		case strings.HasPrefix(line, "deleted file mode"):
			cur.NewPath = ""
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
		case hunk != nil && len(line) > 0 && line[0] == '\\':
			// "\ No newline at end of file" belongs to the previous line.
		}
	}
	flushFile()
	return files
}

// diffGitPaths reads the two names out of a `diff --git` line. Quoting is per
// name, so either side may be a quoted C string while the other is not; an
// unquoted pair is split at the b/ prefix of the second name.
func diffGitPaths(rest string) (oldPath, newPath string) {
	if old, remainder, ok := cutQuotedPath(rest); ok {
		remainder = strings.TrimSpace(remainder)
		if newName, _, ok := cutQuotedPath(remainder); ok {
			return diffPath(old), diffPath(newName)
		}
		return diffPath(old), diffPath(remainder)
	}
	// An unquoted old name ends where the new one starts. A quoted new name is
	// preceded by a space and a quote, not by " b/".
	if i := strings.LastIndex(rest, " b/"); i >= 0 {
		return diffPath(rest[:i]), diffPath(rest[i+1:])
	}
	if i := strings.LastIndex(rest, ` "`); i >= 0 {
		if newName, _, ok := cutQuotedPath(rest[i+1:]); ok {
			return diffPath(rest[:i]), diffPath(newName)
		}
	}
	return "", ""
}

// cutQuotedPath reads one quoted path from the front of s, returning the token,
// the rest of the line, and whether there was one. Git escapes a byte it cannot
// print, so a backslash consumes the byte after it.
func cutQuotedPath(s string) (quoted, rest string, ok bool) {
	if !strings.HasPrefix(s, `"`) {
		return "", s, false
	}
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return s[:i+1], s[i+1:], true
		}
	}
	return "", s, false
}

// diffPath normalises a path from a diff header: strips the a/ or b/ prefix, the
// tab git appends when a path contains spaces, and the quoting it uses for a name
// with an unprintable byte. /dev/null is the absent side of the file.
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
