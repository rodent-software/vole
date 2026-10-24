package forge

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/rodent-software/vole/core/git"
	"github.com/rodent-software/vole/core/lfs"
)

// repoWithPointer builds a bare repository whose main branch commits a pointer
// naming oid, then a second commit that replaces it with plain text. The object
// is therefore reachable only through history — which is still reachable.
// repoWithoutPointer is a repository whose history never mentions an LFS pointer.
func repoWithoutPointer(t *testing.T) string {
	t.Helper()
	dir := t.TempDir() + "/repo.git"
	if err := git.InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(dir)
	text, err := g.HashObject([]byte("nothing but text here\n"))
	if err != nil {
		t.Fatal(err)
	}
	tree, err := g.MkTree([]git.Entry{{Mode: "100644", Type: "blob", SHA: text, Name: "README.md"}})
	if err != nil {
		t.Fatal(err)
	}
	c, err := g.CommitTree(tree, "", "text only")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef("refs/heads/main", c); err != nil {
		t.Fatal(err)
	}
	return dir
}

func repoWithPointer(t *testing.T, oid string) string {
	t.Helper()
	dir := t.TempDir() + "/repo.git"
	if err := git.InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := git.Open(dir)
	pointer, err := g.HashObject(lfs.Pointer{OID: oid, Size: 12}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	text, err := g.HashObject([]byte("readme\n"))
	if err != nil {
		t.Fatal(err)
	}
	tree1, err := g.MkTree([]git.Entry{
		{Mode: "100644", Type: "blob", SHA: pointer, Name: "artifact.bin"},
		{Mode: "100644", Type: "blob", SHA: text, Name: "README.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c1, err := g.CommitTree(tree1, "", "add the artifact")
	if err != nil {
		t.Fatal(err)
	}
	tree2, err := g.MkTree([]git.Entry{
		{Mode: "100644", Type: "blob", SHA: text, Name: "README.md"},
	})
	if err != nil {
		t.Fatal(err)
	}
	c2, err := g.CommitTree(tree2, c1, "drop the artifact")
	if err != nil {
		t.Fatal(err)
	}
	if err := g.UpdateRef("refs/heads/main", c2); err != nil {
		t.Fatal(err)
	}
	return dir
}

func storeWith(t *testing.T, blobs ...[]byte) (*lfs.Store, []string) {
	t.Helper()
	s := lfs.New(t.TempDir(), 1<<20)
	var oids []string
	for _, b := range blobs {
		sum := sha256.Sum256(b)
		oid := hex.EncodeToString(sum[:])
		if _, _, err := s.Put("demo", oid, int64(len(b)), bytes.NewReader(b)); err != nil {
			t.Fatal(err)
		}
		oids = append(oids, oid)
	}
	return s, oids
}

func TestReachableThroughHistorySurvivesAndGarbageDoesNot(t *testing.T) {
	t.Parallel()
	kept := []byte("the release artifact")
	garbage := []byte("nobody points at this")
	store, oids := storeWith(t, kept, garbage)
	reachable, orphan := oids[0], oids[1]
	dir := repoWithPointer(t, reachable)

	res, err := GC(GCOptions{
		Repos: []GCRepo{{Name: "demo", Dir: dir}},
		Store: store,
		Grace: 0,
		Now:   time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !store.Has("demo", reachable) {
		t.Fatal("swept an object a live ref reaches through history")
	}
	if store.Has("demo", orphan) {
		t.Fatal("kept an object nothing references")
	}
	if res.Swept != 1 || res.Marked != 1 {
		t.Fatalf("result %+v; want 1 marked, 1 swept", res)
	}
}

func TestGraceProtectsAFreshUpload(t *testing.T) {
	t.Parallel()
	kept := []byte("the release artifact")
	fresh := []byte("uploaded a moment ago")
	store, oids := storeWith(t, kept, fresh)
	dir := repoWithPointer(t, oids[0])

	res, err := GC(GCOptions{Repos: []GCRepo{{Name: "demo", Dir: dir}}, Store: store, Grace: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !store.Has("demo", oids[1]) {
		t.Fatal("an upload inside the grace period was swept")
	}
	if res.Within != 1 || res.Swept != 0 {
		t.Fatalf("result %+v; want 1 within grace, 0 swept", res)
	}
	// The same store, an hour later: the grace has run out.
	res, err = GC(GCOptions{
		Repos: []GCRepo{{Name: "demo", Dir: dir}}, Store: store, Grace: time.Hour,
		Now: time.Now().Add(2 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if store.Has("demo", oids[1]) || res.Swept != 1 {
		t.Fatalf("result %+v; want the stale object swept", res)
	}
	if !store.Has("demo", oids[0]) {
		t.Fatal("swept the reachable object along with the stale one")
	}
}

func TestArchivedLogIsARoot(t *testing.T) {
	t.Parallel()
	log := []byte("$ go test ./...\nok\n")
	store, oids := storeWith(t, log)

	res, err := GC(GCOptions{
		Repos:   nil,
		Store:   store,
		RunOIDs: map[string][]string{"demo": oids},
		Grace:   0,
		Now:     time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !store.Has("demo", oids[0]) {
		t.Fatal("swept an archived CI log; no git ref reaches one, so it must be a root")
	}
	if res.Swept != 0 || res.Marked != 1 {
		t.Fatalf("result %+v", res)
	}
}

func TestDryRunRemovesNothing(t *testing.T) {
	t.Parallel()
	store, oids := storeWith(t, []byte("garbage"))
	res, err := GC(GCOptions{Store: store, Grace: 0, DryRun: true, Now: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if !store.Has("demo", oids[0]) {
		t.Fatal("--dry-run deleted an object")
	}
	if res.Swept != 1 {
		t.Fatalf("dry run reported %d removals; want 1", res.Swept)
	}
}

// The sweep is also the repair. Nothing else creates a repository's links, so an object
// reachable from a ref but absent from its namespace is invisible to that repository until
// a pass links it — which is the path an instance upgrading onto scoped storage takes.
func TestLinkRepairsAMissingNamespace(t *testing.T) {
	t.Parallel()
	kept := []byte("the release artifact")
	store, oids := storeWith(t, kept)
	reachable := oids[0]
	dir := repoWithPointer(t, reachable)

	// Drop the link, which is what an unscoped store looks like from a repository's side.
	if err := store.Unlink("demo", reachable); err != nil {
		t.Fatal(err)
	}
	if store.Has("demo", reachable) {
		t.Fatal("the object is still linked; the fixture proves nothing")
	}

	res, err := GCLink(GCOptions{
		Repos: []GCRepo{{Name: "demo", Dir: dir}},
		Store: store,
		Grace: 0,
		Now:   time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Linked != 1 {
		t.Fatalf("linked %d object(s), want 1 (%+v)", res.Linked, res)
	}
	if !store.Has("demo", reachable) {
		t.Fatal("the repair did not make the object reachable")
	}
	// A repair deletes nothing, however stale the store looks.
	if res.Swept != 0 || res.Unlinked != 0 {
		t.Fatalf("the repair pass changed more than links: %+v", res)
	}
	// And it is idempotent.
	again, err := GCLink(GCOptions{Repos: []GCRepo{{Name: "demo", Dir: dir}}, Store: store, Now: time.Now()})
	if err != nil {
		t.Fatal(err)
	}
	if again.Linked != 0 {
		t.Fatalf("a second repair linked %d more object(s)", again.Linked)
	}
}

// One repository dropping its pointer must not unlink the other repository's view: the
// bytes are shared, the reachability is not.
func TestOneRepositoryLosingAPointerKeepsTheOthersLink(t *testing.T) {
	t.Parallel()
	shared := []byte("one artifact, two projects")
	store, oids := storeWith(t, shared)
	oid := oids[0]
	// Give the second repository the same object, as a cross-repo upload would.
	if _, _, err := store.Put("other", oid, int64(len(shared)), bytes.NewReader(shared)); err != nil {
		t.Fatal(err)
	}
	dirA := repoWithPointer(t, oid) // demo reaches it
	dirB := repoWithoutPointer(t)   // other does not

	res, err := GC(GCOptions{
		Repos: []GCRepo{{Name: "demo", Dir: dirA}, {Name: "other", Dir: dirB}},
		Store: store,
		Grace: 0,
		Now:   time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !store.Has("demo", oid) {
		t.Fatalf("the repository that still points at the object lost it (%+v)", res)
	}
	if store.Has("other", oid) {
		t.Fatalf("a repository that no longer points at the object kept its link (%+v)", res)
	}
	if res.Swept != 0 {
		t.Fatalf("swept the shared bytes while one repository still reaches them: %+v", res)
	}
}
