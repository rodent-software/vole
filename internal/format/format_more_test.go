package format

import (
	"testing"
	"time"
)

func TestBytesRendersBinaryUnits(t *testing.T) {
	t.Parallel()
	for n, want := range map[int64]string{
		0:       "0 B",
		1023:    "1023 B",
		1024:    "1.0 KiB",
		1536:    "1.5 KiB",
		1 << 20: "1.0 MiB",
		3 << 20: "3.0 MiB",
		1 << 30: "1.0 GiB",
		5 << 40: "5.0 TiB",
		-5:      "-5 B",
	} {
		if got := Bytes(n); got != want {
			t.Errorf("Bytes(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestShortIdentifiers(t *testing.T) {
	t.Parallel()
	sha := "0123456789abcdef0123456789abcdef01234567"
	if got := SHA(sha); got != "01234567" {
		t.Fatalf("SHA = %q", got)
	}
	if got := SHA("short"); got != "short" {
		t.Fatalf("SHA short = %q", got)
	}
	if got := OID(sha); got != "0123456789ab" {
		t.Fatalf("OID = %q", got)
	}
	if got := OID("short"); got != "short" {
		t.Fatalf("OID short = %q", got)
	}
	if got := ID(sha); got != "01234567" {
		t.Fatalf("ID = %q", got)
	}
	if got := ID("short"); got != "short" {
		t.Fatalf("ID short = %q", got)
	}
}

func TestDurationCompactForms(t *testing.T) {
	t.Parallel()
	for d, want := range map[time.Duration]string{
		-time.Second:                 "0s",
		0:                            "0s",
		1 * time.Millisecond:         "1ms",
		999 * time.Millisecond:       "999ms",
		1499 * time.Millisecond:      "1s",
		1500 * time.Millisecond:      "2s",
		59 * time.Second:             "59s",
		60 * time.Second:             "1m",
		61 * time.Second:             "1m 1s",
		90 * time.Second:             "1m 30s",
		3600 * time.Second:           "1h",
		3601 * time.Second:           "1h 0m 1s",
		3660 * time.Second:           "1h 1m",
		3661 * time.Second:           "1h 1m 1s",
		25*time.Hour + 2*time.Minute: "25h 2m",
	} {
		if got := Duration(d); got != want {
			t.Errorf("Duration(%v) = %q, want %q", d, got, want)
		}
	}
}
