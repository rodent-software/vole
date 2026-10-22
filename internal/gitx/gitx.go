// Package gitx wraps the git binary. Vole shells out rather than reimplementing
// git: hooks, pack handling, and compare-and-swap ref updates all come from the
// real thing.
package gitx

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
)

const ZeroSHA = "0000000000000000000000000000000000000000"

// Entry is one record from `git ls-tree` or one line of `git mktree` input.
type Entry struct {
	Mode string
	Type string
	SHA  string
	Name string
}

type Repo struct {
	Dir string
	// ExtraEnv is appended to every git invocation. It exists for the one case
	// where a repository-scoped variable must survive the scrub below: a hook
	// inspecting the very repository being pushed, whose new objects are only
	// visible through GIT_QUARANTINE_PATH.
	ExtraEnv []string
}

func Open(dir string) *Repo { return &Repo{Dir: dir} }

func (r *Repo) run(stdin []byte, args ...string) ([]byte, string, error) {
	return r.runEnv(nil, stdin, args...)
}

// runEnv is run with extra environment entries appended, so a single call can
// carry an author without mutating process state. os/exec keeps the last value
// for a duplicated key, which is what makes the override reliable.
func (r *Repo) runEnv(extra []string, stdin []byte, args ...string) ([]byte, string, error) {
	cmd := exec.Command("git", args...)
	cmd.Env = append(scrubbedEnv(),
		"GIT_DIR="+r.Dir,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=vole", "GIT_AUTHOR_EMAIL=vole@localhost",
		"GIT_COMMITTER_NAME=vole", "GIT_COMMITTER_EMAIL=vole@localhost",
	)
	cmd.Env = append(cmd.Env, r.ExtraEnv...)
	cmd.Env = append(cmd.Env, extra...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	err := cmd.Run()
	return out.Bytes(), strings.TrimSpace(errb.String()), err
}

// Run exposes raw git invocation for callers that need it.
func (r *Repo) Run(stdin []byte, args ...string) ([]byte, error) {
	out, errs, err := r.run(stdin, args...)
	if err != nil {
		return out, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, errs)
	}
	return out, nil
}

// InitBare creates a bare repo at dir with the given default branch.
func InitBare(dir, branch string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	cmd := exec.Command("git", "init", "--bare", "-q", "--initial-branch="+branch, dir)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git init: %w: %s", err, strings.TrimSpace(errb.String()))
	}
	return nil
}

// RevParse resolves a revision to a commit SHA, returning "" when it does not
// exist (an unborn branch is not an error).
func (r *Repo) RevParse(rev string) (string, error) {
	out, _, err := r.run(nil, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	if err != nil {
		return "", nil
	}
	return strings.TrimSpace(string(out)), nil
}

// RevParseRaw resolves a rev without peeling to a commit, returning "" when it
// does not exist. Use this to detect a ref that points at the wrong object type.
func (r *Repo) RevParseRaw(rev string) (string, error) {
	out, errs, err := r.run(nil, "rev-parse", "--verify", "--quiet", rev)
	if err != nil {
		return "", nil
	}
	sha := strings.TrimSpace(string(out))
	if sha == "" {
		return "", fmt.Errorf("rev-parse %q: empty result: %s", rev, errs)
	}
	return sha, nil
}

// ResolveAny resolves a rev to an object of any type (tree, blob, commit).
func (r *Repo) ResolveAny(rev string) (string, string, error) {
	out, errs, err := r.run(nil, "cat-file", "-t", rev)
	if err != nil {
		return "", "", fmt.Errorf("resolve %q: %w: %s", rev, err, errs)
	}
	sha, err := r.RevParseAny(rev)
	if err != nil {
		return "", "", err
	}
	return sha, strings.TrimSpace(string(out)), nil
}

func (r *Repo) RevParseAny(rev string) (string, error) {
	out, errs, err := r.run(nil, "rev-parse", "--verify", "--quiet", rev)
	if err != nil {
		return "", fmt.Errorf("rev-parse %q: %w: %s", rev, err, errs)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *Repo) Exists() bool {
	st, err := os.Stat(r.Dir)
	return err == nil && st.IsDir()
}

// LsTree lists the entries at treeish (a commit, a tree, or commit:path).
func (r *Repo) LsTree(treeish string) ([]Entry, error) {
	out, errs, err := r.run(nil, "ls-tree", "-z", treeish)
	if err != nil {
		return nil, fmt.Errorf("ls-tree %q: %w: %s", treeish, err, errs)
	}
	var es []Entry
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			return nil, fmt.Errorf("bad ls-tree record %q", rec)
		}
		f := strings.Fields(string(rec[:tab]))
		if len(f) != 3 {
			return nil, fmt.Errorf("bad ls-tree fields %q", rec)
		}
		es = append(es, Entry{Mode: f[0], Type: f[1], SHA: f[2], Name: string(rec[tab+1:])})
	}
	return es, nil
}

// LsTreeR lists every blob under treeish recursively, with full paths.
func (r *Repo) LsTreeR(treeish string) ([]Entry, error) {
	out, errs, err := r.run(nil, "ls-tree", "-r", "-z", treeish)
	if err != nil {
		return nil, fmt.Errorf("ls-tree -r %q: %w: %s", treeish, err, errs)
	}
	var es []Entry
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		tab := bytes.IndexByte(rec, '\t')
		if tab < 0 {
			return nil, fmt.Errorf("bad ls-tree record %q", rec)
		}
		f := strings.Fields(string(rec[:tab]))
		if len(f) != 3 {
			return nil, fmt.Errorf("bad ls-tree fields %q", rec)
		}
		es = append(es, Entry{Mode: f[0], Type: f[1], SHA: f[2], Name: string(rec[tab+1:])})
	}
	return es, nil
}

// BlobBySHA returns a blob's contents by object id.
func (r *Repo) BlobBySHA(sha string) ([]byte, error) {
	out, errs, err := r.run(nil, "cat-file", "blob", sha)
	if err != nil {
		return nil, fmt.Errorf("cat-file blob %s: %w: %s", sha, err, errs)
	}
	return out, nil
}

// SetConfig writes a repo-local git config value.
func (r *Repo) SetConfig(key, value string) error {
	_, err := r.Run(nil, "config", key, value)
	return err
}

func (r *Repo) MkTree(es []Entry) (string, error) {
	sorted := make([]Entry, len(es))
	copy(sorted, es)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Name < sorted[j].Name })
	var buf bytes.Buffer
	for _, e := range sorted {
		fmt.Fprintf(&buf, "%s %s %s\t%s\x00", e.Mode, e.Type, e.SHA, e.Name)
	}
	out, errs, err := r.run(buf.Bytes(), "mktree", "-z")
	if err != nil {
		return "", fmt.Errorf("mktree: %w: %s", err, errs)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *Repo) HashObject(payload []byte) (string, error) {
	out, errs, err := r.run(payload, "hash-object", "-w", "--stdin")
	if err != nil {
		return "", fmt.Errorf("hash-object: %w: %s", err, errs)
	}
	return strings.TrimSpace(string(out)), nil
}

// CommitTreeAs commits with a specific author, which is the audit record for a
// metadata change.
func (r *Repo) CommitTreeAs(tree, parent, msg, author string) (string, error) {
	args := []string{"commit-tree", tree}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	env := []string{}
	if strings.TrimSpace(author) != "" {
		name := strings.TrimSpace(author)
		env = append(env,
			"GIT_AUTHOR_NAME="+name, "GIT_AUTHOR_EMAIL="+name+"@vole",
			"GIT_COMMITTER_NAME="+name, "GIT_COMMITTER_EMAIL="+name+"@vole")
	}
	out, errs, err := r.runEnv(env, []byte(msg), args...)
	if err != nil {
		return "", fmt.Errorf("commit-tree: %w: %s", err, errs)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *Repo) CommitTree(tree, parent, msg string) (string, error) {
	args := []string{"commit-tree", tree}
	if parent != "" {
		args = append(args, "-p", parent)
	}
	out, errs, err := r.run([]byte(msg), args...)
	if err != nil {
		return "", fmt.Errorf("commit-tree: %w: %s", err, errs)
	}
	return strings.TrimSpace(string(out)), nil
}

// UpdateRefCAS moves ref from old to new. Returns false when another writer won
// the race, which the caller retries. An empty old means "must not exist".
func (r *Repo) UpdateRefCAS(ref, new, old string) (bool, error) {
	if old == "" {
		old = ZeroSHA
	}
	_, errs, err := r.run(nil, "update-ref", ref, new, old)
	if err == nil {
		return true, nil
	}
	if strings.Contains(errs, "cannot lock ref") ||
		strings.Contains(errs, "is at") ||
		strings.Contains(errs, "unable to resolve") ||
		strings.Contains(errs, "reference already exists") {
		return false, nil
	}
	return false, fmt.Errorf("update-ref %s: %w: %s", ref, err, errs)
}

func (r *Repo) UpdateRef(ref, new string) error {
	_, err := r.Run(nil, "update-ref", ref, new)
	return err
}

func (r *Repo) DeleteRef(ref string) error {
	_, err := r.Run(nil, "update-ref", "-d", ref)
	return err
}

func (r *Repo) ListRefs(prefix string) (map[string]string, error) {
	out, err := r.Run(nil, "for-each-ref", "--format=%(refname)%1f%(objectname)", prefix)
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		f := strings.SplitN(line, "\x1f", 2)
		if len(f) == 2 {
			m[f[0]] = f[1]
		}
	}
	return m, nil
}

// BlobAt returns the contents of a blob at commit:path.
func (r *Repo) BlobAt(commit, path string) ([]byte, error) {
	out, errs, err := r.run(nil, "cat-file", "blob", commit+":"+path)
	if err != nil {
		return nil, fmt.Errorf("cat-file %s:%s: %w: %s", commit, path, err, errs)
	}
	return out, nil
}

func (r *Repo) ObjectType(rev string) (string, error) {
	out, _, err := r.run(nil, "cat-file", "-t", rev)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Symref returns the branch HEAD points at, if any.
func (r *Repo) Symref() string {
	out, _, err := r.run(nil, "symbolic-ref", "--short", "HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

type Commit struct {
	SHA     string
	Author  string
	Email   string
	When    int64
	Subject string
}

// repositoryEnv lists the variables git sets to point at a specific repository.
// They are inherited by hooks: pre-receive runs with GIT_QUARANTINE_PATH and
// friends set for the repository being pushed, so a hook that shells out to git
// for a *different* repository (the roster, for instance) would silently read the
// pushed one instead. Every command we run names its repository explicitly, so
// these are always dropped.
var repositoryEnv = map[string]bool{
	"GIT_DIR":                          true,
	"GIT_WORK_TREE":                    true,
	"GIT_COMMON_DIR":                   true,
	"GIT_INDEX_FILE":                   true,
	"GIT_OBJECT_DIRECTORY":             true,
	"GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_QUARANTINE_PATH":              true,
	"GIT_NAMESPACE":                    true,
	"GIT_PREFIX":                       true,
}

func scrubbedEnv() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name := kv
		if i := strings.IndexByte(kv, '='); i >= 0 {
			name = kv[:i]
		}
		if repositoryEnv[name] {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// Log returns up to n commits from rev.
func (r *Repo) Log(rev string, n int) ([]Commit, error) {
	out, errs, err := r.run(nil, "log", "--format=%H%x1f%an%x1f%ae%x1f%at%x1f%s",
		"-n", strconv.Itoa(n), rev, "--")
	if err != nil {
		return nil, fmt.Errorf("log %q: %w: %s", rev, err, errs)
	}
	return parseCommits(out), nil
}

// RevParseFull resolves a revision to a full commit id. It refuses ambiguous
// short ids rather than picking one.
func (r *Repo) RevParseFull(rev string) (string, error) {
	out, errs, err := r.run(nil, "rev-parse", "--verify", "--quiet", "--end-of-options", rev+"^{commit}")
	if err != nil {
		return "", fmt.Errorf("rev-parse %s: %w: %s", rev, err, errs)
	}
	sha := strings.TrimSpace(string(out))
	if len(sha) != 40 {
		return "", fmt.Errorf("%q is not a commit", rev)
	}
	return sha, nil
}

// CurrentBranch returns the checked-out branch name, or "" when detached.
func (r *Repo) CurrentBranch() (string, error) {
	out, _, err := r.run(nil, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		return "", nil // detached or unborn: nothing is checked out by name
	}
	return strings.TrimSpace(string(out)), nil
}

// DiffNameStatus lists the paths a branch changes relative to from, using the
// merge base so unrelated history on from does not show up as changes.
func (r *Repo) DiffNameStatus(from, to string) ([]string, error) {
	out, errs, err := r.run(nil, "diff", "--name-status", from+"..."+to)
	if err != nil {
		return nil, fmt.Errorf("diff %s...%s: %w: %s", from, to, err, errs)
	}
	var lines []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, strings.Replace(line, "\t", "  ", -1))
		}
	}
	return lines, nil
}

// DiffStatus returns the change status of each path between two commits, as the
// single letter git uses: A added, M modified, D deleted, T type changed, R
// renamed, C copied. Callers that guard a path must treat every status except D
// as a write, or a check that only looks at additions can be walked past by
// editing a file that already exists.
func (r *Repo) DiffStatus(old, new string) (map[string]string, error) {
	out, errs, err := r.run(nil, "diff-tree", "-r", "--no-commit-id", "--name-status", old, new)
	if err != nil {
		return nil, fmt.Errorf("diff-tree %s..%s: %w: %s", old, new, err, errs)
	}
	status := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		// Rename and copy entries carry two paths; the destination is the one that
		// matters for a write check.
		status[strings.TrimSpace(parts[1])] = strings.TrimSpace(parts[0])[:1]
	}
	return status, nil
}

// CommitParents returns a commit's parents, in order.
func (r *Repo) CommitParents(sha string) ([]string, error) {
	out, errs, err := r.run(nil, "rev-list", "--parents", "-n", "1", sha)
	if err != nil {
		return nil, fmt.Errorf("rev-list --parents %s: %w: %s", sha, err, errs)
	}
	f := strings.Fields(strings.TrimSpace(string(out)))
	if len(f) == 0 {
		return nil, fmt.Errorf("no such commit %s", sha)
	}
	return f[1:], nil
}

// IsAncestor reports whether ancestor is reachable from descendant. Used to tell
// a fast-forward push from a rewrite.
func (r *Repo) IsAncestor(ancestor, descendant string) (bool, error) {
	if ancestor == "" || ancestor == ZeroSHA {
		return true, nil // a new branch cannot rewrite anything
	}
	_, _, err := r.run(nil, "merge-base", "--is-ancestor", ancestor, descendant)
	if err == nil {
		return true, nil
	}
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 {
		return false, nil
	}
	return false, fmt.Errorf("merge-base --is-ancestor %s %s: %w", ancestor, descendant, err)
}

// CountMerges counts merge commits in old..new, or in all of new when old is the
// zero SHA.
func (r *Repo) CountMerges(old, new string) (int, error) {
	args := []string{"rev-list", "--count", "--merges", new}
	if old != "" && old != ZeroSHA {
		args = []string{"rev-list", "--count", "--merges", old + ".." + new}
	}
	out, errs, err := r.run(nil, args...)
	if err != nil {
		if strings.Contains(errs, "bad revision") || strings.Contains(errs, "unknown revision") {
			return 0, nil // history we cannot read is not a merge we can prove
		}
		return 0, fmt.Errorf("rev-list --merges: %w: %s", err, errs)
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, nil
	}
	return n, nil
}

// LogGrep returns commits whose message mentions pattern. Used for issue
// backlinks, so the search happens in git rather than in a second index.
func (r *Repo) LogGrep(rev, pattern string, n int) ([]Commit, error) {
	out, errs, err := r.run(nil, "log",
		"--grep="+pattern, "--fixed-strings", "--format=%H%x1f%an%x1f%ae%x1f%at%x1f%s",
		"-n", strconv.Itoa(n), rev, "--")
	if err != nil {
		return nil, fmt.Errorf("log --grep %q: %w: %s", pattern, err, errs)
	}
	return parseCommits(out), nil
}

func parseCommits(out []byte) []Commit {
	var cs []Commit
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		f := strings.SplitN(line, "\x1f", 5)
		if len(f) != 5 {
			continue
		}
		ts, _ := strconv.ParseInt(f[3], 10, 64)
		cs = append(cs, Commit{SHA: f[0], Author: f[1], Email: f[2], When: ts, Subject: f[4]})
	}
	return cs
}

func (r *Repo) CountCommits(rev string) (int, error) {
	out, _, err := r.run(nil, "rev-list", "--count", rev)
	if err != nil {
		return 0, nil // unborrn branch
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n, nil
}

// NewBlobSizes returns the size of every blob reachable from new but not from
// old. Used by the pre-receive hook to enforce object size limits without
// walking the entire history.
func (r *Repo) NewBlobSizes(old, new string) (map[string]int64, error) {
	args := []string{"rev-list", "--objects", new}
	// A brand-new ref reports the zero SHA as its old value; passing that to
	// --not would make git error out and silently skip the size check.
	if old != "" && old != ZeroSHA {
		args = append(args, "--not", old)
	}
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("rev-list: %w: %s", err, errs)
	}
	var shas []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		sha := line
		if i := strings.IndexByte(line, ' '); i > 0 {
			sha = line[:i]
		}
		shas = append(shas, sha)
	}
	if len(shas) == 0 {
		return map[string]int64{}, nil
	}
	var in bytes.Buffer
	for _, s := range shas {
		in.WriteString(s + "\n")
	}
	bo, errs2, err := r.run(in.Bytes(), "cat-file", "--batch-check=%(objectname) %(objecttype) %(objectsize)")
	if err != nil {
		return nil, fmt.Errorf("cat-file --batch-check: %w: %s", err, errs2)
	}
	sizes := map[string]int64{}
	for _, line := range strings.Split(strings.TrimSpace(string(bo)), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || f[1] != "blob" {
			continue
		}
		n, err := strconv.ParseInt(f[2], 10, 64)
		if err != nil {
			continue
		}
		sizes[f[0]] = n
	}
	return sizes, nil
}
