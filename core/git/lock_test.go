package git

// Writers of one ref take turns. These tests hold the two things that makes true:
// concurrent writes all land, and they land without each writer re-reading the
// tree it is about to lose. The attempt count is read from GIT_TRACE, the same
// way TestCommitFilesStaysProportionalToTheChange counts processes: every
// `update-ref` is one attempt, won or lost.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func lockRepo(t *testing.T) (*Repo, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "r.git")
	if err := InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := Open(dir)
	ref := "refs/heads/main"
	if _, err := CommitFiles(g, ref, func(files map[string][]byte) error {
		// Enough unrelated content that a full read is worth losing, which is what
		// the retry used to pay for.
		for i := 0; i < 200; i++ {
			files[fmt.Sprintf("issues/%03d/issue.md", i)] = []byte("seed\n")
		}
		return nil
	}, "seed", "test"); err != nil {
		t.Fatal(err)
	}
	return g, ref
}

// TestCommitFilesSerializesWriters is the regression test for the retry storm: with
// writers taking turns, every write needs exactly one attempt, and every write is in
// the tree afterwards.
func TestCommitFilesSerializesWriters(t *testing.T) {
	g, ref := lockRepo(t)
	const writers, each = 8, 4
	const total = writers * each

	trace := filepath.Join(t.TempDir(), "git.trace")
	traced := *g
	traced.ExtraEnv = append(traced.ExtraEnv, "GIT_TRACE="+trace)

	var wg sync.WaitGroup
	errs := make(chan error, total)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				path := fmt.Sprintf("issues/w%02d-%d/issue.md", w, i)
				if _, err := CommitFiles(&traced, ref, func(files map[string][]byte) error {
					files[path] = []byte(fmt.Sprintf("w%d i%d\n", w, i))
					return nil
				}, "write", "test"); err != nil {
					errs <- err
					return
				}
			}
		}(w)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	attempts := bytes.Count(data, []byte("update-ref"))
	if attempts > total {
		t.Fatalf("%d writes from %d goroutines took %d attempts: writers are not taking turns",
			total, writers, attempts)
	}

	// Nothing was lost on the way.
	files, err := g.FlatTree(ref)
	if err != nil {
		t.Fatal(err)
	}
	for w := 0; w < writers; w++ {
		for i := 0; i < each; i++ {
			path := fmt.Sprintf("issues/w%02d-%d/issue.md", w, i)
			want := fmt.Sprintf("w%d i%d\n", w, i)
			if got := string(files[path]); got != want {
				t.Fatalf("%s = %q, want %q", path, got, want)
			}
		}
	}
}

// A write that fails still gives the lock back, or the branch would be stuck for
// every writer after it.
func TestCommitFilesReleasesTheLockAfterAFailure(t *testing.T) {
	g, ref := lockRepo(t)
	_, err := CommitFiles(g, ref, func(files map[string][]byte) error {
		return fmt.Errorf("nothing to do")
	}, "failed", "test")
	if err == nil {
		t.Fatal("a failing mutation was reported as a commit")
	}
	if _, err := CommitFiles(g, ref, func(files map[string][]byte) error {
		files["issues/after/issue.md"] = []byte("after\n")
		return nil
	}, "after", "test"); err != nil {
		t.Fatalf("the write after a failure waited forever or failed: %v", err)
	}
}

// Two refs are two queues: a slow write on one must not hold up the other, which is
// what makes the lock per-ref rather than per-repository.
func TestCommitFilesLocksEachRefSeparately(t *testing.T) {
	g, ref := lockRepo(t)
	other := "refs/heads/pages"
	started := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		_, err := CommitFiles(g, ref, func(files map[string][]byte) error {
			close(started)
			<-release
			files["issues/slow/issue.md"] = []byte("slow\n")
			return nil
		}, "slow", "test")
		done <- err
	}()
	<-started
	if _, err := CommitFiles(g, other, func(files map[string][]byte) error {
		files["index.html"] = []byte("hello\n")
		return nil
	}, "pages", "test"); err != nil {
		t.Fatalf("a write to another ref was held up: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// The retry loop is still there for a writer that went around the lock, and still
// finishes. A ref moved by hand between the read and the compare-and-swap is the
// only way to reach it once writers take turns.
func TestCommitFilesStillRetriesARefMovedByHand(t *testing.T) {
	g, ref := lockRepo(t)
	before, err := g.RevParse(ref)
	if err != nil {
		t.Fatal(err)
	}
	// A commit that does not move the tree, so a write that rebases onto it is
	// still the write the caller asked for.
	out, err := g.Run(nil, "rev-parse", "--verify", before+"^{tree}")
	if err != nil {
		t.Fatal(err)
	}
	tree := strings.TrimSpace(string(out))
	side, err := g.CommitTree(tree, before, "hand")
	if err != nil {
		t.Fatal(err)
	}
	moved := false
	_, err = CommitFiles(g, ref, func(files map[string][]byte) error {
		if !moved {
			// Stand in for `git update-ref` run by someone else: the lock cannot see
			// it, so the first compare-and-swap must lose.
			moved = true
			if err := g.UpdateRef(ref, side); err != nil {
				return err
			}
		}
		files["issues/racing/issue.md"] = []byte("racing\n")
		return nil
	}, "write", "test")
	if err != nil {
		t.Fatalf("a write that lost one compare-and-swap gave up: %v", err)
	}
	files, err := g.FlatTree(ref)
	if err != nil {
		t.Fatal(err)
	}
	if string(files["issues/racing/issue.md"]) != "racing\n" {
		t.Fatal("the write that lost the race is not in the tree")
	}
	if head, err := g.RevParse(ref); err != nil || head == side {
		t.Fatalf("the branch is still where the hand edit left it: %s, %v", head, err)
	}
}
