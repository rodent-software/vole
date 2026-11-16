package hook

// Releases are mutable; the releases a channel names are not.
//
// A release is an annotated tag plus the artifact pointers under
// releases/<tag>/. Its notes can be edited and its files replaced or removed
// after publication, because a mistyped note or a rebuilt binary is not a reason
// to cut a new version. Editing the notes re-tags the name, so the pointer is a
// new tag object; that is ordinary history, not a rewrite of anything the forge
// stored separately.
//
// A channel is different: it is the promise that one URL keeps serving one
// release. It records the tag name and the tag object, so a re-tag would leave it
// dangling and a changed pointer would put different bytes under a name a package
// manager has already cached. The rule is therefore a precondition: a release a
// channel targets may not change at all until the channel targets something else.
// Adding a path is included because the channel serves the whole tree, and a
// rule with an exception per file kind is harder to state and to check than one
// that says "move the channel first".

import (
	"fmt"
	"sort"
	"strings"

	"rodent.software/vole/core/git"
	"rodent.software/vole/internal/format"
	"rodent.software/vole/metadata"
)

// releaseFindings reports the changes a channel would notice. channels answers
// with the channel names that target a tag, in name order; an error means the
// list could not be read, and an unreadable list refuses the change rather than
// guessing that nothing names the release.
func releaseFindings(g *git.Repo, c change, channels func(tag string) ([]string, error)) []string {
	if strings.HasPrefix(c.ref, "refs/tags/") {
		if c.old == "" || c.old == git.ZeroSHA || c.new == c.old {
			return nil // a new tag, or one whose object is unchanged
		}
		name := strings.TrimPrefix(c.ref, "refs/tags/")
		names, err := channels(name)
		if err != nil {
			return []string{fmt.Sprintf("%s: cannot read the channel list: %v", c.ref, err)}
		}
		if len(names) == 0 {
			return nil
		}
		verb := "edited"
		if c.new == "" || c.new == git.ZeroSHA {
			verb = "deleted"
		}
		return []string{fmt.Sprintf(
			"%s: %s this release, so it cannot be %s; point each channel at "+
				"another release first (`vole release channel set %s <tag>`)",
			c.ref, channelTargets(names), verb, names[0])}
	}
	if c.ref != metadata.Ref {
		return nil
	}
	if c.old == "" || c.old == git.ZeroSHA {
		return nil // a new metadata branch publishes nothing old
	}
	before := releaseBlobs(g, c.old)
	after := releaseBlobs(g, c.new) // an empty map when the branch is deleted
	// Every path either side, so an addition is compared as well: a channel
	// serves the tree, and a new download under it is a change like any other.
	paths := make([]string, 0, len(before)+len(after))
	for path := range before {
		paths = append(paths, path)
	}
	for path := range after {
		if _, seen := before[path]; !seen {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)

	var problems []string
	for _, path := range paths {
		now, inAfter := after[path]
		was, inBefore := before[path]
		if inAfter && inBefore && now == was {
			continue // unchanged
		}
		tag := releaseTag(path)
		if tag == "" {
			continue
		}
		names, err := channels(tag)
		if err != nil {
			problems = append(problems, fmt.Sprintf("%s: cannot read the channel list: %v", path, err))
			continue
		}
		if len(names) == 0 {
			continue
		}
		switch {
		case !inAfter:
			problems = append(problems, fmt.Sprintf(
				"%s: %s the release %s, so a file cannot be removed; "+
					"point each channel at another release first", path, channelTargets(names), tag))
		case !inBefore:
			problems = append(problems, fmt.Sprintf(
				"%s: %s the release %s, so a file cannot be added; "+
					"point each channel at another release first", path, channelTargets(names), tag))
		default:
			problems = append(problems, fmt.Sprintf(
				"%s: %s the release %s, so a file cannot be re-pointed at different bytes; "+
					"point each channel at another release first", path, channelTargets(names), tag))
		}
	}
	return problems
}

// channelTargets names the channels and agrees with its verb: "channel stable
// targets" or "channels stable and beta target".
func channelTargets(names []string) string {
	if len(names) == 1 {
		return "channel " + names[0] + " targets"
	}
	return "channels " + format.Names(names) + " target"
}

// releaseTag is the tag a metadata path publishes under: releases/<tag>/<path>.
// A path that is not inside a release tree has no tag, and a tag containing "/"
// is refused by the writers, so the first segment is the whole answer.
func releaseTag(path string) string {
	parts := strings.SplitN(path, "/", 3)
	if len(parts) != 3 || parts[0] != metadata.ReleasesDir || parts[1] == "" {
		return ""
	}
	return parts[1]
}

// releaseBlobs maps every path under releases/ in a commit to its blob id. The
// blob id is the pointer text, so an unchanged artifact has an unchanged id: the
// comparison needs no parsing and cannot be fooled by a reformatted pointer.
func releaseBlobs(g *git.Repo, commit string) map[string]string {
	if commit == "" || commit == git.ZeroSHA {
		return nil
	}
	entries, err := g.LsTreeR(commit)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, e := range entries {
		if e.Type == "blob" && strings.HasPrefix(e.Name, metadata.ReleasesDir+"/") {
			out[e.Name] = e.SHA
		}
	}
	return out
}
