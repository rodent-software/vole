package git

// The sizes and counts a quota check needs. They are one `git` invocation each so
// a refused push costs a bounded amount of work.

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
)

// EntrySize is one blob under a tree, with the number of bytes it holds.
type EntrySize struct {
	Entry
	Size int64
}

// LsTreeSizes lists every blob under treeish recursively, with sizes. It is
// LsTreeR plus `-l`, which is what a metadata quota sums.
func (r *Repo) LsTreeSizes(treeish string) ([]EntrySize, error) {
	out, errs, err := r.run(nil, "ls-tree", "-r", "-l", "-z", treeish)
	if err != nil {
		return nil, fmt.Errorf("ls-tree -r -l %q: %w: %s", treeish, err, errs)
	}
	var es []EntrySize
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			return nil, fmt.Errorf("bad ls-tree record %q", rec)
		}
		// "<mode> SP <type> SP <sha> SP* <size> TAB <path>"
		f := strings.Fields(string(rec[:tab]))
		if len(f) < 4 {
			return nil, fmt.Errorf("bad ls-tree record %q", rec)
		}
		size, _ := strconv.ParseInt(f[3], 10, 64)
		es = append(es, EntrySize{
			Entry: Entry{Mode: f[0], Type: f[1], SHA: f[2], Name: string(rec[tab+1:])},
			Size:  size,
		})
	}
	return es, nil
}

// RefCount counts the branches and tags. It is a count rather than a listing: the
// quota check must see every ref, while the pages deliberately cap what they show.
func (r *Repo) RefCount() (int, error) {
	out, errs, err := r.run(nil, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/tags")
	if err != nil {
		return 0, fmt.Errorf("for-each-ref: %w: %s", err, errs)
	}
	n := 0
	for _, line := range strings.Split(string(out), "\n") {
		if strings.TrimSpace(line) != "" {
			n++
		}
	}
	return n, nil
}

// DiskUsage is how many bytes the repository's objects take on disk: the pack
// files plus loose objects plus any garbage git has left. It is what a repository
// size quota compares against.
func (r *Repo) DiskUsage() (int64, error) {
	out, errs, err := r.run(nil, "count-objects", "-v")
	if err != nil {
		return 0, fmt.Errorf("count-objects: %w: %s", err, errs)
	}
	var total int64
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok {
			continue
		}
		n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
		if err != nil {
			continue
		}
		switch k {
		case "size", "size-pack", "size-garbage":
			// KiB, per git-count-objects(1).
			total += n << 10
		}
	}
	return total, nil
}
