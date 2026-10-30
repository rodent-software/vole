package metadata

// Limits on the metadata a request is willing to read.
//
// The metadata branch is a tree of small markdown files, and every issue page
// render loads the whole of issues/ and requests/ to answer. Nothing about the
// format needs a large file, so the sizes here are generous rather than tight:
// their job is to make the cost of a page render independent of what a
// contributor pushed, not to police how long an issue may be.
//
// Both sides of the boundary use these numbers: the loader refuses a tree that
// is past them (so an anonymous read never allocates it), and pre-receive
// refuses a push that would create one (so the refusal arrives as a rejected
// push with a reason, not as a page that stops working afterwards).

import (
	"errors"
	"fmt"
	"strings"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/internal/format"
)

const (
	// MaxFileBytes is the largest single issue or comment file. A body is capped
	// at MaxBodyBytes, so the headroom is frontmatter and room for growth.
	MaxFileBytes = 4 << 20
	// MaxBodyBytes is the largest issue or comment body a writer may submit. It
	// matches the web form limit, so a body the browser accepts never fails on
	// the way to the branch.
	MaxBodyBytes = 2 << 20
	// MaxEntries is how many issue and comment files one load will read.
	MaxEntries = maxIssuesScan
	// MaxTreeBytes is how much issues/ and requests/ may total. A forge past
	// this needs pagination, which is a real feature and not a bigger number.
	MaxTreeBytes = 64 << 20
)

// readMetadata loads every file under prefix into a path -> content map, after
// checking the sizes of all of them in one git call. An oversized file is
// refused before any of it is allocated: that is the difference between a page
// that always costs what it usually costs and one that costs whatever the last
// push said.
func readMetadata(g *git.Repo, commit, prefix string) (map[string]string, error) {
	blobs, err := g.LsTreeR(commit)
	if err != nil {
		return nil, err
	}
	paths, shas := metadataPaths(blobs, prefix)
	if problems := metadataSizeProblems(paths, shas, g); len(problems) > 0 {
		return nil, errors.New(problems[0])
	}
	return readBlobs(g, paths, shas)
}

// readBlobs reads the named files in one git call. It is one process whether the
// prefix holds one file or ten thousand: a page that lists a repository's change
// requests must not cost a process per request, and a push validator must not
// cost one per file either.
func readBlobs(g *git.Repo, paths, shas []string) (map[string]string, error) {
	blobs, err := g.BlobsBySHA(shas)
	if err != nil {
		return nil, fmt.Errorf("cannot read the metadata files: %w", err)
	}
	contents := make(map[string]string, len(paths))
	for i, path := range paths {
		data, ok := blobs[shas[i]]
		if !ok {
			return nil, fmt.Errorf("metadata: %s was listed but not read", path)
		}
		contents[path] = string(data)
	}
	return contents, nil
}

// metadataPaths picks the files under prefix, keeping their object ids in step
// with their paths so a size can be looked up without a second walk.
func metadataPaths(blobs []git.Entry, prefix string) (paths, shas []string) {
	p := prefix + "/"
	for _, e := range blobs {
		if !strings.HasPrefix(e.Name, p) {
			continue
		}
		paths = append(paths, e.Name)
		shas = append(shas, e.SHA)
	}
	return paths, shas
}

// metadataSizeProblems reports every reason the named files are too big to read
// as a set: too many of them, one of them past MaxFileBytes, or all of them past
// MaxTreeBytes. It asks git for the sizes once and reads nothing.
func metadataSizeProblems(paths, shas []string, g *git.Repo) []string {
	if len(paths) > MaxEntries {
		return []string{fmt.Sprintf("metadata: refusing to read %d files (limit %d)", len(paths), MaxEntries)}
	}
	if len(paths) == 0 {
		return nil
	}
	sizes, err := g.BlobSizes(shas)
	if err != nil {
		return []string{fmt.Sprintf("metadata: cannot size the files: %v", err)}
	}
	var problems []string
	var total int64
	for i, path := range paths {
		size, ok := sizes[shas[i]]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s: cannot read the file", path))
			continue
		}
		if size > MaxFileBytes {
			problems = append(problems, fmt.Sprintf("%s: %s, limit %s per file",
				path, format.Bytes(size), format.Bytes(MaxFileBytes)))
			continue
		}
		total += size
	}
	if total > MaxTreeBytes {
		problems = append(problems, fmt.Sprintf("metadata: issues and change requests total %s, limit %s",
			format.Bytes(total), format.Bytes(MaxTreeBytes)))
	}
	return problems
}

// bodyProblems checks one prose body against MaxBodyBytes. The web form already
// refuses a body this large, so the check here is what keeps the CLI honest and
// what makes a hand-written push fail with a readable reason.
func bodyProblems(what, body string) []string {
	if len(body) > MaxBodyBytes {
		return []string{fmt.Sprintf("%s is %s, limit %s", what, format.Bytes(int64(len(body))), format.Bytes(MaxBodyBytes))}
	}
	return nil
}
