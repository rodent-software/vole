package gitx

import (
	"fmt"
	"strings"
)

// FlatTree reads every blob under commit as a path -> content map. Callers mutate
// the map and hand it back to WriteFlatTree, which is the simplest way to express
// "update one file in a tree" without a worktree.
func (r *Repo) FlatTree(commit string) (map[string][]byte, error) {
	out := map[string][]byte{}
	if commit == "" {
		return out, nil
	}
	entries, err := r.LsTreeR(commit)
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		if e.Type != "blob" {
			continue // submodules and symlink targets are not ours to rewrite
		}
		data, err := r.BlobBySHA(e.SHA)
		if err != nil {
			return nil, err
		}
		out[e.Name] = data
	}
	return out, nil
}

// WriteFlatTree writes a nested tree from flat paths and returns its id.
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
// compare-and-swap, retrying when another writer wins. It is the single write
// path for metadata refs; a second implementation would eventually disagree
// about ordering or retries, and that shows up as lost data.
func CommitFiles(g *Repo, ref string, mutate func(map[string][]byte) error, message, author string) (string, error) {
	return commitFiles(g, ref, mutate, message, author, "")
}

// CommitFilesSigned is CommitFiles with every commit SSH-signed by signingKey, which
// is how a runner writes a result: the commit is the attestation, so it has to be
// signed by the party whose result it is.
func CommitFilesSigned(g *Repo, ref string, mutate func(map[string][]byte) error, message, author, signingKey string) (string, error) {
	return commitFiles(g, ref, mutate, message, author, signingKey)
}

func commitFiles(g *Repo, ref string, mutate func(map[string][]byte) error, message, author, signingKey string) (string, error) {
	const maxAttempts = 64
	var lastErr error
	for attempt := 0; attempt < maxAttempts; attempt++ {
		old, err := g.RevParseRaw(ref)
		if err != nil {
			return "", err
		}
		files, err := g.FlatTree(old)
		if err != nil {
			return "", err
		}
		if err := mutate(files); err != nil {
			return "", err
		}
		tree, err := WriteFlatTree(g, files)
		if err != nil {
			return "", err
		}
		var commit string
		if signingKey != "" {
			commit, err = g.CommitTreeAsSigned(tree, old, message, author, signingKey)
		} else {
			commit, err = g.CommitTreeAs(tree, old, message, author)
		}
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
		lastErr = fmt.Errorf("%s: lost %d ref race(s)", ref, attempt+1)
	}
	return "", lastErr
}
