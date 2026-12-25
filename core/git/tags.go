package git

// Tags, because a release is an annotated tag and nothing else.
//
// Vole does not give releases their own store: the tag is authoritative
// (immutable, present in every clone, `git show v1.2.0` works), so a release page
// is a view over refs/tags plus the commits the tag ranges over. An artifact list
// belongs on the metadata branch.

import (
	"fmt"
	"strconv"
	"strings"
)

// Tag is one entry of refs/tags, peeled to the commit it names.
type Tag struct {
	Name      string
	OID       string // the tag object for an annotated tag, the commit for a lightweight one
	Commit    string // the commit the tag ultimately names
	Annotated bool   // false for a lightweight tag: no tagger, no message
	Tagger    string // "Name <email>", empty for a lightweight tag
	When      int64  // tagger date when annotated, commit date otherwise
	Subject   string // first line of the message
	Message   string // full message; only read for an annotated tag
}

// tagFormat is for-each-ref's view of a tag. %(*objectname) dereferences the tag
// object, which is how a release page finds the commit without a second call;
// %(subject) is a single line, so the field separator is safe.
const tagFormat = "%(refname:short)%1f%(objectname)%1f%(objecttype)%1f%(*objectname)%1f%(taggername)%1f%(taggerdate:unix)%1f%(creatordate:unix)%1f%(subject)"

// Tags lists every tag, newest first by creation date. A lightweight tag's
// creation date is its commit date, so mixed histories still sort sensibly.
func (r *Repo) Tags() ([]Tag, error) {
	out, errs, err := r.run(nil, "for-each-ref", "--sort=-creatordate",
		"--count="+strconv.Itoa(MaxRefsListed), "--format="+tagFormat, "refs/tags")
	if err != nil {
		return nil, fmt.Errorf("for-each-ref refs/tags: %w: %s", err, errs)
	}
	var tags []Tag
	for _, line := range strings.Split(strings.TrimRight(string(out), "\n"), "\n") {
		if line == "" {
			continue
		}
		f := strings.Split(line, "\x1f")
		if len(f) != 8 {
			continue
		}
		t := Tag{
			Name:      f[0],
			OID:       f[1],
			Annotated: f[2] == "tag",
			Commit:    f[1],
			Tagger:    f[4],
			Subject:   f[7],
		}
		if f[3] != "" {
			t.Commit = f[3] // annotated: the peeled commit
		}
		when := f[5]
		if !t.Annotated {
			when = f[6] // creatordate is the commit date for a lightweight tag
		}
		t.When, _ = strconv.ParseInt(when, 10, 64)
		tags = append(tags, t)
	}
	return tags, nil
}

// Tag resolves one tag by name. It reads the whole ref list rather than
// interpolating the name into a ref pattern: a pattern is a glob, and a name
// from a URL must not select somebody else's tag.
func (r *Repo) Tag(name string) (Tag, error) {
	tags, err := r.Tags()
	if err != nil {
		return Tag{}, err
	}
	for _, t := range tags {
		if t.Name != name {
			continue
		}
		if t.Annotated {
			// Only an annotated tag has a message of its own. For a lightweight
			// tag %(contents) is the commit message, which is not release notes.
			out, errs, err := r.run(nil, "for-each-ref", "--format=%(contents)",
				"refs/tags/"+name)
			if err != nil {
				return Tag{}, fmt.Errorf("read tag %q: %w: %s", name, err, errs)
			}
			t.Message = strings.TrimRight(string(out), "\n") + "\n"
		}
		return t, nil
	}
	return Tag{}, fmt.Errorf("no tag %q", name)
}

// CommitsBetween lists up to n commits reachable from `to` and not from `from`,
// which is what a release page's "since the previous release" section shows. An
// empty `from` means the tag's whole history.
func (r *Repo) CommitsBetween(from, to string, n int) ([]Commit, error) {
	rng := to
	if from != "" {
		rng = from + ".." + to
	}
	args := []string{"log", "--format=" + commitFormat}
	if n > 0 {
		args = append(args, "-n", strconv.Itoa(n))
	}
	args = append(args, rng, "--")
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("log %q: %w: %s", rng, err, errs)
	}
	return parseCommits(out), nil
}

// PreviousTag names the release a tag follows: the nearest annotated tag
// reachable from the tagged commit's first parent, or "" when there is none.
//
// It is ancestry, not date order, that decides this. Two tags created in the
// same second sort arbitrarily, and a release page whose "since" line changes
// between requests would be worse than one with no line at all.
func (r *Repo) PreviousTag(rev string) string {
	out, _, err := r.run(nil, "describe", "--abbrev=0", rev+"^")
	if err != nil {
		return "" // no tag reachable, or a root commit
	}
	return strings.TrimSpace(string(out))
}

// CountBetween counts the commits in `from..to`, for the heading a release page
// puts over its list. An empty `from` counts the tag's whole history.
func (r *Repo) CountBetween(from, to string) (int, error) {
	rng := to
	if from != "" {
		rng = from + ".." + to
	}
	out, _, err := r.run(nil, "rev-list", "--count", rng)
	if err != nil {
		return 0, nil //nolint:nilerr // an unborn or unreadable range is not worth a 500
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n, nil
}
