package main

import (
	"strings"
	"testing"
	"time"
)

func TestPasskeyEnrollmentOutputWithQR(t *testing.T) {
	t.Parallel()
	expires := time.Date(2026, 12, 21, 12, 30, 0, 0, time.UTC)
	link := "https://forge.example.com/-/invite#secret"
	plain, err := passkeyEnrollmentOutput(link, expires, false)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plain, "enrollment: "+link) || strings.Contains(plain, "\x1b[") {
		t.Fatalf("plain output = %q", plain)
	}
	withQR, err := passkeyEnrollmentOutput(link, expires, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(withQR, plain) {
		t.Fatalf("QR output does not keep the link header:\n%s", withQR)
	}
	if !strings.Contains(withQR, "\x1b[30;47m") || !strings.Contains(withQR, "█") {
		t.Fatalf("QR output has no terminal code:\n%s", withQR)
	}
}
