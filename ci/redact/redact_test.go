package redact

import (
	"bytes"
	"strings"
	"sync"
	"testing"
)

// A value split across two writes is the case the carry exists for: a step's
// output arrives in whatever sizes the pipe gives it, and a token has no reason to
// land on a boundary.
func TestAValueSplitAcrossWritesIsStillMasked(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	w := NewWriter(&out, []string{"s3cret-token"})
	for _, piece := range []string{"the token is s3c", "ret-to", "ken, ok"} {
		if _, err := w.Write([]byte(piece)); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "the token is "+Placeholder+", ok" {
		t.Fatalf("output = %q", got)
	}
}

func TestMaskKeepsTheLongestValue(t *testing.T) {
	t.Parallel()
	out := (&strings.Builder{})
	w := NewWriter(out, []string{"abc", "abcdefgh", "abcdef"})
	if _, err := w.Write([]byte("value abcdefgh")); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	// "abc" and "abcdef" are prefixes of "abcdefgh"; the whole value is replaced, so
	// no tail of it survives.
	if got := out.String(); got != "value "+Placeholder {
		t.Fatalf("output = %q, want the longest value masked whole", got)
	}
}

func TestShortValuesAreNotMasked(t *testing.T) {
	t.Parallel()
	out := &strings.Builder{}
	w := NewWriter(out, []string{"yes", "1", "abc"})
	if _, err := w.Write([]byte("yes 1 abc and abcd")); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	// Three bytes is a flag or a version; masking it would rewrite the log.
	if got := out.String(); got != "yes 1 abc and abcd" {
		t.Fatalf("output = %q", got)
	}
	// Four is the floor.
	out.Reset()
	if _, err := NewWriter(out, []string{"abcd"}).Write([]byte("abcd")); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != Placeholder {
		t.Fatalf("a four-byte value was not masked: %q", got)
	}
}

func TestMultiLineValuesAreMasked(t *testing.T) {
	t.Parallel()
	value := "-----BEGIN KEY-----\nMIIB\n-----END KEY-----"
	out := &strings.Builder{}
	w := NewWriter(out, []string{value})
	if _, err := w.Write([]byte("key:\n" + value + "\ndone\n")); err != nil {
		t.Fatal(err)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); got != "key:\n"+Placeholder+"\ndone\n" {
		t.Fatalf("output = %q", got)
	}
}

func TestEveryWriteIsReportedAsTaken(t *testing.T) {
	t.Parallel()
	var out bytes.Buffer
	w := NewWriter(&out, []string{"s3cret"})
	// A short write would make exec kill the program that printed its own secret.
	n, err := w.Write([]byte("s3cret-ish"))
	if err != nil || n != len("s3cret-ish") {
		t.Fatalf("Write = %d, %v", n, err)
	}
}

func TestStringMasksAWholeMessage(t *testing.T) {
	t.Parallel()
	m := New([]string{"s3cret"})
	if got := m.String("cannot start: s3cret"); got != "cannot start: "+Placeholder {
		t.Fatalf("String = %q", got)
	}
	if New(nil).String("plain") != "plain" {
		t.Fatal("an empty mask changed a message")
	}
}

func TestWriterIsSafeFromTwoGoroutines(t *testing.T) {
	t.Parallel()
	out := &strings.Builder{}
	w := NewWriter(out, []string{"s3cret"})
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_, _ = w.Write([]byte("x s3cret y\n"))
			}
		}()
	}
	wg.Wait()
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "s3cret") {
		t.Fatalf("a value survived concurrent writes:\n%s", out.String())
	}
}
