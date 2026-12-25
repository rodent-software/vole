package web

import "testing"

func TestAttachmentContentType(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		want   string
		inline bool
	}{
		{"photo.png", "image/png", true},
		{"photo.PNG", "image/png", true},
		{"photo.jpg", "image/jpeg", true},
		{"photo.jpeg", "image/jpeg", true},
		{"anim.gif", "image/gif", true},
		{"photo.webp", "image/webp", true},
		{"photo.avif", "image/avif", true},
		{"diagram.svg", "application/octet-stream", false},
		{"page.html", "application/octet-stream", false},
		{"config.xml", "application/octet-stream", false},
		{"release.tar.gz", "application/gzip", false},
		{"blob.bin", "application/octet-stream", false},
	}
	for _, tc := range cases {
		got, inline := attachmentContentType(tc.name)
		if got != tc.want || inline != tc.inline {
			t.Errorf("attachmentContentType(%q) = %q, %v; want %q, %v", tc.name, got, inline, tc.want, tc.inline)
		}
	}
	if !validID("01234567890123456789012345") || validID("short") || validID("012345678901234567890123456") {
		t.Fatal("validID does not enforce a 26-character id")
	}
}
