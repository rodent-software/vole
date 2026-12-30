package git

import (
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"hash"
	"math/rand/v2"
	"strings"
	"time"
)

// FlatTree reads every blob under commit as a path -> content map. Callers mutate
// the map and hand it back to CommitFiles, which is the simplest way to express
// "update one file in a tree" without a worktree.
func (r *Repo) FlatTree(commit string) (map[string][]byte, error) {
	files, _, err := r.flatTree(commit)
	return files, err
}

// flatTree reads the blobs and every entry, including directories, keyed by
// path. A writer that starts from an existing commit needs the directory ids as
// well as the content, because it reuses both for the parts it did not change.
func (r *Repo) flatTree(commit string) (map[string][]byte, map[string]Entry, error) {
	files := map[string][]byte{}
	entries := map[string]Entry{}
	if commit == "" {
		return files, entries, nil
	}
	list, err := r.LsTreeRT(commit)
	if err != nil {
		return nil, nil, err
	}
	shas := make([]string, 0, len(list))
	for _, e := range list {
		entries[e.Name] = e
		if e.Type == "blob" {
			shas = append(shas, e.SHA)
		}
	}
	blobs, err := r.BlobsBySHA(shas)
	if err != nil {
		return nil, nil, err
	}
	for _, e := range list {
		if e.Type != "blob" {
			continue
		}
		data, ok := blobs[e.SHA]
		if !ok {
			return nil, nil, fmt.Errorf("flat tree: %s has no content for %s", e.Name, e.SHA)
		}
		files[e.Name] = data
	}
	return files, entries, nil
}

// WriteFlatTree writes a nested tree from flat paths and returns its id. It
// writes every blob it is given, so it is for a tree that does not exist yet;
// CommitFiles reuses the parts of an existing tree that did not change.
func WriteFlatTree(g *Repo, files map[string][]byte) (string, error) {
	var entries []Entry
	dirs := map[string]map[string][]byte{}
	for path, content := range files {
		parts := strings.SplitN(path, "/", 2)
		if len(parts) == 1 {
			blob, err := g.HashObject(content)
			if err != nil {
				return "", err
			}
			entries = append(entries, Entry{Mode: "100644", Type: "blob", SHA: blob, Name: parts[0]})
			continue
		}
		if dirs[parts[0]] == nil {
			dirs[parts[0]] = map[string][]byte{}
		}
		dirs[parts[0]][parts[1]] = content
	}
	for name, sub := range dirs {
		sha, err := WriteFlatTree(g, sub)
		if err != nil {
			return "", err
		}
		entries = append(entries, Entry{Mode: "040000", Type: "tree", SHA: sha, Name: name})
	}
	return g.MkTree(entries)
}

// CommitFiles applies mutate to the tree behind ref and moves the ref with a
// compare-and-swap, attributing the commit to author. It is the single write path
// for metadata refs; a second implementation would eventually disagree about
// ordering or retries, and that shows up as lost data.
//
// CommitFilesBy is the same write for a caller whose author is only known once the
// tree has been read.
func CommitFiles(g *Repo, ref string, mutate func(map[string][]byte) error, message, author string) (string, error) {
	return CommitFilesBy(g, ref, func(files map[string][]byte) (string, error) {
		return author, mutate(files)
	}, message)
}

// CommitFileFrom builds a commit based on base with path set to content. It
// rewrites only the trees along path and reuses every unchanged entry, including
// non-blob entries such as gitlinks (mode 160000), and never reads unrelated
// blobs. It does not move a ref, so a caller creating a new branch can validate
// the commit before publishing it.
func CommitFileFrom(g *Repo, base, path string, content []byte, message, author string) (string, error) {
	parts := strings.Split(path, "/")
	if path == "" || strings.HasPrefix(path, "/") || strings.HasSuffix(path, "/") {
		return "", fmt.Errorf("commit file: invalid path %q", path)
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return "", fmt.Errorf("commit file: invalid path %q", path)
		}
	}
	root, err := g.TreeOf(base)
	if err != nil {
		return "", err
	}
	tree, err := replaceTreeFile(g, root, parts, content)
	if err != nil {
		return "", err
	}
	return g.CommitTreeAs(tree, base, message, author)
}

// replaceTreeFile rebuilds only the tree on the way to parts[0..], copying every
// other entry by id. An entry that is not a tree or blob is kept untouched, so a
// gitlink or another non-blob entry survives a one-file update.
func replaceTreeFile(g *Repo, treeSHA string, parts []string, content []byte) (string, error) {
	var entries []Entry
	if treeSHA != "" {
		listed, err := g.LsTree(treeSHA)
		if err != nil {
			return "", err
		}
		entries = listed
	}
	name := parts[0]
	if len(parts) == 1 {
		blob, err := g.HashObject(content)
		if err != nil {
			return "", err
		}
		for i := range entries {
			if entries[i].Name != name {
				continue
			}
			if entries[i].Type != "blob" {
				return "", fmt.Errorf("commit file: %q is not a blob in the tree", name)
			}
			entries[i].Type = "blob"
			entries[i].SHA = blob
			if entries[i].Mode == "" {
				entries[i].Mode = "100644"
			}
			return g.MkTree(entries)
		}
		entries = append(entries, Entry{Mode: "100644", Type: "blob", SHA: blob, Name: name})
		return g.MkTree(entries)
	}
	for i := range entries {
		if entries[i].Name != name {
			continue
		}
		if entries[i].Type != "tree" {
			return "", fmt.Errorf("commit file: %q is not a directory in the tree", name)
		}
		child, err := replaceTreeFile(g, entries[i].SHA, parts[1:], content)
		if err != nil {
			return "", err
		}
		entries[i].Type = "tree"
		entries[i].SHA = child
		if entries[i].Mode == "" {
			entries[i].Mode = "040000"
		}
		return g.MkTree(entries)
	}
	child, err := replaceTreeFile(g, "", parts[1:], content)
	if err != nil {
		return "", err
	}
	entries = append(entries, Entry{Mode: "040000", Type: "tree", SHA: child, Name: name})
	return g.MkTree(entries)
}

// CommitFilesBy applies mutate to the tree behind ref and moves the ref with a
// compare-and-swap. mutate returns the name to record as the commit's author along
// with its change, because a caller with no account name of its own — a library, or
// an edit made offline against a clone — has only the author the file already names,
// and that is the one thing a caller would otherwise read the branch twice to learn.
// Both the author and the bytes are worked out again on a retry, which is what makes
// losing a compare-and-swap harmless.
//
// Only the files that changed are hashed, and only the directories on the way to
// them are written again. A comment on a branch with ten thousand unrelated
// files therefore costs one blob and one tree per path segment, not one process
// per file in the repository.
//
// Writers of the same ref take turns: the whole read-modify-write runs under
// lockWrites, so a write that arrives while another is in flight waits instead of
// reading a tree it is about to lose. The compare-and-swap and its retry are kept
// for the writers that went around the lock — a push that moved the ref, a
// hand-run git command, a second host — which is why losing one is still safe and
// still finishes.
//
// mutate must be a decision about the tree it is handed, not a replay of one read
// earlier, and it must not call CommitFiles: one writer holds the lock at a time.
func CommitFilesBy(g *Repo, ref string, mutate func(map[string][]byte) (string, error), message string) (string, error) {
	unlock, err := g.lockWrites(ref)
	if err != nil {
		return "", err
	}
	defer unlock()

	const maxAttempts = 64
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if attempt > 1 {
			// The writer that beat us did not hold the lock, so waiting is the only
			// way to let it finish writing its objects. Jittered so the writers that
			// lost the same race do not line up again.
			if err := g.pause(backoff(attempt)); err != nil {
				return "", err
			}
		}
		old, err := g.RevParseRaw(ref)
		if err != nil {
			return "", err
		}
		files, entries, err := g.flatTree(old)
		if err != nil {
			return "", err
		}
		author, err := mutate(files)
		if err != nil {
			return "", err
		}
		tree, err := writeChangedTree(g, entries, files)
		if err != nil {
			return "", err
		}
		commit, err := g.CommitTreeAs(tree, old, message, author)
		if err != nil {
			return "", err
		}
		ok, err := g.UpdateRefCAS(ref, commit, old)
		if err != nil {
			return "", err
		}
		if ok {
			return commit, nil
		}
	}
	return "", fmt.Errorf("%s: gave up after %d attempts because another writer kept moving the branch; try again",
		ref, maxAttempts)
}

// backoff is how long to wait after losing attempt n: it doubles from a
// millisecond to a quarter of a second and is jittered by up to half its length,
// so writers that were refused together do not all come back together.
func backoff(attempt int) time.Duration {
	d := time.Millisecond << uint(min(attempt-2, 8))
	half := d / 2
	return half + time.Duration(rand.Int64N(int64(half)+1))
}

// pause waits between attempts without ignoring a cancelled request: a page that
// has gone away should not keep a writer waiting for a ref.
func (r *Repo) pause(d time.Duration) error {
	if r.ctx == nil {
		time.Sleep(d)
		return nil
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-r.ctx.Done():
		return r.ctx.Err()
	}
}

// writeChangedTree builds the tree for files, reusing the blob and subtree ids
// in old for everything that still says the same thing.
func writeChangedTree(g *Repo, old map[string]Entry, files map[string][]byte) (string, error) {
	sha256IDs := usesSHA256(old)
	changed := changedPaths(old, files, sha256IDs)
	return writeTree(g, buildTree(files), "", old, changed, changedDirectories(changed))
}

// changedPaths reports the files a write adds, removes, or changes. Content is
// hashed in memory rather than by a git process per file: the cost is the bytes
// on the branch, while the number of files no longer decides it.
func changedPaths(old map[string]Entry, files map[string][]byte, sha256IDs bool) map[string]bool {
	changed := make(map[string]bool)
	for path, content := range files {
		e, ok := old[path]
		if !ok || e.Type != "blob" || e.SHA != blobID(content, sha256IDs) {
			changed[path] = true
		}
	}
	for path, e := range old {
		if e.Type != "blob" {
			continue
		}
		if _, ok := files[path]; !ok {
			changed[path] = true
		}
	}
	return changed
}

// blobID is the id git would give content as a blob, without writing it. It only
// decides whether a path needs a new blob; every changed blob is still written by
// git. Vole creates SHA-1 repositories, but a tree whose ids are 64 characters
// says the repository is SHA-256 and is answered in kind.
func blobID(content []byte, sha256IDs bool) string {
	var h hash.Hash
	if sha256IDs {
		h = sha256.New()
	} else {
		h = sha1.New()
	}
	fmt.Fprintf(h, "blob %d\x00", len(content))
	h.Write(content)
	return hex.EncodeToString(h.Sum(nil))
}

// usesSHA256 reads the object format from an existing tree id. An empty tree has
// nothing to say, and a repository created by Vole is SHA-1.
func usesSHA256(entries map[string]Entry) bool {
	for _, e := range entries {
		return len(e.SHA) == sha256.Size*2
	}
	return false
}

// treeNode is a directory while a flat path map is being turned back into trees.
type treeNode struct {
	files map[string][]byte
	dirs  map[string]*treeNode
}

func buildTree(files map[string][]byte) *treeNode {
	root := &treeNode{files: map[string][]byte{}, dirs: map[string]*treeNode{}}
	for path, content := range files {
		parts := strings.Split(path, "/")
		node := root
		for _, part := range parts[:len(parts)-1] {
			next := node.dirs[part]
			if next == nil {
				next = &treeNode{files: map[string][]byte{}, dirs: map[string]*treeNode{}}
				node.dirs[part] = next
			}
			node = next
		}
		node.files[parts[len(parts)-1]] = content
	}
	return root
}

// changedDirectories names every directory above a changed file, so the writer
// knows which subtrees have to be rebuilt.
func changedDirectories(changed map[string]bool) map[string]bool {
	dirs := map[string]bool{}
	for path := range changed {
		for {
			i := strings.LastIndexByte(path, '/')
			if i < 0 {
				break
			}
			path = path[:i]
			dirs[path] = true
		}
	}
	return dirs
}

func writeTree(g *Repo, node *treeNode, prefix string, old map[string]Entry, changed, dirs map[string]bool) (string, error) {
	entries := make([]Entry, 0, len(node.files)+len(node.dirs))
	for name, content := range node.files {
		path := joinPath(prefix, name)
		mode := "100644"
		previous, had := old[path]
		if had && previous.Type == "blob" {
			mode = previous.Mode
		}
		if !changed[path] && had && previous.Type == "blob" {
			entries = append(entries, Entry{Mode: mode, Type: "blob", SHA: previous.SHA, Name: name})
			continue
		}
		blob, err := g.HashObject(content)
		if err != nil {
			return "", err
		}
		entries = append(entries, Entry{Mode: mode, Type: "blob", SHA: blob, Name: name})
	}
	for name, child := range node.dirs {
		path := joinPath(prefix, name)
		if !dirs[path] {
			if previous, ok := old[path]; ok && previous.Type == "tree" {
				entries = append(entries, Entry{Mode: previous.Mode, Type: "tree", SHA: previous.SHA, Name: name})
				continue
			}
		}
		sha, err := writeTree(g, child, path, old, changed, dirs)
		if err != nil {
			return "", err
		}
		mode := "040000"
		if previous, ok := old[path]; ok && previous.Type == "tree" {
			mode = previous.Mode
		}
		entries = append(entries, Entry{Mode: mode, Type: "tree", SHA: sha, Name: name})
	}
	return g.MkTree(entries)
}

func joinPath(prefix, name string) string {
	if prefix == "" {
		return name
	}
	return prefix + "/" + name
}
