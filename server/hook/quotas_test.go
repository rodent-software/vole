package hook

// Quotas are the bound a repository's own writers cannot raise. Each check is
// exercised with the limit set around what the fixture holds, so the refusal is
// about the quota and nothing else.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"rodent.software/vole/core/git"
	"rodent.software/vole/core/lfs"
	"rodent.software/vole/metadata"
)

// runRef runs pre-receive for one ref update with the old value a real push would
// carry, which is what the ref quota counts against.
func (f *fixture) runRef(cfg Config, old, next, ref string) (int, string) {
	f.t.Helper()
	cfg.RepoDir = f.m.Dir
	if cfg.InstanceDB == "" {
		cfg.InstanceDB = f.instanceDB
	}
	var out bytes.Buffer
	cfg.In = strings.NewReader(old + " " + next + " " + ref + "\n")
	cfg.Out = &out
	return PreReceive(cfg), out.String()
}

func TestRefQuotaRefusesAPushThatWouldExceedIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	g := f.m.Git()
	if err := g.UpdateRef("refs/heads/main", f.head); err != nil {
		t.Fatal(err)
	}
	// The repository holds one branch, so a limit of one refuses a second.
	code, out := f.runRef(Config{Actor: "owner", MaxRefs: 1}, git.ZeroSHA, f.head, "refs/heads/topic")
	if code == 0 {
		t.Fatalf("a push over the ref quota was accepted:\n%s", out)
	}
	if !strings.Contains(out, "repo_max_refs") {
		t.Fatalf("the refusal does not name the quota:\n%s", out)
	}
	// Moving an existing branch is not a new ref.
	tree, err := g.MkTree([]git.Entry{})
	if err != nil {
		t.Fatal(err)
	}
	next, err := g.CommitTree(tree, f.head, "second")
	if err != nil {
		t.Fatal(err)
	}
	if code, out := f.runRef(Config{Actor: "owner", MaxRefs: 1}, f.head, next, "refs/heads/main"); code != 0 {
		t.Fatalf("updating an existing branch was counted as a new ref:\n%s", out)
	}
}

// metadataTip builds a metadata commit holding n issue files of roughly size bytes.
func (f *fixture) metadataTip(t *testing.T, n, size int) string {
	t.Helper()
	g := f.m.Git()
	empty, err := g.MkTree(nil)
	if err != nil {
		t.Fatal(err)
	}
	base, err := g.CommitTree(empty, "", "metadata")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef(metadata.Ref, base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := f.m.Git().UpdateRef(metadata.Ref, base); err != nil {
			t.Errorf("restore metadata ref: %v", err)
		}
	})
	body := "---\ntitle: t\n---\n" + strings.Repeat("x", size) + "\n"
	var entries []git.Entry
	for i := 0; i < n; i++ {
		blob, err := g.HashObject([]byte(body))
		if err != nil {
			t.Fatal(err)
		}
		tree, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: blob, Name: "issue.md"}})
		if err != nil {
			t.Fatal(err)
		}
		entries = append(entries, git.Entry{
			Mode: "040000", Type: "tree", SHA: tree,
			Name: "01M5ISSUE000000000000000" + string(rune('A'+i)),
		})
	}
	issues, err := g.MkTree([]git.Entry{{Mode: "040000", Type: "tree", SHA: mustTree(t, g, entries), Name: metadata.IssuesDir}})
	if err != nil {
		t.Fatal(err)
	}
	tip, err := g.CommitTree(issues, base, "issues")
	if err != nil {
		t.Fatal(err)
	}
	return tip
}

func mustTree(t *testing.T, g *git.Repo, entries []git.Entry) string {
	t.Helper()
	sha, err := g.MkTree(entries)
	if err != nil {
		t.Fatal(err)
	}
	return sha
}

func TestMetadataQuotaCountsEntriesAndBytes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	tip := f.metadataTip(t, 2, 100)

	// Two entries are over a limit of one, and the refusal names the quota.
	code, out := f.runRef(Config{Actor: "owner", MaxMetadataEntries: 1}, git.ZeroSHA, tip, metadata.Ref)
	if code == 0 || !strings.Contains(out, "repo_max_metadata_entries") {
		t.Fatalf("the metadata entry quota did not refuse (code %d):\n%s", code, out)
	}

	// The byte quota catches the same tree when the entry count is generous.
	code, out = f.runRef(Config{Actor: "owner", MaxMetadataBytes: 10}, git.ZeroSHA, tip, metadata.Ref)
	if !strings.Contains(out, "repo_max_metadata_bytes") {
		t.Fatalf("the metadata byte quota did not refuse (code %d):\n%s", code, out)
	}

	// A generous quota says nothing about metadata.
	if _, out := f.runRef(Config{Actor: "owner", MaxMetadataEntries: 100, MaxMetadataBytes: 1 << 20},
		git.ZeroSHA, tip, metadata.Ref); strings.Contains(out, "repo_max_metadata") {
		t.Fatalf("a push inside the quota was refused by it:\n%s", out)
	}
}

func TestRepoSizeQuotaRefusesAFullRepository(t *testing.T) {
	t.Parallel()
	f := newFixture(t, strings.Repeat("hello\n", 1024))
	if err := f.m.Git().UpdateRef("refs/heads/main", f.head); err != nil {
		t.Fatal(err)
	}
	code, out := f.runRef(Config{Actor: "owner", MaxRepoBytes: 1}, f.head, f.head, "refs/heads/main")
	if code == 0 {
		t.Fatalf("a repository over its size quota accepted a push:\n%s", out)
	}
	if !strings.Contains(out, "repo_max_bytes") {
		t.Fatalf("the refusal does not name the quota:\n%s", out)
	}
}

func TestLFSQuotaRefusesAFullStore(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "hello\n")
	store := lfs.New(t.TempDir(), 0)
	body := []byte("an object")
	sum := sha256.Sum256(body)
	oid := hex.EncodeToString(sum[:])
	if _, _, err := store.Put(f.m.ID, oid, int64(len(body)), strings.NewReader(string(body))); err != nil {
		t.Fatal(err)
	}
	code, out := f.runRef(Config{Actor: "owner", MaxLFSBytes: 1, LFS: store, RepoID: f.m.ID},
		git.ZeroSHA, f.head, "refs/heads/main")
	if code == 0 {
		t.Fatalf("a repository over its object quota accepted a push:\n%s", out)
	}
	if !strings.Contains(out, "repo_max_lfs_bytes") {
		t.Fatalf("the refusal does not name the quota:\n%s", out)
	}
}
