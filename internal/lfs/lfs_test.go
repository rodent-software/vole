package lfs

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func oidOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestPointerRoundTrip(t *testing.T) {
	t.Parallel()
	data := bytes.Repeat([]byte("x"), 1234)
	p := Pointer{OID: oidOf(data), Size: int64(len(data))}
	got, ok := ParsePointer(p.Encode())
	if !ok {
		t.Fatalf("could not parse what Encode wrote: %q", p.Encode())
	}
	if got != p {
		t.Fatalf("round trip changed the pointer: %+v != %+v", got, p)
	}
}

func TestPointerIsStrictAboutWhatItNames(t *testing.T) {
	t.Parallel()
	good := string(Pointer{OID: strings.Repeat("a", 64), Size: 5}.Encode())
	cases := map[string]string{
		"wrong version":  strings.Replace(good, PointerVersion, "https://example.com/v1", 1),
		"sha1 oid":       strings.Replace(good, "sha256:", "sha1:", 1),
		"short oid":      strings.Replace(good, strings.Repeat("a", 64), "abc", 1),
		"negative size":  strings.Replace(good, "size 5", "size -5", 1),
		"missing size":   strings.Replace(good, "size 5\n", "", 1),
		"not a pointer":  "title: a note, not an LFS pointer\n",
		"empty":          "",
		"binary garbage": "\x00\x01\x02",
	}
	for name, text := range cases {
		if _, ok := ParsePointer([]byte(text)); ok {
			t.Errorf("%s: parsed as a pointer, should not have", name)
		}
	}
	// Unknown keys are fine: git-lfs writes ext- lines for its extensions.
	withExt := good + "ext-0-foo sha256:" + strings.Repeat("b", 64) + "\n"
	if _, ok := ParsePointer([]byte(withExt)); !ok {
		t.Errorf("an unknown key should not make a pointer unreadable")
	}
}

func TestStorePutOpenDedupe(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir(), 1<<20)
	data := []byte("some bytes worth storing")
	oid := oidOf(data)

	n, created, err := s.Put("demo", oid, int64(len(data)), bytes.NewReader(data))
	if err != nil || n != int64(len(data)) || !created {
		t.Fatalf("Put = %d, %v, %v; want %d, true, nil", n, created, err, len(data))
	}
	if size, err := s.Stat("demo", oid); err != nil || size != int64(len(data)) {
		t.Fatalf("Stat = %d, %v", size, err)
	}
	f, size, err := s.Open("demo", oid)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(f)
	f.Close()
	if !bytes.Equal(got, data) || size != int64(len(data)) {
		t.Fatalf("Open returned %q (%d bytes)", got, size)
	}
	// The same content twice is one object.
	if _, created, err := s.Put("demo", oid, int64(len(data)), bytes.NewReader(data)); err != nil || created {
		t.Fatalf("second Put created=%v err=%v; want deduplicated", created, err)
	}

	objects, bytesUsed, err := s.Usage()
	if err != nil || objects != 1 || bytesUsed != int64(len(data)) {
		t.Fatalf("Usage = %d, %d, %v", objects, bytesUsed, err)
	}
	if err := s.Remove(oid); err != nil {
		t.Fatal(err)
	}
	if s.Has("demo", oid) {
		t.Fatal("object still present after Remove")
	}
	if err := s.Remove(oid); err != nil {
		t.Fatalf("Remove of a missing object should be quiet: %v", err)
	}
}

func TestStoreRefusesWhatDoesNotMatchItsKey(t *testing.T) {
	t.Parallel()
	s := New(t.TempDir(), 1<<20)
	data := []byte("real content")
	oid := oidOf([]byte("different content"))

	if _, _, err := s.Put("demo", oid, int64(len(data)), bytes.NewReader(data)); !errors.Is(err, ErrMismatch) {
		t.Fatalf("Put of mismatched content = %v; want ErrMismatch", err)
	}
	if s.Has("demo", oid) {
		t.Fatal("mismatched content was stored under the wrong id")
	}

	tight := New(t.TempDir(), 1024)
	big := bytes.Repeat([]byte("x"), 2048)
	if _, _, err := tight.Put("demo", oidOf(big), 0, bytes.NewReader(big)); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("oversized Put = %v; want ErrTooLarge", err)
	}

	small := []byte("declared size lies")
	if _, _, err := s.Put("demo", oidOf(small), 9999, bytes.NewReader(small)); !errors.Is(err, ErrMismatch) {
		t.Fatalf("Put with a lying size = %v; want ErrMismatch", err)
	}

	if _, err := s.Stat("demo", "not-an-oid"); !errors.Is(err, ErrBadOID) {
		t.Fatalf("Stat of a malformed id = %v", err)
	}
	if _, err := s.Stat("demo", strings.Repeat("f", 64)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Stat of an absent object = %v", err)
	}
}

func TestStoreWalkFindsShardedObjects(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	s := New(root, 1<<20)
	var want []string
	for i := 0; i < 3; i++ {
		data := []byte(strings.Repeat("ab", i+1))
		oid := oidOf(data)
		if _, _, err := s.Put("demo", oid, int64(len(data)), bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		want = append(want, oid)
	}
	var seen []string
	if err := s.Walk(func(oid string, size int64) error {
		seen = append(seen, oid)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(seen) != len(want) {
		t.Fatalf("Walk saw %d objects, want %d (%v)", len(seen), len(want), seen)
	}
	for _, oid := range want {
		if !s.Has("demo", oid) {
			t.Fatalf("Walk did not see %s, which is at %s", oid, s.ObjectPath(oid))
		}
	}
	// The path really is where the file is: a sweep that cannot stat objects
	// silently deletes nothing and reports success.
	if _, err := os.Stat(s.ObjectPath(want[0])); err != nil {
		t.Fatalf("ObjectPath does not exist: %v", err)
	}
	if filepath.Base(s.ObjectPath(want[0])) != want[0] {
		t.Fatalf("ObjectPath basename %q is not the object id", filepath.Base(s.ObjectPath(want[0])))
	}
}
