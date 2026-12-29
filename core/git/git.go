// Package git wraps the git binary. Vole shells out rather than reimplementing
// git: hooks, pack handling, and compare-and-swap ref updates all come from the
// real thing.
package git

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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
	// ctx, when set, bounds every git invocation this handle starts. A web page
	// that shells out to git needs one: a repository can be slow, and the process
	// is the thing that has to stop.
	ctx context.Context
}

func Open(dir string) *Repo { return &Repo{Dir: dir} }

// WithContext returns a handle whose git invocations are killed when ctx ends. It
// is a copy, so a caller cannot change the deadline of a handle somebody else
// holds.
func (r *Repo) WithContext(ctx context.Context) *Repo {
	cp := *r
	cp.ctx = ctx
	return &cp
}

func (r *Repo) run(stdin []byte, args ...string) ([]byte, string, error) {
	return r.runEnv(nil, stdin, args...)
}

// runEnv is run with extra environment entries appended, so a single call can
// carry an author without mutating process state. os/exec keeps the last value
// for a duplicated key, which is what makes the override reliable.
func (r *Repo) runEnv(extra []string, stdin []byte, args ...string) ([]byte, string, error) {
	cmd := r.command(args...)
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

// command builds a git invocation with the environment every call shares.
func (r *Repo) command(args ...string) *exec.Cmd {
	var cmd *exec.Cmd
	if r.ctx != nil {
		cmd = exec.CommandContext(r.ctx, "git", args...)
	} else {
		cmd = exec.Command("git", args...)
	}
	cmd.Env = append(scrubbedEnv(),
		"GIT_DIR="+r.Dir,
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=vole", "GIT_AUTHOR_EMAIL=vole@localhost",
		"GIT_COMMITTER_NAME=vole", "GIT_COMMITTER_EMAIL=vole@localhost",
	)
	cmd.Env = append(cmd.Env, r.ExtraEnv...)
	return cmd
}

// runHead returns at most n bytes of a git command's stdout. `cat-file blob`
// writes the whole object, and the caller only wants to sniff the first bytes of
// a file that is about to be accepted, so the process is stopped once the
// sample is read rather than after a needless 100 MiB copy.
func (r *Repo) runHead(n int, args ...string) ([]byte, string, error) {
	cmd := r.command(args...)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, "", err
	}
	if err := cmd.Start(); err != nil {
		return nil, "", err
	}
	buf := make([]byte, n)
	got, rerr := io.ReadFull(stdout, buf)
	if rerr != nil && !errors.Is(rerr, io.ErrUnexpectedEOF) && !errors.Is(rerr, io.EOF) {
		cmd.Process.Kill()
		cmd.Wait()
		return nil, strings.TrimSpace(errb.String()), rerr
	}
	// Short blob: the process has already finished. Otherwise stop it; git's
	// exit status for a closed pipe is not a failure of this call.
	if got == n {
		cmd.Process.Kill()
	}
	cmd.Wait()
	return buf[:got], strings.TrimSpace(errb.String()), nil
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
		return "", nil //nolint:nilerr // a missing revision is an empty answer
	}
	return strings.TrimSpace(string(out)), nil
}

// RefCommit resolves a branch ref to its commit. A loose ref is read directly,
// which is how git stores every branch it updates, and anything else — a packed
// ref, a symbolic ref, a ref that is not there — falls back to rev-parse. The
// fast path exists because the index checks the metadata ref on every page and
// every search refresh; a file read is far cheaper than a process.
//
// It is for branch refs. A tag ref can point at a tag object, which RevParse
// peels and this does not.
func (r *Repo) RefCommit(ref string) (string, error) {
	name := strings.TrimPrefix(ref, "refs/heads/")
	if name != ref && looseRefName(name) {
		if data, err := os.ReadFile(filepath.Join(r.Dir, "refs", "heads", name)); err == nil {
			if sha := strings.TrimSpace(string(data)); isObjectID(sha) {
				return sha, nil
			}
		}
	}
	return r.RevParse(ref)
}

// looseRefName rejects a name that cannot be a branch path segment, so the fast
// path never reads outside the ref store.
func looseRefName(name string) bool {
	if name == "" || strings.HasPrefix(name, "/") || strings.HasSuffix(name, "/") ||
		strings.Contains(name, "..") || strings.ContainsAny(name, "\\\x00\n") {
		return false
	}
	return true
}

// isObjectID reports the form of a git object id: 40 hex digits for SHA-1, 64
// for SHA-256. A ref file holding anything else (a symbolic ref, a comment) is
// not answered by the fast path.
func isObjectID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

// RevParseRaw resolves a rev without peeling to a commit, returning "" when it
// does not exist. Use this to detect a ref that points at the wrong object type.
func (r *Repo) RevParseRaw(rev string) (string, error) {
	out, errs, err := r.run(nil, "rev-parse", "--verify", "--quiet", rev)
	if err != nil {
		return "", nil //nolint:nilerr // a missing revision is an empty answer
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

// TreeOf resolves a revision to the tree it names. It is how a merge commit is
// compared with the tree a clean merge of its parents would produce, without
// reading either tree into memory.
func (r *Repo) TreeOf(rev string) (string, error) {
	out, errs, err := r.run(nil, "rev-parse", "--verify", "--quiet", rev+"^{tree}")
	if err != nil {
		return "", fmt.Errorf("rev-parse %q^{tree}: %w: %s", rev, err, errs)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *Repo) Exists() bool {
	st, err := os.Stat(r.Dir)
	return err == nil && st.IsDir()
}

// LsTree lists the entries at treeish (a commit, a tree, or commit:path).
func (r *Repo) LsTree(treeish string) ([]Entry, error) {
	return r.lsTree(false, false, treeish)
}

// LsTreeR lists every blob under treeish recursively, with full paths.
func (r *Repo) LsTreeR(treeish string) ([]Entry, error) {
	return r.lsTree(true, false, treeish)
}

// LsTreeRT lists every entry under treeish recursively, including the trees
// themselves, with full paths. A writer uses it to find the subtree ids it can
// reuse; a reader that only wants files uses LsTreeR.
func (r *Repo) LsTreeRT(treeish string) ([]Entry, error) {
	return r.lsTree(true, true, treeish)
}

func (r *Repo) lsTree(recursive, withTrees bool, treeish string) ([]Entry, error) {
	args := []string{"ls-tree"}
	if recursive {
		args = append(args, "-r")
	}
	if withTrees {
		args = append(args, "-t")
	}
	args = append(args, "-z", treeish)
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("ls-tree %q: %w: %s", treeish, err, errs)
	}
	var es []Entry
	for _, rec := range bytes.Split(out, []byte{0}) {
		if len(rec) == 0 {
			continue
		}
		entry, err := parseLsTreeRecord(rec)
		if err != nil {
			return nil, err
		}
		es = append(es, entry)
	}
	return es, nil
}

func parseLsTreeRecord(rec []byte) (Entry, error) {
	tab := bytes.IndexByte(rec, '\t')
	if tab < 0 {
		return Entry{}, fmt.Errorf("bad ls-tree record %q", rec)
	}
	f := strings.Fields(string(rec[:tab]))
	if len(f) != 3 {
		return Entry{}, fmt.Errorf("bad ls-tree fields %q", rec)
	}
	return Entry{Mode: f[0], Type: f[1], SHA: f[2], Name: string(rec[tab+1:])}, nil
}

// LsTreeRStream streams every blob under treeish recursively, with full paths,
// calling fn for each record. It does not buffer the whole listing, so a caller
// with a cap or that only needs an early prefix can stop after fn returns an
// error. That error is returned unchanged and the git process is terminated.
func (r *Repo) LsTreeRStream(treeish string, fn func(Entry) error) error {
	cmd := r.command("ls-tree", "-r", "-z", treeish)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("ls-tree %q: %w", treeish, err)
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("ls-tree %q: %w", treeish, err)
	}
	stop := func(err error) error {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return err
	}
	reader := bufio.NewReader(stdout)
	for {
		rec, rerr := reader.ReadBytes(0)
		if len(rec) > 0 {
			if rec[len(rec)-1] == 0 {
				rec = rec[:len(rec)-1]
			}
			if len(rec) > 0 {
				entry, err := parseLsTreeRecord(rec)
				if err != nil {
					return stop(err)
				}
				if err := fn(entry); err != nil {
					return stop(err)
				}
			}
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			return stop(fmt.Errorf("ls-tree %q: %w: %s", treeish, rerr, strings.TrimSpace(errb.String())))
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("ls-tree %q: %w: %s", treeish, err, strings.TrimSpace(errb.String()))
	}
	return nil
}

// BlobBySHA returns a blob's contents by object id.
func (r *Repo) BlobBySHA(sha string) ([]byte, error) {
	out, errs, err := r.run(nil, "cat-file", "blob", sha)
	if err != nil {
		return nil, fmt.Errorf("cat-file blob %s: %w: %s", sha, err, errs)
	}
	return out, nil
}

// BlobsBySHA returns the contents of every named blob in one git call. A caller
// that is about to read a whole tree uses it so the cost is one process, not one
// per file. The result is keyed by the object id git reports, which is the id
// that was asked for.
func (r *Repo) BlobsBySHA(shas []string) (map[string][]byte, error) {
	if len(shas) == 0 {
		return map[string][]byte{}, nil
	}
	var in bytes.Buffer
	for _, sha := range shas {
		if strings.ContainsAny(sha, "\n\r\x00\t ") {
			return nil, fmt.Errorf("cat-file: malformed object id %q", sha)
		}
		in.WriteString(sha + "\n")
	}
	out, errs, err := r.run(in.Bytes(), "cat-file", "--batch")
	if err != nil {
		return nil, fmt.Errorf("cat-file --batch: %w: %s", err, errs)
	}
	blobs := make(map[string][]byte, len(shas))
	// The contents are sliced out of out rather than copied, so the map shares
	// one buffer with the read: a large tree costs one copy, not two.
	rest := out
	for len(rest) > 0 {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			return nil, fmt.Errorf("cat-file: unterminated object header")
		}
		header := string(rest[:i])
		rest = rest[i+1:]
		fields := strings.Fields(header)
		if len(fields) == 2 && fields[1] == "missing" {
			return nil, fmt.Errorf("cat-file: %s is missing", fields[0])
		}
		if len(fields) != 3 {
			return nil, fmt.Errorf("cat-file: bad object header %q", header)
		}
		size, err := strconv.ParseInt(fields[2], 10, 64)
		if err != nil || size < 0 || int64(len(rest)) < size+1 {
			return nil, fmt.Errorf("cat-file: bad object size %q", fields[2])
		}
		data := rest[:size]
		// Every object is followed by one newline. It is framing, not content: a
		// blob that does not end in a newline still gets one here.
		if rest[size] != '\n' {
			return nil, fmt.Errorf("cat-file: object %s is not newline-terminated", fields[0])
		}
		blobs[fields[0]] = data
		rest = rest[size+1:]
	}
	return blobs, nil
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
	return r.commitTree(tree, parent, msg, author)
}

func (r *Repo) commitTree(tree, parent, msg, author string) (string, error) {
	parents := []string{}
	if parent != "" {
		parents = append(parents, parent)
	}
	return r.commitTreeParents(tree, parents, msg, author)
}

// CommitMergeTree writes a merge commit over an already-built tree with the given
// parents, in order: the base tip first, then the approved head. The order matters
// to the gate, which accepts a merge whose parents are the old tip and the approved
// head in either order but nothing else.
func (r *Repo) CommitMergeTree(tree string, parents []string, msg, author string) (string, error) {
	if len(parents) != 2 {
		return "", fmt.Errorf("commit-tree: a merge commit needs two parents, got %d", len(parents))
	}
	return r.commitTreeParents(tree, parents, msg, author)
}

func (r *Repo) commitTreeParents(tree string, parents []string, msg, author string) (string, error) {
	args := []string{"commit-tree", tree}
	for _, p := range parents {
		if p == "" {
			continue
		}
		args = append(args, "-p", p)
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
	return r.commitTree(tree, parent, msg, "")
}

// LastTouchedByPath reports, for every path under dir reachable from rev, the newest
// commit that touched it. That commit is the one whose signature covers the bytes at
// the tip, which is what makes it the right commit to verify.
//
// The first answer wins, not the last: `git log` walks newest first, and a path added,
// deleted and re-added inside one push has several commits that "added" it. Verifying
// the oldest of those would check a signature over bytes that are no longer there.
//
// One `git log` answers for a whole subtree, so a record's attestation costs one
// process for all of them rather than one per file.
func (r *Repo) LastTouchedByPath(rev, dir string) (map[string]string, error) {
	return r.touchedByPath(rev, dir, "%H")
}

// TouchTimes is LastTouchedByPath for the question a list asks: when was each
// path under dir last changed? Rev may be a commit range, so an incremental
// reader only walks the commits it has not seen.
//
// The metadata format deliberately has no `updated` field — the commit that
// changed a file already carries the time, and writing it back would add a
// changed line to every edit. This is how the index turns one `git log` into a
// per-file time, rather than one process per entity.
func (r *Repo) TouchTimes(rev, dir string) (map[string]int64, error) {
	touched, err := r.touchedByPath(rev, dir, "%at")
	if err != nil {
		return nil, err
	}
	if len(touched) == 0 {
		return nil, nil
	}
	times := make(map[string]int64, len(touched))
	for path, when := range touched {
		t, err := strconv.ParseInt(when, 10, 64)
		if err != nil {
			continue
		}
		times[path] = t
	}
	return times, nil
}

// touchedByPath attributes every path under dir reachable from rev to the newest
// commit that touched it, reading the commit field named by format.
func (r *Repo) touchedByPath(rev, dir, format string) (map[string]string, error) {
	if rev == "" || rev == ZeroSHA {
		return nil, nil
	}
	out, errs, err := r.run(nil, "log", "--format=%x00"+format, "--name-only", rev, "--", dir)
	if err != nil {
		return nil, fmt.Errorf("log %s: %w: %s", dir, err, errs)
	}
	touched := map[string]string{}
	// Each record starts with a NUL and the commit field, so paths that share a
	// commit are attributed without guessing where one commit's list ends.
	for _, chunk := range bytes.Split(out, []byte{0})[1:] {
		lines := strings.Split(strings.TrimSpace(string(chunk)), "\n")
		if len(lines) == 0 {
			continue
		}
		value := strings.TrimSpace(lines[0])
		if value == "" {
			continue
		}
		for _, line := range lines[1:] {
			path := strings.TrimSpace(line)
			if path == "" {
				continue
			}
			if _, seen := touched[path]; !seen {
				touched[path] = value
			}
		}
	}
	return touched, nil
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

// MaxRefsListed bounds what a listing returns. A page that lists refs walks every
// one of them, and a repository's ref count is something its contributors choose;
// the *quota* check uses RefCount, which must see all of them, but nothing a
// browser renders needs more than this.
const MaxRefsListed = 500

func (r *Repo) ListRefs(prefix string) (map[string]string, error) {
	out, err := r.Run(nil, "for-each-ref", "--count="+strconv.Itoa(MaxRefsListed),
		"--format=%(refname)%1f%(objectname)", prefix)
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

// RefEntry is one ref and the creation time git reports for it. A branch's time
// is the committer date of its tip, a tag's is its tagger or commit date, which
// is what makes one listing enough to sort both.
type RefEntry struct {
	Name string
	When int64
}

// Refs lists the refs under every given prefix in one call. The ref picker shows
// branches and tags together, and asking for them separately is a second process
// per page for no reason. Like ListRefs, the listing stops at MaxRefsListed; the
// cap is shared by the prefixes, which is the same page-render bound the callers
// applied one list at a time.
func (r *Repo) Refs(prefixes ...string) ([]RefEntry, error) {
	if len(prefixes) == 0 {
		return nil, nil
	}
	args := make([]string, 0, len(prefixes)+3)
	args = append(args, "for-each-ref", "--count="+strconv.Itoa(MaxRefsListed),
		"--format=%(refname)%1f%(creatordate:unix)")
	args = append(args, prefixes...)
	out, err := r.Run(nil, args...)
	if err != nil {
		return nil, err
	}
	var refs []RefEntry
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		name, when, ok := strings.Cut(line, "\x1f")
		if !ok || name == "" {
			continue
		}
		n, _ := strconv.ParseInt(when, 10, 64)
		refs = append(refs, RefEntry{Name: name, When: n})
	}
	return refs, nil
}

// BlobAt returns the contents of a blob at commit:path.
func (r *Repo) BlobAt(commit, path string) ([]byte, error) {
	out, errs, err := r.run(nil, "cat-file", "blob", commit+":"+path)
	if err != nil {
		return nil, fmt.Errorf("cat-file %s:%s: %w: %s", commit, path, err, errs)
	}
	return out, nil
}

// BlobSize returns the length of the object at rev without reading it. It is
// what lets a reader decide to stream a 100 MiB file or to render only its first
// page, instead of allocating the whole thing and measuring it afterwards.
func (r *Repo) BlobSize(rev string) (int64, error) {
	out, errs, err := r.run(nil, "cat-file", "-s", rev)
	if err != nil {
		return 0, fmt.Errorf("cat-file -s %s: %w: %s", rev, err, errs)
	}
	n, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0, fmt.Errorf("cat-file -s %s: bad size %q", rev, out)
	}
	return n, nil
}

// BlobSizes returns the size of every named blob in one git call. A loader that
// is about to read a whole tree of files uses it to refuse the oversized ones
// before any of them becomes a []byte.
func (r *Repo) BlobSizes(shas []string) (map[string]int64, error) {
	for _, sha := range shas {
		if strings.ContainsAny(sha, "\n\r\x00\t ") {
			return nil, fmt.Errorf("cat-file: malformed object id %q", sha)
		}
	}
	return r.blobSizes(shas)
}

// ErrObjectTooLarge reports that a caller asked for an object that exceeds the
// cap it named. It is a policy answer, not a broken repository.
var ErrObjectTooLarge = errors.New("git: object exceeds size limit")

// BlobStream is one object read from git as a stream, with its header already
// parsed. It exists so a download can be copied to the wire without the object
// first becoming a []byte: serving a 100 MiB blob costs one 64 KiB buffer no
// matter how many readers ask for it at once.
//
// A stream holds a git process open, so every one of them must be closed. Close
// on a partly read stream kills the process instead of draining the rest: the
// caller stopped caring about the bytes.
type BlobStream struct {
	SHA  string
	Type string
	Size int64

	br     *bufio.Reader
	cmd    *exec.Cmd
	in     io.WriteCloser
	left   int64
	done   bool
	closed bool
}

// OpenBlob resolves rev (a revision, a commit:path pair, or an object id) and
// returns its header with the reader positioned at the first payload byte.
func (r *Repo) OpenBlob(rev string) (*BlobStream, error) {
	if rev == "" || strings.ContainsAny(rev, "\n\r\x00") {
		return nil, fmt.Errorf("cat-file: malformed revision %q", rev)
	}
	cmd := r.command("cat-file", "--batch")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		in.Close()
		return nil, err
	}
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		in.Close()
		return nil, err
	}
	kill := func() {
		in.Close()
		cmd.Process.Kill()
		cmd.Wait()
	}
	if _, err := io.WriteString(in, rev+"\n"); err != nil {
		kill()
		return nil, fmt.Errorf("cat-file %s: %w", rev, err)
	}
	br := bufio.NewReaderSize(out, 64<<10)
	line, err := br.ReadString('\n')
	if err != nil {
		kill()
		return nil, fmt.Errorf("cat-file %s: %w", rev, err)
	}
	fields := strings.Fields(strings.TrimRight(line, "\n"))
	if len(fields) == 2 && fields[1] == "missing" {
		kill()
		return nil, fmt.Errorf("cat-file %s: object not found", rev)
	}
	if len(fields) != 3 {
		kill()
		return nil, fmt.Errorf("cat-file %s: unexpected header %q", rev, line)
	}
	size, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil || size < 0 {
		kill()
		return nil, fmt.Errorf("cat-file %s: bad size in %q", rev, line)
	}
	return &BlobStream{SHA: fields[0], Type: fields[1], Size: size, br: br, cmd: cmd, in: in, left: size}, nil
}

// OpenBlobAt is OpenBlob for commit:path.
func (r *Repo) OpenBlobAt(commit, path string) (*BlobStream, error) {
	return r.OpenBlob(commit + ":" + path)
}

// Read implements io.Reader over the object's payload. It stops at the object's
// own length; the trailing newline git writes after each object is eaten by the
// last read.
func (b *BlobStream) Read(p []byte) (int, error) {
	if b.closed || b.left <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.br.Read(p)
	b.left -= int64(n)
	if b.left == 0 {
		b.finish()
	}
	return n, err
}

// finish eats the object's trailing newline and reaps the process. A failure
// here is not the reader's business: the payload is already delivered.
func (b *BlobStream) finish() {
	if b.done {
		return
	}
	b.done = true
	_, _ = b.br.Discard(1)
	b.in.Close()
	b.cmd.Wait()
}

// Close releases the process. It is safe to call more than once and after a
// full read.
func (b *BlobStream) Close() error {
	if b.closed {
		return nil
	}
	b.closed = true
	if !b.done {
		b.done = true
		b.in.Close()
		if b.cmd.Process != nil {
			b.cmd.Process.Kill()
		}
		b.cmd.Wait()
	}
	return nil
}

// ReadPrefix returns at most max bytes of the stream and reports whether more
// bytes were left behind. The rest is not read: the process is stopped.
func (b *BlobStream) ReadPrefix(max int64) ([]byte, bool, error) {
	if max < 0 {
		max = 0
	}
	take := b.left
	if take > max {
		take = max
	}
	buf := make([]byte, take)
	if _, err := io.ReadFull(b, buf); err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, false, err
	}
	return buf, b.left > 0, nil
}

// BlobPrefixAt returns at most max bytes of the blob at commit:path and whether
// there were more. It is the read for anything that renders a file inline: a
// caller that wants a preview never needs more than the preview.
func (r *Repo) BlobPrefixAt(commit, path string, max int64) ([]byte, bool, error) {
	stream, err := r.OpenBlobAt(commit, path)
	if err != nil {
		return nil, false, err
	}
	defer stream.Close()
	return stream.ReadPrefix(max)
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

// SetHEAD points HEAD at an existing branch. It does not create the branch; the
// caller decides whether an unborn HEAD is acceptable.
func (r *Repo) SetHEAD(branch string) error {
	_, errs, err := r.run(nil, "symbolic-ref", "HEAD", "refs/heads/"+branch)
	if err != nil {
		return fmt.Errorf("set HEAD to %s: %w: %s", branch, err, errs)
	}
	return nil
}

// ValidTag reports whether name is a syntactically valid tag. The leading-dash
// check keeps a name from being read as an option by git.
func (r *Repo) ValidTag(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") || strings.Contains(name, "\x00") {
		return false
	}
	_, _, err := r.run(nil, "check-ref-format", "refs/tags/"+name)
	return err == nil
}

// WriteAnnotatedTag creates, or with force moves, an annotated tag. The tagger is
// the account that asked for it, not the server process, so the tag explains who
// made the release.
func (r *Repo) WriteAnnotatedTag(name, target, message, tagger string, force bool) error {
	if !r.ValidTag(name) {
		return fmt.Errorf("%q is not a valid tag name", name)
	}
	args := []string{"tag", "-a"}
	if force {
		args = append(args, "-f")
	}
	args = append(args, name, "-m", message, target)
	_, errs, err := r.runEnv([]string{
		"GIT_COMMITTER_NAME=" + tagger,
		"GIT_COMMITTER_EMAIL=" + tagger + "@vole.local",
	}, nil, args...)
	if err != nil {
		return fmt.Errorf("tag %s: %w: %s", name, err, errs)
	}
	return nil
}

// ValidBranch reports whether name is a syntactically valid branch. It checks
// the full ref rather than using --branch, which would expand @{-1} and similar
// history syntax instead of validating the bytes the caller wrote.
func (r *Repo) ValidBranch(name string) bool {
	if name == "" || strings.HasPrefix(name, "-") || strings.Contains(name, "\x00") {
		return false
	}
	_, _, err := r.run(nil, "check-ref-format", "refs/heads/"+name)
	return err == nil
}

// commitFormat is one line per commit: sha, author, email, epoch, subject.
// %x1f is a unit separator, which cannot appear in a subject the way a tab or a
// newline can.
const commitFormat = "%H%x1f%an%x1f%ae%x1f%at%x1f%s"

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
	args := []string{"log", "--format=" + commitFormat}
	if n > 0 {
		args = append(args, "-n", strconv.Itoa(n))
	}
	args = append(args, rev, "--")
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("log %q: %w: %s", rev, err, errs)
	}
	return parseCommits(out), nil
}

// LogRange returns the commits reachable from to but not from, oldest first. It is
// what a reconciler reads to apply every step of a branch advance it missed, rather
// than only the net difference between two tips.
func (r *Repo) LogRange(from, to string) ([]Commit, error) {
	args := []string{"log", "--reverse", "--format=" + commitFormat}
	if from == "" || from == ZeroSHA {
		args = append(args, to, "--")
	} else {
		args = append(args, from+".."+to, "--")
	}
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("log %s..%s: %w: %s", from, to, err, errs)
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
		return "", nil //nolint:nilerr // detached or unborn: nothing is checked out by name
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
			lines = append(lines, strings.ReplaceAll(line, "\t", "  "))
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
	return r.DiffStatusPaths(old, new)
}

// DiffStatusPaths is DiffStatus limited to the given pathspecs. An incremental
// refresh only cares about the subtrees it indexes, so a range that also carries
// unrelated changes does not scan them.
func (r *Repo) DiffStatusPaths(old, new string, pathspecs ...string) (map[string]string, error) {
	// -z is not an optimization: without it git C-quotes any path with a
	// non-ASCII byte, a tab, a newline or a quote, and the map would be keyed by
	// the quoted spelling. A lock on `Héros.uasset` would never match a push of
	// the file itself. NUL-delimited records also leave leading and trailing
	// spaces in a filename alone.
	//
	// Rename detection is off on purpose: a rename then reports the source as a
	// deletion and the destination as an addition, so a lock or protected path on
	// either side is seen. Detecting the rename would hide the source path, which
	// is exactly the path a lock is most likely to guard.
	args := []string{"diff-tree", "-r", "--no-commit-id", "--name-status", "-z", "--no-renames", old, new}
	if len(pathspecs) > 0 {
		args = append(args, "--")
		args = append(args, pathspecs...)
	}
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("diff-tree %s..%s: %w: %s", old, new, err, errs)
	}
	status := map[string]string{}
	records := strings.Split(string(out), "\x00")
	for i := 0; i+1 < len(records); i += 2 {
		code := records[i]
		if code == "" {
			break
		}
		status[records[i+1]] = code[:1]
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
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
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
		return 0, nil //nolint:nilerr // unreadable history is an empty count
	}
	return n, nil
}

// LogGrep returns commits whose message mentions pattern. Used for issue
// backlinks, so the search happens in git rather than in a second index.
func (r *Repo) LogGrep(rev, pattern string, n int) ([]Commit, error) {
	out, errs, err := r.run(nil, "log",
		"--grep="+pattern, "--fixed-strings", "--format="+commitFormat,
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

// Grep returns fixed-string, case-insensitive, non-binary matches as raw
// path:line:text records. It stops reading after maxBytes, so a broad query
// cannot make the server hold an unbounded result set.
func (r *Repo) Grep(rev, pattern string, maxBytes int) ([]byte, bool, error) {
	if maxBytes < 1 {
		maxBytes = 1
	}
	out, _, err := r.runHead(maxBytes+1,
		"grep", "-n", "-I", "-i", "-F", "-e", pattern, rev, "--")
	if err != nil {
		return nil, false, fmt.Errorf("grep %q: %w", pattern, err)
	}
	truncated := len(out) > maxBytes
	if truncated {
		out = out[:maxBytes]
	}
	return out, truncated, nil
}

// LogPath lists commits that touched one path. follow asks git to follow a
// rename; it is only valid for a single file, so directory history uses false.
func (r *Repo) LogPath(rev, path string, n int, follow bool) ([]Commit, error) {
	args := []string{"log", "--format=" + commitFormat, "-n", strconv.Itoa(n)}
	if follow {
		args = append(args, "--follow")
	}
	args = append(args, rev, "--", path)
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("log %q -- %q: %w: %s", rev, path, err, errs)
	}
	return parseCommits(out), nil
}

// addMarker starts each commit's block in AddedPathsPerCommit's output. It is a
// control character no path in a metadata tree can contain, so a path can never
// be mistaken for the separator. git takes it as a %x escape because a pretty
// format rejects a literal control byte.
const (
	addMarker     = "\x01"
	addMarkerSpec = "%x01"
)

// AddedPathsPerCommit lists, oldest first, the paths each commit added, limited
// to the given pathspecs. A commit that added nothing under them is absent from
// the result, so a caller counting blocks is counting only commits that changed
// the tree it asked about.
func (r *Repo) AddedPathsPerCommit(rev string, pathspecs ...string) ([][]string, error) {
	args := []string{"log", "--reverse", "--diff-filter=A", "--name-only", "--no-renames",
		"--format=" + addMarkerSpec, rev, "--"}
	args = append(args, pathspecs...)
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("log %q added paths: %w: %s", rev, err, errs)
	}
	var groups [][]string
	var cur []string
	flush := func() {
		if len(cur) > 0 {
			groups = append(groups, cur)
			cur = nil
		}
	}
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimRight(line, "\r")
		switch line {
		case addMarker:
			flush()
		case "":
			// git separates the format line and the names with blank lines.
		default:
			cur = append(cur, line)
		}
	}
	flush()
	return groups, nil
}

// BlameLine is one line of `git blame` output with the commit that last touched
// it. Line is the line number in the blamed revision.
type BlameLine struct {
	SHA    string
	Author string
	When   int64
	Line   int
	Text   string
}

// Blame reads line attribution for one file, bounded by maxBytes. A cut result
// is reported rather than silently shown as the whole file.
func (r *Repo) Blame(rev, path string, maxBytes int) ([]BlameLine, bool, error) {
	if maxBytes < 1 {
		maxBytes = 1
	}
	out, _, err := r.runHead(maxBytes+1,
		"blame", "--line-porcelain", rev, "--", path)
	if err != nil {
		return nil, false, fmt.Errorf("blame %q -- %q: %w", rev, path, err)
	}
	truncated := len(out) > maxBytes
	if truncated {
		out = out[:maxBytes]
	}
	var lines []BlameLine
	var cur BlameLine
	have := false
	for _, line := range strings.Split(string(out), "\n") {
		switch {
		case strings.HasPrefix(line, "\t"):
			if have {
				cur.Text = line[1:]
				lines = append(lines, cur)
				have = false
			}
		case strings.HasPrefix(line, "author "):
			cur.Author = strings.TrimPrefix(line, "author ")
		case strings.HasPrefix(line, "author-time "):
			cur.When, _ = strconv.ParseInt(strings.TrimPrefix(line, "author-time "), 10, 64)
		default:
			fields := strings.Fields(line)
			if len(fields) >= 3 {
				sha := strings.TrimPrefix(fields[0], "^")
				if n, err := strconv.Atoi(fields[2]); err == nil && len(sha) == 40 {
					cur = BlameLine{SHA: sha, Line: n}
					have = true
				}
			}
		}
	}
	return lines, truncated, nil
}

func (r *Repo) CountCommits(rev string) (int, error) {
	out, _, err := r.run(nil, "rev-list", "--count", rev)
	if err != nil {
		return 0, nil //nolint:nilerr // an unborn branch has no commits
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(out)))
	return n, nil
}

// NewBlobSizes returns the size of every blob reachable from new but not from
// old. Used by the pre-receive hook to enforce object size limits without
// walking the entire history.
func (r *Repo) NewBlobSizes(old, new string) (map[string]int64, error) {
	blobs, err := r.NewBlobs(old, new)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int64, len(blobs))
	for sha, b := range blobs {
		out[sha] = b.Size
	}
	return out, nil
}

// Blob is one object a push introduces, with the path git reported for it.
// An object reachable from two paths is reported once, under one of them: the
// path is for the message, not for authorization or naming anything durable.
type Blob struct {
	SHA  string
	Path string
	Size int64
}

// NewBlobs lists the blobs a push adds, with sizes. rev-list --objects is the
// only git command here that reports path and object id together, so it is the
// one used for both the size check and LFS pointer scanning.
func (r *Repo) NewBlobs(old, new string) (map[string]Blob, error) {
	args := []string{"rev-list", "--objects", new}
	// A brand-new ref reports the zero SHA as its old value; passing that to
	// --not would make git error out and silently skip the check.
	if old != "" && old != ZeroSHA {
		args = append(args, "--not", old)
	}
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("rev-list: %w: %s", err, errs)
	}
	paths := map[string]string{}
	var shas []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		sha, path, _ := strings.Cut(line, " ")
		shas = append(shas, sha)
		paths[sha] = path
	}
	if len(shas) == 0 {
		return map[string]Blob{}, nil
	}
	sizes, err := r.blobSizes(shas)
	if err != nil {
		return nil, err
	}
	blobs := make(map[string]Blob, len(sizes))
	for sha, n := range sizes {
		blobs[sha] = Blob{SHA: sha, Path: paths[sha], Size: n}
	}
	return blobs, nil
}

// TreeBlobs lists every blob in a commit's tree with its size. This is what the
// LFS check scans: what a ref serves after the push, not every object the push
// happens to carry. A commit that deletes a broken pointer must stay pushable,
// or there is no way out of the mistake.
func (r *Repo) TreeBlobs(treeish string) (map[string]Blob, error) {
	entries, err := r.LsTreeR(treeish)
	if err != nil {
		return nil, err
	}
	paths := map[string]string{}
	var shas []string
	for _, e := range entries {
		if e.Type != "blob" {
			continue
		}
		paths[e.SHA] = e.Name
		shas = append(shas, e.SHA)
	}
	sizes, err := r.blobSizes(shas)
	if err != nil {
		return nil, err
	}
	blobs := make(map[string]Blob, len(sizes))
	for sha, n := range sizes {
		blobs[sha] = Blob{SHA: sha, Path: paths[sha], Size: n}
	}
	return blobs, nil
}

// Diff returns the unified diff git prints between two revisions. A range may
// be written with git's own syntax ("main...feature"), so the caller decides
// between two-dot and merge-base semantics.
//
// The patch is complete. A view that renders one file asks for that file
// (DiffPaths) and a view that lists files asks for their names and counts
// (DiffInventory), so no caller has to cut a patch to stay small: the size of a
// page follows the file it shows, not the size of the change.
func (r *Repo) Diff(rangeOrFrom, to string) (string, error) {
	args := append([]string{"diff", "--no-color", "--no-ext-diff", "--find-renames", "--unified=3"}, diffRange(rangeOrFrom, to)...)
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return "", fmt.Errorf("diff: %w: %s", err, errs)
	}
	return string(out), nil
}

// DiffPaths is Diff limited to the paths given, which is what a per-file view
// reads. A rename needs both of its paths named: filtered to the destination
// alone, git reports what is left as a new file and the rename is lost.
func (r *Repo) DiffPaths(rangeOrFrom, to string, paths []string) (string, error) {
	args := append([]string{"diff", "--no-color", "--no-ext-diff", "--find-renames", "--unified=3"}, diffRange(rangeOrFrom, to)...)
	args = append(append(args, "--"), paths...)
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return "", fmt.Errorf("diff %s: %w: %s", strings.Join(paths, " "), err, errs)
	}
	return string(out), nil
}

// DiffInventory lists what a change touches without generating its patch: the
// status, both paths, and the line counts of every file. It is what a changed-
// file tree, a landing summary and a file count read, so a change touching a
// thousand files costs one walk of the trees rather than a patch large enough to
// hold every hunk — and nothing is cut, so the inventory is the whole change.
//
// `--raw --numstat` prints the raw records first and the numstat records second,
// both NUL-separated because a path may hold a tab, a quote or a non-ASCII byte.
// The two sections are printed in the same order, which is what pairs a status
// with its counts.
func (r *Repo) DiffInventory(rangeOrFrom, to string) ([]PathChange, error) {
	args := append([]string{"diff", "--raw", "--numstat", "--find-renames", "-z"}, diffRange(rangeOrFrom, to)...)
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return nil, fmt.Errorf("diff --raw --numstat: %w: %s", err, errs)
	}
	changes, err := parseInventory(string(out))
	if err != nil {
		return nil, err
	}
	return changes, nil
}

// ShowPatchPath is a commit's patch against its parent (or the empty tree for a
// root commit), limited to the paths given. `git show` gets the root case right,
// which is why it is used here instead of assembling a range by hand.
//
// It is what a per-file commit view reads, so opening a broad commit costs the
// hunks of one file rather than the whole diff.
func (r *Repo) ShowPatchPath(rev string, paths []string) (string, error) {
	args := []string{"show", "--format=", "--patch", "--no-color", "--no-ext-diff", "--find-renames", "--unified=3", rev, "--"}
	args = append(args, paths...)
	out, errs, err := r.run(nil, args...)
	if err != nil {
		return "", fmt.Errorf("show %s (%s): %w: %s", rev, strings.Join(paths, " "), err, errs)
	}
	return string(out), nil
}

// diffRange returns the revision arguments a diff call takes. One range string
// is git's own "a...b" syntax; two revisions are the endpoints git diffs when a
// landing record names the tip it landed on rather than a range.
func diffRange(rangeOrFrom, to string) []string {
	if to == "" {
		return []string{rangeOrFrom}
	}
	return []string{rangeOrFrom, to}
}

// parseInventory pairs the two sections `git diff --raw --numstat -z` prints.
func parseInventory(out string) ([]PathChange, error) {
	changes, stats, err := parseInventorySections(strings.Split(out, "\x00"))
	if err != nil {
		return nil, err
	}
	if len(stats) != len(changes) {
		return nil, fmt.Errorf("diff --raw --numstat: %d files but %d count records", len(changes), len(stats))
	}
	for i := range changes {
		// The sections are printed in the same order; checking that they agree
		// is what keeps a count from landing on the wrong file.
		if pathLabel(changes[i]) != pathLabel(stats[i]) {
			return nil, fmt.Errorf("diff --raw --numstat: %q and %q disagree", pathLabel(changes[i]), pathLabel(stats[i]))
		}
		changes[i].Added, changes[i].Removed = stats[i].Added, stats[i].Removed
		changes[i].Binary = stats[i].Binary
	}
	return changes, nil
}

// parseInventorySections reads the raw records, then returns them beside the
// numstat records that follow.
func parseInventorySections(fields []string) ([]PathChange, []PathChange, error) {
	var changes []PathChange
	// A raw record is ":<oldmode> <newmode> <oldsha> <newsha> <status>" and then
	// one path, or two for a rename or a copy. The status carries a similarity
	// score for those (R073), so only its first byte names the change.
	for len(fields) > 0 && strings.HasPrefix(fields[0], ":") {
		record := fields[0]
		fields = fields[1:]
		status := record[strings.LastIndexByte(record, ' ')+1:]
		if status == "" {
			return nil, nil, fmt.Errorf("diff --raw: %q has no status", record)
		}
		change := PathChange{Status: status[:1]}
		if change.Status == "R" || change.Status == "C" {
			if len(fields) < 2 {
				return nil, nil, fmt.Errorf("diff --raw: %q is missing a path", record)
			}
			change.Old, change.New = fields[0], fields[1]
			fields = fields[2:]
		} else {
			if len(fields) < 1 {
				return nil, nil, fmt.Errorf("diff --raw: %q is missing a path", record)
			}
			change.Old, change.New = fields[0], fields[0]
			fields = fields[1:]
			switch change.Status {
			case "A":
				change.Old = ""
			case "D":
				change.New = ""
			}
		}
		changes = append(changes, change)
	}

	var stats []PathChange
	// A numstat record is "<added>\t<removed>\t<path>". Binary files have no
	// lines, and a rename leaves the path empty and prints its two paths as the
	// two records that follow the counts.
	for len(fields) > 0 {
		record := fields[0]
		fields = fields[1:]
		if record == "" {
			continue
		}
		added, rest, ok := strings.Cut(record, "\t")
		if !ok {
			return nil, nil, fmt.Errorf("diff --numstat: %q is not counts and a path", record)
		}
		removed, path, ok := strings.Cut(rest, "\t")
		if !ok {
			return nil, nil, fmt.Errorf("diff --numstat: %q is not counts and a path", record)
		}
		stat := PathChange{}
		if added == "-" || removed == "-" {
			stat.Binary = true
		} else {
			var err error
			if stat.Added, err = strconv.Atoi(added); err != nil {
				return nil, nil, fmt.Errorf("diff --numstat: %q has no added count", record)
			}
			if stat.Removed, err = strconv.Atoi(removed); err != nil {
				return nil, nil, fmt.Errorf("diff --numstat: %q has no removed count", record)
			}
		}
		if path == "" {
			if len(fields) < 2 {
				return nil, nil, fmt.Errorf("diff --numstat: %q names no paths", record)
			}
			stat.Old, stat.New = fields[0], fields[1]
			fields = fields[2:]
		} else {
			stat.New = path
		}
		stats = append(stats, stat)
	}
	return changes, stats, nil
}

// pathLabel is the path a change is named by: the new one, or the old one for a
// deletion.
func pathLabel(c PathChange) string {
	if c.New != "" {
		return c.New
	}
	return c.Old
}

// PathChange is one path a commit touched, as git's name-status reports it. Old
// is the path before the commit and New is the path after it, so Old is empty for
// a file the commit added and New is empty for a deletion. They differ only for a
// rename or a copy, and the patch for such a path is complete only when git is
// told both.
//
// Status is git's single letter: A added, M modified, D deleted, R renamed,
// C copied, T type changed.
type PathChange struct {
	Status string
	Old    string
	New    string
	// Added and Removed are the line counts of the change to this path, and
	// Binary says there are no lines to count. They are zero for a listing that
	// did not ask for them (ShowNameStatus).
	Added   int
	Removed int
	Binary  bool
}

// ShowNameStatus lists the paths one commit touched without generating its
// patch. It is the cheap index a per-file viewer renders first, so the cost of
// opening a commit grows with the number of files it touched, not with the size
// of their diffs.
//
// The output is read NUL-separated because git otherwise quotes a path holding a
// quote, a tab or a non-ASCII byte, and these paths are what the view builds
// links and pathspecs from.
func (r *Repo) ShowNameStatus(rev string) ([]PathChange, error) {
	out, errs, err := r.run(nil, "show", "--format=", "--name-status", "--no-color", "--find-renames", "-z", rev)
	if err != nil {
		return nil, fmt.Errorf("show --name-status %s: %w: %s", rev, err, errs)
	}
	fields := strings.Split(string(out), "\x00")
	changes := make([]PathChange, 0, len(fields)/2)
	for i := 0; i < len(fields); {
		status := strings.TrimSpace(fields[i])
		i++
		if status == "" {
			continue
		}
		if i >= len(fields) {
			break
		}
		first := fields[i]
		i++
		c := PathChange{Status: status[:1], Old: first, New: first}
		if c.Status == "R" || c.Status == "C" {
			if i >= len(fields) {
				break
			}
			c.New = fields[i]
			i++
		}
		switch c.Status {
		case "A":
			c.Old = ""
		case "D":
			c.New = ""
		}
		changes = append(changes, c)
	}
	return changes, nil
}

// CommitBody is a commit's full message, for the commit page.
func (r *Repo) CommitBody(rev string) (string, error) {
	out, errs, err := r.run(nil, "show", "-s", "--format=%B", rev)
	if err != nil {
		return "", fmt.Errorf("show -s %s: %w: %s", rev, err, errs)
	}
	return strings.TrimSpace(string(out)), nil
}

// AllBlobs lists every blob reachable from any ref, with its size. It is the
// marking step of garbage collection, so it walks history rather than tips: an
// old commit still serves its files.
func (r *Repo) AllBlobs() (map[string]int64, error) {
	out, errs, err := r.run(nil, "rev-list", "--objects", "--all")
	if err != nil {
		return nil, fmt.Errorf("rev-list --all: %w: %s", err, errs)
	}
	var shas []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		sha, _, _ := strings.Cut(line, " ")
		shas = append(shas, sha)
	}
	return r.blobSizes(shas)
}

func (r *Repo) blobSizes(shas []string) (map[string]int64, error) {
	if len(shas) == 0 {
		return map[string]int64{}, nil
	}
	var in bytes.Buffer
	for _, s := range shas {
		in.WriteString(s + "\n")
	}
	bo, errs, err := r.run(in.Bytes(), "cat-file", "--batch-check=%(objectname) %(objecttype) %(objectsize)")
	if err != nil {
		return nil, fmt.Errorf("cat-file --batch-check: %w: %s", err, errs)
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

// BlobPrefix reads at most n bytes from a blob. Sniffing for a pointer or for
// binary content should not cost a 100 MiB read of a blob that is about to be
// accepted anyway.
func (r *Repo) BlobPrefix(sha string, n int) ([]byte, error) {
	out, errs, err := r.runHead(n, "cat-file", "blob", sha)
	if err != nil {
		return nil, fmt.Errorf("cat-file blob %s: %w: %s", sha, err, errs)
	}
	return out, nil
}
