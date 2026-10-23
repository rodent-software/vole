package gc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/rodent-software/vole/internal/gitx"
	"github.com/rodent-software/vole/internal/lfs"
)

// repoWithPointer builds a bare repository whose main branch commits a pointer
// naming oid, then a second commit that replaces it with plain text. The object
// is therefore reachable only through history — which is still reachable.
func repoWithPointer(t *testing.T, oid string) string {
	t.Helper()
	dir := t.TempDir() + "/repo.git"
	if err := gitx.InitBare(dir, "main"); err != nil {
		t.Fatal(err)
	}
	g := gitx.Open(dir)
	pointer, err := g.HashObject(lfs.Pointer{OID: oid, Size: 12}.Encode())
	if err != nil {
		t.Fatal(err)
	}
	text, err := g.HashObject([]byte("readme\n"))
	if err != nil {
		t.Fatal(err)
	}
	tree1, err := g.MkTree([]gitx.Entry{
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
	tree2, err := g.MkTree([]gitx.Entry{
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
		if _, _, err := s.Put(oid, int64(len(b)), bytes.NewReader(b)); err != nil {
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

	res, err := Run(Options{
		Repos: []string{dir},
		Store: store,
		Grace: 0,
		Now:   time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !store.Has(reachable) {
		t.Fatal("swept an object a live ref reaches through history")
	}
	if store.Has(orphan) {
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

	res, err := Run(Options{Repos: []string{dir}, Store: store, Grace: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	if !store.Has(oids[1]) {
		t.Fatal("an upload inside the grace period was swept")
	}
	if res.Within != 1 || res.Swept != 0 {
		t.Fatalf("result %+v; want 1 within grace, 0 swept", res)
	}
	// The same store, an hour later: the grace has run out.
	res, err = Run(Options{
		Repos: []string{dir}, Store: store, Grace: time.Hour,
		Now: time.Now().Add(2 * time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if store.Has(oids[1]) || res.Swept != 1 {
		t.Fatalf("result %+v; want the stale object swept", res)
	}
	if !store.Has(oids[0]) {
		t.Fatal("swept the reachable object along with the stale one")
	}
}

func TestArchivedLogIsARoot(t *testing.T) {
	t.Parallel()
	log := []byte("$ go test ./...\nok\n")
	store, oids := storeWith(t, log)

	res, err := Run(Options{
		Repos:   nil,
		Store:   store,
		RunOIDs: oids,
		Grace:   0,
		Now:     time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	if !store.Has(oids[0]) {
		t.Fatal("swept an archived CI log; no git ref reaches one, so it must be a root")
	}
	if res.Swept != 0 || res.Marked != 1 {
		t.Fatalf("result %+v", res)
	}
}

func TestDryRunRemovesNothing(t *testing.T) {
	t.Parallel()
	store, oids := storeWith(t, []byte("garbage"))
	res, err := Run(Options{Store: store, Grace: 0, DryRun: true, Now: time.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	if !store.Has(oids[0]) {
		t.Fatal("--dry-run deleted an object")
	}
	if res.Swept != 1 {
		t.Fatalf("dry run reported %d removals; want 1", res.Swept)
	}
}
