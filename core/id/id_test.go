package id

import (
	"testing"
	"time"
)

func TestULIDAndOrdering(t *testing.T) {
	t.Parallel()
	a, err := New(time.Unix(1700000000, 0))
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(time.Unix(1700000001, 0))
	if err != nil {
		t.Fatal(err)
	}
	if !Valid(a) || !Valid(b) {
		t.Fatalf("invalid ulids: %q %q", a, b)
	}
	if a >= b {
		t.Fatalf("ulids do not sort by time: %q >= %q", a, b)
	}
	if Valid("lowercase0123456789ABCDEFGH") {
		t.Fatal("lowercase ulid accepted")
	}
}
