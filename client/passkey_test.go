package client

import (
	"strings"
	"testing"
	"time"
)

func TestParsePasskeyEnrollment(t *testing.T) {
	t.Parallel()
	wantExpiry := time.Date(2026, 12, 21, 12, 30, 0, 0, time.UTC)
	out := "enrollment: https://forge.example.com/-/invite#secret\n" +
		"expires: " + wantExpiry.Format(time.RFC3339) + "\n"
	got, err := parsePasskeyEnrollment(out)
	if err != nil {
		t.Fatal(err)
	}
	if got.Link != "https://forge.example.com/-/invite#secret" || !got.Expires.Equal(wantExpiry) {
		t.Fatalf("parsed = %+v, want link and expiry %s", got, wantExpiry)
	}

	for _, bad := range []string{
		"",
		"enrollment: https://forge.example.com/-/invite#secret\n",
		"expires: " + wantExpiry.Format(time.RFC3339) + "\n",
		"enrollment: https://forge.example.com/-/invite#secret\nexpires: tomorrow\n",
	} {
		if _, err := parsePasskeyEnrollment(bad); err == nil {
			t.Fatalf("accepted malformed response %q", bad)
		}
	}
	if _, err := parsePasskeyEnrollment("enrollment: x\nexpires: " + strings.Repeat("x", 500)); err == nil {
		t.Fatal("accepted an oversized expiry")
	}
}
