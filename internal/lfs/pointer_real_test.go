package lfs

import "testing"

// TestParsePointerFromARealClient pins the exact bytes git-lfs writes. An earlier
// version of this parser accepted a first line without the `version ` key and the
// hook silently stopped recognising pointers — the whole gate went quiet, and only
// the end-to-end test noticed.
func TestParsePointerFromARealClient(t *testing.T) {
	t.Parallel()
	text := "version https://git-lfs.github.com/spec/v1\n" +
		"oid sha256:6c82914b2d961ffcbbe375c41515e962207893b7207bfd293d37e5cf58bb752b\n" +
		"size 30\n"
	if len(text) != 127 {
		t.Fatalf("fixture is %d bytes; the client writes a 127-byte pointer for these fields", len(text))
	}
	p, ok := ParsePointer([]byte(text))
	if !ok {
		t.Fatalf("did not parse the bytes a client actually writes:\n%s", text)
	}
	if p.OID != "6c82914b2d961ffcbbe375c41515e962207893b7207bfd293d37e5cf58bb752b" || p.Size != 30 {
		t.Fatalf("parsed %+v", p)
	}
	// A url with no `version` key is a filter line, not a pointer.
	bare := "https://git-lfs.github.com/spec/v1\n" +
		"oid sha256:6c82914b2d961ffcbbe375c41515e962207893b7207bfd293d37e5cf58bb752b\n" +
		"size 30\n"
	if _, ok := ParsePointer([]byte(bare)); ok {
		t.Fatal("a bare url on the first line was accepted as a pointer")
	}
}
